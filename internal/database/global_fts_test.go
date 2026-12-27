package database

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"miconsul/internal/lib/appenv"
	"miconsul/internal/models"

	"github.com/pressly/goose/v3"
	"github.com/skudra-go/ant"
	lognoop "go.opentelemetry.io/otel/log/noop"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

func TestGlobalFTSKeepsPatientsAndClinicsApart(t *testing.T) {
	adb := newMigratedDB(t)
	sqlDB, err := adb.SQLDB()
	if err != nil {
		t.Fatalf("resolve sql db: %v", err)
	}

	user := models.User{UID: models.NewUID(), Email: "doc@example.com", Role: models.UserRoleUser}
	if err := adb.Users.Insert(t.Context(), &user); err != nil {
		t.Fatalf("create user: %v", err)
	}

	clinic := models.Clinic{UID: models.NewUID(), UserID: user.ID, Name: "Clinica Norte", Phone: "5550001", Email: "clinic@example.com", Price: 50000}
	if err := adb.Clinics.Insert(t.Context(), &clinic); err != nil {
		t.Fatalf("create clinic: %v", err)
	}

	patient := models.Patient{UID: models.NewUID(), UserID: user.ID, Name: "Alma Rivera", Age: 34, Phone: "5559876", Email: "alma@example.com", FamilyHistory: "diabetes"}
	if err := adb.Patients.Insert(t.Context(), &patient); err != nil {
		t.Fatalf("create patient: %v", err)
	}

	if clinic.ID != patient.ID {
		t.Fatalf("expected clinic and patient to share id, got %d and %d", clinic.ID, patient.ID)
	}

	t.Run("clinic search skips a patient with the same id", func(t *testing.T) {
		if got := searchClinicUIDs(t, adb, "alma"); len(got) != 0 {
			t.Fatalf("expected no clinics for a patient name, got %v", got)
		}
		if got := searchPatientUIDs(t, adb, "alma"); !slices.Equal(got, []string{patient.UID}) {
			t.Fatalf("expected patient %q, got %v", patient.UID, got)
		}
	})

	t.Run("family history prefix matches", func(t *testing.T) {
		if got := searchPatientUIDs(t, adb, "diab"); !slices.Equal(got, []string{patient.UID}) {
			t.Fatalf("expected patient %q, got %v", patient.UID, got)
		}
	})

	t.Run("empty email keeps phone searchable", func(t *testing.T) {
		if _, err := sqlDB.ExecContext(t.Context(), "UPDATE patients SET email = '' WHERE id = ?", patient.ID); err != nil {
			t.Fatalf("clear patient email: %v", err)
		}
		if got := searchPatientUIDs(t, adb, patient.Phone); !slices.Equal(got, []string{patient.UID}) {
			t.Fatalf("expected patient %q, got %v", patient.UID, got)
		}
	})

	t.Run("uid is not searchable", func(t *testing.T) {
		if got := searchPatientUIDs(t, adb, patient.UID); len(got) != 0 {
			t.Fatalf("expected no patients for a uid, got %v", got)
		}
	})

	t.Run("quotes in the term are literal", func(t *testing.T) {
		if got := searchPatientUIDs(t, adb, `alma"`); !slices.Equal(got, []string{patient.UID}) {
			t.Fatalf("expected patient %q, got %v", patient.UID, got)
		}
	})

	t.Run("editing and deleting a clinic keeps the patient searchable", func(t *testing.T) {
		c := models.Clinics
		if _, err := adb.Clinics.Where(ant.Eq(&c.ID, clinic.ID)).Update(t.Context(), ant.Set(&c.Name, "Clinica Sur")); err != nil {
			t.Fatalf("update clinic: %v", err)
		}
		if got := searchClinicUIDs(t, adb, "sur"); !slices.Equal(got, []string{clinic.UID}) {
			t.Fatalf("expected renamed clinic %q, got %v", clinic.UID, got)
		}
		if got := searchClinicUIDs(t, adb, "norte"); len(got) != 0 {
			t.Fatalf("expected old clinic name to be gone, got %v", got)
		}

		if _, err := sqlDB.ExecContext(t.Context(), "DELETE FROM clinics WHERE id = ?", clinic.ID); err != nil {
			t.Fatalf("delete clinic: %v", err)
		}
		if got := searchClinicUIDs(t, adb, "sur"); len(got) != 0 {
			t.Fatalf("expected deleted clinic to be gone, got %v", got)
		}
		if got := searchPatientUIDs(t, adb, "alma"); !slices.Equal(got, []string{patient.UID}) {
			t.Fatalf("expected patient %q, got %v", patient.UID, got)
		}
	})

	t.Run("best match comes first", func(t *testing.T) {
		byEmail := models.Patient{UID: models.NewUID(), UserID: user.ID, Name: "Bruno Chavez", Email: "orozco@example.com", Phone: "555", Age: 30}
		if err := adb.Patients.Insert(t.Context(), &byEmail); err != nil {
			t.Fatalf("create patient matched by email: %v", err)
		}
		byName := models.Patient{UID: models.NewUID(), UserID: user.ID, Name: "Orozco Medina", Email: "medina@example.com", Phone: "555", Age: 30}
		if err := adb.Patients.Insert(t.Context(), &byName); err != nil {
			t.Fatalf("create patient matched by name: %v", err)
		}

		if got := searchPatientUIDs(t, adb, "orozco"); !slices.Equal(got, []string{byName.UID, byEmail.UID}) {
			t.Fatalf("expected the name match before the email match %v, got %v", []string{byName.UID, byEmail.UID}, got)
		}
	})

	t.Run("index matches its content table", func(t *testing.T) {
		if _, err := sqlDB.ExecContext(t.Context(), "INSERT INTO global_fts (global_fts, rank) VALUES ('integrity-check', 1)"); err != nil {
			t.Fatalf("global_fts integrity check: %v", err)
		}
	})
}

func TestGlobalSearchDocsMigrationRollsBack(t *testing.T) {
	adb := newMigratedDB(t)

	sqlDB, err := adb.SQLDB()
	if err != nil {
		t.Fatalf("resolve sql db: %v", err)
	}

	if err := goose.DownTo(sqlDB, ".", 20261024000000); err != nil {
		t.Fatalf("migrate down: %v", err)
	}

	var tables int
	if err := sqlDB.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM sqlite_master WHERE name = 'global_search_docs'").Scan(&tables); err != nil {
		t.Fatalf("count global_search_docs: %v", err)
	}
	if tables != 0 {
		t.Fatalf("expected global_search_docs to be dropped, got %d", tables)
	}

	var gidColumns int
	if err := sqlDB.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM pragma_table_info('global_fts') WHERE name = 'gid'").Scan(&gidColumns); err != nil {
		t.Fatalf("read global_fts columns: %v", err)
	}
	if gidColumns != 1 {
		t.Fatalf("expected the old global_fts with a gid column, got %d", gidColumns)
	}

	if err := goose.Up(sqlDB, "."); err != nil {
		t.Fatalf("migrate up again: %v", err)
	}
}

func newMigratedDB(t *testing.T) *Database {
	t.Helper()

	db, err := New(&appenv.Env{DBPath: filepath.Join(t.TempDir(), "fts.sqlite")}, lognoop.NewLoggerProvider(), tracenoop.NewTracerProvider(), metricnoop.NewMeterProvider(), nil)
	if err != nil {
		t.Fatalf("new database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	if err := ApplyMigrationsSilent(db); err != nil {
		if strings.Contains(err.Error(), "no such module: fts5") {
			t.Skip("sqlite fts5 extension is not available in this environment")
		}
		t.Fatalf("apply migrations: %v", err)
	}

	return db
}

func searchPatientUIDs(t *testing.T, db *Database, term string) []string {
	t.Helper()

	p := models.Patients
	rows, err := p.SearchByTerm(db.Patients.Query(), term).All(t.Context())
	if err != nil {
		t.Fatalf("search patients for %q: %v", term, err)
	}

	uids := make([]string, 0, len(rows))
	for _, row := range rows {
		uids = append(uids, row.UID)
	}

	return uids
}

func searchClinicUIDs(t *testing.T, db *Database, term string) []string {
	t.Helper()

	c := models.Clinics
	rows, err := c.SearchByTerm(db.Clinics.Query(), term).All(t.Context())
	if err != nil {
		t.Fatalf("search clinics for %q: %v", term, err)
	}

	uids := make([]string, 0, len(rows))
	for _, row := range rows {
		uids = append(uids, row.UID)
	}

	return uids
}
