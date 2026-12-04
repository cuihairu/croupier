package worker

import (
	"context"
	"testing"

	redis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// data004Pending is data053Pending tolerating an already-created group, so a
// test can deliver several payments in sequence.
func data004Pending(t *testing.T, w *Worker, payload string) string {
	t.Helper()
	ctx := ctxBackground()
	if err := w.rdb.XGroupCreateMkStream(ctx, w.streamPayments, w.group, "$").Err(); err != nil {
		require.ErrorContains(t, err, "BUSYGROUP")
	}
	id := w.rdb.XAdd(ctx, &redis.XAddArgs{Stream: w.streamPayments, Values: map[string]any{"data": payload}}).Val()
	_, err := w.rdb.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: w.group, Consumer: w.consumer, Streams: []string{w.streamPayments, ">"},
	}).Result()
	require.NoError(t, err)
	return id
}

func redisMsg(id, payload string) redis.XMessage {
	return redis.XMessage{ID: id, Values: map[string]any{"data": []byte(payload)}}
}

// ---------------------------------------------------------------------------
// Acceptance (DATA-004): raw amounts of different currencies are never added
// together. Currency is part of the aggregate key end to end — the in-memory
// accumulator, the daily_revenue row layout, and the durable recovery state —
// so two currencies on the same day land as two rows, never one sum.
// ---------------------------------------------------------------------------

const data004USDPayload = `{"ts":"2025-06-15T10:30:00Z","game_id":"g1","env":"e1","status":"success","amount_cents":100,"order_id":"o1","currency":"USD"}`

const data004EURPayload = `{"ts":"2025-06-15T11:00:00Z","game_id":"g1","env":"e1","status":"success","amount_cents":200,"order_id":"o2","currency":"EUR"}`

// data004FinalByCurrency returns the FINAL view of daily_revenue: the row per
// (day, game, env, currency) with the greatest version.
func data004FinalByCurrency(conn *revRecordingConn) map[string]float64 {
	by := map[string]float64{}
	ver := map[string]uint64{}
	for _, r := range conn.rowsFor("daily_revenue") {
		currency, _ := r.vals[3].(string)
		rev := float64(r.vals[4].(uint64))
		v, _ := r.vals[7].(uint64)
		if _, seen := ver[currency]; !seen || v >= ver[currency] {
			by[currency], ver[currency] = rev, v
		}
	}
	return by
}

// Same day/game/env, two currencies: both survive into ClickHouse as separate
// daily_revenue rows. The old three-segment key would have folded 100 and 200
// into a single 300 row.
func TestRevenueAgg_SplitsDailyRevenueByCurrency(t *testing.T) {
	w, _ := testWorker(t)
	ctx := context.Background()
	ch := &revRecordingConn{}
	w.ch = ch
	w.clickBatchSize = 0

	for _, payload := range []string{data004USDPayload, data004EURPayload} {
		id := data004Pending(t, w, payload)
		msg := redisMsg(id, payload)
		require.NoError(t, w.processMessage(ctx, w.streamPayments, msg))
		require.NoError(t, w.flushPaymentBatch(ctx))
	}
	require.NoError(t, w.flush(ctx))

	require.Len(t, w.revAgg, 0, "both totals flushed")
	by := data004FinalByCurrency(ch)
	require.Len(t, by, 2, "USD and EUR stay two rows")
	assert.EqualValues(t, 100, by["USD"])
	assert.EqualValues(t, 200, by["EUR"])
}

// A payment with no declared currency keeps its own bucket: the empty string
// is a fourth segment of its own and never merges with a real currency.
func TestRevenueAgg_UndisclosedCurrencyStaysItsOwnBucket(t *testing.T) {
	w, _ := testWorker(t)
	ctx := context.Background()
	ch := &revRecordingConn{}
	w.ch = ch
	w.clickBatchSize = 0

	undisclosed := `{"ts":"2025-06-15T10:30:00Z","game_id":"g1","env":"e1","status":"success","amount_cents":70,"order_id":"o3"}`
	id := data004Pending(t, w, data004USDPayload)
	require.NoError(t, w.processMessage(ctx, w.streamPayments, redisMsg(id, data004USDPayload)))
	id2 := data004Pending(t, w, undisclosed)
	require.NoError(t, w.processMessage(ctx, w.streamPayments, redisMsg(id2, undisclosed)))
	require.NoError(t, w.flushPaymentBatch(ctx))
	require.NoError(t, w.flush(ctx))

	by := data004FinalByCurrency(ch)
	require.Len(t, by, 2)
	assert.EqualValues(t, 100, by["USD"])
	assert.EqualValues(t, 70, by[""], "the undisclosed bucket is not folded into USD")
}

// Unit: the delta parser keys by currency and rejects a non-string currency
// column (a payload that slipped past schema validation must not silently
// become the zero bucket).
func TestRevenueDeltaFromPaymentArgs_KeysByCurrency(t *testing.T) {
	args := []any{"2025-06-15T10:30:00Z", "g1", "e1", "u1", "o1", uint64(100), "USD", "success", "channel", "ios", "US", "CA", "", "p1", ""}
	key, delta, ok := revenueDeltaFromPaymentArgs(args)
	require.True(t, ok)
	assert.Equal(t, "2025-06-15|g1|e1|USD", key)
	assert.EqualValues(t, 100, delta.revenue)

	// Same day/game/env but EUR: a different key, so commitRevenue can never
	// add the two amounts together.
	args[6] = "EUR"
	eurKey, _, ok := revenueDeltaFromPaymentArgs(args)
	require.True(t, ok)
	assert.NotEqual(t, key, eurKey)

	// An undeclared currency is still a valid (empty-string) bucket.
	args[6] = ""
	emptyKey, _, ok := revenueDeltaFromPaymentArgs(args)
	require.True(t, ok)
	assert.Equal(t, "2025-06-15|g1|e1|", emptyKey)

	// A non-string currency column is rejected, not coerced.
	args[6] = 42
	_, _, ok = revenueDeltaFromPaymentArgs(args)
	assert.False(t, ok, "non-string currency must dead-letter, not join a bucket")
}

// Recovery upgrade window: a legacy three-segment revKey holds a
// cross-currency sum the new row layout cannot represent. Restart drops the
// marker and its progress fields (the 012 migration rebuilt history per
// currency) instead of restoring the stale combined total; a currency-scoped
// key still restores.
func TestRevenueRecovery_LegacyCrossCurrencyKeyDroppedOnRestart(t *testing.T) {
	w, mr := testWorker(t)
	ctx := context.Background()

	legacy := "2025-06-15|g1|e1"
	require.NoError(t, w.rdb.HSet(ctx, w.revProgressSet,
		revProgressKey(legacy, "rev"), "300",
		revProgressKey(legacy, "ver"), "7",
	).Err())
	require.NoError(t, w.rdb.SAdd(ctx, w.aggDirtySet, aggDirtyRevenuePrefix+legacy).Err())

	current := "2025-06-15|g1|e1|USD"
	require.NoError(t, w.rdb.HSet(ctx, w.revProgressSet,
		revProgressKey(current, "rev"), "100",
		revProgressKey(current, "ver"), "8",
	).Err())
	require.NoError(t, w.rdb.SAdd(ctx, w.aggDirtySet, aggDirtyRevenuePrefix+current).Err())

	w2 := testWorkerOn(t, mr)
	w2.ensureGroups(ctx)

	assert.Nil(t, w2.revAgg[legacy], "the legacy cross-currency total is not restored")
	h, err := w2.rdb.HGetAll(ctx, w2.revProgressSet).Result()
	require.NoError(t, err)
	assert.Empty(t, h[revProgressKey(legacy, "rev")], "its progress fields are dropped too")

	rv := w2.revAgg[current]
	require.NotNil(t, rv, "the currency-scoped total still restores")
	assert.EqualValues(t, 100, rv.revenue)

	members, err := w2.rdb.SMembers(ctx, w2.aggDirtySet).Result()
	require.NoError(t, err)
	assert.NotContains(t, members, aggDirtyRevenuePrefix+legacy, "the stale marker is dropped")
	assert.Contains(t, members, aggDirtyRevenuePrefix+current)
}

// The durable progress key for a currency-scoped revKey round-trips: two
// currencies advance separate progress fields on the same day.
func TestRevenueRecovery_ProgressIsPerCurrency(t *testing.T) {
	w, _ := testWorker(t)
	ctx := context.Background()
	ch := &revRecordingConn{}
	w.ch = ch
	w.clickBatchSize = 0

	for _, payload := range []string{data004USDPayload, data004EURPayload} {
		id := data004Pending(t, w, payload)
		require.NoError(t, w.processMessage(ctx, w.streamPayments, redisMsg(id, payload)))
		require.NoError(t, w.flushPaymentBatch(ctx))
	}

	h, err := w.rdb.HGetAll(ctx, w.revProgressSet).Result()
	require.NoError(t, err)
	assert.Equal(t, "100", h[revProgressKey("2025-06-15|g1|e1|USD", "rev")])
	assert.Equal(t, "200", h[revProgressKey("2025-06-15|g1|e1|EUR", "rev")])
	assert.Zero(t, h[revProgressKey("2025-06-15|g1|e1", "rev")], "no legacy shared field is written")

	// And the owed flush writes both currencies back with their own totals.
	require.NoError(t, w.flush(ctx))
	by := data004FinalByCurrency(ch)
	assert.EqualValues(t, 100, by["USD"])
	assert.EqualValues(t, 200, by["EUR"])
}
