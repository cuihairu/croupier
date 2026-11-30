package registry

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/db/dbctx"
	"github.com/cuihairu/croupier/internal/platform/registry/sdkversion"
)

// Storage for function-level minimum version floors (verdict logic in
// control_handler.evaluateSDKVersionFloor, which compares the function
// descriptor's own version and is unrelated to the SDK version).
// DB mode: rows land in the game DB function_version_floors table (per-game
// connection resolved via scopeContext, aligned with the high-water-mark /
// contract materialization paths). The table model lives in internal/model
// (migration/0030), but registry cannot import model (agent_session_model
// depends back on this package: import cycle), so an anonymous struct +
// Table() reaches the table directly here — the column set must stay in sync
// with model.FunctionVersionFloor. Without a DB (in-memory registry) it
// degrades to an in-process map: lost on restart, see the docs "known
// boundaries".

// functionVersionFloorRow mirrors model.FunctionVersionFloor (column set changes must be synced on both sides).
type functionVersionFloorRow struct {
	ID         uint64 `gorm:"primaryKey"`
	GameID     string `gorm:"size:64;uniqueIndex:idx_fn_floor_game_env_fn"`
	Env        string `gorm:"size:64;uniqueIndex:idx_fn_floor_game_env_fn"`
	FunctionID string `gorm:"size:128;uniqueIndex:idx_fn_floor_game_env_fn"`
	MinVersion string `gorm:"size:32"`
	UpdatedBy  string `gorm:"size:64"`
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

func (functionVersionFloorRow) TableName() string { return "function_version_floors" }

func fnFloorKey(gameID, env, functionID string) string {
	return gameID + "\x00" + env + "\x00" + functionID
}

// GetFunctionVersionFloors returns all function-level minimum versions under
// (game_id, env) (function_id → min_version). Registration evaluation calls it
// once per request (batched, avoiding per-function queries); on error it
// degrades to an empty map (a missing floor only relaxes the verdict and does
// not block registration).
func (s *Store) GetFunctionVersionFloors(gameID, env string) map[string]string {
	out := map[string]string{}
	if s == nil {
		return out
	}
	if s.db != nil {
		var rows []functionVersionFloorRow
		err := dbctx.Resolve(s.rebuildContext(gameID, env), s.db).
			Where("game_id = ? AND env = ?", gameID, env).
			Find(&rows).Error
		if err != nil {
			slog.Warn("function version floors lookup failed", "game_id", gameID, "env", env, "error", err)
			return out
		}
		for _, row := range rows {
			out[row.FunctionID] = row.MinVersion
		}
		return out
	}
	s.fnFloorMu.Lock()
	defer s.fnFloorMu.Unlock()
	prefix := gameID + "\x00" + env + "\x00"
	for key, min := range s.fnFloor {
		if strings.HasPrefix(key, prefix) {
			out[strings.TrimPrefix(key, prefix)] = min
		}
	}
	return out
}

// GetFunctionVersionFloor returns the minimum version for a single function
// ("" when not configured). Used by the settings API echo; registration
// evaluation goes through the batched GetFunctionVersionFloors.
func (s *Store) GetFunctionVersionFloor(gameID, env, functionID string) string {
	if s == nil || strings.TrimSpace(functionID) == "" {
		return ""
	}
	if s.db != nil {
		var row functionVersionFloorRow
		err := dbctx.Resolve(s.rebuildContext(gameID, env), s.db).
			Where("game_id = ? AND env = ? AND function_id = ?", gameID, env, functionID).
			First(&row).Error
		if err == nil {
			return row.MinVersion
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			slog.Warn("function version floor lookup failed", "game_id", gameID, "env", env, "function_id", functionID, "error", err)
		}
		return ""
	}
	s.fnFloorMu.Lock()
	defer s.fnFloorMu.Unlock()
	return s.fnFloor[fnFloorKey(gameID, env, functionID)]
}

// SetFunctionVersionFloor sets/updates a function-level minimum version.
// minVersion must be parseable (sdkversion.Parseable), otherwise an error is
// returned — a floor only takes effect when both ends can parse it; storing an
// unparseable value is dead configuration.
func (s *Store) SetFunctionVersionFloor(gameID, env, functionID, minVersion, updatedBy string) error {
	if s == nil {
		return errors.New("registry store is nil")
	}
	functionID = strings.TrimSpace(functionID)
	minVersion = strings.TrimSpace(minVersion)
	if functionID == "" {
		return errors.New("function_id is required")
	}
	if !sdkversion.Parseable(minVersion) {
		return fmt.Errorf("min_version %q is not a parseable semantic version", minVersion)
	}
	if s.db != nil {
		db := dbctx.Resolve(s.rebuildContext(gameID, env), s.db)
		var row functionVersionFloorRow
		err := db.Where("game_id = ? AND env = ? AND function_id = ?", gameID, env, functionID).
			First(&row).Error
		switch {
		case err == nil:
			return db.Model(&functionVersionFloorRow{}).
				Where("id = ?", row.ID).
				Updates(map[string]any{"min_version": minVersion, "updated_by": updatedBy}).Error
		case errors.Is(err, gorm.ErrRecordNotFound):
			return db.Create(&functionVersionFloorRow{
				GameID: gameID, Env: env, FunctionID: functionID,
				MinVersion: minVersion, UpdatedBy: updatedBy,
			}).Error
		default:
			return err
		}
	}
	s.fnFloorMu.Lock()
	defer s.fnFloorMu.Unlock()
	s.fnFloor[fnFloorKey(gameID, env, functionID)] = minVersion
	return nil
}

// DeleteFunctionVersionFloor clears a function-level minimum version (physical
// row delete: the model is hard-delete, soft-deleted leftovers would occupy the
// physical unique index — lesson from the 0024 family).
func (s *Store) DeleteFunctionVersionFloor(gameID, env, functionID string) error {
	if s == nil || strings.TrimSpace(functionID) == "" {
		return nil
	}
	if s.db != nil {
		return dbctx.Resolve(s.rebuildContext(gameID, env), s.db).
			Where("game_id = ? AND env = ? AND function_id = ?", gameID, env, functionID).
			Delete(&functionVersionFloorRow{}).Error
	}
	s.fnFloorMu.Lock()
	defer s.fnFloorMu.Unlock()
	delete(s.fnFloor, fnFloorKey(gameID, env, functionID))
	return nil
}
