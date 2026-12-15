package mailer

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"miconsul/internal/lib/appenv"

	"gopkg.in/gomail.v2"
)

// AccountExists tells the owner of email that someone tried to sign up with it
// and links to the sign-in and password reset pages.
func AccountExists(env *appenv.Env, email string) error {
	if env == nil {
		return errors.New("mailer account exists requires non-nil env")
	}

	m := gomail.NewMessage()
	lang := emailLocale()
	m.SetHeader("From", env.EmailFromAddress)
	m.SetHeader("To", email)
	m.SetHeader("Subject", "Miconsul: "+l(lang, "email.account_exists_subject"))

	baseURL := env.AppProtocol + "://" + env.AppDomain
	emailHTML := bytes.Buffer{}
	if err := AuthAccountExistsEmail(lang, email, baseURL+"/signin", baseURL+"/resetpassword").Render(context.Background(), &emailHTML); err != nil {
		return fmt.Errorf("render account exists email: %w", err)
	}
	m.SetBody("text/html", emailHTML.String())

	dialer := gomail.NewDialer(env.EmailSMTPURL, 587, dialerUsername(env), dialerPassword(env))

	return dialer.DialAndSend(m)
}
