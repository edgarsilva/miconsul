package database

import (
	"testing"

	"miconsul/internal/lib/appenv"
	"miconsul/internal/models"

	"github.com/skudra-go/ant"
	"golang.org/x/crypto/bcrypt"
)

func TestEnsureAdminUser(t *testing.T) {
	adminCount := func(t *testing.T, db *Database) int64 {
		t.Helper()

		u := ant.Fields[models.User]()
		count, err := db.Ant.Users.Where(ant.Eq(&u.Role, models.UserRoleAdmin)).Count(t.Context())
		if err != nil {
			t.Fatalf("count admins: %v", err)
		}

		return count
	}

	t.Run("creates admin when missing and env vars set", func(t *testing.T) {
		db := newMigratedDB(t)
		env := &appenv.Env{AdminUser: "admin@example.com", AdminPassword: "Password1!"}

		if err := EnsureAdminUser(t.Context(), env, db); err != nil {
			t.Fatalf("EnsureAdminUser() unexpected error: %v", err)
		}

		u := ant.Fields[models.User]()
		user, err := db.Ant.Users.Where(ant.Eq(&u.Email, "admin@example.com")).First(t.Context())
		if err != nil {
			t.Fatalf("expected admin user to exist: %v", err)
		}
		if user.Role != models.UserRoleAdmin || user.UID == "" {
			t.Fatalf("admin = role %q uid %q, want role admin and a uid", user.Role, user.UID)
		}
		if err := bcrypt.CompareHashAndPassword([]byte(user.Password), []byte("Password1!")); err != nil {
			t.Fatalf("expected hashed password to match input: %v", err)
		}
	})

	t.Run("does nothing when admin already exists", func(t *testing.T) {
		db := newMigratedDB(t)
		existing := models.User{UID: models.NewUID(), Email: "already-admin@example.com", Password: "hash", Role: models.UserRoleAdmin}
		if err := db.Ant.Users.Insert(t.Context(), &existing); err != nil {
			t.Fatalf("seed admin: %v", err)
		}

		env := &appenv.Env{AdminUser: "new-admin@example.com", AdminPassword: "Password1!"}
		if err := EnsureAdminUser(t.Context(), env, db); err != nil {
			t.Fatalf("EnsureAdminUser() unexpected error: %v", err)
		}
		if count := adminCount(t, db); count != 1 {
			t.Fatalf("expected admin count to stay at 1, got %d", count)
		}
	})

	t.Run("does nothing when env vars are missing", func(t *testing.T) {
		db := newMigratedDB(t)

		if err := EnsureAdminUser(t.Context(), &appenv.Env{}, db); err != nil {
			t.Fatalf("EnsureAdminUser() unexpected error: %v", err)
		}
		if count := adminCount(t, db); count != 0 {
			t.Fatalf("expected no admin created, got %d", count)
		}
	})

	t.Run("leaves a regular user with the admin email alone", func(t *testing.T) {
		db := newMigratedDB(t)
		regular := models.User{UID: models.NewUID(), Email: "admin@example.com", Password: "hash", Role: models.UserRoleUser}
		if err := db.Ant.Users.Insert(t.Context(), &regular); err != nil {
			t.Fatalf("seed regular user: %v", err)
		}

		env := &appenv.Env{AdminUser: "admin@example.com", AdminPassword: "Password1!"}
		if err := EnsureAdminUser(t.Context(), env, db); err != nil {
			t.Fatalf("EnsureAdminUser() unexpected error: %v", err)
		}
		if count := adminCount(t, db); count != 0 {
			t.Fatalf("expected no admin created over an existing email, got %d", count)
		}
	})
}
