// Package user provides handlers and services for managing users.
package user

import (
	"errors"
	"strings"
	"time"

	"miconsul/internal/lib/objstore"
	"miconsul/internal/models"
	"miconsul/internal/services/auth"
	view "miconsul/internal/views"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/log"
	"github.com/skudra-go/ant"
)

const (
	localeCookieTTL  = 365 * 24 * time.Hour
	recentUsersLimit = 10

	emailTakenMessage      = "Email is already in use"
	profileNotSavedMessage = "Could not save your profile, please try again"
)

// HandleIndexPage renders the admin users index page.
// GET: /admin/users
func (s *service) HandleIndexPage(c fiber.Ctx) error {
	ctx, span := s.Trace(c.Context(), "user/handlers:HandleIndexPage")
	defer span.End()

	users, err := s.FindRecentUsers(ctx, recentUsersLimit)
	if err != nil {
		return c.SendStatus(fiber.StatusInternalServerError)
	}

	vc := view.NewCtx(c)
	return view.Render(c, view.UserIndexPage(vc, users))
}

// HandleIndexSearch renders the admin users list filtered by the search term.
// GET: /admin/users/search
func (s *service) HandleIndexSearch(c fiber.Ctx) error {
	term := strings.TrimSpace(c.Query("searchTerm", ""))
	if models.SearchTermTooShort(term) {
		return view.Render(c, view.CmpSearchTooShortToast())
	}

	var users []models.User
	var err error
	if term == "" {
		users, err = s.FindRecentUsers(c.Context(), recentUsersLimit)
	} else {
		users, err = s.FindUsersBySearchTerm(c.Context(), term, recentUsersLimit)
	}
	if err != nil {
		c.Status(fiber.StatusInternalServerError)
		return view.Render(c, view.CmpSearchFailedToast())
	}

	vc := view.NewCtx(c)
	return view.Render(c, view.UserList(vc, users))
}

// HandleEditPage renders the user edit page for admins.
// GET: /admin/users/:id
func (s *service) HandleEditPage(c fiber.Ctx) error {
	userID := c.Params("id", "")
	if userID == "" {
		return s.Redirect(c, "/")
	}
	user, err := s.TakeUserByUID(c.Context(), userID)
	if errors.Is(err, ErrIDRequired) || errors.Is(err, ant.ErrNotFound) {
		return s.RedirectWithToast(c, "/admin/users", "User does not exist", view.LevelWarning)
	}
	if err != nil {
		return s.RedirectWithToast(c, "/admin/users", "Failed to load user", view.LevelError)
	}

	vc := view.NewCtx(c)
	return view.Render(c, view.UserFormPage(vc, user))
}

// HandleProfilePage renders the current user's profile page.
// GET: /profile
func (s *service) HandleProfilePage(c fiber.Ctx) error {
	cu := s.CurrentUser(c)
	user, err := s.TakeUserByUID(c.Context(), cu.UID)
	if errors.Is(err, ant.ErrNotFound) {
		return s.RedirectWithToast(c, "/profile", "User does not exist", view.LevelWarning)
	}

	vc := view.NewCtx(c)
	return view.Render(c, view.UserFormPage(vc, user))
}

// HandleUpdateProfile updates the current user's profile data. A new locale
// is also saved to the locale cookie, and HTMX requests reload the page so
// the whole layout switches language.
func (s *service) HandleUpdateProfile(c fiber.Ctx) error {
	cu := s.CurrentUser(c)

	input := userProfileUpdateInput{}
	err := c.Bind().Body(&input)
	if err != nil {
		return s.RedirectWithToast(c, "/profile", "Invalid profile input", view.LevelError)
	}

	userUpds := input.toUserProfileUpdates()
	err = normalizeUserWriteInput(&userUpds)
	if errors.Is(err, ErrInvalidUser) {
		blank := userWithUpdates(cu, userUpds)
		blank.SetFieldError("name", "Name can't be blank")
		return s.respondWithUserToast(c, blank, "Name can't be blank", view.LevelWarning)
	}
	if err != nil {
		return s.RedirectWithToast(c, "/profile", "Failed to update profile", view.LevelError)
	}

	if input.hasUnsupportedProfilePic() {
		return s.respondWithUserToast(c, userWithUpdates(cu, userUpds), unsupportedPicMessage, view.LevelWarning)
	}

	updatedUser, err := s.UpdateUserProfileByUID(c.Context(), cu.UID, userUpds)
	if errors.Is(err, ErrIDRequired) || errors.Is(err, ant.ErrNotFound) {
		return s.RedirectWithToast(c, "/profile", "User does not exist", view.LevelWarning)
	}
	if err != nil {
		s.LogError(c.Context(), "update_user_profile", err)
		return s.respondWithUserToast(c, userWithUpdates(cu, userUpds), profileNotSavedMessage, view.LevelError)
	}

	toast := view.CmpToastPartial("Profile updated", "", view.LevelSuccess)

	updatedUser.ProfilePic, err = s.attachProfilePic(c.Context(), updatedUser, input.ProfilePic)
	if err != nil {
		s.LogError(c.Context(), "attach_user_profile_pic", err)
		toast = view.CmpToastPartial(uploadFailureMessage(err, uploadFailedMessage), "", view.LevelWarning)
	}

	if err := auth.RefreshSessionUser(c, s, updatedUser); err != nil {
		log.Warn("refresh signed-in user after profile update:", err)
	}

	if locale := userUpds.Locale; locale != "" && locale != s.CurrentLocale(c) {
		c.Cookie(s.NewCookie("locale", locale, localeCookieTTL))
		c.Set("HX-Refresh", "true")
	}

	vc := view.NewCtx(c)
	return view.Render(c, templ.Join(
		view.UserProfileSection(vc, updatedUser),
		view.CmpNavbarAvatarPartial(updatedUser),
		toast,
	))
}

// HandleProfilePicPreview stores and renders a temporary profile picture preview.
// POST: /profile/avatar/preview
func (s *service) HandleProfilePicPreview(c fiber.Ctx) error {
	cu := s.CurrentUser(c)

	user, err := s.TakeUserByUID(c.Context(), cu.UID)
	if err != nil {
		return s.RedirectWithToast(c, "/profile", "User does not exist", view.LevelError)
	}

	input := userProfilePicPreviewInput{}
	err = c.Bind().Body(&input)
	if err != nil {
		return s.RedirectWithToast(c, "/profile", "Invalid profile picture input", view.LevelError)
	}

	if input.ProfilePic == nil {
		return s.RedirectWithToast(c, "/profile", "Failed to display profile picture", view.LevelError)
	}

	if input.hasUnsupportedProfilePic() {
		return s.RedirectWithToast(c, "/profile", unsupportedPicMessage, view.LevelWarning)
	}

	previewPath, err := putProfilePicPreview(c.Context(), s.ObjectStore, user, input.ProfilePic)
	if err != nil {
		return s.RedirectWithToast(c, "/profile", "Failed to display profile picture", view.LevelError)
	}

	user.ProfilePic = previewPath
	vc := view.NewCtx(c)
	return view.Render(c, view.UserAvatar(vc, user))
}

// HandleShowProfilePicPreview serves the current user's avatar preview file.
// GET: /profile/avatar/preview
func (s *service) HandleShowProfilePicPreview(c fiber.Ctx) error {
	cu := s.CurrentUser(c)

	obj, err := s.ObjectStore.Get(c.Context(), previewKey(cu.UID))
	if errors.Is(err, objstore.ErrNotFound) || errors.Is(err, objstore.ErrInvalidKey) {
		return c.SendStatus(fiber.StatusNotFound)
	}
	if err != nil {
		return c.SendStatus(fiber.StatusInternalServerError)
	}

	return s.SendObject(c, obj)
}

// HandleRemoveProfilePic removes the current user's profile picture.
// PATCH: /profile/removepic
func (s *service) HandleRemoveProfilePic(c fiber.Ctx) error {
	cu := s.CurrentUser(c)

	_, err := s.RemoveProfilePicByUID(c.Context(), cu.UID)
	if errors.Is(err, ErrIDRequired) || errors.Is(err, ant.ErrNotFound) {
		return s.RedirectWithToast(c, "/profile", "User does not exist", view.LevelWarning)
	}
	if err != nil {
		return s.RedirectWithToast(c, "/profile", "Failed to remove profile picture", view.LevelError)
	}

	s.deleteProfilePicPreview(c.Context(), cu.UID)

	cu.ProfilePic = ""
	if err := auth.RefreshSessionUser(c, s, cu); err != nil {
		log.Warn("refresh signed-in user after profile picture removal:", err)
	}

	return s.RedirectWithToast(c, "/profile", "Profile picture removed", view.LevelSuccess)
}

// HandleAdminRemoveProfilePic removes a user's profile picture as admin.
// PATCH: /admin/users/:id/removepic
func (s *service) HandleAdminRemoveProfilePic(c fiber.Ctx) error {
	userID := c.Params("id", "")

	updatedUser, err := s.RemoveProfilePicByUID(c.Context(), userID)
	if errors.Is(err, ErrIDRequired) || errors.Is(err, ant.ErrNotFound) {
		return s.RedirectWithToast(c, "/admin/users", "User does not exist", view.LevelWarning)
	}
	if err != nil {
		return s.RedirectWithToast(c, "/admin/users", "Failed to remove profile picture", view.LevelError)
	}

	s.deleteProfilePicPreview(c.Context(), updatedUser.UID)

	vc := view.NewCtx(c)
	return view.Render(c, templ.Join(
		view.UserAvatar(vc, updatedUser),
		view.CmpToastPartial("Profile picture removed", "", view.LevelSuccess),
	))
}

// HandleAdminUpdateUser updates another user's name, email and phone as admin.
// PATCH: /admin/users/:id
func (s *service) HandleAdminUpdateUser(c fiber.Ctx) error {
	userID := c.Params("id", "")

	input := adminUserUpdateInput{}
	err := c.Bind().Body(&input)
	if err != nil {
		return s.RedirectWithToast(c, "/admin/users/"+userID, "Invalid user input", view.LevelError)
	}

	userUpds := input.toUserUpdates()
	updatedUser, err := s.UpdateUserProfileByUID(c.Context(), userID, userUpds)
	if errors.Is(err, ErrInvalidUser) || errors.Is(err, ErrEmailTaken) {
		target, takeErr := s.TakeUserByUID(c.Context(), userID)
		if takeErr != nil {
			return s.RedirectWithToast(c, "/admin/users", "User does not exist", view.LevelWarning)
		}
		field, message := "name", "Name can't be blank"
		if errors.Is(err, ErrEmailTaken) {
			field, message = "email", emailTakenMessage
		}
		rejected := userWithUpdates(target, userUpds)
		rejected.SetFieldError(field, message)
		return s.respondWithUserToast(c, rejected, message, view.LevelWarning)
	}
	if errors.Is(err, ErrIDRequired) || errors.Is(err, ant.ErrNotFound) {
		return s.RedirectWithToast(c, "/admin/users", "User does not exist", view.LevelWarning)
	}
	if err != nil {
		s.LogError(c.Context(), "admin_update_user", err)
		return s.RedirectWithToast(c, "/admin/users/"+userID, "Failed to update user", view.LevelError)
	}

	vc := view.NewCtx(c)
	return view.Render(c, templ.Join(
		view.UserProfileSection(vc, updatedUser),
		view.CmpToastPartial("User updated", "", view.LevelSuccess),
	))
}

func (s *service) respondWithUserToast(c fiber.Ctx, user models.User, message string, level view.Level) error {
	vc := view.NewCtx(c)
	return view.Render(c, templ.Join(
		view.UserProfileSection(vc, user),
		view.CmpToastPartial(message, "", level),
	))
}

func userWithUpdates(user, updates models.User) models.User {
	user.Name = updates.Name
	user.Phone = updates.Phone
	if updates.Email != "" {
		user.Email = updates.Email
	}
	if updates.Locale != "" {
		user.Locale = updates.Locale
	}

	return user
}
