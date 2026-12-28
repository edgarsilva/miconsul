// Package auth provides authentication services
// e.g. signup, login, logout, etc.
package auth

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
	"unicode"

	"miconsul/internal/mailer"
	"miconsul/internal/models"
	"miconsul/internal/server"

	"github.com/skudra-go/ant"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/crypto/bcrypt"
)

type service struct {
	*server.Server
	tracer trace.Tracer
}

const (
	passwordHashCost = 12

	// unknownUserPasswordHash is compared with the password given for an email that
	// has no user, so both cases take the same time. It matches no known password.
	unknownUserPasswordHash = "$2a$12$Q44gJFq0pqCCjJqfmP1UP.fsfOutjka3cy6OwyRSh93Gjn.ohwbNu"
)

var (
	errAuthInvalidCredentials  = errors.New("invalid credentials")
	errAuthPendingConfirmation = errors.New("email pending confirmation")
	errAuthSessionCreate       = errors.New("create session")
	errLogtoEmailLinked        = errors.New("email belongs to a user with another logto account")
	errLogtoEmailUnverified    = errors.New("email of an existing user is not verified by logto")
	errAuthSignupEmailSend     = errors.New("send signup email")

	// ErrLogtoPartiallyConfigured is returned by New when some, but not all,
	// Logto settings are set.
	ErrLogtoPartiallyConfigured = errors.New("LOGTO_URL, LOGTO_APP_ID, LOGTO_APP_SECRET and LOGTO_RESOURCE must be set together")
)

func New(s *server.Server) (*service, error) {
	if s == nil {
		return nil, errors.New("auth service requires a non-nil server")
	}
	if s.Env == nil {
		return nil, errors.New("auth service requires a non-nil server env")
	}
	if s.TracerProvider == nil {
		return nil, errors.New("auth service requires a server tracer provider")
	}
	if missing := missingLogtoSettings(s.Env); len(missing) > 0 && len(missing) < 4 {
		return nil, fmt.Errorf("%w: missing %s", ErrLogtoPartiallyConfigured, strings.Join(missing, ", "))
	}

	tracerName := s.Env.OTelTracerAuth
	if tracerName == "" {
		tracerName = s.Env.AppName + ".auth"
	}

	return &service{
		Server: s,
		tracer: s.TracerProvider.Tracer(tracerName),
	}, nil
}

func (s *service) Trace(ctx context.Context, spanName string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	if ctx == nil {
		ctx = context.Background()
	}

	return s.tracer.Start(ctx, spanName, opts...)
}

// signup creates an unconfirmed user with email and password and emails the
// confirmation link. An email with an unconfirmed user gets a new link, and one
// with a confirmed user gets a notice that the account exists. The email is sent
// synchronously, so a failure returns errAuthSignupEmailSend in every case.
func (s *service) signup(ctx context.Context, email string, password string) error {
	pwd, err := bcrypt.GenerateFromPassword([]byte(password), passwordHashCost)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}

	status, err := s.classifySignupEmail(ctx, email)
	if err != nil {
		return err
	}

	token := newConfirmEmailToken()
	switch status {
	case signupEmailAvailable:
		if _, err := s.createUser(ctx, email, string(pwd), token); err != nil {
			return err
		}
	case signupEmailPending:
		if err := s.updateUserConfirmToken(ctx, email, token); err != nil {
			return err
		}
	case signupEmailTaken:
		return s.sendSignupEmail(func() error { return mailer.AccountExists(s.Env, email) })
	}

	return s.sendSignupEmail(func() error { return mailer.ConfirmEmail(s.Env, email, token) })
}

// sendSignupEmail calls send when outbound email is configured.
func (s *service) sendSignupEmail(send func() error) error {
	if s.Env.EmailSMTPURL == "" {
		return nil
	}

	if err := send(); err != nil {
		return fmt.Errorf("%w: %w", errAuthSignupEmailSend, err)
	}
	return nil
}

// validatePassword returns nil if valid, otherwise returns an error
func (s *service) validatePassword(pwd string) error {
	if len(pwd) < 8 {
		return errors.New("password is too short")
	}

	if !strings.ContainsAny(pwd, "1234567890") {
		return errors.New("password must contain at least 1 digit (numbers from 0 to 9)")
	}

	if !strings.ContainsAny(pwd, "!@#$%^&*().-_ ") {
		return errors.New("password must contain at least 1 special character e.g. !@#$%^&*().-_ or space")
	}

	return nil
}

// createUser creates a new row in the users table
func (s *service) createUser(ctx context.Context, email, password, token string) (models.User, error) {
	user := models.User{
		Email:                 email,
		Password:              password,
		ConfirmEmailToken:     token,
		ConfirmEmailExpiresAt: time.Now().UTC().Add(time.Hour * 1),
		Role:                  models.UserRoleUser,
	}

	if err := s.DB.Users.Insert(ctx, &user); err != nil {
		return models.User{}, fmt.Errorf("create user: %w", err)
	}

	return user, nil
}

type signupEmailStatus int

const (
	signupEmailAvailable signupEmailStatus = iota
	signupEmailPending
	signupEmailTaken
)

// classifySignupEmail reports whether email is free to sign up, has an
// unconfirmed signup, or belongs to a confirmed user.
func (s *service) classifySignupEmail(ctx context.Context, email string) (signupEmailStatus, error) {
	user, err := s.takeUserByEmail(ctx, email)
	if errors.Is(err, ant.ErrNotFound) {
		return signupEmailAvailable, nil
	}
	if err != nil {
		return signupEmailAvailable, err
	}
	if user.ConfirmEmailToken != "" {
		return signupEmailPending, nil
	}

	return signupEmailTaken, nil
}

// takeUserByEmail returns the user with the email, or an error wrapping
// ant.ErrNotFound when there is none.
func (s *service) takeUserByEmail(ctx context.Context, email string) (models.User, error) {
	ctx, span := s.Trace(ctx, "auth/services:takeUserByEmail")
	defer span.End()

	user, err := s.DB.Users.Where(ant.Eq(&models.Users.Email, email)).First(ctx)
	if err != nil {
		return models.User{}, fmt.Errorf("take user by email: %w", err)
	}

	return *user, nil
}

// LogtoEnabled reports whether Logto handles sign-in; local auth is off then.
func (s *service) LogtoEnabled() bool {
	return logtoEnabled(s.Env)
}

// authenticateCredentials returns the confirmed user with the email and
// password, or errAuthInvalidCredentials. The password given for an unknown email
// is compared with unknownUserPasswordHash.
func (s *service) authenticateCredentials(ctx context.Context, email, password string) (models.User, error) {
	user, err := s.takeUserByEmail(ctx, email)
	if errors.Is(err, ant.ErrNotFound) {
		_ = bcrypt.CompareHashAndPassword([]byte(unknownUserPasswordHash), []byte(password))
		return models.User{}, errAuthInvalidCredentials
	}
	if err != nil {
		return models.User{}, err
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(password)); err != nil {
		return models.User{}, errAuthInvalidCredentials
	}

	if user.ConfirmEmailToken != "" {
		return models.User{}, errAuthPendingConfirmation
	}

	return user, nil
}

// updateUserPassword updates a user password
func (s *service) updateUserPassword(ctx context.Context, email, password, token string) (models.User, error) {
	pwd, err := bcrypt.GenerateFromPassword([]byte(password), passwordHashCost)
	if err != nil {
		return models.User{}, fmt.Errorf("hash password: %w", err)
	}

	user := models.User{
		Email:    email,
		Password: string(pwd),
	}

	u := models.Users
	rowsAffected, err := s.DB.Users.
		Where(
			ant.Eq(&u.Email, email),
			ant.Eq(&u.ResetToken, token),
			ant.SQLCond("reset_token_expires_at > ?", time.Now().UTC()),
		).
		Update(ctx,
			ant.Set(&u.Password, user.Password),
			ant.Set(&u.ResetToken, ""),
			ant.Set(&u.ResetTokenExpiresAt, time.Time{}),
		)
	if err != nil {
		return models.User{}, fmt.Errorf("update password: %w", err)
	}
	if rowsAffected != 1 {
		return models.User{}, fmt.Errorf("update password: %w", ant.ErrNotFound)
	}

	return user, nil
}

func (s *service) updateUserConfirmToken(ctx context.Context, email, token string) error {
	u := models.Users
	rowsAffected, err := s.DB.Users.
		Where(ant.Eq(&u.Email, email)).
		Update(ctx,
			ant.Set(&u.ConfirmEmailToken, token),
			ant.Set(&u.ConfirmEmailExpiresAt, time.Now().UTC().Add(time.Hour*24)),
		)
	if err != nil {
		return fmt.Errorf("update confirm token: %w", err)
	}
	if rowsAffected != 1 {
		return fmt.Errorf("update confirm token: %w", ant.ErrNotFound)
	}

	return nil
}

// updateUserResetToken saves a password reset token for the user. The token
// expires in one hour.
func (s *service) updateUserResetToken(ctx context.Context, userID uint, token string) error {
	u := models.Users
	rowsAffected, err := s.DB.Users.
		Where(ant.Eq(&u.ID, userID)).
		Update(ctx,
			ant.Set(&u.ResetToken, token),
			ant.Set(&u.ResetTokenExpiresAt, time.Now().UTC().Add(time.Hour*1)),
		)
	if err != nil {
		return fmt.Errorf("update reset token: %w", err)
	}
	if rowsAffected != 1 {
		return fmt.Errorf("update reset token: %w", ant.ErrNotFound)
	}

	return nil
}

// takeUserByConfirmToken returns the user that holds the unexpired email
// confirmation token.
func (s *service) takeUserByConfirmToken(ctx context.Context, token string) (models.User, error) {
	user, err := s.DB.Users.
		Where(
			ant.Eq(&models.Users.ConfirmEmailToken, token),
			ant.SQLCond("confirm_email_expires_at > ?", time.Now().UTC()),
		).
		First(ctx)
	if err != nil {
		return models.User{}, fmt.Errorf("take user by confirm token: %w", err)
	}

	return *user, nil
}

// clearUserConfirmToken clears the unexpired email confirmation token, which
// marks the email as confirmed.
func (s *service) clearUserConfirmToken(ctx context.Context, token string) error {
	u := models.Users
	_, err := s.DB.Users.
		Where(
			ant.Eq(&u.ConfirmEmailToken, token),
			ant.SQLCond("confirm_email_expires_at > ?", time.Now().UTC()),
		).
		Update(ctx,
			ant.Set(&u.ConfirmEmailToken, ""),
			ant.Set(&u.ConfirmEmailExpiresAt, time.Time{}),
		)
	if err != nil {
		return fmt.Errorf("clear confirm token: %w", err)
	}

	return nil
}

// resetPasswordVerifyToken returns the email of the user that holds the
// unexpired password reset token, or an error wrapping ant.ErrNotFound when
// there is none.
func (s *service) resetPasswordVerifyToken(ctx context.Context, token string) (email string, err error) {
	user, err := s.DB.Users.
		Where(
			ant.Eq(&models.Users.ResetToken, token),
			ant.SQLCond("reset_token != '' AND reset_token_expires_at > ?", time.Now().UTC()),
		).
		First(ctx)
	if err != nil {
		return "", fmt.Errorf("take user by reset token: %w", err)
	}

	return user.Email, nil
}

// saveLogtoUser stores the user of a Logto sign-in. The user linked to the
// Logto account keeps their profile, except for a blank name and the email.
// Without one, the user with the email is linked, or a new user is created. It
// links no user who has another Logto account, and none by an unverified email.
func (s *service) saveLogtoUser(ctx context.Context, logtoUser LogtoUser) error {
	ctx, span := s.Trace(ctx, "auth/logto:saveLogtoUser")
	defer span.End()

	linked, err := TakeUserByExtID(ctx, s, logtoUser.UID)
	if err == nil {
		return s.syncLinkedLogtoUser(ctx, linked, logtoUser)
	}
	if !errors.Is(err, ant.ErrNotFound) {
		return fmt.Errorf("load linked user from logto claims: %w", err)
	}

	user, err := s.takeUserByEmail(ctx, logtoUser.Email)
	if err != nil && !errors.Is(err, ant.ErrNotFound) {
		return fmt.Errorf("load user from logto claims: %w", err)
	}

	userExists := user.ID != 0
	if userExists && user.ExtID != "" {
		return errLogtoEmailLinked
	}
	if userExists && !logtoUser.EmailVerified {
		return errLogtoEmailUnverified
	}

	if user.Password == "" {
		rndPwd, err := bcrypt.GenerateFromPassword([]byte(rand.Text()), 8)
		if err != nil {
			return errors.New("generate password placeholder for user")
		}
		user.Password = string(rndPwd)
	}

	user.Name = cmp.Or(logtoUser.profileName(), user.Name)
	user.ExtID = logtoUser.UID
	user.Email = logtoUser.Email
	user.ProfilePic = cmp.Or(logtoUser.Picture, logtoUser.Identities.Google.Details.Avatar, user.ProfilePic)
	user.Phone = cmp.Or(logtoUser.PhoneNumber, user.Phone)
	if !userExists || user.Role == "" {
		user.Role = models.UserRoleUser
	}

	if !userExists {
		if err := s.DB.Users.Insert(ctx, &user); err != nil {
			return fmt.Errorf("create user from logto claims: %w", err)
		}

		return nil
	}

	u := models.Users
	_, err = s.DB.Users.
		Where(ant.Eq(&u.ID, user.ID)).
		Update(ctx,
			ant.Set(&u.Password, user.Password),
			ant.Set(&u.Name, user.Name),
			ant.Set(&u.ExtID, user.ExtID),
			ant.Set(&u.Email, user.Email),
			ant.Set(&u.ProfilePic, user.ProfilePic),
			ant.Set(&u.Phone, user.Phone),
			ant.Set(&u.Role, user.Role),
		)
	if err != nil {
		return fmt.Errorf("update user from logto claims: %w", err)
	}

	return nil
}

// syncLinkedLogtoUser fills a blank name of user and takes a new verified email
// from Logto. An email that another user has is logged and skipped.
func (s *service) syncLinkedLogtoUser(ctx context.Context, user models.User, logtoUser LogtoUser) error {
	if name := logtoUser.profileName(); user.Name == "" && name != "" {
		if err := s.updateUserNameByID(ctx, user.ID, name); err != nil {
			return err
		}
	}

	if logtoUser.Email == user.Email || !logtoUser.EmailVerified {
		return nil
	}

	err := s.updateUserEmailByID(ctx, user.ID, logtoUser.Email)
	if ant.IsUniqueViolation(err) {
		s.LogError(ctx, "sync_logto_email", err)
		return nil
	}

	return err
}

// updateUserEmailByID writes the email of the user with userID.
func (s *service) updateUserEmailByID(ctx context.Context, userID uint, email string) error {
	u := models.Users
	if _, err := s.DB.Users.Where(ant.Eq(&u.ID, userID)).Update(ctx, ant.Set(&u.Email, email)); err != nil {
		return fmt.Errorf("update user email: %w", err)
	}

	return nil
}

// updateUserNameByID writes the name of the user with userID.
func (s *service) updateUserNameByID(ctx context.Context, userID uint, name string) error {
	u := models.Users
	if _, err := s.DB.Users.Where(ant.Eq(&u.ID, userID)).Update(ctx, ant.Set(&u.Name, name)); err != nil {
		return fmt.Errorf("update user name: %w", err)
	}

	return nil
}

// requestPasswordReset emails a password reset link to the user with the email.
// The token is saved and sent in the worker pool. An email without a user queues
// a job that does nothing.
func (s *service) requestPasswordReset(ctx context.Context, email string) error {
	user, err := s.takeUserByEmail(ctx, email)
	if err != nil && !errors.Is(err, ant.ErrNotFound) {
		return err
	}

	workerCtx := context.WithoutCancel(ctx)
	if err := s.SendToWorker(ctx, func() { s.sendPasswordReset(workerCtx, user) }); err != nil {
		return fmt.Errorf("queue reset password email: %w", err)
	}

	return nil
}

// sendPasswordReset saves a new reset token for user and emails its link. It
// does nothing for the zero user.
func (s *service) sendPasswordReset(ctx context.Context, user models.User) {
	if user.ID == 0 {
		return
	}

	ctx, span := s.Trace(ctx, "auth/services:reset_password_email")
	defer span.End()

	token := newResetPasswordToken()
	if err := s.updateUserResetToken(ctx, user.ID, token); err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		s.LogError(ctx, "reset_password_token", err)
		return
	}

	if err := mailer.ResetPassword(s.Env, user.Email, token); err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		s.emitAsyncEmailError(ctx, "reset_password", user.Email, "failed", err)
	}
}

func (s *service) emitAsyncEmailError(ctx context.Context, operation, email, status string, err error) {
	if err == nil || !s.LoggerEnabled(ctx) {
		return
	}

	rec := otellog.Record{}
	rec.SetTimestamp(time.Now())
	rec.SetObservedTimestamp(time.Now())
	rec.SetEventName("auth_email_send")
	rec.SetBody(attribute.StringValue("auth_email_send"))
	rec.SetSeverity(otellog.SeverityError)
	rec.SetSeverityText("ERROR")
	rec.SetErr(err)
	rec.AddAttributes(
		attribute.String("event", "auth_email_send"),
		attribute.String("operation", operation),
		attribute.String("status", status),
		attribute.String("email", email),
		attribute.String("error", err.Error()),
	)

	s.Logger.Emit(ctx, rec)
}

// isEmail reports whether email is a bare address whose domain is dotted
// and ends in a label with a letter, which rules out IP literals.
func isEmail(email string) bool {
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email {
		return false
	}

	domain := email[strings.LastIndexByte(email, '@')+1:]
	dot := strings.LastIndexByte(domain, '.')
	return dot > 0 && strings.ContainsFunc(domain[dot+1:], unicode.IsLetter)
}
