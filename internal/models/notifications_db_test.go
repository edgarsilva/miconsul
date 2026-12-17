package models_test

import (
	"strings"
	"testing"
	"time"

	"miconsul/internal/database/dbtest"
	"miconsul/internal/models"

	"github.com/skudra-go/ant"
)

func TestNotificationOfScope(t *testing.T) {
	db := dbtest.New(t)

	first := models.Appointment{ID: 1}
	second := models.Appointment{ID: 2}
	seed := []models.Notification{
		{Medium: models.NotificationMediumEmail, Name: "reminder", NotifiableID: "1", NotifiableType: "appointments"},
		{Medium: models.NotificationMediumEmail, Name: "reminder", NotifiableID: "2", NotifiableType: "appointments"},
		{Medium: models.NotificationMediumEmail, Name: "booked", NotifiableID: "1", NotifiableType: "appointments"},
		{Medium: models.NotificationMediumEmail, Name: "reminder", NotifiableID: "1", NotifiableType: "patients"},
	}
	for i := range seed {
		dbtest.Insert(t, &db.Notifications, &seed[i])
	}

	n := models.Notifications
	owned, err := db.Notifications.Scope(n.Of(first)).Where(ant.Eq(&n.Name, "reminder")).All(t.Context())
	if err != nil || len(owned) != 1 || owned[0].UID != seed[0].UID {
		t.Errorf("first appointment's reminders = %d rows, err=%v, want only %s", len(owned), err, seed[0].UID)
	}

	other, err := db.Notifications.Scope(n.Of(second)).All(t.Context())
	if err != nil || len(other) != 1 || other[0].NotifiableID != "2" {
		t.Errorf("second appointment = %d rows, err=%v, want its one notification", len(other), err)
	}
}

func TestModelRulesOnInsert(t *testing.T) {
	db := dbtest.New(t)
	patient := func(change func(*models.Patient)) error {
		p := models.Patient{UserID: 1, Name: "Ana", Phone: "555", Age: 30}
		change(&p)
		return db.Patients.Insert(t.Context(), &p)
	}
	clinic := func(change func(*models.Clinic)) error {
		c := models.Clinic{UserID: 1, Name: "Norte", Phone: "555", Email: "norte@example.com", Price: 500_00}
		change(&c)
		return db.Clinics.Insert(t.Context(), &c)
	}
	appointment := func(change func(*models.Appointment)) error {
		a := models.Appointment{UserID: 1, ClinicID: 1, PatientID: 1, BookedAt: time.Now(), Duration: 30, Price: 500_00, Status: models.AppointmentPending, Token: models.NewUID()}
		change(&a)
		return db.Appointments.Insert(t.Context(), &a)
	}

	tests := []struct {
		name string
		err  error
		want string
	}{
		{"patient", patient(func(*models.Patient) {}), ""},
		{"newborn", patient(func(p *models.Patient) { p.Age = 0 }), ""},
		{"oldest patient", patient(func(p *models.Patient) { p.Age = 120 }), ""},
		{"too old", patient(func(p *models.Patient) { p.Age = 121 }), "Age must be from 0 to 120"},
		{"negative age", patient(func(p *models.Patient) { p.Age = -1 }), "Age must be from 0 to 120"},
		{"shortest name", patient(func(p *models.Patient) { p.Name = "Ño" }), ""},
		{"short name", patient(func(p *models.Patient) { p.Name = "Ñ" }), "Name must have at least 2 characters"},
		{"longest name", patient(func(p *models.Patient) { p.Name = strings.Repeat("ñ", 120) }), ""},
		{"long name", patient(func(p *models.Patient) { p.Name = strings.Repeat("ñ", 121) }), "Name must have at most 120 characters"},
		{"long phone", patient(func(p *models.Patient) { p.Phone = strings.Repeat("5", 41) }), "Phone must have at most 40 characters"},
		{"longest phone", patient(func(p *models.Patient) { p.Phone = strings.Repeat("5", 40) }), ""},
		{"longest email", patient(func(p *models.Patient) { p.Email = "ana@" + strings.Repeat("e", 247) + ".mx" }), ""},
		{"long patient email", patient(func(p *models.Patient) { p.Email = "ana@" + strings.Repeat("e", 248) + ".mx" }), "Email must have at most 254 characters"},
		{"bad patient email", patient(func(p *models.Patient) { p.Email = "ana@" }), "Email must be an email address"},
		{"blank patient", patient(func(p *models.Patient) { *p = models.Patient{} }), "User ID is required. Name is required. Phone is required"},

		{"clinic", clinic(func(*models.Clinic) {}), ""},
		{"lowest price", clinic(func(c *models.Clinic) { c.Price = 1_00 }), ""},
		{"highest price", clinic(func(c *models.Clinic) { c.Price = 100_000_00 }), ""},
		{"low price", clinic(func(c *models.Clinic) { c.Price = 99 }), "Price must be from 1 to 100000"},
		{"high price", clinic(func(c *models.Clinic) { c.Price = 100_000_01 }), "Price must be from 1 to 100000"},
		{"long clinic name", clinic(func(c *models.Clinic) { c.Name = strings.Repeat("n", 121) }), "Name must have at most 120 characters"},
		{"long clinic phone", clinic(func(c *models.Clinic) { c.Phone = strings.Repeat("5", 41) }), "Phone must have at most 40 characters"},
		{"long email", clinic(func(c *models.Clinic) { c.Email = strings.Repeat("e", 250) + "@a.mx" }), "Email must have at most 254 characters"},
		{"blank clinic", clinic(func(c *models.Clinic) { *c = models.Clinic{} }), "User ID is required. Name is required. Phone is required. Email is required. Price must be from 1 to 100000"},

		{"appointment", appointment(func(*models.Appointment) {}), ""},
		{"longest visit", appointment(func(a *models.Appointment) { a.Duration = 120 }), ""},
		{"too long visit", appointment(func(a *models.Appointment) { a.Duration = 121 }), "Duration must be from 1 to 120"},
		{"unknown status", appointment(func(a *models.Appointment) { a.Status = "bogus" }), `Status "bogus" is not a status`},
		{"blank appointment", appointment(func(a *models.Appointment) { *a = models.Appointment{Status: models.AppointmentPending} }), "User ID is required. Clinic ID is required. Patient ID is required. Booked at is required. Duration must be from 1 to 120. Price must be from 1 to 100000"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := models.ValidationMessage(tt.err); got != tt.want || (tt.want == "") != (tt.err == nil) {
				t.Errorf("insert = %v, message %q, want %q", tt.err, got, tt.want)
			}
		})
	}
}

func TestInsertFillsOnlyABlankUID(t *testing.T) {
	db := dbtest.New(t)
	blank := models.User{Email: "a@example.com"}
	chosen := models.User{Email: "b@example.com", UID: "chosen"}
	if err := db.Users.Insert(t.Context(), &blank, &chosen); err != nil {
		t.Fatalf("insert users: %v", err)
	}
	if blank.UID == "" || chosen.UID != "chosen" {
		t.Errorf("uids = %q and %q, want a generated one and the chosen one", blank.UID, chosen.UID)
	}
}

func TestValidateFormMatchesTheInsertRules(t *testing.T) {
	db := dbtest.New(t)
	values := []struct {
		text  string
		count int
	}{
		{"", 0}, {"", -1}, {"Ñ", 1}, {"Ana", 30}, {"ana@example.com", 99}, {"ana@example.com", 1_00}, {strings.Repeat("ñ", 41), 121}, {strings.Repeat("ñ", 121), 100_000_01},
	}
	for _, v := range values {
		patient := models.Patient{UserID: 1, Name: v.text, Phone: v.text, Email: v.text, Age: v.count}
		clinic := models.Clinic{UserID: 1, Name: v.text, Phone: v.text, Email: v.text, Price: v.count}
		appointment := models.Appointment{UserID: 1, ClinicID: uint(max(v.count, 0)), PatientID: uint(max(v.count, 0)), Duration: v.count, Price: v.count, Status: models.AppointmentPending, Token: models.NewUID()}
		pairs := map[string][2]string{
			"patient":     {models.ValidationMessage(patient.ValidateForm()), models.ValidationMessage(db.Patients.Insert(t.Context(), &patient))},
			"clinic":      {models.ValidationMessage(clinic.ValidateForm()), models.ValidationMessage(db.Clinics.Insert(t.Context(), &clinic))},
			"appointment": {models.ValidationMessage(appointment.ValidateForm()), models.ValidationMessage(db.Appointments.Insert(t.Context(), &appointment))},
		}
		for name, got := range pairs {
			if got[0] != got[1] {
				t.Errorf("%s with %+v: form says %q, insert says %q", name, v, got[0], got[1])
			}
		}
	}
}
