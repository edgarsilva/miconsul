package models

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"miconsul/internal/lib/amount"
	"miconsul/internal/lib/libtime"

	"github.com/skudra-go/ant"
	"github.com/skudra-go/ant/validate"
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
	BookedAt      time.Time `form:"-"`
	ViewedAt      time.Time
	ConfirmedAt   time.Time
	DoneAt        time.Time
	CanceledAt    time.Time
	PendingAt     time.Time
	RescheduledAt time.Time
	DeletedAt     ant.DeletedAt
	ModelBase
	ID            uint              `form:"-"`
	UID           string            `form:"-"`
	ExtID         string            `form:"extId"`
	Token         string            `json:"-" form:"-"`
	Summary       string            `form:"summary"`
	Observations  string            `form:"observations"`
	Conclusions   string            `form:"conclusions"`
	Notes         string            `form:"notes"`
	Hashtags      string            `form:"hashtags"`
	Timezone      string            `form:"timezone"`
	UserID        uint              `form:"-"`
	ClinicID      uint              `form:"clinicId"`
	PatientID     uint              `form:"patientId"`
	Status        AppointmentStatus `form:"status"`
	FeedEvents    []FeedEvent       `ant:"-"`
	Notifications []Notification    `ant:"-"`
	Clinic        *Clinic
	User          *User
	Patient       *Patient
	Duration      int `form:"duration"`
	Price         int `form:"-"`
	BookedYear    int
	BookedMonth   int
	BookedDay     int
	BookedHour    int
	BookedMinute  int
	NoShow        bool `form:"noShow"`
	NotificationFlags
}

// Appointments is the field probe of Appointment: its field addresses name the columns of Appointment.
var Appointments = ant.Fields[Appointment]()

// Configure sets the rules an appointment meets before Ant inserts or saves one.
func (Appointment) Configure(b *ant.ModelBuilder[Appointment]) {
	b.Validate(&Appointments.UserID, validate.Required[uint]())
	b.Validate(&Appointments.ClinicID, validate.Required[uint]())
	b.Validate(&Appointments.PatientID, validate.Required[uint]())
	b.Validate(&Appointments.BookedAt, validate.Required[time.Time]())
	b.Validate(&Appointments.Duration, validDuration)
	b.Validate(&Appointments.Price, validPrice)
	b.Validate(&Appointments.Status, validStatus)
}

// ValidateForm applies the rules of the fields the booking form edits. It returns an
// *ant.ValidationError for each field that fails, joined.
func (a Appointment) ValidateForm() error {
	return errors.Join(
		fieldRule("Appointment", "ClinicID", validate.Required[uint]()(a.ClinicID)),
		fieldRule("Appointment", "PatientID", validate.Required[uint]()(a.PatientID)),
		fieldRule("Appointment", "BookedAt", validate.Required[time.Time]()(a.BookedAt)),
		fieldRule("Appointment", "Duration", validDuration(a.Duration)),
		fieldRule("Appointment", "Price", validPrice(a.Price)),
	)
}

// BeforeInsert gives an appointment without a UID a new one. Ant calls it before it
// inserts one.
func (a *Appointment) BeforeInsert(context.Context) error {
	if a.UID == "" {
		a.UID = NewUID()
	}

	return nil
}

// WithPatientAndClinic loads the patient and clinic of each appointment, deleted
// ones included. It does not read its receiver; call it on any Appointment, such
// as the probe from ant.Fields.
func (Appointment) WithPatientAndClinic() func(*ant.Query[Appointment]) *ant.Query[Appointment] {
	return func(q *ant.Query[Appointment]) *ant.Query[Appointment] {
		a := Appointments

		return q.
			IncludeOne(&a.Patient, func(q *ant.Query[Patient]) *ant.Query[Patient] { return q.WithDeleted() }).
			IncludeOne(&a.Clinic, func(q *ant.Query[Clinic]) *ant.Query[Clinic] { return q.WithDeleted() })
	}
}

// AfterInclude sets each relation the query did not load, or did not find, to a
// blank value, and so for a patient or clinic of another user. Ant calls it on
// every appointment a query returns.
func (a *Appointment) AfterInclude(context.Context) error {
	if a.Patient != nil && a.Patient.UserID != a.UserID {
		a.Patient = nil
	}
	if a.Clinic != nil && a.Clinic.UserID != a.UserID {
		a.Clinic = nil
	}
	if a.Patient == nil {
		a.Patient = &Patient{}
	}
	if a.Clinic == nil {
		a.Clinic = &Clinic{}
	}
	if a.User == nil {
		a.User = &User{}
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

// NotificationsEnabled reports whether the patient gets notifications about the
// appointment. A deleted patient never does.
func (a Appointment) NotificationsEnabled() bool {
	if a.Patient.IsDeleted() {
		return false
	}

	return a.EnableNotifications || a.Patient.EnableNotifications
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

// NotifiableType returns the type that the notifications of an appointment store.
func (a Appointment) NotifiableType() string {
	return "appointments"
}

// BookedIn limits an appointment query to those booked in the timeframe that
// contains now. It does not read its receiver; call it on any Appointment, such
// as the probe from ant.Fields.
func (Appointment) BookedIn(timeframe libtime.Timeframe) func(*ant.Query[Appointment]) *ant.Query[Appointment] {
	return func(q *ant.Query[Appointment]) *ant.Query[Appointment] {
		a := Appointments
		start, end := libtime.TimeframeBounds(time.Now(), DefaultTimezone, timeframe)

		return q.Where(ant.Gte(&a.BookedAt, start.UTC()), ant.Lt(&a.BookedAt, end.UTC()))
	}
}

// BookedToday limits an appointment query to those booked today. It does not
// read its receiver; call it on any Appointment, such as the probe from
// ant.Fields.
func (a Appointment) BookedToday() func(*ant.Query[Appointment]) *ant.Query[Appointment] {
	return a.BookedIn(libtime.TimeframeDay)
}

// BookedThisWeek limits an appointment query to those booked this week. It does
// not read its receiver; call it on any Appointment, such as the probe from
// ant.Fields.
func (a Appointment) BookedThisWeek() func(*ant.Query[Appointment]) *ant.Query[Appointment] {
	return a.BookedIn(libtime.TimeframeWeek)
}

// BookedThisMonth limits an appointment query to those booked this month. It
// does not read its receiver; call it on any Appointment, such as the probe
// from ant.Fields.
func (a Appointment) BookedThisMonth() func(*ant.Query[Appointment]) *ant.Query[Appointment] {
	return a.BookedIn(libtime.TimeframeMonth)
}

// WithStatus limits an appointment query to statuses; with none it adds no
// condition. It does not read its receiver; call it on any Appointment, such as
// the probe from ant.Fields.
func (Appointment) WithStatus(statuses ...AppointmentStatus) func(*ant.Query[Appointment]) *ant.Query[Appointment] {
	return func(q *ant.Query[Appointment]) *ant.Query[Appointment] {
		a := Appointments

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

// FeedEventableType returns the type that the feed events of an appointment
// store.
func (a Appointment) FeedEventableType() string {
	return "appointments"
}

// FeedEventRef returns the polymorphic identity for this appointment.
func (a Appointment) FeedEventRef() (id string, typ string) {
	return a.UID, a.FeedEventableType()
}

// FeedEventSubject returns the appointment as the subject of the event.
func (a Appointment) FeedEventSubject() (name, id, typ, url string) {
	return "Appointment", a.UID, a.FeedEventableType(), "/appointments/" + a.UID
}

// FeedEventTarget returns the patient as the target of the event.
func (a Appointment) FeedEventTarget() (name, id, typ, url string) {
	return a.Patient.Name, a.Patient.UID, "patients", "/patients/" + a.Patient.UID
}
