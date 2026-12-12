package clinic

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"miconsul/internal/database/dbtest"
	"miconsul/internal/lib/appenv"
	"miconsul/internal/lib/objstore"
	"miconsul/internal/models"
	"miconsul/internal/server"

	"github.com/skudra-go/ant"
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

		if err := svc.UpdateClinicByID(ctx, user.ID, "missing", upd); !errors.Is(err, ant.ErrNotFound) {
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
		if err := svc.UpdateClinicProfilePic(ctx, user.ID, "missing", "avatar.png"); !errors.Is(err, ant.ErrNotFound) {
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
		if err := svc.DeleteClinicByID(ctx, user.ID, base.UID); !errors.Is(err, ant.ErrNotFound) {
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

	db := dbtest.New(t)

	srv := &server.Server{
		Env: &appenv.Env{AppName: "miconsul", JWTSecret: "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"},
		DB:  db,
	}
	svc, err := NewService(srv)
	if err != nil {
		t.Fatalf("new clinic service: %v", err)
	}
	useDiskStore(t, svc, t.TempDir())

	u := models.User{Email: "clinic@example.com", Password: "hash", Role: models.UserRoleUser}
	if err := gorm.G[models.User](db.GormDB()).Create(context.Background(), &u); err != nil {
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

func newOtherUser(t *testing.T, svc service) models.User {
	t.Helper()

	u := models.User{Email: "other-" + t.Name() + "@example.com", Password: "hash", Role: models.UserRoleUser}
	if err := gorm.G[models.User](svc.DB.GormDB()).Create(context.Background(), &u); err != nil {
		t.Fatalf("create other user: %v", err)
	}

	return u
}

func TestCreateClinicSetsTheUIDAndRequiresAUser(t *testing.T) {
	svc, user := newClinicServiceForTests(t)
	ctx := context.Background()

	clinic := models.Clinic{UserID: user.ID, Name: "Norte"}
	if err := svc.CreateClinic(ctx, &clinic); err != nil {
		t.Fatalf("create clinic: %v", err)
	}
	if clinic.ID == 0 || clinic.UID == "" {
		t.Fatalf("clinic = %+v, want the id and uid set", clinic)
	}

	if err := svc.CreateClinic(ctx, &models.Clinic{Name: "Orphan"}); !errors.Is(err, ErrInvalidClinic) {
		t.Fatalf("create without a user = %v, want ErrInvalidClinic", err)
	}
	if err := svc.CreateClinic(ctx, &models.Clinic{UserID: user.ID}); !errors.Is(err, ErrInvalidClinic) {
		t.Fatalf("create without a name = %v, want ErrInvalidClinic", err)
	}
}

func TestClinicQueriesStayWithinTheUsersOwnClinics(t *testing.T) {
	svc, user := newClinicServiceForTests(t)
	other := newOtherUser(t, svc)
	ctx := context.Background()

	mine := models.Clinic{UserID: user.ID, Name: "Mine"}
	theirs := models.Clinic{UserID: other.ID, Name: "Theirs"}
	for _, c := range []*models.Clinic{&mine, &theirs} {
		if err := svc.CreateClinic(ctx, c); err != nil {
			t.Fatalf("create clinic: %v", err)
		}
	}

	if _, err := svc.TakeClinicByID(ctx, user.ID, theirs.UID); !errors.Is(err, ant.ErrNotFound) {
		t.Fatalf("take another user's clinic = %v, want ant.ErrNotFound", err)
	}
	if err := svc.UpdateClinicByID(ctx, user.ID, theirs.UID, models.Clinic{Name: "Hijacked"}); !errors.Is(err, ant.ErrNotFound) {
		t.Fatalf("update another user's clinic = %v, want ant.ErrNotFound", err)
	}
	if err := svc.DeleteClinicByID(ctx, user.ID, theirs.UID); !errors.Is(err, ant.ErrNotFound) {
		t.Fatalf("delete another user's clinic = %v, want ant.ErrNotFound", err)
	}
	if err := svc.UpdateClinicProfilePic(ctx, user.ID, theirs.UID, "x.png"); !errors.Is(err, ant.ErrNotFound) {
		t.Fatalf("update another user's clinic pic = %v, want ant.ErrNotFound", err)
	}

	found, err := svc.FindClinicsBySearchTerm(ctx, user, "")
	if err != nil || len(found) != 1 || found[0].UID != mine.UID {
		t.Fatalf("search = %v, %v, want only %q", found, err, mine.UID)
	}

	got, err := svc.TakeClinicByID(ctx, other.ID, theirs.UID)
	if err != nil || got.Name != "Theirs" || got.ProfilePic != "" {
		t.Fatalf("other user's clinic = %+v, %v, want it untouched", got, err)
	}
}

func TestDeleteClinicKeepsTheRowAndHidesItFromEveryQuery(t *testing.T) {
	svc, user := newClinicServiceForTests(t)
	ctx := context.Background()

	clinic := models.Clinic{UserID: user.ID, Name: "Closing Clinic"}
	if err := svc.CreateClinic(ctx, &clinic); err != nil {
		t.Fatalf("create clinic: %v", err)
	}
	if err := svc.DeleteClinicByID(ctx, user.ID, clinic.UID); err != nil {
		t.Fatalf("delete clinic: %v", err)
	}

	c := ant.Fields[models.Clinic]()
	kept, err := svc.DB.Ant.Clinics.WithDeleted().Where(ant.Eq(&c.UID, clinic.UID)).First(ctx)
	if err != nil || !kept.DeletedAt.Valid {
		t.Fatalf("stored clinic = %+v, %v, want the row kept with deleted_at set", kept, err)
	}

	if _, err := svc.TakeClinicByID(ctx, user.ID, clinic.UID); !errors.Is(err, ant.ErrNotFound) {
		t.Fatalf("take deleted clinic = %v, want ant.ErrNotFound", err)
	}
	if err := svc.UpdateClinicByID(ctx, user.ID, clinic.UID, models.Clinic{Name: "Revived"}); !errors.Is(err, ant.ErrNotFound) {
		t.Fatalf("update deleted clinic = %v, want ant.ErrNotFound", err)
	}
	if err := svc.UpdateClinicProfilePic(ctx, user.ID, clinic.UID, "x.png"); !errors.Is(err, ant.ErrNotFound) {
		t.Fatalf("update deleted clinic pic = %v, want ant.ErrNotFound", err)
	}

	for _, term := range []string{"", "closing"} {
		found, err := svc.FindClinicsBySearchTerm(ctx, user, term)
		if err != nil || len(found) != 0 {
			t.Fatalf("search %q = %v, %v, want none", term, found, err)
		}
	}
}

func TestFindClinicsBySearchTermRanksMatchesAndKeepsKindsApart(t *testing.T) {
	svc, user := newClinicServiceForTests(t)
	ctx := context.Background()

	for _, name := range []string{"Alma Norte", "Zeta Alma Alma", "Bruno"} {
		clinic := models.Clinic{UserID: user.ID, Name: name}
		if err := svc.CreateClinic(ctx, &clinic); err != nil {
			t.Fatalf("create clinic: %v", err)
		}
	}
	patient := models.Patient{UserID: user.ID, Name: "Alma Rivera", Age: 34, Phone: "5559876", Email: "alma@example.com"}
	if err := gorm.G[models.Patient](svc.DB.GormDB()).Create(ctx, &patient); err != nil {
		t.Fatalf("create patient: %v", err)
	}

	found, err := svc.FindClinicsBySearchTerm(ctx, user, "alma")
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	names := make([]string, 0, len(found))
	for _, c := range found {
		names = append(names, c.Name)
	}
	if !slices.Equal(names, []string{"Zeta Alma Alma", "Alma Norte"}) {
		t.Fatalf("names = %v, want the best match first and no patient or other clinic", names)
	}

	recent, err := svc.FindClinicsBySearchTerm(ctx, user, "")
	if err != nil || len(recent) != 3 || recent[0].Name != "Bruno" {
		t.Fatalf("recent = %v, %v, want 3 clinics newest first", recent, err)
	}

	if _, err := svc.FindClinicsBySearchTerm(ctx, user, `alma" OR "bruno`); err != nil {
		t.Fatalf("search with quotes: %v", err)
	}
}
