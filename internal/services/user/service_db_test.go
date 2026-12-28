package user

import (
	"context"
	"errors"
	"strings"
	"testing"

	"miconsul/internal/database/dbtest"
	"miconsul/internal/lib/appenv"
	"miconsul/internal/lib/objstore"
	"miconsul/internal/models"
	"miconsul/internal/server"

	"github.com/skudra-go/ant"
)

func TestUserServiceDBFlows(t *testing.T) {
	svc, seededUser := newUserServiceForTests(t)
	ctx := context.Background()

	t.Run("take user and find recent users", func(t *testing.T) {
		got, err := svc.TakeUserByID(ctx, seededUser.UID)
		if err != nil {
			t.Fatalf("take user by id: %v", err)
		}
		if got.UID != seededUser.UID {
			t.Fatalf("expected user uid %q, got %q", seededUser.UID, got.UID)
		}

		users, err := svc.FindRecentUsers(ctx, 10)
		if err != nil {
			t.Fatalf("find recent users: %v", err)
		}
		if len(users) == 0 {
			t.Fatalf("expected at least one recent user")
		}
	})

	t.Run("update user profile branches", func(t *testing.T) {
		updates := models.User{Name: "  New Name  ", Email: " NEW@EXAMPLE.COM ", Phone: " 999 "}
		updated, err := svc.UpdateUserProfileByUID(ctx, seededUser.UID, updates)
		if err != nil {
			t.Fatalf("update user profile: %v", err)
		}
		if updated.Name != "New Name" || updated.Email != "new@example.com" || updated.Phone != "999" {
			t.Fatalf("expected normalized updates, got %#v", updated)
		}

		_, err = svc.UpdateUserProfileByUID(ctx, "missing", updates)
		if !errors.Is(err, ant.ErrNotFound) {
			t.Fatalf("expected not found on missing update, got %v", err)
		}
	})

	t.Run("update user profile writes locale and email when sent", func(t *testing.T) {
		updated, err := svc.UpdateUserProfileByUID(ctx, seededUser.UID, models.User{Name: "Sent", Phone: "1", Email: "sent@example.com", Locale: "en-US"})
		if err != nil {
			t.Fatalf("update user profile: %v", err)
		}
		if updated.Locale != "en-US" || updated.Email != "sent@example.com" {
			t.Fatalf("expected sent locale and email to save, got %#v", updated)
		}
	})

	t.Run("update user profile clears phone, keeps unsent fields and rejects a blank name", func(t *testing.T) {
		u := models.Users
		if _, err := svc.DB.Users.Where(ant.Eq(&u.UID, seededUser.UID)).Update(ctx,
			ant.Set(&u.Name, "Kept Name"),
			ant.Set(&u.Email, "kept@example.com"),
			ant.Set(&u.Phone, "555"),
			ant.Set(&u.Locale, "es-MX"),
			ant.Set(&u.ProfilePic, "pic.png"),
		); err != nil {
			t.Fatalf("seed user fields: %v", err)
		}

		_, err := svc.UpdateUserProfileByUID(ctx, seededUser.UID, models.User{Name: "", Email: "", Phone: ""})
		if got := models.ValidationMessage(err); got != "Name is required" {
			t.Fatalf("blank name message = %q (err=%v), want %q", got, err, "Name is required")
		}
		_, err = svc.UpdateUserProfileByUID(ctx, seededUser.UID, models.User{Name: "Kept Name", Email: "not-an-email", Phone: "555"})
		if got := models.ValidationMessage(err); got != "Email must be an email address" {
			t.Fatalf("bad email message = %q (err=%v), want %q", got, err, "Email must be an email address")
		}
		_, err = svc.UpdateUserProfileByUID(ctx, seededUser.UID, models.User{Name: " " + strings.Repeat("n", models.NameMaxLen+1), Phone: "1"})
		if got := models.ValidationMessage(err); got != "Name must have at most 120 characters" {
			t.Fatalf("long name message = %q (err=%v), want %q", got, err, "Name must have at most 120 characters")
		}
		kept, err := svc.TakeUserByUID(ctx, seededUser.UID)
		if err != nil {
			t.Fatalf("reload user: %v", err)
		}
		if kept.Name != "Kept Name" || kept.Phone != "555" {
			t.Fatalf("expected a rejected update to change nothing, got name=%q phone=%q", kept.Name, kept.Phone)
		}

		updated, err := svc.UpdateUserProfileByUID(ctx, seededUser.UID, models.User{Name: "Kept Name", Email: "", Phone: ""})
		if err != nil {
			t.Fatalf("update user profile: %v", err)
		}
		if updated.Phone != "" {
			t.Fatalf("expected cleared phone to save, got %q", updated.Phone)
		}
		if updated.Email != "kept@example.com" {
			t.Fatalf("expected email to stay when empty (login identity), got %q", updated.Email)
		}
		if updated.Locale != "es-MX" {
			t.Fatalf("expected locale to stay when unsent, got %q", updated.Locale)
		}
	})

	t.Run("remove profile pic requires a uid", func(t *testing.T) {
		if _, err := svc.RemoveProfilePicByUID(ctx, "  "); !errors.Is(err, ErrIDRequired) {
			t.Fatalf("remove profile pic without a uid = %v, want ErrIDRequired", err)
		}
	})
}

func newUserServiceForTests(t *testing.T) (service, models.User) {
	t.Helper()

	db := dbtest.New(t)

	srv := &server.Server{
		Env: &appenv.Env{AppName: "miconsul", JWTSecret: "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"},
		DB:  db,
	}
	svc, err := NewService(srv)
	if err != nil {
		t.Fatalf("new user service: %v", err)
	}
	useDiskStore(t, svc, t.TempDir())

	u := models.User{Email: "user@example.com", Password: "hash", Name: "Seed User", Role: models.UserRoleUser}
	dbtest.Insert(t, &db.Users, &u)

	return svc, u
}

func TestFindUsersBySearchTerm(t *testing.T) {
	svc, _ := newUserServiceForTests(t)
	ctx := context.Background()

	for _, u := range []*models.User{
		{Email: "alma@example.com", Password: "hash", Name: "Alma Rivera", Role: models.UserRoleUser},
		{Email: "bruno@clinic.test", Password: "hash", Name: "Bruno 100%", Role: models.UserRoleUser},
	} {
		dbtest.Insert(t, &svc.DB.Users, u)
	}

	tests := []struct {
		term string
		want int
	}{
		{"alma", 1},
		{"CLINIC.test", 1},
		{"example.com", 2},
		{"100%", 1},
		{"%", 1},
		{"_", 0},
		{"nobody", 0},
	}
	for _, tt := range tests {
		users, err := svc.FindUsersBySearchTerm(ctx, tt.term, 10)
		if err != nil {
			t.Fatalf("search %q: %v", tt.term, err)
		}
		if len(users) != tt.want {
			t.Errorf("search %q: got %d users, want %d", tt.term, len(users), tt.want)
		}
	}
}

func newTestStore(t *testing.T, dir string) *objstore.Disk {
	t.Helper()

	store, err := objstore.NewDisk(dir)
	if err != nil {
		t.Fatalf("new disk store: %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close disk store: %v", err)
		}
	})

	return store
}

func useDiskStore(t *testing.T, svc service, dir string) {
	t.Helper()

	svc.ObjectStore = newTestStore(t, dir)
}

func putTestObject(t *testing.T, svc service, key, content string) {
	t.Helper()

	if err := svc.ObjectStore.Put(t.Context(), key, strings.NewReader(content), int64(len(content)), ""); err != nil {
		t.Fatalf("put %s: %v", key, err)
	}
}

func TestUserWritesLeaveOtherUsersUntouched(t *testing.T) {
	svc, seeded := newUserServiceForTests(t)
	ctx := context.Background()

	other := models.User{Email: "other@example.com", Password: "hash", Name: "Other User", ProfilePic: "other.png", Role: models.UserRoleUser}
	dbtest.Insert(t, &svc.DB.Users, &other)

	if _, err := svc.UpdateUserProfileByUID(ctx, seeded.UID, models.User{Name: "Renamed", Phone: "5"}); err != nil {
		t.Fatalf("update user profile: %v", err)
	}
	if _, err := svc.RemoveProfilePicByUID(ctx, seeded.UID); err != nil {
		t.Fatalf("remove profile pic: %v", err)
	}

	got, err := svc.TakeUserByUID(ctx, other.UID)
	if err != nil {
		t.Fatalf("take other user: %v", err)
	}
	if got.Name != "Other User" || got.Phone != "" || got.ProfilePic != "other.png" {
		t.Fatalf("other user changed: %+v", got)
	}
}
