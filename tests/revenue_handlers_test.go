package tests

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"miconsul/internal/models"

	"github.com/skudra-go/ant"
)

func TestRevenueHandlers(t *testing.T) {
	h := newTestHarness(t)
	u := h.createUser(models.UserRoleUser)
	token := h.authToken(u)

	t.Run("page shows the last 12 months and the selected month by clinic", func(t *testing.T) {
		clinic := h.createClinic(u.ID, "Revenue Clinic")
		patient := h.createPatient(u.ID, "Revenue Patient")
		apnt := h.createAppointment(u.ID, patient.ID, clinic.ID)
		f := ant.Fields[models.Appointment]()
		_, err := h.db.Ant.Appointments.Where(ant.Eq(&f.ID, apnt.ID)).
			Update(t.Context(), ant.Set(&f.Status, models.AppointmentDone), ant.Set(&f.Price, 2450000), ant.Set(&f.BookedAt, time.Now().UTC().Add(-time.Minute)))
		if err != nil {
			t.Fatalf("mark appointment done: %v", err)
		}

		resp, body := h.doRequest(requestOptions{path: "/revenue", authToken: token})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
		if got := strings.Count(body, `href="/revenue?month=`); got != 12 {
			t.Errorf("expected 12 month links, got %d", got)
		}
		for _, want := range []string{"Revenue Clinic", "Revenue Patient", "$24,500", `href="/revenue"`} {
			if !strings.Contains(body, want) {
				t.Errorf("expected the page to show %q", want)
			}
		}
	})

	t.Run("signed out visitors are turned away", func(t *testing.T) {
		resp, _ := h.doRequest(requestOptions{path: "/revenue"})
		if resp.StatusCode == http.StatusOK {
			t.Fatalf("expected signed out visitors to be turned away, got 200")
		}
	})
}
