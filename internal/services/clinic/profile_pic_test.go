package clinic

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"miconsul/internal/lib/picture"
	"miconsul/internal/models"

	"github.com/gofiber/fiber/v3"
	"gorm.io/gorm"
)

func TestPutProfilePic(t *testing.T) {
	t.Run("missing clinic id returns error", func(t *testing.T) {
		runClinicCtx(t, "photo.png", testPNG(t, 2, 2), func(c fiber.Ctx) {
			upload, _ := c.FormFile("profilePic")
			_, err := putProfilePic(c.Context(), newTestStore(t, t.TempDir()), models.Clinic{}, upload)
			if err == nil || errors.Is(err, picture.ErrUnsupportedType) {
				t.Fatalf("expected the missing clinic id to fail, got %v", err)
			}
		})
	})

	t.Run("rejects a non-image filename", func(t *testing.T) {
		runClinicCtx(t, "..", []byte("img"), func(c fiber.Ctx) {
			upload, _ := c.FormFile("profilePic")
			_, err := putProfilePic(c.Context(), newTestStore(t, t.TempDir()), models.Clinic{UID: "cln_1"}, upload)
			if !errors.Is(err, picture.ErrUnsupportedType) {
				t.Fatalf("expected ErrUnsupportedType, got %v", err)
			}
		})
	})

	t.Run("stores the upload under a key built from the asset uid", func(t *testing.T) {
		dir := t.TempDir()
		runClinicCtx(t, "Logo.PNG", testPNG(t, 6, 3), func(c fiber.Ctx) {
			upload, _ := c.FormFile("profilePic")
			asset, err := putProfilePic(c.Context(), newTestStore(t, dir), models.Clinic{ID: 7, UID: "cln_1"}, upload)
			if err != nil {
				t.Fatalf("save: %v", err)
			}
			if !strings.HasPrefix(asset.Key, "clinics/"+asset.UID) || !strings.HasSuffix(asset.Key, ".png") || asset.URL() != "/assets/"+asset.Key {
				t.Fatalf("unexpected key %q for uid %q", asset.Key, asset.UID)
			}
			if asset.ContentType != "image/png" || asset.Width != 6 || asset.Height != 3 {
				t.Fatalf("unexpected asset %+v", asset)
			}
			if asset.OwnerType != models.AssetOwnerClinic || asset.OwnerID != 7 {
				t.Fatalf("unexpected owner %q %d", asset.OwnerType, asset.OwnerID)
			}
			if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(asset.Key))); err != nil {
				t.Fatalf("expected file on disk: %v", err)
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

	got := svc.attachProfilePic(t.Context(), user.ID, clinic, nil)
	if got != "old.png" {
		t.Fatalf("ProfilePic = %q, want old.png", got)
	}

	assets, err := gorm.G[models.Asset](svc.DB.GormDB()).Find(t.Context())
	if err != nil || len(assets) != 0 {
		t.Fatalf("assets = %d, %v, want none", len(assets), err)
	}
}
