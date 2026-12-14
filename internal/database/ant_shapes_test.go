package database_test

import (
	"context"
	"testing"
	"time"

	"miconsul/internal/database"
	"miconsul/internal/database/dbtest"
	"miconsul/internal/models"

	"github.com/skudra-go/ant"
)

type shapesFixture struct {
	db     *database.Database
	ant    *database.AppDB
	user   models.User
	clinic models.Clinic
}

func newShapesFixture(t *testing.T) shapesFixture {
	t.Helper()

	db := dbtest.New(t)

	user := models.User{Email: "shapes@example.com", Password: "hash", Role: models.UserRoleUser}
	dbtest.Insert(t, &db.Ant.Users, &user)
	clinic := models.Clinic{UserID: user.ID, Name: "Shapes Clinic", Email: "c@example.com", Phone: "123"}
	dbtest.Insert(t, &db.Ant.Clinics, &clinic)

	return shapesFixture{db: db, ant: db.Ant, user: user, clinic: clinic}
}

func TestAntReadsEveryModelTable(t *testing.T) {
	f := newShapesFixture(t)
	ctx := context.Background()

	notification := models.Notification{Medium: models.NotificationMediumEmail, Name: "reminder", NotifiableID: "1", NotifiableType: "appointments"}
	dbtest.Insert(t, &f.ant.Notifications, &notification)
	event := models.FeedEvent{Action: string(models.EventActionCreated), FeedEventableID: "1", FeedEventableType: "appointments", OcurredAt: time.Now().UTC()}
	dbtest.Insert(t, &f.ant.FeedEvents, &event)
	asset := models.Asset{Key: "assets/shapes.png", ContentType: "image/png", OwnerType: "users", OwnerID: f.user.ID}
	dbtest.Insert(t, &f.ant.Assets, &asset)

	user, err := f.ant.Users.Where().First(ctx)
	if err != nil || user.Email != f.user.Email || user.ID != f.user.ID {
		t.Fatalf("ant user = %+v, err %v, want %q", user, err, f.user.Email)
	}
	clinic, err := f.ant.Clinics.Where().First(ctx)
	if err != nil || clinic.Name != f.clinic.Name || clinic.UserID != f.user.ID {
		t.Fatalf("ant clinic = %+v, err %v, want %q", clinic, err, f.clinic.Name)
	}
	gotNotification, err := f.ant.Notifications.Where().First(ctx)
	if err != nil || gotNotification.NotifiableID != "1" || gotNotification.NotifiableType != "appointments" {
		t.Fatalf("ant notification = %+v, err %v", gotNotification, err)
	}
	gotEvent, err := f.ant.FeedEvents.Where().First(ctx)
	if err != nil || gotEvent.FeedEventableType != "appointments" || gotEvent.OcurredAt.IsZero() {
		t.Fatalf("ant feed event = %+v, err %v", gotEvent, err)
	}
	gotAsset, err := f.ant.Assets.Where().First(ctx)
	if err != nil || gotAsset.Key != "assets/shapes.png" || gotAsset.OwnerID != f.user.ID {
		t.Fatalf("ant asset = %+v, err %v", gotAsset, err)
	}
	if _, err := f.ant.Patients.Where().Count(ctx); err != nil {
		t.Fatalf("ant count patients: %v", err)
	}
	if _, err := f.ant.Appointments.Where().Count(ctx); err != nil {
		t.Fatalf("ant count appointments: %v", err)
	}
}

func TestAntReadsAppointmentRows(t *testing.T) {
	f := newShapesFixture(t)
	ctx := context.Background()

	patient := models.Patient{UserID: f.user.ID, Name: "Alma Rivera", Age: 30, Phone: "555"}
	dbtest.Insert(t, &f.ant.Patients, &patient)
	booked := time.Date(2026, 12, 20, 15, 30, 0, 0, time.UTC)
	appointment := models.Appointment{UserID: f.user.ID, ClinicID: f.clinic.ID, PatientID: patient.ID, BookedAt: booked, Status: models.AppointmentPending}
	dbtest.Insert(t, &f.ant.Appointments, &appointment)

	p := ant.Fields[models.Appointment]()
	got, err := f.ant.Appointments.Where(ant.Eq(&p.UID, appointment.UID)).First(ctx)
	if err != nil {
		t.Fatalf("ant first appointment: %v", err)
	}
	if got.ID != appointment.ID || got.PatientID != patient.ID || got.Status != models.AppointmentPending {
		t.Fatalf("appointment = id %d patient %d status %q, want id %d patient %d status %q", got.ID, got.PatientID, got.Status, appointment.ID, patient.ID, models.AppointmentPending)
	}
	if !got.BookedAt.Equal(booked) || got.CreatedAt.IsZero() {
		t.Fatalf("times = booked %v created %v, want booked %v and a created time", got.BookedAt, got.CreatedAt, booked)
	}
}

func TestAntKeepsTheDeletedAtOfSoftDeletedRows(t *testing.T) {
	f := newShapesFixture(t)
	ctx := context.Background()

	patient := models.Patient{UserID: f.user.ID, Name: "Carla Medina", Age: 30, Phone: "557"}
	dbtest.Insert(t, &f.ant.Patients, &patient)
	sqlDB, err := f.db.SQLDB()
	if err != nil {
		t.Fatalf("open sql db: %v", err)
	}
	if _, err := sqlDB.ExecContext(ctx, "UPDATE patients SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", patient.ID); err != nil {
		t.Fatalf("soft delete patient: %v", err)
	}

	p := ant.Fields[models.Patient]()
	got, err := f.ant.Patients.WithDeleted().Where(ant.Eq(&p.UID, patient.UID)).First(ctx)
	if err != nil {
		t.Fatalf("ant first soft-deleted patient: %v", err)
	}
	if !got.DeletedAt.Valid {
		t.Fatal("ant lost the deleted_at value")
	}
}

func TestAntRunsOurFTS5Search(t *testing.T) {
	f := newShapesFixture(t)
	ctx := context.Background()

	for _, name := range []string{"Alma Rivera", "Bruno Chavez"} {
		patient := models.Patient{UserID: f.user.ID, Name: name, Age: 30, Phone: "555"}
		dbtest.Insert(t, &f.ant.Patients, &patient)
	}

	const query = `SELECT patients.* FROM patients
		INNER JOIN global_search_docs ON global_search_docs.gid = patients.uid
		INNER JOIN global_fts ON global_fts.rowid = global_search_docs.id
		WHERE patients.user_id = ? AND patients.deleted_at IS NULL AND global_fts MATCH ?
		ORDER BY bm25(global_fts, 5, 3, 2)`
	got, err := ant.Raw[models.Patient](f.ant, query, f.user.ID, `"alma" *`).All(ctx)
	if err != nil {
		t.Fatalf("ant raw fts search: %v", err)
	}
	if len(got) != 1 || got[0].Name != "Alma Rivera" {
		t.Fatalf("search returned %d rows, want only Alma Rivera: %+v", len(got), got)
	}
}
