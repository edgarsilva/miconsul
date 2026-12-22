package server

import (
	"path/filepath"
	"testing"

	"miconsul/internal/database"
	"miconsul/internal/lib/appenv"
	"miconsul/internal/lib/cache"
	"miconsul/internal/lib/objstore"

	lognoop "go.opentelemetry.io/otel/log/noop"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/trace/noop"
)

type cacheStub struct{ cache.Off }

func TestNewUsesTheOffCacheWithoutWithCache(t *testing.T) {
	t.Chdir("../..")

	s, err := New(
		WithEnv(&appenv.Env{Environment: appenv.EnvironmentTest, CookieSecret: "0123456789abcdef0123456789abcdef", SessionDBPath: filepath.Join(t.TempDir(), "session.sqlite")}),
		WithDatabase(&database.Database{}),
		WithTracerProvider(noop.NewTracerProvider()),
		WithMeterProvider(metricnoop.NewMeterProvider()),
		WithLoggerProvider(lognoop.NewLoggerProvider()),
		WithObjectStore(&objstore.Disk{}),
		WithCache(nil),
	)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	if _, ok := s.Cache.(cache.Off); !ok {
		t.Fatalf("Cache = %T, want cache.Off", s.Cache)
	}
}
