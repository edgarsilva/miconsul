package appointment

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log"
	"time"

	"miconsul/internal/jobs"
	"miconsul/internal/models"

	"github.com/skudra-go/ant"
)

const (
	BookedAlertJob      jobs.JobType = "appointment:booked_alert"
	RescheduledAlertJob jobs.JobType = "appointment:rescheduled_alert"
	ReminderJob         jobs.JobType = "appointment:reminder"
	ReminderSweepJob    jobs.JobType = "appointment:reminder_sweep"

	ReminderSweepCronspec = "@every 1m"
	reminderWindow        = 2 * time.Hour
)

type JobPayload struct {
	AppointmentID string `json:"appointment_id"`
}

type ReminderSweepPayload struct{}

func (s *service) bootstrapJobs() error {
	if s == nil {
		return nil
	}

	if err := s.registerReminderSweepHandler(); err != nil {
		if errors.Is(err, jobs.ErrRuntimeUnavailable) {
			return nil
		}
		return err
	}

	if err := s.registerBookedAlertHandler(); err != nil {
		if errors.Is(err, jobs.ErrRuntimeUnavailable) {
			return nil
		}
		return err
	}

	if err := s.registerRescheduledAlertHandler(); err != nil {
		if errors.Is(err, jobs.ErrRuntimeUnavailable) {
			return nil
		}
		return err
	}

	if err := s.registerReminderHandler(); err != nil {
		if errors.Is(err, jobs.ErrRuntimeUnavailable) {
			return nil
		}
		return err
	}

	if _, err := s.RegisterScheduledJob(ReminderSweepCronspec, ReminderSweepJob, ReminderSweepPayload{}); err != nil {
		if errors.Is(err, jobs.ErrRuntimeUnavailable) {
			return nil
		}
		return err
	}

	return nil
}

func (s *service) registerReminderSweepHandler() error {
	return s.RegisterJobHandler(ReminderSweepJob, s.handleReminderSweepJob)
}

func (s *service) registerBookedAlertHandler() error {
	return s.RegisterJobHandler(BookedAlertJob, s.handleBookedAlertJob)
}

func (s *service) registerRescheduledAlertHandler() error {
	return s.RegisterJobHandler(RescheduledAlertJob, s.handleRescheduledAlertJob)
}

func (s *service) registerReminderHandler() error {
	return s.RegisterJobHandler(ReminderJob, s.handleReminderJob)
}

func (s *service) handleReminderSweepJob(ctx context.Context, _ jobs.Job) error {
	appointments, err := s.findAppointmentsDueForReminder(ctx, time.Now())
	if err != nil {
		return fmt.Errorf("load appointments for reminder sweep: %w", err)
	}

	unreminded, err := s.appointmentsToRemind(ctx, appointments)
	if err != nil {
		return fmt.Errorf("reminder sweep: %w", err)
	}

	for _, appointment := range unreminded {
		if _, err := s.EnqueueJob(ctx, ReminderJob, JobPayload{AppointmentID: appointment.UID}); err != nil {
			log.Printf("appointment jobs: enqueue reminder failed for %s: %v", appointment.UID, err)
		}
	}

	return nil
}

func (s *service) handleReminderJob(ctx context.Context, job jobs.Job) error {
	payload := JobPayload{}
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return fmt.Errorf("decode reminder payload: %w", err)
	}
	if payload.AppointmentID == "" {
		return errors.New("appointment_id is required")
	}

	appointment, err := s.takeAppointmentByUIDAnyUser(ctx, payload.AppointmentID)
	if errors.Is(err, ant.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load appointment for reminder: %w", err)
	}
	if !appointment.AwaitingVisit() {
		return nil
	}

	unreminded, err := s.appointmentsToRemind(ctx, []models.Appointment{appointment})
	if err != nil {
		return fmt.Errorf("reminder job: %w", err)
	}
	if len(unreminded) == 0 {
		return nil
	}

	s.sendReminderNow(ctx, appointment)
	return nil
}

func (s *service) handleBookedAlertJob(ctx context.Context, job jobs.Job) error {
	payload := JobPayload{}
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return fmt.Errorf("decode booked alert payload: %w", err)
	}
	if payload.AppointmentID == "" {
		return errors.New("appointment_id is required")
	}

	appointment, err := s.takeAppointmentByUIDAnyUser(ctx, payload.AppointmentID)
	if errors.Is(err, ant.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load appointment for booked alert: %w", err)
	}
	if !appointment.AwaitingVisit() {
		return nil
	}

	sent, err := s.notificationSentAnyMedium(ctx, appointment, "appointment_booked")
	if err != nil {
		return fmt.Errorf("check booked notification status: %w", err)
	}
	if sent {
		return nil
	}

	s.sendBookedNow(ctx, appointment)
	return nil
}

func (s *service) handleRescheduledAlertJob(ctx context.Context, job jobs.Job) error {
	payload := JobPayload{}
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return fmt.Errorf("decode rescheduled alert payload: %w", err)
	}
	if payload.AppointmentID == "" {
		return errors.New("appointment_id is required")
	}

	appointment, err := s.takeAppointmentByUIDAnyUser(ctx, payload.AppointmentID)
	if errors.Is(err, ant.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load appointment for rescheduled alert: %w", err)
	}
	if !appointment.AwaitingVisit() {
		return nil
	}

	sent, err := s.notificationSentSince(ctx, appointment, "appointment_rescheduled", appointment.RescheduledAt)
	if err != nil {
		return fmt.Errorf("check rescheduled notification status: %w", err)
	}
	if sent {
		return nil
	}

	s.sendRescheduledNow(ctx, appointment)
	return nil
}

func (s *service) takeAppointmentByUIDAnyUser(ctx context.Context, appointmentUID string) (models.Appointment, error) {
	a := ant.Fields[models.Appointment]()
	row, err := s.DB.Ant.Appointments.
		Where(ant.Eq(&a.UID, appointmentUID), ant.IsNull(&a.DeletedAt)).
		First(ctx)
	if err != nil {
		return models.Appointment{}, fmt.Errorf("take appointment: %w", err)
	}

	loaded := []models.Appointment{*row}
	if err := s.findAppointmentRelations(ctx, loaded, false); err != nil {
		return models.Appointment{}, err
	}

	return loaded[0], nil
}

func (s *service) notificationSentAnyMedium(ctx context.Context, appointment models.Appointment, name string) (bool, error) {
	n := ant.Fields[models.Notification]()
	count, err := s.DB.Ant.Notifications.
		Where(ant.Eq(&n.Name, name), ant.In(&n.Status, models.NotificationSent, models.NotificationSuccess)).
		Scope(n.Of(appointment)).
		Count(ctx)
	if err != nil {
		return false, fmt.Errorf("count sent notifications: %w", err)
	}

	return count > 0, nil
}

// notificationSentSince reports whether a notification with the given name was
// sent for the appointment after since.
func (s *service) notificationSentSince(ctx context.Context, appointment models.Appointment, name string, since time.Time) (bool, error) {
	n := ant.Fields[models.Notification]()
	sent, err := s.DB.Ant.Notifications.
		Where(ant.Eq(&n.Name, name), ant.In(&n.Status, models.NotificationSent, models.NotificationSuccess)).
		Scope(n.Of(appointment)).
		All(ctx)
	if err != nil {
		return false, fmt.Errorf("find sent notifications: %w", err)
	}

	for _, notification := range sent {
		if notification.CreatedAt.After(since) {
			return true, nil
		}
	}

	return false, nil
}

// isDueForReminder reports whether the reminder sweep picks up an appointment
// booked at bookedAt.
func isDueForReminder(bookedAt, now time.Time) bool {
	start := now.UTC()
	end := start.Truncate(time.Minute).Add(reminderWindow)

	return bookedAt.After(start) && !bookedAt.After(end)
}

// appointmentsToRemind returns the appointments without a reminder sent since
// they were last rescheduled, or ever when never rescheduled.
func (s *service) appointmentsToRemind(ctx context.Context, appointments []models.Appointment) ([]models.Appointment, error) {
	notifiableIDs := make([]string, 0, len(appointments))
	for _, appointment := range appointments {
		if id := appointment.NotifiableID(); id != "" {
			notifiableIDs = append(notifiableIDs, id)
		}
	}
	if len(notifiableIDs) == 0 {
		return nil, nil
	}

	n := ant.Fields[models.Notification]()
	reminders, err := s.DB.Ant.Notifications.
		Where(
			ant.Eq(&n.NotifiableType, "appointments"),
			ant.Eq(&n.Name, "appointment_reminder"),
			ant.In(&n.Status, models.NotificationSent, models.NotificationSuccess),
			ant.In(&n.NotifiableID, notifiableIDs...),
		).
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("load sent reminders: %w", err)
	}

	lastReminded := make(map[string]time.Time, len(reminders))
	for _, reminder := range reminders {
		if reminder.CreatedAt.After(lastReminded[reminder.NotifiableID]) {
			lastReminded[reminder.NotifiableID] = reminder.CreatedAt
		}
	}

	unreminded := make([]models.Appointment, 0, len(appointments))
	for _, appointment := range appointments {
		id := appointment.NotifiableID()
		if id == "" {
			continue
		}
		if remindedAt, ok := lastReminded[id]; ok && remindedAt.After(appointment.RescheduledAt) {
			continue
		}
		unreminded = append(unreminded, appointment)
	}

	return unreminded, nil
}

// findAppointmentsDueForReminder returns appointments booked within the two
// hours after now.
func (s *service) findAppointmentsDueForReminder(ctx context.Context, now time.Time) ([]models.Appointment, error) {
	start := now.UTC()
	end := start.Truncate(time.Minute).Add(reminderWindow)

	a := ant.Fields[models.Appointment]()
	rows, err := s.DB.Ant.Appointments.
		Where(
			ant.Gt(&a.BookedAt, start),
			ant.Lte(&a.BookedAt, end),
			ant.In(&a.Status, models.AwaitingVisitStatuses...),
			ant.IsNull(&a.DeletedAt),
		).
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("find appointments due for reminder: %w", err)
	}

	appointments := make([]models.Appointment, 0, len(rows))
	for _, row := range rows {
		appointments = append(appointments, *row)
	}

	return appointments, nil
}
