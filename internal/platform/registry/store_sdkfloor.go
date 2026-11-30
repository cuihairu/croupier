package registry

import (
	"errors"
	"log/slog"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/db/dbctx"
	"github.com/cuihairu/croupier/internal/platform/registry/sdkversion"
)

// High watermark storage for the SDK sliding version floor (decision logic
// lives in the sdkversion package).
// DB mode: the high watermark lands in the game database's
// sdk_version_highwatermarks table (the per-game connection is resolved via
// scopeContext, aligned with the contract materialization path). The table
// model lives in internal/model (migration/0028), but registry must not
// import model (agent_session_model depends back on this package — same
// import cycle as writeToDB), so an anonymous struct + Table() reaches the
// table directly — the column set stays in sync with
// model.SDKVersionHighwatermark.
// Without a DB (in-memory registry) this degrades to an in-process map:
// lost on restart, see the "known boundaries" doc section.

// sdkVersionHwmRow mirrors model.SDKVersionHighwatermark (column set changes must be synced on both sides).
type sdkVersionHwmRow struct {
	ID          uint64 `gorm:"primaryKey"`
	GameID      string `gorm:"size:64;uniqueIndex:idx_sdk_hwm_game_env_lang"`
	Env         string `gorm:"size:64;uniqueIndex:idx_sdk_hwm_game_env_lang"`
	SdkLanguage string `gorm:"size:32;uniqueIndex:idx_sdk_hwm_game_env_lang"`
	SdkVersion  string `gorm:"size:32"`
	UpdatedAt   time.Time
}

func (sdkVersionHwmRow) TableName() string { return "sdk_version_highwatermarks" }

func sdkHwmKey(gameID, env, language string) string {
	return gameID + "\x00" + env + "\x00" + language
}

// GetSDKVersionFloor returns the highest SDK version recorded for
// (game_id, env, sdk_language), or "" when nothing has been observed yet.
func (s *Store) GetSDKVersionFloor(gameID, env, language string) string {
	if s == nil {
		return ""
	}
	language = strings.TrimSpace(language)
	if language == "" {
		return ""
	}
	if s.db != nil {
		var row sdkVersionHwmRow
		err := dbctx.Resolve(s.rebuildContext(gameID, env), s.db).
			Where("game_id = ? AND env = ? AND sdk_language = ?", gameID, env, language).
			First(&row).Error
		if err == nil {
			return row.SdkVersion
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			slog.Warn("sdk version floor lookup failed", "game_id", gameID, "env", env, "language", language, "error", err)
		}
		return ""
	}
	s.sdkHwmMu.Lock()
	defer s.sdkHwmMu.Unlock()
	return s.sdkHwm[sdkHwmKey(gameID, env, language)]
}

// ObserveSDKVersion raises the recorded high watermark when version parses
// strictly higher than the stored one. Unparseable self-reported versions
// ("unknown") do not participate in raising; write failures degrade to a
// warning — a missing floor state only affects the next decision and does
// not block registration.
func (s *Store) ObserveSDKVersion(gameID, env, language, version string) {
	if s == nil {
		return
	}
	language = strings.TrimSpace(language)
	if language == "" || !sdkversion.Parseable(version) {
		return
	}
	if s.db != nil {
		db := dbctx.Resolve(s.rebuildContext(gameID, env), s.db)
		var row sdkVersionHwmRow
		err := db.Where("game_id = ? AND env = ? AND sdk_language = ?", gameID, env, language).
			First(&row).Error
		switch {
		case err == nil:
			if !sdkversion.Higher(version, row.SdkVersion) {
				return
			}
			if err := db.Model(&sdkVersionHwmRow{}).
				Where("id = ?", row.ID).
				Update("sdk_version", version).Error; err != nil {
				slog.Warn("sdk version floor raise failed", "game_id", gameID, "env", env, "language", language, "error", err)
			}
			return
		case errors.Is(err, gorm.ErrRecordNotFound):
			if err := db.Create(&sdkVersionHwmRow{
				GameID: gameID, Env: env, SdkLanguage: language, SdkVersion: version,
			}).Error; err != nil {
				slog.Warn("sdk version floor create failed", "game_id", gameID, "env", env, "language", language, "error", err)
			}
			return
		default:
			slog.Warn("sdk version floor lookup failed", "game_id", gameID, "env", env, "language", language, "error", err)
			return
		}
	}
	s.sdkHwmMu.Lock()
	defer s.sdkHwmMu.Unlock()
	key := sdkHwmKey(gameID, env, language)
	if existing, ok := s.sdkHwm[key]; !ok || sdkversion.Higher(version, existing) {
		s.sdkHwm[key] = version
	}
}
