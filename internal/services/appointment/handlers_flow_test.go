package appointment

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"miconsul/internal/database/dbtest"
	"miconsul/internal/models"
	"miconsul/internal/server/servertest"

	"github.com/gofiber/fiber/v3"
	"github.com/skudra-go/ant"
)

func TestAppointmentHandlersFlows(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)

	apnt := models.Appointment{
		UserID:    user.ID,
		ClinicID:  clinic.ID,
		PatientID: patient.ID,
		BookedAt:  time.Now().Add(time.Hour),
		Token:     "tok_handlers",
		Duration:  30,
		Price:     500_00,
	}
	if err := svc.CreateAppointment(t.Context(), &apnt); err != nil {
		t.Fatalf("seed appointment: %v", err)
	}

	t.Run("index and show pages render", func(t *testing.T) {
		app := fiber.New()
		app.Get("/appointments", func(c fiber.Ctx) error {
			c.Locals("current_user", user)
			return svc.HandleIndexPage(c)
		})
		app.Get("/appointments/search", func(c fiber.Ctx) error {
			c.Locals("current_user", user)
			return svc.HandleIndexSearch(c)
		})
		app.Get("/appointments/:id", func(c fiber.Ctx) error {
			c.Locals("current_user", user)
			return svc.HandleEditPage(c)
		})

		resp1, err := app.Test(httptest.NewRequest(http.MethodGet, "/appointments", nil))
		if err != nil || resp1.StatusCode != fiber.StatusOK {
			t.Fatalf("index page expected 200, got status=%d err=%v", resp1.StatusCode, err)
		}

		resp2, err := app.Test(httptest.NewRequest(http.MethodGet, "/appointments/"+apnt.UID, nil))
		if err != nil || resp2.StatusCode != fiber.StatusOK {
			t.Fatalf("show page expected 200, got status=%d err=%v", resp2.StatusCode, err)
		}

		resp3, err := app.Test(httptest.NewRequest(http.MethodGet, "/appointments/search?searchTerm=", nil))
		if err != nil || resp3.StatusCode != fiber.StatusOK {
			t.Fatalf("search page expected 200, got status=%d err=%v", resp3.StatusCode, err)
		}
	})

	t.Run("start page and create/update/delete endpoints", func(t *testing.T) {
		app := fiber.New()
		app.Get("/appointments/:id/open", func(c fiber.Ctx) error {
			c.Locals("current_user", user)
			return svc.HandleOpenPage(c)
		})
		app.Post("/appointments", func(c fiber.Ctx) error {
			c.Locals("current_user", user)
			return svc.HandleCreate(c)
		})
		app.Post("/appointments/:id/patch", func(c fiber.Ctx) error {
			c.Locals("current_user", user)
			return svc.HandleUpdate(c)
		})
		app.Post("/appointments/:id/complete", func(c fiber.Ctx) error {
			c.Locals("current_user", user)
			return svc.HandleComplete(c)
		})
		app.Post("/appointments/:id/cancel", func(c fiber.Ctx) error {
			c.Locals("current_user", user)
			return svc.HandleCancel(c)
		})
		app.Post("/appointments/:id/delete", func(c fiber.Ctx) error {
			c.Locals("current_user", user)
			return svc.HandleDelete(c)
		})
		app.Get("/appointments/new/pricefrg/:id", func(c fiber.Ctx) error {
			c.Locals("current_user", user)
			return svc.HandlePriceFrg(c)
		})
		app.Post("/appointments/search/clinics", func(c fiber.Ctx) error {
			c.Locals("current_user", user)
			return svc.HandleSearchClinics(c)
		})

		resp1, err := app.Test(httptest.NewRequest(http.MethodGet, "/appointments/"+apnt.UID+"/open", nil))
		if err != nil || resp1.StatusCode != fiber.StatusOK {
			t.Fatalf("start page expected 200, got status=%d err=%v", resp1.StatusCode, err)
		}

		form := url.Values{
			"bookedAt":  {time.Now().Format("2006-01-02T15:04")},
			"price":     {"100.0"},
			"clinicId":  {clinic.UID},
			"patientId": {patient.UID},
			"duration":  {"30"},
		}
		req2 := httptest.NewRequest(http.MethodPost, "/appointments", strings.NewReader(form.Encode()))
		req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp2, err := app.Test(req2)
		if err != nil || resp2.StatusCode != fiber.StatusSeeOther {
			t.Fatalf("create expected 303, got status=%d err=%v", resp2.StatusCode, err)
		}

		a := models.Appointments
		created, err := svc.DB.Appointments.Where(ant.Eq(&a.UserID, user.ID), ant.Ne(&a.UID, apnt.UID)).OrderByDesc(&a.ID).First(t.Context())
		if err != nil {
			t.Fatalf("load created appointment: %v", err)
		}
		if created.Price != 10000 || created.Duration != 30 || created.BookedAt.IsZero() {
			t.Fatalf("form bookedAt/price/duration not bound: price=%d duration=%d bookedAt=%v", created.Price, created.Duration, created.BookedAt)
		}
		uidBody := strings.TrimPrefix(created.UID, "apnt")
		uidTimeMachinePid := uidBody[:16]
		if created.Token == "" || strings.Contains(created.Token, uidTimeMachinePid) {
			t.Fatalf("token must not be derived from the UID: uid=%q token=%q", created.UID, created.Token)
		}

		updForm := url.Values{
			"bookedAt":  {time.Now().Add(2 * time.Hour).Format("2006-01-02T15:04")},
			"price":     {"120.0"},
			"clinicId":  {clinic.UID},
			"patientId": {patient.UID},
			"duration":  {"45"},
		}
		req3 := httptest.NewRequest(http.MethodPost, "/appointments/"+apnt.UID+"/patch", strings.NewReader(updForm.Encode()))
		req3.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp3, err := app.Test(req3)
		if err != nil || resp3.StatusCode != fiber.StatusSeeOther {
			t.Fatalf("update expected 303, got status=%d err=%v", resp3.StatusCode, err)
		}
		updated, err := svc.DB.Appointments.Where(ant.Eq(&a.UID, apnt.UID)).First(t.Context())
		if err != nil {
			t.Fatalf("load updated appointment: %v", err)
		}
		if updated.Price != 12000 || updated.Duration != 45 || updated.RescheduledAt.IsZero() {
			t.Fatalf("form bookedAt/price/duration not bound on update: price=%d duration=%d rescheduledAt=%v", updated.Price, updated.Duration, updated.RescheduledAt)
		}

		completeForm := url.Values{
			"observations": {"all good"},
			"conclusions":  {"done"},
			"summary":      {"ok"},
			"notes":        {"notes"},
		}
		req4 := httptest.NewRequest(http.MethodPost, "/appointments/"+apnt.UID+"/complete", strings.NewReader(completeForm.Encode()))
		req4.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp4, err := app.Test(req4)
		if err != nil || resp4.StatusCode != fiber.StatusNoContent {
			t.Fatalf("complete expected 204, got status=%d err=%v", resp4.StatusCode, err)
		}
		if got := resp4.Header.Get("HX-Redirect"); got != "/appointments" {
			t.Fatalf("complete HX-Redirect = %q, want /appointments", got)
		}

		resp5, err := app.Test(httptest.NewRequest(http.MethodPost, "/appointments/"+apnt.UID+"/cancel", nil))
		if err != nil || resp5.StatusCode != fiber.StatusNoContent {
			t.Fatalf("cancel expected 204, got status=%d err=%v", resp5.StatusCode, err)
		}

		resp6, err := app.Test(httptest.NewRequest(http.MethodGet, "/appointments/new/pricefrg/"+clinic.UID, nil))
		if err != nil || resp6.StatusCode != fiber.StatusOK {
			t.Fatalf("price fragment expected 200, got status=%d err=%v", resp6.StatusCode, err)
		}

		resp6b, err := app.Test(httptest.NewRequest(http.MethodGet, "/appointments/new/pricefrg/unknown-clinic", nil))
		if err != nil || resp6b.StatusCode != fiber.StatusNotFound {
			t.Fatalf("price fragment unknown clinic expected 404, got status=%d err=%v", resp6b.StatusCode, err)
		}

		searchReq := httptest.NewRequest(http.MethodPost, "/appointments/search/clinics", strings.NewReader(url.Values{"searchTerm": {""}}.Encode()))
		searchReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp7, err := app.Test(searchReq)
		if err != nil || resp7.StatusCode != fiber.StatusOK {
			t.Fatalf("search clinics expected 200, got status=%d err=%v", resp7.StatusCode, err)
		}

		resp8, err := app.Test(httptest.NewRequest(http.MethodPost, "/appointments/"+apnt.UID+"/delete", nil))
		if err != nil || resp8.StatusCode != fiber.StatusNoContent {
			t.Fatalf("delete expected 204, got status=%d err=%v", resp8.StatusCode, err)
		}
	})

	t.Run("patient token routes", func(t *testing.T) {
		tokenApnt := models.Appointment{
			UserID:    user.ID,
			ClinicID:  clinic.ID,
			PatientID: patient.ID,
			BookedAt:  time.Now().Add(5 * time.Hour),
			Token:     "tok_patient_routes",
			Duration:  30,
			Price:     500_00,
		}
		if err := svc.CreateAppointment(t.Context(), &tokenApnt); err != nil {
			t.Fatalf("seed token appointment: %v", err)
		}

		app := fiber.New()
		app.Get("/p/a/:token/confirm", svc.HandlePatientConfirmPage)
		app.Post("/p/a/:token/confirm", svc.HandlePatientConfirm)
		app.Get("/p/a/:token/cancel", svc.HandlePatientCancelPage)
		app.Post("/p/a/:token/cancel", svc.HandlePatientCancel)
		app.Post("/p/a/:token/changedate", svc.HandlePatientChangeDate)

		confirmPath := tokenApnt.ConfirmPath()
		resp0, err := app.Test(httptest.NewRequest(http.MethodGet, confirmPath, nil))
		if err != nil || resp0.StatusCode != fiber.StatusOK {
			t.Fatalf("patient confirm page expected 200, got status=%d err=%v", resp0.StatusCode, err)
		}
		afterPage, err := svc.TakeAppointmentByToken(t.Context(), tokenApnt.Token)
		if err != nil {
			t.Fatalf("load appointment after confirm page: %v", err)
		}
		if !afterPage.ConfirmedAt.IsZero() {
			t.Fatalf("GET confirm page must not confirm the appointment")
		}

		resp1, err := app.Test(httptest.NewRequest(http.MethodPost, confirmPath, nil))
		if err != nil || resp1.StatusCode != fiber.StatusOK {
			t.Fatalf("patient confirm expected 200, got status=%d err=%v", resp1.StatusCode, err)
		}
		afterPost, err := svc.TakeAppointmentByToken(t.Context(), tokenApnt.Token)
		if err != nil {
			t.Fatalf("load appointment after confirm: %v", err)
		}
		if afterPost.ConfirmedAt.IsZero() {
			t.Fatalf("POST confirm must confirm the appointment")
		}

		resp2, err := app.Test(httptest.NewRequest(http.MethodGet, tokenApnt.CancelPath(), nil))
		if err != nil || resp2.StatusCode != fiber.StatusOK {
			t.Fatalf("patient cancel page expected 200, got status=%d err=%v", resp2.StatusCode, err)
		}

		resp3, err := app.Test(httptest.NewRequest(http.MethodPost, tokenApnt.CancelPath(), nil))
		if err != nil || resp3.StatusCode != fiber.StatusOK {
			t.Fatalf("patient cancel expected 200, got status=%d err=%v", resp3.StatusCode, err)
		}

		resp4, err := app.Test(httptest.NewRequest(http.MethodPost, "/p/a/"+tokenApnt.Token+"/changedate", nil))
		if err != nil || resp4.StatusCode != fiber.StatusConflict {
			t.Fatalf("patient change date after cancel expected 409, got status=%d err=%v", resp4.StatusCode, err)
		}
	})
}

func TestAppointmentHandlerGuardBranches(t *testing.T) {
	svc, user, _, _ := newAppointmentServiceForTests(t)
	app := fiber.New()
	app.Get("/appointments/open", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandleOpenPage(c)
	})
	app.Get("/appointments/new/pricefrg/:id", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandlePriceFrg(c)
	})
	app.Post("/appointments", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandleCreate(c)
	})
	app.Post("/appointments/:id/complete", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandleComplete(c)
	})
	app.Post("/appointments/:id/patch", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandleUpdate(c)
	})
	app.Post("/appointments/:id/cancel", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandleCancel(c)
	})
	app.Post("/appointments/:id/delete", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandleDelete(c)
	})
	app.Post("/appointments/search/clinics", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandleSearchClinics(c)
	})

	resp1, err := app.Test(httptest.NewRequest(http.MethodGet, "/appointments/new/pricefrg/", nil))
	if err != nil || resp1.StatusCode != fiber.StatusNotFound {
		t.Fatalf("price fragment missing id expected 404, got status=%d err=%v", resp1.StatusCode, err)
	}

	respStart, err := app.Test(httptest.NewRequest(http.MethodGet, "/appointments/open", nil))
	if err != nil || respStart.StatusCode != fiber.StatusSeeOther {
		t.Fatalf("start without id expected 303 redirect, got status=%d err=%v", respStart.StatusCode, err)
	}

	createReq := httptest.NewRequest(http.MethodPost, "/appointments", strings.NewReader("{"))
	createReq.Header.Set("Content-Type", "application/json")
	createReq.Header.Set("HX-Request", "true")
	respCreate, err := app.Test(createReq)
	if err != nil || respCreate.StatusCode != fiber.StatusNoContent {
		t.Fatalf("create invalid body expected 204 for htmx redirect, got status=%d err=%v", respCreate.StatusCode, err)
	}

	resp2, err := app.Test(httptest.NewRequest(http.MethodPost, "/appointments/%20/complete", nil))
	if err != nil || resp2.StatusCode != fiber.StatusSeeOther {
		t.Fatalf("complete blank id expected 303 redirect, got status=%d err=%v", resp2.StatusCode, err)
	}

	resp3, err := app.Test(httptest.NewRequest(http.MethodPost, "/appointments/%20/patch", nil))
	if err != nil || resp3.StatusCode != fiber.StatusSeeOther {
		t.Fatalf("update blank id expected 303 redirect, got status=%d err=%v", resp3.StatusCode, err)
	}

	resp4, err := app.Test(httptest.NewRequest(http.MethodPost, "/appointments/%20/cancel", nil))
	if err != nil || resp4.StatusCode != fiber.StatusSeeOther {
		t.Fatalf("cancel blank id expected 303 redirect, got status=%d err=%v", resp4.StatusCode, err)
	}

	resp5, err := app.Test(httptest.NewRequest(http.MethodPost, "/appointments/%20/delete", nil))
	if err != nil || resp5.StatusCode != fiber.StatusSeeOther {
		t.Fatalf("delete blank id expected 303 redirect, got status=%d err=%v", resp5.StatusCode, err)
	}
	if got := resp5.Header.Get("Location"); got != "/appointments" {
		t.Fatalf("delete blank id Location = %q, want /appointments", got)
	}
	if msg, level := servertest.FlashToast(t, resp5); msg != "can't find that appointment" || level != "error" {
		t.Fatalf("delete blank id flash toast = %q %q, want can't find that appointment error", msg, level)
	}

	execSQL(t, svc, "DROP TABLE global_fts")

	searchReq := httptest.NewRequest(http.MethodPost, "/appointments/search/clinics", strings.NewReader(url.Values{"searchTerm": {"alpha"}}.Encode()))
	searchReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp6, err := app.Test(searchReq)
	if err != nil || resp6.StatusCode != fiber.StatusInternalServerError {
		t.Fatalf("search clinics with FTS expected 500, got status=%d err=%v", resp6.StatusCode, err)
	}
}

func TestPagesShowDeletedPatientsAndClinics(t *testing.T) {
	tests := []struct {
		name       string
		remove     string
		wantLabels []string
		wantUIDs   bool
	}{
		{"soft deleted", "UPDATE %s SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", []string{"Inactive", "Closed"}, true},
		{"row gone", "DELETE FROM %s WHERE id = ?", []string{"Missing patient", "Missing clinic"}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, user, clinic, patient := newAppointmentServiceForTests(t)
			other := models.Patient{UserID: user.ID, Name: "Other Patient", Age: 40, Phone: "555"}
			dbtest.Insert(t, &svc.DB.Patients, &other)
			otherClinic := models.Clinic{UserID: user.ID, Name: "Other Clinic"}
			dbtest.Insert(t, &svc.DB.Clinics, &otherClinic)
			apnt := seedAppointment(t, svc, user, clinic, patient, "tok_deleted_pages", time.Now().Add(time.Hour))
			execSQL(t, svc, fmt.Sprintf(tt.remove, "patients"), patient.ID)
			execSQL(t, svc, fmt.Sprintf(tt.remove, "clinics"), clinic.ID)

			app := fiber.New()
			app.Use(func(c fiber.Ctx) error {
				c.Locals("current_user", user)
				c.Locals("locale", "en-US")
				return c.Next()
			})
			app.Get("/appointments", svc.HandleIndexPage)
			app.Get("/appointments/:id", svc.HandleEditPage)
			app.Get("/appointments/:id/open", svc.HandleOpenPage)
			app.Patch("/appointments/:id", svc.HandleUpdate)

			get := func(path string) string {
				t.Helper()
				resp, err := app.Test(httptest.NewRequest(http.MethodGet, path, nil))
				if err != nil || resp.StatusCode != fiber.StatusOK {
					t.Fatalf("GET %s expected 200, got status=%d err=%v", path, resp.StatusCode, err)
				}
				body, err := io.ReadAll(resp.Body)
				if err != nil {
					t.Fatalf("read body: %v", err)
				}
				return string(body)
			}

			edit := get("/appointments/" + apnt.UID)
			list := get("/appointments?timeframe=month")
			for _, label := range tt.wantLabels {
				if !strings.Contains(edit, label) || !strings.Contains(list, label) {
					t.Errorf("%q on the edit page = %v, on the list = %v, want both", label, strings.Contains(edit, label), strings.Contains(list, label))
				}
			}
			open := get("/appointments/" + apnt.UID + "/open")
			if !strings.Contains(open, tt.wantLabels[0]) {
				t.Errorf("open page lacks %q", tt.wantLabels[0])
			}
			for _, detail := range []string{"Age: ", "patientId="} {
				if got := strings.Contains(open, detail); got != tt.wantUIDs {
					t.Errorf("open page shows %q = %v, want %v", detail, got, tt.wantUIDs)
				}
			}
			if got := strings.Contains(edit, "/appointments/new/pricefrg/"+clinic.UID); got != tt.wantUIDs {
				t.Errorf("edit page loads the deleted clinic's price = %v, want %v", got, tt.wantUIDs)
			}
			if !strings.Contains(edit, "/appointments/new/pricefrg/"+otherClinic.UID) || strings.Contains(edit, `/appointments/new/pricefrg/"`) {
				t.Error("edit page must load the price of every clinic that exists, and only of those")
			}

			wantPatient, wantClinic := "", ""
			if tt.wantUIDs {
				wantPatient, wantClinic = patient.UID, clinic.UID
				get("/appointments?timeframe=month&patientId=" + patient.UID + "&clinicId=" + clinic.UID)
			}
			patients, clinics := checkedRadios(edit, "patientId"), checkedRadios(edit, "clinicId")
			if len(patients) != 1 || patients[0] != wantPatient || len(clinics) != 1 || clinics[0] != wantClinic {
				t.Fatalf("checked patients %q and clinics %q, want %q and %q", patients, clinics, wantPatient, wantClinic)
			}

			save := func(clinicUID, patientUID string) models.Appointment {
				t.Helper()
				form := url.Values{"bookedAt": {"2030-01-02T10:00"}, "price": {"321"}, "duration": {"30"}, "clinicId": {clinicUID}, "patientId": {patientUID}}
				req := httptest.NewRequest(http.MethodPatch, "/appointments/"+apnt.UID, strings.NewReader(form.Encode()))
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				if _, err := app.Test(req); err != nil {
					t.Fatalf("save: %v", err)
				}
				saved, err := svc.TakeAppointmentByUIDAndUserID(t.Context(), user.ID, apnt.UID)
				if err != nil {
					t.Fatalf("load appointment: %v", err)
				}
				return saved
			}

			if saved := save(clinics[0], patients[0]); saved.Price != 32100 || saved.ClinicID != clinic.ID || saved.PatientID != patient.ID {
				t.Fatalf("saved price %d, clinic %d, patient %d, want 32100 with both kept", saved.Price, saved.ClinicID, saved.PatientID)
			}
			if saved := save(otherClinic.UID, other.UID); saved.ClinicID != otherClinic.ID || saved.PatientID != other.ID {
				t.Fatalf("saved clinic %d, patient %d, want the new choices", saved.ClinicID, saved.PatientID)
			}
			if saved := save(clinic.UID, other.UID); saved.ClinicID != otherClinic.ID {
				t.Fatalf("saved clinic %d, want a deleted clinic refused as a new choice", saved.ClinicID)
			}
			if saved := save(otherClinic.UID, patient.UID); saved.PatientID != other.ID {
				t.Fatalf("saved patient %d, want a deleted patient refused as a new choice", saved.PatientID)
			}
		})
	}
}

func TestPickerSearchKeepsAMissingClinicOrPatientSelected(t *testing.T) {
	svc, user, _, _ := newAppointmentServiceForTests(t)
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return c.Next()
	})
	app.Post("/clinics", svc.HandleSearchClinics)
	app.Post("/patients", svc.HandleSearchPatients)

	for path, field := range map[string]string{"/clinics": "clinicId", "/patients": "patientId"} {
		form := url.Values{"searchTerm": {""}, field: {""}}
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req)
		if err != nil || resp.StatusCode != fiber.StatusOK {
			t.Fatalf("search %s expected 200, got status=%d err=%v", path, resp.StatusCode, err)
		}
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		if checked := checkedRadios(string(body), field); len(checked) != 1 || checked[0] != "" {
			t.Errorf("%s checked %q, want the missing record kept", path, checked)
		}
		if strings.Contains(string(body), `id="appt_price"`) {
			t.Errorf("%s swapped the price", path)
		}
	}
}

func TestRescheduleSendsNothingToADeletedPatient(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	enableEmailNotifications(t, svc, &patient)
	apnt := seedAppointment(t, svc, user, clinic, patient, "tok_deleted_reschedule", time.Now().Add(48*time.Hour))
	execSQL(t, svc, "UPDATE patients SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", patient.ID)

	loaded, err := svc.TakeAppointmentByUIDAndUserID(t.Context(), user.ID, apnt.UID)
	if err != nil {
		t.Fatalf("take appointment: %v", err)
	}
	svc.sendRescheduledNow(t.Context(), loaded)

	if attempts := countNotifications(t, svc, apnt, ""); attempts != 0 {
		t.Fatalf("send attempts = %d, want none for a deleted patient", attempts)
	}
}

func TestHandleSearchClinicsKeepsSelection(t *testing.T) {
	svc, user, _, _ := newAppointmentServiceForTests(t)

	extra := make([]models.Clinic, 11)
	for i := range extra {
		extra[i] = models.Clinic{UserID: user.ID, Name: fmt.Sprintf("Clinic %d", i), Email: "c@example.com", Phone: "123"}
		dbtest.Insert(t, &svc.DB.Clinics, &extra[i])
	}
	oldest := extra[0]

	app := fiber.New()
	app.Post("/appointments/search/clinics", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandleSearchClinics(c)
	})

	tests := []struct {
		name        string
		selected    string
		wantChecked string
		wantPrice   bool
	}{
		{"selected clinic in results stays checked", extra[2].UID, extra[2].UID, false},
		{"selected clinic past the limit is listed and checked", oldest.UID, oldest.UID, false},
		{"no selection checks the first clinic and sets its price", "", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			form := url.Values{"searchTerm": {""}}
			if tt.selected != "" {
				form.Set("clinicId", tt.selected)
			}
			req := httptest.NewRequest(http.MethodPost, "/appointments/search/clinics", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			resp, err := app.Test(req)
			if err != nil || resp.StatusCode != fiber.StatusOK {
				t.Fatalf("search clinics expected 200, got status=%d err=%v", resp.StatusCode, err)
			}
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}

			checked := checkedRadios(string(body), "clinicId")
			if len(checked) != 1 {
				t.Fatalf("checked clinics = %v, want exactly one", checked)
			}
			if tt.wantChecked != "" && checked[0] != tt.wantChecked {
				t.Errorf("checked clinic = %q, want %q", checked[0], tt.wantChecked)
			}
			if got := strings.Contains(string(body), `id="appt_price"`); got != tt.wantPrice {
				t.Errorf("price swapped = %v, want %v", got, tt.wantPrice)
			}
		})
	}
}

// checkedRadios returns the values of the checked radio inputs named name.
func checkedRadios(html, name string) []string {
	inputs := regexp.MustCompile(`<input[^>]*name="`+name+`"[^>]*>`).FindAllString(html, -1)
	value := regexp.MustCompile(`value="([^"]*)"`)

	checked := []string{}
	for _, input := range inputs {
		if strings.Contains(input, " checked") {
			checked = append(checked, value.FindStringSubmatch(input)[1])
		}
	}

	return checked
}

func TestHandleSearchPatientsKeepsSelection(t *testing.T) {
	svc, user, _, _ := newAppointmentServiceForTests(t)

	extra := make([]models.Patient, 11)
	for i := range extra {
		extra[i] = models.Patient{UserID: user.ID, Name: fmt.Sprintf("Patient %d", i), Age: 30, Phone: "555", Email: "p@example.com"}
		dbtest.Insert(t, &svc.DB.Patients, &extra[i])
	}
	oldest, newest := extra[0], extra[len(extra)-1]

	app := fiber.New()
	app.Post("/appointments/search/patients", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandleSearchPatients(c)
	})

	tests := []struct {
		name        string
		selected    string
		wantChecked string
	}{
		{"selected patient in results stays checked", extra[5].UID, extra[5].UID},
		{"selected patient past the limit is listed and checked", oldest.UID, oldest.UID},
		{"no selection checks the first patient", "", newest.UID},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			form := url.Values{"searchTerm": {""}}
			if tt.selected != "" {
				form.Set("patientId", tt.selected)
			}
			req := httptest.NewRequest(http.MethodPost, "/appointments/search/patients", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			resp, err := app.Test(req)
			if err != nil || resp.StatusCode != fiber.StatusOK {
				t.Fatalf("search patients expected 200, got status=%d err=%v", resp.StatusCode, err)
			}
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}

			checked := checkedRadios(string(body), "patientId")
			if len(checked) != 1 || checked[0] != tt.wantChecked {
				t.Errorf("checked patients = %v, want [%s]", checked, tt.wantChecked)
			}
		})
	}
}

func TestPickerSearchToasts(t *testing.T) {
	svc, user, _, _ := newAppointmentServiceForTests(t)
	execSQL(t, svc, "DROP TABLE global_fts")

	app := fiber.New()
	app.Post("/appointments/search/clinics", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandleSearchClinics(c)
	})
	app.Post("/appointments/search/patients", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandleSearchPatients(c)
	})

	tests := []struct {
		name       string
		path       string
		radio      string
		term       string
		wantStatus int
		wantToast  string
	}{
		{"clinic short term", "/appointments/search/clinics", "clinicId", "ab", fiber.StatusOK, "at least 3 characters"},
		{"patient short term", "/appointments/search/patients", "patientId", "ab", fiber.StatusOK, "at least 3 characters"},
		{"clinic search without FTS table", "/appointments/search/clinics", "clinicId", "alpha", fiber.StatusInternalServerError, "couldn&#39;t be completed"},
		{"patient search without FTS table", "/appointments/search/patients", "patientId", "alpha", fiber.StatusInternalServerError, "couldn&#39;t be completed"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tt.path, strings.NewReader(url.Values{"searchTerm": {tt.term}}.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("HX-Request", "true")
			resp, err := app.Test(req)
			if err != nil || resp.StatusCode != tt.wantStatus {
				t.Fatalf("expected %d, got status=%d err=%v", tt.wantStatus, resp.StatusCode, err)
			}
			if got := resp.Header.Get("HX-Redirect"); got != "" {
				t.Errorf("search redirected to %q", got)
			}
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}
			if !strings.Contains(string(body), `<hx-partial hx-target="#toast_region"`) || !strings.Contains(string(body), tt.wantToast) {
				t.Errorf("body = %s, want only a toast partial with %q", body, tt.wantToast)
			}
			if strings.Contains(string(body), `name="`+tt.radio+`"`) {
				t.Errorf("search replaced the %s list", tt.radio)
			}
		})
	}
}

func TestIndexSearchToasts(t *testing.T) {
	tests := []struct {
		name       string
		term       string
		htmx       bool
		wantStatus int
		wantToast  string
	}{
		{"short term", "ab", true, fiber.StatusOK, "at least 3 characters"},
		{"search without FTS table", "alpha", true, fiber.StatusInternalServerError, "couldn&#39;t be completed"},
		{"short term without htmx", "ab", false, fiber.StatusOK, "at least 3 characters"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, user, _, _ := newAppointmentServiceForTests(t)

			if tt.wantStatus == fiber.StatusInternalServerError {
				execSQL(t, svc, "DROP TABLE global_fts")
			}

			app := fiber.New()
			app.Get("/appointments/search", func(c fiber.Ctx) error {
				c.Locals("current_user", user)
				return svc.HandleIndexSearch(c)
			})

			req := httptest.NewRequest(http.MethodGet, "/appointments/search?searchTerm="+tt.term, nil)
			if tt.htmx {
				req.Header.Set("HX-Request", "true")
			}
			resp, err := app.Test(req)
			if err != nil || resp.StatusCode != tt.wantStatus {
				t.Fatalf("expected %d, got status=%d err=%v", tt.wantStatus, resp.StatusCode, err)
			}
			if got := resp.Header.Get("HX-Redirect"); got != "" {
				t.Errorf("search redirected to %q", got)
			}
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}
			if !strings.Contains(string(body), `<hx-partial hx-target="#toast_region"`) || !strings.Contains(string(body), tt.wantToast) {
				t.Errorf("body = %s, want only a toast partial with %q", body, tt.wantToast)
			}
			if strings.Contains(string(body), `id="appointments_section"`) {
				t.Errorf("search replaced the list")
			}
		})
	}
}

func TestIndexSectionFilterLinks(t *testing.T) {
	tests := []struct {
		name string
		path string
		htmx bool
	}{
		{"index page", "/appointments?timeframe=day", false},
		{"search fragment", "/appointments/search?timeframe=day", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, user, _, _ := newAppointmentServiceForTests(t)

			app := fiber.New()
			app.Get("/appointments", func(c fiber.Ctx) error {
				c.Locals("current_user", user)
				return svc.HandleIndexPage(c)
			})
			app.Get("/appointments/search", func(c fiber.Ctx) error {
				c.Locals("current_user", user)
				return svc.HandleIndexSearch(c)
			})

			req := httptest.NewRequest(http.MethodGet, tt.path, nil)
			if tt.htmx {
				req.Header.Set("HX-Request", "true")
			}
			resp, err := app.Test(req)
			if err != nil || resp.StatusCode != fiber.StatusOK {
				t.Fatalf("expected 200, got status=%d err=%v", resp.StatusCode, err)
			}
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}

			for _, want := range []string{
				`href="/appointments?timeframe=week"`,
				`hx-get="/appointments/search?timeframe=week"`,
				`hx-push-url="/appointments?timeframe=week"`,
				`hx-get="/appointments/search?status=done&amp;timeframe=day"`,
			} {
				if !strings.Contains(string(body), want) {
					t.Errorf("body missing %s", want)
				}
			}
			if strings.Contains(string(body), "hx-select") {
				t.Errorf("section narrows its response with hx-select")
			}
		})
	}
}

func TestHandleUpdateStampsRescheduledAtOnlyWhenTheTimeMoves(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)

	mx, err := time.LoadLocation(models.DefaultTimezone)
	if err != nil {
		t.Fatalf("load %s: %v", models.DefaultTimezone, err)
	}
	bookedAtWithSeconds := time.Date(2026, 12, 1, 16, 30, 42, 0, time.UTC)
	apnt := models.Appointment{
		UserID:    user.ID,
		ClinicID:  clinic.ID,
		PatientID: patient.ID,
		BookedAt:  bookedAtWithSeconds,
		Token:     "tok_reschedule_handler",
		Duration:  30,
		Price:     500_00,
	}
	if err := svc.CreateAppointment(t.Context(), &apnt); err != nil {
		t.Fatalf("seed appointment: %v", err)
	}

	app := fiber.New()
	app.Patch("/appointments/:id", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandleUpdate(c)
	})
	save := func(t *testing.T, at time.Time) models.Appointment {
		t.Helper()
		form := url.Values{
			"bookedAt":  {at.In(mx).Format("2006-01-02T15:04")},
			"price":     {"100"},
			"clinicId":  {clinic.UID},
			"patientId": {patient.UID},
			"duration":  {"30"},
		}
		req := httptest.NewRequest(http.MethodPatch, "/appointments/"+apnt.UID, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := app.Test(req)
		if err != nil || resp.StatusCode != fiber.StatusSeeOther {
			t.Fatalf("update expected 303, got status=%d err=%v", resp.StatusCode, err)
		}
		saved, err := svc.TakeAppointmentByUIDAndUserID(t.Context(), user.ID, apnt.UID)
		if err != nil {
			t.Fatalf("load appointment: %v", err)
		}
		return saved
	}

	if saved := save(t, bookedAtWithSeconds); !saved.RescheduledAt.IsZero() {
		t.Fatalf("saving the same time stamped RescheduledAt = %v", saved.RescheduledAt)
	}

	before := time.Now().UTC()
	saved := save(t, bookedAtWithSeconds.Add(time.Hour))
	if saved.RescheduledAt.Before(before.Add(-time.Second)) {
		t.Fatalf("moving the time stamped RescheduledAt = %v, want about now", saved.RescheduledAt)
	}
}

func TestHandleUpdateSendsRescheduleNoticeOutsideTheReminderWindow(t *testing.T) {
	tests := []struct {
		name       string
		newBooking func(now time.Time) time.Time
		wantNotice bool
	}{
		{"far move sends the notice", func(now time.Time) time.Time { return now.Add(72 * time.Hour) }, true},
		{"move into the reminder window leaves it to the reminder", func(now time.Time) time.Time { return now.Add(time.Hour) }, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, user, clinic, patient := newAppointmentServiceForTests(t)
			enableEmailNotifications(t, svc, &patient)

			now := time.Now()
			apnt := models.Appointment{
				UserID:    user.ID,
				ClinicID:  clinic.ID,
				PatientID: patient.ID,
				BookedAt:  now.Add(48 * time.Hour),
				Token:     "tok_notice_" + strings.ReplaceAll(tt.name, " ", "_"),
				Duration:  30,
				Price:     500_00,
			}
			if err := svc.CreateAppointment(t.Context(), &apnt); err != nil {
				t.Fatalf("seed appointment: %v", err)
			}

			mx, err := time.LoadLocation(models.DefaultTimezone)
			if err != nil {
				t.Fatalf("load %s: %v", models.DefaultTimezone, err)
			}
			app := fiber.New()
			app.Patch("/appointments/:id", func(c fiber.Ctx) error {
				c.Locals("current_user", user)
				return svc.HandleUpdate(c)
			})
			form := url.Values{
				"bookedAt":  {tt.newBooking(now).In(mx).Format("2006-01-02T15:04")},
				"price":     {"100"},
				"clinicId":  {clinic.UID},
				"patientId": {patient.UID},
				"duration":  {"30"},
			}
			req := httptest.NewRequest(http.MethodPatch, "/appointments/"+apnt.UID, strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			resp, err := app.Test(req)
			if err != nil || resp.StatusCode != fiber.StatusSeeOther {
				t.Fatalf("update expected 303, got status=%d err=%v", resp.StatusCode, err)
			}

			notices := func() int64 {
				n := countNotifications(t, svc, apnt, "appointment_rescheduled")
				return n
			}

			deadline := time.Now().Add(3 * time.Second)
			for tt.wantNotice && notices() == 0 && time.Now().Before(deadline) {
				time.Sleep(20 * time.Millisecond)
			}
			if !tt.wantNotice {
				time.Sleep(300 * time.Millisecond)
			}
			if got := notices() > 0; got != tt.wantNotice {
				t.Errorf("reschedule notice sent = %v, want %v", got, tt.wantNotice)
			}
		})
	}
}

func newFormAppForTests(svc *service, user models.User) *fiber.App {
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		c.Locals("locale", "en-US")
		return c.Next()
	})
	app.Get("/appointments/new", svc.HandleNewPage)
	app.Get("/appointments/:id/open", svc.HandleOpenPage)
	app.Post("/appointments", svc.HandleCreate)
	app.Get("/p/a/:token/confirm", svc.HandlePatientConfirmPage)

	return app
}

func getPage(t *testing.T, app *fiber.App, path string) string {
	t.Helper()

	resp, err := app.Test(httptest.NewRequest(http.MethodGet, path, nil))
	if err != nil || resp.StatusCode != fiber.StatusOK {
		t.Fatalf("GET %s = %+v, %v, want 200", path, resp, err)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}

	return string(body)
}

func TestHandleCreateLinksOnlyTheUsersLivePatientAndClinic(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	insertPatient := func(p models.Patient) models.Patient {
		p.Age, p.Phone = 30, "555"
		dbtest.Insert(t, &svc.DB.Patients, &p)
		return p
	}
	insertClinic := func(c models.Clinic) models.Clinic {
		dbtest.Insert(t, &svc.DB.Clinics, &c)
		return c
	}
	deletedPatient := insertPatient(models.Patient{UserID: user.ID, Name: "Deleted"})
	strangersPatient := insertPatient(models.Patient{UserID: user.ID + 1, Name: "Stranger"})
	wanted := insertPatient(models.Patient{UserID: user.ID, Name: "Wanted"})
	deletedClinic := insertClinic(models.Clinic{UserID: user.ID, Name: "Deleted"})
	strangersClinic := insertClinic(models.Clinic{UserID: user.ID + 1, Name: "Stranger"})
	execSQL(t, svc, "UPDATE patients SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", deletedPatient.ID)
	execSQL(t, svc, "UPDATE clinics SET deleted_at = CURRENT_TIMESTAMP WHERE id = ?", deletedClinic.ID)
	app := newFormAppForTests(svc, user)

	tests := []struct {
		name       string
		clinicUID  string
		patientUID string
		want       string
	}{
		{"deleted patient", clinic.UID, deletedPatient.UID, ""},
		{"another user's patient", clinic.UID, strangersPatient.UID, ""},
		{"blank patient", clinic.UID, "", ""},
		{"deleted clinic", deletedClinic.UID, patient.UID, ""},
		{"another user's clinic", strangersClinic.UID, patient.UID, ""},
		{"blank clinic", "", patient.UID, ""},
		{"live pair", clinic.UID, wanted.UID, fmt.Sprintf("%d/%d/%d", user.ID, clinic.ID, wanted.ID)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			form := url.Values{"bookedAt": {"2030-01-02T10:00"}, "price": {"321"}, "duration": {"30"}, "clinicId": {tt.clinicUID}, "patientId": {tt.patientUID}}
			req := httptest.NewRequest(http.MethodPost, "/appointments", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if _, err := app.Test(req); err != nil {
				t.Fatalf("create: %v", err)
			}

			got := queryString(t, svc, "SELECT COALESCE(GROUP_CONCAT(user_id || '/' || clinic_id || '/' || patient_id), '') FROM appointments")
			if got != tt.want {
				t.Errorf("stored user/clinic/patient = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNewPageStartsWithTheFirstClinicsPrice(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	execSQL(t, svc, "UPDATE clinics SET price = 7700 WHERE id = ?", clinic.ID)

	page := getPage(t, newFormAppForTests(svc, user), "/appointments/new")

	clinics, patients := checkedRadios(page, "clinicId"), checkedRadios(page, "patientId")
	if len(clinics) != 1 || clinics[0] != clinic.UID || len(patients) != 1 || patients[0] != patient.UID {
		t.Errorf("checked clinics %q and patients %q, want %q and %q", clinics, patients, clinic.UID, patient.UID)
	}
	if !strings.Contains(page, `value="77.00"`) {
		t.Error("the price is not the selected clinic's 77.00")
	}
	if strings.Contains(page, "Missing clinic") || strings.Contains(page, "Missing patient") {
		t.Error("a new appointment lists a missing clinic or patient")
	}
}

func TestOpenPageShowsThePreviousAppointmentInLocalTime(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	apnt := seedAppointment(t, svc, user, clinic, patient, "tok_open", time.Date(2026, 12, 16, 20, 17, 0, 0, time.UTC))
	previous := seedAppointment(t, svc, user, clinic, patient, "tok_open_previous", time.Date(2026, 12, 1, 21, 5, 0, 0, time.UTC))
	execSQL(t, svc, "UPDATE appointments SET status = 'done', summary = 'Sprained ankle', notes = 'Rest for a week' WHERE id = ?", previous.ID)

	page := getPage(t, newFormAppForTests(svc, user), "/appointments/"+apnt.UID+"/open")

	for _, want := range []string{"Sprained ankle", "Rest for a week", "2:17 PM", "3:05 PM", `href="/patients/` + patient.UID + `"`} {
		if !strings.Contains(page, want) {
			t.Errorf("open page lacks %q", want)
		}
	}
}

func TestPatientLinkPageShowsLocalTimeAndPlainNames(t *testing.T) {
	tests := []struct {
		name   string
		remove string
		want   []string
	}{
		{"live", "", []string{"Patient", "Clinic"}},
		{"soft deleted", "UPDATE %s SET deleted_at = CURRENT_TIMESTAMP", []string{"Patient", "Clinic"}},
		{"row gone", "DELETE FROM %s", []string{"Missing patient", "Missing clinic"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, user, clinic, patient := newAppointmentServiceForTests(t)
			bookedAt := time.Date(time.Now().Year()+1, 1, 16, 20, 17, 0, 0, time.UTC)
			seedAppointment(t, svc, user, clinic, patient, "tok_public", bookedAt)
			if tt.remove != "" {
				execSQL(t, svc, fmt.Sprintf(tt.remove, "patients"))
				execSQL(t, svc, fmt.Sprintf(tt.remove, "clinics"))
			}

			page := getPage(t, newFormAppForTests(svc, user), "/p/a/tok_public/confirm")

			for _, want := range append(tt.want, "2:17 PM") {
				if !strings.Contains(page, want) {
					t.Errorf("patient page lacks %q", want)
				}
			}
			for _, internal := range []string{"Inactive", "Closed", "8:17 PM"} {
				if strings.Contains(page, internal) {
					t.Errorf("patient page shows %q", internal)
				}
			}
		})
	}
}

func TestNewPageWithoutClinicsOrPatientsListsNone(t *testing.T) {
	svc, user, _, _ := newAppointmentServiceForTests(t)
	execSQL(t, svc, "DELETE FROM clinics")
	execSQL(t, svc, "DELETE FROM patients")

	page := getPage(t, newFormAppForTests(svc, user), "/appointments/new")

	if clinics, patients := checkedRadios(page, "clinicId"), checkedRadios(page, "patientId"); len(clinics) != 0 || len(patients) != 0 {
		t.Errorf("checked clinics %q and patients %q, want none", clinics, patients)
	}
	for _, want := range []string{"No clinics found", "No patients found"} {
		if !strings.Contains(page, want) {
			t.Errorf("new page lacks %q", want)
		}
	}
}

func TestBookingFormRejectsInvalidValues(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	app := newFormAppForTests(svc, user)
	app.Post("/appointments", svc.HandleCreate)
	app.Patch("/appointments/:id", svc.HandleUpdate)
	apnt := seedAppointment(t, svc, user, clinic, patient, "tok_rules", time.Now().Add(time.Hour))
	stored := "SELECT COUNT(*) || '/' || MAX(booked_at) || '/' || MAX(price) || '/' || MAX(duration) FROM appointments"
	before := queryString(t, svc, stored)

	tests := []struct {
		name, field, value, want string
	}{
		{"no date", "bookedAt", "", "Booked at is required"},
		{"malformed date", "bookedAt", "tomorrow", "Booked at is required"},
		{"no duration", "duration", "0", "Duration must be from 1 to 120"},
		{"no price", "price", "", "Price must be from 1 to 100000"},
	}
	for _, tt := range tests {
		for method, path := range map[string]string{http.MethodPost: "/appointments", http.MethodPatch: "/appointments/" + apnt.UID} {
			t.Run(method+" "+tt.name, func(t *testing.T) {
				form := url.Values{"clinicId": {clinic.UID}, "patientId": {patient.UID}, "bookedAt": {"2027-01-04T10:30"}, "duration": {"30"}, "price": {"500"}}
				form.Set(tt.field, tt.value)
				req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				req.Header.Set("HX-Request", "true")
				resp, err := app.Test(req)
				if err != nil {
					t.Fatalf("submit form: %v", err)
				}

				if message, level := servertest.FlashToast(t, resp); message != tt.want || level != "warning" {
					t.Errorf("toast = %q (%s), want %q", message, level, tt.want)
				}
				if after := queryString(t, svc, stored); after != before {
					t.Errorf("appointments = %s, want %s", after, before)
				}
			})
		}
	}
}
