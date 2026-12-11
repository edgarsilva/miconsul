package database

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"miconsul/internal/lib/appenv"
	"miconsul/internal/models"

	"github.com/skudra-go/ant"
	"go.opentelemetry.io/otel/codes"
	lognoop "go.opentelemetry.io/otel/log/noop"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

func TestSQLiteDSNAddsDefaultsForFilePath(t *testing.T) {
	dsn := sqliteDSN("database/app.sqlite", nil)

	base, params := splitDSN(t, dsn)
	if base != "database/app.sqlite" {
		t.Fatalf("expected base path database/app.sqlite, got %q", base)
	}

	assertDefaultPragmas(t, params)
}

func TestSQLiteDSNKeepsFileURIOptions(t *testing.T) {
	dsn := sqliteDSN("file:miconsul_test", SQLiteOptions{"mode": "memory", "cache": "shared"})

	base, params := splitDSN(t, dsn)
	if base != "file:miconsul_test" {
		t.Fatalf("expected base path file:miconsul_test, got %q", base)
	}

	if got := params.Get("mode"); got != "memory" {
		t.Fatalf("expected mode=memory, got %q", got)
	}
	if got := params.Get("cache"); got != "shared" {
		t.Fatalf("expected cache=shared, got %q", got)
	}

	assertDefaultPragmas(t, params)
}

func TestSQLiteDSNMergesExistingQueryWithoutDuplicates(t *testing.T) {
	dsn := sqliteDSN("database/app.sqlite?cache=private&_busy_timeout=9000", nil)

	_, params := splitDSN(t, dsn)
	if got := params.Get("cache"); got != "private" {
		t.Fatalf("expected cache=private, got %q", got)
	}
	if got := params.Get("_busy_timeout"); got != "9000" {
		t.Fatalf("expected _busy_timeout=9000, got %q", got)
	}
	if got := len(params["_busy_timeout"]); got != 1 {
		t.Fatalf("expected no duplicate _busy_timeout key, got %d entries", got)
	}
	if got := len(params["_journal_mode"]); got != 1 {
		t.Fatalf("expected no duplicate _journal_mode key, got %d entries", got)
	}
}

func TestSQLiteDSNAppliesOptionOverrides(t *testing.T) {
	dsn := sqliteDSN("database/app.sqlite", SQLiteOptions{"_busy_timeout": "3000", "cache": "shared"})

	_, params := splitDSN(t, dsn)
	if got := params.Get("_busy_timeout"); got != "3000" {
		t.Fatalf("expected _busy_timeout=3000, got %q", got)
	}
	if got := params.Get("cache"); got != "shared" {
		t.Fatalf("expected cache=shared, got %q", got)
	}
}

func TestSQLiteDSNUsesDefaultPathWhenBlank(t *testing.T) {
	dsn := sqliteDSN("   ", nil)
	base, params := splitDSN(t, dsn)
	if base != "database/app.sqlite" {
		t.Fatalf("expected default base path, got %q", base)
	}
	assertDefaultPragmas(t, params)
}

func TestSQLiteDSNIgnoresBlankOptionKeysAndValues(t *testing.T) {
	dsn := sqliteDSN("database/app.sqlite", SQLiteOptions{"": "x", "cache": "", "mode": "memory"})
	_, params := splitDSN(t, dsn)
	if got := params.Get("mode"); got != "memory" {
		t.Fatalf("expected mode override to memory, got %q", got)
	}
	if got := params.Get("cache"); got != "" {
		t.Fatalf("expected blank cache option to be ignored, got %q", got)
	}
}

var wantPragmas = map[string]string{
	"_journal_mode":       "WAL",
	"_synchronous":        "NORMAL",
	"_busy_timeout":       "10000",
	"_cache_size":         "-16384",
	"_temp_store":         "MEMORY",
	"_wal_autocheckpoint": "1000",
	"_journal_size_limit": "67108864",
	"_mmap_size":          "268435456",
	"_txlock":             "immediate",
}

func splitDSN(t *testing.T, dsn string) (string, url.Values) {
	t.Helper()

	base, rawQuery, found := strings.Cut(dsn, "?")
	if !found {
		t.Fatalf("expected query string in DSN: %q", dsn)
	}

	params, err := url.ParseQuery(rawQuery)
	if err != nil {
		t.Fatalf("parse query: %v", err)
	}

	return base, params
}

func assertDefaultPragmas(t *testing.T, params url.Values) {
	t.Helper()

	for key, value := range wantPragmas {
		if got := params.Get(key); got != value {
			t.Fatalf("expected %s=%s, got %q", key, value, got)
		}
	}
}

func TestNewTracesQueriesWithInjectedProvider(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))

	db, err := New(&appenv.Env{DBPath: filepath.Join(t.TempDir(), "trace.sqlite")}, lognoop.NewLoggerProvider(), tp, nil)
	if err != nil {
		t.Fatalf("new database: %v", err)
	}
	defer func() { _ = db.Close() }()

	if err := db.Exec("SELECT 1").Error; err != nil {
		t.Fatalf("exec query: %v", err)
	}

	if len(recorder.Ended()) == 0 {
		t.Fatal("expected a query span from the injected tracer provider")
	}
}

func TestNewNamesQuerySpansForTheDatabaseNotTheORM(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))

	db, err := New(&appenv.Env{DBPath: filepath.Join(t.TempDir(), "names.sqlite")}, lognoop.NewLoggerProvider(), tp, nil)
	if err != nil {
		t.Fatalf("new database: %v", err)
	}
	defer func() { _ = db.Close() }()

	if err := db.Exec("CREATE TABLE things (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')").Error; err != nil {
		t.Fatalf("create table: %v", err)
	}
	if err := db.Exec("INSERT INTO things (name) VALUES ('a')").Error; err != nil {
		t.Fatalf("insert: %v", err)
	}
	var count int64
	if err := db.Table("things").Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}

	names := map[string]bool{}
	for _, span := range recorder.Ended() {
		names[span.Name()] = true
		if strings.Contains(strings.ToLower(span.Name()), "gorm") {
			t.Fatalf("span %q names the ORM", span.Name())
		}
		orm := ""
		for _, attr := range span.Attributes() {
			if string(attr.Key) == "orm.name" {
				orm = attr.Value.AsString()
			}
		}
		if orm != "gorm" {
			t.Fatalf("span %q orm.name = %q, want gorm", span.Name(), orm)
		}
	}
	for _, want := range []string{"db.query", "db.insert", "db.select"} {
		if !names[want] {
			t.Fatalf("expected a %s span, got %v", want, names)
		}
	}
}

func TestNewAppliesPoolLimits(t *testing.T) {
	env := &appenv.Env{
		DBPath:         filepath.Join(t.TempDir(), "pool.sqlite"),
		DBMaxOpenConns: 7,
		DBMaxIdleConns: 3,
	}

	db, err := New(env, lognoop.NewLoggerProvider(), tracenoop.NewTracerProvider(), nil)
	if err != nil {
		t.Fatalf("new database: %v", err)
	}
	defer func() { _ = db.Close() }()

	sqlDB, err := db.SQLDB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	if got := sqlDB.Stats().MaxOpenConnections; got != 7 {
		t.Fatalf("max open connections = %d, want 7", got)
	}
}

func TestNewKeepsDriverDefaultsWhenPoolLimitsUnset(t *testing.T) {
	env := &appenv.Env{DBPath: filepath.Join(t.TempDir(), "pool.sqlite")}

	db, err := New(env, lognoop.NewLoggerProvider(), tracenoop.NewTracerProvider(), nil)
	if err != nil {
		t.Fatalf("new database: %v", err)
	}
	defer func() { _ = db.Close() }()

	sqlDB, err := db.SQLDB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	if got := sqlDB.Stats().MaxOpenConnections; got != 0 {
		t.Fatalf("max open connections = %d, want 0 (unlimited)", got)
	}
}

func TestNewStampsTimestampsInUTC(t *testing.T) {
	mx, err := time.LoadLocation("America/Mexico_City")
	if err != nil {
		t.Fatalf("load location: %v", err)
	}
	local := time.Local
	time.Local = mx
	t.Cleanup(func() { time.Local = local })

	db, err := New(&appenv.Env{DBPath: filepath.Join(t.TempDir(), "stamps.sqlite")}, lognoop.NewLoggerProvider(), tracenoop.NewTracerProvider(), nil)
	if err != nil {
		t.Fatalf("new database: %v", err)
	}
	defer func() { _ = db.Close() }()

	if err := db.Exec("CREATE TABLE stamps (id INTEGER PRIMARY KEY, created_at DATETIME, updated_at DATETIME)").Error; err != nil {
		t.Fatalf("create table: %v", err)
	}
	type stamp struct {
		ID        uint
		CreatedAt time.Time
		UpdatedAt time.Time
	}
	if err := db.Table("stamps").Create(&stamp{}).Error; err != nil {
		t.Fatalf("create stamp: %v", err)
	}

	var createdAt, updatedAt string
	if err := db.Raw("SELECT CAST(created_at AS TEXT), CAST(updated_at AS TEXT) FROM stamps").Row().Scan(&createdAt, &updatedAt); err != nil {
		t.Fatalf("read stamps: %v", err)
	}
	for _, v := range []string{createdAt, updatedAt} {
		if !strings.HasSuffix(v, "+00:00") {
			t.Errorf("timestamp %q is not stored in UTC", v)
		}
	}
}

func TestNewSkipsDefaultTransaction(t *testing.T) {
	db, err := New(&appenv.Env{DBPath: filepath.Join(t.TempDir(), "tx.sqlite")}, lognoop.NewLoggerProvider(), tracenoop.NewTracerProvider(), nil)
	if err != nil {
		t.Fatalf("new database: %v", err)
	}
	defer func() { _ = db.Close() }()

	if !db.Config.SkipDefaultTransaction {
		t.Fatal("expected default transactions to be skipped")
	}
}

func TestNewRequiresTracerProvider(t *testing.T) {
	if _, err := New(&appenv.Env{DBPath: filepath.Join(t.TempDir(), "x.sqlite")}, lognoop.NewLoggerProvider(), nil, nil); err == nil {
		t.Fatal("expected nil tracer provider error")
	}
}

func TestNewGormLoggerAndDatabaseHelpers(t *testing.T) {
	devLogger := NewGormLogger(&appenv.Env{Environment: appenv.EnvironmentDevelopment}, lognoop.Logger{})
	if devLogger == nil {
		t.Fatalf("expected development logger")
	}

	prodLogger := NewGormLogger(&appenv.Env{Environment: appenv.EnvironmentProduction}, lognoop.Logger{})
	if prodLogger == nil {
		t.Fatalf("expected production logger")
	}

	if err := ApplyMigrations(nil); err == nil {
		t.Fatalf("expected migrations to fail for nil database")
	}
	if err := ApplyMigrationsSilent(&Database{}); err == nil {
		t.Fatalf("expected silent migrations to fail for nil sql handle")
	}

	if _, err := New(nil, lognoop.NewLoggerProvider(), tracenoop.NewTracerProvider(), nil); err == nil {
		t.Fatalf("expected New to fail with nil env")
	}

	d := &Database{}
	if d.GormDB() != nil {
		t.Fatalf("expected nil gorm db for empty database wrapper")
	}
}

func TestDatabaseNilReceiverMethods(t *testing.T) {
	for name, d := range map[string]*Database{"nil receiver": nil, "empty wrapper": {}} {
		t.Run(name, func(t *testing.T) {
			sqlDB, err := d.SQLDB()
			if !errors.Is(err, ErrNoDatabase) {
				t.Fatalf("expected SQLDB to return ErrNoDatabase, got %v", err)
			}
			if sqlDB != nil {
				t.Fatalf("expected nil sql db handle")
			}

			if err := d.Close(); err != nil {
				t.Fatalf("expected Close to be a no-op, got %v", err)
			}
		})
	}
}

func TestSQLiteDSNTransactionsTakeTheWriteLockOnBegin(t *testing.T) {
	dsn := sqliteDSN(filepath.Join(t.TempDir(), "txlock.sqlite"), SQLiteOptions{"_busy_timeout": "100"})

	first, err := sql.Open("sqlite3", dsn)
	if err != nil {
		t.Fatalf("open first pool: %v", err)
	}
	t.Cleanup(func() { _ = first.Close() })

	second, err := sql.Open("sqlite3", dsn)
	if err != nil {
		t.Fatalf("open second pool: %v", err)
	}
	t.Cleanup(func() { _ = second.Close() })

	tx, err := first.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatalf("begin first transaction: %v", err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })

	if blocked, err := second.BeginTx(t.Context(), nil); err == nil {
		_ = blocked.Rollback()
		t.Fatal("expected the second BEGIN to wait for the write lock and time out")
	}
}

func TestNewMasksQueryValuesOutsideDevelopment(t *testing.T) {
	run := func(t *testing.T, env *appenv.Env) string {
		t.Helper()

		recorder := tracetest.NewSpanRecorder()
		tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
		env.DBPath = filepath.Join(t.TempDir(), "mask.sqlite")

		db, err := New(env, lognoop.NewLoggerProvider(), tp, nil)
		if err != nil {
			t.Fatalf("new database: %v", err)
		}
		defer func() { _ = db.Close() }()

		if err := db.Exec("SELECT ?", "patient-secret").Error; err != nil {
			t.Fatalf("exec query: %v", err)
		}

		for _, span := range recorder.Ended() {
			for _, attr := range span.Attributes() {
				if string(attr.Key) == "db.query.text" {
					return attr.Value.AsString()
				}
			}
		}
		t.Fatal("no query text recorded")
		return ""
	}

	if got := run(t, &appenv.Env{}); strings.Contains(got, "patient-secret") {
		t.Fatalf("query text leaks a value: %q", got)
	}
	if got := run(t, &appenv.Env{Environment: appenv.EnvironmentDevelopment}); !strings.Contains(got, "patient-secret") {
		t.Fatalf("development query text should show values: %q", got)
	}
}

func TestNewTracesAntStatementsWithTheSameSpanNames(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))

	db, err := New(&appenv.Env{DBPath: filepath.Join(t.TempDir(), "ant.sqlite")}, lognoop.NewLoggerProvider(), tp, nil)
	if err != nil {
		t.Fatalf("new database: %v", err)
	}
	defer func() { _ = db.Close() }()

	if err := db.Exec("CREATE TABLE things (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')").Error; err != nil {
		t.Fatalf("create table: %v", err)
	}
	if _, err := ant.Raw[struct{ N int }](db.Ant, "SELECT COUNT(*) AS n FROM things").All(context.Background()); err != nil {
		t.Fatalf("ant select: %v", err)
	}

	found := false
	for _, span := range recorder.Ended() {
		for _, attr := range span.Attributes() {
			if string(attr.Key) == "orm.name" && attr.Value.AsString() == "ant" {
				found = span.Name() == "db.select"
			}
		}
	}
	if !found {
		t.Fatal("no db.select span tagged orm.name=ant")
	}
}

func TestAntStdoutLoggerShowsValuesOnlyInDevelopment(t *testing.T) {
	run := func(environment appenv.Environment) string {
		out := captureStdout(t, func() {
			db, err := New(&appenv.Env{Environment: environment, DBPath: filepath.Join(t.TempDir(), "log.sqlite")}, lognoop.NewLoggerProvider(), tracenoop.NewTracerProvider(), nil)
			if err != nil {
				t.Fatalf("new database: %v", err)
			}
			defer func() { _ = db.Close() }()

			if err := db.Exec("CREATE TABLE things (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')").Error; err != nil {
				t.Fatalf("create table: %v", err)
			}
			if _, err := ant.Raw[struct{ N int }](db.Ant, "SELECT COUNT(*) AS n FROM things WHERE name = ?", "needle").All(context.Background()); err != nil {
				t.Fatalf("ant select: %v", err)
			}
		})

		return out
	}

	if out := run(appenv.EnvironmentDevelopment); !strings.Contains(out, "needle") {
		t.Fatalf("development output has no values: %q", out)
	}
	if out := run(appenv.EnvironmentProduction); strings.Contains(out, "needle") || strings.Contains(out, "ant: statement") {
		t.Fatalf("production logged a routine statement: %q", out)
	}
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = original }()

	fn()

	_ = w.Close()
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

func TestSetStatementLogLevelKeepsOnlyFailedStatements(t *testing.T) {
	out := captureStdout(t, func() {
		db, err := New(&appenv.Env{Environment: appenv.EnvironmentDevelopment, DBPath: filepath.Join(t.TempDir(), "level.sqlite")}, lognoop.NewLoggerProvider(), tracenoop.NewTracerProvider(), nil)
		if err != nil {
			t.Fatalf("new database: %v", err)
		}
		defer func() { _ = db.Close() }()

		if err := db.Exec("CREATE TABLE things (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')").Error; err != nil {
			t.Fatalf("create table: %v", err)
		}

		db.SetStatementLogLevel(slog.LevelError)
		if _, err := ant.Raw[struct{ N int }](db.Ant, "SELECT COUNT(*) AS n FROM things WHERE name = ?", "routine").All(context.Background()); err != nil {
			t.Fatalf("ant select: %v", err)
		}
		if _, err := ant.Raw[struct{ N int }](db.Ant, "SELECT COUNT(*) AS n FROM missing_table WHERE name = ?", "failing").All(context.Background()); err == nil {
			t.Fatal("expected the select on a missing table to fail")
		}
	})

	if strings.Contains(out, "routine") {
		t.Fatalf("a routine statement was logged at the error level: %q", out)
	}
	if !strings.Contains(out, "missing_table") {
		t.Fatalf("a failed statement was not logged at the error level: %q", out)
	}
}

func TestGormAndAntNameTheSameStatementTheSame(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))

	db, err := New(&appenv.Env{DBPath: filepath.Join(t.TempDir(), "same.sqlite")}, lognoop.NewLoggerProvider(), tp, nil)
	if err != nil {
		t.Fatalf("new database: %v", err)
	}
	defer func() { _ = db.Close() }()

	if err := db.Exec("CREATE TABLE things (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')").Error; err != nil {
		t.Fatalf("create table: %v", err)
	}

	statements := map[string]string{
		"db.insert": "INSERT INTO things (name) VALUES ('a')",
		"db.update": "UPDATE things SET name = 'b' WHERE id = 1",
		"db.select": "SELECT COUNT(*) AS n FROM things",
		"db.delete": "DELETE FROM things WHERE id = 1",
		"db.query":  "PRAGMA table_info(things)",
	}
	namesFor := func(orm string) map[string]bool {
		names := map[string]bool{}
		for _, span := range recorder.Ended() {
			for _, attr := range span.Attributes() {
				if string(attr.Key) == "orm.name" && attr.Value.AsString() == orm {
					names[span.Name()] = true
				}
			}
		}

		return names
	}

	for _, sql := range statements {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatalf("gorm %q: %v", sql, err)
		}
		if _, err := ant.Raw[struct{}](db.Ant, sql).Exec(context.Background()); err != nil {
			t.Fatalf("ant %q: %v", sql, err)
		}
	}

	gormNames, antNames := namesFor("gorm"), namesFor("ant")
	for want := range statements {
		if !gormNames[want] || !antNames[want] {
			t.Fatalf("%s: gorm has it %t, ant has it %t (gorm %v, ant %v)", want, gormNames[want], antNames[want], gormNames, antNames)
		}
	}
}

func TestGormNamesAStatementThatFailedBeforeItsSQLWasBuiltAfterItsOperation(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))

	db, err := New(&appenv.Env{DBPath: filepath.Join(t.TempDir(), "hook.sqlite")}, lognoop.NewLoggerProvider(), tp, nil)
	if err != nil {
		t.Fatalf("new database: %v", err)
	}
	defer func() { _ = db.Close() }()

	if err := ApplyMigrationsSilent(db); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	if err := db.Create(&models.Clinic{UserID: 1}).Error; err == nil {
		t.Fatal("expected the clinic without a name to fail its validation")
	}

	found := false
	for _, span := range recorder.Ended() {
		if span.Status().Code == codes.Error {
			found = span.Name() == "db.insert"
			t.Logf("error span %q", span.Name())
		}
	}
	if !found {
		t.Fatal("no error span named db.insert for the rejected clinic")
	}
}
