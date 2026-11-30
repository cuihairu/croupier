package worker

import (
	"context"
	"errors"
	"sync"
	"testing"

	redis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mustPending(t *testing.T, w *Worker, stream string) []redis.XPendingExt {
	t.Helper()
	pe, err := w.rdb.XPendingExt(ctxBackground(), &redis.XPendingExtArgs{
		Stream: stream, Group: w.group, Start: "-", End: "+", Count: 100,
	}).Result()
	require.NoError(t, err)
	return pe
}

func ctxBackground() context.Context { return context.Background() }

// Acceptance (DATA-052): when the target stream write succeeds but the source ACK fails (or the client times out with an unknown outcome),
// reprocessing the same source message does not duplicate the dead letter -- after the atomic script drops the marker, replay only backfills the ACK.
func TestSendToDeadLetter_IdempotentAcrossReprocessing(t *testing.T) {
	w, mr := testWorker(t)
	ctx := context.Background()
	msg := redis.XMessage{ID: "7-1", Values: map[string]any{"data": "not-json", "retry_count": "2"}}

	// first transfer: 1 dead letter, marker established.
	require.NoError(t, w.sendToDeadLetter(ctx, w.streamEvents, msg, "invalid_json", "boom"))
	require.EqualValues(t, 1, w.rdb.XLen(ctx, w.deadEventsStream).Val())
	require.True(t, mr.Exists("analytics:transfer:dead:"+w.streamEvents+":7-1"))

	// process the same source message again (simulating reclaim redelivery after a lost ACK): no duplicated dead letter.
	require.NoError(t, w.sendToDeadLetter(ctx, w.streamEvents, msg, "invalid_json", "boom"))
	assert.EqualValues(t, 1, w.rdb.XLen(ctx, w.deadEventsStream).Val(), "reprocessing must not duplicate the dead letter")

	// a second worker instance (sharing Redis) converges the same way.
	w2 := testWorkerOn(t, mr)
	require.NoError(t, w2.sendToDeadLetter(ctx, w.streamEvents, msg, "invalid_json", "boom"))
	assert.EqualValues(t, 1, w.rdb.XLen(ctx, w.deadEventsStream).Val())
}

// Acceptance (DATA-052): the requeue copy and source ACK are both in an atomic script -- after a Send failure and
// requeue, redelivering the same source message again does not duplicate the retry copy and does not inflate the retry count.
func TestProcessMessage_RequeueIdempotentAcrossReprocessing(t *testing.T) {
	w, _ := testWorker(t)
	ctx := context.Background()
	require.NoError(t, w.rdb.XGroupCreateMkStream(ctx, w.streamEvents, w.group, "$").Err())

	id := w.rdb.XAdd(ctx, &redis.XAddArgs{Stream: w.streamEvents, Values: map[string]any{
		"data": `{"event":"click","game_id":"g1","env":"prod","user_id":"u1","ts":"2025-06-15T10:00:00Z"}`,
	}}).Val()
	claimed, err := w.rdb.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: w.group, Consumer: w.consumer, Streams: []string{w.streamEvents, ">"},
	}).Result()
	require.NoError(t, err)
	msg := claimed[0].Messages[0]
	require.Equal(t, id, msg.ID)

	// first requeue: batch Send fails -> the real requeue branch runs.
	w.clickBatchSize = 1
	w.eventBatch = &mockBatch{sendErr: errors.New("send boom")}
	require.NoError(t, w.processMessage(ctx, w.streamEvents, msg))
	require.EqualValues(t, 2, w.rdb.XLen(ctx, w.streamEvents).Val(), "original + one retry copy")
	require.Empty(t, mustPending(t, w, w.streamEvents), "original must be ACKed by the script")

	// the same source message redelivered again (ACK-loss redelivery form): no duplicated retry copy.
	w.eventBatch = &mockBatch{sendErr: errors.New("send boom")}
	require.NoError(t, w.processMessage(ctx, w.streamEvents, msg))
	assert.EqualValues(t, 2, w.rdb.XLen(ctx, w.streamEvents).Val(), "reprocessing must not duplicate the retry copy")

	// the sole copy has payload retry_count=1: the skip path did not inflate the count.
	copyMsg, err := w.rdb.XRange(ctx, w.streamEvents, id, "+").Result()
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(copyMsg), 2)
	last := copyMsg[len(copyMsg)-1]
	assert.Contains(t, fmtAny(last.Values["data"]), `"retry_count":1`)
}

// concurrent transfers from multiple workers: the Redis single-threaded script registry serializes them, landing exactly one dead letter.
func TestTransfer_ConcurrentWorkersLandSingleCopy(t *testing.T) {
	w, mr := testWorker(t)
	ctx := context.Background()
	w2 := testWorkerOn(t, mr)

	msg := redis.XMessage{ID: "9-3", Values: map[string]any{"data": "not-json"}}
	require.NoError(t, w.rdb.XGroupCreateMkStream(ctx, w.streamEvents, w.group, "$").Err())
	var wg sync.WaitGroup
	clients := []*Worker{w, w2, w, w2}
	for _, cw := range clients {
		wg.Add(1)
		go func(cw *Worker) {
			defer wg.Done()
			_ = cw.sendToDeadLetter(ctx, w.streamEvents, msg, "invalid_json", "boom")
		}(cw)
	}
	wg.Wait()
	assert.EqualValues(t, 1, w.rdb.XLen(ctx, w.deadEventsStream).Val(), "concurrent transfers must land a single dead letter")
	assert.Empty(t, mustPending(t, w, w.streamEvents))
}

// target write failure (XADD WRONGTYPE aborts the script): no marker, no ACK -- the source message can continue
// to be reclaimed and the next redelivery retries the transfer (target not written -> source not lost).
func TestSendToDeadLetter_FailedTargetWriteLeavesNoMarkerAndNoAck(t *testing.T) {
	w, mr := testWorker(t)
	ctx := context.Background()
	require.NoError(t, w.rdb.XGroupCreateMkStream(ctx, w.streamEvents, w.group, "$").Err())
	id := w.rdb.XAdd(ctx, &redis.XAddArgs{Stream: w.streamEvents, Values: map[string]any{
		"data": `{"event":"click"}`,
	}}).Val()
	claimed, err := w.rdb.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: w.group, Consumer: w.consumer, Streams: []string{w.streamEvents, ">"},
	}).Result()
	require.NoError(t, err)
	msg := claimed[0].Messages[0]
	require.Equal(t, id, msg.ID)

	// the dead-letter stream key is occupied as a string -> the script aborts with WRONGTYPE at XADD.
	require.NoError(t, w.rdb.Set(ctx, w.deadEventsStream, "occupied", 0).Err())
	injectErr := w.sendToDeadLetter(ctx, w.streamEvents, msg, "invalid_json", "boom")
	require.Error(t, injectErr)

	assert.False(t, mr.Exists("analytics:transfer:dead:"+w.streamEvents+":"+msg.ID), "aborted script must not leave a marker")
	assert.Len(t, mustPending(t, w, w.streamEvents), 1, "message must stay pending for reclaim retry")
}
