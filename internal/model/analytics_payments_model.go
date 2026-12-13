package model

import (
	"context"
	"time"

	"github.com/cuihairu/croupier/internal/db/dbctx"
	"gorm.io/gorm"
)

// PaymentsModel handles payment analytics persistence.
type PaymentsModel struct {
	db *gorm.DB
}

// NewPaymentsModel creates a new payments model helper.
func NewPaymentsModel(db *gorm.DB) *PaymentsModel {
	return &PaymentsModel{db: db}
}

// PaymentQueryOptions controls transaction queries.
type PaymentQueryOptions struct {
	PaginationOptions
	GameID    string
	Env       string
	ServerID  string
	Status    string
	StartTime time.Time
	EndTime   time.Time
}

// CreateTransaction records a new transaction.
func (m *PaymentsModel) CreateTransaction(ctx context.Context, tx *PaymentTransaction) error {
	if tx.OccurredAt.IsZero() {
		tx.OccurredAt = NowUTC()
	}
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).Create(tx).Error
}

// ListTransactions returns paginated transactions.
func (m *PaymentsModel) ListTransactions(ctx context.Context, opts PaymentQueryOptions) ([]PaymentTransaction, int64, error) {
	opts.Normalize()

	var (
		items []PaymentTransaction
		total int64
	)

	query := dbctx.Resolve(ctx, m.db).WithContext(ctx).Model(&PaymentTransaction{})

	if opts.GameID != "" {
		query = query.Where("game_id = ?", opts.GameID)
	}
	if opts.Env != "" {
		query = query.Where("env = ?", opts.Env)
	}
	if opts.ServerID != "" {
		query = query.Where("server_id = ?", opts.ServerID)
	}
	if opts.Status != "" {
		query = query.Where("status = ?", opts.Status)
	}
	if !opts.StartTime.IsZero() {
		query = query.Where("occurred_at >= ?", opts.StartTime)
	}
	if !opts.EndTime.IsZero() {
		query = query.Where("occurred_at <= ?", opts.EndTime)
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if err := query.
		Order("occurred_at DESC").
		Offset(opts.Offset()).
		Limit(opts.PageSize).
		Find(&items).Error; err != nil {
		return nil, 0, err
	}

	return items, total, nil
}

// UpsertProductTrend stores aggregated product trend data.
func (m *PaymentsModel) UpsertProductTrend(ctx context.Context, trend *ProductTrend) error {
	if trend.WindowStart.IsZero() {
		trend.WindowStart = NowUTC().Add(-24 * time.Hour)
	}
	if trend.WindowEnd.IsZero() {
		trend.WindowEnd = NowUTC()
	}

	return dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Clauses(upsertAllColumns()).
		Create(trend).Error
}

// ListProductTrends fetches trend snapshots.
func (m *PaymentsModel) ListProductTrends(ctx context.Context, gameID, env string) ([]ProductTrend, error) {
	query := dbctx.Resolve(ctx, m.db).WithContext(ctx).Model(&ProductTrend{})
	if gameID != "" {
		query = query.Where("game_id = ?", gameID)
	}
	if env != "" {
		query = query.Where("env = ?", env)
	}

	var items []ProductTrend
	if err := query.Order("revenue DESC").Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

// Currency revenue states for aggregate windows (DATA-004). Raw amounts of
// different currencies must never be added together, so every money aggregate
// carries one of:
//
//	CurrencyStateNone   — no successful payment rows in the window
//	CurrencyStateSingle — all rows share one currency; Revenue is that total
//	CurrencyStateMixed  — several currencies present; Revenue is 0 and the
//	                      per-currency breakdown is the only honest view
const (
	CurrencyStateNone   = "none"
	CurrencyStateSingle = "single"
	CurrencyStateMixed  = "mixed"
)

// CurrencyRevenue is one currency's slice of an aggregate window. Currency is
// the raw code as recorded ("" = the source never declared one); no exchange
// rate or normalization is ever applied here.
type CurrencyRevenue struct {
	Currency     string
	Revenue      float64
	Transactions int64
	Payers       int64
}

// RevenueAggregate summarizes revenue data for a period.
type RevenueAggregate struct {
	// Revenue is the combined total only when CurrencyState == single; it is
	// 0 for none/mixed windows and must not be read without checking the
	// state (a mixed-currency sum is a meaningless number).
	Revenue       float64
	Payers        int64
	Transactions  int64
	CurrencyState string
	Currency      string
	ByCurrency    []CurrencyRevenue
}

// DailyRevenueStat tracks revenue per day and currency.
type DailyRevenueStat struct {
	Day          time.Time
	Currency     string
	Revenue      float64
	Transactions int64
	Payers       int64
}

// PayerDay is one distinct (day, user, currency) paying pair — the raw
// material for window-level payer dedup (DATA-056): summing
// DailyRevenueStat.Payers across days double-counts a user who pays on two
// days of the same week/month bucket. Currency keeps per-currency revenue
// rows paired with their own payer counts; a user paying in two currencies
// counts once in each currency's rows and once in the global payer count.
type PayerDay struct {
	Day      time.Time
	UserID   string
	Currency string
}

// currencyStateOf classifies a currency→rows breakdown for an aggregate.
func currencyStateOf(byCurrency []CurrencyRevenue) (string, string) {
	switch len(byCurrency) {
	case 0:
		return CurrencyStateNone, ""
	case 1:
		return CurrencyStateSingle, byCurrency[0].Currency
	default:
		return CurrencyStateMixed, ""
	}
}

// PayerDays returns the distinct (day, user_id, currency) paying pairs within
// the window, honoring the same scope and status filter as DailyRevenue.
func (m *PaymentsModel) PayerDays(ctx context.Context, gameID, env string, start, end time.Time) ([]PayerDay, error) {
	type row struct {
		Day      string
		UserID   string
		Currency string
	}

	var rows []row
	if err := m.scopedTransactions(ctx, gameID, env, start, end).
		Select("DISTINCT DATE(occurred_at) AS day, user_id, currency").
		Order("day ASC").
		Scan(&rows).Error; err != nil {
		return nil, err
	}

	pairs := make([]PayerDay, 0, len(rows))
	for _, r := range rows {
		day, err := time.Parse("2006-01-02", r.Day)
		if err != nil {
			day = time.Time{}
		}
		pairs = append(pairs, PayerDay{Day: day, UserID: r.UserID, Currency: r.Currency})
	}
	return pairs, nil
}

// AggregateRevenue returns revenue, paying users, and transaction counts for
// the window. Revenue is split per currency (DATA-004): raw amounts of
// different currencies are never added together, so the combined Revenue is
// only populated for single-currency windows and CurrencyState must be
// checked before reading it. Payers/Transactions stay global counts — head
// counts are currency-independent.
func (m *PaymentsModel) AggregateRevenue(ctx context.Context, gameID, env string, start, end time.Time) (RevenueAggregate, error) {
	var rows []struct {
		Currency     string
		Revenue      float64
		Payers       int64
		Transactions int64
	}

	if err := m.scopedTransactions(ctx, gameID, env, start, end).
		Select("currency, COALESCE(SUM(amount),0) AS revenue, COUNT(DISTINCT user_id) AS payers, COUNT(*) AS transactions").
		Group("currency").
		Order("currency ASC").
		Scan(&rows).Error; err != nil {
		return RevenueAggregate{}, err
	}

	// Global distinct payers is NOT the sum of the per-currency counts: a
	// user paying in two currencies appears once per currency but is one
	// paying user. Transactions sum cleanly (every transaction has exactly
	// one currency).
	var global struct {
		Payers int64
	}
	if err := m.scopedTransactions(ctx, gameID, env, start, end).
		Select("COUNT(DISTINCT user_id) AS payers").
		Scan(&global).Error; err != nil {
		return RevenueAggregate{}, err
	}

	var transactions int64
	byCurrency := make([]CurrencyRevenue, 0, len(rows))
	for _, r := range rows {
		transactions += r.Transactions
		byCurrency = append(byCurrency, CurrencyRevenue{
			Currency:     r.Currency,
			Revenue:      r.Revenue,
			Transactions: r.Transactions,
			Payers:       r.Payers,
		})
	}

	state, currency := currencyStateOf(byCurrency)
	agg := RevenueAggregate{
		Payers:        global.Payers,
		Transactions:  transactions,
		CurrencyState: state,
		Currency:      currency,
		ByCurrency:    byCurrency,
	}
	if state == CurrencyStateSingle {
		agg.Revenue = byCurrency[0].Revenue
	}
	return agg, nil
}

// DailyRevenue aggregates revenue per (day, currency) within the range.
// Rows of different currencies are kept apart (DATA-004); callers must not
// fold them into one series.
func (m *PaymentsModel) DailyRevenue(ctx context.Context, gameID, env string, start, end time.Time) ([]DailyRevenueStat, error) {
	type row struct {
		Day          string
		Currency     string
		Revenue      float64
		Transactions int64
		Payers       int64
	}

	query := m.scopedTransactions(ctx, gameID, env, start, end).
		Select("DATE(occurred_at) AS day, currency, COALESCE(SUM(amount),0) AS revenue, COUNT(*) AS transactions, COUNT(DISTINCT user_id) AS payers").
		Group("day, currency").
		Order("day ASC, currency ASC")

	var rows []row
	if err := query.Scan(&rows).Error; err != nil {
		return nil, err
	}

	stats := make([]DailyRevenueStat, 0, len(rows))
	for _, r := range rows {
		day, err := time.Parse("2006-01-02", r.Day)
		if err != nil {
			day = time.Time{}
		}
		stats = append(stats, DailyRevenueStat{
			Day:          day,
			Currency:     r.Currency,
			Revenue:      r.Revenue,
			Transactions: r.Transactions,
			Payers:       r.Payers,
		})
	}
	return stats, nil
}

func (m *PaymentsModel) scopedTransactions(ctx context.Context, gameID, env string, start, end time.Time) *gorm.DB {
	query := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Model(&PaymentTransaction{}).
		Where("status IN ?", []string{"success", "paid"})
	if gameID != "" {
		query = query.Where("game_id = ?", gameID)
	}
	if env != "" {
		query = query.Where("env = ?", env)
	}
	if !start.IsZero() {
		query = query.Where("occurred_at >= ?", start)
	}
	if !end.IsZero() {
		query = query.Where("occurred_at <= ?", end)
	}
	return query
}
