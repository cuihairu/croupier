package mq

import (
	"context"
	"errors"
	"testing"

	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newTrimQueue builds a miniredis-backed queue with a small cap. miniredis's
// XPENDING/XTRIM MINID/XINFO GROUPS are faithful (unlike its lag), so the
// DATA-048 retention assertions run real flows without seams.
func newTrimQueue(t *testing.T, maxLen int64, approx bool) (*redisQueue, context.Context) {
	t.Helper()
	mr := miniredis.RunT(t)
	q, err := NewRedis("redis://"+mr.Addr(), "events", "payments", maxLen, approx)
	require.NoError(t, err)
	_ = mr
	return q.(*redisQueue), context.Background()
}

func publishN(t *testing.T, q *redisQueue, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		require.NoError(t, q.PublishEvent(map[string]any{"i": i}))
	}
}

// Acceptance: with the worker down (no group), all events are retained when the backlog exceeds the old cap;
// after recovery (group created for consumption) all are replayable — the old blind XADD MaxLen trim would evict them.
func TestXAddKeepsUndeliveredAboveCap(t *testing.T) {
	q, ctx := newTrimQueue(t, 10, true)
	publishN(t, q, 25)
	retained, err := q.cli.XLen(ctx, "events").Result()
	require.NoError(t, err)
	assert.Equal(t, int64(25), retained, "undelivered entries must survive the cap")

	// Recovery: worker creates the group on first start (DATA-023, from stream head), all events replayable.
	require.NoError(t, q.cli.XGroupCreate(ctx, "events", "analytics-worker", "0").Err())
	msgs, err := q.cli.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: "analytics-worker", Consumer: "c", Streams: []string{"events", ">"},
	}).Result()
	require.NoError(t, err)
	assert.Len(t, msgs[0].Messages, 25, "every event published during the outage must be replayable")
}

// Acceptance: delivered-but-unACKed events remain replayable after trimming — the trim boundary only falls on
// the "delivered and ACKed" prefix; PEL entries and the undelivered entries after them are all retained.
func TestXAddTrimsOnlyFullyConsumedPrefix(t *testing.T) {
	q, ctx := newTrimQueue(t, 10, true)
	publishN(t, q, 25)
	require.NoError(t, q.cli.XGroupCreate(ctx, "events", "analytics-worker", "0").Err())
	msgs, err := q.cli.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: "analytics-worker", Consumer: "c", Streams: []string{"events", ">"},
	}).Result()
	require.NoError(t, err)
	require.Len(t, msgs[0].Messages, 25)
	var acked []string
	for i := 0; i < 15; i++ {
		acked = append(acked, msgs[0].Messages[i].ID)
	}
	require.NoError(t, q.cli.XAck(ctx, "events", "analytics-worker", acked...).Err())

	// Publish more to exceed the cap and trigger cleanup; the oldest pending entry and later undelivered entries must survive.
	publishN(t, q, 5)
	retained, err := q.cli.XLen(ctx, "events").Result()
	require.NoError(t, err)
	assert.Equal(t, int64(15), retained, "only the delivered-and-ACKed prefix (15) is removed")

	first, err := q.cli.XRange(ctx, "events", "-", "+").Result()
	require.NoError(t, err)
	require.NotEmpty(t, first)
	assert.Equal(t, msgs[0].Messages[15].ID, first[0].ID, "the oldest pending entry must survive at the stream head")

	pe, err := q.cli.XPendingExt(ctx, &redis.XPendingExtArgs{
		Stream: "events", Group: "analytics-worker", Start: "-", End: "+", Count: 100,
	}).Result()
	require.NoError(t, err)
	assert.Len(t, pe, 10, "un-ACKed entries must all be replayable after trimming")
}

// After everything is consumed and ACKed, trimming advances past last-delivered; below the cap no read is triggered.
func TestXAddTrimsFullyConsumedAndSkipsBelowCap(t *testing.T) {
	q, ctx := newTrimQueue(t, 10, true)
	publishN(t, q, 25)
	require.NoError(t, q.cli.XGroupCreate(ctx, "events", "analytics-worker", "0").Err())
	// Read all in one call: miniredis blocks XREADGROUP ">" on a drained stream waiting for new entries
	// (real Redis returns nil immediately without BLOCK), so a read-until-empty loop hangs in tests.
	msgs, err := q.cli.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: "analytics-worker", Consumer: "c", Streams: []string{"events", ">"},
	}).Result()
	require.NoError(t, err)
	require.Len(t, msgs[0].Messages, 25)
	var ids []string
	for _, m := range msgs[0].Messages {
		ids = append(ids, m.ID)
	}
	require.NoError(t, q.cli.XAck(ctx, "events", "analytics-worker", ids...).Err())
	publishN(t, q, 3)
	retained, err := q.cli.XLen(ctx, "events").Result()
	require.NoError(t, err)
	assert.Equal(t, int64(3), retained, "fully consumed prefix trims up to last-delivered+1")

	// Below the cap: no progress read is triggered, retention unchanged.
	publishN(t, q, 2)
	retained, err = q.cli.XLen(ctx, "events").Result()
	require.NoError(t, err)
	assert.Equal(t, int64(5), retained)
}

// Failed progress read = unknown = no trim (fail-safe); the exact-strategy branch also trims only the consumed prefix.
func TestXAddNoTrimWhenProgressUnknownAndExactStrategy(t *testing.T) {
	q, ctx := newTrimQueue(t, 10, false)
	publishN(t, q, 25)
	q.groupsFn = func(context.Context, string) ([]redis.XInfoGroup, error) {
		return nil, errors.New("groups unavailable")
	}
	publishN(t, q, 5)
	retained, err := q.cli.XLen(ctx, "events").Result()
	require.NoError(t, err)
	assert.Equal(t, int64(30), retained, "unknown progress must retain everything (fail-safe)")

	// Reading restored with the exact strategy: again only the consumed prefix is trimmed.
	require.NoError(t, q.cli.XGroupCreate(ctx, "events", "analytics-worker", "0").Err())
	msgs, err := q.cli.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: "analytics-worker", Consumer: "c", Streams: []string{"events", ">"},
	}).Result()
	require.NoError(t, err)
	var ids []string
	for _, m := range msgs[0].Messages {
		ids = append(ids, m.ID)
	}
	require.NoError(t, q.cli.XAck(ctx, "events", "analytics-worker", ids...).Err())
	q.groupsFn = defaultGroupsFn(q.cli)
	publishN(t, q, 1)
	retained, err = q.cli.XLen(ctx, "events").Result()
	require.NoError(t, err)
	assert.Equal(t, int64(1), retained, "exact strategy also trims only the consumed prefix")
}

// ID ordering comparator: across milliseconds and differing sequence numbers within one millisecond.
func TestStreamIDBefore(t *testing.T) {
	assert.True(t, streamIDBefore("1-0", "2-0"))
	assert.True(t, streamIDBefore("2-1", "2-2"))
	assert.False(t, streamIDBefore("2-0", "1-0"))
	assert.False(t, streamIDBefore("2-2", "2-2"))
	assert.False(t, streamIDBefore("bad", "3-0"), "unparseable compares as not-before (fail-safe)")
}
