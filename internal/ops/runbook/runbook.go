// Package runbook implements OPS-009 runbook automation: a parameterized
// ordered step sequence that references OPS-004 deploy capabilities
// (start/rollback) and OPS-006 batch capabilities (config push / restricted
// exec), executed one-click with per-step results and audit.
package runbook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/ops/batchop"
)

// BatchRunner executes an inline batch step (OPS-006). The production adapter
// creates a draft batch then executes it; tests use a fake.
type BatchRunner interface {
	RunBatch(ctx context.Context, gameID, env string, req *batchop.CreateRequest) (*batchop.Result, error)
}

// DeployRunner executes a deploy step (OPS-004). The production adapter
// resolves the deployment + package and drives the deploy orchestrator; the
// engine only needs the outcome (error), not the deployment row.
type DeployRunner interface {
	StartDeployment(ctx context.Context, deploymentID string) error
	RollbackDeployment(ctx context.Context, deploymentID, rollbackPackageID string) error
}

// Store is the runbook persistence surface (model helpers; test-friendly).
type Store interface {
	Create(ctx context.Context, rb *model.Runbook) error
	Find(ctx context.Context, gameID, env, runbookID string) (*model.Runbook, error)
	List(ctx context.Context, gameID, env string, limit int) ([]model.Runbook, error)
	Delete(ctx context.Context, gameID, env, runbookID string) error
	CreateRun(ctx context.Context, run *model.RunbookRun) error
	FindRun(ctx context.Context, gameID, env, runID string) (*model.RunbookRun, error)
	ListRuns(ctx context.Context, gameID, env, runbookID string, limit int) ([]model.RunbookRun, error)
	UpdateRunStatus(ctx context.Context, id uint, status string, currentStep int, stepsResultJSON, errMsg string) error
	// ListRunning returns run rows still running whose started_at is older than olderThan (for
	// startup recovery: take only ones old enough to avoid touching runs another instance is still executing).
	ListRunning(ctx context.Context, olderThan time.Time) ([]*model.RunbookRun, error)
}

// StepSpec is one runbook step. Batch steps (kind batch_exec/batch_push)
// carry labels/agentIds + exec/config payload; deploy steps (kind
// deploy_start/deploy_rollback) carry deploymentId (+ rollbackPackageId).
// String fields may contain {{param}} placeholders substituted at run time.
type StepSpec struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	// ContinueOnFailure keeps later steps running after a step fails (final status partial).
	ContinueOnFailure bool `json:"continueOnFailure"`
	// Batch step fields (OPS-006).
	Labels   map[string]string      `json:"labels,omitempty"`
	AgentIDs []string               `json:"agentIds,omitempty"`
	Exec     *batchop.ExecPayload   `json:"exec,omitempty"`
	Config   *batchop.ConfigPayload `json:"config,omitempty"`
	DryRun   bool                   `json:"dryRun"`
	// Deploy step fields (OPS-004).
	DeploymentID      string `json:"deploymentId,omitempty"`
	RollbackPackageID string `json:"rollbackPackageId,omitempty"`
}

// DefineRequest creates a runbook.
type DefineRequest struct {
	Name        string     `json:"name"`
	Description string     `json:"description"`
	GameID      string     `json:"gameId"`
	Env         string     `json:"env"`
	Steps       []StepSpec `json:"steps"`
	CreatedBy   string     `json:"createdBy"`
}

// StepResult is the outcome of one step within a run.
type StepResult struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Status     string `json:"status"` // success | failed
	Detail     string `json:"detail,omitempty"`
	StartedAt  string `json:"startedAt,omitempty"`
	FinishedAt string `json:"finishedAt,omitempty"`
}

// RunResult is the aggregate outcome of a run.
type RunResult struct {
	RunID       string       `json:"runId"`
	RunbookID   string       `json:"runbookId"`
	Status      string       `json:"status"`
	CurrentStep int          `json:"currentStep"`
	Steps       []StepResult `json:"steps"`
	Error       string       `json:"error,omitempty"`
}

// Orchestrator runs runbooks.
type Orchestrator struct {
	store   Store
	batch   BatchRunner
	deploy  DeployRunner
	auditFn func(ctx context.Context, gameID, env, event, ref, status string, detail map[string]any)
	// recovery is the single background recovery loop (audit finding: each terminal-state persist
	// failure used to spawn an unbounded-retry goroutine, accumulating tasks and periodically hitting
	// the DB under sustained errors — now one shared bounded loop uses a single goroutine regardless
	// of run count). Services should inject the service-lifetime singleton via WithRecovery (AUD-024).
	recovery *RecoveryLoop
}

// New builds an orchestrator. batch/deploy may be nil (steps of that kind then
// fail honestly at run time); auditFn nil skips audit.
//
// New has its own recovery loop; if a service shares it across requests (a per-request temporary
// orchestrator would leave a never-exiting worker, AUD-024), call WithRecovery to inject the shared instance.
func New(store Store, batch BatchRunner, deploy DeployRunner, auditFn func(ctx context.Context, gameID, env, event, ref, status string, detail map[string]any)) *Orchestrator {
	return &Orchestrator{store: store, batch: batch, deploy: deploy, auditFn: auditFn, recovery: NewRecoveryLoop(store)}
}

// WithRecovery makes the orchestrator use an externally (service-lifetime) shared recovery loop (AUD-024).
// The service builds the singleton with NewRecoveryLoop and reuses it across requests, avoiding
// a never-exiting background goroutine per request; call Stop on that instance when the service exits.
func (o *Orchestrator) WithRecovery(r *RecoveryLoop) *Orchestrator {
	if o != nil && r != nil {
		o.recovery = r
	}
	return o
}

// Define validates and persists a runbook.
func (o *Orchestrator) Define(ctx context.Context, req *DefineRequest) (*model.Runbook, error) {
	if o.store == nil {
		return nil, errors.New("runbook: store not initialized")
	}
	if req == nil {
		return nil, errors.New("runbook: define request required")
	}
	gameID := strings.TrimSpace(req.GameID)
	env := strings.TrimSpace(req.Env)
	if gameID == "" || env == "" {
		return nil, errors.New("runbook: gameId and env required")
	}
	if strings.TrimSpace(req.Name) == "" {
		return nil, errors.New("runbook: name required")
	}
	if len(req.Steps) == 0 {
		return nil, errors.New("runbook: at least one step required")
	}
	for i := range req.Steps {
		if err := validateStep(&req.Steps[i]); err != nil {
			return nil, fmt.Errorf("runbook: step %d (%s): %w", i, req.Steps[i].Name, err)
		}
	}
	stepsJSON, err := json.Marshal(req.Steps)
	if err != nil {
		return nil, err
	}
	rb := &model.Runbook{
		RunbookID:   newRunbookID(),
		Name:        strings.TrimSpace(req.Name),
		Description: strings.TrimSpace(req.Description),
		GameID:      gameID,
		Env:         env,
		StepsJSON:   string(stepsJSON),
		CreatedBy:   req.CreatedBy,
		CreatedAt:   time.Now().UTC(),
		UpdatedAt:   time.Now().UTC(),
	}
	if err := o.store.Create(ctx, rb); err != nil {
		return nil, err
	}
	if o.auditFn != nil {
		o.auditFn(ctx, gameID, env, string(audit.EventRunbookCreate), rb.RunbookID, "success", map[string]any{"name": rb.Name, "steps": len(req.Steps)})
	}
	return rb, nil
}

// Get returns a runbook by id.
func (o *Orchestrator) Get(ctx context.Context, gameID, env, runbookID string) (*model.Runbook, error) {
	if o.store == nil {
		return nil, errors.New("runbook: store not initialized")
	}
	return o.store.Find(ctx, gameID, env, runbookID)
}

// List returns recent runbooks in scope.
func (o *Orchestrator) List(ctx context.Context, gameID, env string, limit int) ([]model.Runbook, error) {
	if o.store == nil {
		return nil, errors.New("runbook: store not initialized")
	}
	return o.store.List(ctx, gameID, env, limit)
}

// Delete removes a runbook in scope.
func (o *Orchestrator) Delete(ctx context.Context, gameID, env, runbookID string) error {
	if o.store == nil {
		return errors.New("runbook: store not initialized")
	}
	if err := o.store.Delete(ctx, gameID, env, runbookID); err != nil {
		return err
	}
	if o.auditFn != nil {
		o.auditFn(ctx, gameID, env, string(audit.EventRunbookDelete), runbookID, "success", nil)
	}
	return nil
}

// GetRun returns one run.
func (o *Orchestrator) GetRun(ctx context.Context, gameID, env, runID string) (*model.RunbookRun, error) {
	if o.store == nil {
		return nil, errors.New("runbook: store not initialized")
	}
	return o.store.FindRun(ctx, gameID, env, runID)
}

// ListRuns returns recent runs of a runbook in scope.
func (o *Orchestrator) ListRuns(ctx context.Context, gameID, env, runbookID string, limit int) ([]model.RunbookRun, error) {
	if o.store == nil {
		return nil, errors.New("runbook: store not initialized")
	}
	return o.store.ListRuns(ctx, gameID, env, runbookID, limit)
}

// Run executes a runbook once (sequential steps, params substituted).
// Returns the aggregate result; a step-level failure surfaces in the result,
// not as a top-level error (so the caller can inspect per-step outcomes).
func (o *Orchestrator) Run(ctx context.Context, gameID, env, runbookID string, params map[string]string, operator string) (*RunResult, error) {
	if o.store == nil {
		return nil, errors.New("runbook: store not initialized")
	}
	rb, err := o.store.Find(ctx, gameID, env, runbookID)
	if err != nil {
		return nil, err
	}
	var steps []StepSpec
	if err := json.Unmarshal([]byte(rb.StepsJSON), &steps); err != nil {
		return nil, fmt.Errorf("runbook: decode steps: %w", err)
	}
	if len(steps) == 0 {
		return nil, errors.New("runbook: runbook has no steps")
	}

	paramsJSON, _ := json.Marshal(params)
	run := &model.RunbookRun{
		RunID:      newRunID(),
		RunbookID:  runbookID,
		GameID:     gameID,
		Env:        env,
		ParamsJSON: string(paramsJSON),
		Status:     model.RunbookRunStatusRunning,
		CreatedBy:  operator,
		StartedAt:  time.Now().UTC(),
	}
	if err := o.store.CreateRun(ctx, run); err != nil {
		return nil, err
	}

	result := &RunResult{RunID: run.RunID, RunbookID: runbookID, Status: model.RunbookRunStatusRunning, CurrentStep: 0}
	for i := range steps {
		step := &steps[i]
		result.CurrentStep = i + 1
		sr := StepResult{Name: step.Name, Kind: step.Kind, StartedAt: time.Now().UTC().Format(time.RFC3339)}
		if err := substituteStep(step, params); err != nil {
			sr.Status = "failed"
			sr.FinishedAt = time.Now().UTC().Format(time.RFC3339)
			sr.Detail = err.Error()
			result.Status = model.RunbookRunStatusFailed
			result.Error = err.Error()
			result.Steps = append(result.Steps, sr)
			break
		}
		if err := o.executeStep(ctx, gameID, env, step); err != nil {
			sr.Status = "failed"
			sr.FinishedAt = time.Now().UTC().Format(time.RFC3339)
			sr.Detail = err.Error()
			result.Steps = append(result.Steps, sr)
			if step.ContinueOnFailure {
				result.Status = model.RunbookRunStatusPartial
				// Even partial success records failure info in RunResult.Error (error-column
				// aggregation surface); each step's FinishedAt is set, so the panel can aggregate failed steps by error column.
				if result.Error == "" {
					result.Error = err.Error()
				} else {
					result.Error = result.Error + "; " + err.Error()
				}
				continue
			}
			result.Status = model.RunbookRunStatusFailed
			result.Error = err.Error()
			break
		}
		sr.Status = "success"
		sr.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		result.Steps = append(result.Steps, sr)
	}
	if result.Status == model.RunbookRunStatusRunning {
		result.Status = model.RunbookRunStatusSucceeded
	}
	// Terminal-state persistence must be reliable: reusing a canceled/failed ctx (client disconnect,
	// executeStep cancellation) would leave runbook_runs stuck in running forever if UpdateRunStatus fails
	// (neither restart nor retry converges). Retry persistence with a bounded context independent of
	// the request ctx so the DB is not aborted with the ctx.
	if err := o.persistTerminal(ctx, run.ID, result); err != nil {
		return result, fmt.Errorf("runbook: persist terminal state: %w", err)
	}
	if o.auditFn != nil {
		o.auditFn(ctx, gameID, env, string(audit.EventRunbookRun), runbookID, result.Status, map[string]any{
			"runId": result.RunID, "steps": len(result.Steps), "currentStep": result.CurrentStep,
		})
	}
	return result, nil
}

// persistTerminal writes the terminal state with a bounded context independent of the request ctx,
// retrying at most persistTerminalAttempts times (each with a bounded timeout). If still unwritten
// within the retry window, hand it to the background recovery loop (detached goroutine + exponential
// backoff) to keep writing, so a transient DB outage beyond the retry window does not leave runbook_runs
// stuck in running; the run result is returned and the row converges in the background without data loss.
func (o *Orchestrator) persistTerminal(parent context.Context, runID uint, result *RunResult) error {
	stepsJSON, _ := json.Marshal(result.Steps)
	var lastErr error
	for attempt := 0; attempt < persistTerminalAttempts; attempt++ {
		pctx, cancel := context.WithTimeout(context.WithoutCancel(parent), persistTerminalTimeout)
		err := o.store.UpdateRunStatus(pctx, runID, result.Status, result.CurrentStep, string(stepsJSON), result.Error)
		cancel()
		if err == nil {
			return nil
		}
		lastErr = err
	}
	slog.Warn("runbook: terminal state not persisted after retries; handing off to background recovery",
		"run_id", runID, "status", result.Status, "error", lastErr)
	o.recovery.enqueue(&pendingTerminal{
		runID:       runID,
		status:      result.Status,
		currentStep: result.CurrentStep,
		stepsJSON:   string(stepsJSON),
		errMsg:      result.Error,
	})
	return nil
}

// RecoverStaleRuns is the startup recovery (audit finding: terminal state lived only in in-process
// background retry tasks, so a restart before the DB recovered lost results with no startup recovery,
// leaving already-successful runs stuck in running forever). For running rows left over before startup
// — whose terminal result was lost with the original process and cannot be honestly rebuilt — converge
// them to failed with a recorded reason so rows no longer stay running forever. Callers must pass an
// olderThan bound (usually now minus a grace window) to avoid marking runs another instance still executes under HA; returns the converged row count.
func (o *Orchestrator) RecoverStaleRuns(ctx context.Context, olderThan time.Time) (int, error) {
	if o.store == nil {
		return 0, errors.New("runbook: store not initialized")
	}
	stale, err := o.store.ListRunning(ctx, olderThan)
	if err != nil {
		return 0, fmt.Errorf("runbook: list stale runs: %w", err)
	}
	recovered := 0
	var errs []string
	for _, run := range stale {
		msg := "runbook: run interrupted by process restart before terminal state was persisted; converged to failed on startup recovery"
		if err := o.store.UpdateRunStatus(ctx, run.ID, model.RunbookRunStatusFailed, run.CurrentStep, run.StepsResultJSON, msg); err != nil {
			// Audit finding: a single-row failure must not stop overall recovery — keep converging the
			// remaining stale rows and report aggregated errors at the end, avoiding "partial convergence + caller only warns" leaving permanent running rows.
			errs = append(errs, fmt.Sprintf("run %d: %v", run.ID, err))
			slog.Warn("runbook: stale run recovery failed", "run_id", run.RunID, "id", run.ID, "error", err)
			continue
		}
		slog.Info("runbook: stale run converged to failed", "run_id", run.RunID, "id", run.ID)
		recovered++
	}
	if len(errs) > 0 {
		return recovered, fmt.Errorf("runbook: recover stale runs: %s", strings.Join(errs, "; "))
	}
	return recovered, nil
}

// pendingTerminal is one terminal-state write pending background convergence.
type pendingTerminal struct {
	runID       uint
	status      string
	currentStep int
	stepsJSON   string
	errMsg      string
}

// RecoveryLoop is the shared, bounded background terminal-state recovery loop: no matter how many
// runs accumulate pending convergence, it uses a single goroutine, writes to the DB in batch order,
// with capped exponential backoff and no leak/storm risk. AUD-024: it must be shared per service
// lifetime — the service builds one instance and injects it into orchestrators across requests
// (WithRecovery), calling Stop on exit; otherwise each temporary orchestrator enqueue leaves a
// never-exiting worker.
type RecoveryLoop struct {
	store   Store
	mu      sync.Mutex
	pending map[uint]*pendingTerminal
	wake    chan struct{}
	once    sync.Once
	// AUD-024 stop surface: stop closes stopped to wake the loop to exit and sets done;
	// started records whether the loop has started (stop waits on done only when started).
	stopped  chan struct{}
	done     chan struct{}
	started  atomic.Bool
	stopOnce sync.Once
}

// NewRecoveryLoop builds a shared recovery loop (store persists terminal state).
func NewRecoveryLoop(store Store) *RecoveryLoop {
	return &RecoveryLoop{
		store:   store,
		pending: map[uint]*pendingTerminal{},
		wake:    make(chan struct{}, 1),
		stopped: make(chan struct{}),
		done:    make(chan struct{}),
	}
}

// Stop shuts down the recovery loop and waits for the background goroutine to exit (idempotent).
// If the loop was never started by enqueue it returns directly. Stop does not flush remaining pending
// (unwritten terminal states converge via RecoverStaleRunbookRuns on next startup), avoiding a reliance on a releasing DB pool during shutdown races.
func (r *RecoveryLoop) Stop() {
	if r == nil {
		return
	}
	r.stopOnce.Do(func() {
		close(r.stopped)
		if r.started.Load() {
			<-r.done
		}
	})
}

// enqueue records one pending-convergence terminal write (latest per runID, deduped) and ensures the loop has started.
func (r *RecoveryLoop) enqueue(t *pendingTerminal) {
	r.mu.Lock()
	r.pending[t.runID] = t
	r.mu.Unlock()
	r.once.Do(func() {
		r.started.Store(true)
		go r.loop()
	})
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func (r *RecoveryLoop) loop() {
	backoff := persistTerminalBackoffMin
	for {
		r.mu.Lock()
		if len(r.pending) == 0 {
			r.mu.Unlock()
			select {
			case <-r.wake:
				backoff = persistTerminalBackoffMin
				continue
			case <-r.stopped:
				close(r.done)
				return
			}
		}
		items := make([]*pendingTerminal, 0, len(r.pending))
		for _, t := range r.pending {
			items = append(items, t)
		}
		r.mu.Unlock()

		allOK := true
		for _, t := range items {
			pctx, cancel := context.WithTimeout(context.Background(), persistTerminalTimeout)
			err := r.store.UpdateRunStatus(pctx, t.runID, t.status, t.currentStep, t.stepsJSON, t.errMsg)
			cancel()
			if err != nil {
				allOK = false
				continue
			}
			r.mu.Lock()
			// Audit finding: if a new terminal state for the same runID is enqueued between the snapshot
			// items and here, deleting by runID would delete the new entry too so it never gets written.
			// Delete only when pending still points to this snapshot's same *pendingTerminal (not replaced);
			// otherwise keep the new entry for the next round to converge.
			if cur, ok := r.pending[t.runID]; ok && cur == t {
				delete(r.pending, t.runID)
			}
			r.mu.Unlock()
			slog.Info("runbook: terminal state recovered in background", "run_id", t.runID, "status", t.status)
		}

		r.mu.Lock()
		more := len(r.pending) > 0
		r.mu.Unlock()
		if !more {
			backoff = persistTerminalBackoffMin
			select {
			case <-r.wake:
				continue
			case <-r.stopped:
				close(r.done)
				return
			}
		}
		if allOK {
			backoff = persistTerminalBackoffMin
		}
		select {
		case <-time.After(backoff):
		case <-r.stopped:
			close(r.done)
			return
		}
		if backoff < persistTerminalBackoffMax {
			backoff *= 2
			if backoff > persistTerminalBackoffMax {
				backoff = persistTerminalBackoffMax
			}
		}
	}
}

const (
	// persistTerminalTimeout is the timeout for one terminal-state write.
	persistTerminalTimeout = 5 * time.Second
	// persistTerminalAttempts is the retry count for terminal-state writes (including the first).
	persistTerminalAttempts = 3
	// persistTerminalBackoffMin is the wait before the background recovery loop's first retry.
	persistTerminalBackoffMin = 1 * time.Second
	// persistTerminalBackoffMax caps the background recovery loop's backoff.
	persistTerminalBackoffMax = 30 * time.Second
)

func (o *Orchestrator) executeStep(ctx context.Context, gameID, env string, step *StepSpec) error {
	switch step.Kind {
	case model.RunbookStepBatchExec, model.RunbookStepBatchPush:
		if o.batch == nil {
			return errors.New("runbook: batch runner unavailable")
		}
		req := &batchop.CreateRequest{
			GameID:   gameID,
			Env:      env,
			Labels:   step.Labels,
			AgentIDs: step.AgentIDs,
			DryRun:   step.DryRun,
		}
		if step.Kind == model.RunbookStepBatchExec {
			req.Kind = model.BatchOpKindExec
			req.Exec = step.Exec
		} else {
			req.Kind = model.BatchOpKindConfig
			req.Config = step.Config
		}
		res, err := o.batch.RunBatch(ctx, gameID, env, req)
		if err != nil {
			return err
		}
		if res.Status == model.BatchOpStatusFailed {
			return fmt.Errorf("runbook: batch %s failed (%d failed, %d succeeded)", res.BatchID, res.Failed, res.Succeeded)
		}
		return nil
	case model.RunbookStepDeployStart:
		if o.deploy == nil {
			return errors.New("runbook: deploy runner unavailable")
		}
		return o.deploy.StartDeployment(ctx, step.DeploymentID)
	case model.RunbookStepDeployRollback:
		if o.deploy == nil {
			return errors.New("runbook: deploy runner unavailable")
		}
		return o.deploy.RollbackDeployment(ctx, step.DeploymentID, step.RollbackPackageID)
	default:
		return fmt.Errorf("runbook: unknown step kind %q", step.Kind)
	}
}

func validateStep(step *StepSpec) error {
	if strings.TrimSpace(step.Kind) == "" {
		return errors.New("kind required")
	}
	if step.Name == "" {
		step.Name = step.Kind
	}
	switch step.Kind {
	case model.RunbookStepBatchExec:
		if step.Exec == nil || strings.TrimSpace(step.Exec.Command) == "" {
			return errors.New("batch_exec requires exec.command")
		}
		if len(step.Labels) == 0 && len(step.AgentIDs) == 0 {
			return errors.New("batch_exec requires labels or agentIds")
		}
	case model.RunbookStepBatchPush:
		if step.Config == nil || strings.TrimSpace(step.Config.Path) == "" || step.Config.ContentBase64 == "" {
			return errors.New("batch_push requires config.path and config.contentBase64")
		}
		if len(step.Labels) == 0 && len(step.AgentIDs) == 0 {
			return errors.New("batch_push requires labels or agentIds")
		}
	case model.RunbookStepDeployStart:
		if strings.TrimSpace(step.DeploymentID) == "" {
			return errors.New("deploy_start requires deploymentId")
		}
	case model.RunbookStepDeployRollback:
		if strings.TrimSpace(step.DeploymentID) == "" {
			return errors.New("deploy_rollback requires deploymentId")
		}
		if strings.TrimSpace(step.RollbackPackageID) == "" {
			return errors.New("deploy_rollback requires rollbackPackageId")
		}
	default:
		return fmt.Errorf("unknown step kind %q", step.Kind)
	}
	return nil
}

// substituteStep replaces {{param}} placeholders in string fields with the
// run params. It round-trips through JSON so every string leaf is covered
// (keys are not rewritten; only values).
func substituteStep(step *StepSpec, params map[string]string) error {
	if len(params) == 0 {
		return nil
	}
	raw, err := json.Marshal(step)
	if err != nil {
		return err
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	substituteValue(v, params)
	out, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(out, step)
}

func substituteValue(v any, params map[string]string) {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			x[k] = substituted(val, params)
		}
	case []any:
		for i := range x {
			x[i] = substituted(x[i], params)
		}
	}
}

func substituted(v any, params map[string]string) any {
	switch x := v.(type) {
	case string:
		out := x
		for k, val := range params {
			out = strings.ReplaceAll(out, "{{"+k+"}}", val)
		}
		return out
	case map[string]any:
		substituteValue(x, params)
		return x
	case []any:
		substituteValue(x, params)
		return x
	default:
		return v
	}
}
