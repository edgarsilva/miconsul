package models

import (
	"context"
	"time"

	"github.com/skudra-go/ant"
)

type EventAction string

const (
	EventActionCreated   EventAction = "created"
	EventActionReplaced  EventAction = "replaced"
	EventActionUpdated   EventAction = "updated"
	EventActionDeleted   EventAction = "deleted"
	EventActionChanged   EventAction = "changed"
	EventActionCanceled  EventAction = "canceled"
	EventActionCompleted EventAction = "completed"
	EventActionConfirmed EventAction = "confirmed"
	EventActionSent      EventAction = "sent"
	EventActionDelivered EventAction = "delivered"
	EventActionFailed    EventAction = "failed"
	EventActionSuccess   EventAction = "success"
)

// FeedEventSource defines the contract for models that can generate feed events.
type FeedEventSource interface {
	FeedEventRef() (id string, typ string)
	FeedEventSubject() (name, id, typ, url string)
	FeedEventTarget() (name, id, typ, url string)
}

// NewFeedEvent builds a FeedEvent from a source model and action.
func NewFeedEvent(action EventAction, actorName, actorID, actorURL string, source FeedEventSource) FeedEvent {
	refID, refType := source.FeedEventRef()
	subName, subID, subType, subURL := source.FeedEventSubject()
	tgtName, tgtID, tgtType, tgtURL := source.FeedEventTarget()
	if subName == "" {
		subName = "Event"
	}
	if tgtName == "" {
		tgtName = "Record"
	}

	return FeedEvent{
		Name:              string(action),
		Action:            string(action),
		Subject:           subName,
		SubjectID:         subID,
		SubjectType:       subType,
		SubjectURL:        subURL,
		Target:            tgtName,
		TargetID:          tgtID,
		TargetType:        tgtType,
		TargetURL:         tgtURL,
		Actor:             actorName,
		ActorID:           actorID,
		ActorURL:          actorURL,
		FeedEventableID:   refID,
		FeedEventableType: refType,
		OcurredAt:         time.Now().UTC(),
	}
}

type FeedEvent struct {
	ID                uint
	UID               string
	ExtID             string
	Name              string
	Subject           string
	SubjectID         string
	SubjectType       string
	SubjectURL        string
	Action            string
	Target            string
	TargetID          string
	TargetType        string
	TargetURL         string
	Actor             string
	ActorID           string
	ActorURL          string
	OcurredAt         time.Time
	Extra1            string
	Extra2            string
	Extra3            string
	FeedEventableID   string
	FeedEventableType string
	ModelBase
}

// FeedEvents is the field probe of FeedEvent: its field addresses name the columns of FeedEvent.
var FeedEvents = ant.Fields[FeedEvent]()

// BeforeInsert gives a feed event without a UID a new one. Ant calls it before it
// inserts one.
func (e *FeedEvent) BeforeInsert(context.Context) error {
	if e.UID == "" {
		e.UID = NewUID()
	}

	return nil
}
