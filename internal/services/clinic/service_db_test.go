package clinic

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"miconsul/internal/database"
	"miconsul/internal/database/dbtest"
	"miconsul/internal/lib/appenv"
	"miconsul/internal/lib/objstore"
	"miconsul/internal/models"
	"miconsul/internal/server"

	"github.com/skudra-go/ant"
)

func TestClinicServiceDBFlows(t *testing.T) {
	svc, user := newClinicServiceForTests(t)
	ctx := context.Background()

	base := models.Clinic{UserID: user.ID, Name: "Alpha Clinic", Email: "alpha@example.com", Phone: "111", Price: 50000}
	if err := svc.CreateClinic(ctx, &base); err != nil {
		t.Fatalf("create base clinic: %v", err)
	}

	t.Run("take and search clinics", func(t *testing.T) {
		got, err := svc.TakeClinicByUIDAndUserID(ctx, user.ID, base.UID)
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
		upd := models.Clinic{Name: "  Beta Clinic  ", Email: "  BETA@EXAMPLE.COM  ", Phone: " 999 ", Price: 50000}
		if err := svc.UpdateClinicByID(ctx, user.ID, base.UID, upd); err != nil {
			t.Fatalf("update clinic by id: %v", err)
		}

		got, err := svc.TakeClinicByUIDAndUserID(ctx, user.ID, base.UID)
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
		execSQL(t, svc.DB, "DROP TABLE global_fts")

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
	dbtest.Insert(t, &db.Users, &u)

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
	dbtest.Insert(t, &svc.DB.Users, &u)

	return u
}

func TestCreateClinicSetsTheUIDAndRequiresAUser(t *testing.T) {
	svc, user := newClinicServiceForTests(t)
	ctx := context.Background()

	clinic := models.Clinic{UserID: user.ID, Name: "Norte", Email: "clinic@example.com", Phone: "555", Price: 50000}
	if err := svc.CreateClinic(ctx, &clinic); err != nil {
		t.Fatalf("create clinic: %v", err)
	}
	if clinic.ID == 0 || clinic.UID == "" {
		t.Fatalf("clinic = %+v, want the id and uid set", clinic)
	}

	if err := svc.CreateClinic(ctx, &models.Clinic{Name: "Orphan", Email: "clinic@example.com", Phone: "555", Price: 50000}); ant.KindOf(err) != ant.KindInvalid {
		t.Fatalf("create without a user = %v, want a failed rule", err)
	}
	if err := svc.CreateClinic(ctx, &models.Clinic{UserID: user.ID}); ant.KindOf(err) != ant.KindInvalid {
		t.Fatalf("create without a name = %v, want a failed rule", err)
	}
}

func TestClinicQueriesStayWithinTheUsersOwnClinics(t *testing.T) {
	svc, user := newClinicServiceForTests(t)
	other := newOtherUser(t, svc)
	ctx := context.Background()

	mine := models.Clinic{UserID: user.ID, Name: "Mine", Email: "clinic@example.com", Phone: "555", Price: 50000}
	theirs := models.Clinic{UserID: other.ID, Name: "Theirs", Email: "clinic@example.com", Phone: "555", Price: 50000}
	for _, c := range []*models.Clinic{&mine, &theirs} {
		if err := svc.CreateClinic(ctx, c); err != nil {
			t.Fatalf("create clinic: %v", err)
		}
	}

	if _, err := svc.TakeClinicByUIDAndUserID(ctx, user.ID, theirs.UID); !errors.Is(err, ant.ErrNotFound) {
		t.Fatalf("take another user's clinic = %v, want ant.ErrNotFound", err)
	}
	if err := svc.UpdateClinicByID(ctx, user.ID, theirs.UID, models.Clinic{Name: "Hijacked", Email: "clinic@example.com", Phone: "555", Price: 50000}); !errors.Is(err, ant.ErrNotFound) {
		t.Fatalf("update another user's clinic = %v, want ant.ErrNotFound", err)
	}
	if err := svc.DeleteClinicByID(ctx, user.ID, theirs.UID); !errors.Is(err, ant.ErrNotFound) {
		t.Fatalf("delete another user's clinic = %v, want ant.ErrNotFound", err)
	}

	found, err := svc.FindClinicsBySearchTerm(ctx, user, "")
	if err != nil || len(found) != 1 || found[0].UID != mine.UID {
		t.Fatalf("search = %v, %v, want only %q", found, err, mine.UID)
	}

	got, err := svc.TakeClinicByUIDAndUserID(ctx, other.ID, theirs.UID)
	if err != nil || got.Name != "Theirs" || got.ProfilePic != "" {
		t.Fatalf("other user's clinic = %+v, %v, want it untouched", got, err)
	}
}

func TestDeleteClinicKeepsTheRowAndHidesItFromEveryQuery(t *testing.T) {
	svc, user := newClinicServiceForTests(t)
	ctx := context.Background()

	clinic := models.Clinic{UserID: user.ID, Name: "Closing Clinic", Email: "clinic@example.com", Phone: "555", Price: 50000}
	if err := svc.CreateClinic(ctx, &clinic); err != nil {
		t.Fatalf("create clinic: %v", err)
	}
	if err := svc.DeleteClinicByID(ctx, user.ID, clinic.UID); err != nil {
		t.Fatalf("delete clinic: %v", err)
	}

	kept, err := svc.DB.Clinics.WithDeleted().Where(ant.Eq(&models.Clinics.UID, clinic.UID)).First(ctx)
	if err != nil || !kept.DeletedAt.Valid {
		t.Fatalf("stored clinic = %+v, %v, want the row kept with deleted_at set", kept, err)
	}

	if _, err := svc.TakeClinicByUIDAndUserID(ctx, user.ID, clinic.UID); !errors.Is(err, ant.ErrNotFound) {
		t.Fatalf("take deleted clinic = %v, want ant.ErrNotFound", err)
	}
	if err := svc.UpdateClinicByID(ctx, user.ID, clinic.UID, models.Clinic{Name: "Revived", Email: "clinic@example.com", Phone: "555", Price: 50000}); !errors.Is(err, ant.ErrNotFound) {
		t.Fatalf("update deleted clinic = %v, want ant.ErrNotFound", err)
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
		clinic := models.Clinic{UserID: user.ID, Name: name, Email: "clinic@example.com", Phone: "555", Price: 50000}
		if err := svc.CreateClinic(ctx, &clinic); err != nil {
			t.Fatalf("create clinic: %v", err)
		}
	}
	patient := models.Patient{UserID: user.ID, Name: "Alma Rivera", Age: 34, Phone: "5559876", Email: "alma@example.com"}
	dbtest.Insert(t, &svc.DB.Patients, &patient)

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

func execSQL(t *testing.T, db *database.Database, query string, args ...any) {
	t.Helper()

	sqlDB, err := db.SQLDB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	if _, err := sqlDB.ExecContext(context.Background(), query, args...); err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
}

func TestClinicSearchFollowsRenamesAndDeletes(t *testing.T) {
	svc, user := newClinicServiceForTests(t)
	ctx := context.Background()

	clinic := models.Clinic{UserID: user.ID, Name: "Alfa Norte", Email: "clinic@example.com", Phone: "555", Price: 50000}
	if err := svc.CreateClinic(ctx, &clinic); err != nil {
		t.Fatalf("create clinic: %v", err)
	}
	if err := svc.UpdateClinicByID(ctx, user.ID, clinic.UID, models.Clinic{Name: "Bravo Sur", Email: "clinic@example.com", Phone: "555", Price: 50000}); err != nil {
		t.Fatalf("rename clinic: %v", err)
	}

	for term, want := range map[string]int{"bravo": 1, "alfa": 0} {
		found, err := svc.FindClinicsBySearchTerm(ctx, user, term)
		if err != nil || len(found) != want {
			t.Fatalf("search %q after the rename = %v, %v, want %d", term, found, err, want)
		}
	}

	if _, err := svc.DB.Clinics.Where(ant.Eq(&models.Clinics.UID, clinic.UID)).ForceDelete(ctx); err != nil {
		t.Fatalf("remove clinic: %v", err)
	}
	if n := countSearchMatches(t, svc.DB, "bravo"); n != 0 {
		t.Fatalf("search matches for a removed clinic = %d, want 0", n)
	}
}

func countSearchMatches(t *testing.T, db *database.Database, term string) int {
	t.Helper()

	sqlDB, err := db.SQLDB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	var n int
	if err := sqlDB.QueryRowContext(context.Background(), "SELECT count(*) FROM global_fts WHERE global_fts MATCH ?", term).Scan(&n); err != nil {
		t.Fatalf("count search matches: %v", err)
	}

	return n
}

func TestUpdateClinicMovesTheSearchEntryToTheNewName(t *testing.T) {
	svc, user := newClinicServiceForTests(t)
	ctx := t.Context()
	clinic := models.Clinic{UserID: user.ID, Name: "Zacatecas", Phone: "555", Email: "clinic@example.com", Price: 500_00}
	if err := svc.CreateClinic(ctx, &clinic); err != nil {
		t.Fatalf("create clinic: %v", err)
	}
	if err := svc.UpdateClinicByID(ctx, user.ID, clinic.UID, models.Clinic{Name: "Zitacuaro", Phone: "555", Email: "clinic@example.com", Price: 500_00}); err != nil {
		t.Fatalf("update clinic: %v", err)
	}

	for term, want := range map[string]int{"Zacatecas": 0, "Zitacuaro": 1} {
		found, err := svc.FindClinicsBySearchTerm(ctx, user, term)
		if err != nil || len(found) != want {
			t.Errorf("search %q = %d clinics, %v, want %d", term, len(found), err, want)
		}
	}
}
