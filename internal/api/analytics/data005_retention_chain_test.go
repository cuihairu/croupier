package analytics

// DATA-005 production chain acceptance: the retention reader exposes the
// per-window states, the manual recompute endpoint reports honest counts (503
// when unwired), and the warehouse-backed sample source reads exactly the D2
// allowlist over the requested window while reporting real coverage.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/analytics/contract"
	retentionpkg "github.com/cuihairu/croupier/internal/analytics/retention"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/svc"
)

// retentionScope builds a retention scope (the package name is taken by the
// public retention() query function, so the mechanism package is aliased).
func retentionScope(gameID, env string) retentionpkg.Scope {
	return retentionpkg.Scope{GameID: gameID, Env: env}
}

func TestDATA005_RetentionResponseExposesWindowStates(t *testing.T) {
	db := setupAnalyticsFreshDB(t)
	svcCtx := setupFullServiceTestContext(t, db)
	ctx := context.Background()

	cohortDay := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	computedAt := time.Date(2026, 12, 9, 3, 0, 0, 0, time.UTC)
	states := `[{"window":1,"state":"computed","users":5,"retained":3,"rate":0.6},` +
		`{"window":7,"state":"immature","users":5,"retained":0},` +
		`{"window":30,"state":"unavailable","users":5,"retained":0}]`
	row := model.RetentionCohort{
		GameID: "g", Env: "prod", Cohort: "2026-12-01", Users: 5,
		Retention:    model.JSON(`[0.6]`),
		WindowStates: model.JSON(states),
		Timezone:     "Asia/Shanghai",
		ComputedAt:   &computedAt,
		WindowStart:  cohortDay,
		WindowEnd:    cohortDay.AddDate(0, 0, 30),
	}
	require.NoError(t, svcCtx.RetentionModel.UpsertCohort(ctx, &row))

	resp, err := retention(ctx, svcCtx, &RetentionRequest{
		GameId: "g", Env: "prod", StartDate: "2026-12-01", EndDate: "2026-12-10",
	})
	require.NoError(t, err)
	require.Len(t, resp.Cohorts, 1)

	got := resp.Cohorts[0]
	assert.Equal(t, "Asia/Shanghai", got.Timezone)
	assert.Equal(t, "2026-12-09T03:00:00Z", got.ComputedAt)
	require.Len(t, got.WindowStates, 3)
	assert.Equal(t, 1, got.WindowStates[0].Window)
	assert.Equal(t, "computed", got.WindowStates[0].State)
	require.NotNil(t, got.WindowStates[0].Rate)
	assert.Equal(t, 0.6, *got.WindowStates[0].Rate)
	// An immature window carries no rate: a client must render "pending", not 0%.
	assert.Equal(t, "immature", got.WindowStates[1].State)
	assert.Nil(t, got.WindowStates[1].Rate)
	assert.Equal(t, "unavailable", got.WindowStates[2].State)
	assert.Nil(t, got.WindowStates[2].Rate)
	// The legacy projection is untouched for readers that only know []float64.
	assert.Equal(t, []float64{0.6}, got.Retention)
}

func TestDATA005_RecomputeRequiresWiring(t *testing.T) {
	svcCtx := &svc.ServiceContext{}
	_, err := (&Service{svcCtx: svcCtx}).RecomputeRetention(context.Background())
	require.Error(t, err)
	assert.ErrorIs(t, err, errWarehouseDisabled, "an unconfigured deployment must report 503, not an empty success")
}

type fakeRecomputer struct {
	scopes, persisted, failed int
	err                       error
	calls                     int
}

func (f *fakeRecomputer) RecomputeRetention(context.Context) (int, int, int, error) {
	f.calls++
	return f.scopes, f.persisted, f.failed, f.err
}

func TestDATA005_RecomputeReportsCounts(t *testing.T) {
	rec := &fakeRecomputer{scopes: 3, persisted: 7, failed: 1, err: errors.New("game b: warehouse timeout")}
	svcCtx := &svc.ServiceContext{RetentionRecomputer: rec}

	resp, err := (&Service{svcCtx: svcCtx}).RecomputeRetention(context.Background())
	require.NoError(t, err, "a partial pass still ran: the failure belongs in the payload")
	assert.Equal(t, 1, rec.calls)
	assert.Equal(t, 3, resp.Scopes)
	assert.Equal(t, 7, resp.Persisted)
	assert.Equal(t, 1, resp.Failed)
	assert.Contains(t, resp.Error, "warehouse timeout")

	rec.err = nil
	rec.failed = 0
	resp, err = (&Service{svcCtx: svcCtx}).RecomputeRetention(context.Background())
	require.NoError(t, err)
	assert.Empty(t, resp.Error)
}

func TestDATA005_SampleSourceScopesUsesPlayerAllowlist(t *testing.T) {
	conn := &fakeConn{rows: [][]any{{"game-a", "prod"}, {"game-b", "staging"}}}
	withFakeConn(t, conn)

	since := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	scopes, err := NewRetentionSampleSource().Scopes(context.Background(), since)
	require.NoError(t, err)
	require.Len(t, scopes, 2)
	assert.Equal(t, "game-a", scopes[0].GameID)
	assert.Equal(t, "staging", scopes[1].Env)

	assert.Contains(t, conn.query, "FROM analytics.events")
	assert.Contains(t, conn.query, "GROUP BY game_id, env")
	// The enumeration must restrict to the D2 allowlist: system/ops events
	// never create a cohort.
	assert.Contains(t, conn.query, "event IN (")
	wantArgs := len(contract.PlayerEventVariants()) + 1
	assert.Len(t, conn.args, wantArgs)
	assert.Equal(t, since, conn.args[0])
	for _, arg := range conn.args[1:] {
		evt, ok := arg.(string)
		require.True(t, ok)
		assert.True(t, contract.IsPlayerEvent(evt), "scope enumeration leaked a non-player event %q", evt)
	}
}

func TestDATA005_SampleSourceLoadsVisitsAndCoverage(t *testing.T) {
	last := time.Date(2026, 12, 3, 9, 30, 0, 0, time.UTC)
	conn := &fakeConn{rows: [][]any{
		{"u1", time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)},
		{"u1", last},
		{"u2", time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)},
	}}
	withFakeConn(t, conn)

	from := time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	sample, err := NewRetentionSampleSource().LoadSample(context.Background(),
		retentionScope("game-a", "prod"), time.UTC, from, to)
	require.NoError(t, err)

	require.Len(t, sample.Visits, 3)
	assert.Equal(t, "u1", sample.Visits[0].UserID)
	assert.Equal(t, from, sample.CoveredFrom)
	// Coverage ends at the last event actually read, not at the query bound:
	// observation days past a stalled feed are unavailable, never a fake 0%.
	assert.Equal(t, last, sample.CoveredTo)

	assert.Contains(t, conn.query, "user_id != ''")
	assert.Contains(t, conn.query, "event IN (")
	assert.Len(t, conn.args, len(contract.PlayerEventVariants())+4)
	assert.Equal(t, "game-a", conn.args[0])
	assert.Equal(t, "prod", conn.args[1])
	assert.Equal(t, from, conn.args[2])
	assert.Equal(t, to, conn.args[3])
}

func TestDATA005_SampleSourceEmptyScopeIsNotEmptySuccess(t *testing.T) {
	conn := &fakeConn{rows: nil}
	withFakeConn(t, conn)

	from := time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC)
	sample, err := NewRetentionSampleSource().LoadSample(context.Background(),
		retentionScope("", "prod"), time.UTC, from, from.AddDate(0, 0, 1))
	require.NoError(t, err)
	assert.Empty(t, sample.Visits)
	assert.Empty(t, conn.query, "an unscoped request must not hit the warehouse")
}

func TestDATA005_SampleSourcePropagatesQueryFailure(t *testing.T) {
	conn := &fakeConn{queryErr: errors.New("clickhouse dial refused")}
	withFakeConn(t, conn)

	_, err := NewRetentionSampleSource().LoadSample(context.Background(),
		retentionScope("game-a", "prod"), time.UTC, time.Now().AddDate(0, 0, -1), time.Now())
	require.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "refused"))
}
