package auth

import (
	"cmp"
	"strings"

	"miconsul/internal/models"
)

type RawData struct {
	Sub           string `json:"sub"`
	Name          string `json:"name"`
	Email         string `json:"email"`
	Picture       string `json:"picture"`
	GivenName     string `json:"given_name"`
	FamilyName    string `json:"family_name"`
	EmailVerified bool   `json:"email_verified"`
}

type Details struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Email   string  `json:"email"`
	Avatar  string  `json:"avatar"`
	RawData RawData `json:"rawData"`
}

type GoogleIdentity struct {
	UserID  string  `json:"userId"`
	Details Details `json:"details"`
}

type Identities struct {
	Google GoogleIdentity `json:"google"`
}

type LogtoUser struct {
	UID           string     `json:"uid"`
	Name          string     `json:"name"`
	Username      string     `json:"username"`
	Picture       string     `json:"picture"`
	Email         string     `json:"email"`
	EmailVerified bool       `json:"email_verified"`
	PhoneNumber   string     `json:"phoneNumber"`
	Roles         []string   `json:"roles"`
	Organizations []string   `json:"organizations"`
	Identities    Identities `json:"identities"`
	JTI           string     `json:"jti"`
	Sub           string     `json:"sub"`
	IAT           int64      `json:"iat"`
	EXP           int64      `json:"exp"`
	Scope         string     `json:"scope"`
	ClientID      string     `json:"client_id"`
	ISS           string     `json:"iss"`
	AUD           string     `json:"aud"`
}

// profileName returns the user's name from the first source that has one: the
// name claim, the Google identity, then the username. It is cut to
// models.NameMaxLen characters, and blank when no source has a name.
func (u LogtoUser) profileName() string {
	google := u.Identities.Google.Details
	name := cmp.Or(
		strings.TrimSpace(u.Name),
		strings.TrimSpace(google.Name),
		strings.TrimSpace(google.RawData.GivenName+" "+google.RawData.FamilyName),
		strings.TrimSpace(u.Username),
	)
	characters := []rune(name)

	return string(characters[:min(len(characters), models.NameMaxLen)])
}
