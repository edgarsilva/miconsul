package models

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"miconsul/internal/lib/amount"
	"miconsul/internal/lib/libtime"

	"github.com/skudra-go/ant"
	"gorm.io/gorm"
)

const DefaultTimezone = string(libtime.AmericaMexicoCity)

type AppointmentStatus string

const (
	AppointmentPending    AppointmentStatus = "pending"
	AppointmentConfirmed  AppointmentStatus = "confirmed"
	AppointmentInProgress AppointmentStatus = "in_progress"
	AppointmentDone       AppointmentStatus = "done"
	AppointmentCanceled   AppointmentStatus = "canceled"
)

// AwaitingVisitStatuses are the statuses of an appointment whose visit has not
// started, finished or been canceled; only these get reminders and alerts.
var AwaitingVisitStatuses = []AppointmentStatus{AppointmentPending, AppointmentConfirmed}

func (s AppointmentStatus) IsValid() bool {
	switch s {
	case AppointmentConfirmed,
		AppointmentInProgress,
		AppointmentDone,
		AppointmentCanceled,
		AppointmentPending:
		return true
	default:
		return false
	}
}

type Appointment struct {
	BookedAt      time.Time `gorm:"index;default:null;not null" form:"-"`
	ViewedAt      time.Time
	ConfirmedAt   time.Time
	DoneAt        time.Time
	CanceledAt    time.Time
	PendingAt     time.Time
	RescheduledAt time.Time
	DeletedAt     gorm.DeletedAt
	ModelBase
	ID            uint              `gorm:"primaryKey" form:"-"`
	UID           string            `gorm:"uniqueIndex;default:null;not null" form:"-"`
	ExtID         string            `form:"extId"`
	Token         string            `json:"-" form:"-"`
	Summary       string            `form:"summary"`
	Observations  string            `form:"observations"`
	Conclusions   string            `form:"conclusions"`
	Notes         string            `form:"notes"`
	Hashtags      string            `form:"hashtags"`
	Timezone      string            `form:"timezone"`
	UserID        uint              `gorm:"index;default:null;not null" form:"-"`
	ClinicID      uint              `gorm:"index;default:null;not null" form:"clinicId"`
	PatientID     uint              `gorm:"index;default:null;not null" form:"patientId"`
	Status        AppointmentStatus `gorm:"index;default:pending;not null;type:string" form:"status"`
	FeedEvents    []FeedEvent       `gorm:"polymorphic:FeedEventable;" ant:"-"`
	Notifications []Notification    `gorm:"polymorphic:Notifiable;" ant:"-"`
	Clinic        Clinic            `ant:"-"`
	User          User              `ant:"-"`
	Patient       Patient           `ant:"-"`
	Duration      int               `form:"duration"`
	Price         int               `form:"-"`
	BookedYear    int
	BookedMonth   int
	BookedDay     int
	BookedHour    int
	BookedMinute  int
	NoShow        bool `form:"noShow"`
	NotificationFlags
}

func (a *Appointment) BeforeCreate(tx *gorm.DB) error {
	a.UID = NewUID()
	if a.Status == "" {
		a.Status = AppointmentPending
	}

	return nil
}

// BeforeSave stores BookedAt in UTC and validates the status.
func (a *Appointment) BeforeSave(tx *gorm.DB) error {
	a.BookedAt = a.BookedAt.UTC()

	if a.Status == "" {
		return nil
	}

	if !a.Status.IsValid() {
		return errors.New("invalid appointment status")
	}

	return nil
}

func (a *Appointment) PriceInputValue() string {
	return amount.InputValue(a.Price)
}

// PatientLinkGrace is how long after the appointment time its patient links
// keep working.
const PatientLinkGrace = time.Hour

// AwaitingVisit reports whether the visit has not started, finished or been
// canceled yet.
func (a Appointment) AwaitingVisit() bool {
	return slices.Contains(AwaitingVisitStatuses, a.Status)
}

// IsBookedAtChanged reports whether t is a different time than BookedAt.
// It ignores seconds, because the booking form sends only hours and minutes.
func (a Appointment) IsBookedAtChanged(t time.Time) bool {
	return !a.BookedAt.Truncate(time.Minute).Equal(t.Truncate(time.Minute))
}

// PatientCanConfirm reports whether the patient may still confirm or ask to
// change the date.
func (a Appointment) PatientCanConfirm() bool {
	switch a.Status {
	case AppointmentCanceled, AppointmentInProgress, AppointmentDone:
		return false
	default:
		return true
	}
}

// PatientCanCancel reports whether the patient may still cancel.
func (a Appointment) PatientCanCancel() bool {
	switch a.Status {
	case AppointmentInProgress, AppointmentDone:
		return false
	default:
		return true
	}
}

// ConfirmPath is the patient's public link to confirm the appointment.
func (a *Appointment) ConfirmPath() string {
	return "/p/a/" + a.Token + "/confirm"
}

// CancelPath is the patient's public link to cancel the appointment.
func (a *Appointment) CancelPath() string {
	return "/p/a/" + a.Token + "/cancel"
}

func (a Appointment) NotifiableID() string {
	if a.ID == 0 {
		return ""
	}

	return strconv.FormatUint(uint64(a.ID), 10)
}

func (a Appointment) NotifiableType() string {
	return "appointments"
}

func AppointmentBookedToday(db *gorm.DB) *gorm.DB {
	return db.Scopes(AppointmentBookedIn(libtime.TimeframeDay))
}

func AppointmentBookedThisWeek(db *gorm.DB) *gorm.DB {
	return db.Scopes(AppointmentBookedIn(libtime.TimeframeWeek))
}

func AppointmentBookedThisMonth(db *gorm.DB) *gorm.DB {
	return db.Scopes(AppointmentBookedIn(libtime.TimeframeMonth))
}

// AppointmentBookedIn scopes appointments to those booked in the current
// timeframe; any other timeframe means today.
func AppointmentBookedIn(timeframe libtime.Timeframe) func(*gorm.DB) *gorm.DB {
	return appointmentBookedInAt(timeframe, time.Now())
}

// appointmentBookedInAt scopes appointments to those booked in the timeframe
// that contains t.
func appointmentBookedInAt(timeframe libtime.Timeframe, t time.Time) func(*gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		start, end := libtime.TimeframeBounds(t, DefaultTimezone, timeframe)

		return db.Where("booked_at >= ?", start.UTC()).Where("booked_at < ?", end.UTC())
	}
}

// AppointmentWithStatus scopes appointments to statuses; with none it adds no
// condition.
func AppointmentWithStatus(statuses ...AppointmentStatus) func(*gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		if len(statuses) == 0 {
			return db
		}

		return db.Where("appointments.status IN ?", statuses)
	}
}

// AppointmentBookedInQuery scopes an appointment query to those booked in the
// timeframe that contains now.
func AppointmentBookedInQuery(timeframe libtime.Timeframe) func(*ant.Query[Appointment]) *ant.Query[Appointment] {
	return appointmentBookedInQueryAt(timeframe, time.Now())
}

// appointmentBookedInQueryAt scopes an appointment query to those booked in
// the timeframe that contains t.
func appointmentBookedInQueryAt(timeframe libtime.Timeframe, t time.Time) func(*ant.Query[Appointment]) *ant.Query[Appointment] {
	return func(q *ant.Query[Appointment]) *ant.Query[Appointment] {
		a := ant.Fields[Appointment]()
		start, end := libtime.TimeframeBounds(t, DefaultTimezone, timeframe)

		return q.Where(ant.Gte(&a.BookedAt, start.UTC()), ant.Lt(&a.BookedAt, end.UTC()))
	}
}

// AppointmentWithStatusQuery scopes an appointment query to statuses; with none
// it adds no condition.
func AppointmentWithStatusQuery(statuses ...AppointmentStatus) func(*ant.Query[Appointment]) *ant.Query[Appointment] {
	return func(q *ant.Query[Appointment]) *ant.Query[Appointment] {
		a := ant.Fields[Appointment]()

		return q.When(len(statuses) > 0, func(q *ant.Query[Appointment]) *ant.Query[Appointment] {
			return q.Where(ant.In(&a.Status, statuses...))
		})
	}
}

// ParseAppointmentStatuses splits a comma-separated status list, trimming
// spaces and dropping empty entries.
func ParseAppointmentStatuses(list string) []AppointmentStatus {
	statuses := []AppointmentStatus{}
	for token := range strings.SplitSeq(list, ",") {
		if token = strings.TrimSpace(token); token != "" {
			statuses = append(statuses, AppointmentStatus(token))
		}
	}

	return statuses
}

func (a *Appointment) LocalTimezone() string {
	if a.Timezone == "" {
		return DefaultTimezone
	}

	if _, err := time.LoadLocation(a.Timezone); err != nil {
		return DefaultTimezone
	}

	return a.Timezone
}

func (a *Appointment) BookedAtInLocalTime() time.Time {
	localTime := libtime.InTimezone(a.BookedAt, a.LocalTimezone())
	return localTime
}

// FeedEventRef returns the polymorphic identity for this appointment.
func (a Appointment) FeedEventRef() (id string, typ string) {
	return a.UID, "appointments"
}

// FeedEventSubject returns the appointment as the subject of the event.
func (a Appointment) FeedEventSubject() (name, id, typ, url string) {
	return "Appointment", a.UID, "appointments", "/appointments/" + a.UID
}

// FeedEventTarget returns the patient as the target of the event.
func (a Appointment) FeedEventTarget() (name, id, typ, url string) {
	return a.Patient.Name, a.Patient.UID, "patients", "/patients/" + a.Patient.UID
}
