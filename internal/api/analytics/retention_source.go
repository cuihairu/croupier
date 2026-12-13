package analytics

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/analytics/contract"
	retentionpkg "github.com/cuihairu/croupier/internal/analytics/retention"
)

// ---------------------------------------------------------------------------
// RetentionSampleSource (DATA-005): the production bridge from the ingest
// pipeline's raw event table to the retention mechanism.
//
// It implements retentionpkg.ScopeLister and retentionpkg.SampleSource on top of the
// shared warehouse connection, so the retention runner is wired exactly like
// every other analytics reader (no second ClickHouse client, no new config):
//
//	scopes  = the (game, env) pairs that emitted at least one allowlisted
//	          player event inside the lookback window;
//	sample  = that scope's visits (user_id, event_time) over the lookback
//	          window, restricted to the DATA-002 D2 allowlist so system/ops
//	          events never create a cohort.
//
// Coverage honesty (D6): CoveredFrom is the queried window start, while
// CoveredTo is the latest event actually read. If the feed stopped days ago,
// observation days past it come back "unavailable" rather than as a computed
// 0% — a stalled pipeline must not look like zero retention.
//
// Known boundary: analytics.events has no server_id column, so production runs
// are game/env-scoped (Scope.ServerID stays empty). The mechanism keeps
// per-server keys for feeds that do carry a server dimension.
// ---------------------------------------------------------------------------

// RetentionSampleSource reads retention inputs from the analytics warehouse.
type RetentionSampleSource struct {
	// LookbackDays bounds the scope enumeration window; zero uses the
	// runner default so both agree on what "recent" means.
	LookbackDays int
	// Location resolves the D4 business timezone per scope. Nil means UTC.
	Location func(scope retentionpkg.Scope) *time.Location
}

// NewRetentionSampleSource builds the source from the deployment's business
// timezone configuration (ANALYTICS_BUSINESS_TIMEZONES /
// ANALYTICS_BUSINESS_TIMEZONE), the same environment the ingest worker reads,
// so cohorts and daily aggregates bucket days identically.
func NewRetentionSampleSource() *RetentionSampleSource {
	overrides, err := contract.ParseScopeTimezones(os.Getenv("ANALYTICS_BUSINESS_TIMEZONES"))
	if err != nil {
		// Malformed config: keep running on the default timezone instead of
		// refusing to compute; the runner logs its own errors per scope.
		overrides = nil
	}
	defaultTZ := os.Getenv("ANALYTICS_BUSINESS_TIMEZONE")
	return &RetentionSampleSource{
		Location: func(scope retentionpkg.Scope) *time.Location {
			return contract.ScopeLocation(overrides, defaultTZ, scope.GameID, scope.Env)
		},
	}
}

// Scopes lists the (game, env) pairs with allowlisted player events since
// `since`. Rows with an empty game/env are skipped: an unscoped row cannot
// belong to a cohort.
func (s *RetentionSampleSource) Scopes(ctx context.Context, since time.Time) ([]retentionpkg.Scope, error) {
	events := contract.PlayerEventVariants()
	args := make([]any, 0, len(events)+1)
	args = append(args, since.UTC())
	for _, e := range events {
		args = append(args, e)
	}
	rows, err := warehouseQuery(ctx, fmt.Sprintf(`
SELECT game_id, env
FROM analytics.events
WHERE event_time >= ? AND event IN (%s)
GROUP BY game_id, env`, placeholders(len(events))), args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []retentionpkg.Scope
	for rows.Next() {
		var scope retentionpkg.Scope
		if err := rows.Scan(&scope.GameID, &scope.Env); err != nil {
			return nil, fmt.Errorf("scan retention scopes: %w", err)
		}
		scope.GameID = strings.TrimSpace(scope.GameID)
		scope.Env = strings.TrimSpace(scope.Env)
		if scope.GameID == "" || scope.Env == "" {
			continue
		}
		out = append(out, scope)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate retention scopes: %w", err)
	}
	return out, nil
}

// LoadSample reads one scope's visits in [from, to) and its real coverage.
func (s *RetentionSampleSource) LoadSample(ctx context.Context, scope retentionpkg.Scope, loc *time.Location, from, to time.Time) (retentionpkg.Sample, error) {
	if loc == nil {
		loc = time.UTC
	}
	sample := retentionpkg.Sample{CoveredFrom: from, CoveredTo: from}
	if strings.TrimSpace(scope.GameID) == "" || strings.TrimSpace(scope.Env) == "" {
		return sample, nil
	}

	events := contract.PlayerEventVariants()
	args := make([]any, 0, len(events)+4)
	args = append(args, scope.GameID, scope.Env, from.UTC(), to.UTC())
	for _, e := range events {
		args = append(args, e)
	}
	rows, err := warehouseQuery(ctx, fmt.Sprintf(`
SELECT user_id, event_time
FROM analytics.events
WHERE game_id = ? AND env = ? AND event_time >= ? AND event_time < ?
  AND user_id != '' AND event IN (%s)`, placeholders(len(events))), args...)
	if err != nil {
		return sample, err
	}
	defer func() { _ = rows.Close() }()

	var visits []retentionpkg.Visit
	latest := time.Time{}
	for rows.Next() {
		var uid string
		var at time.Time
		if err := rows.Scan(&uid, &at); err != nil {
			return sample, fmt.Errorf("scan retention visits: %w", err)
		}
		uid = strings.TrimSpace(uid)
		if uid == "" {
			continue
		}
		visits = append(visits, retentionpkg.Visit{UserID: uid, At: at})
		if at.After(latest) {
			latest = at
		}
	}
	if err := rows.Err(); err != nil {
		return sample, fmt.Errorf("iterate retention visits: %w", err)
	}

	sample.Visits = visits
	if !latest.IsZero() {
		sample.CoveredTo = latest
	}
	return sample, nil
}

// placeholders renders n comma-separated positional parameters.
func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}
