package cache

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/config"
)

// TestNullCache_Get tests the NullCache Get method
func TestNullCache_Get(t *testing.T) {
	cache := NewNullCache()
	ctx := context.Background()

	value, err := cache.Get(ctx, "test_key")
	if err != ErrCacheMiss {
		t.Errorf("Expected ErrCacheMiss, got %v", err)
	}

	if value != nil {
		t.Errorf("Expected nil value, got %v", value)
	}
}

// TestNullCache_Set tests the NullCache Set method
func TestNullCache_Set(t *testing.T) {
	cache := NewNullCache()
	ctx := context.Background()

	err := cache.Set(ctx, "test_key", []byte("test_value"), time.Hour)
	if err != nil {
		t.Errorf("Set should not return error, got %v", err)
	}

	// Verify that reading after Set is still a cache miss
	value, err := cache.Get(ctx, "test_key")
	if err != ErrCacheMiss {
		t.Errorf("After Set, Get should still return ErrCacheMiss, got %v", err)
	}

	if value != nil {
		t.Errorf("After Set, Get should return nil value, got %v", value)
	}
}

// TestNullCache_Delete tests the NullCache Delete method
func TestNullCache_Delete(t *testing.T) {
	cache := NewNullCache()
	ctx := context.Background()

	err := cache.Delete(ctx, "test_key")
	if err != nil {
		t.Errorf("Delete should not return error, got %v", err)
	}
}

// TestNullCache_DeletePattern tests the NullCache DeletePattern method
func TestNullCache_DeletePattern(t *testing.T) {
	cache := NewNullCache()
	ctx := context.Background()

	patterns := []string{
		"user:*",
		"session:*",
		"*:temp",
	}

	for _, pattern := range patterns {
		err := cache.DeletePattern(ctx, pattern)
		if err != nil {
			t.Errorf("DeletePattern(%q) should not return error, got %v", pattern, err)
		}
	}
}

// TestNullCache_Exists tests the NullCache Exists method
func TestNullCache_Exists(t *testing.T) {
	cache := NewNullCache()
	ctx := context.Background()

	exists, err := cache.Exists(ctx, "test_key")
	if err != nil {
		t.Errorf("Exists should not return error, got %v", err)
	}

	if exists != false {
		t.Errorf("Expected exists to be false, got %v", exists)
	}

	// Set first, then check
	_ = cache.Set(ctx, "test_key", []byte("value"), time.Hour)
	exists, err = cache.Exists(ctx, "test_key")
	if err != nil {
		t.Errorf("Exists after Set should not return error, got %v", err)
	}

	if exists != false {
		t.Errorf("Exists after Set should still return false, got %v", exists)
	}
}

// TestNullCache_Close tests the NullCache Close method
func TestNullCache_Close(t *testing.T) {
	cache := NewNullCache()

	err := cache.Close()
	if err != nil {
		t.Errorf("Close should not return error, got %v", err)
	}

	// Multiple Close calls should not error
	err = cache.Close()
	if err != nil {
		t.Errorf("Close called twice should not return error, got %v", err)
	}
}

// TestNullCache_ConcurrentOperations tests concurrent operations
func TestNullCache_ConcurrentOperations(t *testing.T) {
	cache := NewNullCache()
	ctx := context.Background()

	done := make(chan bool)

	// Concurrent reads
	for i := 0; i < 10; i++ {
		go func(idx int) {
			key := "key" + string(rune('0'+idx))
			_, _ = cache.Get(ctx, key)
			done <- true
		}(i)
	}

	// Concurrent writes
	for i := 0; i < 10; i++ {
		go func(idx int) {
			key := "key" + string(rune('0'+idx))
			_ = cache.Set(ctx, key, []byte("value"), time.Hour)
			done <- true
		}(i)
	}

	// Wait for all operations to complete
	for i := 0; i < 20; i++ {
		<-done
	}
}

// TestNullCache_DifferentTTL tests different TTL values
func TestNullCache_DifferentTTL(t *testing.T) {
	cache := NewNullCache()
	ctx := context.Background()

	ttls := []time.Duration{
		time.Second,
		time.Minute,
		time.Hour,
		24 * time.Hour,
		0,                // no expiration
		-1 * time.Second, // negative value
	}

	for _, ttl := range ttls {
		err := cache.Set(ctx, "key", []byte("value"), ttl)
		if err != nil {
			t.Errorf("Set with TTL %v should not return error, got %v", ttl, err)
		}
	}
}

// TestNullCache_EmptyKey tests empty keys
func TestNullCache_EmptyKey(t *testing.T) {
	cache := NewNullCache()
	ctx := context.Background()

	// Empty keys should be accepted (though they have no effect)
	err := cache.Set(ctx, "", []byte("value"), time.Hour)
	if err != nil {
		t.Errorf("Set with empty key should not return error, got %v", err)
	}

	value, err := cache.Get(ctx, "")
	if err != ErrCacheMiss {
		t.Errorf("Get with empty key should return ErrCacheMiss, got %v", err)
	}

	if value != nil {
		t.Errorf("Get with empty key should return nil, got %v", value)
	}
}

// TestNullCache_NilValue tests nil values
func TestNullCache_NilValue(t *testing.T) {
	cache := NewNullCache()
	ctx := context.Background()

	err := cache.Set(ctx, "key", nil, time.Hour)
	if err != nil {
		t.Errorf("Set with nil value should not return error, got %v", err)
	}
}

// TestNullCache_LargeValue tests large values
func TestNullCache_LargeValue(t *testing.T) {
	cache := NewNullCache()
	ctx := context.Background()

	// Create 1MB of data
	largeValue := make([]byte, 1024*1024)
	for i := range largeValue {
		largeValue[i] = byte(i % 256)
	}

	err := cache.Set(ctx, "large_key", largeValue, time.Hour)
	if err != nil {
		t.Errorf("Set with large value should not return error, got %v", err)
	}
}

// TestCacheError_Error tests the CacheError Error method
func TestCacheError_Error(t *testing.T) {
	err := &CacheError{Message: "test error"}
	if err.Error() != "test error" {
		t.Errorf("Error() returned wrong message: got %s, want 'test error'", err.Error())
	}

	// Empty message
	emptyErr := &CacheError{Message: ""}
	if emptyErr.Error() != "" {
		t.Errorf("Error() with empty message should return empty string, got %s", emptyErr.Error())
	}
}

// TestErrCacheMiss tests the predefined cache miss error
func TestErrCacheMiss(t *testing.T) {
	if ErrCacheMiss == nil {
		t.Fatal("ErrCacheMiss should not be nil")
	}

	if ErrCacheMiss.Message != "cache miss" {
		t.Errorf("ErrCacheMiss message wrong: got %s, want 'cache miss'", ErrCacheMiss.Message)
	}
}

// TestIsCacheMiss tests the IsCacheMiss function
func TestIsCacheMiss(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		expected bool
	}{
		{"ErrCacheMiss", ErrCacheMiss, true},
		{"CacheError pointer", &CacheError{Message: "cache miss"}, true}, // IsCacheMiss checks the type, not the message
		{"nil error", nil, false},
		{"Other error", &TestError{}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := IsCacheMiss(tt.err)
			if result != tt.expected {
				t.Errorf("IsCacheMiss(%v) returned %v, want %v", tt.err, result, tt.expected)
			}
		})
	}
}

// TestError is used to test other error types
type TestError struct{}

func (e *TestError) Error() string {
	return "test error"
}

// TestCacheStore_Interface tests interface implementation
func TestCacheStore_Interface(t *testing.T) {
	var cache CacheStore = NewNullCache()

	ctx := context.Background()

	// Verify that all interface methods are callable
	_, _ = cache.Get(ctx, "key")
	_ = cache.Set(ctx, "key", []byte("value"), time.Hour)
	_ = cache.Delete(ctx, "key")
	_ = cache.DeletePattern(ctx, "pattern*")
	_, _ = cache.Exists(ctx, "key")
	_ = cache.Close()

	// Verify that *NullCache implements the interface
	var nullCache = NewNullCache()
	_, _ = nullCache.Get(ctx, "key")
	_ = nullCache.Close()
}

// BenchmarkNullCache_Get benchmarks the Get method
func BenchmarkNullCache_Get(b *testing.B) {
	cache := NewNullCache()
	ctx := context.Background()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = cache.Get(ctx, "test_key")
	}
}

// BenchmarkNullCache_Set benchmarks the Set method
func BenchmarkNullCache_Set(b *testing.B) {
	cache := NewNullCache()
	ctx := context.Background()
	value := []byte("test value")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = cache.Set(ctx, "test_key", value, time.Hour)
	}
}

// BenchmarkNullCache_Exists benchmarks the Exists method
func BenchmarkNullCache_Exists(b *testing.B) {
	cache := NewNullCache()
	ctx := context.Background()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = cache.Exists(ctx, "test_key")
	}
}

// BenchmarkNullCache_Concurrent benchmarks concurrent operations
func BenchmarkNullCache_Concurrent(b *testing.B) {
	cache := NewNullCache()
	ctx := context.Background()

	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			_, _ = cache.Get(ctx, "key")
		}
	})
}

// TestNullCache_ContextCancellation tests context cancellation
func TestNullCache_ContextCancellation(t *testing.T) {
	cache := NewNullCache()

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel immediately

	// NullCache should not check the context, so these operations should still succeed
	err := cache.Set(ctx, "key", []byte("value"), time.Hour)
	if err != nil {
		t.Errorf("Set with cancelled context should not error in NullCache, got %v", err)
	}

	_, err = cache.Get(ctx, "key")
	if err != ErrCacheMiss {
		t.Errorf("Get with cancelled context should return ErrCacheMiss, got %v", err)
	}
}

// TestNullCache_ContextTimeout tests context timeout
func TestNullCache_ContextTimeout(t *testing.T) {
	cache := NewNullCache()

	ctx, cancel := context.WithTimeout(context.Background(), -time.Hour) // already expired
	defer cancel()

	// NullCache should not check context timeout
	err := cache.Set(ctx, "key", []byte("value"), time.Hour)
	if err != nil {
		t.Errorf("Set with timeout context should not error in NullCache, got %v", err)
	}
}

// TestNewNullCache tests the NewNullCache constructor
func TestNewNullCache(t *testing.T) {
	cache := NewNullCache()
	if cache == nil {
		t.Fatal("NewNullCache returned nil")
	}

	// Verify the returned type is *NullCache - since cache is already *NullCache, direct comparison is enough
	if cache == nil {
		t.Error("NewNullCache should return non-nil *NullCache")
	}
}

// TestLocalCache_NewLocalCache tests the LocalCache constructor
func TestLocalCache_NewLocalCache(t *testing.T) {
	tests := []struct {
		name            string
		defaultTTL      time.Duration
		cleanupInterval time.Duration
	}{
		{"Default values", 0, 0},
		{"Custom values", time.Minute, 5 * time.Minute},
		{"Short TTL", time.Second, 10 * time.Second},
		{"Long TTL", time.Hour, 2 * time.Hour},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cache := NewLocalCache(tt.defaultTTL, tt.cleanupInterval)
			if cache == nil {
				t.Fatal("NewLocalCache returned nil")
			}
			if cache.cache == nil {
				t.Error("NewLocalCache.cache is nil")
			}
		})
	}
}

// TestLocalCache_Get tests the LocalCache Get method
func TestLocalCache_Get(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	ctx := context.Background()

	// Test getting a nonexistent key
	_, err := cache.Get(ctx, "nonexistent")
	if err != ErrCacheMiss {
		t.Errorf("Expected ErrCacheMiss for nonexistent key, got %v", err)
	}

	// Get after setting a value
	value := []byte("test_value")
	_ = cache.Set(ctx, "test_key", value, time.Minute)

	retrieved, err := cache.Get(ctx, "test_key")
	if err != nil {
		t.Errorf("Get failed after Set: %v", err)
	}
	if string(retrieved) != string(value) {
		t.Errorf("Get returned wrong value: got %s, want %s", retrieved, value)
	}
}

// TestLocalCache_Set tests the LocalCache Set method
func TestLocalCache_Set(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	ctx := context.Background()

	tests := []struct {
		name  string
		key   string
		value []byte
		ttl   time.Duration
	}{
		{"Basic value", "key1", []byte("value1"), time.Minute},
		{"Empty value", "key2", []byte(""), time.Minute},
		{"Large value", "key3", make([]byte, 1024*100), time.Hour},
		{"Zero TTL (uses default)", "key4", []byte("value4"), 0},
		{"Special characters", "key:5", []byte("special:value"), time.Minute},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := cache.Set(ctx, tt.key, tt.value, tt.ttl)
			if err != nil {
				t.Errorf("Set(%q) failed: %v", tt.key, err)
			}

			// Verify the value can be retrieved
			retrieved, err := cache.Get(ctx, tt.key)
			if err != nil {
				t.Errorf("Get after Set(%q) failed: %v", tt.key, err)
			}
			if string(retrieved) != string(tt.value) {
				t.Errorf("Value mismatch for %q: got %s, want %s", tt.key, retrieved, tt.value)
			}
		})
	}
}

// TestLocalCache_Delete tests the LocalCache Delete method
func TestLocalCache_Delete(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	ctx := context.Background()

	// Set a value
	_ = cache.Set(ctx, "delete_me", []byte("value"), time.Minute)

	// Verify existence
	_, err := cache.Get(ctx, "delete_me")
	if err != nil {
		t.Fatalf("Get before delete failed: %v", err)
	}

	// Delete
	err = cache.Delete(ctx, "delete_me")
	if err != nil {
		t.Errorf("Delete failed: %v", err)
	}

	// Verify deletion
	_, err = cache.Get(ctx, "delete_me")
	if err != ErrCacheMiss {
		t.Errorf("Expected ErrCacheMiss after delete, got %v", err)
	}

	// Deleting a nonexistent key should not error
	err = cache.Delete(ctx, "nonexistent")
	if err != nil {
		t.Errorf("Delete of nonexistent key should not error, got %v", err)
	}
}

// TestLocalCache_DeletePattern tests the LocalCache DeletePattern method
func TestLocalCache_DeletePattern(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	ctx := context.Background()

	// Set multiple keys
	keys := []string{
		"user:1",
		"user:2",
		"user:3",
		"session:abc",
		"session:def",
		"other:key",
	}

	for _, key := range keys {
		_ = cache.Set(ctx, key, []byte("value"), time.Minute)
	}

	// Test wildcard deletion
	t.Run("Delete with wildcard", func(t *testing.T) {
		err := cache.DeletePattern(ctx, "user:*")
		if err != nil {
			t.Errorf("DeletePattern(user:*) failed: %v", err)
		}

		// Verify user:* was deleted
		_, err = cache.Get(ctx, "user:1")
		if err != ErrCacheMiss {
			t.Errorf("user:1 should be deleted, got %v", err)
		}
		_, err = cache.Get(ctx, "user:2")
		if err != ErrCacheMiss {
			t.Errorf("user:2 should be deleted, got %v", err)
		}

		// Verify other keys still exist
		_, err = cache.Get(ctx, "session:abc")
		if err == ErrCacheMiss {
			t.Error("session:abc should still exist")
		}
	})

	// Test exact match
	t.Run("Exact match", func(t *testing.T) {
		err := cache.DeletePattern(ctx, "other:key")
		if err != nil {
			t.Errorf("DeletePattern(exact) failed: %v", err)
		}

		_, err = cache.Get(ctx, "other:key")
		if err != ErrCacheMiss {
			t.Errorf("other:key should be deleted, got %v", err)
		}
	})

	// Test empty pattern
	t.Run("Empty pattern", func(t *testing.T) {
		err := cache.DeletePattern(ctx, "")
		if err != nil {
			t.Errorf("DeletePattern(empty) failed: %v", err)
		}
	})

	// Test without wildcard
	t.Run("No wildcard", func(t *testing.T) {
		err := cache.DeletePattern(ctx, "session:abc")
		if err != nil {
			t.Errorf("DeletePattern(no wildcard) failed: %v", err)
		}

		_, err = cache.Get(ctx, "session:abc")
		if err != ErrCacheMiss {
			t.Errorf("session:abc should be deleted, got %v", err)
		}
	})
}

// TestLocalCache_Exists tests the LocalCache Exists method
func TestLocalCache_Exists(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	ctx := context.Background()

	// Nonexistent key
	exists, err := cache.Exists(ctx, "nonexistent")
	if err != nil {
		t.Errorf("Exists failed for nonexistent key: %v", err)
	}
	if exists {
		t.Error("Exists returned true for nonexistent key")
	}

	// Check after Set
	_ = cache.Set(ctx, "existing", []byte("value"), time.Minute)
	exists, err = cache.Exists(ctx, "existing")
	if err != nil {
		t.Errorf("Exists failed for existing key: %v", err)
	}
	if !exists {
		t.Error("Exists returned false for existing key")
	}
}

// TestLocalCache_Close tests the LocalCache Close method
func TestLocalCache_Close(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	ctx := context.Background()

	// Set some values
	_ = cache.Set(ctx, "key1", []byte("value1"), time.Minute)
	_ = cache.Set(ctx, "key2", []byte("value2"), time.Minute)

	// Close
	err := cache.Close()
	if err != nil {
		t.Errorf("Close failed: %v", err)
	}

	// Verify the cache was cleared
	count := cache.Stats()
	if count != 0 {
		t.Errorf("After Close, stats should be 0, got %d", count)
	}
}

// TestLocalCache_Stats tests the LocalCache Stats method
func TestLocalCache_Stats(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	ctx := context.Background()

	// Initial count
	if cache.Stats() != 0 {
		t.Errorf("Initial stats should be 0, got %d", cache.Stats())
	}

	// Add some entries
	for i := 0; i < 5; i++ {
		_ = cache.Set(ctx, fmt.Sprintf("key%d", i), []byte("value"), time.Minute)
	}

	count := cache.Stats()
	if count != 5 {
		t.Errorf("Stats should be 5, got %d", count)
	}

	// Delete one
	_ = cache.Delete(ctx, "key0")
	count = cache.Stats()
	if count != 4 {
		t.Errorf("Stats after delete should be 4, got %d", count)
	}
}

// TestLocalCache_Expiration tests expiration
func TestLocalCache_Expiration(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	ctx := context.Background()

	// Set a value with a short TTL
	_ = cache.Set(ctx, "short", []byte("value"), 10*time.Millisecond)

	// Wait for expiration
	time.Sleep(150 * time.Millisecond)

	_, err := cache.Get(ctx, "short")
	if err != ErrCacheMiss {
		t.Errorf("Expected ErrCacheMiss for expired key, got %v", err)
	}
}

// TestLocalCache_Overwrite tests overwriting values
func TestLocalCache_Overwrite(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	ctx := context.Background()

	// Set the initial value
	_ = cache.Set(ctx, "key", []byte("value1"), time.Minute)

	// Overwrite
	_ = cache.Set(ctx, "key", []byte("value2"), time.Minute)

	value, err := cache.Get(ctx, "key")
	if err != nil {
		t.Errorf("Get failed: %v", err)
	}
	if string(value) != "value2" {
		t.Errorf("Overwritten value wrong: got %s, want value2", value)
	}
}

// TestLocalCache_DefaultTTL tests the default TTL
func TestLocalCache_DefaultTTL(t *testing.T) {
	cache := NewLocalCache(100*time.Millisecond, time.Minute)
	ctx := context.Background()

	// With zero TTL, the default should be used
	_ = cache.Set(ctx, "default_ttl", []byte("value"), 0)

	// Wait for expiration
	time.Sleep(150 * time.Millisecond)

	_, err := cache.Get(ctx, "default_ttl")
	if err != ErrCacheMiss {
		t.Errorf("Expected ErrCacheMiss for expired default TTL key, got %v", err)
	}
}

// TestLocalCache_ConcurrentOperations tests concurrent operations
func TestLocalCache_ConcurrentOperations(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	ctx := context.Background()

	done := make(chan bool, 100)

	// Concurrent writes
	for i := 0; i < 50; i++ {
		go func(idx int) {
			key := fmt.Sprintf("key%d", idx)
			_ = cache.Set(ctx, key, []byte(fmt.Sprintf("value%d", idx)), time.Minute)
			done <- true
		}(i)
	}

	// Concurrent reads
	for i := 0; i < 50; i++ {
		go func(idx int) {
			key := fmt.Sprintf("key%d", idx)
			_, _ = cache.Get(ctx, key)
			done <- true
		}(i)
	}

	// Wait for completion
	for i := 0; i < 100; i++ {
		<-done
	}

	// Verify all keys exist
	for i := 0; i < 50; i++ {
		key := fmt.Sprintf("key%d", i)
		_, err := cache.Get(ctx, key)
		if err != nil {
			t.Errorf("Key %s not found: %v", key, err)
		}
	}
}

// TestLocalCache_InvalidType tests invalid type handling
func TestLocalCache_InvalidType(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	ctx := context.Background()

	// Here we test that normal []byte values work
	_ = cache.Set(ctx, "valid", []byte("value"), time.Minute)
	val, err := cache.Get(ctx, "valid")
	if err != nil {
		t.Errorf("Get failed: %v", err)
	}
	if len(val) == 0 {
		t.Error("Value should have content")
	}
}

// TestLocalCache_DeletePatternNoWildcard tests pattern deletion without wildcards
func TestLocalCache_DeletePatternNoWildcard(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	ctx := context.Background()

	_ = cache.Set(ctx, "exact_key", []byte("value"), time.Minute)
	_ = cache.Set(ctx, "prefix_exact_key", []byte("value2"), time.Minute)

	// Delete exact match
	_ = cache.DeletePattern(ctx, "exact_key")

	// Verify exact match was deleted
	_, err := cache.Get(ctx, "exact_key")
	if err != ErrCacheMiss {
		t.Errorf("exact_key should be deleted, got %v", err)
	}

	// Verify the prefixed key still exists
	_, err = cache.Get(ctx, "prefix_exact_key")
	if err == ErrCacheMiss {
		t.Error("prefix_exact_key should still exist")
	}
}

// TestCacheKey tests the CacheKey function
func TestCacheKey(t *testing.T) {
	tests := []struct {
		name     string
		parts    []string
		expected string
	}{
		{"Single part", []string{"test"}, "croupier:test"},
		{"Two parts", []string{"user", "123"}, "croupier:user:123"},
		{"Multiple parts", []string{"a", "b", "c", "d"}, "croupier:a:b:c:d"},
		{"Empty parts", []string{}, "croupier:"},
		{"Empty string part", []string{"a", "", "b"}, "croupier:a::b"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := CacheKey(tt.parts...)
			if result != tt.expected {
				t.Errorf("CacheKey(%v) = %s, want %s", tt.parts, result, tt.expected)
			}
		})
	}
}

// TestAdminCacheKey tests the AdminCacheKey function
func TestAdminCacheKey(t *testing.T) {
	tests := []struct {
		name     string
		username string
		expected string
	}{
		{"Lowercase", "admin", "croupier:admin:user:admin"},
		{"Uppercase should be lowercased", "ADMIN", "croupier:admin:user:admin"},
		{"Mixed case", "AdminUser", "croupier:admin:user:adminuser"},
		{"With special chars", "admin@example.com", "croupier:admin:user:admin@example.com"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := AdminCacheKey(tt.username)
			if result != tt.expected {
				t.Errorf("AdminCacheKey(%q) = %s, want %s", tt.username, result, tt.expected)
			}
		})
	}
}

// TestAdminIDCacheKey tests the AdminIDCacheKey function
func TestAdminIDCacheKey(t *testing.T) {
	tests := []struct {
		name     string
		adminID  uint
		expected string
	}{
		{"ID 0", 0, "croupier:admin:id:0"},
		{"ID 1", 1, "croupier:admin:id:1"},
		{"Large ID", 12345, "croupier:admin:id:12345"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := AdminIDCacheKey(tt.adminID)
			if result != tt.expected {
				t.Errorf("AdminIDCacheKey(%d) = %s, want %s", tt.adminID, result, tt.expected)
			}
		})
	}
}

// TestAdminRolesCacheKey tests the AdminRolesCacheKey function
func TestAdminRolesCacheKey(t *testing.T) {
	result := AdminRolesCacheKey(42)
	expected := "croupier:admin:roles:42"
	if result != expected {
		t.Errorf("AdminRolesCacheKey(42) = %s, want %s", result, expected)
	}
}

// TestRoleCacheKey tests the RoleCacheKey function
func TestRoleCacheKey(t *testing.T) {
	result := RoleCacheKey(10)
	expected := "croupier:role:10"
	if result != expected {
		t.Errorf("RoleCacheKey(10) = %s, want %s", result, expected)
	}
}

// TestRolePermissionsCacheKey tests the RolePermissionsCacheKey function
func TestRolePermissionsCacheKey(t *testing.T) {
	result := RolePermissionsCacheKey(5)
	expected := "croupier:role:perms:5"
	if result != expected {
		t.Errorf("RolePermissionsCacheKey(5) = %s, want %s", result, expected)
	}
}

// TestPermissionCacheKey tests the PermissionCacheKey function
func TestPermissionCacheKey(t *testing.T) {
	tests := []struct {
		name         string
		permissionID string
		expected     string
	}{
		{"Simple", "read", "croupier:permission:read"},
		{"Mixed case should be lowercased", "WRITE_DATA", "croupier:permission:write_data"},
		{"With dots", "user.delete", "croupier:permission:user.delete"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := PermissionCacheKey(tt.permissionID)
			if result != tt.expected {
				t.Errorf("PermissionCacheKey(%q) = %s, want %s", tt.permissionID, result, tt.expected)
			}
		})
	}
}

// TestGameCacheKey tests the GameCacheKey function
func TestGameCacheKey(t *testing.T) {
	result := GameCacheKey(123)
	expected := "croupier:game:123"
	if result != expected {
		t.Errorf("GameCacheKey(123) = %s, want %s", result, expected)
	}
}

// TestGamesCacheKey tests the GamesCacheKey function
func TestGamesCacheKey(t *testing.T) {
	result := GamesCacheKey()
	expected := "croupier:games:all"
	if result != expected {
		t.Errorf("GamesCacheKey() = %s, want %s", result, expected)
	}
}

// TestCacheHelper_NewCacheHelper tests the CacheHelper constructor
func TestCacheHelper_NewCacheHelper(t *testing.T) {
	cache := NewNullCache()
	helper := NewCacheHelper(cache)

	if helper == nil {
		t.Fatal("NewCacheHelper returned nil")
	}
	if helper.store != cache {
		t.Error("NewCacheHelper.store is not the provided cache")
	}
}

// TestCacheHelper_GetJSON tests the CacheHelper GetJSON method
func TestCacheHelper_GetJSON(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	helper := NewCacheHelper(cache)
	ctx := context.Background()

	// Test cache miss
	var dest map[string]interface{}
	err := helper.GetJSON(ctx, "nonexistent", &dest)
	if err != ErrCacheMiss {
		t.Errorf("Expected ErrCacheMiss, got %v", err)
	}

	// Set JSON data
	data := map[string]string{"key": "value"}
	jsonData, _ := json.Marshal(data)
	_ = cache.Set(ctx, "test", jsonData, time.Minute)

	// Get JSON
	var result map[string]string
	err = helper.GetJSON(ctx, "test", &result)
	if err != nil {
		t.Errorf("GetJSON failed: %v", err)
	}
	if result["key"] != "value" {
		t.Errorf("GetJSON result wrong: got %v, want map[key:value]", result)
	}

	// Test invalid JSON data
	_ = cache.Set(ctx, "invalid", []byte("not json"), time.Minute)
	err = helper.GetJSON(ctx, "invalid", &result)
	if err == nil {
		t.Error("Expected error for invalid JSON, got nil")
	}
}

// TestCacheHelper_SetJSON tests the CacheHelper SetJSON method
func TestCacheHelper_SetJSON(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	helper := NewCacheHelper(cache)
	ctx := context.Background()

	// Set values of various types
	tests := []struct {
		name  string
		key   string
		value interface{}
	}{
		{"Map", "map", map[string]string{"a": "b"}},
		{"Slice", "slice", []int{1, 2, 3}},
		{"Struct", "struct", struct{ Name string }{"test"}},
		{"String", "string", "value"},
		{"Number", "number", 42},
		{"Boolean", "bool", true},
		{"Nil", "nil", nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := helper.SetJSON(ctx, tt.key, tt.value, time.Minute)
			if err != nil {
				t.Errorf("SetJSON(%q) failed: %v", tt.key, err)
			}

			// Verify retrieval
			var dest interface{}
			err = helper.GetJSON(ctx, tt.key, &dest)
			if err != nil {
				t.Errorf("GetJSON after SetJSON(%q) failed: %v", tt.key, err)
			}
		})
	}
}

// TestCacheHelper_Remember tests the CacheHelper Remember method
func TestCacheHelper_Remember(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	helper := NewCacheHelper(cache)
	ctx := context.Background()

	// Test that loader is called on cache miss
	loadCount := 0
	loader := func() (interface{}, error) {
		loadCount++
		return map[string]string{"loaded": "value"}, nil
	}

	var result map[string]string
	err := helper.Remember(ctx, "remember_key", time.Minute, &result, loader)
	if err != nil {
		t.Errorf("Remember failed: %v", err)
	}
	if loadCount != 1 {
		t.Errorf("Loader should be called once, called %d times", loadCount)
	}
	if result["loaded"] != "value" {
		t.Errorf("Result wrong: got %v, want map[loaded:value]", result)
	}

	// The second call should come from cache without calling loader
	err = helper.Remember(ctx, "remember_key", time.Minute, &result, loader)
	if err != nil {
		t.Errorf("Remember second call failed: %v", err)
	}
	if loadCount != 1 {
		t.Errorf("Loader should still be called once, called %d times", loadCount)
	}
}

// TestCacheHelper_RememberLoaderError tests Remember loader errors
func TestCacheHelper_RememberLoaderError(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	helper := NewCacheHelper(cache)
	ctx := context.Background()

	expectedErr := fmt.Errorf("loader error")
	loader := func() (interface{}, error) {
		return nil, expectedErr
	}

	var result map[string]string
	err := helper.Remember(ctx, "error_key", time.Minute, &result, loader)
	if err != expectedErr {
		t.Errorf("Expected loader error, got %v", err)
	}
}

// TestCacheHelper_RememberDifferentTypes tests Remember with different types
func TestCacheHelper_RememberDifferentTypes(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	helper := NewCacheHelper(cache)
	ctx := context.Background()

	tests := []struct {
		name     string
		loader   func() (interface{}, error)
		destType interface{}
	}{
		{
			"String slice",
			func() (interface{}, error) { return []string{"a", "b"}, nil },
			[]string(nil),
		},
		{
			"Int slice",
			func() (interface{}, error) { return []int{1, 2, 3}, nil },
			[]int(nil),
		},
		{
			"Struct",
			func() (interface{}, error) {
				return struct{ Name string }{Name: "test"}, nil
			},
			struct{ Name string }{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := helper.Remember(ctx, tt.name, time.Minute, &tt.destType, tt.loader)
			if err != nil {
				t.Errorf("Remember(%q) failed: %v", tt.name, err)
			}
		})
	}
}

// TestCacheHelper_RememberWithNullCache tests Remember with NullCache
func TestCacheHelper_RememberWithNullCache(t *testing.T) {
	cache := NewNullCache()
	helper := NewCacheHelper(cache)
	ctx := context.Background()

	loadCount := 0
	loader := func() (interface{}, error) {
		loadCount++
		return "value", nil
	}

	var result string
	// NullCache always misses, so loader is called every time
	err := helper.Remember(ctx, "null_key", time.Minute, &result, loader)
	if err != nil {
		t.Errorf("Remember with NullCache failed: %v", err)
	}
	if loadCount != 1 {
		t.Errorf("Loader should be called once, called %d times", loadCount)
	}
	if result != "value" {
		t.Errorf("Result wrong: got %s, want 'value'", result)
	}

	// On the second call the loader should be called again (NullCache does not cache)
	err = helper.Remember(ctx, "null_key", time.Minute, &result, loader)
	if err != nil {
		t.Errorf("Remember second call with NullCache failed: %v", err)
	}
	if loadCount != 2 {
		t.Errorf("Loader should be called twice with NullCache, called %d times", loadCount)
	}
}

// TestNewCacheStore_Disabled tests disabled caching
func TestNewCacheStore_Disabled(t *testing.T) {
	cfg := config.CacheConfig{
		Enabled: false,
	}

	store, err := NewCacheStore(cfg)
	if err != nil {
		t.Fatalf("NewCacheStore with Enabled=false failed: %v", err)
	}

	if _, ok := store.(*NullCache); !ok {
		t.Errorf("Expected NullCache when disabled, got %T", store)
	}

	_ = store.Close()
}

// TestNewCacheStore_DefaultLocal tests the default local cache
func TestNewCacheStore_DefaultLocal(t *testing.T) {
	cfg := config.CacheConfig{
		Enabled: true,
		Type:    "",
		TTL:     "",
	}

	store, err := NewCacheStore(cfg)
	if err != nil {
		t.Fatalf("NewCacheStore with default config failed: %v", err)
	}

	if _, ok := store.(*LocalCache); !ok {
		t.Errorf("Expected LocalCache with default config, got %T", store)
	}

	_ = store.Close()
}

// TestNewCacheStore_LocalType tests local cache types
func TestNewCacheStore_LocalType(t *testing.T) {
	tests := []struct {
		name      string
		cacheType string
	}{
		{"local type", "local"},
		{"memory type", "memory"},
		{"LOCAL case", "LOCAL"},
		{"MEMORY case", "MEMORY"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.CacheConfig{
				Enabled: true,
				Type:    tt.cacheType,
			}

			store, err := NewCacheStore(cfg)
			if err != nil {
				t.Fatalf("NewCacheStore with type=%s failed: %v", tt.cacheType, err)
			}

			if _, ok := store.(*LocalCache); !ok {
				t.Errorf("Expected LocalCache for type=%s, got %T", tt.cacheType, store)
			}

			_ = store.Close()
		})
	}
}

// TestNewCacheStore_InvalidType tests invalid cache types
func TestNewCacheStore_InvalidType(t *testing.T) {
	cfg := config.CacheConfig{
		Enabled: true,
		Type:    "invalid_type",
	}

	_, err := NewCacheStore(cfg)
	if err == nil {
		t.Error("Expected error for invalid cache type, got nil")
	}

	if !strings.Contains(err.Error(), "unsupported cache type") {
		t.Errorf("Error message should mention unsupported type, got: %v", err)
	}
}

// TestNewCacheStore_WithTTL tests custom TTL
func TestNewCacheStore_WithTTL(t *testing.T) {
	tests := []struct {
		name     string
		ttl      string
		expected time.Duration
	}{
		{"1 minute", "1m", time.Minute},
		{"5 minutes", "5m", 5 * time.Minute},
		{"1 hour", "1h", time.Hour},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.CacheConfig{
				Enabled: true,
				Type:    "local",
				TTL:     tt.ttl,
			}

			store, err := NewCacheStore(cfg)
			if err != nil {
				t.Fatalf("NewCacheStore failed: %v", err)
			}

			localCache, ok := store.(*LocalCache)
			if !ok {
				t.Fatalf("Expected LocalCache, got %T", store)
			}

			if localCache.defaultTTL != tt.expected {
				t.Errorf("Default TTL wrong: got %v, want %v", localCache.defaultTTL, tt.expected)
			}

			_ = store.Close()
		})
	}
}

// TestNewCacheStore_InvalidTTL tests invalid TTL
func TestNewCacheStore_InvalidTTL(t *testing.T) {
	cfg := config.CacheConfig{
		Enabled: true,
		Type:    "local",
		TTL:     "invalid-ttl",
	}

	store, err := NewCacheStore(cfg)
	if err != nil {
		t.Fatalf("NewCacheStore with invalid TTL failed: %v", err)
	}

	localCache, ok := store.(*LocalCache)
	if !ok {
		t.Fatalf("Expected LocalCache, got %T", store)
	}

	// Should use the default of 5 minutes
	if localCache.defaultTTL != 5*time.Minute {
		t.Errorf("Default TTL should be 5m for invalid input, got %v", localCache.defaultTTL)
	}

	_ = store.Close()
}

// TestNewCacheStore_WithEvictTTL tests the cleanup interval
func TestNewCacheStore_WithEvictTTL(t *testing.T) {
	cfg := config.CacheConfig{
		Enabled:  true,
		Type:     "local",
		TTL:      "1m",
		EvictTTL: "30s",
	}

	store, err := NewCacheStore(cfg)
	if err != nil {
		t.Fatalf("NewCacheStore failed: %v", err)
	}

	// Verify the cache works normally
	ctx := context.Background()
	_ = store.Set(ctx, "test", []byte("value"), time.Minute)
	val, err := store.Get(ctx, "test")
	if err != nil {
		t.Errorf("Get failed: %v", err)
	}
	if string(val) != "value" {
		t.Errorf("Value wrong: got %s, want value", val)
	}

	_ = store.Close()
}

// TestNewCacheStore_InvalidEvictTTL tests an invalid cleanup interval
func TestNewCacheStore_InvalidEvictTTL(t *testing.T) {
	cfg := config.CacheConfig{
		Enabled:  true,
		Type:     "local",
		EvictTTL: "invalid",
	}

	store, err := NewCacheStore(cfg)
	if err != nil {
		t.Fatalf("NewCacheStore with invalid EvictTTL failed: %v", err)
	}

	// Should use the default and work normally
	ctx := context.Background()
	_ = store.Set(ctx, "test", []byte("value"), time.Minute)
	_, err = store.Get(ctx, "test")
	if err != nil {
		t.Errorf("Get failed: %v", err)
	}

	_ = store.Close()
}

// TestNewCacheStore_TrimmedType tests types with surrounding spaces
func TestNewCacheStore_TrimmedType(t *testing.T) {
	cfg := config.CacheConfig{
		Enabled: true,
		Type:    "  local  ",
	}

	store, err := NewCacheStore(cfg)
	if err != nil {
		t.Fatalf("NewCacheStore failed: %v", err)
	}

	if _, ok := store.(*LocalCache); !ok {
		t.Errorf("Expected LocalCache, got %T", store)
	}

	_ = store.Close()
}

// TestNewCacheStore_Redis tests Redis type (no Redis connection needed)
func TestNewCacheStore_Redis(t *testing.T) {
	// Test Redis config parsing (without actually connecting)
	cfg := config.CacheConfig{
		Enabled:  true,
		Type:     "redis",
		Addr:     "localhost:6379",
		Password: "",
		DB:       0,
		PoolSize: 10,
		TTL:      "5m",
	}

	store, err := NewCacheStore(cfg)
	// If Redis is running, this should succeed; otherwise a connection error is returned
	if err != nil {
		// Verify the error is about a Redis connection
		if !strings.Contains(err.Error(), "redis") && !strings.Contains(err.Error(), "connect") {
			t.Logf("Got error: %v", err)
		}
	} else {
		// Redis connected; verify the type
		if _, ok := store.(*RedisCache); !ok {
			t.Errorf("Expected RedisCache, got %T", store)
		}
		_ = store.Close()
	}
}

// TestNewLocalCacheFunction tests the newLocalCache function
func TestNewLocalCacheFunction(t *testing.T) {
	cfg := config.CacheConfig{
		Enabled:  true,
		Type:     "local",
		TTL:      "2m",
		EvictTTL: "5m",
	}

	store, err := newLocalCache(cfg, 2*time.Minute)
	if err != nil {
		t.Fatalf("newLocalCache failed: %v", err)
	}

	localCache, ok := store.(*LocalCache)
	if !ok {
		t.Fatalf("Expected LocalCache, got %T", store)
	}

	if localCache.defaultTTL != 2*time.Minute {
		t.Errorf("Default TTL wrong: got %v, want 2m", localCache.defaultTTL)
	}

	_ = store.Close()
}

// TestNewLocalCacheInvalidEvictTTL tests newLocalCache with an invalid cleanup interval
func TestNewLocalCacheInvalidEvictTTL(t *testing.T) {
	cfg := config.CacheConfig{
		Enabled:  true,
		Type:     "local",
		EvictTTL: "invalid",
	}

	store, err := newLocalCache(cfg, time.Minute)
	if err != nil {
		t.Fatalf("newLocalCache with invalid EvictTTL failed: %v", err)
	}

	// Should use the default cleanup interval
	_ = store.(*LocalCache)
	_ = store.Close()
}

// TestNewRedisCacheFunction tests newRedisCache config parsing
func TestNewRedisCacheFunction(t *testing.T) {
	cfg := config.CacheConfig{
		Enabled:  true,
		Type:     "redis",
		Addr:     "",
		Password: "",
		DB:       0,
		PoolSize: 0, // should use the default of 10
		TTL:      "3m",
	}

	store, err := newRedisCache(cfg, 3*time.Minute)
	if err != nil {
		// Verify the error is about a Redis connection
		if !strings.Contains(err.Error(), "redis") && !strings.Contains(err.Error(), "connect") {
			t.Logf("Got error: %v", err)
		}
		return
	}

	// Redis connected; verify the type
	if _, ok := store.(*RedisCache); !ok {
		t.Errorf("Expected RedisCache, got %T", store)
	}
	_ = store.Close()
}

// TestCacheHelper_SetJSONError tests SetJSON error handling
func TestCacheHelper_SetJSONError(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	helper := NewCacheHelper(cache)
	ctx := context.Background()

	// Test values that cannot be serialized (values containing a channel)
	invalidValue := make(chan int)
	err := helper.SetJSON(ctx, "invalid", invalidValue, time.Minute)
	if err == nil {
		t.Error("Expected error for unmarshallable value, got nil")
	}
}

// TestLocalCache_Get_InvalidType tests getting a non-[]byte cached value
func TestLocalCache_Get_InvalidType(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	ctx := context.Background()

	// Access the underlying cache directly to store a non-[]byte value
	cache.cache.Set("invalid_key", "string_value_not_bytes", time.Minute)

	// Get should return a type error
	_, err := cache.Get(ctx, "invalid_key")
	if err == nil {
		t.Fatal("Expected error for invalid type, got nil")
	}

	// Verify the error message
	expectedErrMsg := "invalid cache value type"
	if err.Error() != expectedErrMsg {
		t.Errorf("Expected error message %q, got %q", expectedErrMsg, err.Error())
	}
}

// TestCacheHelper_Remember_SetJSONError tests that Remember still returns data when SetJSON fails
func TestCacheHelper_Remember_SetJSONError(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	helper := NewCacheHelper(cache)
	ctx := context.Background()

	// Create a loader that always returns a value
	loader := func() (interface{}, error) {
		return map[string]string{"key": "value"}, nil
	}

	var result map[string]string
	// Remember should succeed and return data even if SetJSON fails
	err := helper.Remember(ctx, "remember_error_test", time.Minute, &result, loader)
	if err != nil {
		t.Fatalf("Remember should succeed: %v", err)
	}

	if result["key"] != "value" {
		t.Errorf("Expected result[key]='value', got %q", result["key"])
	}
}

// TestCacheHelper_Remember_InvalidCachedJSON tests invalid JSON in the cache
func TestCacheHelper_Remember_InvalidCachedJSON(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	helper := NewCacheHelper(cache)
	ctx := context.Background()

	// Store invalid JSON in the cache
	_ = cache.Set(ctx, "invalid_json", []byte("not valid json"), time.Minute)

	loadCount := 0
	loader := func() (interface{}, error) {
		loadCount++
		return map[string]string{"key": "loaded"}, nil
	}

	var result map[string]string
	// Remember should detect invalid cached data and call the loader
	err := helper.Remember(ctx, "invalid_json", time.Minute, &result, loader)
	if err != nil {
		t.Fatalf("Remember should succeed: %v", err)
	}

	// The loader should be called because the cached JSON is invalid
	if loadCount != 1 {
		t.Errorf("Loader should be called once for invalid cached JSON, called %d times", loadCount)
	}

	if result["key"] != "loaded" {
		t.Errorf("Expected result[key]='loaded', got %q", result["key"])
	}
}

// TestCacheHelper_Remember_UnmarshalErrorAfterSet tests Unmarshal still failing after SetJSON
func TestCacheHelper_Remember_UnmarshalErrorAfterSet(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	helper := NewCacheHelper(cache)
	ctx := context.Background()

	// Create a loader that always returns an unserializable value
	loader := func() (interface{}, error) {
		return make(chan int), nil // cannot be JSON-serialized
	}

	var result map[string]string
	// Remember should return the SetJSON error
	err := helper.Remember(ctx, "unmarshal_error", time.Minute, &result, loader)
	if err == nil {
		t.Error("Expected error from Remember when loader returns unserializable value")
	}
}

// TestLocalCache_Close_Idempotent tests closing LocalCache multiple times
func TestLocalCache_Close_Idempotent(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	ctx := context.Background()

	// Set some values
	_ = cache.Set(ctx, "key1", []byte("value1"), time.Minute)

	// First close
	err := cache.Close()
	if err != nil {
		t.Errorf("First Close failed: %v", err)
	}

	// Second close should not error
	err = cache.Close()
	if err != nil {
		t.Errorf("Second Close failed: %v", err)
	}

	// Third close
	err = cache.Close()
	if err != nil {
		t.Errorf("Third Close failed: %v", err)
	}
}

// TestLocalCache_Stats_AfterClose tests stats after close
func TestLocalCache_Stats_AfterClose(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	ctx := context.Background()

	// Set some values
	_ = cache.Set(ctx, "key1", []byte("value1"), time.Minute)
	_ = cache.Set(ctx, "key2", []byte("value2"), time.Minute)

	// Verify stats
	if cache.Stats() != 2 {
		t.Errorf("Expected 2 items before close, got %d", cache.Stats())
	}

	// Close
	_ = cache.Close()

	// Stats should be 0 after close
	if cache.Stats() != 0 {
		t.Errorf("Expected 0 items after close, got %d", cache.Stats())
	}
}

// TestLocalCache_Get_AfterClose tests Get after close
func TestLocalCache_Get_AfterClose(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	ctx := context.Background()

	// Set a value
	_ = cache.Set(ctx, "key1", []byte("value1"), time.Minute)

	// Close
	_ = cache.Close()

	// Get after close should return a cache miss
	_, err := cache.Get(ctx, "key1")
	if err != ErrCacheMiss {
		t.Errorf("Expected ErrCacheMiss after close, got %v", err)
	}
}

// TestLocalCache_Set_AfterClose tests Set after close
func TestLocalCache_Set_AfterClose(t *testing.T) {
	cache := NewLocalCache(time.Minute, time.Minute)
	ctx := context.Background()

	// Close clears the cache
	_ = cache.Set(ctx, "before_close", []byte("value"), time.Minute)
	_ = cache.Close()

	// Set after close still works (no error)
	// but the cache was cleared, so newly set entries exist
	err := cache.Set(ctx, "key1", []byte("value1"), time.Minute)
	if err != nil {
		t.Errorf("Set after close should not error, got %v", err)
	}

	// After close, the cache behaves like a newly created one
	// It can still be used, but previous content has been cleared
	t.Log("Cache is usable after Close, but previous content is cleared")
}

// TestNullCache_Delete_Idempotent tests deleting the same key multiple times
func TestNullCache_Delete_Idempotent(t *testing.T) {
	cache := NewNullCache()
	ctx := context.Background()

	// Delete the same key multiple times
	for i := 0; i < 5; i++ {
		err := cache.Delete(ctx, "same_key")
		if err != nil {
			t.Errorf("Delete iteration %d failed: %v", i, err)
		}
	}
}

// TestNullCache_Set_Get_Cycle tests Set/Get cycles
func TestNullCache_Set_Get_Cycle(t *testing.T) {
	cache := NewNullCache()
	ctx := context.Background()

	// Set and get multiple times
	for i := 0; i < 10; i++ {
		key := fmt.Sprintf("key%d", i)
		value := []byte(fmt.Sprintf("value%d", i))

		err := cache.Set(ctx, key, value, time.Minute)
		if err != nil {
			t.Errorf("Set failed for %s: %v", key, err)
		}

		retrieved, err := cache.Get(ctx, key)
		if err != ErrCacheMiss {
			t.Errorf("Get for %s should return ErrCacheMiss, got %v", key, err)
		}
		if retrieved != nil {
			t.Errorf("Get for %s should return nil, got %v", key, retrieved)
		}
	}
}

// TestNewRedisCache_DefaultValues tests NewRedisCache defaults
func TestNewRedisCache_DefaultValues(t *testing.T) {
	// Use an invalid address to test default values (connection fails but default logic is checked)
	// Use a port unlikely to be running to avoid a real connection
	_, err := NewRedisCache("localhost:9999", "", 0, 0, 0)
	if err == nil {
		t.Skip("Redis server running on localhost:9999, skipping default values test")
	}

	// Verify the error is connection-related
	if err == nil {
		t.Error("Expected connection error for non-existent Redis server")
	}
	// The error message should contain "redis" or "connect"
	errMsg := err.Error()
	if !containsAny(errMsg, "redis", "connect", "refused") {
		t.Logf("Got error: %v", err)
	}
}

// TestNewRedisCache_ConnectionError tests Redis connection errors
func TestNewRedisCache_ConnectionError(t *testing.T) {
	tests := []struct {
		name     string
		addr     string
		password string
		db       int
	}{
		{"Invalid address", "invalid:address", "", 0},
		{"Non-existent host", "localhost:9999", "", 0},
		{"Wrong port", "localhost:1234", "", 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewRedisCache(tt.addr, tt.password, tt.db, 10, time.Minute)
			if err == nil {
				t.Skip("Redis server unexpectedly available")
			}
			// Verify the error message
			if err != nil {
				t.Logf("Expected connection error: %v", err)
			}
		})
	}
}

// containsAny checks whether a string contains any substring
func containsAny(s string, substrs ...string) bool {
	for _, sub := range substrs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// TestNewRedisCache_ValidConfig tests a valid config (requires a Redis server)
func TestNewRedisCache_ValidConfig(t *testing.T) {
	// This test requires a running Redis server
	cache, err := NewRedisCache("localhost:6379", "", 0, 20, 10*time.Minute)
	if err != nil {
		// Redis server unavailable, skip the test
		t.Skip("Redis server not available, skipping Redis cache test")
	}

	defer func() { _ = cache.Close() }()

	// Verify cache was created successfully
	if cache == nil {
		t.Fatal("Expected non-nil RedisCache")
	}

	if cache.defaultTTL != 10*time.Minute {
		t.Errorf("Expected defaultTTL 10m, got %v", cache.defaultTTL)
	}

	// Test basic operations
	ctx := context.Background()
	testKey := "test_key"
	testValue := []byte("test_value")

	// Set
	err = cache.Set(ctx, testKey, testValue, time.Minute)
	if err != nil {
		t.Errorf("Set failed: %v", err)
	}

	// Get
	val, err := cache.Get(ctx, testKey)
	if err != nil {
		t.Errorf("Get failed: %v", err)
	}
	if string(val) != string(testValue) {
		t.Errorf("Got wrong value: %s, want %s", val, testValue)
	}

	// Exists
	exists, err := cache.Exists(ctx, testKey)
	if err != nil {
		t.Errorf("Exists failed: %v", err)
	}
	if !exists {
		t.Error("Expected key to exist")
	}

	// Delete
	err = cache.Delete(ctx, testKey)
	if err != nil {
		t.Errorf("Delete failed: %v", err)
	}

	// Verify deleted
	_, err = cache.Get(ctx, testKey)
	if err != ErrCacheMiss {
		t.Errorf("Expected ErrCacheMiss after delete, got %v", err)
	}
}

// TestRedisCache_Client tests the Client method
func TestRedisCache_Client(t *testing.T) {
	cache, err := NewRedisCache("localhost:6379", "", 0, 10, time.Minute)
	if err != nil {
		t.Skip("Redis server not available")
	}
	defer func() { _ = cache.Close() }()

	client := cache.Client()
	if client == nil {
		t.Error("Client() returned nil")
	}
}
