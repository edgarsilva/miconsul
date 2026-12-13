package appointment

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"miconsul/internal/models"

	"github.com/gofiber/fiber/v3/log"
)

func TestRecordFeedEventLogsFailures(t *testing.T) {
	svc, user, clinic, patient := newAppointmentServiceForTests(t)
	ctx := context.Background()

	apnt := models.Appointment{UserID: user.ID, ClinicID: clinic.ID, PatientID: patient.ID, BookedAt: time.Now().Add(time.Hour), Token: "tok_feed"}
	if err := svc.CreateAppointment(ctx, &apnt); err != nil {
		t.Fatalf("create appointment: %v", err)
	}

	err := svc.DB.GormDB().Exec(`CREATE TRIGGER test_force_feed_events_error BEFORE INSERT ON feed_events BEGIN SELECT RAISE(ABORT, 'forced feed event error'); END`).Error
	if err != nil {
		t.Fatalf("create feed events trigger: %v", err)
	}

	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	if err := svc.StartAppointmentSessionByID(ctx, user.ID, apnt.UID); err != nil {
		t.Fatalf("expected the appointment change to succeed despite the feed event, got %v", err)
	}
	if !strings.Contains(logs.String(), "record updated feed event for appointment "+apnt.UID) {
		t.Fatalf("expected the feed event failure to be logged, got %q", logs.String())
	}

	logs.Reset()
	svc.recordFeedEvent(ctx, user.ID, "missing_uid", models.EventActionDeleted)
	if logs.Len() != 0 {
		t.Fatalf("expected no log for an unknown appointment, got %q", logs.String())
	}
}
