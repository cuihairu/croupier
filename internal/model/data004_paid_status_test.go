package model

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// DATA-004 (D7): relational aggregates accept both canonical "paid" and
// legacy "success" rows while ignoring "failed"/"refunded" gross.
func TestDATA004_GORMScopedTransactionsAcceptPaidAndSuccess(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&PaymentTransaction{}))
	m := NewPaymentsModel(db)
	ctx := context.Background()
	day := time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC)

	for _, tx := range []*PaymentTransaction{
		{TransactionID: "t-paid", GameID: "g1", Env: "prod", UserID: "u1", Amount: 10, Currency: "USD", Status: "paid", OccurredAt: day.Add(time.Hour)},
		{TransactionID: "t-success", GameID: "g1", Env: "prod", UserID: "u2", Amount: 5, Currency: "USD", Status: "success", OccurredAt: day.Add(2 * time.Hour)},
		{TransactionID: "t-failed", GameID: "g1", Env: "prod", UserID: "u3", Amount: 99, Currency: "USD", Status: "failed", OccurredAt: day.Add(3 * time.Hour)},
		{TransactionID: "t-refunded", GameID: "g1", Env: "prod", UserID: "u4", Amount: 50, Currency: "USD", Status: "refunded", OccurredAt: day.Add(4 * time.Hour)},
	} {
		require.NoError(t, m.CreateTransaction(ctx, tx))
	}

	agg, err := m.AggregateRevenue(ctx, "g1", "prod", day, day.Add(24*time.Hour))
	require.NoError(t, err)
	assert.Equal(t, CurrencyStateSingle, agg.CurrencyState)
	assert.Equal(t, "USD", agg.Currency)
	assert.Equal(t, 15.0, agg.Revenue, "paid (10) + success (5); failed/refunded excluded from gross")
	assert.EqualValues(t, 2, agg.Payers)
	assert.EqualValues(t, 2, agg.Transactions)

	daily, err := m.DailyRevenue(ctx, "g1", "prod", day, day.Add(24*time.Hour))
	require.NoError(t, err)
	require.Len(t, daily, 1)
	assert.Equal(t, 15.0, daily[0].Revenue)
	assert.EqualValues(t, 2, daily[0].Transactions)
}
