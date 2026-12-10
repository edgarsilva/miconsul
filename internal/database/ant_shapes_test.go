package database_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"miconsul/internal/database"
	"miconsul/internal/lib/appenv"
	"miconsul/internal/models"

	"github.com/skudra-go/ant"
	"github.com/skudra-go/ant/dialect/sqlite"
	lognoop "go.opentelemetry.io/otel/log/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"gorm.io/gorm"
)

type shapesDB struct {
	ant.Context
	Users         ant.Table[models.User]
	Clinics       ant.Table[models.Clinic]
	Patients      ant.Table[models.Patient]
	Appointments  ant.Table[models.Appointment]
	Notifications ant.Table[models.Notification]
	FeedEvents    ant.Table[models.FeedEvent]
	Assets        ant.Table[models.Asset]
}

type shapesFixture struct {
	gorm   *gorm.DB
	ant    *shapesDB
	user   models.User
	clinic models.Clinic
}

func newShapesFixture(t *testing.T) shapesFixture {
	t.Helper()

	path := filepath.Join(t.TempDir(), "shapes.sqlite")
	db, err := database.New(&appenv.Env{DBPath: path}, lognoop.NewLoggerProvider(), tracenoop.NewTracerProvider(), nil)
	if err != nil {
		t.Fatalf("open gorm database: %v", err)
	}
	if err := database.ApplyMigrationsSilent(db); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	sqlDB, err := db.GormDB().DB()
	if err != nil {
		t.Fatalf("take the sql pool: %v", err)
	}
	a, err := ant.Wrap[shapesDB](sqlite.Dialect, sqlDB)
	if err != nil {
		t.Fatalf("wrap every model with ant: %v", err)
	}

	user := models.User{Email: "shapes@example.com", Password: "hash", Role: models.UserRoleUser}
	if err := db.GormDB().Create(&user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	clinic := models.Clinic{UserID: user.ID, Name: "Shapes Clinic", Email: "c@example.com", Phone: "123"}
	if err := db.GormDB().Create(&clinic).Error; err != nil {
		t.Fatalf("create clinic: %v", err)
	}

	return shapesFixture{gorm: db.GormDB(), ant: a, user: user, clinic: clinic}
}

func TestAntReadsEveryModelTable(t *testing.T) {
	f := newShapesFixture(t)
	ctx := context.Background()

	notification := models.Notification{Medium: models.NotificationMediumEmail, Name: "reminder", NotifiableID: "1", NotifiableType: "appointments"}
	if err := f.gorm.Create(&notification).Error; err != nil {
		t.Fatalf("create notification: %v", err)
	}
	event := models.FeedEvent{Action: string(models.EventActionCreated), FeedEventableID: "1", FeedEventableType: "appointments", OcurredAt: time.Now().UTC()}
	if err := f.gorm.Create(&event).Error; err != nil {
		t.Fatalf("create feed event: %v", err)
	}
	asset := models.Asset{Key: "assets/shapes.png", ContentType: "image/png", OwnerType: "users", OwnerID: f.user.ID}
	if err := f.gorm.Create(&asset).Error; err != nil {
		t.Fatalf("create asset: %v", err)
	}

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

func TestAntReadsRowsGORMWrote(t *testing.T) {
	f := newShapesFixture(t)
	ctx := context.Background()

	patient := models.Patient{UserID: f.user.ID, Name: "Alma Rivera", Age: 30, Phone: "555"}
	if err := f.gorm.Create(&patient).Error; err != nil {
		t.Fatalf("create patient: %v", err)
	}
	booked := time.Date(2026, 12, 20, 15, 30, 0, 0, time.UTC)
	appointment := models.Appointment{UserID: f.user.ID, ClinicID: f.clinic.ID, PatientID: patient.ID, BookedAt: booked}
	if err := f.gorm.Create(&appointment).Error; err != nil {
		t.Fatalf("create appointment: %v", err)
	}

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

func TestAntWritesRowsGORMReads(t *testing.T) {
	f := newShapesFixture(t)
	ctx := context.Background()

	patient := models.Patient{UID: "ant-patient-uid", UserID: f.user.ID, Name: "Bruno Chavez", Phone: "556"}
	if err := f.ant.Patients.Insert(ctx, &patient); err != nil {
		t.Fatalf("ant insert patient: %v", err)
	}
	if patient.ID == 0 {
		t.Fatal("ant did not set the uint ID after insert")
	}

	got, err := gorm.G[models.Patient](f.gorm).Where("uid = ?", "ant-patient-uid").Take(ctx)
	if err != nil {
		t.Fatalf("gorm take the ant row: %v", err)
	}
	if got.ID != patient.ID || got.Name != "Bruno Chavez" || got.CreatedAt.IsZero() {
		t.Fatalf("gorm read id %d name %q created %v, want id %d name %q and a created time", got.ID, got.Name, got.CreatedAt, patient.ID, "Bruno Chavez")
	}
}

func TestAntDoesNotHideGORMSoftDeletedRows(t *testing.T) {
	f := newShapesFixture(t)
	ctx := context.Background()

	patient := models.Patient{UserID: f.user.ID, Name: "Carla Medina", Age: 30, Phone: "557"}
	if err := f.gorm.Create(&patient).Error; err != nil {
		t.Fatalf("create patient: %v", err)
	}
	if err := f.gorm.Delete(&patient).Error; err != nil {
		t.Fatalf("soft delete patient: %v", err)
	}

	p := ant.Fields[models.Patient]()
	got, err := f.ant.Patients.Where(ant.Eq(&p.UID, patient.UID)).First(ctx)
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
		if err := f.gorm.Create(&patient).Error; err != nil {
			t.Fatalf("create patient %s: %v", name, err)
		}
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

func TestAntJoinsAGORMTransaction(t *testing.T) {
	f := newShapesFixture(t)
	ctx := context.Background()

	patient := models.Patient{UID: "tx-patient-uid", UserID: f.user.ID, Name: "Diego Soto", Phone: "558"}
	err := f.gorm.Transaction(func(tx *gorm.DB) error {
		ptx, ok := tx.Statement.ConnPool.(*gorm.PreparedStmtTX)
		if !ok {
			t.Fatalf("transaction pool is %T, want *gorm.PreparedStmtTX", tx.Statement.ConnPool)
		}
		sqlTx, ok := ptx.Tx.(*sql.Tx)
		if !ok {
			t.Fatalf("prepared transaction holds %T, want *sql.Tx", ptx.Tx)
		}
		a, err := ant.UseTx(f.ant, sqlTx)
		if err != nil {
			return err
		}
		return a.Patients.Insert(ctx, &patient)
	})
	if err != nil {
		t.Fatalf("shared transaction: %v", err)
	}

	if _, err := gorm.G[models.Patient](f.gorm).Where("uid = ?", "tx-patient-uid").Take(ctx); err != nil {
		t.Fatalf("committed ant row not visible to gorm: %v", err)
	}
}

func TestAntWriteRollsBackWithAFailedGORMTransaction(t *testing.T) {
	f := newShapesFixture(t)
	ctx := context.Background()

	patient := models.Patient{UID: "rollback-patient-uid", UserID: f.user.ID, Name: "Elena Paz", Phone: "559"}
	failure := errors.New("forced failure after the ant write")
	err := f.gorm.Transaction(func(tx *gorm.DB) error {
		ptx, ok := tx.Statement.ConnPool.(*gorm.PreparedStmtTX)
		if !ok {
			t.Fatalf("transaction pool is %T, want *gorm.PreparedStmtTX", tx.Statement.ConnPool)
		}
		sqlTx, ok := ptx.Tx.(*sql.Tx)
		if !ok {
			t.Fatalf("prepared transaction holds %T, want *sql.Tx", ptx.Tx)
		}
		a, err := ant.UseTx(f.ant, sqlTx)
		if err != nil {
			return err
		}
		if err := a.Patients.Insert(ctx, &patient); err != nil {
			return err
		}

		return failure
	})
	if !errors.Is(err, failure) {
		t.Fatalf("transaction error = %v, want the forced failure", err)
	}

	n, err := f.ant.Patients.Where().Count(ctx)
	if err != nil || n != 0 {
		t.Fatalf("patients after rollback = %d, err %v, want 0", n, err)
	}
}

func TestAntInsertSkipsGORMHooks(t *testing.T) {
	f := newShapesFixture(t)
	ctx := context.Background()

	invalid := models.Patient{UserID: f.user.ID}
	if err := f.ant.Patients.Insert(ctx, &invalid); err != nil {
		t.Fatalf("ant insert of a patient GORM would refuse: %v", err)
	}
	if invalid.UID != "" {
		t.Fatalf("uid = %q, want it empty because BeforeCreate did not run", invalid.UID)
	}
}
