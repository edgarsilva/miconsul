package auth

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"miconsul/internal/database/dbtest"
	"miconsul/internal/models"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/skudra-go/ant"
	"golang.org/x/crypto/bcrypt"
)

func TestServiceTraceWithNilContext(t *testing.T) {
	svc := newAuthServiceForTests(t)

	//lint:ignore SA1012 tests the nil-context guard
	ctx, span := svc.Trace(nil, "auth/test:trace")
	defer span.End()

	if ctx == nil {
		t.Fatalf("expected non-nil context")
	}
}

func TestSignupAndCreateFailurePaths(t *testing.T) {
	t.Run("createUser keeps the cause when the insert fails", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		forceUsersCreateError(t, svc)

		_, err := svc.createUser(context.Background(), "createfail@example.com", "Password1!", "token")
		if err == nil {
			t.Fatalf("expected createUser error")
		}
		if !strings.Contains(err.Error(), "forced users insert error") {
			t.Fatalf("error = %v, want the database cause", err)
		}
	})

	t.Run("createUser gives each user their own UID", func(t *testing.T) {
		svc := newAuthServiceForTests(t)

		first, err := svc.createUser(context.Background(), "first@example.com", "Password1!", "token-1")
		if err != nil {
			t.Fatalf("create first user: %v", err)
		}
		second, err := svc.createUser(context.Background(), "second@example.com", "Password1!", "token-2")
		if err != nil {
			t.Fatalf("create second user: %v", err)
		}
		if first.UID == "" || second.UID == "" || first.UID == second.UID {
			t.Fatalf("UIDs = %q and %q, want two distinct non-empty values", first.UID, second.UID)
		}
		if first.ID == 0 || first.ID == second.ID {
			t.Fatalf("IDs = %d and %d, want two distinct non-zero values", first.ID, second.ID)
		}
	})

	t.Run("signup keeps the cause when user insert fails", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		forceUsersCreateError(t, svc)

		err := svc.signup(context.Background(), "signupfail@example.com", "Password1!")
		if err == nil {
			t.Fatalf("expected signup error")
		}
		if !strings.Contains(err.Error(), "forced users insert error") {
			t.Fatalf("error = %v, want the database cause", err)
		}
	})
}

func TestUserUpdateConfirmTokenPaths(t *testing.T) {
	t.Run("returns error when no rows are updated", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		err := svc.updateUserConfirmToken(context.Background(), "missing@example.com", "token")
		if err == nil {
			t.Fatalf("expected update confirm token error")
		}
	})

	t.Run("returns error when update operation fails", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		seedAuthUserWithOptions(t, svc, authUserSeedOptions{Email: "confirm-update@example.com", Password: "Password1!"})
		forceUsersUpdateError(t, svc)

		err := svc.updateUserConfirmToken(context.Background(), "confirm-update@example.com", "token")
		if err == nil {
			t.Fatalf("expected update confirm token error")
		}
	})
}

func TestSaveLogtoUserPaths(t *testing.T) {
	t.Run("returns nil when existing ext id already matches", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		u := seedAuthUserWithOptions(t, svc, authUserSeedOptions{Email: "logto-existing@example.com", Password: "Password1!"})
		u.ExtID = "logto_123"
		u.Name = "Existing Name"
		f := models.Users
		if _, err := svc.DB.Users.Where(ant.Eq(&f.ID, u.ID)).Update(context.Background(), ant.Set(&f.ExtID, u.ExtID), ant.Set(&f.Name, u.Name)); err != nil {
			t.Fatalf("update seed user: %v", err)
		}

		err := svc.saveLogtoUser(context.Background(), LogtoUser{UID: "logto_123", Email: "logto-existing@example.com", Name: "Ignored"})
		if err != nil {
			t.Fatalf("expected no-op logto sync success, got %v", err)
		}

		got, err := svc.takeUserByEmail(context.Background(), "logto-existing@example.com")
		if err != nil {
			t.Fatalf("fetch user: %v", err)
		}
		if got.Name != "Existing Name" {
			t.Fatalf("expected existing user unchanged when ext id matches")
		}
	})

	t.Run("creates new user and maps profile picture fallback", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		logtoUser := LogtoUser{
			UID:        "logto_new_1",
			Name:       "Logto New",
			Email:      "logto-new@example.com",
			Picture:    "",
			Identities: Identities{Google: GoogleIdentity{Details: Details{Avatar: "https://cdn.example.com/avatar.png"}}},
		}

		if err := svc.saveLogtoUser(context.Background(), logtoUser); err != nil {
			t.Fatalf("expected saveLogtoUser create success, got %v", err)
		}

		got, err := svc.takeUserByEmail(context.Background(), "logto-new@example.com")
		if err != nil {
			t.Fatalf("fetch user: %v", err)
		}
		if got.ExtID != "logto_new_1" {
			t.Fatalf("expected ext id to be stored, got %q", got.ExtID)
		}
		if got.ProfilePic != "https://cdn.example.com/avatar.png" {
			t.Fatalf("expected profile picture fallback, got %q", got.ProfilePic)
		}
		if got.Role != models.UserRoleUser {
			t.Fatalf("expected default role user, got %q", got.Role)
		}
	})

	t.Run("updates existing user ext id and fills missing password", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		u := models.User{Email: "logto-update@example.com", Password: "", Role: models.UserRoleUser}
		dbtest.Insert(t, &svc.DB.Users, &u)

		err := svc.saveLogtoUser(context.Background(), LogtoUser{UID: "logto_updated", Email: "logto-update@example.com", EmailVerified: true, Name: "Updated"})
		if err != nil {
			t.Fatalf("expected update success, got %v", err)
		}

		got, err := svc.takeUserByEmail(context.Background(), "logto-update@example.com")
		if err != nil {
			t.Fatalf("fetch user: %v", err)
		}
		if got.ExtID != "logto_updated" {
			t.Fatalf("expected updated ext id, got %q", got.ExtID)
		}
		if got.Password == "" {
			t.Fatalf("expected placeholder password to be generated")
		}
	})

	t.Run("returns wrapped error when save fails", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		seedAuthUserWithOptions(t, svc, authUserSeedOptions{Email: "logto-save-error@example.com", Password: "Password1!"})
		forceUsersUpdateError(t, svc)

		err := svc.saveLogtoUser(context.Background(), LogtoUser{UID: "logto_err", Email: "logto-save-error@example.com", EmailVerified: true})
		if err == nil {
			t.Fatalf("expected save error")
		}
		if !strings.Contains(err.Error(), "update user from logto claims") {
			t.Fatalf("expected wrapped saveLogtoUser error, got %v", err)
		}
	})

	t.Run("returns wrapped error when the insert fails", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		forceUsersCreateError(t, svc)

		err := svc.saveLogtoUser(context.Background(), LogtoUser{UID: "logto_new", Email: "logto-insert-error@example.com"})
		if err == nil {
			t.Fatalf("expected insert error")
		}
		if !strings.Contains(err.Error(), "create user from logto claims") {
			t.Fatalf("expected wrapped saveLogtoUser error, got %v", err)
		}
	})

	t.Run("a new user gets a UID and a signup keeps their own", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		for _, email := range []string{"logto-a@example.com", "logto-b@example.com"} {
			if err := svc.saveLogtoUser(context.Background(), LogtoUser{UID: "ext_" + email, Email: email}); err != nil {
				t.Fatalf("saveLogtoUser: %v", err)
			}
		}

		a, err := svc.takeUserByEmail(context.Background(), "logto-a@example.com")
		if err != nil {
			t.Fatalf("take a: %v", err)
		}
		b, err := svc.takeUserByEmail(context.Background(), "logto-b@example.com")
		if err != nil {
			t.Fatalf("take b: %v", err)
		}
		if a.UID == "" || b.UID == "" || a.UID == b.UID {
			t.Fatalf("UIDs = %q and %q, want two distinct non-empty values", a.UID, b.UID)
		}
	})

	t.Run("an existing user keeps the password and UID", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		seeded := seedAuthUserWithOptions(t, svc, authUserSeedOptions{Email: "logto-keep@example.com", Password: "Password1!"})

		if err := svc.saveLogtoUser(context.Background(), LogtoUser{UID: "ext_keep", Email: "logto-keep@example.com", EmailVerified: true, Name: "Kept"}); err != nil {
			t.Fatalf("saveLogtoUser: %v", err)
		}

		got, err := svc.takeUserByEmail(context.Background(), "logto-keep@example.com")
		if err != nil {
			t.Fatalf("take user: %v", err)
		}
		if got.Password != seeded.Password || got.UID != seeded.UID || got.ExtID != "ext_keep" || got.Name != "Kept" {
			t.Fatalf("got password kept=%t uid kept=%t ext=%q name=%q", got.Password == seeded.Password, got.UID == seeded.UID, got.ExtID, got.Name)
		}
	})
}

func TestProviderSigninRedirectBranches(t *testing.T) {
	svc := newAuthServiceForTests(t)
	svc.SessionStore = session.NewStore()
	svc.Env.LogtoURL = "https://logto.example.com"
	svc.Env.LogtoAppID = "appid"
	svc.Env.LogtoAppSecret = "secret"
	svc.Env.LogtoResource = "https://api.example.com"

	runWithCtx(t, http.MethodGet, "/signin", "/signin?logto_error=denied", nil, func(c fiber.Ctx) {
		redirectURL, msg := svc.providerSigninRedirect(c)
		if redirectURL != "/logto/signin" || msg != "" {
			t.Fatalf("expected retry redirect branch on first logto_error")
		}
		if got := svc.SessionRead(c, "logto_redirect_failures", ""); got != "1" {
			t.Fatalf("expected first logto error count, got %q", got)
		}
	})

	runWithCtx(t, http.MethodGet, "/signin", "/signin?logto_error=denied", nil, func(c fiber.Ctx) {
		if err := svc.SessionWrite(c, "logto_redirect_failures", "2"); err != nil {
			t.Fatalf("set redirect failure count: %v", err)
		}

		redirectURL, msg := svc.providerSigninRedirect(c)
		if redirectURL != "" || msg == "" {
			t.Fatalf("expected message-only branch after max logto errors")
		}
		if got := svc.SessionRead(c, "logto_redirect_failures", ""); got != "3" {
			t.Fatalf("expected max logto error count, got %q", got)
		}
	})

	runWithCtx(t, http.MethodGet, "/signin", "/signin?logged_out=1", nil, func(c fiber.Ctx) {
		if err := svc.SessionWrite(c, "logto_redirect_failures", "2"); err != nil {
			t.Fatalf("set redirect failure count: %v", err)
		}

		redirectURL, msg := svc.providerSigninRedirect(c)
		if redirectURL != "" || msg == "" {
			t.Fatalf("expected signed-out message branch")
		}
		if got := svc.SessionRead(c, "logto_redirect_failures", ""); got != "0" {
			t.Fatalf("expected redirect failure count reset on logged_out, got %q", got)
		}
	})

	runWithCtx(t, http.MethodGet, "/signin", "/signin", nil, func(c fiber.Ctx) {
		if err := svc.SessionWrite(c, "logto_skip_redirect", "1"); err != nil {
			t.Fatalf("set skip redirect session key: %v", err)
		}

		redirectURL, msg := svc.providerSigninRedirect(c)
		if redirectURL != "" || msg == "" {
			t.Fatalf("expected skip-redirect signed-out message branch")
		}

		if got := svc.SessionRead(c, "logto_skip_redirect", ""); got != "" {
			t.Fatalf("expected skip redirect key cleared, got %q", got)
		}
	})
}

func forceUsersCreateError(t *testing.T, svc *service) {
	t.Helper()
	forceUsersTrigger(t, svc, "INSERT")
}

func forceUsersUpdateError(t *testing.T, svc *service) {
	t.Helper()
	forceUsersTrigger(t, svc, "UPDATE")
}

func forceUsersTrigger(t *testing.T, svc *service, event string) {
	t.Helper()
	stmt := "CREATE TRIGGER force_users_" + strings.ToLower(event) + "_error BEFORE " + event + " ON users BEGIN SELECT RAISE(ABORT, 'forced users " + strings.ToLower(event) + " error'); END"
	execOnPool(t, svc, stmt, "create "+event+" trigger")
}

func forceUsersQueryError(t *testing.T, svc *service) {
	t.Helper()
	execOnPool(t, svc, "ALTER TABLE users RENAME TO users_unreachable", "rename users table")
}

func execOnPool(t *testing.T, svc *service, stmt, what string) {
	t.Helper()

	sqlDB, err := svc.DB.SQLDB()
	if err != nil {
		t.Fatalf("get sql db handle: %v", err)
	}
	if _, err := sqlDB.ExecContext(t.Context(), stmt); err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}

func hardDeleteUser(t *testing.T, svc *service, id uint) {
	t.Helper()

	execOnPool(t, svc, "DELETE FROM users WHERE id = "+strconv.FormatUint(uint64(id), 10), "delete user")
}

func TestAuthenticateCredentialsLookup(t *testing.T) {
	t.Run("unknown email is invalid credentials", func(t *testing.T) {
		svc := newAuthServiceForTests(t)

		_, err := svc.authenticateCredentials(context.Background(), "missing@example.com", "Password1!")
		if !errors.Is(err, errAuthInvalidCredentials) {
			t.Fatalf("expected errAuthInvalidCredentials, got %v", err)
		}
	})

	t.Run("database error is not invalid credentials", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		forceUsersQueryError(t, svc)

		_, err := svc.authenticateCredentials(context.Background(), "any@example.com", "Password1!")
		if err == nil || errors.Is(err, errAuthInvalidCredentials) {
			t.Fatalf("expected the database error, got %v", err)
		}
	})
}

func TestClassifySignupEmail(t *testing.T) {
	tests := []struct {
		name string
		seed *authUserSeedOptions
		want signupEmailStatus
	}{
		{"unknown email", nil, signupEmailAvailable},
		{"unconfirmed user", &authUserSeedOptions{Email: "ana@example.com", Password: "Password1!", ConfirmToken: "token"}, signupEmailPending},
		{"confirmed user", &authUserSeedOptions{Email: "ana@example.com", Password: "Password1!"}, signupEmailTaken},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newAuthServiceForTests(t)
			if tt.seed != nil {
				seedAuthUserWithOptions(t, svc, *tt.seed)
			}

			got, err := svc.classifySignupEmail(context.Background(), "ana@example.com")
			if err != nil {
				t.Fatalf("classifySignupEmail: %v", err)
			}
			if got != tt.want {
				t.Fatalf("status = %d, want %d", got, tt.want)
			}
		})
	}

	t.Run("database error is returned", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		forceUsersQueryError(t, svc)

		if _, err := svc.classifySignupEmail(context.Background(), "ana@example.com"); err == nil {
			t.Fatalf("expected the database error")
		}
	})
}

func TestUpdateUserPasswordHonorsTheResetToken(t *testing.T) {
	seed := func(t *testing.T, expiresIn time.Duration) *service {
		t.Helper()
		svc := newAuthServiceForTests(t)
		seedAuthUserWithOptions(t, svc, authUserSeedOptions{
			Email:               "ana@example.com",
			Password:            "OldPassword1!",
			ResetToken:          "reset-token",
			ResetTokenExpiresAt: time.Now().UTC().Add(expiresIn),
		})
		return svc
	}
	stored := func(t *testing.T, svc *service) models.User {
		t.Helper()
		user, err := svc.takeUserByEmail(context.Background(), "ana@example.com")
		if err != nil {
			t.Fatalf("take user: %v", err)
		}
		return user
	}

	t.Run("a valid token sets the password and spends the token", func(t *testing.T) {
		svc := seed(t, time.Hour)

		if _, err := svc.updateUserPassword(context.Background(), "ana@example.com", "NewPassword1!", "reset-token"); err != nil {
			t.Fatalf("updateUserPassword: %v", err)
		}

		user := stored(t, svc)
		if err := bcrypt.CompareHashAndPassword([]byte(user.Password), []byte("NewPassword1!")); err != nil {
			t.Fatalf("stored password is not the new one: %v", err)
		}
		if user.ResetToken != "" || !user.ResetTokenExpiresAt.IsZero() {
			t.Fatalf("reset token = %q expires %v, want both cleared", user.ResetToken, user.ResetTokenExpiresAt)
		}
		if _, err := svc.updateUserPassword(context.Background(), "ana@example.com", "OtherPassword1!", "reset-token"); err == nil {
			t.Fatalf("expected the spent token to be refused")
		}
	})

	t.Run("an expired token is refused and nothing changes", func(t *testing.T) {
		svc := seed(t, -time.Minute)

		if _, err := svc.updateUserPassword(context.Background(), "ana@example.com", "NewPassword1!", "reset-token"); err == nil {
			t.Fatalf("expected an expired token to be refused")
		}
		if err := bcrypt.CompareHashAndPassword([]byte(stored(t, svc).Password), []byte("OldPassword1!")); err != nil {
			t.Fatalf("password changed under an expired token: %v", err)
		}
	})

	t.Run("a wrong token or another email is refused", func(t *testing.T) {
		svc := seed(t, time.Hour)

		if _, err := svc.updateUserPassword(context.Background(), "ana@example.com", "NewPassword1!", "other-token"); err == nil {
			t.Fatalf("expected a wrong token to be refused")
		}
		if _, err := svc.updateUserPassword(context.Background(), "bob@example.com", "NewPassword1!", "reset-token"); err == nil {
			t.Fatalf("expected another email to be refused")
		}
		if err := bcrypt.CompareHashAndPassword([]byte(stored(t, svc).Password), []byte("OldPassword1!")); err != nil {
			t.Fatalf("password changed: %v", err)
		}
	})
}

func TestResetPasswordVerifyToken(t *testing.T) {
	t.Run("a valid token returns the email", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		seedAuthUserWithOptions(t, svc, authUserSeedOptions{Email: "ana@example.com", Password: "Password1!", ResetToken: "reset-token", ResetTokenExpiresAt: time.Now().UTC().Add(time.Hour)})

		email, err := svc.resetPasswordVerifyToken(context.Background(), "reset-token")
		if err != nil || email != "ana@example.com" {
			t.Fatalf("email = %q, err = %v, want ana@example.com", email, err)
		}
	})

	t.Run("an expired token is refused", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		seedAuthUserWithOptions(t, svc, authUserSeedOptions{Email: "ana@example.com", Password: "Password1!", ResetToken: "reset-token", ResetTokenExpiresAt: time.Now().UTC().Add(-time.Minute)})

		if _, err := svc.resetPasswordVerifyToken(context.Background(), "reset-token"); err == nil {
			t.Fatalf("expected an expired token to be refused")
		}
	})

	t.Run("a blank token never matches a user without one", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		seedAuthUserWithOptions(t, svc, authUserSeedOptions{Email: "ana@example.com", Password: "Password1!", ResetTokenExpiresAt: time.Now().UTC().Add(time.Hour)})

		if _, err := svc.resetPasswordVerifyToken(context.Background(), ""); err == nil {
			t.Fatalf("expected a blank token to be refused")
		}
	})
}

func TestConfirmTokenLifecycle(t *testing.T) {
	t.Run("a valid token finds the user and clearing it confirms the email", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		seeded := seedAuthUserWithOptions(t, svc, authUserSeedOptions{Email: "ana@example.com", Password: "Password1!", ConfirmToken: "confirm-token"})

		got, err := svc.takeUserByConfirmToken(context.Background(), "confirm-token")
		if err != nil || got.UID != seeded.UID || got.Email != "ana@example.com" {
			t.Fatalf("user = %q %q, err = %v, want %q ana@example.com", got.UID, got.Email, err, seeded.UID)
		}
		if err := svc.clearUserConfirmToken(context.Background(), "confirm-token"); err != nil {
			t.Fatalf("clearUserConfirmToken: %v", err)
		}

		user, err := svc.takeUserByEmail(context.Background(), "ana@example.com")
		if err != nil {
			t.Fatalf("take user: %v", err)
		}
		if user.ConfirmEmailToken != "" || !user.ConfirmEmailExpiresAt.IsZero() {
			t.Fatalf("confirm token = %q expires %v, want both cleared", user.ConfirmEmailToken, user.ConfirmEmailExpiresAt)
		}
	})

	t.Run("clearing a token leaves other pending users alone", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		seedAuthUserWithOptions(t, svc, authUserSeedOptions{Email: "ana@example.com", Password: "Password1!", ConfirmToken: "ana-token"})
		seedAuthUserWithOptions(t, svc, authUserSeedOptions{Email: "bob@example.com", Password: "Password1!", ConfirmToken: "bob-token"})

		if err := svc.clearUserConfirmToken(context.Background(), "ana-token"); err != nil {
			t.Fatalf("clearUserConfirmToken: %v", err)
		}

		bob, err := svc.takeUserByEmail(context.Background(), "bob@example.com")
		if err != nil {
			t.Fatalf("take user: %v", err)
		}
		if bob.ConfirmEmailToken != "bob-token" {
			t.Fatalf("bob confirm token = %q, want bob-token kept", bob.ConfirmEmailToken)
		}
	})

	t.Run("an expired token finds nobody and is not cleared", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		seedAuthUserWithOptions(t, svc, authUserSeedOptions{Email: "ana@example.com", Password: "Password1!", ConfirmToken: "confirm-token", ConfirmTokenExpiresAt: time.Now().UTC().Add(-time.Minute)})

		if _, err := svc.takeUserByConfirmToken(context.Background(), "confirm-token"); !errors.Is(err, ant.ErrNotFound) {
			t.Fatalf("err = %v, want ant.ErrNotFound", err)
		}
		if err := svc.clearUserConfirmToken(context.Background(), "confirm-token"); err != nil {
			t.Fatalf("clearUserConfirmToken: %v", err)
		}

		user, err := svc.takeUserByEmail(context.Background(), "ana@example.com")
		if err != nil {
			t.Fatalf("take user: %v", err)
		}
		if user.ConfirmEmailToken != "confirm-token" {
			t.Fatalf("confirm token = %q, want it kept after an expired clear", user.ConfirmEmailToken)
		}
	})
}

func TestSaveLogtoUserGivesAnExistingUserWithoutARoleTheUserRole(t *testing.T) {
	svc := newAuthServiceForTests(t)
	roleless := models.User{UID: models.NewUID(), Email: "roleless@example.com", Password: "hash"}
	if err := svc.DB.Users.Insert(context.Background(), &roleless); err != nil {
		t.Fatalf("insert user: %v", err)
	}

	if err := svc.saveLogtoUser(context.Background(), LogtoUser{UID: "ext_roleless", Email: "roleless@example.com", EmailVerified: true}); err != nil {
		t.Fatalf("saveLogtoUser: %v", err)
	}

	got, err := svc.takeUserByEmail(context.Background(), "roleless@example.com")
	if err != nil {
		t.Fatalf("take user: %v", err)
	}
	if got.Role != models.UserRoleUser {
		t.Fatalf("role = %q, want %q", got.Role, models.UserRoleUser)
	}
}

func TestUserWritesLeaveOtherUsersUntouched(t *testing.T) {
	setup := func(t *testing.T) (*service, models.User, models.User) {
		t.Helper()
		svc := newAuthServiceForTests(t)
		ana := seedAuthUserWithOptions(t, svc, authUserSeedOptions{Email: "ana@example.com", Password: "Password1!"})
		bob := seedAuthUserWithOptions(t, svc, authUserSeedOptions{Email: "bob@example.com", Password: "Password1!"})
		return svc, ana, bob
	}
	take := func(t *testing.T, svc *service, email string) models.User {
		t.Helper()
		user, err := svc.takeUserByEmail(context.Background(), email)
		if err != nil {
			t.Fatalf("take %s: %v", email, err)
		}
		return user
	}

	t.Run("saving a reset token only touches that user", func(t *testing.T) {
		svc, ana, _ := setup(t)

		if err := svc.updateUserResetToken(context.Background(), ana.ID, "ana-reset"); err != nil {
			t.Fatalf("updateUserResetToken: %v", err)
		}

		if got := take(t, svc, "ana@example.com"); got.ResetToken != "ana-reset" {
			t.Fatalf("ana reset token = %q, want ana-reset", got.ResetToken)
		}
		if got := take(t, svc, "bob@example.com"); got.ResetToken != "" || !got.ResetTokenExpiresAt.IsZero() {
			t.Fatalf("bob reset token = %q expires %v, want untouched", got.ResetToken, got.ResetTokenExpiresAt)
		}
	})

	t.Run("saving a reset token for a missing user returns ant.ErrNotFound", func(t *testing.T) {
		svc, ana, bob := setup(t)

		if err := svc.updateUserResetToken(context.Background(), ana.ID+bob.ID, "nobody-reset"); !errors.Is(err, ant.ErrNotFound) {
			t.Fatalf("updateUserResetToken for a missing user = %v, want ant.ErrNotFound", err)
		}
	})

	t.Run("saving a confirm token only touches that user", func(t *testing.T) {
		svc, _, _ := setup(t)

		if err := svc.updateUserConfirmToken(context.Background(), "ana@example.com", "ana-confirm"); err != nil {
			t.Fatalf("updateUserConfirmToken: %v", err)
		}

		if got := take(t, svc, "ana@example.com"); got.ConfirmEmailToken != "ana-confirm" {
			t.Fatalf("ana confirm token = %q, want ana-confirm", got.ConfirmEmailToken)
		}
		if got := take(t, svc, "bob@example.com"); got.ConfirmEmailToken != "" {
			t.Fatalf("bob confirm token = %q, want untouched", got.ConfirmEmailToken)
		}
	})

	t.Run("a Logto sign-in only updates that user", func(t *testing.T) {
		svc, _, bob := setup(t)

		if err := svc.saveLogtoUser(context.Background(), LogtoUser{UID: "ext_ana", Email: "ana@example.com", EmailVerified: true, Name: "Ana"}); err != nil {
			t.Fatalf("saveLogtoUser: %v", err)
		}

		if got := take(t, svc, "ana@example.com"); got.ExtID != "ext_ana" || got.Name != "Ana" {
			t.Fatalf("ana ext id = %q name = %q, want ext_ana Ana", got.ExtID, got.Name)
		}
		got := take(t, svc, "bob@example.com")
		if got.ExtID != "" || got.Name != "" || got.Password != bob.Password {
			t.Fatalf("bob ext id = %q name = %q password kept = %t, want untouched", got.ExtID, got.Name, got.Password == bob.Password)
		}
	})
}

func TestTokenWritesKeepTheDatabaseError(t *testing.T) {
	svc := newAuthServiceForTests(t)
	seedAuthUserWithOptions(t, svc, authUserSeedOptions{
		Email:               "ana@example.com",
		Password:            "Password1!",
		ResetToken:          "reset-token",
		ResetTokenExpiresAt: time.Now().UTC().Add(time.Hour),
	})

	_, passwordErr := svc.updateUserPassword(t.Context(), "ana@example.com", "NewPassword1!", "wrong-token")
	confirmErr := svc.updateUserConfirmToken(t.Context(), "missing@example.com", "token")
	_, resetErr := svc.resetPasswordVerifyToken(t.Context(), "wrong-token")
	for name, err := range map[string]error{"password": passwordErr, "confirm token": confirmErr, "reset token": resetErr} {
		if !errors.Is(err, ant.ErrNotFound) {
			t.Errorf("%s error = %v, want ant.ErrNotFound when no user matches", name, err)
		}
	}

	forceUsersUpdateError(t, svc)
	_, passwordErr = svc.updateUserPassword(t.Context(), "ana@example.com", "NewPassword1!", "reset-token")
	confirmErr = svc.updateUserConfirmToken(t.Context(), "ana@example.com", "token")
	for name, err := range map[string]error{"password": passwordErr, "confirm token": confirmErr} {
		if err == nil || !strings.Contains(err.Error(), "forced users update error") {
			t.Errorf("%s error = %v, want the database cause", name, err)
		}
	}
}

func TestSaveLogtoUserFillsTheProfile(t *testing.T) {
	google := func(details Details) Identities { return Identities{Google: GoogleIdentity{Details: details}} }
	saved := models.User{Email: "ana@example.com", Password: "hash", Role: models.UserRoleUser, Name: "Dr. Ana", Phone: "555", ProfilePic: "own.png"}
	linked := saved
	linked.ExtID = "ext_ana"
	linkedNameless := linked
	linkedNameless.Name = ""

	tests := []struct {
		name     string
		existing models.User
		logto    LogtoUser
		want     models.User
	}{
		{"new user from the claims", models.User{}, LogtoUser{Name: "Ana", PhoneNumber: "1", Picture: "a.png"}, models.User{Name: "Ana", Phone: "1", ProfilePic: "a.png"}},
		{"new user named by Google", models.User{}, LogtoUser{Name: " ", Username: "ana7", Identities: google(Details{Name: "Ana Google"})}, models.User{Name: "Ana Google"}},
		{"new user named by Google's given and family name", models.User{}, LogtoUser{Identities: google(Details{RawData: RawData{GivenName: "Ana", FamilyName: "Ruiz"}})}, models.User{Name: "Ana Ruiz"}},
		{"new user named by the username", models.User{}, LogtoUser{Username: "ana7"}, models.User{Name: "ana7"}},
		{"new user without any name or phone", models.User{}, LogtoUser{}, models.User{}},
		{"new user with a name over the limit", models.User{}, LogtoUser{Name: strings.Repeat("ñ", models.NameMaxLen+8)}, models.User{Name: strings.Repeat("ñ", models.NameMaxLen)}},
		{"first link keeps what Logto leaves blank", saved, LogtoUser{}, models.User{Name: "Dr. Ana", Phone: "555", ProfilePic: "own.png"}},
		{"first link takes what Logto sends", saved, LogtoUser{Name: "Ana", PhoneNumber: "1", Picture: "a.png"}, models.User{Name: "Ana", Phone: "1", ProfilePic: "a.png"}},
		{"later sign-in keeps the user's own profile", linked, LogtoUser{Name: "Ana", PhoneNumber: "1", Picture: "a.png"}, models.User{Name: "Dr. Ana", Phone: "555", ProfilePic: "own.png"}},
		{"later sign-in fills only a blank name", linkedNameless, LogtoUser{Name: "Ana", PhoneNumber: "1", Picture: "a.png"}, models.User{Name: "Ana", Phone: "555", ProfilePic: "own.png"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newAuthServiceForTests(t)
			if tt.existing.Email != "" {
				dbtest.Insert(t, &svc.DB.Users, &tt.existing)
			}
			tt.logto.UID, tt.logto.Email, tt.logto.EmailVerified = "ext_ana", "ana@example.com", true

			if err := svc.saveLogtoUser(t.Context(), tt.logto); err != nil {
				t.Fatalf("saveLogtoUser: %v", err)
			}

			got, err := svc.takeUserByEmail(t.Context(), "ana@example.com")
			if err != nil {
				t.Fatalf("take user: %v", err)
			}
			if got.Name != tt.want.Name || got.Phone != tt.want.Phone || got.ProfilePic != tt.want.ProfilePic || got.ExtID != "ext_ana" {
				t.Errorf("name=%q phone=%q pic=%q ext=%q, want name=%q phone=%q pic=%q", got.Name, got.Phone, got.ProfilePic, got.ExtID, tt.want.Name, tt.want.Phone, tt.want.ProfilePic)
			}
		})
	}
}

func TestSaveLogtoUserFindsTheAccountByItsLogtoID(t *testing.T) {
	ana := models.User{Email: "ana@example.com", ExtID: "ext_ana", Name: "Dr. Ana", Password: "hash", Role: models.UserRoleUser}
	bob := models.User{Email: "bob@example.com", ExtID: "ext_bob", Name: "Dr. Bob", Password: "hash", Role: models.UserRoleUser}

	tests := []struct {
		name      string
		logto     LogtoUser
		wantEmail string
	}{
		{"a new verified email replaces the old one", LogtoUser{Email: "ana.new@example.com", EmailVerified: true}, "ana.new@example.com"},
		{"a new unverified email is ignored", LogtoUser{Email: "ana.new@example.com"}, "ana@example.com"},
		{"a new email that another user has is ignored", LogtoUser{Email: "bob@example.com", EmailVerified: true}, "ana@example.com"},
		{"the same email stays", LogtoUser{Email: "ana@example.com", EmailVerified: true}, "ana@example.com"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newAuthServiceForTests(t)
			ana, bob := ana, bob
			dbtest.Insert(t, &svc.DB.Users, &ana)
			dbtest.Insert(t, &svc.DB.Users, &bob)
			tt.logto.UID = "ext_ana"

			if err := svc.saveLogtoUser(t.Context(), tt.logto); err != nil {
				t.Fatalf("saveLogtoUser: %v", err)
			}

			got, err := TakeUserByExtID(t.Context(), svc, "ext_ana")
			if err != nil {
				t.Fatalf("take ana: %v", err)
			}
			if got.ID != ana.ID || got.Email != tt.wantEmail || got.Name != "Dr. Ana" {
				t.Errorf("ana = id %d email %q name %q, want id %d email %q name Dr. Ana", got.ID, got.Email, got.Name, ana.ID, tt.wantEmail)
			}
			other, err := TakeUserByExtID(t.Context(), svc, "ext_bob")
			if err != nil || other.ID != bob.ID || other.Email != "bob@example.com" {
				t.Errorf("bob = id %d email %q (%v), want untouched", other.ID, other.Email, err)
			}
			if count, err := svc.DB.Users.Count(t.Context()); err != nil || count != 2 {
				t.Errorf("users = %d (%v), want 2", count, err)
			}
		})
	}
}

func TestSaveLogtoUserRefusesToLinkAnAccount(t *testing.T) {
	tests := []struct {
		name     string
		extID    string
		verified bool
		wantText string
	}{
		{"with an unverified email", "", false, "Verify your email address"},
		{"that is linked to another Logto account", "ext_ana", true, "belongs to another account"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newAuthServiceForTests(t)
			ana := models.User{Email: "ana@example.com", ExtID: tt.extID, Name: "Dr. Ana", Password: "hash", Role: models.UserRoleUser}
			dbtest.Insert(t, &svc.DB.Users, &ana)

			err := svc.saveLogtoUser(t.Context(), LogtoUser{UID: "ext_eve", Name: "Eve", Email: "ana@example.com", EmailVerified: tt.verified})
			if err == nil {
				t.Error("saveLogtoUser = nil, want an error")
			}
			msg := NewLogtoStrategy(svc).Metadata().RefusedMessages[logtoErrorCode(err, "user_sync")]
			if !strings.Contains(msg, tt.wantText) {
				t.Errorf("message = %q, want %q", msg, tt.wantText)
			}

			got, err := svc.takeUserByEmail(t.Context(), "ana@example.com")
			if err != nil {
				t.Fatalf("take ana: %v", err)
			}
			if got.ExtID != tt.extID || got.Name != "Dr. Ana" {
				t.Errorf("ana = ext id %q name %q, want %q Dr. Ana", got.ExtID, got.Name, tt.extID)
			}
			if count, err := svc.DB.Users.Count(t.Context()); err != nil || count != 1 {
				t.Errorf("users = %d (%v), want 1", count, err)
			}
		})
	}
}

func TestSignupInputRefusesAnEmailOverTheLimit(t *testing.T) {
	domain := "@example.com"
	atLimit := strings.Repeat("a", models.EmailMaxLen-len(domain)) + domain
	for email, wantErr := range map[string]bool{atLimit: false, "a" + atLimit: true} {
		err := signupInput{Email: email, Password: "Password1!", Confirm: "Password1!"}.validate()
		if (err != nil) != wantErr {
			t.Errorf("validate() with %d characters = %v, want error %t", len(email), err, wantErr)
		}
	}
}
