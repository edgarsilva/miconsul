package cache

import (
	"errors"
	"strconv"
	"testing"

	"miconsul/internal/lib/appenv"

	"github.com/alicebob/miniredis/v2"
)

func valkeyEnv(t *testing.T, server *miniredis.Miniredis) *appenv.Env {
	t.Helper()

	port, err := strconv.Atoi(server.Port())
	if err != nil {
		t.Fatalf("miniredis port: %v", err)
	}

	return &appenv.Env{CacheEnabled: true, ValkeyHost: server.Host(), ValkeyPort: port, ValkeyCacheDB: 1}
}

func TestNewIsOffWithoutCacheEnabled(t *testing.T) {
	c, shutdown, err := New(t.Context(), &appenv.Env{})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if _, ok := c.(Off); !ok {
		t.Fatalf("New() = %T, want Off", c)
	}
	if err := shutdown(); err != nil {
		t.Fatalf("shutdown() error = %v", err)
	}
}

func TestNewConnectsToValkeyWithCacheEnabled(t *testing.T) {
	server := miniredis.RunT(t)

	c, shutdown, err := New(t.Context(), valkeyEnv(t, server))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	t.Cleanup(func() { _ = shutdown() })

	if err := c.Set(t.Context(), "k", []byte("v"), 0); err != nil {
		t.Fatalf("Set() error = %v", err)
	}
	if keys := server.DB(1).Keys(); len(keys) != 1 || keys[0] != "miconsul:cache:k" {
		t.Fatalf("keys in database 1 = %v, want [miconsul:cache:k]", keys)
	}
	if keys := server.DB(0).Keys(); len(keys) != 0 {
		t.Fatalf("keys in database 0 = %v, want none", keys)
	}
}

func TestNewShutdownClosesTheValkeyConnection(t *testing.T) {
	server := miniredis.RunT(t)

	c, shutdown, err := New(t.Context(), valkeyEnv(t, server))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if err := shutdown(); err != nil {
		t.Fatalf("shutdown() error = %v", err)
	}

	if err := c.Ping(t.Context()); err == nil {
		t.Fatal("Ping() after shutdown succeeded, want a closed-client error")
	}
}

func TestNewFailsWhenValkeyDoesNotAnswer(t *testing.T) {
	server := miniredis.RunT(t)
	env := valkeyEnv(t, server)
	server.Close()

	c, _, err := New(t.Context(), env)
	if err == nil {
		t.Fatal("New() succeeded without Valkey")
	}
	if c != nil {
		t.Fatalf("New() cache = %T, want nil on error", c)
	}
}

func TestNewRequiresAnEnvironment(t *testing.T) {
	if _, _, err := New(t.Context(), nil); err == nil || errors.Is(err, ErrMiss) {
		t.Fatalf("New(nil) error = %v, want an environment error", err)
	}
}
