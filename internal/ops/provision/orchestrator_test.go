package provision

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeRunner records calls and returns preset outputs; Init/Apply/Destroy all go through the fake path.
type fakeRunner struct {
	mu               sync.Mutex
	applied          int
	inited           int
	destroy          int
	destroyCtx       context.Context
	destroyErrAtCall error
	outputs          map[string]string
	applyErr         error
	destroyErr       error
	lastVars         map[string]string
}

func (f *fakeRunner) Init(_ context.Context, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inited++
	return nil
}

func (f *fakeRunner) Apply(_ context.Context, _ string, vars map[string]string) (map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.applied++
	f.lastVars = vars
	if f.applyErr != nil {
		return nil, f.applyErr
	}
	return f.outputs, nil
}

func (f *fakeRunner) Destroy(ctx context.Context, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.destroyCtx = ctx
	f.destroyErrAtCall = ctx.Err()
	f.destroy++
	return f.destroyErr
}

// fakeRegistry returns registration results (empty = timeout). Records the label key/value waited on.
type fakeRegistry struct {
	ids        []string
	delay      time.Duration
	callCount  int
	labelKey   string
	labelValue string
}

func (f *fakeRegistry) WaitRegistered(_ context.Context, labelKey, labelValue string, _ time.Duration) ([]string, error) {
	f.callCount++
	f.labelKey = labelKey
	f.labelValue = labelValue
	if f.delay > 0 {
		time.Sleep(f.delay)
	}
	return f.ids, nil
}

// fakeApproval records creation and returns approval status.
type fakeApproval struct {
	mu                  sync.Mutex
	created             []*Request
	createdID           string
	approved            bool
	destroyCreated      int
	destroyApprovalHook func()
}

func (f *fakeApproval) CreateApproval(_ context.Context, req *Request, runID string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.created = append(f.created, req)
	f.createdID = runID
	return "approval-1", nil
}

func (f *fakeApproval) CreateDestroyApproval(_ context.Context, run *Run) (string, error) {
	if f.destroyApprovalHook != nil {
		f.destroyApprovalHook()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.destroyCreated++
	return "destroy-approval-1", nil
}

func (f *fakeApproval) Approved(_ context.Context, _ string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.approved, nil
}

// fakeStore is a map-backed RunStore.
type fakeStore struct {
	mu   sync.Mutex
	runs map[string]*Run
}

func newFakeStore() *fakeStore { return &fakeStore{runs: map[string]*Run{}} }

func (s *fakeStore) Create(_ context.Context, r *Run) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *r
	s.runs[r.ID] = &cp
	return nil
}

func (s *fakeStore) Update(_ context.Context, r *Run) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := *r
	s.runs[r.ID] = &cp
	return nil
}

// CompareAndSwapState updates to "to" only when the current state == "from" (fake matches DB semantics:
// of concurrent resumes only the first passes the pending->applying gate).
func (s *fakeStore) CompareAndSwapState(_ context.Context, id, from, to string) (bool, *Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.runs[id]
	if !ok {
		return false, nil, os.ErrNotExist
	}
	if r.State != State(from) {
		return false, r, nil
	}
	r.State = State(to)
	r.UpdatedAt = time.Now()
	cp := *r
	return true, &cp, nil
}

func (s *fakeStore) Get(_ context.Context, id string) (*Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.runs[id]
	if !ok {
		return nil, os.ErrNotExist
	}
	cp := *r
	return &cp, nil
}

func (s *fakeStore) List(_ context.Context, _ int) ([]*Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Run, 0, len(s.runs))
	for _, r := range s.runs {
		cp := *r
		out = append(out, &cp)
	}
	return out, nil
}

// ctxAwareStore simulates a real DB's ctx behavior: Update fails directly when ctx is cancelled
// (gorm aborts the UPDATE with ctx). Used for the regression "destroy_failed/destroyed still
// persists reliably after client disconnect" - the base fakeStore ignores ctx, hiding the old defect.
type ctxAwareStore struct {
	*fakeStore
}

func (s *ctxAwareStore) Update(ctx context.Context, r *Run) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.fakeStore.Update(ctx, r)
}

func newOrchestrator(t *testing.T, r *fakeRunner, reg *fakeRegistry, app *fakeApproval, st RunStore) *Orchestrator {
	t.Helper()
	o := &Orchestrator{
		Runner:          r,
		Registry:        reg,
		Approval:        app,
		Store:           st,
		WorkDir:         t.TempDir(),
		InstallURL:      "https://dl.example.com/agent.sh",
		RegisterTimeout: time.Second,
	}
	return o
}

func baseRequest() *Request {
	return &Request{
		Provider:       ProviderAWS,
		Region:         "us-east-1",
		Count:          1,
		Spec:           Spec{InstanceType: "t3.micro"},
		GameID:         "demo",
		Env:            "prod",
		HubAddr:        "hub:19090",
		BootstrapToken: "tok-1",
	}
}

func TestSubmit_Direct_RunsFullLoopAndAdopts(t *testing.T) {
	runner := &fakeRunner{outputs: map[string]string{"instance_id": `"i-abc"`}}
	reg := &fakeRegistry{ids: []string{`"i-abc"`}}
	st := newFakeStore()
	o := newOrchestrator(t, runner, reg, &fakeApproval{}, st)

	run, err := o.Submit(context.Background(), baseRequest())
	require.NoError(t, err)
	assert.Equal(t, StateAdopted, run.State)
	assert.Equal(t, []string{`"i-abc"`}, run.AgentIDs)
	assert.Equal(t, `"i-abc"`, run.Outputs["instance_id"])
	assert.Equal(t, 1, runner.applied)
	assert.Equal(t, 1, runner.inited)
	assert.Equal(t, 1, reg.callCount)
	// apply vars must carry name_prefix/disk_size/user_data (values are injected into the template via apply).
	assert.Equal(t, "croupier-demo-prod", runner.lastVars["name_prefix"])
	assert.Equal(t, "40", runner.lastVars["disk_size"])
	assert.Contains(t, runner.lastVars["user_data"], "bootstrapToken: tok-1")
	// user_data embeds the provisioning labels (the registration wait matches by label); the wait call uses the same key/value.
	assert.Contains(t, runner.lastVars["user_data"], "croupier-provisioned: "+run.ID)
	assert.Equal(t, ProvisionLabelKey, reg.labelKey)
	assert.Equal(t, run.ID, reg.labelValue)
	// the workdir must contain main.tf (no token - user_data is not written to the workdir).
	_, err = os.Stat(filepath.Join(o.WorkDir, run.ID, "main.tf"))
	require.NoError(t, err)
	mainTF, err := os.ReadFile(filepath.Join(o.WorkDir, run.ID, "main.tf"))
	require.NoError(t, err)
	assert.NotContains(t, string(mainTF), "tok-1")
}

func TestSubmit_Ticket_PendingThenResumeAdopts(t *testing.T) {
	runner := &fakeRunner{outputs: map[string]string{"instance_id": `"i-2"`}}
	reg := &fakeRegistry{ids: []string{`"i-2"`}}
	app := &fakeApproval{}
	st := newFakeStore()
	o := newOrchestrator(t, runner, reg, app, st)

	req := baseRequest()
	req.Policy = PolicyTicket
	run, err := o.Submit(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, StatePending, run.State)
	assert.Equal(t, "approval-1", run.ApprovalID)
	assert.Equal(t, 0, runner.applied) // not executed while unapproved
	require.Len(t, app.created, 1)
	assert.Equal(t, PolicyTicket, app.created[0].Policy)

	// Resume is rejected while unapproved.
	_, err = o.Resume(context.Background(), run.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not yet approved")

	// After approval Resume runs the full chain.
	app.approved = true
	run2, err := o.Resume(context.Background(), run.ID)
	require.NoError(t, err)
	assert.Equal(t, StateAdopted, run2.State)
	assert.Equal(t, 1, runner.applied)
}

// #657: on ticket resume HubAddr/BootstrapToken are not persisted (json:"-"), so they must be
// re-injected via InjectResumeParams (the server config can rotate the token); otherwise
// cloud-init is rendered with empty hubAddr/token and the agent bootstrap fails.
func TestResume_ReinjectsServerParams(t *testing.T) {
	runner := &fakeRunner{outputs: map[string]string{"instance_id": `"i-9"`}}
	reg := &fakeRegistry{ids: []string{`"i-9"`}}
	app := &fakeApproval{}
	st := newFakeStore()
	o := newOrchestrator(t, runner, reg, app, st)
	// Simulate API-layer wiring: on resume, hub/token are re-injected from server config.
	o.InjectResumeParams = func(req *Request) error {
		req.HubAddr = "hub-reinjected:19090"
		req.BootstrapToken = "tok-reinjected"
		return nil
	}

	req := baseRequest()
	req.Policy = PolicyTicket
	run, err := o.Submit(context.Background(), req)
	require.NoError(t, err)
	// The persistence layer stores no sensitive fields: HubAddr/BootstrapToken in the Request
	// returned by Store.Get are empty (fakeStore copies directly; here we clear them for json:"-").
	st.mu.Lock()
	persisted := st.runs[run.ID]
	persisted.Request.HubAddr = ""
	persisted.Request.BootstrapToken = ""
	st.mu.Unlock()

	app.approved = true
	run2, err := o.Resume(context.Background(), run.ID)
	require.NoError(t, err)
	assert.Equal(t, StateAdopted, run2.State)
	// The rendered cloud-init must contain the re-injected hub/token.
	assert.Contains(t, runner.lastVars["user_data"], "hubAddr: hub-reinjected:19090")
	assert.Contains(t, runner.lastVars["user_data"], "bootstrapToken: tok-reinjected")
}

func TestCreate_ApplyFailure_StateFailed(t *testing.T) {
	runner := &fakeRunner{applyErr: os.ErrInvalid}
	reg := &fakeRegistry{}
	st := newFakeStore()
	o := newOrchestrator(t, runner, reg, &fakeApproval{}, st)

	run, err := o.Create(context.Background(), baseRequest())
	require.Error(t, err)
	assert.Equal(t, StateFailed, run.State)
	assert.NotEmpty(t, run.Error)
}

func TestCreate_NoRegister_StateFailed(t *testing.T) {
	runner := &fakeRunner{outputs: map[string]string{"instance_id": `"i-3"`}}
	reg := &fakeRegistry{} // empty registration
	st := newFakeStore()
	o := newOrchestrator(t, runner, reg, &fakeApproval{}, st)

	run, err := o.Create(context.Background(), baseRequest())
	require.Error(t, err)
	assert.Equal(t, StateFailed, run.State)
	assert.Contains(t, run.Error, "wait register")
}

func TestDestroy_Transitions(t *testing.T) {
	runner := &fakeRunner{outputs: map[string]string{"instance_id": `"i-4"`}}
	reg := &fakeRegistry{ids: []string{`"i-4"`}}
	st := newFakeStore()
	o := newOrchestrator(t, runner, reg, &fakeApproval{}, st)

	run, err := o.Create(context.Background(), baseRequest())
	require.NoError(t, err)
	require.NoError(t, o.Destroy(context.Background(), run.ID))
	got, _ := st.Get(context.Background(), run.ID)
	assert.Equal(t, StateDestroyed, got.State)
	assert.Equal(t, 1, runner.destroy)
}

// #662: of two concurrent destroys only one passes (adopted->destroying CAS + applyMu mutex),
// the other is rejected by the state gate; terraform destroy runs only once.
func TestDestroy_ConcurrentOnlyOnce(t *testing.T) {
	runner := &fakeRunner{outputs: map[string]string{"instance_id": `"i-5"`}}
	reg := &fakeRegistry{ids: []string{`"i-5"`}}
	st := newFakeStore()
	o := newOrchestrator(t, runner, reg, &fakeApproval{}, st)

	run, err := o.Create(context.Background(), baseRequest())
	require.NoError(t, err)

	var wg sync.WaitGroup
	var mu sync.Mutex
	var errs []error
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := o.Destroy(context.Background(), run.ID)
			if err != nil {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	assert.Len(t, errs, 1, "exactly one destroy must be rejected")
	assert.Contains(t, errs[0].Error(), "not destroyable")
	assert.Equal(t, 1, runner.destroy)
	got, _ := st.Get(context.Background(), run.ID)
	assert.Equal(t, StateDestroyed, got.State)
}

func TestValidate_Nil(t *testing.T) {
	_, err := Validate(nil)
	require.Error(t, err)
}

// waitState polls the store until the run reaches the target state (async apply has no return channel).
func waitState(t *testing.T, st *fakeStore, id string, want State, timeout time.Duration) *Run {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		r, err := st.Get(context.Background(), id)
		require.NoError(t, err)
		if r.State == want {
			return r
		}
		if time.Now().After(deadline) {
			t.Fatalf("run %s state=%s, want %s (timeout)", id, r.State, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSubmitAsync_Direct_ReturnsApplyingThenAdopts(t *testing.T) {
	runner := &fakeRunner{outputs: map[string]string{"instance_id": `"i-a"`}}
	reg := &fakeRegistry{ids: []string{`"i-a"`}}
	st := newFakeStore()
	o := newOrchestrator(t, runner, reg, &fakeApproval{}, st)

	run, err := o.SubmitAsync(context.Background(), baseRequest())
	require.NoError(t, err)
	// Returns immediately with applying already persisted (the request is not blocked on apply/registration wait).
	assert.Equal(t, StateApplying, run.State)
	assert.NotEmpty(t, run.ID)

	adopted := waitState(t, st, run.ID, StateAdopted, 2*time.Second)
	assert.Equal(t, []string{`"i-a"`}, adopted.AgentIDs)
	assert.Equal(t, 1, runner.applied)
}

func TestSubmitAsync_Ticket_ReturnsPendingNoApply(t *testing.T) {
	runner := &fakeRunner{}
	reg := &fakeRegistry{}
	app := &fakeApproval{}
	st := newFakeStore()
	o := newOrchestrator(t, runner, reg, app, st)

	req := baseRequest()
	req.Policy = PolicyTicket
	run, err := o.SubmitAsync(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, StatePending, run.State)
	assert.Equal(t, 0, runner.applied)
	assert.Equal(t, "approval-1", run.ApprovalID)
}

// #660: async apply (spawnApply) must not just log on Init/Apply failure - the run must
// reach StateFailed (previously only the wait-registration branch set failed, leaving it stuck in applying).
func TestSubmitAsync_ApplyFailureMarksRunFailed(t *testing.T) {
	runner := &fakeRunner{applyErr: os.ErrInvalid}
	reg := &fakeRegistry{}
	st := newFakeStore()
	o := newOrchestrator(t, runner, reg, &fakeApproval{}, st)

	run, err := o.SubmitAsync(context.Background(), baseRequest())
	require.NoError(t, err)
	assert.Equal(t, StateApplying, run.State)

	failed := waitState(t, st, run.ID, StateFailed, 2*time.Second)
	assert.Contains(t, failed.Error, "provision apply")
	assert.Contains(t, failed.Error, "invalid argument")
}

func TestResumeAsync_NotApproved_Rejected(t *testing.T) {
	runner := &fakeRunner{}
	app := &fakeApproval{} // unapproved
	st := newFakeStore()
	o := newOrchestrator(t, runner, &fakeRegistry{}, app, st)

	req := baseRequest()
	req.Policy = PolicyTicket
	run, err := o.Submit(context.Background(), req)
	require.NoError(t, err)
	_, err = o.ResumeAsync(context.Background(), run.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not yet approved")
}

func TestResumeAsync_DoubleResume_SecondRejected(t *testing.T) {
	runner := &fakeRunner{outputs: map[string]string{"instance_id": `"i-b"`}}
	reg := &fakeRegistry{ids: []string{`"i-b"`}}
	app := &fakeApproval{approved: true}
	st := newFakeStore()
	o := newOrchestrator(t, runner, reg, app, st)

	req := baseRequest()
	req.Policy = PolicyTicket
	run, err := o.Submit(context.Background(), req)
	require.NoError(t, err)

	first, err := o.ResumeAsync(context.Background(), run.ID)
	require.NoError(t, err)
	assert.Equal(t, StateApplying, first.State)
	// State gate: the second resume reads a non-pending state and must be rejected (no double terraform run).
	_, err = o.ResumeAsync(context.Background(), run.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not pending")

	adopted := waitState(t, st, run.ID, StateAdopted, 2*time.Second)
	assert.Equal(t, 1, runner.applied)
	assert.Equal(t, StateAdopted, adopted.State)
}

// ---------------------------------------------------------------------------
// OPS-003 dual approval modes: destroy request (RequestDestroy -> DestroyResume) path.
// ---------------------------------------------------------------------------

// TestRequestDestroy_TransitionsToDestroyPending verifies: accepting a destroy request on an
// adopted run creates a destroy approval, advances to destroy_pending, without running terraform destroy.
func TestRequestDestroy_TransitionsToDestroyPending(t *testing.T) {
	runner := &fakeRunner{}
	st := newFakeStore()
	o := newOrchestrator(t, runner, &fakeRegistry{ids: []string{`"i-x"`}}, &fakeApproval{}, st)

	run, err := o.Create(context.Background(), baseRequest())
	require.NoError(t, err)
	require.Equal(t, StateAdopted, run.State)

	req, err := o.RequestDestroy(context.Background(), run.ID)
	require.NoError(t, err)
	assert.Equal(t, StateDestroyPending, req.State)
	assert.Equal(t, "destroy-approval-1", req.DestroyApprovalID)
	assert.Equal(t, 0, runner.destroy) // request does not destroy resources

	// Persistence read-back matches.
	got, err := st.Get(context.Background(), run.ID)
	require.NoError(t, err)
	assert.Equal(t, StateDestroyPending, got.State)
	assert.Equal(t, "destroy-approval-1", got.DestroyApprovalID)
}

// TestRequestDestroy_NonAdopted_Rejected verifies: accepting a destroy request on a
// non-adopted run is rejected by the state gate, including a repeat request after destroyed.
func TestRequestDestroy_NonAdopted_Rejected(t *testing.T) {
	st := newFakeStore()
	o := newOrchestrator(t, &fakeRunner{}, &fakeRegistry{ids: []string{`"i-x"`}}, &fakeApproval{}, st)

	run, err := o.Create(context.Background(), baseRequest())
	require.NoError(t, err)
	require.NoError(t, o.Destroy(context.Background(), run.ID)) // → destroyed

	_, err = o.RequestDestroy(context.Background(), run.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not destroy pending")
}

// TestRequestDestroy_DoubleRequest_Rejected verifies: a second request after the destroy request
// was accepted (already carrying destroy_approval_id) is rejected, preventing duplicate approvals.
func TestRequestDestroy_DoubleRequest_Rejected(t *testing.T) {
	st := newFakeStore()
	o := newOrchestrator(t, &fakeRunner{}, &fakeRegistry{ids: []string{`"i-x"`}}, &fakeApproval{}, st)

	run, err := o.Create(context.Background(), baseRequest())
	require.NoError(t, err)
	_, err = o.RequestDestroy(context.Background(), run.ID)
	require.NoError(t, err)

	_, err = o.RequestDestroy(context.Background(), run.ID)
	require.Error(t, err)
	// The run is already destroy_pending (not adopted) - the state gate rejects first.
	assert.Contains(t, err.Error(), "not destroy pending")
}

// TestDestroyResume_NotApproved_Rejected verifies: destroy resume is rejected while unapproved,
// and resources are not destroyed.
func TestDestroyResume_NotApproved_Rejected(t *testing.T) {
	runner := &fakeRunner{}
	app := &fakeApproval{} // unapproved
	st := newFakeStore()
	o := newOrchestrator(t, runner, &fakeRegistry{ids: []string{`"i-x"`}}, app, st)

	run, err := o.Create(context.Background(), baseRequest())
	require.NoError(t, err)
	_, err = o.RequestDestroy(context.Background(), run.ID)
	require.NoError(t, err)

	_, err = o.DestroyResume(context.Background(), run.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not yet approved")
	assert.Equal(t, 0, runner.destroy)
}

// TestDestroyResume_Approved_Transitions verifies: after approval, destroy resume executes the
// terraform destroy primitive and advances to destroyed.
func TestDestroyResume_Approved_Transitions(t *testing.T) {
	runner := &fakeRunner{}
	app := &fakeApproval{approved: true}
	st := newFakeStore()
	o := newOrchestrator(t, runner, &fakeRegistry{ids: []string{`"i-x"`}}, app, st)

	run, err := o.Create(context.Background(), baseRequest())
	require.NoError(t, err)
	_, err = o.RequestDestroy(context.Background(), run.ID)
	require.NoError(t, err)

	got, err := o.DestroyResume(context.Background(), run.ID)
	require.NoError(t, err)
	assert.Equal(t, StateDestroyed, got.State)
	assert.Equal(t, 1, runner.destroy)
}

// TestDestroyResume_DoubleResume_SecondRejected verifies: the second resume after approval reads
// a non-destroy_pending state and is rejected (avoiding double terraform destroy).
func TestDestroyResume_DoubleResume_SecondRejected(t *testing.T) {
	runner := &fakeRunner{}
	app := &fakeApproval{approved: true}
	st := newFakeStore()
	o := newOrchestrator(t, runner, &fakeRegistry{ids: []string{`"i-x"`}}, app, st)

	run, err := o.Create(context.Background(), baseRequest())
	require.NoError(t, err)
	_, err = o.RequestDestroy(context.Background(), run.ID)
	require.NoError(t, err)

	first, err := o.DestroyResume(context.Background(), run.ID)
	require.NoError(t, err)
	assert.Equal(t, StateDestroyed, first.State)

	_, err = o.DestroyResume(context.Background(), run.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not destroy pending")
	assert.Equal(t, 1, runner.destroy)
}

func TestDestroyResume_FailureFallsBackToDestroyFailed(t *testing.T) {
	runner := &fakeRunner{destroyErr: errors.New("terraform destroy: boom")}
	app := &fakeApproval{approved: true}
	st := newFakeStore()
	o := newOrchestrator(t, runner, &fakeRegistry{ids: []string{`"i-x"`}}, app, st)

	run, err := o.Create(context.Background(), baseRequest())
	require.NoError(t, err)
	_, err = o.RequestDestroy(context.Background(), run.ID)
	require.NoError(t, err)

	got, err := o.DestroyResume(context.Background(), run.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "terraform destroy: boom")
	require.NotNil(t, got)
	assert.Equal(t, StateDestroyFailed, got.State)
	assert.Contains(t, got.Error, "terraform destroy: boom")

	runner.destroyErr = nil
	retried, err := o.DestroyResume(context.Background(), run.ID)
	require.NoError(t, err)
	assert.Equal(t, StateDestroyed, retried.State)
	assert.Equal(t, "", retried.Error)
	assert.Equal(t, 2, runner.destroy)
}

func TestDestroy_FailureFallsBackToDestroyFailed(t *testing.T) {
	runner := &fakeRunner{destroyErr: errors.New("destroy failed")}
	st := newFakeStore()
	o := newOrchestrator(t, runner, &fakeRegistry{ids: []string{`"i-x"`}}, &fakeApproval{}, st)

	run, err := o.Create(context.Background(), baseRequest())
	require.NoError(t, err)
	require.Equal(t, StateAdopted, run.State)

	err = o.Destroy(context.Background(), run.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "destroy failed")

	got, err := st.Get(context.Background(), run.ID)
	require.NoError(t, err)
	assert.Equal(t, StateDestroyFailed, got.State)

	runner.destroyErr = nil
	require.NoError(t, o.Destroy(context.Background(), run.ID))
	got, err = st.Get(context.Background(), run.ID)
	require.NoError(t, err)
	assert.Equal(t, StateDestroyed, got.State)
	assert.Equal(t, 2, runner.destroy)
}

// Regression (found in todo.md review of orchestrator.go:509,512,527): after a client disconnect
// (HTTP request ctx cancelled) the destroy must still persist a terminal state, not write with the
// cancelled ctx (real gorm aborts the UPDATE, leaving the run stuck in destroying). runDestroy
// success side: Store.Update derives a context via context.WithoutCancel, so destroyed persists.
func TestRunDestroy_PersistsDestroyed_AfterCtxCancelled(t *testing.T) {
	runner := &fakeRunner{} // destroy succeeds
	st := &ctxAwareStore{fakeStore: newFakeStore()}
	o := newOrchestrator(t, runner, &fakeRegistry{ids: []string{`"i-x"`}}, &fakeApproval{}, st)

	run, err := o.Create(context.Background(), baseRequest())
	require.NoError(t, err)
	run.State = StateDestroying
	run.UpdatedAt = time.Now()
	require.NoError(t, st.Update(context.Background(), run))

	// runDestroy only reaches Runner.Destroy when workdir/main.tf exists.
	dir := filepath.Join(o.WorkDir, run.ID)
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.tf"), []byte(""), 0o644))

	// Client disconnect: the request ctx is already cancelled.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	require.NoError(t, o.runDestroy(ctx, run))

	got, err := st.Get(context.Background(), run.ID)
	require.NoError(t, err)
	assert.Equal(t, StateDestroyed, got.State)
}

// Failure side of the same regression: runner.Destroy returns an error and the request ctx is
// cancelled; failDestroy must still persist destroy_failed (rather than letting Update abort with
// the cancelled ctx and leave the state dangling), so Destroy/DestroyResume can retry.
func TestFailDestroy_PersistsDestroyFailed_AfterCtxCancelled(t *testing.T) {
	runner := &fakeRunner{destroyErr: errors.New("destroy failed")}
	st := &ctxAwareStore{fakeStore: newFakeStore()}
	o := newOrchestrator(t, runner, &fakeRegistry{ids: []string{`"i-x"`}}, &fakeApproval{}, st)

	run, err := o.Create(context.Background(), baseRequest())
	require.NoError(t, err)
	run.State = StateDestroying
	run.UpdatedAt = time.Now()
	require.NoError(t, st.Update(context.Background(), run))

	dir := filepath.Join(o.WorkDir, run.ID)
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.tf"), []byte(""), 0o644))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err = o.runDestroy(ctx, run)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "destroy failed")

	got, err := st.Get(context.Background(), run.ID)
	require.NoError(t, err)
	assert.Equal(t, StateDestroyFailed, got.State)
	assert.Contains(t, got.Error, "destroy failed")
}

// Regression (found in todo.md review of orchestrator.go:509,512,527): after a client disconnect,
// terraform destroy must use a context independent of the request ctx - reusing the cancelled ctx
// makes Runner.Destroy return context.Canceled immediately and aborts the real destroy, with the
// failure side left to failDestroy (but under a cancelled ctx it always fails, so destroy is unreachable).
func TestRunDestroy_UsesIndependentCtxForRunner(t *testing.T) {
	runner := &fakeRunner{}
	st := &ctxAwareStore{fakeStore: newFakeStore()}
	o := newOrchestrator(t, runner, &fakeRegistry{ids: []string{`"i-x"`}}, &fakeApproval{}, st)

	run, err := o.Create(context.Background(), baseRequest())
	require.NoError(t, err)
	run.State = StateDestroying
	run.UpdatedAt = time.Now()
	require.NoError(t, st.Update(context.Background(), run))

	dir := filepath.Join(o.WorkDir, run.ID)
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.tf"), []byte(""), 0o644))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	require.NoError(t, o.runDestroy(ctx, run))

	runner.mu.Lock()
	destroyErrAtCall := runner.destroyErrAtCall
	runner.mu.Unlock()
	assert.NoError(t, destroyErrAtCall, "Runner.Destroy ctx must not be cancelled by client disconnect at call time")
}

// Regression: RequestDestroy's Get->check->Create approval->Update is a non-atomic read-modify-write,
// so concurrent duplicate requests can each create an approval after both pass the adopted check
// (orphan approval records, TOCTOU). destroyMu serialization makes the second one see the
// already-set DestroyApprovalID / non-adopted state and be rejected - only one approval is created.
func TestRequestDestroy_ConcurrentNoOrphanApproval(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	app := &fakeApproval{
		destroyApprovalHook: func() {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
		},
	}
	st := newFakeStore()
	o := newOrchestrator(t, &fakeRunner{}, &fakeRegistry{ids: []string{`"i-x"`}}, app, st)

	run, err := o.Create(context.Background(), baseRequest())
	require.NoError(t, err)
	require.Equal(t, StateAdopted, run.State)

	results := make(chan error, 2)
	go func() {
		_, err := o.RequestDestroy(context.Background(), run.ID)
		results <- err
	}()
	<-started
	go func() {
		_, err := o.RequestDestroy(context.Background(), run.ID)
		results <- err
	}()
	time.Sleep(50 * time.Millisecond)
	close(release)

	err1, err2 := <-results, <-results
	succeeded := 0
	for _, err := range []error{err1, err2} {
		if err == nil {
			succeeded++
		}
	}
	assert.Equal(t, 1, succeeded)
	assert.Equal(t, 1, app.destroyCreated)

	got, err := st.Get(context.Background(), run.ID)
	require.NoError(t, err)
	assert.Equal(t, StateDestroyPending, got.State)
}
