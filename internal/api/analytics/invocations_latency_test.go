package analytics

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// nearestRankIndex table: acceptance sample sizes 1, 2, 20, 21 and round hundreds; n=0 clamps to 0.
func TestNearestRankIndex(t *testing.T) {
	cases := []struct {
		n    int
		want int
	}{
		{0, 0},
		{1, 0},
		{2, 1},   // the old float int(n*0.95)-1 gave 0 (the minimum); nearest-rank gives the maximum
		{3, 2},   // ceil(2.85)=3
		{20, 18}, // ceil(19)=19 → 19th
		{21, 19}, // ceil(19.95)=20
		{100, 94},
		{101, 95},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, nearestRankIndex(c.n, 95, 100), "n=%d", c.n)
	}
}

// Acceptance: P95 lands on the exact nearest-rank position at 1, 2, 20 and 21 samples — small samples are no longer biased low.
func TestInvocationsSummary_P95SmallSamples(t *testing.T) {
	// n=1: the sole sample is the p95.
	db := setupInvocationsTestDB(t)
	seedInvocation(t, db, "g", "prod", "fn", "success", 42)
	resp, err := invocationsSummary(context.Background(), setupInvocationsSvcCtx(db), &InvocationsSummaryRequest{GameId: "g", Hours: 24})
	require.NoError(t, err)
	assert.InDelta(t, 42.0, resp.P95DurationMs, 0.001)

	// n=2: nearest-rank picks the 2nd observation (the larger value); the old algorithm picked the 1st (biased low).
	db2 := setupInvocationsTestDB(t)
	seedInvocation(t, db2, "g", "prod", "fn", "success", 10)
	seedInvocation(t, db2, "g", "prod", "fn", "success", 20)
	resp2, err := invocationsSummary(context.Background(), setupInvocationsSvcCtx(db2), &InvocationsSummaryRequest{GameId: "g", Hours: 24})
	require.NoError(t, err)
	assert.InDelta(t, 20.0, resp2.P95DurationMs, 0.001, "n=2 must rank to the 2nd observation, not the minimum")

	// n=20 mirrors the existing percentile fixture's distribution (10..190); p95 = 190.
	db3 := setupInvocationsTestDB(t)
	for i := 1; i <= 20; i++ {
		seedInvocation(t, db3, "g", "prod", "fn", "success", int64(i*10))
	}
	resp3, err := invocationsSummary(context.Background(), setupInvocationsSvcCtx(db3), &InvocationsSummaryRequest{GameId: "g", Hours: 24})
	require.NoError(t, err)
	assert.InDelta(t, 190.0, resp3.P95DurationMs, 0.001)

	// n=21: ceil(19.95)=20 → the 20th observation = 200.
	db4 := setupInvocationsTestDB(t)
	for i := 1; i <= 21; i++ {
		seedInvocation(t, db4, "g", "prod", "fn", "success", int64(i*10))
	}
	resp4, err := invocationsSummary(context.Background(), setupInvocationsSvcCtx(db4), &InvocationsSummaryRequest{GameId: "g", Hours: 24})
	require.NoError(t, err)
	assert.InDelta(t, 200.0, resp4.P95DurationMs, 0.001)
}

// Disclosure contract: the method string, missing-sample count (never imputed), and exact readings when the cap is not reached.
func TestInvocationsSummary_LatencyMethodAndMissingSamples(t *testing.T) {
	db := setupInvocationsTestDB(t)
	for i := 1; i <= 20; i++ {
		seedInvocation(t, db, "g", "prod", "fn", "success", int64(i*10))
	}
	seedInvocation(t, db, "g", "prod", "fn", "success", 0) // no duration → counted as missing

	resp, err := invocationsSummary(context.Background(), setupInvocationsSvcCtx(db), &InvocationsSummaryRequest{GameId: "g", Hours: 24})
	require.NoError(t, err)
	require.NotNil(t, resp.Latency)
	assert.Contains(t, resp.Latency.Method, "nearest-rank")
	sample := resp.Latency.Sample
	assert.Equal(t, int64(20), sample.TotalEvents)
	assert.Equal(t, int64(20), sample.ScannedEvents)
	assert.False(t, sample.Sampled)
	assert.InDelta(t, 1.0, sample.Coverage, 0.001)
	require.NotNil(t, sample.MissingDuration)
	assert.Equal(t, int64(1), *sample.MissingDuration, "missing durations are counted, never imputed")
}

// Resource cap: beyond the limit, scan the newest cap rows and disclose sampled/coverage; avg/p95 are computed from the scanned subset under the same contract.
func TestInvocationsSummary_LatencyCappedScan(t *testing.T) {
	orig := invocationLatencyRowCap
	invocationLatencyRowCap = 5
	t.Cleanup(func() { invocationLatencyRowCap = orig })

	db := setupInvocationsTestDB(t)
	for i := 1; i <= 20; i++ {
		seedInvocation(t, db, "g", "prod", "fn", "success", int64(i*10))
	}

	resp, err := invocationsSummary(context.Background(), setupInvocationsSvcCtx(db), &InvocationsSummaryRequest{GameId: "g", Hours: 24})
	require.NoError(t, err)
	require.NotNil(t, resp.Latency)
	sample := resp.Latency.Sample
	assert.Equal(t, int64(20), sample.TotalEvents)
	assert.Equal(t, int64(5), sample.ScannedEvents)
	assert.True(t, sample.Sampled)
	assert.InDelta(t, 0.25, sample.Coverage, 0.001)
	// The newest 5 rows = 160..200 (deterministic order by timestamp DESC, id DESC): p95 = 200, avg = 180.
	assert.InDelta(t, 200.0, resp.P95DurationMs, 0.001)
	assert.InDelta(t, 180.0, resp.AvgDurationMs, 0.001)
}

// Large samples: when the trend scan exceeds the cap, keep the newest prefix (the old Order ASC implementation silently dropped recent rows) and disclose sampling.
func TestInvocationsTrend_CappedScanKeepsRecent(t *testing.T) {
	orig := invocationTrendRowCap
	invocationTrendRowCap = 3
	t.Cleanup(func() { invocationTrendRowCap = orig })

	db := setupInvocationsTestDB(t)
	// 5 distinct UTC days, 1 row each; cap=3 → only the newest 3 days are scanned.
	now := time.Now().UTC()
	for d := 5; d >= 1; d-- {
		ts := now.AddDate(0, 0, -d)
		require.NoError(t, db.Exec(
			"INSERT INTO audit_records (audit_id, timestamp, event_type, category, severity, outcome, chain_hash, chain_sequence, created_at) VALUES (?,?,?,?,?,?,?,?,?)",
			fmt.Sprintf("trend-%d", d), ts, "function.invoke", "operational", "info", "success", "h", 900000+d, ts,
		).Error)
	}

	resp, err := invocationsTrend(context.Background(), setupInvocationsSvcCtx(db), &InvocationsTrendRequest{Interval: "day"})
	require.NoError(t, err)
	require.NotNil(t, resp.Sample)
	assert.Equal(t, int64(5), resp.Sample.TotalEvents)
	assert.Equal(t, int64(3), resp.Sample.ScannedEvents)
	assert.True(t, resp.Sample.Sampled)
	assert.InDelta(t, 0.6, resp.Sample.Coverage, 0.001)

	// The 3 chronological buckets = the newest 3 days (now-3d, now-2d, now-1d), 1 row each.
	require.Len(t, resp.Points, 3)
	want := []string{
		now.AddDate(0, 0, -3).Format("2006-01-02"),
		now.AddDate(0, 0, -2).Format("2006-01-02"),
		now.AddDate(0, 0, -1).Format("2006-01-02"),
	}
	for i, p := range resp.Points {
		assert.Equal(t, want[i], p.Bucket, "bucket %d must be the newest days, chronological", i)
		assert.Equal(t, int64(1), p.Total)
	}
}
