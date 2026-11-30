package worker

import (
	"context"
	"testing"

	redis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Acceptance (DATA-055): two consumer groups sharing the same stream each hold an independent checkpoint --
// older progress no longer overwrites newer progress (reproduction probe for the old ungrouped shared key), the old
// key is never written, and after a restart each group's floor is independent.
func TestGroupScopedCheckpoint_IsolationAndRestart(t *testing.T) {
	wA, mr := testWorker(t)
	ctx := context.Background()
	wB := testWorkerOn(t, mr)
	wB.group = "analytics-worker-b" // second consumer group, sharing the same stream and prefix

	id1 := seedEvent(t, wA, "u1")
	id2 := seedEvent(t, wA, "u2")
	wA.ensureGroups(ctx)
	wB.ensureGroups(ctx)
	readNew(t, wA, wA.streamEvents)
	readNew(t, wB, wB.streamEvents)

	// the two groups have different progress: A is at an older message, B has advanced to a newer one.
	wA.advanceCheckpoint(ctx, wA.streamEvents, id1)
	wB.advanceCheckpoint(ctx, wB.streamEvents, id2)

	// each group reads back its own progress without overwriting the other (old behavior: shared key, both were id2).
	assert.Equal(t, id1, wA.checkpointFor(ctx, wA.streamEvents), "group A keeps its own progress")
	assert.Equal(t, id2, wB.checkpointFor(ctx, wB.streamEvents), "group B keeps its own progress")
	assert.Equal(t, id1, wA.lastIDs[wA.streamEvents])
	assert.Equal(t, id2, wB.lastIDs[wB.streamEvents])

	// the old ungrouped key is never written.
	assert.False(t, mr.Exists("analytics:checkpoint:"+wA.streamEvents), "legacy key must never be written")
	// the new key shape includes the group name.
	assert.True(t, mr.Exists("analytics:checkpoint:"+wA.group+":"+wA.streamEvents))
	assert.True(t, mr.Exists("analytics:checkpoint:"+wB.group+":"+wB.streamEvents))

	// restart: each instance adopts only its own floor; an existing group's cursor is not rolled back.
	wA2 := testWorkerOn(t, mr)
	wA2.ensureGroups(ctx)
	wB2 := testWorkerOn(t, mr)
	wB2.group = "analytics-worker-b"
	wB2.ensureGroups(ctx)
	assert.Equal(t, id1, wA2.lastIDs[wA2.streamEvents], "restart A adopts its own floor")
	assert.Equal(t, id2, wB2.lastIDs[wB2.streamEvents], "restart B adopts its own floor")

	// A2's floor prevents write-back of stale values after id1: advancing to an older id1 is not persisted.
	wB2.advanceCheckpoint(ctx, wB2.streamEvents, id1)
	assert.Equal(t, id2, wB2.checkpointFor(ctx, wB2.streamEvents), "floor prevents regression")
}

// Acceptance (DATA-055 migration rule): the old ungrouped key is adopted read-only as adoptCheckpoint's monotonic
// floor; group creation reads only the new key (no other group's progress inherited); the old key is never written back.
func TestCheckpointLegacyKeyAdoptedAsMigrationFloor(t *testing.T) {
	w, mr := testWorker(t)
	ctx := context.Background()
	legacy := "analytics:checkpoint:" + w.streamEvents
	require.NoError(t, w.rdb.Set(ctx, legacy, "5-1", 0).Err())

	seedEvent(t, w, "u1")
	// group does not exist -> ensureGroups creates it at the declared start ("0") only, without inheriting the old key progress:
	// the seed message id (a real millisecond timestamp) is far greater than the legacy value "5-1"; if the group were created at 5-1,
	// ">" would not deliver it.
	w.ensureGroups(ctx)
	delivered, err := w.rdb.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: w.group, Consumer: w.consumer, Streams: []string{w.streamEvents, ">"},
	}).Result()
	require.NoError(t, err)
	require.Len(t, delivered, 1)
	require.Len(t, delivered[0].Messages, 1, "a fresh group starts at the declared position, not the legacy key")

	// the old key is adopted as the monotonic floor: advancing to an older id is not persisted and the old key is not written back.
	w.advanceCheckpoint(ctx, w.streamEvents, "4-1")
	assert.False(t, mr.Exists(w.checkpointKey(w.streamEvents)), "older id below the legacy floor is not persisted")
	assert.Equal(t, "5-1", w.rdb.Get(ctx, legacy).Val(), "legacy key is read-only")

	// once past the floor the new key is written; the old key is kept as-is.
	w.advanceCheckpoint(ctx, w.streamEvents, "6-1")
	assert.Equal(t, "6-1", w.checkpointFor(ctx, w.streamEvents))
	assert.Equal(t, "5-1", w.rdb.Get(ctx, legacy).Val())
}
