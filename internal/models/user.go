package models

import (
	"fmt"
	"time"

	"gorm.io/gorm"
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
	ID                    uint      `gorm:"primaryKey" form:"-"`
	UID                   string    `gorm:"uniqueIndex;default:null;not null" form:"-"`
	ExtID                 string
	ProfilePic            string
	Name                  string
	Email                 string `gorm:"uniqueIndex;default:null;not null"`
	Password              string `json:"-" form:"-"`
	Theme                 string
	Locale                string
	ResetToken            string `json:"-" form:"-"`
	ConfirmEmailToken     string `json:"-" form:"-"`
	Phone                 string
	Timezone              string
	Role                  UserRole `gorm:"index;default:null;not null;type:string" form:"-"`
	ModelBase
	Clinics      []Clinic      `ant:"-"`
	Patients     []Patient     `ant:"-"`
	Appointments []Appointment `ant:"-"`
}

func (u *User) BeforeCreate(tx *gorm.DB) (err error) {
	u.UID = newUID()
	return nil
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
	return fmt.Sprintf("%s?v=%d", u.ProfilePic, time.Now().UnixNano())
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
