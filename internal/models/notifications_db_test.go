package models_test

import (
	"testing"

	"miconsul/internal/database/dbtest"
	"miconsul/internal/models"

	"github.com/skudra-go/ant"
)

func TestNotificationOfScope(t *testing.T) {
	db := dbtest.New(t)

	first := models.Appointment{ID: 1}
	second := models.Appointment{ID: 2}
	seed := []models.Notification{
		{Medium: models.NotificationMediumEmail, Name: "reminder", NotifiableID: "1", NotifiableType: "appointments"},
		{Medium: models.NotificationMediumEmail, Name: "reminder", NotifiableID: "2", NotifiableType: "appointments"},
		{Medium: models.NotificationMediumEmail, Name: "booked", NotifiableID: "1", NotifiableType: "appointments"},
		{Medium: models.NotificationMediumEmail, Name: "reminder", NotifiableID: "1", NotifiableType: "patients"},
	}
	for i := range seed {
		dbtest.Insert(t, &db.Notifications, &seed[i])
	}

	n := models.Notifications
	owned, err := db.Notifications.Scope(n.Of(first)).Where(ant.Eq(&n.Name, "reminder")).All(t.Context())
	if err != nil || len(owned) != 1 || owned[0].UID != seed[0].UID {
		t.Errorf("first appointment's reminders = %d rows, err=%v, want only %s", len(owned), err, seed[0].UID)
	}

	other, err := db.Notifications.Scope(n.Of(second)).All(t.Context())
	if err != nil || len(other) != 1 || other[0].NotifiableID != "2" {
		t.Errorf("second appointment = %d rows, err=%v, want its one notification", len(other), err)
	}
}

func TestInsertFillsOnlyABlankUID(t *testing.T) {
	db := dbtest.New(t)
	blank := models.User{Email: "a@example.com"}
	chosen := models.User{Email: "b@example.com", UID: "chosen"}
	if err := db.Users.Insert(t.Context(), &blank, &chosen); err != nil {
		t.Fatalf("insert users: %v", err)
	}
	if blank.UID == "" || chosen.UID != "chosen" {
		t.Errorf("uids = %q and %q, want a generated one and the chosen one", blank.UID, chosen.UID)
	}
}
