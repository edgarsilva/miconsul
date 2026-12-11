package user

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"miconsul/internal/database"
	"miconsul/internal/models"
	"miconsul/internal/server"

	"github.com/skudra-go/ant"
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
	u := ant.Fields[models.User]()
	rows, err := s.DB.Ant.Users.OrderByDesc(&u.ID).Limit(limit).All(ctx)
	if err != nil {
		return []models.User{}, fmt.Errorf("find recent users: %w", err)
	}

	return userValues(rows), nil
}

// FindUsersBySearchTerm returns up to limit users whose name or email contains
// term, newest first.
func (s service) FindUsersBySearchTerm(ctx context.Context, term string, limit int) ([]models.User, error) {
	pattern := "%" + likeEscaper.Replace(strings.TrimSpace(term)) + "%"
	u := ant.Fields[models.User]()
	rows, err := s.DB.Ant.Users.
		Where(ant.SQLCond(`(name LIKE ? ESCAPE '\' OR email LIKE ? ESCAPE '\')`, pattern, pattern)).
		OrderByDesc(&u.ID).
		Limit(limit).
		All(ctx)
	if err != nil {
		return []models.User{}, fmt.Errorf("find users by search term: %w", err)
	}

	return userValues(rows), nil
}

// TakeUserByUID returns the user with UID, or ant.ErrNotFound.
func (s service) TakeUserByUID(ctx context.Context, UID string) (models.User, error) {
	UID = strings.TrimSpace(UID)
	if UID == "" {
		return models.User{}, ErrIDRequired
	}

	u := ant.Fields[models.User]()
	user, err := s.DB.Ant.Users.Where(ant.Eq(&u.UID, UID)).First(ctx)
	if err != nil {
		return models.User{}, fmt.Errorf("take user: %w", err)
	}

	return *user, nil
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

	u := ant.Fields[models.User]()
	rowsAffected, err := s.DB.Ant.Users.
		Where(ant.Eq(&u.UID, userUID)).
		Update(ctx, userProfileAssignments(updates)...)
	if err != nil {
		return models.User{}, fmt.Errorf("update user profile: %w", err)
	}
	if rowsAffected != 1 {
		return models.User{}, ant.ErrNotFound
	}

	return s.TakeUserByUID(ctx, userUID)
}

// RemoveProfilePicByUID clears the user's profile picture and returns the
// updated user.
func (s service) RemoveProfilePicByUID(ctx context.Context, userUID string) (models.User, error) {
	userUID = strings.TrimSpace(userUID)
	if userUID == "" {
		return models.User{}, ErrIDRequired
	}

	u := ant.Fields[models.User]()
	rowsAffected, err := s.DB.Ant.Users.
		Where(ant.Eq(&u.UID, userUID)).
		Update(ctx, ant.Set(&u.ProfilePic, ""))
	if err != nil {
		return models.User{}, fmt.Errorf("remove user profile pic: %w", err)
	}
	if rowsAffected != 1 {
		return models.User{}, ant.ErrNotFound
	}

	return s.TakeUserByUID(ctx, userUID)
}

// recordProfilePic inserts asset and points the user's profile picture at it,
// both in one transaction.
func (s service) recordProfilePic(ctx context.Context, userID uint, asset *models.Asset) error {
	return s.DB.Ant.Tx(ctx, func(tx *database.AppDB) error {
		if err := tx.Assets.Insert(ctx, asset); err != nil {
			return fmt.Errorf("create asset: %w", err)
		}

		u := ant.Fields[models.User]()
		rowsAffected, err := tx.Users.
			Where(ant.Eq(&u.ID, userID)).
			Update(ctx, ant.Set(&u.ProfilePic, asset.URL()))
		if err != nil {
			return fmt.Errorf("update user profile pic: %w", err)
		}
		if rowsAffected != 1 {
			return ant.ErrNotFound
		}

		return nil
	})
}

// userProfileAssignments returns the columns UpdateUserProfileByUID writes. Name
// and phone are always written, and phone can be cleared. Email is the login
// identity and unique, so an empty one is left alone, as is an unsent locale.
func userProfileAssignments(updates models.User) []ant.Assignment {
	u := ant.Fields[models.User]()
	assignments := []ant.Assignment{ant.Set(&u.Name, updates.Name), ant.Set(&u.Phone, updates.Phone)}
	if updates.Email != "" {
		assignments = append(assignments, ant.Set(&u.Email, updates.Email))
	}
	if updates.Locale != "" {
		assignments = append(assignments, ant.Set(&u.Locale, updates.Locale))
	}

	return assignments
}

func userValues(rows []*models.User) []models.User {
	users := make([]models.User, 0, len(rows))
	for _, row := range rows {
		users = append(users, *row)
	}

	return users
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
