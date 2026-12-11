// Package telemetry records database statements as OTel spans and log records.
package telemetry

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"io"

	"github.com/skudra-go/ant/metrics"
	"github.com/uptrace/opentelemetry-go-extra/otelsql"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
	"gorm.io/gorm"
)

const (
	gormORMName        = "gorm"
	gormTracerName     = "miconsul/internal/database"
	gormPluginName     = "miconsul:trace"
	spanNamePrefix     = "db."
	attrORMName        = attribute.Key("orm.name")
	attrDBRowsAffected = attribute.Key("db.rows_affected")
)

type gormTracePlugin struct {
	tracer     trace.Tracer
	attrs      []attribute.KeyValue
	maskValues bool
}

type gormSpanParentKey struct{}

type gormCallbackRegistrar interface {
	Register(name string, fn func(*gorm.DB)) error
}

// NewGormTracePlugin returns a GORM plugin that records one client span per
// statement named "db.<operation>" after the statement's SQL verb (db.select,
// db.insert, db.update, db.delete, or db.query for any other statement), the
// same names the Ant tracer uses, and after the GORM operation when no SQL was
// built, tagged with the orm.name attribute, and
// reports the connection pool statistics as metrics. attrs are added to every
// span. With maskValues the query text shows "?" in place of every value.
func NewGormTracePlugin(provider trace.TracerProvider, maskValues bool, attrs ...attribute.KeyValue) gorm.Plugin {
	spanAttrs := append([]attribute.KeyValue{attrORMName.String(gormORMName)}, attrs...)

	return &gormTracePlugin{tracer: provider.Tracer(gormTracerName), attrs: spanAttrs, maskValues: maskValues}
}

func (p *gormTracePlugin) Name() string {
	return gormPluginName
}

func (p *gormTracePlugin) Initialize(db *gorm.DB) error {
	if sqlDB, err := db.DB(); err == nil {
		otelsql.ReportDBStatsMetrics(sqlDB)
	}

	callbacks := db.Callback()
	operations := []struct {
		before    gormCallbackRegistrar
		after     gormCallbackRegistrar
		sqlStage  string
		operation string
	}{
		{callbacks.Create().Before("gorm:create"), callbacks.Create().After("gorm:create"), "create", "insert"},
		{callbacks.Query().Before("gorm:query"), callbacks.Query().After("gorm:query"), "query", "select"},
		{callbacks.Update().Before("gorm:update"), callbacks.Update().After("gorm:update"), "update", "update"},
		{callbacks.Delete().Before("gorm:delete"), callbacks.Delete().After("gorm:delete"), "delete", "delete"},
		{callbacks.Row().Before("gorm:row"), callbacks.Row().After("gorm:row"), "row", "query"},
		{callbacks.Raw().Before("gorm:raw"), callbacks.Raw().After("gorm:raw"), "raw", "query"},
	}

	for _, op := range operations {
		if err := op.before.Register("trace:before:"+op.sqlStage, p.before(spanNamePrefix+op.operation)); err != nil {
			return fmt.Errorf("register before %s callback: %w", op.sqlStage, err)
		}
		if err := op.after.Register("trace:after:"+op.sqlStage, p.after); err != nil {
			return fmt.Errorf("register after %s callback: %w", op.sqlStage, err)
		}
	}

	return nil
}

func (p *gormTracePlugin) before(spanName string) func(*gorm.DB) {
	return func(tx *gorm.DB) {
		if tx.DryRun {
			return
		}

		ctx := tx.Statement.Context
		ctx = context.WithValue(ctx, gormSpanParentKey{}, ctx)
		ctx, _ = p.tracer.Start(ctx, spanName, trace.WithSpanKind(trace.SpanKindClient))
		tx.Statement.Context = ctx
	}
}

func (p *gormTracePlugin) after(tx *gorm.DB) {
	if tx.DryRun {
		return
	}

	span := trace.SpanFromContext(tx.Statement.Context)
	if !span.IsRecording() {
		return
	}
	defer span.End()

	attrs := make([]attribute.KeyValue, 0, len(p.attrs)+4)
	attrs = append(attrs, p.attrs...)
	if tx.Dialector.Name() == "sqlite" {
		attrs = append(attrs, semconv.DBSystemNameSQLite)
	}
	vars := tx.Statement.Vars
	if p.maskValues {
		vars = make([]any, len(tx.Statement.Vars))
		for i := range vars {
			vars[i] = "?"
		}
	}
	if sql := tx.Statement.SQL.String(); sql != "" {
		span.SetName(spanNamePrefix + metrics.Operation(sql))
	}
	attrs = append(attrs, semconv.DBQueryTextKey.String(tx.Dialector.Explain(tx.Statement.SQL.String(), vars...)))
	if tx.Statement.Table != "" {
		attrs = append(attrs, semconv.DBCollectionNameKey.String(tx.Statement.Table))
	}
	if tx.Statement.RowsAffected != -1 {
		attrs = append(attrs, attrDBRowsAffected.Int64(tx.Statement.RowsAffected))
	}
	span.SetAttributes(attrs...)

	switch tx.Error {
	case nil, gorm.ErrRecordNotFound, driver.ErrSkip, io.EOF, sql.ErrNoRows:
	default:
		span.RecordError(tx.Error)
		span.SetStatus(codes.Error, tx.Error.Error())
	}

	if parent, ok := tx.Statement.Context.Value(gormSpanParentKey{}).(context.Context); ok {
		tx.Statement.Context = parent
	}
}
