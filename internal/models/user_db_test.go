package models_test

import (
	"strings"
	"testing"

	"miconsul/internal/database/dbtest"
	"miconsul/internal/models"

	"github.com/skudra-go/ant"
)

func TestUserRules(t *testing.T) {
	tests := []struct {
		name string
		user models.User
		want string
	}{
		{"email only", models.User{Email: "ana@example.com"}, ""},
		{"name and phone at the limit", models.User{Email: "ana@example.com", Name: strings.Repeat("ñ", models.NameMaxLen), Phone: strings.Repeat("5", models.PhoneMaxLen)}, ""},
		{"no email", models.User{ExtID: "ext_ana", Name: "Ana"}, "Email is required"},
		{"malformed email", models.User{Email: "ana"}, "Email must be an email address"},
		{"long name", models.User{Email: "ana@example.com", Name: strings.Repeat("n", models.NameMaxLen+1)}, "Name must have at most 120 characters"},
		{"long phone", models.User{Email: "ana@example.com", Phone: strings.Repeat("5", models.PhoneMaxLen+1)}, "Phone must have at most 40 characters"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := dbtest.New(t)

			err := db.Users.Insert(t.Context(), &tt.user)
			if got := models.ValidationMessage(err); got != tt.want || (tt.want == "") != (err == nil) {
				t.Fatalf("insert message = %q (err=%v), want %q", got, err, tt.want)
			}
		})
	}

	t.Run("an update runs the rules of the fields it writes", func(t *testing.T) {
		db := dbtest.New(t)
		user := models.User{Email: "ana@example.com"}
		dbtest.Insert(t, &db.Users, &user)

		u := models.Users
		_, err := db.Users.Where(ant.Eq(&u.ID, user.ID)).Update(t.Context(), ant.Set(&u.Email, "ana"))
		if got, want := models.ValidationMessage(err), "Email must be an email address"; got != want {
			t.Fatalf("update message = %q (err=%v), want %q", got, err, want)
		}
	})
}
