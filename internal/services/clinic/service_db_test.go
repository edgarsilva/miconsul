package clinic

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"miconsul/internal/database"
	"miconsul/internal/lib/appenv"
	"miconsul/internal/lib/objstore"
	"miconsul/internal/models"
	"miconsul/internal/server"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestClinicServiceDBFlows(t *testing.T) {
	svc, user := newClinicServiceForTests(t)
	ctx := context.Background()

	base := models.Clinic{UserID: user.ID, Name: "Alpha Clinic", Email: "alpha@example.com", Phone: "111"}
	if err := svc.CreateClinic(ctx, &base); err != nil {
		t.Fatalf("create base clinic: %v", err)
	}

	t.Run("take and search clinics", func(t *testing.T) {
		got, err := svc.TakeClinicByID(ctx, user.ID, base.UID)
		if err != nil {
			t.Fatalf("take clinic by id: %v", err)
		}
		if got.UID != base.UID {
			t.Fatalf("expected clinic uid %q, got %q", base.UID, got.UID)
		}

		recent, err := svc.FindClinicsBySearchTerm(ctx, user, "")
		if err != nil {
			t.Fatalf("find clinics by empty term: %v", err)
		}
		if len(recent) == 0 {
			t.Fatalf("expected clinics from empty search fallback")
		}

	})

	t.Run("update clinic and existence branches", func(t *testing.T) {
		upd := models.Clinic{Name: "  Beta Clinic  ", Email: "  BETA@EXAMPLE.COM  ", Phone: " 999 "}
		if err := svc.UpdateClinicByID(ctx, user.ID, base.UID, upd); err != nil {
			t.Fatalf("update clinic by id: %v", err)
		}

		got, err := svc.TakeClinicByID(ctx, user.ID, base.UID)
		if err != nil {
			t.Fatalf("reload clinic after update: %v", err)
		}
		if got.Name != "Beta Clinic" || got.Email != "beta@example.com" || got.Phone != "999" {
			t.Fatalf("expected normalized update, got %#v", got)
		}

		if err := svc.UpdateClinicByID(ctx, user.ID, "missing", upd); err != gorm.ErrRecordNotFound {
			t.Fatalf("expected not found on missing update, got %v", err)
		}

		if err := svc.UpdateClinicByID(ctx, user.ID, base.UID, models.Clinic{Email: strings.Repeat("e", 255)}); err == nil {
			t.Fatalf("expected normalization error on too long email")
		}

		exists, err := svc.clinicExistsByID(ctx, user.ID, base.UID)
		if err != nil {
			t.Fatalf("clinic exists check: %v", err)
		}
		if !exists {
			t.Fatalf("expected clinic to exist")
		}

		exists, err = svc.clinicExistsByID(ctx, user.ID, "missing")
		if err != nil {
			t.Fatalf("missing clinic exists check: %v", err)
		}
		if exists {
			t.Fatalf("expected missing clinic to not exist")
		}
	})

	t.Run("update clinic profile pic", func(t *testing.T) {
		if err := svc.UpdateClinicProfilePic(ctx, user.ID, base.UID, "avatar.png"); err != nil {
			t.Fatalf("update profile pic: %v", err)
		}
		got, err := svc.TakeClinicByID(ctx, user.ID, base.UID)
		if err != nil || got.ProfilePic != "avatar.png" {
			t.Fatalf("profile pic = %q (err %v), want avatar.png", got.ProfilePic, err)
		}
		if err := svc.UpdateClinicProfilePic(ctx, user.ID, "missing", "avatar.png"); err != gorm.ErrRecordNotFound {
			t.Fatalf("expected not found on missing profile pic update, got %v", err)
		}
		if err := svc.UpdateClinicProfilePic(ctx, user.ID, " ", "avatar.png"); err != ErrIDRequired {
			t.Fatalf("expected ErrIDRequired on blank id, got %v", err)
		}
	})

	t.Run("delete clinic by id", func(t *testing.T) {
		if err := svc.DeleteClinicByID(ctx, user.ID, base.UID); err != nil {
			t.Fatalf("delete clinic by id: %v", err)
		}
		if err := svc.DeleteClinicByID(ctx, user.ID, base.UID); err != gorm.ErrRecordNotFound {
			t.Fatalf("expected not found on repeated delete, got %v", err)
		}
	})
	t.Run("search fails without the global_fts table", func(t *testing.T) {
		if err := svc.DB.Exec("DROP TABLE global_fts").Error; err != nil {
			t.Fatalf("drop global_fts: %v", err)
		}

		if _, err := svc.FindClinicsBySearchTerm(ctx, user, "alpha"); err == nil {
			t.Fatalf("expected FTS-backed search error without global_fts table")
		}
	})
}

func newClinicServiceForTests(t *testing.T) (service, models.User) {
	t.Helper()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	gdb, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}

	if err := database.ApplyMigrationsSilent(&database.Database{DB: gdb}); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	srv := &server.Server{
		Env: &appenv.Env{AppName: "miconsul", JWTSecret: "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"},
		DB:  &database.Database{DB: gdb},
	}
	svc, err := NewService(srv)
	if err != nil {
		t.Fatalf("new clinic service: %v", err)
	}
	useDiskStore(t, svc, t.TempDir())

	u := models.User{Email: "clinic@example.com", Password: "hash", Role: models.UserRoleUser}
	if err := gorm.G[models.User](gdb).Create(context.Background(), &u); err != nil {
		t.Fatalf("create user: %v", err)
	}

	return svc, u
}

func newTestStore(t *testing.T, dir string) *objstore.Disk {
	t.Helper()

	store, err := objstore.NewDisk(dir)
	if err != nil {
		t.Fatalf("new disk store: %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close disk store: %v", err)
		}
	})

	return store
}

func useDiskStore(t *testing.T, svc service, dir string) {
	t.Helper()

	svc.ObjectStore = newTestStore(t, dir)
}
