package auth

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"miconsul/internal/database/dbtest"
	"miconsul/internal/lib/appenv"
	"miconsul/internal/models"
	"miconsul/internal/server"
	"miconsul/internal/server/servertest"
	view "miconsul/internal/views"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/log"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/panjf2000/ants/v2"
	"github.com/skudra-go/ant"
	"go.opentelemetry.io/otel/trace/noop"
	"golang.org/x/crypto/bcrypt"
)

func TestAuthHandlersSigninAndAPI(t *testing.T) {
	t.Run("HandleSigninPage redirects logged in users", func(t *testing.T) {
		svc := newAuthServiceForTests(t)

		app := fiber.New()
		app.Get("/signin", func(c fiber.Ctx) error {
			c.Locals("current_user", models.User{UID: "user_1"})
			return svc.HandleSigninPage(c)
		})

		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/signin", nil))
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusSeeOther {
			t.Fatalf("expected 303, got %d", resp.StatusCode)
		}
		if got := resp.Header.Get("Location"); got != "/" {
			t.Fatalf("expected redirect to /, got %q", got)
		}
	})

	t.Run("HandleSigninPage auto-redirects to logto when enabled", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		svc.Env.LogtoURL = "https://logto.example.com"
		svc.Env.LogtoAppID = "app-id"
		svc.Env.LogtoAppSecret = "secret"
		svc.Env.LogtoResource = "https://api.example.com"

		app := fiber.New()
		app.Get("/signin", svc.HandleSigninPage)

		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/signin", nil))
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusSeeOther {
			t.Fatalf("expected 303, got %d", resp.StatusCode)
		}
		if got := resp.Header.Get("Location"); got != "/logto/signin" {
			t.Fatalf("expected redirect to /logto/signin, got %q", got)
		}
	})

	t.Run("HandleSigninPage retries logto when provider reports error", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		svc.Env.LogtoURL = "https://logto.example.com"
		svc.Env.LogtoAppID = "app-id"
		svc.Env.LogtoAppSecret = "secret"
		svc.Env.LogtoResource = "https://api.example.com"

		app := fiber.New()
		app.Get("/signin", svc.HandleSigninPage)

		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/signin?logto_error=denied", nil))
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusSeeOther {
			t.Fatalf("expected 303 redirect to retry logto, got %d", resp.StatusCode)
		}
		if got := resp.Header.Get("Location"); got != "/logto/signin" {
			t.Fatalf("expected redirect to /logto/signin, got %q", got)
		}
	})

	t.Run("HandleSignin returns login page on invalid credentials", func(t *testing.T) {
		svc := newAuthServiceForTests(t)

		app := fiber.New()
		app.Post("/signin", svc.HandleSignin)

		form := url.Values{"email": {"missing@example.com"}, "password": {"BadPassword1!"}}
		req := httptest.NewRequest(http.MethodPost, "/signin", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusOK {
			t.Fatalf("expected 200 login re-render, got %d", resp.StatusCode)
		}
	})

	t.Run("HandleSignin returns login page when credentials are missing", func(t *testing.T) {
		svc := newAuthServiceForTests(t)

		app := fiber.New()
		app.Post("/signin", svc.HandleSignin)

		req := httptest.NewRequest(http.MethodPost, "/signin", strings.NewReader("email=only@example.com"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusOK {
			t.Fatalf("expected 200 login re-render, got %d", resp.StatusCode)
		}
	})

	t.Run("HandleSignin returns pending-confirmation message", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		seedAuthUserWithOptions(t, svc, authUserSeedOptions{
			Email:        "signinpending@example.com",
			Password:     "Password1!",
			ConfirmToken: "confirm-token",
		})

		app := fiber.New()
		app.Post("/signin", svc.HandleSignin)

		form := url.Values{"email": {"signinpending@example.com"}, "password": {"Password1!"}}
		req := httptest.NewRequest(http.MethodPost, "/signin", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusOK {
			t.Fatalf("expected 200 login re-render, got %d", resp.StatusCode)
		}
	})

	t.Run("HandleSignin starts a session and redirects on success", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		seedAuthUser(t, svc, "ok@example.com", "Password1!", "")

		app := fiber.New()
		app.Post("/signin", svc.HandleSignin)

		form := url.Values{"email": {"ok@example.com"}, "password": {"Password1!"}}
		req := httptest.NewRequest(http.MethodPost, "/signin", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusSeeOther {
			t.Fatalf("expected 303 redirect, got %d", resp.StatusCode)
		}
		if got := resp.Header.Get("Location"); got != "/?timeframe=day" {
			t.Fatalf("expected redirect to dashboard, got %q", got)
		}
		assertSessionOnlyCookies(t, resp)
	})

	t.Run("HandleSignin shows the error on the login page when the session can't be created", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		seedAuthUser(t, svc, "jwtfail@example.com", "Password1!", "")
		svc.SessionStore = nil

		app := fiber.New()
		app.Post("/signin", svc.HandleSignin)

		form := url.Values{"email": {"jwtfail@example.com"}, "password": {"Password1!"}}
		req := httptest.NewRequest(http.MethodPost, "/signin", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusOK {
			t.Fatalf("expected 200 login re-render, got %d", resp.StatusCode)
		}
		if got := resp.Header.Get("Location"); got != "" {
			t.Fatalf("expected no redirect, got Location %q", got)
		}
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		if !strings.Contains(string(body), "failed to login, please try again") {
			t.Fatalf("expected the login error on the page")
		}
	})

	t.Run("HandleAPISignin validates bad JSON and blank fields", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		app := fiber.New()
		app.Post("/api/auth/signin", svc.HandleAPISignin)

		badReq := httptest.NewRequest(http.MethodPost, "/api/auth/signin", strings.NewReader("{"))
		badReq.Header.Set("Content-Type", "application/json")
		badResp, err := app.Test(badReq)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if badResp.StatusCode != fiber.StatusBadRequest {
			t.Fatalf("expected 400 for invalid json, got %d", badResp.StatusCode)
		}

		for _, body := range []string{`{}`, `{"password":"Password1!"}`, `{"email":"ana@example.com"}`} {
			blankReq := httptest.NewRequest(http.MethodPost, "/api/auth/signin", strings.NewReader(body))
			blankReq.Header.Set("Content-Type", "application/json")
			blankResp, err := app.Test(blankReq)
			if err != nil {
				t.Fatalf("request failed: %v", err)
			}
			if blankResp.StatusCode != fiber.StatusBadRequest {
				t.Fatalf("expected 400 for blank fields in %s, got %d", body, blankResp.StatusCode)
			}
		}
	})

	t.Run("HandleAPISignin returns 401 on invalid credentials", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		app := fiber.New()
		app.Post("/api/auth/signin", svc.HandleAPISignin)

		req := httptest.NewRequest(http.MethodPost, "/api/auth/signin", strings.NewReader(`{"email":"missing@example.com","password":"Password1!"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", resp.StatusCode)
		}
	})

	t.Run("HandleAPISignin returns 403 for pending confirmation", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		seedAuthUser(t, svc, "pending@example.com", "Password1!", "confirm-token")

		app := fiber.New()
		app.Post("/api/auth/signin", svc.HandleAPISignin)

		req := httptest.NewRequest(http.MethodPost, "/api/auth/signin", strings.NewReader(`{"email":"pending@example.com","password":"Password1!"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusForbidden {
			t.Fatalf("expected 403, got %d", resp.StatusCode)
		}
	})

	t.Run("HandleAPISignin returns 200 and a session for valid credentials", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		seedAuthUser(t, svc, "api@example.com", "Password1!", "")

		app := fiber.New()
		app.Post("/api/auth/signin", svc.HandleAPISignin)

		req := httptest.NewRequest(http.MethodPost, "/api/auth/signin", strings.NewReader(`{"email":"api@example.com","password":"Password1!","remember_me":true}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
		assertSessionOnlyCookies(t, resp)
	})

	t.Run("HandleAPISignin returns 500 when the session can't be created", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		seedAuthUser(t, svc, "apijwtfail@example.com", "Password1!", "")
		svc.SessionStore = nil

		app := fiber.New()
		app.Post("/api/auth/signin", svc.HandleAPISignin)

		req := httptest.NewRequest(http.MethodPost, "/api/auth/signin", strings.NewReader(`{"email":"apijwtfail@example.com","password":"Password1!"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusInternalServerError {
			t.Fatalf("expected 500, got %d", resp.StatusCode)
		}
	})

}

func TestAuthHandlersLogoutAndSessionEndpoints(t *testing.T) {
	t.Run("HandleLogout ends the session for every copy of its cookie", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		seedAuthUser(t, svc, "logout@example.com", "Password1!", "")

		app := fiber.New()
		app.Post("/signin", svc.HandleSignin)
		app.All("/logout", svc.HandleLogout)
		app.Get("/me", func(c fiber.Ctx) error {
			if _, err := NewLocalStrategy(svc).Authenticate(c); err != nil {
				return c.SendStatus(fiber.StatusUnauthorized)
			}
			return c.SendStatus(fiber.StatusOK)
		})

		form := url.Values{"email": {"logout@example.com"}, "password": {"Password1!"}}
		signinReq := httptest.NewRequest(http.MethodPost, "/signin", strings.NewReader(form.Encode()))
		signinReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		copied := cookieValueByName(testRequest(t, app, signinReq), "session_id")
		if copied == "" {
			t.Fatalf("expected session_id after sign in")
		}

		withCookie := func(method, path string) *http.Request {
			req := httptest.NewRequest(method, path, nil)
			req.AddCookie(&http.Cookie{Name: "session_id", Value: copied})
			return req
		}
		if resp := testRequest(t, app, withCookie(http.MethodGet, "/me")); resp.StatusCode != fiber.StatusOK {
			t.Fatalf("expected signed in before logout, got %d", resp.StatusCode)
		}

		testRequest(t, app, withCookie(http.MethodGet, "/logout"))

		if resp := testRequest(t, app, withCookie(http.MethodGet, "/me")); resp.StatusCode != fiber.StatusUnauthorized {
			t.Fatalf("expected the copied cookie to be rejected after logout, got %d", resp.StatusCode)
		}
	})

	t.Run("HandleLogout redirects for non-htmx", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		app := fiber.New()
		app.All("/logout", svc.HandleLogout)

		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/logout", nil))
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusSeeOther {
			t.Fatalf("expected 303, got %d", resp.StatusCode)
		}
		if got := resp.Header.Get("Location"); got != "/signin" {
			t.Fatalf("expected /signin redirect, got %q", got)
		}
	})

	t.Run("HandleLogout uses HX-Redirect for htmx", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		app := fiber.New()
		app.All("/logout", svc.HandleLogout)

		req := httptest.NewRequest(http.MethodGet, "/logout", nil)
		req.Header.Set("HX-Request", "true")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusTemporaryRedirect {
			t.Fatalf("expected 307, got %d", resp.StatusCode)
		}
		if got := resp.Header.Get("HX-Redirect"); got != "/signin" {
			t.Fatalf("expected HX-Redirect /signin, got %q", got)
		}
	})

	t.Run("HandleLogout redirects to logto signout when enabled", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		svc.Env.LogtoURL = "https://logto.example.com"
		svc.Env.LogtoAppID = "app-id"
		svc.Env.LogtoAppSecret = "secret"
		svc.Env.LogtoResource = "https://api.example.com"

		app := fiber.New()
		app.All("/logout", svc.HandleLogout)

		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/logout", nil))
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusSeeOther {
			t.Fatalf("expected 303, got %d", resp.StatusCode)
		}
		if got := resp.Header.Get("Location"); got != "/logto/signout" {
			t.Fatalf("expected /logto/signout redirect, got %q", got)
		}
	})

	t.Run("HandleValidate returns 200", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		app := fiber.New()
		app.Post("/api/auth/validate", svc.HandleValidate)

		resp, err := app.Test(httptest.NewRequest(http.MethodPost, "/api/auth/validate", nil))
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
	})

	t.Run("HandleAPIShowUser returns only public user fields", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		app := fiber.New()
		app.Get("/api/auth/protected", func(c fiber.Ctx) error {
			c.Locals("current_user", models.User{
				ID:                    42,
				UID:                   "user_123",
				Email:                 "u@example.com",
				Password:              "hashed-password",
				ResetToken:            "reset-token-secret",
				ResetTokenExpiresAt:   time.Now().UTC().Add(time.Hour),
				ConfirmEmailToken:     "confirm-token-secret",
				ConfirmEmailExpiresAt: time.Now().UTC().Add(time.Hour),
			})
			return svc.HandleAPIShowUser(c)
		})

		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/api/auth/protected", nil))
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}

		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		var payload struct{ User map[string]any }
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("decode body %s: %v", body, err)
		}
		if payload.User["UID"] != "user_123" || payload.User["Email"] != "u@example.com" {
			t.Fatalf("expected UID and Email in response, got %s", body)
		}
		for _, key := range []string{"ID", "Password", "ResetToken", "ResetTokenExpiresAt", "ConfirmEmailToken", "ConfirmEmailExpiresAt"} {
			if _, ok := payload.User[key]; ok {
				t.Errorf("response must not include %s: %s", key, body)
			}
		}
		for _, secret := range []string{"hashed-password", "reset-token-secret", "confirm-token-secret"} {
			if strings.Contains(string(body), secret) {
				t.Errorf("response leaks %q: %s", secret, body)
			}
		}
	})
}

func TestAuthHandlersResetPasswordShortCircuits(t *testing.T) {
	t.Run("HandleChangePasswordPage redirects when token is blank", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		app := fiber.New()
		app.Get("/resetpassword/change", svc.HandleChangePasswordPage)

		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/resetpassword/change", nil))
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusSeeOther {
			t.Fatalf("expected 303, got %d", resp.StatusCode)
		}
		if !strings.Contains(resp.Header.Get("Location"), "/resetpassword") {
			t.Fatalf("expected resetpassword redirect, got %q", resp.Header.Get("Location"))
		}
	})

	t.Run("HandleResetPasswordUpdate redirects when email is missing", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		app := fiber.New()
		app.Post("/resetpassword/change", svc.HandleResetPasswordUpdate)

		req := httptest.NewRequest(http.MethodPost, "/resetpassword/change", strings.NewReader(""))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusSeeOther {
			t.Fatalf("expected 303, got %d", resp.StatusCode)
		}
		assertAlertRedirect(t, resp, "/resetpassword", "something went wrong with the email", "error")
	})
}

func TestAuthHandlersSignupPaths(t *testing.T) {
	t.Run("HandleSignupPage redirects logged-in user", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		app := fiber.New()
		app.Get("/signup", func(c fiber.Ctx) error {
			c.Locals("current_user", models.User{UID: "user_1"})
			return svc.HandleSignupPage(c)
		})

		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/signup", nil))
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusSeeOther {
			t.Fatalf("expected 303, got %d", resp.StatusCode)
		}
		if got := resp.Header.Get("Location"); got != "/?timeframe=day" {
			t.Fatalf("expected /?timeframe=day redirect, got %q", got)
		}
	})

	t.Run("HandleSignupPage renders for anonymous user", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		app := fiber.New()
		app.Get("/signup", svc.HandleSignupPage)

		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/signup", nil))
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
	})

	t.Run("HandleSignup returns form errors for invalid input", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		app := fiber.New()
		app.Post("/signup", svc.HandleSignup)

		form := url.Values{"email": {"bad-email"}, "password": {"Password1!"}, "confirm": {"Password1!"}}
		req := httptest.NewRequest(http.MethodPost, "/signup", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusOK {
			t.Fatalf("expected 200 signup re-render, got %d", resp.StatusCode)
		}
	})

	t.Run("HandleSignup hides SMTP errors from the page", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		svc.Env.EmailSMTPURL = "127.0.0.1"
		app := fiber.New()
		app.Post("/signup", svc.HandleSignup)

		form := url.Values{"email": {"smtpfail@example.com"}, "password": {"Password1!"}, "confirm": {"Password1!"}}
		req := httptest.NewRequest(http.MethodPost, "/signup", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusOK {
			t.Fatalf("expected 200 signup re-render, got %d", resp.StatusCode)
		}

		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		page := string(body)
		if !strings.Contains(page, "failed to send confirmation email, please try again") {
			t.Fatalf("expected generic email error on page, got %q", page)
		}
		if strings.Contains(page, "127.0.0.1") || strings.Contains(page, "dial tcp") {
			t.Fatalf("expected SMTP error details to stay off the page, got %q", page)
		}
	})

	t.Run("HandleSignup shows a retry message and sends nothing when the email lookup fails", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		forceUsersQueryError(t, svc)
		svc.Env.EmailSMTPURL = "127.0.0.1"
		app := fiber.New()
		app.Post("/signup", svc.HandleSignup)

		form := url.Values{"email": {"dberr@example.com"}, "password": {"Password1!"}, "confirm": {"Password1!"}}
		req := httptest.NewRequest(http.MethodPost, "/signup", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusOK {
			t.Fatalf("expected 200 signup re-render, got %d", resp.StatusCode)
		}

		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		page := string(body)
		if !strings.Contains(page, "could not sign you up, please try again") {
			t.Fatalf("expected retry message on page, got %q", page)
		}
		if strings.Contains(page, "no such table") {
			t.Fatalf("expected database error details to stay off the page, got %q", page)
		}
	})

	t.Run("HandleSignup returns form error when credentials are missing", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		app := fiber.New()
		app.Post("/signup", svc.HandleSignup)

		req := httptest.NewRequest(http.MethodPost, "/signup", strings.NewReader(""))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusOK {
			t.Fatalf("expected 200 signup re-render, got %d", resp.StatusCode)
		}
	})

	t.Run("HandleSignup rejects password mismatch", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		app := fiber.New()
		app.Post("/signup", svc.HandleSignup)

		form := url.Values{"email": {"new@example.com"}, "password": {"Password1!"}, "confirm": {"Different1!"}}
		req := httptest.NewRequest(http.MethodPost, "/signup", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusOK {
			t.Fatalf("expected 200 signup re-render, got %d", resp.StatusCode)
		}
	})

	t.Run("HandleSignup creates user and redirects to signin", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		app := fiber.New()
		app.Post("/signup", svc.HandleSignup)

		form := url.Values{"email": {"brandnew@example.com"}, "password": {"Password1!"}, "confirm": {"Password1!"}}
		req := httptest.NewRequest(http.MethodPost, "/signup", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusSeeOther {
			t.Fatalf("expected 303, got %d", resp.StatusCode)
		}
		assertAlertRedirect(t, resp, "/signin", "check your email for next steps", "info")
	})
}

func TestAuthHandlersSignupConfirmEmailPaths(t *testing.T) {
	t.Run("blank token redirects to signin", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		app := fiber.New()
		app.Get("/signup/confirm", svc.HandleSignupConfirmEmail)

		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/signup/confirm", nil))
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusSeeOther {
			t.Fatalf("expected 303, got %d", resp.StatusCode)
		}
	})

	t.Run("unknown token redirects to signin", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		app := fiber.New()
		app.Get("/signup/confirm/:token", svc.HandleSignupConfirmEmail)

		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/signup/confirm/missing", nil))
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusSeeOther {
			t.Fatalf("expected 303, got %d", resp.StatusCode)
		}
	})

	t.Run("valid token redirects to signin without signing in", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		seedAuthUserWithOptions(t, svc, authUserSeedOptions{
			Email:                 "confirm@example.com",
			Password:              "Password1!",
			ConfirmToken:          "confirm-ok-token",
			ConfirmTokenExpiresAt: time.Now().UTC().Add(time.Hour),
		})

		app := fiber.New()
		app.Get("/signup/confirm/:token", svc.HandleSignupConfirmEmail)

		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/signup/confirm/confirm-ok-token", nil))
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusSeeOther {
			t.Fatalf("expected 303, got %d", resp.StatusCode)
		}
		assertAlertRedirect(t, resp, "/signin", "Email confirmed", "success")
		assertFlashOnlyCookies(t, resp)
	})

	t.Run("confirm token update error still redirects to signin", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		forceUsersUpdateError(t, svc)
		seedAuthUserWithOptions(t, svc, authUserSeedOptions{
			Email:                 "confirm-update-err@example.com",
			Password:              "Password1!",
			ConfirmToken:          "confirm-update-err",
			ConfirmTokenExpiresAt: time.Now().UTC().Add(time.Hour),
		})

		app := fiber.New()
		app.Get("/signup/confirm/:token", svc.HandleSignupConfirmEmail)

		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/signup/confirm/confirm-update-err", nil))
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusSeeOther {
			t.Fatalf("expected 303 redirect, got %d", resp.StatusCode)
		}
		assertAlertRedirect(t, resp, "/signin", "Email confirmed", "success")
		assertFlashOnlyCookies(t, resp)
	})

}

func TestAuthHandlersResetPasswordPaths(t *testing.T) {
	t.Run("HandleResetPasswordPage renders", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		app := fiber.New()
		app.Get("/resetpassword", svc.HandleResetPasswordPage)

		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/resetpassword", nil))
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
	})

	t.Run("HandleResetPassword shows a retry message when the lookup fails", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		forceUsersQueryError(t, svc)
		app := fiber.New()
		app.Post("/resetpassword", svc.HandleResetPassword)

		form := url.Values{"email": {"any@example.com"}}
		req := httptest.NewRequest(http.MethodPost, "/resetpassword", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		page := string(body)
		if !strings.Contains(page, "could not reset your password, please try again") {
			t.Fatalf("expected retry message on page, got %q", page)
		}
	})

	t.Run("HandleResetPassword reports an email it couldn't queue", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		user := seedAuthUserWithOptions(t, svc, authUserSeedOptions{Email: "reset@example.com", Password: "Password1!"})
		pool, err := ants.NewPool(1)
		if err != nil {
			t.Fatalf("new pool: %v", err)
		}
		pool.Release()
		if err := server.WithWorkPool(pool)(svc.Server); err != nil {
			t.Fatalf("set work pool: %v", err)
		}

		app := fiber.New()
		app.Post("/resetpassword", svc.HandleResetPassword)

		form := url.Values{"email": {user.Email}}
		req := httptest.NewRequest(http.MethodPost, "/resetpassword", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		if !strings.Contains(string(body), "could not reset your password, please try again") {
			t.Fatalf("expected the send error on the page")
		}
		if strings.Contains(string(body), "check your email") {
			t.Fatalf("expected no success message when the email wasn't queued")
		}
	})

	t.Run("HandleResetPassword validates blank email", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		app := fiber.New()
		app.Post("/resetpassword", svc.HandleResetPassword)

		req := httptest.NewRequest(http.MethodPost, "/resetpassword", strings.NewReader(""))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusOK {
			t.Fatalf("expected 200 with validation error, got %d", resp.StatusCode)
		}
	})

	t.Run("HandleResetPassword creates token for existing user", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		seedAuthUserWithOptions(t, svc, authUserSeedOptions{
			Email:    "reset@example.com",
			Password: "Password1!",
		})

		app := fiber.New()
		app.Post("/resetpassword", svc.HandleResetPassword)

		form := url.Values{"email": {"reset@example.com"}}
		req := httptest.NewRequest(http.MethodPost, "/resetpassword", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusOK {
			t.Fatalf("expected 200 success render, got %d", resp.StatusCode)
		}

		saved, err := svc.DB.Users.Where(ant.Eq(&models.Users.Email, "reset@example.com")).First(context.Background())
		if err != nil {
			t.Fatalf("load user: %v", err)
		}
		if saved.ResetToken == "" || !saved.ResetTokenExpiresAt.After(time.Now().UTC()) {
			t.Errorf("reset token = %q expires %v, want a saved token that expires later", saved.ResetToken, saved.ResetTokenExpiresAt)
		}
	})

	t.Run("HandleChangePasswordPage redirects on invalid token", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		app := fiber.New()
		app.Get("/resetpassword/change/:token", svc.HandleChangePasswordPage)

		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/resetpassword/change/invalid", nil))
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusSeeOther {
			t.Fatalf("expected 303, got %d", resp.StatusCode)
		}
	})

	t.Run("HandleChangePasswordPage renders page for valid token", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		seedAuthUserWithOptions(t, svc, authUserSeedOptions{
			Email:               "change@example.com",
			Password:            "Password1!",
			ResetToken:          "change-ok-token",
			ResetTokenExpiresAt: time.Now().UTC().Add(time.Hour),
		})

		app := fiber.New()
		app.Get("/resetpassword/change/:token", svc.HandleChangePasswordPage)

		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/resetpassword/change/change-ok-token", nil))
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusOK {
			t.Fatalf("expected 200 render, got %d", resp.StatusCode)
		}
	})

	t.Run("HandleResetPasswordUpdate redirects when token is missing", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		seedAuthUserWithOptions(t, svc, authUserSeedOptions{
			Email:               "flow@example.com",
			Password:            "Password1!",
			ResetToken:          "reset-ok-token",
			ResetTokenExpiresAt: time.Now().UTC().Add(time.Hour),
		})

		app := fiber.New()
		app.Post("/resetpassword/change", svc.HandleResetPasswordUpdate)

		missingToken := url.Values{"email": {"flow@example.com"}, "password": {"Password1!"}, "confirm": {"Password1!"}}
		req1 := httptest.NewRequest(http.MethodPost, "/resetpassword/change", strings.NewReader(missingToken.Encode()))
		req1.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp1, err := app.Test(req1)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp1.StatusCode != fiber.StatusSeeOther {
			t.Fatalf("expected 303 for missing token, got %d", resp1.StatusCode)
		}
		assertAlertRedirect(t, resp1, "/resetpassword", "something went wrong with the token", "error")
	})

	t.Run("reset password change page and update round trip", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		seedAuthUserWithOptions(t, svc, authUserSeedOptions{
			Email:               "roundtrip@example.com",
			Password:            "Password1!",
			ResetToken:          "roundtrip-token",
			ResetTokenExpiresAt: time.Now().UTC().Add(time.Hour),
		})

		app := fiber.New()
		app.Get("/resetpassword/change/:token", svc.HandleChangePasswordPage)
		app.Post("/resetpassword/change", svc.HandleResetPasswordUpdate)

		pageResp, err := app.Test(httptest.NewRequest(http.MethodGet, "/resetpassword/change/roundtrip-token", nil))
		if err != nil {
			t.Fatalf("change page request failed: %v", err)
		}
		page, err := io.ReadAll(pageResp.Body)
		if err != nil {
			t.Fatalf("read change page: %v", err)
		}

		form := url.Values{"password": {"NewPassword1!"}, "confirm": {"NewPassword1!"}}
		for _, m := range regexp.MustCompile(`<input type="hidden" name="(\w+)" value="([^"]*)"`).FindAllSubmatch(page, -1) {
			form.Set(string(m[1]), string(m[2]))
		}
		if form.Get("token") != "roundtrip-token" || form.Get("email") != "roundtrip@example.com" {
			t.Fatalf("expected token and email hidden inputs in the change page, got %v", form)
		}

		req := httptest.NewRequest(http.MethodPost, "/resetpassword/change", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("update request failed: %v", err)
		}
		if got := resp.Header.Get("Location"); got != "/signin" {
			t.Fatalf("expected /signin redirect, got %q", got)
		}
	})

	t.Run("HandleResetPasswordUpdate validates password confirmation", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		seedAuthUserWithOptions(t, svc, authUserSeedOptions{
			Email:               "flow2@example.com",
			Password:            "Password1!",
			ResetToken:          "reset-ok-token-2",
			ResetTokenExpiresAt: time.Now().UTC().Add(time.Hour),
		})

		app := fiber.New()
		app.Post("/resetpassword/change", svc.HandleResetPasswordUpdate)

		blankPwd := url.Values{"email": {"flow2@example.com"}, "token": {"reset-ok-token-2"}, "password": {""}, "confirm": {""}}
		req1 := httptest.NewRequest(http.MethodPost, "/resetpassword/change", strings.NewReader(blankPwd.Encode()))
		req1.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp1, err := app.Test(req1)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp1.StatusCode != fiber.StatusOK {
			t.Fatalf("expected 200 form error for blank password, got %d", resp1.StatusCode)
		}

		mismatch := url.Values{"email": {"flow2@example.com"}, "token": {"reset-ok-token-2"}, "password": {"Password1!"}, "confirm": {"Different1!"}}
		req2 := httptest.NewRequest(http.MethodPost, "/resetpassword/change", strings.NewReader(mismatch.Encode()))
		req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp2, err := app.Test(req2)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp2.StatusCode != fiber.StatusOK {
			t.Fatalf("expected 200 form error for mismatch, got %d", resp2.StatusCode)
		}
	})

	t.Run("HandleResetPasswordUpdate redirects when token verify fails", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		app := fiber.New()
		app.Post("/resetpassword/change", svc.HandleResetPasswordUpdate)

		form := url.Values{
			"email":    {"unknown@example.com"},
			"token":    {"missing-token"},
			"password": {"Password1!"},
			"confirm":  {"Password1!"},
		}
		req := httptest.NewRequest(http.MethodPost, "/resetpassword/change", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusSeeOther {
			t.Fatalf("expected 303 for expired token path, got %d", resp.StatusCode)
		}
		assertAlertRedirect(t, resp, "/resetpassword", "token has expired", "error")
	})

	t.Run("HandleResetPasswordUpdate redirects when update fails", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		seedAuthUserWithOptions(t, svc, authUserSeedOptions{
			Email:               "updatefail@example.com",
			Password:            "Password1!",
			ResetToken:          "update-ok-token",
			ResetTokenExpiresAt: time.Now().UTC().Add(time.Hour),
		})

		app := fiber.New()
		app.Post("/resetpassword/change", svc.HandleResetPasswordUpdate)

		form := url.Values{
			"email":    {"different@example.com"},
			"token":    {"update-ok-token"},
			"password": {"Password1!"},
			"confirm":  {"Password1!"},
		}
		req := httptest.NewRequest(http.MethodPost, "/resetpassword/change", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusSeeOther {
			t.Fatalf("expected 303 on update failure, got %d", resp.StatusCode)
		}
		assertAlertRedirect(t, resp, "/resetpassword", "something went wrong, try again", "error")
	})

	t.Run("HandleResetPasswordUpdate redirects to signin on success", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		seedAuthUserWithOptions(t, svc, authUserSeedOptions{
			Email:               "updatesuccess@example.com",
			Password:            "Password1!",
			ResetToken:          "update-success-token",
			ResetTokenExpiresAt: time.Now().UTC().Add(time.Hour),
		})

		app := fiber.New()
		app.Post("/resetpassword/change", svc.HandleResetPasswordUpdate)

		form := url.Values{
			"email":    {"updatesuccess@example.com"},
			"token":    {"update-success-token"},
			"password": {"NewPassword1!"},
			"confirm":  {"NewPassword1!"},
		}
		req := httptest.NewRequest(http.MethodPost, "/resetpassword/change", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusSeeOther {
			t.Fatalf("expected 303 on success, got %d", resp.StatusCode)
		}
		if got := resp.Header.Get("Location"); got != "/signin" {
			t.Fatalf("expected /signin redirect, got %q", got)
		}
	})

	t.Run("HandleResetPassword shows error when reset token update fails", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		seedAuthUserWithOptions(t, svc, authUserSeedOptions{
			Email:    "reset-update-err@example.com",
			Password: "Password1!",
		})
		forceUsersUpdateError(t, svc)

		app := fiber.New()
		app.Post("/resetpassword", svc.HandleResetPassword)

		form := url.Values{"email": {"reset-update-err@example.com"}}
		req := httptest.NewRequest(http.MethodPost, "/resetpassword", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != fiber.StatusOK {
			t.Fatalf("expected 200 with update error message, got %d", resp.StatusCode)
		}
	})
}

// assertSessionOnlyCookies fails unless resp sets a session_id cookie and no
// Auth cookie.
func assertSessionOnlyCookies(t *testing.T, resp *http.Response) {
	t.Helper()

	if cookieValueByName(resp, "session_id") == "" {
		t.Fatalf("expected a session_id cookie")
	}
	if cookieValueByName(resp, "Auth") != "" {
		t.Fatalf("expected no Auth cookie")
	}
}

func newAuthServiceForTests(t *testing.T) *service {
	t.Helper()

	srv := &server.Server{
		Env: &appenv.Env{
			AppName:   "miconsul",
			JWTSecret: strings.Repeat("x", 32),
		},
		DB:             dbtest.New(t),
		SessionStore:   session.NewStore(),
		TracerProvider: noop.NewTracerProvider(),
	}

	svc, err := New(srv)
	if err != nil {
		t.Fatalf("new auth service: %v", err)
	}

	return svc
}

func seedAuthUser(t *testing.T, svc *service, email, password, confirmToken string) models.User {
	t.Helper()

	return seedAuthUserWithOptions(t, svc, authUserSeedOptions{
		Email:        email,
		Password:     password,
		ConfirmToken: confirmToken,
	})
}

type authUserSeedOptions struct {
	Email                 string
	Password              string
	ConfirmToken          string
	ConfirmTokenExpiresAt time.Time
	ResetToken            string
	ResetTokenExpiresAt   time.Time
	Theme                 string
	Locale                string
}

func seedAuthUserWithOptions(t *testing.T, svc *service, opts authUserSeedOptions) models.User {
	t.Helper()

	hash, err := bcrypt.GenerateFromPassword([]byte(opts.Password), 12)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}

	confirmExp := opts.ConfirmTokenExpiresAt
	if opts.ConfirmToken != "" && confirmExp.IsZero() {
		confirmExp = time.Now().UTC().Add(time.Hour)
	}

	u := models.User{
		Email:                 opts.Email,
		Password:              string(hash),
		ConfirmEmailToken:     opts.ConfirmToken,
		ConfirmEmailExpiresAt: confirmExp,
		ResetToken:            opts.ResetToken,
		ResetTokenExpiresAt:   opts.ResetTokenExpiresAt,
		Theme:                 opts.Theme,
		Locale:                opts.Locale,
		Role:                  models.UserRoleUser,
	}
	dbtest.Insert(t, &svc.DB.Users, &u)

	return u
}

// assertAlertRedirect fails unless resp redirects to exactly path, with no
// query, and carries a flash alert containing msg at level.
func assertAlertRedirect(t *testing.T, resp *http.Response, path, msg, level string) {
	t.Helper()

	if got := resp.Header.Get("Location"); got != path {
		t.Fatalf("Location = %q, want %q", got, path)
	}
	gotMsg, gotLevel := servertest.FlashAlert(t, resp)
	if !strings.Contains(gotMsg, msg) || gotLevel != level {
		t.Fatalf("flash alert = %q %q, want %q %q", gotMsg, gotLevel, msg, level)
	}
}

// assertFlashOnlyCookies fails if resp sets any cookie besides the flash
// cookie, such as a session.
func assertFlashOnlyCookies(t *testing.T, resp *http.Response) {
	t.Helper()

	for _, cookie := range resp.Cookies() {
		if cookie.Name != fiber.FlashCookieName {
			t.Fatalf("unexpected cookie %q", cookie.Name)
		}
	}
}

func TestAuthPagesIgnoreMsgQuery(t *testing.T) {
	svc := newAuthServiceForTests(t)
	app := fiber.New()
	app.Get("/signin", svc.HandleSigninPage)
	app.Get("/signup", svc.HandleSignupPage)
	app.Get("/resetpassword", svc.HandleResetPasswordPage)

	for _, path := range []string{"/signin", "/signup", "/resetpassword"} {
		t.Run(path, func(t *testing.T) {
			resp, err := app.Test(httptest.NewRequest(http.MethodGet, path+"?msg=spoofed+message", nil))
			if err != nil {
				t.Fatalf("request failed: %v", err)
			}
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}
			if resp.StatusCode != fiber.StatusOK {
				t.Fatalf("expected 200, got %d", resp.StatusCode)
			}
			if strings.Contains(string(body), "spoofed message") {
				t.Fatalf("expected the msg query not to be rendered")
			}
		})
	}
}

func TestAuthPagesRenderFlashAlertInline(t *testing.T) {
	svc := newAuthServiceForTests(t)
	app := fiber.New()
	app.Get("/signin", svc.HandleSigninPage)
	app.Get("/resetpassword", svc.HandleResetPasswordPage)
	app.Get("/flash/*", func(c fiber.Ctx) error {
		return svc.RedirectWithAlert(c, "/"+c.Params("*"), "Email confirmed", view.LevelSuccess)
	})

	for _, path := range []string{"/signin", "/resetpassword"} {
		t.Run(path, func(t *testing.T) {
			redirect, err := app.Test(httptest.NewRequest(http.MethodGet, "/flash"+path, nil))
			if err != nil {
				t.Fatalf("flash request failed: %v", err)
			}

			req := httptest.NewRequest(http.MethodGet, path, nil)
			for _, cookie := range redirect.Cookies() {
				req.AddCookie(cookie)
			}
			resp, err := app.Test(req)
			if err != nil {
				t.Fatalf("request failed: %v", err)
			}
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}

			html := string(body)
			if !strings.Contains(html, "alert-success") || !strings.Contains(html, "Email confirmed") {
				t.Fatalf("expected the flash alert inline on the page")
			}
			if strings.Contains(html, "toast-card") {
				t.Fatalf("expected no toast for a flash alert")
			}
		})
	}
}

func TestAuthHandlersLogTheCauseAndHideItFromThePage(t *testing.T) {
	captureLog := func(t *testing.T) *bytes.Buffer {
		t.Helper()
		out := &bytes.Buffer{}
		log.SetOutput(out)
		t.Cleanup(func() { log.SetOutput(os.Stderr) })
		return out
	}
	send := func(t *testing.T, app *fiber.App, method, path string, form url.Values) *http.Response {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		return resp
	}
	signupForm := url.Values{"email": {"new@example.com"}, "password": {"Password1!"}, "confirm": {"Password1!"}}

	t.Run("sign up when the user can't be saved", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		forceUsersCreateError(t, svc)
		logged := captureLog(t)
		app := fiber.New()
		app.Post("/signup", svc.HandleSignup)

		body, _ := io.ReadAll(send(t, app, http.MethodPost, "/signup", signupForm).Body)
		if page := string(body); !strings.Contains(page, "could not sign you up, please try again") || strings.Contains(page, "forced users") {
			t.Errorf("page should show only the generic message, got %q", page)
		}
		if !strings.Contains(logged.String(), "forced users insert error") {
			t.Errorf("log = %q, want the database cause", logged)
		}
	})

	t.Run("sign up when the confirmation email can't be sent", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		svc.Env.EmailSMTPURL = "127.0.0.1"
		logged := captureLog(t)
		app := fiber.New()
		app.Post("/signup", svc.HandleSignup)

		send(t, app, http.MethodPost, "/signup", signupForm)
		if !strings.Contains(logged.String(), "send signup email") {
			t.Errorf("log = %q, want the email failure", logged)
		}
	})

	t.Run("reset link when the token lookup fails", func(t *testing.T) {
		svc := newAuthServiceForTests(t)
		forceUsersQueryError(t, svc)
		logged := captureLog(t)
		app := fiber.New()
		app.Get("/resetpassword/change/:token", svc.HandleChangePasswordPage)
		app.Post("/resetpassword/change", svc.HandleResetPasswordUpdate)

		resp := send(t, app, http.MethodGet, "/resetpassword/change/reset-token", nil)
		assertAlertRedirect(t, resp, "/resetpassword", "could not check your link, please try again", "error")

		form := url.Values{"email": {"ana@example.com"}, "token": {"reset-token"}, "password": {"Password1!"}, "confirm": {"Password1!"}}
		resp = send(t, app, http.MethodPost, "/resetpassword/change", form)
		assertAlertRedirect(t, resp, "/resetpassword", "could not check your link, please try again", "error")

		if got := strings.Count(logged.String(), "no such table"); got != 2 {
			t.Errorf("log = %q, want the database cause for both requests", logged)
		}
	})
}

func TestAuthHandlersAnswerTheSameForEveryEmail(t *testing.T) {
	post := func(t *testing.T, svc *service, path, email string) (status int, location, body string) {
		t.Helper()
		app := fiber.New()
		app.Post("/signup", svc.HandleSignup)
		app.Post("/resetpassword", svc.HandleResetPassword)

		form := url.Values{"email": {email}, "password": {"Password1!"}, "confirm": {"Password1!"}}
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0})
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		if resp.StatusCode == fiber.StatusSeeOther {
			message, level := servertest.FlashAlert(t, resp)
			raw = []byte(level + ": " + message)
		}
		return resp.StatusCode, resp.Header.Get("Location"), strings.ReplaceAll(string(raw), email, "EMAIL")
	}
	stopPool := func(t *testing.T, svc *service) {
		t.Helper()
		pool, err := ants.NewPool(1)
		if err != nil {
			t.Fatalf("new pool: %v", err)
		}
		pool.Release()
		if err := server.WithWorkPool(pool)(svc.Server); err != nil {
			t.Fatalf("set work pool: %v", err)
		}
	}

	tests := []struct {
		name  string
		path  string
		setup func(*testing.T, *service)
		want  string
	}{
		{"sign up", "/signup", func(*testing.T, *service) {}, "check your email for next steps"},
		{"sign up without a mail server", "/signup", func(_ *testing.T, svc *service) { svc.Env.EmailSMTPURL = "127.0.0.1" }, "failed to send confirmation email, please try again"},
		{"reset password", "/resetpassword", func(*testing.T, *service) {}, "check your email for next steps"},
		{"reset password with a closed work pool", "/resetpassword", stopPool, "could not reset your password, please try again"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newAuthServiceForTests(t)
			seedAuthUser(t, svc, "confirmed@example.com", "Other-Pass-1", "")
			seedAuthUser(t, svc, "pending@example.com", "Other-Pass-1", "pending-token")
			tt.setup(t, svc)

			wantStatus, wantLocation, wantBody := post(t, svc, tt.path, "unknown@example.com")
			if !strings.Contains(wantBody, tt.want) {
				t.Fatalf("body = %q, want %q", wantBody, tt.want)
			}
			for _, email := range []string{"confirmed@example.com", "pending@example.com"} {
				status, location, body := post(t, svc, tt.path, email)
				if status != wantStatus || location != wantLocation || body != wantBody {
					t.Errorf("%s = %d %q %q, want the unknown email's %d %q %q", email, status, location, body, wantStatus, wantLocation, wantBody)
				}
			}
		})
	}
}

func TestSignupLeavesAConfirmedUserUntouched(t *testing.T) {
	svc := newAuthServiceForTests(t)
	before := seedAuthUser(t, svc, "confirmed@example.com", "Old-Pass-1", "")

	if err := svc.signup(t.Context(), before.Email, "New-Pass-1"); err != nil {
		t.Fatalf("signup: %v", err)
	}

	after, err := svc.takeUserByEmail(t.Context(), before.Email)
	if err != nil {
		t.Fatalf("take user: %v", err)
	}
	if after.ID != before.ID || after.Password != before.Password || after.ConfirmEmailToken != "" {
		t.Errorf("user = id %d, confirm token %q, want the same user, password and no token", after.ID, after.ConfirmEmailToken)
	}
}

func TestUnknownEmailTakesAsLongAsAWrongPassword(t *testing.T) {
	cost, err := bcrypt.Cost([]byte(unknownUserPasswordHash))
	if err != nil || cost != passwordHashCost {
		t.Fatalf("cost = %d, %v, want %d", cost, err, passwordHashCost)
	}

	svc := newAuthServiceForTests(t)
	hash, err := bcrypt.GenerateFromPassword([]byte("Password1!"), passwordHashCost)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	dbtest.Insert(t, &svc.DB.Users, &models.User{UID: models.NewUID(), Email: "known@example.com", Password: string(hash)})

	elapsed := func(email string) time.Duration {
		start := time.Now()
		if _, err := svc.authenticateCredentials(t.Context(), email, "Wrong-Pass-1"); !errors.Is(err, errAuthInvalidCredentials) {
			t.Fatalf("%s error = %v, want errAuthInvalidCredentials", email, err)
		}
		return time.Since(start)
	}
	known, unknown := elapsed("known@example.com"), elapsed("unknown@example.com")
	if unknown < known/4 {
		t.Errorf("unknown email answered in %v and a wrong password in %v", unknown, known)
	}
}
