package executionlog

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"gorm.io/gorm"
)

const defaultSweepInterval = time.Hour

// RetentionConfig holds retention-period settings (R3): 0 = keep forever; when unset, the caller applies a default of 7.
type RetentionConfig struct {
	ExecutionLogDays int
	TaskLogDays      int
	Interval         time.Duration
	// ResolveDays is an optional dynamic retention source (L3 log.retentionDays override, OPEN-ISSUES
	// #54): called once before each Sweep, returning (executionLogDays, taskLogDays); a return value
	// >0 overrides the static fields, <=0 keeps them. When nil, only the static config applies.
	ResolveDays func() (execDays, taskDays int)
	// Router is the per-game database router for multiGame mode; when nil, only the meta database is
	// swept (single-database mode). In multiGame mode execution_logs/task_runs are spread across the
	// per-game databases and must be swept database by database.
	Router     DBRouter
	GameScopes func(ctx context.Context) ([]GameScopeRef, error)
}

// GameScopeRef is a reference to one (gameID, env) physical database.
type GameScopeRef struct {
	GameID string
	Env    string
}

// Retention periodically sweeps payload-level trace data.
//
// Explicit boundary: audit_records (hash-chain audit) are never swept — deleting chain records would
// break audit-chain integrity, and audit metadata is small and usually must be retained longer for compliance.
type Retention struct {
	db  *gorm.DB
	cfg RetentionConfig
	// wg tracks the sweep loop started by Run; Wait lets the wiring layer's Close finish cleanly (after
	// cancel it waits for in-flight sweeps to end, eliminating a teardown vs lazy-open race).
	wg sync.WaitGroup
}

func NewRetention(db *gorm.DB, cfg RetentionConfig) *Retention {
	if cfg.Interval <= 0 {
		cfg.Interval = defaultSweepInterval
	}
	return &Retention{db: db, cfg: cfg}
}

// Run sweeps periodically until ctx is cancelled. Wait blocks on the goroutine's exit.
func (r *Retention) Run(ctx context.Context) {
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		ticker := time.NewTicker(r.cfg.Interval)
		defer ticker.Stop()
		// Sweep once at startup to clear the backlog
		r.sweepLogged(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				r.sweepLogged(ctx)
			}
		}
	}()
}

// Wait blocks until Run's sweep goroutine exits; returns immediately if Run was never called.
func (r *Retention) Wait() {
	if r == nil {
		return
	}
	r.wg.Wait()
}

// effectiveDays composes the retention periods before each sweep: ResolveDays (L3 override) >0 takes precedence over the static config.
func (r *Retention) effectiveDays() (execDays, taskDays int) {
	execDays, taskDays = r.cfg.ExecutionLogDays, r.cfg.TaskLogDays
	if r.cfg.ResolveDays == nil {
		return execDays, taskDays
	}
	d1, d2 := r.cfg.ResolveDays()
	if d1 > 0 {
		execDays = d1
	}
	if d2 > 0 {
		taskDays = d2
	}
	return execDays, taskDays
}

// Sweep runs a single sweep round and returns a summary.
func (r *Retention) Sweep(ctx context.Context) RetentionSummary {
	var summary RetentionSummary
	now := time.Now().UTC()
	execDays, taskDays := r.effectiveDays()
	if execDays > 0 {
		cutoff := now.AddDate(0, 0, -execDays)
		deleted, err := r.sweepExecutionLogs(ctx, cutoff, &summary)
		if err != nil {
			slog.WarnContext(ctx, "execution_logs retention sweep failed", "error", err)
		}
		summary.ExecutionLogsDeleted = deleted
		summary.ExecutionLogCutoff = cutoff
	}
	// AUD-057: a missing meta table no longer short-circuits multiGame — task traces live in the per-game
	// physical databases, so when Router is wired the per-database sweep still runs (missing tables are handled by the per-database guard).
	if taskDays > 0 && (r.taskLogTablesPresent() || r.cfg.Router != nil) {
		cutoff := now.AddDate(0, 0, -taskDays)
		runDeleted, eventDeleted, err := r.sweepTaskLogs(ctx, cutoff, &summary)
		if err != nil {
			slog.WarnContext(ctx, "task log retention sweep failed", "error", err)
		}
		summary.TaskRunsDeleted = runDeleted
		summary.TaskEventsDeleted = eventDeleted
		summary.TaskLogCutoff = cutoff
	}
	return summary
}

// taskLogTablesPresent is the missing-table guard for periodic sweeps: task_runs/task_events are game-domain
// models, and the meta database of trimmed deployments or tests may not have them — in single-database mode a
// missing table means there is no data to sweep and periodic Sweep skips directly (avoiding no-such-table warning
// noise every round). multiGame mode (Router wired) does not use this gate: task traces live in per-game physical
// databases (AUD-057), a missing meta table does not imply missing game tables, and the per-database guard inside
// sweepTaskLogs handles that. Manual PurgeBefore bypasses this guard and still reports missing tables verbatim
// (contract in TestRetentionPurgeBefore_ErrorWings).
func (r *Retention) taskLogTablesPresent() bool {
	return r.db.Migrator().HasTable("task_runs") && r.db.Migrator().HasTable("task_events")
}

// PurgeBefore sweeps trace tables manually (OPEN-ISSUES #54) to any cutoff; scope is "execution"
// (execution_logs only) / "task" (task_runs + task_events) / "all". The multiGame per-game fanout shares
// the Sweep path; audit_records are never swept.
func (r *Retention) PurgeBefore(ctx context.Context, cutoff time.Time, scope string) (RetentionSummary, error) {
	var summary RetentionSummary
	if scope == "execution" || scope == "all" {
		deleted, err := r.sweepExecutionLogs(ctx, cutoff, &summary)
		if err != nil {
			return summary, err
		}
		summary.ExecutionLogsDeleted = deleted
		summary.ExecutionLogCutoff = cutoff
	}
	if scope == "task" || scope == "all" {
		runDeleted, eventDeleted, err := r.sweepTaskLogs(ctx, cutoff, &summary)
		if err != nil {
			summary.TaskRunsDeleted = runDeleted
			return summary, err
		}
		summary.TaskRunsDeleted = runDeleted
		summary.TaskEventsDeleted = eventDeleted
		summary.TaskLogCutoff = cutoff
	}
	return summary, nil
}

// sweepExecutionLogs sweeps execution_logs: single-database mode sweeps the meta database; multiGame sweeps
// every game database (scope by scope) with the meta database as fallback (including historical stray rows).
// Scopes that fail to resolve or delete are recorded in summary.FailedScopes (reporting the failed scopes)
// without interrupting the remaining databases.
func (r *Retention) sweepExecutionLogs(ctx context.Context, cutoff time.Time, summary *RetentionSummary) (int64, error) {
	logModel := model.NewExecutionLogModel(r.db)
	var total int64
	deleted, err := logModel.DeleteBefore(ctx, cutoff, 1000)
	if err != nil {
		return 0, err
	}
	total += deleted
	if r.cfg.Router == nil || r.cfg.GameScopes == nil {
		return total, nil
	}
	scopes, err := r.cfg.GameScopes(ctx)
	if err != nil {
		return total, err
	}
	for _, scope := range scopes {
		gctx, _, err := r.cfg.Router.Resolve(ctx, scope.GameID, scope.Env)
		if err != nil {
			summary.FailedScopes = append(summary.FailedScopes, scopeRefKey(scope))
			continue
		}
		deleted, err := logModel.DeleteBefore(gctx, cutoff, 1000)
		if err != nil {
			slog.WarnContext(ctx, "game execution_logs sweep failed",
				"gameId", scope.GameID, "env", scope.Env, "error", err)
			summary.FailedScopes = append(summary.FailedScopes, scopeRefKey(scope))
			continue
		}
		total += deleted
	}
	return total, nil
}

// sweepTaskLogs sweeps task_runs/task_events. AUD-057 erratum: both are game-domain models, so in
// multiGame mode task traces land in each game's physical database (meta/croupier_meta does not create
// these tables) — single-database mode sweeps meta; multiGame sweeps the matching game database per scope,
// with meta only as a fallback for historical residue (a missing meta table in multiGame is skipped, not a
// failure). A game database missing both tables has nothing to sweep (trimmed databases tolerate the skip);
// scopes that fail to resolve or delete are recorded in summary.FailedScopes.
func (r *Retention) sweepTaskLogs(ctx context.Context, cutoff time.Time, summary *RetentionSummary) (int64, int64, error) {
	var runDeleted, eventDeleted int64
	if r.taskLogTablesPresent() || r.cfg.Router == nil {
		// meta segment: in single-database mode sweep it directly (missing tables surface as driver errors, the
		// PurgeBefore missing-table contract); in multiGame mode meta is a fallback for historical residue.
		rd, err := model.NewTaskRunModel(r.db).DeleteBefore(ctx, cutoff, 1000)
		if err != nil {
			return 0, 0, err
		}
		ed, err := model.NewTaskEventModel(r.db).DeleteBefore(ctx, cutoff, 1000)
		if err != nil {
			return rd, 0, err
		}
		runDeleted, eventDeleted = rd, ed
	}
	if r.cfg.Router == nil || r.cfg.GameScopes == nil {
		return runDeleted, eventDeleted, nil
	}
	scopes, err := r.cfg.GameScopes(ctx)
	if err != nil {
		return runDeleted, eventDeleted, err
	}
	runModel := model.NewTaskRunModel(r.db)
	eventModel := model.NewTaskEventModel(r.db)
	for _, scope := range scopes {
		gctx, gdb, err := r.cfg.Router.Resolve(ctx, scope.GameID, scope.Env)
		if err != nil {
			summary.FailedScopes = append(summary.FailedScopes, scopeRefKey(scope))
			continue
		}
		// A trimmed game database missing both tables = nothing to sweep, skip silently (still attempt when
		// only one table is missing, so sweepable tables get swept and missing tables are reported as failed scopes)
		migrator := gdb.Migrator()
		if !migrator.HasTable("task_runs") && !migrator.HasTable("task_events") {
			continue
		}
		rd, err := runModel.DeleteBefore(gctx, cutoff, 1000)
		if err != nil {
			slog.WarnContext(ctx, "game task_runs sweep failed",
				"gameId", scope.GameID, "env", scope.Env, "error", err)
			summary.FailedScopes = append(summary.FailedScopes, scopeRefKey(scope))
			continue
		}
		runDeleted += rd
		ed, err := eventModel.DeleteBefore(gctx, cutoff, 1000)
		if err != nil {
			slog.WarnContext(ctx, "game task_events sweep failed",
				"gameId", scope.GameID, "env", scope.Env, "error", err)
			summary.FailedScopes = append(summary.FailedScopes, scopeRefKey(scope))
			continue
		}
		eventDeleted += ed
	}
	return runDeleted, eventDeleted, nil
}

func scopeRefKey(scope GameScopeRef) string {
	return scope.GameID + "/" + scope.Env
}

type RetentionSummary struct {
	ExecutionLogsDeleted int64
	TaskRunsDeleted      int64
	TaskEventsDeleted    int64
	ExecutionLogCutoff   time.Time
	TaskLogCutoff        time.Time
	// FailedScopes lists the (gameId, env) scopes that failed to resolve or sweep during the multiGame fanout
	// ("gameId/env"); successful scopes are expressed by delete counts and cutoffs. nil = no failures.
	FailedScopes []string
}

func (r *Retention) sweepLogged(ctx context.Context) {
	summary := r.Sweep(ctx)
	if summary.ExecutionLogsDeleted+summary.TaskRunsDeleted+summary.TaskEventsDeleted > 0 {
		args := []interface{}{
			"executionLogs", summary.ExecutionLogsDeleted,
			"taskRuns", summary.TaskRunsDeleted,
			"taskEvents", summary.TaskEventsDeleted,
		}
		if len(summary.FailedScopes) > 0 {
			args = append(args, "failedScopes", summary.FailedScopes)
		}
		slog.InfoContext(ctx, "retention sweep completed", args...)
	}
	if len(summary.FailedScopes) > 0 {
		// With everything failing, delete counts are 0, but the failed scopes still must be reported (AUD-057)
		slog.WarnContext(ctx, "retention sweep had failed scopes",
			"failedScopes", summary.FailedScopes)
	}
}
