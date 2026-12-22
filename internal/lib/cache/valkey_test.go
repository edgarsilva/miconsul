package cache

import (
	"context"
	"errors"
	"testing"
	"time"

	"miconsul/internal/lib/valkey"

	"github.com/alicebob/miniredis/v2"
)

func newTestValkey(t *testing.T) (*Valkey, *miniredis.Miniredis) {
	t.Helper()

	server := miniredis.RunT(t)
	c, err := NewValkey(t.Context(), valkey.Config{Address: server.Addr()})
	if err != nil {
		t.Fatalf("new valkey: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })

	return c, server
}

func TestValkeyGetMissesAnUnknownKey(t *testing.T) {
	c, _ := newTestValkey(t)

	if _, err := c.Get(t.Context(), "nope"); !errors.Is(err, ErrMiss) {
		t.Fatalf("Get() error = %v, want ErrMiss", err)
	}
}

func TestValkeySetStoresUnderThePrefixWithTheTTL(t *testing.T) {
	c, server := newTestValkey(t)

	if err := c.Set(t.Context(), "user:7:stats", []byte("v1"), time.Minute); err != nil {
		t.Fatalf("Set() error = %v", err)
	}

	got, err := c.Get(t.Context(), "user:7:stats")
	if err != nil || string(got) != "v1" {
		t.Fatalf("Get() = %q, %v; want v1", got, err)
	}
	if stored, _ := server.Get("miconsul:cache:user:7:stats"); stored != "v1" {
		t.Fatalf("stored value = %q, want v1 under the prefix", stored)
	}
	if ttl := server.TTL("miconsul:cache:user:7:stats"); ttl != time.Minute {
		t.Fatalf("TTL = %v, want 1m", ttl)
	}

	server.FastForward(time.Minute)
	if _, err := c.Get(t.Context(), "user:7:stats"); !errors.Is(err, ErrMiss) {
		t.Fatalf("Get() after the TTL error = %v, want ErrMiss", err)
	}
}

func TestValkeyDeleteRemovesKeys(t *testing.T) {
	c, _ := newTestValkey(t)
	ctx := t.Context()

	_ = c.Set(ctx, "a", []byte("1"), time.Minute)
	_ = c.Set(ctx, "b", []byte("2"), time.Minute)
	if err := c.Delete(ctx, "a", "b", "missing"); err != nil {
		t.Fatalf("Delete() error = %v", err)
	}
	for _, key := range []string{"a", "b"} {
		if _, err := c.Get(ctx, key); !errors.Is(err, ErrMiss) {
			t.Fatalf("Get(%q) error = %v, want ErrMiss", key, err)
		}
	}
}

func TestValkeyReportsAServerThatIsDown(t *testing.T) {
	c, server := newTestValkey(t)
	server.Close()

	if _, err := c.Get(t.Context(), "k"); err == nil || errors.Is(err, ErrMiss) {
		t.Fatalf("Get() error = %v, want a server error that is not a miss", err)
	}
	if err := c.Ping(t.Context()); err == nil {
		t.Fatal("Ping() succeeded on a stopped server")
	}
}

func TestNewValkeyFailsWithoutAServer(t *testing.T) {
	server := miniredis.RunT(t)
	addr := server.Addr()
	server.Close()

	if _, err := NewValkey(context.Background(), valkey.Config{Address: addr}); err == nil {
		t.Fatal("NewValkey() succeeded without a server")
	}
}

func TestOffAlwaysMisses(t *testing.T) {
	var c Off
	if err := c.Set(t.Context(), "k", []byte("v"), time.Minute); err != nil {
		t.Fatalf("Set() error = %v", err)
	}
	if _, err := c.Get(t.Context(), "k"); !errors.Is(err, ErrMiss) {
		t.Fatalf("Get() error = %v, want ErrMiss", err)
	}
}
