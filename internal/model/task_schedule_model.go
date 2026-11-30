package model

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/db/dbctx"
	"gorm.io/gorm"
)

// ScheduleScopeResolver resolves the per-game DB ctx override by (gameID, env)
// (same shape as tasks.ScopeResolver: consumer defines narrow interface, svc/cmd side injects the
// router adapter; model does not import internal/db/router). AUD-087: task_runs
// is a game model (model.GameModels) — in multiGame mode it lives in the game DB of the schedule's
// scope; the meta DB has no such table, so terminal-status lookups must route by scope.
type ScheduleScopeResolver interface {
	// ScopeContext returns the ctx with that scope's per-game DB override (dbctx convention).
	// Resolution failure must propagate as an error: terminal-lookup "DB query failed" must be separable from
	// "record missing / not terminal" — silently falling back to meta would revive the AUD-087 flaw (under
	// multiGame it always judges "no record", and the failure count never advances/resets).
	ScopeContext(ctx context.Context, gameID, env string) (context.Context, error)
}

// TaskScheduleModel provides CRUD and due scanning for cron schedule definitions.
type TaskScheduleModel struct {
	db *gorm.DB
	// scopes resolves the game DB by schedule scope (multiGame injected by svc;
	// nil = single-DB mode, task_runs shares the schedule definition's DB, no routing needed).
	scopes ScheduleScopeResolver
}

func NewTaskScheduleModel(db *gorm.DB) *TaskScheduleModel {
	return &TaskScheduleModel{db: db}
}

// SetScopeResolver injects scope resolution (multiGame mode wires the Router adapter in svc).
// nil clears it = single-DB mode behavior.
func (m *TaskScheduleModel) SetScopeResolver(r ScheduleScopeResolver) {
	m.scopes = r
}

// runStatusDB resolves the target connection for terminal lookup: with a scope (gameID non-empty) and an
// injected resolver it routes to the game DB, otherwise it falls back to the model's own connection. Single-DB mode
// (no resolver) has both as the same DB, so behavior is unchanged.
func (m *TaskScheduleModel) runStatusDB(ctx context.Context, gameID, env string) (*gorm.DB, error) {
	if m.scopes == nil || gameID == "" {
		return m.db, nil
	}
	scoped, err := m.scopes.ScopeContext(ctx, gameID, env)
	if err != nil {
		return nil, fmt.Errorf("resolve schedule scope game %q env %q: %w", gameID, env, err)
	}
	return dbctx.Resolve(scoped, m.db), nil
}

// ValidateScheduleInput validates and normalizes create/update input.
func ValidateScheduleInput(name, cronExpr, gameID, env, functionID string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("名称不能为空")
	}
	if strings.TrimSpace(cronExpr) == "" {
		return errors.New("cron 表达式不能为空")
	}
	if strings.TrimSpace(gameID) == "" || strings.TrimSpace(env) == "" {
		return errors.New("gameId/env 不能为空")
	}
	if strings.TrimSpace(functionID) == "" {
		return errors.New("functionId 不能为空")
	}
	return nil
}

type CreateScheduleInput struct {
	Name       string
	CronExpr   string
	GameID     string
	Env        string
	FunctionID string
	Payload    JSON
	Metadata   JSON
	MaxFailed  int
	Actor      string
	// Kind is the trigger shape (ScheduleKindFunction/ScheduleKindIncidentReport);
	// empty = function (default dispatch chain).
	Kind string
	// FirstNext is the first trigger time (AUD-088). Create always produces an active row, but ListDue
	// only scans next_triggered_at IS NOT NULL — an active row with NULL first-trigger time is a
	// dead row that never fires. The caller precomputes by cron (model does not import scheduler,
	// to avoid cycles; precedent: SeedIncidentReportSchedules' nextAfter callback) and persists it in the
	// same INSERT as the row: insert+update would leave a dead row if the update failed while
	// still reporting success. nil = legacy shape (first-trigger time NULL after row insertion; caller backfills;
	// existing dead rows reconciled by RepairMissingNextTrigger).
	FirstNext *time.Time
}

func (m *TaskScheduleModel) Create(ctx context.Context, in CreateScheduleInput) (*TaskSchedule, error) {
	if err := ValidateScheduleInput(in.Name, in.CronExpr, in.GameID, in.Env, in.FunctionID); err != nil {
		return nil, err
	}
	kind := strings.TrimSpace(in.Kind)
	if kind == "" {
		kind = ScheduleKindFunction
	}
	s := &TaskSchedule{
		Name:          strings.TrimSpace(in.Name),
		CronExpr:      strings.TrimSpace(in.CronExpr),
		GameID:        strings.TrimSpace(in.GameID),
		Env:           strings.TrimSpace(in.Env),
		FunctionID:    strings.TrimSpace(in.FunctionID),
		Payload:       in.Payload,
		Metadata:      in.Metadata,
		Status:        ScheduleStatusActive,
		Kind:          kind,
		MaxFailedRuns: in.MaxFailed,
		Actor:         in.Actor,
		// AUD-088: the first trigger time lands in the same INSERT as the row; create no longer depends on a later update.
		NextTriggeredAt: in.FirstNext,
	}
	if s.MaxFailedRuns <= 0 {
		s.MaxFailedRuns = 5
	}
	if err := m.db.WithContext(ctx).Create(s).Error; err != nil {
		return nil, fmt.Errorf("create schedule: %w", err)
	}
	return s, nil
}

func (m *TaskScheduleModel) FindByID(ctx context.Context, id uint) (*TaskSchedule, error) {
	var s TaskSchedule
	if err := m.db.WithContext(ctx).First(&s, id).Error; err != nil {
		return nil, err
	}
	return &s, nil
}

type ListSchedulesOptions struct {
	Page     int
	PageSize int
	GameID   string
	Env      string
	Status   string
}

func (m *TaskScheduleModel) List(ctx context.Context, opts ListSchedulesOptions) ([]TaskSchedule, int64, error) {
	q := m.db.WithContext(ctx).Model(&TaskSchedule{})
	if opts.GameID != "" {
		q = q.Where("game_id = ?", opts.GameID)
	}
	if opts.Env != "" {
		q = q.Where("env = ?", opts.Env)
	}
	if opts.Status != "" {
		q = q.Where("status = ?", opts.Status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if opts.Page > 0 && opts.PageSize > 0 {
		q = q.Offset((opts.Page - 1) * opts.PageSize).Limit(opts.PageSize)
	}
	var out []TaskSchedule
	err := q.Order("id DESC").Find(&out).Error
	return out, total, err
}

// UpdateSchedule updates fields (shared by scheduler and API).
func (m *TaskScheduleModel) UpdateSchedule(ctx context.Context, id uint, updates map[string]interface{}) error {
	return m.db.WithContext(ctx).Model(&TaskSchedule{}).Where("id = ?", id).Updates(updates).Error
}

// SetStatus switches status; recovering from dead_letter clears the failure count and recomputes next trigger.
func (m *TaskScheduleModel) SetStatus(ctx context.Context, id uint, status string) error {
	updates := map[string]interface{}{"status": status}
	if status == ScheduleStatusActive {
		updates["consecutive_failures"] = 0
	}
	return m.UpdateSchedule(ctx, id, updates)
}

// Delete soft-deletes.
func (m *TaskScheduleModel) Delete(ctx context.Context, id uint) error {
	return m.db.WithContext(ctx).Delete(&TaskSchedule{}, id).Error
}

// ListDue returns due active schedules (scheduler loop scan condition). next_triggered_at
// IS NOT NULL is part of the scan condition: active rows with NULL first-trigger time can't be found
// (AUD-088). Create's FirstNext blocks this shape from creation; existing dead rows are converged by
// RepairMissingNextTrigger — do not relax to IS NULL here, or a one-shot convergence would
// dispatch the backlog of dead rows all at once.
func (m *TaskScheduleModel) ListDue(ctx context.Context, now time.Time, limit int) ([]TaskSchedule, error) {
	var out []TaskSchedule
	q := m.db.WithContext(ctx).
		Where("status = ? AND next_triggered_at IS NOT NULL AND next_triggered_at <= ?", ScheduleStatusActive, now)
	if limit > 0 {
		q = q.Limit(limit)
	}
	err := q.Find(&out).Error
	return out, err
}

// RepairMissingNextTriggerResult is the reconciliation result for existing dead rows (active with
// next_triggered_at NULL — ListDue can't find them, they never fire).
type RepairMissingNextTriggerResult struct {
	// Repaired: rows whose first trigger time was backfilled.
	Repaired []TaskSchedule
	// Unrepairable: rows that cannot be backfilled (invalid cron or callback gave up), left as-is for manual handling.
	Unrepairable []TaskSchedule
}

// RepairMissingNextTrigger reconciles and converges existing dead rows: active rows with next_triggered_at
// NULL are never found by ListDue (AUD-088). Per row, nextAfter recomputes the first trigger time by cron
// before backfilling; the backfill UPDATE carries status=active AND next_triggered_at IS NULL
// and revalidates (rows concurrently paused/backfilled in the window get RowsAffected=0, dropped as races, not repaired).
// paused (clearing first trigger time when paused is by design) and dead_letter (recovery goes through
// SetStatus recompute) are out of scan scope. nextAfter is injected by the caller (svc side implements via
// scheduler.ParseCron — model does not import scheduler, avoiding cycles; precedent SeedIncidentReportSchedules).
// Idempotent: after convergence, a second call yields both lists empty (except cron rows still invalid).
func (m *TaskScheduleModel) RepairMissingNextTrigger(ctx context.Context, nextAfter func(cronExpr string) (time.Time, bool)) (*RepairMissingNextTriggerResult, error) {
	var dead []TaskSchedule
	if err := m.db.WithContext(ctx).
		Where("status = ? AND next_triggered_at IS NULL", ScheduleStatusActive).
		Order("id ASC").
		Find(&dead).Error; err != nil {
		return nil, err
	}
	res := &RepairMissingNextTriggerResult{}
	for i := range dead {
		row := dead[i]
		if nextAfter == nil {
			res.Unrepairable = append(res.Unrepairable, row)
			continue
		}
		next, ok := nextAfter(row.CronExpr)
		if !ok {
			res.Unrepairable = append(res.Unrepairable, row)
			continue
		}
		tx := m.db.WithContext(ctx).Model(&TaskSchedule{}).
			Where("id = ? AND status = ? AND next_triggered_at IS NULL", row.ID, ScheduleStatusActive).
			Update("next_triggered_at", next)
		if tx.Error != nil {
			return res, tx.Error
		}
		if tx.RowsAffected == 0 {
			continue // Race: concurrently paused or already backfilled by another instance
		}
		row.NextTriggeredAt = &next
		res.Repaired = append(res.Repaired, row)
	}
	return res, nil
}

// HasRunLog reports whether a trigger slot has been recorded.
func (m *TaskScheduleModel) HasRunLog(ctx context.Context, scheduleID uint, slot time.Time) (bool, error) {
	var count int64
	err := m.db.WithContext(ctx).Model(&TaskScheduleRunLog{}).
		Where("schedule_id = ? AND slot = ?", scheduleID, slot).
		Count(&count).Error
	return count > 0, err
}

// CreateRunLog writes a trigger record. Returns false on schedule_id+slot unique-index conflict.
func (m *TaskScheduleModel) CreateRunLog(ctx context.Context, log *TaskScheduleRunLog) (bool, error) {
	err := m.db.WithContext(ctx).Create(log).Error
	if err != nil {
		if isDuplicateKeyError(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// GetRunLog gets the trigger record for a slot. Returns (nil, nil) when absent.
// The ARCH-023 lease-claim decision needs the existing claim's CreatedAt and Status.
func (m *TaskScheduleModel) GetRunLog(ctx context.Context, scheduleID uint, slot time.Time) (*TaskScheduleRunLog, error) {
	var log TaskScheduleRunLog
	err := m.db.WithContext(ctx).
		Where("schedule_id = ? AND slot = ?", scheduleID, slot).
		First(&log).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &log, nil
}

// UpdateRunLog fills in the dispatch result after a claim (ARCH-023 claim-then-dispatch: the claim row
// first occupies the unique index; after dispatch completes, status/task_run_id/message are written as terminal).
//
// The WHERE revalidates status=claimed (R30-05): in the claim->backfill window another instance may have
// finished dispatch and written dispatched (or the slot is already terminal); updating by only schedule_id+slot
// would overwrite the real terminal value with indeterminate. Backfill only while still claimed; otherwise no-op
// keeping the written terminal value.
func (m *TaskScheduleModel) UpdateRunLog(ctx context.Context, scheduleID uint, slot time.Time, taskRunID, status, message string) error {
	return m.db.WithContext(ctx).Model(&TaskScheduleRunLog{}).
		Where("schedule_id = ? AND slot = ? AND status = ?", scheduleID, slot, RunLogClaimed).
		Updates(map[string]interface{}{
			"task_run_id": taskRunID,
			"status":      status,
			"message":     message,
		}).Error
}

// ListStaleClaimsAfter returns claims with created_at < before, status=claimed and
// id > cursor (ARCH-023 R30-04 cross-slot crash recovery). After a claimant crashes, the stale slot isn't the
// current trigger slot; triggerSchedule's resolveStaleClaim reads only the
// current slot and cannot see it — the scheduler loop's unified scan lists by lease window, then resolves it to
// indeterminate. The cursor pagination anchor is the primary key id, not created_at: created_at isn't
// unique, and multiple rows with the same timestamp + ">= cursor" refetch the same page; id ASC ensures convergence.
func (m *TaskScheduleModel) ListStaleClaimsAfter(ctx context.Context, before time.Time, cursor uint, limit int) ([]TaskScheduleRunLog, error) {
	var out []TaskScheduleRunLog
	q := m.db.WithContext(ctx).
		Where("status = ? AND created_at < ?", RunLogClaimed, before)
	if cursor > 0 {
		q = q.Where("id > ?", cursor)
	}
	if limit > 0 {
		q = q.Limit(limit)
	}
	q = q.Order("id ASC")
	err := q.Find(&out).Error
	return out, err
}

func isDuplicateKeyError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "UNIQUE") ||
		strings.Contains(msg, "Duplicate entry") ||
		strings.Contains(msg, "duplicate key")
}

// LastRunStatus returns the TaskRun terminal status; returns "" when not terminal or missing. AUD-087: query routes by
// the schedule's (gameID, env) — task_runs is in the game DB (model.GameModels), the meta DB has no
// such table under multiGame; querying via the model's own (meta) connection always reports "missing".
// Three outcomes are distinguishable: missing record and not-terminal both return ("", nil) (neutral
// count-unchanged semantics); scope-resolution failure and DB query errors return error; callers must not swallow it.
func (m *TaskScheduleModel) LastRunStatus(ctx context.Context, gameID, env, taskRunID string) (string, error) {
	if taskRunID == "" {
		return "", nil
	}
	db, err := m.runStatusDB(ctx, gameID, env)
	if err != nil {
		return "", err
	}
	var run TaskRun
	err = db.WithContext(ctx).Where("task_id = ?", taskRunID).First(&run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	switch run.Status {
	case "succeeded", "failed", "cancelled", "timed_out":
		return run.Status, nil
	default:
		return "", nil
	}
}

// ListRunLogs lists trigger history with pagination.
func (m *TaskScheduleModel) ListRunLogs(ctx context.Context, scheduleID uint, page, pageSize int) ([]TaskScheduleRunLog, int64, error) {
	q := m.db.WithContext(ctx).Model(&TaskScheduleRunLog{}).Where("schedule_id = ?", scheduleID)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if page > 0 && pageSize > 0 {
		q = q.Offset((page - 1) * pageSize).Limit(pageSize)
	}
	var out []TaskScheduleRunLog
	err := q.Order("id DESC").Find(&out).Error
	return out, total, err
}
