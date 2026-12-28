package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"miconsul/internal/lib/appenv"

	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/log/embedded"
	lognoop "go.opentelemetry.io/otel/log/noop"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

func TestIsExpectedServerCloseError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil error", err: nil, want: true},
		{name: "context canceled", err: context.Canceled, want: true},
		{name: "http server closed", err: http.ErrServerClosed, want: true},
		{name: "wrapped http server closed", err: fmt.Errorf("wrapped: %w", http.ErrServerClosed), want: true},
		{name: "network closed", err: net.ErrClosed, want: true},
		{name: "message contains server closed", err: errors.New("server closed unexpectedly"), want: true},
		{name: "message contains listener closed", err: errors.New("listener closed"), want: true},
		{name: "message contains closed network connection", err: errors.New("use of closed network connection"), want: true},
		{name: "unexpected error", err: errors.New("boom"), want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := isExpectedServerCloseError(tc.err)
			if got != tc.want {
				t.Fatalf("isExpectedServerCloseError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestShouldLogServerError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil error", err: nil, want: false},
		{name: "context canceled", err: context.Canceled, want: false},
		{name: "http server closed", err: http.ErrServerClosed, want: false},
		{name: "unexpected error", err: errors.New("boom"), want: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := shouldLogServerError(tc.err)
			if got != tc.want {
				t.Fatalf("shouldLogServerError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestSetupEnv(t *testing.T) {
	t.Run("loads env from process and returns parsed config", func(t *testing.T) {
		useTempWorkingDir(t)
		setRequiredEnv(t, map[string]string{})

		env, err := setupEnv()
		if err != nil {
			t.Fatalf("setupEnv() unexpected error: %v", err)
		}
		if env == nil {
			t.Fatal("setupEnv() expected non-nil env")
		}
		if env.AppName != "miconsul-test" {
			t.Fatalf("setupEnv() AppName = %q, want %q", env.AppName, "miconsul-test")
		}
	})

	t.Run("returns error when required env is missing", func(t *testing.T) {
		useTempWorkingDir(t)
		setRequiredEnv(t, map[string]string{"APP_NAME": ""})

		env, err := setupEnv()
		if err == nil {
			t.Fatal("setupEnv() expected error")
		}
		if env != nil {
			t.Fatal("setupEnv() expected nil env on error")
		}
	})
}

func TestSetupTelemetry(t *testing.T) {
	t.Run("builds telemetry runtime with real constructors", func(t *testing.T) {
		env := &appenv.Env{
			Environment:      appenv.EnvironmentDevelopment,
			AppName:          "miconsul-test",
			AppVersion:       "test",
			OTelTracerServer: "miconsul.server",
		}

		telemetry, err := setupTelemetry(context.Background(), env)
		if err != nil {
			t.Fatalf("setupTelemetry() unexpected error: %v", err)
		}
		if telemetry.tracerProvider == nil || telemetry.meterProvider == nil {
			t.Fatal("setupTelemetry() expected tracer and meter providers")
		}
		if telemetry.shutdownTracer == nil || telemetry.shutdownMetrics == nil || telemetry.shutdownLogs == nil {
			t.Fatal("setupTelemetry() expected shutdown callbacks")
		}
		if err := telemetry.shutdownTracer(); err != nil {
			t.Fatalf("setupTelemetry() shutdown tracer error: %v", err)
		}
		if err := telemetry.shutdownMetrics(); err != nil {
			t.Fatalf("setupTelemetry() shutdown metrics error: %v", err)
		}
		if err := telemetry.shutdownLogs(); err != nil {
			t.Fatalf("setupTelemetry() shutdown logs error: %v", err)
		}
	})

	t.Run("returns error for nil env", func(t *testing.T) {
		_, err := setupTelemetry(context.Background(), nil)
		if err == nil {
			t.Fatal("setupTelemetry() expected error")
		}
	})
}

func TestSetupDB(t *testing.T) {
	t.Run("creates sqlite db and applies migrations", func(t *testing.T) {
		env := &appenv.Env{DBPath: filepath.Join(t.TempDir(), "app.sqlite")}

		db, err := setupDB(env, noopTelemetry())
		if err != nil {
			if strings.Contains(err.Error(), "no such module: fts5") {
				return
			}
			t.Fatalf("setupDB() unexpected error: %v", err)
		}
		t.Cleanup(func() {
			_ = db.Close()
		})

		sqlDB, err := db.SQLDB()
		if err != nil {
			t.Fatalf("setupDB() SQLDB error: %v", err)
		}
		if err := sqlDB.Ping(); err != nil {
			t.Fatalf("setupDB() ping error: %v", err)
		}

		var tableCount int
		if err := sqlDB.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'goose_db_version'").Scan(&tableCount); err != nil {
			t.Fatalf("setupDB() verify goose table failed: %v", err)
		}
		if tableCount != 1 {
			t.Fatalf("setupDB() expected goose_db_version table, got count %d", tableCount)
		}
	})

	t.Run("returns error for nil env", func(t *testing.T) {
		_, err := setupDB(nil, noopTelemetry())
		if err == nil {
			t.Fatal("setupDB() expected error")
		}
	})
}

func TestBootstrapServer(t *testing.T) {
	setWorkingDirToRepoRoot(t)
	setRequiredEnv(t, map[string]string{})
	skipIfNoFTS5(t)

	result, err := bootstrapServer(context.Background())
	if err != nil {
		t.Fatalf("bootstrapServer() unexpected error: %v", err)
	}
	t.Cleanup(result.cleanup)

	if result.server == nil {
		t.Fatal("bootstrapServer() expected non-nil server")
	}
	if result.server.App == nil {
		t.Fatal("bootstrapServer() expected non-nil app")
	}
	if result.server.SessionStore == nil {
		t.Fatal("bootstrapServer() expected non-nil session store")
	}

	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	resp, err := result.server.App.Test(req)
	if err != nil {
		t.Fatalf("bootstrapServer() readyz request failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bootstrapServer() expected /readyz to report ready, got status %d", resp.StatusCode)
	}
}

func TestBootstrapServerSetupEnvFailure(t *testing.T) {
	setWorkingDirToRepoRoot(t)
	setRequiredEnv(t, map[string]string{"APP_NAME": ""})

	result, err := bootstrapServer(context.Background())
	if err == nil {
		t.Fatal("bootstrapServer() expected error")
	}
	result.cleanup()
}

func TestSetupWorkpool(t *testing.T) {
	pool, shutdown, err := setupWorkpool(1, time.Second)
	if err != nil {
		t.Fatalf("setupWorkpool() error = %v", err)
	}
	if pool == nil {
		t.Fatal("setupWorkpool() expected pool")
	}
	if pool.AntsPool() == nil {
		t.Fatal("setupWorkpool() expected ants pool")
	}
	if err := shutdown(); err != nil {
		t.Fatalf("shutdown() error = %v", err)
	}
}

func TestSetupJobs(t *testing.T) {
	runtime, err := setupJobs(&appenv.Env{JobsEnabled: false})
	if err != nil {
		t.Fatalf("setupJobs() unexpected error: %v", err)
	}
	if runtime == nil {
		t.Fatal("setupJobs() expected runtime")
	}
}

func TestRunServerLifecycle(t *testing.T) {
	t.Parallel()

	t.Run("does not shutdown when listen exits immediately", func(t *testing.T) {
		t.Parallel()

		runner := newFakeRunner(errors.New("listen failed"))

		done := make(chan struct{})
		go func() {
			runServerLifecycle(context.Background(), runner, 8080, 200*time.Millisecond)
			close(done)
		}()

		runner.unblockListen()
		<-done

		if runner.shutdownCalled() {
			t.Fatal("runServerLifecycle() expected no shutdown call")
		}
	})

	t.Run("attempts graceful shutdown when context is canceled", func(t *testing.T) {
		t.Parallel()

		runner := newFakeRunner(net.ErrClosed)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		runServerLifecycle(ctx, runner, 8080, 200*time.Millisecond)

		if !runner.shutdownCalled() {
			t.Fatal("runServerLifecycle() expected shutdown call")
		}
	})
}

type fakeRunner struct {
	listenErr error

	startedListen chan struct{}
	listenBlock   chan struct{}

	shutdownOnce sync.Once
	shutdownHits atomic.Int32
}

func newFakeRunner(listenErr error) *fakeRunner {
	return &fakeRunner{
		listenErr:     listenErr,
		startedListen: make(chan struct{}),
		listenBlock:   make(chan struct{}),
	}
}

func (r *fakeRunner) Listen(_ ...int) error {
	close(r.startedListen)
	<-r.listenBlock
	return r.listenErr
}

func (r *fakeRunner) ShutdownWithContext(context.Context) error {
	r.shutdownHits.Add(1)
	r.shutdownOnce.Do(func() {
		close(r.listenBlock)
	})

	return nil
}

func (r *fakeRunner) unblockListen() {
	<-r.startedListen
	r.shutdownOnce.Do(func() {
		close(r.listenBlock)
	})
}

func (r *fakeRunner) shutdownCalled() bool {
	return r.shutdownHits.Load() > 0
}

func useTempWorkingDir(t *testing.T) {
	t.Helper()

	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}

	tmpDir := t.TempDir()
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatalf("chdir temp dir: %v", err)
	}

	t.Cleanup(func() {
		if err := os.Chdir(originalWD); err != nil {
			t.Fatalf("restore working dir: %v", err)
		}
	})
}

func setRequiredEnv(t *testing.T, overrides map[string]string) {
	t.Helper()

	values := map[string]string{
		"APP_ENV":              "development",
		"APP_NAME":             "miconsul-test",
		"APP_PROTOCOL":         "http",
		"APP_DOMAIN":           "localhost",
		"APP_VERSION":          "test",
		"APP_PORT":             "3000",
		"COOKIE_SECRET":        "0123456789abcdef0123456789abcdef",
		"JWT_SECRET":           "jwt-test-secret",
		"DB_PATH":              filepath.Join(t.TempDir(), "env_app.sqlite"),
		"SESSION_DB_PATH":      filepath.Join(t.TempDir(), "env_session.sqlite"),
		"EMAIL_SENDER":         "test",
		"EMAIL_SECRET":         "test",
		"EMAIL_FROM_ADDRESS":   "test@example.com",
		"EMAIL_SMTP_URL":       "smtp://localhost:1025",
		"GOOSE_DRIVER":         "sqlite3",
		"GOOSE_DBSTRING":       "file:test.sqlite",
		"GOOSE_MIGRATION_DIR":  ".",
		"ASSETS_DIR":           t.TempDir(),
		"OBJECT_STORE_BACKEND": "disk",
	}

	maps.Copy(values, overrides)

	for key, value := range values {
		t.Setenv(key, value)
	}
}

func setWorkingDirToRepoRoot(t *testing.T) {
	t.Helper()

	originalWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("get working directory: %v", err)
	}

	root, err := findRepoRoot(originalWD)
	if err != nil {
		t.Fatalf("find repo root: %v", err)
	}

	if err := os.Chdir(root); err != nil {
		t.Fatalf("chdir repo root: %v", err)
	}

	t.Cleanup(func() {
		if err := os.Chdir(originalWD); err != nil {
			t.Fatalf("restore working directory: %v", err)
		}
	})
}

func findRepoRoot(start string) (string, error) {
	dir := start
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return "", os.ErrNotExist
		}

		dir = parent
	}
}

func skipIfNoFTS5(t *testing.T) {
	t.Helper()

	db, err := setupDB(&appenv.Env{DBPath: filepath.Join(t.TempDir(), "fts5_probe.sqlite")}, noopTelemetry())
	if err != nil {
		if strings.Contains(err.Error(), "no such module: fts5") {
			t.Skip("sqlite fts5 extension is not available in this environment")
		}

		t.Fatalf("fts5 probe failed: %v", err)
	}

	_ = db.Close()
}

type recordCounter struct {
	embedded.Logger
	records int
}

func (c *recordCounter) Emit(context.Context, otellog.Record)                    { c.records++ }
func (c *recordCounter) Enabled(context.Context, otellog.EnabledParameters) bool { return true }

type recordCounterProvider struct {
	embedded.LoggerProvider
	logger *recordCounter
}

func (p recordCounterProvider) Logger(string, ...otellog.LoggerOption) otellog.Logger {
	return p.logger
}

func TestSetupDBSendsStatementsToItsTelemetryProviders(t *testing.T) {
	skipIfNoFTS5(t)

	spans := tracetest.NewSpanRecorder()
	reader := sdkmetric.NewManualReader()
	logs := &recordCounter{}
	telemetry := telemetryRuntime{
		tracerProvider: sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)),
		meterProvider:  sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)),
		loggerProvider: recordCounterProvider{logger: logs},
	}

	db, err := setupDB(&appenv.Env{DBPath: filepath.Join(t.TempDir(), "telemetry.sqlite")}, telemetry)
	if err != nil {
		t.Fatalf("setupDB() error: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	if _, err := db.Users.Count(t.Context()); err != nil {
		t.Fatalf("count users: %v", err)
	}

	if len(spans.Ended()) == 0 {
		t.Error("no statement span reached the tracer provider")
	}
	if logs.records == 0 {
		t.Error("no statement log record reached the logger provider")
	}

	var collected metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &collected); err != nil {
		t.Fatalf("collect metrics: %v", err)
	}
	names := []string{}
	for _, scope := range collected.ScopeMetrics {
		for _, m := range scope.Metrics {
			names = append(names, m.Name)
		}
	}
	if !slices.Contains(names, "db.client.operation.duration") {
		t.Errorf("no statement metric reached the meter provider: %v", names)
	}
}

func noopTelemetry() telemetryRuntime {
	return telemetryRuntime{
		loggerProvider: lognoop.NewLoggerProvider(),
		tracerProvider: tracenoop.NewTracerProvider(),
		meterProvider:  metricnoop.NewMeterProvider(),
	}
}

func TestBootstrapServerStartsRuntimeSampler(t *testing.T) {
	setWorkingDirToRepoRoot(t)
	setRequiredEnv(t, map[string]string{})
	skipIfNoFTS5(t)

	result, err := bootstrapServer(t.Context())
	if err != nil {
		t.Fatalf("bootstrapServer() unexpected error: %v", err)
	}
	t.Cleanup(result.cleanup)

	deadline := time.Now().Add(2 * time.Second)
	for len(result.server.RuntimeHistory()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("bootstrapServer() expected the runtime sampler to record a sample")
		}
		time.Sleep(time.Millisecond)
	}
}
