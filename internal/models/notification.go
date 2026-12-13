package models

import (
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
	ID             uint               `gorm:"primaryKey" form:"-"`
	UID            string             `gorm:"uniqueIndex;default:null;not null" form:"-"`
	Medium         NotificationMedium `gorm:"index;default:null;not null;type:string" form:"-"`
	Name           string             `gorm:"index;default:null;not null"`
	Title          string
	Sub            string
	Message        string
	From           string
	To             string
	Status         NotificationStatus `gorm:"index;default:pending;not null;type:string" form:"-"`
	NotifiableID   string             `gorm:"column:notifiable_id;index:poly_fevnt_idx"`
	NotifiableType string             `gorm:"column:notifiable_type;index:poly_fevnt_idx"`
	ModelBase
}

func (Notification) TableName() string {
	return "notifications"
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
		n := ant.Fields[Notification]()

		return q.Where(ant.Eq(&n.NotifiableID, owner.NotifiableID()), ant.Eq(&n.NotifiableType, owner.NotifiableType()))
	}
}
