// Package dbtest opens databases for tests.
package dbtest

import (
	"path/filepath"
	"reflect"
	"testing"

	"miconsul/internal/database"
	"miconsul/internal/lib/appenv"
	"miconsul/internal/models"

	"github.com/skudra-go/ant"

	lognoop "go.opentelemetry.io/otel/log/noop"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

// New opens a SQLite database in a temporary directory, applies every
// migration and closes it when the test ends.
func New(t testing.TB) *database.Database {
	t.Helper()

	db, err := database.New(&appenv.Env{DBPath: filepath.Join(t.TempDir(), "test.sqlite")}, lognoop.NewLoggerProvider(), tracenoop.NewTracerProvider(), metricnoop.NewMeterProvider(), nil)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	if err := database.ApplyMigrationsSilent(db); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	return db
}

// Insert stores rows through table as they are, without running the rules of the
// model. It gives each row without a UID a generated one, and fails the test when
// the insert fails.
func Insert[T any](t testing.TB, table *ant.Table[T], rows ...*T) {
	t.Helper()

	for _, row := range rows {
		uid := reflect.ValueOf(row).Elem().FieldByName("UID")
		if uid.IsValid() && uid.Kind() == reflect.String && uid.String() == "" {
			uid.SetString(models.NewUID())
		}
	}

	if err := table.Insert(ant.WithoutHooks(t.Context()), rows...); err != nil {
		t.Fatalf("insert %T: %v", rows, err)
	}
}
