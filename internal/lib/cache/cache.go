// Package cache stores short-lived values by key: in Valkey, or nowhere when
// the cache is off.
package cache

import (
	"context"
	"errors"
	"time"
)

// ErrMiss is returned by Get when the cache holds no value for the key.
var ErrMiss = errors.New("cache miss")

// Off is a cache that stores nothing: Get always misses, and Set and Delete do
// nothing.
type Off struct{}

// Get returns ErrMiss.
func (Off) Get(context.Context, string) ([]byte, error) { return nil, ErrMiss }

// Set does nothing.
func (Off) Set(context.Context, string, []byte, time.Duration) error { return nil }

// Delete does nothing.
func (Off) Delete(context.Context, ...string) error { return nil }
