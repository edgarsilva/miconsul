package models

import (
	"context"
	"errors"

	"github.com/microcosm-cc/bluemonday"
	"github.com/skudra-go/ant"
	"github.com/skudra-go/ant/validate"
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

// Configure sets the rules a patient meets before Ant inserts or saves one.
func (Patient) Configure(b *ant.ModelBuilder[Patient]) {
	b.Validate(&Patients.UserID, validate.Required[uint]())
	b.Validate(&Patients.Name, requiredName)
	b.Validate(&Patients.Phone, requiredPhone)
	b.Validate(&Patients.Email, optionalEmail)
	b.Validate(&Patients.Age, validate.Range(0, AgeMax))
}

// ValidateForm applies the rules of the fields the patient form edits. It returns an
// *ant.ValidationError for each field that fails, joined.
func (p Patient) ValidateForm() error {
	return errors.Join(
		fieldRule("Patient", "Name", requiredName(p.Name)),
		fieldRule("Patient", "Phone", requiredPhone(p.Phone)),
		fieldRule("Patient", "Email", optionalEmail(p.Email)),
		fieldRule("Patient", "Age", validate.Range(0, AgeMax)(p.Age)),
	)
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

// BeforeInsert gives a patient without a UID a new one. Ant calls it before it
// inserts one.
func (p *Patient) BeforeInsert(context.Context) error {
	if p.UID == "" {
		p.UID = NewUID()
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
