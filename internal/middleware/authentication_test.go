package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"miconsul/internal/database"
	"miconsul/internal/database/dbtest"
	"miconsul/internal/lib/appenv"
	"miconsul/internal/models"
	"miconsul/internal/services/auth"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/skudra-go/ant"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

type testAuthRuntime struct {
	env *appenv.Env
	db  *database.Database
}

func (rt testAuthRuntime) Session(c fiber.Ctx) (*session.Session, error) {
	return nil, errors.New("not implemented in middleware tests")
}

func (rt testAuthRuntime) SessionWrite(c fiber.Ctx, k string, v any) error {
	return nil
}

func (rt testAuthRuntime) SessionRead(c fiber.Ctx, key string, defaultVal string) string {
	return defaultVal
}

func (rt testAuthRuntime) SessionRotate(c fiber.Ctx, k string, v any) error {
	return nil
}

func (rt testAuthRuntime) AppEnv() *appenv.Env    { return rt.env }
func (rt testAuthRuntime) AppDB() *database.AppDB { return rt.db.AppDB }

func (rt testAuthRuntime) NewCookie(name, value string, validFor time.Duration) *fiber.Cookie {
	return &fiber.Cookie{Name: name, Value: value, Expires: time.Now().Add(validFor)}
}

func (rt testAuthRuntime) Trace(ctx context.Context, spanName string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	return ctx, trace.SpanFromContext(ctx)
}

func TestMustAuthenticate(t *testing.T) {
	rt, regular, token := newMiddlewareAuthRuntime(t)

	t.Run("json unauthenticated returns 401", func(t *testing.T) {
		app := fiber.New()
		app.Get("/protected", MustAuthenticate(rt), func(c fiber.Ctx) error { return c.SendStatus(http.StatusNoContent) })

		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Accept", "application/json")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", resp.StatusCode)
		}
	})

	t.Run("html htmx unauthenticated returns 401 with HX-Redirect", func(t *testing.T) {
		app := fiber.New()
		app.Get("/protected", MustAuthenticate(rt), func(c fiber.Ctx) error { return c.SendStatus(http.StatusNoContent) })

		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Accept", "text/html")
		req.Header.Set("HX-Request", "true")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", resp.StatusCode)
		}
		if got := resp.Header.Get("HX-Redirect"); got != "/logout" {
			t.Fatalf("expected HX-Redirect /logout, got %q", got)
		}
	})

	t.Run("html unauthenticated redirects", func(t *testing.T) {
		app := fiber.New()
		app.Get("/protected", MustAuthenticate(rt), func(c fiber.Ctx) error { return c.SendStatus(http.StatusNoContent) })

		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Accept", "text/html")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != http.StatusFound && resp.StatusCode != http.StatusSeeOther && resp.StatusCode != http.StatusTemporaryRedirect {
			t.Fatalf("expected redirect status, got %d", resp.StatusCode)
		}
		if got := resp.Header.Get("Location"); got != "/logout" {
			t.Fatalf("expected Location /logout, got %q", got)
		}
	})

	t.Run("authenticated request reaches handler with uid", func(t *testing.T) {
		app := fiber.New()
		app.Get("/protected", MustAuthenticate(rt), func(c fiber.Ctx) error {
			if got := c.Locals("uid"); got != regular.UID {
				t.Fatalf("expected uid local %q, got %#v", regular.UID, got)
			}
			return c.SendStatus(http.StatusNoContent)
		})

		req := httptest.NewRequest(http.MethodGet, "/protected", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("expected 204, got %d", resp.StatusCode)
		}
	})
}

func TestMustBeAdmin(t *testing.T) {
	rt, regular, regularToken, admin, adminToken := newMiddlewareAdminRuntime(t)

	t.Run("json unauthenticated returns 401", func(t *testing.T) {
		app := fiber.New()
		app.Get("/admin", MustBeAdmin(rt), func(c fiber.Ctx) error { return c.SendStatus(http.StatusNoContent) })

		req := httptest.NewRequest(http.MethodGet, "/admin", nil)
		req.Header.Set("Accept", "application/json")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", resp.StatusCode)
		}
	})

	t.Run("json non-admin returns 403", func(t *testing.T) {
		app := fiber.New()
		app.Get("/admin", MustBeAdmin(rt), func(c fiber.Ctx) error { return c.SendStatus(http.StatusNoContent) })

		req := httptest.NewRequest(http.MethodGet, "/admin", nil)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Authorization", "Bearer "+regularToken)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403, got %d", resp.StatusCode)
		}
	})

	t.Run("html non-admin redirects when not htmx", func(t *testing.T) {
		app := fiber.New()
		app.Get("/admin", MustBeAdmin(rt), func(c fiber.Ctx) error { return c.SendStatus(http.StatusNoContent) })

		req := httptest.NewRequest(http.MethodGet, "/admin", nil)
		req.Header.Set("Accept", "text/html")
		req.Header.Set("Authorization", "Bearer "+regularToken)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != http.StatusFound && resp.StatusCode != http.StatusSeeOther && resp.StatusCode != http.StatusTemporaryRedirect {
			t.Fatalf("expected redirect status, got %d", resp.StatusCode)
		}
		if got := resp.Header.Get("Location"); got != "/logout" {
			t.Fatalf("expected Location /logout, got %q", got)
		}
	})

	t.Run("html htmx non-admin returns 403", func(t *testing.T) {
		app := fiber.New()
		app.Get("/admin", MustBeAdmin(rt), func(c fiber.Ctx) error { return c.SendStatus(http.StatusNoContent) })

		req := httptest.NewRequest(http.MethodGet, "/admin", nil)
		req.Header.Set("Accept", "text/html")
		req.Header.Set("HX-Request", "true")
		req.Header.Set("Authorization", "Bearer "+regularToken)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403, got %d", resp.StatusCode)
		}
	})

	t.Run("admin request reaches handler", func(t *testing.T) {
		app := fiber.New()
		app.Get("/admin", MustBeAdmin(rt), func(c fiber.Ctx) error {
			if got := c.Locals("uid"); got != admin.UID {
				t.Fatalf("expected uid local %q, got %#v", admin.UID, got)
			}
			return c.SendStatus(http.StatusNoContent)
		})

		req := httptest.NewRequest(http.MethodGet, "/admin", nil)
		req.Header.Set("Authorization", "Bearer "+adminToken)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("expected 204, got %d", resp.StatusCode)
		}
	})

	if regular.UID == "" {
		t.Fatalf("guard to keep regular user referenced")
	}
}

func TestMaybeAuthenticate(t *testing.T) {
	rt, user, token := newMiddlewareAuthRuntime(t)

	t.Run("without token still reaches next handler", func(t *testing.T) {
		app := fiber.New()
		app.Get("/maybe", MaybeAuthenticate(rt), func(c fiber.Ctx) error {
			if got := c.Locals("uid"); got != "" {
				t.Fatalf("expected empty uid for unauthenticated request, got %#v", got)
			}
			return c.SendStatus(http.StatusNoContent)
		})

		req := httptest.NewRequest(http.MethodGet, "/maybe", nil)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("expected 204, got %d", resp.StatusCode)
		}
	})

	t.Run("with valid token sets user locals", func(t *testing.T) {
		app := fiber.New()
		app.Get("/maybe", MaybeAuthenticate(rt), func(c fiber.Ctx) error {
			if got := c.Locals("uid"); got != user.UID {
				t.Fatalf("expected uid local %q, got %#v", user.UID, got)
			}
			return c.SendStatus(http.StatusNoContent)
		})

		req := httptest.NewRequest(http.MethodGet, "/maybe", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("request failed: %v", err)
		}
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("expected 204, got %d", resp.StatusCode)
		}
	})
}

func newMiddlewareAuthRuntime(t *testing.T) (testAuthRuntime, models.User, string) {
	t.Helper()
	db := dbtest.New(t)

	rt := testAuthRuntime{env: &appenv.Env{JWTSecret: "01234567890123456789012345678901"}, db: db}
	user := models.User{UID: "usr_regular", Email: "regular@example.com", Role: models.UserRoleUser}
	dbtest.Insert(t, &db.Users, &user)

	token, err := auth.JWTCreateToken(rt.env, auth.NewAuthClaims(user, false))
	if err != nil {
		t.Fatalf("create token: %v", err)
	}

	return rt, user, token
}

func newMiddlewareAdminRuntime(t *testing.T) (testAuthRuntime, models.User, string, models.User, string) {
	t.Helper()
	rt, regular, regularToken := newMiddlewareAuthRuntime(t)
	admin := models.User{UID: "usr_admin", Email: "admin@example.com", Role: models.UserRoleAdmin}
	dbtest.Insert(t, &rt.db.Users, &admin)
	adminToken, err := auth.JWTCreateToken(rt.env, auth.NewAuthClaims(admin, false))
	if err != nil {
		t.Fatalf("create admin token: %v", err)
	}

	return rt, regular, regularToken, admin, adminToken
}

func TestAuthenticatedUserThemeFallback(t *testing.T) {
	rt, user, token := newMiddlewareAuthRuntime(t)
	f := models.Users
	if _, err := rt.db.Users.Where(ant.Eq(&f.ID, user.ID)).Update(t.Context(), ant.Set(&f.Theme, "dark")); err != nil {
		t.Fatalf("save user theme: %v", err)
	}

	tests := []struct {
		name   string
		token  string
		cookie string
		want   string
	}{
		{"signed in without cookie uses the saved theme", token, "", "dark"},
		{"signed in with cookie keeps the cookie", token, "light", "light"},
		{"anonymous without cookie follows the OS", "", "", ""},
	}

	for _, tt := range tests {
		app := fiber.New()
		app.Get("/maybe", UITheme(), MaybeAuthenticate(rt), func(c fiber.Ctx) error {
			if got, _ := c.Locals("theme").(string); got != tt.want {
				t.Errorf("%s: theme = %q, want %q", tt.name, got, tt.want)
			}
			return c.SendStatus(http.StatusNoContent)
		})

		req := httptest.NewRequest(http.MethodGet, "/maybe", nil)
		if tt.token != "" {
			req.Header.Set("Authorization", "Bearer "+tt.token)
		}
		if tt.cookie != "" {
			req.AddCookie(&http.Cookie{Name: "theme", Value: tt.cookie})
		}
		if _, err := app.Test(req); err != nil {
			t.Fatalf("%s: request failed: %v", tt.name, err)
		}
	}
}

func TestAuthenticatedUserLocaleFallback(t *testing.T) {
	rt, user, token := newMiddlewareAuthRuntime(t)
	f := models.Users
	if _, err := rt.db.Users.Where(ant.Eq(&f.ID, user.ID)).Update(t.Context(), ant.Set(&f.Locale, "en-US")); err != nil {
		t.Fatalf("save user locale: %v", err)
	}

	tests := []struct {
		name           string
		token          string
		cookie         string
		acceptLanguage string
		want           string
	}{
		{"signed in without cookie uses the saved locale", token, "", "es-MX", "en-US"},
		{"signed in with cookie keeps the cookie", token, "es-MX", "en-US", "es-MX"},
		{"signed in with an unknown cookie uses the saved locale", token, "fr-CA", "es-MX", "en-US"},
		{"anonymous without cookie uses the browser", "", "", "es-MX", "es-MX"},
	}

	for _, tt := range tests {
		app := fiber.New()
		app.Get("/maybe", LocaleLang(), MaybeAuthenticate(rt), func(c fiber.Ctx) error {
			if got, _ := c.Locals("locale").(string); got != tt.want {
				t.Errorf("%s: locale = %q, want %q", tt.name, got, tt.want)
			}
			return c.SendStatus(http.StatusNoContent)
		})

		req := httptest.NewRequest(http.MethodGet, "/maybe", nil)
		if tt.token != "" {
			req.Header.Set("Authorization", "Bearer "+tt.token)
		}
		if tt.cookie != "" {
			req.AddCookie(&http.Cookie{Name: "locale", Value: tt.cookie})
		}
		req.Header.Set("Accept-Language", tt.acceptLanguage)
		if _, err := app.Test(req); err != nil {
			t.Fatalf("%s: request failed: %v", tt.name, err)
		}
	}
}

func TestAuthOutcomeOnRequestSpan(t *testing.T) {
	rt, regular, regularToken, admin, adminToken := newMiddlewareAdminRuntime(t)

	tests := []struct {
		name       string
		token      string
		wantResult string
		wantDenied string
		wantUser   string
	}{
		{"anonymous", "", "unauthenticated", "unauthenticated", ""},
		{"regular user on an admin route", regularToken, "authenticated", "forbidden", regular.UID},
		{"admin", adminToken, "authenticated", "", admin.UID},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := tracetest.NewSpanRecorder()
			tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))

			app := fiber.New()
			app.Use(func(c fiber.Ctx) error {
				ctx, span := tp.Tracer("test").Start(c.Context(), "request")
				defer span.End()
				c.SetContext(ctx)
				return c.Next()
			})
			app.Get("/admin", MustBeAdmin(rt), func(c fiber.Ctx) error { return c.SendStatus(http.StatusNoContent) })

			req := httptest.NewRequest(http.MethodGet, "/admin", nil)
			req.Header.Set("Accept", "application/json")
			if tt.token != "" {
				req.Header.Set("Authorization", "Bearer "+tt.token)
			}
			if _, err := app.Test(req, fiber.TestConfig{Timeout: 0}); err != nil {
				t.Fatalf("request failed: %v", err)
			}

			spans := rec.Ended()
			if len(spans) != 1 {
				t.Fatalf("recorded %d spans, want 1", len(spans))
			}
			attrs := map[string]string{}
			for _, kv := range spans[0].Attributes() {
				attrs[string(kv.Key)] = kv.Value.AsString()
			}
			if attrs["auth.provider"] != "local" || attrs["auth.result"] != tt.wantResult {
				t.Errorf("auth.provider=%q auth.result=%q, want local/%s", attrs["auth.provider"], attrs["auth.result"], tt.wantResult)
			}
			if attrs["auth.denied"] != tt.wantDenied {
				t.Errorf("auth.denied = %q, want %q", attrs["auth.denied"], tt.wantDenied)
			}
			if attrs["user.id"] != tt.wantUser {
				t.Errorf("user.id = %q, want %q", attrs["user.id"], tt.wantUser)
			}
			if spans[0].Status().Code != codes.Unset {
				t.Errorf("span status = %v, want unset", spans[0].Status().Code)
			}
		})
	}
}

func TestAuthenticationDoesNotSignOutOnADatabaseError(t *testing.T) {
	guards := map[string]func(auth.Runtime) fiber.Handler{
		"MustAuthenticate": MustAuthenticate,
		"MustBeAdmin":      MustBeAdmin,
	}
	for name, guard := range guards {
		t.Run(name, func(t *testing.T) {
			rt, _, _, _, token := newMiddlewareAdminRuntime(t)
			pool, err := rt.db.SQLDB()
			if err != nil {
				t.Fatalf("get sql db handle: %v", err)
			}
			if _, err := pool.ExecContext(t.Context(), "ALTER TABLE users RENAME TO users_unreachable"); err != nil {
				t.Fatalf("rename users table: %v", err)
			}

			app := fiber.New()
			app.Get("/protected", guard(rt), func(c fiber.Ctx) error { return c.SendStatus(http.StatusNoContent) })

			for _, htmx := range []string{"", "true"} {
				req := httptest.NewRequest(http.MethodGet, "/protected", nil)
				req.Header.Set("Accept", "text/html")
				req.Header.Set("Authorization", "Bearer "+token)
				req.Header.Set("HX-Request", htmx)
				resp, err := app.Test(req)
				if err != nil {
					t.Fatalf("request failed: %v", err)
				}
				if resp.StatusCode != http.StatusInternalServerError {
					t.Errorf("HX-Request %q: status = %d, want 500", htmx, resp.StatusCode)
				}
				if location := resp.Header.Get("Location") + resp.Header.Get("HX-Redirect"); location != "" {
					t.Errorf("HX-Request %q: redirected to %q, want no sign out", htmx, location)
				}
			}
		})
	}
}
