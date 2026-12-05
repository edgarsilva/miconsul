package server

import (
	"context"
	"fmt"
	"runtime/debug"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/log"
	"go.opentelemetry.io/otel/attribute"
	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/trace"
)

// Trace starts a span with the configured tracer and returns updated context.
func (s *Server) Trace(ctx context.Context, spanName string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	if ctx == nil {
		ctx = context.Background()
	}

	if s.Tracer == nil {
		return ctx, trace.SpanFromContext(ctx)
	}

	ctx, span := s.Tracer.Start(ctx, spanName, opts...)
	return ctx, span
}

// SendToWorker passes fn as a job for a worker in the workpool, to be executed as a go routine
// when the a worker is available. It propagates trace context into the worker and recovers panics.
func (s *Server) SendToWorker(ctx context.Context, fn func()) error {
	workerCtx, span := s.Trace(ctx, "server/SendToWorker")
	defer span.End()

	wrapped := func() {
		defer func() {
			if r := recover(); r != nil {
				err := fmt.Errorf("panic in worker: %v", r)
				span.RecordError(err)
				s.emitWorkerError(workerCtx, err)
			}
		}()
		fn()
	}

	if s.wp == nil {
		wrapped()
		return nil
	}

	if err := s.wp.Submit(wrapped); err != nil {
		span.RecordError(err)
		return err
	}
	return nil
}

// LoggerEnabled reports whether the server logger is set and emits for ctx.
func (s *Server) LoggerEnabled(ctx context.Context) bool {
	return s.Logger != nil && s.Logger.Enabled(ctx, otellog.EnabledParameters{})
}

// LogError writes err to stdout and emits it as an error log record named event
// on the server logger, so it reaches the log backend with the trace of ctx.
func (s *Server) LogError(ctx context.Context, event string, err error) {
	if err == nil {
		return
	}

	log.Errorf("%s: %v", event, err)

	if !s.LoggerEnabled(ctx) {
		return
	}

	rec := otellog.Record{}
	rec.SetTimestamp(time.Now())
	rec.SetObservedTimestamp(time.Now())
	rec.SetEventName(event)
	rec.SetBody(attribute.StringValue(event))
	rec.SetSeverity(otellog.SeverityError)
	rec.SetSeverityText("ERROR")
	rec.SetErr(err)
	rec.AddAttributes(
		attribute.String("event", event),
		attribute.String("error", err.Error()),
	)

	s.Logger.Emit(ctx, rec)
}

func (s *Server) emitWorkerError(ctx context.Context, err error) {
	if err == nil || !s.LoggerEnabled(ctx) {
		return
	}

	rec := otellog.Record{}
	rec.SetTimestamp(time.Now())
	rec.SetObservedTimestamp(time.Now())
	rec.SetEventName("worker_panic")
	rec.SetBody(attribute.StringValue("worker_panic"))
	rec.SetSeverity(otellog.SeverityError)
	rec.SetSeverityText("ERROR")
	rec.SetErr(err)
	rec.AddAttributes(
		attribute.String("event", "worker_panic"),
		attribute.String("error", err.Error()),
	)

	s.Logger.Emit(ctx, rec)
}

// panicError is the error a recovered request panic is returned as.
type panicError struct {
	value any
}

func (e *panicError) Error() string {
	return fmt.Sprintf("panic: %v", e.value)
}

// recoverMiddleware recovers a panic in the rest of the chain, records it and
// answers the request through the app error handler.
func (s *Server) recoverMiddleware() fiber.Handler {
	return func(c fiber.Ctx) (err error) {
		defer func() {
			if r := recover(); r != nil {
				err = c.App().ErrorHandler(c, s.recordRequestPanic(c, r))
			}
		}()

		return c.Next()
	}
}

// recordRequestPanic records a recovered request panic on the request span and
// logs it, both with the stack trace. It returns the panic as a *panicError.
func (s *Server) recordRequestPanic(c fiber.Ctx, r any) error {
	ctx := c.Context()
	err := &panicError{value: r}
	trace.SpanFromContext(ctx).RecordError(err, trace.WithStackTrace(true))

	if !s.LoggerEnabled(ctx) {
		return err
	}

	route := c.Path()
	if rt := c.Route(); rt != nil && rt.Path != "" {
		route = rt.Path
	}

	attrs := []attribute.KeyValue{
		attribute.String("event", "request_panic"),
		attribute.String("route", route),
		attribute.String("method", c.Method()),
		attribute.String("error", err.Error()),
		attribute.String("exception.stacktrace", string(debug.Stack())),
	}
	if spanCtx := trace.SpanFromContext(ctx).SpanContext(); spanCtx.IsValid() {
		attrs = append(attrs, attribute.String("trace_id", spanCtx.TraceID().String()))
	}

	rec := otellog.Record{}
	rec.SetTimestamp(time.Now())
	rec.SetObservedTimestamp(time.Now())
	rec.SetEventName("request_panic")
	rec.SetBody(attribute.StringValue("request_panic"))
	rec.SetSeverity(otellog.SeverityError)
	rec.SetSeverityText("ERROR")
	rec.SetErr(err)
	rec.AddAttributes(attrs...)

	s.Logger.Emit(ctx, rec)

	return err
}

func emitStartupBootstrapLog(s *Server) {
	if !s.LoggerEnabled(context.Background()) {
		return
	}

	rec := otellog.Record{}
	rec.SetTimestamp(time.Now())
	rec.SetObservedTimestamp(time.Now())
	rec.SetEventName("server_startup")
	rec.SetBody(attribute.StringValue("server_startup"))
	rec.SetSeverity(otellog.SeverityInfo)
	rec.SetSeverityText("INFO")
	rec.AddAttributes(
		attribute.String("event", "server_startup"),
		attribute.String("started_at", s.StartedAt.UTC().Format(time.RFC3339)),
		attribute.String("ready_at", s.ReadyAt.UTC().Format(time.RFC3339)),
		attribute.Int64("bootstrap_duration_ms", s.BootstrapDuration.Milliseconds()),
		attribute.String("version", s.Env.AppVersion),
		attribute.String("environment", string(s.Env.Environment)),
	)

	s.Logger.Emit(context.Background(), rec)
}
