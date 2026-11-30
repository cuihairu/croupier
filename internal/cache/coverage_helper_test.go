package cache

import (
	"strings"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/config"
)

// Connection-failure branch of newRedisCache: the helper layer must pass
// through the error wrapped by NewRedisCache (including the "failed to create
// redis cache" context). 127.0.0.1:1 is a reserved connection-refused
// address, so Ping always fails (same technique as redis_coverage_test.go:39),
// deterministic with no timing dependency.
func TestNewRedisCacheHelper_ConnectionFailure(t *testing.T) {
	cfg := config.CacheConfig{
		Addr: "127.0.0.1:1",
	}
	store, err := newRedisCache(cfg, time.Minute)
	if err == nil {
		if store != nil {
			defer func() { _ = store.Close() }()
		}
		t.Fatal("连接不可达的 redis 地址应返回错误")
	}
	if !strings.Contains(err.Error(), "failed to create redis cache") {
		t.Fatalf("错误应携带 helper 层包装上下文, got: %v", err)
	}
	if store != nil {
		t.Fatal("失败时不应返回 store 实例")
	}
}
