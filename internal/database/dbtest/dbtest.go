// Package dbtest opens databases for tests.
package dbtest

import (
	"path/filepath"
	"testing"

	"miconsul/internal/database"
	"miconsul/internal/lib/appenv"

	lognoop "go.opentelemetry.io/otel/log/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

// New opens a SQLite database in a temporary directory, applies every
// migration and closes it when the test ends.
func New(t testing.TB) *database.Database {
	t.Helper()

	db, err := database.New(&appenv.Env{DBPath: filepath.Join(t.TempDir(), "test.sqlite")}, lognoop.NewLoggerProvider(), tracenoop.NewTracerProvider(), nil)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	if err := database.ApplyMigrationsSilent(db); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	return db
}
