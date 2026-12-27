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
	"slices"
	"strings"
	"testing"
	"time"

	"miconsul/internal/lib/appenv"
	"miconsul/internal/models"

	"github.com/skudra-go/ant"
	lognoop "go.opentelemetry.io/otel/log/noop"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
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

	db, err := New(&appenv.Env{DBPath: filepath.Join(t.TempDir(), "trace.sqlite")}, lognoop.NewLoggerProvider(), tp, metricnoop.NewMeterProvider(), nil)
	if err != nil {
		t.Fatalf("new database: %v", err)
	}
	defer func() { _ = db.Close() }()

	if err := execSQL(db, "SELECT 1"); err != nil {
		t.Fatalf("exec query: %v", err)
	}

	if len(recorder.Ended()) == 0 {
		t.Fatal("expected a query span from the injected tracer provider")
	}
}

func TestNewAppliesPoolLimits(t *testing.T) {
	env := &appenv.Env{
		DBPath:         filepath.Join(t.TempDir(), "pool.sqlite"),
		DBMaxOpenConns: 7,
		DBMaxIdleConns: 3,
	}

	db, err := New(env, lognoop.NewLoggerProvider(), tracenoop.NewTracerProvider(), metricnoop.NewMeterProvider(), nil)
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

	db, err := New(env, lognoop.NewLoggerProvider(), tracenoop.NewTracerProvider(), metricnoop.NewMeterProvider(), nil)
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

func TestNewRequiresTracerProvider(t *testing.T) {
	if _, err := New(&appenv.Env{DBPath: filepath.Join(t.TempDir(), "x.sqlite")}, lognoop.NewLoggerProvider(), nil, metricnoop.NewMeterProvider(), nil); err == nil {
		t.Fatal("expected nil tracer provider error")
	}
}

func TestDatabaseHelpers(t *testing.T) {
	if err := ApplyMigrations(nil); err == nil {
		t.Fatalf("expected migrations to fail for nil database")
	}
	if err := ApplyMigrationsSilent(&Database{}); err == nil {
		t.Fatalf("expected silent migrations to fail for nil sql handle")
	}

	if _, err := New(nil, lognoop.NewLoggerProvider(), tracenoop.NewTracerProvider(), metricnoop.NewMeterProvider(), nil); err == nil {
		t.Fatalf("expected New to fail with nil env")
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

		db, err := New(env, lognoop.NewLoggerProvider(), tp, metricnoop.NewMeterProvider(), nil)
		if err != nil {
			t.Fatalf("new database: %v", err)
		}
		defer func() { _ = db.Close() }()

		if err := execSQL(db, "SELECT ?", "patient-secret"); err != nil {
			t.Fatalf("exec query: %v", err)
		}

		var recorded []string
		for _, span := range recorder.Ended() {
			for _, attr := range span.Attributes() {
				key := string(attr.Key)
				if key == "db.query.text" || strings.HasPrefix(key, "db.query.parameter.") {
					recorded = append(recorded, attr.Value.AsString())
				}
			}
		}
		if len(recorded) == 0 {
			t.Fatal("no query text recorded")
		}

		return strings.Join(recorded, " ")
	}

	if got := run(t, &appenv.Env{}); strings.Contains(got, "patient-secret") {
		t.Fatalf("query text leaks a value: %q", got)
	}
	if got := run(t, &appenv.Env{Environment: appenv.EnvironmentDevelopment}); strings.Contains(got, "patient-secret") {
		t.Fatalf("development query text leaks a value: %q", got)
	}
}

func TestNewKeepsDriverErrorTextOutOfSpans(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))

	db, err := New(&appenv.Env{DBPath: filepath.Join(t.TempDir(), "errors.sqlite")}, lognoop.NewLoggerProvider(), tp, metricnoop.NewMeterProvider(), nil)
	if err != nil {
		t.Fatalf("new database: %v", err)
	}
	defer func() { _ = db.Close() }()

	_, err = ant.Raw[struct{ N int }](db.AppDB, "SELECT patient_secret AS n").All(context.Background())
	if err == nil || !strings.Contains(err.Error(), "patient_secret") {
		t.Fatalf("driver error should quote the column, got %v", err)
	}

	spans := recorder.Ended()
	if len(spans) != 1 {
		t.Fatalf("spans: %d", len(spans))
	}
	span := spans[0]
	if span.Status().Description == "" {
		t.Error("span status lost the error")
	}
	if strings.Contains(span.Status().Description, "patient_secret") {
		t.Errorf("span status leaks driver text: %q", span.Status().Description)
	}
	for _, event := range span.Events() {
		for _, attr := range event.Attributes {
			if strings.Contains(attr.Value.String(), "patient_secret") {
				t.Errorf("span event %s leaks driver text: %q", attr.Key, attr.Value.String())
			}
		}
	}
}

func TestNewTracesAntStatementsAsSQLiteSpans(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))

	db, err := New(&appenv.Env{DBPath: filepath.Join(t.TempDir(), "ant.sqlite")}, lognoop.NewLoggerProvider(), tp, metricnoop.NewMeterProvider(), nil)
	if err != nil {
		t.Fatalf("new database: %v", err)
	}
	defer func() { _ = db.Close() }()

	if err := execSQL(db, "CREATE TABLE things (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')"); err != nil {
		t.Fatalf("create table: %v", err)
	}
	if _, err := ant.Raw[struct{ N int }](db.AppDB, "SELECT COUNT(*) AS n FROM things").All(context.Background()); err != nil {
		t.Fatalf("ant select: %v", err)
	}

	var selects []map[string]string
	for _, span := range recorder.Ended() {
		if span.Name() != "db.select" {
			continue
		}
		attrs := map[string]string{}
		for _, attr := range span.Attributes() {
			attrs[string(attr.Key)] = attr.Value.String()
		}
		selects = append(selects, attrs)
	}
	if len(selects) != 1 {
		t.Fatalf("db.select spans: %d", len(selects))
	}
	want := map[string]string{"db.system.name": "sqlite", "db.namespace": "ant.sqlite"}
	for key, value := range want {
		if selects[0][key] != value {
			t.Errorf("%s = %q, want %q", key, selects[0][key], value)
		}
	}
}

func TestTransactionsTraceTheirBoundaries(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))

	db, err := New(&appenv.Env{DBPath: filepath.Join(t.TempDir(), "tx.sqlite")}, lognoop.NewLoggerProvider(), tp, metricnoop.NewMeterProvider(), nil)
	if err != nil {
		t.Fatalf("new database: %v", err)
	}
	defer func() { _ = db.Close() }()

	selectOne := func(tx *AppDB) error {
		_, err := ant.Raw[struct{ N int }](tx, "SELECT 1 AS n").All(t.Context())
		return err
	}
	errAbort := errors.New("abort")
	tests := []struct {
		name    string
		fn      func(tx *AppDB) error
		wantErr error
		want    []string
	}{
		{"commit", selectOne, nil, []string{"db.begin", "db.select", "db.commit"}},
		{"rollback", func(tx *AppDB) error { return errors.Join(selectOne(tx), errAbort) }, errAbort, []string{"db.begin", "db.select", "db.rollback"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := len(recorder.Ended())
			if err := db.Tx(t.Context(), tt.fn); !errors.Is(err, tt.wantErr) {
				t.Fatalf("tx: got %v, want %v", err, tt.wantErr)
			}

			got := []string{}
			for _, span := range recorder.Ended()[before:] {
				got = append(got, span.Name())
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("spans: got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestAntStdoutLoggerShowsValuesOnlyInDevelopment(t *testing.T) {
	run := func(environment appenv.Environment) string {
		out := captureStdout(t, func() {
			db, err := New(&appenv.Env{Environment: environment, DBPath: filepath.Join(t.TempDir(), "log.sqlite")}, lognoop.NewLoggerProvider(), tracenoop.NewTracerProvider(), metricnoop.NewMeterProvider(), nil)
			if err != nil {
				t.Fatalf("new database: %v", err)
			}
			defer func() { _ = db.Close() }()

			if err := execSQL(db, "CREATE TABLE things (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')"); err != nil {
				t.Fatalf("create table: %v", err)
			}
			if _, err := ant.Raw[struct{ N int }](db.AppDB, "SELECT COUNT(*) AS n FROM things WHERE name = ?", "needle").All(context.Background()); err != nil {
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
		db, err := New(&appenv.Env{Environment: appenv.EnvironmentDevelopment, DBPath: filepath.Join(t.TempDir(), "level.sqlite")}, lognoop.NewLoggerProvider(), tracenoop.NewTracerProvider(), metricnoop.NewMeterProvider(), nil)
		if err != nil {
			t.Fatalf("new database: %v", err)
		}
		defer func() { _ = db.Close() }()

		if err := execSQL(db, "CREATE TABLE things (id INTEGER PRIMARY KEY, name TEXT NOT NULL DEFAULT '')"); err != nil {
			t.Fatalf("create table: %v", err)
		}

		db.SetStatementLogLevel(slog.LevelError)
		if _, err := ant.Raw[struct{ N int }](db.AppDB, "SELECT COUNT(*) AS n FROM things WHERE name = ?", "routine").All(context.Background()); err != nil {
			t.Fatalf("ant select: %v", err)
		}
		if _, err := ant.Raw[struct{ N int }](db.AppDB, "SELECT COUNT(*) AS n FROM missing_table WHERE name = ?", "failing").All(context.Background()); err == nil {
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

func execSQL(db *Database, query string, args ...any) error {
	_, err := ant.Raw[struct{}](db.AppDB, query, args...).Exec(context.Background())

	return err
}

func TestAntStampsTimestampsInUTC(t *testing.T) {
	mx, err := time.LoadLocation("America/Mexico_City")
	if err != nil {
		t.Fatalf("load location: %v", err)
	}
	local := time.Local
	time.Local = mx
	t.Cleanup(func() { time.Local = local })

	db := newMigratedDB(t)
	user := models.User{UID: models.NewUID(), Email: "stamps@example.com", Role: models.UserRoleUser}
	if err := db.Users.Insert(t.Context(), &user); err != nil {
		t.Fatalf("insert user: %v", err)
	}

	sqlDB, err := db.SQLDB()
	if err != nil {
		t.Fatalf("open sql db: %v", err)
	}
	var createdAt, updatedAt string
	if err := sqlDB.QueryRowContext(t.Context(), "SELECT CAST(created_at AS TEXT), CAST(updated_at AS TEXT) FROM users").Scan(&createdAt, &updatedAt); err != nil {
		t.Fatalf("read stamps: %v", err)
	}
	for _, v := range []string{createdAt, updatedAt} {
		if !strings.HasSuffix(v, "+00:00") {
			t.Errorf("timestamp %q is not stored in UTC", v)
		}
	}
}

func TestNewFailsOnUnopenablePath(t *testing.T) {
	env := &appenv.Env{DBPath: filepath.Join(t.TempDir(), "missing", "dir", "app.sqlite")}

	db, err := New(env, lognoop.NewLoggerProvider(), tracenoop.NewTracerProvider(), metricnoop.NewMeterProvider(), nil)
	if err == nil {
		_ = db.Close()
		t.Fatal("New returned nil error for a path whose directory does not exist")
	}
}

func TestNewReportsPoolAndStatementMetrics(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	meterProvider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))

	db, err := New(&appenv.Env{DBPath: filepath.Join(t.TempDir(), "metrics.sqlite"), DBMaxOpenConns: 4}, lognoop.NewLoggerProvider(), tracenoop.NewTracerProvider(), meterProvider, nil)
	if err != nil {
		t.Fatalf("new database: %v", err)
	}
	defer func() { _ = db.Close() }()

	if err := execSQL(db, "SELECT 1"); err != nil {
		t.Fatalf("exec query: %v", err)
	}

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &rm); err != nil {
		t.Fatalf("collect metrics: %v", err)
	}

	units := map[string]string{}
	poolNames := map[string]bool{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			units[m.Name] = m.Unit

			gauge, ok := m.Data.(metricdata.Sum[int64])
			if m.Name != "db.client.connection.count" || !ok {
				continue
			}
			for _, point := range gauge.DataPoints {
				name, _ := point.Attributes.Value("db.client.connection.pool.name")
				poolNames[name.AsString()] = true
			}
		}
	}
	if !poolNames["metrics.sqlite"] || len(poolNames) != 1 {
		t.Errorf("pool names = %v, want only metrics.sqlite", poolNames)
	}

	wantUnits := map[string]string{
		"db.client.operation.duration": "s",
		"db.client.connection.count":   "{connection}",
		"db.client.connection.limit":   "{connection}",
		"ant.pool.waits":               "{wait}",
		"ant.pool.wait_time":           "s",
	}
	for name, want := range wantUnits {
		got, ok := units[name]
		if !ok {
			t.Errorf("metric %q not reported", name)

			continue
		}
		if got != want {
			t.Errorf("metric %q unit = %q, want %q", name, got, want)
		}
	}
}

func TestNewRequiresMeterProvider(t *testing.T) {
	if _, err := New(&appenv.Env{DBPath: filepath.Join(t.TempDir(), "x.sqlite")}, lognoop.NewLoggerProvider(), tracenoop.NewTracerProvider(), nil, nil); err == nil {
		t.Fatal("expected nil meter provider error")
	}
}

func TestPingWithinGivesUpWhileTheDriverWaitsForALock(t *testing.T) {
	dsn := sqliteDSN(filepath.Join(t.TempDir(), "locked.sqlite"), SQLiteOptions{"_journal_mode": "DELETE", "_busy_timeout": "3000"})

	holder, err := sql.Open("sqlite3", dsn)
	if err != nil {
		t.Fatalf("open holder pool: %v", err)
	}
	t.Cleanup(func() { _ = holder.Close() })

	conn, err := holder.Conn(t.Context())
	if err != nil {
		t.Fatalf("take holder connection: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	if _, err := conn.ExecContext(t.Context(), "CREATE TABLE things (id INTEGER)"); err != nil {
		t.Fatalf("create table: %v", err)
	}
	if _, err := conn.ExecContext(t.Context(), "BEGIN EXCLUSIVE"); err != nil {
		t.Fatalf("lock the database: %v", err)
	}

	pool, err := sql.Open("sqlite3", dsn)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })

	start := time.Now()
	err = pingWithin(pool, 200*time.Millisecond)
	elapsed := time.Since(start)

	if !errors.Is(err, ErrPingTimeout) {
		t.Fatalf("expected ErrPingTimeout, got %v", err)
	}
	if elapsed > time.Second {
		t.Fatalf("expected pingWithin to give up near 200ms, took %s", elapsed)
	}
}

func TestPingWithinReturnsTheDriverAnswer(t *testing.T) {
	pool, err := sql.Open("sqlite3", sqliteDSN(filepath.Join(t.TempDir(), "free.sqlite"), nil))
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })

	if err := pingWithin(pool, 5*time.Second); err != nil {
		t.Fatalf("expected a free database to answer, got %v", err)
	}
}

func TestNewGivesUpOnALockedDatabaseAfterThePingTimeout(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "locked.sqlite")
	options := SQLiteOptions{"_journal_mode": "DELETE", "_busy_timeout": "15000"}

	holder, err := sql.Open("sqlite3", sqliteDSN(path, options))
	if err != nil {
		t.Fatalf("open holder pool: %v", err)
	}
	t.Cleanup(func() { _ = holder.Close() })

	conn, err := holder.Conn(t.Context())
	if err != nil {
		t.Fatalf("take holder connection: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	if _, err := conn.ExecContext(t.Context(), "CREATE TABLE things (id INTEGER)"); err != nil {
		t.Fatalf("create table: %v", err)
	}
	if _, err := conn.ExecContext(t.Context(), "BEGIN EXCLUSIVE"); err != nil {
		t.Fatalf("lock the database: %v", err)
	}

	start := time.Now()
	db, err := New(&appenv.Env{DBPath: path}, lognoop.NewLoggerProvider(), tracenoop.NewTracerProvider(), metricnoop.NewMeterProvider(), options)
	elapsed := time.Since(start)
	if err == nil {
		_ = db.Close()
		t.Fatal("expected New to fail on a locked database")
	}

	if !errors.Is(err, ErrPingTimeout) {
		t.Fatalf("expected ErrPingTimeout, got %v", err)
	}
	if elapsed < pingTimeout || elapsed > pingTimeout+2*time.Second {
		t.Fatalf("expected New to give up near %s, took %s", pingTimeout, elapsed)
	}
}
