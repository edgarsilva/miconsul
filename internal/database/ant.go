package database

import (
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"time"

	"miconsul/internal/lib/appenv"
	"miconsul/internal/models"

	"github.com/skudra-go/ant"
	"github.com/skudra-go/ant/contrib/otel"
	"github.com/skudra-go/ant/dialect/sqlite"
	"go.opentelemetry.io/contrib/bridges/otelslog"
	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/metric"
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

const (
	scopeName              = "github.com/skudra-go/ant/contrib/otel"
	logScopeName           = "github.com/skudra-go/ant"
	slowStatementThreshold = 150 * time.Millisecond
)

func newAppDB(pool *sql.DB, options ...ant.Option) (*AppDB, error) {
	appDB, err := ant.Wrap[AppDB](sqlite.Dialect, pool, options...)
	if err != nil {
		return nil, fmt.Errorf("database: wrap ant: %w", err)
	}

	return appDB, nil
}

// withStdoutLogger logs Ant statements to stdout through level: one readable
// line for every statement, with its values, in development, and structured
// lines for only slow and failed ones otherwise.
func withStdoutLogger(env *appenv.Env, level *slog.LevelVar) ant.Option {
	slow := ant.SlowThreshold(slowStatementThreshold)
	if env.IsDevelopment() {
		level.Set(slog.LevelDebug)

		return ant.WithDevelopmentLogger(os.Stdout, level, slow, ant.LogValues())
	}

	level.Set(slog.LevelWarn)
	handler := slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level})

	return ant.WithLogger(slog.New(handler), slow)
}

// withTracer records every Ant statement as a SQLite client span in namespace,
// without its values.
func withTracer(provider trace.TracerProvider, namespace string) ant.Option {
	tracer := provider.Tracer(scopeName)

	return ant.WithInterceptor(otel.New(tracer, otel.WithDialect(sqlite.Dialect), otel.WithNamespace(namespace)))
}

// withMetrics records how long every Ant statement takes in the
// db.client.operation.duration histogram of namespace.
func withMetrics(provider metric.MeterProvider, namespace string) (ant.Option, error) {
	metrics, err := otel.NewMetrics(provider.Meter(scopeName), otel.WithDialect(sqlite.Dialect), otel.WithNamespace(namespace))
	if err != nil {
		return nil, fmt.Errorf("database: statement metrics: %w", err)
	}

	return ant.WithInterceptor(metrics), nil
}

// withOtelLogger emits every Ant statement as an OTel log record, without its
// values: slow ones as warnings and failed ones as errors.
func withOtelLogger(provider otellog.LoggerProvider) ant.Option {
	logger := otelslog.NewLogger(logScopeName, otelslog.WithLoggerProvider(provider))

	return ant.WithLogger(logger, ant.SlowThreshold(slowStatementThreshold))
}
