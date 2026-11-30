// Coverage targets (group J):
//   - agent_session_db.go LoadActiveSessionsByAgentIDs: empty ID list, hit/expired/corrupt-row filtering, query failure
//   - agent_session_db.go toDBSession: JSON serialization branch when Providers is non-empty
//   - store.go UpsertAgent: direct-write branch when db is configured + scope ctx injected but there is no contract service, and its failure paths
//   - store.go UpsertRegistrationWarning: backfill merge when an existing entry is missing AgentID/FunctionID
//   - store.go UpsertOpenAPI/cloneOpenAPIOperation: clone serialization failure and extension-field deserialization failure
package registry

import (
	"context"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/db/dbctx"
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAgentSessionModel_LoadActiveSessionsByAgentIDsV10(t *testing.T) {
	db := setupTestDB(t)
	m := NewAgentSessionModel(db)
	ctx := context.Background()
	now := time.Now()

	// Empty ID list: no query is issued, nil is returned directly.
	sessions, err := m.LoadActiveSessionsByAgentIDs(ctx, nil)
	require.NoError(t, err)
	assert.Nil(t, sessions)
	sessions, err = m.LoadActiveSessionsByAgentIDs(ctx, []string{})
	require.NoError(t, err)
	assert.Nil(t, sessions)

	// The hit row carries Providers; the expired row and the corrupt JSON row must both be filtered out.
	require.NoError(t, m.Upsert(ctx, &AgentSession{
		AgentID:   "byid-hit",
		GameID:    "g",
		Env:       "e",
		ExpireAt:  now.Add(time.Hour),
		LastSeen:  now,
		Providers: []ProviderSession{{ProviderID: "p-hit", SDKLanguage: "go"}},
	}))
	require.NoError(t, m.Upsert(ctx, &AgentSession{
		AgentID:  "byid-stale",
		GameID:   "g",
		Env:      "e",
		ExpireAt: now.Add(-time.Hour),
		LastSeen: now,
	}))
	require.NoError(t, db.Exec(`INSERT INTO agent_sessions
		(agent_id, game_id, env, labels, functions, providers, expire_at, last_seen, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		"byid-corrupt", "g", "e", "not-json", "{}", "[]",
		now.Add(time.Hour), now, now, now).Error)

	sessions, err = m.LoadActiveSessionsByAgentIDs(ctx,
		[]string{"byid-hit", "byid-stale", "byid-corrupt", "byid-missing"})
	require.NoError(t, err)
	require.Len(t, sessions, 1)
	assert.Equal(t, "byid-hit", sessions[0].AgentID)
	require.Len(t, sessions[0].Providers, 1)
	assert.Equal(t, "p-hit", sessions[0].Providers[0].ProviderID)

	// Query failure branch.
	require.NoError(t, db.Migrator().DropTable(&AgentSessionDB{}))
	_, err = m.LoadActiveSessionsByAgentIDs(ctx, []string{"byid-hit"})
	require.Error(t, err)
}

func TestUpsertAgentScopeDBWithoutContractServiceV10(t *testing.T) {
	db := setupTestDB(t)
	s := NewStoreWithDB(db)
	s.SetScopeContextResolver(func(gameID, env string) context.Context {
		return dbctx.WithDB(context.Background(), db)
	})
	// With no contract service and the scope ctx injected, neither the
	// single-database transaction nor cross-database compensation applies:
	// materialization is a no-op and the session is written straight to the meta DB.
	now := time.Now()
	require.NoError(t, s.UpsertAgent(&AgentSession{
		AgentID:   "a-scope-db",
		GameID:    "g",
		Env:       "e",
		Functions: map[string]FunctionMeta{"fn": {Enabled: true}},
		ExpireAt:  now.Add(time.Hour),
		LastSeen:  now,
	}))

	var count int64
	require.NoError(t, db.Model(&AgentSessionDB{}).Where("agent_id = ?", "a-scope-db").Count(&count).Error)
	assert.Equal(t, int64(1), count)
	s.mu.RLock()
	require.NotNil(t, s.agents["a-scope-db"])
	s.mu.RUnlock()

	// Missing session table -> writeToDB fails, registration as a whole errors out and the session is not visible in memory.
	require.NoError(t, db.Migrator().DropTable(&AgentSessionDB{}))
	err := s.UpsertAgent(&AgentSession{
		AgentID:   "a-scope-db-2",
		GameID:    "g",
		Env:       "e",
		Functions: map[string]FunctionMeta{"fn": {Enabled: true}},
		ExpireAt:  now.Add(time.Hour),
		LastSeen:  now,
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "write agent session to database")
	s.mu.RLock()
	assert.Nil(t, s.agents["a-scope-db-2"])
	s.mu.RUnlock()
}

func TestUpsertRegistrationWarningMergesMissingFieldsV10(t *testing.T) {
	s := NewStore()
	ctx := context.Background()

	// First insert: AgentID/FunctionID/Version are all missing.
	s.UpsertRegistrationWarning(ctx, FunctionRegistrationWarning{Key: "merge-key",
		GameID:  "g",
		Env:     "e",
		Code:    "schema_mismatch",
		Message: "boom",
	})
	// A second entry with the same key fills in these fields -> merged into the existing entry with the count incremented.
	s.UpsertRegistrationWarning(ctx, FunctionRegistrationWarning{Key: "merge-key",
		GameID:     "g",
		Env:        "e",
		Code:       "schema_mismatch",
		Message:    "boom",
		AgentID:    "agent-x",
		FunctionID: "fn-x",
		Version:    "1.2.3",
	})

	items := s.ListRegistrationWarnings(RegistrationWarningFilter{GameID: "g"})
	require.Len(t, items, 1)
	assert.Equal(t, "agent-x", items[0].AgentID)
	assert.Equal(t, "fn-x", items[0].FunctionID)
	assert.Equal(t, "1.2.3", items[0].Version)
	assert.Equal(t, 2, items[0].Count)
	assert.False(t, items[0].FirstSeen.IsZero())
	assert.False(t, items[0].LastSeen.IsZero())
}

func TestUpsertOpenAPICloneMarshalFailureV10(t *testing.T) {
	s := NewStore()

	// An extension field carries a value that cannot be JSON-serialized -> Operation.MarshalJSON fails.
	op := openapi3.NewOperation()
	op.Extensions = map[string]interface{}{"x-bad": make(chan int)}
	err := s.UpsertOpenAPI("fn-chan", op)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "clone operation failed")

	// The same error via the return branch inside cloneOpenAPIOperation.
	_, err = cloneOpenAPIOperation(&openapi3.Operation{
		Extensions: map[string]interface{}{"x-bad": make(chan int)},
	})
	require.Error(t, err)
}

func TestCloneOpenAPIOperationUnmarshalFailureV10(t *testing.T) {
	// An extension key collides with a built-in field of a different type
	// (tags = number): serialization succeeds, but deserializing back into
	// Operation fails because the []string field cannot hold a number.
	_, err := cloneOpenAPIOperation(&openapi3.Operation{
		Extensions: map[string]interface{}{"tags": 42},
	})
	require.Error(t, err)
}

// ARCH-025: GetOpenAPI must distinguish a miss from a clone-source failure. A
// miss returns ErrOpenAPINotFound; a clone serialization failure returns a
// plain error (the governance chain uses this to fail closed).
func TestGetOpenAPI_DistinguishesNotFoundAndCloneFailure(t *testing.T) {
	s := NewStore()

	// Miss: identifiable via the sentinel.
	_, err := s.GetOpenAPI("missing")
	require.ErrorIs(t, err, ErrOpenAPINotFound)

	// Inject an operation that fails deserialization internally (tags = number
	// conflicts with []string): cloneOpenAPIOperation returns a plain error and
	// must not be misjudged as a miss.
	op := &openapi3.Operation{Extensions: map[string]interface{}{"tags": 42}}
	s.mu.Lock()
	s.openapiOperations["bad"] = op
	s.mu.Unlock()

	_, err = s.GetOpenAPI("bad")
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrOpenAPINotFound)
}
