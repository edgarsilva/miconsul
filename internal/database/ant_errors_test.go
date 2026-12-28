package database

import (
	"errors"
	"fmt"
	"testing"

	"miconsul/internal/models"

	"github.com/mattn/go-sqlite3"
	"github.com/skudra-go/ant"
)

func TestAntReadsDriverErrors(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"unique", sqlite3.Error{Code: sqlite3.ErrConstraint, ExtendedCode: sqlite3.ErrConstraintUnique}, "23505"},
		{"primary key", sqlite3.Error{Code: sqlite3.ErrConstraint, ExtendedCode: sqlite3.ErrConstraintPrimaryKey}, "23505"},
		{"foreign key", sqlite3.Error{Code: sqlite3.ErrConstraint, ExtendedCode: sqlite3.ErrConstraintForeignKey}, "23503"},
		{"not null", sqlite3.Error{Code: sqlite3.ErrConstraint, ExtendedCode: sqlite3.ErrConstraintNotNull}, "23502"},
		{"check", sqlite3.Error{Code: sqlite3.ErrConstraint, ExtendedCode: sqlite3.ErrConstraintCheck}, "23514"},
		{"busy", sqlite3.Error{Code: sqlite3.ErrBusy, ExtendedCode: sqlite3.ErrNoExtended(sqlite3.ErrBusy)}, "40001"},
		{"busy snapshot", sqlite3.Error{Code: sqlite3.ErrBusy, ExtendedCode: sqlite3.ErrBusySnapshot}, "40001"},
		{"other driver error", sqlite3.Error{Code: sqlite3.ErrCorrupt}, ""},
		{"not a driver error", errors.New("boom"), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ant.SQLState(fmt.Errorf("write: %w", tt.err)); got != tt.want {
				t.Fatalf("SQLState = %q, want %q", got, tt.want)
			}
		})
	}

	t.Run("a duplicate email is a unique violation on insert and update", func(t *testing.T) {
		db := newMigratedDB(t)
		ana := models.User{UID: models.NewUID(), Email: "ana@example.com", Password: "hash"}
		bob := models.User{UID: models.NewUID(), Email: "bob@example.com", Password: "hash"}
		if err := db.Users.Insert(t.Context(), &ana, &bob); err != nil {
			t.Fatalf("seed users: %v", err)
		}

		again := models.User{UID: models.NewUID(), Email: ana.Email, Password: "hash"}
		if err := db.Users.Insert(t.Context(), &again); !ant.IsUniqueViolation(err) {
			t.Errorf("insert error = %v, want a unique violation", err)
		}

		u := models.Users
		if _, err := db.Users.Where(ant.Eq(&u.ID, bob.ID)).Update(t.Context(), ant.Set(&u.Email, ana.Email)); !ant.IsUniqueViolation(err) {
			t.Errorf("update error = %v, want a unique violation", err)
		}
	})

	t.Run("two users can share a blank ext id but not a Logto one", func(t *testing.T) {
		db := newMigratedDB(t)
		ana := models.User{UID: models.NewUID(), Email: "ana@example.com", Password: "hash"}
		bob := models.User{UID: models.NewUID(), Email: "bob@example.com", Password: "hash"}
		eve := models.User{UID: models.NewUID(), Email: "eve@example.com", Password: "hash", ExtID: "ext_1"}
		if err := db.Users.Insert(t.Context(), &ana, &bob, &eve); err != nil {
			t.Fatalf("seed users: %v", err)
		}

		again := models.User{UID: models.NewUID(), Email: "again@example.com", Password: "hash", ExtID: eve.ExtID}
		if err := db.Users.Insert(t.Context(), &again); !ant.IsUniqueViolation(err) {
			t.Errorf("insert error = %v, want a unique violation", err)
		}
	})
}
