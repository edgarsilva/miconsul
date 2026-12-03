package patient

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"miconsul/internal/models"

	"github.com/gofiber/fiber/v3"
)

func TestPutProfilePic(t *testing.T) {
	t.Run("fails when patient id is blank", func(t *testing.T) {
		app := fiber.New()
		app.Post("/", func(c fiber.Ctx) error {
			upload, _ := c.FormFile("profilePic")
			_, err := putProfilePic(c.Context(), newTestStore(t, t.TempDir()), models.Patient{}, upload)
			if err == nil {
				t.Fatalf("expected missing patient id error")
			}
			return c.SendStatus(fiber.StatusNoContent)
		})

		body := &bytes.Buffer{}
		writer := multipart.NewWriter(body)
		part, err := writer.CreateFormFile("profilePic", "avatar.png")
		if err != nil {
			t.Fatalf("create multipart file: %v", err)
		}
		if _, err := part.Write([]byte("png-data")); err != nil {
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
