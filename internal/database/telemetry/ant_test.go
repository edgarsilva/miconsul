package telemetry

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/skudra-go/ant"
	"go.opentelemetry.io/otel/attribute"
	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/log/embedded"
)

var errQuotesAValue = errors.New(`UNIQUE constraint failed: users.email "patient-secret"`)

type captureLogger struct {
	embedded.Logger
	records []otellog.Record
}

func (c *captureLogger) Emit(_ context.Context, r otellog.Record)                { c.records = append(c.records, r) }
func (c *captureLogger) Enabled(context.Context, otellog.EnabledParameters) bool { return true }

func TestAntLoggerEmitsDBQueryRecord(t *testing.T) {
	capture := &captureLogger{}
	logger := NewAntLogger(capture)
	st := &ant.Statement{SQL: "SELECT * FROM patients WHERE id = 42"}

	logger.After(context.Background(), st, ant.Outcome{Duration: 3 * time.Millisecond})

	if len(capture.records) != 1 {
		t.Fatalf("records: %d", len(capture.records))
	}
	attrs := map[string]attribute.Value{}
	capture.records[0].WalkAttributes(func(kv attribute.KeyValue) bool {
		attrs[string(kv.Key)] = kv.Value

		return true
	})
	if attrs["db_operation"].AsString() != "SELECT" {
		t.Fatalf("attributes: %v", attrs)
	}
	if _, ok := attrs["orm.name"]; ok {
		t.Fatal("record names an ORM")
	}
	if got := attrs["sql"].AsString(); got != "SELECT * FROM patients WHERE id = ?" {
		t.Fatalf("sql = %q", got)
	}
}

func TestAntLoggerKeepsValuesOutOfErrors(t *testing.T) {
	capture := &captureLogger{}
	logger := NewAntLogger(capture)

	logger.After(context.Background(), &ant.Statement{SQL: "INSERT INTO users (email) VALUES (?)"}, ant.Outcome{Err: errQuotesAValue})

	if len(capture.records) != 1 {
		t.Fatalf("records: %d", len(capture.records))
	}
	record := capture.records[0]
	if record.Severity() != otellog.SeverityError {
		t.Errorf("severity = %v, want error", record.Severity())
	}
	if err := record.Err(); err != nil && strings.Contains(err.Error(), "patient-secret") {
		t.Errorf("record error leaks a value: %q", err.Error())
	}
	record.WalkAttributes(func(kv attribute.KeyValue) bool {
		if strings.Contains(kv.Value.String(), "patient-secret") {
			t.Errorf("attribute %s leaks a value: %q", kv.Key, kv.Value.String())
		}

		return true
	})
}
