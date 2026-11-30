package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/db/dbctx"
	"gorm.io/gorm/clause"
)

// SetAgentDraining sets or clears an agent's draining routing gate (an
// explicit state set from ops). Returns whether the agent is registered
// (no-op and false if not found; the caller decides whether to return 404,
// complementing the ResolveAgentConn existence check in opsNodeDrain).
func (s *Store) SetAgentDraining(agentID string, draining bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	agent, ok := s.agents[agentID]
	if !ok || agent == nil {
		return false
	}
	agent.Draining = draining
	return true
}

func (s *Store) previousAgentSession(agentID string) *AgentSession {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneAgentSession(s.agents[agentID])
}

// PreviousAgentSession returns the current in-memory session snapshot. It
// allows callers to enforce a stable agent-to-scope binding before replacing
// a session.
func (s *Store) PreviousAgentSession(agentID string) *AgentSession {
	return s.previousAgentSession(agentID)
}

func cloneAgentSession(session *AgentSession) *AgentSession {
	if session == nil {
		return nil
	}
	encoded, err := json.Marshal(session)
	if err != nil {
		return nil
	}
	var clone AgentSession
	// encoded comes from json.Marshal, so unmarshaling it back into the same
	// struct always succeeds; the err branch was removed as dead code (the
	// Marshal err path can still fail because ProviderSession.OpenAPIDoc is a
	// json.RawMessage, so it is retained).
	_ = json.Unmarshal(encoded, &clone)
	return &clone
}

// PreviousFunctionSchema returns the previously registered input/output schema
// for a function in the agent's current session (same scope), used for schema
// compatibility diffs at registration time. It returns ok=false when the
// session does not exist, the scope differs, or the function is absent from the
// session (treated as a first registration).
func (s *Store) PreviousFunctionSchema(agentID, gameID, env, functionID string) (inputSchema, outputSchema string, ok bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	current := s.agents[agentID]
	if current == nil || current.GameID != gameID || current.Env != env {
		return "", "", false
	}
	meta, exists := current.Functions[functionID]
	if !exists {
		return "", "", false
	}
	return meta.InputSchema, meta.OutputSchema, true
}

func (s *Store) survivingFunctionMeta(agentID, gameID, env, functionID string) (FunctionMeta, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	agentIDs := make([]string, 0, len(s.agents))
	for id := range s.agents {
		agentIDs = append(agentIDs, id)
	}
	sort.Strings(agentIDs)
	for _, id := range agentIDs {
		if id == agentID {
			continue
		}
		session := s.agents[id]
		if session == nil || session.GameID != gameID || session.Env != env {
			continue
		}
		meta, ok := session.Functions[functionID]
		if ok {
			return meta, true
		}
	}
	return FunctionMeta{}, false
}

func (s *Store) rebuildContext(gameID, env string) context.Context {
	if s != nil && s.scopeContext != nil {
		if ctx := s.scopeContext(gameID, env); ctx != nil {
			return ctx
		}
	}
	return defaultScopeContext(gameID, env)
}

func defaultScopeContext(string, string) context.Context {
	return context.Background()
}

// writeToDB persists agent session to database for recovery purposes.
// Only called when db is enabled.
func (s *Store) writeToDB(ctx context.Context, a *AgentSession) error {
	if s.db == nil {
		return nil
	}

	// Convert to database model — initialise JSON columns to valid empty
	// JSON so nil maps/slices don't produce empty strings that PostgreSQL's
	// json type rejects.
	dbSess := struct {
		AgentID   string
		GameID    string
		Env       string
		Version   string
		Addr      string
		Region    string
		Zone      string
		Labels    string `gorm:"type:text"`
		Functions string `gorm:"type:text"`
		Providers string `gorm:"type:text"`
		ExpireAt  time.Time
		LastSeen  time.Time
	}{
		AgentID:   a.AgentID,
		GameID:    a.GameID,
		Env:       a.Env,
		Version:   a.Version,
		Addr:      a.Addr,
		Region:    a.Region,
		Zone:      a.Zone,
		ExpireAt:  a.ExpireAt,
		LastSeen:  a.LastSeen,
		Labels:    "{}",
		Functions: "{}",
		Providers: "[]",
	}

	// Marshal Labels to JSON
	if a.Labels != nil {
		if labelsJSON, err := json.Marshal(a.Labels); err == nil {
			dbSess.Labels = string(labelsJSON)
		}
	}

	// Marshal Functions to JSON
	if a.Functions != nil {
		if functionsJSON, err := json.Marshal(a.Functions); err == nil {
			dbSess.Functions = string(functionsJSON)
		}
	}

	// Marshal Providers to JSON
	if a.Providers != nil {
		if providersJSON, err := json.Marshal(a.Providers); err == nil {
			dbSess.Providers = string(providersJSON)
		}
	}

	// Perform upsert using GORM
	return dbctx.Resolve(ctx, s.db).WithContext(ctx).
		Table("agent_sessions").
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "agent_id"}},
			UpdateAll: true,
		}).
		Create(&dbSess).Error
}

// ========== OpenAPI 3.0.3 Methods (replaces legacy manifest) ==========

// AgentSessionLoader defines the interface for loading agent sessions from database.
type AgentSessionLoader interface {
	LoadActiveSessions(ctx context.Context) ([]*AgentSession, error)
}

// RemoveAgentIfStale deletes an agent's registered session (disconnect or
// reconciliation cleanup). A new registration or heartbeat after notAfter
// (both refresh LastSeen) aborts the delete — a disconnect cleanup must not
// remove a session from an instantaneous reconnect race. Returns whether a
// session was actually deleted.
func (s *Store) RemoveAgentIfStale(agentID string, notAfter time.Time) bool {
	if agentID == "" {
		return false
	}
	s.mu.Lock()
	cur := s.agents[agentID]
	if cur == nil {
		s.mu.Unlock()
		return false
	}
	if cur.LastSeen.After(notAfter) {
		s.mu.Unlock()
		return false
	}
	delete(s.agents, agentID)
	s.mu.Unlock()
	// Note: disconnect removal does not delete provider metadata rows (#11) —
	// under HA, when an agent drops connection A and connects to B, B's
	// registration may land before A's disconnect cleanup; deleting here would
	// wrongly remove metadata for a live instance. Rows are cleaned up with
	// session expiry (an agent whose ExpireAt has passed must fully
	// re-register, and re-registration refreshes the rows first, so there is
	// no race window); lag is bounded.
	return true
}

// LoadFromDB loads active agent sessions from the database and populates the in-memory store.
func (s *Store) LoadFromDB(ctx context.Context, loader AgentSessionLoader) error {
	return s.LoadFromDBFiltered(ctx, loader, nil)
}

// LoadFromDBFiltered restores snapshot rows filtered by keep; keep == nil is
// equivalent to a full restore (the semantics when the single instance / owner
// directory is unavailable).
func (s *Store) LoadFromDBFiltered(ctx context.Context, loader AgentSessionLoader, keep func(*AgentSession) bool) error {
	if s.db == nil {
		return fmt.Errorf("database not enabled")
	}
	if loader == nil {
		return fmt.Errorf("agent session loader is required")
	}

	sessions, err := loader.LoadActiveSessions(ctx)
	if err != nil {
		return fmt.Errorf("failed to load sessions: %w", err)
	}

	s.mu.Lock()
	for _, sess := range sessions {
		if keep != nil && !keep(sess) {
			continue
		}
		s.agents[sess.AgentID] = sess
	}
	s.mu.Unlock()

	if err := s.recoverPendingRegistrationOperations(ctx); err != nil {
		return err
	}

	slog.Info("loaded agent sessions from database", "count", len(sessions))
	return nil
}

func (s *Store) recoverPendingRegistrationOperations(ctx context.Context) error {
	if s == nil || s.db == nil {
		return nil
	}
	if s.contractService == nil {
		return nil
	}
	var operations []AgentRegistrationOperationDB
	if err := s.db.WithContext(ctx).
		Where("status IN ?", []string{"pending", "compensation_required"}).
		Order("created_at, id").
		Find(&operations).Error; err != nil {
		return fmt.Errorf("list pending registration recovery operations: %w", err)
	}
	for _, operation := range operations {
		previous, err := decodeRegistrationSession(operation.PreviousSession)
		if err != nil {
			s.markRegistrationOperation(operation.OperationID, "compensation_required", err)
			return fmt.Errorf("decode previous registration session %s: %w", operation.OperationID, err)
		}
		target, err := decodeRegistrationSession(operation.TargetSession)
		if err != nil || target == nil {
			if err == nil {
				err = fmt.Errorf("target session is empty")
			}
			s.markRegistrationOperation(operation.OperationID, "compensation_required", err)
			return fmt.Errorf("decode target registration session %s: %w", operation.OperationID, err)
		}
		if previous == nil {
			previous = &AgentSession{
				AgentID:   target.AgentID,
				GameID:    target.GameID,
				Env:       target.Env,
				Functions: map[string]FunctionMeta{},
			}
		}
		if previous.AgentID == "" {
			previous.AgentID = target.AgentID
		}
		if previous.GameID == "" {
			previous.GameID = target.GameID
		}
		if previous.Env == "" {
			previous.Env = target.Env
		}

		scopeCtx := s.rebuildContext(target.GameID, target.Env)
		reverseDiff := classifyFunctionSnapshot(target.Functions, previous.Functions)
		if _, err := s.materializeScopedTransaction(scopeCtx, previous, s.materializeAgent, reverseDiff); err != nil {
			s.markRegistrationOperation(operation.OperationID, "compensation_required", err)
			return fmt.Errorf("recover registration operation %s: %w", operation.OperationID, err)
		}
		s.markRegistrationOperation(operation.OperationID, "compensated", nil)
		s.regenTemplatesAfterRegistration(scopeCtx, previous, reverseDiff)
	}
	return nil
}

func decodeRegistrationSession(raw string) (*AgentSession, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return nil, nil
	}
	var session AgentSession
	if err := json.Unmarshal([]byte(raw), &session); err != nil {
		return nil, err
	}
	return &session, nil
}

// StartCleanupRoutine starts a background goroutine that periodically removes
// expired AgentSessions from memory, keeping in-memory data valid.
func (s *Store) StartCleanupRoutine(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 1 * time.Minute // clean up once a minute by default
	}

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				slog.Info("Registry cleanup routine stopped")
				return
			case <-ticker.C:
				s.cleanupExpiredSessions()
			}
		}
	}()

	slog.Info("Started registry cleanup routine", "interval", interval)
}

// cleanupExpiredSessions removes expired AgentSessions
func (s *Store) cleanupExpiredSessions() {
	s.mu.Lock()

	now := time.Now()
	expiredCount := 0
	// Provider metadata rows of expired sessions are cleaned up with the
	// session (#11): do the DB deletion outside the lock to avoid slow I/O
	// while holding the registration lock.
	expiredSessions := make([]*AgentSession, 0)

	for agentID, sess := range s.agents {
		if sess == nil {
			continue
		}

		// Check whether the session has expired
		if sess.ExpireAt.Before(now) {
			delete(s.agents, agentID)
			expiredCount++
			if len(sess.Providers) > 0 {
				expiredSessions = append(expiredSessions, sess)
			}

			slog.Debug("Cleaned up expired agent session", "agent_id", agentID, "expired_at", sess.ExpireAt.Format(time.RFC3339))
		}
	}

	s.mu.Unlock()

	for _, sess := range expiredSessions {
		s.deleteProviderMetadataForServices(sess)
	}

	if expiredCount > 0 {
		slog.Info("Cleaned up expired agent sessions", "expired_count", expiredCount, "remaining", len(s.agents))
	}
}
