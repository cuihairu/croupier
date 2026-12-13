package retention

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// Default scheduling values for the production retention runner. Both are
// operational knobs, not metric definitions: the DATA-001 definitions live in
// Spec.
const (
	// DefaultInterval is how often a periodic recompute runs.
	DefaultInterval = 24 * time.Hour
	// DefaultLookbackDays covers D30 plus the T+3 maturity slack with margin:
	// a cohort older than this cannot gain a new computed window.
	DefaultLookbackDays = 45
)

// ScopeLister enumerates the (game, env, server) scopes that currently have
// analytics data. Implementations read the warehouse, so a scope with no rows
// is never enumerated and cannot fabricate an empty cohort.
type ScopeLister interface {
	Scopes(ctx context.Context, since time.Time) ([]Scope, error)
}

// SampleSource loads the replay sample for one scope. from/to bound the
// business-local days to read; the returned Sample's CoveredFrom/CoveredTo
// must reflect what the feed actually covers, so observation days past the
// last ingested event are unavailable instead of zero.
type SampleSource interface {
	LoadSample(ctx context.Context, scope Scope, loc *time.Location, from, to time.Time) (Sample, error)
}

// RunnerConfig parameterizes the production runner. Zero fields fall back to
// defaults, so a zero config is usable.
type RunnerConfig struct {
	// Interval is the periodic recompute cadence (default DefaultInterval).
	Interval time.Duration
	// LookbackDays bounds how far back each run recomputes (default
	// DefaultLookbackDays).
	LookbackDays int
	// Spec is the metric definition (default DefaultSpec).
	Spec Spec
	// Location resolves the D4 business timezone for a scope. Nil means UTC;
	// a nil result per scope also means UTC.
	Location func(scope Scope) *time.Location
	// Now is swappable for tests (default time.Now).
	Now func() time.Time
}

func (c RunnerConfig) withDefaults() RunnerConfig {
	if c.Interval <= 0 {
		c.Interval = DefaultInterval
	}
	if c.LookbackDays <= 0 {
		c.LookbackDays = DefaultLookbackDays
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	return c
}

// ScopeReport is one scope's outcome within a run. Err is set when that scope
// failed; the run continues with the remaining scopes.
type ScopeReport struct {
	Scope     Scope
	Persisted int
	Err       error
}

// RunReport summarizes one recompute pass.
type RunReport struct {
	StartedAt time.Time
	Finished  time.Time
	Scopes    []ScopeReport
}

// Failed reports how many scopes errored.
func (r RunReport) Failed() int {
	n := 0
	for _, s := range r.Scopes {
		if s.Err != nil {
			n++
		}
	}
	return n
}

// Persisted sums the rows written across scopes.
func (r RunReport) Persisted() int {
	n := 0
	for _, s := range r.Scopes {
		n += s.Persisted
	}
	return n
}

// Runner is the production retention computation loop: enumerate scopes with
// data, load each scope's replay sample from the warehouse, compute, and
// upsert the cohort rows. It is safe to run repeatedly (Backfill is
// idempotent) and safe to trigger manually while the loop runs.
type Runner struct {
	store  Store
	scopes ScopeLister
	source SampleSource
	cfg    RunnerConfig
}

// NewRunner builds a runner. store, scopes and source are required.
func NewRunner(store Store, scopes ScopeLister, source SampleSource, cfg RunnerConfig) *Runner {
	return &Runner{store: store, scopes: scopes, source: source, cfg: cfg.withDefaults()}
}

// RunOnce executes one recompute pass over every enumerated scope.
//
// A scope failure is recorded in the report and does not abort the pass: one
// game with a broken feed must not freeze every other game's retention. The
// returned error is non-nil when any scope failed, so a scheduled caller can
// surface the failure without parsing the report.
func (r *Runner) RunOnce(ctx context.Context) (RunReport, error) {
	now := r.cfg.Now().UTC()
	report := RunReport{StartedAt: now}
	if r.store == nil || r.scopes == nil || r.source == nil {
		return report, errors.New("retention runner: store, scope lister and sample source are required")
	}

	since := now.AddDate(0, 0, -r.cfg.LookbackDays)
	scopes, err := r.scopes.Scopes(ctx, since)
	if err != nil {
		report.Finished = r.cfg.Now().UTC()
		return report, fmt.Errorf("retention runner: list scopes: %w", err)
	}

	var errs []error
	for _, scope := range scopes {
		if err := ctx.Err(); err != nil {
			report.Finished = r.cfg.Now().UTC()
			return report, err
		}
		loc := r.locationFor(scope)
		spec := r.cfg.Spec
		spec.Location = loc
		spec = spec.withDefaults()

		from := startOfDay(since, loc)
		to := now
		sample, loadErr := r.source.LoadSample(ctx, scope, loc, from, to)
		if loadErr != nil {
			report.Scopes = append(report.Scopes, ScopeReport{Scope: scope, Err: loadErr})
			errs = append(errs, fmt.Errorf("%s/%s: load sample: %w", scope.GameID, scope.Env, loadErr))
			continue
		}
		n, backfillErr := Backfill(ctx, r.store, sample, spec, now, scope)
		if backfillErr != nil {
			report.Scopes = append(report.Scopes, ScopeReport{Scope: scope, Err: backfillErr})
			errs = append(errs, fmt.Errorf("%s/%s: backfill: %w", scope.GameID, scope.Env, backfillErr))
			continue
		}
		report.Scopes = append(report.Scopes, ScopeReport{Scope: scope, Persisted: n})
	}
	report.Finished = r.cfg.Now().UTC()
	return report, errors.Join(errs...)
}

// Run executes RunOnce immediately and then every Interval until ctx is done.
// A pass failure is logged, never fatal: the next tick retries.
func (r *Runner) Run(ctx context.Context) {
	interval := r.cfg.Interval
	if interval <= 0 {
		interval = DefaultInterval
	}
	r.runAndLog(ctx)
	tk := time.NewTicker(interval)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			r.runAndLog(ctx)
		}
	}
}

func (r *Runner) runAndLog(ctx context.Context) {
	report, err := r.RunOnce(ctx)
	if err != nil {
		slog.Warn("retention recompute finished with errors",
			"scopes", len(report.Scopes), "failed", report.Failed(),
			"persisted", report.Persisted(), "elapsed", report.Finished.Sub(report.StartedAt).String(), "err", err)
		return
	}
	slog.Info("retention recompute finished",
		"scopes", len(report.Scopes), "persisted", report.Persisted(),
		"elapsed", report.Finished.Sub(report.StartedAt).String())
}

func (r *Runner) locationFor(scope Scope) *time.Location {
	if r.cfg.Location != nil {
		if loc := r.cfg.Location(scope); loc != nil {
			return loc
		}
	}
	return time.UTC
}
