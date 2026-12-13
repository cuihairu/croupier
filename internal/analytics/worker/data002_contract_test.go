package worker

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// DATA-002 (D1/D9): events with an empty user_id never enter DAU/online HLLs
// and are counted under the scope's data-health counter instead.
func TestDATA002_MissingUserIDExcludedAndCounted(t *testing.T) {
	w, _ := testWorker(t)
	ctx := context.Background()
	ts := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)

	w.touchAgg(ctx, map[string]any{
		"ts": ts.Format(time.RFC3339), "game_id": "g1", "env": "prod",
		"event": "login", "user_id": "  ",
	})
	w.touchAgg(ctx, map[string]any{
		"ts": ts.Format(time.RFC3339), "game_id": "g1", "env": "prod",
		"event": "heartbeat", "user_id": "",
	})
	w.touchAgg(ctx, map[string]any{
		"ts": ts.Format(time.RFC3339), "game_id": "g1", "env": "prod",
		"event": "level_up", "user_id": "u1",
	})

	assert.EqualValues(t, 1, w.rdb.PFCount(ctx, "hll:dau:g1:prod:2026-06-15").Val())
	assert.Equal(t, "2", w.rdb.HGet(ctx, "analytics:health:missing_user_id:g1:prod", "count").Val())
	assert.Empty(t, w.touchedMinutes, "heartbeat without user_id must not touch online buckets")
}

// DATA-002 (D2): any allowlisted player event drives DAU; system events do not.
func TestDATA002_PlayerEventAllowlistDrivesDAU(t *testing.T) {
	w, _ := testWorker(t)
	ctx := context.Background()
	ts := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)

	for _, evt := range []string{"user.login", "stage_complete", "server_heartbeat", "config_sync"} {
		w.touchAgg(ctx, map[string]any{
			"ts": ts.Format(time.RFC3339), "game_id": "g1", "env": "prod",
			"event": evt, "user_id": "u-" + evt,
		})
	}
	assert.EqualValues(t, 2, w.rdb.PFCount(ctx, "hll:dau:g1:prod:2026-06-15").Val(),
		"user.login + stage_complete count; server_heartbeat + config_sync excluded")
}

// DATA-002 (D3/A4): new_users counts the first-ever active day even without a
// register event, and never recounts the same user on a later day.
func TestDATA002_FirstSeenWatermarkCountsNewUsersOnce(t *testing.T) {
	w, _ := testWorker(t)
	ctx := context.Background()
	ch := &revRecordingConn{}
	w.ch = ch

	day1 := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 6, 16, 10, 0, 0, 0, time.UTC)
	for _, ev := range []map[string]any{
		{"ts": day1.Format(time.RFC3339), "game_id": "g1", "env": "prod", "event": "stage_complete", "user_id": "u1"},
		{"ts": day1.Add(time.Hour).Format(time.RFC3339), "game_id": "g1", "env": "prod", "event": "heartbeat", "user_id": "u1"},
		{"ts": day2.Format(time.RFC3339), "game_id": "g1", "env": "prod", "event": "login", "user_id": "u1"},
		{"ts": day2.Format(time.RFC3339), "game_id": "g1", "env": "prod", "event": "login", "user_id": "u2"},
	} {
		w.touchAgg(ctx, ev)
	}
	require.NoError(t, w.flush(ctx))

	rows := ch.rowsFor("daily_users")
	require.Len(t, rows, 2)
	byDay := map[string][]any{}
	for _, r := range rows {
		d := r.vals[0].(time.Time).Format("2006-01-02")
		byDay[d] = r.vals
	}
	// Columns: d, game_id, env, dau, new_users, timezone, version
	assert.EqualValues(t, 1, byDay["2026-06-15"][3], "day1 DAU")
	assert.EqualValues(t, 1, byDay["2026-06-15"][4], "day1 new_users (no register event needed)")
	assert.Equal(t, "UTC", byDay["2026-06-15"][5])
	assert.EqualValues(t, 2, byDay["2026-06-16"][3], "day2 DAU")
	assert.EqualValues(t, 1, byDay["2026-06-16"][4], "day2 new_users only counts u2, not returning u1")
}

// DATA-002 (D4/A3): a UTC+8 scope buckets 16:30 UTC into the next business
// day, persists the timezone on daily_users, and rebuilds over the exact
// business-day UTC bounds.
func TestDATA002_BusinessTimezoneBucketingAndRebuildBounds(t *testing.T) {
	w, _ := testWorker(t)
	w.businessTZ = map[string]string{"g1/prod": "Asia/Shanghai"}
	ctx := context.Background()
	ch := &revRecordingConn{}
	w.ch = ch

	// 2026-06-15 16:30 UTC == 2026-06-16 00:30 Asia/Shanghai.
	ts := time.Date(2026, 6, 15, 16, 30, 0, 0, time.UTC)
	w.touchAgg(ctx, map[string]any{
		"ts": ts.Format(time.RFC3339), "game_id": "g1", "env": "prod",
		"event": "login", "user_id": "u1",
	})
	require.NoError(t, w.flush(ctx))

	rows := ch.rowsFor("daily_users")
	require.Len(t, rows, 1)
	assert.Equal(t, "2026-06-16", rows[0].vals[0].(time.Time).Format("2006-01-02"))
	assert.Equal(t, "Asia/Shanghai", rows[0].vals[5])

	bucket, ok := parseAggHLLKey("hll:dau:g1:prod:2026-06-16", w.locationFor("g1", "prod"))
	require.True(t, ok)
	assert.Equal(t, time.Date(2026, 6, 15, 16, 0, 0, 0, time.UTC), bucket.from)
	assert.Equal(t, time.Date(2026, 6, 16, 16, 0, 0, 0, time.UTC), bucket.to)

	// Default scope stays UTC for the same instant.
	bucketUTC, ok := parseAggHLLKey("hll:dau:g1:dev:2026-06-15", w.locationFor("g1", "dev"))
	require.True(t, ok)
	assert.Equal(t, time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC), bucketUTC.from)
}

// DATA-002 (D7): payment status closed set normalizes legacy "success" to
// "paid" and buckets refunds on the refund event's business day (A7).
func TestDATA002_PaymentStatusAndRefundBusinessDay(t *testing.T) {
	w, _ := testWorker(t)
	w.businessTZ = map[string]string{"g1/*": "Asia/Shanghai"}
	args := []any{
		"2026-06-18 16:30:00", "g1", "prod", "u1", "ord-1",
		uint64(500), "USD", "SUCCESS", "direct", "ios", "", "", "", "", "",
	}
	key, delta, ok := w.revenueDeltaFromPaymentArgsScoped(args)
	require.True(t, ok)
	assert.Equal(t, "2026-06-19|g1|prod|USD", key)
	assert.EqualValues(t, 500, delta.revenue)

	args[7] = "refunded"
	key, delta, ok = w.revenueDeltaFromPaymentArgsScoped(args)
	require.True(t, ok)
	assert.Equal(t, "2026-06-19|g1|prod|USD", key)
	assert.EqualValues(t, 500, delta.refunds)
	assert.Zero(t, delta.revenue, "refund day does not restate purchase gross")
}
