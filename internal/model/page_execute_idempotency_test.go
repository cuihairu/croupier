package model

import (
	"context"
	"testing"
	"time"

	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// TestPageExecuteIdempotencyBegin covers four server-side idempotent reservation outcomes: new reservation,
// duplicate reservation within the window (result unknown), replay of a completed one, and same-key misuse; plus the boundary cases of
// reclaiming stale running rows past the window and key misuse not being reclaimed.
func TestPageExecuteIdempotencyBegin(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&PageExecuteIdempotency{}))
	ctx := context.Background()
	m := NewPageExecuteIdempotencyModel(db)

	// The unique index is the physical precondition for idempotency decisions (a Begin insert conflict means the same key is already reserved) -
	// if the index tag drifts (column set and index name mismatch), Begin always decides "new reservation",
	// server-side idempotency silently fails and duplicate executions cannot be blocked. So we also assert "a second row with the same key must error",
	// preventing a changed tag from leaving the index unbuilt.
	if !db.Migrator().HasIndex(&PageExecuteIdempotency{}, "idx_page_execute_idem_scope_key") {
		t.Fatal("unique index idx_page_execute_idem_scope_key missing: idempotency relies on the physical unique key")
	}
	dupRow := PageExecuteIdempotency{
		GameID: "dup", Env: "e", PageKey: "p", BindingID: "b",
		IdempotencyKey: "k", RequestHash: "h", Status: PageExecuteIdempotencyRunning,
		StartedAt: time.Now(), CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	require.NoError(t, db.Create(&dupRow).Error)
	dupRow.ID = 0
	require.Error(t, db.Create(&dupRow).Error, "同键同域第二行必须撞唯一索引")
	require.NoError(t, db.Where("game_id = ?", "dup").Delete(&PageExecuteIdempotency{}).Error)

	const scope = "demo-game"
	const idemKey = "exec-key-1"

	// 1) New reservation: execution ownership acquired.
	rec, owner, err := m.Begin(ctx, scope, "development", "p1", "b1", idemKey, "hash-a", "alice", "player.query")
	require.NoError(t, err)
	assert.True(t, owner, "首次占位必须获得执行权")
	assert.Nil(t, rec)

	// 2) Same key and content, still running within the window: result unknown, no execution ownership.
	rec, owner, err = m.Begin(ctx, scope, "development", "p1", "b1", idemKey, "hash-a", "alice", "player.query")
	require.NoError(t, err)
	assert.False(t, owner)
	require.NotNil(t, rec)
	assert.Equal(t, PageExecuteIdempotencyRunning, rec.Status)
	assert.Equal(t, "hash-a", rec.RequestHash)
	assert.Equal(t, "player.query", rec.FunctionID)

	// 3) Same key, different content: key misuse (caller returns 409 idempotency_key_reused).
	rec, owner, err = m.Begin(ctx, scope, "development", "p1", "b1", idemKey, "hash-b", "alice", "player.query")
	require.NoError(t, err)
	assert.False(t, owner)
	require.NotNil(t, rec)
	assert.Equal(t, "hash-a", rec.RequestHash, "返回现存记录供调用方比对指纹")

	// 4) Reusing the same literal key under a different scope (other game/page) has no effect.
	_, owner, err = m.Begin(ctx, "other-game", "development", "p1", "b1", idemKey, "hash-a", "alice", "player.query")
	require.NoError(t, err)
	assert.True(t, owner, "幂等键按 (game, env, page, binding, key) 作用域隔离")

	// 5) Completed reservations can be replayed.
	require.NoError(t, m.Complete(ctx, scope, "development", "p1", "b1", idemKey, JSON(`{"kind":"sync","data":{"ok":true}}`)))
	_, owner, err = m.Begin(ctx, scope, "development", "p1", "b1", idemKey, "hash-a", "alice", "player.query")
	require.NoError(t, err)
	assert.False(t, owner, "已完成记录不再获得执行权")
	found, err := m.Find(ctx, scope, "development", "p1", "b1", idemKey)
	require.NoError(t, err)
	require.NotNil(t, found)
	assert.Equal(t, PageExecuteIdempotencyCompleted, found.Status)
	assert.JSONEq(t, `{"kind":"sync","data":{"ok":true}}`, string(found.Result))
	require.NotNil(t, found.CompletedAt)
	assert.WithinDuration(t, time.Now().UTC(), *found.CompletedAt, 5*time.Second)

	// 6) Key misuse on a completed record is neither replayed nor reclaimed.
	_, owner, err = m.Begin(ctx, scope, "development", "p1", "b1", idemKey, "hash-other", "alice", "player.query")
	require.NoError(t, err)
	assert.False(t, owner)

	// 7) No record: Find returns (nil, nil).
	missing, err := m.Find(ctx, scope, "development", "p1", "b1", "no-such-key")
	require.NoError(t, err)
	assert.Nil(t, missing)
}

// TestPageExecuteIdempotencyStaleReclaim covers reclaiming stale rows after the reservation window expires:
// a running row left by a process crash/connection drop can be taken over by a same-key same-content request; a request with
// the same key but different content must not hijack the execution.
func TestPageExecuteIdempotencyStaleReclaim(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&PageExecuteIdempotency{}))
	ctx := context.Background()
	m := NewPageExecuteIdempotencyModel(db)

	const idemKey = "exec-key-stale"
	_, owner, err := m.Begin(ctx, "demo-game", "development", "p1", "b1", idemKey, "hash-a", "alice", "player.query")
	require.NoError(t, err)
	assert.True(t, owner)

	// Wind the stale row back past the reservation window to simulate an instance that crashed while holding the connection.
	stale := time.Now().UTC().Add(-2 * idempotencyStaleWindow)
	require.NoError(t, db.Model(&PageExecuteIdempotency{}).
		Where("idempotency_key = ?", idemKey).
		UpdateColumns(map[string]interface{}{"started_at": stale}).Error)

	// Same key but different content: must not be taken over (otherwise someone else's request would run again).
	_, owner, err = m.Begin(ctx, "demo-game", "development", "p1", "b1", idemKey, "hash-b", "bob", "player.query")
	require.NoError(t, err)
	assert.False(t, owner)
	kept, err := m.Find(ctx, "demo-game", "development", "p1", "b1", idemKey)
	require.NoError(t, err)
	require.NotNil(t, kept)
	assert.Equal(t, "hash-a", kept.RequestHash, "键误复用不得改写占位行的请求指纹")
	assert.WithinDuration(t, stale, kept.StartedAt, 10*time.Second, "键误复用不得刷新占位时间")

	// Same key and content: takeover succeeds.
	_, reclaimed, err := m.Begin(ctx, "demo-game", "development", "p1", "b1", idemKey, "hash-a", "bob", "player.query")
	require.NoError(t, err)
	assert.True(t, reclaimed, "超窗遗留行可由同内容请求回收重跑")
	// After reclaim, a new request with the same key is back within the window as running (a new reservation begins).
	rec, owner, err := m.Begin(ctx, "demo-game", "development", "p1", "b1", idemKey, "hash-a", "bob", "player.query")
	require.NoError(t, err)
	assert.False(t, owner)
	require.NotNil(t, rec)
	assert.WithinDuration(t, time.Now().UTC(), rec.StartedAt, 5*time.Second)
}
