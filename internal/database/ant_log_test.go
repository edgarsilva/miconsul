package database

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"miconsul/internal/lib/appenv"
	"miconsul/internal/models"

	"github.com/skudra-go/ant"
	"go.opentelemetry.io/otel/attribute"
	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/log/embedded"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

type captureLoggerProvider struct {
	embedded.LoggerProvider
	logger *captureLogger
}

func (p captureLoggerProvider) Logger(string, ...otellog.LoggerOption) otellog.Logger {
	return p.logger
}

type statementLog struct {
	record  otellog.Record
	traceID trace.TraceID
}

type captureLogger struct {
	embedded.Logger
	logs []statementLog
}

func (l *captureLogger) Emit(ctx context.Context, r otellog.Record) {
	l.logs = append(l.logs, statementLog{record: r, traceID: trace.SpanContextFromContext(ctx).TraceID()})
}

func (l *captureLogger) Enabled(context.Context, otellog.EnabledParameters) bool { return true }

func TestStatementLogRecords(t *testing.T) {
	logger := &captureLogger{}
	tracerProvider := sdktrace.NewTracerProvider()
	db, err := New(&appenv.Env{DBPath: filepath.Join(t.TempDir(), "log.sqlite")}, captureLoggerProvider{logger: logger}, tracerProvider, metricnoop.NewMeterProvider(), nil)
	if err != nil {
		t.Fatalf("new database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := ApplyMigrationsSilent(db); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	ana := models.User{Email: "ana@example.com", Password: "hash"}
	bob := models.User{Email: "bob@example.com", Password: "hash"}
	if err := db.Users.Insert(t.Context(), &ana); err != nil {
		t.Fatalf("insert ana: %v", err)
	}
	if err := db.Users.Insert(t.Context(), &bob); err != nil {
		t.Fatalf("insert bob: %v", err)
	}
	u := models.Users

	t.Run("a read carries its rows and the trace of its request", func(t *testing.T) {
		ctx, span := tracerProvider.Tracer("test").Start(t.Context(), "request")
		defer span.End()

		logger.logs = nil
		if _, err := db.Users.OrderBy(&u.ID).All(ctx); err != nil {
			t.Fatalf("read users: %v", err)
		}

		log := statementLogOf(t, logger, "SELECT")
		if got := attributesOf(log.record)["rows"].AsInt64(); got != 2 {
			t.Errorf("rows = %d, want 2", got)
		}
		if log.traceID != span.SpanContext().TraceID() {
			t.Errorf("trace ID = %s, want %s", log.traceID, span.SpanContext().TraceID())
		}
		if log.record.Severity() != otellog.SeverityDebug {
			t.Errorf("severity = %v, want debug", log.record.Severity())
		}
	})

	t.Run("an update that matches nothing carries zero rows", func(t *testing.T) {
		logger.logs = nil
		if _, err := db.Users.Where(ant.Eq(&u.Email, "nobody@example.com")).Update(t.Context(), ant.Set(&u.Name, "Nobody")); err != nil {
			t.Fatalf("update nobody: %v", err)
		}

		rows, ok := attributesOf(statementLogOf(t, logger, "UPDATE").record)["rows"]
		if !ok || rows.AsInt64() != 0 {
			t.Errorf("rows = %v (present %t), want 0", rows, ok)
		}
	})

	t.Run("a failed write is an error without its values", func(t *testing.T) {
		logger.logs = nil
		again := models.User{Email: ana.Email, Password: "secret-hash"}
		if err := db.Users.Insert(t.Context(), &again); !ant.IsUniqueViolation(err) {
			t.Fatalf("insert error = %v, want a unique violation", err)
		}

		log := statementLogOf(t, logger, "INSERT")
		if log.record.Severity() != otellog.SeverityError {
			t.Errorf("severity = %v, want error", log.record.Severity())
		}
		for key, value := range attributesOf(log.record) {
			for _, secret := range []string{ana.Email, "secret-hash"} {
				if strings.Contains(value.String(), secret) {
					t.Errorf("attribute %s holds a value: %q", key, value.String())
				}
			}
		}
	})
}

func statementLogOf(t *testing.T, logger *captureLogger, operation string) statementLog {
	t.Helper()

	for _, log := range logger.logs {
		if strings.HasPrefix(attributesOf(log.record)["sql"].AsString(), operation) {
			return log
		}
	}
	t.Fatalf("no %s record among %d", operation, len(logger.logs))

	return statementLog{}
}

func attributesOf(record otellog.Record) map[string]attribute.Value {
	attrs := map[string]attribute.Value{}
	record.WalkAttributes(func(kv attribute.KeyValue) bool {
		attrs[string(kv.Key)] = kv.Value

		return true
	})

	return attrs
}
