package model

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// DATA-004: raw amounts of different currencies must never be added
// together. These tests seed a mixed-currency window and assert the split is
// disclosed per currency, the combined total is withheld, and head counts
// (which are currency-independent) stay exact.

func data004PaymentsModel(t *testing.T, name string) *PaymentsModel {
	t.Helper()

	// A distinct in-memory DB per call: a stable cache=shared name leaks
	// rows (and unique transaction IDs) across tests and across -count
	// iterations, because pooled connections keep the named database alive
	// after the test returns. Mirror setupPaymentsTestDB: unique DSN per
	// call plus a cleanup close so every iteration starts empty.
	dsn := fmt.Sprintf("file:data004_%s_%d.db?mode=memory&cache=shared", name, time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&PaymentTransaction{}))
	t.Cleanup(func() {
		sqlDB, _ := db.DB()
		_ = sqlDB.Close()
	})
	return NewPaymentsModel(db)
}

func data004Seed(t *testing.T, m *PaymentsModel) {
	t.Helper()
	ctx := context.Background()

	day := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	rows := []*PaymentTransaction{
		{GameID: "demo", Env: "prod", TransactionID: "tx-usd-1", UserID: "u1", Amount: 10, Currency: "USD", Status: "success", OccurredAt: day},
		{GameID: "demo", Env: "prod", TransactionID: "tx-usd-2", UserID: "u2", Amount: 5, Currency: "USD", Status: "success", OccurredAt: day},
		{GameID: "demo", Env: "prod", TransactionID: "tx-eur-1", UserID: "u1", Amount: 30, Currency: "EUR", Status: "success", OccurredAt: day},
		{GameID: "demo", Env: "prod", TransactionID: "tx-missing", UserID: "u3", Amount: 7, Currency: "", Status: "success", OccurredAt: day},
	}
	for _, tx := range rows {
		require.NoError(t, m.CreateTransaction(ctx, tx))
	}
}

func TestAggregateRevenue_MixedCurrenciesAreNotCombined(t *testing.T) {
	m := data004PaymentsModel(t, "data004_mixed")
	data004Seed(t, m)
	ctx := context.Background()
	start, end := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 5, 2, 0, 0, 0, 0, time.UTC)

	agg, err := m.AggregateRevenue(ctx, "demo", "prod", start, end)
	require.NoError(t, err)

	assert.Equal(t, CurrencyStateMixed, agg.CurrencyState)
	assert.Empty(t, agg.Currency)
	assert.Zero(t, agg.Revenue, "a mixed window must not expose a combined total")
	assert.NotEqual(t, float64(45), agg.Revenue, "USD+EUR+undisclosed must not be summed")

	require.Len(t, agg.ByCurrency, 3, "one row per currency")
	by := map[string]CurrencyRevenue{}
	for _, row := range agg.ByCurrency {
		by[row.Currency] = row
	}
	assert.InDelta(t, 15, by["USD"].Revenue, 0.001)
	assert.InDelta(t, 30, by["EUR"].Revenue, 0.001)
	assert.InDelta(t, 7, by[""].Revenue, 0.001)
	assert.Equal(t, int64(4), agg.Transactions)
	// u1 pays in two currencies but is one paying user.
	assert.Equal(t, int64(3), agg.Payers, "global distinct payers must not double count")
}

func TestAggregateRevenue_SingleCurrencyKeepsTheTotal(t *testing.T) {
	m := data004PaymentsModel(t, "data004_single")
	ctx := context.Background()
	day := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	require.NoError(t, m.CreateTransaction(ctx, &PaymentTransaction{
		GameID: "demo", Env: "prod", TransactionID: "tx-1", UserID: "u1", Amount: 12.5, Currency: "USD", Status: "success", OccurredAt: day,
	}))

	agg, err := m.AggregateRevenue(ctx, "demo", "prod", day, day.Add(24*time.Hour))
	require.NoError(t, err)

	assert.Equal(t, CurrencyStateSingle, agg.CurrencyState)
	assert.Equal(t, "USD", agg.Currency)
	assert.InDelta(t, 12.5, agg.Revenue, 0.001)
	require.Len(t, agg.ByCurrency, 1)
}

func TestAggregateRevenue_EmptyWindowIsNone(t *testing.T) {
	m := data004PaymentsModel(t, "data004_empty")
	ctx := context.Background()

	agg, err := m.AggregateRevenue(ctx, "demo", "prod", time.Now().Add(-time.Hour), time.Now())
	require.NoError(t, err)

	assert.Equal(t, CurrencyStateNone, agg.CurrencyState)
	assert.Zero(t, agg.Revenue)
	assert.Empty(t, agg.ByCurrency)
}

func TestDailyRevenue_GroupsByDayAndCurrency(t *testing.T) {
	m := data004PaymentsModel(t, "data004_daily")
	data004Seed(t, m)
	ctx := context.Background()
	start, end := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 5, 2, 0, 0, 0, 0, time.UTC)

	stats, err := m.DailyRevenue(ctx, "demo", "prod", start, end)
	require.NoError(t, err)

	require.Len(t, stats, 3, "three currencies on one day stay three rows")
	by := map[string]DailyRevenueStat{}
	for _, stat := range stats {
		by[stat.Currency] = stat
	}
	assert.InDelta(t, 15, by["USD"].Revenue, 0.001)
	assert.InDelta(t, 30, by["EUR"].Revenue, 0.001)
	assert.Equal(t, int64(2), by["USD"].Transactions)
}

func TestPayerDays_CarryCurrency(t *testing.T) {
	m := data004PaymentsModel(t, "data004_pairs")
	data004Seed(t, m)
	ctx := context.Background()
	start, end := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 5, 2, 0, 0, 0, 0, time.UTC)

	pairs, err := m.PayerDays(ctx, "demo", "prod", start, end)
	require.NoError(t, err)

	// u1 on USD and EUR is two pairs; u2, u3 one each.
	assert.Len(t, pairs, 4)
	currencies := map[string]int{}
	for _, pair := range pairs {
		currencies[pair.Currency]++
	}
	assert.Equal(t, 2, currencies["USD"], "u1 and u2")
	assert.Equal(t, 1, currencies["EUR"], "u1 only")
	assert.Equal(t, 1, currencies[""], "u3 declared no currency")
}
