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

	"miconsul/internal/lib/profilepic"
	"miconsul/internal/models"

	"github.com/gofiber/fiber/v3"
)

func TestSaveProfilePic(t *testing.T) {
	t.Run("missing file returns profilepic.ErrNotProvided", func(t *testing.T) {
		runClinicCtx(t, "", nil, func(c fiber.Ctx) {
			_, err := PutProfilePic(c, newTestStore(t, t.TempDir()), models.Clinic{UID: "cln_1"})
			if !errors.Is(err, profilepic.ErrNotProvided) {
				t.Fatalf("expected profilepic.ErrNotProvided, got %v", err)
			}
		})
	})

	t.Run("missing clinic id returns error", func(t *testing.T) {
		runClinicCtx(t, "photo.png", []byte("img"), func(c fiber.Ctx) {
			_, err := PutProfilePic(c, newTestStore(t, t.TempDir()), models.Clinic{})
			if err == nil {
				t.Fatalf("expected missing clinic id to fail")
			}
		})
	})

	t.Run("rejects a non-image filename", func(t *testing.T) {
		runClinicCtx(t, "..", []byte("img"), func(c fiber.Ctx) {
			_, err := PutProfilePic(c, newTestStore(t, t.TempDir()), models.Clinic{UID: "cln_1"})
			if !errors.Is(err, profilepic.ErrUnsupportedType) {
				t.Fatalf("expected ErrUnsupportedType, got %v", err)
			}
		})
	})

	t.Run("stores the upload under a random name", func(t *testing.T) {
		dir := t.TempDir()
		runClinicCtx(t, "Logo.PNG", testPNG(t, 6, 3), func(c fiber.Ctx) {
			asset, err := PutProfilePic(c, newTestStore(t, dir), models.Clinic{ID: 7, UID: "cln_1"})
			if err != nil {
				t.Fatalf("save: %v", err)
			}
			got := asset.URLPath
			filename := strings.TrimPrefix(got, "/clinics/cln_1/profilepic/")
			if filename == got || !IsSafeProfilePicFilenameForClinic("cln_1", filename) || !strings.HasSuffix(filename, ".png") {
				t.Fatalf("unexpected url path %q", got)
			}
			if asset.Key != ProfilePicKey(filename) || asset.ContentType != "image/png" || asset.Width != 6 || asset.Height != 3 {
				t.Fatalf("unexpected asset %+v", asset)
			}
			if asset.OwnerType != models.AssetOwnerClinic || asset.OwnerID != 7 {
				t.Fatalf("unexpected owner %q %d", asset.OwnerType, asset.OwnerID)
			}
			if _, err := os.Stat(filepath.Join(dir, "clinics", filename)); err != nil {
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
