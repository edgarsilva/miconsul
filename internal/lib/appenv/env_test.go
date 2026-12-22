package appenv

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/edgarsilva/simpleenv"
)

func TestEnvHelpers(t *testing.T) {
	t.Run("nil env returns false for all helpers", func(t *testing.T) {
		var env *Env
		if env.IsDevelopment() {
			t.Fatalf("expected IsDevelopment false for nil env")
		}
		if env.IsTest() {
			t.Fatalf("expected IsTest false for nil env")
		}
		if env.IsDevOrTest() {
			t.Fatalf("expected IsDevOrTest false for nil env")
		}
		if env.IsProduction() {
			t.Fatalf("expected IsProduction false for nil env")
		}
		if env.IsValidEnvironment() {
			t.Fatalf("expected IsValidEnvironment false for nil env")
		}
	})

	t.Run("environment helpers map correctly", func(t *testing.T) {
		env := &Env{Environment: EnvironmentDevelopment}
		if !env.IsDevelopment() || !env.IsDevOrTest() {
			t.Fatalf("expected development helpers true")
		}
		if env.IsProduction() || env.IsTest() {
			t.Fatalf("expected non-production/test helpers false")
		}

		env.Environment = EnvironmentTest
		if !env.IsTest() || !env.IsDevOrTest() {
			t.Fatalf("expected test helpers true")
		}

		env.Environment = EnvironmentProduction
		if !env.IsProduction() {
			t.Fatalf("expected IsProduction true")
		}
		if env.IsDevOrTest() {
			t.Fatalf("expected IsDevOrTest false in production")
		}

		env.Environment = "invalid"
		if env.IsValidEnvironment() {
			t.Fatalf("expected invalid environment to fail validation")
		}
	})
}

func TestEnvLoadOptionalDefaults(t *testing.T) {
	setRequiredEnv(t)

	env := &Env{
		AppShutdownTimeout: 10 * time.Second,
		RateLimiterEnabled: true,
		OTelServiceName:    "miconsul",
		OTelTracerServer:   "miconsul.server",
		OTelTracerAuth:     "miconsul.auth",
		JobsEnabled:        false,
		JobsUIEnabled:      false,
		ValkeyHost:         "127.0.0.1",
		ValkeyPort:         6379,
		ValkeyDB:           0,
	}

	if err := simpleenv.Load(env); err != nil {
		t.Fatalf("load env: %v", err)
	}

	if env.AppShutdownTimeout != 10*time.Second {
		t.Fatalf("expected default shutdown timeout 10s, got %v", env.AppShutdownTimeout)
	}
	if !env.RateLimiterEnabled {
		t.Fatalf("expected default rate limiter enabled true")
	}
	if env.OTelServiceName != "miconsul" {
		t.Fatalf("expected default OTel service name, got %q", env.OTelServiceName)
	}
	if env.JobsEnabled {
		t.Fatalf("expected default jobs enabled false")
	}
	if env.JobsUIEnabled {
		t.Fatalf("expected default jobs ui enabled false")
	}
	if env.ValkeyHost != "127.0.0.1" {
		t.Fatalf("expected default valkey host, got %q", env.ValkeyHost)
	}
	if env.ValkeyPort != 6379 {
		t.Fatalf("expected default valkey port 6379, got %d", env.ValkeyPort)
	}
}

func TestNewAppliesDatabasePoolDefaults(t *testing.T) {
	setRequiredEnv(t)

	env, err := New()
	if err != nil {
		t.Fatalf("new env: %v", err)
	}

	if env.DBMaxOpenConns != 10 || env.DBMaxIdleConns != 5 {
		t.Fatalf("expected pool defaults 10/5, got %d/%d", env.DBMaxOpenConns, env.DBMaxIdleConns)
	}
	if env.DBConnMaxLifetime != 30*time.Minute || env.DBConnMaxIdleTime != 5*time.Minute {
		t.Fatalf("expected pool durations 30m/5m, got %v/%v", env.DBConnMaxLifetime, env.DBConnMaxIdleTime)
	}
}

func TestNewAppliesRuntimeSampleDefaults(t *testing.T) {
	setRequiredEnv(t)

	env, err := New()
	if err != nil {
		t.Fatalf("new env: %v", err)
	}

	if env.RuntimeSampleInterval != 5*time.Second || env.RuntimeSampleSize != 720 {
		t.Fatalf("expected runtime sample defaults 5s/720, got %v/%d", env.RuntimeSampleInterval, env.RuntimeSampleSize)
	}
}

func TestNewParsesRuntimeSampleOverrides(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("RUNTIME_SAMPLE_INTERVAL", "10s")
	t.Setenv("RUNTIME_SAMPLE_SIZE", "8640")

	env, err := New()
	if err != nil {
		t.Fatalf("new env: %v", err)
	}

	if env.RuntimeSampleInterval != 10*time.Second || env.RuntimeSampleSize != 8640 {
		t.Fatalf("expected runtime sample overrides 10s/8640, got %v/%d", env.RuntimeSampleInterval, env.RuntimeSampleSize)
	}
}

func TestNewRejectsRuntimeSampleOutOfRange(t *testing.T) {
	for name, set := range map[string]func(*testing.T){
		"interval below 1s": func(t *testing.T) { t.Setenv("RUNTIME_SAMPLE_INTERVAL", "100ms") },
		"size below 1":      func(t *testing.T) { t.Setenv("RUNTIME_SAMPLE_SIZE", "0") },
		"size above max":    func(t *testing.T) { t.Setenv("RUNTIME_SAMPLE_SIZE", "100001") },
	} {
		t.Run(name, func(t *testing.T) {
			setRequiredEnv(t)
			set(t)

			if _, err := New(); err == nil {
				t.Fatal("expected New to reject the value")
			}
		})
	}
}

func TestNewParsesDatabasePoolOverrides(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("DB_MAX_OPEN_CONNS", "20")
	t.Setenv("DB_MAX_IDLE_CONNS", "8")
	t.Setenv("DB_CONN_MAX_LIFETIME", "1h")
	t.Setenv("DB_CONN_MAX_IDLE_TIME", "90s")

	env, err := New()
	if err != nil {
		t.Fatalf("new env: %v", err)
	}

	if env.DBMaxOpenConns != 20 || env.DBMaxIdleConns != 8 {
		t.Fatalf("expected pool overrides 20/8, got %d/%d", env.DBMaxOpenConns, env.DBMaxIdleConns)
	}
	if env.DBConnMaxLifetime != time.Hour || env.DBConnMaxIdleTime != 90*time.Second {
		t.Fatalf("expected pool durations 1h/90s, got %v/%v", env.DBConnMaxLifetime, env.DBConnMaxIdleTime)
	}
}

func TestEnvLoadOptionalOverrides(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("APP_SHUTDOWN_TIMEOUT", "25s")
	t.Setenv("RATE_LIMITER_ENABLED", "false")
	t.Setenv("OTEL_SERVICE_NAME", "  test-service  ")
	t.Setenv("OTEL_TRACER_SERVER", "  tracer.server  ")
	t.Setenv("OTEL_TRACER_AUTH", "  tracer.auth  ")
	t.Setenv("WHATSAPP_PROVIDER", "  twilio  ")
	t.Setenv("TWILIO_ACCOUNT_SID", "  AC123456789  ")
	t.Setenv("TWILIO_AUTH_TOKEN", "  twilio-secret  ")
	t.Setenv("TWILIO_WHATSAPP_FROM", "  whatsapp:+14155238886  ")
	t.Setenv("TWILIO_WHATSAPP_CONTENT_SID", "  HX123456789  ")
	t.Setenv("TWILIO_API_BASE_URL", "  https://api.twilio.com  ")
	t.Setenv("JOBS_ENABLED", "true")
	t.Setenv("JOBS_UI_ENABLED", "true")
	t.Setenv("VALKEY_HOST", "  valkey  ")
	t.Setenv("VALKEY_PORT", "6380")
	t.Setenv("VALKEY_DB", "2")

	env := &Env{
		AppShutdownTimeout: 10 * time.Second,
		RateLimiterEnabled: true,
		OTelServiceName:    "miconsul",
		OTelTracerServer:   "miconsul.server",
		OTelTracerAuth:     "miconsul.auth",
		JobsEnabled:        false,
		JobsUIEnabled:      false,
		ValkeyHost:         "127.0.0.1",
		ValkeyPort:         6379,
		ValkeyDB:           0,
	}

	if err := simpleenv.Load(env); err != nil {
		t.Fatalf("load env: %v", err)
	}

	if env.AppShutdownTimeout != 25*time.Second {
		t.Fatalf("expected parsed shutdown timeout 25s, got %v", env.AppShutdownTimeout)
	}
	if env.RateLimiterEnabled {
		t.Fatalf("expected parsed rate limiter enabled false")
	}
	if env.OTelServiceName != "test-service" {
		t.Fatalf("expected trimmed OTel service name, got %q", env.OTelServiceName)
	}
	if env.OTelTracerServer != "tracer.server" {
		t.Fatalf("expected trimmed tracer server, got %q", env.OTelTracerServer)
	}
	if env.OTelTracerAuth != "tracer.auth" {
		t.Fatalf("expected trimmed tracer auth, got %q", env.OTelTracerAuth)
	}
	if env.WhatsAppProvider != "twilio" {
		t.Fatalf("expected trimmed whatsapp provider, got %q", env.WhatsAppProvider)
	}
	if env.TwilioAccountSID != "AC123456789" {
		t.Fatalf("expected trimmed twilio account sid, got %q", env.TwilioAccountSID)
	}
	if env.TwilioAuthToken != "twilio-secret" {
		t.Fatalf("expected trimmed twilio auth token, got %q", env.TwilioAuthToken)
	}
	if env.TwilioWhatsAppFrom != "whatsapp:+14155238886" {
		t.Fatalf("expected trimmed twilio whatsapp from, got %q", env.TwilioWhatsAppFrom)
	}
	if env.TwilioWhatsAppContentSID != "HX123456789" {
		t.Fatalf("expected trimmed twilio whatsapp content sid, got %q", env.TwilioWhatsAppContentSID)
	}
	if env.TwilioAPIBaseURL != "https://api.twilio.com" {
		t.Fatalf("expected trimmed twilio api base url, got %q", env.TwilioAPIBaseURL)
	}
	if !env.JobsEnabled {
		t.Fatalf("expected parsed jobs enabled true")
	}
	if !env.JobsUIEnabled {
		t.Fatalf("expected parsed jobs ui enabled true")
	}
	if env.ValkeyHost != "valkey" {
		t.Fatalf("expected trimmed valkey host, got %q", env.ValkeyHost)
	}
	if env.ValkeyPort != 6380 {
		t.Fatalf("expected parsed valkey port 6380, got %d", env.ValkeyPort)
	}
	if env.ValkeyDB != 2 {
		t.Fatalf("expected parsed valkey db 2, got %d", env.ValkeyDB)
	}
}

func TestEnvLoadInvalidDuration(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("APP_SHUTDOWN_TIMEOUT", "not-a-duration")

	env := &Env{AppShutdownTimeout: 10 * time.Second}
	if err := simpleenv.Load(env); err == nil {
		t.Fatalf("expected invalid duration error")
	}
}

func TestNewLoadsEnvironment(t *testing.T) {
	setRequiredEnv(t)

	env, err := New()
	if err != nil {
		t.Fatalf("unexpected New error: %v", err)
	}
	if env == nil {
		t.Fatalf("expected non-nil env")
	}
	if env.AppName != "miconsul" {
		t.Fatalf("expected app name from env, got %q", env.AppName)
	}
	if env.RateLimiterEnabled != true {
		t.Fatalf("expected default rate limiter enabled true")
	}
}

func TestNewRefusesACacheInTheJobsValkeyDB(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("CACHE_ENABLED", "true")

	env, err := New()
	if err != nil {
		t.Fatalf("New() with the default databases error = %v", err)
	}
	if env.ValkeyDB != 0 || env.ValkeyCacheDB != 1 {
		t.Fatalf("databases = jobs %d, cache %d; want 0 and 1", env.ValkeyDB, env.ValkeyCacheDB)
	}

	t.Setenv("VALKEY_CACHE_DB", "0")
	if _, err := New(); !errors.Is(err, ErrValkeyCacheDBShared) {
		t.Fatalf("New() error = %v, want ErrValkeyCacheDBShared", err)
	}

	t.Setenv("CACHE_ENABLED", "false")
	if _, err := New(); err != nil {
		t.Fatalf("New() with the cache off error = %v", err)
	}
}

func TestNewRequiresOTLPEndpointInProduction(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("APP_ENV", "production")

	if _, err := New(); !errors.Is(err, ErrOTLPEndpointRequired) {
		t.Fatalf("expected ErrOTLPEndpointRequired, got %v", err)
	}

	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "lgtm:4317")
	if _, err := New(); err != nil {
		t.Fatalf("expected production env with endpoint to load, got %v", err)
	}
}

func TestNewAcceptsCookieSecretAllowedLengths(t *testing.T) {
	tests := []struct {
		name   string
		secret string
	}{
		{name: "16 bytes", secret: "1234567890abcdef"},
		{name: "24 bytes", secret: "1234567890abcdefghijklmn"},
		{name: "32 bytes", secret: "12345678901234567890123456789012"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setRequiredEnv(t)
			t.Setenv("COOKIE_SECRET", tc.secret)

			env, err := New()
			if err != nil {
				t.Fatalf("unexpected New error: %v", err)
			}
			if env == nil {
				t.Fatalf("expected non-nil env")
			}
		})
	}
}

func TestNewReturnsErrorOnLoadFailure(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("COOKIE_SECRET", "too-short")

	env, err := New()
	if err == nil {
		t.Fatalf("expected New to return error when env vars are invalid")
	}
	if env != nil {
		t.Fatalf("expected nil env on load failure")
	}
}

func TestNewReturnsErrorWhenRequiredEnvMissing(t *testing.T) {
	setRequiredEnv(t)
	if err := os.Unsetenv("APP_NAME"); err != nil {
		t.Fatalf("unset APP_NAME: %v", err)
	}

	env, err := New()
	if err == nil {
		t.Fatalf("expected New to return error when required env vars are missing")
	}
	if env != nil {
		t.Fatalf("expected nil env on load failure")
	}
}

func setRequiredEnv(t *testing.T) {
	t.Helper()
	clearEnv(t,
		"APP_SHUTDOWN_TIMEOUT",
		"RATE_LIMITER_ENABLED",
		"CACHE_ENABLED",
		"DB_MAX_OPEN_CONNS",
		"DB_MAX_IDLE_CONNS",
		"DB_CONN_MAX_LIFETIME",
		"DB_CONN_MAX_IDLE_TIME",
		"RUNTIME_SAMPLE_INTERVAL",
		"RUNTIME_SAMPLE_SIZE",
		"LOGTO_RESOURCE",
		"LOGTO_URL",
		"LOGTO_APP_ID",
		"LOGTO_APP_SECRET",
		"OTEL_EXPORTER_OTLP_ENDPOINT",
		"OTEL_EXPORTER_OTLP_INSECURE",
		"OTEL_SERVICE_NAME",
		"OTEL_TRACER_SERVER",
		"OTEL_TRACER_AUTH",
		"WHATSAPP_PROVIDER",
		"TWILIO_ACCOUNT_SID",
		"TWILIO_AUTH_TOKEN",
		"TWILIO_WHATSAPP_FROM",
		"TWILIO_WHATSAPP_CONTENT_SID",
		"TWILIO_API_BASE_URL",
		"JOBS_ENABLED",
		"JOBS_UI_ENABLED",
		"VALKEY_HOST",
		"VALKEY_PORT",
		"VALKEY_PASSWORD",
		"VALKEY_DB",
		"VALKEY_CACHE_DB",
	)

	t.Setenv("APP_ENV", "test")
	t.Setenv("APP_NAME", "miconsul")
	t.Setenv("APP_PROTOCOL", "http")
	t.Setenv("APP_DOMAIN", "localhost")
	t.Setenv("APP_VERSION", "test")
	t.Setenv("APP_PORT", "3000")
	t.Setenv("COOKIE_SECRET", "12345678901234567890123456789012")
	t.Setenv("JWT_SECRET", "test-jwt-secret")
	t.Setenv("DB_PATH", "tmp/db.sqlite")
	t.Setenv("SESSION_DB_PATH", "tmp/session.sqlite")
	t.Setenv("EMAIL_SENDER", "sender")
	t.Setenv("EMAIL_SECRET", "secret")
	t.Setenv("EMAIL_FROM_ADDRESS", "sender@example.com")
	t.Setenv("EMAIL_SMTP_URL", "smtp://localhost:1025")
	t.Setenv("GOOSE_DRIVER", "sqlite")
	t.Setenv("GOOSE_DBSTRING", "tmp/db.sqlite")
	t.Setenv("GOOSE_MIGRATION_DIR", "internal/db/migrations")
	t.Setenv("ASSETS_DIR", "static")
}

func clearEnv(t *testing.T, keys ...string) {
	t.Helper()

	for _, key := range keys {
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unset %s: %v", key, err)
		}
	}
}
