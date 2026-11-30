package model

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/cuihairu/croupier/internal/db/dbctx"
	"gorm.io/gorm"
)

// OptionCount is the common row shape for server-side aggregate options (#23/#33/#34 family filter dropdowns).
// Scan target: `SELECT <col> AS name, COUNT(*) AS count ... GROUP BY <col>`.
type OptionCount struct {
	Name  string
	Count int64
}

type ListTasksOptions struct {
	PaginationOptions
	FunctionID string
	Status     string
	GameID     string
	Env        string
	// Actor filters by operator (OPEN-ISSUES #23: /tasks' actor parameter was previously not wired,
	// the frontend sent the parameter but it was silently ignored, and the page relied on client-side fallback filtering -- dropping data under pagination).
	Actor string
}

type TaskRunModel struct {
	db *gorm.DB
}

func NewTaskRunModel(db *gorm.DB) *TaskRunModel {
	return &TaskRunModel{db: db}
}

func (m *TaskRunModel) Create(ctx context.Context, task *TaskRun) error {
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).Create(task).Error
}

func (m *TaskRunModel) FindByTaskID(ctx context.Context, taskID string) (*TaskRun, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, gorm.ErrRecordNotFound
	}
	var task TaskRun
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).Where("task_id = ?", taskID).First(&task).Error; err != nil {
		return nil, err
	}
	return &task, nil
}

func (m *TaskRunModel) UpdateByTaskID(ctx context.Context, taskID string, updates map[string]interface{}) error {
	if strings.TrimSpace(taskID) == "" {
		return errors.New("task id required")
	}
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).Model(&TaskRun{}).Where("task_id = ?", taskID).Updates(updates).Error
}

// UpdateByTaskIDIfStatusNotIn applies an update only while the task is not in
// one of the supplied statuses. It returns false when a concurrent terminal
// transition has already won, allowing callers to ignore late lifecycle
// events without rolling the task back to an intermediate state.
func (m *TaskRunModel) UpdateByTaskIDIfStatusNotIn(ctx context.Context, taskID string, blockedStatuses []string, updates map[string]interface{}) (bool, error) {
	if strings.TrimSpace(taskID) == "" {
		return false, errors.New("task id required")
	}
	query := dbctx.Resolve(ctx, m.db).WithContext(ctx).Model(&TaskRun{}).Where("task_id = ?", taskID)
	if len(blockedStatuses) > 0 {
		query = query.Where("(status IS NULL OR status NOT IN ?)", blockedStatuses)
	}
	result := query.Updates(updates)
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

// RecordTaskEventTransactional executes a guarded status update and
// event append within a single database transaction, ensuring task_runs and task_events are durably consistent (R30-03 / ARCH-015):
// previously handleTaskEvent updated task_runs then wrote task_events without a shared transaction, so an event
// write failure and retry was directly ACKed by the terminal-state guard and the missing event was never backfilled. updated=false means
// the terminal-state guard intercepted (same semantics as UpdateByTaskIDIfStatusNotIn; no event is appended within the transaction,
// the whole commit is a no-op).
func (m *TaskRunModel) RecordTaskEventTransactional(ctx context.Context, taskID string, blockedStatuses []string, updates map[string]interface{}, event *TaskEvent) (bool, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return false, errors.New("task id required")
	}
	if event == nil {
		return false, errors.New("task event required")
	}
	if event.CreatedAt.IsZero() {
		event.CreatedAt = time.Now()
	}
	if len(event.Payload) == 0 {
		event.Payload = []byte("null")
	}
	event.TaskID = taskID
	updated := false
	err := dbctx.Resolve(ctx, m.db).WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		query := tx.Model(&TaskRun{}).Where("task_id = ?", taskID)
		if len(blockedStatuses) > 0 {
			query = query.Where("(status IS NULL OR status NOT IN ?)", blockedStatuses)
		}
		result := query.Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return nil // terminal-state guard intercepted: do not append the event
		}
		updated = true
		// seq calculation and append must be in the same transaction as the status update (NextSeq semantics: MAX(seq)+1,
		// first is 1); failure rolls back with the whole transaction and produces no partial write.
		var latest TaskEvent
		err := tx.Where("task_id = ?", taskID).Order("seq DESC").First(&latest).Error
		switch {
		case err == nil:
			event.Seq = latest.Seq + 1
		case errors.Is(err, gorm.ErrRecordNotFound):
			event.Seq = 1
		default:
			return err
		}
		return tx.Create(event).Error
	})
	if err != nil {
		return false, err
	}
	return updated, nil
}

// ReapByAgent transitions the given agent's task_runs rows that are still in
// one of the supplied active statuses to the target status (ARCH-014 D3: agent
// session loss → unknown). Rows already terminal or already unknown are left
// untouched. Returns the number of rows updated.
func (m *TaskRunModel) ReapByAgent(ctx context.Context, agentID string, activeStatuses []string, targetStatus, message string) (int64, error) {
	if strings.TrimSpace(agentID) == "" {
		return 0, errors.New("agent id required")
	}
	if len(activeStatuses) == 0 {
		return 0, nil
	}
	now := time.Now()
	result := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Model(&TaskRun{}).
		Where("agent_id = ?", agentID).
		Where("status IN ?", activeStatuses).
		Updates(map[string]interface{}{
			"status":      targetStatus,
			"message":     message,
			"finished_at": &now,
		})
	if result.Error != nil {
		return 0, result.Error
	}
	return result.RowsAffected, nil
}

// ReapStale transitions every task_runs row still in one of the supplied
// active statuses whose updated_at predates `since` to the target status
// (ARCH-018 D3 watchdog: no event past the invoke budget → timed_out).
// updated_at auto-advances on every lifecycle event via GORM, so a stale
// updated_at genuinely means "no event since". Terminal, unknown, and fresh
// rows are left untouched. Returns the number of rows updated.
func (m *TaskRunModel) ReapStale(ctx context.Context, activeStatuses []string, since time.Time, targetStatus, message string) (int64, error) {
	if len(activeStatuses) == 0 {
		return 0, nil
	}
	now := time.Now()
	result := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Model(&TaskRun{}).
		Where("status IN ?", activeStatuses).
		Where("updated_at < ?", since).
		Updates(map[string]interface{}{
			"status":      targetStatus,
			"message":     message,
			"finished_at": &now,
		})
	if result.Error != nil {
		return 0, result.Error
	}
	return result.RowsAffected, nil
}

// CountActiveByAgents counts task_runs rows for the given agent ids that are
// still in one of the supplied active statuses. OPS-002 destroy guard: the target machine's
// in-flight tasks are not zeroed (destroy only allowed with no load). Empty agentIDs or empty activeStatuses ->
// 0 (no managed agent means no load, no DB touch). Resolve the per-game
// DB via dbctx.Resolve (destroy guard queries task_runs by run scope).
func (m *TaskRunModel) CountActiveByAgents(ctx context.Context, agentIDs []string, activeStatuses []string) (int64, error) {
	if len(agentIDs) == 0 || len(activeStatuses) == 0 {
		return 0, nil
	}
	var count int64
	err := dbctx.Resolve(ctx, m.db).WithContext(ctx).
		Model(&TaskRun{}).
		Where("agent_id IN ?", agentIDs).
		Where("status IN ?", activeStatuses).
		Count(&count).Error
	return count, err
}

func (m *TaskRunModel) List(ctx context.Context, opts ListTasksOptions) ([]TaskRun, int64, error) {
	opts.Normalize()

	var (
		items []TaskRun
		total int64
	)

	query := dbctx.Resolve(ctx, m.db).WithContext(ctx).Model(&TaskRun{})
	if v := strings.TrimSpace(opts.FunctionID); v != "" {
		query = query.Where("function_id = ?", v)
	}
	if v := strings.TrimSpace(opts.Status); v != "" {
		query = query.Where("status = ?", v)
	}
	if v := strings.TrimSpace(opts.GameID); v != "" {
		query = query.Where("game_id = ?", v)
	}
	if v := strings.TrimSpace(opts.Env); v != "" {
		query = query.Where("env = ?", v)
	}
	if v := strings.TrimSpace(opts.Actor); v != "" {
		query = query.Where("actor = ?", v)
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := query.Order("created_at DESC").Offset(opts.Offset()).Limit(opts.PageSize).Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// OperatorOptions provides the /ops/jobs "authorized operators" filter dropdown per #23:
// server-side aggregate options: distinct actors and their
// trace counts under the same filter dimensions (function/status/scope). An empty actor (system-triggered etc. with no operator trace) is not a filterable option and is excluded.
func (m *TaskRunModel) OperatorOptions(ctx context.Context, opts ListTasksOptions) ([]OptionCount, error) {
	opts.Normalize()

	query := dbctx.Resolve(ctx, m.db).WithContext(ctx).Model(&TaskRun{})
	if v := strings.TrimSpace(opts.FunctionID); v != "" {
		query = query.Where("function_id = ?", v)
	}
	if v := strings.TrimSpace(opts.Status); v != "" {
		query = query.Where("status = ?", v)
	}
	if v := strings.TrimSpace(opts.GameID); v != "" {
		query = query.Where("game_id = ?", v)
	}
	if v := strings.TrimSpace(opts.Env); v != "" {
		query = query.Where("env = ?", v)
	}

	var rows []OptionCount
	if err := query.
		Where("actor <> ''").
		Select("actor AS name, COUNT(*) AS count").
		Group("actor").
		Order("count DESC, name ASC").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

type TaskEventModel struct {
	db *gorm.DB
}

func NewTaskEventModel(db *gorm.DB) *TaskEventModel {
	return &TaskEventModel{db: db}
}

func (m *TaskEventModel) Append(ctx context.Context, event *TaskEvent) error {
	if event.CreatedAt.IsZero() {
		event.CreatedAt = time.Now()
	}
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).Create(event).Error
}

func (m *TaskEventModel) ListByTaskID(ctx context.Context, taskID string, afterSeq int64) ([]TaskEvent, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return []TaskEvent{}, nil
	}
	var items []TaskEvent
	query := dbctx.Resolve(ctx, m.db).WithContext(ctx).Where("task_id = ?", taskID)
	if afterSeq > 0 {
		query = query.Where("seq > ?", afterSeq)
	}
	if err := query.Order("seq ASC").Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (m *TaskEventModel) NextSeq(ctx context.Context, taskID string) (int64, error) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return 1, nil
	}
	var latest TaskEvent
	err := dbctx.Resolve(ctx, m.db).WithContext(ctx).Where("task_id = ?", taskID).Order("seq DESC").First(&latest).Error
	switch {
	case err == nil:
		return latest.Seq + 1, nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		return 1, nil
	default:
		return 0, err
	}
}

func EncodeTaskPayload(v interface{}) JSON {
	if v == nil {
		return JSON([]byte("null"))
	}
	switch value := v.(type) {
	case []byte:
		return JSON(value)
	case string:
		return JSON([]byte(value))
	default:
		return JSON(MustJSON(v))
	}
}

func MustJSON(v interface{}) []byte {
	if v == nil {
		return []byte("null")
	}
	b, _ := json.Marshal(v)
	if len(b) == 0 {
		return []byte("null")
	}
	return b
}

// DeleteBefore deletes task-run records whose terminal time is before cutoff and returns the deleted row count
// (R3/AUD-058 retention cleanup, batched deletion to avoid long transactions). Terminal state is bounded by finished_at:
// running, queued, and awaiting-confirmation (finished_at IS NULL) tasks are unaffected by created_at and
// retained even when over-age (still queryable); finished tasks use their definite terminal time to determine retention. All
// terminal write paths stamp finished_at (completion/failure/cancel events, agent session-loss
// reap, failover MarkRunFailed), so rows with finished_at NULL are not mistakenly deleted.
func (m *TaskRunModel) DeleteBefore(ctx context.Context, cutoff time.Time, batch int) (int64, error) {
	resolved := dbctx.Resolve(ctx, m.db).WithContext(ctx)
	if batch <= 0 {
		batch = 1000
	}
	var total int64
	for {
		res := resolved.
			Where("finished_at IS NOT NULL AND finished_at < ?", cutoff).
			Limit(batch).Delete(&TaskRun{})
		if res.Error != nil {
			return total, res.Error
		}
		total += res.RowsAffected
		if res.RowsAffected < int64(batch) {
			break
		}
	}
	return total, nil
}

// DeleteBefore deletes task events and returns the deleted row count. Events share the lifecycle of their task
// (AUD-058 associated-event cleanup): events of unfinished tasks (running/queued/awaiting-confirmation, finished_at
// IS NULL) are kept no matter how old; events of finished tasks follow the task's retention --
// only cleaned when the task's terminal time is before cutoff or the task row is already deleted (orphan) and the event is over-age.
func (m *TaskEventModel) DeleteBefore(ctx context.Context, cutoff time.Time, batch int) (int64, error) {
	resolved := dbctx.Resolve(ctx, m.db).WithContext(ctx)
	if batch <= 0 {
		batch = 1000
	}
	var total int64
	for {
		res := resolved.
			Where("created_at < ? AND task_id NOT IN (SELECT task_id FROM task_runs WHERE finished_at IS NULL OR finished_at >= ?)",
				cutoff, cutoff).
			Limit(batch).Delete(&TaskEvent{})
		if res.Error != nil {
			return total, res.Error
		}
		total += res.RowsAffected
		if res.RowsAffected < int64(batch) {
			break
		}
	}
	return total, nil
}
