package worker

import (
	"context"
	"errors"
	"testing"

	redis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const data053PaymentPayload = `{"ts":"2025-06-15T10:30:00Z","game_id":"g1","env":"e1","status":"success","amount_cents":100,"order_id":"o1"}`

// data053Pending adds a payment to the source stream and delivers it to the
// worker's consumer so it sits in the PEL (un-ACKed), the state a row is in
// while its batch has not durably Send()ed yet.
func data053Pending(t *testing.T, w *Worker, payload string) string {
	t.Helper()
	ctx := ctxBackground()
	require.NoError(t, w.rdb.XGroupCreateMkStream(ctx, w.streamPayments, w.group, "$").Err())
	id := w.rdb.XAdd(ctx, &redis.XAddArgs{Stream: w.streamPayments, Values: map[string]any{"data": payload}}).Val()
	_, err := w.rdb.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: w.group, Consumer: w.consumer, Streams: []string{w.streamPayments, ">"},
	}).Result()
	require.NoError(t, err)
	require.Len(t, mustPending(t, w, w.streamPayments), 1)
	return id
}

// Acceptance (DATA-053): after Send fails, the row and its deferred ref are kept (held), the source message stays
// pending; after the warehouse recovers, the next flush round re-derives the row, Send succeeds, the ref is ACKed,
// the PEL drains, and revenue is committed exactly once.
func TestFlushHold_RecoveryAfterWarehouseRecovers(t *testing.T) {
	w, mr := testWorker(t)
	ctx := context.Background()
	id := data053Pending(t, w, data053PaymentPayload)
	w.holdEventData(w.streamPayments, id, data053PaymentPayload)

	good := &mockBatch{}
	getMockConn(t, w).batch = good
	w.clickBatchSize = 0 // no auto-flush; drive rounds explicitly

	w.paymentBatch = &mockBatch{sendErr: errors.New("clickhouse down")}
	w.paymentBatchRows = 1
	w.paymentAcks = []ackRef{{stream: w.streamPayments, id: id}}
	err := w.flushPaymentBatch(ctx)
	require.Error(t, err)
	require.Len(t, w.paymentHeld, 1, "failed rows must be held, not dropped")
	assert.Nil(t, w.paymentBatch, "a burned batch must be dropped")
	assert.Empty(t, w.paymentAcks)
	require.Len(t, mustPending(t, w, w.streamPayments), 1, "un-sent row keeps its message pending")

	// Warehouse recovery: the held row is re-derived into a new batch and durably committed.
	getMockConn(t, w).batch = good
	require.NoError(t, w.flushPaymentBatch(ctx))
	assert.Empty(t, w.paymentHeld)
	assert.Empty(t, w.paymentAcks)
	assert.Empty(t, mustPending(t, w, w.streamPayments), "delivered row ACKs its message")
	require.Len(t, good.rows, 1, "the held row lands exactly once")
	rv := w.revAgg["2025-06-15|g1|e1|"]
	require.NotNil(t, rv)
	assert.EqualValues(t, 100, rv.revenue, "revenue commits exactly once after recovery")
	assert.False(t, mr.Exists("analytics:transfer:dead:"+w.streamPayments+":"+id))
}

// Acceptance (DATA-053): a record whose Send fails for maxPendingRetries consecutive rounds is moved via an idempotent
// transfer into the dead letter queue (reason=max_flush_retries_exceeded); the source message is ACKed (no more
// reclaim loops) and the held list is cleared.
func TestFlushHold_DeadLettersAfterSustainedFailures(t *testing.T) {
	w, mr := testWorker(t)
	ctx := context.Background()
	id := data053Pending(t, w, data053PaymentPayload)
	w.holdEventData(w.streamPayments, id, data053PaymentPayload)

	for i := 0; i < maxPendingRetries; i++ {
		w.paymentBatch = &mockBatch{sendErr: errors.New("clickhouse down")}
		w.paymentBatchRows = 1
		w.paymentAcks = []ackRef{{stream: w.streamPayments, id: id}}
		require.Error(t, w.flushPaymentBatch(ctx))
	}
	assert.Empty(t, w.paymentHeld, "threshold record leaves the held list")
	assert.Empty(t, mustPending(t, w, w.streamPayments), "the dead transfer ACKs the source")
	require.EqualValues(t, 1, w.rdb.XLen(ctx, w.deadPaymentsStream).Val())
	res, err := w.rdb.XRange(ctx, w.deadPaymentsStream, "-", "+").Result()
	require.NoError(t, err)
	require.Len(t, res, 1)
	assert.Equal(t, "max_flush_retries_exceeded", res[0].Values["reason"])
	assert.Equal(t, data053PaymentPayload, res[0].Values["original_data"])
	assert.True(t, mr.Exists("analytics:transfer:dead:"+w.streamPayments+":"+id))
}

// Acceptance (DATA-053): a held payload from which no row can be decoded is immediately dead-lettered in isolation
// (reason=retry_decode_failed) -- permanently bad records do not occupy retry rounds.
func TestFlushHold_DeadLettersUndecodablePayload(t *testing.T) {
	w, _ := testWorker(t)
	ctx := context.Background()
	require.NoError(t, w.rdb.XGroupCreateMkStream(ctx, w.streamEvents, w.group, "$").Err())
	id := w.rdb.XAdd(ctx, &redis.XAddArgs{Stream: w.streamEvents, Values: map[string]any{"data": `{"event":"click"}`}}).Val()
	_, err := w.rdb.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: w.group, Consumer: w.consumer, Streams: []string{w.streamEvents, ">"},
	}).Result()
	require.NoError(t, err)

	w.eventHeld = []heldRow{{ref: ackRef{stream: w.streamEvents, id: id}, data: "{truncated"}}
	require.NoError(t, w.flushEventBatch(ctx))
	assert.Empty(t, w.eventHeld)
	assert.Empty(t, mustPending(t, w, w.streamEvents))
	require.EqualValues(t, 1, w.rdb.XLen(ctx, w.deadEventsStream).Val())
	res, err := w.rdb.XRange(ctx, w.deadEventsStream, "-", "+").Result()
	require.NoError(t, err)
	require.Len(t, res, 1)
	assert.Equal(t, "retry_decode_failed", res[0].Values["reason"])
}

// Acceptance (DATA-053): two refs of the same source message (in one Send during a reclaim/reclaim race)
// commit revenue exactly once.
func TestCommitRevenue_DuplicateRefsCommitOnce(t *testing.T) {
	w, _ := testWorker(t)
	ref := ackRef{stream: w.streamPayments, id: "1-1", revKey: "2025-06-15|g1|e1|USD", rev: &revRow{revenue: 100}}
	w.commitRevenue([]ackRef{ref, {stream: w.streamPayments, id: "1-1", revKey: "2025-06-15|g1|e1|USD", rev: &revRow{revenue: 100}}})
	rv := w.revAgg["2025-06-15|g1|e1|USD"]
	require.NotNil(t, rv)
	assert.EqualValues(t, 100, rv.revenue)
}

// Acceptance (DATA-053): when a message leaves the stream via requeue, its in-memory held row must be discarded
// -- the stream's retry copy supersedes it, otherwise the record would be written twice (held row + retry copy row).
func TestRequeueDropsHeldRow(t *testing.T) {
	w, _ := testWorker(t)
	ctx := context.Background()
	id := data053Pending(t, w, data053PaymentPayload)
	w.holdEventData(w.streamPayments, id, data053PaymentPayload)

	good := &mockBatch{}
	getMockConn(t, w).batch = good
	w.clickBatchSize = 0
	w.paymentBatch = &mockBatch{sendErr: errors.New("clickhouse down")}
	w.paymentBatchRows = 1
	w.paymentAcks = []ackRef{{stream: w.streamPayments, id: id}}
	require.Error(t, w.flushPaymentBatch(ctx))
	require.Len(t, w.paymentHeld, 1)

	// Reprocessing the same message hits the undecodable-amount error branch -> requeue (atomic script copies
	// the retry copy and ACKs the source) -> the ledger and held row are forgotten together.
	bad := redis.XMessage{ID: id, Values: map[string]any{"data": []byte(`{"ts":"2025-06-15T10:30:00Z","game_id":"g1","env":"e1","status":"success","amount_cents":"NaN","order_id":"o1"}`)}}
	require.NoError(t, w.processMessage(ctx, w.streamPayments, bad))
	assert.Empty(t, w.paymentHeld, "the stream retry copy supersedes the held row")
	assert.Empty(t, mustPending(t, w, w.streamPayments))

	// Subsequent flushes do not replay the held row: the warehouse should only see the row processed from the retry copy.
	require.NoError(t, w.flushPaymentBatch(ctx))
	require.NoError(t, w.flushPaymentBatch(ctx))
	assert.Empty(t, good.rows, "no second copy of the requeued record")
}
