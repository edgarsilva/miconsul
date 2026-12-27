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
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

type captureLoggerProvider struct {
	embedded.LoggerProvider
	logger *captureLogger
}

func (p captureLoggerProvider) Logger(string, ...otellog.LoggerOption) otellog.Logger {
	return p.logger
}

type captureLogger struct {
	embedded.Logger
	records []otellog.Record
}

func (l *captureLogger) Emit(_ context.Context, r otellog.Record)                { l.records = append(l.records, r) }
func (l *captureLogger) Enabled(context.Context, otellog.EnabledParameters) bool { return true }

func TestDBQueryRecordsCountRows(t *testing.T) {
	logger := &captureLogger{}
	db, err := New(&appenv.Env{DBPath: filepath.Join(t.TempDir(), "rows.sqlite")}, captureLoggerProvider{logger: logger}, tracenoop.NewTracerProvider(), metricnoop.NewMeterProvider(), nil)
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
	logger.records = nil
	if _, err := db.Users.OrderBy(&u.ID).All(t.Context()); err != nil {
		t.Fatalf("read users: %v", err)
	}
	if got := rowsOf(t, logger, "SELECT"); got != 2 {
		t.Errorf("rows read = %d, want 2", got)
	}

	logger.records = nil
	if _, err := db.Users.Where(ant.Eq(&u.Email, "nobody@example.com")).Update(t.Context(), ant.Set(&u.Name, "Nobody")); err != nil {
		t.Fatalf("update nobody: %v", err)
	}
	if got := rowsOf(t, logger, "UPDATE"); got != 0 {
		t.Errorf("rows updated = %d, want 0", got)
	}
}

func rowsOf(t *testing.T, logger *captureLogger, operation string) int64 {
	t.Helper()

	for _, record := range logger.records {
		attrs := map[string]attribute.Value{}
		record.WalkAttributes(func(kv attribute.KeyValue) bool {
			attrs[string(kv.Key)] = kv.Value

			return true
		})
		if !strings.HasPrefix(attrs["sql"].AsString(), operation) {
			continue
		}
		rows, ok := attrs["rows"]
		if !ok {
			t.Fatalf("%s record has no rows attribute: %v", operation, attrs)
		}

		return rows.AsInt64()
	}
	t.Fatalf("no %s record among %d", operation, len(logger.records))

	return 0
}
