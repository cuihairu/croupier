package model_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func openContractRemovalTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.FunctionContract{}))
	return db
}

func seedRemovalContract(t *testing.T, db *gorm.DB, functionID string) *model.FunctionContract {
	t.Helper()
	contract := &model.FunctionContract{
		GameID:     "demo-game",
		Env:        "development",
		FunctionID: functionID,
		Version:    "1.0.0",
		Enabled:    true,
	}
	require.NoError(t, db.Create(contract).Error)
	return contract
}

func TestFunctionContractRemovalPendingLifecycle(t *testing.T) {
	db := openContractRemovalTestDB(t)
	ctx := context.Background()
	m := model.NewFunctionContractModel(db)
	seedRemovalContract(t, db, "mail.send")
	seedRemovalContract(t, db, "mail.recv")

	// Mark: only the target function is affected; re-marking refreshes the timestamp and succeeds idempotently.
	marked, err := m.MarkRemovalPending(ctx, "demo-game", "development", "mail.send")
	require.NoError(t, err)
	assert.True(t, marked)
	firstAt := func() *time.Time {
		row, err := m.FindByScopeAndFunctionID(ctx, "demo-game", "development", "mail.send")
		require.NoError(t, err)
		return row.RemovalPendingAt
	}()
	require.NotNil(t, firstAt)

	time.Sleep(10 * time.Millisecond)
	marked, err = m.MarkRemovalPending(ctx, "demo-game", "development", "mail.send")
	require.NoError(t, err)
	assert.True(t, marked)
	secondAt := func() *time.Time {
		row, err := m.FindByScopeAndFunctionID(ctx, "demo-game", "development", "mail.send")
		require.NoError(t, err)
		return row.RemovalPendingAt
	}()
	require.NotNil(t, secondAt)
	assert.True(t, secondAt.After(*firstAt), "重复摘除应刷新 pending 时间戳")

	// Marking a nonexistent function: no rows affected.
	marked, err = m.MarkRemovalPending(ctx, "demo-game", "development", "ghost")
	require.NoError(t, err)
	assert.False(t, marked)

	// Clear: only pending rows are cleared; a no-op when nothing is pending.
	require.NoError(t, m.ClearRemovalPending(ctx, "demo-game", "development", "mail.send"))
	row, err := m.FindByScopeAndFunctionID(ctx, "demo-game", "development", "mail.send")
	require.NoError(t, err)
	assert.Nil(t, row.RemovalPendingAt, "清除后 pending 标记应为 NULL")
	require.NoError(t, m.ClearRemovalPending(ctx, "demo-game", "development", "mail.send"))

	// Candidate list: pending rows only; limit truncates oldest-first.
	marked, err = m.MarkRemovalPending(ctx, "demo-game", "development", "mail.send")
	require.NoError(t, err)
	assert.True(t, marked)
	expired, err := m.ListExpiredPendingRemovals(ctx, time.Now().Add(time.Minute), 0)
	require.NoError(t, err)
	require.Len(t, expired, 1)
	assert.Equal(t, "mail.send", expired[0].FunctionID)
	none, err := m.ListExpiredPendingRemovals(ctx, time.Now().Add(-time.Minute), 0)
	require.NoError(t, err)
	assert.Empty(t, none, "未到期的不应出现在候选列表")

	// Batch limit (R7): limit=0 (unlimited) returns everything, otherwise truncate oldest-first.
	seedRemovalContract(t, db, "mail.forward")
	require.NoError(t, db.Model(&model.FunctionContract{}).
		Where("function_id = ?", "mail.forward").
		UpdateColumn("removal_pending_at", time.Now().Add(-2*time.Minute)).Error)
	limited, err := m.ListExpiredPendingRemovals(ctx, time.Now().Add(time.Minute), 1)
	require.NoError(t, err)
	require.Len(t, limited, 1)
	assert.Equal(t, "mail.forward", limited[0].FunctionID, "先到期的先出队")

	// Conditional delete: atomic claim only hits pending rows; after clearing, deletion finds nothing.
	deleted, err := m.DeleteIfRemovalPending(ctx, "demo-game", "development", "mail.recv")
	require.NoError(t, err)
	assert.False(t, deleted, "非 pending 行不应被条件删除命中")
	deleted, err = m.DeleteIfRemovalPending(ctx, "demo-game", "development", "mail.send")
	require.NoError(t, err)
	assert.True(t, deleted)
	deleted, err = m.DeleteIfRemovalPending(ctx, "demo-game", "development", "mail.send")
	require.NoError(t, err)
	assert.False(t, deleted, "已删除行不可被二次认领")
}

// R4: marking/clearing must use UpdateColumn (without touching updated_at) - computeDigest
// json.Marshals the whole row including updated_at, and gorm Update's automatic touch would make the first
// proposal rebuild within the grace period misjudge "contract changed", pushing an accepted proposal back to pending (phantom digest
// churn). The pending marker itself is json:"-" and is not part of the digest serialization.
func TestFunctionContractRemovalPendingDoesNotTouchUpdatedAtOrDigest(t *testing.T) {
	db := openContractRemovalTestDB(t)
	ctx := context.Background()
	m := model.NewFunctionContractModel(db)
	seedRemovalContract(t, db, "mail.send")

	rowAt := func() *model.FunctionContract {
		row, err := m.FindByScopeAndFunctionID(ctx, "demo-game", "development", "mail.send")
		require.NoError(t, err)
		return row
	}
	digestOf := func(row *model.FunctionContract) string {
		b, err := json.Marshal(row)
		require.NoError(t, err)
		return string(b)
	}

	before := rowAt()
	beforeDigest := digestOf(before)
	marked, err := m.MarkRemovalPending(ctx, "demo-game", "development", "mail.send")
	require.NoError(t, err)
	require.True(t, marked)
	mid := rowAt()
	assert.NotNil(t, mid.RemovalPendingAt)
	assert.Equal(t, before.UpdatedAt, mid.UpdatedAt, "打标不得触碰 updated_at")
	assert.Equal(t, beforeDigest, digestOf(mid), "打标不得改变契约 digest")

	require.NoError(t, m.ClearRemovalPending(ctx, "demo-game", "development", "mail.send"))
	after := rowAt()
	assert.Nil(t, after.RemovalPendingAt)
	assert.Equal(t, before.UpdatedAt, after.UpdatedAt, "清标不得触碰 updated_at")
	assert.Equal(t, beforeDigest, digestOf(after), "清标不得改变契约 digest")
}
