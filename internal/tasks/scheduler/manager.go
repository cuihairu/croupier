package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
)

// Dispatcher is the dispatch interface called on trigger (implemented by the
// dispatch layer; isomorphic with task.TaskRuntime.StartTask for test doubles).
type Dispatcher interface {
	StartTask(ctx context.Context, req *sdkv1.InvokeRequest) (*sdkv1.StartTaskResponse, error)
}

// LocalRunner is the server-local execution surface (incident_report schedules
// bypass the Dispatcher/Agent chain; the report generator runs in-process).
// It is wired in by svc (the report generator in internal/api/incident).
type LocalRunner interface {
	Run(ctx context.Context, s *model.TaskSchedule) error
}

// GovernDecision is the decision from the execution governance callback (ARCH-024).
type GovernDecision int

const (
	// GovernAllow means governance passed; continue dispatch.
	GovernAllow GovernDecision = iota
	// GovernApprovalRequired means policy requires approval: the callback has created an
	// approval request; the scheduler skips dispatch and the run-log records approval_required.
	GovernApprovalRequired
	// GovernDenied means governance denied (disabled/unassigned/insufficient permission/revoked):
	// no dispatch; the run-log records failed and err carries the denial reason.
	GovernDenied
)

// GovernHook is an injectable execution governance callback (ARCH-024): called before each automatic
// trigger, it re-authorizes per trigger using the schedule creator (s.Actor) as the automation
// principal, so revocation stops raw dispatch. Wired from svc/cmd to functioninvoke.Govern;
// nil means backward compatible behavior (no governance, as before governance was introduced).
type GovernHook func(ctx context.Context, s *model.TaskSchedule) (GovernDecision, error)

// ScheduleStore is the minimal store interface required by the scheduler.
type ScheduleStore interface {
	ListDue(ctx context.Context, now time.Time, limit int) ([]model.TaskSchedule, error)
	UpdateSchedule(ctx context.Context, id uint, updates map[string]interface{}) error
	// HasRunLog reports whether the trigger slot is already recorded (idempotency window).
	HasRunLog(ctx context.Context, scheduleID uint, slot time.Time) (bool, error)
	// CreateRunLog writes a trigger record; a unique-index conflict returns false (concurrency guard).
	CreateRunLog(ctx context.Context, log *model.TaskScheduleRunLog) (bool, error)
	// GetRunLog fetches the trigger record for a slot ((nil, nil) = not
	// found). ARCH-023 lease checks read the existing claim's CreatedAt/Status.
	GetRunLog(ctx context.Context, scheduleID uint, slot time.Time) (*model.TaskScheduleRunLog, error)
	// UpdateRunLog writes back the dispatch result after claiming a slot (ARCH-023: claim before dispatch).
	UpdateRunLog(ctx context.Context, scheduleID uint, slot time.Time, taskRunID, status, message string) error
	// ListStaleClaimsAfter lists claimed records with created_at < before, paginated by cursor (ARCH-023
	// cross-slot crash recovery: stale claims on old slots are not the current trigger slot, so a unified scan
	// resolves them; id > cursor excludes processed pages. The cursor uses the primary key id, not created_at,
	// because created_at is not unique and multiple rows with the same timestamp would make ">= cursor"
	// repeat the same page. cursor 0 = start from the beginning. Sorted by id ASC to ensure full convergence.
	ListStaleClaimsAfter(ctx context.Context, before time.Time, cursor uint, limit int) ([]model.TaskScheduleRunLog, error)
	// LastRunStatus returns a TaskRun's terminal status ("" = not terminal or not found). AUD-087:
	// routes by the schedule's (gameID, env) because task_runs is a game model; in multiGame
	// mode it lives in that scope's game DB, not the meta DB. Lookup failures are returned as
	// error (distinct from ("", nil) for not found/not terminal); callers must not swallow it.
	LastRunStatus(ctx context.Context, gameID, env, taskRunID string) (string, error)
}

// Manager is the scheduler loop.
type Manager struct {
	store      ScheduleStore
	dispatch   Dispatcher
	local      LocalRunner
	govern     GovernHook
	interval   time.Duration
	nowFn      func() time.Time
	claimLease time.Duration // ARCH-023 claim lease: exceeding it means the claimer is considered crashed
	mu         sync.Mutex
	started    bool
	stopped    bool // Stop has been called (idempotency guard: a second call does not close stopCh again)
	stopCh     chan struct{}
	stoppedCh  chan struct{}
	// lifecycleCtx is cancelled by Stop so a blocked
	// tick (store/dispatch on the lifecycle context) aborts instead of
	// keeping the loop from exiting, which would make the runServer defer
	// StopScheduler hang past the 30s shutdown budget (ARCH-017 R30-07).
	lifecycleCtx    context.Context
	lifecycleCancel context.CancelFunc
	// stopTimeout is the hard bound for Stop waiting on loop exit (0 = defaultStopTimeout). The
	// lifecycle ctx only interrupts calls that honor cancellation; uncancellable hangs (e.g. a
	// driver ignoring ctx, a drill injecting a tick hook) still block stoppedCh, so Stop needs
	// a hard bound or both direct calls and defer fallbacks would wait forever (ARCH-017).
	stopTimeout time.Duration
	// tickHook is called at the start of each tick (shutdown drill injects a hang point here; always nil in production).
	tickHook func()
}

// NewManager creates a scheduler manager. interval is the scan period (default 30s).
func NewManager(store ScheduleStore, dispatch Dispatcher) *Manager {
	return &Manager{
		store:      store,
		dispatch:   dispatch,
		interval:   30 * time.Second,
		nowFn:      time.Now,
		claimLease: 60 * time.Second,
		stopCh:     make(chan struct{}),
		stoppedCh:  make(chan struct{}),
	}
}

// SetLocalRunner injects the server-local execution surface
// (for Kind=incident_report routing). nil clears it.
func (m *Manager) SetLocalRunner(r LocalRunner) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.local = r
}

// SetGovernHook injects the execution governance callback (ARCH-024). nil clears it for backward-compatible
// (ungoverned) behavior. It is read before each trigger, so injection only needs to precede the first automatic trigger.
func (m *Manager) SetGovernHook(h GovernHook) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.govern = h
}

// SetInterval overrides the scan period (for tests).
func (m *Manager) SetInterval(d time.Duration) { m.interval = d }

// SetNow overrides the clock (for tests).
func (m *Manager) SetNow(fn func() time.Time) { m.nowFn = fn }

// SetClaimLease overrides the claim lease duration (for tests; default 60s).
func (m *Manager) SetClaimLease(d time.Duration) { m.claimLease = d }

// SetStopTimeout overrides the hard bound for Stop waiting on loop exit
// (for tests; default defaultStopTimeout). Call before Start (stopTimeout
// is read at Stop time, so calling after Start is also safe).
func (m *Manager) SetStopTimeout(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stopTimeout = d
}

// SetTickHook injects a pre-hook at the start of each tick (for shutdown drills; never set in production). The hook
// is called outside the lock; blocking it simulates the R30-07 scenario where a tick hangs on a context.Background
// DB call (the hang does not observe lifecycle ctx, so Stop's hard bound catches it). nil clears it.
func (m *Manager) SetTickHook(h func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tickHook = h
}

// Start launches the scheduling loop (non-blocking).
func (m *Manager) Start() {
	m.mu.Lock()
	if m.started {
		m.mu.Unlock()
		return
	}
	m.started = true
	// Lifecycle context: canceled on Stop so an in-progress tick
	// using it is aborted, keeping Stop bounded (ARCH-017 R30-07).
	m.lifecycleCtx, m.lifecycleCancel = context.WithCancel(context.Background())
	m.mu.Unlock()
	go m.loop()
}

// defaultStopTimeout is the default hard bound for Stop waiting on loop exit. The lifecycle ctx interrupts
// cancellation-aware calls promptly; uncancellable hangs (driver ignoring ctx, drill-injected tick
// hook) still need a hard bound, or both direct calls and runServer's defer fallback would wait forever
// (ARCH-017 R30-07: the unbounded defer StopScheduler still runs after the outer 30s timeout returns).
const defaultStopTimeout = 5 * time.Second

// Stop halts the scheduling loop and waits for exit: first it cancels the lifecycle ctx (interrupting
// cancellation-aware blocking calls immediately), then waits at most stopTimeout (default defaultStopTimeout) for
// the loop to exit. Idempotent (ARCH-017: graceful shutdown calls StopScheduler explicitly before closing pools,
// while runServer's defer remains a fallback, so a second call must be safe). On timeout the loop may still be
// stuck in a tick: shutdown proceeds (pool close/flush is handled later), the stuck goroutine is reclaimed when
// the process exits; once the tick returns, the loop still observes the closed stopCh and exits on its own.
func (m *Manager) Stop() {
	m.mu.Lock()
	if !m.started {
		m.mu.Unlock()
		return
	}
	timeout := m.stopTimeout
	if timeout <= 0 {
		timeout = defaultStopTimeout
	}
	if m.stopped {
		m.mu.Unlock()
		m.waitStopped(timeout)
		return
	}
	m.stopped = true
	if m.lifecycleCancel != nil {
		m.lifecycleCancel()
	}
	m.mu.Unlock()
	close(m.stopCh)
	m.waitStopped(timeout)
}

// waitStopped waits a bounded time for loop exit: normally returns when stoppedCh closes;
// with a stuck tick it returns on timeout (with a log), without blocking the caller.
func (m *Manager) waitStopped(timeout time.Duration) {
	select {
	case <-m.stoppedCh:
	case <-time.After(timeout):
		slog.Warn("scheduler: stop timed out; a stuck tick may still be running",
			"timeout", timeout.String())
	}
}

func (m *Manager) loop() {
	defer close(m.stoppedCh)
	ticker := time.NewTicker(m.interval)
	defer ticker.Stop()
	for {
		select {
		case <-m.stopCh:
			return
		case <-ticker.C:
			m.tick(m.nowFn())
		}
	}
}

// tick processes one scan cycle: due triggers plus cross-slot claim recovery (ARCH-023 R30-04).
func (m *Manager) tick(now time.Time) {
	m.mu.Lock()
	h := m.tickHook
	m.mu.Unlock()
	if h != nil {
		h() // called outside the lock: a drill blocks it to simulate a tick stuck ignoring lifecycle ctx
	}
	// Lifecycle context: Stop cancels it so a stuck store/dispatch call aborts
	// instead of blocking forever on context.Background(); the latter would
	// make Stop wait on stoppedCh without bound and leave runServer's defer
	// StopScheduler hanging past the 30s shutdown budget (ARCH-017 R30-07).
	ctx := m.lifecycleCtx
	if ctx == nil {
		ctx = context.Background()
	}
	due, err := m.store.ListDue(ctx, now, 100)
	if err != nil {
		slog.Warn("scheduler: list due schedules failed", "error", err)
		return
	}
	for i := range due {
		m.triggerSchedule(ctx, &due[i], now)
	}
	m.reapStaleClaims(ctx, now)
}

// reapStaleClaims scans across slots for claimed records whose lease expired (ARCH-023 R30-04 recovery gap): stale
// claims left by a crashed claimer are not in the current trigger slot (triggerSchedule only resolves the current slot),
// so this lists and resolves them to indeterminate by lease window; the run-log no longer stays claimed forever and the
// audit retains "dispatch outcome unknown". Never redispatch (a resend would gamble on a second run after a post-dispatch
// interruption; final business side-effect dedup is GAME-010). Active claims (within lease) are left untouched.
func (m *Manager) reapStaleClaims(ctx context.Context, now time.Time) {
	const pageSize = 100
	var cursor uint
	for {
		stale, err := m.store.ListStaleClaimsAfter(ctx, now.Add(-m.claimLease), cursor, pageSize)
		if err != nil {
			slog.Warn("scheduler: list stale claims failed", "error", err)
			return
		}
		if len(stale) == 0 {
			return
		}
		for i := range stale {
			rec := &stale[i]
			slog.Warn("scheduler: stale claim lease expired, mark indeterminate",
				"schedule", rec.ScheduleID, "slot", rec.Slot.Format(time.RFC3339),
				"age", now.Sub(rec.CreatedAt).String())
			if err := m.store.UpdateRunLog(ctx, rec.ScheduleID, rec.Slot, "",
				model.RunLogIndeterminate, "claim lease expired; dispatch outcome unknown (crash before writeback)"); err != nil {
				slog.Warn("scheduler: resolve stale claim failed",
					"schedule", rec.ScheduleID, "slot", rec.Slot.Format(time.RFC3339), "error", err)
				return
			}
		}
		last := stale[len(stale)-1]
		cursor = last.ID
		if len(stale) < pageSize {
			return
		}
	}
}

// triggerSchedule triggers a single schedule: idempotency check -> dispatch -> update status and next time.
func (m *Manager) triggerSchedule(ctx context.Context, s *model.TaskSchedule, now time.Time) {
	spec, err := ParseCron(s.CronExpr)
	if err != nil {
		// Broken definition: go straight to dead_letter to avoid erroring on every cycle.
		slog.Error("scheduler: invalid cron, moving to dead_letter", "schedule", s.ID, "expr", s.CronExpr)
		_ = m.store.UpdateSchedule(ctx, s.ID, map[string]interface{}{
			"status": model.ScheduleStatusDeadLetter, "message": "invalid cron: " + err.Error(),
			"next_triggered_at": nil,
		})
		return
	}

	slot := triggerSlot(s, now)
	// ARCH-023 claim before dispatch: CreateRunLog's (schedule_id, slot) unique index is the claim
	// token. A unique conflict (claimed==false) means another instance claimed this slot, so only advance the
	// next trigger time and do not dispatch. The old order (HasRunLog check -> dispatch -> write record later
	// ignoring conflicts) let both managers pass the check, both dispatch, and leave only one unique record.
	// AUD-028: the slot must use the scheduled occurrence time (NextTriggeredAt), not processing time, so two
	// instances reading the same due record (same occurrence time) claim the same slot even across minutes and
	// the unique index can arbitrate; using Slot(now) previously produced :59 vs :00 slots and double dispatch.
	claimed, err := m.store.CreateRunLog(ctx, &model.TaskScheduleRunLog{
		ScheduleID: s.ID, Slot: slot, Status: "claimed",
	})
	if err != nil {
		// Infrastructure error: prefer no dispatch over a duplicate-dispatch risk; do not advance, retry the same slot next cycle.
		slog.Warn("scheduler: claim run slot failed, skip dispatch", "schedule", s.ID, "error", err)
		return
	}
	if !claimed {
		// Already claimed: another instance holds the slot, or it is a leftover from a crashed claimer. First resolve stale
		// claims (lease expired -> indeterminate terminal state, dispatch outcome unknown), then advance the next trigger time.
		m.resolveStaleClaim(ctx, s, slot, now)
		m.advance(s, spec, now, nil)
		return
	}

	// Before triggering, check the previous run's terminal status and update the consecutive-failure
	// counter. AUD-087: the lookup routes by the schedule's (gameID, env) because task_runs lives
	// in that scope's game DB; using the meta connection in multiGame mode always reports "not found", so
	// failures would never increment and successes would never reset. A lookup failure (scope resolution
	// failure/DB error) differs from "not found/not terminal": do not swallow it silently; log a
	// warning, keep the counter unchanged (no guessing), and continue dispatch without blocking the loop.
	failures := s.ConsecutiveFailures
	if s.LastRunID != "" {
		status, err := m.store.LastRunStatus(ctx, s.GameID, s.Env, s.LastRunID)
		switch {
		case err != nil:
			slog.Warn("scheduler: last run status lookup failed",
				"schedule", s.ID, "gameId", s.GameID, "env", s.Env, "run", s.LastRunID, "error", err)
		case isFailure(status):
			failures++
		case isSuccess(status):
			failures = 0
		}
	}

	maxFailed := s.MaxFailedRuns
	if maxFailed <= 0 {
		maxFailed = 5
	}
	if failures >= maxFailed {
		slog.Warn("scheduler: schedule exceeded max failures, dead_letter", "schedule", s.ID, "failures", failures)
		_ = m.store.UpdateRunLog(ctx, s.ID, slot, "", "skipped", "dead_letter: consecutive failures reached limit")
		_ = m.store.UpdateSchedule(ctx, s.ID, map[string]interface{}{
			"status":               model.ScheduleStatusDeadLetter,
			"consecutive_failures": failures,
			"next_triggered_at":    nil,
		})
		return
	}

	// server-local routing: the report generator runs in-process (not through Dispatcher, no TaskRun).
	// When Kind does not match or LocalRunner is not injected, fall back to the existing dispatch
	// chain. Kind=incident_report is an in-process generator (not registered-function dispatch),
	// so function-level execution governance does not apply; it returned in the branch above.
	m.mu.Lock()
	local := m.local
	m.mu.Unlock()
	if s.Kind == model.ScheduleKindIncidentReport && local != nil {
		m.triggerLocal(ctx, local, s, slot, spec, now, failures)
		return
	}

	// Execution admission (ARCH-024 injectable governance service): automatic triggers re-authorize
	// per trigger using the schedule creator (s.Actor) as the automation principal, so revocation stops
	// raw dispatch. With no governance hook (nil), behavior is backward compatible. Allow -> dispatch;
	// ApprovalRequired / Denied -> skip dispatch, record the run-log, and advance the next trigger time.
	m.mu.Lock()
	govern := m.govern
	m.mu.Unlock()
	if govern != nil {
		decision, gerr := govern(ctx, s)
		switch decision {
		case GovernApprovalRequired:
			// Policy requires approval: the governance callback has created the approval request; skip dispatch.
			slog.Info("scheduler: approval required, skip dispatch", "schedule", s.ID, "slot", slot.Format(time.RFC3339))
			_ = m.store.UpdateRunLog(ctx, s.ID, slot, "", "approval_required", "")
			m.advance(s, spec, now, nil)
			return
		case GovernDenied:
			msg := "governance denied"
			if gerr != nil {
				msg = "governance denied: " + gerr.Error()
			}
			slog.Warn("scheduler: governance denied, skip dispatch", "schedule", s.ID, "slot", slot.Format(time.RFC3339), "error", gerr)
			_ = m.store.UpdateRunLog(ctx, s.ID, slot, "", "failed", msg)
			m.advance(s, spec, now, nil)
			return
		default: // GovernAllow: continue dispatch
		}
	}

	// Dispatch a TaskRun (scope is passed via metadata, same convention as task.Start).
	var meta map[string]string
	if len(s.Metadata) > 0 {
		_ = json.Unmarshal(s.Metadata, &meta)
	}
	if meta == nil {
		meta = map[string]string{}
	}
	meta["gameId"] = s.GameID
	meta["env"] = s.Env
	meta["scheduleId"] = fmt.Sprintf("%d", s.ID)
	req := &sdkv1.InvokeRequest{
		FunctionId: s.FunctionID,
		Payload:    []byte(s.Payload.String()),
		Metadata:   meta,
	}

	runID := ""
	trigStatus := "dispatched"
	trigMsg := ""
	resp, err := m.dispatch.StartTask(ctx, req)
	if err != nil {
		// AUD-086: a definite dispatch failure (err non-nil with no runID; the outcome is known, not unknown) counts
		// toward consecutive failures. Previously the error path wrote back the old value and cleared last_run_id, so the
		// next trigger's terminal-status lookup (empty LastRunID) did not advance the counter, the threshold never fired,
		// and dispatch repeated indefinitely. Unknown outcomes (indeterminate from an expired claim lease, terminal status
		// not written) are not in this branch and keep the existing semantics of not counting as failures; definite success
		// (previous run terminal status succeeded) is likewise reset by the pre-trigger lookup. This tick's threshold check
		// already happened before dispatch, so exceeding it here stops dispatch at the next due trigger (dead_letter).
		trigStatus = "failed"
		trigMsg = err.Error()
		failures++
		slog.Warn("scheduler: dispatch failed", "schedule", s.ID, "error", err)
	} else if resp != nil {
		runID = resp.GetTaskId()
	}

	// Write back the dispatch result after claiming (the claim was written before triggering).
	_ = m.store.UpdateRunLog(ctx, s.ID, slot, runID, trigStatus, trigMsg)

	updates := map[string]interface{}{
		"last_triggered_at":    now,
		"last_run_id":          runID,
		"consecutive_failures": failures,
	}
	m.advanceWith(s, spec, now, updates)
	_ = m.store.UpdateSchedule(ctx, s.ID, updates)
}

// resolveStaleClaim handles an existing claim record on an occupied slot
// (ARCH-023 crash recovery). A claim still marked claimed past its lease is
// treated as the claimer having crashed, covering two interruption types:
//   - claim without dispatch: the task was never sent; the slot is resolved
//     to indeterminate and advanced;
//   - dispatch without writeback: the task may have been sent but no result
//     was recorded.
//
// The two cannot be distinguished, so R30-04 forbids recording a definite
// failure: indeterminate is the only honest terminal state, "dispatch outcome
// unknown", with the audit retaining a manual verification entry point. Key
// constraint: never redispatch; active claims and terminal records only advance.
func (m *Manager) resolveStaleClaim(ctx context.Context, s *model.TaskSchedule, slot time.Time, now time.Time) {
	rec, err := m.store.GetRunLog(ctx, s.ID, slot)
	if err != nil {
		slog.Warn("scheduler: read existing run log failed", "schedule", s.ID, "error", err)
		return
	}
	if rec == nil || rec.Status != model.RunLogClaimed {
		return
	}
	age := now.Sub(rec.CreatedAt)
	if age <= m.claimLease {
		return
	}
	slog.Warn("scheduler: claim lease expired, mark indeterminate",
		"schedule", s.ID, "slot", slot.Format(time.RFC3339), "age", age.String())
	_ = m.store.UpdateRunLog(ctx, s.ID, slot, "", model.RunLogIndeterminate,
		"claim lease expired; dispatch outcome unknown (crash before writeback)")
}

// triggerLocal runs a server-local schedule (Kind=incident_report): it calls LocalRunner synchronously;
// success resets the failure counter, failure adds one; the run-log gets dispatched/failed (no
// TaskRunID; not through the async task chain). Claiming was already done in triggerSchedule.
func (m *Manager) triggerLocal(ctx context.Context, local LocalRunner, s *model.TaskSchedule, slot time.Time, spec *CronSpec, now time.Time, failures int) {
	err := local.Run(ctx, s)
	status, msg := "dispatched", ""
	if err != nil {
		status, msg = "failed", err.Error()
		failures++
		slog.Warn("scheduler: local run failed", "schedule", s.ID, "error", err)
	} else {
		failures = 0
	}
	_ = m.store.UpdateRunLog(ctx, s.ID, slot, "", status, msg)
	updates := map[string]interface{}{
		"last_triggered_at":    now,
		"consecutive_failures": failures,
	}
	m.advanceWith(s, spec, now, updates)
	_ = m.store.UpdateSchedule(ctx, s.ID, updates)
}

// advance only moves the next trigger time (idempotent hit path).
func (m *Manager) advance(s *model.TaskSchedule, spec *CronSpec, now time.Time, updates map[string]interface{}) {
	if updates == nil {
		updates = map[string]interface{}{}
	}
	m.advanceWith(s, spec, now, updates)
	_ = m.store.UpdateSchedule(context.Background(), s.ID, updates)
}

func (m *Manager) advanceWith(s *model.TaskSchedule, spec *CronSpec, now time.Time, updates map[string]interface{}) {
	next := spec.Next(now)
	updates["next_triggered_at"] = next
}

// triggerSlot returns the claim slot for this trigger: it uses the scheduled occurrence time (NextTriggeredAt),
// not processing time (AUD-028). Two instances reading the same due record (same scheduled occurrence time)
// get the same slot even across minutes, so the (schedule_id, slot) unique index arbitrates the claim and
// dispatch happens once. Using processing time would let :59 and :00 each claim a slot and both dispatch.
// Rows from ListDue guarantee NextTriggeredAt is non-nil; nil falls back defensively to processing time.
func triggerSlot(s *model.TaskSchedule, now time.Time) time.Time {
	if s != nil && s.NextTriggeredAt != nil {
		return Slot(*s.NextTriggeredAt)
	}
	return Slot(now)
}

func isFailure(status string) bool {
	return status == "failed" || status == "timed_out"
}

func isSuccess(status string) bool {
	return status == "succeeded"
}
