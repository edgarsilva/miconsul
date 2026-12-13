package models_test

import (
	"testing"

	"miconsul/internal/database/dbtest"
	"miconsul/internal/models"
)

func TestFeedEventPersistsWithEmptyTarget(t *testing.T) {
	db := dbtest.New(t)

	event := models.FeedEvent{Action: string(models.EventActionCreated)}
	dbtest.Insert(t, &db.Ant.FeedEvents, &event)
	if event.UID == "" {
		t.Fatal("uid not set")
	}
}
