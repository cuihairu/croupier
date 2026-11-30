package model

import (
	"gorm.io/gorm"
	"time"
)

// TaskSchedule is the definition of a scheduled task (cron schedule).
//
// Lifecycle:
//
//	active ⇄ paused
//	  └──────► dead_letter (consecutive trigger failures reaching MaxFailedRuns)
//
// each due trigger generates a normal TaskRun (function_id + payload reuse the existing
// async task chain), and ScheduleRunLog records the trigger history (including the idempotency window).
type TaskSchedule struct {
	gorm.Model
	Name       string `gorm:"size:128;index"`               // display name
	CronExpr   string `gorm:"size:64;not null"`             // five-field cron (minute hour day month weekday)
	GameID     string `gorm:"size:64;not null;index"`       // scope
	Env        string `gorm:"size:64;not null;index"`       // scope
	FunctionID string `gorm:"size:128;not null;index"`      // target function
	Payload    JSON   `gorm:"type:json"`                    // call parameters
	Metadata   JSON   `gorm:"type:json"`                    // attached metadata (e.g. route)
	Status     string `gorm:"size:32;index;default:active"` // active | paused | dead_letter
	// Kind trigger form: function=dispatch the existing async task chain; incident_report=the report
	// generator runs directly server-local (does not go through Dispatcher, no TaskRun).
	Kind          string `gorm:"size:32;index;default:function"` // function | incident_report
	Timezone      string `gorm:"size:64"`                        // IANA timezone, empty = UTC
	MaxFailedRuns int    `gorm:"default:5"`                      // consecutive-failure limit, entering dead_letter when reached
	// ConsecutiveFailures consecutive trigger failure count (cleared on success).
	ConsecutiveFailures int `gorm:"default:0"`
	// LastTriggeredAt last due trigger time (idempotency-window dedup + baseline for next-trigger calculation).
	LastTriggeredAt *time.Time
	// NextTriggeredAt precomputed next trigger time (scan condition of the scheduling loop).
	NextTriggeredAt *time.Time `gorm:"index"`
	LastRunID       string     `gorm:"size:64"` // TaskRun ID of the most recent trigger
	Actor           string     `gorm:"size:128;index"`
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

func (TaskSchedule) TableName() string { return "task_schedules" }

// Schedule status and form constants.
const (
	ScheduleStatusActive     = "active"
	ScheduleStatusPaused     = "paused"
	ScheduleStatusDeadLetter = "dead_letter"

	ScheduleKindFunction       = "function"
	ScheduleKindIncidentReport = "incident_report"
)

// RunLog trigger-record status constants (varchar column, not enum -- value evolution needs no migration).
const (
	RunLogClaimed       = "claimed"       // claimed (claim before dispatch)
	RunLogDispatched    = "dispatched"    // dispatched (includes TaskRunID backfill)
	RunLogSkipped       = "skipped"       // skipped (rate limit/dead letter etc.)
	RunLogFailed        = "failed"        // dispatch/execution definitively failed
	RunLogIndeterminate = "indeterminate" // claim lease expired, dispatch result unknown (may have been dispatched but write-back not landed)
)

// TaskScheduleRunLog is the audit record of one due trigger (no duplicate trigger within the idempotency window).
// the schedule_id+slot unique index is the last-line defense for multi-instance concurrent triggering.
type TaskScheduleRunLog struct {
	gorm.Model
	ScheduleID uint      `gorm:"not null;uniqueIndex:uidx_schedule_run_slot,priority:1"`
	Slot       time.Time `gorm:"not null;uniqueIndex:uidx_schedule_run_slot,priority:2"`
	TaskRunID  string    `gorm:"size:64"`
	Status     string    `gorm:"size:32"` // RunLog* constants
	Message    string    `gorm:"size:255"`
	CreatedAt  time.Time
}

func (TaskScheduleRunLog) TableName() string { return "task_schedule_run_logs" }
