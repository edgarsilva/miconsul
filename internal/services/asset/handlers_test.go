package asset

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"miconsul/internal/database"
	"miconsul/internal/lib/appenv"
	"miconsul/internal/lib/objstore"
	"miconsul/internal/models"
	"miconsul/internal/server"

	"github.com/gofiber/fiber/v3"
	lognoop "go.opentelemetry.io/otel/log/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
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
	db := svc.DB.GormDB()

	alice := models.User{Email: "alice@example.com", Password: "hash", Role: models.UserRoleUser}
	bob := models.User{Email: "bob@example.com", Password: "hash", Role: models.UserRoleUser}
	admin := models.User{Email: "admin@example.com", Password: "hash", Role: models.UserRoleAdmin}
	for _, u := range []*models.User{&alice, &bob, &admin} {
		if err := gorm.G[models.User](db).Create(ctx, u); err != nil {
			t.Fatalf("create user: %v", err)
		}
	}
	clinic := models.Clinic{UserID: alice.ID, Name: "Alpha"}
	if err := gorm.G[models.Clinic](db).Create(ctx, &clinic); err != nil {
		t.Fatalf("create clinic: %v", err)
	}
	patient := models.Patient{UserID: alice.ID, Name: "Pat", Age: 30, Phone: "1"}
	if err := gorm.G[models.Patient](db).Create(ctx, &patient); err != nil {
		t.Fatalf("create patient: %v", err)
	}

	put := func(owner string, ownerID uint, uid string) models.Asset {
		t.Helper()

		asset := models.Asset{UID: uid, Key: owner + "s/" + uid + ".png", ContentType: "image/png", OwnerType: owner, OwnerID: ownerID}
		if err := gorm.G[models.Asset](db).Create(ctx, &asset); err != nil {
			t.Fatalf("create asset: %v", err)
		}
		if err := svc.ObjectStore.Put(ctx, asset.Key, strings.NewReader("png-bytes"), 9, "image/png"); err != nil {
			t.Fatalf("put object: %v", err)
		}

		return asset
	}
	put(models.AssetOwnerClinic, clinic.ID, "c1")
	put(models.AssetOwnerPatient, patient.ID, "p1")
	put(models.AssetOwnerUser, alice.ID, "a1")

	goneClinic := models.Clinic{UserID: alice.ID, Name: "Gone"}
	if err := gorm.G[models.Clinic](db).Create(ctx, &goneClinic); err != nil {
		t.Fatalf("create clinic: %v", err)
	}
	gonePatient := models.Patient{UserID: alice.ID, Name: "Gone", Age: 30, Phone: "2"}
	if err := gorm.G[models.Patient](db).Create(ctx, &gonePatient); err != nil {
		t.Fatalf("create patient: %v", err)
	}
	put(models.AssetOwnerClinic, goneClinic.ID, "gonec")
	put(models.AssetOwnerPatient, gonePatient.ID, "gonep")
	if _, err := gorm.G[models.Clinic](db).Where("id = ?", goneClinic.ID).Delete(ctx); err != nil {
		t.Fatalf("delete clinic: %v", err)
	}
	if _, err := gorm.G[models.Patient](db).Where("id = ?", gonePatient.ID).Delete(ctx); err != nil {
		t.Fatalf("delete patient: %v", err)
	}

	noObject := models.Asset{UID: "c2", Key: "clinics/c2.png", ContentType: "image/png", OwnerType: models.AssetOwnerClinic, OwnerID: clinic.ID}
	if err := gorm.G[models.Asset](db).Create(ctx, &noObject); err != nil {
		t.Fatalf("create asset without object: %v", err)
	}
	if err := svc.ObjectStore.Put(ctx, "users/a1_preview", strings.NewReader("preview"), 7, "image/png"); err != nil {
		t.Fatalf("put preview: %v", err)
	}

	cases := []struct {
		name   string
		user   models.User
		path   string
		status int
	}{
		{"the clinic owner sees a clinic picture", alice, "/assets/clinics/c1.png", http.StatusOK},
		{"another user does not see it", bob, "/assets/clinics/c1.png", http.StatusNotFound},
		{"an admin does not see another user's clinic picture", admin, "/assets/clinics/c1.png", http.StatusNotFound},
		{"the patient owner sees a patient picture", alice, "/assets/patients/p1.png", http.StatusOK},
		{"another user does not see a patient picture", bob, "/assets/patients/p1.png", http.StatusNotFound},
		{"a user sees their own avatar", alice, "/assets/users/a1.png", http.StatusOK},
		{"another user does not see the avatar", bob, "/assets/users/a1.png", http.StatusNotFound},
		{"an admin sees any avatar", admin, "/assets/users/a1.png", http.StatusOK},
		{"unknown key is not found", alice, "/assets/clinics/nope.png", http.StatusNotFound},
		{"an object without a row is not served", alice, "/assets/users/a1_preview", http.StatusNotFound},
		{"a row without its object is not found", alice, "/assets/clinics/c2.png", http.StatusNotFound},
		{"empty key is not found", alice, "/assets/", http.StatusNotFound},
		{"the owner of a deleted clinic no longer sees its picture", alice, "/assets/clinics/gonec.png", http.StatusNotFound},
		{"the owner of a deleted patient no longer sees its picture", alice, "/assets/patients/gonep.png", http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := fiber.New()
			app.Get("/assets/*", func(c fiber.Ctx) error {
				c.Locals("current_user", tc.user)
				return svc.HandleShow(c)
			})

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
				if string(body) != "png-bytes" || resp.Header.Get("Content-Type") != "image/png" {
					t.Fatalf("body %q content type %q", body, resp.Header.Get("Content-Type"))
				}
			}
		})
	}
}

func newAssetServiceForTests(t *testing.T) service {
	t.Helper()

	db, err := database.New(&appenv.Env{DBPath: filepath.Join(t.TempDir(), "asset.sqlite")}, lognoop.NewLoggerProvider(), tracenoop.NewTracerProvider(), nil)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if err := database.ApplyMigrationsSilent(db); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	store, err := objstore.NewDisk(t.TempDir())
	if err != nil {
		t.Fatalf("new disk store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	srv := &server.Server{
		Env:         &appenv.Env{AppName: "miconsul", JWTSecret: "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"},
		DB:          db,
		ObjectStore: store,
	}
	svc, err := NewService(srv)
	if err != nil {
		t.Fatalf("new asset service: %v", err)
	}

	return svc
}
