package analytics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/cuihairu/croupier/internal/helper"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/svc"
)

const (
	defaultPaymentsWindowDays = 7
	maxTrendPoints            = 90
)

func payments(ctx context.Context, svcCtx *svc.ServiceContext, req *PaymentsRequest) (*PaymentsResponse, error) {
	if svcCtx.PaymentsModel == nil {
		return nil, errors.New("payments model unavailable")
	}
	if req == nil {
		return nil, errors.New("请求参数不能为空")
	}

	start, end, err := resolvePaymentsRange(req.StartDate, req.EndDate)
	if err != nil {
		return nil, err
	}

	gameID := svc.ResolveGameID(ctx, req.GameId)
	env := svc.ResolveEnv(ctx, req.Env)

	agg, err := svcCtx.PaymentsModel.AggregateRevenue(ctx, gameID, env, start, end)
	if err != nil {
		return nil, err
	}

	// DATA-004: revenue is only combined within one currency. For a
	// mixed-currency window Revenue/ARPPU stay 0 and the per-currency
	// breakdown is the only valid view; clients must branch on
	// currencyState before reading them.
	metrics := PaymentsMetrics{
		Revenue:           agg.Revenue,
		Transactions:      int(agg.Transactions),
		PayingUsers:       int(agg.Payers),
		CurrencyState:     agg.CurrencyState,
		Currency:          agg.Currency,
		RevenueByCurrency: currencyAmounts(agg.ByCurrency),
	}
	if agg.CurrencyState != model.CurrencyStateMixed {
		metrics.ARPPU = safeDivide(agg.Revenue, float64(agg.Payers))
	}
	switch {
	case svcCtx.BehaviorModel == nil:
		metrics.ActiveSource = "source_unconfigured"
	default:
		count, countErr := svcCtx.BehaviorModel.CountDistinctUsers(ctx, gameID, env, start, end)
		switch {
		case countErr != nil:
			metrics.ActiveSource = "query_failed"
		case count <= 0:
			metrics.ActiveSource = "no_active"
		default:
			arpuBase := float64(count)
			// ARPU is a money-per-person value: withheld for mixed-currency
			// windows just like Revenue/ARPPU above.
			var arpu float64
			if agg.CurrencyState != model.CurrencyStateMixed {
				arpu = safeDivide(agg.Revenue, arpuBase)
			}
			rate := safeDivide(float64(agg.Payers), arpuBase)
			metrics.ActiveSource = "ok"
			metrics.ActiveUsers = count
			metrics.ARPU = &arpu
			metrics.ConversionRate = &rate
		}
	}

	revenueStats, err := svcCtx.PaymentsModel.DailyRevenue(ctx, gameID, env, start, end)
	if err != nil {
		return nil, err
	}

	trends := buildPaymentsTrends(revenueStats)

	return &PaymentsResponse{
		Metrics: metrics,
		Trends:  trends,
		// DATA-007: declare where the payments figures come from and which
		// business timezone their day buckets use, so the client can show a
		// timezone/state instead of a bare number of unknown provenance.
		Sources: map[string]MetricSourceMeta{
			"payments": relationalMeta(
				"payment_transactions",
				true,
				gameID+"/"+env,
				resolveBusinessTimezone(gameID, env),
				agg.Transactions > 0 || agg.Payers > 0,
			),
		},
	}, nil
}

func paymentsIngest(ctx context.Context, svcCtx *svc.ServiceContext, req *PaymentsIngestRequest) (*PaymentsIngestResponse, error) {
	if svcCtx.PaymentsModel == nil {
		return nil, errors.New("payments model unavailable")
	}
	if req == nil {
		return nil, errors.New("请求参数不能为空")
	}
	gameID := svc.ResolveGameID(ctx, req.GameId)
	if gameID == "" {
		return nil, errors.New("gameId 不能为空")
	}

	env := svc.ResolveEnv(ctx, req.Env)

	rawEntries, err := decodeTransactionsPayload(req.Transactions)
	if err != nil {
		return nil, err
	}

	var accepted, rejected int
	for _, entry := range rawEntries {
		tx, buildErr := buildTransaction(entry, gameID, env)
		if buildErr != nil {
			rejected++
			continue
		}
		if err := svcCtx.PaymentsModel.CreateTransaction(ctx, tx); err != nil {
			rejected++
			continue
		}
		accepted++
	}

	return &PaymentsIngestResponse{
		Accepted: accepted,
		Rejected: rejected,
		BatchId:  uuid.New().String(),
	}, nil
}

func paymentsProductTrend(ctx context.Context, svcCtx *svc.ServiceContext, req *PaymentsProductTrendRequest) (*PaymentsProductTrendResponse, error) {
	if svcCtx.PaymentsModel == nil {
		return nil, errors.New("payments model unavailable")
	}
	if req == nil {
		return nil, errors.New("请求参数不能为空")
	}

	start, end, err := helper.NormalizeDateRange(req.StartDate, req.EndDate)
	if err != nil {
		return nil, err
	}

	limit := req.Limit
	if limit <= 0 {
		limit = 10
	}

	items, err := svcCtx.PaymentsModel.ListProductTrends(ctx, svc.ResolveGameID(ctx, req.GameId), svc.ResolveEnv(ctx, req.Env))
	if err != nil {
		return nil, err
	}

	respItems := make([]ProductTrend, 0, len(items))
	for _, item := range items {
		if !start.IsZero() && item.WindowEnd.Before(start) {
			continue
		}
		if !end.IsZero() && item.WindowStart.After(end) {
			continue
		}
		respItems = append(respItems, ProductTrend{
			ProductId:   item.ProductID,
			ProductName: item.ProductName,
			Revenue:     item.Revenue,
			Sales:       item.Sales,
			Growth:      item.Growth,
		})
		if len(respItems) >= limit {
			break
		}
	}

	return &PaymentsProductTrendResponse{
		Items: respItems,
	}, nil
}

func paymentsSummary(ctx context.Context, svcCtx *svc.ServiceContext, req *PaymentsSummaryRequest) (*PaymentsSummaryResponse, error) {
	if svcCtx.PaymentsModel == nil {
		return nil, errors.New("payments model unavailable")
	}
	if req == nil {
		return nil, errors.New("请求参数不能为空")
	}

	start, end, err := resolvePaymentsRange(req.StartDate, req.EndDate)
	if err != nil {
		return nil, err
	}

	gameID := svc.ResolveGameID(ctx, req.GameId)
	env := svc.ResolveEnv(ctx, req.Env)

	stats, err := svcCtx.PaymentsModel.DailyRevenue(ctx, gameID, env, start, end)
	if err != nil {
		return nil, err
	}

	groupBy := strings.ToLower(strings.TrimSpace(req.GroupBy))
	var items []PaymentsSummary
	if groupBy == "week" || groupBy == "month" {
		// DATA-056: day-level payer counts cannot be added for a longer
		// bucket — one user paying on two days would count twice. Fetch
		// the distinct (day, user) pairs and dedup by identity within each
		// bucket; revenue and transaction counts keep their additive
		// day-row semantics.
		days, payerErr := svcCtx.PaymentsModel.PayerDays(ctx, gameID, env, start, end)
		if payerErr != nil {
			return nil, payerErr
		}
		items = summarizePaymentsWithPayerDays(stats, days, groupBy)
	} else {
		items = summarizePayments(stats, groupBy)
	}
	state, currency, byCurrency := currencyStateOfStats(stats)
	if state == model.CurrencyStateMixed {
		// Payer heads are not additive across the day rows the breakdown was
		// derived from, so the mixed disclosure takes the window-level
		// aggregate's per-currency distinct counts (revenue/transactions are
		// identical; only the payer column is refined).
		agg, aggErr := svcCtx.PaymentsModel.AggregateRevenue(ctx, gameID, env, start, end)
		if aggErr != nil {
			return nil, aggErr
		}
		byCurrency = currencyAmounts(agg.ByCurrency)
	}
	return &PaymentsSummaryResponse{
		Items:             items,
		CurrencyState:     state,
		Currency:          currency,
		RevenueByCurrency: byCurrency,
	}, nil
}

// currencyAmounts converts the model's per-currency breakdown to the API DTO.
func currencyAmounts(rows []model.CurrencyRevenue) []CurrencyAmount {
	if len(rows) == 0 {
		return nil
	}
	out := make([]CurrencyAmount, 0, len(rows))
	for _, row := range rows {
		out = append(out, CurrencyAmount{
			Currency:     row.Currency,
			Revenue:      row.Revenue,
			Transactions: int(row.Transactions),
			Payers:       int(row.Payers),
		})
	}
	return out
}

func paymentsTransactions(ctx context.Context, svcCtx *svc.ServiceContext, req *PaymentsTransactionsRequest) (*PaymentsTransactionsResponse, error) {
	if svcCtx.PaymentsModel == nil {
		return nil, errors.New("payments model unavailable")
	}
	if req == nil {
		return nil, errors.New("请求参数不能为空")
	}

	page := req.Page
	if page <= 0 {
		page = 1
	}
	size := req.PageSize
	if size <= 0 {
		size = 20
	}

	start, end, err := helper.NormalizeDateRange(req.StartDate, req.EndDate)
	if err != nil {
		return nil, err
	}

	opts := model.PaymentQueryOptions{
		PaginationOptions: model.NewPagination(page, size),
		GameID:            svc.ResolveGameID(ctx, req.GameId),
		Env:               svc.ResolveEnv(ctx, req.Env),
		Status:            strings.TrimSpace(req.Status),
		StartTime:         start,
		EndTime:           end,
	}

	items, total, err := svcCtx.PaymentsModel.ListTransactions(ctx, opts)
	if err != nil {
		return nil, err
	}

	respItems := make([]PaymentTransaction, 0, len(items))
	for _, tx := range items {
		respItems = append(respItems, convertTransaction(tx))
	}

	return &PaymentsTransactionsResponse{
		Items: respItems,
		Total: int(total),
		Page:  page,
		Size:  size,
	}, nil
}

// Helper functions for payments analytics

func resolvePaymentsRange(startRaw, endRaw string) (time.Time, time.Time, error) {
	start, end, err := helper.NormalizeDateRange(startRaw, endRaw)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}

	now := time.Now().UTC()
	if end.IsZero() {
		end = now
	}
	if start.IsZero() {
		start = end.Add(-defaultPaymentsWindowDays * 24 * time.Hour)
	}
	return start, end, nil
}

func convertTransaction(tx model.PaymentTransaction) PaymentTransaction {
	return PaymentTransaction{
		Id:            tx.TransactionID,
		UserId:        tx.UserID,
		ProductId:     tx.ProductID,
		Amount:        tx.Amount,
		Currency:      tx.Currency,
		Status:        tx.Status,
		PaymentMethod: tx.PaymentMethod,
		CreatedAt:     helper.FormatTimestamp(tx.OccurredAt),
	}
}

func buildPaymentsTrends(stats []model.DailyRevenueStat) map[string]interface{} {
	if len(stats) > maxTrendPoints {
		stats = stats[len(stats)-maxTrendPoints:]
	}
	revenue := make([]map[string]interface{}, 0, len(stats))
	transactions := make([]map[string]interface{}, 0, len(stats))
	payers := make([]map[string]interface{}, 0, len(stats))

	for _, stat := range stats {
		date := stat.Day.Format("2006-01-02")
		// DATA-004: one revenue point per (date, currency) — points of
		// different currencies are never merged into one series value.
		revenue = append(revenue, map[string]interface{}{
			"date":     date,
			"currency": stat.Currency,
			"value":    stat.Revenue,
			"payers":   stat.Payers,
			"orders":   stat.Transactions,
			"avgSale":  safeDivide(stat.Revenue, float64(stat.Transactions)),
		})
		transactions = append(transactions, map[string]interface{}{
			"date":  date,
			"value": stat.Transactions,
		})
		payers = append(payers, map[string]interface{}{
			"date":  date,
			"value": stat.Payers,
		})
	}

	return map[string]interface{}{
		"revenue":      revenue,
		"transactions": transactions,
		"payers":       payers,
	}
}

// currencyStateOfStats classifies a day-row set for the summary/trend
// responses (DATA-004). A mixed window carries no combined total; the derived
// per-currency breakdown sums only additive day-row columns (revenue,
// transactions). Payer counts are not additive across days, so the summary
// handler refines them from the window-level aggregate before responding.
func currencyStateOfStats(stats []model.DailyRevenueStat) (string, string, []CurrencyAmount) {
	currencies := make([]string, 0, 2)
	seen := make(map[string]struct{}, 2)
	for _, stat := range stats {
		if _, ok := seen[stat.Currency]; ok {
			continue
		}
		seen[stat.Currency] = struct{}{}
		currencies = append(currencies, stat.Currency)
	}
	switch len(currencies) {
	case 0:
		return model.CurrencyStateNone, "", nil
	case 1:
		return model.CurrencyStateSingle, currencies[0], nil
	default:
		byCurrency := make([]CurrencyAmount, 0, len(currencies))
		for _, stat := range stats {
			matched := false
			for i := range byCurrency {
				if byCurrency[i].Currency == stat.Currency {
					byCurrency[i].Revenue += stat.Revenue
					byCurrency[i].Transactions += int(stat.Transactions)
					byCurrency[i].Payers += int(stat.Payers)
					matched = true
					break
				}
			}
			if !matched {
				byCurrency = append(byCurrency, CurrencyAmount{
					Currency:     stat.Currency,
					Revenue:      stat.Revenue,
					Transactions: int(stat.Transactions),
					Payers:       int(stat.Payers),
				})
			}
		}
		return model.CurrencyStateMixed, "", byCurrency
	}
}

func summarizePayments(stats []model.DailyRevenueStat, groupBy string) []PaymentsSummary {
	if len(stats) == 0 {
		return []PaymentsSummary{}
	}
	groupBy = strings.ToLower(strings.TrimSpace(groupBy))
	if groupBy == "" {
		groupBy = "day"
	}

	switch groupBy {
	case "week":
		return aggregateByCurrency(stats, func(t time.Time) string {
			year, week := t.ISOWeek()
			return fmt.Sprintf("%d-W%02d", year, week)
		}, nil)
	case "month":
		return aggregateByCurrency(stats, func(t time.Time) string {
			return t.Format("2006-01")
		}, nil)
	default:
		items := make([]PaymentsSummary, 0, len(stats))
		for _, stat := range stats {
			items = append(items, PaymentsSummary{
				Date:         stat.Day.Format("2006-01-02"),
				Currency:     stat.Currency,
				Revenue:      stat.Revenue,
				Transactions: int(stat.Transactions),
				Users:        int(stat.Payers),
			})
		}
		return items
	}
}

// aggregateBy buckets day rows by period AND currency: rows of different
// currencies stay separate items (DATA-004).
func summarizePaymentsWithPayerDays(stats []model.DailyRevenueStat, payerDays []model.PayerDay, groupBy string) []PaymentsSummary {
	groupBy = strings.ToLower(strings.TrimSpace(groupBy))
	if groupBy != "week" && groupBy != "month" {
		groupBy = "day"
	}

	var keyFn func(time.Time) string
	switch groupBy {
	case "week":
		keyFn = func(t time.Time) string {
			year, week := t.ISOWeek()
			return fmt.Sprintf("%d-W%02d", year, week)
		}
	default: // month
		keyFn = func(t time.Time) string {
			return t.Format("2006-01")
		}
	}

	return aggregateByCurrency(stats, keyFn, payerDays)
}

// aggregateByCurrency folds day rows into (bucket, currency) items. When
// payerDays is non-nil the user count per item is the bucket-local distinct
// payer count within that item's currency (DATA-056 + DATA-004); otherwise
// the day rows' payer counts are added.
func aggregateByCurrency(stats []model.DailyRevenueStat, keyFn func(time.Time) string, payerDays []model.PayerDay) []PaymentsSummary {
	buckets := make(map[string]*PaymentsSummary)
	order := []string{}
	bucketKey := func(date, currency string) string {
		return date + "\x00" + currency
	}
	for _, stat := range stats {
		key := keyFn(stat.Day)
		if key == "" {
			key = stat.Day.Format("2006-01-02")
		}
		bk := bucketKey(key, stat.Currency)
		if _, ok := buckets[bk]; !ok {
			buckets[bk] = &PaymentsSummary{
				Date:     key,
				Currency: stat.Currency,
			}
			order = append(order, bk)
		}
		entry := buckets[bk]
		entry.Revenue += stat.Revenue
		entry.Transactions += int(stat.Transactions)
		if payerDays == nil {
			entry.Users += int(stat.Payers)
		}
	}
	if payerDays != nil {
		// Bucket+currency-local distinct payer identity: one user per (bucket
		// key, currency), never counted twice for a second payment in the
		// same week/month.
		seen := make(map[string]map[string]struct{})
		for _, pd := range payerDays {
			key := keyFn(pd.Day)
			if key == "" {
				key = pd.Day.Format("2006-01-02")
			}
			bk := bucketKey(key, pd.Currency)
			users, ok := seen[bk]
			if !ok {
				users = make(map[string]struct{})
				seen[bk] = users
			}
			users[pd.UserID] = struct{}{}
		}
		for bk, users := range seen {
			if entry, ok := buckets[bk]; ok {
				entry.Users = len(users)
			}
		}
	}

	items := make([]PaymentsSummary, 0, len(order))
	for _, key := range order {
		items = append(items, *buckets[key])
	}
	return items
}

func decodeTransactionsPayload(raw interface{}) ([]map[string]interface{}, error) {
	if raw == nil {
		return []map[string]interface{}{}, nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var list []map[string]interface{}
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	return list, nil
}

func buildTransaction(entry map[string]interface{}, gameID, env string) (*model.PaymentTransaction, error) {
	if entry == nil {
		return nil, errors.New("empty transaction entry")
	}

	txID := pickString(entry, "id", "transactionId", "transaction_id")
	if txID == "" {
		txID = uuid.New().String()
	}
	userID := pickString(entry, "userId", "playerId", "player_id")
	if userID == "" {
		return nil, errors.New("缺少用户ID")
	}

	amount := parseFloatValue(entry["amount"])
	currency := pickString(entry, "currency")
	if currency == "" {
		currency = "USD"
	}

	status := pickString(entry, "status")
	if status == "" {
		status = "success"
	}

	paymentMethod := pickString(entry, "paymentMethod", "method")
	productID := pickString(entry, "productId", "product_id")
	productName := pickString(entry, "productName", "product_name")
	timestampStr := pickString(entry, "timestamp", "occurredAt", "createdAt")
	occurredAt, err := helper.ParseDate(timestampStr)
	if err != nil || occurredAt.IsZero() {
		occurredAt = time.Now()
	}

	return &model.PaymentTransaction{
		TransactionID: txID,
		GameID:        gameID,
		Env:           env,
		UserID:        userID,
		ProductID:     productID,
		ProductName:   productName,
		Amount:        amount,
		Currency:      currency,
		Status:        status,
		PaymentMethod: paymentMethod,
		OccurredAt:    occurredAt,
	}, nil
}

func parseFloatValue(value interface{}) float64 {
	switch v := value.(type) {
	case float64:
		return v
	case float32:
		return float64(v)
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case json.Number:
		f, _ := v.Float64()
		return f
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			return f
		}
	}
	return 0
}
