package patient

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"miconsul/internal/database/dbtest"
	"miconsul/internal/models"
	"miconsul/internal/server/servertest"

	"github.com/gofiber/fiber/v3"
	"github.com/skudra-go/ant"
)

func TestPatientHandlersFlows(t *testing.T) {
	svc, user := newPatientServiceForTests(t)

	seed := models.Patient{UserID: user.ID, Name: "Alpha", Age: 30, Phone: "111", Email: "alpha@example.com"}
	if err := svc.CreatePatient(t.Context(), &seed); err != nil {
		t.Fatalf("seed patient: %v", err)
	}

	app := fiber.New()
	app.Get("/patients/search", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandleIndexSearch(c)
	})
	app.Get("/patients", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandleIndexPage(c)
	})
	app.Get("/patients/:id", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandleEditPage(c)
	})
	app.Post("/patients", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandleCreate(c)
	})
	app.Post("/patients/:id/patch", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandleUpdate(c)
	})
	app.Post("/patients/:id/removepic", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandleRemovePic(c)
	})
	app.Delete("/patients/:id", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandleDelete(c)
	})

	resp1, err := app.Test(httptest.NewRequest(http.MethodGet, "/patients", nil))
	if err != nil || resp1.StatusCode != fiber.StatusOK {
		t.Fatalf("index page expected 200, got status=%d err=%v", resp1.StatusCode, err)
	}

	resp2, err := app.Test(httptest.NewRequest(http.MethodGet, "/patients/"+seed.UID, nil))
	if err != nil || resp2.StatusCode != fiber.StatusOK {
		t.Fatalf("patient form page expected 200, got status=%d err=%v", resp2.StatusCode, err)
	}

	createForm := url.Values{
		"name":  {"Created Patient"},
		"email": {"created@example.com"},
		"phone": {"999"},
		"age":   {"22"},
	}
	req3 := httptest.NewRequest(http.MethodPost, "/patients", strings.NewReader(createForm.Encode()))
	req3.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp3, err := app.Test(req3)
	if err != nil || resp3.StatusCode != fiber.StatusOK {
		t.Fatalf("create patient expected 200, got status=%d err=%v", resp3.StatusCode, err)
	}
	if got := resp3.Header.Get("HX-Push-Url"); !strings.HasPrefix(got, "/patients/") {
		t.Fatalf("create patient HX-Push-Url = %q, want /patients/<uid>", got)
	}

	updateForm := url.Values{
		"name":  {"Alpha Updated"},
		"email": {"updated@example.com"},
		"phone": {"444"},
		"age":   {"31"},
	}
	req4 := httptest.NewRequest(http.MethodPost, "/patients/"+seed.UID+"/patch", strings.NewReader(updateForm.Encode()))
	req4.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req4.Header.Set("HX-Request", "true")
	resp4, err := app.Test(req4)
	if err != nil || resp4.StatusCode != fiber.StatusNoContent {
		t.Fatalf("update patient expected 204 for htmx, got status=%d err=%v", resp4.StatusCode, err)
	}

	req5 := httptest.NewRequest(http.MethodPost, "/patients/"+seed.UID+"/removepic", nil)
	req5.Header.Set("HX-Request", "true")
	resp5, err := app.Test(req5)
	if err != nil || resp5.StatusCode != fiber.StatusOK {
		t.Fatalf("remove pic expected 200 for htmx, got status=%d err=%v", resp5.StatusCode, err)
	}

	for _, want := range []struct{ message, level string }{
		{"Patient deleted", "success"},
		{"Patient does not exist", "warning"},
	} {
		req := httptest.NewRequest(http.MethodDelete, "/patients/"+seed.UID, nil)
		req.Header.Set("HX-Request", "true")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("delete patient: %v", err)
		}
		if resp.StatusCode != fiber.StatusNoContent || resp.Header.Get("HX-Redirect") != "/patients" {
			t.Fatalf("delete patient: got status %d and HX-Redirect %q, want 204 and /patients",
				resp.StatusCode, resp.Header.Get("HX-Redirect"))
		}
		if msg, level := servertest.FlashToast(t, resp); msg != want.message || level != want.level {
			t.Fatalf("delete toast = %q (%s), want %q (%s)", msg, level, want.message, want.level)
		}
	}

	stored, err := svc.DB.Patients.WithDeleted().Where(ant.Eq(&models.Patients.UID, seed.UID)).First(t.Context())
	if err != nil {
		t.Fatalf("read deleted patient: %v", err)
	}
	if !stored.DeletedAt.Valid {
		t.Fatal("expected the stored patient to have a deletion timestamp")
	}

	resp8, err := app.Test(httptest.NewRequest(http.MethodGet, "/patients/search?searchTerm=", nil))
	if err != nil || resp8.StatusCode != fiber.StatusOK {
		t.Fatalf("index search expected 200, got status=%d err=%v", resp8.StatusCode, err)
	}
}

func TestDeletePatientMissingIDGuardRoute(t *testing.T) {
	svc, user := newPatientServiceForTests(t)

	app := fiber.New()
	app.Post("/patients/delete", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandleDelete(c)
	})

	resp, err := app.Test(httptest.NewRequest(http.MethodPost, "/patients/delete", nil))
	if err != nil || resp.StatusCode != fiber.StatusSeeOther {
		t.Fatalf("missing id delete guard expected 303 redirect, got status=%d err=%v", resp.StatusCode, err)
	}
}

func TestTakePatientByIDNotFound(t *testing.T) {
	svc, user := newPatientServiceForTests(t)

	_, err := svc.TakePatientByUIDAndUserID(t.Context(), user.ID, "missing")
	if err == nil || !errors.Is(err, ant.ErrNotFound) {
		t.Fatalf("expected ant not found for missing patient, got %v", err)
	}
}

func TestPatientHTMXResponsesAreFragments(t *testing.T) {
	svc, user := newPatientServiceForTests(t)
	seed := models.Patient{UserID: user.ID, Name: "Seed", Age: 30, Phone: "555", Email: "seed@example.com", ProfilePic: "seed.png"}
	if err := svc.CreatePatient(t.Context(), &seed); err != nil {
		t.Fatalf("create patient: %v", err)
	}

	app := fiber.New()
	app.Post("/patients", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandleCreate(c)
	})
	app.Patch("/patients/:id/removepic", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandleRemovePic(c)
	})

	form := url.Values{"name": {"Created Patient"}, "email": {"created@example.com"}, "phone": {"999"}, "age": {"22"}}
	tests := []struct {
		name      string
		req       *http.Request
		wantID    string
		wantToast string
	}{
		{"create returns the profile section and a toast", httptest.NewRequest(http.MethodPost, "/patients", strings.NewReader(form.Encode())), `id="patient_profile_cont"`, "New patient created"},
		{"remove picture returns the avatar", httptest.NewRequest(http.MethodPatch, "/patients/"+seed.UID+"/removepic", nil), `id="avatar_pic"`, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			tt.req.Header.Set("HX-Request", "true")
			resp, err := app.Test(tt.req)
			if err != nil || resp.StatusCode != fiber.StatusOK {
				t.Fatalf("expected 200, got status=%d err=%v", resp.StatusCode, err)
			}
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}
			html := string(body)
			if strings.Contains(html, "<html") || strings.Contains(html, `id="toast_region"`) {
				t.Errorf("response is a full page, want a fragment")
			}
			if !strings.Contains(html, tt.wantID) {
				t.Errorf("response missing %s", tt.wantID)
			}
			if tt.wantToast != "" && (!strings.Contains(html, `<hx-partial hx-target="#toast_region"`) || !strings.Contains(html, tt.wantToast)) {
				t.Errorf("response missing the %q toast partial", tt.wantToast)
			}
		})
	}
}

func TestHandleRemovePicKeepsTheAsset(t *testing.T) {
	svc, user := newPatientServiceForTests(t)
	useDiskStore(t, svc, t.TempDir())

	seed := models.Patient{UserID: user.ID, Name: "Pic Owner", Age: 30, Phone: "123"}
	if err := svc.CreatePatient(t.Context(), &seed); err != nil {
		t.Fatalf("create patient: %v", err)
	}

	asset, err := seed.NewProfilePicAsset(".png")
	if err != nil {
		t.Fatalf("new asset: %v", err)
	}
	asset.ContentType = "image/png"
	if err := svc.ObjectStore.Put(t.Context(), asset.Key, strings.NewReader("img"), 3, "image/png"); err != nil {
		t.Fatalf("write picture: %v", err)
	}
	dbtest.Insert(t, &svc.DB.Assets, &asset)
	p := models.Patients
	if _, err := svc.DB.Patients.Where(ant.Eq(&p.UID, seed.UID)).Update(t.Context(), ant.Set(&p.ProfilePic, asset.URL())); err != nil {
		t.Fatalf("attach picture: %v", err)
	}

	app := fiber.New()
	app.Patch("/patients/:id/removepic", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandleRemovePic(c)
	})

	req := httptest.NewRequest(http.MethodPatch, "/patients/"+seed.UID+"/removepic", nil)
	req.Header.Set("HX-Request", "true")
	resp, err := app.Test(req)
	if err != nil || resp.StatusCode != fiber.StatusOK {
		t.Fatalf("remove picture: status=%d err=%v", resp.StatusCode, err)
	}

	obj, err := svc.ObjectStore.Get(t.Context(), asset.Key)
	if err != nil {
		t.Fatalf("picture file was removed: %v", err)
	}
	_ = obj.Body.Close()

	count, err := svc.DB.Assets.Where(ant.Eq(&models.Assets.Key, asset.Key)).Count(t.Context())
	if err != nil || count != 1 {
		t.Errorf("want the asset row kept, got %d err=%v", count, err)
	}
	saved, err := svc.TakePatientByUIDAndUserID(t.Context(), user.ID, seed.UID)
	if err != nil {
		t.Fatalf("reload patient: %v", err)
	}
	if saved.ProfilePic != "" {
		t.Errorf("ProfilePic = %q, want removed", saved.ProfilePic)
	}
}
