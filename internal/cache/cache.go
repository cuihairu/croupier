package cache

import (
	"context"
	"time"
)

// CacheStore defines the cache interface.
type CacheStore interface {
	// Get retrieves a cached value.
	Get(ctx context.Context, key string) ([]byte, error)

	// Set stores a value in the cache.
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error

	// Delete removes a cached value.
	Delete(ctx context.Context, key string) error

	// DeletePattern removes all cached values matching a pattern.
	DeletePattern(ctx context.Context, pattern string) error

	// Exists checks whether a key exists.
	Exists(ctx context.Context, key string) (bool, error)

	// Close closes the cache connection.
	Close() error
}

// NullCache is a no-op cache implementation (used when caching is disabled).
type NullCache struct{}

func NewNullCache() *NullCache {
	return &NullCache{}
}

func (c *NullCache) Get(ctx context.Context, key string) ([]byte, error) {
	return nil, ErrCacheMiss
}

func (c *NullCache) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	return nil
}

func (c *NullCache) Delete(ctx context.Context, key string) error {
	return nil
}

func (c *NullCache) DeletePattern(ctx context.Context, pattern string) error {
	return nil
}

func (c *NullCache) Exists(ctx context.Context, key string) (bool, error) {
	return false, nil
}

func (c *NullCache) Close() error {
	return nil
}

// ErrCacheMiss is the cache miss error.
var ErrCacheMiss = &CacheError{Message: "cache miss"}

// CacheError is a cache error.
type CacheError struct {
	Message string
}

func (e *CacheError) Error() string {
	return e.Message
}

// IsCacheMiss reports whether an error is a cache miss.
func IsCacheMiss(err error) bool {
	if err == nil {
		return false
	}
	_, ok := err.(*CacheError)
	return ok || err == ErrCacheMiss
}
