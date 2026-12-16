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
)

type service struct {
	*server.Server
}

// ErrIDRequired means a call got a blank id.
var ErrIDRequired = errors.New("id is required")

var e164Pattern = regexp.MustCompile(`^\+[1-9]\d{7,14}$`)

func NewService(s *server.Server) (service, error) {
	if s == nil {
		return service{}, errors.New("patient service requires a non-nil server")
	}

	return service{
		Server: s,
	}, nil
}

// TakePatientByUIDAndUserID returns the user's patient with uid patientID, or ant.ErrNotFound.
func (s service) TakePatientByUIDAndUserID(ctx context.Context, userID uint, patientID string) (models.Patient, error) {
	patientID = strings.TrimSpace(patientID)
	if patientID == "" {
		return models.Patient{}, ErrIDRequired
	}

	p := models.Patients
	patient, err := s.DB.Patients.
		Where(ant.Eq(&p.UID, patientID), ant.Eq(&p.UserID, userID)).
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

	p := models.Patients
	query := s.DB.Patients.Where(ant.Eq(&p.UserID, cu.ID)).Limit(limit)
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

	a := models.Appointments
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
	rows, err := s.DB.Appointments.
		Where(
			ant.Eq(&a.UserID, userID),
			ant.In(&a.PatientID, patientIDs...),
			ant.Eq(&a.Status, models.AppointmentDone),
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

	err = s.DB.Patients.Insert(ctx, patient)
	if err != nil {
		return fmt.Errorf("create patient: %w", err)
	}

	return nil
}

// UpdatePatientByID saves the patient form's fields on the user's patient, so cleared
// fields save as empty. A field that breaks a rule of the model returns an
// *ant.ValidationError and saves nothing.
func (s service) UpdatePatientByID(ctx context.Context, userID uint, patientID string, patient models.Patient) error {
	patientID = strings.TrimSpace(patientID)
	if patientID == "" {
		return ErrIDRequired
	}

	err := normalizePatient(&patient)
	if err != nil {
		return err
	}

	session := ant.Session(s.DB.AppDB)
	p := models.Patients
	stored, err := session.Patients.
		Where(ant.Eq(&p.UID, patientID), ant.Eq(&p.UserID, userID)).
		First(ctx)
	if err != nil {
		return fmt.Errorf("take patient: %w", err)
	}

	setPatientFormFields(stored, patient)
	err = session.SaveChanges(ctx)
	if err != nil {
		return fmt.Errorf("update patient: %w", err)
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

	p := models.Patients
	rowsAffected, err := s.DB.Patients.
		Where(ant.Eq(&p.UID, patientID), ant.Eq(&p.UserID, userID)).
		Delete(ctx)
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

	p := models.Patients
	rowsAffected, err := s.DB.Patients.
		Where(ant.Eq(&p.UID, patientID), ant.Eq(&p.UserID, userID)).
		Update(ctx, ant.Set(&p.ProfilePic, ""))
	if err != nil {
		return fmt.Errorf("clear patient profile pic: %w", err)
	}
	if rowsAffected == 1 {
		return nil
	}

	exists, err := s.existsPatientByUIDAndUserID(ctx, userID, patientID)
	if err != nil {
		return err
	}
	if !exists {
		return ant.ErrNotFound
	}

	return nil
}

func (s service) existsPatientByUIDAndUserID(ctx context.Context, userID uint, patientID string) (bool, error) {
	patientID = strings.TrimSpace(patientID)
	if patientID == "" {
		return false, ErrIDRequired
	}

	p := models.Patients
	exists, err := s.DB.Patients.
		Where(ant.Eq(&p.UID, patientID), ant.Eq(&p.UserID, userID)).
		Exists(ctx)
	if err != nil {
		return false, fmt.Errorf("check patient exists: %w", err)
	}

	return exists, nil
}

// setPatientFormFields copies the fields the patient form edits from form to stored,
// empty ones included.
func setPatientFormFields(stored *models.Patient, form models.Patient) {
	stored.Name = form.Name
	stored.Email = form.Email
	stored.Phone = form.Phone
	stored.Age = form.Age
	stored.Ocupation = form.Ocupation
	stored.FamilyHistory = form.FamilyHistory
	stored.MedicalBackground = form.MedicalBackground
	stored.Notes = form.Notes
	stored.Line1 = form.Line1
	stored.City = form.City
	stored.State = form.State
	stored.Country = form.Country
	stored.Zip = form.Zip
	stored.EnableNotifications = form.EnableNotifications
	stored.ViaEmail = form.ViaEmail
	stored.ViaWhatsapp = form.ViaWhatsapp
	stored.ViaTelegram = form.ViaTelegram
	stored.ViaMessenger = form.ViaMessenger
}

func normalizePatient(patient *models.Patient) error {
	if patient == nil {
		return errors.New("patient is required")
	}

	patient.Name = strings.TrimSpace(patient.Name)
	patient.Email = strings.ToLower(strings.TrimSpace(patient.Email))
	patient.Phone = normalizePatientPhone(strings.TrimSpace(patient.Phone))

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
