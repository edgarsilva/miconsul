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
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func runTracer(t *testing.T, st *ant.Statement, outcome ant.Outcome) (map[string]attribute.Value, sdktrace.ReadOnlySpan) {
	t.Helper()

	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	tracer := NewAntTracer(provider, attribute.String("db.namespace", "app.db"))

	ctx, err := tracer.Before(context.Background(), st)
	if err != nil {
		t.Fatal(err)
	}
	tracer.After(ctx, st, outcome)

	spans := recorder.Ended()
	if len(spans) != 1 {
		t.Fatalf("ended spans: %d", len(spans))
	}

	got := map[string]attribute.Value{"name": attribute.StringValue(spans[0].Name())}
	for _, a := range spans[0].Attributes() {
		got[string(a.Key)] = a.Value
	}
	return got, spans[0]
}

func TestAntTracerNamesSpansAfterTheOperation(t *testing.T) {
	cases := map[string]string{
		"SELECT * FROM patients WHERE uid = ?":      "db.select",
		"/* x */ SELECT 1":                          "db.select",
		"INSERT INTO patients (name) VALUES (?)":    "db.insert",
		"UPDATE patients SET name = ? WHERE id = ?": "db.update",
		"DELETE FROM patients WHERE id = ?":         "db.delete",
		"SAVEPOINT ant_sp_1":                        "db.savepoint",
		"PRAGMA foreign_keys = ON":                  "db.query",
		"WITH a AS (SELECT 1) SELECT * FROM a":      "db.select",
	}
	for query, want := range cases {
		got, _ := runTracer(t, &ant.Statement{SQL: query}, ant.Outcome{Err: errors.New("x")})
		if got["name"].AsString() != want {
			t.Errorf("span for %q = %q, want %q", query, got["name"].AsString(), want)
		}
	}
}

func TestAntTracerAttributes(t *testing.T) {
	got, _ := runTracer(t, &ant.Statement{SQL: "SELECT * FROM patients WHERE uid = ?", Args: []any{"secret"}}, ant.Outcome{Err: errors.New("x")})

	want := map[string]string{
		"orm.name":           "ant",
		"db.system":          "sqlite",
		"db.system.name":     "sqlite",
		"db.namespace":       "app.db",
		"db.collection.name": "patients",
		"db.operation.name":  "select",
		"db.query.text":      "SELECT * FROM patients WHERE uid = ?",
	}
	for key, value := range want {
		if got[key].AsString() != value {
			t.Errorf("%s = %q, want %q", key, got[key].AsString(), value)
		}
	}
	if _, ok := got["db.query.parameter.1"]; ok {
		t.Fatal("a value reached the span")
	}
}

var errQuotesAValue = errors.New(`UNIQUE constraint failed: users.email "patient-secret"`)

func TestAntTracerKeepsValuesOutOfErrors(t *testing.T) {
	_, span := runTracer(t, &ant.Statement{SQL: "INSERT INTO users (email) VALUES (?)"}, ant.Outcome{Err: errQuotesAValue})

	if strings.Contains(span.Status().Description, "patient-secret") {
		t.Errorf("span status leaks a value: %q", span.Status().Description)
	}
	for _, event := range span.Events() {
		for _, a := range event.Attributes {
			if strings.Contains(a.Value.String(), "patient-secret") {
				t.Errorf("span event %s leaks a value: %q", a.Key, a.Value.String())
			}
		}
	}
	if span.Status().Description == "" {
		t.Error("span status lost the error")
	}
}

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
	if attrs["orm.name"].AsString() != "ant" || attrs["db_operation"].AsString() != "SELECT" {
		t.Fatalf("attributes: %v", attrs)
	}
	if _, ok := attrs["rows"]; ok {
		t.Fatal("ant reports no row count")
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
