package clinic

import (
	"context"
	"errors"
	"fmt"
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
	// ErrInvalidClinic is returned when an update leaves a required field blank.
	ErrInvalidClinic = errors.New("clinic is invalid")
)

func NewService(s *server.Server) (service, error) {
	if s == nil {
		return service{}, errors.New("clinic service requires a non-nil server")
	}

	return service{
		Server: s,
	}, nil
}

// TakeClinicByID returns the user's clinic with uid clinicID, or ant.ErrNotFound.
func (s service) TakeClinicByID(ctx context.Context, userID uint, clinicID string) (models.Clinic, error) {
	clinicID = strings.TrimSpace(clinicID)
	if clinicID == "" {
		return models.Clinic{}, ErrIDRequired
	}

	c := ant.Fields[models.Clinic]()
	clinic, err := s.DB.Ant.Clinics.
		Where(ant.Eq(&c.UID, clinicID), ant.Eq(&c.UserID, userID), ant.IsNull(&c.DeletedAt)).
		First(ctx)
	if err != nil {
		return models.Clinic{}, fmt.Errorf("take clinic: %w", err)
	}

	return *clinic, nil
}

func (s service) FindClinicsBySearchTerm(ctx context.Context, cu models.User, searchTerm string) ([]models.Clinic, error) {
	searchTerm = strings.TrimSpace(searchTerm)

	c := ant.Fields[models.Clinic]()
	rows, err := s.DB.Ant.Clinics.
		Where(ant.Eq(&c.UserID, cu.ID), ant.IsNull(&c.DeletedAt)).
		Scope(c.Matching(searchTerm)).
		When(searchTerm == "", func(q *ant.Query[models.Clinic]) *ant.Query[models.Clinic] {
			return q.OrderByDesc(&c.CreatedAt)
		}).
		Limit(QUERY_LIMIT).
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

func (s service) CreateClinic(ctx context.Context, clinic *models.Clinic) error {
	err := normalizeClinic(clinic)
	if err != nil {
		return err
	}
	if clinic.UserID == 0 {
		return fmt.Errorf("%w: user is required", ErrInvalidClinic)
	}
	if err := clinic.IsValid(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidClinic, err)
	}

	clinic.UID = models.NewUID()
	err = s.DB.Ant.Clinics.Insert(ctx, clinic)
	if err != nil {
		return fmt.Errorf("create clinic: %w", err)
	}

	return nil
}

// UpdateClinicByID writes the clinic form's columns, so cleared fields save as
// empty. A blank required field returns ErrInvalidClinic and saves nothing.
func (s service) UpdateClinicByID(ctx context.Context, userID uint, clinicID string, clinic models.Clinic) error {
	clinicID = strings.TrimSpace(clinicID)
	if clinicID == "" {
		return ErrIDRequired
	}

	err := normalizeClinic(&clinic)
	if err != nil {
		return err
	}
	if err := clinic.IsValid(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidClinic, err)
	}

	c := ant.Fields[models.Clinic]()
	rowsAffected, err := s.DB.Ant.Clinics.
		Where(ant.Eq(&c.UID, clinicID), ant.Eq(&c.UserID, userID), ant.IsNull(&c.DeletedAt)).
		Update(ctx, clinicFormAssignments(clinic)...)
	if err != nil {
		return fmt.Errorf("update clinic: %w", err)
	}
	if rowsAffected == 1 {
		return nil
	}

	exists, err := s.clinicExistsByID(ctx, userID, clinicID)
	if err != nil {
		return err
	}
	if !exists {
		return ant.ErrNotFound
	}

	return nil
}

// UpdateClinicProfilePic sets the clinic's profile picture path.
func (s service) UpdateClinicProfilePic(ctx context.Context, userID uint, clinicID string, path string) error {
	clinicID = strings.TrimSpace(clinicID)
	if clinicID == "" {
		return ErrIDRequired
	}

	c := ant.Fields[models.Clinic]()
	rowsAffected, err := s.DB.Ant.Clinics.
		Where(ant.Eq(&c.UID, clinicID), ant.Eq(&c.UserID, userID), ant.IsNull(&c.DeletedAt)).
		Update(ctx, ant.Set(&c.ProfilePic, path))
	if err != nil {
		return fmt.Errorf("update clinic profile pic: %w", err)
	}
	if rowsAffected == 1 {
		return nil
	}

	exists, err := s.clinicExistsByID(ctx, userID, clinicID)
	if err != nil {
		return err
	}
	if !exists {
		return ant.ErrNotFound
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

	c := ant.Fields[models.Clinic]()
	deletedAt := gorm.DeletedAt{Time: time.Now().UTC(), Valid: true}
	rowsAffected, err := s.DB.Ant.Clinics.
		Where(ant.Eq(&c.UID, clinicID), ant.Eq(&c.UserID, userID), ant.IsNull(&c.DeletedAt)).
		Update(ctx, ant.Set(&c.DeletedAt, deletedAt))
	if err != nil {
		return fmt.Errorf("delete clinic: %w", err)
	}
	if rowsAffected != 1 {
		return ant.ErrNotFound
	}

	return nil
}

func (s service) clinicExistsByID(ctx context.Context, userID uint, clinicID string) (bool, error) {
	clinicID = strings.TrimSpace(clinicID)
	if clinicID == "" {
		return false, ErrIDRequired
	}

	c := ant.Fields[models.Clinic]()
	exists, err := s.DB.Ant.Clinics.
		Where(ant.Eq(&c.UID, clinicID), ant.Eq(&c.UserID, userID), ant.IsNull(&c.DeletedAt)).
		Exists(ctx)
	if err != nil {
		return false, fmt.Errorf("check clinic exists: %w", err)
	}

	return exists, nil
}

// clinicFormAssignments returns the columns the clinic form writes, zero values
// included.
func clinicFormAssignments(clinic models.Clinic) []ant.Assignment {
	c := ant.Fields[models.Clinic]()

	return []ant.Assignment{
		ant.Set(&c.Name, clinic.Name),
		ant.Set(&c.Email, clinic.Email),
		ant.Set(&c.Phone, clinic.Phone),
		ant.Set(&c.Price, clinic.Price),
		ant.Set(&c.Line1, clinic.Line1),
		ant.Set(&c.City, clinic.City),
		ant.Set(&c.State, clinic.State),
		ant.Set(&c.Country, clinic.Country),
		ant.Set(&c.Zip, clinic.Zip),
		ant.Set(&c.Whatsapp, clinic.Whatsapp),
		ant.Set(&c.Telegram, clinic.Telegram),
		ant.Set(&c.Instagram, clinic.Instagram),
		ant.Set(&c.Facebook, clinic.Facebook),
	}
}

func normalizeClinic(clinic *models.Clinic) error {
	if clinic == nil {
		return errors.New("clinic is required")
	}

	clinic.Name = strings.TrimSpace(clinic.Name)
	clinic.Email = strings.ToLower(strings.TrimSpace(clinic.Email))
	clinic.Phone = strings.TrimSpace(clinic.Phone)

	if len(clinic.Name) > 120 {
		return errors.New("name exceeds max length")
	}
	if len(clinic.Email) > 254 {
		return errors.New("email exceeds max length")
	}
	if len(clinic.Phone) > 40 {
		return errors.New("phone exceeds max length")
	}

	return nil
}
