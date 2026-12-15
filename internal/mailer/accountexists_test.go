package mailer

import (
	"html"
	"strings"
	"testing"
)

func TestAuthAccountExistsEmailRenders(t *testing.T) {
	for _, locale := range []string{"en-US", "es-MX"} {
		t.Run(locale, func(t *testing.T) {
			out := strings.Builder{}
			err := AuthAccountExistsEmail(locale, "ana@example.com", "https://app.test/signin", "https://app.test/resetpassword").Render(t.Context(), &out)
			if err != nil {
				t.Fatalf("render: %v", err)
			}
			body := html.UnescapeString(out.String())
			for _, want := range []string{
				"ana@example.com",
				`href="https://app.test/signin"`,
				`href="https://app.test/resetpassword"`,
				l(locale, "email.account_exists_body"),
				l(locale, "email.account_exists_ignore"),
			} {
				if !strings.Contains(body, want) {
					t.Errorf("email is missing %q", want)
				}
			}
			if strings.Contains(body, "email.account_exists") {
				t.Errorf("email shows an untranslated key")
			}
		})
	}
}

func TestAccountExistsRequiresEnv(t *testing.T) {
	if err := AccountExists(nil, "ana@example.com"); err == nil {
		t.Fatal("want an error for a nil env")
	}
}
