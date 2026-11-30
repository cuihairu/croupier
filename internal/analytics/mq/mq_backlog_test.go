package mq

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	redis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestBacklogQueue(t *testing.T) (*redisQueue, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	q, err := NewRedis("redis://"+mr.Addr(), "events", "payments", 1000, true)
	require.NoError(t, err)
	return q.(*redisQueue), mr
}

// DATA-047: split report -- retained is the physical length (XLEN); backlog = undelivered lag
// from group progress + delivered-but-not-ACKed.
func TestRedisQueueBacklogSplit(t *testing.T) {
	rq, _ := newTestBacklogQueue(t)
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		require.NoError(t, rq.PublishEvent(map[string]any{"i": i}))
	}
	// miniredis lag behavior is not faithful to real Redis; group readings are injected via the seam.
	rq.groupsFn = func(_ context.Context, stream string) ([]redis.XInfoGroup, error) {
		if stream == "events" {
			return []redis.XInfoGroup{{Name: "analytics-worker", Pending: 2, Lag: 1}}, nil
		}
		return nil, nil // payments: no consumer group yet
	}
	bl, err := rq.Backlog(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(5), bl.Events.Retained)
	require.NotNil(t, bl.Events.Undelivered)
	assert.Equal(t, int64(1), *bl.Events.Undelivered)
	require.NotNil(t, bl.Events.PendingAck)
	assert.Equal(t, int64(2), *bl.Events.PendingAck)

	// No-group branch: all retained is counted as undelivered, with nothing delivered-but-not-ACKed
	assert.Equal(t, int64(0), bl.Payments.Retained)
	require.NotNil(t, bl.Payments.Undelivered)
	assert.Equal(t, int64(0), *bl.Payments.Undelivered)
	require.NotNil(t, bl.Payments.PendingAck)
	assert.Equal(t, int64(0), *bl.Payments.PendingAck)
}

// Acceptance: after all entries in a stream are consumed and ACKed, backlog falls even when the physical length is unchanged
// (the trim policy keeps consumed entries; XLEN does not represent backlog).
func TestRedisQueueBacklogFallsAfterFullConsume(t *testing.T) {
	rq, _ := newTestBacklogQueue(t)
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		require.NoError(t, rq.PublishEvent(map[string]any{"i": i}))
	}
	// Real Redis semantics: after all entries are delivered and ACKed, lag/pending drop to zero, XLEN stays at 5.
	rq.groupsFn = func(context.Context, string) ([]redis.XInfoGroup, error) {
		return []redis.XInfoGroup{{Name: "analytics-worker", Pending: 0, Lag: 0}}, nil
	}
	bl, err := rq.Backlog(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(5), bl.Events.Retained) // physical length unchanged
	require.NotNil(t, bl.Events.Undelivered)
	assert.Equal(t, int64(0), *bl.Events.Undelivered) // backlog falls to 0
	require.NotNil(t, bl.Events.PendingAck)
	assert.Equal(t, int64(0), *bl.Events.PendingAck)
}

func TestRedisQueueBacklogUnknowns(t *testing.T) {
	rq, _ := newTestBacklogQueue(t)
	ctx := context.Background()
	require.NoError(t, rq.PublishEvent(map[string]any{"i": 1}))

	// lag = -1 (Redis < 7 cannot determine) -> undelivered unknown, not-ACKed still valid
	rq.groupsFn = func(context.Context, string) ([]redis.XInfoGroup, error) {
		return []redis.XInfoGroup{{Name: "analytics-worker", Pending: 3, Lag: -1}}, nil
	}
	bl, err := rq.Backlog(ctx)
	require.NoError(t, err)
	assert.Nil(t, bl.Events.Undelivered)
	require.NotNil(t, bl.Events.PendingAck)
	assert.Equal(t, int64(3), *bl.Events.PendingAck)

	// group info read fails -> split readings unknown, retained still valid
	rq.groupsFn = func(context.Context, string) ([]redis.XInfoGroup, error) {
		return nil, context.DeadlineExceeded
	}
	bl, err = rq.Backlog(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(1), bl.Events.Retained)
	assert.Nil(t, bl.Events.Undelivered)
	assert.Nil(t, bl.Events.PendingAck)
}

func TestRedisQueueBacklogXLenFailure(t *testing.T) {
	rq, mr := newTestBacklogQueue(t)
	rq.groupsFn = func(context.Context, string) ([]redis.XInfoGroup, error) { return nil, nil }
	require.NoError(t, rq.cli.Close())
	mr.Close()
	_, err := rq.Backlog(context.Background())
	assert.Error(t, err)
}

// The noop zeros are real readings (nothing was ever enqueued), not placeholders (DATA-047).
func TestNoopBacklogTrueZeros(t *testing.T) {
	bl, err := NewNoop().Backlog(context.Background())
	require.NoError(t, err)
	for _, sb := range []StreamBacklog{bl.Events, bl.Payments} {
		assert.Equal(t, int64(0), sb.Retained)
		require.NotNil(t, sb.Undelivered)
		assert.Equal(t, int64(0), *sb.Undelivered)
		require.NotNil(t, sb.PendingAck)
		assert.Equal(t, int64(0), *sb.PendingAck)
	}
}
