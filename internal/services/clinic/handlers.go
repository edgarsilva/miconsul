package clinic

import (
	"cmp"
	"errors"
	"strings"

	"miconsul/internal/models"
	view "miconsul/internal/views"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"
	"github.com/skudra-go/ant"
)

const (
	QUERY_LIMIT int = 10
)

// HandleIndexPage renders the clinics index page.
// GET: /clinics
func (s *service) HandleIndexPage(c fiber.Ctx) error {
	cu := s.CurrentUser(c)
	clinics, err := s.FindClinicsBySearchTerm(c.Context(), cu, "")
	if err != nil {
		return c.SendStatus(fiber.StatusInternalServerError)
	}

	vc := view.NewCtx(c)
	return view.Render(c, view.ClinicIndexPage(vc, clinics))
}

// HandleNewPage renders the new clinic HTML page
// GET: /clinics/new
func (s *service) HandleNewPage(c fiber.Ctx) error {
	clinic := models.Clinic{}
	vc := view.NewCtx(c)
	return view.Render(c, view.ClinicFormPage(vc, clinic))
}

// HandleEditPage renders the clinic edit page.
// GET: /clinics/:id
func (s *service) HandleEditPage(c fiber.Ctx) error {
	cu := s.CurrentUser(c)
	id := strings.TrimSpace(c.Params("id", ""))
	if id == "" {
		return s.RedirectWithToast(c, "/clinics", "Failed to load clinic without ID", view.LevelError)
	}

	clinic, err := s.TakeClinicByUIDAndUserID(c.Context(), cu.ID, id)
	if errors.Is(err, ErrIDRequired) {
		return s.RedirectWithToast(c, "/clinics", "Failed to load clinic without ID", view.LevelError)
	}
	if errors.Is(err, ant.ErrNotFound) {
		return fiber.ErrNotFound
	}
	if err != nil {
		return s.RedirectWithToast(c, "/clinics", "Failed to load clinic", view.LevelError)
	}

	vc := view.NewCtx(c)
	return view.Render(c, view.ClinicFormPage(vc, clinic))
}

// HandleCreate inserts a new clinic record for the given user
// POST: /clinics
func (s *service) HandleCreate(c fiber.Ctx) error {
	cu := s.CurrentUser(c)
	input := clinicUpsertInput{}
	err := c.Bind().Body(&input)
	if err != nil {
		return s.RedirectWithToast(c, "/clinics/new", "Invalid clinic input", view.LevelError)
	}
	clinic := input.toClinic(0, "", cu.ID)
	if input.hasUnsupportedProfilePic() {
		return s.respondWithClinicToast(c, clinic, unsupportedPicMessage, view.LevelWarning)
	}

	err = s.CreateClinic(c.Context(), &clinic)
	if message := models.ValidationMessage(err); message != "" {
		clinic.SetFieldErrors(err)
		return s.respondWithClinicToast(c, clinic, message, view.LevelWarning)
	}
	if err != nil {
		clinic.UID = ""
		return s.respondWithClinicToast(c, clinic, "Failed to create clinic", view.LevelError)
	}

	clinic.ProfilePic, err = s.attachProfilePic(c.Context(), cu.ID, clinic, input.ProfilePic)
	if err != nil {
		s.LogError(c.Context(), "attach_clinic_profile_pic", err)
		c.Set("HX-Push-Url", "/clinics/"+clinic.UID)
		return s.respondWithClinicToast(c, clinic, uploadFailureMessage(err, uploadFailedMessage), view.LevelWarning)
	}

	return s.respondWithClinicPage(c, clinic)
}

// HandleUpdate updates a clinic record for the CurrentUser
// PATCH: /clinics/:id
func (s *service) HandleUpdate(c fiber.Ctx) error {
	cu := s.CurrentUser(c)
	clinicID := cmp.Or(c.Params("id", ""), c.FormValue("id", ""))
	if clinicID == "" {
		return s.RedirectWithToast(c, "/clinics", "Can't update without an id", view.LevelError)
	}

	clinic, err := s.TakeClinicByUIDAndUserID(c.Context(), cu.ID, clinicID)
	if errors.Is(err, ErrIDRequired) {
		return s.RedirectWithToast(c, "/clinics", "Can't update without an id", view.LevelError)
	}
	if errors.Is(err, ant.ErrNotFound) {
		return fiber.ErrNotFound
	}
	if err != nil {
		return s.RedirectWithToast(c, "/clinics", "Failed to load clinic", view.LevelError)
	}

	input := clinicUpsertInput{}
	err = c.Bind().Body(&input)
	if err != nil {
		return s.RedirectWithToast(c, "/clinics/"+clinicID, "Invalid clinic input", view.LevelError)
	}

	profilePic := clinic.ProfilePic
	clinic = input.toClinic(clinic.ID, clinic.UID, clinic.UserID)
	clinic.ProfilePic = profilePic
	if input.hasUnsupportedProfilePic() {
		return s.respondWithClinicToast(c, clinic, unsupportedPicMessage, view.LevelWarning)
	}

	err = s.UpdateClinicByID(c.Context(), cu.ID, clinicID, clinic)
	if message := models.ValidationMessage(err); message != "" {
		clinic.SetFieldErrors(err)
		return s.respondWithClinicToast(c, clinic, message, view.LevelWarning)
	}
	if errors.Is(err, ant.ErrNotFound) {
		return s.RedirectWithToast(c, "/clinics", "Clinic does not exist", view.LevelWarning)
	}
	if err != nil {
		return s.RedirectWithToast(c, "/clinics", "Failed to update clinic", view.LevelError)
	}

	clinic.ProfilePic, err = s.attachProfilePic(c.Context(), cu.ID, clinic, input.ProfilePic)
	if err != nil {
		s.LogError(c.Context(), "attach_clinic_profile_pic", err)
		c.Set("HX-Push-Url", "/clinics/"+clinic.UID)
		return s.respondWithClinicToast(c, clinic, uploadFailureMessage(err, uploadFailedMessage), view.LevelWarning)
	}

	return s.respondWithClinicPage(c, clinic)
}

// HandleDelete deletes a clinic record from the DB
// DELETE: /clinics/:id
func (s *service) HandleDelete(c fiber.Ctx) error {
	cu := s.CurrentUser(c)
	clinicID := strings.TrimSpace(c.Params("id", ""))
	if clinicID == "" {
		return s.RedirectWithToast(c, "/clinics", "Can't delete without an id", view.LevelError)
	}

	_, err := s.TakeClinicByUIDAndUserID(c.Context(), cu.ID, clinicID)
	if errors.Is(err, ErrIDRequired) {
		return s.RedirectWithToast(c, "/clinics", "Can't delete without an id", view.LevelError)
	}
	if errors.Is(err, ant.ErrNotFound) {
		return fiber.ErrNotFound
	}
	if err != nil {
		return s.RedirectWithToast(c, "/clinics", "Failed to load clinic", view.LevelError)
	}

	err = s.DeleteClinicByID(c.Context(), cu.ID, clinicID)
	if err != nil {
		return s.RedirectWithToast(c, "/clinics", "Failed to delete clinic", view.LevelError)
	}

	return s.RedirectWithToast(c, "/clinics", "Clinic deleted", view.LevelSuccess)
}

// HandleIndexSearch searches clinics and returns an HTML fragment to be
// replacesd in the HTMX active search
// GET: /clinics/search
func (s *service) HandleIndexSearch(c fiber.Ctx) error {
	searchTerm := strings.TrimSpace(c.Query("searchTerm", ""))
	if models.SearchTermTooShort(searchTerm) {
		return view.Render(c, view.CmpSearchTooShortToast())
	}

	cu := s.CurrentUser(c)
	clinics, err := s.FindClinicsBySearchTerm(c.Context(), cu, searchTerm)
	if err != nil {
		c.Status(fiber.StatusInternalServerError)
		return view.Render(c, view.CmpSearchFailedToast())
	}

	vc := view.NewCtx(c)
	return view.Render(c, view.ClinicList(vc, clinics))
}

func (s *service) respondWithClinicToast(c fiber.Ctx, clinic models.Clinic, message string, level view.Level) error {
	vc := view.NewCtx(c)
	return view.Render(c, templ.Join(
		view.ClinicProfileSection(vc, clinic),
		view.CmpToastPartial(message, "", level),
	))
}

func (s *service) respondWithClinicPage(c fiber.Ctx, clinic models.Clinic) error {
	c.Set("HX-Push-Url", "/clinics/"+clinic.UID)
	vc := view.NewCtx(c)
	return view.Render(c, view.ClinicProfileSection(vc, clinic))
}
