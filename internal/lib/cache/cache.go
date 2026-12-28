// Package cache stores short-lived values by key: in Valkey, or nowhere when
// the cache is off.
package cache

import (
	"context"
	"errors"
	"fmt"
	"time"

	"miconsul/internal/lib/appenv"
	"miconsul/internal/lib/valkey"
)

var (
	// ErrMiss is returned by Get when the cache holds no value for the key.
	ErrMiss = errors.New("cache miss")
	// ErrOff is returned by Ping when there is no cache.
	ErrOff = errors.New("cache is off")
)

// Cache is the cache New returns: Valkey or Off.
type Cache interface {
	Get(ctx context.Context, key string) ([]byte, error)
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
	Delete(ctx context.Context, keys ...string) error
	Ping(ctx context.Context) error
}

// New returns the Valkey cache in env when CACHE_ENABLED is set, and Off
// otherwise. The cache uses database VALKEY_CACHE_DB, apart from the jobs
// queue. shutdownFn closes the connection. It returns an error when Valkey
// does not answer.
func New(ctx context.Context, env *appenv.Env) (c Cache, shutdownFn func() error, err error) {
	if env == nil {
		return nil, nil, errors.New("cache requires environment")
	}
	if !env.CacheEnabled {
		return Off{}, func() error { return nil }, nil
	}

	cfg, err := valkey.NewConfig(env)
	if err != nil {
		return nil, nil, fmt.Errorf("build cache config: %w", err)
	}
	cfg.DB = env.ValkeyCacheDB

	valkeyCache, err := NewValkey(ctx, cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("connect cache: %w", err)
	}

	return valkeyCache, valkeyCache.Close, nil
}

// Off is a cache that stores nothing: Get always misses, Ping returns ErrOff,
// and the other methods do nothing.
type Off struct{}

// Get returns ErrMiss.
func (Off) Get(context.Context, string) ([]byte, error) { return nil, ErrMiss }

// Set does nothing.
func (Off) Set(context.Context, string, []byte, time.Duration) error { return nil }

// Delete does nothing.
func (Off) Delete(context.Context, ...string) error { return nil }

// Ping returns ErrOff.
func (Off) Ping(context.Context) error { return ErrOff }
