package deploy

import (
	"context"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/require"
)

// AUD-023: Rollback is mutually exclusive with an in-progress deployment.
//
// Do not roll back while the deployment is still deploying: previously Rollback had no state claim, so in-flight batch progress
// ran concurrently with rollback, and intermediate target states (pending/deploying) were silently skipped. This test puts
// the deployment in deploying (batch 1 a,b healthy, batch 2 c,d still pending, modeling a real in-flight
// shape), and asserts Rollback is rejected, state stays deploying, targets are unchanged, and no rollback
// apply is executed.
func TestRollback_RefusesWhileDeploying(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	agent := newFakeAgent()
	agent.healthy["a"] = true
	agent.healthy["b"] = true
	o := New(store, agent)

	d, err := NewDeployment("pkg-1", "d-roll-inflight", "g1", "prod", "game-server", "game", 50, []string{"a", "b", "c", "d"}, "admin")
	require.NoError(t, err)
	require.NoError(t, store.Create(ctx, d))

	// Start CAS path: draft -> deploying is already in flight.
	ok, row, err := store.CompareAndSwapState(ctx, d.DeploymentID, model.DeploymentStateDraft, model.DeploymentStateDeploying)
	require.NoError(t, err)
	require.True(t, ok)

	// In-flight shape: batch 1 (a,b) healthy after package swap, batch 2 (c,d) still pending.
	tgs := decodeTargets(row.TargetsJSON)
	tgs[0].State = model.DeploymentTargetHealthy
	tgs[1].State = model.DeploymentTargetHealthy
	require.NoError(t, saveTargets(row, tgs))
	require.NoError(t, store.Update(ctx, row))

	rbPkg := &model.DeployPackage{PackageID: "pkg-0", Version: "1.0.0", ObjectKey: "deploy/p/0.bin", Checksum: "999999999999"}
	got, err := o.Rollback(ctx, row, rbPkg)
	require.Error(t, err, "在途发版必须拒绝回滚")
	require.Contains(t, err.Error(), "cannot rollback while state is deploying")

	// State stays deploying, targets unchanged, no rollback apply executed.
	require.Equal(t, model.DeploymentStateDeploying, got.State)
	after := decodeTargets(got.TargetsJSON)
	require.Equal(t, model.DeploymentTargetHealthy, after[0].State)
	require.Equal(t, model.DeploymentTargetHealthy, after[1].State)
	require.Equal(t, model.DeploymentTargetPending, after[2].State)
	require.Equal(t, model.DeploymentTargetPending, after[3].State)
	require.Len(t, agent.applied, 0, "被拒的回滚不得执行任何 apply")
}

// AUD-023: A zero-target operation must not report an overall rolled_back.
//
// With no applied/failed targets (e.g. all-pending draft, or targets already in rollback state), the old
// Rollback skipped all targets, returned nil and wrote rolled_back, reporting "nothing rolled back"
// as success. This test asserts rollback is rejected when the draft is all pending, state stays draft, and
// rolled_back is not written.
func TestRollback_ZeroTargetsNotFalseSuccess(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	agent := newFakeAgent()
	o := New(store, agent)

	d, err := NewDeployment("pkg-1", "d-roll-zero", "g1", "prod", "game-server", "game", 100, []string{"a", "b"}, "admin")
	require.NoError(t, err)
	require.NoError(t, store.Create(ctx, d))

	rbPkg := &model.DeployPackage{PackageID: "pkg-0", Version: "1.0.0", ObjectKey: "deploy/p/0.bin", Checksum: "999999999999"}
	got, err := o.Rollback(ctx, d, rbPkg)
	require.Error(t, err, "零目标回滚必须报错，不得虚报成功")
	require.Contains(t, err.Error(), "nothing to rollback")

	// State stays draft (not rolled_back), all targets unchanged.
	require.Equal(t, model.DeploymentStateDraft, got.State)
	require.Len(t, agent.applied, 0)
}

// AUD-023: A repeated rollback (all targets already rolled back) is also a zero-target operation and must fail rather than
// report false success or apply again.
func TestRollback_SecondRollbackAfterSuccessRejected(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	agent := newFakeAgent()
	agent.healthy["a"] = true
	agent.healthy["b"] = true
	o := New(store, agent)
	o.HealthRetry = time.Millisecond
	o.HealthRetries = 1

	d, err := NewDeployment("pkg-1", "d-roll-twice", "g1", "prod", "game-server", "game", 100, []string{"a", "b"}, "admin")
	require.NoError(t, err)
	require.NoError(t, store.Create(ctx, d))
	started, err := o.Start(ctx, d, pkg())
	require.NoError(t, err)
	require.Equal(t, model.DeploymentStateComplete, started.State)

	rbPkg := &model.DeployPackage{PackageID: "pkg-0", Version: "1.0.0", ObjectKey: "deploy/p/0.bin", Checksum: "999999999999"}
	rolled, err := o.Rollback(ctx, started, rbPkg)
	require.NoError(t, err)
	require.Equal(t, model.DeploymentStateRolledBack, rolled.State)
	require.Len(t, agent.applied, 4) // 2 apply + 2 rollback

	// Second rollback: all targets RolledBack -> zero-target operation -> error, no further apply.
	again, err := o.Rollback(ctx, rolled, rbPkg)
	require.Error(t, err, "重复回滚必须报错")
	require.Contains(t, err.Error(), "nothing to rollback")
	require.Equal(t, model.DeploymentStateRolledBack, again.State)
	require.Len(t, agent.applied, 4, "重复回滚不得再次执行 apply")
}
