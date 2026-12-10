package telemetry

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/trace"
	gormlogger "gorm.io/gorm/logger"
)

const maxSQLLogLength = 512

var (
	singleQuotedLiteralRE = regexp.MustCompile(`'([^'\\]|\\.)*'`)
	doubleQuotedLiteralRE = regexp.MustCompile(`"([^"\\]|\\.)*"`)
	numberLiteralRE       = regexp.MustCompile(`\b\d+(\.\d+)?\b`)
	boolLiteralRE         = regexp.MustCompile(`\b(true|false)\b`)
	whitespaceRE          = regexp.MustCompile(`\s+`)
)

type GormOtelLogger struct {
	gormLogger gormlogger.Interface
	otelLogger otellog.Logger
	level      gormlogger.LogLevel
}

// NewGormOtelLogger wraps gormLogger and also emits its output as OTel log
// records. Messages start at the Warn level, like gormlogger.Default; use
// LogMode to change it.
func NewGormOtelLogger(gormLogger gormlogger.Interface, otelLogger otellog.Logger) gormlogger.Interface {
	if gormLogger == nil {
		gormLogger = gormlogger.Default
	}

	return GormOtelLogger{gormLogger: gormLogger, otelLogger: otelLogger, level: gormlogger.Warn}
}

func (l GormOtelLogger) LogMode(level gormlogger.LogLevel) gormlogger.Interface {
	return GormOtelLogger{gormLogger: l.gormLogger.LogMode(level), otelLogger: l.otelLogger, level: level}
}

func (l GormOtelLogger) Info(ctx context.Context, msg string, data ...any) {
	l.gormLogger.Info(ctx, msg, data...)
	l.emitMessage(ctx, gormlogger.Info, otellog.SeverityInfo, "INFO", msg, data)
}

func (l GormOtelLogger) Warn(ctx context.Context, msg string, data ...any) {
	l.gormLogger.Warn(ctx, msg, data...)
	l.emitMessage(ctx, gormlogger.Warn, otellog.SeverityWarn, "WARN", msg, data)
}

func (l GormOtelLogger) Error(ctx context.Context, msg string, data ...any) {
	l.gormLogger.Error(ctx, msg, data...)
	l.emitMessage(ctx, gormlogger.Error, otellog.SeverityError, "ERROR", msg, data)
}

func (l GormOtelLogger) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	sql, rows := fc()
	fcCached := func() (string, int64) {
		return sql, rows
	}
	l.gormLogger.Trace(ctx, begin, fcCached, err)

	RecordStatement(ctx, l.otelLogger, StatementRecord{
		ORM:      gormORMName,
		SQL:      sql,
		Rows:     rows,
		Duration: time.Since(begin),
		Err:      err,
	})
}

func (l GormOtelLogger) emitMessage(ctx context.Context, level gormlogger.LogLevel, severity otellog.Severity, severityText, msg string, data []any) {
	if l.level < level {
		return
	}

	now := time.Now()
	rec := otellog.Record{}
	rec.SetTimestamp(now)
	rec.SetObservedTimestamp(now)
	rec.SetEventName("db_message")
	rec.SetBody(attribute.StringValue(fmt.Sprintf(msg, data...)))
	rec.SetSeverity(severity)
	rec.SetSeverityText(severityText)

	attrs := []attribute.KeyValue{attribute.String("event", "db_message")}
	if traceID := traceIDFromContext(ctx); traceID != "" {
		attrs = append(attrs, attribute.String("trace_id", traceID))
	}
	rec.AddAttributes(attrs...)

	l.otelLogger.Emit(ctx, rec)
}

func traceIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}

	spanCtx := trace.SpanFromContext(ctx).SpanContext()
	if !spanCtx.IsValid() {
		return ""
	}

	return spanCtx.TraceID().String()
}

func sanitizeSQLForLog(query string) string {
	if query == "" {
		return ""
	}

	query = singleQuotedLiteralRE.ReplaceAllString(query, "?")
	query = doubleQuotedLiteralRE.ReplaceAllString(query, "?")
	query = boolLiteralRE.ReplaceAllString(query, "?")
	query = numberLiteralRE.ReplaceAllString(query, "?")
	query = whitespaceRE.ReplaceAllString(strings.TrimSpace(query), " ")

	if len(query) > maxSQLLogLength {
		return query[:maxSQLLogLength] + "..."
	}

	return query
}

func extractDBOperation(query string) string {
	query = strings.TrimSpace(query)
	if query == "" {
		return "UNKNOWN"
	}

	parts := strings.Fields(query)
	if len(parts) == 0 {
		return "UNKNOWN"
	}

	op := strings.ToUpper(parts[0])
	switch op {
	case "SELECT", "INSERT", "UPDATE", "DELETE":
		return op
	default:
		return "OTHER"
	}
}

// StatementRecord describes one executed statement for RecordStatement. Rows
// is negative when the ORM does not report a row count.
type StatementRecord struct {
	ORM      string
	SQL      string
	Rows     int64
	Duration time.Duration
	Err      error
}

// RecordStatement emits the statement as a "db_query" OTel log record carrying
// the current trace ID, with its literals scrubbed from the SQL.
func RecordStatement(ctx context.Context, logger otellog.Logger, st StatementRecord) {
	now := time.Now()
	rec := otellog.Record{}
	rec.SetTimestamp(now)
	rec.SetObservedTimestamp(now)
	rec.SetEventName("db_query")
	rec.SetBody(attribute.StringValue("db_query"))
	rec.SetSeverity(otellog.SeverityInfo)
	rec.SetSeverityText("INFO")

	attrs := []attribute.KeyValue{
		attribute.String("event", "db_query"),
		attrORMName.String(st.ORM),
		attribute.String("db_operation", extractDBOperation(st.SQL)),
		attribute.String("sql", sanitizeSQLForLog(st.SQL)),
		attribute.Float64("duration_ms", float64(st.Duration.Microseconds())/1000.0),
	}
	if st.Rows >= 0 {
		attrs = append(attrs, attribute.Int64("rows", st.Rows))
	}
	if traceID := traceIDFromContext(ctx); traceID != "" {
		attrs = append(attrs, attribute.String("trace_id", traceID))
	}
	if st.Err != nil {
		rec.SetSeverity(otellog.SeverityError)
		rec.SetSeverityText("ERROR")
		rec.SetErr(st.Err)
		attrs = append(attrs, attribute.String("error", st.Err.Error()))
	}
	rec.AddAttributes(attrs...)

	logger.Emit(ctx, rec)
}
