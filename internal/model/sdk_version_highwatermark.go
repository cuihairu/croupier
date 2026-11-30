package model

import "time"

// SDKVersionHighwatermark records the highest SDK version ever observed per
// (game_id, env, sdk_language) — the sliding version floor evaluated at
// function registration time. The registration chain raises the high watermark when it sees a higher SDK version;
// later registrations with an SDK 2 minor or 1 major below the high watermark are rejected for function registration
// (internal/platform/registry/sdkversion).
//
// Hard-delete model (no DeletedAt): a high watermark is a monotonic observation, not a business entity; leftover soft-deleted rows
// would occupy the physical unique index and cause same-key recreation to fail (lesson from the 0024 family).
type SDKVersionHighwatermark struct {
	ID          uint64 `gorm:"primaryKey"`
	GameID      string `gorm:"size:64;uniqueIndex:idx_sdk_hwm_game_env_lang"`
	Env         string `gorm:"size:64;uniqueIndex:idx_sdk_hwm_game_env_lang"`
	SdkLanguage string `gorm:"size:32;uniqueIndex:idx_sdk_hwm_game_env_lang"`
	// SdkVersion is the highest parseable version observed (semver numeric prefix). An unparseable
	// self-reported version ("unknown") does not participate in raising it.
	SdkVersion string `gorm:"size:32"`
	UpdatedAt  time.Time
}

// TableName overrides the default gorm table name.
func (SDKVersionHighwatermark) TableName() string { return "sdk_version_highwatermarks" }
