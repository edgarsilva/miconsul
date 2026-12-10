package telemetry

import (
	"context"
	"fmt"
	"log/slog"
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
	dbParamPrefix = "db.query.parameter."
)

var collectionRE = regexp.MustCompile(`(?i)\b(?:FROM|INTO|UPDATE)\s+"?([A-Za-z0-9_]+)"?`)

type antSpanKey struct{}

// AntTracer is an ant.Interceptor that records one client span per statement,
// named "db.<operation>" after the statement's kind, as OpenTelemetry's Ant
// contrib module names them.
type AntTracer struct {
	tracer     trace.Tracer
	attrs      []attribute.KeyValue
	showValues bool
}

var _ ant.Interceptor = (*AntTracer)(nil)

// NewAntTracer returns an AntTracer that spans SQLite statements. attrs are
// added to every span. With showValues each bound argument is also recorded
// as a db.query.parameter.<n> attribute.
func NewAntTracer(provider trace.TracerProvider, showValues bool, attrs ...attribute.KeyValue) *AntTracer {
	spanAttrs := append([]attribute.KeyValue{
		attrORMName.String(antORMName),
		dbSystemKey.String("sqlite"),
		semconv.DBSystemNameSQLite,
	}, attrs...)

	return &AntTracer{tracer: provider.Tracer(antTracerName), attrs: spanAttrs, showValues: showValues}
}

// Before starts the statement's span and returns a context carrying it.
func (t *AntTracer) Before(ctx context.Context, s *ant.Statement) (context.Context, error) {
	attrs := make([]attribute.KeyValue, 0, len(t.attrs)+len(s.Args)+3)
	attrs = append(attrs, t.attrs...)
	operation := metrics.Operation(s.SQL)
	attrs = append(attrs,
		semconv.DBOperationName(operation),
		semconv.DBQueryText(s.SQL),
	)
	if match := collectionRE.FindStringSubmatch(s.SQL); match != nil {
		attrs = append(attrs, semconv.DBCollectionName(match[1]))
	}
	if t.showValues {
		for i, arg := range s.Args {
			attrs = append(attrs, attribute.String(fmt.Sprintf("%s%d", dbParamPrefix, i+1), argText(arg)))
		}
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
		span.RecordError(o.Err)
		span.SetStatus(codes.Error, o.Err.Error())
	}
}

func argText(arg any) string {
	if valuer, ok := arg.(slog.LogValuer); ok {
		return valuer.LogValue().String()
	}

	return fmt.Sprint(arg)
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
		Err:      o.Err,
	})
}
