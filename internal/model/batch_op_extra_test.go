package model

// batch_op_model supplementary tests: Find hit/miss arms, List limit normalization and query arms,
// UpdateStatus's three arms (id validation/field merge/status-only), and CompareAndSwapStatus's
// three error arms (update failure/read-back failure/row deleted).
//
// Honest skips:
//   - UpdateStatus's len(fields) > math.MaxInt-1 defense arm (91-92): on 64-bit platforms
//     a map length cannot exceed MaxInt-1, unreachable.

import (
	"context"
	"errors"
	"testing"

	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func newBatchOpTestDB(t *testing.T) (*BatchOpModel, context.Context) {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&BatchOp{}))
	return NewBatchOpModel(db), context.Background()
}

func seedBatchOp(t *testing.T, m *BatchOpModel, ctx context.Context, batchID, status string) *BatchOp {
	t.Helper()
	op := &BatchOp{BatchID: batchID, GameID: "g1", Env: "e1", Kind: BatchOpKindExec, PayloadJSON: "{}", Status: status}
	require.NoError(t, m.Create(ctx, op))
	return op
}

// Find: hit returns the row, miss reports ErrRecordNotFound (67-72).
func TestBatchOpModel_FindArms(t *testing.T) {
	m, ctx := newBatchOpTestDB(t)
	seedBatchOp(t, m, ctx, "b-find", BatchOpStatusDraft)

	found, err := m.Find(ctx, "g1", "e1", "b-find")
	require.NoError(t, err)
	require.NotNil(t, found)
	assert.Equal(t, "b-find", found.BatchID)

	// Scope isolation: not found across games.
	_, err = m.Find(ctx, "other", "e1", "b-find")
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

// List: limit<=0 / limit>100 normalize to 50, valid limits pass through (76-81).
func TestBatchOpModel_ListArms(t *testing.T) {
	m, ctx := newBatchOpTestDB(t)
	for _, id := range []string{"b1", "b2", "b3"} {
		seedBatchOp(t, m, ctx, id, BatchOpStatusDraft)
	}

	// Invalid limit normalizes to 50: all 3 rows returned.
	out, err := m.List(ctx, "g1", "e1", 0)
	require.NoError(t, err)
	assert.Len(t, out, 3)

	out, err = m.List(ctx, "g1", "e1", 500)
	require.NoError(t, err)
	assert.Len(t, out, 3)

	// Valid limit=2: only 2 rows returned (created_at DESC).
	out, err = m.List(ctx, "g1", "e1", 2)
	require.NoError(t, err)
	assert.Len(t, out, 2)
}

// UpdateStatus: three paths - id=0 rejection, field merge, status-only (85-101).
func TestBatchOpModel_UpdateStatusArms(t *testing.T) {
	m, ctx := newBatchOpTestDB(t)
	op := seedBatchOp(t, m, ctx, "b-upd", BatchOpStatusDraft)

	// id=0 → validation error (85-87)
	require.Error(t, m.UpdateStatus(ctx, 0, BatchOpStatusRunning, nil))

	// With fields: status + counters persisted together (88-99)
	require.NoError(t, m.UpdateStatus(ctx, op.ID, BatchOpStatusRunning, map[string]any{
		"targets": 5, "succeeded": 3, "failed": 1, "skipped": 1,
	}))
	cur, err := m.Find(ctx, "g1", "e1", "b-upd")
	require.NoError(t, err)
	assert.Equal(t, BatchOpStatusRunning, cur.Status)
	assert.Equal(t, 5, cur.Targets)
	assert.Equal(t, 3, cur.Succeeded)

	// Status-only (100-101)
	require.NoError(t, m.UpdateStatus(ctx, op.ID, BatchOpStatusCompleted, nil))
	cur, err = m.Find(ctx, "g1", "e1", "b-upd")
	require.NoError(t, err)
	assert.Equal(t, BatchOpStatusCompleted, cur.Status)
}

// CompareAndSwapStatus error arms: update failure (110), read-back failure (118),
// deleted row returns (false, nil, nil) (116), read-back failure after a successful CAS (124).
func TestBatchOpModel_CompareAndSwapErrorArms(t *testing.T) {
	// 116: CAS miss and row does not exist → (false, nil, nil).
	m, ctx := newBatchOpTestDB(t)
	ok, cur, err := m.CompareAndSwapStatus(ctx, 9999, BatchOpStatusDraft, BatchOpStatusRunning)
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Nil(t, cur)

	// 110/118/124: register Before fault-injection hooks that fire on the nth hit.
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&BatchOp{}))
	m2 := NewBatchOpModel(db)
	op := seedBatchOp(t, m2, ctx, "b-cas", BatchOpStatusDraft)

	errBoom := errors.New("failpoint: batch op store down")
	regFailpoint := func(t *testing.T, op string, n int) {
		t.Helper()
		var hits int64
		name := "test:batchop_" + op
		reg := func(tx *gorm.DB) {
			if tx.Statement == nil || tx.Statement.Table != "batch_ops" {
				return
			}
			hits++
			if hits == int64(n) {
				_ = tx.AddError(errBoom)
			}
		}
		switch op {
		case "update":
			require.NoError(t, db.Callback().Update().Before("gorm:update").Register(name, reg))
		case "query":
			require.NoError(t, db.Callback().Query().After("gorm:query").Register(name, reg))
		}
	}

	// 110: fault injected into the CAS update.
	regFailpoint(t, "update", 1)
	_, _, err = m2.CompareAndSwapStatus(ctx, op.ID, BatchOpStatusDraft, BatchOpStatusRunning)
	require.ErrorIs(t, err, errBoom)

	// 118: a non-NotFound error is injected into the read-back after a CAS miss.
	regFailpoint(t, "query", 1)
	_, _, err = m2.CompareAndSwapStatus(ctx, op.ID, BatchOpStatusDryRun, BatchOpStatusRunning)
	require.ErrorIs(t, err, errBoom)

	// 124: an error is injected into the read-back after a CAS hit.
	regFailpoint(t, "query", 1)
	ok, _, err = m2.CompareAndSwapStatus(ctx, op.ID, BatchOpStatusDraft, BatchOpStatusRunning)
	require.ErrorIs(t, err, errBoom)
	assert.False(t, ok)
}
