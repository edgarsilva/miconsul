package cache

import (
	"context"
	"errors"
	"fmt"
	"time"

	"miconsul/internal/lib/valkey"

	"github.com/redis/go-redis/v9"
)

const (
	keyPrefix    = "miconsul:cache:"
	dialTimeout  = time.Second
	ioTimeout    = 500 * time.Millisecond
	startTimeout = 2 * time.Second
)

// Valkey is a cache in a Valkey (or Redis) server. Its keys start with
// "miconsul:cache:", apart from the jobs queue in the same database.
type Valkey struct {
	client *redis.Client
}

// NewValkey connects to the server in cfg and pings it. It returns an error
// when the server does not answer within 2 seconds.
func NewValkey(ctx context.Context, cfg valkey.Config) (*Valkey, error) {
	client := redis.NewClient(&redis.Options{
		Addr:          cfg.Address,
		Password:      cfg.Password,
		DB:            cfg.DB,
		DialTimeout:   dialTimeout,
		ReadTimeout:   ioTimeout,
		WriteTimeout:  ioTimeout,
		MaxRetries:    -1,
		DialerRetries: 1,
	})

	c := &Valkey{client: client}
	pingCtx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	if err := c.Ping(pingCtx); err != nil {
		_ = client.Close()
		return nil, err
	}

	return c, nil
}

// Get returns the value of key, or ErrMiss when there is none.
func (c *Valkey) Get(ctx context.Context, key string) ([]byte, error) {
	value, err := c.client.Get(ctx, keyPrefix+key).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, ErrMiss
	}
	if err != nil {
		return nil, fmt.Errorf("get cache key: %w", err)
	}

	return value, nil
}

// Set stores value under key for ttl.
func (c *Valkey) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if err := c.client.Set(ctx, keyPrefix+key, value, ttl).Err(); err != nil {
		return fmt.Errorf("set cache key: %w", err)
	}

	return nil
}

// Delete removes keys. A key that does not exist is not an error.
func (c *Valkey) Delete(ctx context.Context, keys ...string) error {
	if len(keys) == 0 {
		return nil
	}

	prefixed := make([]string, 0, len(keys))
	for _, key := range keys {
		prefixed = append(prefixed, keyPrefix+key)
	}
	if err := c.client.Del(ctx, prefixed...).Err(); err != nil {
		return fmt.Errorf("delete cache keys: %w", err)
	}

	return nil
}

// Ping checks that the server answers.
func (c *Valkey) Ping(ctx context.Context) error {
	if err := c.client.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("ping valkey: %w", err)
	}

	return nil
}

// Close closes the connections to the server.
func (c *Valkey) Close() error {
	return c.client.Close()
}
