package appointment

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"miconsul/internal/database/dbtest"
	"miconsul/internal/lib/appenv"
	"miconsul/internal/lib/libtime"
	"miconsul/internal/models"
	"miconsul/internal/server"

	"github.com/skudra-go/ant"
)

func TestAppointmentServiceDBFlows(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	ctx := context.Background()

	t.Run("create and fetch appointment", func(t *testing.T) {
		apnt := models.Appointment{
			UserID:    user.ID,
			ClinicID:  clinic.ID,
			PatientID: patient.ID,
			BookedAt:  time.Now().Add(time.Hour),
			Token:     "tok_1",
		}
		if err := svc.CreateAppointment(ctx, &apnt); err != nil {
			t.Fatalf("create appointment: %v", err)
		}
		if apnt.Status != models.AppointmentPending {
			t.Fatalf("expected default pending status, got %q", apnt.Status)
		}

		got, err := svc.TakeAppointmentByUIDAndUserID(ctx, user.ID, apnt.UID)
		if err != nil {
			t.Fatalf("take appointment: %v", err)
		}
		if got.ID != apnt.ID || got.Clinic.ID == 0 || got.Patient.ID == 0 {
			t.Fatalf("expected preloaded appointment entities")
		}
	})

	t.Run("lookups by ids work", func(t *testing.T) {
		if _, err := svc.TakePatientByUIDAndUserID(ctx, user.ID, patient.UID); err != nil {
			t.Fatalf("take patient by id: %v", err)
		}
		if _, err := svc.TakeClinicByUIDAndUserID(ctx, user.ID, clinic.UID); err != nil {
			t.Fatalf("take clinic by id: %v", err)
		}
	})

	t.Run("lookups trim the uid before querying", func(t *testing.T) {
		if _, err := svc.TakePatientByUIDAndUserID(ctx, user.ID, " "+patient.UID+" "); err != nil {
			t.Fatalf("take patient by padded uid: %v", err)
		}
		if _, err := svc.TakeClinicByUIDAndUserID(ctx, user.ID, " "+clinic.UID+" "); err != nil {
			t.Fatalf("take clinic by padded uid: %v", err)
		}

		apnt := models.Appointment{UserID: user.ID, ClinicID: clinic.ID, PatientID: patient.ID, BookedAt: time.Now().Add(time.Hour), Token: "tok_padded"}
		if err := svc.CreateAppointment(ctx, &apnt); err != nil {
			t.Fatalf("create appointment: %v", err)
		}
		if _, err := svc.TakeAppointmentByUIDAndUserID(ctx, user.ID, " "+apnt.UID+" "); err != nil {
			t.Fatalf("take appointment by padded uid: %v", err)
		}
		if _, err := svc.TakeAppointmentByToken(ctx, " "+apnt.Token+" "); err != nil {
			t.Fatalf("take appointment by padded token: %v", err)
		}
	})

	t.Run("patient link actions", func(t *testing.T) {
		apnt := models.Appointment{
			UserID:    user.ID,
			ClinicID:  clinic.ID,
			PatientID: patient.ID,
			BookedAt:  time.Now().Add(2 * time.Hour),
			Token:     "tok_flow",
			Status:    models.AppointmentPending,
		}
		if err := svc.CreateAppointment(ctx, &apnt); err != nil {
			t.Fatalf("create appointment: %v", err)
		}

		loaded, err := svc.TakeAppointmentByToken(ctx, apnt.Token)
		if err != nil {
			t.Fatalf("take by token: %v", err)
		}
		if loaded, err = svc.ConfirmAppointment(ctx, loaded); err != nil {
			t.Fatalf("confirm: %v", err)
		}
		if loaded, err = svc.RequestAppointmentDateChange(ctx, loaded); err != nil {
			t.Fatalf("request date change: %v", err)
		}

		got, err := svc.TakeAppointmentByToken(ctx, apnt.Token)
		if err != nil {
			t.Fatalf("take by token: %v", err)
		}
		if got.Status != models.AppointmentPending || loaded.Status != models.AppointmentPending {
			t.Fatalf("expected pending status after date change, got stored %q, returned %q", got.Status, loaded.Status)
		}

		if loaded, err = svc.CancelAppointment(ctx, loaded); err != nil {
			t.Fatalf("cancel: %v", err)
		}
		if loaded.PatientCanConfirm() {
			t.Fatalf("a canceled appointment must not allow confirm or date change")
		}
	})

	t.Run("listing helpers return data", func(t *testing.T) {
		appointments, err := svc.FindAppointmentsBy(ctx, user.ID, appointmentFilter{Timeframe: libtime.TimeframeWeek})
		if err != nil {
			t.Fatalf("find appointments: %v", err)
		}
		if len(appointments) == 0 {
			t.Fatalf("expected at least one appointment")
		}

		clinics, err := svc.FindRecentClinicsByUserID(ctx, user.ID, 5)
		if err != nil {
			t.Fatalf("find recent clinics: %v", err)
		}
		if len(clinics) == 0 {
			t.Fatalf("expected at least one clinic")
		}

		patients, err := svc.FindRecentPatientsByUserID(ctx, user.ID, 5)
		if err != nil {
			t.Fatalf("find recent patients: %v", err)
		}
		if len(patients) == 0 {
			t.Fatalf("expected at least one patient")
		}

		clinicsBySearch, err := svc.FindClinicsBySearchTerm(ctx, user.ID, "")
		if err != nil {
			t.Fatalf("find clinics by empty search term: %v", err)
		}
		if len(clinicsBySearch) == 0 {
			t.Fatalf("expected clinics from empty search fallback")
		}

	})

	t.Run("complete stamps done at with the done status", func(t *testing.T) {
		apnt := models.Appointment{
			UserID:    user.ID,
			ClinicID:  clinic.ID,
			PatientID: patient.ID,
			BookedAt:  time.Now().Add(2 * time.Hour),
			Token:     "tok_complete",
			Status:    models.AppointmentInProgress,
		}
		if err := svc.CreateAppointment(ctx, &apnt); err != nil {
			t.Fatalf("create appointment to complete: %v", err)
		}

		input := appointmentCompleteInput{Summary: "done"}
		if err := svc.CompleteAppointmentByID(ctx, user.ID, apnt.UID, input.toAppointmentCompleteUpdates()); err != nil {
			t.Fatalf("complete appointment: %v", err)
		}

		got, err := svc.TakeAppointmentByUIDAndUserID(ctx, user.ID, apnt.UID)
		if err != nil {
			t.Fatalf("take completed appointment: %v", err)
		}
		if got.Status != models.AppointmentDone {
			t.Fatalf("status = %q, want done", got.Status)
		}
		if got.DoneAt.IsZero() {
			t.Fatal("done_at was not stamped on complete")
		}
	})

	t.Run("update and delete by id branches", func(t *testing.T) {
		apnt := models.Appointment{
			UserID:    user.ID,
			ClinicID:  clinic.ID,
			PatientID: patient.ID,
			BookedAt:  time.Now().Add(3 * time.Hour),
			Token:     "tok_upd_del",
			Status:    models.AppointmentPending,
		}
		if err := svc.CreateAppointment(ctx, &apnt); err != nil {
			t.Fatalf("create appointment for update/delete: %v", err)
		}

		patch := appointmentUpdates{
			BookedAt:     time.Now().Add(4 * time.Hour),
			BookedYear:   time.Now().Year(),
			BookedMonth:  int(time.Now().Month()),
			BookedDay:    time.Now().Day(),
			BookedHour:   12,
			BookedMinute: 30,
			Price:        15000,
			ClinicID:     clinic.ID,
			PatientID:    patient.ID,
			Duration:     60,
		}
		if err := svc.UpdateAppointmentByID(ctx, user.ID, apnt.UID, patch); err != nil {
			t.Fatalf("update appointment by id: %v", err)
		}

		if err := svc.UpdateAppointmentByID(ctx, user.ID, "missing", patch); !errors.Is(err, ant.ErrNotFound) {
			t.Fatalf("expected record not found for missing update, got %v", err)
		}

		if err := svc.DeleteAppointmentByID(ctx, user.ID, apnt.UID); err != nil {
			t.Fatalf("delete appointment by id: %v", err)
		}
		if err := svc.DeleteAppointmentByID(ctx, user.ID, apnt.UID); !errors.Is(err, ant.ErrNotFound) {
			t.Fatalf("expected record not found for repeated delete, got %v", err)
		}
	})
	t.Run("search fails without the global_fts table", func(t *testing.T) {
		execSQL(t, svc, "DROP TABLE global_fts")

		if _, err := svc.FindAppointmentsBy(ctx, user.ID, appointmentFilter{Timeframe: libtime.TimeframeWeek, SearchTerm: "patient"}); err == nil {
			t.Fatalf("expected FTS-backed appointment search error without global_fts table")
		}
		if _, err := svc.FindClinicsBySearchTerm(ctx, user.ID, "clinic"); err == nil {
			t.Fatalf("expected FTS-backed clinic search error without global_fts table")
		}
	})

}

func newAppointmentServiceForTests(t *testing.T) (*service, models.User, models.Clinic, models.Patient) {
	t.Helper()

	db := dbtest.New(t)

	srv := &server.Server{
		Env: &appenv.Env{AppName: "miconsul", JWTSecret: "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"},
		DB:  db,
	}
	svc, err := New(srv)
	if err != nil {
		t.Fatalf("new appointment service: %v", err)
	}

	u := models.User{Email: "appt@example.com", Password: "hash", Role: models.UserRoleUser}
	dbtest.Insert(t, &db.Users, &u)

	cl := models.Clinic{UserID: u.ID, Name: "Clinic", Email: "c@example.com", Phone: "123"}
	dbtest.Insert(t, &db.Clinics, &cl)

	pt := models.Patient{UserID: u.ID, Name: "Patient", Age: 30, Phone: "555", Email: "p@example.com"}
	dbtest.Insert(t, &db.Patients, &pt)

	return svc, u, cl, pt
}

func TestPatientLinkActionsAreIdempotent(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	ctx := context.Background()

	apnt := models.Appointment{
		UserID:    user.ID,
		ClinicID:  clinic.ID,
		PatientID: patient.ID,
		BookedAt:  time.Now().Add(24 * time.Hour),
		Token:     "tok_idempotent",
	}
	if err := svc.CreateAppointment(ctx, &apnt); err != nil {
		t.Fatalf("create appointment: %v", err)
	}

	countEvents := func(action models.EventAction) int64 {
		f := models.FeedEvents
		n, err := svc.DB.FeedEvents.Where(ant.Eq(&f.Action, string(action)), ant.Eq(&f.FeedEventableID, apnt.UID)).Count(ctx)
		if err != nil {
			t.Fatalf("count feed events: %v", err)
		}
		return n
	}

	act := func(name string, fn func(context.Context, models.Appointment) (models.Appointment, error)) {
		t.Helper()
		loaded, err := svc.TakeAppointmentByToken(ctx, apnt.Token)
		if err != nil {
			t.Fatalf("%s: take: %v", name, err)
		}
		if _, err := fn(ctx, loaded); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}

	for range 2 {
		act("confirm", svc.ConfirmAppointment)
	}
	first, err := svc.TakeAppointmentByToken(ctx, apnt.Token)
	if err != nil {
		t.Fatalf("take: %v", err)
	}
	if n := countEvents(models.EventActionConfirmed); n != 1 {
		t.Fatalf("confirmed feed events after two confirms = %d, want 1", n)
	}

	act("third confirm", svc.ConfirmAppointment)
	again, _ := svc.TakeAppointmentByToken(ctx, apnt.Token)
	if !again.ConfirmedAt.Equal(first.ConfirmedAt) {
		t.Fatalf("a repeat confirm changed ConfirmedAt")
	}

	for range 2 {
		act("cancel", svc.CancelAppointment)
	}
	if n := countEvents(models.EventActionCanceled); n != 1 {
		t.Fatalf("canceled feed events after two cancels = %d, want 1", n)
	}
}

func TestRequestDateChangeRecordsFeedEvent(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	ctx := context.Background()

	apnt := models.Appointment{
		UserID:    user.ID,
		ClinicID:  clinic.ID,
		PatientID: patient.ID,
		BookedAt:  time.Now().Add(24 * time.Hour),
		Token:     "tok_date_change",
	}
	if err := svc.CreateAppointment(ctx, &apnt); err != nil {
		t.Fatalf("create appointment: %v", err)
	}

	loaded, err := svc.TakeAppointmentByToken(ctx, apnt.Token)
	if err != nil {
		t.Fatalf("take by token: %v", err)
	}
	if loaded.Status != models.AppointmentPending {
		t.Fatalf("new appointment status = %q, want %q", loaded.Status, models.AppointmentPending)
	}
	if _, err := svc.RequestAppointmentDateChange(ctx, loaded); err != nil {
		t.Fatalf("request date change: %v", err)
	}

	f := models.FeedEvents
	n, err := svc.DB.FeedEvents.Where(ant.Eq(&f.Action, string(models.EventActionChanged)), ant.Eq(&f.FeedEventableID, apnt.UID)).Count(ctx)
	if err != nil {
		t.Fatalf("count feed events: %v", err)
	}
	if n != 1 {
		t.Fatalf("changed feed events = %d, want 1", n)
	}
}

func TestPatientActionRefusedAfterConcurrentChange(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	ctx := context.Background()

	apnt := models.Appointment{
		UserID:    user.ID,
		ClinicID:  clinic.ID,
		PatientID: patient.ID,
		BookedAt:  time.Now().Add(24 * time.Hour),
		Token:     "tok_concurrent",
	}
	if err := svc.CreateAppointment(ctx, &apnt); err != nil {
		t.Fatalf("create appointment: %v", err)
	}

	loaded, err := svc.TakeAppointmentByToken(ctx, apnt.Token)
	if err != nil {
		t.Fatalf("take: %v", err)
	}
	a := models.Appointments
	if _, err := svc.DB.Appointments.Where(ant.Eq(&a.ID, apnt.ID)).Update(ctx, ant.Set(&a.Status, models.AppointmentCanceled)); err != nil {
		t.Fatalf("cancel underneath: %v", err)
	}

	if _, err := svc.ConfirmAppointment(ctx, loaded); !errors.Is(err, ErrAppointmentChanged) {
		t.Fatalf("confirm after a concurrent cancel: err = %v, want ErrAppointmentChanged", err)
	}
	got, err := svc.TakeAppointmentByToken(ctx, apnt.Token)
	if err != nil {
		t.Fatalf("take: %v", err)
	}
	if got.Status != models.AppointmentCanceled {
		t.Fatalf("status = %q, want still canceled", got.Status)
	}
}

func TestFindAppointmentsByStatus(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	ctx := context.Background()

	for i, status := range []models.AppointmentStatus{models.AppointmentConfirmed, models.AppointmentPending} {
		apnt := models.Appointment{
			UserID:    user.ID,
			ClinicID:  clinic.ID,
			PatientID: patient.ID,
			BookedAt:  time.Now(),
			Status:    status,
			Token:     fmt.Sprintf("tok_status_%d", i),
		}
		if err := svc.CreateAppointment(ctx, &apnt); err != nil {
			t.Fatalf("create %s appointment: %v", status, err)
		}
	}

	filter := appointmentFilter{
		PatientUID: patient.UID,
		ClinicUID:  clinic.UID,
		Timeframe:  libtime.TimeframeDay,
		Statuses:   []models.AppointmentStatus{models.AppointmentConfirmed},
	}
	appointments, err := svc.FindAppointmentsBy(ctx, user.ID, filter)
	if err != nil {
		t.Fatalf("find appointments: %v", err)
	}
	if len(appointments) != 1 || appointments[0].Status != models.AppointmentConfirmed {
		t.Fatalf("expected only the confirmed appointment, got %+v", appointments)
	}

	filter.Statuses = nil
	appointments, err = svc.FindAppointmentsBy(ctx, user.ID, filter)
	if err != nil {
		t.Fatalf("find appointments: %v", err)
	}
	if len(appointments) != 2 {
		t.Fatalf("expected both appointments without a status filter, got %d", len(appointments))
	}
}

func TestTakeAppointmentByUIDRefusesMissingPatient(t *testing.T) {
	svc, user, clinic, _ := newAppointmentServiceForTests(t)
	apnt := models.Appointment{
		UserID:    user.ID,
		ClinicID:  clinic.ID,
		PatientID: 999999,
		BookedAt:  time.Now().Add(time.Hour),
	}
	if err := svc.CreateAppointment(t.Context(), &apnt); err != nil {
		t.Fatalf("create appointment: %v", err)
	}

	_, err := svc.TakeAppointmentByUIDAndUserID(t.Context(), user.ID, apnt.UID)
	if !errors.Is(err, ErrAppointmentPatientMissing) {
		t.Fatalf("TakeAppointmentByUIDAndUserID error = %v, want ErrAppointmentPatientMissing", err)
	}
}

func TestTakeAppointmentByUIDLoadsSoftDeletedPatient(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	apnt := models.Appointment{
		UserID:    user.ID,
		ClinicID:  clinic.ID,
		PatientID: patient.ID,
		BookedAt:  time.Now().Add(time.Hour),
	}
	if err := svc.CreateAppointment(t.Context(), &apnt); err != nil {
		t.Fatalf("create appointment: %v", err)
	}
	execSQL(t, svc, "UPDATE patients SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", patient.ID)

	got, err := svc.TakeAppointmentByUIDAndUserID(t.Context(), user.ID, apnt.UID)
	if err != nil {
		t.Fatalf("TakeAppointmentByUIDAndUserID with a soft-deleted patient: %v", err)
	}
	if got.Patient.ID != patient.ID || got.Patient.Name != patient.Name {
		t.Fatalf("patient = %d %q, want %d %q", got.Patient.ID, got.Patient.Name, patient.ID, patient.Name)
	}
}

func TestAppointmentWritesRejectInvalidInput(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	ctx := t.Context()

	bogus := models.Appointment{UserID: user.ID, ClinicID: clinic.ID, PatientID: patient.ID, BookedAt: time.Now(), Status: "bogus"}
	if err := svc.CreateAppointment(ctx, &bogus); err == nil {
		t.Fatal("create with an unknown status succeeded, want an error")
	}

	apnt := models.Appointment{UserID: user.ID, ClinicID: clinic.ID, PatientID: patient.ID, BookedAt: time.Now(), Token: "tok_invalid_input"}
	if err := svc.CreateAppointment(ctx, &apnt); err != nil {
		t.Fatalf("create appointment: %v", err)
	}
	for name, updates := range map[string]appointmentUpdates{
		"no clinic":  {PatientID: patient.ID},
		"no patient": {ClinicID: clinic.ID},
	} {
		if err := svc.UpdateAppointmentByID(ctx, user.ID, apnt.UID, updates); !errors.Is(err, ErrInvalidAppointment) {
			t.Fatalf("update with %s = %v, want ErrInvalidAppointment", name, err)
		}
	}

	if err := svc.UpdateAppointmentSessionByID(ctx, user.ID, " ", appointmentSessionUpdates{}); !errors.Is(err, ErrIDRequired) {
		t.Fatalf("update session without an id = %v, want ErrIDRequired", err)
	}
	if err := svc.StartAppointmentSessionByID(ctx, user.ID, " "); !errors.Is(err, ErrIDRequired) {
		t.Fatalf("start session without an id = %v, want ErrIDRequired", err)
	}
	if err := svc.PauseAppointmentSessionByID(ctx, user.ID, " "); !errors.Is(err, ErrIDRequired) {
		t.Fatalf("pause session without an id = %v, want ErrIDRequired", err)
	}

	got, err := svc.TakeAppointmentByUIDAndUserID(ctx, user.ID, apnt.UID)
	if err != nil || got.ClinicID != clinic.ID || got.PatientID != patient.ID {
		t.Fatalf("appointment = %+v, %v, want the clinic and patient kept", got, err)
	}
}

func TestFindAppointmentsByFiltersOnDeletedRecordsAndTheTimeframe(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	ctx := t.Context()

	today := models.Appointment{UserID: user.ID, ClinicID: clinic.ID, PatientID: patient.ID, BookedAt: time.Now(), Token: "tok_today"}
	later := models.Appointment{UserID: user.ID, ClinicID: clinic.ID, PatientID: patient.ID, BookedAt: time.Now().AddDate(0, 2, 0), Token: "tok_later"}
	for _, apnt := range []*models.Appointment{&today, &later} {
		if err := svc.CreateAppointment(ctx, apnt); err != nil {
			t.Fatalf("create appointment: %v", err)
		}
	}

	day, err := svc.FindAppointmentsBy(ctx, user.ID, appointmentFilter{Timeframe: libtime.TimeframeDay})
	if err != nil || len(day) != 1 || day[0].ID != today.ID {
		t.Fatalf("day = %+v, %v, want only today's appointment", day, err)
	}

	execSQL(t, svc, "UPDATE patients SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", patient.ID)
	execSQL(t, svc, "UPDATE clinics SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", clinic.ID)

	for name, filter := range map[string]appointmentFilter{
		"deleted patient": {PatientUID: patient.UID, Timeframe: libtime.TimeframeDay},
		"deleted clinic":  {ClinicUID: clinic.UID, Timeframe: libtime.TimeframeDay},
	} {
		got, err := svc.FindAppointmentsBy(ctx, user.ID, filter)
		if err != nil || len(got) != 1 || got[0].ID != today.ID {
			t.Fatalf("filter by %s = %+v, %v, want today's appointment", name, got, err)
		}
	}
}

func TestPatientActionWithoutAPatientRecordsNoFeedEvent(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	ctx := t.Context()

	apnt := models.Appointment{UserID: user.ID, ClinicID: clinic.ID, PatientID: patient.ID, BookedAt: time.Now().Add(24 * time.Hour), Token: "tok_no_patient"}
	if err := svc.CreateAppointment(ctx, &apnt); err != nil {
		t.Fatalf("create appointment: %v", err)
	}
	execSQL(t, svc, "UPDATE patients SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", patient.ID)

	loaded, err := svc.TakeAppointmentByToken(ctx, apnt.Token)
	if err != nil {
		t.Fatalf("take by token: %v", err)
	}
	if _, err := svc.ConfirmAppointment(ctx, loaded); !errors.Is(err, errFeedEventNoPatient) {
		t.Fatalf("confirm without a patient = %v, want errFeedEventNoPatient", err)
	}

	f := models.FeedEvents
	n, err := svc.DB.FeedEvents.Where(ant.Eq(&f.Action, string(models.EventActionConfirmed)), ant.Eq(&f.FeedEventableID, apnt.UID)).Count(ctx)
	if err != nil || n != 0 {
		t.Fatalf("confirmed feed events = %d, %v, want none", n, err)
	}
}

func execSQL(t testing.TB, svc *service, query string, args ...any) {
	t.Helper()

	sqlDB, err := svc.DB.SQLDB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	if _, err := sqlDB.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
}

func queryString(t testing.TB, svc *service, query string, args ...any) string {
	t.Helper()

	sqlDB, err := svc.DB.SQLDB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	var value string
	if err := sqlDB.QueryRowContext(t.Context(), query, args...).Scan(&value); err != nil {
		t.Fatalf("query %q: %v", query, err)
	}

	return value
}

func enableEmailNotifications(t testing.TB, svc *service, patient *models.Patient) {
	t.Helper()

	p := models.Patients
	if _, err := svc.DB.Patients.Where(ant.Eq(&p.ID, patient.ID)).Update(t.Context(), ant.Set(&p.EnableNotifications, true), ant.Set(&p.ViaEmail, true)); err != nil {
		t.Fatalf("enable patient notifications: %v", err)
	}
	patient.EnableNotifications = true
	patient.ViaEmail = true
}
