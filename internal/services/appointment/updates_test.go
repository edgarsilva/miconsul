package appointment

import (
	"testing"
	"time"
)

func TestUpdateAppointmentKeepsRescheduledAtUnlessSet(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	apnt := seedAppointment(t, svc, user, clinic, patient, "tok_rescheduled", time.Now().Add(time.Hour))
	moved := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	updates := appointmentUpdates{BookedAt: moved, Duration: 30, Price: 500_00, ClinicID: clinic.ID, PatientID: patient.ID}

	for _, rescheduledAt := range []time.Time{moved, {}} {
		updates.RescheduledAt = rescheduledAt
		if err := svc.UpdateAppointmentByID(t.Context(), user.ID, apnt.UID, updates); err != nil {
			t.Fatalf("update appointment: %v", err)
		}
		got, err := svc.TakeAppointmentByUIDAndUserID(t.Context(), user.ID, apnt.UID)
		if err != nil || !got.RescheduledAt.Equal(moved) {
			t.Errorf("RescheduledAt = %v, %v after writing %v, want %v", got.RescheduledAt, err, rescheduledAt, moved)
		}
	}
}
