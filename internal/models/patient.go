package models

import (
	"context"
	"errors"

	"github.com/microcosm-cc/bluemonday"
	"github.com/skudra-go/ant"
)

// model: FeedEvent
type Patient struct {
	Address
	SocialMedia
	ModelBase
	ID                uint   `form:"-"`
	UID               string `form:"-"`
	ExtID             string
	Email             string        `form:"email"`
	Phone             string        `form:"phone"`
	Ocupation         string        `form:"ocupation"`
	UserID            uint          `form:"-"`
	Name              string        `form:"name"`
	ProfilePic        string        `form:"profilePic"`
	FamilyHistory     string        `form:"familyHistory"`
	MedicalBackground string        `form:"medicalBackground"`
	Notes             string        `form:"notes"`
	DeletedAt         ant.DeletedAt `form:"-"`
	User              User          `ant:"-"`
	Appointments      []Appointment `ant:"-"`
	Age               int           `form:"age"`
	NotificationFlags
}

// Patients is the field probe of Patient: its field addresses name the columns of Patient.
var Patients = ant.Fields[Patient]()

// BeforeInsert gives a patient without a UID a new one. Ant calls it before it
// inserts one.
func (p *Patient) BeforeInsert(context.Context) error {
	if p.UID == "" {
		p.UID = NewUID()
	}

	return nil
}

// SearchByTerm returns the patients of q that match term in the global search,
// best match first. term must not be empty. It does not read its receiver; call
// it on any Patient, such as the probe from ant.Fields.
func (Patient) SearchByTerm(q *ant.Query[Patient], term string) *ant.Projection[Patient] {
	return globalSearch(q, &Patients.UID, term)
}

// IsDeleted reports whether the patient was deleted. Its row and history stay.
func (p Patient) IsDeleted() bool {
	return p.DeletedAt.Valid
}

// Validate rejects a patient without an owner. Ant calls it before it inserts or
// updates one.
func (p *Patient) Validate(context.Context) error {
	if p.UserID == 0 {
		return ErrOwnerRequired
	}

	return nil
}

func (p *Patient) IsValid() error {
	if len(p.Name) == 0 {
		p.SetFieldError("name", "Name can't be blank")
	}

	if p.Age <= 0 {
		p.SetFieldError("age", "Age can't be blank")
	}

	if len(p.Phone) == 0 {
		p.SetFieldError("phone", "Phone can't be blank")
	}

	if len(p.FieldErrors()) > 0 {
		return errors.New("can't save invalid data")
	}

	return nil
}

func (p *Patient) Sanitize() {
	p.Email = bluemonday.UGCPolicy().Sanitize(p.Email)
	p.Phone = bluemonday.UGCPolicy().Sanitize(p.Phone)
	p.Ocupation = bluemonday.UGCPolicy().Sanitize(p.Ocupation)
	p.Line1 = bluemonday.UGCPolicy().Sanitize(p.Line1)
	p.Line2 = bluemonday.UGCPolicy().Sanitize(p.Line2)
	p.City = bluemonday.UGCPolicy().Sanitize(p.City)
	p.State = bluemonday.UGCPolicy().Sanitize(p.State)
	p.Zip = bluemonday.UGCPolicy().Sanitize(p.Zip)
	p.Country = bluemonday.UGCPolicy().Sanitize(p.Country)
	p.FamilyHistory = bluemonday.UGCPolicy().Sanitize(p.FamilyHistory)
	p.MedicalBackground = bluemonday.UGCPolicy().Sanitize(p.MedicalBackground)
	p.Notes = bluemonday.UGCPolicy().Sanitize(p.Notes)
	p.Whatsapp = bluemonday.UGCPolicy().Sanitize(p.Whatsapp)
	p.Telegram = bluemonday.UGCPolicy().Sanitize(p.Telegram)
	p.Messenger = bluemonday.UGCPolicy().Sanitize(p.Messenger)
	p.Facebook = bluemonday.UGCPolicy().Sanitize(p.Facebook)
}

func (p Patient) Initials() string {
	return initials(p.Name, "PA")
}

func (p *Patient) ProfilePicPath() string {
	return p.ProfilePic
}

func (p Patient) AvatarPic() string {
	return p.ProfilePicPath()
}

// NewProfilePicAsset returns the asset for a new profile picture of the patient
// with the file extension ext.
func (p Patient) NewProfilePicAsset(ext string) (Asset, error) {
	return newOwnedAsset(AssetOwnerPatient, p.ID, ext)
}
