package appointment

import (
	"testing"
	"time"
)

func TestAppointmentUpdatesAssignments(t *testing.T) {
	without := len(appointmentUpdates{}.assignments())
	with := len(appointmentUpdates{RescheduledAt: time.Now()}.assignments())
	if with != without+1 {
		t.Fatalf("RescheduledAt must be written only when set: %d assignments without, %d with", without, with)
	}
}
