package worker

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func data004Deliver(t *testing.T, w *Worker, payload string) {
	t.Helper()
	ctx := context.Background()
	id := data004Pending(t, w, payload)
	require.NoError(t, w.processMessage(ctx, w.streamPayments, redisMsg(id, payload)))
	require.NoError(t, w.flushPaymentBatch(ctx))
}

// DATA-004 (D7/A6): the same order_id replayed under a NEW Redis stream ID
// (e.g. a producer retry with a fresh nonce) counts gross only once.
func TestDATA004_DuplicateOrderAcrossStreamIDsCountsOnce(t *testing.T) {
	w, _ := testWorker(t)
	ctx := context.Background()
	ch := &revRecordingConn{}
	w.ch = ch
	w.clickBatchSize = 0

	p1 := `{"ts":"2026-06-15T10:00:00Z","game_id":"g1","env":"prod","user_id":"u1","status":"paid","amount_cents":100,"order_id":"ord-1","currency":"USD"}`
	p2 := `{"ts":"2026-06-15T10:05:00Z","game_id":"g1","env":"prod","user_id":"u1","status":"success","amount_cents":100,"order_id":"ord-1","currency":"USD"}`
	p3 := `{"ts":"2026-06-15T11:00:00Z","game_id":"g1","env":"prod","user_id":"u2","status":"paid","amount_cents":25,"order_id":"ord-2","currency":"USD"}`

	// Flush 1: ord-1 arrives as "paid" (100).
	data004Deliver(t, w, p1)
	require.NoError(t, w.flush(ctx))
	// ord-1 replayed as legacy "success" under a fresh stream ID: deduped.
	data004Deliver(t, w, p2)
	// Flush 2: a second order (25) on the same day accumulates onto 100 -> 125.
	data004Deliver(t, w, p3)
	require.NoError(t, w.flush(ctx))

	rows := ch.rowsFor("daily_revenue")
	require.NotEmpty(t, rows)
	var latest []any
	maxVer := uint64(0)
	for _, r := range rows {
		v := r.vals[7].(uint64)
		if v >= maxVer {
			maxVer = v
			latest = r.vals
		}
	}
	// Columns: d, game_id, env, currency, revenue_cents, refunds_cents, failed, version
	assert.EqualValues(t, 125, latest[4], "ord-1 counted once (100) + ord-2 (25) = 125 cumulative across flushes")
}

// DATA-004 (D7/A7): a refund 3 days after purchase leaves purchase-day gross
// unchanged and books the refund on the refund event's own business day.
func TestDATA004_RefundBookedOnRefundDay(t *testing.T) {
	w, _ := testWorker(t)
	ctx := context.Background()
	ch := &revRecordingConn{}
	w.ch = ch
	w.clickBatchSize = 0

	paid := `{"ts":"2026-06-15T10:00:00Z","game_id":"g1","env":"prod","user_id":"u1","status":"paid","amount_cents":300,"order_id":"ord-r","currency":"USD"}`
	refund := `{"ts":"2026-06-18T12:00:00Z","game_id":"g1","env":"prod","user_id":"u1","status":"refunded","amount_cents":300,"order_id":"ord-r","currency":"USD"}`
	refundReplay := `{"ts":"2026-06-18T12:05:00Z","game_id":"g1","env":"prod","user_id":"u1","status":"refunded","amount_cents":300,"order_id":"ord-r","currency":"USD"}`

	data004Deliver(t, w, paid)
	data004Deliver(t, w, refund)
	data004Deliver(t, w, refundReplay) // duplicate refund must not double-refund
	require.NoError(t, w.flush(ctx))

	byDay := map[string][]any{}
	for _, r := range ch.rowsFor("daily_revenue") {
		d := r.vals[0].(time.Time).Format("2006-01-02")
		if prev, ok := byDay[d]; !ok || r.vals[7].(uint64) >= prev[7].(uint64) {
			byDay[d] = r.vals
		}
	}
	require.Len(t, byDay, 2)
	assert.EqualValues(t, 300, byDay["2026-06-15"][4], "purchase day gross")
	assert.EqualValues(t, 0, byDay["2026-06-15"][5], "purchase day refunds")
	assert.EqualValues(t, 0, byDay["2026-06-18"][4], "refund day gross")
	assert.EqualValues(t, 300, byDay["2026-06-18"][5], "refund counted once on refund day")
}

// DATA-004: conflicting duplicate (same order_id + status, different amount)
// keeps the first recorded amount and never inflates gross.
func TestDATA004_ConflictingDuplicateKeepsFirstAmount(t *testing.T) {
	w, _ := testWorker(t)
	ctx := context.Background()
	ch := &revRecordingConn{}
	w.ch = ch
	w.clickBatchSize = 0

	first := `{"ts":"2026-06-15T10:00:00Z","game_id":"g1","env":"prod","user_id":"u1","status":"paid","amount_cents":100,"order_id":"ord-c","currency":"USD"}`
	conflict := `{"ts":"2026-06-15T10:01:00Z","game_id":"g1","env":"prod","user_id":"u1","status":"paid","amount_cents":999,"order_id":"ord-c","currency":"USD"}`
	data004Deliver(t, w, first)
	data004Deliver(t, w, conflict)
	require.NoError(t, w.flush(ctx))

	rows := ch.rowsFor("daily_revenue")
	require.Len(t, rows, 1)
	assert.EqualValues(t, 100, rows[0].vals[4], fmt.Sprintf("unexpected row: %v", rows[0].vals))
}
