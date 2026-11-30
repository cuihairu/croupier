package worker

import (
	"context"
	"errors"
	"strings"
	"testing"

	redis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// appendFailBatch fails Append so processMessage takes the real requeue
// branch (DATA-051): the mutated retry payload is XAdd'ed back to the source
// stream exactly as production would, and the test reads those bytes back.
type appendFailBatch struct {
	mockBatch
}

func (b *appendFailBatch) Append(v ...any) error { return errors.New("append boom") }

// Acceptance (DATA-051): when the same message fails ACK after Send (raw-byte redelivery), is reclaimed on restart
// (PEL redelivery), or is requeued (byte string differs after retry_count is written back), a logical event without an
// upstream event_id still derives the same event ID, so ClickHouse natural keys deduplicate it.
func TestProcessMessage_StableEventIDAcrossRedeliveryAndRequeue(t *testing.T) {
	w, _ := testWorker(t)
	ctx := context.Background()

	original := `{"game_id":"g","env":"prod","ts":"2026-11-26T03:02:55Z","event":"login",` +
		`"user_id":"u1","session_id":"s1","props":{"b":9007199254740993,"a":"x"}}`
	msg := redis.XMessage{ID: "1-1", Values: map[string]any{"data": original}}

	// Baseline: first processing of the original bytes (simulates redelivery starting points after an un-ACKed first write).
	w.eventBatch = &mockBatch{}
	require.NoError(t, w.processMessage(ctx, w.streamEvents, msg))
	base := rowEventID(t, w, 0)
	require.True(t, isUUID(base))

	// First real redelivery: Append fails -> processMessage takes the requeue branch and writes back to the source stream.
	w.eventBatch = &appendFailBatch{}
	require.NoError(t, w.processMessage(ctx, w.streamEvents, msg), "requeue path must ACK after a successful XAdd")

	res, err := w.rdb.XRange(ctx, w.streamEvents, "-", "+").Result()
	require.NoError(t, err)
	require.Len(t, res, 1, "the requeue XAdd is the stream's only entry (synthetic original was never enqueued)")
	requeued1 := redis.XMessage{ID: res[0].ID, Values: res[0].Values}
	data1 := string(fmtAny(requeued1.Values["data"]))
	require.NotEqual(t, original, data1, "requeue must actually mutate the wire bytes (retry_count)")
	require.Contains(t, data1, `"retry_count":1`)

	// Reprocessing the redelivered bytes: same logical event -> same event ID.
	w.eventBatch = &mockBatch{}
	require.NoError(t, w.processMessage(ctx, w.streamEvents, requeued1))
	assert.Equal(t, base, rowEventID(t, w, 0), "requeued (retry-mutated) payload must keep the derived event id")

	// Second redelivery (retry_count=2) still converges to the same ID -- stable across persistent retries.
	w.eventBatch = &appendFailBatch{}
	require.NoError(t, w.processMessage(ctx, w.streamEvents, requeued1))
	res, err = w.rdb.XRange(ctx, w.streamEvents, "-", "+").Result()
	require.NoError(t, err)
	require.Len(t, res, 2, "two requeued entries")
	requeued2 := redis.XMessage{ID: res[1].ID, Values: res[1].Values}
	data2 := string(fmtAny(requeued2.Values["data"]))
	require.Contains(t, data2, `"retry_count":2`)

	w.eventBatch = &mockBatch{}
	require.NoError(t, w.processMessage(ctx, w.streamEvents, requeued2))
	assert.Equal(t, base, rowEventID(t, w, 0), "id stays stable across repeated requeues")

	// Raw-byte redelivery (ACK failure after Send / PEL redelivery after restart) -> same ID.
	w.eventBatch = &mockBatch{}
	require.NoError(t, w.processMessage(ctx, w.streamEvents, msg))
	assert.Equal(t, base, rowEventID(t, w, 0), "raw redelivery of the original bytes must keep the derived event id")

	// Different logical events must not share the ID (redelivery convergence is not indiscriminate merging).
	other := strings.Replace(original, `"user_id":"u1"`, `"user_id":"u2"`, 1)
	w.eventBatch = &mockBatch{}
	require.NoError(t, w.processMessage(ctx, w.streamEvents, redis.XMessage{ID: "1-2", Values: map[string]any{"data": other}}))
	assert.NotEqual(t, base, rowEventID(t, w, 0), "a different logical event must derive a different id")
}
