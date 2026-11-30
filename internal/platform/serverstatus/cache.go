package serverstatus

import (
	"sync"
	"time"
)

// Cache is an in-process TTL cache for status query results (prevents alert
// storms from overwhelming the status source; design §2). Only successful
// results are cached — timeouts/errors are not cached and will be retried on
// the next query (fail-open semantics are unaffected by the cache); maintenance
// window changes within the TTL take effect at most one TTL later (known
// limitation, default 60s).
type Cache struct {
	mu      sync.Mutex
	ttl     time.Duration
	entries map[string]cacheEntry
	now     func() time.Time
}

type cacheEntry struct {
	status    ServerStatus
	expiresAt time.Time
}

// NewCache creates a TTL cache. ttl<=0 uses the default 60s.
func NewCache(ttl time.Duration) *Cache {
	if ttl <= 0 {
		ttl = 60 * time.Second
	}
	return &Cache{
		ttl:     ttl,
		entries: map[string]cacheEntry{},
		now:     time.Now,
	}
}

// Get returns (status, true) for a hit on an unexpired entry; expired or
// missing entries return false (with lazy cleanup).
func (c *Cache) Get(ref ServerRef) (ServerStatus, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	e, ok := c.entries[ref.CacheKey()]
	if !ok {
		return ServerStatus{}, false
	}
	if !now.Before(e.expiresAt) {
		delete(c.entries, ref.CacheKey())
		return ServerStatus{}, false
	}
	return e.status, true
}

// Set stores a successful result (TTL starts at write time).
func (c *Cache) Set(ref ServerRef, st ServerStatus) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[ref.CacheKey()] = cacheEntry{status: st, expiresAt: c.now().Add(c.ttl)}
}
