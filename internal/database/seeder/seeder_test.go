package seeder

import (
	"math/rand"
	"strings"
	"testing"
	"time"

	"miconsul/internal/database"
	"miconsul/internal/database/dbtest"
	"miconsul/internal/models"

	"github.com/skudra-go/ant"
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

func TestSeedFeedEventsReplacesEventsOfSoftDeletedAppointments(t *testing.T) {
	db := newSeederDB(t)
	if _, err := Run(t.Context(), db, Options{}); err != nil {
		t.Fatalf("first baseline run failed: %v", err)
	}

	f := models.FeedEvents
	appt, err := db.Appointments.First(t.Context())
	if err != nil {
		t.Fatalf("take appointment: %v", err)
	}
	if _, err := db.Appointments.Where(ant.Eq(&models.Appointments.ID, appt.ID)).Delete(t.Context()); err != nil {
		t.Fatalf("soft delete appointment: %v", err)
	}

	owner, err := db.Users.First(t.Context())
	if err != nil {
		t.Fatalf("take owner: %v", err)
	}
	if _, err := seedFeedEvents(t.Context(), db, *owner); err != nil {
		t.Fatalf("seed feed events: %v", err)
	}

	stale, err := db.FeedEvents.Where(ant.Eq(&f.FeedEventableType, "appointments"), ant.Eq(&f.FeedEventableID, appt.UID)).Count(t.Context())
	if err != nil {
		t.Fatalf("count feed events: %v", err)
	}
	if stale != 0 {
		t.Fatalf("feed events of the soft-deleted appointment = %d, want 0", stale)
	}
}

func TestSeedFeedEventsKeepsOtherUsersEvents(t *testing.T) {
	db := newSeederDB(t)
	if _, err := Run(t.Context(), db, Options{}); err != nil {
		t.Fatalf("baseline run failed: %v", err)
	}
	owner, err := db.Users.First(t.Context())
	if err != nil {
		t.Fatalf("take owner: %v", err)
	}

	other := models.User{Email: "other-feed@example.com", Password: "hash", Role: models.UserRoleUser}
	dbtest.Insert(t, &db.Users, &other)
	theirs := models.Appointment{UserID: other.ID, ClinicID: 1, PatientID: 1, BookedAt: time.Now(), Token: "tok_other_feed"}
	dbtest.Insert(t, &db.Appointments, &theirs)
	dbtest.Insert(t, &db.FeedEvents, &models.FeedEvent{
		Name:              "created",
		SubjectID:         other.UID,
		SubjectType:       "users",
		Target:            "Appointment",
		TargetID:          theirs.UID,
		FeedEventableID:   theirs.UID,
		FeedEventableType: "appointments",
		OcurredAt:         time.Now(),
	})

	if _, err := seedFeedEvents(t.Context(), db, *owner); err != nil {
		t.Fatalf("seed feed events: %v", err)
	}

	kept, err := db.FeedEvents.Where(ant.Eq(&models.FeedEvents.FeedEventableID, theirs.UID)).Count(t.Context())
	if err != nil || kept != 1 {
		t.Fatalf("other user's feed events = %d, %v, want 1 kept", kept, err)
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

	assertBaselineClinicExists(t, db)
	assertBaselinePatientsExist(t, db)
	assertBaselineAppointmentsExist(t, db)
}

func TestCreateBulkAppointmentsGuards(t *testing.T) {
	db := newSeederDB(t)
	owner := models.User{Email: "owner-guard@example.com", Password: "hash", Role: models.UserRoleUser}
	dbtest.Insert(t, &db.Users, &owner)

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

	db := dbtest.New(t)

	return db
}

func assertBaselineClinicExists(t *testing.T, db *database.Database) {
	t.Helper()

	if _, err := db.Clinics.Where(ant.Eq(&models.Clinics.ExtID, baselineClinicExtID)).First(t.Context()); err != nil {
		t.Fatalf("expected baseline clinic %q to exist: %v", baselineClinicExtID, err)
	}
}

func assertBaselinePatientsExist(t *testing.T, db *database.Database) {
	t.Helper()

	for _, extID := range baselinePatientExtIDs {
		if _, err := db.Patients.Where(ant.Eq(&models.Patients.ExtID, extID)).First(t.Context()); err != nil {
			t.Fatalf("expected baseline patient %q to exist: %v", extID, err)
		}
	}
}

func assertBaselineAppointmentsExist(t *testing.T, db *database.Database) {
	t.Helper()

	for _, extID := range baselineAppointmentExtIDs {
		if _, err := db.Appointments.Where(ant.Eq(&models.Appointments.ExtID, extID)).First(t.Context()); err != nil {
			t.Fatalf("expected baseline appointment %q to exist: %v", extID, err)
		}
	}
}

func TestCreateBulkPastAppointments(t *testing.T) {
	db := newSeederDB(t)
	owner := models.User{Email: "owner-past@example.com", Password: "hash", Role: models.UserRoleUser}
	dbtest.Insert(t, &db.Users, &owner)
	clinic := models.Clinic{UserID: owner.ID, Name: "Past Clinic"}
	patient := models.Patient{UserID: owner.ID, Name: "Past Patient", Age: 30, Phone: "555", Email: "past@example.com"}
	dbtest.Insert(t, &db.Clinics, &clinic)
	dbtest.Insert(t, &db.Patients, &patient)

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

	rows, err := db.Appointments.Where(ant.Eq(&models.Appointments.UserID, owner.ID)).All(t.Context())
	if err != nil {
		t.Fatalf("load appointments: %v", err)
	}
	appointments := make([]models.Appointment, 0, len(rows))
	for _, row := range rows {
		appointments = append(appointments, *row)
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

	query := "SELECT COUNT(*) FROM " + table
	if where != "" {
		query += " WHERE " + where
	}

	return scanCount(t, db, query)
}

func countDistinctUIDs(t *testing.T, db *database.Database, table string) int64 {
	t.Helper()

	return scanCount(t, db, "SELECT COUNT(DISTINCT uid) FROM "+table)
}

func scanCount(t *testing.T, db *database.Database, query string) int64 {
	t.Helper()

	sqlDB, err := db.SQLDB()
	if err != nil {
		t.Fatalf("open sql db: %v", err)
	}

	var n int64
	if err := sqlDB.QueryRowContext(t.Context(), query).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}

	return n
}
