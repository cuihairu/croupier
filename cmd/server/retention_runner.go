package main

import (
	"context"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/analytics/retention"
	analyticsapi "github.com/cuihairu/croupier/internal/api/analytics"
	"github.com/cuihairu/croupier/internal/svc"
)

// startRetentionRunner wires the DATA-005 cohort retention production chain
// into the server process: a periodic recompute (default 24h) plus the manual
// recompute capability the analytics API exposes.
//
// It no-ops when the retention store is missing. When the warehouse is
// disabled (no CLICKHOUSE_DSN) the runner is not wired at all, so the manual
// endpoint reports 503 instead of pretending an empty pass succeeded.
func startRetentionRunner(ctx context.Context, svcCtx *svc.ServiceContext) {
	if svcCtx == nil || svcCtx.RetentionModel == nil {
		return
	}
	source := analyticsapi.NewRetentionSampleSource()
	cfg := retention.RunnerConfig{
		Interval:     retentionIntervalFromEnv(),
		LookbackDays: retentionLookbackFromEnv(),
		Spec:         retention.DefaultSpec(),
		Location: func(scope retention.Scope) *time.Location {
			return source.Location(scope)
		},
	}
	runner := retention.NewRunner(svcCtx.RetentionModel, source, source, cfg)
	svcCtx.RetentionRecomputer = retentionRecomputer{runner: runner}
	go runner.Run(ctx)
	slog.Info("retention runner started",
		"interval", cfg.Interval.String(),
		"lookbackDays", cfg.LookbackDays,
		"clickhouse", strings.TrimSpace(os.Getenv("CLICKHOUSE_DSN")) != "")
}

// retentionRecomputer adapts the runner to the svc.RetentionRecomputer
// interface (primitive counts, no analytics-layer types leaking into svc).
type retentionRecomputer struct{ runner *retention.Runner }

func (r retentionRecomputer) RecomputeRetention(ctx context.Context) (int, int, int, error) {
	report, err := r.runner.RunOnce(ctx)
	return len(report.Scopes), report.Persisted(), report.Failed(), err
}

func retentionIntervalFromEnv() time.Duration {
	if v := strings.TrimSpace(os.Getenv("ANALYTICS_RETENTION_INTERVAL")); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			return d
		}
		slog.Warn("invalid ANALYTICS_RETENTION_INTERVAL; using default", "value", v)
	}
	return retention.DefaultInterval
}

func retentionLookbackFromEnv() int {
	if v := strings.TrimSpace(os.Getenv("ANALYTICS_RETENTION_LOOKBACK_DAYS")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
		slog.Warn("invalid ANALYTICS_RETENTION_LOOKBACK_DAYS; using default", "value", v)
	}
	return retention.DefaultLookbackDays
}
