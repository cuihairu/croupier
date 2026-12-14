package analytics

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/svc"
)

// ---------------------------------------------------------------------------
// DATA-035 / DATA-036: first-purchase conversion and realized LTV share one
// fixed sample so a reviewer can reconcile both metrics against the same
// events and payment rows.
//
// Fixed clock: 2026-10-10T12:00Z; scope g-alpha/prod in Asia/Shanghai (+08).
// Cohort 2026-09-01 has 5 users (u1..u5); u6 first plays on 2026-10-08.
// ---------------------------------------------------------------------------

var d035Clock = time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)

func d035SetupClock(t *testing.T) {
	t.Helper()
	origNow := cohortRevenueNow
	cohortRevenueNow = func() time.Time { return d035Clock }
	t.Setenv("ANALYTICS_BUSINESS_TIMEZONES", `{"g-alpha/prod":"Asia/Shanghai"}`)
	t.Cleanup(func() { cohortRevenueNow = origNow })
}

type d035Conn struct {
	cohortRows   [][]any
	coverageRows [][]any
	paymentRows  [][]any
}

func (c d035Conn) Query(_ context.Context, q string, _ ...any) (warehouseRows, error) {
	switch {
	case containsAll(q, "min(event_time) AS first_at"):
		return &fakeRows{rows: c.cohortRows}, nil
	case containsAll(q, "min(event_time), max(event_time)"):
		return &fakeRows{rows: c.coverageRows}, nil
	case containsAll(q, "analytics.payments"):
		return &fakeRows{rows: c.paymentRows}, nil
	}
	return nil, errors.New("unexpected query")
}

func withD035SampleConn(t *testing.T, coveredTo time.Time) *fakeRows {
	t.Helper()
	cohortRows := &fakeRows{rows: [][]any{
		{"u1", time.Date(2026, 9, 1, 2, 0, 0, 0, time.UTC)},
		{"u2", time.Date(2026, 9, 1, 3, 0, 0, 0, time.UTC)},
		{"u3", time.Date(2026, 9, 1, 4, 0, 0, 0, time.UTC)},
		{"u4", time.Date(2026, 9, 1, 5, 0, 0, 0, time.UTC)},
		{"u5", time.Date(2026, 9, 1, 6, 0, 0, 0, time.UTC)},
		{"u6", time.Date(2026, 10, 8, 4, 0, 0, 0, time.UTC)},
		// u-old played back in August; its cohort day is outside the default
		// 30-day window and must not be pulled into 2026-09-01.
		{"u-old", time.Date(2026, 8, 20, 4, 0, 0, 0, time.UTC)},
	}}
	coverage := &fakeRows{rows: [][]any{{
		time.Date(2026, 8, 20, 4, 0, 0, 0, time.UTC),
		coveredTo,
	}}}
	payments := &fakeRows{rows: [][]any{
		// u-old: bought in July, refunded in August (negative-net LTV sample).
		{"ord-jul", "u-old", "USD", "paid", uint64(50), time.Date(2026, 7, 25, 10, 0, 0, 0, time.UTC)},
		{"ord-jul", "u-old", "USD", "refunded", uint64(150), time.Date(2026, 8, 21, 10, 0, 0, 0, time.UTC)},

		// u1: ord-1 paid 100 USD on D0 (18:00 +08), replayed as legacy
		// "success" under a new stream row, then refunded 3 days later (D3).
		{"ord-1", "u1", "USD", "paid", uint64(100), time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)},
		{"ord-1", "u1", "USD", "success", uint64(100), time.Date(2026, 9, 1, 10, 5, 0, 0, time.UTC)},
		{"ord-1", "u1", "USD", "refunded", uint64(100), time.Date(2026, 9, 4, 10, 0, 0, 0, time.UTC)},

		// u2: ord-2 paid 200 EUR at 23:59 +08 on 2026-09-01 -> still D0!
		// (Its first payment is in EUR, its second is in USD.)
		{"ord-2", "u2", "EUR", "paid", uint64(200), time.Date(2026, 9, 1, 15, 59, 0, 0, time.UTC)},

		// u3: paid BEFORE the cohort day -> NOT a new converter in September.
		{"ord-old", "u3", "USD", "paid", uint64(999), time.Date(2026, 8, 25, 10, 0, 0, 0, time.UTC)},

		// u4: a failed order on D0 (never converts), then a real payment at
		// 2026-09-03 00:01 +08 (D2) -> outside W=1, inside W=7.
		{"ord-4f", "u4", "USD", "failed", uint64(500), time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)},
		{"ord-4", "u4", "USD", "paid", uint64(300), time.Date(2026, 9, 2, 16, 1, 0, 0, time.UTC)},

		// u6: pays on its cohort day 2026-10-08 (window still immature).
		{"ord-6", "u6", "USD", "paid", uint64(100), time.Date(2026, 10, 8, 6, 0, 0, 0, time.UTC)},
	}}
	orig := warehouseConnect
	warehouseConnect = func() (warehouseConn, error) {
		return d035Conn{cohortRows: cohortRows.rows, coverageRows: coverage.rows, paymentRows: payments.rows}, nil
	}
	t.Cleanup(func() { warehouseConnect = orig })
	return cohortRows
}

func d035ScopedCtx() context.Context {
	return svc.WithGameScope(context.Background(), svc.GameScope{GameID: "g-alpha", Env: "prod"})
}

func findFirstPurchaseRow(rows []FirstPurchaseCohortRow, day string, w int) *FirstPurchaseCohortRow {
	for i := range rows {
		if rows[i].CohortDay == day && rows[i].WindowDays == w {
			return &rows[i]
		}
	}
	return nil
}

func findLTVRow(rows []LTVCohortRow, day string, w int, currency string) *LTVCohortRow {
	for i := range rows {
		if rows[i].CohortDay == day && rows[i].WindowDays == w && rows[i].Currency == currency {
			return &rows[i]
		}
	}
	return nil
}

// TestDATA035_FirstPurchaseCohortSample reconciles registration-cohort
// first-purchase conversion against the payment detail.
func TestDATA035_FirstPurchaseCohortSample(t *testing.T) {
	d035SetupClock(t)
	withD035SampleConn(t, time.Date(2026, 10, 8, 8, 0, 0, 0, time.UTC))
	ctx := d035ScopedCtx()

	resp, err := firstPurchaseCohorts(ctx, &CohortRevenueRequest{Days: 60, Windows: "1,7,30"})
	require.NoError(t, err)
	assert.Equal(t, "Asia/Shanghai", resp.Meta.Timezone)
	assert.Equal(t, "2026-08-20", resp.Meta.CoveredFrom)
	assert.Equal(t, "2026-10-08", resp.Meta.CoveredThrough)

	// W=1: only u1 (D0 18:00 +08) and u2 (D0 23:59 +08) converted -> 2/5.
	w1 := findFirstPurchaseRow(resp.Cohorts, "2026-09-01", 1)
	require.NotNil(t, w1)
	assert.Equal(t, cohortStateComputed, w1.State)
	assert.Equal(t, 5, w1.Users)
	assert.Equal(t, 2, w1.ConvertedUsers)
	require.NotNil(t, w1.Rate)
	assert.InDelta(t, 0.4, *w1.Rate, 1e-9)
	assert.Equal(t, 1, w1.RefundedAfterFirstPurchase, "u1's first order was refunded on D3")
	require.Len(t, w1.Conversions, 2)
	assert.Equal(t, "u1", w1.Conversions[0].UserID)
	assert.Equal(t, "ord-1", w1.Conversions[0].OrderID)
	assert.EqualValues(t, 100, w1.Conversions[0].AmountCents, "the legacy 'success' replay of ord-1 did not double-count")
	assert.True(t, w1.Conversions[0].Refunded)
	assert.Equal(t, "u2", w1.Conversions[1].UserID)
	assert.Equal(t, "ord-2", w1.Conversions[1].OrderID)
	assert.Equal(t, "EUR", w1.Conversions[1].Currency)

	// W=7: u4's D2 payment (2026-09-03 00:01 +08) joins -> 3/5. u3 (bought in
	// August) and u5 (never paid) still do not convert.
	w7 := findFirstPurchaseRow(resp.Cohorts, "2026-09-01", 7)
	require.NotNil(t, w7)
	assert.Equal(t, 3, w7.ConvertedUsers)
	require.NotNil(t, w7.Rate)
	assert.InDelta(t, 0.6, *w7.Rate, 1e-9)

	// In the 60-day lookback, 2026-08-20 stands alone as its own cohort (1
	// user) with 0 conversions in W=1 — its July purchase belongs to July,
	// not to its first-active day.
	aug := findFirstPurchaseRow(resp.Cohorts, "2026-08-20", 1)
	require.NotNil(t, aug)
	assert.Equal(t, 1, aug.Users)
	assert.Equal(t, 0, aug.ConvertedUsers)
	require.NotNil(t, aug.Rate)
	assert.Zero(t, *aug.Rate)

	// The default 30-day lookback (from 2026-10-10 back to 2026-09-11)
	// excludes 2026-08-20 entirely.
	defaultResp, err := firstPurchaseCohorts(ctx, &CohortRevenueRequest{Windows: "1"})
	require.NoError(t, err)
	assert.Nil(t, findFirstPurchaseRow(defaultResp.Cohorts, "2026-08-20", 1))

	// u6's cohort (2026-10-08) is only 2 days old at the fixed clock: every
	// window is immature and carries NO rate (never 0%).
	recent := findFirstPurchaseRow(resp.Cohorts, "2026-10-08", 1)
	require.NotNil(t, recent)
	assert.Equal(t, cohortStateImmature, recent.State)
	assert.Equal(t, 1, recent.Users)
	assert.Nil(t, recent.Rate)
}

// TestDATA036_RealizedLTVCohortSample reconciles realized LTV per currency,
// window and refund correction against the same sample.
func TestDATA036_RealizedLTVCohortSample(t *testing.T) {
	d035SetupClock(t)
	withD035SampleConn(t, time.Date(2026, 10, 8, 8, 0, 0, 0, time.UTC))
	ctx := d035ScopedCtx()

	resp, err := ltvCohorts(ctx, &CohortRevenueRequest{Days: 60, Windows: "1,7,30"})
	require.NoError(t, err)
	assert.Equal(t, []string{"EUR", "USD"}, resp.Currencies)

	// W=1 (cohort day itself):
	// - USD: only u1 paid 100 inside D0 (u4 paid on D2, u3 paid in August).
	// - EUR: only u2 paid 200 at 23:59 +08.
	usd1 := findLTVRow(resp.Cohorts, "2026-09-01", 1, "USD")
	require.NotNil(t, usd1)
	assert.Equal(t, cohortStateComputed, usd1.State)
	assert.Equal(t, 5, usd1.Users)
	assert.Equal(t, 1, usd1.Payers)
	assert.EqualValues(t, 100, usd1.GrossCents)
	assert.EqualValues(t, 0, usd1.RefundsCents)
	require.NotNil(t, usd1.NetLTVCents)
	assert.InDelta(t, 20.0, *usd1.NetLTVCents, 1e-9)

	eur1 := findLTVRow(resp.Cohorts, "2026-09-01", 1, "EUR")
	require.NotNil(t, eur1)
	assert.EqualValues(t, 200, eur1.GrossCents)
	require.NotNil(t, eur1.NetLTVCents)
	assert.InDelta(t, 40.0, *eur1.NetLTVCents, 1e-9)

	// W=7: u1's D3 refund (100) reduces net; u4's D2 purchase (300) adds gross.
	// USD gross = 100 + 300 = 400, refunds = 100, net = 300 -> LTV = 300/5 = 60.
	usd7 := findLTVRow(resp.Cohorts, "2026-09-01", 7, "USD")
	require.NotNil(t, usd7)
	assert.Equal(t, 2, usd7.Payers)
	assert.EqualValues(t, 400, usd7.GrossCents)
	assert.EqualValues(t, 100, usd7.RefundsCents)
	assert.EqualValues(t, 300, usd7.NetCents)
	require.NotNil(t, usd7.GrossLTVCents)
	assert.InDelta(t, 80.0, *usd7.GrossLTVCents, 1e-9)
	require.NotNil(t, usd7.NetLTVCents)
	assert.InDelta(t, 60.0, *usd7.NetLTVCents, 1e-9)

	// Explicit range reaching 2026-08-20: u-old paid 50 in July (outside the
	// observation window) and refunded 150 on D1 -> signed net LTV = -150.
	oldResp, err := ltvCohorts(ctx, &CohortRevenueRequest{
		StartDate: "2026-08-20", EndDate: "2026-08-20", Windows: "7",
	})
	require.NoError(t, err)
	neg := findLTVRow(oldResp.Cohorts, "2026-08-20", 7, "USD")
	require.NotNil(t, neg)
	assert.EqualValues(t, 0, neg.GrossCents)
	assert.EqualValues(t, 150, neg.RefundsCents)
	assert.EqualValues(t, -150, neg.NetCents)
	require.NotNil(t, neg.NetLTVCents)
	assert.InDelta(t, -150.0, *neg.NetLTVCents, 1e-9)
}

func TestDATA035And036_UnavailableWhenFeedStalled(t *testing.T) {
	d035SetupClock(t)
	// Feed stops on 2026-09-05: W=30 on 2026-09-01 is mature (10-04), but its
	// observation day 09-30 was never covered by the feed.
	withD035SampleConn(t, time.Date(2026, 9, 5, 8, 0, 0, 0, time.UTC))
	ctx := d035ScopedCtx()

	fp, err := firstPurchaseCohorts(ctx, &CohortRevenueRequest{Days: 60, Windows: "1,30"})
	require.NoError(t, err)
	w1 := findFirstPurchaseRow(fp.Cohorts, "2026-09-01", 1)
	require.NotNil(t, w1)
	assert.Equal(t, cohortStateComputed, w1.State)
	w30 := findFirstPurchaseRow(fp.Cohorts, "2026-09-01", 30)
	require.NotNil(t, w30)
	assert.Equal(t, cohortStateUnavailable, w30.State)
	assert.Nil(t, w30.Rate)

	ltv, err := ltvCohorts(ctx, &CohortRevenueRequest{Days: 60, Windows: "30"})
	require.NoError(t, err)
	row := findLTVRow(ltv.Cohorts, "2026-09-01", 30, "USD")
	require.NotNil(t, row)
	assert.Equal(t, cohortStateUnavailable, row.State)
	assert.Nil(t, row.NetLTVCents)
}

func TestDATA035And036_ScopeAndWindowGuards(t *testing.T) {
	d035SetupClock(t)
	withD035SampleConn(t, time.Date(2026, 10, 8, 8, 0, 0, 0, time.UTC))

	// No scope -> error (400 at the handler layer).
	_, err := firstPurchaseCohorts(context.Background(), &CohortRevenueRequest{})
	require.Error(t, err)

	// Cross-scope parameter -> refused.
	_, err = ltvCohorts(d035ScopedCtx(), &CohortRevenueRequest{GameId: "other-game"})
	require.Error(t, err)

	// Invalid window and inverted range -> refused before any query runs.
	_, err = firstPurchaseCohorts(d035ScopedCtx(), &CohortRevenueRequest{Windows: "1,-3"})
	require.Error(t, err)
	_, err = ltvCohorts(d035ScopedCtx(), &CohortRevenueRequest{StartDate: "2026-09-05", EndDate: "2026-09-01"})
	require.Error(t, err)

	// Disabled warehouse surfaces as errWarehouseDisabled (503 in the handler).
	orig := warehouseConnect
	warehouseConnect = func() (warehouseConn, error) { return nil, errWarehouseDisabled }
	t.Cleanup(func() { warehouseConnect = orig })
	_, err = firstPurchaseCohorts(d035ScopedCtx(), &CohortRevenueRequest{})
	require.ErrorIs(t, err, errWarehouseDisabled)
	_, err = ltvCohorts(d035ScopedCtx(), &CohortRevenueRequest{})
	require.ErrorIs(t, err, errWarehouseDisabled)
}
