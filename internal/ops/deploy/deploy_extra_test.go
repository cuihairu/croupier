package deploy

// Deployment orchestration supplemental tests: NewDeployment validation arms and 1% small-batch
// splitting, Start package validation / CAS error injection, Advance delivery failure / BatchWait
// branches / write-back failure arms, health gate defaults / empty reason / cancel / retry success,
// Rollback pending skip / apply failure / write-back failure, plus NewPackageID.
//
// Honest skips:
//   - NewDeploymentID rand.Read failure fallback arm (id.go 14-15): tests cannot replace the
//     crypto/rand entropy source, so entropy failure is not reproducible.
//   - saveTargets json.Marshal error arm (325-326): DeploymentTarget has only string/int fields,
//     so marshal always succeeds.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/require"
)

// errKnobStore injects a CAS error and Nth Update failure into fakeStore.
type errKnobStore struct {
	*fakeStore
	casErr       error
	updateFailAt int // 1-indexed; 0 = never fail
	updateCalls  int
}

func (f *errKnobStore) Update(ctx context.Context, d *model.Deployment) error {
	f.updateCalls++
	if f.updateFailAt > 0 && f.updateCalls == f.updateFailAt {
		return errors.New("update failpoint")
	}
	return f.fakeStore.Update(ctx, d)
}

func (f *errKnobStore) CompareAndSwapState(ctx context.Context, id, from, to string) (bool, *model.Deployment, error) {
	if f.casErr != nil {
		return false, nil, f.casErr
	}
	return f.fakeStore.CompareAndSwapState(ctx, id, from, to)
}

// flakyHealthyAgent returns unhealthy for the first N Healthy calls, then passes through.
type flakyHealthyAgent struct {
	*fakeAgent
	fails       int
	mu          sync.Mutex
	healthCalls int
}

func (f *flakyHealthyAgent) Healthy(ctx context.Context, agentID string) (bool, string) {
	f.mu.Lock()
	f.healthCalls++
	n := f.healthCalls
	f.mu.Unlock()
	if n <= f.fails {
		return false, ""
	}
	return f.fakeAgent.Healthy(ctx, agentID)
}

// NewDeployment: invalid percent (79), empty targets (82), 1% small-batch floor (89).
func TestNewDeployment_ValidationArms(t *testing.T) {
	_, err := NewDeployment("pkg-1", "d", "g", "prod", "role", "game", 25, []string{"a"}, "x")
	require.Error(t, err)
	require.Contains(t, err.Error(), "invalid batch percent 25")

	_, err = NewDeployment("pkg-1", "d", "g", "prod", "role", "game", 100, nil, "x")
	require.Error(t, err)
	require.Contains(t, err.Error(), "at least one target")

	// 5 agents * 1% -> floor of 1 per batch -> 5 batches.
	d, err := NewDeployment("pkg-1", "d", "g", "prod", "role", "game", 1, []string{"a", "b", "c", "d", "e"}, "x")
	require.NoError(t, err)
	require.Equal(t, 5, d.BatchCount)
}

// NewPackageID reuses the deployment id generator (21-22).
func TestNewPackageID(t *testing.T) {
	id := NewPackageID()
	require.True(t, strings.HasPrefix(id, "dep-"))
	require.NotEqual(t, id, NewPackageID())
}

// Start: package missing objectKey (133), CAS error injection (138).
func TestStart_ValidationAndCASError(t *testing.T) {
	ctx := context.Background()
	d, err := NewDeployment("pkg-1", "d", "g", "prod", "role", "game", 100, []string{"a"}, "x")
	require.NoError(t, err)
	store := newFakeStore()
	require.NoError(t, store.Create(ctx, d))
	o := New(store, newFakeAgent())

	for _, bad := range []*model.DeployPackage{nil, {PackageID: "pkg-1", Version: "1"}} {
		_, err = o.Start(ctx, d, bad)
		require.Error(t, err)
		require.Contains(t, err.Error(), "package must have objectKey")
	}

	casErr := errors.New("cas down")
	_, err = New(&errKnobStore{fakeStore: store, casErr: casErr}, newFakeAgent()).Start(ctx, d, pkg())
	require.ErrorIs(t, err, casErr)
}

// Start: caller holds a stale draft while the stored row has advanced, rejected by CAS (141).
func TestStart_StaleDraftRejectedByCAS(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	agent := newFakeAgent()
	agent.healthy["a"] = true
	d, err := NewDeployment("pkg-1", "d", "g", "prod", "role", "game", 100, []string{"a"}, "x")
	require.NoError(t, err)
	require.NoError(t, store.Create(ctx, d))
	stale := *d
	o := New(store, agent)
	o.HealthRetry = time.Millisecond
	o.HealthRetries = 1
	_, err = o.Start(ctx, d, pkg())
	require.NoError(t, err)

	_, err = o.Start(ctx, &stale, pkg())
	require.Error(t, err)
	require.Contains(t, err.Error(), "cannot start from state")
}

// Advance: StagePackage failure -> batch failure with a paused reason persisted (169-178).
func TestAdvance_StageFailure(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	agent := newFakeAgent()
	agent.stageErr["a"] = errors.New("no space")
	d, err := NewDeployment("pkg-1", "d", "g", "prod", "role", "game", 100, []string{"a"}, "x")
	require.NoError(t, err)
	require.NoError(t, store.Create(ctx, d))

	started, err := New(store, agent).Start(ctx, d, pkg())
	require.Error(t, err)
	require.Contains(t, err.Error(), "deploy: stage a")
	require.Equal(t, model.DeploymentStateFailed, started.State)
	require.Contains(t, started.PausedReason, "target a stage failed")
	targets := decodeTargets(started.TargetsJSON)
	require.Equal(t, model.DeploymentTargetFailed, targets[0].State)
	require.Contains(t, targets[0].Message, "stage: no space")
}

// Health gate: unhealthy with empty reason falls back to the default message (197).
func TestHealthGate_EmptyReason(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	agent := newFakeAgent()
	agent.healthy["a"] = false // healthyMsg is empty
	d, err := NewDeployment("pkg-1", "d", "g", "prod", "role", "game", 100, []string{"a"}, "x")
	require.NoError(t, err)
	require.NoError(t, store.Create(ctx, d))

	o := New(store, agent)
	o.HealthRetry = time.Millisecond
	o.HealthRetries = 1
	started, err := o.Start(ctx, d, pkg())
	require.Error(t, err)
	require.Equal(t, model.DeploymentStatePaused, started.State)
	targets := decodeTargets(started.TargetsJSON)
	require.Contains(t, targets[0].Message, "health gate failed: health gate failed")
}

// Advance: completes after a normal BatchWait (214/217); an already-cancelled ctx
// returns ctx.Err directly (216).
func TestAdvance_BatchWaitArms(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	agent := newFakeAgent()
	agent.healthy["a"] = true
	d, err := NewDeployment("pkg-1", "d", "g", "prod", "role", "game", 100, []string{"a"}, "x")
	require.NoError(t, err)
	require.NoError(t, store.Create(ctx, d))

	o := New(store, agent)
	o.HealthRetry = time.Millisecond
	o.HealthRetries = 1
	o.BatchWait = 2 * time.Millisecond
	done, err := o.Start(ctx, d, pkg())
	require.NoError(t, err)
	require.Equal(t, model.DeploymentStateComplete, done.State)

	// Pre-cancelled ctx: BatchWait's select can only hit Done.
	draft, err := NewDeployment("pkg-1", "d2", "g", "prod", "role", "game", 100, []string{"a"}, "x")
	require.NoError(t, err)
	require.NoError(t, store.Create(ctx, draft))
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = o.Advance(cancelled, draft, pkg())
	require.ErrorIs(t, err, context.Canceled)
}

// Advance: two write-back failure arms -- post-batch write-back failure (223) and full-completion write-back failure (154).
func TestAdvance_UpdateErrorArms(t *testing.T) {
	ctx := context.Background()
	agent := newFakeAgent()
	agent.healthy["a"] = true

	// The 1st Update (batch-completion write-back) fails.
	store := newFakeStore()
	d, err := NewDeployment("pkg-1", "d", "g", "prod", "role", "game", 100, []string{"a"}, "x")
	require.NoError(t, err)
	require.NoError(t, store.Create(ctx, d))
	o := New(&errKnobStore{fakeStore: store, updateFailAt: 1}, agent)
	o.HealthRetry = time.Millisecond
	o.HealthRetries = 1
	_, err = o.Start(ctx, d, pkg())
	require.ErrorContains(t, err, "update failpoint")

	// The 2nd Update (full-completion write-back) fails.
	store2 := newFakeStore()
	d2, err := NewDeployment("pkg-1", "d2", "g", "prod", "role", "game", 100, []string{"a"}, "x")
	require.NoError(t, err)
	require.NoError(t, store2.Create(ctx, d2))
	o = New(&errKnobStore{fakeStore: store2, updateFailAt: 2}, agent)
	o.HealthRetry = time.Millisecond
	o.HealthRetries = 1
	_, err = o.Start(ctx, d2, pkg())
	require.ErrorContains(t, err, "update failpoint")
}

// Rollback: pending targets are skipped, not rolled back (236).
func TestRollback_SkipsPendingTargets(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	agent := newFakeAgent()
	targets := []model.DeploymentTarget{
		{AgentID: "a", Batch: 1, State: model.DeploymentTargetHealthy},
		{AgentID: "b", Batch: 1, State: model.DeploymentTargetPending},
	}
	raw, err := json.Marshal(targets)
	require.NoError(t, err)
	d := &model.Deployment{DeploymentID: "dep-rb-skip", ProcessName: "game",
		State: model.DeploymentStatePaused, TargetsJSON: model.JSON(raw)}
	require.NoError(t, store.Create(ctx, d))

	rbPkg := &model.DeployPackage{PackageID: "pkg-0", Version: "1.0.0", ObjectKey: "deploy/p/0.bin", Checksum: "999999999999"}
	rolled, err := New(store, agent).Rollback(ctx, d, rbPkg)
	require.NoError(t, err)
	require.Equal(t, model.DeploymentStateRolledBack, rolled.State)
	require.Equal(t, []string{"a"}, agent.applied)
	after := decodeTargets(rolled.TargetsJSON)
	require.Equal(t, model.DeploymentTargetRolledBack, after[0].State)
	require.Equal(t, model.DeploymentTargetPending, after[1].State, "pending 目标不参与回滚")
}

// Rollback: target apply failure -> rollback_failed and error is returned (248-252).
func TestRollback_ApplyError(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	agent := newFakeAgent()
	agent.healthy["a"] = true
	d, err := NewDeployment("pkg-1", "d", "g", "prod", "role", "game", 100, []string{"a"}, "x")
	require.NoError(t, err)
	require.NoError(t, store.Create(ctx, d))
	o := New(store, agent)
	o.HealthRetry = time.Millisecond
	o.HealthRetries = 1
	started, err := o.Start(ctx, d, pkg())
	require.NoError(t, err)

	agent.applyErr["a"] = errors.New("apply boom")
	rbPkg := &model.DeployPackage{PackageID: "pkg-0", Version: "1.0.0", ObjectKey: "deploy/p/0.bin", Checksum: "999999999999"}
	rolled, err := o.Rollback(ctx, started, rbPkg)
	require.Error(t, err)
	require.Contains(t, err.Error(), "deploy: rollback apply agent a")
	require.Equal(t, model.DeploymentStateRollbackFailed, rolled.State)
	after := decodeTargets(rolled.TargetsJSON)
	require.Contains(t, after[0].Message, "rollback apply: apply boom")
}

// Rollback: write-back failure is returned (267).
func TestRollback_UpdateError(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	agent := newFakeAgent()
	agent.healthy["a"] = true
	d, err := NewDeployment("pkg-1", "d", "g", "prod", "role", "game", 100, []string{"a"}, "x")
	require.NoError(t, err)
	require.NoError(t, store.Create(ctx, d))
	o := New(store, agent)
	o.HealthRetry = time.Millisecond
	o.HealthRetries = 1
	started, err := o.Start(ctx, d, pkg())
	require.NoError(t, err)

	rbPkg := &model.DeployPackage{PackageID: "pkg-0", Version: "1.0.0", ObjectKey: "deploy/p/0.bin", Checksum: "999999999999"}
	_, err = New(&errKnobStore{fakeStore: store, updateFailAt: 1}, agent).Rollback(ctx, started, rbPkg)
	require.ErrorContains(t, err, "update failpoint")
}

// Health gate: a zero-value orchestrator uses default retries/interval (279/283); ctx
// cancellation during the retry wait returns cancelled (288); unhealthy first, healthy on retry (290).
func TestHealthGate_DefaultsCancelAndRetry(t *testing.T) {
	ctx := context.Background()
	agent := newFakeAgent()
	agent.healthy["a"] = true

	// Zero-value orchestrator: default 3 tries / 30s (healthy on the first round, no wait triggered).
	store := newFakeStore()
	d, err := NewDeployment("pkg-1", "d", "g", "prod", "role", "game", 100, []string{"a"}, "x")
	require.NoError(t, err)
	require.NoError(t, store.Create(ctx, d))
	done, err := (&Orchestrator{store: store, agent: agent}).Advance(ctx, d, pkg())
	require.NoError(t, err)
	require.Equal(t, model.DeploymentStateComplete, done.State)

	// ctx cancelled during the wait interval: the long interval ensures the select only hits Done.
	store2 := newFakeStore()
	agent2 := newFakeAgent() // always unhealthy
	d2, err := NewDeployment("pkg-1", "d2", "g", "prod", "role", "game", 100, []string{"a"}, "x")
	require.NoError(t, err)
	require.NoError(t, store2.Create(ctx, d2))
	o := New(store2, agent2)
	o.HealthRetry = 5 * time.Second
	o.HealthRetries = 3
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	paused, err := o.Advance(cancelled, d2, pkg())
	require.Error(t, err)
	require.Equal(t, model.DeploymentStatePaused, paused.State)
	targets := decodeTargets(paused.TargetsJSON)
	require.Equal(t, model.DeploymentTargetFailed, targets[0].State)
	require.Contains(t, targets[0].Message, "cancelled", "取消原因写入目标消息")

	// Unhealthy first, healthy on retry: the wait branch actually reaches time.After.
	store3 := newFakeStore()
	flaky := &flakyHealthyAgent{fakeAgent: newFakeAgent(), fails: 1}
	flaky.healthy["a"] = true
	d3, err := NewDeployment("pkg-1", "d3", "g", "prod", "role", "game", 100, []string{"a"}, "x")
	require.NoError(t, err)
	require.NoError(t, store3.Create(ctx, d3))
	o = New(store3, flaky)
	o.HealthRetry = time.Millisecond
	o.HealthRetries = 2
	done3, err := o.Start(ctx, d3, pkg())
	require.NoError(t, err)
	require.Equal(t, model.DeploymentStateComplete, done3.State)
	require.GreaterOrEqual(t, flaky.healthCalls, 2)
}
