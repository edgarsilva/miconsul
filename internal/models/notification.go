package models

import (
	"context"
	"github.com/skudra-go/ant"
)

type NotificationMedium string

const (
	NotificationMediumEmail     NotificationMedium = "email"
	NotificationMediumSMS       NotificationMedium = "sms"
	NotificationMediumFacebook  NotificationMedium = "facebook"
	NotificationMediumWhatsapp  NotificationMedium = "whatsapp"
	NotificationMediumMessenger NotificationMedium = "messenger"
	NotificationMediumTelegram  NotificationMedium = "telegram"
)

type NotificationStatus string

const (
	NotificationPending   NotificationStatus = "pending"
	NotificationSent      NotificationStatus = "sent"
	NotificationDelivered NotificationStatus = "delivered"
	NotificationViewed    NotificationStatus = "viewed"
	NotificationFailed    NotificationStatus = "failed"
	NotificationSuccess   NotificationStatus = "success"
)

type Notification struct {
	ID             uint               `form:"-"`
	UID            string             `form:"-"`
	Medium         NotificationMedium `form:"-"`
	Name           string
	Title          string
	Sub            string
	Message        string
	From           string
	To             string
	Status         NotificationStatus `form:"-"`
	NotifiableID   string
	NotifiableType string
	ModelBase
}

// Notifications is the field probe of Notification: its field addresses name the columns of Notification.
var Notifications = ant.Fields[Notification]()

// BeforeInsert gives a notification without a UID a new one. Ant calls it before it
// inserts one.
func (n *Notification) BeforeInsert(context.Context) error {
	if n.UID == "" {
		n.UID = NewUID()
	}

	return nil
}

// Notifiable is a record that notifications belong to.
type Notifiable interface {
	NotifiableID() string
	NotifiableType() string
}

// Of limits a notification query to those that belong to owner. It does not
// read its receiver; call it on any Notification, such as the probe from
// ant.Fields.
func (Notification) Of(owner Notifiable) func(*ant.Query[Notification]) *ant.Query[Notification] {
	return func(q *ant.Query[Notification]) *ant.Query[Notification] {
		n := Notifications

		return q.Where(ant.Eq(&n.NotifiableID, owner.NotifiableID()), ant.Eq(&n.NotifiableType, owner.NotifiableType()))
	}
}
