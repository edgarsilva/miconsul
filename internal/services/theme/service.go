package theme

import (
	"context"
	"errors"
	"fmt"

	"miconsul/internal/models"
	"miconsul/internal/server"

	"github.com/skudra-go/ant"
)

type service struct {
	*server.Server
}

func NewService(s *server.Server) (service, error) {
	if s == nil {
		return service{}, errors.New("theme service requires a non-nil server")
	}

	return service{
		Server: s,
	}, nil
}

// UpdateUserThemeByID stores theme as the user's saved theme.
func (s *service) UpdateUserThemeByID(ctx context.Context, userID uint, theme string) error {
	u := ant.Fields[models.User]()
	_, err := s.DB.Ant.Users.Where(ant.Eq(&u.ID, userID)).Update(ctx, ant.Set(&u.Theme, theme))
	if err != nil {
		return fmt.Errorf("save user theme: %w", err)
	}

	return nil
}
