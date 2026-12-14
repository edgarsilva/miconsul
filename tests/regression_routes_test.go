package tests

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"miconsul/internal/models"

	"github.com/skudra-go/ant"
	"miconsul/internal/server/servertest"
)

func TestPatchAndDeleteRoutesForPatientAndAppointment(t *testing.T) {
	h := newTestHarness(t)
	u := h.createUser(models.UserRoleUser)
	token := h.authToken(u)

	t.Run("patient patch and delete", func(t *testing.T) {
		patient := h.createPatient(u.ID, "Patient One")

		patchResp, _ := h.doRequest(requestOptions{
			method:    http.MethodPatch,
			path:      "/patients/" + patient.UID,
			authToken: token,
			htmx:      true,
			body: url.Values{
				"name":  {"Patient Updated"},
				"phone": {"555-0101"},
				"age":   {"35"},
			},
		})
		if patchResp.StatusCode != http.StatusNoContent {
			t.Fatalf("expected 204 for patient patch redirect, got %d", patchResp.StatusCode)
		}

		updated, err := h.db.Ant.Patients.Where(ant.Eq(&ant.Fields[models.Patient]().ID, patient.ID)).First(t.Context())
		if err != nil {
			t.Fatalf("load patched patient: %v", err)
		}
		if updated.Name != "Patient Updated" {
			t.Fatalf("expected patient name update, got %q", updated.Name)
		}

		delResp, _ := h.doRequest(requestOptions{
			method:    http.MethodDelete,
			path:      "/patients/" + patient.UID,
			authToken: token,
			htmx:      true,
		})
		if delResp.StatusCode != http.StatusNoContent {
			t.Fatalf("expected 204 for patient delete, got %d", delResp.StatusCode)
		}
		if got := delResp.Header.Get("HX-Redirect"); got != "/patients" {
			t.Fatalf("expected HX-Redirect /patients after patient delete, got %q", got)
		}
		if msg, level := servertest.FlashToast(t, delResp); msg != "Patient deleted" || level != "success" {
			t.Fatalf("expected success toast after patient delete, got %q (%s)", msg, level)
		}

		_, err = h.db.Ant.Patients.Where(ant.Eq(&ant.Fields[models.Patient]().ID, patient.ID)).First(t.Context())
		if err == nil {
			t.Fatalf("expected deleted patient to be missing")
		}
	})

	t.Run("appointment patch and delete", func(t *testing.T) {
		patient := h.createPatient(u.ID, "Patient For Appointment")
		clinic := h.createClinic(u.ID, "Clinic For Appointment")
		appt := h.createAppointment(u.ID, patient.ID, clinic.ID)

		patchResp, _ := h.doRequest(requestOptions{
			method:    http.MethodPatch,
			path:      "/appointments/" + appt.UID,
			authToken: token,
			htmx:      true,
			body: url.Values{
				"clinicId":  {clinic.UID},
				"patientId": {patient.UID},
				"duration":  {"45"},
				"bookedAt":  {time.Now().Add(3 * time.Hour).Format("2006-01-02T15:04")},
			},
		})
		if patchResp.StatusCode != http.StatusNoContent {
			t.Fatalf("expected 204 for appointment patch redirect, got %d", patchResp.StatusCode)
		}

		updated, err := h.db.Ant.Appointments.Where(ant.Eq(&ant.Fields[models.Appointment]().ID, appt.ID)).First(t.Context())
		if err != nil {
			t.Fatalf("load patched appointment: %v", err)
		}
		if updated.Duration != 45 {
			t.Fatalf("expected appointment duration update, got %d", updated.Duration)
		}

		delResp, _ := h.doRequest(requestOptions{
			method:    http.MethodDelete,
			path:      "/appointments/" + appt.UID,
			authToken: token,
			htmx:      true,
		})
		if delResp.StatusCode != http.StatusNoContent {
			t.Fatalf("expected 204 for appointment delete redirect, got %d", delResp.StatusCode)
		}

		_, err = h.db.Ant.Appointments.Where(ant.Eq(&ant.Fields[models.Appointment]().ID, appt.ID)).First(t.Context())
		if err == nil {
			t.Fatalf("expected deleted appointment to be missing")
		}
	})
}

func TestAppointmentsSearchClinicsRouteBehavior(t *testing.T) {
	h := newTestHarness(t)
	u := h.createUser(models.UserRoleUser)
	token := h.authToken(u)

	h.createClinic(u.ID, "Bright Dental")
	h.createClinic(u.ID, "Calm Therapy")

	resp, body := h.doRequest(requestOptions{
		method:    http.MethodPost,
		path:      "/appointments/search/clinics",
		authToken: token,
		htmx:      true,
		body: url.Values{
			"searchTerm": {""},
		},
	})

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	if body == "" {
		t.Fatalf("expected non-empty html fragment")
	}
	if !strings.Contains(body, "Bright Dental") {
		t.Fatalf("expected search results to include first clinic")
	}
	if !strings.Contains(body, "Calm Therapy") {
		t.Fatalf("expected search results to include second clinic")
	}
}
