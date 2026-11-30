// ARCH-017: semantic verification of ServiceContext.Close flushing traces and releasing pools.
// Close must: stop/flush the async trace writer, cancel retention, close the cache,
// and close the meta DB connection pool; idempotent and safe to call repeatedly.
package svc

import (
	"context"
	"testing"
	"time"

	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// countingCache is a counting double for CacheStore, verifying Close is called exactly once.
type countingCache struct{ closed int }

func (c *countingCache) Get(ctx context.Context, key string) ([]byte, error) { return nil, nil }
func (c *countingCache) Set(ctx context.Context, key string, v []byte, ttl time.Duration) error {
	return nil
}
func (c *countingCache) Delete(ctx context.Context, key string) error { return nil }
func (c *countingCache) DeletePattern(ctx context.Context, pattern string) error {
	return nil
}
func (c *countingCache) Exists(ctx context.Context, key string) (bool, error) { return false, nil }
func (c *countingCache) Close() error                                         { c.closed++; return nil }

func TestServiceContextCloseReleasesPools(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	cache := &countingCache{}
	ctx := &ServiceContext{DB: db, Cache: cache}

	ctx.Close()
	require.Equal(t, 1, cache.closed, "Close 应关闭缓存")

	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.Error(t, sqlDB.Ping(), "元库连接池应已关闭")

	// Idempotent: a second Close does not panic and does not close the cache again.
	require.NotPanics(t, func() { ctx.Close() })
	require.Equal(t, 1, cache.closed)
}

func TestServiceContextCloseNilReceiver(t *testing.T) {
	var ctx *ServiceContext
	require.NotPanics(t, func() { ctx.Close() })
}
