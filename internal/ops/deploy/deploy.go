// Package deploy implements OPS-004 deployment release orchestration: package registration +
// batched release orders + health-gate auto-pause + rollback. Delivery and health checks use the
// Agent interface abstraction (production reuses ops AgentService, tests use fakes); no new wire messages.
package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/cuihairu/croupier/internal/model"
)

// Agent is the agent capability surface needed by deployment orchestration (package delivery + package swap + health check).
type Agent interface {
	// StagePackage delivers package contents to the agent's local staging path and returns that path.
	// The production implementation reuses object storage signed URLs + agent download; tests use fakes.
	StagePackage(ctx context.Context, agentID string, pkg *model.DeployPackage) (string, error)
	// ApplyUpdate swaps in the managed process's new binary on the agent (fingerprint verification is done on the agent side).
	ApplyUpdate(ctx context.Context, agentID, processName, stagedPath, expectedSha256 string) (fingerprint string, err error)
	// Healthy determines whether the target machine is currently healthy (probe/resource gate); false pauses the batch.
	Healthy(ctx context.Context, agentID string) (bool, string)
}

// Store is the persistence surface for deployment orchestration (a model helper interface, convenient for testing).
type Store interface {
	Create(ctx context.Context, d *model.Deployment) error
	Update(ctx context.Context, d *model.Deployment) error
	FindByID(ctx context.Context, id string) (*model.Deployment, error)
	List(ctx context.Context, limit int) ([]model.Deployment, error)
	// CompareAndSwapState atomically updates to "to" only if the current state == "from" (and
	// reads back the whole row). ok=false means the state was already taken by a concurrent Start.
	CompareAndSwapState(ctx context.Context, id, from, to string) (bool, *model.Deployment, error)
}

// Orchestrator orchestrates release orders.
type Orchestrator struct {
	store Store
	agent Agent
	// HealthRetry is the wait before a single machine's health confirmation (default 30s, injected in tests).
	HealthRetry time.Duration
	// HealthRetries is the maximum number of health confirmations per machine (default 3).
	HealthRetries int
	// BatchWait is the wait between batches (default 0, injected in tests).
	BatchWait time.Duration
}

// New constructs the orchestrator.
func New(store Store, agent Agent) *Orchestrator {
	return &Orchestrator{
		store:         store,
		agent:         agent,
		HealthRetry:   30 * time.Second,
		HealthRetries: 3,
		BatchWait:     0,
	}
}

// BatchPercent closed set: 1/10/50/100.
func BatchPercent(v int) bool {
	switch v {
	case 1, 10, 50, 100:
		return true
	}
	return false
}

// NewDeployment constructs a release order (draft) and splits target machines into batches.
func NewDeployment(packageID, name, gameID, env, role, processName string, batchPercent int, targets []string, createdBy string) (*model.Deployment, error) {
	if packageID == "" {
		return nil, errors.New("deploy: packageId required")
	}
	if processName == "" {
		return nil, errors.New("deploy: processName required")
	}
	if !BatchPercent(batchPercent) {
		return nil, fmt.Errorf("deploy: invalid batch percent %d (must be 1/10/50/100)", batchPercent)
	}
	if len(targets) == 0 {
		return nil, errors.New("deploy: at least one target required")
	}

	// Split into batches by percentage: each batch size = max(1, ceil(n*pct/100)).
	n := len(targets)
	perBatch := n * batchPercent / 100
	if perBatch < 1 {
		perBatch = 1
	}
	targetsJSON := make([]model.DeploymentTarget, 0, n)
	batch := 1
	for i, id := range targets {
		if i > 0 && i%perBatch == 0 {
			batch++
		}
		targetsJSON = append(targetsJSON, model.DeploymentTarget{
			AgentID: id,
			Batch:   batch,
			State:   model.DeploymentTargetPending,
		})
	}
	targetIDs := make([]string, 0, n)
	for _, t := range targetsJSON {
		targetIDs = append(targetIDs, t.AgentID)
	}
	idsJSON, _ := json.Marshal(targetIDs)
	tsJSON, _ := json.Marshal(targetsJSON)

	return &model.Deployment{
		DeploymentID:  NewDeploymentID(),
		PackageID:     packageID,
		Name:          name,
		GameID:        gameID,
		Env:           env,
		Role:          role,
		ProcessName:   processName,
		BatchPercent:  batchPercent,
		BatchCount:    batch,
		State:         model.DeploymentStateDraft,
		TargetIDsJSON: model.JSON(idsJSON),
		TargetsJSON:   model.JSON(tsJSON),
		CreatedBy:     createdBy,
	}, nil
}

// Start moves from draft to deploying and synchronously executes the first round (batch advancement).
func (o *Orchestrator) Start(ctx context.Context, d *model.Deployment, pkg *model.DeployPackage) (*model.Deployment, error) {
	if d.State != model.DeploymentStateDraft {
		return d, fmt.Errorf("deploy: cannot start from state %s", d.State)
	}
	if pkg == nil || pkg.ObjectKey == "" {
		return d, errors.New("deploy: package must have objectKey")
	}
	// Atomic draft->deploying CAS: only one of the concurrent Starts can pass.
	ok, row, err := o.store.CompareAndSwapState(ctx, d.DeploymentID, model.DeploymentStateDraft, model.DeploymentStateDeploying)
	if err != nil {
		return d, err
	}
	if !ok {
		return d, fmt.Errorf("deploy: cannot start from state %s", d.State)
	}
	return o.Advance(ctx, row, pkg)
}

// Advance executes the current batch (batched advancement + health gate + automatic pause).
func (o *Orchestrator) Advance(ctx context.Context, d *model.Deployment, pkg *model.DeployPackage) (*model.Deployment, error) {
	targets := decodeTargets(d.TargetsJSON)
	currentBatch := nextBatch(targets)
	if currentBatch == 0 {
		d.State = model.DeploymentStateComplete
		d.UpdatedAt = time.Now()
		if err := o.store.Update(ctx, d); err != nil {
			return d, err
		}
		return d, nil
	}

	// Current batch's targets: deploy each one.
	for i := range targets {
		t := &targets[i]
		if t.Batch != currentBatch || t.State != model.DeploymentTargetPending {
			continue
		}
		t.State = model.DeploymentTargetDeploying
		t.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		staged, err := o.agent.StagePackage(ctx, t.AgentID, pkg)
		if err != nil {
			t.State = model.DeploymentTargetFailed
			t.Message = "stage: " + err.Error()
			t.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			d.State = model.DeploymentStateFailed
			d.PausedReason = "target " + t.AgentID + " stage failed"
			d.UpdatedAt = time.Now()
			_ = saveTargets(d, targets)
			_ = o.store.Update(ctx, d)
			return d, fmt.Errorf("deploy: stage %s: %w", t.AgentID, err)
		}
		fp, err := o.agent.ApplyUpdate(ctx, t.AgentID, d.ProcessName, staged, pkg.Checksum)
		if err != nil {
			t.State = model.DeploymentTargetFailed
			t.Message = "apply: " + err.Error()
			t.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			d.State = model.DeploymentStateFailed
			d.PausedReason = "target " + t.AgentID + " apply failed"
			d.UpdatedAt = time.Now()
			_ = saveTargets(d, targets)
			_ = o.store.Update(ctx, d)
			return d, fmt.Errorf("deploy: apply %s: %w", t.AgentID, err)
		}
		t.NewFingerprint = fp

		// Health gate: only mark healthy once confirmed; on false record the reason (no longer ignored).
		if healthy, reason := o.healthGate(ctx, t.AgentID); !healthy {
			t.State = model.DeploymentTargetFailed
			if reason == "" {
				reason = "health gate failed"
			}
			t.Message = "health gate failed: " + reason
			t.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			d.State = model.DeploymentStatePaused
			d.PausedReason = "target " + t.AgentID + " health gate failed; batch paused"
			d.UpdatedAt = time.Now()
			_ = saveTargets(d, targets)
			_ = o.store.Update(ctx, d)
			return d, errors.New("deploy: health gate failed; batch paused")
		}
		t.State = model.DeploymentTargetHealthy
		t.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}

	// The current batch is fully healthy: persist this batch's target facts first, then enter the
	// cancellable batch wait (AUD-022). Persistence uses WithoutCancel - the batch wait is a cancel
	// point, and a cancellation racing with this write must not eat the already-swapped/already-healthy
	// facts (otherwise the DB stays at pending and swapped targets are silently replayed).
	d.UpdatedAt = time.Now()
	_ = saveTargets(d, targets)
	if err := o.store.Update(context.WithoutCancel(ctx), d); err != nil {
		return d, err
	}
	if o.BatchWait > 0 {
		select {
		case <-ctx.Done():
			// Convergence strategy: this batch's target facts are persisted and the order stays
			// deploying; a later Advance skips this batch's healthy targets and goes to the next batch.
			return d, ctx.Err()
		case <-time.After(o.BatchWait):
		}
	}
	return o.Advance(ctx, d, pkg)
}

// Rollback replays the previous version: it restores target machines to the previous fingerprint
// (the oldFingerprint package supplied by the caller); marks rollback state and calls ApplyUpdate per machine.
func (o *Orchestrator) Rollback(ctx context.Context, d *model.Deployment, pkg *model.DeployPackage) (*model.Deployment, error) {
	// AUD-023: no rollback while deploying - the order has not converged and in-flight batch
	// advancement and rollback are mutually exclusive; intermediate target states (pending/deploying)
	// cannot be rolled back. The caller must retry after the release ends (complete/paused/failed).
	if d.State == model.DeploymentStateDeploying {
		return d, fmt.Errorf("deploy: cannot rollback while state is %s", d.State)
	}
	targets := decodeTargets(d.TargetsJSON)
	var rollbackErr error
	operated := 0
	for i := range targets {
		t := &targets[i]
		if t.State != model.DeploymentTargetHealthy && t.State != model.DeploymentTargetFailed {
			continue
		}
		operated++
		staged, err := o.agent.StagePackage(ctx, t.AgentID, pkg)
		if err != nil {
			t.Message = "rollback stage: " + err.Error()
			if rollbackErr == nil {
				rollbackErr = fmt.Errorf("deploy: rollback stage agent %s: %w", t.AgentID, err)
			}
			continue
		}
		_, err = o.agent.ApplyUpdate(ctx, t.AgentID, d.ProcessName, staged, pkg.Checksum)
		if err != nil {
			t.Message = "rollback apply: " + err.Error()
			if rollbackErr == nil {
				rollbackErr = fmt.Errorf("deploy: rollback apply agent %s: %w", t.AgentID, err)
			}
			continue
		}
		t.State = model.DeploymentTargetRolledBack
		t.Message = "rolled back to " + pkg.Version
		t.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	// AUD-023: zero operated targets must not falsely report an overall RolledBack - either all
	// targets are already rolled back (repeated rollback) or there are no applied/failed targets
	// (nothing to roll back). Keep the original state and return an explicit error; never write rolled_back.
	if operated == 0 {
		return d, errors.New("deploy: nothing to rollback (no healthy/failed targets)")
	}
	if rollbackErr != nil {
		// Some/all target rollbacks failed: do not falsely report an overall RolledBack.
		d.State = model.DeploymentStateRollbackFailed
	} else {
		d.State = model.DeploymentStateRolledBack
	}
	d.UpdatedAt = time.Now()
	_ = saveTargets(d, targets)
	if err := o.store.Update(ctx, d); err != nil {
		return d, err
	}
	if rollbackErr != nil {
		return d, rollbackErr
	}
	return d, nil
}

// healthGate waits for the target machine's health confirmation; returns (whether healthy, most recent unhealthy reason).
func (o *Orchestrator) healthGate(ctx context.Context, agentID string) (bool, string) {
	retries := o.HealthRetries
	if retries <= 0 {
		retries = 3
	}
	delay := o.HealthRetry
	if delay <= 0 {
		delay = 30 * time.Second
	}
	var lastReason string
	for i := 0; i < retries; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return false, "cancelled"
			case <-time.After(delay):
			}
		}
		ok, reason := o.agent.Healthy(ctx, agentID)
		if ok {
			return true, ""
		}
		lastReason = reason
	}
	return false, lastReason
}

// nextBatch returns the next batch number to execute; 0 = all complete.
func nextBatch(targets []model.DeploymentTarget) int {
	next := 0
	for _, t := range targets {
		if t.State == model.DeploymentTargetPending {
			if next == 0 || t.Batch < next {
				next = t.Batch
			}
		}
	}
	return next
}

func decodeTargets(raw model.JSON) []model.DeploymentTarget {
	var out []model.DeploymentTarget
	_ = json.Unmarshal(raw, &out)
	return out
}

func saveTargets(d *model.Deployment, targets []model.DeploymentTarget) error {
	b, err := json.Marshal(targets)
	if err != nil {
		return err
	}
	d.TargetsJSON = model.JSON(b)
	return nil
}
