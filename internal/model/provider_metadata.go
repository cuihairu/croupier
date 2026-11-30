package model

import "time"

// ProviderMetadata is the EAV persistence for self-reported provider metadata (game server instances)
// (OPEN-ISSUES #11): metadata used to be memory-only (agent agentlocal + server
// registry snapshots, lost on restart). Row key: (game_id, env, service_id, meta_key),
// meta_value is the value last reported at registration for that instance and key - refreshed on every registration,
// and the query side (/providers/meta-options) aggregates distinct
// key/value by (game_id, env) for frontend filter dropdowns.
//
// Hard-delete model (no DeletedAt): metadata is a projection of registration snapshots, not a business entity; residual
// soft-deleted rows would occupy the physical unique index and block re-creating the same key (lesson from 0024).
type ProviderMetadata struct {
	ID uint64 `gorm:"primaryKey"`
	// ServiceID is the provider's ServiceId (instance identifier, not an agent identifier).
	ServiceID string `gorm:"size:128;uniqueIndex:idx_provider_meta_eav"`
	GameID    string `gorm:"size:64;uniqueIndex:idx_provider_meta_eav"`
	Env       string `gorm:"size:64;uniqueIndex:idx_provider_meta_eav"`
	MetaKey   string `gorm:"size:128;uniqueIndex:idx_provider_meta_eav;index:idx_provider_meta_kv"`
	// MetaValue is the value last reported at registration (single value overwrite, not append).
	MetaValue string `gorm:"size:256;index:idx_provider_meta_kv"`
	UpdatedAt time.Time
}

// TableName overrides the default gorm table name.
func (ProviderMetadata) TableName() string { return "provider_metadata" }
