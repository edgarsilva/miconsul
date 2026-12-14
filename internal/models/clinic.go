package models

import (
	"errors"

	"miconsul/internal/lib/amount"

	"github.com/skudra-go/ant"
)

type Clinic struct {
	ID         uint   `form:"-"`
	UID        string `form:"-"`
	ExtID      string `form:"-"`
	UserID     uint   `form:"-"`
	CoverPic   string
	ProfilePic string `form:"profilePic"`
	Name       string `form:"name"`
	Email      string `form:"email"`
	Phone      string `form:"phone"`
	DeletedAt  ant.DeletedAt
	Address
	SocialMedia
	ModelBase
	User     User `ant:"-"`
	Favorite bool `form:"favorite"`
	Price    int  `form:"-"`
}

// Clinics is the field probe of Clinic: its field addresses name the columns of Clinic.
var Clinics = ant.Fields[Clinic]()

func (c *Clinic) IsValid() error {
	if len(c.Name) == 0 {
		c.SetFieldError("name", "Name can't be blank")
	}

	if len(c.fieldErrors) > 0 {
		return errors.New("can't save invalid data")
	}

	return nil
}

// Matching limits a clinic query to the clinics that match term in the global
// search, best match first; with an empty term it adds nothing. It does not
// read its receiver; call it on any Clinic, such as the probe from ant.Fields.
func (Clinic) Matching(term string) func(*ant.Query[Clinic]) *ant.Query[Clinic] {
	c := Clinics

	return globalSearch[Clinic](&c.UID, term)
}

func (c Clinic) AvatarPic() string {
	return c.ProfilePic
}

func (c Clinic) Initials() string {
	if len(c.Name) < 2 {
		return "CL"
	}

	return string([]rune(c.Name)[0:2])
}

func (c *Clinic) PriceInputValue() string {
	return amount.InputValue(c.Price)
}

// NewProfilePicAsset returns the asset for a new profile picture of the clinic
// with the file extension ext.
func (c Clinic) NewProfilePicAsset(ext string) (Asset, error) {
	return newOwnedAsset(AssetOwnerClinic, c.ID, ext)
}
