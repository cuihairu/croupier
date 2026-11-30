package model

import (
	"context"
	"time"

	"github.com/cuihairu/croupier/internal/db/dbctx"
	"gorm.io/gorm"
)

// ExecutionLog records the request and
// response payloads of one controlled execution (REST invoke or page-bound execution) for after-the-fact review (R1/R2). Audit metadata is still authoritative in the hash-chained audit_records table -
// this table only carries payload-level data and is cleaned up per the retention period.
type ExecutionLog struct {
	ID             int64     `gorm:"primaryKey;autoIncrement" json:"id"`
	GameID         string    `gorm:"size:64;not null;index:idx_exec_logs_scope_created,priority:1;index:idx_exec_logs_actor_created,priority:2" json:"gameId"`
	Env            string    `gorm:"size:64;not null;index:idx_exec_logs_scope_created,priority:2" json:"env"`
	Source         string    `gorm:"size:32;not null;default:invoke" json:"source"` // invoke|page
	FunctionID     string    `gorm:"size:255;not null;index:idx_exec_logs_function_created,priority:1;index:idx_exec_logs_scope_created,priority:3" json:"functionId"`
	PageKey        string    `gorm:"size:255" json:"pageKey"`
	BindingID      string    `gorm:"size:255" json:"bindingId"`
	Actor          string    `gorm:"size:255;not null;index:idx_exec_logs_actor_created,priority:1" json:"actor"`
	Route          string    `gorm:"size:64" json:"route"`
	Status         string    `gorm:"size:32;not null" json:"status"` // ok|error
	DurationMs     int64     `json:"durationMs"`
	TraceID        string    `gorm:"size:128;index" json:"traceId"`
	RequestPayload JSON      `gorm:"type:json" json:"requestPayload"`
	ResponseBody   JSON      `gorm:"type:json" json:"responseBody"`
	Truncated      bool      `json:"truncated"`
	CreatedAt      time.Time `gorm:"not null;index:idx_exec_logs_scope_created,priority:4;index:idx_exec_logs_actor_created,priority:3;index:idx_exec_logs_function_created,priority:2" json:"createdAt"`
}

func (ExecutionLog) TableName() string {
	return "execution_logs"
}

// ExecutionLogModel provides data access for execution_logs.
type ExecutionLogModel struct {
	db *gorm.DB
}

func NewExecutionLogModel(db *gorm.DB) *ExecutionLogModel {
	return &ExecutionLogModel{db: db}
}

// Create writes one execution log row.
func (m *ExecutionLogModel) Create(ctx context.Context, log *ExecutionLog) error {
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).Create(log).Error
}

// List queries with filters and pagination.
func (m *ExecutionLogModel) List(ctx context.Context, opts ExecutionLogListOptions) ([]ExecutionLog, int64, error) {
	db := dbctx.Resolve(ctx, m.db).WithContext(ctx).Model(&ExecutionLog{})
	if opts.GameID != "" {
		db = db.Where("game_id = ?", opts.GameID)
	}
	if opts.Env != "" {
		db = db.Where("env = ?", opts.Env)
	}
	if opts.Actor != "" {
		db = db.Where("actor = ?", opts.Actor)
	}
	if opts.FunctionID != "" {
		db = db.Where("function_id = ?", opts.FunctionID)
	}
	if opts.Source != "" {
		db = db.Where("source = ?", opts.Source)
	}
	if opts.Status != "" {
		db = db.Where("status = ?", opts.Status)
	}
	if opts.TraceID != "" {
		db = db.Where("trace_id = ?", opts.TraceID)
	}
	if opts.From != nil {
		db = db.Where("created_at >= ?", *opts.From)
	}
	if opts.To != nil {
		db = db.Where("created_at <= ?", *opts.To)
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if opts.Page <= 0 {
		opts.Page = 1
	}
	if opts.PageSize <= 0 || opts.PageSize > 200 {
		opts.PageSize = 20
	}
	var items []ExecutionLog
	err := db.Order("created_at DESC").Offset((opts.Page - 1) * opts.PageSize).Limit(opts.PageSize).Find(&items).Error
	return items, total, err
}

// OperatorOptions provides server-side aggregate options for the "operator" filter dropdown per #33:
// distinct actors under the same filter dimensions and their log counts. Empty actors are not filterable options.
func (m *ExecutionLogModel) OperatorOptions(ctx context.Context, opts ExecutionLogListOptions) ([]OptionCount, error) {
	db := dbctx.Resolve(ctx, m.db).WithContext(ctx).Model(&ExecutionLog{})
	if opts.GameID != "" {
		db = db.Where("game_id = ?", opts.GameID)
	}
	if opts.Env != "" {
		db = db.Where("env = ?", opts.Env)
	}
	if opts.FunctionID != "" {
		db = db.Where("function_id = ?", opts.FunctionID)
	}
	if opts.Source != "" {
		db = db.Where("source = ?", opts.Source)
	}
	if opts.Status != "" {
		db = db.Where("status = ?", opts.Status)
	}
	if opts.TraceID != "" {
		db = db.Where("trace_id = ?", opts.TraceID)
	}
	if opts.From != nil {
		db = db.Where("created_at >= ?", *opts.From)
	}
	if opts.To != nil {
		db = db.Where("created_at <= ?", *opts.To)
	}
	var rows []OptionCount
	if err := db.
		Where("actor <> ''").
		Select("actor AS name, COUNT(*) AS count").
		Group("actor").
		Order("count DESC, name ASC").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// DeleteBefore deletes rows created before cutoff and returns the number deleted (R3 retention cleanup).
func (m *ExecutionLogModel) DeleteBefore(ctx context.Context, cutoff time.Time, batch int) (int64, error) {
	return deleteBatch(ctx, m.db, &ExecutionLog{}, cutoff, batch)
}

type ExecutionLogListOptions struct {
	GameID     string
	Env        string
	Actor      string
	FunctionID string
	Source     string
	Status     string
	TraceID    string
	From       *time.Time
	To         *time.Time
	Page       int
	PageSize   int
}

// CreateBatch writes rows in bulk (used by the writer consumer side).
func (m *ExecutionLogModel) CreateBatch(ctx context.Context, items []ExecutionLog) error {
	if len(items) == 0 {
		return nil
	}
	return dbctx.Resolve(ctx, m.db).WithContext(ctx).Create(&items).Error
}

// FunctionCallStats is the real call statistics of a single function in execution_logs
// (data source for the function analytics endpoint; scope = platform controlled-execution records, see
// docs/architecture/function-pipeline-blockers.md E10).
type FunctionCallStats struct {
	Total int64   // total call count
	Ok    int64   // calls with status=ok
	AvgMs float64 // overall average duration (milliseconds)
	Today int64   // calls in the last 24h
	Week  int64   // calls in the last 7d
	Month int64   // calls in the last 30d
}

// CallStatsByFunction aggregates total calls, successes,
// average duration and 24h/7d/30d window counts under a single function_id condition. With no data all counts are 0 and AvgMs is 0,
// the success rate is computed by the caller (0 calls do not fabricate 100%). The function_id filter hits
// idx_exec_logs_function_created, and created_at conditions use the same index prefix.
func (m *ExecutionLogModel) CallStatsByFunction(ctx context.Context, functionID string, dayStart, weekStart, monthStart time.Time) (*FunctionCallStats, error) {
	var row struct {
		Total int64   `gorm:"column:total"`
		Ok    int64   `gorm:"column:ok_count"`
		AvgMs float64 `gorm:"column:avg_ms"`
		Today int64   `gorm:"column:today_count"`
		Week  int64   `gorm:"column:week_count"`
		Month int64   `gorm:"column:month_count"`
	}
	err := dbctx.Resolve(ctx, m.db).WithContext(ctx).Model(&ExecutionLog{}).
		Select(
			"COUNT(*) AS total, "+
				"COALESCE(SUM(CASE WHEN status = 'ok' THEN 1 ELSE 0 END), 0) AS ok_count, "+
				"COALESCE(AVG(duration_ms), 0) AS avg_ms, "+
				"COALESCE(SUM(CASE WHEN created_at >= ? THEN 1 ELSE 0 END), 0) AS today_count, "+
				"COALESCE(SUM(CASE WHEN created_at >= ? THEN 1 ELSE 0 END), 0) AS week_count, "+
				"COALESCE(SUM(CASE WHEN created_at >= ? THEN 1 ELSE 0 END), 0) AS month_count",
			dayStart, weekStart, monthStart,
		).
		Where("function_id = ?", functionID).
		Scan(&row).Error
	if err != nil {
		return nil, err
	}
	return &FunctionCallStats{
		Total: row.Total,
		Ok:    row.Ok,
		AvgMs: row.AvgMs,
		Today: row.Today,
		Week:  row.Week,
		Month: row.Month,
	}, nil
}

// deleteBatch deletes rows with created_at before cutoff in batches and returns the total number deleted.
func deleteBatch(ctx context.Context, db *gorm.DB, dest interface{}, cutoff time.Time, batch int) (int64, error) {
	if batch <= 0 {
		batch = 1000
	}
	resolved := dbctx.Resolve(ctx, db).WithContext(ctx)
	var total int64
	for {
		res := resolved.Where("created_at < ?", cutoff).Limit(batch).Delete(dest)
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

// Get queries one row by primary key (including payload).
func (m *ExecutionLogModel) Get(ctx context.Context, id int64) (*ExecutionLog, error) {
	var item ExecutionLog
	if err := dbctx.Resolve(ctx, m.db).WithContext(ctx).First(&item, id).Error; err != nil {
		return nil, err
	}
	return &item, nil
}
