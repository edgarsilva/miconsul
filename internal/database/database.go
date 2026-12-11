// Package database provides a gorm database connection
package database

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"miconsul/goose/migrations"
	"miconsul/internal/database/telemetry"
	"miconsul/internal/lib/appenv"

	"github.com/pressly/goose/v3"
	"go.opentelemetry.io/otel/attribute"
	otellog "go.opentelemetry.io/otel/log"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

type Database struct {
	*gorm.DB
	Ant        *AppDB
	otelLogger otellog.Logger

	statementLevel *slog.LevelVar
}

// SQLiteOptions maps connection string parameter names to values. A name is
// either a pragma the driver runs on every new connection (_journal_mode,
// _busy_timeout, _cache_size), a driver option (_txlock) or a SQLite URI
// option for "file:" paths (mode, cache).
type SQLiteOptions map[string]string

func New(env *appenv.Env, loggerProvider otellog.LoggerProvider, tracerProvider trace.TracerProvider, opts SQLiteOptions) (*Database, error) {
	if env == nil {
		return nil, fmt.Errorf("database: environment config is nil")
	}
	if loggerProvider == nil {
		return nil, fmt.Errorf("database: logger provider is nil")
	}
	if tracerProvider == nil {
		return nil, fmt.Errorf("database: tracer provider is nil")
	}

	otelLogger := loggerProvider.Logger(env.AppName + ".db")
	dbLogger := NewGormLogger(env, otelLogger)
	dsn := sqliteDSN(env.DBPath, opts)
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger:                 dbLogger,
		PrepareStmt:            true,
		SkipDefaultTransaction: true,
		NowFunc:                nowUTC,
	})
	if err != nil {
		return nil, fmt.Errorf("database: open sqlite: %w", err)
	}
	if err := configurePool(db, env); err != nil {
		return nil, err
	}

	var spanAttrs []attribute.KeyValue
	dbName := filepath.Base(env.DBPath)
	if dbName != "" && dbName != "." {
		spanAttrs = append(spanAttrs, semconv.DBNamespaceKey.String(dbName))
	}

	if err := db.Use(telemetry.NewGormTracePlugin(tracerProvider, !env.IsDevelopment(), spanAttrs...)); err != nil {
		return nil, fmt.Errorf("database: register trace plugin: %w", err)
	}

	pool, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("database: get sql db handle: %w", err)
	}
	statementLevel := &slog.LevelVar{}
	appDB, err := newAppDB(pool,
		withStdoutLogger(env, statementLevel),
		withTracer(tracerProvider, env.IsDevelopment(), spanAttrs...),
		withOtelLogger(otelLogger),
	)
	if err != nil {
		return nil, err
	}

	return &Database{
		DB:         db,
		Ant:        appDB,
		otelLogger: otelLogger,

		statementLevel: statementLevel,
	}, nil
}

// SetStatementLogLevel sets the lowest level at which Ant statements are logged
// to stdout: slog.LevelError keeps only failed statements.
func (d *Database) SetStatementLogLevel(level slog.Level) {
	d.statementLevel.Set(level)
}

// configurePool applies the connection pool limits from env to the underlying
// sql.DB. A zero value keeps the database/sql default for that limit.
func configurePool(db *gorm.DB, env *appenv.Env) error {
	sqlDB, err := db.DB()
	if err != nil {
		return fmt.Errorf("database: get sql db handle: %w", err)
	}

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

	return nil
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

func (d *Database) GormDB() *gorm.DB {
	if d == nil {
		return nil
	}

	return d.DB
}

// ErrNoDatabase is returned when the Database wrapper has no GORM handle.
var ErrNoDatabase = errors.New("database is not initialized")

// SQLDB returns the underlying sql.DB, or ErrNoDatabase when there is none.
func (d *Database) SQLDB() (*sql.DB, error) {
	if d == nil || d.DB == nil {
		return nil, ErrNoDatabase
	}

	sqlDB, err := d.DB.DB()
	if err != nil {
		return nil, fmt.Errorf("get sql db handle: %w", err)
	}

	return sqlDB, nil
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

func NewGormLogger(env *appenv.Env, otelLogger otellog.Logger) gormlogger.Interface {
	loglevel := gormlogger.Warn
	hideParamValues := true
	if env != nil && env.IsDevelopment() {
		loglevel = gormlogger.Info
		hideParamValues = false
	}

	baseLogger := gormlogger.New(
		log.New(os.Stdout, "\r\n", log.LstdFlags),
		gormlogger.Config{
			SlowThreshold:             150 * time.Millisecond,
			LogLevel:                  loglevel,
			IgnoreRecordNotFoundError: true,
			ParameterizedQueries:      hideParamValues,
			Colorful:                  true,
		},
	)

	return telemetry.NewGormOtelLogger(baseLogger, otelLogger).LogMode(loglevel)
}

// nowUTC is GORM's clock for CreatedAt, UpdatedAt and DeletedAt.
func nowUTC() time.Time {
	return time.Now().UTC()
}
