package ops

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/ops/batchop"
	"github.com/cuihairu/croupier/internal/ops/runbook"
	"github.com/cuihairu/croupier/internal/svc"
)

// runbookStore adapts the two model helpers into the engine Store interface.
type runbookStore struct {
	runbooks *model.RunbookModel
	runs     *model.RunbookRunModel
}

func (s *runbookStore) Create(ctx context.Context, rb *model.Runbook) error {
	return s.runbooks.Create(ctx, rb)
}
func (s *runbookStore) Find(ctx context.Context, gameID, env, runbookID string) (*model.Runbook, error) {
	return s.runbooks.Find(ctx, gameID, env, runbookID)
}
func (s *runbookStore) List(ctx context.Context, gameID, env string, limit int) ([]model.Runbook, error) {
	return s.runbooks.List(ctx, gameID, env, limit)
}
func (s *runbookStore) Delete(ctx context.Context, gameID, env, runbookID string) error {
	return s.runbooks.Delete(ctx, gameID, env, runbookID)
}
func (s *runbookStore) CreateRun(ctx context.Context, run *model.RunbookRun) error {
	return s.runs.Create(ctx, run)
}
func (s *runbookStore) FindRun(ctx context.Context, gameID, env, runID string) (*model.RunbookRun, error) {
	return s.runs.Find(ctx, gameID, env, runID)
}
func (s *runbookStore) ListRuns(ctx context.Context, gameID, env, runbookID string, limit int) ([]model.RunbookRun, error) {
	return s.runs.ListByRunbook(ctx, gameID, env, runbookID, limit)
}
func (s *runbookStore) UpdateRunStatus(ctx context.Context, id uint, status string, currentStep int, stepsResultJSON, errMsg string) error {
	return s.runs.UpdateStatus(ctx, id, status, currentStep, stepsResultJSON, errMsg)
}

func (s *runbookStore) ListRunning(ctx context.Context, olderThan time.Time) ([]*model.RunbookRun, error) {
	rows, err := s.runs.ListRunning(ctx, olderThan)
	if err != nil {
		return nil, err
	}
	out := make([]*model.RunbookRun, 0, len(rows))
	for i := range rows {
		out = append(out, &rows[i])
	}
	return out, nil
}

// runbookBatchRunner executes an inline batch step by reusing the OPS-006
// Service surface (create draft + execute, non-dry-run semantics preserved).
type runbookBatchRunner struct{ service *Service }

func (r *runbookBatchRunner) RunBatch(ctx context.Context, gameID, env string, req *batchop.CreateRequest) (*batchop.Result, error) {
	op, err := r.service.BatchOpCreate(ctx, req)
	if err != nil {
		return nil, err
	}
	// Non-dry-run executes on a background ctx (a client disconnect does not
	// cancel the whole batch, matching BatchOpExecute). WithoutCancel derives
	// from the request ctx: values carried by ctx (game DB routing, etc.) are
	// kept, but the lifecycle is unbound from the request (CR-FIX-22).
	bg, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	return r.service.BatchOpExecute(bg, gameID, env, op.BatchID, req.DryRun)
}

// runbookDeployRunner executes a deploy step by reusing the OPS-004 Service
// surface (start/rollback resolution + orchestrator drive).
type runbookDeployRunner struct{ service *Service }

func (r *runbookDeployRunner) StartDeployment(ctx context.Context, deploymentID string) error {
	_, err := r.service.DeploymentStart(ctx, deploymentID)
	return err
}

func (r *runbookDeployRunner) RollbackDeployment(ctx context.Context, deploymentID, rollbackPackageID string) error {
	_, err := r.service.DeploymentRollback(ctx, deploymentID, &DeploymentRollbackRequest{RollbackPackageID: rollbackPackageID})
	return err
}

// runbookOrchestrator wires the OPS-009 engine to the meta DB store and the
// OPS-004/OPS-006 capability runners. Requires the meta DB (schema 0062).
//
// AUD-024: each request call news up a temporary orchestrator; if each started
// its own recovery loop, background goroutines that never exit would leak.
// Therefore a single instance is shared per service lifetime: the first call
// builds the loop via runbookRecoveryOnce and registers it with svcCtx
// (stopped on service exit); later requests reuse it.
func (s *Service) runbookOrchestrator() (*runbook.Orchestrator, error) {
	if s.svcCtx == nil || s.svcCtx.DB == nil {
		return nil, errors.New("runbook store unavailable")
	}
	store := &runbookStore{
		runbooks: model.NewRunbookModel(s.svcCtx.DB),
		runs:     model.NewRunbookRunModel(s.svcCtx.DB),
	}
	auditFn := func(ctx context.Context, gameID, env, event, ref, status string, detail map[string]any) {
		recordOpsAudit(ctx, s.svcCtx, auditEventTypeFromString(event), ref, status, detail)
	}
	s.runbookRecoveryOnce.Do(func() {
		s.runbookRecovery = runbook.NewRecoveryLoop(store)
		s.svcCtx.RegisterCloser(s.runbookRecovery.Stop)
	})
	return runbook.New(store, &runbookBatchRunner{service: s}, &runbookDeployRunner{service: s}, auditFn).
		WithRecovery(s.runbookRecovery), nil
}

// RunbookCreate defines a runbook (persisted, not executed).
func (s *Service) RunbookCreate(ctx context.Context, req *runbook.DefineRequest) (*model.Runbook, error) {
	o, err := s.runbookOrchestrator()
	if err != nil {
		return nil, err
	}
	return o.Define(ctx, req)
}

func (s *Service) RunbookList(ctx context.Context, gameID, env string, limit int) ([]model.Runbook, error) {
	o, err := s.runbookOrchestrator()
	if err != nil {
		return nil, err
	}
	return o.List(ctx, gameID, env, limit)
}

func (s *Service) RunbookGet(ctx context.Context, gameID, env, runbookID string) (*model.Runbook, error) {
	o, err := s.runbookOrchestrator()
	if err != nil {
		return nil, err
	}
	return o.Get(ctx, gameID, env, runbookID)
}

func (s *Service) RunbookDelete(ctx context.Context, gameID, env, runbookID string) error {
	o, err := s.runbookOrchestrator()
	if err != nil {
		return err
	}
	return o.Delete(ctx, gameID, env, runbookID)
}

// RunbookRun executes a runbook once (sequential steps + params). Uses a
// background context so a client disconnect does not cancel the run mid-flight.
func (s *Service) RunbookRun(ctx context.Context, gameID, env, runbookID string, params map[string]string, operator string) (*runbook.RunResult, error) {
	o, err := s.runbookOrchestrator()
	if err != nil {
		return nil, err
	}
	// WithoutCancel derives from the request ctx: a disconnect does not cancel
	// the run, while ctx values (game DB routing, etc.) are kept (CR-FIX-22).
	bg, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	return o.Run(bg, gameID, env, runbookID, params, operator)
}

func (s *Service) RunbookRunGet(ctx context.Context, gameID, env, runID string) (*model.RunbookRun, error) {
	o, err := s.runbookOrchestrator()
	if err != nil {
		return nil, err
	}
	return o.GetRun(ctx, gameID, env, runID)
}

// RunbookStaleRunGrace is the startup recovery grace: only rows whose
// started_at is older than now-minus-grace and still running are converged.
// Runbooks are short-lived orchestrations (steps take seconds), so the grace
// is far longer than a normal run; under multi-instance HA this avoids
// misjudging a run still executing on another instance as leftover. If a
// single runbook legitimately runs longer than this grace, do not rely on
// automatic startup recovery (that is a policy decision requiring manual
// handling).
const RunbookStaleRunGrace = 24 * time.Hour

// RecoverStaleRunbookRuns is the one-time recovery at server startup: it
// converges runbook runs left running from before the previous process
// restart, whose terminal state was never persisted, to failed (the terminal
// result was lost with the process and cannot be honestly reconstructed).
// Returns the number of converged rows. If the DB is unavailable it returns
// the error honestly (the caller at startup just logs a warning).
func RecoverStaleRunbookRuns(ctx context.Context, svcCtx *svc.ServiceContext, olderThan time.Time) (int, error) {
	if svcCtx == nil || svcCtx.DB == nil {
		return 0, errors.New("runbook store unavailable")
	}
	store := &runbookStore{
		runbooks: model.NewRunbookModel(svcCtx.DB),
		runs:     model.NewRunbookRunModel(svcCtx.DB),
	}
	o := runbook.New(store, nil, nil, nil)
	return o.RecoverStaleRuns(ctx, olderThan)
}

// RunbookStaleSweepInterval is the default interval for periodic resweeps of
// leftover running rows. Startup recovery runs only once: leftover rows that
// have not yet exceeded the grace (RunbookStaleRunGrace) at startup are
// skipped, and without a resweep they would stay running forever (AUD-025).
// The periodic resweep guarantees they are converged on the cycle after the
// grace elapses.
const RunbookStaleSweepInterval = time.Hour

// StartRunbookStaleRecoverySweep starts a background periodic resweep derived
// from rootCtx: every interval it re-runs RecoverStaleRunbookRuns
// (olderThan = now-minus-grace) so leftover running rows that had not
// exceeded the grace at startup are converged once the grace elapses
// (AUD-025). The goroutine exits when ctx is canceled; it is not started when
// interval<=0 or the DB is not wired. Under multi-instance HA the grace bound
// is unchanged: runs still executing on another instance are still not
// wrongly converged (their started_at is within the grace, failing the
// olderThan filter).
func StartRunbookStaleRecoverySweep(ctx context.Context, svcCtx *svc.ServiceContext, interval time.Duration) {
	if ctx == nil || svcCtx == nil || svcCtx.DB == nil || interval <= 0 {
		return
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				sweepCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
				n, err := RecoverStaleRunbookRuns(sweepCtx, svcCtx, time.Now().UTC().Add(-RunbookStaleRunGrace))
				cancel()
				if err != nil {
					slog.Default().Warn("runbook stale-run sweep failed", "error", err, "recovered", n)
					continue
				}
				if n > 0 {
					slog.Default().Info("runbook stale-run sweep converged", "recovered", n)
				}
			}
		}
	}()
}

func (s *Service) RunbookRunList(ctx context.Context, gameID, env, runbookID string, limit int) ([]model.RunbookRun, error) {
	o, err := s.runbookOrchestrator()
	if err != nil {
		return nil, err
	}
	return o.ListRuns(ctx, gameID, env, runbookID, limit)
}
