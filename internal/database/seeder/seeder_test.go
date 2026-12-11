package seeder

import (
	"math/rand"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"miconsul/internal/database"
	"miconsul/internal/lib/appenv"
	"miconsul/internal/models"

	lognoop "go.opentelemetry.io/otel/log/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"gorm.io/gorm"
)

func TestRunSeedsBaselineAndIsIdempotent(t *testing.T) {
	db := newSeederDB(t)

	first, err := Run(t.Context(), db, Options{})
	if err != nil {
		t.Fatalf("first baseline run failed: %v", err)
	}
	if first.UsersCreated != 1 || first.ClinicsCreated != 1 || first.PatientsCreated != 3 || first.AppointmentsCreated != 3 || first.FeedEventsCreated != 6 {
		t.Fatalf("unexpected baseline result on first run: %#v", first)
	}

	second, err := Run(t.Context(), db, Options{})
	if err != nil {
		t.Fatalf("second baseline run failed: %v", err)
	}
	if second.UsersCreated != 0 || second.ClinicsCreated != 0 || second.PatientsCreated != 0 || second.AppointmentsCreated != 0 {
		t.Fatalf("expected idempotent baseline second run for non-feed entities, got %#v", second)
	}
	if second.FeedEventsCreated != 6 {
		t.Fatalf("expected 6 feed events regenerated on second run, got %d", second.FeedEventsCreated)
	}
}

func TestRunWithOwnerOptionsBranches(t *testing.T) {
	db := newSeederDB(t)

	_, err := Run(t.Context(), db, Options{Baseline: false, OwnerEmail: "missing-owner@example.com", EnsureOwner: false})
	if err == nil || !strings.Contains(err.Error(), "owner user not found") {
		t.Fatalf("expected owner missing error, got %v", err)
	}

	result, err := Run(t.Context(), db, Options{Baseline: false, RandomizedBulk: true, OwnerEmail: "owner@example.com", EnsureOwner: true})
	if err != nil {
		t.Fatalf("ensure owner run failed: %v", err)
	}
	if result.UsersCreated != 1 || result.ClinicsCreated != 0 || result.PatientsCreated != 0 || result.AppointmentsCreated != 0 {
		t.Fatalf("unexpected ensure owner result: %#v", result)
	}

	second, err := Run(t.Context(), db, Options{Baseline: false, RandomizedBulk: true, OwnerEmail: "owner@example.com", EnsureOwner: true})
	if err != nil {
		t.Fatalf("second ensure owner run failed: %v", err)
	}
	if second.TotalCreated() != 0 {
		t.Fatalf("expected existing owner run to create nothing, got %#v", second)
	}
}

func TestRunWithRandomizedBulk(t *testing.T) {
	db := newSeederDB(t)

	result, err := Run(t.Context(), db, Options{
		Baseline:         false,
		RandomizedBulk:   true,
		BulkUsers:        2,
		BulkClinics:      2,
		BulkPatients:     2,
		BulkAppointments: 3,
	})
	if err != nil {
		t.Fatalf("bulk run failed: %v", err)
	}

	if result.UsersCreated != 3 {
		t.Fatalf("expected 3 users created (1 admin owner + 2 bulk users), got %d", result.UsersCreated)
	}
	if result.ClinicsCreated != 2 || result.PatientsCreated != 2 || result.AppointmentsCreated != 3 || result.FeedEventsCreated != 6 {
		t.Fatalf("unexpected bulk result: %#v", result)
	}
}

func TestRunWithBaselineAndLargeBulk(t *testing.T) {
	db := newSeederDB(t)

	result, err := Run(t.Context(), db, Options{
		Baseline:         true,
		RandomizedBulk:   true,
		BulkUsers:        200,
		BulkClinics:      200,
		BulkPatients:     200,
		BulkAppointments: 200,
	})
	if err != nil {
		t.Fatalf("baseline + large bulk run failed: %v", err)
	}

	if result.UsersCreated != 201 || result.ClinicsCreated != 201 || result.PatientsCreated != 203 || result.AppointmentsCreated != 203 {
		t.Fatalf("unexpected baseline + large bulk result: %#v", result)
	}
	if result.FeedEventsCreated != 45 {
		t.Fatalf("expected 45 feed events (first 20 appointments, 1-3 each), got %d", result.FeedEventsCreated)
	}

	assertBaselineClinicExists(t, db.GormDB())
	assertBaselinePatientsExist(t, db.GormDB())
	assertBaselineAppointmentsExist(t, db.GormDB())
}

func TestCreateBulkAppointmentsGuards(t *testing.T) {
	db := newSeederDB(t)
	owner := models.User{Email: "owner-guard@example.com", Password: "hash", Role: models.UserRoleUser}
	if err := db.GormDB().WithContext(t.Context()).Create(&owner).Error; err != nil {
		t.Fatalf("create owner user: %v", err)
	}

	created, err := createBulkAppointments(t.Context(), db, owner, nil, 1, nil, nil, 5)
	if err != nil {
		t.Fatalf("expected guard return without error: %v", err)
	}
	if created != 0 {
		t.Fatalf("expected no appointments when clinics/patients missing, got %d", created)
	}

	created, err = createBulkAppointments(t.Context(), db, owner, nil, 1, []models.Clinic{{ID: 1, UID: "cln"}}, []models.Patient{{ID: 1, UID: "pat"}}, 0)
	if err != nil {
		t.Fatalf("expected count guard return without error: %v", err)
	}
	if created != 0 {
		t.Fatalf("expected zero create count on zero requested count, got %d", created)
	}
}

func newSeederDB(t *testing.T) *database.Database {
	t.Helper()

	db, err := database.New(&appenv.Env{DBPath: filepath.Join(t.TempDir(), "seeder.sqlite")}, lognoop.NewLoggerProvider(), tracenoop.NewTracerProvider(), nil)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	if err := database.ApplyMigrationsSilent(db); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	return db
}

func assertBaselineClinicExists(t *testing.T, db *gorm.DB) {
	t.Helper()

	clinic := models.Clinic{}
	if err := db.WithContext(t.Context()).Where("ext_id = ?", baselineClinicExtID).Take(&clinic).Error; err != nil {
		t.Fatalf("expected baseline clinic %q to exist: %v", baselineClinicExtID, err)
	}
}

func assertBaselinePatientsExist(t *testing.T, db *gorm.DB) {
	t.Helper()

	for _, extID := range baselinePatientExtIDs {
		patient := models.Patient{}
		if err := db.WithContext(t.Context()).Where("ext_id = ?", extID).Take(&patient).Error; err != nil {
			t.Fatalf("expected baseline patient %q to exist: %v", extID, err)
		}
	}
}

func assertBaselineAppointmentsExist(t *testing.T, db *gorm.DB) {
	t.Helper()

	for _, extID := range baselineAppointmentExtIDs {
		appointment := models.Appointment{}
		if err := db.WithContext(t.Context()).Where("ext_id = ?", extID).Take(&appointment).Error; err != nil {
			t.Fatalf("expected baseline appointment %q to exist: %v", extID, err)
		}
	}
}

func TestCreateBulkPastAppointments(t *testing.T) {
	db := newSeederDB(t)
	owner := models.User{Email: "owner-past@example.com", Password: "hash", Role: models.UserRoleUser}
	if err := db.GormDB().WithContext(t.Context()).Create(&owner).Error; err != nil {
		t.Fatalf("create owner user: %v", err)
	}
	clinic := models.Clinic{UserID: owner.ID, Name: "Past Clinic"}
	patient := models.Patient{UserID: owner.ID, Name: "Past Patient", Age: 30, Phone: "555", Email: "past@example.com"}
	if err := db.WithContext(t.Context()).Create(&clinic).Error; err != nil {
		t.Fatalf("create clinic: %v", err)
	}
	if err := db.WithContext(t.Context()).Create(&patient).Error; err != nil {
		t.Fatalf("create patient: %v", err)
	}

	mx, err := time.LoadLocation(models.DefaultTimezone)
	if err != nil {
		t.Fatalf("load %s: %v", models.DefaultTimezone, err)
	}
	now := time.Date(2026, time.March, 15, 12, 0, 0, 0, mx)
	rng := rand.New(rand.NewSource(1))

	created, err := createBulkPastAppointments(t.Context(), db, owner, rng, 1, []models.Clinic{clinic}, []models.Patient{patient}, 200, 2, now)
	if err != nil {
		t.Fatalf("create past appointments: %v", err)
	}
	if created != 200 {
		t.Fatalf("created = %d, want 200", created)
	}

	var appointments []models.Appointment
	if err := db.WithContext(t.Context()).Where("user_id = ?", owner.ID).Find(&appointments).Error; err != nil {
		t.Fatalf("load appointments: %v", err)
	}

	start := time.Date(2026, time.February, 1, 0, 0, 0, 0, mx)
	end := now.Add(-time.Hour)
	done := 0
	for _, a := range appointments {
		if a.BookedAt.Before(start) || !a.BookedAt.Before(end) {
			t.Errorf("booked at %s, want between %s and %s", a.BookedAt.In(mx), start, end)
		}
		if a.Price < 30000 || a.Price > 200000 {
			t.Errorf("price = %d cents, want $300 to $2,000", a.Price)
		}
		if a.Status == models.AppointmentDone {
			done++
		}
	}
	if done < 140 {
		t.Errorf("done = %d of 200, want most of them done", done)
	}
}

func TestRunWithBulkAboveTheSQLiteVariableLimit(t *testing.T) {
	db := newSeederDB(t)

	result, err := Run(t.Context(), db, Options{
		Baseline:         false,
		RandomizedBulk:   true,
		BulkUsers:        10,
		BulkClinics:      10,
		BulkPatients:     3000,
		BulkAppointments: 3000,
	})
	if err != nil {
		t.Fatalf("bulk run above the variable limit failed: %v", err)
	}
	if result.PatientsCreated != 3000 || result.AppointmentsCreated != 3000 {
		t.Fatalf("unexpected bulk result: %#v", result)
	}
}

func TestBulkRowsHaveUIDsAndReferenceInsertedRows(t *testing.T) {
	db := newSeederDB(t)

	result, err := Run(t.Context(), db, Options{
		Baseline:             false,
		RandomizedBulk:       true,
		BulkUsers:            3,
		BulkClinics:          3,
		BulkPatients:         5,
		BulkAppointments:     7,
		BulkPastAppointments: 9,
		BulkPastMonths:       3,
	})
	if err != nil {
		t.Fatalf("bulk run failed: %v", err)
	}
	if result.AppointmentsCreated != 16 {
		t.Fatalf("expected 16 appointments (7 upcoming + 9 past), got %d", result.AppointmentsCreated)
	}

	for _, table := range []string{"users", "clinics", "patients", "appointments"} {
		total := countRows(t, db, table, "")
		blank := countRows(t, db, table, "uid = ''")
		distinct := countDistinctUIDs(t, db, table)
		if blank != 0 || distinct != total {
			t.Fatalf("%s: %d rows, %d blank uids, %d distinct uids", table, total, blank, distinct)
		}
	}

	orphanClinics := countRows(t, db, "appointments", "clinic_id NOT IN (SELECT id FROM clinics)")
	orphanPatients := countRows(t, db, "appointments", "patient_id NOT IN (SELECT id FROM patients)")
	if orphanClinics != 0 || orphanPatients != 0 {
		t.Fatalf("appointments pointing at missing rows: %d clinics, %d patients", orphanClinics, orphanPatients)
	}

	priced := countRows(t, db, "appointments", "price > 0")
	if priced == 0 {
		t.Fatal("expected the past appointments to carry a price")
	}
}

func countRows(t *testing.T, db *database.Database, table, where string) int64 {
	t.Helper()

	var n int64
	query := db.GormDB().Table(table)
	if where != "" {
		query = query.Where(where)
	}
	if err := query.Count(&n).Error; err != nil {
		t.Fatalf("count %s: %v", table, err)
	}

	return n
}

func countDistinctUIDs(t *testing.T, db *database.Database, table string) int64 {
	t.Helper()

	var n int64
	if err := db.GormDB().Table(table).Distinct("uid").Count(&n).Error; err != nil {
		t.Fatalf("count distinct uids in %s: %v", table, err)
	}

	return n
}
