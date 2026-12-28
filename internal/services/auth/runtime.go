package auth

import (
	"context"
	"errors"
	"fmt"

	"miconsul/internal/database"
	"miconsul/internal/lib/appenv"
	"miconsul/internal/models"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/log"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/skudra-go/ant"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// ErrUserLookup is returned by Authenticate when the database fails to load the
// signed-in user, so the request is neither signed in nor signed out.
var ErrUserLookup = errors.New("look up signed-in user")

type Runtime interface {
	Session(c fiber.Ctx) (*session.Session, error)
	SessionWrite(c fiber.Ctx, k string, v any) error
	SessionRead(c fiber.Ctx, key string, defaultVal string) string
	SessionRotate(c fiber.Ctx, k string, v any) error
	AppEnv() *appenv.Env
	AppDB() *database.AppDB
	Trace(ctx context.Context, spanName string, opts ...trace.SpanStartOption) (context.Context, trace.Span)
}

type Authenticator interface {
	Authenticate(c fiber.Ctx) (models.User, error)
	Metadata() AuthenticatorMeta
}

type AuthenticatorMeta struct {
	Enabled                bool
	SigninPath             string
	SignoutPath            string
	ErrorQueryKey          string
	LoggedOutQueryKey      string
	SkipRedirectSessionKey string
	ErrorCountSessionKey   string
	ErrorRedirectMax       int
	ErrorMessage           string
	SignedOutMessage       string
	// RefusedMessages maps the error codes of accounts that may not sign in,
	// which a retry does not change, to the message for the user.
	RefusedMessages map[string]string
}

// Authenticate resolves request identity (bearer JWT or session)
// and returns the current user for this request. The outcome is recorded on
// the request span as auth.provider, auth.result and, when signed in, user.id.
func Authenticate(c fiber.Ctx, rt Runtime) (models.User, error) {
	span := trace.SpanFromContext(c.Context())
	provider := "local"
	if logtoEnabled(rt.AppEnv()) {
		provider = "logto"
	}

	authenticator := selectAuthenticator(rt)
	user, err := authenticator.Authenticate(c)
	if errors.Is(err, ErrUserLookup) {
		log.Error("authenticate:", err)
		span.SetAttributes(attribute.String("auth.provider", provider), attribute.String("auth.result", "error"))
		return models.User{}, err
	}
	if err != nil {
		span.SetAttributes(attribute.String("auth.provider", provider), attribute.String("auth.result", "unauthenticated"))
		return models.User{}, err
	}

	span.SetAttributes(
		attribute.String("auth.provider", provider),
		attribute.String("auth.result", "authenticated"),
		attribute.String("user.id", user.UID),
	)
	return user, nil
}

func selectAuthenticator(rt Runtime) Authenticator {
	switch {
	case logtoEnabled(rt.AppEnv()):
		return NewLogtoStrategy(rt)
	default:
		return NewLocalStrategy(rt)
	}
}

// TakeUserByExtID returns the user with the extID of the sign-in provider, or an
// error wrapping ant.ErrNotFound when there is none.
func TakeUserByExtID(ctx context.Context, rt Runtime, extID string) (models.User, error) {
	user, err := rt.AppDB().Users.Where(ant.Eq(&models.Users.ExtID, extID)).First(ctx)
	if err != nil {
		return models.User{}, fmt.Errorf("take user by ext id: %w", err)
	}

	return *user, nil
}

// signedInUserError wraps the error of loading the signed-in user, with
// ErrUserLookup unless the user does not exist.
func signedInUserError(err error) error {
	if errors.Is(err, ant.ErrNotFound) {
		return fmt.Errorf("find signed-in user: %w", err)
	}

	return fmt.Errorf("%w: %w", ErrUserLookup, err)
}
