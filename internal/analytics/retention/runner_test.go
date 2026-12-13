package retention

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
)

type fakeScopes struct {
	scopes []Scope
	err    error
	since  time.Time
	calls  int
}

func (f *fakeScopes) Scopes(_ context.Context, since time.Time) ([]Scope, error) {
	f.calls++
	f.since = since
	return f.scopes, f.err
}

type sourceCall struct {
	scope Scope
	loc   *time.Location
	from  time.Time
	to    time.Time
}

type fakeSource struct {
	samples map[string]Sample
	errs    map[string]error
	calls   []sourceCall
}

func scopeID(s Scope) string { return s.GameID + "/" + s.Env }

func (f *fakeSource) LoadSample(_ context.Context, scope Scope, loc *time.Location, from, to time.Time) (Sample, error) {
	f.calls = append(f.calls, sourceCall{scope: scope, loc: loc, from: from, to: to})
	if err := f.errs[scopeID(scope)]; err != nil {
		return Sample{}, err
	}
	return f.samples[scopeID(scope)], nil
}

func newRunnerFixture(t *testing.T) (*Runner, *fakeScopes, *fakeSource, *model.RetentionModel) {
	t.Helper()
	store := newTestStore(t)
	scopes := &fakeScopes{scopes: []Scope{{GameID: "demo", Env: "prod"}}}
	source := &fakeSource{
		samples: map[string]Sample{"demo/prod": matureSample()},
		errs:    map[string]error{},
	}
	cfg := RunnerConfig{
		LookbackDays: 45,
		Now:          func() time.Time { return time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC) },
	}
	return NewRunner(store, scopes, source, cfg), scopes, source, store
}

// The runner is the production entry point: it must enumerate scopes, load
// each sample and persist the same hand-checked rows Backfill produces,
// including the per-window states that make "immature" distinguishable from a
// computed zero (D6).
func TestRunnerRunOncePersistsWindowStates(t *testing.T) {
	runner, scopes, _, store := newRunnerFixture(t)

	report, err := runner.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("run once: %v", err)
	}
	if scopes.calls != 1 {
		t.Fatalf("scope lister calls = %d, want 1", scopes.calls)
	}
	if len(report.Scopes) != 1 || report.Scopes[0].Persisted != 1 {
		t.Fatalf("report = %+v, want one scope with 1 persisted row", report)
	}
	if report.Failed() != 0 {
		t.Fatalf("failed = %d, want 0", report.Failed())
	}

	rows := countRows(t, store)
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	var states []WindowState
	if err := json.Unmarshal(rows[0].WindowStates, &states); err != nil {
		t.Fatalf("unmarshal window_states %s: %v", string(rows[0].WindowStates), err)
	}
	if len(states) != 3 {
		t.Fatalf("states = %+v, want D1/D7/D30", states)
	}
	wantWindows := []int{1, 7, 30}
	wantRates := []float64{0.6, 0.2, 0}
	for i, want := range wantWindows {
		if states[i].Window != want {
			t.Fatalf("states[%d].window = %d, want %d", i, states[i].Window, want)
		}
		if states[i].State != string(StateComputed) {
			t.Fatalf("states[%d].state = %s, want computed", i, states[i].State)
		}
		if states[i].Rate == nil || *states[i].Rate != wantRates[i] {
			t.Fatalf("states[%d].rate = %v, want %v", i, states[i].Rate, wantRates[i])
		}
	}
	if rows[0].Timezone != "UTC" {
		t.Fatalf("timezone = %q, want UTC", rows[0].Timezone)
	}
	if rows[0].ComputedAt == nil || rows[0].ComputedAt.IsZero() {
		t.Fatal("computed_at must be stamped by the runner")
	}
	// The lookback window is anchored on the injected clock.
	wantSince := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	if !scopes.since.Equal(wantSince) {
		t.Fatalf("lookback since = %v, want %v", scopes.since, wantSince)
	}
}

// One game with a broken feed must not freeze every other game's retention.
func TestRunnerScopeFailureIsIsolated(t *testing.T) {
	runner, scopes, source, store := newRunnerFixture(t)
	scopes.scopes = []Scope{{GameID: "demo", Env: "prod"}, {GameID: "beta", Env: "prod"}}
	source.samples["beta/prod"] = matureSample()
	source.errs["beta/prod"] = errors.New("warehouse timeout")

	report, err := runner.RunOnce(context.Background())
	if err == nil {
		t.Fatal("run once must report the failed scope")
	}
	if len(report.Scopes) != 2 {
		t.Fatalf("scopes visited = %d, want 2", len(report.Scopes))
	}
	if report.Failed() != 1 {
		t.Fatalf("failed = %d, want 1", report.Failed())
	}
	if report.Persisted() != 1 {
		t.Fatalf("persisted = %d, want 1 (the healthy scope)", report.Persisted())
	}
	rows := countRows(t, store)
	if len(rows) != 1 || rows[0].GameID != "demo" {
		t.Fatalf("rows = %+v, want the healthy demo row only", rows)
	}
}

func TestRunnerScopeListingFailureAbortsPass(t *testing.T) {
	runner, scopes, _, store := newRunnerFixture(t)
	scopes.scopes = nil
	scopes.err = errors.New("clickhouse unreachable")

	if _, err := runner.RunOnce(context.Background()); err == nil {
		t.Fatal("run once must surface the scope-listing failure")
	}
	if rows := countRows(t, store); len(rows) != 0 {
		t.Fatalf("rows = %d, want 0 (no sample can be trusted)", len(rows))
	}
}

// The business timezone is per scope (D4): the runner resolves it before
// loading the sample and buckets cohort days in it.
func TestRunnerAppliesScopeTimezone(t *testing.T) {
	runner, _, source, store := newRunnerFixture(t)
	shanghai := time.FixedZone("CST", 8*3600)
	runner.cfg.Location = func(Scope) *time.Location { return shanghai }
	runner.cfg.Spec = DefaultSpec()

	// 2026-12-01T20:00Z is 2026-12-02 04:00 in +08:00: the cohort day must be
	// 12-02, not 12-01.
	source.samples["demo/prod"] = Sample{
		Visits: []Visit{
			{UserID: "u1", At: time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)},
			{UserID: "u1", At: time.Date(2026, 12, 3, 20, 0, 0, 0, time.UTC)},
		},
		CoveredFrom: time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC),
		CoveredTo:   time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC),
	}

	report, err := runner.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("run once: %v", err)
	}
	if report.Persisted() != 1 {
		t.Fatalf("persisted = %d, want 1", report.Persisted())
	}
	if got := source.calls[0].loc; got != shanghai {
		t.Fatalf("source location = %v, want the scope timezone", got)
	}
	rows := countRows(t, store)
	if rows[0].Cohort != "2026-12-02" {
		t.Fatalf("cohort = %q, want 2026-12-02 (business-local day)", rows[0].Cohort)
	}
	if rows[0].Timezone != "CST" {
		t.Fatalf("timezone = %q, want CST", rows[0].Timezone)
	}
}

func TestRunnerRequiresDependencies(t *testing.T) {
	if _, err := NewRunner(nil, &fakeScopes{}, &fakeSource{}, RunnerConfig{}).RunOnce(context.Background()); err == nil {
		t.Fatal("a runner without a store must refuse to run")
	}
}

// Immature windows must never be persisted as a computed 0%: an all-immature
// cohort produces no row (the row appears once a window matures), and a
// partially mature cohort records the immature window without a rate.
func TestBackfillWindowStatesDistinguishImmature(t *testing.T) {
	store := newTestStore(t)
	scope := Scope{GameID: "demo", Env: "prod", ServerID: ""}
	sample := matureSample()

	// now = cohort + 8 days: D1 and D7 are mature (7+3=10 > 8? no -> D7 is
	// immature), D1 mature (1+3=4 <= 8). D30 immature.
	n, err := Backfill(context.Background(), store, sample, DefaultSpec(),
		time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC), scope)
	if err != nil {
		t.Fatalf("backfill: %v", err)
	}
	if n != 1 {
		t.Fatalf("persisted = %d, want 1 (D1 computed, later windows pending)", n)
	}
	rows := countRows(t, store)
	var states []WindowState
	if err := json.Unmarshal(rows[0].WindowStates, &states); err != nil {
		t.Fatalf("unmarshal window_states: %v", err)
	}
	if len(states) != 3 {
		t.Fatalf("states = %+v, want all three windows recorded", states)
	}
	if states[0].State != string(StateComputed) || states[0].Rate == nil {
		t.Fatalf("D1 state = %+v, want computed with a rate", states[0])
	}
	for _, i := range []int{1, 2} {
		if states[i].State != string(StateImmature) {
			t.Fatalf("states[%d].state = %s, want immature", i, states[i].State)
		}
		if states[i].Rate != nil {
			t.Fatalf("states[%d].rate = %v, want nil (immature is not 0%%)", i, *states[i].Rate)
		}
	}
	// The legacy projection stays computed-only and aligned with D1.
	var rates []float64
	if err := json.Unmarshal(rows[0].Retention, &rates); err != nil {
		t.Fatalf("unmarshal retention: %v", err)
	}
	if len(rates) != 1 || rates[0] != 0.6 {
		t.Fatalf("legacy rates = %v, want [0.6]", rates)
	}
}
