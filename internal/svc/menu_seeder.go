package svc

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sync"

	"github.com/cuihairu/croupier/internal/model"
)

// DefaultMenusFilename is the default menu seed file name, located in the
// bootstrap data directory (bootstrapData.baseDir, same directory as
// admins.json/roles.json/default-policies.yaml). File exists and non-empty →
// seeding enabled; missing/empty array → disabled (zero-config switch:
// deployers remove the file to turn off default menus).
const DefaultMenusFilename = "default-menus.json"

// seedMenuKeyPattern mirrors the menu key validation in api/menu.Create; the
// svc layer cannot import api/menu back, so it is duplicated here — keep both
// in sync when it changes.
var seedMenuKeyPattern = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,63}$`)

// SeedMenuItem is a single entry in default-menus.json (top-level menus only
// — skeleton groups; users extend the nested structure as needed in menu
// management).
type SeedMenuItem struct {
	MenuKey   string            `json:"menuKey"`
	Labels    map[string]string `json:"labels"`
	Icon      string            `json:"icon,omitempty"`
	SortOrder int               `json:"sortOrder,omitempty"`
	// Permission / IsVisible are optional; IsVisible defaults to true (same
	// semantics as manual creation).
	Permission string `json:"permission,omitempty"`
	IsVisible  *bool  `json:"isVisible,omitempty"`
}

// LoadSeedMenus reads and validates the seed file. A missing file returns
// (nil, nil), meaning disabled; any entry with an invalid menuKey or
// all-empty labels → error (seeding disabled entirely, no half skeleton
// left behind).
func LoadSeedMenus(dir string) ([]SeedMenuItem, error) {
	path := filepath.Join(dir, DefaultMenusFilename)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var seeds []SeedMenuItem
	if err := json.Unmarshal(data, &seeds); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if len(seeds) == 0 {
		return nil, nil
	}
	for i, seed := range seeds {
		if !seedMenuKeyPattern.MatchString(seed.MenuKey) {
			return nil, fmt.Errorf("%s[%d]: invalid menuKey %q", path, i, seed.MenuKey)
		}
		if !hasAnyLabel(seed.Labels) {
			return nil, fmt.Errorf("%s[%d]: menuKey %q needs at least one non-empty label", path, i, seed.MenuKey)
		}
	}
	return seeds, nil
}

func hasAnyLabel(labels map[string]string) bool {
	for _, v := range labels {
		if v != "" {
			return true
		}
	}
	return false
}

// MenuSeeder lazily maintains the default-menus.json skeleton on menu read
// paths within a (gameId, env) scope.
//
// Semantic boundaries (intentional design, do not change):
//   - Empty scope → seed everything; if the user deletes all menus and the
//     process restarts, seeding runs once more (to disable entirely, delete
//     the seed file);
//   - Non-empty scope → run the "backfill missing menuKeys" pass only once
//     (a platform_settings persistent marker, backfilled once per scope):
//     fixes old scopes with data predating T-M10 permanently missing the
//     skeleton (root cause of the 2026-09 production dev scope left with a
//     single player entry — the old behavior skipped everything as soon as
//     count>0). Once the marker exists, no further backfill, so categories
//     the user deleted are never resurrected;
//   - Existing keys never overwrite/update user data;
//   - One attempt per scope per process (success, failure, and conflict all
//     mark it), re-evaluated after restart;
//   - Seeding is system behavior (same semantics as AdminManager's default
//     admins) and writes no user audit entries.
type MenuSeeder struct {
	model    *model.MenuItemModel
	settings *model.PlatformSettingModel
	seeds    []SeedMenuItem

	mu    sync.Mutex
	tried map[string]struct{}
}

// NewMenuSeeder builds the seeder; when seeds is nil/empty, EnsureSeeded is
// always a no-op. When settings is nil, the non-empty-scope backfill is
// disabled (conservative: never touch scopes that already have data).
func NewMenuSeeder(menuModel *model.MenuItemModel, settingsModel *model.PlatformSettingModel, seeds []SeedMenuItem) *MenuSeeder {
	return &MenuSeeder{
		model:    menuModel,
		settings: settingsModel,
		seeds:    seeds,
		tried:    make(map[string]struct{}),
	}
}

// seedBackfillSettingKey marks that the seed logic has processed this scope
// at least once (shared by empty-scope full seeding and non-empty-scope
// backfill), preventing user-deleted seed categories from being resurrected
// on later restarts.
const seedBackfillSettingPrefix = "menuSeedBackfill/"

func seedBackfillSettingKey(gameID, env string) string {
	return seedBackfillSettingPrefix + gameID + "/" + env
}

// Enabled reports whether seeding is enabled (file exists and is non-empty).
func (s *MenuSeeder) Enabled() bool {
	return s != nil && len(s.seeds) > 0
}

// EnsureSeeded idempotently triggers the lazy seed. It never returns an
// error: read paths (menu list/console navigation) must not degrade because
// seeding failed; a failure only Warns once (the tried marker keeps repeated
// retries from spamming logs).
func (s *MenuSeeder) EnsureSeeded(ctx context.Context, gameID, env string) {
	if !s.Enabled() || gameID == "" || env == "" {
		return
	}
	scope := gameID + "\x00" + env

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, done := s.tried[scope]; done {
		return
	}
	// Mark before returning regardless of outcome (failures are not retried:
	// file errors are only re-evaluated on restart).
	defer func() { s.tried[scope] = struct{}{} }()

	existing, err := s.model.ListByScope(ctx, gameID, env)
	if err != nil {
		slog.Default().Warn("menu seed: list scope failed", "gameId", gameID, "env", env, "error", err)
		return
	}
	have := make(map[string]struct{}, len(existing))
	for _, it := range existing {
		have[it.MenuKey] = struct{}{}
	}
	var missing []SeedMenuItem
	for _, seed := range s.seeds {
		if _, ok := have[seed.MenuKey]; !ok {
			missing = append(missing, seed)
		}
	}

	emptyScope := len(existing) == 0
	if !emptyScope {
		if len(missing) == 0 {
			return
		}
		if s.settings == nil {
			return
		}
		_, found, err := s.settings.Get(ctx, seedBackfillSettingKey(gameID, env))
		if err != nil {
			slog.Default().Warn("menu seed: read backfill marker failed", "gameId", gameID, "env", env, "error", err)
			return
		}
		if found {
			return
		}
	}

	created := s.seedItems(ctx, gameID, env, missing)
	if emptyScope {
		if created > 0 {
			slog.Default().Info("menu seed: default menus imported", "gameId", gameID, "env", env, "created", created)
		}
	} else if created > 0 {
		slog.Default().Info("menu seed: default menus backfilled", "gameId", gameID, "env", env, "created", created)
	}
	s.markSeedBackfilled(ctx, gameID, env)
}

// seedItems creates entries from the given seed set that do not exist yet;
// on a unique-index conflict (concurrency/duplicate keys within the seeds) it
// skips that entry and continues. Returns the number actually created.
func (s *MenuSeeder) seedItems(ctx context.Context, gameID, env string, seeds []SeedMenuItem) int {
	created := 0
	for _, seed := range seeds {
		item := &model.MenuItem{
			GameID:     gameID,
			Env:        env,
			MenuKey:    seed.MenuKey,
			Icon:       seed.Icon,
			SortOrder:  seed.SortOrder,
			Permission: seed.Permission,
			IsVisible:  seed.IsVisibleOrDefault(),
		}
		// SetLabels always returns nil (marshaling a map[string]string has no
		// error path, see model.MenuItem.SetLabels), so no error branch is
		// needed.
		_ = item.SetLabels(seed.Labels)
		if err := s.model.Create(ctx, item); err != nil {
			// Concurrent first access / duplicate keys within the seeds hit the
			// unique index: skip the entry and continue; the unique index
			// guarantees no duplicates.
			slog.Default().Warn("menu seed: create skipped", "gameId", gameID, "env", env, "menuKey", seed.MenuKey, "error", err)
			continue
		}
		created++
	}
	return created
}

// markSeedBackfilled writes the persistent marker (failures only Warn: the
// consequence of a failed marker is one more backfill attempt after restart,
// and menuKey idempotency guarantees nothing is created twice).
func (s *MenuSeeder) markSeedBackfilled(ctx context.Context, gameID, env string) {
	if s.settings == nil {
		return
	}
	if err := s.settings.Set(ctx, seedBackfillSettingKey(gameID, env), json.RawMessage(`true`), "system"); err != nil {
		slog.Default().Warn("menu seed: write backfill marker failed", "gameId", gameID, "env", env, "error", err)
	}
}

// IsVisibleOrDefault returns this seed entry's visibility (defaults to true,
// same semantics as manual creation).
func (seed SeedMenuItem) IsVisibleOrDefault() bool {
	return seed.IsVisible == nil || *seed.IsVisible
}
