package patient

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"miconsul/internal/models"
	"miconsul/internal/server"

	"github.com/skudra-go/ant"
	"gorm.io/gorm"
)

type service struct {
	*server.Server
}

var (
	ErrIDRequired = errors.New("id is required")
	// ErrInvalidPatient is returned when an update leaves a required field blank.
	ErrInvalidPatient = errors.New("patient is invalid")
)

var e164Pattern = regexp.MustCompile(`^\+[1-9]\d{7,14}$`)

func NewService(s *server.Server) (service, error) {
	if s == nil {
		return service{}, errors.New("patient service requires a non-nil server")
	}

	return service{
		Server: s,
	}, nil
}

// TakePatientByID returns the user's patient with uid patientID, or ant.ErrNotFound.
func (s service) TakePatientByID(ctx context.Context, userID uint, patientID string) (models.Patient, error) {
	patientID = strings.TrimSpace(patientID)
	if patientID == "" {
		return models.Patient{}, ErrIDRequired
	}

	p := ant.Fields[models.Patient]()
	patient, err := s.DB.Ant.Patients.
		Where(ant.Eq(&p.UID, patientID), ant.Eq(&p.UserID, userID), ant.IsNull(&p.DeletedAt)).
		First(ctx)
	if err != nil {
		return models.Patient{}, fmt.Errorf("take patient: %w", err)
	}

	return *patient, nil
}

// FindPatientsBySearchTerm returns up to limit of the user's patients: the best
// matches for searchTerm, or the newest when searchTerm is empty.
func (s service) FindPatientsBySearchTerm(ctx context.Context, cu models.User, searchTerm string, limit int) ([]models.Patient, error) {
	searchTerm = strings.TrimSpace(searchTerm)

	p := ant.Fields[models.Patient]()
	rows, err := s.DB.Ant.Patients.
		Where(ant.Eq(&p.UserID, cu.ID), ant.IsNull(&p.DeletedAt)).
		Scope(p.Matching(searchTerm)).
		When(searchTerm == "", func(q *ant.Query[models.Patient]) *ant.Query[models.Patient] {
			return q.OrderByDesc(&p.CreatedAt)
		}).
		Limit(limit).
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

// FindLastAppointmentsByPatient returns the booked time of each patient's
// latest done appointment, keyed by patient ID. Patients without one are
// left out.
func (s service) FindLastAppointmentsByPatient(ctx context.Context, userID uint, patients []models.Patient) (map[uint]time.Time, error) {
	lastAppointments := map[uint]time.Time{}
	if len(patients) == 0 {
		return lastAppointments, nil
	}

	patientIDs := make([]uint, len(patients))
	for i, patient := range patients {
		patientIDs[i] = patient.ID
	}

	a := ant.Fields[models.Appointment]()
	latest := ant.SQLCond(
		`? = (
			SELECT MAX(latest.booked_at) FROM appointments AS latest
			WHERE latest.user_id = appointments.user_id
				AND latest.patient_id = appointments.patient_id
				AND latest.status = appointments.status
				AND latest.deleted_at IS NULL
		)`,
		ant.Col(&a.BookedAt),
	)
	rows, err := s.DB.Ant.Appointments.
		Where(
			ant.Eq(&a.UserID, userID),
			ant.In(&a.PatientID, patientIDs...),
			ant.Eq(&a.Status, models.AppointmentDone),
			ant.IsNull(&a.DeletedAt),
			latest,
		).
		All(ctx)
	if err != nil {
		return lastAppointments, fmt.Errorf("find last done appointments: %w", err)
	}

	for _, row := range rows {
		lastAppointments[row.PatientID] = row.BookedAt
	}

	return lastAppointments, nil
}

func (s service) CreatePatient(ctx context.Context, patient *models.Patient) error {
	err := normalizePatient(patient)
	if err != nil {
		return err
	}
	if patient.UserID == 0 {
		return fmt.Errorf("%w: user is required", ErrInvalidPatient)
	}
	if err := patient.IsValid(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidPatient, err)
	}

	patient.UID = models.NewUID()
	err = s.DB.Ant.Patients.Insert(ctx, patient)
	if err != nil {
		return fmt.Errorf("create patient: %w", err)
	}

	return nil
}

// UpdatePatientByID writes the patient form's columns, so cleared fields save as
// empty. A blank required field returns ErrInvalidPatient and saves nothing.
func (s service) UpdatePatientByID(ctx context.Context, userID uint, patientID string, patient models.Patient) error {
	patientID = strings.TrimSpace(patientID)
	if patientID == "" {
		return ErrIDRequired
	}
	err := normalizePatient(&patient)
	if err != nil {
		return err
	}
	if err := patient.IsValid(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidPatient, err)
	}

	p := ant.Fields[models.Patient]()
	rowsAffected, err := s.DB.Ant.Patients.
		Where(ant.Eq(&p.UID, patientID), ant.Eq(&p.UserID, userID), ant.IsNull(&p.DeletedAt)).
		Update(ctx, patientFormAssignments(patient)...)
	if err != nil {
		return fmt.Errorf("update patient: %w", err)
	}
	if rowsAffected == 1 {
		return nil
	}

	exists, err := s.patientExistsByID(ctx, userID, patientID)
	if err != nil {
		return err
	}
	if !exists {
		return ant.ErrNotFound
	}

	return nil
}

// DeletePatientByID soft-deletes the user's patient: the row stays with its
// deleted_at set.
func (s service) DeletePatientByID(ctx context.Context, userID uint, patientID string) error {
	patientID = strings.TrimSpace(patientID)
	if patientID == "" {
		return ErrIDRequired
	}

	p := ant.Fields[models.Patient]()
	deletedAt := gorm.DeletedAt{Time: time.Now().UTC(), Valid: true}
	rowsAffected, err := s.DB.Ant.Patients.
		Where(ant.Eq(&p.UID, patientID), ant.Eq(&p.UserID, userID), ant.IsNull(&p.DeletedAt)).
		Update(ctx, ant.Set(&p.DeletedAt, deletedAt))
	if err != nil {
		return fmt.Errorf("delete patient: %w", err)
	}
	if rowsAffected != 1 {
		return ant.ErrNotFound
	}

	return nil
}

// ClearPatientProfilePic empties the patient's profile picture path.
func (s service) ClearPatientProfilePic(ctx context.Context, userID uint, patientID string) error {
	patientID = strings.TrimSpace(patientID)
	if patientID == "" {
		return ErrIDRequired
	}

	p := ant.Fields[models.Patient]()
	rowsAffected, err := s.DB.Ant.Patients.
		Where(ant.Eq(&p.UID, patientID), ant.Eq(&p.UserID, userID), ant.IsNull(&p.DeletedAt)).
		Update(ctx, ant.Set(&p.ProfilePic, ""))
	if err != nil {
		return fmt.Errorf("clear patient profile pic: %w", err)
	}
	if rowsAffected == 1 {
		return nil
	}

	exists, err := s.patientExistsByID(ctx, userID, patientID)
	if err != nil {
		return err
	}
	if !exists {
		return ant.ErrNotFound
	}

	return nil
}

func (s service) patientExistsByID(ctx context.Context, userID uint, patientID string) (bool, error) {
	patientID = strings.TrimSpace(patientID)
	if patientID == "" {
		return false, ErrIDRequired
	}

	p := ant.Fields[models.Patient]()
	exists, err := s.DB.Ant.Patients.
		Where(ant.Eq(&p.UID, patientID), ant.Eq(&p.UserID, userID), ant.IsNull(&p.DeletedAt)).
		Exists(ctx)
	if err != nil {
		return false, fmt.Errorf("check patient exists: %w", err)
	}

	return exists, nil
}

// patientFormAssignments returns the columns the patient form writes, zero
// values included.
func patientFormAssignments(patient models.Patient) []ant.Assignment {
	p := ant.Fields[models.Patient]()

	return []ant.Assignment{
		ant.Set(&p.Name, patient.Name),
		ant.Set(&p.Email, patient.Email),
		ant.Set(&p.Phone, patient.Phone),
		ant.Set(&p.Age, patient.Age),
		ant.Set(&p.Ocupation, patient.Ocupation),
		ant.Set(&p.FamilyHistory, patient.FamilyHistory),
		ant.Set(&p.MedicalBackground, patient.MedicalBackground),
		ant.Set(&p.Notes, patient.Notes),
		ant.Set(&p.Line1, patient.Line1),
		ant.Set(&p.City, patient.City),
		ant.Set(&p.State, patient.State),
		ant.Set(&p.Country, patient.Country),
		ant.Set(&p.Zip, patient.Zip),
		ant.Set(&p.EnableNotifications, patient.EnableNotifications),
		ant.Set(&p.ViaEmail, patient.ViaEmail),
		ant.Set(&p.ViaWhatsapp, patient.ViaWhatsapp),
		ant.Set(&p.ViaTelegram, patient.ViaTelegram),
		ant.Set(&p.ViaMessenger, patient.ViaMessenger),
	}
}

func normalizePatient(patient *models.Patient) error {
	if patient == nil {
		return errors.New("patient is required")
	}

	patient.Name = strings.TrimSpace(patient.Name)
	patient.Email = strings.ToLower(strings.TrimSpace(patient.Email))
	patient.Phone = normalizePatientPhone(strings.TrimSpace(patient.Phone))

	if len(patient.Name) > 120 {
		return errors.New("name exceeds max length")
	}
	if len(patient.Email) > 254 {
		return errors.New("email exceeds max length")
	}
	if len(patient.Phone) > 40 {
		return errors.New("phone exceeds max length")
	}

	return nil
}

func normalizePatientPhone(value string) string {
	original := strings.TrimSpace(value)
	if original == "" {
		return ""
	}

	normalized := strings.TrimPrefix(original, "whatsapp:")
	normalized = strings.ReplaceAll(normalized, " ", "")
	normalized = strings.ReplaceAll(normalized, "-", "")
	normalized = strings.ReplaceAll(normalized, "(", "")
	normalized = strings.ReplaceAll(normalized, ")", "")

	if normalized == "" {
		return ""
	}

	if strings.HasPrefix(normalized, "+") {
		if e164Pattern.MatchString(normalized) {
			return normalized
		}
		return original
	}

	if len(normalized) == 10 {
		normalized = "+52" + normalized
	} else if strings.HasPrefix(normalized, "52") {
		normalized = "+" + normalized
	} else {
		normalized = "+" + normalized
	}

	if e164Pattern.MatchString(normalized) {
		return normalized
	}

	return original
}
