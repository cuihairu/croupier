// Coverage target: OPS-009 runbook orchestration - definition validation, parameterized step
// sequence execution (batch_exec/batch_push/deploy_start/deploy_rollback), stop on step failure,
// continueOnFailure partial success, parameter substitution, audit triggers.
package runbook_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/ops/batchop"
	"github.com/cuihairu/croupier/internal/ops/runbook"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"time"
)

// fakeStore is an in-memory store for runbooks + runs, recording audits.
type fakeStore struct {
	mu       sync.Mutex
	runbooks map[string]*model.Runbook
	runs     map[string]*model.RunbookRun
	nextID   uint
	audited  []string
	// updateRunStatusErrFails fails the first N terminal writes (review finding 865 retry regression).
	updateRunStatusErrFails int
}

// selectiveFailStore wraps fakeStore, erroring once for a specified ID's UpdateRunStatus
// and delegating the rest, to verify a single-row failure does not interrupt convergence.
type selectiveFailStore struct {
	*fakeStore
	failID uint
	failed bool
}

func (s *selectiveFailStore) UpdateRunStatus(ctx context.Context, id uint, status string, currentStep int, stepsResultJSON, errMsg string) error {
	if id == s.failID && !s.failed {
		s.failed = true
		return errors.New("db down for this run")
	}
	return s.fakeStore.UpdateRunStatus(ctx, id, status, currentStep, stepsResultJSON, errMsg)
}

func newFakeStore() *fakeStore {
	return &fakeStore{runbooks: map[string]*model.Runbook{}, runs: map[string]*model.RunbookRun{}}
}

func (s *fakeStore) Create(_ context.Context, rb *model.Runbook) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	rb.ID = s.nextID
	s.runbooks[rb.RunbookID] = rb
	return nil
}

func (s *fakeStore) Find(_ context.Context, gameID, env, runbookID string) (*model.Runbook, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rb, ok := s.runbooks[runbookID]
	if !ok || rb.GameID != gameID || rb.Env != env {
		return nil, errors.New("not found")
	}
	return rb, nil
}

func (s *fakeStore) List(_ context.Context, gameID, env string, limit int) ([]model.Runbook, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []model.Runbook
	for _, rb := range s.runbooks {
		if rb.GameID == gameID && rb.Env == env {
			out = append(out, *rb)
		}
	}
	return out, nil
}

func (s *fakeStore) Delete(_ context.Context, gameID, env, runbookID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rb, ok := s.runbooks[runbookID]
	if !ok || rb.GameID != gameID || rb.Env != env {
		return errors.New("not found")
	}
	delete(s.runbooks, runbookID)
	return nil
}

func (s *fakeStore) CreateRun(_ context.Context, run *model.RunbookRun) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	run.ID = s.nextID
	s.runs[run.RunID] = run
	return nil
}

func (s *fakeStore) FindRun(_ context.Context, gameID, env, runID string) (*model.RunbookRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	run, ok := s.runs[runID]
	if !ok || run.GameID != gameID || run.Env != env {
		return nil, errors.New("not found")
	}
	return run, nil
}

func (s *fakeStore) ListRuns(_ context.Context, gameID, env, runbookID string, limit int) ([]model.RunbookRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []model.RunbookRun
	for _, run := range s.runs {
		if run.GameID == gameID && run.Env == env && run.RunbookID == runbookID {
			out = append(out, *run)
		}
	}
	return out, nil
}

func (s *fakeStore) UpdateRunStatus(_ context.Context, id uint, status string, currentStep int, stepsResultJSON, errMsg string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.updateRunStatusErrFails > 0 {
		s.updateRunStatusErrFails--
		return errors.New("db down")
	}
	for _, run := range s.runs {
		if run.ID == id {
			run.Status = status
			run.CurrentStep = currentStep
			run.StepsResultJSON = stepsResultJSON
			run.Error = errMsg
			now := time.Now().UTC()
			run.FinishedAt = &now
			return nil
		}
	}
	return errors.New("run not found")
}

func (s *fakeStore) ListRunning(_ context.Context, olderThan time.Time) ([]*model.RunbookRun, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*model.RunbookRun
	for _, run := range s.runs {
		if run.Status == model.RunbookRunStatusRunning && run.StartedAt.Before(olderThan) {
			out = append(out, run)
		}
	}
	return out, nil
}

// fakeBatch records received CreateRequests, can inject failure/error.
type fakeBatch struct {
	mu   sync.Mutex
	got  []*batchop.CreateRequest
	fail bool // aggregate failure (res.Status=failed)
	err  error
}

func (f *fakeBatch) RunBatch(_ context.Context, _ string, _ string, req *batchop.CreateRequest) (*batchop.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, req)
	if f.err != nil {
		return nil, f.err
	}
	if f.fail {
		return &batchop.Result{BatchID: "b-fail", Status: model.BatchOpStatusFailed, Targets: 1, Failed: 1}, nil
	}
	return &batchop.Result{BatchID: "b-ok", Status: model.BatchOpStatusCompleted, Targets: 1, Succeeded: 1}, nil
}

func (f *fakeBatch) requests() []*batchop.CreateRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.got
}

// fakeDeploy records deployment actions, can inject error.
type fakeDeploy struct {
	mu       sync.Mutex
	starts   []string
	rolls    []string
	startErr error
}

func (f *fakeDeploy) StartDeployment(_ context.Context, deploymentID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.starts = append(f.starts, deploymentID)
	return f.startErr
}

func (f *fakeDeploy) RollbackDeployment(_ context.Context, deploymentID, rollbackPackageID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rolls = append(f.rolls, deploymentID+"/"+rollbackPackageID)
	return nil
}

func auditRecorder(s *fakeStore) func(context.Context, string, string, string, string, string, map[string]any) {
	return func(_ context.Context, _ string, _ string, event, _ string, _ string, _ map[string]any) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.audited = append(s.audited, event)
	}
}

func execStep(name, command string) runbook.StepSpec {
	return runbook.StepSpec{Name: name, Kind: model.RunbookStepBatchExec,
		Exec: &batchop.ExecPayload{Command: command}, Labels: map[string]string{"role": "game"}}
}

// TestDefine_PersistsAndAudits defines a valid runbook: persist + audit create.
func TestDefine_PersistsAndAudits(t *testing.T) {
	store := newFakeStore()
	o := runbook.New(store, nil, nil, auditRecorder(store))
	rb, err := o.Define(context.Background(), &runbook.DefineRequest{
		Name: "restart fleet", GameID: "game1", Env: "prod",
		Steps: []runbook.StepSpec{execStep("restart", "systemctl restart game")},
	})
	require.NoError(t, err)
	assert.NotEmpty(t, rb.RunbookID)
	assert.Equal(t, "game1", rb.GameID)
	assert.Equal(t, "prod", rb.Env)
	got, err := o.Get(context.Background(), "game1", "prod", rb.RunbookID)
	require.NoError(t, err)
	assert.Equal(t, rb.Name, got.Name)
	store.mu.Lock()
	defer store.mu.Unlock()
	assert.Contains(t, store.audited, "runbook.create")
}

// TestDefine_Validation rejects invalid definitions one by one.
func TestDefine_Validation(t *testing.T) {
	o := runbook.New(newFakeStore(), nil, nil, nil)
	base := runbook.DefineRequest{Name: "x", GameID: "g", Env: "e", Steps: []runbook.StepSpec{execStep("s", "cmd")}}

	cases := []struct {
		name string
		mut  func(*runbook.DefineRequest)
		want string
	}{
		{"no name", func(r *runbook.DefineRequest) { r.Name = "" }, "name required"},
		{"no game", func(r *runbook.DefineRequest) { r.GameID = "" }, "gameId and env required"},
		{"no env", func(r *runbook.DefineRequest) { r.Env = "" }, "gameId and env required"},
		{"no steps", func(r *runbook.DefineRequest) { r.Steps = nil }, "at least one step required"},
		{"empty kind", func(r *runbook.DefineRequest) { r.Steps[0].Kind = "" }, "kind required"},
		{"unknown kind", func(r *runbook.DefineRequest) { r.Steps[0].Kind = "nope" }, "unknown step kind"},
		{"exec no command", func(r *runbook.DefineRequest) {
			r.Steps[0].Kind = model.RunbookStepBatchExec
			r.Steps[0].Exec = &batchop.ExecPayload{}
		}, "exec.command"},
		{"exec no selectors", func(r *runbook.DefineRequest) {
			r.Steps[0].Kind = model.RunbookStepBatchExec
			r.Steps[0].Exec = &batchop.ExecPayload{Command: "cmd"}
			r.Steps[0].Labels = nil
			r.Steps[0].AgentIDs = nil
		}, "labels or agentIds"},
		{"push no content", func(r *runbook.DefineRequest) {
			r.Steps[0].Kind = model.RunbookStepBatchPush
			r.Steps[0].Exec = nil
			r.Steps[0].Config = &batchop.ConfigPayload{Path: "/etc/x"}
			r.Steps[0].Labels = map[string]string{"role": "game"}
		}, "config.path and config.contentBase64"},
		{"deploy_start no id", func(r *runbook.DefineRequest) {
			r.Steps[0].Kind = model.RunbookStepDeployStart
			r.Steps[0].Exec = nil
			r.Steps[0].DeploymentID = ""
		}, "deploymentId"},
		{"deploy_rollback no pkg", func(r *runbook.DefineRequest) {
			r.Steps[0].Kind = model.RunbookStepDeployRollback
			r.Steps[0].Exec = nil
			r.Steps[0].DeploymentID = "d1"
			r.Steps[0].RollbackPackageID = ""
		}, "rollbackPackageId"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := base
			req.Steps = append([]runbook.StepSpec{}, base.Steps...)
			c.mut(&req)
			_, err := o.Define(context.Background(), &req)
			require.Error(t, err)
			assert.Contains(t, err.Error(), c.want)
		})
	}
}

// TestRun_AllSucceed: all three steps succeed -> succeeded + audit run.
func TestRun_AllSucceed(t *testing.T) {
	store := newFakeStore()
	batch := &fakeBatch{}
	deploy := &fakeDeploy{}
	o := runbook.New(store, batch, deploy, auditRecorder(store))
	rb, err := o.Define(context.Background(), &runbook.DefineRequest{
		Name: "rollout", GameID: "g", Env: "e",
		Steps: []runbook.StepSpec{
			execStep("restart", "systemctl restart game"),
			{Name: "start", Kind: model.RunbookStepDeployStart, DeploymentID: "dep-1"},
			{Name: "push", Kind: model.RunbookStepBatchPush,
				Config: &batchop.ConfigPayload{Path: "/etc/x", ContentBase64: "aGk="}, Labels: map[string]string{"role": "game"}},
		},
	})
	require.NoError(t, err)
	res, err := o.Run(context.Background(), "g", "e", rb.RunbookID, nil, "admin")
	require.NoError(t, err)
	assert.Equal(t, model.RunbookRunStatusSucceeded, res.Status)
	assert.Equal(t, 3, res.CurrentStep)
	require.Len(t, res.Steps, 3)
	for _, s := range res.Steps {
		assert.Equal(t, "success", s.Status)
	}
	require.Len(t, batch.requests(), 2)
	assert.Equal(t, model.BatchOpKindExec, batch.requests()[0].Kind)
	assert.Equal(t, model.BatchOpKindConfig, batch.requests()[1].Kind)
	require.Len(t, deploy.starts, 1)
	assert.Equal(t, "dep-1", deploy.starts[0])
	store.mu.Lock()
	defer store.mu.Unlock()
	assert.Contains(t, store.audited, "runbook.run")
}

// TestRun_BatchFailStops: an aggregate-failed step stops later steps, terminal state failed.
func TestRun_BatchFailStops(t *testing.T) {
	store := newFakeStore()
	batch := &fakeBatch{fail: true}
	deploy := &fakeDeploy{}
	o := runbook.New(store, batch, deploy, nil)
	rb, err := o.Define(context.Background(), &runbook.DefineRequest{
		Name: "r", GameID: "g", Env: "e",
		Steps: []runbook.StepSpec{
			execStep("restart", "systemctl restart game"),
			{Name: "start", Kind: model.RunbookStepDeployStart, DeploymentID: "dep-1"},
		},
	})
	require.NoError(t, err)
	res, err := o.Run(context.Background(), "g", "e", rb.RunbookID, nil, "admin")
	require.NoError(t, err)
	assert.Equal(t, model.RunbookRunStatusFailed, res.Status)
	assert.Equal(t, 1, res.CurrentStep, "failed step stops before deploy")
	assert.Equal(t, "failed", res.Steps[0].Status)
	assert.Empty(t, deploy.starts, "later step must not run")
}

// TestRun_BatchErrStops: runner error -> failed.
func TestRun_BatchErrStops(t *testing.T) {
	store := newFakeStore()
	o := runbook.New(store, &fakeBatch{err: errors.New("boom")}, nil, nil)
	rb, err := o.Define(context.Background(), &runbook.DefineRequest{
		Name: "r", GameID: "g", Env: "e", Steps: []runbook.StepSpec{execStep("s", "cmd")},
	})
	require.NoError(t, err)
	res, err := o.Run(context.Background(), "g", "e", rb.RunbookID, nil, "admin")
	require.NoError(t, err)
	assert.Equal(t, model.RunbookRunStatusFailed, res.Status)
	assert.Equal(t, "failed", res.Steps[0].Status)
}

// TestRun_ContinueOnFailure: failed step with continueOnFailure -> partial, later steps still run.
func TestRun_ContinueOnFailure(t *testing.T) {
	store := newFakeStore()
	deploy := &fakeDeploy{}
	o := runbook.New(store, &fakeBatch{fail: true}, deploy, nil)
	rb, err := o.Define(context.Background(), &runbook.DefineRequest{
		Name: "r", GameID: "g", Env: "e",
		Steps: []runbook.StepSpec{
			{Name: "restart", Kind: model.RunbookStepBatchExec, ContinueOnFailure: true,
				Exec: &batchop.ExecPayload{Command: "x"}, Labels: map[string]string{"role": "game"}},
			{Name: "start", Kind: model.RunbookStepDeployStart, DeploymentID: "dep-1"},
		},
	})
	require.NoError(t, err)
	res, err := o.Run(context.Background(), "g", "e", rb.RunbookID, nil, "admin")
	require.NoError(t, err)
	assert.Equal(t, model.RunbookRunStatusPartial, res.Status)
	assert.Equal(t, "failed", res.Steps[0].Status)
	assert.Equal(t, "success", res.Steps[1].Status)
	require.Len(t, deploy.starts, 1)
}

// TestRun_ContinueOnFailure_PersistsErrorAndFinishedAt (review finding 864):
// A partial run must write failure info into RunResult.Error and set FinishedAt on
// the failed step so the panel can aggregate by the error column (previously only step detail carried the message).
func TestRun_ContinueOnFailure_PersistsErrorAndFinishedAt(t *testing.T) {
	store := newFakeStore()
	o := runbook.New(store, &fakeBatch{fail: true}, nil, nil)
	rb, err := o.Define(context.Background(), &runbook.DefineRequest{
		Name: "r", GameID: "g", Env: "e",
		Steps: []runbook.StepSpec{
			{Name: "restart", Kind: model.RunbookStepBatchExec, ContinueOnFailure: true,
				Exec: &batchop.ExecPayload{Command: "x"}, Labels: map[string]string{"role": "game"}},
		},
	})
	require.NoError(t, err)
	res, err := o.Run(context.Background(), "g", "e", rb.RunbookID, nil, "admin")
	require.NoError(t, err)
	assert.Equal(t, model.RunbookRunStatusPartial, res.Status)
	require.Len(t, res.Steps, 1)
	assert.Equal(t, "failed", res.Steps[0].Status)
	assert.NotEmpty(t, res.Steps[0].FinishedAt, "失败步必须写 FinishedAt")
	assert.NotEmpty(t, res.Error, "partial 必须写 RunResult.Error")
	store.mu.Lock()
	run := store.runs[res.RunID]
	store.mu.Unlock()
	require.NotNil(t, run)
	assert.Equal(t, model.RunbookRunStatusPartial, run.Status)
	assert.NotEmpty(t, run.Error, "落库 error 列非空")
}

// TestRun_TerminalPersistRetries (review finding 865): a failed terminal persistence (e.g. client
// disconnect cancels ctx) must retry instead of leaving the run running forever; after a
// successful retry the status is terminal with no error returned.
func TestRun_TerminalPersistRetries(t *testing.T) {
	store := newFakeStore()
	store.updateRunStatusErrFails = 1
	o := runbook.New(store, &fakeBatch{}, nil, nil)
	rb, err := o.Define(context.Background(), &runbook.DefineRequest{
		Name: "r", GameID: "g", Env: "e",
		Steps: []runbook.StepSpec{{Name: "s", Kind: model.RunbookStepBatchExec,
			Exec: &batchop.ExecPayload{Command: "x"}, Labels: map[string]string{"role": "game"}}},
	})
	require.NoError(t, err)
	// Client disconnect: request ctx is canceled, terminal state must still persist.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := o.Run(ctx, "g", "e", rb.RunbookID, nil, "admin")
	require.NoError(t, err)
	assert.Equal(t, model.RunbookRunStatusSucceeded, res.Status)
}

// TestRun_TerminalPersistHandsOffToBackground (review finding 884): when all 3 inline retries fail
// (brief DB outage past the retry window), the run must not stay running forever - persistTerminal
// hands off to the background recovery loop to keep writing, Run returns results normally (no error
// dropping results as 500), and the row converges to a terminal state in the background.
func TestRun_TerminalPersistHandsOffToBackground(t *testing.T) {
	store := newFakeStore()
	// Exactly equal to inline retry count (persistTerminalAttempts=3): all 3 inline fail,
	// background recovery loop succeeds on its first retry.
	store.updateRunStatusErrFails = 3
	o := runbook.New(store, &fakeBatch{}, nil, nil)
	rb, err := o.Define(context.Background(), &runbook.DefineRequest{
		Name: "r", GameID: "g", Env: "e",
		Steps: []runbook.StepSpec{{Name: "s", Kind: model.RunbookStepBatchExec,
			Exec: &batchop.ExecPayload{Command: "x"}, Labels: map[string]string{"role": "game"}}},
	})
	require.NoError(t, err)

	// Run results return as usual: persistTerminal no longer throws "write failure" as an error and drops results.
	res, err := o.Run(context.Background(), "g", "e", rb.RunbookID, nil, "admin")
	require.NoError(t, err)
	assert.Equal(t, model.RunbookRunStatusSucceeded, res.Status)

	// Background recovery loop converges the row to terminal state after backoff (1s start backoff, within 5s).
	require.Eventually(t, func() bool {
		store.mu.Lock()
		defer store.mu.Unlock()
		run := store.runs[res.RunID]
		return run != nil && run.Status == model.RunbookRunStatusSucceeded
	}, 5*time.Second, 50*time.Millisecond, "runbook_runs 必须在后台收敛到终态，不得永久停留 running")
}

// TestRun_ParamSubstitution: step string fields {{param}} are substituted before the run.
func TestRun_ParamSubstitution(t *testing.T) {
	store := newFakeStore()
	batch := &fakeBatch{}
	deploy := &fakeDeploy{}
	o := runbook.New(store, batch, deploy, nil)
	rb, err := o.Define(context.Background(), &runbook.DefineRequest{
		Name: "r", GameID: "g", Env: "e",
		Steps: []runbook.StepSpec{
			{Name: "restart", Kind: model.RunbookStepBatchExec,
				Exec:   &batchop.ExecPayload{Command: "{{cmd}}", Args: []string{"{{arg}}"}},
				Labels: map[string]string{"role": "{{role}}"}, AgentIDs: []string{"{{agent}}"}, DryRun: true},
			{Name: "start", Kind: model.RunbookStepDeployStart, DeploymentID: "{{deployment_id}}"},
		},
	})
	require.NoError(t, err)
	res, err := o.Run(context.Background(), "g", "e", rb.RunbookID,
		map[string]string{"cmd": "systemctl", "arg": "restart game", "role": "web", "agent": "ag-1", "deployment_id": "dep-9"}, "admin")
	require.NoError(t, err)
	assert.Equal(t, model.RunbookRunStatusSucceeded, res.Status)
	reqs := batch.requests()
	require.Len(t, reqs, 1)
	assert.Equal(t, "systemctl", reqs[0].Exec.Command)
	assert.Equal(t, []string{"restart game"}, reqs[0].Exec.Args)
	assert.Equal(t, "web", reqs[0].Labels["role"])
	assert.Equal(t, []string{"ag-1"}, reqs[0].AgentIDs)
	assert.True(t, reqs[0].DryRun)
	require.Len(t, deploy.starts, 1)
	assert.Equal(t, "dep-9", deploy.starts[0])
}

// TestRun_JsonInjectSafe: params with JSON structural characters are substituted only as string values, never escaping structure.
func TestRun_JsonInjectSafe(t *testing.T) {
	store := newFakeStore()
	batch := &fakeBatch{}
	o := runbook.New(store, batch, nil, nil)
	rb, err := o.Define(context.Background(), &runbook.DefineRequest{
		Name: "r", GameID: "g", Env: "e",
		Steps: []runbook.StepSpec{{Name: "s", Kind: model.RunbookStepBatchExec,
			Exec: &batchop.ExecPayload{Command: "{{cmd}}"}, Labels: map[string]string{"role": "game"}}},
	})
	require.NoError(t, err)
	_, err = o.Run(context.Background(), "g", "e", rb.RunbookID,
		map[string]string{"cmd": "a\"}; DROP TABLE x; --"}, "admin")
	require.NoError(t, err)
	req := batch.requests()[0]
	assert.Equal(t, `a"}; DROP TABLE x; --`, req.Exec.Command)
	// Step payload is still valid JSON (structure intact)
	rb2, _ := o.Get(context.Background(), "g", "e", rb.RunbookID)
	var steps []runbook.StepSpec
	require.NoError(t, json.Unmarshal([]byte(rb2.StepsJSON), &steps))
	assert.Len(t, steps, 1)
}

// TestRun_UnknownKind: an unknown kind in the DB (inserted bypassing Define validation) -> step fails honestly.
func TestRun_UnknownKind(t *testing.T) {
	store := newFakeStore()
	o := runbook.New(store, &fakeBatch{}, nil, nil)
	// Define rejects unknown kinds; direct insert simulates legacy/external bad data.
	rb := &model.Runbook{RunbookID: "rb-bad", Name: "bad", GameID: "g", Env: "e",
		StepsJSON: `[{"name":"s","kind":"nope"}]`, CreatedBy: "admin"}
	require.NoError(t, store.Create(context.Background(), rb))
	res, err := o.Run(context.Background(), "g", "e", rb.RunbookID, nil, "admin")
	require.NoError(t, err)
	assert.Equal(t, model.RunbookRunStatusFailed, res.Status)
	assert.Contains(t, res.Steps[0].Detail, "unknown step kind")
}

// TestRun_DeployNilRunner: no deploy runner wired -> step fails honestly.
func TestRun_DeployNilRunner(t *testing.T) {
	store := newFakeStore()
	o := runbook.New(store, nil, nil, nil)
	rb, err := o.Define(context.Background(), &runbook.DefineRequest{
		Name: "r", GameID: "g", Env: "e",
		Steps: []runbook.StepSpec{{Name: "start", Kind: model.RunbookStepDeployStart, DeploymentID: "dep-1"}},
	})
	require.NoError(t, err)
	res, err := o.Run(context.Background(), "g", "e", rb.RunbookID, nil, "admin")
	require.NoError(t, err)
	assert.Equal(t, model.RunbookRunStatusFailed, res.Status)
	assert.Contains(t, res.Steps[0].Detail, "deploy runner unavailable")
}

// TestDelete_NotExist: deleting a nonexistent runbook reports not found.
func TestDelete_NotExist(t *testing.T) {
	o := runbook.New(newFakeStore(), nil, nil, nil)
	err := o.Delete(context.Background(), "g", "e", "rb-nope")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not found")
}

// TestRun_StoreNil: uninitialized store reports an error.
func TestRun_StoreNil(t *testing.T) {
	o := runbook.New(nil, nil, nil, nil)
	_, err := o.Run(context.Background(), "g", "e", "rb", nil, "admin")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not initialized")
}

// TestRun_RecoverStaleRuns (review finding 895): terminal states live only in in-process retry
// tasks, so a restart before DB recovery loses results with no startup recovery and succeeded runs
// stay running forever. Startup recovery must converge leftover running rows to failed (results are
// lost with the process, cannot be honestly rebuilt) and only sufficiently old rows (HA-safe).
func TestRun_RecoverStaleRuns(t *testing.T) {
	store := newFakeStore()
	o := runbook.New(store, &fakeBatch{}, nil, nil)
	rb, err := o.Define(context.Background(), &runbook.DefineRequest{
		Name: "r", GameID: "g", Env: "e",
		Steps: []runbook.StepSpec{{Name: "s", Kind: model.RunbookStepBatchExec,
			Exec: &batchop.ExecPayload{Command: "x"}, Labels: map[string]string{"role": "game"}}},
	})
	require.NoError(t, err)

	// Simulate: run starts (running), terminal persistence never succeeded, process restarts.
	run := &model.RunbookRun{
		RunID: "run-stale", RunbookID: rb.RunbookID, GameID: "g", Env: "e",
		Status: model.RunbookRunStatusRunning, StartedAt: time.Now().UTC().Add(-48 * time.Hour),
	}
	require.NoError(t, store.CreateRun(context.Background(), run))

	// Another instance still "in-flight": new enough, must not be wrongly converged.
	fresh := &model.RunbookRun{
		RunID: "run-fresh", RunbookID: rb.RunbookID, GameID: "g", Env: "e",
		Status: model.RunbookRunStatusRunning, StartedAt: time.Now().UTC(),
	}
	require.NoError(t, store.CreateRun(context.Background(), fresh))

	// Startup recovery: only converge leftover rows with started_at < now-24h.
	n, err := o.RecoverStaleRuns(context.Background(), time.Now().UTC().Add(-24*time.Hour))
	require.NoError(t, err)
	require.Equal(t, 1, n, "只收敛足够旧的遗留运行")

	store.mu.Lock()
	defer store.mu.Unlock()
	require.Equal(t, model.RunbookRunStatusFailed, store.runs["run-stale"].Status, "遗留运行必须收敛为 failed")
	require.Contains(t, store.runs["run-stale"].Error, "interrupted by process restart")
	require.NotNil(t, store.runs["run-stale"].FinishedAt, "收敛必须写 finished_at")
	require.Equal(t, model.RunbookRunStatusRunning, store.runs["run-fresh"].Status, "在途运行不得被误收敛")
}

// Review finding 904 (regression): RecoverStaleRuns returned immediately when any row's UpdateRunStatus
// failed, leaving later running rows unconverged until the next restart - partial convergence instead of
// aggregating errors. The fix keeps a single-row failure from interrupting the batch: other rows still
// converge to failed and the count is returned with aggregated errors (no permanently running rows).
func TestRun_RecoverStaleRuns_PartialFailureStillConvergesRest(t *testing.T) {
	store := newFakeStore()
	o := runbook.New(store, &fakeBatch{}, nil, nil)
	rb, err := o.Define(context.Background(), &runbook.DefineRequest{
		Name: "r", GameID: "g", Env: "e",
		Steps: []runbook.StepSpec{{Name: "s", Kind: model.RunbookStepBatchExec,
			Exec: &batchop.ExecPayload{Command: "x"}, Labels: map[string]string{"role": "game"}}},
	})
	require.NoError(t, err)

	// Three sufficiently old leftover running rows.
	for _, id := range []string{"run-stale-1", "run-stale-2", "run-stale-3"} {
		run := &model.RunbookRun{
			RunID: id, RunbookID: rb.RunbookID, GameID: "g", Env: "e",
			Status: model.RunbookRunStatusRunning, StartedAt: time.Now().UTC().Add(-48 * time.Hour),
		}
		require.NoError(t, store.CreateRun(context.Background(), run))
	}

	// Take the DB ID of run-stale-2 so the wrapping store fails only that row's write.
	store.mu.Lock()
	var failID uint
	for _, run := range store.runs {
		if run.RunID == "run-stale-2" {
			failID = run.ID
		}
	}
	store.mu.Unlock()
	require.NotZero(t, failID)

	// The wrapping store pinpoints the run-stale-2 failure; the rest still converge.
	failStore := &selectiveFailStore{fakeStore: store, failID: failID}
	o2 := runbook.New(failStore, &fakeBatch{}, nil, nil)

	n, err := o2.RecoverStaleRuns(context.Background(), time.Now().UTC().Add(-24*time.Hour))
	require.Error(t, err, "必须聚合上报失败，而非静默忽略")
	require.Contains(t, err.Error(), "db down for this run", "聚合错误必须包含失败原因")
	require.Equal(t, 2, n, "失败行之外的其余行仍须收敛")

	store.mu.Lock()
	defer store.mu.Unlock()
	require.Equal(t, model.RunbookRunStatusFailed, store.runs["run-stale-1"].Status, "失败行之前行须收敛")
	require.Equal(t, model.RunbookRunStatusFailed, store.runs["run-stale-3"].Status, "失败行之后行仍须收敛，不得提前 return")
	require.Equal(t, model.RunbookRunStatusRunning, store.runs["run-stale-2"].Status, "失败行保持 running，但不得阻塞其余行")
}
