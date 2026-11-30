package deploy

import (
	"context"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/require"
)

// AUD-022: persist completed targets before a cancelable batch wait.
//
// Before entering BatchWait after "current batch all healthy", the orchestrator must
// persist target facts first - previously saveTargets/Update ran only after the wait,
// so cancelling mid-wait left repackaged/healthy targets pending/deploying in DB and
// replayed; this drives batch 1 (a,b), cancels ctx at the second machine's health check,
// and asserts the healthy fact is kept and the next batch unmarked.
func TestAdvance_CancelDuringBatchWaitPersistsCompletedTargets(t *testing.T) {
	ctx := context.Background()
	store := newFakeStore()
	agent := newFakeAgent()
	agent.healthy["a"] = true
	agent.healthy["b"] = true

	d, err := NewDeployment("pkg-1", "d-cancel", "g1", "prod", "game-server", "game", 50, []string{"a", "b", "c", "d"}, "admin")
	require.NoError(t, err)
	require.NoError(t, store.Create(ctx, d))

	// Cancel ctx at the second machine's health confirmation: batch 1 (a,b) enters the batch wait right after repackaging.
	waitCtx, cancel := context.WithCancel(ctx)
	agent.onHealthy = func(agentID string) {
		if agentID == "b" {
			cancel()
		}
	}

	o := New(store, agent)
	o.BatchWait = 10 * time.Second // wait is not consumed (cancel returns immediately)
	o.HealthRetry = time.Millisecond
	o.HealthRetries = 1

	_, err = o.Start(waitCtx, d, pkg())
	require.ErrorIs(t, err, context.Canceled)

	// After cancel returns: repackaged/healthy targets must not fall back to pending (AUD-022 main assertion).
	got, err := store.FindByID(ctx, d.DeploymentID)
	require.NoError(t, err)
	targets := decodeTargets(got.TargetsJSON)
	require.Len(t, targets, 4)
	require.Equal(t, model.DeploymentTargetHealthy, targets[0].State, "取消点前已健康目标必须持久化")
	require.Equal(t, model.DeploymentTargetHealthy, targets[1].State, "取消点前已健康目标必须持久化")
	require.Equal(t, model.DeploymentTargetPending, targets[2].State, "未执行批不得被误标")
	require.Equal(t, model.DeploymentTargetPending, targets[3].State)
	require.Equal(t, model.DeploymentStateDeploying, got.State, "取消后发版单保持 deploying，可继续收敛")

	// Convergence policy check: Advance again skips the healthy batch, advances to the next one (c,d), does not replay a,b.
	agent.healthy["c"] = true
	agent.healthy["d"] = true
	o.BatchWait = 0
	resumed, err := o.Advance(ctx, got, pkg())
	require.NoError(t, err)
	require.Equal(t, model.DeploymentStateComplete, resumed.State)
	applied := decodeTargets(resumed.TargetsJSON)
	require.Equal(t, model.DeploymentTargetHealthy, applied[0].State)
	require.Equal(t, model.DeploymentTargetHealthy, applied[1].State)
	require.Equal(t, model.DeploymentTargetHealthy, applied[2].State)
	require.Equal(t, model.DeploymentTargetHealthy, applied[3].State)
}
