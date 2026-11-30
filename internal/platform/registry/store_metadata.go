package registry

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/db/dbctx"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// EAV persistence of provider self-reported metadata (OPEN-ISSUES #11):
// previously metadata was purely in-memory (agent agentlocal + server
// registry snapshot, lost on restart). After each successful registration
// the agent's provider metadata is fully refreshed into the game DB
// provider_metadata table ((game_id, env, service_id, meta_key) unique;
// meta_value overwritten with the most recently reported value), and the
// same-scope dropdown option cache is invalidated.
//
// The table model lives in internal/model (migration/0034), but registry must
// not import model (agent_session_model depends on this package in reverse;
// the same import cycle as writeToDB), so an anonymous struct + Table() reaches
// the table directly — the column set mirrors model.ProviderMetadata. Without
// a DB (in-memory registry) this degrades to live session aggregation: lost on
// restart, see the docs' "Known boundaries".

// providerMetadataRow mirrors model.ProviderMetadata (column-set changes must be synced on both sides).
type providerMetadataRow struct {
	ID        uint64 `gorm:"primaryKey"`
	GameID    string `gorm:"size:64;uniqueIndex:idx_provider_meta_eav"`
	Env       string `gorm:"size:64;uniqueIndex:idx_provider_meta_eav"`
	ServiceID string `gorm:"size:128;uniqueIndex:idx_provider_meta_eav"`
	MetaKey   string `gorm:"size:128;uniqueIndex:idx_provider_meta_eav"`
	MetaValue string `gorm:"size:256"`
	UpdatedAt time.Time
}

func (providerMetadataRow) TableName() string { return "provider_metadata" }

// ProviderMetaValueOption is one candidate value under a metadata key and the number of instances using it.
type ProviderMetaValueOption struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// ProviderMetaKeyOption is a metadata key with its deduplicated value set
// (count descending), rendered directly by filter dropdowns on pages like
// sdk-distribution (#2).
type ProviderMetaKeyOption struct {
	Key    string                    `json:"key"`
	Values []ProviderMetaValueOption `json:"values"`
}

// metaOptionsCacheTTL bounds staleness of the aggregated options. Invalidated
// on every successful registration; the TTL is only a backstop (aligned with
// the 30s precedent of resourcecatalog category aggregation).
const metaOptionsCacheTTL = 30 * time.Second

type cachedMetaOptions struct {
	items    []ProviderMetaKeyOption
	expireAt time.Time
}

// providerMetadataDelta reports whether this registration changed the provider
// metadata set relative to the previous one (providers added/removed, key-set
// or any value change). Registration happens frequently on TCP reconnect;
// unchanged repeated registrations skip the DB write entirely.
func providerMetadataDelta(prev, cur []ProviderSession) bool {
	curSet := make(map[string]map[string]string, len(cur))
	for i := range cur {
		curSet[cur[i].ProviderID] = cur[i].Metadata
	}
	prevSet := make(map[string]map[string]string, len(prev))
	for i := range prev {
		prevSet[prev[i].ProviderID] = prev[i].Metadata
	}
	if len(curSet) != len(prevSet) {
		return true
	}
	for id, meta := range curSet {
		prevMeta, ok := prevSet[id]
		if !ok || len(prevMeta) != len(meta) {
			return true
		}
		for key, value := range meta {
			if pv, ok := prevMeta[key]; !ok || pv != value {
				return true
			}
		}
	}
	return false
}

// refreshProviderMetadata projects a registration's provider metadata into
// the DB (best-effort): upsert the current rows + delete rows for services
// the agent registered last time but that vanished this time, and invalidate
// the affected scopes' option caches. Failures only warn — metadata is
// observational data and must not block the main registration chain.
func (s *Store) refreshProviderMetadata(previousSession, current *AgentSession) {
	if s.db == nil || current == nil || current.Providers == nil {
		return
	}
	// refresh on every registration (#11 decision): unchanged repeated
	// registrations skip the write amplification.
	if previousSession != nil && !providerMetadataDelta(previousSession.Providers, current.Providers) {
		return
	}

	db := dbctx.Resolve(s.rebuildContext(current.GameID, current.Env), s.db)
	now := time.Now()

	// services the agent registered last time but vanished now: clear their
	// old rows (same scope).
	if previousSession != nil && previousSession.GameID == current.GameID && previousSession.Env == current.Env {
		gone := staleServiceIDs(previousSession.Providers, current.Providers)
		if len(gone) > 0 {
			if err := db.WithContext(context.Background()).
				Where("game_id = ? AND env = ? AND service_id IN ?", current.GameID, current.Env, gone).
				Delete(&providerMetadataRow{}).Error; err != nil {
				slog.Warn("provider metadata stale rows delete failed", "game_id", current.GameID, "env", current.Env, "error", err)
			}
		}
	}

	rows := make([]providerMetadataRow, 0, len(current.Providers)*4)
	for _, p := range current.Providers {
		for key, value := range p.Metadata {
			if strings.TrimSpace(key) == "" {
				continue
			}
			rows = append(rows, providerMetadataRow{
				GameID:    current.GameID,
				Env:       current.Env,
				ServiceID: p.ProviderID,
				MetaKey:   key,
				MetaValue: value,
				UpdatedAt: now,
			})
		}
	}
	if len(rows) > 0 {
		err := db.WithContext(context.Background()).
			Clauses(clause.OnConflict{
				Columns: []clause.Column{
					{Name: "game_id"}, {Name: "env"}, {Name: "service_id"}, {Name: "meta_key"},
				},
				DoUpdates: clause.AssignmentColumns([]string{"meta_value", "updated_at"}),
			}).
			Create(&rows).Error
		if err != nil {
			slog.Warn("provider metadata refresh failed", "game_id", current.GameID, "env", current.Env, "rows", len(rows), "error", err)
		}
	}

	// refresh the option cache on every registration (#11 decision).
	s.invalidateMetaOptions(current.GameID, current.Env)
}

// staleServiceIDs returns provider identifiers present in prev but missing from cur.
func staleServiceIDs(prev, cur []ProviderSession) []string {
	curSet := make(map[string]struct{}, len(cur))
	for i := range cur {
		curSet[cur[i].ProviderID] = struct{}{}
	}
	gone := make([]string, 0)
	seen := make(map[string]struct{}, len(prev))
	for _, p := range prev {
		if _, ok := curSet[p.ProviderID]; ok {
			continue
		}
		if _, dup := seen[p.ProviderID]; dup {
			continue
		}
		seen[p.ProviderID] = struct{}{}
		gone = append(gone, p.ProviderID)
	}
	return gone
}

// deleteProviderMetadataForServices clears all metadata rows of a group of
// agent sessions (used by the agent-session expiry cleanup path; deleted scope
// by scope when crossing multiple scopes). No-op without a DB.
func (s *Store) deleteProviderMetadataForServices(sess *AgentSession) {
	if s == nil || s.db == nil || sess == nil || len(sess.Providers) == 0 {
		return
	}
	ids := make([]string, 0, len(sess.Providers))
	for _, p := range sess.Providers {
		ids = append(ids, p.ProviderID)
	}
	db := dbctx.Resolve(s.rebuildContext(sess.GameID, sess.Env), s.db)
	if err := db.WithContext(context.Background()).
		Where("game_id = ? AND env = ? AND service_id IN ?", sess.GameID, sess.Env, ids).
		Delete(&providerMetadataRow{}).Error; err != nil {
		slog.Warn("provider metadata cleanup failed", "game_id", sess.GameID, "env", sess.Env, "error", err)
	}
	s.invalidateMetaOptions(sess.GameID, sess.Env)
}

// invalidateMetaOptions drops cached dropdown options for a scope.
func (s *Store) invalidateMetaOptions(gameID, env string) {
	if s.metaOptions == nil {
		return
	}
	s.metaOptionsMu.Lock()
	delete(s.metaOptions, gameID+"\x00"+env)
	s.metaOptionsMu.Unlock()
}

// ProviderMetaOptions returns the deduplicated key-value aggregation of
// instance metadata under a (gameID, env) scope (options come from actual
// instance metadata, consumed directly by the #2 dropdown). An empty scope
// means everything. DB mode aggregates from the provider_metadata table
// (survives restarts); DB-less degrades to in-memory aggregation over live
// sessions. Cached in-process with a 30s TTL, invalidated on successful
// registration.
func (s *Store) ProviderMetaOptions(gameID, env string) []ProviderMetaKeyOption {
	if s == nil {
		return nil
	}
	cacheKey := gameID + "\x00" + env
	now := time.Now()
	s.metaOptionsMu.Lock()
	if cached, ok := s.metaOptions[cacheKey]; ok && now.Before(cached.expireAt) {
		items := cached.items
		s.metaOptionsMu.Unlock()
		return items
	}
	s.metaOptionsMu.Unlock()

	var items []ProviderMetaKeyOption
	if s.db != nil {
		items = s.aggregateMetaOptionsFromDB(gameID, env)
	} else {
		items = s.aggregateMetaOptionsFromMemory(gameID, env)
	}

	s.metaOptionsMu.Lock()
	if s.metaOptions == nil {
		s.metaOptions = make(map[string]cachedMetaOptions)
	}
	s.metaOptions[cacheKey] = cachedMetaOptions{items: items, expireAt: now.Add(metaOptionsCacheTTL)}
	s.metaOptionsMu.Unlock()
	return items
}

// aggregateMetaOptionsFromDB does a distinct aggregation over the EAV table
// (within a key, descending by instance count; ties by value lexically).
func (s *Store) aggregateMetaOptionsFromDB(gameID, env string) []ProviderMetaKeyOption {
	db := dbctx.Resolve(s.rebuildContext(gameID, env), s.db)
	var rows []struct {
		MetaKey   string
		MetaValue string
		Count     int
	}
	query := db.WithContext(context.Background()).
		Table("provider_metadata").
		Select("meta_key, meta_value, COUNT(DISTINCT service_id) AS count").
		Group("meta_key, meta_value")
	if gameID != "" {
		query = query.Where("game_id = ?", gameID)
	}
	if env != "" {
		query = query.Where("env = ?", env)
	}
	if err := query.Scan(&rows).Error; err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			slog.Warn("provider metadata aggregation failed", "game_id", gameID, "env", env, "error", err)
		}
		return nil
	}
	return groupMetaOptions(rows2kvp(rows))
}

// metaKeyValueCount is the row shape of the aggregation query (flattened before grouping by key on the Go side).
type metaKeyValueCount struct {
	key   string
	value string
	count int
}

func rows2kvp(rows []struct {
	MetaKey   string
	MetaValue string
	Count     int
}) []metaKeyValueCount {
	out := make([]metaKeyValueCount, 0, len(rows))
	for _, r := range rows {
		out = append(out, metaKeyValueCount{key: r.MetaKey, value: r.MetaValue, count: r.Count})
	}
	return out
}

// aggregateMetaOptionsFromMemory aggregates from live session snapshots (DB-less degraded path).
func (s *Store) aggregateMetaOptionsFromMemory(gameID, env string) []ProviderMetaKeyOption {
	type svcSet map[string]struct{}
	byKV := map[string]map[string]svcSet{}
	for _, snap := range s.ProviderSessionSnapshots() {
		if gameID != "" && snap.GameID != gameID {
			continue
		}
		if env != "" && snap.Env != env {
			continue
		}
		for key, value := range snap.Metadata {
			if byKV[key] == nil {
				byKV[key] = map[string]svcSet{}
			}
			if byKV[key][value] == nil {
				byKV[key][value] = svcSet{}
			}
			byKV[key][value][snap.ProviderID] = struct{}{}
		}
	}
	out := make([]metaKeyValueCount, 0, len(byKV))
	for key, values := range byKV {
		for value, set := range values {
			out = append(out, metaKeyValueCount{key: key, value: value, count: len(set)})
		}
	}
	return groupMetaOptions(out)
}

// groupMetaOptions groups flattened (key, value, count) rows into the option
// list: keys lexically, values within a key descending by instance count
// (ties by value lexically) — the most common values come first in the
// dropdown.
func groupMetaOptions(rows []metaKeyValueCount) []ProviderMetaKeyOption {
	byKey := map[string][]ProviderMetaValueOption{}
	for _, r := range rows {
		byKey[r.key] = append(byKey[r.key], ProviderMetaValueOption{Value: r.value, Count: r.count})
	}
	keys := make([]string, 0, len(byKey))
	for key := range byKey {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	items := make([]ProviderMetaKeyOption, 0, len(keys))
	for _, key := range keys {
		values := byKey[key]
		sort.SliceStable(values, func(i, j int) bool {
			if values[i].Count != values[j].Count {
				return values[i].Count > values[j].Count
			}
			return values[i].Value < values[j].Value
		})
		items = append(items, ProviderMetaKeyOption{Key: key, Values: values})
	}
	return items
}
