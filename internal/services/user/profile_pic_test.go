package user

import (
	"bytes"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"miconsul/internal/lib/objstore/objstoretest"
	"miconsul/internal/lib/picture"
	"miconsul/internal/models"

	"github.com/skudra-go/ant"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"gorm.io/gorm"
)

func seedAvatar(t *testing.T, svc service, user models.User, path string) models.User {
	t.Helper()

	err := svc.DB.GormDB().Model(&user).Update("profile_pic", path).Error
	if err != nil {
		t.Fatalf("seed avatar: %v", err)
	}
	user.ProfilePic = path

	return user
}

func TestAttachProfilePicWithoutUploadKeepsTheCurrentPicture(t *testing.T) {
	svc, user := newUserServiceForTests(t)
	user = seedAvatar(t, svc, user, "/assets/users/current.png")

	got, err := svc.attachProfilePic(t.Context(), user, nil)
	if err != nil || got != "/assets/users/current.png" {
		t.Fatalf("path = %q, %v, want the current path and no error", got, err)
	}

	rows, err := gorm.G[models.Asset](svc.DB.GormDB()).Find(t.Context())
	if err != nil || len(rows) != 0 {
		t.Fatalf("assets = %d, %v, want none", len(rows), err)
	}
}

func TestAttachProfilePicStoresTheObjectAndRecordsTheAssetAndThePath(t *testing.T) {
	svc, user := newUserServiceForTests(t)
	user = seedAvatar(t, svc, user, "/assets/users/current.png")

	url, err := svc.attachProfilePic(t.Context(), user, pictureUpload(t, "me.png", testPNG(t, 5, 5)))
	if err != nil {
		t.Fatalf("attachProfilePic: %v", err)
	}

	rows, err := gorm.G[models.Asset](svc.DB.GormDB()).Find(t.Context())
	if err != nil || len(rows) != 1 {
		t.Fatalf("assets = %d, %v, want one row", len(rows), err)
	}
	asset := rows[0]

	if url != asset.URL() {
		t.Fatalf("url = %q, want %q", url, asset.URL())
	}
	if !strings.HasPrefix(asset.Key, "users/") || asset.OwnerType != models.AssetOwnerUser || asset.OwnerID != user.ID {
		t.Fatalf("unexpected asset %+v", asset)
	}
	if asset.ContentType != "image/png" || asset.Width != 5 || asset.Height != 5 {
		t.Fatalf("unexpected picture facts %+v", asset)
	}

	obj, err := svc.ObjectStore.Get(t.Context(), asset.Key)
	if err != nil {
		t.Fatalf("object not stored: %v", err)
	}
	_ = obj.Body.Close()

	saved, err := svc.TakeUserByUID(t.Context(), user.UID)
	if err != nil || saved.ProfilePic != url {
		t.Fatalf("saved path = %q, %v, want %q", saved.ProfilePic, err, url)
	}
}

func TestAttachProfilePicRecordsAFailedPut(t *testing.T) {
	svc, user := newUserServiceForTests(t)
	user = seedAvatar(t, svc, user, "/assets/users/current.png")
	svc.ObjectStore = objstoretest.Failing{Err: errors.New("store down")}
	recorder := tracetest.NewSpanRecorder()
	svc.Tracer = sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)).Tracer("test")

	got, err := svc.attachProfilePic(t.Context(), user, pictureUpload(t, "me.png", testPNG(t, 4, 4)))
	if err == nil {
		t.Fatalf("expected the store failure")
	}
	if got != "/assets/users/current.png" {
		t.Fatalf("path = %q, want the current path kept", got)
	}

	spans := recorder.Ended()
	if len(spans) != 1 || spans[0].Name() != "user/attachProfilePic" || spans[0].Status().Code != codes.Error {
		t.Fatalf("spans = %d, want one user/attachProfilePic span with an error status", len(spans))
	}

	rows, err := gorm.G[models.Asset](svc.DB.GormDB()).Find(t.Context())
	if err != nil || len(rows) != 0 {
		t.Fatalf("assets = %d, %v, want none after a failed put", len(rows), err)
	}
}

func pictureUpload(t *testing.T, filename string, content []byte) *multipart.FileHeader {
	t.Helper()

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile("profilePic", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	if err := req.ParseMultipartForm(1 << 20); err != nil {
		t.Fatal(err)
	}

	if req.MultipartForm == nil || len(req.MultipartForm.File["profilePic"]) != 1 {
		t.Fatal("expected one uploaded profilePic")
	}

	return req.MultipartForm.File["profilePic"][0]
}

func TestAttachProfilePicRejectsAFakePictureAsUnsupported(t *testing.T) {
	svc, user := newUserServiceForTests(t)

	_, err := svc.attachProfilePic(t.Context(), user, pictureUpload(t, "me.png", []byte("not an image")))
	if !errors.Is(err, picture.ErrUnsupportedType) {
		t.Fatalf("err = %v, want ErrUnsupportedType", err)
	}
	if got := uploadFailureMessage(err, uploadFailedMessage); got != unsupportedPicMessage {
		t.Fatalf("message = %q, want %q", got, unsupportedPicMessage)
	}
}

func TestUploadFailureMessageKeepsTheFallbackForOtherFailures(t *testing.T) {
	if got := uploadFailureMessage(errors.New("store down"), uploadFailedMessage); got != uploadFailedMessage {
		t.Fatalf("message = %q, want %q", got, uploadFailedMessage)
	}
}

func TestRecordProfilePicRollsBackTheAssetWhenTheUserIsMissing(t *testing.T) {
	svc, user := newUserServiceForTests(t)
	asset, err := user.NewProfilePicAsset(".png")
	if err != nil {
		t.Fatalf("new profile pic asset: %v", err)
	}

	err = svc.recordProfilePic(t.Context(), user.ID+100, &asset)
	if !errors.Is(err, ant.ErrNotFound) {
		t.Fatalf("recordProfilePic = %v, want ant.ErrNotFound", err)
	}

	rows, err := gorm.G[models.Asset](svc.DB.GormDB()).Find(t.Context())
	if err != nil || len(rows) != 0 {
		t.Fatalf("assets = %d, %v, want none after the rollback", len(rows), err)
	}
}
