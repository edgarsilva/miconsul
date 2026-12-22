package database

import (
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"miconsul/internal/database/telemetry"
	"miconsul/internal/lib/appenv"
	"miconsul/internal/models"

	"github.com/mattn/go-sqlite3"
	"github.com/skudra-go/ant"
	"github.com/skudra-go/ant/contrib/otel"
	"github.com/skudra-go/ant/dialect"
	"github.com/skudra-go/ant/dialect/sqlite"
	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/trace"
)

// AppDB is the Ant handle: one table per model, running on the connection pool.
type AppDB struct {
	ant.Context
	Users         ant.Table[models.User]
	Clinics       ant.Table[models.Clinic]
	Patients      ant.Table[models.Patient]
	Appointments  ant.Table[models.Appointment]
	Notifications ant.Table[models.Notification]
	FeedEvents    ant.Table[models.FeedEvent]
	Assets        ant.Table[models.Asset]
}

const tracerName = "github.com/skudra-go/ant/contrib/otel"

func init() { dialect.RegisterErrors(sqliteState) }

func newAppDB(pool *sql.DB, options ...ant.Option) (*AppDB, error) {
	appDB, err := ant.Wrap[AppDB](sqlite.Dialect, pool, options...)
	if err != nil {
		return nil, fmt.Errorf("database: wrap ant: %w", err)
	}

	return appDB, nil
}

// withStdoutLogger logs Ant statements to stdout through level: every
// statement with its values in development, only slow and failed ones otherwise.
func withStdoutLogger(env *appenv.Env, level *slog.LevelVar) ant.Option {
	level.Set(slog.LevelWarn)
	options := []ant.LogOption{ant.SlowThreshold(150 * time.Millisecond)}
	if env.IsDevelopment() {
		level.Set(slog.LevelDebug)
		options = append(options, ant.LogValues())
	}

	handler := slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level})

	return ant.WithLogger(slog.New(handler), options...)
}

// withTracer records every Ant statement as a SQLite client span in namespace,
// without its values.
func withTracer(provider trace.TracerProvider, namespace string) ant.Option {
	tracer := provider.Tracer(tracerName)

	return ant.WithInterceptor(otel.New(tracer, otel.WithDialect(sqlite.Dialect), otel.WithNamespace(namespace)))
}

// withOtelLogger emits every Ant statement as a db_query OTel log record.
func withOtelLogger(logger otellog.Logger) ant.Option {
	return ant.WithInterceptor(telemetry.NewAntLogger(logger))
}

// sqliteState returns the SQLSTATE code of an error from the go-sqlite3 driver,
// or "" when err is not one or has no matching code. Ant's error helpers, such
// as ant.IsUniqueViolation, read it.
func sqliteState(err error) string {
	sqliteErr, ok := errors.AsType[sqlite3.Error](err)
	if !ok {
		return ""
	}
	if sqliteErr.Code == sqlite3.ErrBusy {
		return "40001"
	}

	switch sqliteErr.ExtendedCode {
	case sqlite3.ErrConstraintUnique, sqlite3.ErrConstraintPrimaryKey:
		return "23505"
	case sqlite3.ErrConstraintForeignKey:
		return "23503"
	case sqlite3.ErrConstraintNotNull:
		return "23502"
	case sqlite3.ErrConstraintCheck:
		return "23514"
	default:
		return ""
	}
}
