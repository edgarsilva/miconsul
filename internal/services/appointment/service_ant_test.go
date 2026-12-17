package appointment

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"miconsul/internal/database/dbtest"
	"miconsul/internal/lib/libtime"
	"miconsul/internal/models"

	"github.com/skudra-go/ant"
)

func seedBystander(t *testing.T, svc *service, user models.User, clinic models.Clinic, patient models.Patient) models.Appointment {
	t.Helper()

	other := models.User{Email: "bystander@example.com", Password: "hash", Role: models.UserRoleUser}
	dbtest.Insert(t, &svc.DB.Users, &other)

	bystander := models.Appointment{UserID: other.ID, ClinicID: clinic.ID, PatientID: patient.ID, BookedAt: time.Now().Add(3 * time.Hour), Token: "tok_bystander", Duration: 30, Price: 50000}
	if err := svc.CreateAppointment(t.Context(), &bystander); err != nil {
		t.Fatalf("create bystander appointment: %v", err)
	}

	return bystander
}

func TestAppointmentWritesAreScopedToTheOwnersLiveRows(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	ctx := context.Background()
	bystander := seedBystander(t, svc, user, clinic, patient)

	apnt := models.Appointment{UserID: user.ID, ClinicID: clinic.ID, PatientID: patient.ID, BookedAt: time.Now().Add(2 * time.Hour), Token: "tok_scoped", Duration: 30, Price: 50000}
	if err := svc.CreateAppointment(ctx, &apnt); err != nil {
		t.Fatalf("create appointment: %v", err)
	}

	writes := map[string]func(userID uint, uid string) error{
		"update": func(userID uint, uid string) error {
			return svc.UpdateAppointmentByID(ctx, userID, uid, appointmentUpdates{BookedAt: time.Now(), Price: 99_00, ClinicID: apnt.ClinicID, PatientID: apnt.PatientID, Duration: 30})
		},
		"complete": func(userID uint, uid string) error {
			return svc.CompleteAppointmentByID(ctx, userID, uid, appointmentCompleteUpdates{Status: models.AppointmentDone, DoneAt: time.Now(), Summary: "x"})
		},
		"session": func(userID uint, uid string) error {
			return svc.UpdateAppointmentSessionByID(ctx, userID, uid, appointmentSessionUpdates{Summary: "x"})
		},
		"start":  func(userID uint, uid string) error { return svc.StartAppointmentSessionByID(ctx, userID, uid) },
		"pause":  func(userID uint, uid string) error { return svc.PauseAppointmentSessionByID(ctx, userID, uid) },
		"delete": func(userID uint, uid string) error { return svc.DeleteAppointmentByID(ctx, userID, uid) },
		"cancel": func(userID uint, uid string) error {
			return svc.CancelAppointmentByID(ctx, userID, uid, appointmentCancelUpdates{Status: models.AppointmentCanceled, CanceledAt: time.Now()})
		},
	}

	for name, write := range writes {
		t.Run("another user cannot "+name, func(t *testing.T) {
			if err := write(bystander.UserID, apnt.UID); !errors.Is(err, ant.ErrNotFound) {
				t.Fatalf("%s by another user = %v, want ant.ErrNotFound", name, err)
			}
			got, err := svc.TakeAppointmentByUIDAndUserID(ctx, user.ID, apnt.UID)
			if err != nil || got.Status != models.AppointmentPending || got.Price != 500_00 || got.Summary != "" {
				t.Fatalf("appointment after foreign %s = %+v, %v, want it untouched", name, got, err)
			}
		})
	}

	t.Run("writes leave other users' appointments alone", func(t *testing.T) {
		for name, write := range writes {
			if name == "delete" {
				continue
			}
			if err := write(user.ID, apnt.UID); err != nil {
				t.Fatalf("%s by owner: %v", name, err)
			}
		}

		got, err := svc.TakeAppointmentByUIDAndUserID(ctx, bystander.UserID, bystander.UID)
		if err != nil || got.Status != models.AppointmentPending || got.Price != 500_00 || got.Summary != "" || !got.CanceledAt.IsZero() || !got.DoneAt.IsZero() {
			t.Fatalf("bystander after owner writes = %+v, %v, want it untouched", got, err)
		}
	})

	t.Run("deleted appointment is gone for every write and read", func(t *testing.T) {
		if err := svc.DeleteAppointmentByID(ctx, user.ID, apnt.UID); err != nil {
			t.Fatalf("delete appointment: %v", err)
		}

		for name, write := range writes {
			if err := write(user.ID, apnt.UID); !errors.Is(err, ant.ErrNotFound) {
				t.Fatalf("%s on deleted appointment = %v, want ant.ErrNotFound", name, err)
			}
		}
		if _, err := svc.TakeAppointmentByUIDAndUserID(ctx, user.ID, apnt.UID); !errors.Is(err, ant.ErrNotFound) {
			t.Fatalf("take deleted appointment = %v, want ant.ErrNotFound", err)
		}
		if _, err := svc.TakeAppointmentByToken(ctx, apnt.Token); !errors.Is(err, ant.ErrNotFound) {
			t.Fatalf("take deleted appointment by token = %v, want ant.ErrNotFound", err)
		}

		rows, err := svc.DB.Appointments.OnlyDeleted().Where(ant.Eq(&models.Appointments.UID, apnt.UID)).Count(ctx)
		if err != nil || rows != 1 {
			t.Fatalf("deleted appointment rows = %d, %v, want the row kept with deleted_at set", rows, err)
		}
		if _, err := svc.TakeAppointmentByUIDAndUserID(ctx, bystander.UserID, bystander.UID); err != nil {
			t.Fatalf("bystander after delete: %v", err)
		}
	})
}

func TestAppointmentStoresBookedAtInUTC(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	ctx := context.Background()

	mx, err := time.LoadLocation(models.DefaultTimezone)
	if err != nil {
		t.Fatalf("load %s: %v", models.DefaultTimezone, err)
	}
	bookedAt := time.Now().In(mx).Add(time.Hour)

	apnt := models.Appointment{UserID: user.ID, ClinicID: clinic.ID, PatientID: patient.ID, BookedAt: bookedAt, Token: "tok_utc", Duration: 30, Price: 50000}
	if err := svc.CreateAppointment(ctx, &apnt); err != nil {
		t.Fatalf("create appointment: %v", err)
	}

	stored := queryString(t, svc, "SELECT booked_at FROM appointments WHERE uid = ?", apnt.UID)
	if want := bookedAt.UTC().Format("2006-01-02T15:04:05"); !strings.HasPrefix(stored, want) {
		t.Fatalf("created booked_at = %q, want UTC prefix %q", stored, want)
	}

	rescheduled := time.Now().In(mx).Add(2 * time.Hour)
	if err := svc.UpdateAppointmentByID(ctx, user.ID, apnt.UID, appointmentUpdates{BookedAt: rescheduled, ClinicID: clinic.ID, PatientID: patient.ID, Duration: 30, Price: 500_00}); err != nil {
		t.Fatalf("update appointment: %v", err)
	}
	stored = queryString(t, svc, "SELECT booked_at FROM appointments WHERE uid = ?", apnt.UID)
	if want := rescheduled.UTC().Format("2006-01-02T15:04:05"); !strings.HasPrefix(stored, want) {
		t.Fatalf("updated booked_at = %q, want UTC prefix %q", stored, want)
	}

	found, err := svc.FindAppointmentsBy(ctx, user.ID, appointmentFilter{Timeframe: libtime.TimeframeMonth})
	if err != nil {
		t.Fatalf("find appointments: %v", err)
	}
	if len(found) != 1 || found[0].UID != apnt.UID {
		t.Fatalf("find appointments in month = %d, want the rescheduled one", len(found))
	}
}

func TestFindAppointmentsBySearchMatchesPatientOrClinic(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	ctx := context.Background()

	zebra := models.Patient{UserID: user.ID, Name: "Zebrina Quill", Age: 30, Phone: "556", Email: "z@example.com"}
	dbtest.Insert(t, &svc.DB.Patients, &zebra)
	quokka := models.Clinic{UserID: user.ID, Name: "Quokka Clinic", Email: "q@example.com", Phone: "124"}
	dbtest.Insert(t, &svc.DB.Clinics, &quokka)

	byPatient := models.Appointment{UserID: user.ID, ClinicID: clinic.ID, PatientID: zebra.ID, BookedAt: time.Now().Add(time.Hour), Token: "tok_by_patient", Duration: 30, Price: 50000}
	byClinic := models.Appointment{UserID: user.ID, ClinicID: quokka.ID, PatientID: patient.ID, BookedAt: time.Now().Add(2 * time.Hour), Token: "tok_by_clinic", Duration: 30, Price: 50000}
	for _, apnt := range []*models.Appointment{&byPatient, &byClinic} {
		if err := svc.CreateAppointment(ctx, apnt); err != nil {
			t.Fatalf("create appointment: %v", err)
		}
	}

	cases := map[string]string{"Zebrin": byPatient.UID, "Quokk": byClinic.UID}
	for term, wantUID := range cases {
		found, err := svc.FindAppointmentsBy(ctx, user.ID, appointmentFilter{Timeframe: libtime.TimeframeMonth, SearchTerm: term})
		if err != nil {
			t.Fatalf("search %q: %v", term, err)
		}
		if len(found) != 1 || found[0].UID != wantUID {
			t.Fatalf("search %q = %d appointments, want only %s", term, len(found), wantUID)
		}
		if found[0].Patient.ID == 0 || found[0].Clinic.ID == 0 {
			t.Fatalf("search %q left the patient or clinic unloaded: %+v", term, found[0])
		}
	}

	found, err := svc.FindAppointmentsBy(ctx, user.ID, appointmentFilter{Timeframe: libtime.TimeframeMonth, SearchTerm: "nomatch"})
	if err != nil || len(found) != 0 {
		t.Fatalf("search without matches = %d, %v, want none", len(found), err)
	}

	foreign := models.User{Email: "foreign-search@example.com", Password: "hash", Role: models.UserRoleUser}
	dbtest.Insert(t, &svc.DB.Users, &foreign)
	found, err = svc.FindAppointmentsBy(ctx, foreign.ID, appointmentFilter{Timeframe: libtime.TimeframeMonth, SearchTerm: "Zebrin"})
	if err != nil || len(found) != 0 {
		t.Fatalf("another user's search = %d, %v, want none", len(found), err)
	}

	byUIDs, err := svc.FindAppointmentsBy(ctx, user.ID, appointmentFilter{Timeframe: libtime.TimeframeMonth, PatientUID: zebra.UID, ClinicUID: clinic.UID})
	if err != nil || len(byUIDs) != 1 || byUIDs[0].UID != byPatient.UID {
		t.Fatalf("filter by patient and clinic uid = %d, %v, want only %s", len(byUIDs), err, byPatient.UID)
	}
}

func TestAppointmentRelationsHonourDeletedRows(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	ctx := context.Background()

	apnt := models.Appointment{UserID: user.ID, ClinicID: clinic.ID, PatientID: patient.ID, BookedAt: time.Now().Add(time.Hour), Token: "tok_relations", Duration: 30, Price: 50000}
	if err := svc.CreateAppointment(ctx, &apnt); err != nil {
		t.Fatalf("create appointment: %v", err)
	}

	execSQL(t, svc, "UPDATE patients SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", patient.ID)

	byUID, err := svc.TakeAppointmentByUIDAndUserID(ctx, user.ID, apnt.UID)
	if err != nil || byUID.Patient.ID != patient.ID || byUID.Clinic.ID != clinic.ID {
		t.Fatalf("take by uid with deleted patient = %+v, %v, want the deleted patient loaded", byUID, err)
	}

	byToken, err := svc.TakeAppointmentByToken(ctx, apnt.Token)
	if err != nil || byToken.Patient.Name != patient.Name || byToken.Clinic.ID != clinic.ID || byToken.User.ID != user.ID {
		t.Fatalf("take by token with deleted patient = %+v, %v, want the deleted patient, clinic and user loaded", byToken, err)
	}

	execSQL(t, svc, "UPDATE clinics SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", clinic.ID)
	byUID, err = svc.TakeAppointmentByUIDAndUserID(ctx, user.ID, apnt.UID)
	if err != nil || byUID.Clinic.Name != clinic.Name {
		t.Fatalf("take by uid with deleted clinic = %+v, %v, want the deleted clinic loaded", byUID, err)
	}

	listed, err := svc.FindAppointmentsBy(ctx, user.ID, appointmentFilter{Timeframe: libtime.TimeframeMonth})
	if err != nil || len(listed) != 1 || listed[0].Patient.Name != patient.Name || listed[0].Clinic.Name != clinic.Name {
		t.Fatalf("list with deleted patient and clinic = %+v, %v, want both names", listed, err)
	}

	forJob, err := svc.takeAppointmentByUID(ctx, apnt.UID)
	if err != nil || !forJob.Patient.IsDeleted() || forJob.Clinic.Name != clinic.Name {
		t.Fatalf("take for a job with deleted patient and clinic = %+v, %v, want both loaded", forJob, err)
	}

	if _, err := svc.TakePatientByUIDAndUserID(ctx, user.ID, patient.UID); !errors.Is(err, ant.ErrNotFound) {
		t.Fatalf("take deleted patient = %v, want ant.ErrNotFound", err)
	}
	if _, err := svc.TakeClinicByUIDAndUserID(ctx, user.ID, clinic.UID); !errors.Is(err, ant.ErrNotFound) {
		t.Fatalf("take deleted clinic = %v, want ant.ErrNotFound", err)
	}

	recent, err := svc.FindRecentPatientsByUserID(ctx, user.ID, 10)
	if err != nil || len(recent) != 0 {
		t.Fatalf("recent patients = %d, %v, want the deleted one left out", len(recent), err)
	}
}

func TestPatientLinkStatusChangeRequiresTheLoadedStatus(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	ctx := context.Background()
	bystander := seedBystander(t, svc, user, clinic, patient)

	apnt := models.Appointment{UserID: user.ID, ClinicID: clinic.ID, PatientID: patient.ID, BookedAt: time.Now().Add(time.Hour), Token: "tok_guard", Duration: 30, Price: 50000}
	if err := svc.CreateAppointment(ctx, &apnt); err != nil {
		t.Fatalf("create appointment: %v", err)
	}
	loaded, err := svc.TakeAppointmentByUIDAndUserID(ctx, user.ID, apnt.UID)
	if err != nil {
		t.Fatalf("take appointment: %v", err)
	}

	if err := svc.StartAppointmentSessionByID(ctx, user.ID, apnt.UID); err != nil {
		t.Fatalf("start appointment: %v", err)
	}

	if _, err := svc.ConfirmAppointment(ctx, loaded); !errors.Is(err, ErrAppointmentChanged) {
		t.Fatalf("confirm stale appointment = %v, want ErrAppointmentChanged", err)
	}
	got, err := svc.TakeAppointmentByUIDAndUserID(ctx, user.ID, apnt.UID)
	if err != nil || got.Status != models.AppointmentInProgress || !got.ConfirmedAt.IsZero() {
		t.Fatalf("appointment after stale confirm = %+v, %v, want in_progress and not confirmed", got, err)
	}

	fresh, err := svc.TakeAppointmentByUIDAndUserID(ctx, bystander.UserID, bystander.UID)
	if err != nil {
		t.Fatalf("take bystander: %v", err)
	}
	confirmed, err := svc.ConfirmAppointment(ctx, fresh)
	if err != nil || confirmed.Status != models.AppointmentConfirmed {
		t.Fatalf("confirm bystander = %+v, %v", confirmed, err)
	}
	got, err = svc.TakeAppointmentByUIDAndUserID(ctx, user.ID, apnt.UID)
	if err != nil || got.Status != models.AppointmentInProgress {
		t.Fatalf("appointment after bystander confirm = %+v, %v, want in_progress", got, err)
	}

	stamped := map[string]func(context.Context, models.Appointment) (models.Appointment, error){
		"canceled_at":  svc.CancelAppointment,
		"pending_at":   svc.RequestAppointmentDateChange,
		"confirmed_at": svc.ConfirmAppointment,
	}
	for column, act := range stamped {
		target := models.Appointment{UserID: user.ID, ClinicID: clinic.ID, PatientID: patient.ID, BookedAt: time.Now().Add(time.Hour), Token: "tok_stamp_" + column, Duration: 30, Price: 50000}
		if err := svc.CreateAppointment(ctx, &target); err != nil {
			t.Fatalf("create appointment: %v", err)
		}
		loaded, err := svc.TakeAppointmentByUIDAndUserID(ctx, user.ID, target.UID)
		if err != nil {
			t.Fatalf("take appointment: %v", err)
		}
		if _, err := act(ctx, loaded); err != nil {
			t.Fatalf("%s: %v", column, err)
		}
		stamp := queryString(t, svc, "SELECT "+column+" FROM appointments WHERE uid = ?", target.UID)
		if stamp == "" || strings.HasPrefix(stamp, "0001") {
			t.Fatalf("%s stamp = %q, want it set", column, stamp)
		}
	}
}

func TestInsertedRowsGetUIDs(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	ctx := context.Background()

	apnt := models.Appointment{UserID: user.ID, ClinicID: clinic.ID, PatientID: patient.ID, BookedAt: time.Now().Add(time.Hour), Token: "tok_uid", Duration: 30, Price: 50000}
	if err := svc.CreateAppointment(ctx, &apnt); err != nil {
		t.Fatalf("create appointment: %v", err)
	}
	if apnt.UID == "" {
		t.Fatal("appointment has no uid, want a generated one")
	}

	svc.appendNotification(ctx, apnt, models.Notification{Name: "appointment_booked", Medium: models.NotificationMediumEmail, Status: models.NotificationSent})
	svc.appendNotification(ctx, apnt, models.Notification{Name: "appointment_booked", Medium: models.NotificationMediumEmail, Status: models.NotificationSent})

	notifications, err := svc.DB.Notifications.Where(ant.Eq(&models.Notifications.NotifiableType, "appointments")).All(ctx)
	if err != nil || len(notifications) != 2 {
		t.Fatalf("notifications = %d, %v, want two", len(notifications), err)
	}
	if notifications[0].UID == "" || notifications[0].UID == notifications[1].UID {
		t.Fatalf("notification uids = %q and %q, want distinct generated ones", notifications[0].UID, notifications[1].UID)
	}

	if err := svc.StartAppointmentSessionByID(ctx, user.ID, apnt.UID); err != nil {
		t.Fatalf("start appointment: %v", err)
	}
	loaded, err := svc.TakeAppointmentByUIDAndUserID(ctx, user.ID, apnt.UID)
	if err != nil {
		t.Fatalf("take appointment: %v", err)
	}
	if _, err := svc.RequestAppointmentDateChange(ctx, loaded); err != nil {
		t.Fatalf("request date change: %v", err)
	}

	events, err := svc.DB.FeedEvents.Where(ant.Eq(&models.FeedEvents.FeedEventableID, apnt.UID)).All(ctx)
	if err != nil || len(events) < 3 {
		t.Fatalf("feed events = %d, %v, want created, updated and changed", len(events), err)
	}
	seen := map[string]bool{}
	for _, event := range events {
		if event.UID == "" || seen[event.UID] {
			t.Fatalf("feed event uid %q empty or repeated", event.UID)
		}
		seen[event.UID] = true
	}
}

func TestCreateAppointmentRequiresUserClinicAndPatient(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	ctx := context.Background()

	cases := map[string]models.Appointment{
		"user":    {ClinicID: clinic.ID, PatientID: patient.ID},
		"clinic":  {UserID: user.ID, PatientID: patient.ID},
		"patient": {UserID: user.ID, ClinicID: clinic.ID},
	}
	for missing, apnt := range cases {
		apnt.BookedAt = time.Now().Add(time.Hour)
		apnt.Duration, apnt.Price = 30, 500_00
		apnt.Token = "tok_missing_" + missing
		if err := svc.CreateAppointment(ctx, &apnt); ant.KindOf(err) != ant.KindInvalid {
			t.Fatalf("create without %s = %v, want a failed rule", missing, err)
		}
	}

	count, err := svc.DB.Appointments.Where().Count(ctx)
	if err != nil || count != 0 {
		t.Fatalf("appointments after rejected creates = %d, %v, want none", count, err)
	}
}

func TestAppointmentsOfAPatientThatNoLongerExistsStillList(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	apnt := seedAppointment(t, svc, user, clinic, patient, "tok_gone_relations", time.Now().Add(time.Hour))
	execSQL(t, svc, "DELETE FROM patients WHERE id = ?", patient.ID)
	execSQL(t, svc, "DELETE FROM clinics WHERE id = ?", clinic.ID)

	listed, err := svc.FindAppointmentsBy(t.Context(), user.ID, appointmentFilter{Timeframe: libtime.TimeframeMonth})
	if err != nil || len(listed) != 1 || listed[0].UID != apnt.UID {
		t.Fatalf("list = %+v, %v, want the appointment", listed, err)
	}
	if listed[0].Patient == nil || listed[0].Clinic == nil || listed[0].User == nil {
		t.Fatalf("relations = %v %v %v, want blank ones", listed[0].Patient, listed[0].Clinic, listed[0].User)
	}
}

func TestAppointmentsNeverShowAnotherUsersPatientOrClinic(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	apnt := seedAppointment(t, svc, user, clinic, patient, "tok_reused_ids", time.Now().Add(time.Hour))
	execSQL(t, svc, "UPDATE patients SET user_id = ? WHERE id = ?", user.ID+1, patient.ID)
	execSQL(t, svc, "UPDATE clinics SET user_id = ? WHERE id = ?", user.ID+1, clinic.ID)

	got, err := svc.TakeAppointmentByUIDAndUserID(t.Context(), user.ID, apnt.UID)
	if err != nil || got.Patient.ID != 0 || got.Clinic.ID != 0 {
		t.Fatalf("appointment = %+v, %v, want a blank patient and clinic", got, err)
	}
}

func TestTakeAppointmentByTokenToleratesAMissingUser(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	ctx := context.Background()

	apnt := seedAppointment(t, svc, user, clinic, patient, "tok_no_user", time.Now().Add(time.Hour))
	execSQL(t, svc, "DELETE FROM users WHERE id = ?", user.ID)

	got, err := svc.TakeAppointmentByToken(ctx, apnt.Token)
	if err != nil || got.UID != apnt.UID || got.User.ID != 0 {
		t.Fatalf("take by token without its user = %+v, %v, want the appointment with a zero user", got, err)
	}
}

func countNotifications(t testing.TB, svc *service, owner models.Notifiable, name string) int64 {
	t.Helper()

	n := models.Notifications
	count, err := svc.DB.Notifications.
		Scope(n.Of(owner)).
		When(name != "", func(q *ant.Query[models.Notification]) *ant.Query[models.Notification] {
			return q.Where(ant.Eq(&n.Name, name))
		}).
		Count(t.Context())
	if err != nil {
		t.Fatalf("count notifications: %v", err)
	}

	return count
}

func TestCreateAppointmentLinksItsRelationsWithoutWritingThem(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	ctx := t.Context()

	patient.Name = "Changed in memory"
	input := appointmentUpsertInput{BookedAt: "2026-12-01T10:30", Duration: 30, Price: "500"}
	appointment := input.toAppointment(user, clinic, patient, "tok_links")
	if err := svc.CreateAppointment(ctx, &appointment); err != nil {
		t.Fatalf("create appointment: %v", err)
	}

	if appointment.UserID != user.ID || appointment.ClinicID != clinic.ID || appointment.PatientID != patient.ID {
		t.Errorf("ids = %d/%d/%d, want %d/%d/%d", appointment.UserID, appointment.ClinicID, appointment.PatientID, user.ID, clinic.ID, patient.ID)
	}

	users, _ := svc.DB.Users.WithDeleted().Count(ctx)
	clinics, _ := svc.DB.Clinics.WithDeleted().Count(ctx)
	patients, _ := svc.DB.Patients.WithDeleted().Count(ctx)
	if users != 1 || clinics != 1 || patients != 1 {
		t.Errorf("rows after create: users=%d clinics=%d patients=%d, want 1 each", users, clinics, patients)
	}

	stored, err := svc.DB.Patients.Find(ctx, patient.ID)
	if err != nil {
		t.Fatalf("find patient: %v", err)
	}
	if stored.Name == "Changed in memory" {
		t.Error("creating the appointment rewrote its patient row")
	}
}

func TestCreateRefusesALoadedAppointmentWithBlankRelations(t *testing.T) {
	removals := map[string]string{
		"blank user":    "",
		"blank patient": "DELETE FROM patients",
		"blank clinic":  "DELETE FROM clinics",
	}
	for name, removal := range removals {
		t.Run(name, func(t *testing.T) {
			svc, user, clinic, patient := newAppointmentServiceForTests(t)
			ctx := t.Context()
			apnt := seedAppointment(t, svc, user, clinic, patient, "tok_loaded", time.Now().Add(time.Hour))
			if removal != "" {
				execSQL(t, svc, removal)
			}
			rows := "SELECT (SELECT COUNT(*) FROM users) || '/' || (SELECT COUNT(*) FROM patients) || '/' || (SELECT COUNT(*) FROM clinics) || '/' || (SELECT COUNT(*) FROM appointments)"
			before := queryString(t, svc, rows)

			loaded, err := svc.TakeAppointmentByUIDAndUserID(ctx, user.ID, apnt.UID)
			if err != nil {
				t.Fatalf("take appointment: %v", err)
			}
			if removal != "" {
				loaded.User = &user
			}
			loaded.ID, loaded.Token = 0, "tok_again"

			err = svc.CreateAppointment(ctx, &loaded)
			if ant.KindOf(err) != ant.KindInvalid && !errors.Is(err, models.ErrIdentityRequired) {
				t.Errorf("create = %v, want the blank relation refused", err)
			}
			if after := queryString(t, svc, rows); after != before {
				t.Errorf("users/patients/clinics/appointments = %s, want %s", after, before)
			}
		})
	}
}

func TestUpdateAppointmentMovesItToAnotherClinicAndPatient(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	ctx := t.Context()
	apnt := seedAppointment(t, svc, user, clinic, patient, "tok_move", time.Now().Add(time.Hour))
	newClinic := models.Clinic{UserID: user.ID, Name: "Clinica Sur", Phone: "555", Email: "sur@example.com", Price: 500_00}
	if err := svc.DB.Clinics.Insert(ctx, &newClinic); err != nil {
		t.Fatalf("create clinic: %v", err)
	}
	newPatient := models.Patient{UserID: user.ID, Name: "Bruno", Phone: "555", Age: 40}
	if err := svc.DB.Patients.Insert(ctx, &newPatient); err != nil {
		t.Fatalf("create patient: %v", err)
	}
	rows := "SELECT (SELECT COUNT(*) FROM users) || '/' || (SELECT COUNT(*) FROM clinics) || '/' || (SELECT COUNT(*) FROM patients)"
	before := queryString(t, svc, rows)

	updates := appointmentUpdates{BookedAt: time.Now().Add(2 * time.Hour), Duration: 45, Price: 600_00, ClinicID: newClinic.ID, PatientID: newPatient.ID}
	if err := svc.UpdateAppointmentByID(ctx, user.ID, apnt.UID, updates); err != nil {
		t.Fatalf("update appointment: %v", err)
	}

	got, err := svc.TakeAppointmentByUIDAndUserID(ctx, user.ID, apnt.UID)
	if err != nil {
		t.Fatalf("reload appointment: %v", err)
	}
	if got.ClinicID != newClinic.ID || got.PatientID != newPatient.ID || got.UserID != user.ID || got.Duration != 45 || got.Price != 600_00 {
		t.Errorf("saved clinic %d, patient %d, user %d, duration %d, price %d", got.ClinicID, got.PatientID, got.UserID, got.Duration, got.Price)
	}
	if after := queryString(t, svc, rows); after != before {
		t.Errorf("users/clinics/patients = %s, want %s", after, before)
	}
}
