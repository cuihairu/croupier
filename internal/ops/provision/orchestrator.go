package provision

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// AgentRegistry abstracts waiting for agent self-registration (backed by the server RegistryStore).
// Matching is by provision label (labelValue = run id): the agent's AgentID is decided by the agent
// itself and is not the terraform instance_id, so the cloud-init-injected dedicated label is the link.
type AgentRegistry interface {
	// WaitRegistered blocks until an agent with labelKey=labelValue registers, or times out.
	// Returns confirmed registered agent ids; empty means no registration before timeout.
	WaitRegistered(ctx context.Context, labelKey, labelValue string, timeout time.Duration) ([]string, error)
}

// ApprovalGate abstracts approvals in team ticket mode (backed by the server approvals store).
type ApprovalGate interface {
	// CreateApproval creates an approval record linked to runID and returns the approval id.
	CreateApproval(ctx context.Context, req *Request, runID string) (string, error)
	// CreateDestroyApproval creates an approval record for a destroy request linked to runID, returns approval id.
	CreateDestroyApproval(ctx context.Context, run *Run) (string, error)
	// Approved reports whether the approval is granted (false with err==nil means still pending).
	Approved(ctx context.Context, approvalID string) (bool, error)
}

// RunStore abstracts persistence of provision runs (gorm-backed in the API layer).
type RunStore interface {
	Create(ctx context.Context, r *Run) error
	Update(ctx context.Context, r *Run) error
	Get(ctx context.Context, id string) (*Run, error)
	List(ctx context.Context, limit int) ([]*Run, error)
	// CompareAndSwapState atomically sets to only when current state == from (includes a full row read-back).
	// Returns (success, current row); ok=false means concurrency moved state away (state gate),
	// current is then the actual row at CAS failure, nil if the row was concurrently deleted
	// (callers must not deref directly; format via casConflict).
	CompareAndSwapState(ctx context.Context, id, from, to string) (bool, *Run, error)
}

// Orchestrator drives the provision loop: validate -> render -> apply -> waitRegister -> adopt.
// Runner/Registry/Approval/Store are all injected via interfaces; tests use fakes on the same code path.
type Orchestrator struct {
	Runner     Runner
	Registry   AgentRegistry
	Approval   ApprovalGate
	Store      RunStore
	WorkDir    string // workdir prefix for each run
	InstallURL string // agent install script URL (injected into cloud-init)
	// InjectResumeParams injects server-side sensitive/topology params on approval resume
	// (beginResume): HubAddr/BootstrapToken into the persisted Request. These fields are not
	// stored (json:"-"); token may rotate while a ticket awaits approval, so resume must
	// re-inject or rendering yields empty hubAddr/token (#657). nil means no injection.
	InjectResumeParams func(*Request) error

	RegisterTimeout time.Duration // default 5m
	DefaultDiskGB   int           // template default disk size (0 uses template default)

	// applyMu serializes the apply section (shared by SubmitAsync/ResumeAsync background
	// goroutines and the synchronous test path): terraform is heavyweight and the pending->
	// applying state gate needs mutual exclusion under concurrent Resume. Guaranteed within
	// one instance; multiple server instances provisioning the same workdir interfere -- the
	// engine should run on a single server instance (see known boundaries in docs/review).
	applyMu sync.Mutex

	// destroyMu serializes destroy requests (RequestDestroy) Get -> check -> create approval ->
	// Update read-modify-write (TOCTOU dedup like #661): of concurrent duplicate requests only
	// the first passes and creates an approval; the rest see DestroyApprovalID set or non-adopted
	// state and are rejected, no orphan approvals. Destroy requests use a single server instance
	// (same boundary as applyMu); this lock stays independent of applyMu to avoid amplification.
	destroyMu sync.Mutex
}

// asyncApplyBudget caps the whole async apply loop: terraform apply has no timeout of its own, so
// an uncapped background goroutine could hang forever and leak. Covers apply + registration wait
// with a reasonable window (registration timeout defaults to 5m); on exceed, cancel and fail the run.
const asyncApplyBudget = 30 * time.Minute

var (
	// ErrRunNotPending: on resume the run is no longer pending (state gate rejects double runs).
	ErrRunNotPending = errors.New("provision: run not pending")
	// ErrRunNotApproved: approval not granted (rejected by ticket resume pre-check).
	ErrRunNotApproved = errors.New("provision: run not yet approved")
	// ErrRunNotDestroyPending: on destroy resume the run is no longer destroy_pending (state gate).
	ErrRunNotDestroyPending = errors.New("provision: run not destroy pending")
	// ErrRunNotDestroyable: on direct destroy the run is no longer adopted (not adopted/already destroyed/in flight).
	ErrRunNotDestroyable = errors.New("provision: run not destroyable")
)

// casConflict formats a CAS failure (concurrency moved state away) into a stable conflict error.
// current == nil means the row was concurrently deleted (allowed by the RunStore contract) -- do not deref
// (AUD-027: a real DB adapter once dropped the current row here, causing nil pointer panics in
// the failure branches of Resume/Destroy/DestroyResume).
func casConflict(base error, runID string, current *Run) error {
	if current == nil {
		return fmt.Errorf("%w: run %s", base, runID)
	}
	return fmt.Errorf("%w: run %s (state=%s)", base, runID, current.State)
}

const (
	defaultRegisterTimeout = 5 * time.Minute
	defaultDiskGB          = 40
	// maxCountPerRequest caps instances per provision request: prevents runaway cost/resources
	// from creating massive cloud instances at once (#663). Batch scale-out should be split across requests.
	maxCountPerRequest = 100
)

// NewRunID generates a run id (12-byte hex prefix).
func NewRunID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "prov-" + hex.EncodeToString(b)
}

// Validate checks the request and returns the normalized one.
func Validate(req *Request) (*Request, error) {
	if req == nil {
		return nil, fmt.Errorf("provision: nil request")
	}
	if req.Provider == "" {
		return nil, fmt.Errorf("provision: provider required")
	}
	valid := false
	for _, p := range AllProviders() {
		if p == req.Provider {
			valid = true
			break
		}
	}
	if !valid {
		return nil, fmt.Errorf("provision: unsupported provider %q", req.Provider)
	}
	if req.Region == "" {
		return nil, fmt.Errorf("provision: region required")
	}
	if req.Count < 1 {
		return nil, fmt.Errorf("provision: count must be >= 1")
	}
	if req.Count > maxCountPerRequest {
		return nil, fmt.Errorf("provision: count must be <= %d", maxCountPerRequest)
	}
	if req.Spec.InstanceType == "" {
		return nil, fmt.Errorf("provision: spec.instanceType required")
	}
	if req.GameID == "" {
		return nil, fmt.Errorf("provision: gameId required (纳管作用域)")
	}
	if req.Env == "" {
		return nil, fmt.Errorf("provision: env required (纳管作用域)")
	}
	if req.Policy == "" {
		req.Policy = PolicyDirect
	}
	if req.Policy != PolicyDirect && req.Policy != PolicyTicket {
		return nil, fmt.Errorf("provision: unsupported policy %q", req.Policy)
	}
	if req.Spec.DiskSizeGB <= 0 {
		req.Spec.DiskSizeGB = defaultDiskGB
	}
	if req.CloudInitExtra != "" {
		if err := validateCloudInitExtra(req.CloudInitExtra); err != nil {
			return nil, err
		}
	}
	return req, nil
}

// Submit is the policy-based entry: direct runs Create immediately; ticket first
// creates an approval record (pending), then executes via Resume after approval.
func (o *Orchestrator) Submit(ctx context.Context, req *Request) (*Run, error) {
	req, err := Validate(req)
	if err != nil {
		return nil, err
	}
	if req.Policy == PolicyTicket {
		run := &Run{
			ID:        NewRunID(),
			Request:   *req,
			State:     StatePending,
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
		}
		if err := o.Store.Create(ctx, run); err != nil {
			return nil, fmt.Errorf("provision: persist pending run: %w", err)
		}
		approvalID, err := o.Approval.CreateApproval(ctx, req, run.ID)
		if err != nil {
			return nil, fmt.Errorf("provision: create approval: %w", err)
		}
		run.ApprovalID = approvalID
		run.UpdatedAt = time.Now()
		if err := o.Store.Update(ctx, run); err != nil {
			return nil, fmt.Errorf("provision: persist approval link: %w", err)
		}
		return run, nil
	}
	return o.Create(ctx, req)
}

// Create runs the full scale-out: render -> apply -> waitRegister -> adopt. Blocks until adopted or failed.
func (o *Orchestrator) Create(ctx context.Context, req *Request) (*Run, error) {
	req, err := Validate(req)
	if err != nil {
		return nil, err
	}
	run := &Run{
		ID:        NewRunID(),
		Request:   *req,
		State:     StateApplying,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	if err := o.Store.Create(ctx, run); err != nil {
		return nil, fmt.Errorf("provision: persist run: %w", err)
	}
	if err := o.apply(ctx, run); err != nil {
		return run, err
	}
	return run, nil
}

// apply is the core execution section of Create (including state progression).
func (o *Orchestrator) apply(ctx context.Context, run *Run) error {
	fail := func(err error) error {
		run.State = StateFailed
		run.Error = err.Error()
		run.UpdatedAt = time.Now()
		if updateErr := o.Store.Update(ctx, run); updateErr != nil {
			return fmt.Errorf("provision: persist failed state: %w (apply error: %v)", updateErr, err)
		}
		return err
	}
	workDir, err := o.writeWorkDir(run)
	if err != nil {
		return fail(err)
	}
	if err := o.Runner.Init(ctx, workDir); err != nil {
		return fail(fmt.Errorf("provision init: %w", err))
	}
	cloudInit, err := renderCloudInit(CloudInitOptions{
		HubAddr:         run.Request.HubAddr,
		BootstrapToken:  run.Request.BootstrapToken,
		AgentInstallURL: o.InstallURL,
		RunID:           run.ID,
		Extra:           run.Request.CloudInitExtra,
	})
	if err != nil {
		return fail(fmt.Errorf("provision render cloud-init: %w", err))
	}
	vars := map[string]string{
		"region":        run.Request.Region,
		"instance_type": run.Request.Spec.InstanceType,
		"user_data":     cloudInit,
		"count":         fmt.Sprintf("%d", run.Request.Count),
		"name_prefix":   "croupier-" + run.Request.GameID + "-" + run.Request.Env,
		"disk_size":     fmt.Sprintf("%d", run.Request.Spec.DiskSizeGB),
	}
	if run.Request.Spec.Image != "" {
		vars["image"] = run.Request.Spec.Image
	}
	outputs, err := o.Runner.Apply(ctx, workDir, vars)
	if err != nil {
		return fail(fmt.Errorf("provision apply: %w", err))
	}
	run.Outputs = outputs
	run.State = StateWaitingRegister
	run.UpdatedAt = time.Now()
	if err := o.Store.Update(ctx, run); err != nil {
		return fail(fmt.Errorf("provision persist after apply: %w", err))
	}

	timeout := o.RegisterTimeout
	if timeout <= 0 {
		timeout = defaultRegisterTimeout
	}
	reg, err := o.Registry.WaitRegistered(ctx, ProvisionLabelKey, run.ID, timeout)
	if err != nil {
		return fail(fmt.Errorf("wait register: %w", err))
	}
	if len(reg) == 0 {
		// Empty registration = timeout with no agent: adoption precondition (successful registration) fails, so fail rather than adopt nothing.
		err := fmt.Errorf("wait register: no agent registered within %s", timeout)
		return fail(err)
	}
	run.AgentIDs = reg
	run.State = StateAdopted
	run.UpdatedAt = time.Now()
	if err := o.Store.Update(ctx, run); err != nil {
		return fail(fmt.Errorf("provision persist after adopt: %w", err))
	}
	return nil
}

// writeWorkDir renders main.tf into the work directory.
func (o *Orchestrator) writeWorkDir(run *Run) (string, error) {
	mainTF, err := renderTemplate(run.Request.Provider, run.Request)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(o.WorkDir, run.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("provision: mkdir %s: %w", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(mainTF), 0o600); err != nil {
		return "", fmt.Errorf("provision: write main.tf: %w", err)
	}
	return dir, nil
}

// Resume runs Create after ticket approval (reusing the persisted Run's request).
// Blocks synchronously until apply/registration completes (test and batch paths); the
// HTTP entry uses ResumeAsync instead (does not block the request).
func (o *Orchestrator) Resume(ctx context.Context, runID string) (*Run, error) {
	run, err := o.beginResume(ctx, runID)
	if err != nil {
		return nil, err
	}
	o.applyMu.Lock()
	defer o.applyMu.Unlock()
	if err := o.apply(ctx, run); err != nil {
		return run, err
	}
	return run, nil
}

// SubmitAsync is the HTTP-entry policy submission (non-blocking): ticket goes through Submit
// (creates the approval record and returns pending, itself non-blocking); direct persists
// applying then runs the full apply loop in a background goroutine. Apply + wait takes minutes
// and must not hang off the HTTP request ctx -- cancelled at request end, terraform killed mid-way.
func (o *Orchestrator) SubmitAsync(ctx context.Context, req *Request) (*Run, error) {
	req, err := Validate(req)
	if err != nil {
		return nil, err
	}
	if req.Policy == PolicyTicket {
		return o.Submit(ctx, req)
	}
	run := &Run{
		ID:        NewRunID(),
		Request:   *req,
		State:     StateApplying,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	if err := o.Store.Create(ctx, run); err != nil {
		return nil, fmt.Errorf("provision: persist run: %w", err)
	}
	submitted := *run // copy before spawn: goroutine creation happens-before later rewrites of the run pointer
	o.spawnApply(run)
	return &submitted, nil
}

// ResumeAsync is the HTTP-entry approval resume (non-blocking): synchronously double-checks
// pending + approval and advances to applying (state gate for concurrent resumes: advance precedes
// the background run, so of two resumes only the first passes the pending check), then runs apply in background.
func (o *Orchestrator) ResumeAsync(ctx context.Context, runID string) (*Run, error) {
	run, err := o.beginResume(ctx, runID)
	if err != nil {
		return nil, err
	}
	resumed := *run // copy before spawn: goroutine creation happens-before later rewrites of the run pointer
	o.spawnApply(run)
	return &resumed, nil
}

// beginResume is the synchronous prelude shared by Resume/ResumeAsync: pending check ->
// approval check -> advance to applying and persist. Advancing first ensures mutual exclusion
// of concurrent resumes (the second one sees a state no longer pending).
func (o *Orchestrator) beginResume(ctx context.Context, runID string) (*Run, error) {
	run, err := o.Store.Get(ctx, runID)
	if err != nil {
		return nil, err
	}
	if run.State != StatePending {
		return nil, fmt.Errorf("%w: run %s (state=%s)", ErrRunNotPending, runID, run.State)
	}
	if o.InjectResumeParams != nil {
		if err := o.InjectResumeParams(&run.Request); err != nil {
			return nil, fmt.Errorf("provision: inject resume params: %w", err)
		}
	}
	ok, err := o.Approval.Approved(ctx, run.ApprovalID)
	if err != nil {
		return nil, fmt.Errorf("provision: check approval: %w", err)
	}
	if !ok {
		return nil, fmt.Errorf("%w: run %s", ErrRunNotApproved, runID)
	}
	// Atomic pending->applying CAS: of concurrent ResumeAsync calls only the first passes;
	// the second sees state no longer pending (#661, previously non-atomic Get->check->Update).
	ok, current, err := o.Store.CompareAndSwapState(ctx, runID, string(StatePending), string(StateApplying))
	if err != nil {
		return nil, fmt.Errorf("provision: cas applying: %w", err)
	}
	if !ok {
		return nil, casConflict(ErrRunNotPending, runID, current)
	}
	// CAS read-back current lacks the injected sensitive/topology params (not persisted),
	// so copy validated HubAddr/BootstrapToken onto current for apply rendering (#657).
	current.Request.HubAddr = run.Request.HubAddr
	current.Request.BootstrapToken = run.Request.BootstrapToken
	return current, nil
}

// spawnApply runs the full apply loop in a background goroutine. It uses an independent
// context (capped by asyncApplyBudget so a hung terraform cannot leak the goroutine), not
// the HTTP request ctx; failures are already persisted as failed by apply, so only log here.
func (o *Orchestrator) spawnApply(run *Run) {
	go func() {
		bg, cancel := context.WithTimeout(context.Background(), asyncApplyBudget)
		defer cancel()
		o.applyMu.Lock()
		defer o.applyMu.Unlock()
		if err := o.apply(bg, run); err != nil {
			slog.Default().Error("provision: async apply failed", "run", run.ID, "error", err)
		}
	}()
}

// Destroy reclaims resources (called after OPS-002 drain; just the terraform destroy primitive).
func (o *Orchestrator) Destroy(ctx context.Context, runID string) error {
	run, err := o.Store.Get(ctx, runID)
	if err != nil {
		return err
	}
	if run.State != StateAdopted && run.State != StateDestroyFailed {
		return fmt.Errorf("%w: run %s (state=%s)", ErrRunNotDestroyable, runID, run.State)
	}
	from := string(run.State)
	ok, current, err := o.Store.CompareAndSwapState(ctx, runID, from, string(StateDestroying))
	if err != nil {
		return fmt.Errorf("provision: cas destroying: %w", err)
	}
	if !ok {
		return casConflict(ErrRunNotDestroyable, runID, current)
	}
	o.applyMu.Lock()
	defer o.applyMu.Unlock()
	return o.runDestroy(ctx, current)
}

// RequestDestroy is the destroy request entry (workflow mode): run must be adopted;
// creates an approval record and advances to destroy_pending (destroy runs only after approval).
func (o *Orchestrator) RequestDestroy(ctx context.Context, runID string) (*Run, error) {
	o.destroyMu.Lock()
	defer o.destroyMu.Unlock()

	run, err := o.Store.Get(ctx, runID)
	if err != nil {
		return nil, err
	}
	if run.State != StateAdopted {
		return nil, fmt.Errorf("%w: run %s (state=%s)", ErrRunNotDestroyPending, runID, run.State)
	}
	if run.DestroyApprovalID != "" {
		return nil, fmt.Errorf("provision: destroy approval already requested for %s", runID)
	}
	approvalID, err := o.Approval.CreateDestroyApproval(ctx, run)
	if err != nil {
		return nil, fmt.Errorf("provision: create destroy approval: %w", err)
	}
	run.DestroyApprovalID = approvalID
	run.State = StateDestroyPending
	run.UpdatedAt = time.Now()
	if err := o.Store.Update(ctx, run); err != nil {
		return nil, fmt.Errorf("provision: persist destroy approval: %w", err)
	}
	return run, nil
}

// DestroyResume runs the terraform destroy primitive after approval. Blocks synchronously
// until destroy completes (same path as Destroy; the HTTP entry uses a background goroutine).
func (o *Orchestrator) DestroyResume(ctx context.Context, runID string) (*Run, error) {
	run, err := o.Store.Get(ctx, runID)
	if err != nil {
		return nil, err
	}
	if run.State != StateDestroyPending && run.State != StateDestroyFailed {
		return nil, fmt.Errorf("%w: run %s (state=%s)", ErrRunNotDestroyPending, runID, run.State)
	}
	if run.DestroyApprovalID == "" {
		return nil, fmt.Errorf("provision: destroy approval not requested for %s", runID)
	}
	ok, err := o.Approval.Approved(ctx, run.DestroyApprovalID)
	if err != nil {
		return nil, fmt.Errorf("provision: check destroy approval: %w", err)
	}
	if !ok {
		return nil, fmt.Errorf("%w: run %s", ErrRunNotApproved, runID)
	}
	// Atomic destroy_pending->destroying CAS + applyMu: of concurrent destroys only one passes,
	// mutually exclusive with in-flight applies (same workdir terraform state must not race).
	ok, current, err := o.Store.CompareAndSwapState(ctx, runID, string(run.State), string(StateDestroying))
	if err != nil {
		return nil, fmt.Errorf("provision: cas destroying: %w", err)
	}
	if !ok {
		return nil, casConflict(ErrRunNotDestroyPending, runID, current)
	}
	o.applyMu.Lock()
	defer o.applyMu.Unlock()
	if err := o.runDestroy(ctx, current); err != nil {
		return current, err
	}
	return current, nil
}

// persistCtx derives a persistence context independent of the request ctx (WithoutCancel
// + timeout). After client disconnect (HTTP ctx cancelled) destroy_failed/destroyed must still
// persist, or the run stays stuck in destroying; reusing a cancelled ctx aborts UPDATE in real DB.
func persistCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
}

// runDestroy runs the terraform destroy primitive and persists destroyed (shared section).
func (o *Orchestrator) runDestroy(ctx context.Context, run *Run) error {
	// state already advanced to destroying by CAS/check (or adopted->destroying),
	// so here only I/O + persist destroyed.
	dir := filepath.Join(o.WorkDir, run.ID)
	if _, err := os.Stat(filepath.Join(dir, "main.tf")); err != nil {
		return o.failDestroy(ctx, run, fmt.Errorf("provision: workdir for %s not found: %w", run.ID, err))
	}
	dctx, dcancel := context.WithTimeout(context.WithoutCancel(ctx), asyncApplyBudget)
	defer dcancel()
	if err := o.Runner.Destroy(dctx, dir); err != nil {
		return o.failDestroy(ctx, run, fmt.Errorf("provision destroy: %w", err))
	}
	run.State = StateDestroyed
	run.Error = ""
	run.UpdatedAt = time.Now()
	pctx, cancel := persistCtx(ctx)
	defer cancel()
	return o.Store.Update(pctx, run)
}

// failDestroy persists destroy failure as destroy_failed (not stuck in destroying), so both
// Destroy (needs adopted/destroy_failed) and DestroyResume (needs destroy_pending/
// destroy_failed) can retry. Persistence errors are also returned (visible to caller).
func (o *Orchestrator) failDestroy(ctx context.Context, run *Run, err error) error {
	run.State = StateDestroyFailed
	run.Error = err.Error()
	run.UpdatedAt = time.Now()
	pctx, cancel := persistCtx(ctx)
	defer cancel()
	if updateErr := o.Store.Update(pctx, run); updateErr != nil {
		return fmt.Errorf("provision: persist destroy failed state: %w (destroy error: %v)", updateErr, err)
	}
	return err
}
