package appointment

import (
	"time"

	"miconsul/internal/models"
)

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
