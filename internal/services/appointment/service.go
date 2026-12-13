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
	"gorm.io/gorm"
)

type service struct {
	*server.Server
}

var (
	ErrIDRequired    = errors.New("id is required")
	ErrTokenRequired = errors.New("token is required")
	// ErrInvalidAppointment means the appointment lacks its user, clinic or
	// patient.
	ErrInvalidAppointment = errors.New("appointment is invalid")
	// ErrAppointmentChanged means the appointment's status changed after it
	// was loaded, so the action was not applied.
	ErrAppointmentChanged = errors.New("appointment changed since it was loaded")

	// ErrAppointmentPatientMissing means the appointment's patient row does
	// not exist.
	ErrAppointmentPatientMissing = errors.New("appointment patient not found")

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

func (s *service) TakePatientByUID(ctx context.Context, userID uint, patientUID string) (models.Patient, error) {
	patientUID = strings.TrimSpace(patientUID)
	if patientUID == "" {
		return models.Patient{}, ErrIDRequired
	}

	p := ant.Fields[models.Patient]()
	patient, err := s.DB.Ant.Patients.
		Where(ant.Eq(&p.UID, patientUID), ant.Eq(&p.UserID, userID), ant.IsNull(&p.DeletedAt)).
		First(ctx)
	if err != nil {
		return models.Patient{}, fmt.Errorf("take patient: %w", err)
	}

	return *patient, nil
}

func (s *service) TakeClinicByUID(ctx context.Context, userID uint, clinicUID string) (models.Clinic, error) {
	clinicUID = strings.TrimSpace(clinicUID)
	if clinicUID == "" {
		return models.Clinic{}, ErrIDRequired
	}

	c := ant.Fields[models.Clinic]()
	clinic, err := s.DB.Ant.Clinics.
		Where(ant.Eq(&c.UID, clinicUID), ant.Eq(&c.UserID, userID), ant.IsNull(&c.DeletedAt)).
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

	if !appointment.Status.IsValid() {
		return errors.New("invalid appointment status")
	}

	if appointment.UserID == 0 || appointment.ClinicID == 0 || appointment.PatientID == 0 {
		return fmt.Errorf("%w: user, clinic and patient are required", ErrInvalidAppointment)
	}

	appointment.UID = models.NewUID()
	appointment.BookedAt = appointment.BookedAt.UTC()
	if err := s.DB.Ant.Appointments.Insert(ctx, appointment); err != nil {
		return fmt.Errorf("create appointment: %w", err)
	}

	s.recordFeedEvent(ctx, appointment.UserID, appointment.UID, models.EventActionCreated)

	return nil
}

func (s *service) TakeAppointmentByUID(ctx context.Context, userID uint, appointmentUID string) (models.Appointment, error) {
	appointmentUID = strings.TrimSpace(appointmentUID)
	if appointmentUID == "" {
		return models.Appointment{}, ErrIDRequired
	}

	a := ant.Fields[models.Appointment]()
	row, err := s.DB.Ant.Appointments.
		Where(ant.Eq(&a.UID, appointmentUID), ant.Eq(&a.UserID, userID), ant.IsNull(&a.DeletedAt)).
		First(ctx)
	if err != nil {
		return models.Appointment{}, fmt.Errorf("take appointment: %w", err)
	}

	loaded := []models.Appointment{*row}
	if err := s.findAppointmentRelations(ctx, loaded, true); err != nil {
		return models.Appointment{}, err
	}
	appointment := loaded[0]
	if appointment.Patient.ID == 0 {
		return models.Appointment{}, fmt.Errorf("load appointment %s: %w", appointmentUID, ErrAppointmentPatientMissing)
	}

	return appointment, nil
}

func (s *service) UpdateAppointmentByID(ctx context.Context, userID uint, appointmentID string, updates appointmentUpdates) error {
	appointmentID = strings.TrimSpace(appointmentID)
	if appointmentID == "" {
		return ErrIDRequired
	}

	if updates.ClinicID == 0 || updates.PatientID == 0 {
		return fmt.Errorf("%w: clinic and patient are required", ErrInvalidAppointment)
	}

	if err := s.applyAppointmentUpdates(ctx, userID, appointmentID, updates); err != nil {
		return err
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

	if err := s.applyAppointmentUpdates(ctx, userID, appointmentID, updates); err != nil {
		return err
	}

	s.recordFeedEvent(ctx, userID, appointmentID, models.EventActionCompleted)
	return nil
}

func (s *service) SaveAppointmentSessionByID(ctx context.Context, userID uint, appointmentID string, updates appointmentSessionUpdates) error {
	appointmentID = strings.TrimSpace(appointmentID)
	if appointmentID == "" {
		return ErrIDRequired
	}

	if err := s.applyAppointmentUpdates(ctx, userID, appointmentID, updates); err != nil {
		return err
	}

	s.recordFeedEvent(ctx, userID, appointmentID, models.EventActionUpdated)
	return nil
}

func (s *service) StartAppointmentSessionByID(ctx context.Context, userID uint, appointmentID string) error {
	appointmentID = strings.TrimSpace(appointmentID)
	if appointmentID == "" {
		return ErrIDRequired
	}

	updates := appointmentStartUpdates{Status: models.AppointmentInProgress}
	if err := s.applyAppointmentUpdates(ctx, userID, appointmentID, updates); err != nil {
		return err
	}

	s.recordFeedEvent(ctx, userID, appointmentID, models.EventActionUpdated)
	return nil
}

func (s *service) PauseAppointmentSessionByID(ctx context.Context, userID uint, appointmentID string) error {
	appointmentID = strings.TrimSpace(appointmentID)
	if appointmentID == "" {
		return ErrIDRequired
	}

	updates := appointmentPauseUpdates{Status: models.AppointmentPending, PendingAt: time.Now().UTC()}
	if err := s.applyAppointmentUpdates(ctx, userID, appointmentID, updates); err != nil {
		return err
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

	if err := s.applyAppointmentUpdates(ctx, userID, appointmentID, updates); err != nil {
		return err
	}

	s.recordFeedEvent(ctx, userID, appointmentID, models.EventActionCanceled)
	return nil
}

func (s *service) applyAppointmentUpdates(ctx context.Context, userID uint, appointmentID string, updates appointmentAssigner) error {
	a := ant.Fields[models.Appointment]()
	rowsAffected, err := s.DB.Ant.Appointments.
		Where(ant.Eq(&a.UID, appointmentID), ant.Eq(&a.UserID, userID), ant.IsNull(&a.DeletedAt)).
		Update(ctx, updates.assignments()...)
	if err != nil {
		return fmt.Errorf("update appointment: %w", err)
	}
	if rowsAffected != 1 {
		return ant.ErrNotFound
	}

	return nil
}

func (s *service) DeleteAppointmentByID(ctx context.Context, userID uint, appointmentID string) error {
	appointmentID = strings.TrimSpace(appointmentID)
	if appointmentID == "" {
		return ErrIDRequired
	}

	s.recordFeedEvent(ctx, userID, appointmentID, models.EventActionDeleted)

	a := ant.Fields[models.Appointment]()
	deletedAt := gorm.DeletedAt{Time: time.Now().UTC(), Valid: true}
	rowsAffected, err := s.DB.Ant.Appointments.
		Where(ant.Eq(&a.UID, appointmentID), ant.Eq(&a.UserID, userID), ant.IsNull(&a.DeletedAt)).
		Update(ctx, ant.Set(&a.DeletedAt, deletedAt))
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

	a := ant.Fields[models.Appointment]()
	row, err := s.DB.Ant.Appointments.
		Where(ant.Eq(&a.Token, token), ant.Gt(&a.BookedAt, patientLinkValidAfter()), ant.IsNull(&a.DeletedAt)).
		First(ctx)
	if err != nil {
		return models.Appointment{}, fmt.Errorf("take appointment by token: %w", err)
	}

	loaded := []models.Appointment{*row}
	if err := s.findAppointmentRelations(ctx, loaded, false); err != nil {
		return models.Appointment{}, err
	}
	appointment := loaded[0]

	u := ant.Fields[models.User]()
	user, err := s.DB.Ant.Users.Where(ant.Eq(&u.ID, appointment.UserID)).First(ctx)
	if err != nil && !errors.Is(err, ant.ErrNotFound) {
		return models.Appointment{}, fmt.Errorf("take appointment user: %w", err)
	}
	if err == nil {
		appointment.User = *user
	}

	return appointment, nil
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

	appointment, err := s.TakeAppointmentByUID(ctx, userID, appointmentUID)
	if errors.Is(err, ant.ErrNotFound) {
		return
	}
	if err != nil {
		log.Warnf("record %s feed event for appointment %s: %v", action, appointmentUID, err)
		return
	}

	var actorName, actorID string
	if userID > 0 {
		u := ant.Fields[models.User]()
		user, err := s.DB.Ant.Users.Where(ant.Eq(&u.ID, userID)).First(ctx)
		if err == nil {
			actorName = user.Name
			actorID = user.UID
		}
	}
	if actorName == "" {
		actorName = "Miconsul"
	}

	if appointment.Patient.ID == 0 {
		log.Warnf("record %s feed event for appointment %s: %v", action, appointmentUID, errFeedEventNoPatient)
		return
	}

	event := models.NewFeedEvent(action, actorName, actorID, "/users/"+actorID, appointment)
	event.UID = models.NewUID()
	if err := s.DB.Ant.FeedEvents.Insert(ctx, &event); err != nil {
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
	a := ant.Fields[models.Appointment]()
	query := s.DB.Ant.Appointments.Where(ant.Eq(&a.UserID, userID), ant.IsNull(&a.DeletedAt))

	if f.PatientUID != "" {
		p := ant.Fields[models.Patient]()
		patientIDs := ant.SubOf(s.DB.Ant.Patients.Where(ant.Eq(&p.UID, f.PatientUID)), &p.ID)
		query = query.Where(ant.InSub(&a.PatientID, patientIDs))
	}

	if f.ClinicUID != "" {
		c := ant.Fields[models.Clinic]()
		clinicIDs := ant.SubOf(s.DB.Ant.Clinics.Where(ant.Eq(&c.UID, f.ClinicUID)), &c.ID)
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
		Scope(a.BookedIn(f.Timeframe), a.WithStatus(f.Statuses...)).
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
	if err := s.findAppointmentRelations(ctx, appointments, false); err != nil {
		return nil, err
	}

	return appointments, nil
}

func (s *service) findPatientIDsBySearchTerm(ctx context.Context, userID uint, searchTerm string) ([]uint, error) {
	if searchTerm == "" {
		return []uint{}, nil
	}

	p := ant.Fields[models.Patient]()
	rows, err := s.DB.Ant.Patients.
		Where(ant.Eq(&p.UserID, userID), ant.IsNull(&p.DeletedAt)).
		Scope(p.Matching(searchTerm)).
		Limit(50).
		All(ctx)
	if err != nil {
		return nil, fmt.Errorf("find patient ids by search: %w", err)
	}

	ids := make([]uint, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}

	return ids, nil
}

func (s *service) findClinicIDsBySearchTerm(ctx context.Context, userID uint, searchTerm string) ([]uint, error) {
	if searchTerm == "" {
		return []uint{}, nil
	}

	c := ant.Fields[models.Clinic]()
	rows, err := s.DB.Ant.Clinics.
		Where(ant.Eq(&c.UserID, userID), ant.IsNull(&c.DeletedAt)).
		Scope(c.Matching(searchTerm)).
		Limit(50).
		All(ctx)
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

	c := ant.Fields[models.Clinic]()
	rows, err := s.DB.Ant.Clinics.
		Where(ant.Eq(&c.UserID, userID), ant.IsNull(&c.DeletedAt)).
		Scope(c.Matching(searchTerm)).
		When(searchTerm == "", func(q *ant.Query[models.Clinic]) *ant.Query[models.Clinic] {
			return q.OrderByDesc(&c.CreatedAt)
		}).
		Limit(10).
		All(ctx)
	if err != nil {
		return []models.Clinic{}, fmt.Errorf("find clinics by search term: %w", err)
	}

	clinics := make([]models.Clinic, 0, len(rows))
	for _, row := range rows {
		clinics = append(clinics, *row)
	}

	return clinics, nil
}

func (s *service) FindRecentClinicsByUserID(ctx context.Context, userID uint, limit int) ([]models.Clinic, error) {
	c := ant.Fields[models.Clinic]()
	rows, err := s.DB.Ant.Clinics.
		Where(ant.Eq(&c.UserID, userID), ant.IsNull(&c.DeletedAt)).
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

	p := ant.Fields[models.Patient]()
	rows, err := s.DB.Ant.Patients.
		Where(ant.Eq(&p.UserID, userID), ant.IsNull(&p.DeletedAt)).
		Scope(p.Matching(searchTerm)).
		When(searchTerm == "", func(q *ant.Query[models.Patient]) *ant.Query[models.Patient] {
			return q.OrderByDesc(&p.CreatedAt)
		}).
		Limit(10).
		All(ctx)
	if err != nil {
		return []models.Patient{}, fmt.Errorf("find patients by search term: %w", err)
	}

	patients := make([]models.Patient, 0, len(rows))
	for _, row := range rows {
		patients = append(patients, *row)
	}

	return patients, nil
}

func (s *service) FindRecentPatientsByUserID(ctx context.Context, userID uint, limit int) ([]models.Patient, error) {
	p := ant.Fields[models.Patient]()
	rows, err := s.DB.Ant.Patients.
		Where(ant.Eq(&p.UserID, userID), ant.IsNull(&p.DeletedAt)).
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
	a := ant.Fields[models.Appointment]()
	rowsAffected, err := s.DB.Ant.Appointments.
		Where(ant.Eq(&a.ID, appointment.ID), ant.Eq(&a.Status, appointment.Status), ant.IsNull(&a.DeletedAt)).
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
// appointment.
func (s *service) recordPatientFeedEvent(ctx context.Context, appointment models.Appointment, action models.EventAction) error {
	actorName := appointment.Patient.Name
	if actorName == "" {
		actorName = "Miconsul"
	}
	if appointment.Patient.ID == 0 {
		return fmt.Errorf("record feed event: %w", errFeedEventNoPatient)
	}

	event := models.NewFeedEvent(action, actorName, appointment.Patient.UID, "/patients/"+appointment.Patient.UID, appointment)
	event.UID = models.NewUID()
	if err := s.DB.Ant.FeedEvents.Insert(ctx, &event); err != nil {
		return fmt.Errorf("record feed event: %w", err)
	}

	return nil
}

// findAppointmentRelations sets the patient and clinic of each appointment.
// A deleted clinic leaves its zero value, and so does a deleted patient unless
// withDeletedPatients is set.
func (s *service) findAppointmentRelations(ctx context.Context, appointments []models.Appointment, withDeletedPatients bool) error {
	if len(appointments) == 0 {
		return nil
	}

	patientIDs := make([]uint, 0, len(appointments))
	clinicIDs := make([]uint, 0, len(appointments))
	for _, appointment := range appointments {
		patientIDs = append(patientIDs, appointment.PatientID)
		clinicIDs = append(clinicIDs, appointment.ClinicID)
	}
	slices.Sort(patientIDs)
	slices.Sort(clinicIDs)
	patientIDs = slices.Compact(patientIDs)
	clinicIDs = slices.Compact(clinicIDs)

	p := ant.Fields[models.Patient]()
	patientQuery := s.DB.Ant.Patients.Where(ant.In(&p.ID, patientIDs...))
	if !withDeletedPatients {
		patientQuery = patientQuery.Where(ant.IsNull(&p.DeletedAt))
	}
	patients, err := patientQuery.All(ctx)
	if err != nil {
		return fmt.Errorf("find appointment patients: %w", err)
	}

	c := ant.Fields[models.Clinic]()
	clinics, err := s.DB.Ant.Clinics.Where(ant.In(&c.ID, clinicIDs...), ant.IsNull(&c.DeletedAt)).All(ctx)
	if err != nil {
		return fmt.Errorf("find appointment clinics: %w", err)
	}

	patientsByID := make(map[uint]models.Patient, len(patients))
	for _, patient := range patients {
		patientsByID[patient.ID] = *patient
	}
	clinicsByID := make(map[uint]models.Clinic, len(clinics))
	for _, clinic := range clinics {
		clinicsByID[clinic.ID] = *clinic
	}

	for i := range appointments {
		appointments[i].Patient = patientsByID[appointments[i].PatientID]
		appointments[i].Clinic = clinicsByID[appointments[i].ClinicID]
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

// takePatientOrZero returns the user's patient with patientUID, or a zero
// Patient when patientUID is blank.
func (s *service) takePatientOrZero(ctx context.Context, userID uint, patientUID string) (models.Patient, error) {
	patientUID = strings.TrimSpace(patientUID)
	if patientUID == "" {
		return models.Patient{}, nil
	}

	return s.TakePatientByUID(ctx, userID, patientUID)
}

// takeClinicOrZero returns the user's clinic with clinicUID, or a zero
// Clinic when clinicUID is blank.
func (s *service) takeClinicOrZero(ctx context.Context, userID uint, clinicUID string) (models.Clinic, error) {
	clinicUID = strings.TrimSpace(clinicUID)
	if clinicUID == "" {
		return models.Clinic{}, nil
	}

	return s.TakeClinicByUID(ctx, userID, clinicUID)
}
