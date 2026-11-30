package svc

import (
	"context"
	"log/slog"
	"time"

	"github.com/cuihairu/croupier/internal/db/router"
	"github.com/cuihairu/croupier/internal/model"
	scheduler "github.com/cuihairu/croupier/internal/tasks/scheduler"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
)

// SetReportRunner injects the server-local report execution surface (wired at cmd/server startup;
// it must be called before StartScheduler). nil clears it.
func (ctx *ServiceContext) SetReportRunner(r scheduler.LocalRunner) {
	if ctx == nil {
		return
	}
	ctx.ReportRunner = r
}

// StartScheduler assembles the cron scheduling loop (idempotent: repeated calls return the same instance), but
// does **not start** the loop — the caller itself, after injecting governance hooks (and the shutdown drill hook),
// calls Start(), so the hooks are in place before the first tick (ARCH-017 needs the stuck tick point injected
// before loop startup). It depends on TaskScheduleModel and Dispatcher; once both are ready,
// assembly can proceed; the trigger path reuses async task dispatch, and a failure only logs without affecting the main service.
// Before assembly, seed periodic report schedules (incident-reports §6, idempotent by name); when a
// ReportRunner is injected, schedules with Kind=incident_report execute server-locally.
func (ctx *ServiceContext) StartScheduler() *scheduler.Manager {
	if ctx == nil || ctx.TaskScheduleModel == nil || ctx.Dispatcher == nil {
		return nil
	}
	if ctx.Scheduler != nil {
		return ctx.Scheduler
	}
	// AUD-087: in multiGame mode task_runs is a game model, living in the per-game DB of the
	// schedule's (gameID, env) — terminal-state rechecks route to the game DB by scope.
	// A nil Router (single-DB mode, default for dev/CI) is not injected: the model falls back to its own connection,
	// where task_runs and schedule definitions share the same DB, so behavior is unchanged.
	if ctx.Router != nil {
		ctx.TaskScheduleModel.SetScopeResolver(routerScheduleScopes{r: ctx.Router})
	}
	ctx.seedIncidentReportSchedules()
	ctx.repairMissingNextTriggers()
	mgr := scheduler.NewManager(ctx.TaskScheduleModel, dispatcherAdapter{d: ctx.Dispatcher})
	if ctx.ReportRunner != nil {
		mgr.SetLocalRunner(ctx.ReportRunner)
	}
	ctx.Scheduler = mgr
	slog.Default().Info("task scheduler created", "interval", "30s")
	return mgr
}

// seedIncidentReportSchedules seeds weekly/monthly report schedules (idempotent; the HasTable guard is on the
// model side — in multiGame mode it silently skips when the meta DB has no task_schedules table; report
// schedules are a known limitation of single-DB mode, and multiGame deployments create schedules manually).
func (ctx *ServiceContext) seedIncidentReportSchedules() {
	n, err := model.SeedIncidentReportSchedules(context.Background(), ctx.TaskScheduleModel,
		func(cronExpr string) (time.Time, bool) {
			spec, err := scheduler.ParseCron(cronExpr)
			if err != nil {
				return time.Time{}, false
			}
			return spec.Next(time.Now()), true
		})
	if err != nil {
		slog.Default().Warn("seed incident report schedules failed", "error", err)
		return
	}
	if n > 0 {
		slog.Default().Info("seeded incident report schedules", "count", n)
	}
}

// repairMissingNextTriggers inventories and converges existing dead rows (active with next_triggered_at
// NULL, which ListDue never picks up, AUD-088). Runs once at startup, idempotent; rows with invalid cron
// are reported one by one for manual handling. The svc side injects nextAfter via scheduler.ParseCron (the model
// does not import scheduler, to avoid a cycle, same pattern as seedIncidentReportSchedules).
func (ctx *ServiceContext) repairMissingNextTriggers() {
	res, err := ctx.TaskScheduleModel.RepairMissingNextTrigger(context.Background(),
		func(cronExpr string) (time.Time, bool) {
			spec, err := scheduler.ParseCron(cronExpr)
			if err != nil {
				return time.Time{}, false
			}
			return spec.Next(time.Now()), true
		})
	if err != nil {
		slog.Default().Warn("repair missing next_triggered_at failed", "error", err)
		return
	}
	if len(res.Repaired) > 0 {
		slog.Default().Info("repaired schedules missing next_triggered_at", "count", len(res.Repaired))
	}
	for _, row := range res.Unrepairable {
		slog.Default().Warn("schedule has invalid cron, next_triggered_at left NULL", "schedule", row.ID, "cron", row.CronExpr)
	}
}

// StopScheduler stops the scheduling loop (called on graceful server shutdown; may be nil).
func (ctx *ServiceContext) StopScheduler() {
	if ctx == nil || ctx.Scheduler == nil {
		return
	}
	ctx.Scheduler.Stop()
	slog.Default().Info("task scheduler stopped")
}

// dispatcherAdapter adapts *dispatch.Dispatcher to scheduler.Dispatcher
// (schedule triggers uniformly use structured InvokeRequest to carry metadata).
type dispatcherAdapter struct {
	d interface {
		StartTaskRequest(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error)
	}
}

func (a dispatcherAdapter) StartTask(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error) {
	return a.d.StartTaskRequest(ctx, req)
}

// routerScheduleScopes adapts the per-game router to the model's ScheduleScopeResolver
// (same pattern as cmd/server's routerTaskScopes). Resolution errors must propagate: a "DB lookup failure" in a
// terminal-state recheck must be distinguishable from "record missing / not terminal" — silently swallowing the error and falling back to the meta connection
// makes rechecks under multiGame always report "missing", exactly the defect shape fixed by AUD-087.
type routerScheduleScopes struct {
	r *router.Router
}

func (a routerScheduleScopes) ScopeContext(ctx context.Context, gameID, env string) (context.Context, error) {
	scoped, _, err := a.r.Resolve(ctx, gameID, env)
	return scoped, err
}
