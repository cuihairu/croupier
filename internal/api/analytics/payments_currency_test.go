package analytics

import (
	"context"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// DATA-004: raw amounts of different currencies are never combined. These
// tests lock the summary/trend responses' per-currency contract.

func data004DayStats() []model.DailyRevenueStat {
	day := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	return []model.DailyRevenueStat{
		{Day: day, Currency: "USD", Revenue: 15, Transactions: 2, Payers: 2},
		{Day: day, Currency: "EUR", Revenue: 30, Transactions: 1, Payers: 1},
		{Day: day, Currency: "", Revenue: 7, Transactions: 1, Payers: 1},
	}
}

func TestSummarizePaymentsDayItemsPerCurrency(t *testing.T) {
	stats := data004DayStats()

	items := summarizePayments(stats, "day")

	require.Len(t, items, 3, "three currencies stay three items, never one summed row")
	revenues := map[string]float64{}
	for _, item := range items {
		revenues[item.Currency] = item.Revenue
	}
	assert.InDelta(t, 15, revenues["USD"], 0.001)
	assert.InDelta(t, 30, revenues["EUR"], 0.001)
	assert.InDelta(t, 7, revenues[""], 0.001)

	state, currency, _ := currencyStateOfStats(stats)
	assert.Equal(t, model.CurrencyStateMixed, state)
	assert.Empty(t, currency)
}

func TestAggregateByCurrencyWeekSplitsByCurrency(t *testing.T) {
	// 2026-05-01 (Fri) and 2026-05-03 (Sun) are both ISO week 2026-W18.
	day1 := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 5, 3, 0, 0, 0, 0, time.UTC)
	stats := []model.DailyRevenueStat{
		{Day: day1, Currency: "USD", Revenue: 10, Transactions: 1, Payers: 1},
		{Day: day2, Currency: "USD", Revenue: 20, Transactions: 1, Payers: 1},
		{Day: day2, Currency: "EUR", Revenue: 40, Transactions: 2, Payers: 2},
	}

	items := summarizePayments(stats, "week")

	byCurrency := map[string]float64{}
	for _, item := range items {
		byCurrency[item.Currency] = item.Revenue
	}
	require.Len(t, items, 2, "USD and EUR rows never merge into one bucket row")
	assert.InDelta(t, 30, byCurrency["USD"], 0.001, "USD days add within their own currency")
	assert.InDelta(t, 40, byCurrency["EUR"], 0.001)
	assert.NotContains(t, byCurrency, "combined")
}

func TestAggregateByCurrencyMonthSplitsByCurrency(t *testing.T) {
	day1 := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 5, 20, 0, 0, 0, 0, time.UTC)
	stats := []model.DailyRevenueStat{
		{Day: day1, Currency: "USD", Revenue: 10, Transactions: 1, Payers: 1},
		{Day: day2, Currency: "EUR", Revenue: 40, Transactions: 2, Payers: 2},
	}

	items := summarizePayments(stats, "month")

	require.Len(t, items, 2)
	for _, item := range items {
		switch item.Currency {
		case "USD":
			assert.InDelta(t, 10, item.Revenue, 0.001)
		case "EUR":
			assert.InDelta(t, 40, item.Revenue, 0.001)
		default:
			t.Fatalf("unexpected currency %q", item.Currency)
		}
	}
}

func TestSummarizePaymentsWithPayerDaysCountsPerBucketAndCurrency(t *testing.T) {
	// Same ISO week (2026-W18): u1 pays in USD and EUR (one payer per
	// currency), u2 pays in USD twice (one USD payer).
	day := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	stats := []model.DailyRevenueStat{
		{Day: day, Currency: "USD", Revenue: 10, Transactions: 2, Payers: 2},
		{Day: day, Currency: "EUR", Revenue: 40, Transactions: 1, Payers: 1},
	}
	pairs := []model.PayerDay{
		{Day: day, UserID: "u1", Currency: "USD"},
		{Day: day, UserID: "u2", Currency: "USD"},
		{Day: day, UserID: "u1", Currency: "EUR"},
	}

	items := summarizePaymentsWithPayerDays(stats, pairs, "week")

	byCurrency := map[string]int{}
	for _, item := range items {
		byCurrency[item.Currency] = item.Users
	}
	assert.Equal(t, 2, byCurrency["USD"], "u1+u2 in USD")
	assert.Equal(t, 1, byCurrency["EUR"], "u1 counted once within EUR")
}

func TestBuildPaymentsTrendsRevenuePerCurrency(t *testing.T) {
	stats := data004DayStats()

	trends := buildPaymentsTrends(stats)

	revenue := trends["revenue"].([]map[string]interface{})
	require.Len(t, revenue, 3)
	for _, point := range revenue {
		currency, ok := point["currency"].(string)
		require.True(t, ok, "revenue points must carry their currency")
		switch currency {
		case "USD":
			assert.InDelta(t, 15, point["value"], 0.001)
		case "EUR":
			assert.InDelta(t, 30, point["value"], 0.001)
		case "":
			assert.InDelta(t, 7, point["value"], 0.001)
		default:
			t.Fatalf("unexpected currency %q", currency)
		}
	}
	// The transaction/payer trend points stay currency-less (counts).
	for _, point := range trends["transactions"].([]map[string]interface{}) {
		_, hasCurrency := point["currency"]
		assert.False(t, hasCurrency, "count series stay currency-agnostic")
	}
}

func TestCurrencyAmountsMapping(t *testing.T) {
	assert.Nil(t, currencyAmounts(nil))

	rows := []model.CurrencyRevenue{
		{Currency: "USD", Revenue: 12.5, Transactions: 2, Payers: 2},
		{Currency: "EUR", Revenue: 30, Transactions: 1, Payers: 1},
	}
	out := currencyAmounts(rows)

	require.Len(t, out, 2)
	assert.Equal(t, "USD", out[0].Currency)
	assert.InDelta(t, 12.5, out[0].Revenue, 0.001)
	assert.Equal(t, 2, out[0].Transactions)
	assert.Equal(t, 2, out[0].Payers)
	assert.Equal(t, "EUR", out[1].Currency)
}

func TestCurrencyStateOfStatsStates(t *testing.T) {
	state, currency, _ := currencyStateOfStats(nil)
	assert.Equal(t, model.CurrencyStateNone, state)
	assert.Empty(t, currency)

	state, currency, _ = currencyStateOfStats([]model.DailyRevenueStat{})
	assert.Equal(t, model.CurrencyStateNone, state)
	assert.Empty(t, currency)

	state, currency, _ = currencyStateOfStats([]model.DailyRevenueStat{{Currency: "USD"}})
	assert.Equal(t, model.CurrencyStateSingle, state)
	assert.Equal(t, "USD", currency)

	state, currency, by := currencyStateOfStats(data004DayStats())
	assert.Equal(t, model.CurrencyStateMixed, state)
	assert.Empty(t, currency)
	require.Len(t, by, 3, "the mixed state carries the per-currency breakdown")
	for _, row := range by {
		switch row.Currency {
		case "USD":
			assert.InDelta(t, 15, row.Revenue, 0.001)
		case "EUR":
			assert.InDelta(t, 30, row.Revenue, 0.001)
		case "":
			assert.InDelta(t, 7, row.Revenue, 0.001)
		default:
			t.Fatalf("unexpected currency %q", row.Currency)
		}
	}
}

// Handler level: a mixed window's disclosure carries the window-level
// per-currency aggregate — payer heads are distinct within their currency
// across the whole window, never summed from day rows.
func TestPaymentsSummary_MixedWindowCarriesPerCurrencyBreakdown(t *testing.T) {
	db := setupServiceTestDB(t)
	ctx := context.Background()
	pm := model.NewPaymentsModel(db)

	d1 := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	d2 := d1.AddDate(0, 0, 1)
	for _, tx := range []*model.PaymentTransaction{
		{TransactionID: "m1", GameID: "g", Env: "dev", UserID: "u1", Amount: 10, Currency: "USD", Status: "success", OccurredAt: d1},
		{TransactionID: "m2", GameID: "g", Env: "dev", UserID: "u1", Amount: 5, Currency: "USD", Status: "success", OccurredAt: d2},
		{TransactionID: "m3", GameID: "g", Env: "dev", UserID: "u1", Amount: 30, Currency: "EUR", Status: "success", OccurredAt: d2},
	} {
		require.NoError(t, pm.CreateTransaction(ctx, tx))
	}

	for _, groupBy := range []string{"day", "week"} {
		resp, err := paymentsSummary(ctx, &svc.ServiceContext{PaymentsModel: pm}, &PaymentsSummaryRequest{
			GameId: "g", Env: "dev",
			StartDate: "2026-04-30", EndDate: "2026-05-10",
			GroupBy: groupBy,
		})
		require.NoError(t, err)
		assert.Equal(t, model.CurrencyStateMixed, resp.CurrencyState, groupBy)
		require.Len(t, resp.RevenueByCurrency, 2, groupBy)
		by := map[string]CurrencyAmount{}
		for _, row := range resp.RevenueByCurrency {
			by[row.Currency] = row
		}
		assert.InDelta(t, 15, by["USD"].Revenue, 0.001, groupBy)
		assert.InDelta(t, 30, by["EUR"].Revenue, 0.001, groupBy)
		assert.EqualValues(t, 1, by["USD"].Payers, "u1 paying two days is one USD payer")
		assert.EqualValues(t, 1, by["EUR"].Payers)
	}
}
