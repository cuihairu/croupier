package quicksdk

import (
	"testing"
	"time"
)

func TestCache_SetAndGet(t *testing.T) {
	c := newCache(5 * time.Minute)
	defer c.Close()

	resp := &Response{Status: true, Message: "ok"}
	c.Set("key1", resp)

	got, found := c.Get("key1")
	if !found {
		t.Fatal("expected to find key1")
	}
	if got.Message != "ok" {
		t.Errorf("expected message 'ok', got %q", got.Message)
	}
}

func TestCache_GetMissing(t *testing.T) {
	c := newCache(5 * time.Minute)
	defer c.Close()

	_, found := c.Get("nonexistent")
	if found {
		t.Error("expected not found for missing key")
	}
}

func TestCache_Delete(t *testing.T) {
	c := newCache(5 * time.Minute)
	defer c.Close()

	c.Set("key1", &Response{Status: true})
	c.Delete("key1")

	_, found := c.Get("key1")
	if found {
		t.Error("expected key1 to be deleted")
	}
}

func TestCache_TTLExpiry(t *testing.T) {
	c := newCache(50 * time.Millisecond)
	defer c.Close()

	c.Set("key1", &Response{Status: true})

	// Should exist immediately
	_, found := c.Get("key1")
	if !found {
		t.Fatal("expected key1 to exist immediately after set")
	}

	// Wait for expiry
	time.Sleep(100 * time.Millisecond)

	_, found = c.Get("key1")
	if found {
		t.Error("expected key1 to expire")
	}
}

func TestCache_Overwrite(t *testing.T) {
	c := newCache(5 * time.Minute)
	defer c.Close()

	c.Set("key1", &Response{Status: true, Message: "first"})
	c.Set("key1", &Response{Status: true, Message: "second"})

	got, found := c.Get("key1")
	if !found {
		t.Fatal("expected to find key1")
	}
	if got.Message != "second" {
		t.Errorf("expected message 'second', got %q", got.Message)
	}
}

func TestCache_Close(t *testing.T) {
	c := newCache(5 * time.Minute)
	c.Set("key1", &Response{Status: true})

	// Close should not panic
	c.Close()
}

// C-030: calling cache.Close twice must not panic (closeOnce is idempotent).
func TestCache_Close_Idempotent(t *testing.T) {
	c := newCache(5 * time.Minute)
	c.Set("key1", &Response{Status: true})

	// Double call: before the fix, the second close(done) panicked with "close of closed channel".
	c.Close()
	c.Close()

	// Closing again after Close should still be safe (Client.Close may be called multiple times).
	cl := &Client{cache: c}
	if err := cl.Close(); err != nil {
		t.Fatalf("first client close returned error: %v", err)
	}
	if err := cl.Close(); err != nil {
		t.Fatalf("second client close returned error: %v", err)
	}
}

func TestCache_Cleanup(t *testing.T) {
	// Use a short TTL so items expire quickly
	c := newCache(50 * time.Millisecond)

	c.Set("expired", &Response{Status: true})

	// Wait for item to expire and cleanup to run
	// Cleanup runs every minute, but we test the mechanism directly
	time.Sleep(100 * time.Millisecond)

	c.mu.Lock()
	now := time.Now()
	for k, item := range c.items {
		if now.After(item.expireAt) {
			delete(c.items, k)
		}
	}
	c.mu.Unlock()

	_, found := c.Get("expired")
	if found {
		t.Error("expected expired item to be cleaned up")
	}

	c.Close()
}

func TestCache_CleanupTickerRemovesExpired(t *testing.T) {
	// Exercise the cleanup() ticker branch (unlike the manual TestCache_Cleanup above):
	// the production ticker interval is one minute, injected via cleanupInterval to milliseconds;
	// verify the background loop physically removes expired entries from items.
	c := &cache{
		items:           make(map[string]*cacheItem),
		ttl:             30 * time.Millisecond,
		done:            make(chan struct{}),
		cleanupInterval: 10 * time.Millisecond,
	}
	// newCache starts the cleanup goroutine, but this struct is built manually, so start it here.
	go c.cleanup()
	defer c.Close()

	c.Set("expired", &Response{Status: true})
	// Manually insert a live item to verify the ticker loop only removes expired entries.
	c.mu.Lock()
	c.items["not-expired"] = &cacheItem{value: &Response{Status: true}, expireAt: time.Now().Add(time.Hour)}
	c.mu.Unlock()

	// Poll until the ticker has fired at least once: the expired item must be physically gone
	// from the items map (Get's lazy expiry does not touch items, so only the ticker branch can do it).
	deadline := time.Now().Add(3 * time.Second)
	for {
		c.mu.RLock()
		_, expiredGone := c.items["expired"]
		c.mu.RUnlock()
		if !expiredGone {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("expired item was not removed by cleanup ticker within deadline")
		}
		time.Sleep(5 * time.Millisecond)
	}

	c.mu.RLock()
	_, stillThere := c.items["not-expired"]
	c.mu.RUnlock()
	if !stillThere {
		t.Error("cleanup ticker must not remove items that have not expired")
	}
}
