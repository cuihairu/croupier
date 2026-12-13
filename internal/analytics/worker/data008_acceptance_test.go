package worker

import (
	"context"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	redis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/analytics/retention"
)

// ---------------------------------------------------------------------------
// DATA-008: core-metric acceptance (A1-A10) over one fixed sample.
//
// Everything below runs the production path with production components:
//
//	ingest wire payload -> Redis stream -> worker.processMessage -> touchAgg
//	(HLL / first-seen watermark / business day) -> flush -> ClickHouse rows
//	(ReplacingMergeTree version semantics)
//
// The ClickHouse side is a recording conn, and the FINAL view is computed with
// exactly the rule the server relies on (per key, the row with the greatest
// version wins). The point of the harness is not to re-test each mechanism in
// isolation — those have their own suites — but to reconcile ONE fixed sample
// against the accepted A1-A10 bar, so a regression in any link of the chain
// shows up as a wrong reconciled number rather than as a green unit test.
//
// The sample is deliberately fixed (dates in 2026-09) so the expected column
// below is readable and reviewable; it is the executable form of
// docs/analytics/acceptance/data008.md.
// ---------------------------------------------------------------------------

// The two scopes carry different business timezones: the point of A3 is that
// the same UTC instant lands on different business days.
const (
	d008GameA = "g-alpha"
	d008EnvA  = "prod"
	d008GameB = "g-beta"
	d008EnvB  = "staging"

	d008TZAlpha = "Asia/Shanghai" // UTC+8, no DST
	// g-beta/staging intentionally has no override: it must fall back to the
	// configured default (UTC) and say so in the row.
	d008TZBeta = "UTC"
)

// d008Ctx is the shared date arithmetic of the sample.
var d008Ctx = struct {
	// A1/A3: 2026-09-01T23:59Z is 2026-09-02 07:59 in Shanghai -> business
	// day 2026-09-02, while its UTC date is 2026-09-01.
	lateNightUTC string
	// A3 (the sharp case): 2026-09-02T16:30Z is 2026-09-03 00:30 in Shanghai
	// -> business day 2026-09-03, while its UTC date is 2026-09-02.
	afterMidnightShanghai string
}{
	lateNightUTC:          "2026-09-01T23:59:00Z",
	afterMidnightShanghai: "2026-09-02T16:30:00Z",
}

func d008Event(id, ts, game, env, user, event, server string) string {
	return fmt.Sprintf(
		`{"event_id":%q,"ts":%q,"game_id":%q,"env":%q,"user_id":%q,"event":%q,"server_id":%q}`,
		id, ts, game, env, user, event, server,
	)
}

func d008Payment(ts, game, env, user, status string, amount int, order, currency string) string {
	return fmt.Sprintf(
		`{"ts":%q,"game_id":%q,"env":%q,"user_id":%q,"status":%q,"amount_cents":%d,"order_id":%q,"currency":%q}`,
		ts, game, env, user, status, amount, order, currency,
	)
}

// d008Worker builds the production worker against the recording warehouse,
// with the sample's business timezone configuration. clickBatchSize is 0 so
// every flush round is driven explicitly by the test instead of implicitly by
// the delivery path (which would split one day into several versions and make
// the reconciliation noisy).
func d008Worker(t *testing.T, mr *miniredis.Miniredis, ch *revRecordingConn) *Worker {
	t.Helper()
	w := testWorkerOn(t, mr)
	w.ch = ch
	w.clickBatchSize = 0
	w.businessTZ = map[string]string{d008GameA + "/" + d008EnvA: d008TZAlpha}
	w.defaultTZ = d008TZBeta
	return w
}

// d008DeliverEvent pushes one event through the source stream and the worker's
// single-message path — the same entry point the Run loop uses.
func d008DeliverEvent(t *testing.T, w *Worker, payload string) {
	t.Helper()
	ctx := context.Background()
	if err := w.rdb.XGroupCreateMkStream(ctx, w.streamEvents, w.group, "0").Err(); err != nil {
		require.ErrorContains(t, err, "BUSYGROUP")
	}
	id := w.rdb.XAdd(ctx, &redis.XAddArgs{Stream: w.streamEvents, Values: map[string]any{"data": payload}}).Val()
	_, err := w.rdb.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: w.group, Consumer: w.consumer, Streams: []string{w.streamEvents, ">"},
	}).Result()
	require.NoError(t, err)
	require.NoError(t, w.processMessage(ctx, w.streamEvents, redisMsg(id, payload)))
}

// d008DeliverPayment is the payment counterpart (it reuses data004Pending,
// which tolerates an existing consumer group so several payments can follow).
func d008DeliverPayment(t *testing.T, w *Worker, payload string) {
	t.Helper()
	ctx := context.Background()
	id := data004Pending(t, w, payload)
	require.NoError(t, w.processMessage(ctx, w.streamPayments, redisMsg(id, payload)))
}

// ---------------------------------------------------------------------------
// FINAL views
// ---------------------------------------------------------------------------

// d008Daily is the FINAL view of one analytics.daily_users key.
type d008Daily struct {
	DAU      uint64
	New      uint64
	Timezone string
	Version  uint64
}

// d008FinalDaily reduces the recorded daily_users rows per
// (game, env, business day) keeping the greatest version, which is the row a
// `SELECT ... FINAL` on analytics.daily_users would return.
func d008FinalDaily(ch *revRecordingConn) map[string]d008Daily {
	out := map[string]d008Daily{}
	for _, r := range ch.rowsFor("analytics.daily_users") {
		// (d, game_id, env, dau, new_users, timezone, version)
		day := r.vals[0].(time.Time).Format("2006-01-02")
		game, _ := r.vals[1].(string)
		env, _ := r.vals[2].(string)
		key := game + "/" + env + "/" + day
		ver, _ := r.vals[6].(uint64)
		if cur, ok := out[key]; ok && ver < cur.Version {
			continue
		}
		out[key] = d008Daily{
			DAU:      toU64(r.vals[3]),
			New:      toU64(r.vals[4]),
			Timezone: fmt.Sprint(r.vals[5]),
			Version:  ver,
		}
	}
	return out
}

// d008Revenue is the FINAL view of one analytics.daily_revenue key.
type d008Revenue struct {
	Revenue uint64
	Refunds uint64
	Failed  uint64
	Version uint64
}

func d008FinalRevenue(ch *revRecordingConn) map[string]d008Revenue {
	out := map[string]d008Revenue{}
	for _, r := range ch.rowsFor("analytics.daily_revenue") {
		// (d, game_id, env, currency, revenue_cents, refunds_cents, failed, version)
		day := r.vals[0].(time.Time).Format("2006-01-02")
		game, _ := r.vals[1].(string)
		env, _ := r.vals[2].(string)
		currency, _ := r.vals[3].(string)
		key := game + "/" + env + "/" + day + "/" + currency
		ver, _ := r.vals[7].(uint64)
		if cur, ok := out[key]; ok && ver < cur.Version {
			continue
		}
		out[key] = d008Revenue{
			Revenue: toU64(r.vals[4]),
			Refunds: toU64(r.vals[5]),
			Failed:  toU64(r.vals[6]),
			Version: ver,
		}
	}
	return out
}

func toU64(v any) uint64 {
	switch n := v.(type) {
	case uint64:
		return n
	case uint32:
		return uint64(n)
	case int:
		return uint64(n)
	case float64:
		return uint64(n)
	}
	return 0
}

func d008DailyNet(rows map[string]d008Daily) uint64 {
	var total uint64
	for _, r := range rows {
		total += r.DAU
	}
	return total
}

// d008SortedKeys keeps failure output stable (Go map order is random).
func d008SortedKeys[T any](m map[string]T) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// ---------------------------------------------------------------------------
// The sample, delivered once and reconciled against A1-A10.
// ---------------------------------------------------------------------------

// TestDATA008_FixedSampleReconcilesA1ToA10 is the acceptance harness. It walks
// the ten accepted scenarios in order and reconciles every metric against the
// value the definition requires; the whole sample is also printed as an
// evidence table so the numbers in the docs can be checked against a run.
func TestDATA008_FixedSampleReconcilesA1ToA10(t *testing.T) {
	w, mr := testWorker(t)
	ch := &revRecordingConn{}
	w = d008Worker(t, mr, ch)
	ctx := context.Background()

	// --- A1/A3: a duplicate event and a late-night UTC timestamp -------------
	// u1's only action is at 23:59 UTC, i.e. 07:59 the NEXT day in Shanghai.
	a1Payload := d008Event("evt-a1", d008Ctx.lateNightUTC, d008GameA, d008EnvA, "u1", "login", "s1")
	d008DeliverEvent(t, w, a1Payload)
	// A1: the very same event_id is replayed (producer retry). The aggregate is
	// an HLL set, so the user is counted once no matter how often it arrives.
	d008DeliverEvent(t, w, a1Payload)
	// A1 (the other half of the scenario): a second, distinct event of the same
	// user on the same instant is *not* deduped — only the user-day collapses.
	d008DeliverEvent(t, w, d008Event("evt-a1b", d008Ctx.lateNightUTC, d008GameA, d008EnvA, "u1", "heartbeat", "s1"))

	// --- A2: one account active on two servers on the same day --------------
	// server_id is a dimension, never part of the identity key (D1).
	d008DeliverEvent(t, w, d008Event("evt-a2a", "2026-09-02T02:00:00Z", d008GameA, d008EnvA, "u2", "login", "s1"))
	d008DeliverEvent(t, w, d008Event("evt-a2b", "2026-09-02T03:00:00Z", d008GameA, d008EnvA, "u2", "stage_complete", "s2"))

	// --- A3/A4: an instant whose UTC date is 09-02 but whose business day is
	// 09-03, and the first event ever for u3 (D3) -------------------------
	d008DeliverEvent(t, w, d008Event("evt-a3", d008Ctx.afterMidnightShanghai, d008GameA, d008EnvA, "u3", "login", "s1"))

	// --- A9: nothing at all happens on business day 2026-09-04 (2h+ of
	// ingest downtime). The next day is healthy again. ---------------------
	d008DeliverEvent(t, w, d008Event("evt-a9", "2026-09-05T04:00:00Z", d008GameA, d008EnvA, "u4", "register", "s1"))

	// --- A cross-scope sample: a UTC-default scope must not inherit the
	// Shanghai day boundary, and must not touch the other scope's rows. ----
	d008DeliverEvent(t, w, d008Event("evt-b1", d008Ctx.lateNightUTC, d008GameB, d008EnvB, "u1", "login", "s1"))

	require.NoError(t, w.flush(ctx))

	// --- A6/A8: an order replayed under a fresh stream id, and two currencies
	// on the same day ------------------------------------------------------
	d008DeliverPayment(t, w, d008Payment("2026-09-05T10:00:00Z", d008GameA, d008EnvA, "u1", "paid", 100, "ord-1", "USD"))
	d008DeliverPayment(t, w, d008Payment("2026-09-05T10:05:00Z", d008GameA, d008EnvA, "u1", "success", 100, "ord-1", "USD")) // A6 replay old status alias
	d008DeliverPayment(t, w, d008Payment("2026-09-05T11:00:00Z", d008GameA, d008EnvA, "u2", "paid", 200, "ord-2", "EUR"))    // A8 second currency

	// --- A7: the refund arrives three days later, on its own business day --
	d008DeliverPayment(t, w, d008Payment("2026-09-08T12:00:00Z", d008GameA, d008EnvA, "u1", "refunded", 100, "ord-1", "USD"))
	// A7: the refund itself is replayed — net must not be reduced twice.
	d008DeliverPayment(t, w, d008Payment("2026-09-08T12:05:00Z", d008GameA, d008EnvA, "u1", "refunded", 100, "ord-1", "USD"))

	// --- A10: restart between flushes, then restate the same day ----------
	require.NoError(t, w.flush(ctx))
	beforeRestart := d008FinalRevenue(ch)
	require.EqualValues(t, 100, beforeRestart[d008GameA+"/"+d008EnvA+"/2026-09-05/USD"].Revenue)

	w2 := d008Worker(t, mr, ch)
	// A10: a new payment on the already-materialised day must produce a NEW
	// version row whose cumulative total is 125 — never 25 on top of a lost
	// 100, and never a second 100 row that FINAL would have to guess between.
	d008DeliverPayment(t, w2, d008Payment("2026-09-05T13:00:00Z", d008GameA, d008EnvA, "u3", "paid", 25, "ord-3", "USD"))
	require.NoError(t, w2.flush(ctx))

	daily := d008FinalDaily(ch)
	revenue := d008FinalRevenue(ch)

	// ---------------------------------------------------------------- A1/A3/A4/A2
	day0902 := daily[d008GameA+"/"+d008EnvA+"/2026-09-02"]
	assert.EqualValues(t, 2, day0902.DAU, "A1/A2: u1 (deduped replay) + u2 (two servers, one account) = 2 distinct users")
	assert.EqualValues(t, 2, day0902.New, "A1/A4: both users are new on their first active business day")
	assert.Equal(t, d008TZAlpha, day0902.Timezone, "D4: the row declares the business timezone it was bucketed in")

	// A3: the 23:59Z event is on business day 09-02, NOT on its UTC day 09-01.
	_, utcDayRowExists := daily[d008GameA+"/"+d008EnvA+"/2026-09-01"]
	assert.False(t, utcDayRowExists, "A3: the UTC date of a late-night event must not exist as a business day")

	// A3 (sharp case) + A4: 2026-09-02T16:30Z is 00:30 on 09-03 in Shanghai.
	day0903 := daily[d008GameA+"/"+d008EnvA+"/2026-09-03"]
	assert.EqualValues(t, 1, day0903.DAU, "A3: u3's event buckets into the next business day")
	assert.EqualValues(t, 1, day0903.New, "A4: u3's first-ever event makes them a new user that day")

	// A9: the silent day has no row at all — the read layer turns the absence
	// into `no_data`, which is the opposite of a 0.
	_, gapRowExists := daily[d008GameA+"/"+d008EnvA+"/2026-09-04"]
	assert.False(t, gapRowExists, "A9: a day with no events must have no rollup row (no_data, not 0)")
	assert.EqualValues(t, 1, daily[d008GameA+"/"+d008EnvA+"/2026-09-05"].DAU, "A9: the day after the gap is healthy again")

	// Cross-scope: same instant, UTC scope -> business day 09-01, its own row,
	// its own timezone declaration.
	dayBeta := daily[d008GameB+"/"+d008EnvB+"/2026-09-01"]
	assert.EqualValues(t, 1, dayBeta.DAU, "cross-scope: a UTC scope buckets the same instant on the UTC day")
	assert.Equal(t, d008TZBeta, dayBeta.Timezone, "cross-scope: the row declares the default (UTC) zone")
	assert.NotContains(t, daily, d008GameB+"/"+d008EnvB+"/2026-09-02", "cross-scope: no day is invented for the other scope")

	// A6/A7/A8 — revenue --------------------------------------------------
	purchase := revenue[d008GameA+"/"+d008EnvA+"/2026-09-05/USD"]
	// A6: ord-1 counted once (100) + A10's restated ord-3 (25) on the same day.
	assert.EqualValues(t, 125, purchase.Revenue, "A6/A10: the replayed order counts once, and the restatement accumulates onto the durable total")
	assert.EqualValues(t, 0, purchase.Refunds, "A7: the purchase day's gross is never restated by a later refund")

	eur := revenue[d008GameA+"/"+d008EnvA+"/2026-09-05/EUR"]
	assert.EqualValues(t, 200, eur.Revenue, "A8: the EUR amount lives in its own row")

	refundDay := revenue[d008GameA+"/"+d008EnvA+"/2026-09-08/USD"]
	assert.EqualValues(t, 0, refundDay.Revenue, "A7: the refund day has no gross")
	assert.EqualValues(t, 100, refundDay.Refunds, "A7: the refund (replayed too) reduces net exactly once")

	// A8: there is no combined total anywhere — the two currencies are two
	// rows, and nothing sums them.
	rowsOnPurchaseDay := 0
	for key := range revenue {
		if key == d008GameA+"/"+d008EnvA+"/2026-09-05/USD" || key == d008GameA+"/"+d008EnvA+"/2026-09-05/EUR" {
			rowsOnPurchaseDay++
		}
	}
	assert.Equal(t, 2, rowsOnPurchaseDay, "A8: exactly one row per currency on the purchase day")

	// A10: the restatement is a new version, strictly greater than the one the
	// pre-restart flush wrote, and the old row is still in the trail.
	assert.Greater(t, purchase.Version, beforeRestart[d008GameA+"/"+d008EnvA+"/2026-09-05/USD"].Version,
		"A10: the restated row carries a strictly greater version than the one it supersedes")
	var sawOriginal bool
	for _, r := range ch.rowsFor("analytics.daily_revenue") {
		// (d, game_id, env, currency, revenue_cents, refunds_cents, failed, version)
		if r.vals[3] != "USD" || r.vals[0].(time.Time).Format("2006-01-02") != "2026-09-05" {
			continue
		}
		if toU64(r.vals[4]) == 100 {
			sawOriginal = true
		}
	}
	assert.True(t, sawOriginal, "A10: the superseded value stays in the row history, not silently overwritten")

	// A9 (health half): an event without a resolvable account id is excluded
	// from activity and counted under data health instead of being dropped.
	d008DeliverEvent(t, w2, `{"event_id":"evt-anon","ts":"2026-09-05T05:00:00Z","game_id":"g-alpha","env":"prod","user_id":"","event":"login"}`)
	require.NoError(t, w2.flush(ctx))
	healthKey := "analytics:health:missing_user_id:" + d008GameA + ":" + d008EnvA
	counted := mr.HGet(healthKey, "count")
	assert.Equal(t, "1", counted, "D1/D9: an unattributable event is counted under data health, not silently dropped")
	assert.EqualValues(t, 1, d008FinalDaily(ch)[d008GameA+"/"+d008EnvA+"/2026-09-05"].DAU,
		"D1: the anonymous event never inflates DAU")

	// ---------------------------------------------------------------- evidence
	t.Logf("A1-A10 reconciliation (business TZ %s / %s), DAU sum=%d", d008TZAlpha, d008TZBeta, d008DailyNet(daily))
	for _, k := range d008SortedKeys(daily) {
		v := daily[k]
		t.Logf("  daily_users %-28s dau=%d new=%d tz=%s version=%d", k, v.DAU, v.New, v.Timezone, v.Version)
	}
	for _, k := range d008SortedKeys(revenue) {
		v := revenue[k]
		t.Logf("  daily_revenue %-34s gross=%d refunds=%d failed=%d version=%d", k, v.Revenue, v.Refunds, v.Failed, v.Version)
	}
}

// TestDATA008_RetentionMaturityStates is the A5 half of the harness: the same
// fixed sample read through the production cohort computation, five days after
// the cohort day. D1 must be a real number and D7 must be explicitly
// immature — never 0%.
func TestDATA008_RetentionMaturityStates(t *testing.T) {
	t.Parallel()

	loc, err := time.LoadLocation(d008TZAlpha)
	require.NoError(t, err)

	// The same visits the worker aggregated above, expressed as the retention
	// sample source would load them (UTC instants; the computation buckets them
	// in the scope's business timezone).
	visits := []retention.Visit{
		{UserID: "u1", At: time.Date(2026, 9, 1, 23, 59, 0, 0, time.UTC)}, // -> 2026-09-02 in +08
		{UserID: "u1", At: time.Date(2026, 9, 2, 23, 59, 0, 0, time.UTC)}, // -> 2026-09-03 in +08 (D1 return)
		{UserID: "u2", At: time.Date(2026, 9, 2, 2, 0, 0, 0, time.UTC)},   // -> 2026-09-02
		{UserID: "u2", At: time.Date(2026, 9, 3, 3, 0, 0, 0, time.UTC)},   // -> 2026-09-03 (D1 return)
		{UserID: "u3", At: time.Date(2026, 9, 2, 16, 30, 0, 0, time.UTC)}, // -> 2026-09-03 (cohort)
	}
	sample := retention.Sample{
		Visits:      visits,
		CoveredFrom: time.Date(2026, 9, 2, 0, 0, 0, 0, loc),
		CoveredTo:   time.Date(2026, 9, 6, 0, 0, 0, 0, loc),
	}
	spec := retention.DefaultSpec()
	spec.Location = loc
	now := time.Date(2026, 9, 7, 12, 0, 0, 0, time.UTC) // cohort 09-02 + 5 days

	rows := retention.Compute(sample, spec, now)
	byCohort := map[string]map[int]retention.Row{}
	for _, r := range rows {
		if byCohort[r.CohortDay] == nil {
			byCohort[r.CohortDay] = map[int]retention.Row{}
		}
		byCohort[r.CohortDay][r.Window] = r
	}

	cohort := byCohort["2026-09-02"]
	require.Contains(t, cohort, 1, "the 09-02 cohort exists")
	d1 := cohort[1]
	// A5 (first half): D1 is mature five days later -> a real ratio, not a placeholder.
	assert.Equal(t, retention.StateComputed, d1.State, "A5: D1 is mature at cohort+5d (T+3 slack satisfied)")
	assert.EqualValues(t, 2, d1.Users, "A5: the cohort holds u1 and u2")
	assert.EqualValues(t, 2, d1.Retained, "A5: both returned on the next business day")
	assert.InDelta(t, 1.0, d1.Rate, 1e-9, "A5: a computed rate is a real number")

	// A5 (second half): D7 is NOT mature yet and must say so.
	d7 := cohort[7]
	assert.Equal(t, retention.StateImmature, d7.State, "A5: D7 is still immature at cohort+5d")
	assert.Zero(t, d7.Rate, "A5: an immature window carries no rate (the client renders a label, never 0%)")
	_, d30Exists := cohort[30]
	assert.True(t, d30Exists, "A5: pending windows are still reported so the client can label them")

	// A5, the discriminating half: a REAL zero and an immature window are both
	// numerically 0, so the only thing that separates them is the state. The
	// 09-03 cohort's D1 is mature with nobody returning — that zero is reported
	// as a computed rate, while the four immature windows contribute none.
	day0903 := byCohort["2026-09-03"][1]
	assert.Equal(t, retention.StateComputed, day0903.State, "A5: a mature window with zero returns is computed, not immature")
	assert.EqualValues(t, 0, day0903.Retained)
	assert.InDelta(t, 0.0, day0903.Rate, 1e-9, "A5: a computed zero stays a number")
	assert.Len(t, retention.ComputedRates(rows), 2, "A5: exactly the two mature D1 windows carry a rate; the four immature ones do not")

	// A9 (retention half): an observation day past the feed's coverage bound is
	// `unavailable`, which is again not 0.
	late := retention.Compute(retention.Sample{
		Visits:      visits,
		CoveredFrom: time.Date(2026, 9, 2, 0, 0, 0, 0, loc),
		CoveredTo:   time.Date(2026, 9, 4, 0, 0, 0, 0, loc), // feed stops early
	}, spec, time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC))
	var unavailable int
	for _, r := range late {
		if r.State == retention.StateUnavailable {
			unavailable++
		}
	}
	assert.Greater(t, unavailable, 0, "A9: a mature window outside the coverage bound is unavailable, never a fabricated 0")

	for _, r := range rows {
		t.Logf("  retention cohort=%s D%d users=%d retained=%d state=%s rate=%.4f",
			r.CohortDay, r.Window, r.Users, r.Retained, r.State, r.Rate)
	}
}
