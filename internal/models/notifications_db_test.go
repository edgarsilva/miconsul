package models_test

import (
	"testing"

	"miconsul/internal/database"
	"miconsul/internal/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestNotificationsOfScopes(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := database.ApplyMigrationsSilent(&database.Database{DB: db}); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	first := models.Appointment{ID: 1}
	second := models.Appointment{ID: 2}
	seed := []models.Notification{
		{Medium: models.NotificationMediumEmail, Name: "reminder", NotifiableID: "1", NotifiableType: "appointments"},
		{Medium: models.NotificationMediumEmail, Name: "reminder", NotifiableID: "2", NotifiableType: "appointments"},
		{Medium: models.NotificationMediumEmail, Name: "booked", NotifiableID: "1", NotifiableType: "appointments"},
		{Medium: models.NotificationMediumEmail, Name: "reminder", NotifiableID: "1", NotifiableType: "patients"},
	}
	for i := range seed {
		if err := db.Create(&seed[i]).Error; err != nil {
			t.Fatalf("create notification %d: %v", i, err)
		}
	}
	want := seed[0].UID

	var classic []models.Notification
	if err := db.Model(&models.Notification{}).Scopes(models.NotificationsOf(first)).Where("name = ?", "reminder").Find(&classic).Error; err != nil {
		t.Fatalf("classic scope: %v", err)
	}
	if len(classic) != 1 || classic[0].UID != want {
		t.Errorf("classic scope = %d rows, want only %s", len(classic), want)
	}

	generic, err := gorm.G[models.Notification](db).Scopes(models.NotificationsOfStatement(first)).Where("name = ?", "reminder").Find(t.Context())
	if err != nil {
		t.Fatalf("generic scope: %v", err)
	}
	if len(generic) != 1 || generic[0].UID != want {
		t.Errorf("generic scope = %d rows, want only %s", len(generic), want)
	}

	other, err := gorm.G[models.Notification](db).Scopes(models.NotificationsOfStatement(second)).Find(t.Context())
	if err != nil || len(other) != 1 || other[0].NotifiableID != "2" {
		t.Errorf("second appointment = %d rows err=%v, want its one notification", len(other), err)
	}
}
