package models

import (
	"errors"

	"miconsul/internal/lib/amount"

	"gorm.io/gorm"
)

type Clinic struct {
	ID         uint   `gorm:"primaryKey" form:"-"`
	UID        string `gorm:"uniqueIndex;default:null;not null" form:"-"`
	ExtID      string `gorm:"index;default:null;" form:"-"`
	UserID     uint   `gorm:"index;default:null;not null" form:"-"`
	CoverPic   string
	ProfilePic string         `form:"profilePic"`
	Name       string         `gorm:"default:null;not null" form:"name"`
	Email      string         `form:"email"`
	Phone      string         `form:"phone"`
	DeletedAt  gorm.DeletedAt `gorm:"index"`
	Address
	SocialMedia
	ModelBase
	User     User
	Favorite bool `form:"favorite"`
	Price    int  `form:"-"`
}

func (c *Clinic) BeforeCreate(tx *gorm.DB) error {
	err := c.IsValid()
	if err != nil {
		return err
	}

	if len(c.FieldErrors()) > 0 {
		return errors.New("invalid data found in clinic record")
	}

	c.UID = newUID()
	return nil
}

func (c *Clinic) IsValid() error {
	if len(c.Name) == 0 {
		c.SetFieldError("name", "Name can't be blank")
	}

	if len(c.fieldErrors) > 0 {
		return errors.New("can't save invalid data")
	}

	return nil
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
