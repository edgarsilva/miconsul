package models_test

import (
	"testing"

	"miconsul/internal/database"
	"miconsul/internal/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestFeedEventPersistsWithEmptyTarget(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := database.ApplyMigrationsSilent(&database.Database{DB: db}); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	event := models.FeedEvent{UID: models.NewUID(), Action: string(models.EventActionCreated)}
	if err := db.Create(&event).Error; err != nil {
		t.Fatalf("create feed event with empty target: %v", err)
	}
	if event.UID == "" {
		t.Fatal("uid not set")
	}
}
