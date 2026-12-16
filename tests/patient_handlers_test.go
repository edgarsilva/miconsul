package tests

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"miconsul/internal/models"

	"github.com/skudra-go/ant"
)

func TestPatientHandlers(t *testing.T) {
	h := newTestHarness(t)
	u := h.createUser(models.UserRoleUser)
	token := h.authToken(u)

	t.Run("new patient page has its own route", func(t *testing.T) {
		resp, body := h.doRequest(requestOptions{path: "/patients/new", authToken: token})

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 for the new patient page, got %d", resp.StatusCode)
		}
		if !strings.Contains(body, `hx-post="/patients"`) {
			t.Fatalf("expected the new patient form to post to /patients")
		}
	})

	t.Run("delete button shows on the edit page only", func(t *testing.T) {
		patient := h.createPatient(u.ID, "Patient To Delete")

		_, editBody := h.doRequest(requestOptions{path: "/patients/" + patient.UID, authToken: token})
		if !strings.Contains(editBody, `hx-delete="/patients/`+patient.UID+`"`) {
			t.Fatalf("expected the edit page to offer deleting the patient")
		}

		_, newBody := h.doRequest(requestOptions{path: "/patients/new", authToken: token})
		if strings.Contains(newBody, "hx-delete=") {
			t.Fatalf("expected no delete button on the new patient page")
		}
	})

	t.Run("update patient htmx returns success redirect header", func(t *testing.T) {
		patient := h.createPatient(u.ID, "Patient One")

		resp, _ := h.doRequest(requestOptions{
			method:    http.MethodPatch,
			path:      "/patients/" + patient.UID,
			authToken: token,
			htmx:      true,
			body: url.Values{
				"name":  {"Patient Updated"},
				"phone": {"555-0142"},
				"age":   {"31"},
			},
		})

		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("expected 204 for patient update, got %d", resp.StatusCode)
		}
		if got := resp.Header.Get("HX-Redirect"); got == "" {
			t.Fatalf("expected HX-Redirect to be set for htmx patient update")
		}

		updated, err := h.db.Patients.Where(ant.Eq(&models.Patients.ID, patient.ID)).First(t.Context())
		if err != nil {
			t.Fatalf("load updated patient: %v", err)
		}
		if updated.Name != "Patient Updated" {
			t.Fatalf("expected patient name update, got %q", updated.Name)
		}
	})

	t.Run("update with unchanged values remains success", func(t *testing.T) {
		patient := h.createPatient(u.ID, "Patient Stable")

		resp, _ := h.doRequest(requestOptions{
			method:    http.MethodPatch,
			path:      "/patients/" + patient.UID,
			authToken: token,
			htmx:      true,
			body: url.Values{
				"name":  {"Patient Stable"},
				"phone": {"555-0100"},
				"age":   {"30"},
			},
		})

		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("expected 204 for unchanged patient update, got %d", resp.StatusCode)
		}
		if got := resp.Header.Get("HX-Redirect"); got == "" {
			t.Fatalf("expected HX-Redirect for unchanged patient update")
		}
	})

	t.Run("update returns not found for unknown patient", func(t *testing.T) {
		resp, _ := h.doRequest(requestOptions{
			method:    http.MethodPatch,
			path:      "/patients/ptnt_missing",
			authToken: token,
			htmx:      true,
			body: url.Values{
				"name":  {"Missing"},
				"phone": {"555-0100"},
				"age":   {"21"},
			},
		})

		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("expected 204 for unknown patient update redirect, got %d", resp.StatusCode)
		}
		if got := resp.Header.Get("HX-Redirect"); got == "" {
			t.Fatalf("expected HX-Redirect redirect for htmx patient not found")
		}
	})

	t.Run("update returns bad request for malformed input", func(t *testing.T) {
		patient := h.createPatient(u.ID, "Patient Malformed")

		resp, _ := h.doRequest(requestOptions{
			method:     http.MethodPatch,
			path:       "/patients/" + patient.UID,
			authToken:  token,
			htmx:       true,
			contentTyp: "application/json",
			body: url.Values{
				"name": {"Malformed"},
			},
		})

		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("expected 204 for malformed patient input redirect, got %d", resp.StatusCode)
		}
	})

	t.Run("update shows the errors of invalid fields", func(t *testing.T) {
		patient := h.createPatient(u.ID, "Patient Invalid")

		resp, body := h.doRequest(requestOptions{
			method:    http.MethodPatch,
			path:      "/patients/" + patient.UID,
			authToken: token,
			htmx:      true,
			body: url.Values{
				"name":  {strings.Repeat("a", 121)},
				"phone": {"555-0100"},
				"age":   {"30"},
			},
		})

		if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Name must have at most 120 characters") {
			t.Fatalf("expected 200 with the patient form and its errors, got %d", resp.StatusCode)
		}
	})

	t.Run("cross-user update and delete are scoped", func(t *testing.T) {
		owner := h.createUser(models.UserRoleUser)
		ownerPatient := h.createPatient(owner.ID, "Owner Patient")

		resp, _ := h.doRequest(requestOptions{
			method:    http.MethodPatch,
			path:      "/patients/" + ownerPatient.UID,
			authToken: token,
			htmx:      true,
			body: url.Values{
				"name":  {"Attempted Hijack"},
				"phone": {"555-0999"},
				"age":   {"40"},
			},
		})
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("expected 204 for cross-user patient update redirect, got %d", resp.StatusCode)
		}

		resp, _ = h.doRequest(requestOptions{
			method:    http.MethodDelete,
			path:      "/patients/" + ownerPatient.UID,
			authToken: token,
			htmx:      true,
		})
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("expected 204 for cross-user patient delete redirect, got %d", resp.StatusCode)
		}

		unchanged, err := h.db.Patients.Where(ant.Eq(&models.Patients.ID, ownerPatient.ID)).First(t.Context())
		if err != nil {
			t.Fatalf("load owner patient after cross-user attempts: %v", err)
		}
		if unchanged.Name != "Owner Patient" {
			t.Fatalf("expected owner patient name unchanged, got %q", unchanged.Name)
		}
	})
}
