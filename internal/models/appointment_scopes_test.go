package models_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"miconsul/internal/database/dbtest"
	"miconsul/internal/lib/libtime"
	"miconsul/internal/models"

	"gorm.io/gorm"
)

func TestAppointmentBookedInMatchesUTCStorage(t *testing.T) {
	db := dbtest.New(t)

	start, end := libtime.TimeframeBounds(time.Now(), models.DefaultTimezone, libtime.TimeframeDay)
	bookings := map[string]time.Time{
		"start of the day":     start,
		"last second":          end.Add(-time.Second),
		"before the day began": start.Add(-time.Second),
		"start of next day":    end,
	}
	for name, bookedAt := range bookings {
		createAppointment(t, db.DB, models.Appointment{BookedAt: bookedAt, Token: "tok_" + name})
	}

	rows, err := db.Ant.Appointments.Scope(models.Appointment{}.BookedIn(libtime.TimeframeDay)).All(t.Context())
	if err != nil {
		t.Fatalf("find appointments: %v", err)
	}

	got := []string{}
	for _, row := range rows {
		got = append(got, row.Token)
	}
	slices.Sort(got)
	if want := []string{"tok_last second", "tok_start of the day"}; !slices.Equal(got, want) {
		t.Fatalf("booked today = %v, want %v", got, want)
	}
}

func TestAppointmentWithStatus(t *testing.T) {
	db := dbtest.New(t)

	for i, status := range []models.AppointmentStatus{models.AppointmentPending, models.AppointmentConfirmed, models.AppointmentDone, models.AppointmentCanceled} {
		createAppointment(t, db.DB, models.Appointment{Status: status, Token: fmt.Sprintf("tok_status_%d", i)})
	}

	statusesOf := func(statuses ...models.AppointmentStatus) []string {
		t.Helper()

		rows, err := db.Ant.Appointments.Scope(models.Appointment{}.WithStatus(statuses...)).All(t.Context())
		if err != nil {
			t.Fatalf("find appointments: %v", err)
		}

		got := []string{}
		for _, row := range rows {
			got = append(got, string(row.Status))
		}
		slices.Sort(got)

		return got
	}

	if got := statusesOf(); len(got) != 4 {
		t.Fatalf("without statuses got %v, want all four appointments", got)
	}
	got := statusesOf(models.AppointmentConfirmed, models.AppointmentPending)
	if want := []string{"confirmed", "pending"}; !slices.Equal(got, want) {
		t.Fatalf("with two statuses got %v, want %v", got, want)
	}
}

func createAppointment(t *testing.T, db *gorm.DB, appointment models.Appointment) {
	t.Helper()

	appointment.UserID, appointment.ClinicID, appointment.PatientID = 1, 1, 1
	if appointment.BookedAt.IsZero() {
		appointment.BookedAt = time.Now()
	}
	if err := gorm.G[models.Appointment](db).Create(t.Context(), &appointment); err != nil {
		t.Fatalf("create appointment: %v", err)
	}
}
