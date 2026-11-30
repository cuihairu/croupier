package cache

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/config"
)

// NewCacheStore creates a cache instance from the configuration.
func NewCacheStore(cfg config.CacheConfig) (CacheStore, error) {
	if !cfg.Enabled {
		slog.Default().Info("Cache is disabled, using NullCache")
		return NewNullCache(), nil
	}

	cacheType := strings.ToLower(strings.TrimSpace(cfg.Type))
	if cacheType == "" {
		cacheType = "local" // default to the local cache
	}

	// parse the default TTL
	var defaultTTL time.Duration
	if cfg.TTL != "" {
		ttl, err := time.ParseDuration(cfg.TTL)
		if err != nil {
			slog.Default().Warn("Invalid cache TTL, using default 5m", "value", cfg.TTL, "error", err)
			defaultTTL = 5 * time.Minute
		} else {
			defaultTTL = ttl
		}
	} else {
		defaultTTL = 5 * time.Minute
	}

	switch cacheType {
	case "redis":
		return newRedisCache(cfg, defaultTTL)
	case "local", "memory":
		return newLocalCache(cfg, defaultTTL)
	default:
		return nil, fmt.Errorf("unsupported cache type: %s", cacheType)
	}
}

func newRedisCache(cfg config.CacheConfig, defaultTTL time.Duration) (CacheStore, error) {
	addr := cfg.Addr
	if addr == "" {
		addr = "localhost:6379"
	}

	poolSize := cfg.PoolSize
	if poolSize <= 0 {
		poolSize = 10
	}

	cache, err := NewRedisCache(addr, cfg.Password, cfg.DB, poolSize, defaultTTL)
	if err != nil {
		return nil, fmt.Errorf("failed to create redis cache: %w", err)
	}

	slog.Default().Info("Redis cache initialized",
		"addr", addr, "db", cfg.DB, "pool", poolSize, "ttl", defaultTTL)

	return cache, nil
}

func newLocalCache(cfg config.CacheConfig, defaultTTL time.Duration) (CacheStore, error) {
	// parse the cleanup interval
	var cleanupInterval time.Duration
	if cfg.EvictTTL != "" {
		interval, err := time.ParseDuration(cfg.EvictTTL)
		if err != nil {
			slog.Default().Warn("Invalid evict TTL, using default 10m", "value", cfg.EvictTTL, "error", err)
			cleanupInterval = 10 * time.Minute
		} else {
			cleanupInterval = interval
		}
	} else {
		cleanupInterval = 10 * time.Minute
	}

	cache := NewLocalCache(defaultTTL, cleanupInterval)

	slog.Default().Info("Local cache initialized",
		"ttl", defaultTTL, "cleanup", cleanupInterval)

	return cache, nil
}

// CacheHelper provides cache helper functions.
type CacheHelper struct {
	store CacheStore
}

func NewCacheHelper(store CacheStore) *CacheHelper {
	return &CacheHelper{store: store}
}

// GetJSON gets a JSON object from the cache.
func (h *CacheHelper) GetJSON(ctx context.Context, key string, dest interface{}) error {
	data, err := h.store.Get(ctx, key)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dest)
}

// SetJSON stores a JSON object in the cache.
func (h *CacheHelper) SetJSON(ctx context.Context, key string, value interface{}, ttl time.Duration) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return h.store.Set(ctx, key, data, ttl)
}

// Remember caches a value: return it if present, else run loader and cache it.
func (h *CacheHelper) Remember(ctx context.Context, key string, ttl time.Duration, dest interface{}, loader func() (interface{}, error)) error {
	// try to fetch from the cache
	err := h.GetJSON(ctx, key, dest)
	if err == nil {
		return nil // cache hit
	}

	if !IsCacheMiss(err) {
		slog.ErrorContext(ctx, "Cache error for key", "key", key, "error", err)
	}

	// cache miss: run the loader
	value, err := loader()
	if err != nil {
		return err
	}

	// save to the cache
	if err := h.SetJSON(ctx, key, value, ttl); err != nil {
		slog.ErrorContext(ctx, "Failed to cache key", "key", key, "error", err)
	}

	// copy the loaded value into dest
	data, _ := json.Marshal(value)
	return json.Unmarshal(data, dest)
}

// CacheKey builds a cache key from the given parts.
func CacheKey(parts ...string) string {
	return "croupier:" + strings.Join(parts, ":")
}

// AdminCacheKey builds a cache key for an admin username.
func AdminCacheKey(username string) string {
	return CacheKey("admin", "user", strings.ToLower(username))
}

// AdminIDCacheKey builds a cache key for an admin ID.
func AdminIDCacheKey(adminID uint) string {
	return CacheKey("admin", "id", fmt.Sprintf("%d", adminID))
}

// AdminRolesCacheKey builds a cache key for an admin's roles.
func AdminRolesCacheKey(adminID uint) string {
	return CacheKey("admin", "roles", fmt.Sprintf("%d", adminID))
}

// RoleCacheKey builds a cache key for a role.
func RoleCacheKey(roleID uint) string {
	return CacheKey("role", fmt.Sprintf("%d", roleID))
}

// RolePermissionsCacheKey builds a cache key for a role's permissions.
func RolePermissionsCacheKey(roleID uint) string {
	return CacheKey("role", "perms", fmt.Sprintf("%d", roleID))
}

// PermissionCacheKey builds a cache key for a permission.
func PermissionCacheKey(permissionID string) string {
	return CacheKey("permission", strings.ToLower(permissionID))
}

// GameCacheKey builds a cache key for a game.
func GameCacheKey(gameID uint) string {
	return CacheKey("game", fmt.Sprintf("%d", gameID))
}

// GamesCacheKey builds a cache key for the game list.
func GamesCacheKey() string {
	return CacheKey("games", "all")
}
