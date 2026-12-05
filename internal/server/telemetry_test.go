package server

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"miconsul/internal/lib/appenv"

	otellog "go.opentelemetry.io/otel/log"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/trace/noop"
)

func TestSetupTracerAndLoggerUseInjectedProviders(t *testing.T) {
	exporter := &recordingLogExporter{}
	s := &Server{
		Env:            &appenv.Env{AppName: "miconsul", OTelTracerServer: "miconsul.server"},
		TracerProvider: noop.NewTracerProvider(),
		LoggerProvider: sdklog.NewLoggerProvider(sdklog.WithProcessor(sdklog.NewSimpleProcessor(exporter))),
		StartedAt:      time.Now(),
		ReadyAt:        time.Now(),
	}

	setupTracer(s)
	setupLogger(s)
	if s.Tracer == nil {
		t.Fatal("expected tracer from the injected tracer provider")
	}

	emitStartupBootstrapLog(s)

	scopes := exporter.scopes()
	if len(scopes) != 1 || scopes[0] != "miconsul.server" {
		t.Fatalf("expected one record from scope miconsul.server, got %v", scopes)
	}
}

func TestLogErrorEmitsAnErrorRecord(t *testing.T) {
	exporter := &recordingLogExporter{}
	s := &Server{
		Env:            &appenv.Env{AppName: "miconsul", OTelTracerServer: "miconsul.server"},
		LoggerProvider: sdklog.NewLoggerProvider(sdklog.WithProcessor(sdklog.NewSimpleProcessor(exporter))),
	}
	setupLogger(s)

	s.LogError(t.Context(), "attach_profile_pic", errors.New("store down"))
	s.LogError(t.Context(), "ignored", nil)

	exporter.mu.Lock()
	defer exporter.mu.Unlock()
	if len(exporter.records) != 1 {
		t.Fatalf("records = %d, want one: a nil error emits nothing", len(exporter.records))
	}
	rec := exporter.records[0]
	if rec.EventName() != "attach_profile_pic" || rec.Severity() != otellog.SeverityError {
		t.Fatalf("record = %q severity %v, want attach_profile_pic at error", rec.EventName(), rec.Severity())
	}
}

type recordingLogExporter struct {
	mu      sync.Mutex
	records []sdklog.Record
}

func (e *recordingLogExporter) Export(_ context.Context, records []sdklog.Record) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, r := range records {
		e.records = append(e.records, r.Clone())
	}
	return nil
}

func (e *recordingLogExporter) Shutdown(context.Context) error   { return nil }
func (e *recordingLogExporter) ForceFlush(context.Context) error { return nil }

func (e *recordingLogExporter) scopes() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	scopes := make([]string, 0, len(e.records))
	for _, r := range e.records {
		scopes = append(scopes, r.InstrumentationScope().Name)
	}
	return scopes
}
