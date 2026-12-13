package analytics

// ---------------------------------------------------------------------------
// Unified core-metric query contract (DATA-006).
//
// Every core metric (D1-D9 approved set) is answered through ONE response
// envelope so the web/mobile clients and the acceptance harness read the same
// fields regardless of which store backs the number:
//
//	metric       which metric was asked for
//	window       from/to, business timezone, granularity
//	dimensions   the dimensions each returned point is keyed by
//	denominator  what the rate/count is divided by (or "none")
//	source       source kind, authoritative table, authoritative flag,
//	             scope, timezone, approximation, state, freshness, note
//	state        ok / no_data / unavailable / disabled / pending_data_source
//	reason       human-readable explanation when state != ok
//	points       the series (each point carries its own state)
//
// Red lines (DATA-006 acceptance):
//   - a missing warehouse, a failed query or an empty window NEVER renders as
//     a numeric zero: the envelope states disabled / unavailable / no_data and
//     the point list stays empty (or the point carries a nil value);
//   - the scope is the authorized request scope only: request parameters may
//     narrow it but a mismatch is refused 403, and no scope is refused 400;
//   - mixed currencies are never summed: revenue points are per currency and
//     the envelope declares the mixed condition instead of inventing a total.
//
// The endpoint answers HTTP 200 with an explicit state for any well-formed,
// authorized request — including "warehouse disabled" — because those are
// data-availability facts the UI must render, not request errors. Only
// malformed requests (400) and scope violations (403) are non-2xx.
// ---------------------------------------------------------------------------

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/analytics/contract"
	"github.com/cuihairu/croupier/internal/svc"
)

// Core metric identifiers.
const (
	CoreMetricDAU       = "dau"
	CoreMetricNewUsers  = "new_users"
	CoreMetricRevenue   = "revenue"
	CoreMetricOnline    = "online"
	CoreMetricRetention = "retention"
)

// CoreMetricWindow describes the queried window and bucket semantics.
type CoreMetricWindow struct {
	From        string `json:"from"`
	To          string `json:"to"`
	Timezone    string `json:"timezone"`
	Granularity string `json:"granularity"`
}

// CoreMetricDenominator declares what a rate is divided by.
type CoreMetricDenominator struct {
	Kind        string `json:"kind"`
	Description string `json:"description"`
}

// CoreMetricPoint is one observation. Which fields are populated depends on
// the metric (documented per metric in the handler docs); a nil Count/Rate
// means "not computable", never zero.
type CoreMetricPoint struct {
	Date     string   `json:"date,omitempty"`   // business day for day-bucketed metrics
	Bucket   string   `json:"bucket,omitempty"` // RFC3339 minute for online
	Currency string   `json:"currency,omitempty"`
	Cohort   string   `json:"cohort,omitempty"`
	Window   *int     `json:"window,omitempty"`
	Count    *uint64  `json:"count,omitempty"`
	Revenue  *uint64  `json:"revenue,omitempty"`  // gross minor units (revenue)
	Refunds  *uint64  `json:"refunds,omitempty"`  // refund minor units (revenue)
	Net      *int64   `json:"net,omitempty"`      // revenue - refunds (revenue)
	Retained *uint64  `json:"retained,omitempty"` // returning users (retention)
	Users    *uint64  `json:"users,omitempty"`    // cohort size (retention)
	Rate     *float64 `json:"rate,omitempty"`     // retention rate (retention)
	State    string   `json:"state"`
	Reason   string   `json:"reason,omitempty"`
}

// CoreMetricResponse is the unified envelope.
type CoreMetricResponse struct {
	Metric      string                `json:"metric"`
	Window      CoreMetricWindow      `json:"window"`
	Dimensions  []string              `json:"dimensions"`
	Denominator CoreMetricDenominator `json:"denominator"`
	Source      MetricSourceMeta      `json:"source"`
	State       string                `json:"state"`
	Reason      string                `json:"reason,omitempty"`
	Points      []CoreMetricPoint     `json:"points"`
}

// CoreMetricRequest is the query input (GET query string or JSON body).
type CoreMetricRequest struct {
	Metric    string `json:"metric" form:"metric" binding:"required"`
	GameId    string `json:"gameId" form:"gameId"`
	Env       string `json:"env" form:"env"`
	StartDate string `json:"startDate" form:"startDate"`
	EndDate   string `json:"endDate" form:"endDate"`
	Cohort    string `json:"cohort" form:"cohort"`
}

func coreMetrics(ctx context.Context, svcCtx *svc.ServiceContext, req *CoreMetricRequest) (*CoreMetricResponse, error) {
	if req == nil {
		return nil, errors.New("请求参数不能为空")
	}
	metric := strings.ToLower(strings.TrimSpace(req.Metric))
	switch metric {
	case CoreMetricDAU, CoreMetricNewUsers, CoreMetricRevenue, CoreMetricOnline, CoreMetricRetention:
	default:
		return nil, fmt.Errorf("unsupported metric %q (supported: dau, new_users, revenue, online, retention)", req.Metric)
	}

	// Scope first: an unauthorized target is refused before any store is read.
	gameID, env, err := warehouseScope(ctx, req.GameId, req.Env)
	if err != nil {
		return nil, err
	}

	start, end, err := normalizeRange(req.StartDate, req.EndDate)
	if err != nil {
		return nil, err
	}
	if end.IsZero() {
		end = time.Now().UTC()
	}
	if start.IsZero() {
		start = end.Add(-defaultRetentionWindowDays * 24 * time.Hour)
	}
	tz := resolveBusinessTimezone(gameID, env)
	resp := &CoreMetricResponse{
		Metric: metric,
		Window: CoreMetricWindow{
			From:        start.UTC().Format(time.RFC3339),
			To:          end.UTC().Format(time.RFC3339),
			Timezone:    tz,
			Granularity: "day",
		},
		Points: []CoreMetricPoint{},
	}

	switch metric {
	case CoreMetricDAU, CoreMetricNewUsers:
		err = coreDailyUsers(ctx, svcCtx, resp, metric, gameID, env, tz, start, end)
	case CoreMetricOnline:
		resp.Window.Granularity = "minute"
		err = coreOnline(ctx, svcCtx, resp, gameID, env, tz, start, end)
	case CoreMetricRevenue:
		err = coreRevenue(ctx, svcCtx, resp, gameID, env, tz, start, end)
	case CoreMetricRetention:
		err = coreRetention(ctx, svcCtx, resp, gameID, env, tz, start, end, strings.TrimSpace(req.Cohort))
	}
	return resp, err
}

// coreDisabled marks the envelope as "warehouse not configured" without
// touching the points: the caller gets state=disabled + a reason, never zeros.
func coreDisabled(resp *CoreMetricResponse, table, scopeKey, tz, approx string) {
	resp.State = contract.StateDisabled
	resp.Reason = "分析仓库未启用（未配置 CLICKHOUSE_DSN）"
	resp.Source = MetricSourceMeta{
		Source:             contract.SourceClickHouse,
		AuthoritativeTable: table,
		Authoritative:      true,
		Scope:              scopeKey,
		Timezone:           tz,
		Approximation:      approx,
		State:              contract.StateDisabled,
		Note:               "query skipped: analytics warehouse disabled",
	}
}

func coreQueryFailed(resp *CoreMetricResponse, table, scopeKey, tz, approx string, err error) {
	resp.State = contract.StateUnavailable
	resp.Reason = "核心指标查询失败：" + err.Error()
	resp.Source = MetricSourceMeta{
		Source:             contract.SourceClickHouse,
		AuthoritativeTable: table,
		Authoritative:      true,
		Scope:              scopeKey,
		Timezone:           tz,
		Approximation:      approx,
		State:              contract.StateUnavailable,
		Note:               "query failed: no numbers are reported",
	}
}

func coreDailyUsers(ctx context.Context, svcCtx *svc.ServiceContext, resp *CoreMetricResponse, metric, gameID, env, tz string, start, end time.Time) error {
	const table = "analytics.daily_users"
	scopeKey := gameID + "/" + env
	if metric == CoreMetricDAU {
		resp.Dimensions = []string{"date"}
		resp.Denominator = CoreMetricDenominator{Kind: "distinct_users", Description: "窗口内按业务日去重的活跃用户数"}
	} else {
		resp.Dimensions = []string{"date"}
		resp.Denominator = CoreMetricDenominator{Kind: "distinct_users", Description: "当日首次活跃（首活跃日口径，非 Player 建档）的去重用户数"}
	}

	rows, err := warehouseQuery(ctx, fmt.Sprintf(
		"SELECT d, dau, new_users, timezone FROM analytics.daily_users FINAL WHERE d >= ?%s ORDER BY d",
		warehouseScopeSuffix(gameID, env),
	), append([]any{start.UTC()}, warehouseScopeArgs(gameID, env)...)...)
	if err != nil {
		if errors.Is(err, errWarehouseDisabled) {
			coreDisabled(resp, table, scopeKey, tz, contract.ApproxHLL)
			return nil
		}
		coreQueryFailed(resp, table, scopeKey, tz, contract.ApproxHLL, err)
		return nil
	}
	defer func() { _ = rows.Close() }()

	latest := ""
	for rows.Next() {
		var d time.Time
		var dau, newUsers uint64
		var rowTZ string
		if err := rows.Scan(&d, &dau, &newUsers, &rowTZ); err != nil {
			coreQueryFailed(resp, table, scopeKey, tz, contract.ApproxHLL, fmt.Errorf("scan daily_users: %w", err))
			return nil
		}
		if !d.IsZero() {
			if day := d.UTC().Format("2006-01-02"); day > latest {
				latest = day
			}
		}
		count := newUsers
		if metric == CoreMetricDAU {
			count = dau
		}
		point := CoreMetricPoint{
			Date:  d.UTC().Format("2006-01-02"),
			Count: &count,
			State: contract.StateOK,
		}
		resp.Points = append(resp.Points, point)
	}
	if err := rows.Err(); err != nil {
		coreQueryFailed(resp, table, scopeKey, tz, contract.ApproxHLL, fmt.Errorf("iterate daily_users: %w", err))
		resp.Points = []CoreMetricPoint{}
		return nil
	}

	resp.Source = warehouseMeta(table, contract.ApproxHLL, scopeKey, tz, len(resp.Points))
	if len(resp.Points) == 0 {
		resp.State = contract.StateNoData
		resp.Reason = "窗口内无聚合行（不是 0：未采集或尚未刷盘）"
		return nil
	}
	resp.State = contract.StateOK
	resp.Source.Freshness = latest
	return nil
}

func coreOnline(ctx context.Context, svcCtx *svc.ServiceContext, resp *CoreMetricResponse, gameID, env, tz string, start, end time.Time) error {
	const table = "analytics.minute_online"
	scopeKey := gameID + "/" + env
	resp.Dimensions = []string{"bucket"}
	resp.Denominator = CoreMetricDenominator{Kind: "distinct_users", Description: "90 秒心跳窗内去重在线上用户数（HLL 近似）"}

	rows, err := warehouseQuery(ctx, fmt.Sprintf(
		"SELECT m, online FROM analytics.minute_online FINAL WHERE m >= ? AND m <= ?%s ORDER BY m",
		warehouseScopeSuffix(gameID, env),
	), append([]any{start.UTC(), end.UTC()}, warehouseScopeArgs(gameID, env)...)...)
	if err != nil {
		if errors.Is(err, errWarehouseDisabled) {
			coreDisabled(resp, table, scopeKey, tz, contract.ApproxHLL)
			return nil
		}
		coreQueryFailed(resp, table, scopeKey, tz, contract.ApproxHLL, err)
		return nil
	}
	defer func() { _ = rows.Close() }()

	latest := ""
	for rows.Next() {
		var m time.Time
		var online uint32
		if err := rows.Scan(&m, &online); err != nil {
			coreQueryFailed(resp, table, scopeKey, tz, contract.ApproxHLL, fmt.Errorf("scan minute_online: %w", err))
			return nil
		}
		count := uint64(online)
		bucket := m.UTC().Format(time.RFC3339)
		if bucket > latest {
			latest = bucket
		}
		resp.Points = append(resp.Points, CoreMetricPoint{
			Bucket: bucket,
			Count:  &count,
			State:  contract.StateOK,
		})
	}
	if err := rows.Err(); err != nil {
		coreQueryFailed(resp, table, scopeKey, tz, contract.ApproxHLL, fmt.Errorf("iterate minute_online: %w", err))
		resp.Points = []CoreMetricPoint{}
		return nil
	}

	resp.Source = warehouseMeta(table, contract.ApproxHLL, scopeKey, tz, len(resp.Points))
	resp.Source.Note = "在线为 90 秒心跳窗的近似值（HLL），不是精确登录数"
	if len(resp.Points) == 0 {
		resp.State = contract.StateNoData
		resp.Reason = "窗口内无在线上报（不是 0：未采集或尚未刷盘）"
		return nil
	}
	resp.State = contract.StateOK
	resp.Source.Freshness = latest
	return nil
}

func coreRevenue(ctx context.Context, svcCtx *svc.ServiceContext, resp *CoreMetricResponse, gameID, env, tz string, start, end time.Time) error {
	const table = "analytics.daily_revenue"
	scopeKey := gameID + "/" + env
	resp.Dimensions = []string{"date", "currency"}
	resp.Denominator = CoreMetricDenominator{Kind: "none", Description: "营收为金额合计，不做人头分母；按币种分列，绝不跨币种相加"}

	rows, err := warehouseQuery(ctx, fmt.Sprintf(
		"SELECT d, currency, revenue_cents, refunds_cents FROM analytics.daily_revenue FINAL WHERE d >= ?%s ORDER BY d, currency",
		warehouseScopeSuffix(gameID, env),
	), append([]any{start.UTC()}, warehouseScopeArgs(gameID, env)...)...)
	if err != nil {
		if errors.Is(err, errWarehouseDisabled) {
			coreDisabled(resp, table, scopeKey, tz, contract.ApproxExact)
			return nil
		}
		coreQueryFailed(resp, table, scopeKey, tz, contract.ApproxExact, err)
		return nil
	}
	defer func() { _ = rows.Close() }()

	currencies := map[string]bool{}
	latest := ""
	for rows.Next() {
		var d time.Time
		var currency string
		var revenue, refunds uint64
		if err := rows.Scan(&d, &currency, &revenue, &refunds); err != nil {
			coreQueryFailed(resp, table, scopeKey, tz, contract.ApproxExact, fmt.Errorf("scan daily_revenue: %w", err))
			return nil
		}
		day := d.UTC().Format("2006-01-02")
		if day > latest {
			latest = day
		}
		currencies[currency] = true
		net := int64(revenue) - int64(refunds)
		resp.Points = append(resp.Points, CoreMetricPoint{
			Date:     day,
			Currency: currency,
			Revenue:  &revenue,
			Refunds:  &refunds,
			Net:      &net,
			State:    contract.StateOK,
		})
	}
	if err := rows.Err(); err != nil {
		coreQueryFailed(resp, table, scopeKey, tz, contract.ApproxExact, fmt.Errorf("iterate daily_revenue: %w", err))
		resp.Points = []CoreMetricPoint{}
		return nil
	}

	resp.Source = warehouseMeta(table, contract.ApproxExact, scopeKey, tz, len(resp.Points))
	if len(resp.Points) == 0 {
		resp.State = contract.StateNoData
		resp.Reason = "窗口内无营收聚合行（不是 0：未采集或尚未刷盘）"
		return nil
	}
	resp.State = contract.StateOK
	resp.Source.Freshness = latest
	if len(currencies) > 1 {
		resp.Source.Note = "窗口含多币种：按币种分列，未做任何汇率折算，也没有跨币种合计"
	}
	return nil
}

func coreRetention(ctx context.Context, svcCtx *svc.ServiceContext, resp *CoreMetricResponse, gameID, env, tz string, start, end time.Time, cohort string) error {
	const table = "retention_cohorts"
	scopeKey := gameID + "/" + env
	resp.Dimensions = []string{"cohort", "window"}
	resp.Denominator = CoreMetricDenominator{Kind: "cohort_users", Description: "分母为该 cohort（首活跃业务日）的去重用户数"}
	if svcCtx == nil || svcCtx.RetentionModel == nil {
		resp.State = contract.StateDisabled
		resp.Reason = "留存模型未接线"
		resp.Source = MetricSourceMeta{Source: contract.SourceRelational, AuthoritativeTable: table, Authoritative: true, Scope: scopeKey, Timezone: tz, Approximation: contract.ApproxExact, State: contract.StateDisabled}
		return nil
	}

	cohorts, err := svcCtx.RetentionModel.ListCohorts(ctx, gameID, env, cohort)
	if err != nil {
		resp.State = contract.StateUnavailable
		resp.Reason = "留存查询失败：" + err.Error()
		resp.Source = MetricSourceMeta{Source: contract.SourceRelational, AuthoritativeTable: table, Authoritative: true, Scope: scopeKey, Timezone: tz, Approximation: contract.ApproxExact, State: contract.StateUnavailable}
		return nil
	}

	latest := ""
	for _, row := range cohorts {
		if !row.WindowStart.IsZero() {
			if row.WindowStart.Before(start) || row.WindowStart.After(end) {
				continue
			}
			if ts := row.WindowStart.UTC().Format(time.RFC3339); ts > latest {
				latest = ts
			}
		}
		states := parseRetentionWindowStates(row.WindowStates)
		if len(states) == 0 {
			// Rows written before migration 0071 carry only the legacy
			// computed-only projection; expose it as computed windows rather
			// than dropping the cohort.
			rates := parseRetentionValues(row.Retention)
			for i, rate := range rates {
				w := retentionDefaultWindows()[i]
				r := rate
				resp.Points = append(resp.Points, CoreMetricPoint{
					Cohort: row.Cohort,
					Window: &w,
					Rate:   &r,
					State:  contract.StateOK,
					Reason: "legacy row: only computed windows are persisted",
				})
			}
			continue
		}
		for _, st := range states {
			w := st.Window
			point := CoreMetricPoint{Cohort: row.Cohort, Window: &w, State: st.State}
			if st.State != retentionStateComputed && st.Rate == nil {
				point.Reason = retentionStateReason(st.State)
			}
			users := uint64(st.Users)
			retained := uint64(st.Retained)
			point.Users = &users
			point.Retained = &retained
			point.Rate = st.Rate
			resp.Points = append(resp.Points, point)
		}
	}

	resp.Source = MetricSourceMeta{
		Source:             contract.SourceRelational,
		AuthoritativeTable: table,
		Authoritative:      true,
		Scope:              scopeKey,
		Timezone:           tz,
		Approximation:      contract.ApproxExact,
		State:              contract.StateOK,
		Freshness:          latest,
	}
	if len(resp.Points) == 0 {
		resp.State = contract.StateNoData
		resp.Reason = "窗口内无已算出的 cohort（回算任务尚未覆盖或全部窗口未成熟）"
		return nil
	}
	resp.State = contract.StateOK
	return nil
}

// retentionStateComputed / retentionDefaultWindows mirror the retention
// mechanism's state name and default window set for the legacy fallback.
const retentionStateComputed = "computed"

func retentionDefaultWindows() []int { return []int{1, 7, 30} }

func retentionStateReason(state string) string {
	switch state {
	case "immature":
		return "窗口未成熟（cohort+窗口+T+3 尚未到达），不是 0%"
	case "unavailable":
		return "窗口已成熟但数据源不覆盖该观察日，不是 0%"
	default:
		return ""
	}
}
