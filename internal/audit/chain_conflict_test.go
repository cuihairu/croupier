package audit

import (
	"context"
	"testing"

	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Dual-instance chain sequence conflict regression (surfaced in production on 2026-09-11): two stores share the same
// DB with independent memCaches (= two server instances). Instance B's memCache stays at the old chain tail
// (A keeps writing while B is unaware), so B's sequence assigned as +1 collides with a row A already wrote -
// before the fix, the unique-constraint conflict was swallowed by a layer above AuditService and owner-side audit was silently lost.
func TestAuditService_LogChainSequenceConflictAcrossInstances(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&AuditModel{}))

	// Instance A creates the chain first (seq 1).
	storeA, err := NewSQLAuditStore(db)
	require.NoError(t, err)
	svcA := NewAuditService(storeA, nil)
	require.NoError(t, logPlain(t, svcA, "evt-a1"))

	// Instance B starts (loads the then-current chain tail seq=1), then A advances twice on its own (seq 2, 3),
	// while B's memCache remains at 1.
	storeB, err := NewSQLAuditStore(db)
	require.NoError(t, err)
	svcB := NewAuditService(storeB, nil)
	require.NoError(t, logPlain(t, svcA, "evt-a2"))
	require.NoError(t, logPlain(t, svcA, "evt-a3"))

	// B writes: assigns seq=2 from the stale memCache -> hits the unique constraint -> refreshes the cache and re-queries
	// the real chain tail (seq=3) -> recomputes and stores seq=4 successfully.
	recB, err := svcB.Log(context.Background(), EventLogin,
		WithActorID("server-b", "user", "server-b"),
		WithDetails(map[string]interface{}{"forwarded": true}),
	)
	require.NoError(t, err, "conflict must be retried with the real chain tail")
	require.EqualValues(t, 4, recB.ChainInfo.Sequence)

	// Full-chain check: sequence is dense and prev_hash links row by row (multi-instance writes do not fork).
	var count int64
	require.NoError(t, db.Model(&AuditModel{}).Count(&count).Error)
	require.EqualValues(t, 4, count)
	records, err := storeA.GetChainRange(1, count)
	require.NoError(t, err)
	require.Len(t, records, 4)
	prevHash := ""
	for i, r := range records {
		require.EqualValues(t, i+1, r.ChainInfo.Sequence, "sequence must be dense")
		if prevHash != "" {
			require.Equal(t, prevHash, r.ChainInfo.PrevHash, "chain must not fork at seq %d", r.ChainInfo.Sequence)
		}
		prevHash = r.ChainInfo.Hash
	}
}

// When retries are exhausted and the conflict persists, return the original store error (visible to the caller, no longer silent).
func TestAuditService_LogChainConflictRetryExhausted(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&AuditModel{}))

	store, err := NewSQLAuditStore(db)
	require.NoError(t, err)
	svc := NewAuditService(&chainStuckStore{SQLAuditStore: store}, nil)

	_, err = svc.Log(context.Background(), EventLogin)
	require.Error(t, err)
	require.ErrorIs(t, err, ErrChainSequenceConflict)
}

// chainStuckStore reports every Create as a chain conflict (simulating a peer continuously winning the race,
// i.e. extreme concurrency where 3 retries are still exhausted). Embedding satisfies the rest of AuditStore.
type chainStuckStore struct {
	*SQLAuditStore
}

func (s *chainStuckStore) Create(record *AuditRecord) error {
	return ErrChainSequenceConflict
}

func logPlain(t *testing.T, svc *AuditService, action string) error {
	t.Helper()
	_, err := svc.Log(context.Background(), EventLogin, WithActorID(action, "user", action))
	return err
}
