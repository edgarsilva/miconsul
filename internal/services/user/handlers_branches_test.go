package user

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"miconsul/internal/database/dbtest"
	"miconsul/internal/lib/objstore"
	"miconsul/internal/lib/objstore/objstoretest"
	"miconsul/internal/models"
	"miconsul/internal/server/servertest"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/log"
	"github.com/skudra-go/ant"
)

func TestUserHandlerBranches(t *testing.T) {
	svc, currentUser := newUserServiceForTests(t)

	app := fiber.New()
	app.Get("/admin/users/:id", func(c fiber.Ctx) error {
		return svc.HandleEditPage(c)
	})
	app.Post("/profile", func(c fiber.Ctx) error {
		c.Locals("current_user", currentUser)
		return svc.HandleUpdateProfile(c)
	})
	app.Get("/api/users", func(c fiber.Ctx) error {
		return svc.HandleAPIUsers(c)
	})

	resp1, err := app.Test(httptest.NewRequest(http.MethodGet, "/admin/users/%20", nil))
	if err != nil || resp1.StatusCode != fiber.StatusSeeOther {
		t.Fatalf("edit page blank id expected 303, got status=%d err=%v", resp1.StatusCode, err)
	}

	badJSON := httptest.NewRequest(http.MethodPost, "/profile", strings.NewReader("{"))
	badJSON.Header.Set("Content-Type", "application/json")
	badJSON.Header.Set("HX-Request", "true")
	resp2, err := app.Test(badJSON)
	if err != nil || resp2.StatusCode != fiber.StatusNoContent {
		t.Fatalf("profile invalid body expected 204 for htmx redirect, got status=%d err=%v", resp2.StatusCode, err)
	}
	if got := resp2.Header.Get("HX-Redirect"); got == "" {
		t.Fatalf("expected HX-Redirect header for htmx profile error")
	}

	resp3, err := app.Test(httptest.NewRequest(http.MethodGet, "/api/users", nil))
	if err != nil || resp3.StatusCode != fiber.StatusOK {
		t.Fatalf("api users expected 200, got status=%d err=%v", resp3.StatusCode, err)
	}
}

func TestHandleEditPageSuccess(t *testing.T) {
	svc, currentUser := newUserServiceForTests(t)

	admin := models.User{Email: "admin@example.com", Password: "hash", Role: models.UserRoleAdmin}
	dbtest.Insert(t, &svc.DB.Users, &admin)

	app := fiber.New()
	app.Get("/admin/users/:id", func(c fiber.Ctx) error {
		return svc.HandleEditPage(c)
	})

	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/admin/users/"+currentUser.UID, nil))
	if err != nil || resp.StatusCode != fiber.StatusOK {
		t.Fatalf("edit page existing user expected 200, got status=%d err=%v", resp.StatusCode, err)
	}
}

func TestHandleShowProfilePicPreview(t *testing.T) {
	svc, currentUser := newUserServiceForTests(t)

	app := fiber.New()
	app.Get("/profile/avatar/preview", func(c fiber.Ctx) error {
		c.Locals("current_user", currentUser)
		return svc.HandleShowProfilePicPreview(c)
	})

	missing, err := app.Test(httptest.NewRequest(http.MethodGet, "/profile/avatar/preview", nil))
	if err != nil || missing.StatusCode != fiber.StatusNotFound {
		t.Fatalf("missing preview expected 404, got status=%d err=%v", missing.StatusCode, err)
	}

	putTestObject(t, svc, previewKey(currentUser.UID), "\x89PNG\r\n\x1a\n")

	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/profile/avatar/preview", nil))
	if err != nil || resp.StatusCode != fiber.StatusOK {
		t.Fatalf("self preview pic expected 200, got status=%d err=%v", resp.StatusCode, err)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "image/png" {
		t.Errorf("Content-Type = %q, want image/png for a picture stored without an extension", ct)
	}
}

func TestHandleAPIUsersOmitsSecrets(t *testing.T) {
	svc, currentUser := newUserServiceForTests(t)
	currentUser.ResetToken = "reset-token-secret"
	currentUser.ConfirmEmailToken = "confirm-token-secret"
	u := models.Users
	if _, err := svc.DB.Users.Where(ant.Eq(&u.ID, currentUser.ID)).Update(t.Context(), ant.Set(&u.ResetToken, currentUser.ResetToken), ant.Set(&u.ConfirmEmailToken, currentUser.ConfirmEmailToken)); err != nil {
		t.Fatalf("save user tokens: %v", err)
	}

	app := fiber.New()
	app.Get("/api/users", svc.HandleAPIUsers)

	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/api/users", nil))
	if err != nil || resp.StatusCode != fiber.StatusOK {
		t.Fatalf("api users expected 200, got status=%d err=%v", resp.StatusCode, err)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if !strings.Contains(string(body), currentUser.UID) {
		t.Fatalf("expected user %s in response: %s", currentUser.UID, body)
	}
	for _, leak := range []string{"hash", "reset-token-secret", "confirm-token-secret", `"ID"`} {
		if strings.Contains(string(body), leak) {
			t.Errorf("response leaks %q: %s", leak, body)
		}
	}
}

func TestHandleUpdateProfileLocale(t *testing.T) {
	tests := []struct {
		name          string
		current       string
		posted        string
		wantSaved     string
		wantCookie    bool
		wantRefreshed bool
	}{
		{"new locale saves the cookie and reloads", "es-MX", "en-US", "en-US", true, true},
		{"current locale is saved without a cookie", "es-MX", "es-MX", "es-MX", false, false},
		{"unknown locale is ignored", "es-MX", "fr-CA", "", false, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, currentUser := newUserServiceForTests(t)

			app := fiber.New()
			app.Post("/profile", func(c fiber.Ctx) error {
				c.Locals("current_user", currentUser)
				c.Locals("locale", tt.current)
				return svc.HandleUpdateProfile(c)
			})

			form := url.Values{"name": {"Seed User"}, "email": {currentUser.Email}, "phone": {"5551234567"}, "locale": {tt.posted}}
			req := httptest.NewRequest(http.MethodPost, "/profile", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("HX-Request", "true")
			resp, err := app.Test(req)
			if err != nil || resp.StatusCode != fiber.StatusOK {
				t.Fatalf("profile update expected 200, got status=%d err=%v", resp.StatusCode, err)
			}

			gotCookie := false
			for _, ck := range resp.Cookies() {
				if ck.Name == "locale" && ck.Value == tt.posted {
					gotCookie = true
				}
			}
			if gotCookie != tt.wantCookie {
				t.Errorf("locale cookie set = %v, want %v", gotCookie, tt.wantCookie)
			}
			if got := resp.Header.Get("HX-Refresh") == "true"; got != tt.wantRefreshed {
				t.Errorf("HX-Refresh = %v, want %v", got, tt.wantRefreshed)
			}

			saved, err := svc.TakeUserByUID(context.Background(), currentUser.UID)
			if err != nil {
				t.Fatalf("load user: %v", err)
			}
			if saved.Locale != tt.wantSaved {
				t.Errorf("saved locale = %q, want %q", saved.Locale, tt.wantSaved)
			}
		})
	}
}

func TestHandleAdminUpdateUser(t *testing.T) {
	svc, target := newUserServiceForTests(t)

	admin := models.User{Email: "admin@example.com", Password: "hash", Name: "Admin", Phone: "5550000000", Role: models.UserRoleAdmin}
	dbtest.Insert(t, &svc.DB.Users, &admin)

	app := fiber.New()
	app.Patch("/admin/users/:id", func(c fiber.Ctx) error {
		c.Locals("current_user", admin)
		return svc.HandleAdminUpdateUser(c)
	})

	form := url.Values{
		"id":     {admin.UID},
		"name":   {"Updated Name"},
		"email":  {"Updated@Example.com"},
		"phone":  {"5559876543"},
		"locale": {"en-US"},
	}
	req := httptest.NewRequest(http.MethodPatch, "/admin/users/"+target.UID, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	resp, err := app.Test(req)
	if err != nil || resp.StatusCode != fiber.StatusOK {
		t.Fatalf("admin update expected 200, got status=%d err=%v", resp.StatusCode, err)
	}

	for _, ck := range resp.Cookies() {
		if ck.Name == "locale" {
			t.Errorf("admin update set a locale cookie: %q", ck.Value)
		}
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if html := string(body); strings.Contains(html, "<html") || !strings.Contains(html, `id="user_profile_cont"`) || !strings.Contains(html, "User updated") {
		t.Errorf("admin update body = full page or missing section/toast")
	}

	saved, err := svc.TakeUserByUID(context.Background(), target.UID)
	if err != nil {
		t.Fatalf("load target: %v", err)
	}
	if saved.Name != "Updated Name" || saved.Email != "updated@example.com" || saved.Phone != "5559876543" {
		t.Errorf("target = %q %q %q, want the posted name, email and phone", saved.Name, saved.Email, saved.Phone)
	}
	if saved.Locale != target.Locale {
		t.Errorf("target locale = %q, want unchanged %q", saved.Locale, target.Locale)
	}

	adminAfter, err := svc.TakeUserByUID(context.Background(), admin.UID)
	if err != nil {
		t.Fatalf("load admin: %v", err)
	}
	if adminAfter.Name != admin.Name || adminAfter.Email != admin.Email || adminAfter.Phone != admin.Phone {
		t.Errorf("admin changed to %q %q %q", adminAfter.Name, adminAfter.Email, adminAfter.Phone)
	}
}

func TestHandleEditPageFormTarget(t *testing.T) {
	svc, target := newUserServiceForTests(t)

	admin := models.User{Email: "admin@example.com", Password: "hash", Role: models.UserRoleAdmin}
	dbtest.Insert(t, &svc.DB.Users, &admin)

	tests := []struct {
		name          string
		uid           string
		wantPath      string
		wantOwnFields bool
	}{
		{"admin editing another user saves to the admin route", target.UID, "/admin/users/" + target.UID, false},
		{"admin editing themselves saves to their profile", admin.UID, "/profile", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := fiber.New()
			app.Get("/admin/users/:id", func(c fiber.Ctx) error {
				c.Locals("current_user", admin)
				return svc.HandleEditPage(c)
			})

			resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/admin/users/"+tt.uid, nil))
			if err != nil || resp.StatusCode != fiber.StatusOK {
				t.Fatalf("edit page expected 200, got status=%d err=%v", resp.StatusCode, err)
			}
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("read body: %v", err)
			}
			html := string(body)

			if want := `hx-patch="` + tt.wantPath + `"`; !strings.Contains(html, want) {
				t.Errorf("form missing %s", want)
			}
			if got := strings.Contains(html, `name="locale"`); got != tt.wantOwnFields {
				t.Errorf("locale select shown = %v, want %v", got, tt.wantOwnFields)
			}
			if got := strings.Contains(html, `name="profilePic"`); got != tt.wantOwnFields {
				t.Errorf("picture upload shown = %v, want %v", got, tt.wantOwnFields)
			}
			if got := strings.Contains(html, `name="email"`); got == tt.wantOwnFields {
				t.Errorf("editable email shown = %v, want %v", got, !tt.wantOwnFields)
			}
		})
	}
}

func TestHandleAdminRemoveProfilePic(t *testing.T) {
	svc, target := newUserServiceForTests(t)

	admin := models.User{Email: "admin@example.com", Password: "hash", ProfilePic: "admin.png", Role: models.UserRoleAdmin}
	dbtest.Insert(t, &svc.DB.Users, &admin)
	u := models.Users
	if _, err := svc.DB.Users.Where(ant.Eq(&u.UID, target.UID)).Update(t.Context(), ant.Set(&u.ProfilePic, "target.png")); err != nil {
		t.Fatalf("seed target picture: %v", err)
	}

	app := fiber.New()
	app.Patch("/admin/users/:id/removepic", func(c fiber.Ctx) error {
		c.Locals("current_user", admin)
		return svc.HandleAdminRemoveProfilePic(c)
	})

	req := httptest.NewRequest(http.MethodPatch, "/admin/users/"+target.UID+"/removepic", nil)
	req.Header.Set("HX-Request", "true")
	resp, err := app.Test(req)
	if err != nil || resp.StatusCode != fiber.StatusOK {
		t.Fatalf("admin remove picture expected 200, got status=%d err=%v", resp.StatusCode, err)
	}

	saved, err := svc.TakeUserByUID(context.Background(), target.UID)
	if err != nil {
		t.Fatalf("load target: %v", err)
	}
	if saved.ProfilePic != "" {
		t.Errorf("target picture = %q, want removed", saved.ProfilePic)
	}

	adminAfter, err := svc.TakeUserByUID(context.Background(), admin.UID)
	if err != nil {
		t.Fatalf("load admin: %v", err)
	}
	if adminAfter.ProfilePic != "admin.png" {
		t.Errorf("admin picture = %q, want unchanged", adminAfter.ProfilePic)
	}
}

func TestHandleRemoveProfilePic(t *testing.T) {
	svc, currentUser := newUserServiceForTests(t)
	u := models.Users
	if _, err := svc.DB.Users.Where(ant.Eq(&u.UID, currentUser.UID)).Update(t.Context(), ant.Set(&u.ProfilePic, "me.png")); err != nil {
		t.Fatalf("seed picture: %v", err)
	}

	app := fiber.New()
	app.Patch("/profile/removepic", func(c fiber.Ctx) error {
		c.Locals("current_user", currentUser)
		return svc.HandleRemoveProfilePic(c)
	})

	req := httptest.NewRequest(http.MethodPatch, "/profile/removepic", nil)
	req.Header.Set("HX-Request", "true")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("remove picture request: %v", err)
	}
	if got := resp.Header.Get("HX-Redirect"); got != "/profile" {
		t.Fatalf("HX-Redirect = %q, want /profile (status %d)", got, resp.StatusCode)
	}
	if msg, level := servertest.FlashToast(t, resp); msg != "Profile picture removed" || level != "success" {
		t.Errorf("toast = %q %q, want removed success", msg, level)
	}

	saved, err := svc.TakeUserByUID(context.Background(), currentUser.UID)
	if err != nil {
		t.Fatalf("load user: %v", err)
	}
	if saved.ProfilePic != "" {
		t.Errorf("picture = %q, want removed", saved.ProfilePic)
	}
}

func TestHandleUpdateRejectsBlankName(t *testing.T) {
	routes := []struct {
		name    string
		method  string
		pattern string
		path    func(models.User) string
		handler func(*service) fiber.Handler
	}{
		{"profile", http.MethodPost, "/profile", func(models.User) string { return "/profile" }, func(svc *service) fiber.Handler { return svc.HandleUpdateProfile }},
		{"admin", http.MethodPatch, "/admin/users/:id", func(u models.User) string { return "/admin/users/" + u.UID }, func(svc *service) fiber.Handler { return svc.HandleAdminUpdateUser }},
	}

	for _, rt := range routes {
		t.Run(rt.name, func(t *testing.T) {
			svc, target := newUserServiceForTests(t)
			u := models.Users
			if _, err := svc.DB.Users.Where(ant.Eq(&u.UID, target.UID)).Update(t.Context(), ant.Set(&u.Name, "Kept Name")); err != nil {
				t.Fatalf("seed name: %v", err)
			}

			app := fiber.New()
			app.Add([]string{rt.method}, rt.pattern, func(c fiber.Ctx) error {
				c.Locals("current_user", target)
				return rt.handler(&svc)(c)
			})

			form := url.Values{"name": {"  "}, "email": {target.Email}, "phone": {"5551234567"}}
			req := httptest.NewRequest(rt.method, rt.path(target), strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("HX-Request", "true")
			resp, err := app.Test(req)
			if err != nil || resp.StatusCode != fiber.StatusOK {
				t.Fatalf("blank name expected 200 with the form re-rendered, got status=%d err=%v", resp.StatusCode, err)
			}
			raw, _ := io.ReadAll(resp.Body)
			if !strings.Contains(string(raw), `value="5551234567"`) {
				t.Errorf("body lost the submitted phone")
			}

			saved, err := svc.TakeUserByUID(context.Background(), target.UID)
			if err != nil {
				t.Fatalf("load user: %v", err)
			}
			if saved.Name != "Kept Name" {
				t.Errorf("name = %q, want it unchanged after a rejected update", saved.Name)
			}
		})
	}
}

func TestHandleUpdateProfileBlankNameKeepsTheAvatar(t *testing.T) {
	svc, user := newUserServiceForTests(t)
	oldAvatar, err := user.NewProfilePicAsset(".png")
	if err != nil {
		t.Fatalf("new asset: %v", err)
	}
	putTestObject(t, svc, oldAvatar.Key, "old-avatar")

	app := fiber.New()
	app.Post("/profile", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandleUpdateProfile(c)
	})

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	if err := writer.WriteField("name", "   "); err != nil {
		t.Fatalf("write name field: %v", err)
	}
	part, err := writer.CreateFormFile("profilePic", "new.png")
	if err != nil {
		t.Fatalf("create multipart file: %v", err)
	}
	if _, err := part.Write(testPNG(t, 4, 4)); err != nil {
		t.Fatalf("write multipart file: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/profile", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("HX-Request", "true")
	resp, err := app.Test(req)
	if err != nil || resp.StatusCode != fiber.StatusOK {
		t.Fatalf("blank name expected 200 with the form re-rendered, got status=%d err=%v", resp.StatusCode, err)
	}

	obj, err := svc.ObjectStore.Get(t.Context(), oldAvatar.Key)
	if err != nil {
		t.Fatalf("open avatar: %v", err)
	}
	defer func() { _ = obj.Body.Close() }()
	got, err := io.ReadAll(obj.Body)
	if err != nil {
		t.Fatalf("read avatar: %v", err)
	}
	if string(got) != "old-avatar" {
		t.Errorf("avatar = %q, want it untouched after a rejected update", got)
	}
}

func TestHandleUpdateProfileSavesTheRestWhenTheUploadFails(t *testing.T) {
	svc, user := newUserServiceForTests(t)
	user.ProfilePic = "/assets/users/current.png"
	u := models.Users
	if _, err := svc.DB.Users.Where(ant.Eq(&u.ID, user.ID)).Update(t.Context(), ant.Set(&u.ProfilePic, user.ProfilePic)); err != nil {
		t.Fatalf("seed avatar: %v", err)
	}
	svc.ObjectStore = objstoretest.Failing{Err: errors.New("store down")}

	app := fiber.New()
	app.Post("/profile", func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return svc.HandleUpdateProfile(c)
	})

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	if err := writer.WriteField("name", "Renamed User"); err != nil {
		t.Fatalf("write name field: %v", err)
	}
	part, err := writer.CreateFormFile("profilePic", "new.png")
	if err != nil {
		t.Fatalf("create multipart file: %v", err)
	}
	if _, err := part.Write(testPNG(t, 4, 4)); err != nil {
		t.Fatalf("write multipart file: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/profile", body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("HX-Request", "true")
	resp, err := app.Test(req)
	if err != nil || resp.StatusCode != fiber.StatusOK {
		t.Fatalf("expected 200, got status=%v err=%v", resp, err)
	}
	page, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(page), "could not be uploaded") {
		t.Errorf("body has no upload warning: %s", page)
	}

	saved, err := svc.TakeUserByUID(t.Context(), user.UID)
	if err != nil {
		t.Fatalf("take user: %v", err)
	}
	if saved.Name != "Renamed User" {
		t.Errorf("name = %q, want it saved although the upload failed", saved.Name)
	}
	if saved.ProfilePic != user.ProfilePic {
		t.Errorf("profile pic = %q, want %q unchanged", saved.ProfilePic, user.ProfilePic)
	}
}

func TestHandleIndexSearch(t *testing.T) {
	svc, _ := newUserServiceForTests(t)

	app := fiber.New()
	app.Get("/admin/users/search", svc.HandleIndexSearch)

	tests := []struct {
		name, query, wantBody string
	}{
		{"match", "?searchTerm=seed", "Seed User"},
		{"blank shows recent users", "", "Seed User"},
		{"no match", "?searchTerm=nobody", "No se encontraron usuarios"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/admin/users/search"+tt.query, nil))
			if err != nil || resp.StatusCode != fiber.StatusOK {
				t.Fatalf("expected 200, got status=%v err=%v", resp, err)
			}
			body, _ := io.ReadAll(resp.Body)
			if !strings.Contains(string(body), tt.wantBody) {
				t.Fatalf("body does not contain %q: %s", tt.wantBody, body)
			}
		})
	}

	short, err := app.Test(httptest.NewRequest(http.MethodGet, "/admin/users/search?searchTerm=ab", nil))
	if err != nil || short.StatusCode != fiber.StatusOK {
		t.Fatalf("short term expected 200, got status=%v err=%v", short, err)
	}
}

func TestHandleRemoveProfilePicDeletesThePreviewAndKeepsTheAvatarAsset(t *testing.T) {
	svc, currentUser := newUserServiceForTests(t)

	avatar, err := currentUser.NewProfilePicAsset(".png")
	if err != nil {
		t.Fatalf("new asset: %v", err)
	}
	avatar.ContentType = "image/png"
	putTestObject(t, svc, avatar.Key, "img")
	dbtest.Insert(t, &svc.DB.Assets, &avatar)
	putTestObject(t, svc, previewKey(currentUser.UID), "img")

	app := fiber.New()
	app.Patch("/profile/removepic", func(c fiber.Ctx) error {
		c.Locals("current_user", currentUser)
		return svc.HandleRemoveProfilePic(c)
	})

	req := httptest.NewRequest(http.MethodPatch, "/profile/removepic", nil)
	req.Header.Set("HX-Request", "true")
	if _, err := app.Test(req); err != nil {
		t.Fatalf("remove picture request: %v", err)
	}

	if _, err := svc.ObjectStore.Get(t.Context(), previewKey(currentUser.UID)); !errors.Is(err, objstore.ErrNotFound) {
		t.Errorf("preview still exists: %v", err)
	}
	obj, err := svc.ObjectStore.Get(t.Context(), avatar.Key)
	if err != nil {
		t.Fatalf("avatar object was removed: %v", err)
	}
	_ = obj.Body.Close()

	count, err := svc.DB.Assets.Where(ant.Eq(&models.Assets.Key, avatar.Key)).Count(t.Context())
	if err != nil || count != 1 {
		t.Errorf("want the avatar asset row kept, got %d err=%v", count, err)
	}
}

func TestHandleAdminUpdateUserNamesATakenEmail(t *testing.T) {
	svc, target := newUserServiceForTests(t)
	other := models.User{Email: "taken@example.com", Password: "hash", Name: "Other"}
	dbtest.Insert(t, &svc.DB.Users, &other)

	admin := models.User{Email: "admin@example.com", Password: "hash", Name: "Admin", Role: models.UserRoleAdmin}
	dbtest.Insert(t, &svc.DB.Users, &admin)

	html := sendUserUpdate(t, admin, http.MethodPatch, "/admin/users/"+target.UID, "/admin/users/:id", svc.HandleAdminUpdateUser)
	if !strings.Contains(html, `<span class="text-error">Email is already in use</span>`) {
		t.Errorf("body has no error on the email field")
	}
	if !strings.Contains(html, `value="5551234567"`) {
		t.Errorf("body lost the submitted phone")
	}
	assertUserUnchanged(t, svc, target)
}

func TestHandleAdminUpdateUserRejectsAnInvalidEmail(t *testing.T) {
	svc, target := newUserServiceForTests(t)
	admin := models.User{Email: "admin@example.com", Password: "hash", Name: "Admin", Role: models.UserRoleAdmin}
	dbtest.Insert(t, &svc.DB.Users, &admin)

	app := fiber.New()
	app.Patch("/admin/users/:id", func(c fiber.Ctx) error {
		c.Locals("current_user", admin)
		return svc.HandleAdminUpdateUser(c)
	})

	form := url.Values{"name": {"New Name"}, "email": {"not-an-email"}, "phone": {"5551234567"}}
	req := httptest.NewRequest(http.MethodPatch, "/admin/users/"+target.UID, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	resp, err := app.Test(req)
	if err != nil || resp.StatusCode != fiber.StatusOK {
		t.Fatalf("invalid email expected 200 with the form re-rendered, got status=%v err=%v", resp, err)
	}
	raw, _ := io.ReadAll(resp.Body)
	html := string(raw)
	if !strings.Contains(html, `<span class="text-error">Email must be an email address</span>`) {
		t.Errorf("body has no format error on the email field: %s", html)
	}
	if !strings.Contains(html, `value="not-an-email"`) || !strings.Contains(html, `value="5551234567"`) {
		t.Errorf("body lost the submitted email or phone")
	}
	assertUserUnchanged(t, svc, target)
}

func TestHandleUpdateProfileIgnoresAPostedEmail(t *testing.T) {
	svc, target := newUserServiceForTests(t)
	other := models.User{Email: "taken@example.com", Password: "hash", Name: "Other"}
	dbtest.Insert(t, &svc.DB.Users, &other)

	html := sendUserUpdate(t, target, http.MethodPatch, "/profile", "/profile", svc.HandleUpdateProfile)
	if !strings.Contains(html, "Profile updated") || !strings.Contains(html, `value="`+target.Email+`"`) {
		t.Errorf("body should confirm the save and show the current email")
	}

	saved, err := svc.TakeUserByUID(t.Context(), target.UID)
	if err != nil {
		t.Fatalf("load user: %v", err)
	}
	if saved.Email != target.Email || saved.Name != "New Name" {
		t.Errorf("saved %q %q, want the same email and the new name", saved.Email, saved.Name)
	}
}

func TestHandleUpdateProfileRefreshesTheNavbarAvatar(t *testing.T) {
	svc, target := newUserServiceForTests(t)

	html := sendUserUpdate(t, target, http.MethodPatch, "/profile", "/profile", svc.HandleUpdateProfile)
	partial := `<hx-partial hx-target="#navbar_avatar" hx-swap="outerHTML"><a id="navbar_avatar"`
	if !strings.Contains(html, partial) {
		t.Fatalf("body has no navbar avatar partial")
	}
	if !strings.Contains(html, `<span class="text-xl">NN</span>`) {
		t.Errorf("navbar avatar does not show the initials of the new name")
	}
}

func TestHandleUpdateProfileLogsAFailedSave(t *testing.T) {
	svc, target := newUserServiceForTests(t)
	logged := &bytes.Buffer{}
	log.SetOutput(logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	pool, err := svc.DB.SQLDB()
	if err != nil {
		t.Fatalf("get sql db handle: %v", err)
	}
	if _, err := pool.ExecContext(t.Context(), "CREATE TRIGGER fail_users_update BEFORE UPDATE ON users BEGIN SELECT RAISE(ABORT, 'forced users update error'); END"); err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	html := sendUserUpdate(t, target, http.MethodPatch, "/profile", "/profile", svc.HandleUpdateProfile)
	if !strings.Contains(html, profileNotSavedMessage) || !strings.Contains(html, `value="5551234567"`) {
		t.Errorf("body lost the message or the submitted phone")
	}
	if !strings.Contains(html, `value="`+target.Email+`"`) {
		t.Errorf("body lost the current email")
	}
	if strings.Contains(html, "forced users") || !strings.Contains(logged.String(), "forced users update error") {
		t.Errorf("log = %q, want the cause there and not on the page", logged)
	}
	assertUserUnchanged(t, svc, target)
}

// sendUserUpdate submits a user form with the email taken@example.com, signed
// in as user, and returns the body.
func sendUserUpdate(t *testing.T, user models.User, method, path, pattern string, handler fiber.Handler) string {
	t.Helper()

	app := fiber.New()
	app.Add([]string{method}, pattern, func(c fiber.Ctx) error {
		c.Locals("current_user", user)
		return handler(c)
	})

	form := url.Values{"name": {"New Name"}, "email": {"Taken@Example.com"}, "phone": {"5551234567"}}
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("status = %d, want 200 with the form re-rendered", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}

	return string(body)
}

func assertUserUnchanged(t *testing.T, svc service, want models.User) {
	t.Helper()

	saved, err := svc.TakeUserByUID(t.Context(), want.UID)
	if err != nil {
		t.Fatalf("load user: %v", err)
	}
	if saved.Email != want.Email || saved.Name != want.Name {
		t.Errorf("saved %q %q, want the user unchanged after a rejected update", saved.Email, saved.Name)
	}
}
