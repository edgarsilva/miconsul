// Package database provides the SQLite connection pool and its Ant handle.
package database

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"miconsul/goose/migrations"
	"miconsul/internal/lib/appenv"

	_ "github.com/mattn/go-sqlite3"
	"github.com/pressly/goose/v3"
	"github.com/skudra-go/ant/contrib/otel"
	"github.com/skudra-go/ant/dialect/sqlite"
	otellog "go.opentelemetry.io/otel/log"
	lognoop "go.opentelemetry.io/otel/log/noop"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

// pingTimeout is how long New waits for SQLite to answer its first ping.
const pingTimeout = 5 * time.Second

// ErrPingTimeout reports that the database did not answer a ping in time.
var ErrPingTimeout = errors.New("database did not answer in time")

// Database is the SQLite connection pool and the Ant handle that runs on it.
type Database struct {
	*AppDB
	otelLogger otellog.Logger

	statementLevel *slog.LevelVar
}

// SQLiteOptions maps connection string parameter names to values. A name is
// either a pragma the driver runs on every new connection (_journal_mode,
// _busy_timeout, _cache_size), a driver option (_txlock) or a SQLite URI
// option for "file:" paths (mode, cache).
type SQLiteOptions map[string]string

// New opens the SQLite database at env.DBPath and returns it with its Ant
// handle. Without options it emits no telemetry and uses the default SQLite
// options.
func New(env *appenv.Env, options ...Option) (*Database, error) {
	if env == nil {
		return nil, fmt.Errorf("database: environment config is nil")
	}

	st := settings{
		loggerProvider: lognoop.NewLoggerProvider(),
		tracerProvider: tracenoop.NewTracerProvider(),
		meterProvider:  metricnoop.NewMeterProvider(),
	}
	for _, option := range options {
		option(&st)
	}
	loggerProvider, tracerProvider, meterProvider := st.loggerProvider, st.tracerProvider, st.meterProvider

	otelLogger := loggerProvider.Logger(env.AppName + ".db")
	dsn := sqliteDSN(env.DBPath, st.sqliteOptions)
	pool, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, fmt.Errorf("database: open sqlite: %w", err)
	}
	configurePool(pool, env)

	if err := pingWithin(pool, pingTimeout); err != nil {
		_ = pool.Close()
		return nil, fmt.Errorf("database: ping sqlite: %w", err)
	}

	namespace := filepath.Base(env.DBPath)
	if namespace == "." {
		namespace = ""
	}

	metrics, err := withMetrics(meterProvider, namespace)
	if err != nil {
		_ = pool.Close()
		return nil, err
	}

	statementLevel := &slog.LevelVar{}
	appDB, err := newAppDB(pool,
		withStdoutLogger(env, statementLevel),
		withTracer(tracerProvider, namespace),
		metrics,
		withOtelLogger(loggerProvider),
	)
	if err != nil {
		_ = pool.Close()
		return nil, err
	}

	poolName := cmp.Or(namespace, sqlite.Dialect.Name())
	if _, err := otel.ObservePool(meterProvider.Meter(scopeName), pool, poolName); err != nil {
		_ = pool.Close()
		return nil, fmt.Errorf("database: pool metrics: %w", err)
	}

	return &Database{
		AppDB:      appDB,
		otelLogger: otelLogger,

		statementLevel: statementLevel,
	}, nil
}

// Option configures New.
type Option func(*settings)

type settings struct {
	loggerProvider otellog.LoggerProvider
	tracerProvider trace.TracerProvider
	meterProvider  metric.MeterProvider
	sqliteOptions  SQLiteOptions
}

// WithLoggerProvider sends statement and migration log records to provider.
func WithLoggerProvider(provider otellog.LoggerProvider) Option {
	return func(s *settings) { s.loggerProvider = provider }
}

// WithTracerProvider records a span for every statement with provider.
func WithTracerProvider(provider trace.TracerProvider) Option {
	return func(s *settings) { s.tracerProvider = provider }
}

// WithMeterProvider records statement and connection pool metrics with
// provider.
func WithMeterProvider(provider metric.MeterProvider) Option {
	return func(s *settings) { s.meterProvider = provider }
}

// WithSQLiteOptions sets connection string parameters over the defaults.
func WithSQLiteOptions(options SQLiteOptions) Option {
	return func(s *settings) { s.sqliteOptions = options }
}

// pingWithin pings pool and returns ErrPingTimeout when there is no answer
// after timeout.
func pingWithin(pool *sql.DB, timeout time.Duration) error {
	answer := make(chan error, 1)
	go func() { answer <- pool.Ping() }()

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case err := <-answer:
		return err
	case <-timer.C:
		return fmt.Errorf("ping after %s: %w", timeout, ErrPingTimeout)
	}
}

// SetStatementLogLevel sets the lowest level at which Ant statements are logged
// to stdout: slog.LevelError keeps only failed statements.
func (d *Database) SetStatementLogLevel(level slog.Level) {
	d.statementLevel.Set(level)
}

// configurePool applies the connection pool limits from env to the underlying
// sql.DB. A zero value keeps the database/sql default for that limit.
func configurePool(sqlDB *sql.DB, env *appenv.Env) {
	if env.DBMaxOpenConns > 0 {
		sqlDB.SetMaxOpenConns(env.DBMaxOpenConns)
	}
	if env.DBMaxIdleConns > 0 {
		sqlDB.SetMaxIdleConns(env.DBMaxIdleConns)
	}
	if env.DBConnMaxLifetime > 0 {
		sqlDB.SetConnMaxLifetime(env.DBConnMaxLifetime)
	}
	if env.DBConnMaxIdleTime > 0 {
		sqlDB.SetConnMaxIdleTime(env.DBConnMaxIdleTime)
	}
}

// sqliteDSN returns the SQLite connection string for dbPath. Default pragmas
// and the immediate transaction lock fill any the path's query string leaves
// unset, and non-empty overrides win over both.
func sqliteDSN(dbPath string, overrides SQLiteOptions) string {
	dsn := strings.TrimSpace(dbPath)
	if dsn == "" {
		dsn = "database/app.sqlite"
	}

	base, rawQuery, _ := strings.Cut(dsn, "?")
	params, err := url.ParseQuery(rawQuery)
	if err != nil {
		params = url.Values{}
	}

	defaults := SQLiteOptions{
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
	for key, value := range defaults {
		if strings.TrimSpace(params.Get(key)) == "" {
			params.Set(key, value)
		}
	}

	for key, value := range overrides {
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "" || value == "" {
			continue
		}
		params.Set(key, value)
	}

	encoded := params.Encode()
	if encoded == "" {
		return base
	}

	return base + "?" + encoded
}

// ErrNoDatabase is returned when the Database has no connection pool.
var ErrNoDatabase = errors.New("database is not initialized")

// SQLDB returns the connection pool, or ErrNoDatabase when there is none.
func (d *Database) SQLDB() (*sql.DB, error) {
	if d == nil || d.AppDB == nil {
		return nil, ErrNoDatabase
	}

	pool := d.AppDB.DB()
	if pool == nil {
		return nil, ErrNoDatabase
	}
	return pool, nil
}

func (d *Database) Close() error {
	sqlDB, err := d.SQLDB()
	if errors.Is(err, ErrNoDatabase) {
		return nil
	}
	if err != nil {
		return err
	}

	return sqlDB.Close()
}

func ApplyMigrations(database *Database) error {
	return applyMigrations(database, false)
}

func ApplyMigrationsSilent(database *Database) error {
	return applyMigrations(database, true)
}

func applyMigrations(database *Database, silent bool) error {
	if !silent {
		fmt.Println(" Applying migrations...")
	}

	if database == nil {
		return ErrNoDatabase
	}

	sqlDB, err := database.SQLDB()
	if errors.Is(err, ErrNoDatabase) {
		return err
	}
	if err != nil {
		return fmt.Errorf("resolve sql db handle: %w", err)
	}
	if !silent && database.otelLogger == nil {
		return fmt.Errorf("database logger is not set; build the database with New")
	}

	if silent {
		goose.SetLogger(NoopGooseLogger{})
	} else {
		goose.SetLogger(NewGooseLogger(database.otelLogger))
	}

	goose.SetBaseFS(migrations.FS)

	if err := goose.SetDialect("sqlite3"); err != nil {
		return fmt.Errorf("set goose dialect: %w", err)
	}
	if err := goose.Up(sqlDB, "."); err != nil {
		return fmt.Errorf("run goose migrations: %w", err)
	}

	if err := sqlDB.Ping(); err != nil {
		return fmt.Errorf("ping db: %w", err)
	}

	return nil
}
