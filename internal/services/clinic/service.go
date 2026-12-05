package clinic

import (
	"context"
	"errors"
	"fmt"
	"miconsul/internal/models"
	"miconsul/internal/server"
	"strings"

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

func (s service) TakeClinicByID(ctx context.Context, userID uint, clinicID string) (models.Clinic, error) {
	clinicID = strings.TrimSpace(clinicID)
	if clinicID == "" {
		return models.Clinic{}, ErrIDRequired
	}

	clinic, err := gorm.G[models.Clinic](s.DB.GormDB()).
		Where("uid = ? AND user_id = ?", clinicID, userID).
		Take(ctx)
	if err != nil {
		return models.Clinic{}, err
	}

	return clinic, nil
}

func (s service) FindClinicsBySearchTerm(ctx context.Context, cu models.User, searchTerm string) ([]models.Clinic, error) {
	clinics := []models.Clinic{}
	searchTerm = strings.TrimSpace(searchTerm)

	err := s.DB.WithContext(ctx).
		Model(&cu).
		Scopes(models.GlobalFTS(searchTerm)).
		Limit(QUERY_LIMIT).
		Association("Clinics").
		Find(&clinics)
	if err != nil {
		return []models.Clinic{}, err
	}

	return clinics, nil
}

func (s service) CreateClinic(ctx context.Context, clinic *models.Clinic) error {
	err := normalizeClinic(clinic)
	if err != nil {
		return err
	}

	return gorm.G[models.Clinic](s.DB.GormDB()).Create(ctx, clinic)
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

	rowsAffected, err := gorm.G[models.Clinic](s.DB.GormDB()).
		Where("uid = ? AND user_id = ?", clinicID, userID).
		Select(clinicFormColumns[0], clinicFormColumns[1:]).
		Updates(ctx, clinic)
	if err != nil {
		return err
	}
	if rowsAffected == 1 {
		return nil
	}

	exists, err := s.clinicExistsByID(ctx, userID, clinicID)
	if err != nil {
		return err
	}
	if !exists {
		return gorm.ErrRecordNotFound
	}

	return nil
}

// UpdateClinicProfilePic sets the clinic's profile picture path.
func (s service) UpdateClinicProfilePic(ctx context.Context, userID uint, clinicID string, path string) error {
	clinicID = strings.TrimSpace(clinicID)
	if clinicID == "" {
		return ErrIDRequired
	}

	return s.updateClinicProfilePicByID(ctx, s.DB.GormDB(), userID, clinicID, path)
}

func (s service) updateClinicProfilePicByID(ctx context.Context, db *gorm.DB, userID uint, clinicID string, path string) error {
	rowsAffected, err := gorm.G[models.Clinic](db).
		Where("uid = ? AND user_id = ?", clinicID, userID).
		Update(ctx, "profile_pic", path)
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
		return gorm.ErrRecordNotFound
	}

	return nil
}

func (s service) DeleteClinicByID(ctx context.Context, userID uint, clinicID string) error {
	clinicID = strings.TrimSpace(clinicID)
	if clinicID == "" {
		return ErrIDRequired
	}

	rowsAffected, err := gorm.G[models.Clinic](s.DB.GormDB()).
		Where("uid = ? AND user_id = ?", clinicID, userID).
		Delete(ctx)
	if err != nil {
		return err
	}
	if rowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}

	return nil
}

func (s service) clinicExistsByID(ctx context.Context, userID uint, clinicID string) (bool, error) {
	clinicID = strings.TrimSpace(clinicID)
	if clinicID == "" {
		return false, ErrIDRequired
	}

	var count int64
	err := s.DB.WithContext(ctx).
		Model(&models.Clinic{}).
		Where("uid = ? AND user_id = ?", clinicID, userID).
		Count(&count).Error
	if err != nil {
		return false, err
	}

	return count > 0, nil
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
