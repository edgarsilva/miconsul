package user

import (
	"errors"
	"mime/multipart"

	"miconsul/internal/lib/preferences"
	"miconsul/internal/lib/profilepic"
	"miconsul/internal/models"
)

type userProfileUpdateInput struct {
	Name   string `form:"name"`
	Email  string `form:"email"`
	Phone  string `form:"phone"`
	Locale string `form:"locale"`

	ProfilePic *multipart.FileHeader `form:"profilePic"`
}

// hasUnsupportedProfilePic reports whether the form uploads a profilePic that
// is not a picture type.
func (in userProfileUpdateInput) hasUnsupportedProfilePic() bool {
	return in.ProfilePic != nil && errors.Is(profilepic.CheckType(in.ProfilePic.Filename), profilepic.ErrUnsupportedType)
}

type userProfilePicPreviewInput struct {
	ProfilePic *multipart.FileHeader `form:"profilePic"`
}

// hasUnsupportedProfilePic reports whether the form uploads a profilePic that
// is not a picture type.
func (in userProfilePicPreviewInput) hasUnsupportedProfilePic() bool {
	return in.ProfilePic != nil && errors.Is(profilepic.CheckType(in.ProfilePic.Filename), profilepic.ErrUnsupportedType)
}

// toUserProfileUpdates maps the input to the user fields to update. A locale
// outside the allowlist is left empty, so the saved one stays.
func (in userProfileUpdateInput) toUserProfileUpdates() models.User {
	return models.User{
		Name:   in.Name,
		Email:  in.Email,
		Phone:  in.Phone,
		Locale: preferences.Locale(in.Locale),
	}
}

type adminUserUpdateInput struct {
	Name  string `form:"name"`
	Email string `form:"email"`
	Phone string `form:"phone"`
}

// toUserUpdates maps the input to the user fields an admin may update.
func (in adminUserUpdateInput) toUserUpdates() models.User {
	return models.User{
		Name:  in.Name,
		Email: in.Email,
		Phone: in.Phone,
	}
}
