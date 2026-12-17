package appointment

import (
	"time"

	"miconsul/internal/models"

	"github.com/skudra-go/ant"
)

// appointmentAssigner is an updates type that lists its own assignments, zero values included.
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

// validate applies the rules of the booking form's fields to the updates.
func (u appointmentUpdates) validate() error {
	return models.Appointment{
		ClinicID:  u.ClinicID,
		PatientID: u.PatientID,
		BookedAt:  u.BookedAt,
		Duration:  u.Duration,
		Price:     u.Price,
	}.ValidateForm()
}

func (u appointmentCompleteUpdates) assignments() []ant.Assignment {
	a := models.Appointments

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
	a := models.Appointments

	return []ant.Assignment{
		ant.Set(&a.Observations, u.Observations),
		ant.Set(&a.Conclusions, u.Conclusions),
		ant.Set(&a.Summary, u.Summary),
		ant.Set(&a.Notes, u.Notes),
	}
}

func (u appointmentStartUpdates) assignments() []ant.Assignment {

	return []ant.Assignment{ant.Set(&models.Appointments.Status, u.Status)}
}

func (u appointmentPauseUpdates) assignments() []ant.Assignment {
	a := models.Appointments

	return []ant.Assignment{
		ant.Set(&a.Status, u.Status),
		ant.Set(&a.PendingAt, u.PendingAt),
	}
}

func (u appointmentCancelUpdates) assignments() []ant.Assignment {
	a := models.Appointments

	return []ant.Assignment{
		ant.Set(&a.Status, u.Status),
		ant.Set(&a.CanceledAt, u.CanceledAt),
	}
}
