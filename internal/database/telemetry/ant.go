package telemetry

import (
	"context"
	"regexp"

	"github.com/skudra-go/ant"
	"github.com/skudra-go/ant/metrics"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	otellog "go.opentelemetry.io/otel/log"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
)

const (
	antORMName    = "ant"
	antTracerName = "miconsul/internal/database/ant"
	dbSystemKey   = attribute.Key("db.system")
)

var collectionRE = regexp.MustCompile(`(?i)\b(?:FROM|INTO|UPDATE)\s+"?([A-Za-z0-9_]+)"?`)

type antSpanKey struct{}

// AntTracer is an ant.Interceptor that records one client span per statement,
// named "db.<operation>" after the statement's kind.
type AntTracer struct {
	tracer trace.Tracer
	attrs  []attribute.KeyValue
}

var _ ant.Interceptor = (*AntTracer)(nil)

// NewAntTracer returns an AntTracer that spans SQLite statements. attrs are
// added to every span. Spans never carry bound values.
func NewAntTracer(provider trace.TracerProvider, attrs ...attribute.KeyValue) *AntTracer {
	spanAttrs := append([]attribute.KeyValue{
		attrORMName.String(antORMName),
		dbSystemKey.String("sqlite"),
		semconv.DBSystemNameSQLite,
	}, attrs...)

	return &AntTracer{tracer: provider.Tracer(antTracerName), attrs: spanAttrs}
}

// Before starts the statement's span and returns a context carrying it.
func (t *AntTracer) Before(ctx context.Context, s *ant.Statement) (context.Context, error) {
	attrs := make([]attribute.KeyValue, 0, len(t.attrs)+3)
	attrs = append(attrs, t.attrs...)
	operation := metrics.Operation(s.SQL)
	attrs = append(attrs,
		semconv.DBOperationName(operation),
		semconv.DBQueryText(s.SQL),
	)
	if match := collectionRE.FindStringSubmatch(s.SQL); match != nil {
		attrs = append(attrs, semconv.DBCollectionName(match[1]))
	}

	ctx, span := t.tracer.Start(ctx, spanNamePrefix+operation, trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(attrs...))

	return context.WithValue(ctx, antSpanKey{}, span), nil
}

// After ends the statement's span, recording its error.
func (t *AntTracer) After(ctx context.Context, _ *ant.Statement, o ant.Outcome) {
	span, ok := ctx.Value(antSpanKey{}).(trace.Span)
	if !ok {
		return
	}
	defer span.End()

	if o.Err != nil {
		err := newSafeError(o.Err)
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
}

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
	RecordStatement(ctx, l.logger, StatementRecord{
		ORM:      antORMName,
		SQL:      s.SQL,
		Rows:     -1,
		Duration: o.Duration,
		Err:      newSafeError(o.Err),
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
