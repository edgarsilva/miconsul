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

func TestHealthReportsTheCacheOnlyWhenItIsOn(t *testing.T) {
	tests := []struct {
		name  string
		cache Cache
		want  int
	}{
		{"on", &cacheStub{}, 1},
		{"off", cache.Off{}, 0},
		{"none", nil, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &Server{}
			if err := WithCache(tt.cache)(s); err != nil {
				t.Fatalf("WithCache() error = %v", err)
			}

			got := s.runHealthChecks(t.Context())
			if len(got) != tt.want {
				t.Fatalf("dependencies = %+v, want %d", got, tt.want)
			}
			if tt.want == 1 && (got[0].Name != "cache" || !got[0].OK) {
				t.Errorf("dependency = %+v, want a passing cache", got[0])
			}
		})
	}
}
