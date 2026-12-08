package patient

import (
	"bytes"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"miconsul/internal/lib/picture"
	"miconsul/internal/models"

	"github.com/gofiber/fiber/v3"
	"gorm.io/gorm"
)

func TestAttachProfilePic(t *testing.T) {
	t.Run("fails when patient id is blank", func(t *testing.T) {
		t.Chdir(t.TempDir())
		svc, user := newPatientServiceForTests(t)

		app := fiber.New()
		app.Post("/", func(c fiber.Ctx) error {
			upload, _ := c.FormFile("profilePic")
			_, err := svc.attachProfilePic(c.Context(), user.ID, models.Patient{}, upload)
			if err == nil || errors.Is(err, picture.ErrUnsupportedType) {
				t.Fatalf("expected the missing patient id to fail, got %v", err)
			}
			return c.SendStatus(fiber.StatusNoContent)
		})

		body := &bytes.Buffer{}
		writer := multipart.NewWriter(body)
		part, err := writer.CreateFormFile("profilePic", "avatar.png")
		if err != nil {
			t.Fatalf("create multipart file: %v", err)
		}
		if _, err := part.Write(testPNG(t, 2, 2)); err != nil {
			t.Fatalf("write multipart file: %v", err)
		}
		if err := writer.Close(); err != nil {
			t.Fatalf("close multipart writer: %v", err)
		}

		req := httptest.NewRequest(http.MethodPost, "/", body)
		req.Header.Set("Content-Type", writer.FormDataContentType())
		if _, err := app.Test(req); err != nil {
			t.Fatalf("request failed: %v", err)
		}
	})
}

func TestAttachProfilePicWithoutUploadKeepsTheCurrentPicture(t *testing.T) {
	svc, user := newPatientServiceForTests(t)

	patient := models.Patient{UserID: user.ID, Name: "Alpha", Age: 30, Phone: "111", ProfilePic: "old.png"}
	if err := svc.CreatePatient(t.Context(), &patient); err != nil {
		t.Fatalf("seed patient: %v", err)
	}

	got, err := svc.attachProfilePic(t.Context(), user.ID, patient, nil)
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
	if got := uploadFailureMessage(unsupported, "unsupported", "fallback"); got != "unsupported" {
		t.Fatalf("unsupported message = %q, want unsupported", got)
	}
	if got := uploadFailureMessage(errors.New("store down"), "unsupported", "fallback"); got != "fallback" {
		t.Fatalf("other message = %q, want fallback", got)
	}
}
