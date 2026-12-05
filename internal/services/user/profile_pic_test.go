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
	"miconsul/internal/models"

	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"gorm.io/gorm"
)

func TestAttachProfilePicRejectsANilUpload(t *testing.T) {
	svc, user := newUserServiceForTests(t)

	_, err := svc.attachProfilePic(t.Context(), user, nil)
	if !errors.Is(err, errNoUpload) {
		t.Fatalf("err = %v, want errNoUpload", err)
	}
}

func TestAttachProfilePicStoresTheObjectAndRecordsTheAsset(t *testing.T) {
	svc, user := newUserServiceForTests(t)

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
}

func TestAttachProfilePicRecordsAFailedPut(t *testing.T) {
	svc, user := newUserServiceForTests(t)
	svc.ObjectStore = objstoretest.Failing{Err: errors.New("store down")}
	recorder := tracetest.NewSpanRecorder()
	svc.Tracer = sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)).Tracer("test")

	_, err := svc.attachProfilePic(t.Context(), user, pictureUpload(t, "me.png", testPNG(t, 4, 4)))
	if err == nil {
		t.Fatalf("expected the store failure")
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
