package patient

import (
	"bytes"
	"context"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"miconsul/internal/database"
	"miconsul/internal/database/dbtest"
	"miconsul/internal/lib/appenv"
	"miconsul/internal/lib/objstore"
	"miconsul/internal/models"
	"miconsul/internal/server"

	"github.com/gofiber/fiber/v3"
	"github.com/skudra-go/ant"
)

func TestPatientServiceDBFlows(t *testing.T) {
	svc, user := newPatientServiceForTests(t)
	ctx := context.Background()

	t.Run("id guards", func(t *testing.T) {
		if _, err := svc.TakePatientByUIDAndUserID(ctx, user.ID, " "); err != ErrIDRequired {
			t.Fatalf("expected ErrIDRequired from TakePatientByUIDAndUserID, got %v", err)
		}
		if err := svc.DeletePatientByID(ctx, user.ID, " "); err != ErrIDRequired {
			t.Fatalf("expected ErrIDRequired from DeletePatientByID, got %v", err)
		}
		if err := svc.ClearPatientProfilePic(ctx, user.ID, " "); err != ErrIDRequired {
			t.Fatalf("expected ErrIDRequired from ClearPatientProfilePic, got %v", err)
		}
	})

	base := models.Patient{UserID: user.ID, Name: "Alpha", Age: 28, Phone: "111", Email: "alpha@example.com"}
	if err := svc.CreatePatient(ctx, &base); err != nil {
		t.Fatalf("create base patient: %v", err)
	}

	t.Run("take and list patients", func(t *testing.T) {
		got, err := svc.TakePatientByUIDAndUserID(ctx, user.ID, base.UID)
		if err != nil || got.UID != base.UID {
			t.Fatalf("take patient = %+v, %v, want uid %q", got, err, base.UID)
		}

		recent, err := svc.FindPatientsBySearchTerm(ctx, user, "", 10)
		if err != nil || len(recent) != 1 {
			t.Fatalf("recent patients = %v, %v, want one", recent, err)
		}
	})

	t.Run("update patient and clear profile pic", func(t *testing.T) {
		upd := models.Patient{Name: "Alpha Updated", Email: "updated@example.com", Phone: "999", Age: 30}
		if err := svc.UpdatePatientByID(ctx, user.ID, base.UID, upd); err != nil {
			t.Fatalf("update patient: %v", err)
		}
		if err := svc.UpdatePatientByID(ctx, user.ID, "missing", upd); !errors.Is(err, ant.ErrNotFound) {
			t.Fatalf("expected not found on missing update, got %v", err)
		}
		if err := svc.UpdatePatientByID(ctx, user.ID, base.UID, models.Patient{Name: "N", Phone: "1", Email: strings.Repeat("e", 255)}); err == nil {
			t.Fatalf("expected normalization error on long email")
		}

		p := models.Patients
		if _, err := svc.DB.Patients.Where(ant.Eq(&p.UID, base.UID)).Update(ctx, ant.Set(&p.ProfilePic, "avatar.png")); err != nil {
			t.Fatalf("seed profile pic: %v", err)
		}
		if err := svc.ClearPatientProfilePic(ctx, user.ID, base.UID); err != nil {
			t.Fatalf("clear profile pic: %v", err)
		}
		cleared, err := svc.TakePatientByUIDAndUserID(ctx, user.ID, base.UID)
		if err != nil || cleared.ProfilePic != "" || cleared.Name != "Alpha Updated" {
			t.Fatalf("patient after clear = %+v, %v, want the pic cleared and the name kept", cleared, err)
		}
		if err := svc.ClearPatientProfilePic(ctx, user.ID, "missing"); !errors.Is(err, ant.ErrNotFound) {
			t.Fatalf("expected not found on clear missing id, got %v", err)
		}
	})

	t.Run("delete patient", func(t *testing.T) {
		if err := svc.DeletePatientByID(ctx, user.ID, base.UID); err != nil {
			t.Fatalf("delete patient: %v", err)
		}
		if err := svc.DeletePatientByID(ctx, user.ID, base.UID); !errors.Is(err, ant.ErrNotFound) {
			t.Fatalf("expected not found on repeated delete, got %v", err)
		}
	})

	t.Run("patient exists helper branches", func(t *testing.T) {
		p := models.Patient{UserID: user.ID, Name: "Exists", Age: 20, Phone: "444", Email: "exists@example.com"}
		if err := svc.CreatePatient(ctx, &p); err != nil {
			t.Fatalf("create patient for exists helper: %v", err)
		}

		exists, err := svc.existsPatientByUIDAndUserID(ctx, user.ID, p.UID)
		if err != nil || !exists {
			t.Fatalf("exists = %v, %v, want true", exists, err)
		}
		exists, err = svc.existsPatientByUIDAndUserID(ctx, user.ID, "missing")
		if err != nil || exists {
			t.Fatalf("missing exists = %v, %v, want false", exists, err)
		}
		if _, err := svc.existsPatientByUIDAndUserID(ctx, user.ID, " "); err != ErrIDRequired {
			t.Fatalf("expected ErrIDRequired for blank patient id, got %v", err)
		}
	})

	t.Run("search fails without the global_fts table", func(t *testing.T) {
		execSQL(t, svc.DB, "DROP TABLE global_fts")
		if _, err := svc.FindPatientsBySearchTerm(ctx, user, "alpha", 10); err == nil {
			t.Fatalf("expected FTS-backed search error without global_fts table")
		}
	})
}

func TestCreatePatientSetsTheUIDAndRequiresAUserAndTheRequiredFields(t *testing.T) {
	svc, user := newPatientServiceForTests(t)
	ctx := context.Background()

	patient := models.Patient{UserID: user.ID, Name: "Norte", Age: 30, Phone: "555"}
	if err := svc.CreatePatient(ctx, &patient); err != nil {
		t.Fatalf("create patient: %v", err)
	}
	if patient.ID == 0 || patient.UID == "" {
		t.Fatalf("patient = %+v, want the id and uid set", patient)
	}

	for name, invalid := range map[string]models.Patient{
		"no user":  {Name: "Orphan", Age: 30, Phone: "555"},
		"no name":  {UserID: user.ID, Age: 30, Phone: "555"},
		"no age":   {UserID: user.ID, Name: "No Age", Age: -1, Phone: "555"},
		"no phone": {UserID: user.ID, Name: "No Phone", Age: 30},
	} {
		if err := svc.CreatePatient(ctx, &invalid); ant.KindOf(err) != ant.KindInvalid {
			t.Fatalf("create %s = %v, want a failed rule", name, err)
		}
	}

	n, err := svc.DB.Patients.Where().Count(ctx)
	if err != nil || n != 1 {
		t.Fatalf("patients stored = %d, %v, want only the valid one", n, err)
	}
}

func TestPatientQueriesStayWithinTheUsersOwnPatients(t *testing.T) {
	svc, user := newPatientServiceForTests(t)
	other := newOtherUser(t, svc)
	ctx := context.Background()

	mine := models.Patient{UserID: user.ID, Name: "Mine", Age: 30, Phone: "111"}
	theirs := models.Patient{UserID: other.ID, Name: "Theirs", Age: 30, Phone: "222"}
	for _, p := range []*models.Patient{&mine, &theirs} {
		if err := svc.CreatePatient(ctx, p); err != nil {
			t.Fatalf("create patient: %v", err)
		}
	}

	if _, err := svc.TakePatientByUIDAndUserID(ctx, user.ID, theirs.UID); !errors.Is(err, ant.ErrNotFound) {
		t.Fatalf("take another user's patient = %v, want ant.ErrNotFound", err)
	}
	if err := svc.UpdatePatientByID(ctx, user.ID, theirs.UID, models.Patient{Name: "Hijacked", Age: 30, Phone: "1"}); !errors.Is(err, ant.ErrNotFound) {
		t.Fatalf("update another user's patient = %v, want ant.ErrNotFound", err)
	}
	if err := svc.DeletePatientByID(ctx, user.ID, theirs.UID); !errors.Is(err, ant.ErrNotFound) {
		t.Fatalf("delete another user's patient = %v, want ant.ErrNotFound", err)
	}
	if err := svc.ClearPatientProfilePic(ctx, user.ID, theirs.UID); !errors.Is(err, ant.ErrNotFound) {
		t.Fatalf("clear another user's patient pic = %v, want ant.ErrNotFound", err)
	}

	found, err := svc.FindPatientsBySearchTerm(ctx, user, "", 10)
	if err != nil || len(found) != 1 || found[0].UID != mine.UID {
		t.Fatalf("list = %v, %v, want only %q", found, err, mine.UID)
	}

	got, err := svc.TakePatientByUIDAndUserID(ctx, other.ID, theirs.UID)
	if err != nil || got.Name != "Theirs" {
		t.Fatalf("other user's patient = %+v, %v, want it untouched", got, err)
	}
}

func TestDeletePatientKeepsTheRowAndHidesItFromEveryQuery(t *testing.T) {
	svc, user := newPatientServiceForTests(t)
	ctx := context.Background()

	patient := models.Patient{UserID: user.ID, Name: "Closing", Age: 30, Phone: "111"}
	if err := svc.CreatePatient(ctx, &patient); err != nil {
		t.Fatalf("create patient: %v", err)
	}
	if err := svc.DeletePatientByID(ctx, user.ID, patient.UID); err != nil {
		t.Fatalf("delete patient: %v", err)
	}

	kept, err := svc.DB.Patients.WithDeleted().Where(ant.Eq(&models.Patients.UID, patient.UID)).First(ctx)
	if err != nil || !kept.DeletedAt.Valid {
		t.Fatalf("stored patient = %+v, %v, want the row kept with deleted_at set", kept, err)
	}

	if _, err := svc.TakePatientByUIDAndUserID(ctx, user.ID, patient.UID); !errors.Is(err, ant.ErrNotFound) {
		t.Fatalf("take deleted patient = %v, want ant.ErrNotFound", err)
	}
	if err := svc.UpdatePatientByID(ctx, user.ID, patient.UID, models.Patient{Name: "Revived", Age: 30, Phone: "1"}); !errors.Is(err, ant.ErrNotFound) {
		t.Fatalf("update deleted patient = %v, want ant.ErrNotFound", err)
	}
	if err := svc.ClearPatientProfilePic(ctx, user.ID, patient.UID); !errors.Is(err, ant.ErrNotFound) {
		t.Fatalf("clear deleted patient pic = %v, want ant.ErrNotFound", err)
	}

	for _, term := range []string{"", "closing"} {
		found, err := svc.FindPatientsBySearchTerm(ctx, user, term, 10)
		if err != nil || len(found) != 0 {
			t.Fatalf("search %q = %v, %v, want no deleted patient", term, found, err)
		}
	}
}

func TestFindPatientsBySearchTermRanksMatchesLimitsAndKeepsKindsApart(t *testing.T) {
	svc, user := newPatientServiceForTests(t)
	ctx := context.Background()

	for _, name := range []string{"Alma Norte", "Zeta Alma Alma", "Bruno"} {
		patient := models.Patient{UserID: user.ID, Name: name, Age: 30, Phone: "111"}
		if err := svc.CreatePatient(ctx, &patient); err != nil {
			t.Fatalf("create patient: %v", err)
		}
	}
	clinic := models.Clinic{UserID: user.ID, Name: "Alma Clinic"}
	dbtest.Insert(t, &svc.DB.Clinics, &clinic)

	found, err := svc.FindPatientsBySearchTerm(ctx, user, "alma", 10)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	names := make([]string, 0, len(found))
	for _, p := range found {
		names = append(names, p.Name)
	}
	if !slices.Equal(names, []string{"Zeta Alma Alma", "Alma Norte"}) {
		t.Fatalf("names = %v, want the best match first and no clinic or other patient", names)
	}

	recent, err := svc.FindPatientsBySearchTerm(ctx, user, "", 10)
	if err != nil || len(recent) != 3 || recent[0].Name != "Bruno" {
		t.Fatalf("recent = %v, %v, want 3 patients newest first", recent, err)
	}

	limited, err := svc.FindPatientsBySearchTerm(ctx, user, "", 2)
	if err != nil || len(limited) != 2 {
		t.Fatalf("limited = %v, %v, want 2 patients", limited, err)
	}

	if _, err := svc.FindPatientsBySearchTerm(ctx, user, `alma" OR "bruno`, 10); err != nil {
		t.Fatalf("search with quotes: %v", err)
	}
}

func TestAttachProfilePicRollsBackTheAssetWhenThePatientIsMissingOrDeleted(t *testing.T) {
	svc, user := newPatientServiceForTests(t)

	deleted := models.Patient{UserID: user.ID, Name: "Closed", Age: 30, Phone: "111"}
	if err := svc.CreatePatient(t.Context(), &deleted); err != nil {
		t.Fatalf("seed patient: %v", err)
	}
	if err := svc.DeletePatientByID(t.Context(), user.ID, deleted.UID); err != nil {
		t.Fatalf("delete patient: %v", err)
	}

	for name, patient := range map[string]models.Patient{
		"missing": {ID: 99, UID: "missing"},
		"deleted": deleted,
	} {
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			var attachErr error

			app := fiber.New()
			app.Post("/pic", func(c fiber.Ctx) error {
				upload, _ := c.FormFile("profilePic")
				_, attachErr = svc.attachProfilePic(c.Context(), user.ID, patient, upload)
				return c.SendStatus(fiber.StatusNoContent)
			})

			body := &bytes.Buffer{}
			writer := multipart.NewWriter(body)
			part, err := writer.CreateFormFile("profilePic", "avatar.png")
			if err != nil {
				t.Fatalf("create multipart file: %v", err)
			}
			if _, err := part.Write(testPNG(t, 4, 4)); err != nil {
				t.Fatalf("write multipart file: %v", err)
			}
			if err := writer.Close(); err != nil {
				t.Fatalf("close multipart writer: %v", err)
			}
			req := httptest.NewRequest(http.MethodPost, "/pic", body)
			req.Header.Set("Content-Type", writer.FormDataContentType())
			if _, err := app.Test(req); err != nil {
				t.Fatalf("attach picture: %v", err)
			}

			if !errors.Is(attachErr, ant.ErrNotFound) {
				t.Fatalf("attachProfilePic = %v, want ant.ErrNotFound", attachErr)
			}
			assets, err := svc.DB.Assets.Where().All(t.Context())
			if err != nil || len(assets) != 0 {
				t.Fatalf("assets = %d, %v, want none after the rollback", len(assets), err)
			}
		})
	}
}

func newPatientServiceForTests(t *testing.T) (service, models.User) {
	t.Helper()

	db := dbtest.New(t)

	srv := &server.Server{
		Env: &appenv.Env{AppName: "miconsul", JWTSecret: "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"},
		DB:  db,
	}
	svc, err := NewService(srv)
	if err != nil {
		t.Fatalf("new patient service: %v", err)
	}
	useDiskStore(t, svc, t.TempDir())

	u := models.User{Email: "patient@example.com", Password: "hash", Role: models.UserRoleUser}
	dbtest.Insert(t, &db.Users, &u)

	return svc, u
}

func TestFindLastAppointmentsByPatient(t *testing.T) {
	svc, user := newPatientServiceForTests(t)
	ctx := context.Background()

	other := models.User{Email: "other@example.com", Password: "hash", Role: models.UserRoleUser}
	dbtest.Insert(t, &svc.DB.Users, &other)

	clinic := models.Clinic{UserID: user.ID, Name: "Clinic"}
	dbtest.Insert(t, &svc.DB.Clinics, &clinic)

	seen := models.Patient{UserID: user.ID, Name: "Seen", Age: 30, Phone: "111", Email: "seen@example.com"}
	unseen := models.Patient{UserID: user.ID, Name: "Unseen", Age: 30, Phone: "222", Email: "unseen@example.com"}
	for _, p := range []*models.Patient{&seen, &unseen} {
		if err := svc.CreatePatient(ctx, p); err != nil {
			t.Fatalf("create patient %s: %v", p.Name, err)
		}
	}

	last := time.Date(2026, 10, 20, 16, 30, 0, 0, time.UTC)
	appointments := []models.Appointment{
		{UserID: user.ID, PatientID: seen.ID, BookedAt: last.AddDate(0, -1, 0), Status: models.AppointmentDone},
		{UserID: user.ID, PatientID: seen.ID, BookedAt: last, Status: models.AppointmentDone},
		{UserID: user.ID, PatientID: seen.ID, BookedAt: last.AddDate(0, 0, 1), Status: models.AppointmentPending},
		{UserID: user.ID, PatientID: seen.ID, BookedAt: last.AddDate(0, 0, 2), Status: models.AppointmentConfirmed},
		{UserID: user.ID, PatientID: seen.ID, BookedAt: last.AddDate(0, 0, 3), Status: models.AppointmentInProgress},
		{UserID: user.ID, PatientID: seen.ID, BookedAt: last.AddDate(0, 0, 4), Status: models.AppointmentCanceled},
		{UserID: other.ID, PatientID: seen.ID, BookedAt: last.AddDate(0, 0, 5), Status: models.AppointmentDone},
		{UserID: user.ID, PatientID: unseen.ID, BookedAt: last, Status: models.AppointmentPending},
		{UserID: user.ID, PatientID: seen.ID, BookedAt: last.AddDate(0, 0, 6), Status: models.AppointmentDone},
	}
	for i := range appointments {
		appointments[i].ClinicID = clinic.ID
		dbtest.Insert(t, &svc.DB.Appointments, &appointments[i])
	}
	deletedUID := appointments[len(appointments)-1].UID
	execSQL(t, svc.DB, "UPDATE appointments SET deleted_at = CURRENT_TIMESTAMP WHERE uid = ?", deletedUID)

	got, err := svc.FindLastAppointmentsByPatient(ctx, user.ID, []models.Patient{seen, unseen})
	if err != nil {
		t.Fatalf("find last appointments: %v", err)
	}

	if len(got) != 1 {
		t.Fatalf("expected only the seen patient, got %v", got)
	}
	if !got[seen.ID].Equal(last) {
		t.Fatalf("expected last done appointment %v, got %v", last, got[seen.ID])
	}

	empty, err := svc.FindLastAppointmentsByPatient(ctx, user.ID, nil)
	if err != nil || len(empty) != 0 {
		t.Fatalf("expected empty result for no patients, got %v, %v", empty, err)
	}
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

func TestPatientSearchFollowsRenamesAndDeletes(t *testing.T) {
	svc, user := newPatientServiceForTests(t)
	ctx := context.Background()

	patient := models.Patient{UserID: user.ID, Name: "Alfa Rivera", Age: 30, Phone: "111"}
	if err := svc.CreatePatient(ctx, &patient); err != nil {
		t.Fatalf("create patient: %v", err)
	}
	if err := svc.UpdatePatientByID(ctx, user.ID, patient.UID, models.Patient{Name: "Bravo Soto", Age: 30, Phone: "111"}); err != nil {
		t.Fatalf("rename patient: %v", err)
	}

	for term, want := range map[string]int{"bravo": 1, "alfa": 0} {
		found, err := svc.FindPatientsBySearchTerm(ctx, user, term, 10)
		if err != nil || len(found) != want {
			t.Fatalf("search %q after the rename = %v, %v, want %d", term, found, err, want)
		}
	}

	if _, err := svc.DB.Patients.Where(ant.Eq(&models.Patients.UID, patient.UID)).ForceDelete(ctx); err != nil {
		t.Fatalf("remove patient: %v", err)
	}
	sqlDB, err := svc.DB.SQLDB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	var matches int
	if err := sqlDB.QueryRowContext(ctx, "SELECT count(*) FROM global_fts WHERE global_fts MATCH ?", "bravo").Scan(&matches); err != nil {
		t.Fatalf("count search matches: %v", err)
	}
	if matches != 0 {
		t.Fatalf("search matches for a removed patient = %d, want 0", matches)
	}
}

func TestAttachProfilePicReturnsAFailedWriteAndRollsBack(t *testing.T) {
	for name, trigger := range map[string]string{
		"asset insert":   "CREATE TRIGGER fail_write BEFORE INSERT ON assets BEGIN SELECT RAISE(ABORT, 'write failed'); END",
		"patient update": "CREATE TRIGGER fail_write BEFORE UPDATE OF profile_pic ON patients BEGIN SELECT RAISE(ABORT, 'write failed'); END",
	} {
		t.Run(name, func(t *testing.T) {
			svc, user := newPatientServiceForTests(t)
			t.Chdir(t.TempDir())
			objects := t.TempDir()
			useDiskStore(t, svc, objects)
			patient := models.Patient{UserID: user.ID, Name: "Seed", Age: 30, Phone: "111", ProfilePic: "old.png"}
			if err := svc.CreatePatient(t.Context(), &patient); err != nil {
				t.Fatalf("seed patient: %v", err)
			}
			execSQL(t, svc.DB, trigger)

			var got string
			var attachErr error
			app := fiber.New()
			app.Post("/pic", func(c fiber.Ctx) error {
				upload, _ := c.FormFile("profilePic")
				got, attachErr = svc.attachProfilePic(c.Context(), user.ID, patient, upload)
				return c.SendStatus(fiber.StatusNoContent)
			})
			body := &bytes.Buffer{}
			writer := multipart.NewWriter(body)
			part, err := writer.CreateFormFile("profilePic", "avatar.png")
			if err != nil {
				t.Fatalf("create multipart file: %v", err)
			}
			if _, err := part.Write(testPNG(t, 4, 4)); err != nil {
				t.Fatalf("write multipart file: %v", err)
			}
			if err := writer.Close(); err != nil {
				t.Fatalf("close multipart writer: %v", err)
			}
			req := httptest.NewRequest(http.MethodPost, "/pic", body)
			req.Header.Set("Content-Type", writer.FormDataContentType())
			if _, err := app.Test(req); err != nil {
				t.Fatalf("attach picture: %v", err)
			}

			if attachErr == nil || !strings.Contains(attachErr.Error(), "write failed") || got != "old.png" {
				t.Fatalf("attachProfilePic = %q, %v, want the old picture and the write error", got, attachErr)
			}
			assets, err := svc.DB.Assets.Where().All(t.Context())
			if err != nil || len(assets) != 0 {
				t.Fatalf("assets = %d, %v, want none after the rollback", len(assets), err)
			}
			files, err := filepath.Glob(filepath.Join(objects, "patients", "*.png"))
			if err != nil || len(files) != 0 {
				t.Fatalf("uploaded objects = %v, %v, want none after the rollback", files, err)
			}
		})
	}
}

func TestUpdatePatientMovesTheSearchEntryToTheNewName(t *testing.T) {
	svc, user := newPatientServiceForTests(t)
	ctx := t.Context()
	patient := models.Patient{UserID: user.ID, Name: "Zacarias Viejo", Phone: "555", Age: 30}
	if err := svc.CreatePatient(ctx, &patient); err != nil {
		t.Fatalf("create patient: %v", err)
	}
	if err := svc.UpdatePatientByID(ctx, user.ID, patient.UID, models.Patient{Name: "Zenobia Nueva", Phone: "555", Age: 30}); err != nil {
		t.Fatalf("update patient: %v", err)
	}

	for term, want := range map[string]int{"Zacarias": 0, "Zenobia": 1} {
		found, err := svc.FindPatientsBySearchTerm(ctx, user, term, 10)
		if err != nil || len(found) != want {
			t.Errorf("search %q = %d patients, %v, want %d", term, len(found), err, want)
		}
	}
}
