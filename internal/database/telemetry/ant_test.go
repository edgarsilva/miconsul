package telemetry

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/skudra-go/ant"
	"go.opentelemetry.io/otel/attribute"
	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/log/embedded"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func runTracer(t *testing.T, showValues bool, st *ant.Statement, outcome ant.Outcome) map[string]attribute.Value {
	t.Helper()

	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	tracer := NewAntTracer(provider, showValues, attribute.String("db.namespace", "app.db"))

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
	return got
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
		got := runTracer(t, false, &ant.Statement{SQL: query}, ant.Outcome{Err: errors.New("x")})
		if got["name"].AsString() != want {
			t.Errorf("span for %q = %q, want %q", query, got["name"].AsString(), want)
		}
	}
}

func TestAntTracerAttributes(t *testing.T) {
	got := runTracer(t, false, &ant.Statement{SQL: "SELECT * FROM patients WHERE uid = ?", Args: []any{"secret"}}, ant.Outcome{Err: errors.New("x")})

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
		t.Fatal("a value reached the span with showValues off")
	}
}

func TestAntTracerShowsValuesWhenAsked(t *testing.T) {
	got := runTracer(t, true, &ant.Statement{SQL: "SELECT 1 WHERE a = ? AND b = ?", Args: []any{"x", 7}}, ant.Outcome{Err: errors.New("x")})

	if got["db.query.parameter.1"].AsString() != "x" || got["db.query.parameter.2"].AsString() != "7" {
		t.Fatalf("parameters: %v %v", got["db.query.parameter.1"], got["db.query.parameter.2"])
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
