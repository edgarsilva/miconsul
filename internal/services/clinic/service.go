package clinic

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"miconsul/internal/models"
	"miconsul/internal/server"

	"github.com/skudra-go/ant"
)

type service struct {
	*server.Server
}

// ErrIDRequired means a call got a blank id.
var ErrIDRequired = errors.New("id is required")

func NewService(s *server.Server) (service, error) {
	if s == nil {
		return service{}, errors.New("clinic service requires a non-nil server")
	}

	return service{
		Server: s,
	}, nil
}

// TakeClinicByUIDAndUserID returns the user's clinic with uid clinicID, or ant.ErrNotFound.
func (s service) TakeClinicByUIDAndUserID(ctx context.Context, userID uint, clinicID string) (models.Clinic, error) {
	clinicID = strings.TrimSpace(clinicID)
	if clinicID == "" {
		return models.Clinic{}, ErrIDRequired
	}

	c := models.Clinics
	clinic, err := s.DB.Clinics.
		Where(ant.Eq(&c.UID, clinicID), ant.Eq(&c.UserID, userID)).
		First(ctx)
	if err != nil {
		return models.Clinic{}, fmt.Errorf("take clinic: %w", err)
	}

	return *clinic, nil
}

func (s service) FindClinicsBySearchTerm(ctx context.Context, cu models.User, searchTerm string) ([]models.Clinic, error) {
	searchTerm = strings.TrimSpace(searchTerm)

	c := models.Clinics
	query := s.DB.Clinics.Where(ant.Eq(&c.UserID, cu.ID)).Limit(QUERY_LIMIT)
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

func (s service) CreateClinic(ctx context.Context, clinic *models.Clinic) error {
	err := normalizeClinic(clinic)
	if err != nil {
		return err
	}

	err = s.DB.Clinics.Insert(ctx, clinic)
	if err != nil {
		return fmt.Errorf("create clinic: %w", err)
	}

	return nil
}

// UpdateClinicByID saves the clinic form's fields on the user's clinic, so cleared
// fields save as empty. A field that breaks a rule of the model returns an
// *ant.ValidationError and saves nothing.
func (s service) UpdateClinicByID(ctx context.Context, userID uint, clinicID string, clinic models.Clinic) error {
	clinicID = strings.TrimSpace(clinicID)
	if clinicID == "" {
		return ErrIDRequired
	}

	err := normalizeClinic(&clinic)
	if err != nil {
		return err
	}

	session := ant.Session(s.DB.AppDB)
	c := models.Clinics
	stored, err := session.Clinics.
		Where(ant.Eq(&c.UID, clinicID), ant.Eq(&c.UserID, userID)).
		First(ctx)
	if err != nil {
		return fmt.Errorf("take clinic: %w", err)
	}

	setClinicFormFields(stored, clinic)
	err = session.SaveChanges(ctx)
	if err != nil {
		return fmt.Errorf("update clinic: %w", err)
	}

	return nil
}

// DeleteClinicByID soft-deletes the user's clinic: the row stays with its
// deleted_at set.
func (s service) DeleteClinicByID(ctx context.Context, userID uint, clinicID string) error {
	clinicID = strings.TrimSpace(clinicID)
	if clinicID == "" {
		return ErrIDRequired
	}

	c := models.Clinics
	rowsAffected, err := s.DB.Clinics.
		Where(ant.Eq(&c.UID, clinicID), ant.Eq(&c.UserID, userID)).
		Delete(ctx)
	if err != nil {
		return fmt.Errorf("delete clinic: %w", err)
	}
	if rowsAffected != 1 {
		return ant.ErrNotFound
	}

	return nil
}

// setClinicFormFields copies the fields the clinic form edits from form to stored,
// empty ones included.
func setClinicFormFields(stored *models.Clinic, form models.Clinic) {
	stored.Name = form.Name
	stored.Email = form.Email
	stored.Phone = form.Phone
	stored.Price = form.Price
	stored.Line1 = form.Line1
	stored.City = form.City
	stored.State = form.State
	stored.Country = form.Country
	stored.Zip = form.Zip
	stored.Whatsapp = form.Whatsapp
	stored.Telegram = form.Telegram
	stored.Instagram = form.Instagram
	stored.Facebook = form.Facebook
}

func normalizeClinic(clinic *models.Clinic) error {
	if clinic == nil {
		return errors.New("clinic is required")
	}

	clinic.Name = strings.TrimSpace(clinic.Name)
	clinic.Email = strings.ToLower(strings.TrimSpace(clinic.Email))
	clinic.Phone = strings.TrimSpace(clinic.Phone)

	return nil
}
