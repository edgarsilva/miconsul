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

func TestAppointmentBookedInQueryMatchesUTCStorage(t *testing.T) {
	db := dbtest.New(t)

	mx, err := time.LoadLocation(models.DefaultTimezone)
	if err != nil {
		t.Fatalf("load %s: %v", models.DefaultTimezone, err)
	}
	now := time.Date(2026, 10, 28, 20, 30, 0, 0, mx)

	bookings := map[string]time.Time{
		"start of the day":   time.Date(2026, 10, 28, 0, 0, 0, 0, mx),
		"tonight":            time.Date(2026, 10, 28, 21, 0, 0, 0, mx),
		"last minute":        time.Date(2026, 10, 28, 23, 59, 59, 0, mx),
		"yesterday late":     time.Date(2026, 10, 27, 23, 59, 59, 0, mx),
		"start of tomorrow":  time.Date(2026, 10, 29, 0, 0, 0, 0, mx),
		"tomorrow afternoon": time.Date(2026, 10, 29, 15, 0, 0, 0, mx),
	}
	for name, bookedAt := range bookings {
		createAppointment(t, db.DB, models.Appointment{BookedAt: bookedAt, Token: "tok_" + name})
	}

	count, err := db.Ant.Appointments.
		Scope(models.AppointmentBookedInQueryAt(libtime.TimeframeDay, now)).
		Count(t.Context())
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 3 {
		t.Fatalf("booked today = %d, want 3 (start of the day, tonight, last minute)", count)
	}
}

func TestAppointmentWithStatusQuery(t *testing.T) {
	db := dbtest.New(t)

	for i, status := range []models.AppointmentStatus{models.AppointmentPending, models.AppointmentConfirmed, models.AppointmentDone, models.AppointmentCanceled} {
		createAppointment(t, db.DB, models.Appointment{Status: status, Token: fmt.Sprintf("tok_status_%d", i)})
	}

	statusesOf := func(statuses ...models.AppointmentStatus) []string {
		t.Helper()

		rows, err := db.Ant.Appointments.Scope(models.AppointmentWithStatusQuery(statuses...)).All(t.Context())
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
