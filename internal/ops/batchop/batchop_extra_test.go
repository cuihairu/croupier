package batchop

// Additional coverage for Orchestrator validation/error arms and RegistrySelector filter paths: Create's
// empty request/missing scope/unknown kind/missing targets/store failure/audit record, Execute's Find/CAS/
// selection failure/targets update failure/dry-run update failure/aggregate update failure/audit, dispatch's
// corrupt payload/nonzero exit/bad base64/push failure/rejection/unknown kind, and the
// scope/label/explicit-ID three-dimensional filtering of registry sessions.
//
// Honestly skipped:
//   - Create's three json.Marshal error arms (137/141/145): the inputs are
//     map[string]string / []string / typed payload structs, so marshal always succeeds.
//   - Execute's aggregate skipped counter branch (252): dispatch only produces success/failed
//     statuses; the public path cannot put skipped into res.Items (defensive accounting).

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/model"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---- selector: three-dimensional filtering of registry sessions ----

func seedRegistryAgent(t *testing.T, store *reg.Store, sess *reg.AgentSession) {
	t.Helper()
	store.Mu().Lock()
	defer store.Mu().Unlock()
	store.AgentsUnsafe()[sess.AgentID] = sess
}

// TestRegistrySelector_SelectFilters covers scope filtering, explicit ID intersection,
// label matching (empty want / no match / full match) and skipping nil / empty AgentID sessions.
func TestRegistrySelector_SelectFilters(t *testing.T) {
	ctx := context.Background()
	store := reg.NewStore()
	seedRegistryAgent(t, store, &reg.AgentSession{AgentID: "agent-1", GameID: "g", Env: "e", Labels: map[string]string{"role": "gate", "dc": "us"}})
	seedRegistryAgent(t, store, &reg.AgentSession{AgentID: "agent-2", GameID: "g", Env: "e", Labels: map[string]string{"role": "battle"}})
	seedRegistryAgent(t, store, &reg.AgentSession{AgentID: "agent-3", GameID: "g", Env: "other"}) // env mismatch
	seedRegistryAgent(t, store, &reg.AgentSession{AgentID: "agent-4", GameID: "other", Env: "e"}) // game mismatch
	seedRegistryAgent(t, store, &reg.AgentSession{AgentID: "", GameID: "g", Env: "e"})            // empty AgentID skipped
	sel := NewRegistrySelector(store)

	// No filtering: only collect in-scope sessions.
	got, err := sel.Select(ctx, "g", "e", nil, nil)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"agent-1", "agent-2"}, got)

	// label mismatch -> skipped; all labels match -> hit.
	got, err = sel.Select(ctx, "g", "e", map[string]string{"role": "gate"}, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"agent-1"}, got)

	// Multi-key want with only a partial match fails.
	got, err = sel.Select(ctx, "g", "e", map[string]string{"role": "gate", "dc": "eu"}, nil)
	require.NoError(t, err)
	assert.Empty(t, got)

	// Explicit ID intersection: ID matches but label does not -> empty.
	got, err = sel.Select(ctx, "g", "e", map[string]string{"role": "battle"}, []string{"agent-1"})
	require.NoError(t, err)
	assert.Empty(t, got)

	// Explicit IDs only: unlisted agents skipped.
	got, err = sel.Select(ctx, "g", "e", nil, []string{"agent-1"})
	require.NoError(t, err)
	assert.Equal(t, []string{"agent-1"}, got)
}

// ---- Create validation and failure arms ----

type auditRecorder struct {
	mu     sync.Mutex
	events []string
}

func (a *auditRecorder) record(_ context.Context, _, _, event, _, _ string, _ map[string]any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, event)
}

func TestCreate_ValidationArms(t *testing.T) {
	o := New(&fakeSelector{}, &fakeExecutor{}, newFakeStore(), nil)
	ctx := context.Background()

	_, err := o.Create(ctx, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "create request required")

	_, err = o.Create(ctx, &CreateRequest{GameID: " ", Env: "e", Kind: model.BatchOpKindExec, AgentIDs: []string{"a"}, Exec: &ExecPayload{Command: "ls"}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "gameId and env required")

	_, err = o.Create(ctx, &CreateRequest{GameID: "g", Env: "e", Kind: "restart-apps", AgentIDs: []string{"a"}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unknown batch kind "restart-apps"`)

	_, err = o.Create(ctx, &CreateRequest{GameID: "g", Env: "e", Kind: model.BatchOpKindExec, Exec: &ExecPayload{Command: "ls"}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "labels or agentIds required")
}

// Create: store write failure propagation (163), audit event recording (166).
func TestCreate_StoreErrorAndAudit(t *testing.T) {
	ctx := context.Background()
	createErr := errors.New("store down")
	knob := &knobStore{createErr: createErr}
	o := New(&fakeSelector{}, &fakeExecutor{}, knob, nil)
	_, err := o.Create(ctx, &CreateRequest{GameID: "g", Env: "e", Kind: model.BatchOpKindExec, AgentIDs: []string{"a"}, Exec: &ExecPayload{Command: "ls"}})
	require.ErrorIs(t, err, createErr)

	rec := &auditRecorder{}
	o2 := New(&fakeSelector{}, &fakeExecutor{}, newFakeStore(), rec.record)
	op, err := o2.Create(ctx, &CreateRequest{GameID: "g", Env: "e", Kind: model.BatchOpKindExec, AgentIDs: []string{"a"}, Exec: &ExecPayload{Command: "ls"}})
	require.NoError(t, err)
	rec.mu.Lock()
	defer rec.mu.Unlock()
	assert.Equal(t, []string{string(audit.EventBatchOpCreate)}, rec.events)
	assert.Equal(t, model.BatchOpStatusDraft, op.Status)
}

// ---- Execute failure arms ----

type failingSelector struct{ err error }

func (f *failingSelector) Select(context.Context, string, string, map[string]string, []string) ([]string, error) {
	return nil, f.err
}

// knobStore supports fault injection for Create/Find/CAS and "first N UpdateStatus calls succeed, rest fail".
type knobStore struct {
	mu sync.Mutex

	op        *model.BatchOp
	next      uint
	createErr error
	findErr   error
	casErr    error
	// failUpdateAfter: first N UpdateStatus calls succeed, all later ones fail (0 = fail on first).
	failUpdateAfter int
	updateErr       error
	updateCalls     int
}

func (f *knobStore) Create(_ context.Context, op *model.BatchOp) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.createErr != nil {
		return f.createErr
	}
	f.next++
	op.ID = f.next
	f.op = op
	return nil
}

func (f *knobStore) Find(_ context.Context, _, _, _ string) (*model.BatchOp, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.findErr != nil {
		return nil, f.findErr
	}
	if f.op == nil {
		return nil, errors.New("not found")
	}
	return f.op, nil
}

func (f *knobStore) List(_ context.Context, _, _ string, _ int) ([]model.BatchOp, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.op == nil {
		return nil, nil
	}
	return []model.BatchOp{*f.op}, nil
}

func (f *knobStore) UpdateStatus(_ context.Context, id uint, status string, fields map[string]any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updateCalls++
	if f.updateCalls > f.failUpdateAfter {
		if f.updateErr != nil {
			return f.updateErr
		}
		return errors.New("update failpoint")
	}
	if f.op != nil && f.op.ID == id {
		f.op.Status = status
		if v, ok := fields["targets"].(int); ok {
			f.op.Targets = v
		}
		if v, ok := fields["succeeded"].(int); ok {
			f.op.Succeeded = v
		}
		if v, ok := fields["failed"].(int); ok {
			f.op.Failed = v
		}
		if v, ok := fields["skipped"].(int); ok {
			f.op.Skipped = v
		}
	}
	return nil
}

func (f *knobStore) CompareAndSwapStatus(_ context.Context, id uint, from, to string) (bool, *model.BatchOp, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.casErr != nil {
		return false, nil, f.casErr
	}
	if f.op == nil || f.op.ID != id {
		return false, nil, errors.New("not found")
	}
	if f.op.Status != from {
		return false, f.op, nil
	}
	f.op.Status = to
	return true, f.op, nil
}

// Execute: Find failure (177), CAS failure (182), selection failure -> failed (195),
// targets update failure (202), aggregate write-back failure returning result and error
// together (265), audit (268), Get/List pass-through (275/280).
func TestExecute_StoreErrorArms(t *testing.T) {
	ctx := context.Background()

	// Find failure: unknown batch.
	o := New(&fakeSelector{}, &fakeExecutor{}, newFakeStore(), nil)
	_, err := o.Execute(ctx, "g", "e", "missing", false)
	require.Error(t, err)

	// CAS failure.
	casErr := errors.New("cas down")
	knob := &knobStore{casErr: casErr}
	require.NoError(t, knob.Create(ctx, &model.BatchOp{BatchID: "b-cas", GameID: "g", Env: "e", Kind: model.BatchOpKindExec, Status: model.BatchOpStatusDraft}))
	_, err = New(&fakeSelector{agents: []string{"agent-1"}}, &fakeExecutor{}, knob, nil).Execute(ctx, "g", "e", "b-cas", false)
	require.ErrorIs(t, err, casErr)

	// Selection failure: batch goes to failed and the error is returned (selectors must be valid to reach Select).
	selErr := errors.New("selector down")
	knob = &knobStore{failUpdateAfter: 10}
	require.NoError(t, knob.Create(ctx, seededRawOp("b-sel", model.BatchOpKindExec, `{"command":"ls"}`, `["agent-1"]`)))
	_, err = New(&failingSelector{err: selErr}, &fakeExecutor{}, knob, nil).Execute(ctx, "g", "e", "b-sel", false)
	require.ErrorIs(t, err, selErr)
	knob.mu.Lock()
	assert.Equal(t, model.BatchOpStatusFailed, knob.op.Status)
	knob.mu.Unlock()

	// targets update failure: fault injected on the first UpdateStatus.
	knob = &knobStore{failUpdateAfter: 0}
	require.NoError(t, knob.Create(ctx, seededRawOp("b-tgt", model.BatchOpKindExec, `{"command":"ls"}`, `["agent-1"]`)))
	_, err = New(&fakeSelector{agents: []string{"agent-1"}}, &fakeExecutor{}, knob, nil).Execute(ctx, "g", "e", "b-tgt", false)
	require.Error(t, err)

	// Aggregate write-back failure: result and error returned together (execution itself completed).
	knob = &knobStore{failUpdateAfter: 1}
	require.NoError(t, knob.Create(ctx, seededRawOp("b-final", model.BatchOpKindExec, `{"command":"ls"}`, `["agent-1"]`)))
	res, err := New(&fakeSelector{agents: []string{"agent-1"}}, &fakeExecutor{}, knob, nil).Execute(ctx, "g", "e", "b-final", false)
	require.Error(t, err)
	require.NotNil(t, res)
	assert.Equal(t, 1, res.Succeeded)

	// Get / List pass-through.
	got, err := New(&fakeSelector{}, &fakeExecutor{}, knob, nil).Get(ctx, "g", "e", "b-final")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, "b-final", got.BatchID)
	rows, err := New(&fakeSelector{}, &fakeExecutor{}, knob, nil).List(ctx, "g", "e", 10)
	require.NoError(t, err)
	require.Len(t, rows, 1)
}

// Execute: dry-run status write-back failure (213), dry-run audit (216), execution audit (268).
func TestExecute_DryRunUpdateErrorAndAudit(t *testing.T) {
	ctx := context.Background()

	// First UpdateStatus (targets) succeeds; fault injected on dry-run status write-back.
	knob := &knobStore{failUpdateAfter: 1}
	rec := &auditRecorder{}
	req := &CreateRequest{GameID: "g", Env: "e", Kind: model.BatchOpKindExec, AgentIDs: []string{"agent-1"}, DryRun: true, Exec: &ExecPayload{Command: "ls"}}
	require.NoError(t, knob.Create(ctx, &model.BatchOp{
		BatchID: "b-dry", GameID: "g", Env: "e", Kind: model.BatchOpKindExec,
		LabelsJSON: "{}", AgentsJSON: `["agent-1"]`, PayloadJSON: `{"command":"ls"}`,
		DryRun: true, Status: model.BatchOpStatusDraft,
	}))
	_, err := New(&fakeSelector{agents: []string{"agent-1"}}, &fakeExecutor{}, knob, rec.record).Execute(ctx, "g", "e", "b-dry", false)
	require.Error(t, err)
	knob.mu.Lock()
	assert.Equal(t, model.BatchOpStatusRunning, knob.op.Status, "dry-run 回写失败时状态停在 running")
	knob.mu.Unlock()
	rec.mu.Lock()
	assert.Empty(t, rec.events, "状态回写失败不得记成功审计")
	rec.mu.Unlock()

	// Successful dry-run path records batch_op.dry_run audit.
	rec2 := &auditRecorder{}
	o := New(&fakeSelector{agents: []string{"agent-1"}}, &fakeExecutor{}, newFakeStore(), rec2.record)
	op, err := o.Create(ctx, req)
	require.NoError(t, err)
	_, err = o.Execute(ctx, "g", "e", op.BatchID, false)
	require.NoError(t, err)
	rec2.mu.Lock()
	assert.Equal(t, []string{string(audit.EventBatchOpCreate), string(audit.EventBatchOpDryRun)}, rec2.events)
	rec2.mu.Unlock()

	// Successful execution path records batch_op.execute audit.
	rec3 := &auditRecorder{}
	o = New(&fakeSelector{agents: []string{"agent-1"}}, &fakeExecutor{}, newFakeStore(), rec3.record)
	op, err = o.Create(ctx, &CreateRequest{GameID: "g", Env: "e", Kind: model.BatchOpKindExec, AgentIDs: []string{"agent-1"}, Exec: &ExecPayload{Command: "ls"}})
	require.NoError(t, err)
	_, err = o.Execute(ctx, "g", "e", op.BatchID, false)
	require.NoError(t, err)
	rec3.mu.Lock()
	assert.Equal(t, []string{string(audit.EventBatchOpCreate), string(audit.EventBatchOpExecute)}, rec3.events)
	rec3.mu.Unlock()
}

// ---- dispatch arms ----

type exitCodeExecutor struct{ code int32 }

func (f *exitCodeExecutor) ExecuteCommand(context.Context, string, *opsv1.ExecuteCommandRequest) (*opsv1.ExecuteCommandResponse, error) {
	return &opsv1.ExecuteCommandResponse{ExitCode: f.code, StdOut: "warn out"}, nil
}

func (f *exitCodeExecutor) PushFile(context.Context, string, *opsv1.PushFileRequest) (*opsv1.PushFileResponse, error) {
	return nil, errors.New("push unused")
}

type pushRejectExecutor struct {
	success bool
	message string
	err     error
}

func (f *pushRejectExecutor) ExecuteCommand(context.Context, string, *opsv1.ExecuteCommandRequest) (*opsv1.ExecuteCommandResponse, error) {
	return nil, errors.New("exec unused")
}

func (f *pushRejectExecutor) PushFile(context.Context, string, *opsv1.PushFileRequest) (*opsv1.PushFileResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &opsv1.PushFileResponse{Success: f.success, Message: f.message}, nil
}

// seededRawOp bypasses Create validation and seeds a store row directly (for decode/unknown-kind arms).
func seededRawOp(batchID, kind, payloadJSON, agentsJSON string) *model.BatchOp {
	return &model.BatchOp{
		BatchID: batchID, GameID: "g", Env: "e", Kind: kind,
		LabelsJSON: "{}", AgentsJSON: agentsJSON, PayloadJSON: payloadJSON,
		Status: model.BatchOpStatusDraft,
	}
}

// dispatch: corrupt exec payload (288), nonzero exit (300), corrupt config payload (307),
// bad base64 (311), push failure (321), push rejection (324), unknown kind (328),
// corrupt agentsJSON (365).
func TestExecute_DispatchArms(t *testing.T) {
	ctx := context.Background()

	// corrupt exec payload -> target failed.
	knob := &knobStore{op: seededRawOp("b-badexec", model.BatchOpKindExec, "not-json", `["agent-1"]`), failUpdateAfter: 10}
	res, err := New(&fakeSelector{agents: []string{"agent-1"}}, &fakeExecutor{}, knob, nil).Execute(ctx, "g", "e", "b-badexec", false)
	require.NoError(t, err)
	require.Len(t, res.Items, 1)
	assert.Equal(t, "failed", res.Items[0].Status)
	assert.Equal(t, 1, res.Failed)

	// nonzero exit code -> failed + ExitCode passed through.
	o := New(&fakeSelector{agents: []string{"agent-1"}}, &exitCodeExecutor{code: 7}, newFakeStore(), nil)
	op, err := o.Create(ctx, &CreateRequest{GameID: "g", Env: "e", Kind: model.BatchOpKindExec, AgentIDs: []string{"agent-1"}, Exec: &ExecPayload{Command: "false"}})
	require.NoError(t, err)
	res, err = o.Execute(ctx, "g", "e", op.BatchID, false)
	require.NoError(t, err)
	require.Len(t, res.Items, 1)
	assert.Equal(t, "failed", res.Items[0].Status)
	assert.Equal(t, int32(7), res.Items[0].ExitCode)
	assert.Equal(t, model.BatchOpStatusFailed, res.Status)

	// corrupt config payload -> failed.
	knob = &knobStore{op: seededRawOp("b-badcfg", model.BatchOpKindConfig, "not-json", `["agent-1"]`), failUpdateAfter: 10}
	res, err = New(&fakeSelector{agents: []string{"agent-1"}}, &fakeExecutor{}, knob, nil).Execute(ctx, "g", "e", "b-badcfg", false)
	require.NoError(t, err)
	require.Len(t, res.Items, 1)
	assert.Equal(t, "failed", res.Items[0].Status)

	// bad base64: Create only checks non-empty; decode failure -> target failed.
	o = New(&fakeSelector{agents: []string{"agent-1"}}, &fakeExecutor{}, newFakeStore(), nil)
	op, err = o.Create(ctx, &CreateRequest{GameID: "g", Env: "e", Kind: model.BatchOpKindConfig, AgentIDs: []string{"agent-1"}, Config: &ConfigPayload{Path: "/etc/app.yaml", ContentBase64: "%%not-base64%%"}})
	require.NoError(t, err)
	res, err = o.Execute(ctx, "g", "e", op.BatchID, false)
	require.NoError(t, err)
	require.Len(t, res.Items, 1)
	assert.Equal(t, "failed", res.Items[0].Status)
	assert.Equal(t, "bad base64", res.Items[0].Message)

	// PushFile transport error -> failed.
	o = New(&fakeSelector{agents: []string{"agent-1"}}, &pushRejectExecutor{err: errors.New("push refused")}, newFakeStore(), nil)
	op, err = o.Create(ctx, &CreateRequest{GameID: "g", Env: "e", Kind: model.BatchOpKindConfig, AgentIDs: []string{"agent-1"}, Config: &ConfigPayload{Path: "/etc/app.yaml", ContentBase64: "aGVsbG8="}})
	require.NoError(t, err)
	res, err = o.Execute(ctx, "g", "e", op.BatchID, false)
	require.NoError(t, err)
	require.Len(t, res.Items, 1)
	assert.Equal(t, "failed", res.Items[0].Status)
	assert.Contains(t, res.Items[0].Message, "push refused")

	// PushFile returns success=false -> failed + message passed through.
	o = New(&fakeSelector{agents: []string{"agent-1"}}, &pushRejectExecutor{success: false, message: "sha mismatch"}, newFakeStore(), nil)
	op, err = o.Create(ctx, &CreateRequest{GameID: "g", Env: "e", Kind: model.BatchOpKindConfig, AgentIDs: []string{"agent-1"}, Config: &ConfigPayload{Path: "/etc/app.yaml", ContentBase64: "aGVsbG8="}})
	require.NoError(t, err)
	res, err = o.Execute(ctx, "g", "e", op.BatchID, false)
	require.NoError(t, err)
	require.Len(t, res.Items, 1)
	assert.Equal(t, "failed", res.Items[0].Status)
	assert.Equal(t, "sha mismatch", res.Items[0].Message)

	// unknown kind (row seeded directly) -> dispatch default arm failed.
	knob = &knobStore{op: seededRawOp("b-kind", "restart-apps", "{}", `["agent-1"]`), failUpdateAfter: 10}
	res, err = New(&fakeSelector{agents: []string{"agent-1"}}, &fakeExecutor{}, knob, nil).Execute(ctx, "g", "e", "b-kind", false)
	require.NoError(t, err)
	require.Len(t, res.Items, 1)
	assert.Equal(t, "failed", res.Items[0].Status)
	assert.Equal(t, "unknown kind", res.Items[0].Message)

	// corrupt agentsJSON: labels valid, agents decode fails -> Execute errors and goes failed.
	knob = &knobStore{op: seededRawOp("b-agents", model.BatchOpKindExec, "{}", "not-json"), failUpdateAfter: 10}
	_, err = New(&fakeSelector{agents: []string{"agent-1"}}, &fakeExecutor{}, knob, nil).Execute(ctx, "g", "e", "b-agents", false)
	require.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "invalid character"), "agentsJSON 解码错误透传, got %v", err)
	knob.mu.Lock()
	assert.Equal(t, model.BatchOpStatusFailed, knob.op.Status)
	knob.mu.Unlock()
}
