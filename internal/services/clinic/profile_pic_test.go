package clinic

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"miconsul/internal/lib/picture"
	"miconsul/internal/models"

	"github.com/gofiber/fiber/v3"
	"gorm.io/gorm"
)

func TestAttachProfilePic(t *testing.T) {
	t.Run("missing clinic id returns error", func(t *testing.T) {
		t.Chdir(t.TempDir())
		svc, user := newClinicServiceForTests(t)
		runClinicCtx(t, "photo.png", testPNG(t, 2, 2), func(c fiber.Ctx) {
			upload, _ := c.FormFile("profilePic")
			_, err := svc.attachProfilePic(c.Context(), user.ID, models.Clinic{}, upload)
			if err == nil || errors.Is(err, picture.ErrUnsupportedType) {
				t.Fatalf("expected the missing clinic id to fail, got %v", err)
			}
		})
	})

	t.Run("rejects a non-image filename", func(t *testing.T) {
		t.Chdir(t.TempDir())
		svc, user := newClinicServiceForTests(t)
		runClinicCtx(t, "..", []byte("img"), func(c fiber.Ctx) {
			upload, _ := c.FormFile("profilePic")
			_, err := svc.attachProfilePic(c.Context(), user.ID, models.Clinic{UID: "cln_1"}, upload)
			if !errors.Is(err, picture.ErrUnsupportedType) {
				t.Fatalf("expected ErrUnsupportedType, got %v", err)
			}
		})
	})

	t.Run("stores the upload and records the asset and the path", func(t *testing.T) {
		t.Chdir(t.TempDir())
		svc, user := newClinicServiceForTests(t)
		clinic := models.Clinic{UserID: user.ID, Name: "Seed", ProfilePic: "old.png"}
		if err := svc.CreateClinic(t.Context(), &clinic); err != nil {
			t.Fatalf("seed clinic: %v", err)
		}

		runClinicCtx(t, "Logo.PNG", testPNG(t, 6, 3), func(c fiber.Ctx) {
			upload, _ := c.FormFile("profilePic")
			path, err := svc.attachProfilePic(c.Context(), user.ID, clinic, upload)
			if err != nil {
				t.Fatalf("attachProfilePic: %v", err)
			}

			assets, err := gorm.G[models.Asset](svc.DB.GormDB()).Find(c.Context())
			if err != nil || len(assets) != 1 {
				t.Fatalf("assets = %d, %v, want one row", len(assets), err)
			}
			asset := assets[0]
			if path != asset.URL() || path == "old.png" {
				t.Fatalf("path = %q, want the new asset path %q", path, asset.URL())
			}
			if !strings.HasPrefix(asset.Key, "clinics/"+asset.UID) || !strings.HasSuffix(asset.Key, ".png") {
				t.Fatalf("unexpected key %q for uid %q", asset.Key, asset.UID)
			}
			if asset.ContentType != "image/png" || asset.Width != 6 || asset.Height != 3 {
				t.Fatalf("unexpected asset %+v", asset)
			}
			if asset.OwnerType != models.AssetOwnerClinic || asset.OwnerID != clinic.ID {
				t.Fatalf("unexpected owner %q %d", asset.OwnerType, asset.OwnerID)
			}

			obj, err := svc.ObjectStore.Get(c.Context(), asset.Key)
			if err != nil {
				t.Fatalf("object not stored: %v", err)
			}
			_ = obj.Body.Close()

			saved, err := svc.TakeClinicByID(c.Context(), user.ID, clinic.UID)
			if err != nil || saved.ProfilePic != path {
				t.Fatalf("saved path = %q, %v, want %q", saved.ProfilePic, err, path)
			}
		})
	})
}

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()

	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatalf("encode png: %v", err)
	}

	return buf.Bytes()
}

func runClinicCtx(t *testing.T, filename string, content []byte, fn func(c fiber.Ctx)) {
	t.Helper()

	app := fiber.New()
	app.Post("/upload", func(c fiber.Ctx) error {
		fn(c)
		return c.SendStatus(http.StatusNoContent)
	})

	body := bytes.Buffer{}
	writer := multipart.NewWriter(&body)
	if filename != "" {
		part, err := writer.CreateFormFile("profilePic", filename)
		if err != nil {
			t.Fatalf("create multipart file: %v", err)
		}
		if _, err = part.Write(content); err != nil {
			t.Fatalf("write multipart file: %v", err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/upload", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("execute upload request: %v", err)
	}
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected helper route status 204, got %d", resp.StatusCode)
	}
}

func TestAttachProfilePicWithoutUploadKeepsTheCurrentPicture(t *testing.T) {
	svc, user := newClinicServiceForTests(t)

	clinic := models.Clinic{UserID: user.ID, Name: "Seed", ProfilePic: "old.png"}
	if err := svc.CreateClinic(t.Context(), &clinic); err != nil {
		t.Fatalf("seed clinic: %v", err)
	}

	got, err := svc.attachProfilePic(t.Context(), user.ID, clinic, nil)
	if err != nil || got != "old.png" {
		t.Fatalf("ProfilePic = %q, %v, want old.png and no error", got, err)
	}

	assets, err := gorm.G[models.Asset](svc.DB.GormDB()).Find(t.Context())
	if err != nil || len(assets) != 0 {
		t.Fatalf("assets = %d, %v, want none", len(assets), err)
	}
}

func TestUploadFailureMessage(t *testing.T) {
	unsupported := fmt.Errorf("check profile pic: %w", picture.ErrUnsupportedType)
	if got := uploadFailureMessage(unsupported, "fallback"); got != unsupportedPicMessage {
		t.Fatalf("unsupported message = %q, want %q", got, unsupportedPicMessage)
	}
	if got := uploadFailureMessage(errors.New("store down"), "fallback"); got != "fallback" {
		t.Fatalf("other message = %q, want fallback", got)
	}
}
