package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"gorm.io/gorm"
)

// HashExternalToken converts a plaintext token into sha256 hex (64 fixed-length chars),
// shared by storage and verification. The plaintext is returned only once, at creation.
func HashExternalToken(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// ExternalTokenModel provides data access for external_tokens (incident-reports §9.2).
type ExternalTokenModel struct {
	db *gorm.DB
}

// NewExternalTokenModel creates an external token model.
func NewExternalTokenModel(db *gorm.DB) *ExternalTokenModel {
	return &ExternalTokenModel{db: db}
}

// Create inserts a new token.
func (m *ExternalTokenModel) Create(ctx context.Context, row *ExternalToken) error {
	return m.db.WithContext(ctx).Create(row).Error
}

// FindByHash fetches a token by its sha256 hash (Bearer verification path).
func (m *ExternalTokenModel) FindByHash(ctx context.Context, hash string) (*ExternalToken, error) {
	var row ExternalToken
	err := m.db.WithContext(ctx).Where("token_hash = ?", hash).First(&row).Error
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// ListTokensOptions holds pagination/filter parameters.
type ListTokensOptions struct {
	Page     int
	PageSize int
}

// List returns all external tokens with pagination (no plaintext, metadata only).
func (m *ExternalTokenModel) List(ctx context.Context, opts ListTokensOptions) ([]ExternalToken, int64, error) {
	if opts.Page <= 0 {
		opts.Page = 1
	}
	if opts.PageSize <= 0 {
		opts.PageSize = 20
	}
	var total int64
	if err := m.db.WithContext(ctx).Model(&ExternalToken{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []ExternalToken
	offset := (opts.Page - 1) * opts.PageSize
	err := m.db.WithContext(ctx).Order("id DESC").Offset(offset).Limit(opts.PageSize).Find(&rows).Error
	return rows, total, err
}

// Update updates token metadata (scope/enabled/name).
func (m *ExternalTokenModel) Update(ctx context.Context, id uint, updates map[string]interface{}) error {
	return m.db.WithContext(ctx).Model(&ExternalToken{}).Where("id = ?", id).Updates(updates).Error
}

// Delete revokes/deletes a token.
func (m *ExternalTokenModel) Delete(ctx context.Context, id uint) error {
	return m.db.WithContext(ctx).Delete(&ExternalToken{}, id).Error
}

// TouchUsed records the last-used time (a non-blocking update after successful verification).
func (m *ExternalTokenModel) TouchUsed(ctx context.Context, id uint, at time.Time) error {
	return m.db.WithContext(ctx).Model(&ExternalToken{}).Where("id = ?", id).Update("last_used_at", at).Error
}

// ExternalTokenScope parses the categories list from the scope JSON (null or parse failure is treated as full scope).
func (t *ExternalToken) ScopeCategories() []string {
	if len(t.Scope) == 0 {
		return nil
	}
	var sc struct {
		Categories []string `json:"categories"`
	}
	if err := json.Unmarshal(t.Scope, &sc); err != nil {
		return nil
	}
	return sc.Categories
}

// parseAllowlist parses the game/env allowlist columns: empty bytes, empty array, and bad JSON
// are all treated as unrestricted (nil, callers handle as full scope). A nil return means unrestricted.
func parseAllowlist(raw JSON) []string {
	if len(raw) == 0 {
		return nil
	}
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ScopeGameIDs parses the game allowlist (AUD-036): null/empty = unrestricted (nil); a nil receiver
// also returns nil (the existing contract where ListIncidents allows a nil token to trigger the DB error path).
func (t *ExternalToken) ScopeGameIDs() []string {
	if t == nil {
		return nil
	}
	return parseAllowlist(t.GameAllowlist)
}

// ScopeEnvs parses the env allowlist (AUD-036): null/empty = unrestricted (nil); a nil
// receiver also returns nil (same as ScopeGameIDs).
func (t *ExternalToken) ScopeEnvs() []string {
	if t == nil {
		return nil
	}
	return parseAllowlist(t.EnvAllowlist)
}
