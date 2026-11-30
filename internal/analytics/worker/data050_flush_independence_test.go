package worker

import (
	"context"
	"errors"
	"testing"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Acceptance (DATA-050): when event Send keeps failing while payments can still be written, flushBatches
// still advances the payment stream -- payment stored, ref ACKed, revenue credited, checkpoint advanced; the event
// batch is discarded, its messages stay pending for reclaim redelivery; both streams' failures are reported separately in the returned error.
func TestFlushBatches_IndependentStreamProgress(t *testing.T) {
	w, _ := testWorker(t)
	ctx := context.Background()
	require.NoError(t, w.rdb.XGroupCreateMkStream(ctx, w.streamEvents, w.group, "$").Err())
	require.NoError(t, w.rdb.XGroupCreateMkStream(ctx, w.streamPayments, w.group, "$").Err())

	// each claims one message into the PEL (deferred-ack semantics observable).
	evID := w.rdb.XAdd(ctx, &redis.XAddArgs{
		Stream: w.streamEvents, Values: map[string]any{"data": `{"event":"x"}`},
	}).Val()
	payID := w.rdb.XAdd(ctx, &redis.XAddArgs{
		Stream: w.streamPayments, Values: map[string]any{"data": `{}`},
	}).Val()
	evRes, err := w.rdb.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: w.group, Consumer: w.consumer, Streams: []string{w.streamEvents, ">"},
	}).Result()
	require.NoError(t, err)
	require.Len(t, evRes[0].Messages, 1)
	payRes, err := w.rdb.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: w.group, Consumer: w.consumer, Streams: []string{w.streamPayments, ">"},
	}).Result()
	require.NoError(t, err)
	require.Len(t, payRes[0].Messages, 1)

	require.NoError(t, w.appendEventRow(ctx, evID, "ts", "g1", "prod"))
	// the payment row carries a revenue delta (args[0..2,5,7]: ts/game/env/amount/status).
	require.NoError(t, w.appendPaymentRow(ctx, payID,
		"2025-06-15T10:30:00Z", "g1", "prod", "u1", "o1", uint64(100), "USD", "success",
		"chan", "ios", "CN", "region", "city", "p1", "reason"))

	// event Send keeps failing: swap in a failing batch (eventAcks references remain).
	w.eventBatch = &mockBatch{sendErr: errors.New("events send boom")}

	flushErr := w.flushBatches(ctx)
	require.Error(t, flushErr)
	assert.Contains(t, flushErr.Error(), "events send boom", "event failure must be reported")

	// the payment stream is unaffected: batch stored, ref ACKed, revenue credited, checkpoint advanced.
	payPending, err := w.rdb.XPendingExt(ctx, &redis.XPendingExtArgs{
		Stream: w.streamPayments, Group: w.group, Start: "-", End: "+", Count: 100,
	}).Result()
	require.NoError(t, err)
	assert.Empty(t, payPending, "payments must still be ACKed despite the event Send failure")
	n, err := w.rdb.Exists(ctx, w.checkpointKey(w.streamPayments)).Result()
	require.NoError(t, err)
	assert.Equal(t, int64(1), n, "payment checkpoint must advance")
	assert.Len(t, w.revAgg, 1, "payment revenue delta must be committed")

	// the event stream keeps the scene: messages stay pending (batch discarded, reclaim path redelivers).
	evPending, err := w.rdb.XPendingExt(ctx, &redis.XPendingExtArgs{
		Stream: w.streamEvents, Group: w.group, Start: "-", End: "+", Count: 100,
	}).Result()
	require.NoError(t, err)
	assert.Len(t, evPending, 1, "event messages must stay pending for reclaim")
}

// both streams fail at once: both failures are reported separately in the combined error.
func TestFlushBatches_ReportsBothFailures(t *testing.T) {
	w, _ := testWorker(t)
	ctx := context.Background()
	w.eventBatch = &mockBatch{sendErr: errors.New("events send boom")}
	w.eventBatchRows = 1
	w.paymentBatch = &mockBatch{sendErr: errors.New("payments send boom")}
	w.paymentBatchRows = 1

	err := w.flushBatches(ctx)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "events send boom")
	assert.Contains(t, err.Error(), "payments send boom", "both stream failures must be reported separately")
}
