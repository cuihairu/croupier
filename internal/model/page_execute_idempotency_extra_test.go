package model

// page_execute_idempotency error-arm tests: Begin's placeholder insert failure /
// readback failure after conflict / stale-eviction update failure arms,
// Complete's empty-result / update-failure / no-claim-row arms, Find's
// non-NotFound error arm, and DeleteForTest cleanup path.
//
// Honest skips:
//   - Begin's "row unreadable after conflict" defensive arm (149-150): a
//     unique-index conflict implies the row exists, so unreadable requires
//     the row to be swept concurrently between insert and readback —
//     unreachable via public paths.
//   - purgeOlderThan's CAS race-failure arm (91-92): needs two goroutines
//     racing on the same atomic slot between Load and CAS — a real
//     concurrency arm, not deterministically reproducible in a single-threaded test.

import (
	"context"
	"errors"
	"testing"
	"time"

	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func newIdemTestDB(t *testing.T) (*gorm.DB, *PageExecuteIdempotencyModel, context.Context) {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&PageExecuteIdempotency{}))
	return db, NewPageExecuteIdempotencyModel(db), context.Background()
}

var errIdemFailpoint = errors.New("failpoint: idem store down")

// regIdemFailpoint injects an error on the nth specified operation against the
// table; update/create go through Before (core callbacks see Error and
// short-circuit, the write does not land), query goes through After (callers
// treat Error as authoritative).
func regIdemFailpoint(t *testing.T, db *gorm.DB, op string, n int) {
	t.Helper()
	var hits int64
	name := "test:idem_" + op
	reg := func(tx *gorm.DB) {
		if tx.Statement == nil || tx.Statement.Table != "page_execute_idempotencies" {
			return
		}
		hits++
		if hits == int64(n) {
			_ = tx.AddError(errIdemFailpoint)
		}
	}
	switch op {
	case "query":
		require.NoError(t, db.Callback().Query().After("gorm:query").Register(name, reg))
	case "update":
		require.NoError(t, db.Callback().Update().Before("gorm:update").Register(name, reg))
	case "create":
		require.NoError(t, db.Callback().Create().Before("gorm:create").Register(name, reg))
	default:
		t.Fatalf("unknown failpoint op %q", op)
	}
}

func seedIdemRow(t *testing.T, db *gorm.DB, key, hash, status string, startedAt time.Time) *PageExecuteIdempotency {
	t.Helper()
	row := &PageExecuteIdempotency{
		GameID: "demo-game", Env: "development", PageKey: "p1", BindingID: "b1",
		IdempotencyKey: key, RequestHash: hash, Status: status, StartedAt: startedAt,
		CreatedAt: startedAt, UpdatedAt: startedAt, Actor: "alice", FunctionID: "player.query",
	}
	require.NoError(t, db.Create(row).Error)
	return row
}

// Begin: placeholder insert failure (134), readback failure after conflict (145),
// stale-eviction update failure (163).
func TestPageExecuteIdempotencyBeginErrorArms(t *testing.T) {
	db, m, ctx := newIdemTestDB(t)
	const scope, env = "demo-game", "development"

	// 134: first placeholder insert gets error injected.
	regIdemFailpoint(t, db, "create", 1)
	_, _, err := m.Begin(ctx, scope, env, "p1", "b1", "k-begin-err", "hash-a", "alice", "player.query")
	require.ErrorIs(t, err, errIdemFailpoint)

	// 145: same-key conflict transitions to readback, readback gets error injected
	// (re-registration resets the counter).
	seedIdemRow(t, db, "k-conflict", "hash-a", PageExecuteIdempotencyRunning, time.Now().UTC())
	regIdemFailpoint(t, db, "query", 1)
	_, _, err = m.Begin(ctx, scope, env, "p1", "b1", "k-conflict", "hash-a", "alice", "player.query")
	require.ErrorIs(t, err, errIdemFailpoint)

	// 163: stale-eviction conditional update on a running row gets error injected.
	regIdemFailpoint(t, db, "update", 1)
	stale := time.Now().UTC().Add(-2 * idempotencyStaleWindow)
	seedIdemRow(t, db, "k-stale", "hash-a", PageExecuteIdempotencyRunning, stale)
	_, _, err = m.Begin(ctx, scope, env, "p1", "b1", "k-stale", "hash-a", "alice", "player.query")
	require.ErrorIs(t, err, errIdemFailpoint)
}

// Complete: empty-result rejection (182), writeback failure (194), no claim row (197).
func TestPageExecuteIdempotencyCompleteErrorArms(t *testing.T) {
	db, m, ctx := newIdemTestDB(t)
	const scope, env = "demo-game", "development"

	// 182: empty-result rejection.
	require.ErrorContains(t, m.Complete(ctx, scope, env, "p1", "b1", "k-empty", nil), "empty result")

	// 194: writeback gets error injected.
	seedIdemRow(t, db, "k-complete-err", "hash-a", PageExecuteIdempotencyRunning, time.Now().UTC())
	regIdemFailpoint(t, db, "update", 1)
	require.ErrorIs(t, m.Complete(ctx, scope, env, "p1", "b1", "k-complete-err", JSON(`{"ok":true}`)), errIdemFailpoint)

	// 197: no claim row in scope -> 0 rows affected.
	require.ErrorContains(t, m.Complete(ctx, scope, env, "p1", "b1", "k-missing", JSON(`{"ok":true}`)), "no claim row")
}

// Find: non-NotFound query error propagates (216).
func TestPageExecuteIdempotencyFindError(t *testing.T) {
	db, m, ctx := newIdemTestDB(t)
	regIdemFailpoint(t, db, "query", 1)
	_, err := m.Find(ctx, "demo-game", "development", "p1", "b1", "k-find-err")
	require.ErrorIs(t, err, errIdemFailpoint)
}

// DeleteForTest clears the claim row by key (223-226).
func TestPageExecuteIdempotencyDeleteForTest(t *testing.T) {
	_, m, ctx := newIdemTestDB(t)
	const scope, env = "demo-game", "development"
	_, owner, err := m.Begin(ctx, scope, env, "p1", "b1", "k-del", "hash-a", "alice", "player.query")
	require.NoError(t, err)
	require.True(t, owner)

	require.NoError(t, m.DeleteForTest(ctx, "k-del"))
	found, err := m.Find(ctx, scope, env, "p1", "b1", "k-del")
	require.NoError(t, err)
	assert.Nil(t, found)
}
