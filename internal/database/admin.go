package database

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"miconsul/internal/lib/appenv"
	"miconsul/internal/models"

	"github.com/mattn/go-sqlite3"
	"github.com/skudra-go/ant"
	"golang.org/x/crypto/bcrypt"
)

func EnsureAdminUser(ctx context.Context, env *appenv.Env, db *Database) error {
	if env == nil || db == nil {
		return nil
	}

	u := ant.Fields[models.User]()
	adminCount, err := db.Ant.Users.Where(ant.Eq(&u.Role, models.UserRoleAdmin)).Count(ctx)
	if err != nil {
		return fmt.Errorf("count admin users: %w", err)
	}
	if adminCount > 0 {
		return nil
	}

	email := strings.TrimSpace(strings.ToLower(env.AdminUser))
	password := env.AdminPassword
	if email == "" || password == "" {
		return nil
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	if err != nil {
		return fmt.Errorf("hash admin password: %w", err)
	}

	user := models.User{
		UID:               models.NewUID(),
		Email:             email,
		Password:          string(hashedPassword),
		Role:              models.UserRoleAdmin,
		ConfirmEmailToken: "",
	}
	if err := db.Ant.Users.Insert(ctx, &user); err != nil {
		if isUniqueViolation(err) {
			return nil
		}

		return fmt.Errorf("create admin user: %w", err)
	}

	return nil
}

func isUniqueViolation(err error) bool {
	var sqliteErr sqlite3.Error

	return errors.As(err, &sqliteErr) && sqliteErr.ExtendedCode == sqlite3.ErrConstraintUnique
}
