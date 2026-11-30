package model

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cuihairu/croupier/internal/db/dbctx"
	"gorm.io/gorm"
)

// ConfigVersion stores versioned configuration values for arbitrary keys.
type ConfigVersion struct {
	gorm.Model
	Key     string `gorm:"size:128;index:idx_config_key_version,priority:1"`
	Version int    `gorm:"index:idx_config_key_version,priority:2"`
	Value   string `gorm:"type:text"`
	Format  string `gorm:"size:16"`
	GameID  string `gorm:"size:64"`
	Env     string `gorm:"size:64"`
	// Namespace tiers (config-hot-reload-design.md §3.2):
	// gameplay(numbers) | runtime(toggles) | activity(events) | iap | ops
	Namespace string `gorm:"size:32;index"`
	Message   string `gorm:"size:255"`
	CreatedBy string `gorm:"size:64"`
}

func (ConfigVersion) TableName() string { return "config_versions" }

// ErrConfigVersionConflict optimistic-lock conflict: BaseVersion mismatches the latest version, or a
// baseline was specified for a nonexistent version chain. Callers check via errors.Is and map to 409; the
// error text keeps its original wording (existing manual troubleshooting conventions unchanged).
var ErrConfigVersionConflict = errors.New("config has been updated by another user")

// Config namespaces (closed set; frontend grouping and watch filters depend
// on it). See docs/research/config-hot-reload-design.md.
const (
	ConfigNamespaceGameplay = "gameplay"
	ConfigNamespaceRuntime  = "runtime"
	ConfigNamespaceActivity = "activity"
	ConfigNamespaceIAP      = "iap"
	ConfigNamespaceOps      = "ops"
	ConfigNamespaceDefault  = ConfigNamespaceRuntime
)

// ValidConfigNamespaces is the closed set of namespaces.
var ValidConfigNamespaces = map[string]struct{}{
	ConfigNamespaceGameplay: {}, ConfigNamespaceRuntime: {}, ConfigNamespaceActivity: {},
	ConfigNamespaceIAP: {}, ConfigNamespaceOps: {},
}

// NormalizeConfigNamespace defaults empty to runtime and validates.
func NormalizeConfigNamespace(ns string) (string, bool) {
	if ns == "" {
		return ConfigNamespaceDefault, true
	}
	if _, ok := ValidConfigNamespaces[ns]; ok {
		return ns, true
	}
	return "", false
}

// ConfigVersionModel provides helpers for managing configuration history.
type ConfigVersionModel struct {
	db *gorm.DB
}

func NewConfigVersionModel(db *gorm.DB) *ConfigVersionModel {
	return &ConfigVersionModel{db: db}
}

// DB exposes the underlying connection for read-side helpers in api/config.
func (m *ConfigVersionModel) DB() *gorm.DB { return m.db }

// Create inserts a new config version, automatically incrementing the version number.
func (m *ConfigVersionModel) Create(ctx context.Context, key, value, createdBy string) (*ConfigVersion, error) {
	payload := ConfigVersionPayload{
		Key:     key,
		Content: value,
	}
	return m.CreateWithMeta(ctx, payload, createdBy)
}

// List returns all versions for the given key ordered from newest to oldest.
func (m *ConfigVersionModel) List(ctx context.Context, key string) ([]ConfigVersion, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return []ConfigVersion{}, nil
	}
	var records []ConfigVersion
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("key = ?", key).
		Order("version DESC").
		Find(&records).Error; err != nil {
		return nil, err
	}
	return records, nil
}

// ListByScope returns all versions for a key in one game environment.
func (m *ConfigVersionModel) ListByScope(ctx context.Context, key, gameID, env string) ([]ConfigVersion, error) {
	key = strings.TrimSpace(key)
	gameID = strings.TrimSpace(gameID)
	env = strings.TrimSpace(env)
	if key == "" || gameID == "" || env == "" {
		return []ConfigVersion{}, nil
	}
	var records []ConfigVersion
	err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("key = ? AND game_id = ? AND env = ?", key, gameID, env).
		Order("version DESC").Find(&records).Error
	return records, err
}

// Find returns the requested key/version pair.
func (m *ConfigVersionModel) Find(ctx context.Context, key string, version int) (*ConfigVersion, error) {
	key = strings.TrimSpace(key)
	if key == "" || version <= 0 {
		return nil, gorm.ErrRecordNotFound
	}
	var record ConfigVersion
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("key = ? AND version = ?", key, version).
		First(&record).Error; err != nil {
		return nil, err
	}
	return &record, nil
}

// FindByScope returns one config version within a game environment.
func (m *ConfigVersionModel) FindByScope(ctx context.Context, key string, version int, gameID, env string) (*ConfigVersion, error) {
	key = strings.TrimSpace(key)
	gameID = strings.TrimSpace(gameID)
	env = strings.TrimSpace(env)
	if key == "" || version <= 0 || gameID == "" || env == "" {
		return nil, gorm.ErrRecordNotFound
	}
	var record ConfigVersion
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("key = ? AND version = ? AND game_id = ? AND env = ?", key, version, gameID, env).
		First(&record).Error; err != nil {
		return nil, err
	}
	return &record, nil
}

type ConfigVersionPayload struct {
	Key         string
	Content     string
	Format      string
	GameID      string
	Env         string
	Message     string
	BaseVersion int
	Namespace   string
}

// CreateWithMeta inserts a new config version with metadata and optimistic locking support.
func (m *ConfigVersionModel) CreateWithMeta(ctx context.Context, payload ConfigVersionPayload, createdBy string) (*ConfigVersion, error) {
	key := strings.TrimSpace(payload.Key)
	if key == "" {
		return nil, errors.New("config key required")
	}
	createdBy = strings.TrimSpace(createdBy)

	var latest ConfigVersion
	var version int
	err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("key = ?", key).
		Scopes(configScopeWhere(payload.GameID, payload.Env)).
		Order("version DESC").
		Take(&latest).Error
	switch {
	case err == nil:
		if payload.BaseVersion > 0 && latest.Version != payload.BaseVersion {
			return nil, ErrConfigVersionConflict
		}
		version = latest.Version + 1
	case errors.Is(err, gorm.ErrRecordNotFound):
		if payload.BaseVersion > 0 {
			return nil, fmt.Errorf("config base version mismatch: %w", ErrConfigVersionConflict)
		}
		version = 1
	default:
		return nil, err
	}

	ns, nsOK := NormalizeConfigNamespace(payload.Namespace)
	if !nsOK {
		return nil, fmt.Errorf("invalid config namespace %q", payload.Namespace)
	}
	record := &ConfigVersion{
		Key:       key,
		Version:   version,
		Value:     payload.Content,
		Format:    strings.TrimSpace(payload.Format),
		GameID:    strings.TrimSpace(payload.GameID),
		Env:       strings.TrimSpace(payload.Env),
		Namespace: ns,
		Message:   strings.TrimSpace(payload.Message),
		CreatedBy: createdBy,
	}
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).Create(record).Error; err != nil {
		return nil, err
	}
	return record, nil
}

// ListLatest fetches the latest version per key with optional filters.
func (m *ConfigVersionModel) ListLatest(ctx context.Context, opts ConfigListOptions) ([]ConfigVersion, error) {
	// apply filter conditions to the subquery first
	sub := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Model(&ConfigVersion{}).
		Select("key, game_id, env, MAX(version) AS version")

	if v := strings.TrimSpace(opts.GameID); v != "" {
		sub = sub.Where("game_id = ?", v)
	}
	if v := strings.TrimSpace(opts.Env); v != "" {
		sub = sub.Where("env = ?", v)
	}
	if v := strings.TrimSpace(opts.Format); v != "" {
		sub = sub.Where("format = ?", v)
	}
	if v := strings.TrimSpace(opts.IDLike); v != "" {
		sub = sub.Where("key LIKE ?", "%"+v+"%")
	}

	sub = sub.Group("key, game_id, env")

	// query full records
	var records []ConfigVersion
	query := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Table("config_versions").
		Joins("JOIN (?) AS latest ON config_versions.key = latest.key AND config_versions.game_id = latest.game_id AND config_versions.env = latest.env AND config_versions.version = latest.version", sub)

	if err := query.Order("config_versions.updated_at DESC").Find(&records).Error; err != nil {
		return nil, err
	}
	return records, nil
}

type ConfigListOptions struct {
	GameID string
	Env    string
	Format string
	IDLike string
}

// FindLatest returns the newest version for the given key.
func (m *ConfigVersionModel) FindLatest(ctx context.Context, key string) (*ConfigVersion, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, errors.New("config key required")
	}
	var record ConfigVersion
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("key = ?", key).
		Order("version DESC").
		First(&record).Error; err != nil {
		return nil, err
	}
	return &record, nil
}

// FindLatestByScope returns the newest version for a key in one environment.
func (m *ConfigVersionModel) FindLatestByScope(ctx context.Context, key, gameID, env string) (*ConfigVersion, error) {
	key = strings.TrimSpace(key)
	gameID = strings.TrimSpace(gameID)
	env = strings.TrimSpace(env)
	if key == "" || gameID == "" || env == "" {
		return nil, gorm.ErrRecordNotFound
	}
	var record ConfigVersion
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Where("key = ? AND game_id = ? AND env = ?", key, gameID, env).
		Order("version DESC").First(&record).Error; err != nil {
		return nil, err
	}
	return &record, nil
}

func configScopeWhere(gameID, env string) func(*gorm.DB) *gorm.DB {
	gameID = strings.TrimSpace(gameID)
	env = strings.TrimSpace(env)
	return func(query *gorm.DB) *gorm.DB {
		if gameID != "" {
			query = query.Where("game_id = ?", gameID)
		}
		if env != "" {
			query = query.Where("env = ?", env)
		}
		return query
	}
}
