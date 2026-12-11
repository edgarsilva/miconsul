package database

import (
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"time"

	"miconsul/internal/database/telemetry"
	"miconsul/internal/lib/appenv"
	"miconsul/internal/models"

	"github.com/skudra-go/ant"
	"github.com/skudra-go/ant/dialect/sqlite"
	"go.opentelemetry.io/otel/attribute"
	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/trace"
)

// AppDB is the Ant handle: one table per model, running on the same
// connection pool as GORM.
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

// withTracer records every Ant statement as a client span; with showValues it
// also records the bound values.
func withTracer(provider trace.TracerProvider, showValues bool, attrs ...attribute.KeyValue) ant.Option {
	return ant.WithInterceptor(telemetry.NewAntTracer(provider, showValues, attrs...))
}

// withOtelLogger emits every Ant statement as a db_query OTel log record.
func withOtelLogger(logger otellog.Logger) ant.Option {
	return ant.WithInterceptor(telemetry.NewAntLogger(logger))
}
