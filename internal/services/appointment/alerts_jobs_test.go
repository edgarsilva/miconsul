package appointment

import (
	"context"
	"encoding/json/v2"
	"slices"
	"strconv"
	"testing"
	"time"

	"miconsul/internal/database/dbtest"
	"miconsul/internal/jobs"
	"miconsul/internal/models"

	"github.com/skudra-go/ant"
)

func TestSendReminderAlertExecutesWorkerPath(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)

	apnt := models.Appointment{
		UserID:    user.ID,
		ClinicID:  clinic.ID,
		PatientID: patient.ID,
		BookedAt:  time.Now().Add(time.Hour),
		Token:     "tok_reminder",
		Patient:   &patient,
		Duration:  30,
		Price:     500_00,
	}
	if err := svc.CreateAppointment(t.Context(), &apnt); err != nil {
		t.Fatalf("create appointment: %v", err)
	}

	if err := svc.SendReminderAlert(apnt); err != nil {
		t.Fatalf("expected reminder worker enqueue success, got %v", err)
	}
}

func TestFindAppointmentsDueForReminderComparesInUTC(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)

	mx, err := time.LoadLocation(models.DefaultTimezone)
	if err != nil {
		t.Fatalf("load %s: %v", models.DefaultTimezone, err)
	}
	now := time.Now().In(mx)

	bookings := map[string]time.Duration{
		"tok_soon":  time.Hour,
		"tok_later": 3 * time.Hour,
		"tok_past":  -time.Hour,
	}
	for token, in := range bookings {
		apnt := models.Appointment{
			UserID:    user.ID,
			ClinicID:  clinic.ID,
			PatientID: patient.ID,
			BookedAt:  now.Add(in),
			Token:     token,
			Duration:  30,
			Price:     500_00,
		}
		if err := svc.CreateAppointment(t.Context(), &apnt); err != nil {
			t.Fatalf("create appointment %s: %v", token, err)
		}
	}

	due, err := svc.findAppointmentsDueForReminder(t.Context(), now)
	if err != nil {
		t.Fatalf("find due appointments: %v", err)
	}
	if len(due) != 1 || due[0].Token != "tok_soon" {
		t.Fatalf("due = %d appointments %v, want only tok_soon", len(due), dueTokens(due))
	}
}

func TestHandleBookedAlertJobSkipsWhenAlreadySent(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)

	apnt := models.Appointment{
		UserID:    user.ID,
		ClinicID:  clinic.ID,
		PatientID: patient.ID,
		BookedAt:  time.Now().Add(time.Hour),
		Token:     "tok_booked",
		Patient:   &patient,
		Duration:  30,
		Price:     500_00,
	}
	if err := svc.CreateAppointment(t.Context(), &apnt); err != nil {
		t.Fatalf("create appointment: %v", err)
	}

	notification := models.Notification{
		Medium: models.NotificationMediumEmail,
		Name:   "appointment_booked",
		Status: models.NotificationSent,
		To:     patient.Email,
	}
	svc.appendNotification(t.Context(), apnt, notification)

	payload, err := json.Marshal(JobPayload{AppointmentID: apnt.UID})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	if err := svc.handleBookedAlertJob(context.Background(), jobs.Job{Payload: payload}); err != nil {
		t.Fatalf("expected idempotent skip, got %v", err)
	}
}

func TestAppendNotificationPersistsPrimaryKeyNotifiableID(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)

	apnt := models.Appointment{
		UserID:    user.ID,
		ClinicID:  clinic.ID,
		PatientID: patient.ID,
		BookedAt:  time.Now().Add(time.Hour),
		Token:     "tok_uid_persist",
		Patient:   &patient,
		Duration:  30,
		Price:     500_00,
	}
	if err := svc.CreateAppointment(t.Context(), &apnt); err != nil {
		t.Fatalf("create appointment: %v", err)
	}

	svc.appendNotification(t.Context(), apnt, models.Notification{
		Medium: models.NotificationMediumEmail,
		Name:   "appointment_booked",
		Status: models.NotificationSent,
		To:     patient.Email,
	})

	n := models.Notifications
	notification, err := svc.DB.Notifications.
		Where(ant.Eq(&n.Name, "appointment_booked"), ant.Eq(&n.To, patient.Email)).
		OrderByDesc(&n.ID).
		First(t.Context())
	if err != nil {
		t.Fatalf("load notification: %v", err)
	}

	if notification.NotifiableType != "appointments" {
		t.Fatalf("expected notifiable_type appointments, got %q", notification.NotifiableType)
	}
	wantID := strconv.FormatUint(uint64(apnt.ID), 10)
	if notification.NotifiableID != wantID {
		t.Fatalf("expected notifiable_id %q, got %q", wantID, notification.NotifiableID)
	}
}

func TestNotificationSentAnyMediumUsesPrimaryKeyNotifiableID(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)

	apnt := models.Appointment{
		UserID:    user.ID,
		ClinicID:  clinic.ID,
		PatientID: patient.ID,
		BookedAt:  time.Now().Add(time.Hour),
		Token:     "tok_legacy_numeric",
		Patient:   &patient,
		Duration:  30,
		Price:     500_00,
	}
	if err := svc.CreateAppointment(t.Context(), &apnt); err != nil {
		t.Fatalf("create appointment: %v", err)
	}

	legacy := models.Notification{
		Medium:         models.NotificationMediumEmail,
		Name:           "appointment_reminder",
		Status:         models.NotificationSent,
		To:             patient.Email,
		NotifiableID:   strconv.FormatUint(uint64(apnt.ID), 10),
		NotifiableType: "appointments",
		UID:            models.NewUID(),
	}
	dbtest.Insert(t, &svc.DB.Notifications, &legacy)

	sent, err := svc.notificationSentAnyMedium(t.Context(), apnt, "appointment_reminder")
	if err != nil {
		t.Fatalf("notificationSentAnyMedium returned error: %v", err)
	}
	if !sent {
		t.Fatalf("expected reminder to be treated as already sent")
	}
}

func dueTokens(appointments []models.Appointment) []string {
	tokens := make([]string, 0, len(appointments))
	for _, a := range appointments {
		tokens = append(tokens, a.Token)
	}
	return tokens
}

func TestFindAppointmentsDueForReminderSkipsVisitsNoLongerAwaited(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)

	statuses := []models.AppointmentStatus{
		models.AppointmentPending,
		models.AppointmentConfirmed,
		models.AppointmentInProgress,
		models.AppointmentDone,
		models.AppointmentCanceled,
	}
	for _, status := range statuses {
		apnt := models.Appointment{
			UserID:    user.ID,
			ClinicID:  clinic.ID,
			PatientID: patient.ID,
			BookedAt:  time.Now().Add(time.Hour),
			Token:     "tok_" + string(status),
			Status:    status,
			Duration:  30,
			Price:     500_00,
		}
		if err := svc.CreateAppointment(t.Context(), &apnt); err != nil {
			t.Fatalf("create %s appointment: %v", status, err)
		}
	}

	due, err := svc.findAppointmentsDueForReminder(t.Context(), time.Now())
	if err != nil {
		t.Fatalf("find due appointments: %v", err)
	}
	got := dueTokens(due)
	if len(got) != 2 || !slices.Contains(got, "tok_pending") || !slices.Contains(got, "tok_confirmed") {
		t.Fatalf("due = %v, want only tok_pending and tok_confirmed", got)
	}
}

func TestAlertJobsSendNothingForCanceledAppointments(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)

	enableEmailNotifications(t, svc, &patient)

	runJobs := func(t *testing.T, status models.AppointmentStatus) int64 {
		t.Helper()

		apnt := models.Appointment{
			UserID:    user.ID,
			ClinicID:  clinic.ID,
			PatientID: patient.ID,
			BookedAt:  time.Now().Add(time.Hour),
			Token:     "tok_jobs_" + string(status),
			Status:    status,
			Duration:  30,
			Price:     500_00,
		}
		if err := svc.CreateAppointment(t.Context(), &apnt); err != nil {
			t.Fatalf("create appointment: %v", err)
		}

		payload, err := json.Marshal(JobPayload{AppointmentID: apnt.UID})
		if err != nil {
			t.Fatalf("marshal payload: %v", err)
		}
		job := jobs.Job{Payload: payload}
		if err := svc.handleReminderJob(t.Context(), job); err != nil {
			t.Fatalf("reminder job: %v", err)
		}
		if err := svc.handleBookedAlertJob(t.Context(), job); err != nil {
			t.Fatalf("booked alert job: %v", err)
		}

		attempts := countNotifications(t, svc, apnt, "")
		return attempts
	}

	if attempts := runJobs(t, models.AppointmentConfirmed); attempts == 0 {
		t.Fatalf("expected the jobs to try sending for a confirmed appointment")
	}
	if attempts := runJobs(t, models.AppointmentCanceled); attempts != 0 {
		t.Fatalf("expected no send attempts for a canceled appointment, got %d", attempts)
	}
}

func TestAlertJobsSendNothingToADeletedPatient(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	enableEmailNotifications(t, svc, &patient)

	apnt := seedAppointment(t, svc, user, clinic, patient, "tok_deleted_patient_jobs", time.Now().Add(time.Hour))
	execSQL(t, svc, "UPDATE appointments SET enable_notifications = 1, via_email = 1 WHERE id = ?", apnt.ID)
	execSQL(t, svc, "UPDATE patients SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", patient.ID)

	payload, err := json.Marshal(JobPayload{AppointmentID: apnt.UID})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	for name, handle := range map[string]func(context.Context, jobs.Job) error{
		"reminder":    svc.handleReminderJob,
		"booked":      svc.handleBookedAlertJob,
		"rescheduled": svc.handleRescheduledAlertJob,
	} {
		if err := handle(t.Context(), jobs.Job{Payload: payload}); err != nil {
			t.Errorf("%s job: %v", name, err)
		}
	}
	if attempts := countNotifications(t, svc, apnt, ""); attempts != 0 {
		t.Fatalf("send attempts = %d, want none for a deleted patient", attempts)
	}
}

func TestAppointmentsToRemindCountsOnlyRemindersSinceReschedule(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)

	create := func(token string) models.Appointment {
		t.Helper()
		apnt := models.Appointment{
			UserID:    user.ID,
			ClinicID:  clinic.ID,
			PatientID: patient.ID,
			BookedAt:  time.Now().Add(time.Hour),
			Token:     token,
			Duration:  30,
			Price:     500_00,
		}
		if err := svc.CreateAppointment(t.Context(), &apnt); err != nil {
			t.Fatalf("create %s: %v", token, err)
		}
		return apnt
	}
	remind := func(apnt models.Appointment) {
		t.Helper()
		svc.appendNotification(t.Context(), apnt, models.Notification{
			Medium: models.NotificationMediumEmail,
			Name:   "appointment_reminder",
			Status: models.NotificationSent,
			To:     patient.Email,
		})
	}

	neverMoved := create("tok_never_moved")
	remind(neverMoved)

	movedAfterReminder := create("tok_moved_after_reminder")
	remind(movedAfterReminder)
	rescheduleForTest(t, svc, movedAfterReminder)

	remindedAfterMove := create("tok_reminded_after_move")
	rescheduleForTest(t, svc, remindedAfterMove)
	remind(remindedAfterMove)

	neverReminded := create("tok_never_reminded")

	var appointments []models.Appointment
	for _, apnt := range []models.Appointment{neverMoved, movedAfterReminder, remindedAfterMove, neverReminded} {
		loaded, err := svc.TakeAppointmentByUIDAndUserID(t.Context(), user.ID, apnt.UID)
		if err != nil {
			t.Fatalf("load %s: %v", apnt.Token, err)
		}
		appointments = append(appointments, loaded)
	}

	unreminded, err := svc.appointmentsToRemind(t.Context(), appointments)
	if err != nil {
		t.Fatalf("appointmentsToRemind: %v", err)
	}
	got := dueTokens(unreminded)
	slices.Sort(got)
	want := []string{"tok_moved_after_reminder", "tok_never_reminded"}
	if !slices.Equal(got, want) {
		t.Fatalf("to remind = %v, want %v", got, want)
	}
}

func TestReminderJobRemindsAgainAfterReschedule(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)

	enableEmailNotifications(t, svc, &patient)

	apnt := models.Appointment{
		UserID:    user.ID,
		ClinicID:  clinic.ID,
		PatientID: patient.ID,
		BookedAt:  time.Now().Add(time.Hour),
		Token:     "tok_reschedule_job",
		Duration:  30,
		Price:     500_00,
	}
	if err := svc.CreateAppointment(t.Context(), &apnt); err != nil {
		t.Fatalf("create appointment: %v", err)
	}
	svc.appendNotification(t.Context(), apnt, models.Notification{
		Medium: models.NotificationMediumEmail,
		Name:   "appointment_reminder",
		Status: models.NotificationSent,
		To:     patient.Email,
	})

	payload, err := json.Marshal(JobPayload{AppointmentID: apnt.UID})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	job := jobs.Job{Payload: payload}
	reminderAttempts := func() int64 {
		t.Helper()
		n := countNotifications(t, svc, apnt, "appointment_reminder")
		return n
	}

	if err := svc.handleReminderJob(t.Context(), job); err != nil {
		t.Fatalf("reminder job: %v", err)
	}
	if n := reminderAttempts(); n != 1 {
		t.Fatalf("expected no new reminder before a reschedule, got %d reminders", n)
	}

	rescheduleForTest(t, svc, apnt)
	if err := svc.handleReminderJob(t.Context(), job); err != nil {
		t.Fatalf("reminder job after reschedule: %v", err)
	}
	if n := reminderAttempts(); n < 2 {
		t.Fatalf("expected a new reminder attempt after the reschedule, got %d reminders", n)
	}
}

// rescheduleForTest moves apnt 30 minutes later through the update service,
// stamping RescheduledAt as HandleUpdate does.
func rescheduleForTest(t *testing.T, svc *service, apnt models.Appointment) {
	t.Helper()

	bookedAt := apnt.BookedAt.Add(30 * time.Minute).UTC()
	updates := appointmentUpdates{
		BookedAt:      bookedAt,
		RescheduledAt: time.Now().UTC(),
		BookedYear:    bookedAt.Year(),
		BookedMonth:   int(bookedAt.Month()),
		BookedDay:     bookedAt.Day(),
		BookedHour:    bookedAt.Hour(),
		BookedMinute:  bookedAt.Minute(),
		ClinicID:      apnt.ClinicID,
		PatientID:     apnt.PatientID,
		Duration:      30,
		Price:         500_00,
	}
	if err := svc.UpdateAppointmentByID(t.Context(), apnt.UserID, apnt.UID, updates); err != nil {
		t.Fatalf("reschedule %s: %v", apnt.Token, err)
	}
}

func TestIsDueForReminder(t *testing.T) {
	now := time.Date(2026, 12, 1, 15, 0, 30, 0, time.UTC)
	tests := []struct {
		name     string
		bookedAt time.Time
		want     bool
	}{
		{"in the past", now.Add(-time.Minute), false},
		{"right now", now, false},
		{"one minute ahead", now.Add(time.Minute), true},
		{"at the window end", time.Date(2026, 12, 1, 17, 0, 0, 0, time.UTC), true},
		{"after the window end", time.Date(2026, 12, 1, 17, 0, 1, 0, time.UTC), false},
		{"next week", now.Add(7 * 24 * time.Hour), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isDueForReminder(tt.bookedAt, now); got != tt.want {
				t.Errorf("isDueForReminder(%v) = %v, want %v", tt.bookedAt, got, tt.want)
			}
		})
	}
}

func TestRescheduledAlertJobNotifiesOncePerReschedule(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)

	enableEmailNotifications(t, svc, &patient)

	apnt := models.Appointment{
		UserID:    user.ID,
		ClinicID:  clinic.ID,
		PatientID: patient.ID,
		BookedAt:  time.Now().Add(72 * time.Hour),
		Token:     "tok_rescheduled_alert",
		Duration:  30,
		Price:     500_00,
	}
	if err := svc.CreateAppointment(t.Context(), &apnt); err != nil {
		t.Fatalf("create appointment: %v", err)
	}

	payload, err := json.Marshal(JobPayload{AppointmentID: apnt.UID})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	job := jobs.Job{Payload: payload}
	notices := func() int64 {
		t.Helper()
		n := countNotifications(t, svc, apnt, "appointment_rescheduled")
		return n
	}

	rescheduleForTest(t, svc, apnt)
	if err := svc.handleRescheduledAlertJob(t.Context(), job); err != nil {
		t.Fatalf("rescheduled alert job: %v", err)
	}
	if n := notices(); n != 1 {
		t.Fatalf("expected one send attempt after the reschedule, got %d", n)
	}

	svc.appendNotification(t.Context(), apnt, models.Notification{
		Medium: models.NotificationMediumEmail,
		Name:   "appointment_rescheduled",
		Status: models.NotificationSent,
		To:     patient.Email,
	})
	if err := svc.handleRescheduledAlertJob(t.Context(), job); err != nil {
		t.Fatalf("rescheduled alert job after a sent notice: %v", err)
	}
	if n := notices(); n != 2 {
		t.Fatalf("expected no new attempt once a notice was sent, got %d rows", n)
	}

	time.Sleep(20 * time.Millisecond)
	moved, err := svc.TakeAppointmentByUIDAndUserID(t.Context(), user.ID, apnt.UID)
	if err != nil {
		t.Fatalf("reload appointment: %v", err)
	}
	rescheduleForTest(t, svc, moved)
	if err := svc.handleRescheduledAlertJob(t.Context(), job); err != nil {
		t.Fatalf("rescheduled alert job after a second reschedule: %v", err)
	}
	if n := notices(); n != 3 {
		t.Fatalf("expected a new attempt after a second reschedule, got %d rows", n)
	}
}

func TestRescheduledAlertJobSkipsCanceledAppointments(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)

	enableEmailNotifications(t, svc, &patient)

	apnt := models.Appointment{
		UserID:    user.ID,
		ClinicID:  clinic.ID,
		PatientID: patient.ID,
		BookedAt:  time.Now().Add(72 * time.Hour),
		Token:     "tok_rescheduled_canceled",
		Status:    models.AppointmentCanceled,
		Duration:  30,
		Price:     500_00,
	}
	if err := svc.CreateAppointment(t.Context(), &apnt); err != nil {
		t.Fatalf("create appointment: %v", err)
	}
	rescheduleForTest(t, svc, apnt)

	payload, err := json.Marshal(JobPayload{AppointmentID: apnt.UID})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	if err := svc.handleRescheduledAlertJob(t.Context(), jobs.Job{Payload: payload}); err != nil {
		t.Fatalf("rescheduled alert job: %v", err)
	}

	attempts := countNotifications(t, svc, apnt, "")
	if attempts != 0 {
		t.Fatalf("expected no notice for a canceled appointment, got %d", attempts)
	}
}

func TestNotificationSentSinceCountsOnlyThatAppointment(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)

	notified := models.Appointment{UserID: user.ID, ClinicID: clinic.ID, PatientID: patient.ID, BookedAt: time.Now().Add(time.Hour), Token: "tok_since_notified", Duration: 30, Price: 50000}
	quiet := models.Appointment{UserID: user.ID, ClinicID: clinic.ID, PatientID: patient.ID, BookedAt: time.Now().Add(time.Hour), Token: "tok_since_quiet", Duration: 30, Price: 50000}
	for _, apnt := range []*models.Appointment{&notified, &quiet} {
		if err := svc.CreateAppointment(t.Context(), apnt); err != nil {
			t.Fatalf("create appointment: %v", err)
		}
	}
	svc.appendNotification(t.Context(), notified, models.Notification{
		Medium: models.NotificationMediumEmail,
		Name:   "appointment_rescheduled",
		Status: models.NotificationSent,
		To:     patient.Email,
	})

	since := time.Now().Add(-time.Hour)
	if sent, err := svc.notificationSentSince(t.Context(), notified, "appointment_rescheduled", since); err != nil || !sent {
		t.Fatalf("notified appointment sent = %t, %v, want true", sent, err)
	}
	if sent, err := svc.notificationSentSince(t.Context(), quiet, "appointment_rescheduled", since); err != nil || sent {
		t.Fatalf("quiet appointment sent = %t, %v, want false", sent, err)
	}
}

func TestAppendNotificationSkipsAnUnsavedAppointment(t *testing.T) {
	svc, _, _, patient := newAppointmentServiceForTests(t)

	svc.appendNotification(t.Context(), models.Appointment{}, models.Notification{
		Medium: models.NotificationMediumEmail,
		Name:   "appointment_booked",
		Status: models.NotificationSent,
		To:     patient.Email,
	})

	n, err := svc.DB.Notifications.Where().Count(t.Context())
	if err != nil || n != 0 {
		t.Fatalf("notifications = %d, %v, want none for an appointment without an id", n, err)
	}
}
