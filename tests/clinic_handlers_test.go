package tests

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"miconsul/internal/database/dbtest"
	"miconsul/internal/models"

	"miconsul/internal/server/servertest"

	"github.com/skudra-go/ant"
)

func TestClinicHandlers(t *testing.T) {
	h := newTestHarness(t)
	u := h.createUser(models.UserRoleUser)
	token := h.authToken(u)

	t.Run("list rows link to the clinic and its email", func(t *testing.T) {
		clinic := models.Clinic{Name: "Clinic Links", Email: "links@clinic.example", UserID: u.ID}
		dbtest.Insert(t, &h.db.Clinics, &clinic)

		_, body := h.doRequest(requestOptions{path: "/clinics", authToken: token})
		if !strings.Contains(body, `href="/clinics/`+clinic.UID+`">Clinic Links</a>`) {
			t.Fatalf("expected the clinic name to link to the clinic page")
		}
		if !strings.Contains(body, `href="mailto:`+clinic.Email+`"`) {
			t.Fatalf("expected the list to link to the clinic email %q", clinic.Email)
		}
		if strings.Contains(body, "leslie.alexander@example.com") {
			t.Fatalf("expected no placeholder email in the list")
		}
	})

	t.Run("form fallback update route is gone", func(t *testing.T) {
		clinic := h.createClinic(u.ID, "Clinic Fallback")

		resp, _ := h.doRequest(requestOptions{method: http.MethodPost, path: "/clinics/" + clinic.UID + "/patch", authToken: token, htmx: true})
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 404 for removed POST /clinics/:id/patch, got %d", resp.StatusCode)
		}
	})

	t.Run("update missing id route is method not allowed", func(t *testing.T) {
		resp, _ := h.doRequest(requestOptions{method: http.MethodPatch, path: "/clinics/", authToken: token, htmx: true})
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("expected 405 for missing-id update route, got %d", resp.StatusCode)
		}
	})

	t.Run("update unknown id returns not found", func(t *testing.T) {
		resp, _ := h.doRequest(requestOptions{
			method:    http.MethodPatch,
			path:      "/clinics/clnc_missing",
			authToken: token,
			htmx:      true,
			body: url.Values{
				"name": {"Missing Clinic"},
			},
		})

		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 404 for unknown clinic update, got %d", resp.StatusCode)
		}
	})

	t.Run("unauthenticated update returns unauthorized for json clients", func(t *testing.T) {
		clinic := h.createClinic(u.ID, "Clinic Auth")

		resp, _ := h.doRequest(requestOptions{
			method: http.MethodPatch,
			path:   "/clinics/" + clinic.UID,
			accept: "application/json",
			body: url.Values{
				"name": {"Blocked"},
			},
		})

		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 for unauthenticated clinic update, got %d", resp.StatusCode)
		}
	})

	t.Run("update htmx persists and sets push url", func(t *testing.T) {
		clinic := h.createClinic(u.ID, "Clinic One")

		resp, body := h.doRequest(requestOptions{
			method:    http.MethodPatch,
			path:      "/clinics/" + clinic.UID,
			authToken: token,
			htmx:      true,
			body: url.Values{
				"name":  {"Clinic Updated"},
				"email": {"clinic@example.com"},
				"phone": {"555-0200"},
				"price": {"500"},
			},
		})

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 for clinic update, got %d", resp.StatusCode)
		}
		if got := resp.Header.Get("HX-Push-Url"); got == "" {
			t.Fatalf("expected HX-Push-Url to be set after htmx clinic update")
		}
		if !strings.Contains(body, "Clinic Updated") {
			t.Fatalf("expected updated clinic name in response body")
		}

		updated, err := h.db.Clinics.Where(ant.Eq(&models.Clinics.ID, clinic.ID)).First(t.Context())
		if err != nil {
			t.Fatalf("load updated clinic: %v", err)
		}
		if updated.Name != "Clinic Updated" {
			t.Fatalf("expected clinic name update, got %q", updated.Name)
		}
	})

	t.Run("update with unchanged values remains success", func(t *testing.T) {
		clinic := models.Clinic{UserID: u.ID, Name: "Clinic Stable", Email: "stable@example.com", Phone: "555-0300", Price: 500_00}
		dbtest.Insert(t, &h.db.Clinics, &clinic)

		resp, _ := h.doRequest(requestOptions{
			method:    http.MethodPatch,
			path:      "/clinics/" + clinic.UID,
			authToken: token,
			htmx:      true,
			body: url.Values{
				"name":  {"Clinic Stable"},
				"email": {"stable@example.com"},
				"phone": {"555-0300"},
				"price": {"500"},
			},
		})

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 for unchanged clinic update, got %d", resp.StatusCode)
		}
		if got := resp.Header.Get("HX-Push-Url"); got == "" {
			t.Fatalf("expected HX-Push-Url for unchanged clinic update")
		}
	})

	t.Run("update shows the errors of invalid fields", func(t *testing.T) {
		clinic := h.createClinic(u.ID, "Clinic Invalid")

		resp, body := h.doRequest(requestOptions{
			method:    http.MethodPatch,
			path:      "/clinics/" + clinic.UID,
			authToken: token,
			htmx:      true,
			body: url.Values{
				"name": {strings.Repeat("a", 121)},
			},
		})

		if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Name must have at most 120 characters") {
			t.Fatalf("expected 200 with the clinic form and its errors, got %d", resp.StatusCode)
		}
	})

	t.Run("delete missing id route is method not allowed", func(t *testing.T) {
		resp, _ := h.doRequest(requestOptions{method: http.MethodDelete, path: "/clinics/", authToken: token, htmx: true})
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("expected 405 for missing-id delete route, got %d", resp.StatusCode)
		}
	})

	t.Run("delete unknown id returns not found", func(t *testing.T) {
		resp, _ := h.doRequest(requestOptions{
			method:    http.MethodDelete,
			path:      "/clinics/clnc_missing",
			authToken: token,
			htmx:      true,
		})

		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 404 for unknown clinic delete, got %d", resp.StatusCode)
		}
	})

	t.Run("delete htmx removes row and sets location", func(t *testing.T) {
		clinic := h.createClinic(u.ID, "Clinic Delete")

		resp, _ := h.doRequest(requestOptions{
			method:    http.MethodDelete,
			path:      "/clinics/" + clinic.UID,
			authToken: token,
			htmx:      true,
		})

		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("expected 204 for clinic delete, got %d", resp.StatusCode)
		}
		if got := resp.Header.Get("HX-Redirect"); got != "/clinics" {
			t.Fatalf("expected HX-Redirect /clinics, got %q", got)
		}
		if msg, level := servertest.FlashToast(t, resp); msg != "Clinic deleted" || level != "success" {
			t.Fatalf("expected success toast after clinic delete, got %q (%s)", msg, level)
		}

		_, err := h.db.Clinics.Where(ant.Eq(&models.Clinics.ID, clinic.ID)).First(t.Context())
		if err == nil {
			t.Fatalf("expected deleted clinic to be missing")
		}
	})

	t.Run("search term shorter than 3 shows a toast", func(t *testing.T) {
		resp, body := h.doRequest(requestOptions{
			method:    http.MethodGet,
			path:      "/clinics/search?searchTerm=ab",
			authToken: token,
			htmx:      true,
		})

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 for short clinic search term, got %d", resp.StatusCode)
		}
		if !strings.Contains(body, "at least 3 characters") || strings.Contains(body, `id="clinics_list"`) {
			t.Fatalf("expected only a short-term toast, got %s", body)
		}
	})

	t.Run("search empty term returns results fragment", func(t *testing.T) {
		h.createClinic(u.ID, "Bright Dental")
		h.createClinic(u.ID, "Calm Therapy")

		resp, body := h.doRequest(requestOptions{
			method:    http.MethodGet,
			path:      "/clinics/search?searchTerm=",
			authToken: token,
			htmx:      true,
		})

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 for empty clinic search, got %d", resp.StatusCode)
		}
		if !strings.Contains(body, "Bright Dental") {
			t.Fatalf("expected search results to include clinic")
		}
	})

	t.Run("cross-user update and delete are scoped", func(t *testing.T) {
		owner := h.createUser(models.UserRoleUser)
		ownerClinic := h.createClinic(owner.ID, "Owner Clinic")

		resp, _ := h.doRequest(requestOptions{
			method:    http.MethodPatch,
			path:      "/clinics/" + ownerClinic.UID,
			authToken: token,
			htmx:      true,
			body: url.Values{
				"name": {"Hijacked Clinic"},
			},
		})
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 404 for cross-user clinic update, got %d", resp.StatusCode)
		}

		resp, _ = h.doRequest(requestOptions{
			method:    http.MethodDelete,
			path:      "/clinics/" + ownerClinic.UID,
			authToken: token,
			htmx:      true,
		})
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 404 for cross-user clinic delete, got %d", resp.StatusCode)
		}

		unchanged, err := h.db.Clinics.Where(ant.Eq(&models.Clinics.ID, ownerClinic.ID)).First(t.Context())
		if err != nil {
			t.Fatalf("load owner clinic after cross-user attempts: %v", err)
		}
		if unchanged.Name != "Owner Clinic" {
			t.Fatalf("expected owner clinic name unchanged, got %q", unchanged.Name)
		}
	})
}
