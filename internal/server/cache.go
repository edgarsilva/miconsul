package server

import (
	"context"
	"time"
)

// Cache stores short-lived values by key. Get returns cache.ErrMiss when it
// holds no value for a key.
type Cache interface {
	Get(ctx context.Context, key string) ([]byte, error)
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
	Delete(ctx context.Context, keys ...string) error
}
