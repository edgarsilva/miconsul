package models

import (
	"time"

	"miconsul/internal/lib/libtime"

	"github.com/skudra-go/ant"
)

// AppointmentBookedIn limits an appointment query to those booked in the
// timeframe that contains now.
func AppointmentBookedIn(timeframe libtime.Timeframe) func(*ant.Query[Appointment]) *ant.Query[Appointment] {
	return func(q *ant.Query[Appointment]) *ant.Query[Appointment] {
		a := ant.Fields[Appointment]()
		start, end := libtime.TimeframeBounds(time.Now(), DefaultTimezone, timeframe)

		return q.Where(ant.Gte(&a.BookedAt, start.UTC()), ant.Lt(&a.BookedAt, end.UTC()))
	}
}

// AppointmentWithStatus limits an appointment query to statuses; with none it
// adds no condition.
func AppointmentWithStatus(statuses ...AppointmentStatus) func(*ant.Query[Appointment]) *ant.Query[Appointment] {
	return func(q *ant.Query[Appointment]) *ant.Query[Appointment] {
		a := ant.Fields[Appointment]()

		return q.When(len(statuses) > 0, func(q *ant.Query[Appointment]) *ant.Query[Appointment] {
			return q.Where(ant.In(&a.Status, statuses...))
		})
	}
}
