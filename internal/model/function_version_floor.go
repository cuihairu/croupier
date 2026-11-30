package model

import "time"

// FunctionVersionFloor is the platform-side minimum registrable function version configured by
// (game_id, env, function_id) (function-level version floor, compared against the function descriptor's
// own version, unrelated to SDK version). An older function declaration below the configured value
// is not materialized in this registration (only a function_version_below_minimum registration
// warning is produced) - blocking contract regressions from old game servers re-registering during a rolling upgrade.
//
// Priority: function-level config > registry.sdkVersionMinimums (language-level yaml) >
// sliding high-water mark (automatic observation). Stored in a separate table decoupled from
// registration materialization: function rows are upserted on re-registration, platform settings cannot be wiped by descriptor writeback.
//
// Hard-delete model (no DeletedAt): clearing the floor physically deletes the row; soft-deleted residue would occupy
// the physical unique index and make same-key recreation fail (lesson from the 0024 family).
type FunctionVersionFloor struct {
	ID         uint64 `gorm:"primaryKey" json:"id"`
	GameID     string `gorm:"size:64;uniqueIndex:idx_fn_floor_game_env_fn" json:"gameId"`
	Env        string `gorm:"size:64;uniqueIndex:idx_fn_floor_game_env_fn" json:"env"`
	FunctionID string `gorm:"size:128;uniqueIndex:idx_fn_floor_game_env_fn" json:"functionId"`
	// MinVersion is the minimum registrable function version (numeric semver prefix). On set, the server
	// validates parseability (sdkversion.Parseable); unparseable values are rejected.
	MinVersion string `gorm:"size:32" json:"minVersion"`
	// UpdatedBy is the admin account that last set/cleared it (for audit).
	UpdatedBy string    `gorm:"size:64" json:"updatedBy"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// TableName overrides the default gorm table name.
func (FunctionVersionFloor) TableName() string { return "function_version_floors" }
