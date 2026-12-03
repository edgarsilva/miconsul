package asset

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"miconsul/internal/database"
	"miconsul/internal/lib/appenv"
	"miconsul/internal/lib/objstore"
	"miconsul/internal/models"
	"miconsul/internal/server"

	"github.com/gofiber/fiber/v3"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestNewServiceRequiresServer(t *testing.T) {
	if _, err := NewService(nil); err == nil {
		t.Fatal("expected a nil server to fail")
	}
}

func TestHandleShow(t *testing.T) {
	svc := newAssetServiceForTests(t)
	ctx := t.Context()

	stored := models.Asset{UID: "u1", Key: "clinics/u1.png", URLPath: "/assets/clinics/u1.png", ContentType: "image/png", OwnerType: models.AssetOwnerClinic, OwnerID: 1}
	if err := gorm.G[models.Asset](svc.DB.GormDB()).Create(ctx, &stored); err != nil {
		t.Fatalf("create asset: %v", err)
	}
	if err := svc.ObjectStore.Put(ctx, stored.Key, strings.NewReader("png-bytes"), 9, "image/png"); err != nil {
		t.Fatalf("put object: %v", err)
	}
	if err := svc.ObjectStore.Put(ctx, "users/u2_preview", strings.NewReader("preview"), 7, "image/png"); err != nil {
		t.Fatalf("put preview: %v", err)
	}

	missing := models.Asset{UID: "u3", Key: "clinics/u3.png", URLPath: "/assets/clinics/u3.png", ContentType: "image/png", OwnerType: models.AssetOwnerClinic, OwnerID: 1}
	if err := gorm.G[models.Asset](svc.DB.GormDB()).Create(ctx, &missing); err != nil {
		t.Fatalf("create asset without object: %v", err)
	}

	app := fiber.New()
	app.Get("/assets/*", svc.HandleShow)

	cases := []struct {
		name   string
		path   string
		status int
		body   string
	}{
		{"serves the object of a known asset", "/assets/clinics/u1.png", http.StatusOK, "png-bytes"},
		{"unknown key is not found", "/assets/clinics/nope.png", http.StatusNotFound, ""},
		{"an object without a row is not served", "/assets/users/u2_preview", http.StatusNotFound, ""},
		{"a row without its object is not found", "/assets/clinics/u3.png", http.StatusNotFound, ""},
		{"empty key is not found", "/assets/", http.StatusNotFound, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := app.Test(httptest.NewRequest(http.MethodGet, tc.path, nil))
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()

			if resp.StatusCode != tc.status {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.status)
			}
			if tc.status == http.StatusOK {
				body, _ := io.ReadAll(resp.Body)
				if string(body) != tc.body || resp.Header.Get("Content-Type") != "image/png" {
					t.Fatalf("body %q content type %q", body, resp.Header.Get("Content-Type"))
				}
			}
		})
	}
}

func newAssetServiceForTests(t *testing.T) service {
	t.Helper()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	gdb, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := gdb.AutoMigrate(&models.Asset{}); err != nil {
		t.Fatalf("automigrate asset: %v", err)
	}

	store, err := objstore.NewDisk(t.TempDir())
	if err != nil {
		t.Fatalf("new disk store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	srv := &server.Server{
		Env:         &appenv.Env{AppName: "miconsul", JWTSecret: "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"},
		DB:          &database.Database{DB: gdb},
		ObjectStore: store,
	}
	svc, err := NewService(srv)
	if err != nil {
		t.Fatalf("new asset service: %v", err)
	}

	return svc
}
