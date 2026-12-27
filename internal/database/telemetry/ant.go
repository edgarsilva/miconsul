package telemetry

import (
	"context"

	"github.com/skudra-go/ant"
	otellog "go.opentelemetry.io/otel/log"
)

// AntLogger is an ant.Interceptor that emits every statement as a "db_query"
// OTel log record.
type AntLogger struct {
	logger otellog.Logger
}

var _ ant.Interceptor = (*AntLogger)(nil)

// NewAntLogger returns an AntLogger that emits to logger.
func NewAntLogger(logger otellog.Logger) *AntLogger {
	return &AntLogger{logger: logger}
}

// Before implements ant.Interceptor.
func (l *AntLogger) Before(ctx context.Context, _ *ant.Statement) (context.Context, error) {
	return ctx, nil
}

// After emits the statement's log record.
func (l *AntLogger) After(ctx context.Context, s *ant.Statement, o ant.Outcome) {
	n, counted := o.Rows()

	RecordStatement(ctx, l.logger, StatementRecord{
		SQL:      s.SQL,
		Duration: o.Duration,
		Err:      newSafeError(o.Err),
		Rows:     RowCount{N: n, Counted: counted},
	})
}

// safeError is a statement error described by ant.SafeErrorText, without the
// values a driver may quote in its message.
type safeError struct{ text string }

func (e safeError) Error() string { return e.text }

// newSafeError returns err as a safeError, or nil when err is nil.
func newSafeError(err error) error {
	if err == nil {
		return nil
	}

	return safeError{text: ant.SafeErrorText(err)}
}
