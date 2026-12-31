package analytics

// DATA-006 acceptance: the unified core-metric envelope reports window,
// dimensions, denominator, source/freshness/approximation and an explicit
// state; a missing warehouse, a failed query or an empty window is never a
// numeric zero; the scope is the authorized one only; mixed currencies are
// never summed.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/analytics/contract"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/svc"
)

// svcNoop is a bare service context: warehouse-backed metrics do not need any
// model, they read through the (stubbed) warehouse connection.
var svcNoop svc.ServiceContext

func TestDATA006_DAUEnvelopeCarriesContract(t *testing.T) {
	conn := &fakeConn{rows: [][]any{
		{time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), uint64(120), uint64(12), "UTC"},
		{time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC), uint64(150), uint64(30), "UTC"},
	}}
	withFakeConn(t, conn)

	resp, err := coreMetrics(warehouseScopeCtx("game-a", "prod"), &svcNoop, &CoreMetricRequest{
		Metric: CoreMetricDAU, StartDate: "2026-12-01", EndDate: "2026-12-03",
	})
	require.NoError(t, err)

	assert.Equal(t, CoreMetricDAU, resp.Metric)
	assert.Equal(t, "day", resp.Window.Granularity)
	assert.Equal(t, "UTC", resp.Window.Timezone)
	assert.Equal(t, []string{"date"}, resp.Dimensions)
	assert.Equal(t, "distinct_users", resp.Denominator.Kind)
	assert.Equal(t, contract.StateOK, resp.State)
	assert.Equal(t, contract.SourceClickHouse, resp.Source.Source)
	assert.Equal(t, "analytics.daily_users", resp.Source.AuthoritativeTable)
	assert.True(t, resp.Source.Authoritative)
	assert.Equal(t, "game-a/prod", resp.Source.Scope)
	assert.Equal(t, contract.ApproxHLL, resp.Source.Approximation)
	assert.Equal(t, "2026-12-02", resp.Source.Freshness)

	require.Len(t, resp.Points, 2)
	require.NotNil(t, resp.Points[0].Count)
	assert.Equal(t, uint64(120), *resp.Points[0].Count)
	assert.Equal(t, "2026-12-02", resp.Points[1].Date)
	// new_users reads the same table but the other column.
	respNew, err := coreMetrics(warehouseScopeCtx("game-a", "prod"), &svcNoop, &CoreMetricRequest{
		Metric: CoreMetricNewUsers, StartDate: "2026-12-01", EndDate: "2026-12-03",
	})
	require.NoError(t, err)
	require.Len(t, respNew.Points, 2)
	assert.Equal(t, uint64(30), *respNew.Points[1].Count)
}

func TestDATA006_EmptyWindowIsNoDataNotZero(t *testing.T) {
	withFakeConn(t, &fakeConn{rows: nil})

	resp, err := coreMetrics(warehouseScopeCtx("game-a", "prod"), &svcNoop, &CoreMetricRequest{Metric: CoreMetricDAU})
	require.NoError(t, err)
	assert.Equal(t, contract.StateNoData, resp.State)
	assert.NotEmpty(t, resp.Reason)
	assert.Empty(t, resp.Points, "an empty window must not produce fabricated zero points")
	assert.Equal(t, contract.StateNoData, resp.Source.State)
}

func TestDATA006_DisabledWarehouseIsExplicitState(t *testing.T) {
	withDisabledWarehouse(t)

	resp, err := coreMetrics(warehouseScopeCtx("game-a", "prod"), &svcNoop, &CoreMetricRequest{Metric: CoreMetricRevenue})
	require.NoError(t, err)
	assert.Equal(t, contract.StateDisabled, resp.State)
	assert.Contains(t, resp.Reason, "分析仓库未启用")
	assert.Empty(t, resp.Points)
	assert.Equal(t, contract.StateDisabled, resp.Source.State)
}

func TestDATA006_QueryFailureIsUnavailable(t *testing.T) {
	withFakeConn(t, &fakeConn{queryErr: errors.New("clickhouse: connection reset")})

	resp, err := coreMetrics(warehouseScopeCtx("game-a", "prod"), &svcNoop, &CoreMetricRequest{Metric: CoreMetricOnline})
	require.NoError(t, err)
	assert.Equal(t, contract.StateUnavailable, resp.State)
	assert.Contains(t, resp.Reason, "connection reset")
	assert.Empty(t, resp.Points)
	assert.Equal(t, "minute", resp.Window.Granularity)
	assert.Equal(t, contract.ApproxHLL, resp.Source.Approximation)
}

func TestDATA006_ScopeCannotBeReplaced(t *testing.T) {
	withFakeConn(t, &fakeConn{rows: nil})
	ctx := warehouseScopeCtx("game-a", "prod")

	// Another game is a scope violation, not a silent cross-game read.
	_, err := coreMetrics(ctx, &svcNoop, &CoreMetricRequest{Metric: CoreMetricDAU, GameId: "game-b"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "作用域不一致")

	// No injected scope at all is refused instead of degrading to unfiltered.
	_, err = coreMetrics(context.Background(), &svcNoop, &CoreMetricRequest{Metric: CoreMetricDAU})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "游戏作用域")

	// Matching parameters are allowed (narrowing, not replacing).
	_, err = coreMetrics(ctx, &svcNoop, &CoreMetricRequest{Metric: CoreMetricDAU, GameId: "game-a", Env: "prod"})
	require.NoError(t, err)
}

func TestDATA006_RevenuePerCurrencyIsNeverSummed(t *testing.T) {
	conn := &fakeConn{rows: [][]any{
		{time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), "USD", uint64(1000), uint64(100)},
		{time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), "EUR", uint64(300), uint64(0)},
	}}
	withFakeConn(t, conn)

	resp, err := coreMetrics(warehouseScopeCtx("game-a", "prod"), &svcNoop, &CoreMetricRequest{
		Metric: CoreMetricRevenue, StartDate: "2026-12-01", EndDate: "2026-12-02",
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"date", "currency"}, resp.Dimensions)
	require.Len(t, resp.Points, 2, "one point per currency; no combined total point")
	assert.Equal(t, "USD", resp.Points[0].Currency)
	assert.Equal(t, uint64(1000), *resp.Points[0].Revenue)
	assert.Equal(t, int64(900), *resp.Points[0].Net)
	assert.Equal(t, "EUR", resp.Points[1].Currency)
	assert.Contains(t, resp.Source.Note, "多币种")
}

func TestDATA006_RetentionCarriesWindowStates(t *testing.T) {
	db := setupAnalyticsFreshDB(t)
	svcCtx := setupFullServiceTestContext(t, db)
	ctx := warehouseScopeCtx("g", "prod")

	cohortDay := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	states := `[{"window":1,"state":"computed","users":5,"retained":3,"rate":0.6},` +
		`{"window":7,"state":"immature","users":5,"retained":0},` +
		`{"window":30,"state":"unavailable","users":5,"retained":0}]`
	row := model.RetentionCohort{
		GameID: "g", Env: "prod", Cohort: "2026-12-01", Users: 5,
		Retention: model.JSON(`[0.6]`), WindowStates: model.JSON(states),
		Timezone: "UTC", WindowStart: cohortDay, WindowEnd: cohortDay.AddDate(0, 0, 30),
	}
	require.NoError(t, svcCtx.RetentionModel.UpsertCohort(ctx, &row))

	resp, err := coreMetrics(ctx, svcCtx, &CoreMetricRequest{
		Metric: CoreMetricRetention, StartDate: "2026-12-01", EndDate: "2026-12-10",
	})
	require.NoError(t, err)
	assert.Equal(t, contract.StateOK, resp.State)
	assert.Equal(t, contract.SourceRelational, resp.Source.Source)
	assert.Equal(t, "retention_cohorts", resp.Source.AuthoritativeTable)
	assert.Equal(t, "cohort_users", resp.Denominator.Kind)
	require.Len(t, resp.Points, 3)

	computed := resp.Points[0]
	assert.Equal(t, "2026-12-01", computed.Cohort)
	require.NotNil(t, computed.Window)
	assert.Equal(t, 1, *computed.Window)
	assert.Equal(t, "computed", computed.State)
	require.NotNil(t, computed.Rate)
	assert.Equal(t, 0.6, *computed.Rate)

	// An immature window must not render as 0%.
	immature := resp.Points[1]
	assert.Equal(t, "immature", immature.State)
	assert.Nil(t, immature.Rate)
	assert.Contains(t, immature.Reason, "未成熟")

	unavailable := resp.Points[2]
	assert.Equal(t, "unavailable", unavailable.State)
	assert.Nil(t, unavailable.Rate)
	assert.Contains(t, unavailable.Reason, "不覆盖")
}

func TestDATA006_RetentionLegacyRowFallsBackToComputedRates(t *testing.T) {
	db := setupAnalyticsFreshDB(t)
	svcCtx := setupFullServiceTestContext(t, db)
	ctx := warehouseScopeCtx("g", "prod")

	cohortDay := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	row := model.RetentionCohort{
		GameID: "g", Env: "prod", Cohort: "2026-12-01", Users: 5,
		Retention:   model.JSON(`[0.6,0.2]`),
		WindowStart: cohortDay, WindowEnd: cohortDay.AddDate(0, 0, 30),
	}
	require.NoError(t, svcCtx.RetentionModel.UpsertCohort(ctx, &row))

	resp, err := coreMetrics(ctx, svcCtx, &CoreMetricRequest{
		Metric: CoreMetricRetention, StartDate: "2026-12-01", EndDate: "2026-12-10",
	})
	require.NoError(t, err)
	require.Len(t, resp.Points, 2)
	assert.Equal(t, 1, *resp.Points[0].Window)
	assert.Equal(t, 0.6, *resp.Points[0].Rate)
	assert.Equal(t, 7, *resp.Points[1].Window)
	assert.Contains(t, resp.Points[0].Reason, "legacy")
}

func TestDATA006_UnsupportedMetricRejected(t *testing.T) {
	_, err := coreMetrics(warehouseScopeCtx("g", "prod"), &svcNoop, &CoreMetricRequest{Metric: "arpu"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported metric")
}
