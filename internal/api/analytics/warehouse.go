package analytics

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	clickhouse "github.com/ClickHouse/clickhouse-go/v2"
	chdriver "github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/cuihairu/croupier/internal/analytics/contract"
	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/svc"
)

// ---------------------------------------------------------------------------
// Warehouse read-only API over the ClickHouse aggregate tables written by
// the analytics worker (docs/analytics/repair-plan.md T16):
//
//	analytics.minute_online (m, game_id, env, online, version)   ReplacingMergeTree(version)
//	analytics.daily_users   (d, game_id, env, dau, new_users, version) ReplacingMergeTree(version)
//	analytics.daily_revenue (d, game_id, env, currency, revenue_cents, …, version) ReplacingMergeTree(version)
//
// The server opens the connection lazily from CLICKHOUSE_DSN (the same
// variable the worker uses). No DSN or unreachable ClickHouse maps to a
// 503 "analytics warehouse disabled" so deployments without the analytics profile keep
// working; the frontend renders a guidance state on 503.
// ---------------------------------------------------------------------------

var (
	errWarehouseDisabled = errors.New("warehouse disabled")
	errWarehouseQuery    = errors.New("warehouse query failed")
)

// warehouseRows is the subset of clickhouse driver rows used here; kept as
// a local interface so tests can stub query results. Err reports the
// iteration failure (DATA-044): a stream that dies mid-read must surface as
// a warehouse query error instead of a truncated-but-successful response.
type warehouseRows interface {
	Next() bool
	Scan(dest ...any) error
	Close() error
	Err() error
}

type warehouseConn interface {
	Query(ctx context.Context, query string, args ...any) (warehouseRows, error)
}

// warehouseConnect is swappable for tests.
var warehouseConnect = defaultWarehouseConnect

var warehouseOnce sync.Once
var warehouseOpened warehouseConn
var warehouseOpenErr error

func defaultWarehouseConnect() (warehouseConn, error) {
	warehouseOnce.Do(func() {
		dsn := os.Getenv("CLICKHOUSE_DSN")
		if dsn == "" {
			warehouseOpenErr = errWarehouseDisabled
			return
		}
		opts, err := clickhouse.ParseDSN(dsn)
		if err != nil {
			warehouseOpenErr = fmt.Errorf("parse clickhouse dsn: %w", err)
			return
		}
		// clickhouse-go v2.43.0's Open unconditionally constructs the
		// connection object and returns a nil error (lazy connect, no
		// fallible validation), so the error branch is unreachable and has
		// been removed.
		conn, _ := clickhouse.Open(opts)
		warehouseOpened = driverConnAdapter{conn}
	})
	return warehouseOpened, warehouseOpenErr
}

// driverConnAdapter bridges the clickhouse driver Conn to warehouseConn so
// the rest of the file depends on the minimal local interface (testable).
type driverConnAdapter struct{ conn chdriver.Conn }

func (a driverConnAdapter) Query(ctx context.Context, query string, args ...any) (warehouseRows, error) {
	return a.conn.Query(ctx, query, args...)
}

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type WarehouseDAURequest struct {
	GameId string `form:"gameId"`
	Env    string `form:"env"`
	Days   int    `form:"days"` // lookback window, default 14, max 90
}

type WarehouseDAUPoint struct {
	Date     string `json:"date"`
	GameId   string `json:"gameId,omitempty"`
	Env      string `json:"env,omitempty"`
	DAU      uint64 `json:"dau"`
	NewUsers uint64 `json:"newUsers"`
	Timezone string `json:"timezone,omitempty"`
}

type WarehouseDAUResponse struct {
	Points []WarehouseDAUPoint `json:"points"`
	Meta   MetricSourceMeta    `json:"meta"`
}

type WarehouseOnlineRequest struct {
	GameId  string `form:"gameId"`
	Env     string `form:"env"`
	Minutes int    `form:"minutes"` // lookback window, default 60, max 1440
}

type WarehouseOnlinePoint struct {
	Minute string `json:"minute"`
	Online uint64 `json:"online"`
}

type WarehouseOnlineResponse struct {
	Points []WarehouseOnlinePoint `json:"points"`
	Meta   MetricSourceMeta       `json:"meta"`
}

type WarehouseRevenueRequest struct {
	GameId string `form:"gameId"`
	Env    string `form:"env"`
	Days   int    `form:"days"` // lookback window, default 14, max 90
}

type WarehouseRevenuePoint struct {
	Date   string `json:"date"`
	GameId string `json:"gameId,omitempty"`
	Env    string `json:"env,omitempty"`
	// DATA-004: currency of this row's amounts (raw recorded code, ""
	// = the source never declared one). Points of different currencies must
	// not be summed together.
	Currency     string `json:"currency,omitempty"`
	RevenueCents uint64 `json:"revenueCents"`
	RefundsCents uint64 `json:"refundsCents"`
	Failed       uint64 `json:"failed"`
}

type WarehouseRevenueResponse struct {
	Points []WarehouseRevenuePoint `json:"points"`
	Meta   MetricSourceMeta        `json:"meta"`
}

// ---------------------------------------------------------------------------
// Service methods
// ---------------------------------------------------------------------------

func (s *Service) WarehouseDAU(ctx context.Context, req *WarehouseDAURequest) (*WarehouseDAUResponse, error) {
	days := clampDays(req.Days, 14, 90)
	since := time.Now().UTC().AddDate(0, 0, -(days - 1)).Truncate(24 * time.Hour)

	gameID, env, err := warehouseScope(ctx, req.GameId, req.Env)
	if err != nil {
		return nil, err
	}
	rows, err := warehouseQuery(ctx, fmt.Sprintf(
		"SELECT d, game_id, env, dau, new_users, timezone FROM analytics.daily_users FINAL WHERE d >= ?%s ORDER BY d",
		warehouseScopeSuffix(gameID, env),
	), append([]any{since}, warehouseScopeArgs(gameID, env)...)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	points := []WarehouseDAUPoint{}
	tz := resolveBusinessTimezone(gameID, env)
	for rows.Next() {
		var d time.Time
		var gameID, env string
		var dau, newUsers uint64
		var rowTZ string
		if err := rows.Scan(&d, &gameID, &env, &dau, &newUsers, &rowTZ); err != nil {
			return nil, fmt.Errorf("%w: scan daily_users: %v", errWarehouseQuery, err)
		}
		if rowTZ != "" {
			tz = rowTZ
		}
		points = append(points, WarehouseDAUPoint{
			Date: d.Format("2006-01-02"), GameId: gameID, Env: env, DAU: dau, NewUsers: newUsers, Timezone: rowTZ,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%w: iterate daily_users: %v", errWarehouseQuery, err)
	}
	return &WarehouseDAUResponse{
		Points: points,
		Meta:   warehouseMeta("analytics.daily_users", contract.ApproxHLL, gameID+"/"+env, tz, len(points)),
	}, nil
}

func (s *Service) WarehouseOnline(ctx context.Context, req *WarehouseOnlineRequest) (*WarehouseOnlineResponse, error) {
	minutes := clampInt(req.Minutes, 60, 1, 1440)
	since := time.Now().UTC().Add(-time.Duration(minutes) * time.Minute).Truncate(time.Minute)

	gameID, env, err := warehouseScope(ctx, req.GameId, req.Env)
	if err != nil {
		return nil, err
	}
	// ReplacingMergeTree(version) keeps the latest snapshot for each
	// (game, env, minute); FINAL dedupes before SUM across environments, so a
	// replayed/re-flushed minute is not double counted.
	rows, err := warehouseQuery(ctx, fmt.Sprintf(
		"SELECT m, SUM(online) FROM analytics.minute_online FINAL WHERE m >= ?%s GROUP BY m ORDER BY m",
		warehouseScopeSuffix(gameID, env),
	), append([]any{since}, warehouseScopeArgs(gameID, env)...)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	points := []WarehouseOnlinePoint{}
	for rows.Next() {
		var m time.Time
		var online uint64
		if err := rows.Scan(&m, &online); err != nil {
			return nil, fmt.Errorf("%w: scan minute_online: %v", errWarehouseQuery, err)
		}
		points = append(points, WarehouseOnlinePoint{Minute: m.UTC().Format(time.RFC3339), Online: online})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%w: iterate minute_online: %v", errWarehouseQuery, err)
	}
	return &WarehouseOnlineResponse{
		Points: points,
		Meta:   warehouseMeta("analytics.minute_online", contract.ApproxHLL, gameID+"/"+env, "UTC", len(points)),
	}, nil
}

func (s *Service) WarehouseRevenue(ctx context.Context, req *WarehouseRevenueRequest) (*WarehouseRevenueResponse, error) {
	days := clampDays(req.Days, 14, 90)
	since := time.Now().UTC().AddDate(0, 0, -(days - 1)).Truncate(24 * time.Hour)

	gameID, env, err := warehouseScope(ctx, req.GameId, req.Env)
	if err != nil {
		return nil, err
	}
	rows, err := warehouseQuery(ctx, fmt.Sprintf(
		"SELECT d, game_id, env, currency, revenue_cents, refunds_cents, failed FROM analytics.daily_revenue FINAL WHERE d >= ?%s ORDER BY d",
		warehouseScopeSuffix(gameID, env),
	), append([]any{since}, warehouseScopeArgs(gameID, env)...)...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	points := []WarehouseRevenuePoint{}
	for rows.Next() {
		var d time.Time
		var gameID, env, currency string
		var revenue, refunds, failed uint64
		if err := rows.Scan(&d, &gameID, &env, &currency, &revenue, &refunds, &failed); err != nil {
			return nil, fmt.Errorf("%w: scan daily_revenue: %v", errWarehouseQuery, err)
		}
		points = append(points, WarehouseRevenuePoint{
			Date: d.Format("2006-01-02"), GameId: gameID, Env: env, Currency: currency,
			RevenueCents: revenue, RefundsCents: refunds, Failed: failed,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%w: iterate daily_revenue: %v", errWarehouseQuery, err)
	}
	return &WarehouseRevenueResponse{
		Points: points,
		Meta:   warehouseMeta("analytics.daily_revenue", contract.ApproxExact, gameID+"/"+env, resolveBusinessTimezone(gameID, env), len(points)),
	}, nil
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// warehouseQuery resolves the shared ClickHouse connection and runs one
// query. Disabled (no DSN) surfaces as errWarehouseDisabled → HTTP 503.
func warehouseQuery(ctx context.Context, query string, args ...any) (warehouseRows, error) {
	conn, err := warehouseConnect()
	if err != nil {
		if errors.Is(err, errWarehouseDisabled) {
			return nil, errWarehouseDisabled
		}
		return nil, fmt.Errorf("%w: %v", errWarehouseQuery, err)
	}
	rows, err := conn.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errWarehouseQuery, err)
	}
	return rows, nil
}

// warehouseScope forces the warehouse query scope to come from the current
// request scope (AUD-048).
//
// Warehouse tables store multi-game data keyed by (game_id, env); previously
// the scope was driven entirely by request parameters: explicitly passing
// another game/env allowed cross-game aggregation, and omitting them expanded
// to an unfiltered full aggregation. It is unified as follows: the scope is
// only the current scope resolved by GameDBMiddleware; request parameters may
// narrow it (match the current scope) but must not replace it — a mismatch is
// a 403; without a scope the query is refused rather than degrading to
// unfiltered.
func warehouseScope(ctx context.Context, gameID, env string) (string, string, error) {
	scope := svc.GameScopeFromContext(ctx)
	if strings.TrimSpace(scope.GameID) == "" && strings.TrimSpace(scope.Env) == "" {
		return "", "", errorx.NewBadRequest("仓库查询需要游戏作用域（X-Game-ID/X-Env）")
	}
	// The message states only the current scope requirement, not the
	// submitted target values (avoiding privilege-enumeration).
	if g := strings.TrimSpace(gameID); g != "" && !strings.EqualFold(g, strings.TrimSpace(scope.GameID)) {
		return "", "", errorx.NewForbidden("gameId 与当前游戏作用域不一致")
	}
	if e := strings.TrimSpace(env); e != "" && !strings.EqualFold(e, strings.TrimSpace(scope.Env)) {
		return "", "", errorx.NewForbidden("env 与当前环境作用域不一致")
	}
	return strings.TrimSpace(scope.GameID), strings.TrimSpace(scope.Env), nil
}

func warehouseScopeSuffix(gameID, env string) string {
	suffix := ""
	if gameID != "" {
		suffix += " AND game_id = ?"
	}
	if env != "" {
		suffix += " AND env = ?"
	}
	return suffix
}

func warehouseScopeArgs(gameID, env string) []any {
	args := []any{}
	if gameID != "" {
		args = append(args, gameID)
	}
	if env != "" {
		args = append(args, env)
	}
	return args
}

func clampDays(v, def, max int) int {
	return clampInt(v, def, 1, max)
}

func clampInt(v, def, min, max int) int {
	if v == 0 {
		return def
	}
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}
