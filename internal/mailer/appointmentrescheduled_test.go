package mailer

import (
	"bytes"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"miconsul/internal/lib/appenv"
	"miconsul/internal/lib/preferences"
	"miconsul/internal/models"

	"github.com/a-h/templ"
)

func TestAppointmentRescheduledEmailRenders(t *testing.T) {
	appointment := models.Appointment{
		BookedAt: time.Date(2026, 12, 1, 16, 30, 0, 0, time.UTC),
		Patient:  &models.Patient{Name: "Ana Perez"},
		Clinic:   &models.Clinic{ID: 1, Name: "Clinica Centro", Line1: "Calle 1", City: "CDMX", State: "CDMX"},
	}

	for _, locale := range []string{string(preferences.DefaultLocale), "en-US"} {
		var out bytes.Buffer
		if err := AppointmentRescheduledEmail(locale, appointment).Render(t.Context(), &out); err != nil {
			t.Fatalf("render %s: %v", locale, err)
		}
		html := out.String()
		if strings.Contains(html, "email.rescheduled_") {
			t.Errorf("%s email shows a raw locale key", locale)
		}
		for _, want := range []string{"Ana Perez", "Clinica Centro", "Calle 1", l(locale, "email.rescheduled_body"), l(locale, "email.rescheduled_closing")} {
			if !strings.Contains(html, want) && !strings.Contains(html, strings.ReplaceAll(want, "'", "&#39;")) {
				t.Errorf("%s email is missing %q", locale, want)
			}
		}
	}
}

func TestRescheduledEmailStringsAreLocalized(t *testing.T) {
	subjects := map[string]string{
		"en-US": "Your appointment has been rescheduled",
		"es-MX": "Tu cita ha sido reagendada",
	}
	for locale, subject := range subjects {
		if got := l(locale, "email.rescheduled_subject"); got != subject {
			t.Errorf("%s subject = %q, want %q", locale, got, subject)
		}
		for _, key := range []string{"email.rescheduled_body", "email.rescheduled_closing"} {
			if got := l(locale, key); got == key || got == "" {
				t.Errorf("%s %s is not localized, got %q", locale, key, got)
			}
		}
	}
}

func TestAppointmentEmailsShowLocalTimeAndOnlyAnExistingClinic(t *testing.T) {
	clinics := map[string]models.Clinic{
		"clinic": {ID: 1, Name: "Clinica Centro", Phone: "5551234"},
		"no row": {},
	}
	for name, clinic := range clinics {
		appointment := models.Appointment{
			BookedAt: time.Date(2026, 12, 16, 20, 17, 0, 0, time.UTC),
			Timezone: "America/Mexico_City",
			Patient:  &models.Patient{ID: 1, Name: "Ana Perez"},
			Clinic:   &clinic,
		}
		emails := map[string]templ.Component{
			"booked":      AppointmentBookedEmail(&appenv.Env{}, appointment),
			"reminder":    AppointmentReminderEmail(&appenv.Env{}, appointment),
			"rescheduled": AppointmentRescheduledEmail("en-US", appointment),
		}
		for email, component := range emails {
			t.Run(email+" "+name, func(t *testing.T) {
				var out bytes.Buffer
				if err := component.Render(t.Context(), &out); err != nil {
					t.Fatalf("render: %v", err)
				}
				html := out.String()
				if !strings.Contains(html, "2:17 PM") || strings.Contains(html, "8:17 PM") {
					t.Error("the time is not the clinic's 2:17 PM")
				}
				if got, want := strings.Contains(html, "Clinica Centro"), clinic.ID != 0; got != want {
					t.Errorf("shows the clinic = %v, want %v", got, want)
				}
				if clinic.ID == 0 && (strings.Contains(html, "wa.me/?") || strings.Contains(html, "tel: ") || strings.Contains(html, "email: ") || strings.Contains(html, "<br>, ")) {
					t.Error("shows contact details without a clinic")
				}
			})
		}
	}
}

func TestAppointmentEmailsNeedAPatientButNoClinic(t *testing.T) {
	env := &appenv.Env{EmailSMTPURL: "127.0.0.1"}
	sends := map[string]func(*appenv.Env, models.Appointment) error{
		"booked":      SendAppointmentBookedEmail,
		"reminder":    SendAppointmentReminderEmail,
		"rescheduled": SendAppointmentRescheduledEmail,
	}
	for name, send := range sends {
		t.Run(name, func(t *testing.T) {
			if err := send(env, models.Appointment{Patient: &models.Patient{}, Clinic: &models.Clinic{ID: 1}}); !errors.Is(err, errPatientMissing) {
				t.Errorf("without a patient = %v, want errPatientMissing", err)
			}

			err := send(env, models.Appointment{Patient: &models.Patient{ID: 1, Email: "ana@example.com"}, Clinic: &models.Clinic{}})
			if _, ok := errors.AsType[*net.OpError](err); !ok {
				t.Errorf("without a clinic = %v, want the mail server to be dialed", err)
			}
		})
	}
}
