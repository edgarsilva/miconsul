package appointment

import (
	"context"
	"errors"
	"testing"
	"time"

	"miconsul/internal/database/dbtest"
	"miconsul/internal/lib/libtime"
	"miconsul/internal/models"

	"github.com/skudra-go/ant"
)

func seedAppointment(t *testing.T, svc *service, user models.User, clinic models.Clinic, patient models.Patient, token string, bookedAt time.Time) models.Appointment {
	t.Helper()

	apnt := models.Appointment{UserID: user.ID, ClinicID: clinic.ID, PatientID: patient.ID, BookedAt: bookedAt, Token: token, Duration: 30, Price: 50000}
	if err := svc.CreateAppointment(t.Context(), &apnt); err != nil {
		t.Fatalf("create appointment %s: %v", token, err)
	}

	return apnt
}

func TestReadsAreScopedToTheOwnersLiveRows(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	ctx := context.Background()
	stranger := seedBystander(t, svc, user, clinic, patient)
	apnt := seedAppointment(t, svc, user, clinic, patient, "tok_reads", time.Now().Add(time.Hour))

	t.Run("another user reads nothing", func(t *testing.T) {
		if _, err := svc.TakeAppointmentByUIDAndUserID(ctx, stranger.UserID, apnt.UID); !errors.Is(err, ant.ErrNotFound) {
			t.Fatalf("take appointment = %v, want ant.ErrNotFound", err)
		}
		if _, err := svc.TakePatientByUIDAndUserID(ctx, stranger.UserID, patient.UID); !errors.Is(err, ant.ErrNotFound) {
			t.Fatalf("take patient = %v, want ant.ErrNotFound", err)
		}
		if _, err := svc.TakeClinicByUIDAndUserID(ctx, stranger.UserID, clinic.UID); !errors.Is(err, ant.ErrNotFound) {
			t.Fatalf("take clinic = %v, want ant.ErrNotFound", err)
		}

		found, err := svc.FindAppointmentsBy(ctx, stranger.UserID, appointmentFilter{Timeframe: libtime.TimeframeMonth})
		if err != nil || len(found) != 1 || found[0].UID != stranger.UID {
			t.Fatalf("find appointments = %d, %v, want only the stranger's own", len(found), err)
		}

		patients, err := svc.FindPatientsBySearchTerm(ctx, stranger.UserID, "")
		if err != nil || len(patients) != 0 {
			t.Fatalf("find patients = %d, %v, want none", len(patients), err)
		}
		recentPatients, err := svc.FindRecentPatientsByUserID(ctx, stranger.UserID, 10)
		if err != nil || len(recentPatients) != 0 {
			t.Fatalf("recent patients = %d, %v, want none", len(recentPatients), err)
		}
		clinics, err := svc.FindClinicsBySearchTerm(ctx, stranger.UserID, "")
		if err != nil || len(clinics) != 0 {
			t.Fatalf("find clinics = %d, %v, want none", len(clinics), err)
		}
		recentClinics, err := svc.FindRecentClinicsByUserID(ctx, stranger.UserID, 10)
		if err != nil || len(recentClinics) != 0 {
			t.Fatalf("recent clinics = %d, %v, want none", len(recentClinics), err)
		}
		for _, term := range []string{"Patient", "Clinic"} {
			if ids, err := svc.findPatientIDsBySearchTerm(ctx, stranger.UserID, term); err != nil || len(ids) != 0 {
				t.Fatalf("patient ids for %q = %v, %v, want none", term, ids, err)
			}
			if ids, err := svc.findClinicIDsBySearchTerm(ctx, stranger.UserID, term); err != nil || len(ids) != 0 {
				t.Fatalf("clinic ids for %q = %v, %v, want none", term, ids, err)
			}
			if rows, err := svc.FindPatientsBySearchTerm(ctx, stranger.UserID, term); err != nil || len(rows) != 0 {
				t.Fatalf("patients for %q = %d, %v, want none", term, len(rows), err)
			}
			if rows, err := svc.FindClinicsBySearchTerm(ctx, stranger.UserID, term); err != nil || len(rows) != 0 {
				t.Fatalf("clinics for %q = %d, %v, want none", term, len(rows), err)
			}
		}
	})

	t.Run("expired patient link is not found", func(t *testing.T) {
		expired := seedAppointment(t, svc, user, clinic, patient, "tok_expired", time.Now().Add(-2*models.PatientLinkGrace))
		if _, err := svc.TakeAppointmentByToken(ctx, expired.Token); !errors.Is(err, ant.ErrNotFound) {
			t.Fatalf("take expired token = %v, want ant.ErrNotFound", err)
		}
		if _, err := svc.TakeAppointmentByToken(ctx, apnt.Token); err != nil {
			t.Fatalf("take live token: %v", err)
		}
	})

	t.Run("deleted rows are left out", func(t *testing.T) {
		loaded, err := svc.TakeAppointmentByUIDAndUserID(ctx, user.ID, apnt.UID)
		if err != nil {
			t.Fatalf("take appointment: %v", err)
		}

		execSQL(t, svc, "UPDATE appointments SET deleted_at = CURRENT_TIMESTAMP WHERE uid = ?", apnt.UID)
		if _, err := svc.ConfirmAppointment(ctx, loaded); !errors.Is(err, ErrAppointmentChanged) {
			t.Fatalf("confirm deleted appointment = %v, want ErrAppointmentChanged", err)
		}
		found, err := svc.FindAppointmentsBy(ctx, user.ID, appointmentFilter{Timeframe: libtime.TimeframeMonth})
		if err != nil || len(found) != 1 || found[0].UID == apnt.UID {
			t.Fatalf("find appointments = %d, %v, want the deleted one left out", len(found), err)
		}

		execSQL(t, svc, "UPDATE patients SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", patient.ID)
		execSQL(t, svc, "UPDATE clinics SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", clinic.ID)
		if rows, err := svc.FindRecentClinicsByUserID(ctx, user.ID, 10); err != nil || len(rows) != 0 {
			t.Fatalf("recent clinics = %d, %v, want none", len(rows), err)
		}
		if rows, err := svc.FindRecentPatientsByUserID(ctx, user.ID, 10); err != nil || len(rows) != 0 {
			t.Fatalf("recent patients = %d, %v, want none", len(rows), err)
		}
		for _, term := range []string{"", "Patient", "Clinic"} {
			if rows, err := svc.FindPatientsBySearchTerm(ctx, user.ID, term); err != nil || len(rows) != 0 {
				t.Fatalf("patients for %q = %d, %v, want none", term, len(rows), err)
			}
			if rows, err := svc.FindClinicsBySearchTerm(ctx, user.ID, term); err != nil || len(rows) != 0 {
				t.Fatalf("clinics for %q = %d, %v, want none", term, len(rows), err)
			}
		}
	})
}

func TestFindPreviousAppointmentsReturnsTheLastDoneOne(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	ctx := context.Background()
	stranger := seedBystander(t, svc, user, clinic, patient)

	older := seedAppointment(t, svc, user, clinic, patient, "tok_older", time.Now().Add(-72*time.Hour))
	newer := seedAppointment(t, svc, user, clinic, patient, "tok_newer", time.Now().Add(-48*time.Hour))
	pending := seedAppointment(t, svc, user, clinic, patient, "tok_pending", time.Now().Add(-24*time.Hour))
	removed := seedAppointment(t, svc, user, clinic, patient, "tok_removed", time.Now().Add(-12*time.Hour))
	f := models.Appointments
	for _, a := range []models.Appointment{older, newer, removed} {
		if _, err := svc.DB.Appointments.Where(ant.Eq(&f.ID, a.ID)).Update(ctx, ant.Set(&f.Status, models.AppointmentDone)); err != nil {
			t.Fatalf("mark done: %v", err)
		}
	}
	execSQL(t, svc, "UPDATE appointments SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", removed.ID)
	_ = pending

	previous, err := svc.FindPreviousAppointmentsByPatientID(ctx, user.ID, patient.ID)
	if err != nil || len(previous) != 1 || previous[0].UID != newer.UID {
		t.Fatalf("previous appointments = %+v, %v, want only the newest live done appointment %s", previous, err, newer.UID)
	}

	previous, err = svc.FindPreviousAppointmentsByPatientID(ctx, user.ID, patient.ID+1)
	if err != nil || len(previous) != 0 {
		t.Fatalf("previous appointments of another patient = %+v, %v, want none", previous, err)
	}

	previous, err = svc.FindPreviousAppointmentsByPatientID(ctx, stranger.UserID, patient.ID)
	if err != nil || len(previous) != 0 {
		t.Fatalf("previous appointments for another user = %+v, %v, want none", previous, err)
	}
}

func TestReminderQueriesRespectBoundariesStatusesAndOwners(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	ctx := context.Background()

	now := time.Date(2030, 1, 2, 10, 0, 30, 0, time.UTC)
	end := now.Truncate(time.Minute).Add(reminderWindow)

	atStart := seedAppointment(t, svc, user, clinic, patient, "tok_at_start", now)
	atEnd := seedAppointment(t, svc, user, clinic, patient, "tok_at_end", end)
	inside := seedAppointment(t, svc, user, clinic, patient, "tok_inside", now.Add(time.Hour))
	afterEnd := seedAppointment(t, svc, user, clinic, patient, "tok_after_end", end.Add(time.Second))
	removed := seedAppointment(t, svc, user, clinic, patient, "tok_removed_due", now.Add(30*time.Minute))
	execSQL(t, svc, "UPDATE appointments SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", removed.ID)

	due, err := svc.findAppointmentsDueForReminder(ctx, now)
	if err != nil {
		t.Fatalf("find due appointments: %v", err)
	}
	got := map[string]bool{}
	for _, a := range due {
		got[a.UID] = true
	}
	if len(got) != 2 || !got[inside.UID] || !got[atEnd.UID] || got[atStart.UID] || got[afterEnd.UID] || got[removed.UID] {
		t.Fatalf("due appointments = %v, want only the one inside the window and the one at its end", got)
	}

	loaded, err := svc.takeAppointmentByUID(ctx, removed.UID)
	if !errors.Is(err, ant.ErrNotFound) {
		t.Fatalf("take deleted appointment for a job = %+v, %v, want ant.ErrNotFound", loaded, err)
	}
	loaded, err = svc.takeAppointmentByUID(ctx, inside.UID)
	if err != nil || loaded.Patient.ID != patient.ID || loaded.Clinic.ID != clinic.ID {
		t.Fatalf("take appointment for a job = %+v, %v, want patient and clinic loaded", loaded, err)
	}

	for _, status := range []models.NotificationStatus{models.NotificationSent, models.NotificationSuccess} {
		target := seedAppointment(t, svc, user, clinic, patient, "tok_status_"+string(status), now.Add(90*time.Minute))
		svc.appendNotification(ctx, target, models.Notification{Name: "appointment_reminder", Medium: models.NotificationMediumEmail, Status: status})

		reminded, err := svc.notificationSentAnyMedium(ctx, target, "appointment_reminder")
		if err != nil || !reminded {
			t.Fatalf("%s notification counted = %v, %v, want true", status, reminded, err)
		}
		since, err := svc.notificationSentSince(ctx, target, "appointment_reminder", time.Time{})
		if err != nil || !since {
			t.Fatalf("%s notification sent since = %v, %v, want true", status, since, err)
		}
		unreminded, err := svc.appointmentsToRemind(ctx, []models.Appointment{target})
		if err != nil || len(unreminded) != 0 {
			t.Fatalf("%s reminder left %d to remind, %v, want none", status, len(unreminded), err)
		}
	}

	notified := seedAppointment(t, svc, user, clinic, patient, "tok_other_type", now.Add(100*time.Minute))
	otherType := models.Notification{UID: models.NewUID(), Name: "appointment_reminder", Medium: models.NotificationMediumEmail, Status: models.NotificationSent, NotifiableID: notified.NotifiableID(), NotifiableType: "patients"}
	dbtest.Insert(t, &svc.DB.Notifications, &otherType)
	unreminded, err := svc.appointmentsToRemind(ctx, []models.Appointment{notified})
	if err != nil || len(unreminded) != 1 {
		t.Fatalf("a patient notification with the same id left %d to remind, %v, want the appointment still due", len(unreminded), err)
	}
	reminded, err := svc.notificationSentAnyMedium(ctx, notified, "appointment_reminder")
	if err != nil || reminded {
		t.Fatalf("a patient notification with the same id counted = %v, %v, want false", reminded, err)
	}
}

func TestPickerSearchFindsLiveMatchesOnly(t *testing.T) {
	svc, user, _, _ := newAppointmentServiceForTests(t)
	ctx := context.Background()

	patientNames := []string{"Alma Ruiz", "Alma Soto", "Bruno Diaz"}
	for _, name := range patientNames {
		patient := models.Patient{UserID: user.ID, Name: name, Age: 30, Phone: "555", Email: name + "@example.com"}
		dbtest.Insert(t, &svc.DB.Patients, &patient)
	}
	clinicNames := []string{"Alma Norte", "Alma Sur", "Zeta"}
	for _, name := range clinicNames {
		clinic := models.Clinic{UserID: user.ID, Name: name, Email: name + "@example.com", Phone: "123"}
		dbtest.Insert(t, &svc.DB.Clinics, &clinic)
	}
	execSQL(t, svc, "UPDATE patients SET deleted_at = CURRENT_TIMESTAMP WHERE name = ?", "Alma Soto")
	execSQL(t, svc, "UPDATE clinics SET deleted_at = CURRENT_TIMESTAMP WHERE name = ?", "Alma Sur")

	patients, err := svc.FindPatientsBySearchTerm(ctx, user.ID, "alma")
	if err != nil || len(patients) != 1 || patients[0].Name != "Alma Ruiz" {
		t.Fatalf("patients for alma = %v, %v, want only the live Alma Ruiz", patients, err)
	}
	clinics, err := svc.FindClinicsBySearchTerm(ctx, user.ID, "alma")
	if err != nil || len(clinics) != 1 || clinics[0].Name != "Alma Norte" {
		t.Fatalf("clinics for alma = %v, %v, want only the live Alma Norte", clinics, err)
	}
}

func TestListSearchFindsAppointmentsOfDeletedPatientsAndClinics(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	apnt := seedAppointment(t, svc, user, clinic, patient, "tok_search_deleted", time.Now().Add(time.Hour))
	execSQL(t, svc, "UPDATE patients SET deleted_at = CURRENT_TIMESTAMP, name = 'Almendra' WHERE id = ?", patient.ID)
	execSQL(t, svc, "UPDATE clinics SET deleted_at = CURRENT_TIMESTAMP, name = 'Centro' WHERE id = ?", clinic.ID)

	for _, term := range []string{"Almendra", "Centro"} {
		found, err := svc.FindAppointmentsBy(t.Context(), user.ID, appointmentFilter{Timeframe: libtime.TimeframeMonth, SearchTerm: term})
		if err != nil || len(found) != 1 || found[0].UID != apnt.UID {
			t.Errorf("search %q = %d appointments, %v, want the one it is listed on", term, len(found), err)
		}

		found, err = svc.FindAppointmentsBy(t.Context(), user.ID+1, appointmentFilter{Timeframe: libtime.TimeframeMonth, SearchTerm: term})
		if err != nil || len(found) != 0 {
			t.Errorf("another user's search %q = %d appointments, %v, want none", term, len(found), err)
		}
	}
}
