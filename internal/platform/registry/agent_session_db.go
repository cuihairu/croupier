package registry

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/common/labels"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// AgentSessionDB represents the database model for agent sessions.
type AgentSessionDB struct {
	ID      uint   `gorm:"primaryKey"`
	AgentID string `gorm:"size:64;uniqueIndex;not null"`
	GameID  string `gorm:"size:64;index"`
	Env     string `gorm:"size:32;index"`
	Version string `gorm:"size:32"`
	// Addr is the remote address (ip:port) this agent connected from.
	// Persisting it is required for the HA cross-instance view: the node page's
	// remote agent snapshot comes from LoadFromDB, so without persistence the
	// IP column would always be empty (the 0015 migration adds the column to
	// existing databases).
	Addr      string    `gorm:"size:128"`
	Region    string    `gorm:"size:64;index"`
	Zone      string    `gorm:"size:64;index"`
	Labels    string    `gorm:"type:text"`
	Functions string    `gorm:"type:text"`
	Providers string    `gorm:"type:text"`
	ExpireAt  time.Time `gorm:"index;not null"`
	LastSeen  time.Time `gorm:"index;not null"`
	CreatedAt time.Time
	UpdatedAt time.Time
	DeletedAt gorm.DeletedAt `gorm:"index"`
}

// AgentRegistrationOperationDB is the durable recovery record for a
// registration that updates the meta session database and a per-game
// projection database. A pending row means the session write did not commit;
// startup recovery restores the recorded previous projection before accepting
// another registration for the same agent.
type AgentRegistrationOperationDB struct {
	ID              uint      `gorm:"primaryKey"`
	OperationID     string    `gorm:"size:64;uniqueIndex;not null"`
	AgentID         string    `gorm:"size:64;index;not null"`
	GameID          string    `gorm:"size:64;index;not null"`
	Env             string    `gorm:"size:32;index;not null"`
	PreviousSession string    `gorm:"type:text"`
	TargetSession   string    `gorm:"type:text;not null"`
	Status          string    `gorm:"size:32;index;not null"`
	LastError       string    `gorm:"type:text"`
	CreatedAt       time.Time `gorm:"index"`
	UpdatedAt       time.Time
}

// TableName specifies the durable registration recovery table name.
func (AgentRegistrationOperationDB) TableName() string {
	return "agent_registration_operations"
}

// TableName specifies the table name for AgentSessionDB.
func (AgentSessionDB) TableName() string {
	return "agent_sessions"
}

// AgentSessionModel manages agent session persistence.
// This type implements the AgentSessionLoader interface.
type AgentSessionModel struct {
	db *gorm.DB
}

// NewAgentSessionModel creates a new AgentSessionModel.
func NewAgentSessionModel(db *gorm.DB) *AgentSessionModel {
	return &AgentSessionModel{db: db}
}

// MigrateAgentSessions runs auto migration for agent sessions table.
func MigrateAgentSessions(db *gorm.DB) error {
	if err := db.AutoMigrate(&AgentSessionDB{}, &AgentRegistrationOperationDB{}); err != nil {
		return err
	}
	// Drop the legacy rpc_addr column. The agent's reachable address now comes
	// from the live TCP session RemoteAddr, not a self-published string.
	//
	// Native ALTER TABLE instead of migrator.DropColumn: GORM's sqlite migrator
	// takes the create-copy-rename rebuild path, which has historically wiped
	// serializer columns on migration (same ruling as
	// internal/model/migration_term_dictionary.go). Drop failures are logged,
	// never swallowed: the unmapped legacy column staying put is operationally
	// harmless and the drop retries on next boot.
	if db.Migrator().HasColumn(&AgentSessionDB{}, "rpc_addr") {
		stmt := "ALTER TABLE agent_sessions DROP COLUMN rpc_addr"
		if db.Name() == "postgres" {
			stmt = "ALTER TABLE agent_sessions DROP COLUMN IF EXISTS rpc_addr"
		}
		if err := db.Exec(stmt).Error; err != nil {
			slog.Warn("agent_sessions: drop legacy column rpc_addr failed, keeping it", "error", err)
		}
	}
	return nil
}

// Upsert inserts or updates an agent session.
func (m *AgentSessionModel) Upsert(ctx context.Context, sess *AgentSession) error {
	dbSess, err := toDBSession(sess)
	if err != nil {
		return err
	}

	return m.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "agent_id"}},
			UpdateAll: true,
		}).
		Create(dbSess).Error
}

// LoadActiveSessions loads all active (non-expired, non-deleted) sessions.
func (m *AgentSessionModel) LoadActiveSessions(ctx context.Context) ([]*AgentSession, error) {
	var dbSessions []AgentSessionDB

	err := m.db.WithContext(ctx).
		Where("expire_at > ?", time.Now()).
		Where("deleted_at IS NULL").
		Find(&dbSessions).Error

	if err != nil {
		return nil, err
	}

	sessions := make([]*AgentSession, 0, len(dbSessions))
	for _, dbSess := range dbSessions {
		sess, err := toDomainSession(&dbSess)
		if err != nil {
			// Skip invalid sessions
			continue
		}
		sessions = append(sessions, sess)
	}

	return sessions, nil
}

// LoadActiveSessionsByAgentIDs loads active sessions filtered by agent IDs.
// Used by cross-instance read aggregation: the owner table says an agent is
// alive on a peer instance, and this fetches its persisted snapshot (with
// Providers detail) without pulling the whole table.
func (m *AgentSessionModel) LoadActiveSessionsByAgentIDs(ctx context.Context, agentIDs []string) ([]*AgentSession, error) {
	if len(agentIDs) == 0 {
		return nil, nil
	}
	var dbSessions []AgentSessionDB

	err := m.db.WithContext(ctx).
		Where("expire_at > ?", time.Now()).
		Where("deleted_at IS NULL").
		Where("agent_id IN ?", agentIDs).
		Find(&dbSessions).Error

	if err != nil {
		return nil, err
	}

	sessions := make([]*AgentSession, 0, len(dbSessions))
	for _, dbSess := range dbSessions {
		sess, err := toDomainSession(&dbSess)
		if err != nil {
			continue
		}
		sessions = append(sessions, sess)
	}

	return sessions, nil
}

// DeleteExpired soft-deletes all expired sessions.
func (m *AgentSessionModel) DeleteExpired(ctx context.Context) (int64, error) {
	result := m.db.WithContext(ctx).
		Where("expire_at <= ?", time.Now()).
		Where("deleted_at IS NULL").
		Delete(&AgentSessionDB{})

	return result.RowsAffected, result.Error
}

// LastKnownIdentity returns the agent's last persisted version and binary
// fingerprint (the §10.5 durable "last known fingerprint" anchor). Read with
// Unscoped: after a session expires and is soft-deleted the row survives,
// and the anchor must outlive the session TTL — system-info relies on it as
// the fallback when an agent is unreachable and its session has expired
// (the in-memory cache is lost across server restarts, and the registry's
// in-memory view only holds unexpired sessions).
// The fingerprint comes from registration labels (self-reported by the agent
// on every registration; see app/agent composeLabels).
// Returns ok=false when no record exists; returns err on query failure
// (callers degrade fail-open).
func (m *AgentSessionModel) LastKnownIdentity(ctx context.Context, agentID string) (version, sha string, ok bool, err error) {
	agentID = strings.TrimSpace(agentID)
	if m == nil || m.db == nil || agentID == "" {
		return "", "", false, nil
	}

	var row AgentSessionDB
	res := m.db.WithContext(ctx).
		Unscoped().
		Where("agent_id = ?", agentID).
		Order("last_seen DESC").
		Limit(1).
		Find(&row)
	if res.Error != nil {
		return "", "", false, res.Error
	}
	if res.RowsAffected == 0 {
		return "", "", false, nil
	}

	return row.Version, sessionLabelValue(row.Labels, labels.AgentBinarySHA256), true, nil
}

// LastKnownScope returns the durable game environment bound to an Agent ID.
// Like LastKnownIdentity it intentionally survives session expiry: historical
// read paths still need scope authorization after an Agent goes offline.
func (m *AgentSessionModel) LastKnownScope(ctx context.Context, agentID string) (gameID, env string, ok bool, err error) {
	agentID = strings.TrimSpace(agentID)
	if m == nil || m.db == nil || agentID == "" {
		return "", "", false, nil
	}

	var row AgentSessionDB
	res := m.db.WithContext(ctx).
		Unscoped().
		Where("agent_id = ?", agentID).
		Order("last_seen DESC").
		Limit(1).
		Find(&row)
	if res.Error != nil {
		return "", "", false, res.Error
	}
	if res.RowsAffected == 0 {
		return "", "", false, nil
	}
	return row.GameID, row.Env, true, nil
}

// sessionLabelValue reads a key from the session labels JSON; an empty string
// or invalid JSON counts as "label absent" (missing anchor, no error — labels
// are an optional agent self-reported surface).
func sessionLabelValue(labelsJSON, key string) string {
	if labelsJSON == "" || key == "" {
		return ""
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(labelsJSON), &m); err != nil {
		return ""
	}
	return m[key]
}

// toDomainSession converts a DB session to a registry.AgentSession.
// RPCAddr is restored only as a compatibility mirror for older API surfaces.
func toDomainSession(dbSess *AgentSessionDB) (*AgentSession, error) {
	sess := &AgentSession{
		AgentID:   dbSess.AgentID,
		GameID:    dbSess.GameID,
		Env:       dbSess.Env,
		Version:   dbSess.Version,
		Addr:      dbSess.Addr,
		Region:    dbSess.Region,
		Zone:      dbSess.Zone,
		ExpireAt:  dbSess.ExpireAt,
		LastSeen:  dbSess.LastSeen,
		Labels:    map[string]string{},
		Functions: map[string]FunctionMeta{},
	}

	// Parse Labels JSON
	if len(dbSess.Labels) > 0 {
		if err := json.Unmarshal([]byte(dbSess.Labels), &sess.Labels); err != nil {
			return nil, err
		}
	}

	// Parse Functions JSON
	if len(dbSess.Functions) > 0 {
		if err := json.Unmarshal([]byte(dbSess.Functions), &sess.Functions); err != nil {
			return nil, err
		}
	}

	// Parse Providers JSON
	if len(dbSess.Providers) > 0 {
		if err := json.Unmarshal([]byte(dbSess.Providers), &sess.Providers); err != nil {
			return nil, err
		}
	}

	return sess, nil
}

// toDBSession converts a registry.AgentSession to a DB session.
// RPCAddr continues to dual-write into the legacy column for compatibility.
func toDBSession(sess *AgentSession) (*AgentSessionDB, error) {
	dbSess := &AgentSessionDB{
		AgentID:  sess.AgentID,
		GameID:   sess.GameID,
		Env:      sess.Env,
		Version:  sess.Version,
		Addr:     sess.Addr,
		Region:   sess.Region,
		Zone:     sess.Zone,
		ExpireAt: sess.ExpireAt,
		LastSeen: sess.LastSeen,
	}

	// Marshal Labels/Functions/Providers to JSON. Nil maps/slices marshal to
	// `null` via json.Marshal, but gorm's postgres driver upsert path
	// mishandles string([]byte("null")) — postgres rejects with
	// "invalid input syntax for type json" even though the same value passes
	// a direct psql INSERT. Use explicit empty JSON instead: {} for maps
	// (nil Labels/Functions), [] for slices (nil Providers).
	if sess.Labels != nil {
		// json.Marshal of map[string]string never fails, so the err branch was
		// dead code and has been removed. (Providers below keeps its err path:
		// ProviderSession.OpenAPIDoc is a json.RawMessage whose compact check
		// can fail, so that error branch is reachable.)
		labelsJSON, _ := json.Marshal(sess.Labels)
		dbSess.Labels = string(labelsJSON)
	} else {
		dbSess.Labels = string([]byte("{}"))
	}

	if sess.Functions != nil {
		// map[string]FunctionMeta holds only bool/string/[]string field structs,
		// so Marshal never fails and the err branch was dead code, now removed.
		functionsJSON, _ := json.Marshal(sess.Functions)
		dbSess.Functions = string(functionsJSON)
	} else {
		dbSess.Functions = string([]byte("{}"))
	}

	if sess.Providers != nil {
		providersJSON, err := json.Marshal(sess.Providers)
		if err != nil {
			return nil, err
		}
		dbSess.Providers = string(providersJSON)
	} else {
		dbSess.Providers = string([]byte("[]"))
	}

	return dbSess, nil
}
