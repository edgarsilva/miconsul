package appointment

import (
	"time"

	"miconsul/internal/models"

	"github.com/skudra-go/ant"
)

// appointmentAssigner is implemented by every updates type: the assignments it writes, zero values included.
type appointmentAssigner interface {
	assignments() []ant.Assignment
}

type appointmentUpdates struct {
	BookedAt      time.Time
	RescheduledAt time.Time
	BookedYear    int
	BookedMonth   int
	BookedDay     int
	BookedHour    int
	BookedMinute  int
	Price         int
	ClinicID      uint
	PatientID     uint
	Duration      int
}

type appointmentCompleteUpdates struct {
	Status       models.AppointmentStatus
	DoneAt       time.Time
	Observations string
	Conclusions  string
	Summary      string
	Notes        string
}

type appointmentStartUpdates struct {
	Status models.AppointmentStatus
}

type appointmentSessionUpdates struct {
	Observations string
	Conclusions  string
	Summary      string
	Notes        string
}

type appointmentCancelUpdates struct {
	Status     models.AppointmentStatus
	CanceledAt time.Time
}

type appointmentPauseUpdates struct {
	Status    models.AppointmentStatus
	PendingAt time.Time
}

func (u appointmentUpdates) assignments() []ant.Assignment {
	a := ant.Fields[models.Appointment]()
	assignments := []ant.Assignment{
		ant.Set(&a.BookedAt, u.BookedAt.UTC()),
		ant.Set(&a.BookedYear, u.BookedYear),
		ant.Set(&a.BookedMonth, u.BookedMonth),
		ant.Set(&a.BookedDay, u.BookedDay),
		ant.Set(&a.BookedHour, u.BookedHour),
		ant.Set(&a.BookedMinute, u.BookedMinute),
		ant.Set(&a.Price, u.Price),
		ant.Set(&a.ClinicID, u.ClinicID),
		ant.Set(&a.PatientID, u.PatientID),
		ant.Set(&a.Duration, u.Duration),
	}
	if !u.RescheduledAt.IsZero() {
		assignments = append(assignments, ant.Set(&a.RescheduledAt, u.RescheduledAt.UTC()))
	}

	return assignments
}

func (u appointmentCompleteUpdates) assignments() []ant.Assignment {
	a := ant.Fields[models.Appointment]()

	return []ant.Assignment{
		ant.Set(&a.Status, u.Status),
		ant.Set(&a.DoneAt, u.DoneAt),
		ant.Set(&a.Observations, u.Observations),
		ant.Set(&a.Conclusions, u.Conclusions),
		ant.Set(&a.Summary, u.Summary),
		ant.Set(&a.Notes, u.Notes),
	}
}

func (u appointmentSessionUpdates) assignments() []ant.Assignment {
	a := ant.Fields[models.Appointment]()

	return []ant.Assignment{
		ant.Set(&a.Observations, u.Observations),
		ant.Set(&a.Conclusions, u.Conclusions),
		ant.Set(&a.Summary, u.Summary),
		ant.Set(&a.Notes, u.Notes),
	}
}

func (u appointmentStartUpdates) assignments() []ant.Assignment {
	a := ant.Fields[models.Appointment]()

	return []ant.Assignment{ant.Set(&a.Status, u.Status)}
}

func (u appointmentPauseUpdates) assignments() []ant.Assignment {
	a := ant.Fields[models.Appointment]()

	return []ant.Assignment{
		ant.Set(&a.Status, u.Status),
		ant.Set(&a.PendingAt, u.PendingAt),
	}
}

func (u appointmentCancelUpdates) assignments() []ant.Assignment {
	a := ant.Fields[models.Appointment]()

	return []ant.Assignment{
		ant.Set(&a.Status, u.Status),
		ant.Set(&a.CanceledAt, u.CanceledAt),
	}
}
