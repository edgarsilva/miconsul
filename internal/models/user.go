package models

import (
	"context"
	"errors"
	"time"

	"github.com/skudra-go/ant"
	"github.com/skudra-go/ant/validate"
)

type UserRole string

const (
	UserRoleAdmin UserRole = "admin"
	UserRoleUser  UserRole = "user"
	UserRoleGuest UserRole = "guest"
	UserRoleAnon  UserRole = "anon"
	UserRoleTest  UserRole = "test"
)

// User represents a DB users row in the application.
type User struct {
	ConfirmEmailExpiresAt time.Time `json:"-" form:"-"`
	ResetTokenExpiresAt   time.Time `json:"-" form:"-"`
	ID                    uint      `form:"-"`
	UID                   string    `form:"-"`
	ExtID                 string
	ProfilePic            string
	Name                  string
	Email                 string
	Password              string `json:"-" form:"-"`
	Theme                 string
	Locale                string
	ResetToken            string `json:"-" form:"-"`
	ConfirmEmailToken     string `json:"-" form:"-"`
	Phone                 string
	Timezone              string
	Role                  UserRole `form:"-"`
	ModelBase
	Clinics      []Clinic      `ant:"-"`
	Patients     []Patient     `ant:"-"`
	Appointments []Appointment `ant:"-"`
}

// Users is the field probe of User: its field addresses name the columns of User.
var Users = ant.Fields[User]()

// BeforeInsert gives a user without a UID a new one. Ant calls it before it
// inserts one.
func (u *User) BeforeInsert(context.Context) error {
	if u.UID == "" {
		u.UID = NewUID()
	}

	return nil
}

// Validate rejects a user with neither an email nor an external id. Ant calls it
// before it inserts or updates one.
func (u *User) Validate(context.Context) error {
	if u.Email == "" && u.ExtID == "" {
		return ErrIdentityRequired
	}

	return nil
}

// ValidateForm applies the rules of the fields a user profile form edits. It
// returns an *ant.ValidationError for each field that fails, joined.
func (u User) ValidateForm() error {
	return errors.Join(
		fieldRule("User", "Name", requiredName(u.Name)),
		fieldRule("User", "Email", optionalEmail(u.Email)),
		fieldRule("User", "Phone", validate.MaxLength(PhoneMaxLen)(u.Phone)),
	)
}

func (u User) IsLoggedIn() bool {
	return u.UID != ""
}

// IsAdmin reports whether the user has the admin role.
func (u User) IsAdmin() bool {
	return u.Role == UserRoleAdmin
}

func (u User) Initials() string {
	return initials(u.Name, "PA")
}

func (u User) ProfilePicPath() string {
	return u.ProfilePic
}

func (u User) AvatarPic() string {
	return u.ProfilePicPath()
}

// PublicUser is the JSON view of a User for API responses.
type PublicUser struct {
	UID        string
	ExtID      string
	Name       string
	Email      string
	ProfilePic string
	Phone      string
	Timezone   string
	Theme      string
	Locale     string
	Role       UserRole
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// Public returns the user's public fields.
func (u User) Public() PublicUser {
	return PublicUser{
		UID:        u.UID,
		ExtID:      u.ExtID,
		Name:       u.Name,
		Email:      u.Email,
		ProfilePic: u.ProfilePic,
		Phone:      u.Phone,
		Timezone:   u.Timezone,
		Theme:      u.Theme,
		Locale:     u.Locale,
		Role:       u.Role,
		CreatedAt:  u.CreatedAt,
		UpdatedAt:  u.UpdatedAt,
	}
}

// NewProfilePicAsset returns the asset for a new profile picture of the user
// with the file extension ext.
func (u User) NewProfilePicAsset(ext string) (Asset, error) {
	return newOwnedAsset(AssetOwnerUser, u.ID, ext)
}
