package user

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"miconsul/internal/models"
	"miconsul/internal/server"

	"gorm.io/gorm"
)

type service struct {
	*server.Server
}

var ErrIDRequired = errors.New("id is required")

// ErrInvalidUser is returned when a user update is missing a required field.
var ErrInvalidUser = errors.New("invalid user")

func NewService(s *server.Server) (service, error) {
	if s == nil {
		return service{}, errors.New("user service requires a non-nil server")
	}

	return service{
		Server: s,
	}, nil
}

func (s service) FindRecentUsers(ctx context.Context, limit int) ([]models.User, error) {
	users, err := gorm.G[models.User](s.DB.GormDB()).Order("id DESC").Limit(limit).Find(ctx)
	if err != nil {
		return []models.User{}, err
	}

	return users, nil
}

// FindUsersBySearchTerm returns up to limit users whose name or email contains
// term, newest first.
func (s service) FindUsersBySearchTerm(ctx context.Context, term string, limit int) ([]models.User, error) {
	pattern := "%" + likeEscaper.Replace(strings.TrimSpace(term)) + "%"
	users, err := gorm.G[models.User](s.DB.GormDB()).
		Where(`name LIKE ? ESCAPE '\' OR email LIKE ? ESCAPE '\'`, pattern, pattern).
		Order("id DESC").
		Limit(limit).
		Find(ctx)
	if err != nil {
		return []models.User{}, err
	}

	return users, nil
}

func (s service) TakeUserByUID(ctx context.Context, UID string) (models.User, error) {
	UID = strings.TrimSpace(UID)
	if UID == "" {
		return models.User{}, ErrIDRequired
	}

	user, err := gorm.G[models.User](s.DB.GormDB()).Where("uid = ?", UID).Take(ctx)
	if err != nil {
		return models.User{}, err
	}

	return user, nil
}

func (s service) TakeUserByID(ctx context.Context, userID string) (models.User, error) {
	return s.TakeUserByUID(ctx, userID)
}

func (s service) UpdateUserProfileByUID(ctx context.Context, userUID string, updates models.User) (models.User, error) {
	userUID = strings.TrimSpace(userUID)
	if userUID == "" {
		return models.User{}, ErrIDRequired
	}

	err := normalizeUserWriteInput(&updates)
	if err != nil {
		return models.User{}, err
	}

	columns := userUpdateColumns(updates)
	rowsAffected, err := gorm.G[models.User](s.DB.GormDB()).
		Select(columns[0], columns[1:]).
		Where("uid = ?", userUID).
		Updates(ctx, updates)
	if err != nil {
		return models.User{}, err
	}
	if rowsAffected != 1 {
		return models.User{}, gorm.ErrRecordNotFound
	}

	user, err := s.TakeUserByUID(ctx, userUID)
	if err != nil {
		return models.User{}, err
	}

	return user, nil
}

func (s service) updateUserProfilePic(ctx context.Context, db *gorm.DB, userUID string, path string) error {
	rowsAffected, err := gorm.G[models.User](db).
		Where("uid = ?", userUID).
		Update(ctx, "profile_pic", path)
	if err != nil {
		return fmt.Errorf("update user profile pic: %w", err)
	}
	if rowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}

	return nil
}

// RemoveProfilePicByUID clears the user's profile picture and returns the
// updated user.
func (s service) RemoveProfilePicByUID(ctx context.Context, userUID string) (models.User, error) {
	userUID = strings.TrimSpace(userUID)
	if userUID == "" {
		return models.User{}, ErrIDRequired
	}

	rowsAffected, err := gorm.G[models.User](s.DB.GormDB()).
		Where("uid = ?", userUID).
		Update(ctx, "profile_pic", "")
	if err != nil {
		return models.User{}, err
	}
	if rowsAffected != 1 {
		return models.User{}, gorm.ErrRecordNotFound
	}

	return s.TakeUserByUID(ctx, userUID)
}

// userUpdateColumns returns the columns UpdateUserProfileByUID writes. Name and
// phone are always written, and phone can be cleared. Email is the login identity
// and unique, so an empty one is left alone, as are an unsent locale or profile
// picture.
func userUpdateColumns(updates models.User) []string {
	columns := []string{"Name", "Phone"}
	if updates.Email != "" {
		columns = append(columns, "Email")
	}
	if updates.Locale != "" {
		columns = append(columns, "Locale")
	}
	if updates.ProfilePic != "" {
		columns = append(columns, "ProfilePic")
	}

	return columns
}

func normalizeUserWriteInput(user *models.User) error {
	if user == nil {
		return errors.New("user is required")
	}

	user.Name = strings.TrimSpace(user.Name)
	user.Email = strings.ToLower(strings.TrimSpace(user.Email))
	user.Phone = strings.TrimSpace(user.Phone)

	if user.Name == "" {
		return fmt.Errorf("%w: name can't be blank", ErrInvalidUser)
	}
	if len(user.Name) > 120 {
		return errors.New("name exceeds max length")
	}
	if len(user.Email) > 254 {
		return errors.New("email exceeds max length")
	}
	if len(user.Phone) > 40 {
		return errors.New("phone exceeds max length")
	}

	return nil
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
