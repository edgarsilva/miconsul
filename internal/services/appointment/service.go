// Package appointment provides the appointments business logic.
package appointment

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"miconsul/internal/lib/libtime"
	"miconsul/internal/models"
	"miconsul/internal/server"

	"github.com/gofiber/fiber/v3/log"
	"github.com/skudra-go/ant"
)

type service struct {
	*server.Server
}

var (
	ErrIDRequired    = errors.New("id is required")
	ErrTokenRequired = errors.New("token is required")
	// ErrAppointmentChanged means the appointment's status changed after it
	// was loaded, so the action was not applied.
	ErrAppointmentChanged = errors.New("appointment changed since it was loaded")

	errFeedEventNoPatient = errors.New("appointment has no patient")
)

const (
	defaultWorkerContextTimeout  = 10 * time.Second
	defaultCronJobContextTimeout = 45 * time.Second
)

func New(s *server.Server) (*service, error) {
	if s == nil {
		return nil, errors.New("appointment service requires a non-nil server")
	}

	svc := &service{Server: s}
	if err := svc.bootstrapJobs(); err != nil {
		return nil, err
	}

	return svc, nil
}

func (s *service) TakePatientByUIDAndUserID(ctx context.Context, userID uint, patientUID string) (models.Patient, error) {
	patientUID = strings.TrimSpace(patientUID)
	if patientUID == "" {
		return models.Patient{}, ErrIDRequired
	}

	p := models.Patients
	patient, err := s.DB.Patients.
		Where(ant.Eq(&p.UID, patientUID), ant.Eq(&p.UserID, userID)).
		First(ctx)
	if err != nil {
		return models.Patient{}, fmt.Errorf("take patient: %w", err)
	}

	return *patient, nil
}

func (s *service) TakeClinicByUIDAndUserID(ctx context.Context, userID uint, clinicUID string) (models.Clinic, error) {
	clinicUID = strings.TrimSpace(clinicUID)
	if clinicUID == "" {
		return models.Clinic{}, ErrIDRequired
	}

	c := models.Clinics
	clinic, err := s.DB.Clinics.
		Where(ant.Eq(&c.UID, clinicUID), ant.Eq(&c.UserID, userID)).
		First(ctx)
	if err != nil {
		return models.Clinic{}, fmt.Errorf("take clinic: %w", err)
	}

	return *clinic, nil
}

func (s *service) CreateAppointment(ctx context.Context, appointment *models.Appointment) error {
	if appointment == nil {
		return errors.New("appointment is required")
	}

	if appointment.Status == "" {
		appointment.Status = models.AppointmentPending
	}

	appointment.BookedAt = appointment.BookedAt.UTC()
	if err := s.DB.Appointments.Insert(ctx, appointment); err != nil {
		return fmt.Errorf("create appointment: %w", err)
	}

	s.recordFeedEvent(ctx, appointment.UserID, appointment.UID, models.EventActionCreated)

	return nil
}

func (s *service) TakeAppointmentByUIDAndUserID(ctx context.Context, userID uint, appointmentUID string) (models.Appointment, error) {
	appointmentUID = strings.TrimSpace(appointmentUID)
	if appointmentUID == "" {
		return models.Appointment{}, ErrIDRequired
	}

	a := models.Appointments
	row, err := s.DB.Appointments.
		Where(ant.Eq(&a.UID, appointmentUID), ant.Eq(&a.UserID, userID)).
		Scope(a.WithPatientAndClinic()).
		First(ctx)
	if err != nil {
		return models.Appointment{}, fmt.Errorf("take appointment: %w", err)
	}
	return *row, nil
}

// FindPreviousAppointmentsByPatientID returns the patient's latest done
// appointment, or none.
func (s *service) FindPreviousAppointmentsByPatientID(ctx context.Context, userID, patientID uint) ([]models.Appointment, error) {
	a := models.Appointments
	rows, err := s.DB.Appointments.
		Where(ant.Eq(&a.UserID, userID), ant.Eq(&a.PatientID, patientID), ant.Eq(&a.Status, models.AppointmentDone)).
		OrderByDesc(&a.BookedAt).
		Limit(1).
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("find previous appointments: %w", err)
	}

	appointments := make([]models.Appointment, 0, len(rows))
	for _, row := range rows {
		appointments = append(appointments, *row)
	}

	return appointments, nil
}

// takeClinicIDForUpdate returns the id of the clinic with clinicUID for an
// update of appointment. The clinic the appointment already has is accepted
// even when deleted; any other must not be.
func (s *service) takeClinicIDForUpdate(ctx context.Context, appointment models.Appointment, clinicUID string) (uint, error) {
	if strings.TrimSpace(clinicUID) == appointment.Clinic.UID {
		return appointment.ClinicID, nil
	}

	clinic, err := s.TakeClinicByUIDAndUserID(ctx, appointment.UserID, clinicUID)

	return clinic.ID, err
}

// takePatientIDForUpdate returns the id of the patient with patientUID for an
// update of appointment. The patient the appointment already has is accepted
// even when deleted; any other must not be.
func (s *service) takePatientIDForUpdate(ctx context.Context, appointment models.Appointment, patientUID string) (uint, error) {
	if strings.TrimSpace(patientUID) == appointment.Patient.UID {
		return appointment.PatientID, nil
	}

	patient, err := s.TakePatientByUIDAndUserID(ctx, appointment.UserID, patientUID)

	return patient.ID, err
}

func (s *service) UpdateAppointmentByID(ctx context.Context, userID uint, appointmentID string, updates appointmentUpdates) error {
	appointmentID = strings.TrimSpace(appointmentID)
	if appointmentID == "" {
		return ErrIDRequired
	}

	if err := updates.validate(); err != nil {
		return fmt.Errorf("validate appointment: %w", err)
	}

	a := models.Appointments
	assignments := []ant.Assignment{
		ant.Set(&a.BookedAt, updates.BookedAt.UTC()),
		ant.Set(&a.BookedYear, updates.BookedYear),
		ant.Set(&a.BookedMonth, updates.BookedMonth),
		ant.Set(&a.BookedDay, updates.BookedDay),
		ant.Set(&a.BookedHour, updates.BookedHour),
		ant.Set(&a.BookedMinute, updates.BookedMinute),
		ant.Set(&a.Price, updates.Price),
		ant.Set(&a.ClinicID, updates.ClinicID),
		ant.Set(&a.PatientID, updates.PatientID),
		ant.Set(&a.Duration, updates.Duration),
	}
	if !updates.RescheduledAt.IsZero() {
		assignments = append(assignments, ant.Set(&a.RescheduledAt, updates.RescheduledAt.UTC()))
	}

	rowsAffected, err := s.DB.Appointments.
		Where(ant.Eq(&a.UID, appointmentID), ant.Eq(&a.UserID, userID)).
		Update(ctx, assignments...)
	if err != nil {
		return fmt.Errorf("update appointment: %w", err)
	}
	if rowsAffected != 1 {
		return ant.ErrNotFound
	}

	s.recordFeedEvent(ctx, userID, appointmentID, models.EventActionUpdated)
	return nil
}

func (s *service) CompleteAppointmentByID(ctx context.Context, userID uint, appointmentID string, updates appointmentCompleteUpdates) error {
	appointmentID = strings.TrimSpace(appointmentID)
	if appointmentID == "" {
		return ErrIDRequired
	}

	if !updates.Status.IsValid() {
		return errors.New("invalid appointment status")
	}

	a := models.Appointments
	rowsAffected, err := s.DB.Appointments.
		Where(ant.Eq(&a.UID, appointmentID), ant.Eq(&a.UserID, userID)).
		Update(ctx,
			ant.Set(&a.Status, updates.Status),
			ant.Set(&a.DoneAt, updates.DoneAt),
			ant.Set(&a.Observations, updates.Observations),
			ant.Set(&a.Conclusions, updates.Conclusions),
			ant.Set(&a.Summary, updates.Summary),
			ant.Set(&a.Notes, updates.Notes),
		)
	if err != nil {
		return fmt.Errorf("complete appointment: %w", err)
	}
	if rowsAffected != 1 {
		return ant.ErrNotFound
	}

	s.recordFeedEvent(ctx, userID, appointmentID, models.EventActionCompleted)
	return nil
}

func (s *service) UpdateAppointmentSessionByID(ctx context.Context, userID uint, appointmentID string, updates appointmentSessionUpdates) error {
	appointmentID = strings.TrimSpace(appointmentID)
	if appointmentID == "" {
		return ErrIDRequired
	}

	a := models.Appointments
	rowsAffected, err := s.DB.Appointments.
		Where(ant.Eq(&a.UID, appointmentID), ant.Eq(&a.UserID, userID)).
		Update(ctx,
			ant.Set(&a.Observations, updates.Observations),
			ant.Set(&a.Conclusions, updates.Conclusions),
			ant.Set(&a.Summary, updates.Summary),
			ant.Set(&a.Notes, updates.Notes),
		)
	if err != nil {
		return fmt.Errorf("update appointment session: %w", err)
	}
	if rowsAffected != 1 {
		return ant.ErrNotFound
	}

	s.recordFeedEvent(ctx, userID, appointmentID, models.EventActionUpdated)
	return nil
}

func (s *service) StartAppointmentSessionByID(ctx context.Context, userID uint, appointmentID string) error {
	appointmentID = strings.TrimSpace(appointmentID)
	if appointmentID == "" {
		return ErrIDRequired
	}

	a := models.Appointments
	rowsAffected, err := s.DB.Appointments.
		Where(ant.Eq(&a.UID, appointmentID), ant.Eq(&a.UserID, userID)).
		Update(ctx, ant.Set(&a.Status, models.AppointmentInProgress))
	if err != nil {
		return fmt.Errorf("start appointment session: %w", err)
	}
	if rowsAffected != 1 {
		return ant.ErrNotFound
	}

	s.recordFeedEvent(ctx, userID, appointmentID, models.EventActionUpdated)
	return nil
}

func (s *service) PauseAppointmentSessionByID(ctx context.Context, userID uint, appointmentID string) error {
	appointmentID = strings.TrimSpace(appointmentID)
	if appointmentID == "" {
		return ErrIDRequired
	}

	a := models.Appointments
	rowsAffected, err := s.DB.Appointments.
		Where(ant.Eq(&a.UID, appointmentID), ant.Eq(&a.UserID, userID)).
		Update(ctx,
			ant.Set(&a.Status, models.AppointmentPending),
			ant.Set(&a.PendingAt, time.Now().UTC()),
		)
	if err != nil {
		return fmt.Errorf("pause appointment session: %w", err)
	}
	if rowsAffected != 1 {
		return ant.ErrNotFound
	}

	s.recordFeedEvent(ctx, userID, appointmentID, models.EventActionUpdated)
	return nil
}

func (s *service) CancelAppointmentByID(ctx context.Context, userID uint, appointmentID string, updates appointmentCancelUpdates) error {
	appointmentID = strings.TrimSpace(appointmentID)
	if appointmentID == "" {
		return ErrIDRequired
	}

	if !updates.Status.IsValid() {
		return errors.New("invalid appointment status")
	}

	a := models.Appointments
	rowsAffected, err := s.DB.Appointments.
		Where(ant.Eq(&a.UID, appointmentID), ant.Eq(&a.UserID, userID)).
		Update(ctx,
			ant.Set(&a.Status, updates.Status),
			ant.Set(&a.CanceledAt, updates.CanceledAt),
		)
	if err != nil {
		return fmt.Errorf("cancel appointment: %w", err)
	}
	if rowsAffected != 1 {
		return ant.ErrNotFound
	}

	s.recordFeedEvent(ctx, userID, appointmentID, models.EventActionCanceled)
	return nil
}

func (s *service) DeleteAppointmentByID(ctx context.Context, userID uint, appointmentID string) error {
	appointmentID = strings.TrimSpace(appointmentID)
	if appointmentID == "" {
		return ErrIDRequired
	}

	s.recordFeedEvent(ctx, userID, appointmentID, models.EventActionDeleted)

	a := models.Appointments
	rowsAffected, err := s.DB.Appointments.
		Where(ant.Eq(&a.UID, appointmentID), ant.Eq(&a.UserID, userID)).
		Delete(ctx)
	if err != nil {
		return fmt.Errorf("delete appointment: %w", err)
	}
	if rowsAffected != 1 {
		return ant.ErrNotFound
	}

	return nil
}

func (s *service) TakeAppointmentByToken(ctx context.Context, token string) (models.Appointment, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return models.Appointment{}, ErrTokenRequired
	}

	a := models.Appointments
	row, err := s.DB.Appointments.
		Where(ant.Eq(&a.Token, token), ant.Gt(&a.BookedAt, patientLinkValidAfter())).
		Scope(a.WithPatientAndClinic()).
		IncludeOne(&a.User).
		First(ctx)
	if err != nil {
		return models.Appointment{}, fmt.Errorf("take appointment by token: %w", err)
	}

	return *row, nil
}

// ConfirmAppointment marks a loaded appointment as confirmed by its patient
// and records a feed event. Confirming an already confirmed appointment is a
// no-op. It returns ErrAppointmentChanged when the status changed since the
// appointment was loaded.
func (s *service) ConfirmAppointment(ctx context.Context, appointment models.Appointment) (models.Appointment, error) {
	if appointment.Status == models.AppointmentConfirmed {
		return appointment, nil
	}

	now := time.Now().UTC()
	if err := s.setAppointmentStatus(ctx, appointment, models.AppointmentConfirmed, func(a *models.Appointment) *time.Time { return &a.ConfirmedAt }, now); err != nil {
		return appointment, err
	}
	appointment.Status = models.AppointmentConfirmed
	appointment.ConfirmedAt = now

	return appointment, s.recordPatientFeedEvent(ctx, appointment, models.EventActionConfirmed)
}

// CancelAppointment marks a loaded appointment as canceled by its patient and
// records a feed event. Canceling an already canceled appointment is a no-op.
// It returns ErrAppointmentChanged when the status changed since the
// appointment was loaded.
func (s *service) CancelAppointment(ctx context.Context, appointment models.Appointment) (models.Appointment, error) {
	if appointment.Status == models.AppointmentCanceled {
		return appointment, nil
	}

	now := time.Now().UTC()
	if err := s.setAppointmentStatus(ctx, appointment, models.AppointmentCanceled, func(a *models.Appointment) *time.Time { return &a.CanceledAt }, now); err != nil {
		return appointment, err
	}
	appointment.Status = models.AppointmentCanceled
	appointment.CanceledAt = now

	return appointment, s.recordPatientFeedEvent(ctx, appointment, models.EventActionCanceled)
}

// RequestAppointmentDateChange marks a loaded appointment as pending a new
// date and records a feed event. It returns ErrAppointmentChanged when the
// status changed since the appointment was loaded.
func (s *service) RequestAppointmentDateChange(ctx context.Context, appointment models.Appointment) (models.Appointment, error) {
	now := time.Now().UTC()
	if err := s.setAppointmentStatus(ctx, appointment, models.AppointmentPending, func(a *models.Appointment) *time.Time { return &a.PendingAt }, now); err != nil {
		return appointment, err
	}
	appointment.Status = models.AppointmentPending
	appointment.PendingAt = now

	return appointment, s.recordPatientFeedEvent(ctx, appointment, models.EventActionChanged)
}

// recordFeedEvent records an appointment feed event. It is best-effort: a
// failure is logged and doesn't affect the appointment change.
func (s *service) recordFeedEvent(ctx context.Context, userID uint, appointmentUID string, action models.EventAction) {
	if appointmentUID == "" {
		return
	}

	appointment, err := s.TakeAppointmentByUIDAndUserID(ctx, userID, appointmentUID)
	if errors.Is(err, ant.ErrNotFound) {
		return
	}
	if err != nil {
		log.Warnf("record %s feed event for appointment %s: %v", action, appointmentUID, err)
		return
	}
	if appointment.Patient.ID == 0 {
		log.Warnf("record %s feed event for appointment %s: %v", action, appointmentUID, errFeedEventNoPatient)
		return
	}

	var actorName, actorID string
	if userID > 0 {
		user, err := s.DB.Users.Where(ant.Eq(&models.Users.ID, userID)).First(ctx)
		if err == nil {
			actorName = user.Name
			actorID = user.UID
		}
	}
	if actorName == "" {
		actorName = "Miconsul"
	}

	event := models.NewFeedEvent(action, actorName, actorID, "/users/"+actorID, appointment)
	if err := s.DB.FeedEvents.Insert(ctx, &event); err != nil {
		log.Warnf("record %s feed event for appointment %s: %v", action, appointmentUID, err)
	}
}

// appointmentFilter narrows FindAppointmentsBy; zero fields add no condition,
// except an empty Timeframe, which means day.
type appointmentFilter struct {
	PatientUID string
	ClinicUID  string
	Timeframe  libtime.Timeframe
	SearchTerm string
	Statuses   []models.AppointmentStatus
}

// FindAppointmentsBy returns up to 20 of the user's appointments matching f,
// newest first.
func (s *service) FindAppointmentsBy(ctx context.Context, userID uint, f appointmentFilter) ([]models.Appointment, error) {
	a := models.Appointments
	query := s.DB.Appointments.Where(ant.Eq(&a.UserID, userID))

	if f.PatientUID != "" {
		p := models.Patients
		patientIDs := ant.SubOf(s.DB.Patients.WithDeleted().Where(ant.Eq(&p.UID, f.PatientUID)), &p.ID)
		query = query.Where(ant.InSub(&a.PatientID, patientIDs))
	}

	if f.ClinicUID != "" {
		c := models.Clinics
		clinicIDs := ant.SubOf(s.DB.Clinics.WithDeleted().Where(ant.Eq(&c.UID, f.ClinicUID)), &c.ID)
		query = query.Where(ant.InSub(&a.ClinicID, clinicIDs))
	}

	searchTerm := strings.TrimSpace(f.SearchTerm)
	if searchTerm != "" {
		patientIDs, err := s.findPatientIDsBySearchTerm(ctx, userID, searchTerm)
		if err != nil {
			return nil, err
		}

		clinicIDs, err := s.findClinicIDsBySearchTerm(ctx, userID, searchTerm)
		if err != nil {
			return nil, err
		}

		if len(patientIDs) == 0 && len(clinicIDs) == 0 {
			return []models.Appointment{}, nil
		}

		query = query.Where(ant.Or(ant.In(&a.PatientID, patientIDs...), ant.In(&a.ClinicID, clinicIDs...)))
	}

	rows, err := query.
		Scope(a.BookedIn(f.Timeframe), a.WithStatus(f.Statuses...), a.WithPatientAndClinic()).
		OrderByDesc(&a.BookedAt).
		Limit(20).
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("find appointments: %w", err)
	}

	appointments := make([]models.Appointment, 0, len(rows))
	for _, row := range rows {
		appointments = append(appointments, *row)
	}

	return appointments, nil
}

// findPatientIDsBySearchTerm returns the ids of the user's patients that match
// searchTerm, deleted ones included.
func (s *service) findPatientIDsBySearchTerm(ctx context.Context, userID uint, searchTerm string) ([]uint, error) {
	if searchTerm == "" {
		return []uint{}, nil
	}

	p := models.Patients
	query := s.DB.Patients.WithDeleted().Where(ant.Eq(&p.UserID, userID)).Limit(50)
	rows, err := p.SearchByTerm(query, searchTerm).All(ctx)
	if err != nil {
		return nil, fmt.Errorf("find patient ids by search: %w", err)
	}

	ids := make([]uint, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}

	return ids, nil
}

// findClinicIDsBySearchTerm returns the ids of the user's clinics that match
// searchTerm, deleted ones included.
func (s *service) findClinicIDsBySearchTerm(ctx context.Context, userID uint, searchTerm string) ([]uint, error) {
	if searchTerm == "" {
		return []uint{}, nil
	}

	c := models.Clinics
	query := s.DB.Clinics.WithDeleted().Where(ant.Eq(&c.UserID, userID)).Limit(50)
	rows, err := c.SearchByTerm(query, searchTerm).All(ctx)
	if err != nil {
		return nil, fmt.Errorf("find clinic ids by search: %w", err)
	}

	ids := make([]uint, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}

	return ids, nil
}

func (s *service) FindClinicsBySearchTerm(ctx context.Context, userID uint, searchTerm string) ([]models.Clinic, error) {
	searchTerm = strings.TrimSpace(searchTerm)

	c := models.Clinics
	query := s.DB.Clinics.Where(ant.Eq(&c.UserID, userID)).Limit(10)
	if searchTerm != "" {
		clinics, err := c.SearchByTerm(query, searchTerm).All(ctx)
		if err != nil {
			return []models.Clinic{}, fmt.Errorf("search clinics: %w", err)
		}

		return clinics, nil
	}

	rows, err := query.OrderByDesc(&c.CreatedAt).All(ctx)
	if err != nil {
		return []models.Clinic{}, fmt.Errorf("find newest clinics: %w", err)
	}

	clinics := make([]models.Clinic, 0, len(rows))
	for _, row := range rows {
		clinics = append(clinics, *row)
	}

	return clinics, nil
}

func (s *service) FindRecentClinicsByUserID(ctx context.Context, userID uint, limit int) ([]models.Clinic, error) {
	c := models.Clinics
	rows, err := s.DB.Clinics.
		Where(ant.Eq(&c.UserID, userID)).
		OrderByDesc(&c.CreatedAt).
		Limit(limit).
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("find recent clinics: %w", err)
	}

	clinics := make([]models.Clinic, 0, len(rows))
	for _, row := range rows {
		clinics = append(clinics, *row)
	}

	return clinics, nil
}

func (s *service) FindPatientsBySearchTerm(ctx context.Context, userID uint, searchTerm string) ([]models.Patient, error) {
	searchTerm = strings.TrimSpace(searchTerm)

	p := models.Patients
	query := s.DB.Patients.Where(ant.Eq(&p.UserID, userID)).Limit(10)
	if searchTerm != "" {
		patients, err := p.SearchByTerm(query, searchTerm).All(ctx)
		if err != nil {
			return []models.Patient{}, fmt.Errorf("search patients: %w", err)
		}

		return patients, nil
	}

	rows, err := query.OrderByDesc(&p.CreatedAt).All(ctx)
	if err != nil {
		return []models.Patient{}, fmt.Errorf("find newest patients: %w", err)
	}

	patients := make([]models.Patient, 0, len(rows))
	for _, row := range rows {
		patients = append(patients, *row)
	}

	return patients, nil
}

func (s *service) FindRecentPatientsByUserID(ctx context.Context, userID uint, limit int) ([]models.Patient, error) {
	p := models.Patients
	rows, err := s.DB.Patients.
		Where(ant.Eq(&p.UserID, userID)).
		OrderByDesc(&p.CreatedAt).
		Limit(limit).
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("find recent patients: %w", err)
	}

	patients := make([]models.Patient, 0, len(rows))
	for _, row := range rows {
		patients = append(patients, *row)
	}

	return patients, nil
}

// patientLinkValidAfter is the earliest appointment time a patient link still
// works for.
func patientLinkValidAfter() time.Time {
	return time.Now().UTC().Add(-models.PatientLinkGrace)
}

// setAppointmentStatus sets status and stamps the time field stamp selects with
// at, only while the appointment still has the status it was loaded with.
func (s *service) setAppointmentStatus(ctx context.Context, appointment models.Appointment, status models.AppointmentStatus, stamp func(*models.Appointment) *time.Time, at time.Time) error {
	a := models.Appointments
	rowsAffected, err := s.DB.Appointments.
		Where(ant.Eq(&a.ID, appointment.ID), ant.Eq(&a.UserID, appointment.UserID), ant.Eq(&a.Status, appointment.Status)).
		Update(ctx, ant.Set(&a.Status, status), ant.Set(stamp(a), at))
	if err != nil {
		return fmt.Errorf("set appointment status: %w", err)
	}
	if rowsAffected != 1 {
		return ErrAppointmentChanged
	}

	return nil
}

// recordPatientFeedEvent records an action the patient took on the
// appointment. It logs and records nothing when the patient's row is gone.
func (s *service) recordPatientFeedEvent(ctx context.Context, appointment models.Appointment, action models.EventAction) error {
	actorName := appointment.Patient.Name
	if actorName == "" {
		actorName = "Miconsul"
	}
	if appointment.Patient.ID == 0 {
		log.Warnf("record %s feed event for appointment %s: %v", action, appointment.UID, errFeedEventNoPatient)
		return nil
	}

	event := models.NewFeedEvent(action, actorName, appointment.Patient.UID, "/patients/"+appointment.Patient.UID, appointment)
	if err := s.DB.FeedEvents.Insert(ctx, &event); err != nil {
		return fmt.Errorf("record feed event: %w", err)
	}

	return nil
}

// ensureClinicListed appends clinic to clinics when it isn't listed, so the
// picker can show it as selected. A zero clinic is ignored.
func ensureClinicListed(clinics []models.Clinic, clinic models.Clinic) []models.Clinic {
	listed := slices.ContainsFunc(clinics, func(cl models.Clinic) bool { return cl.ID == clinic.ID })
	if clinic.ID == 0 || listed {
		return clinics
	}

	return append(clinics, clinic)
}

// ensurePatientListed appends patient to patients when it isn't listed, so
// the picker can show it as selected. A zero patient is ignored.
func ensurePatientListed(patients []models.Patient, patient models.Patient) []models.Patient {
	listed := slices.ContainsFunc(patients, func(p models.Patient) bool { return p.ID == patient.ID })
	if patient.ID == 0 || listed {
		return patients
	}

	return append(patients, patient)
}

// takePatientOrZero returns the user's patient with patientUID, deleted or not,
// or a zero Patient when patientUID is blank.
func (s *service) takePatientOrZero(ctx context.Context, userID uint, patientUID string) (models.Patient, error) {
	patientUID = strings.TrimSpace(patientUID)
	if patientUID == "" {
		return models.Patient{}, nil
	}

	p := models.Patients
	patient, err := s.DB.Patients.WithDeleted().
		Where(ant.Eq(&p.UID, patientUID), ant.Eq(&p.UserID, userID)).
		First(ctx)
	if err != nil {
		return models.Patient{}, fmt.Errorf("take patient: %w", err)
	}

	return *patient, nil
}

// takeClinicOrZero returns the user's clinic with clinicUID, deleted or not, or
// a zero Clinic when clinicUID is blank.
func (s *service) takeClinicOrZero(ctx context.Context, userID uint, clinicUID string) (models.Clinic, error) {
	clinicUID = strings.TrimSpace(clinicUID)
	if clinicUID == "" {
		return models.Clinic{}, nil
	}

	c := models.Clinics
	clinic, err := s.DB.Clinics.WithDeleted().
		Where(ant.Eq(&c.UID, clinicUID), ant.Eq(&c.UserID, userID)).
		First(ctx)
	if err != nil {
		return models.Clinic{}, fmt.Errorf("take clinic: %w", err)
	}

	return *clinic, nil
}
