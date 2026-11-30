package model

import (
	"gorm.io/gorm"
	"time"
)

// TaskRun is the persistence row of one task execution (task domain, role 1
// of 3: storage shape). The execution state machine and routing live in
// internal/platform/dispatch (TaskRunState / TaskEventQuery / TaskRunWriter);
// internal/tasks/store.go adapts this row plus TaskEvent into those
// interfaces for the per-game database. This struct owns columns only —
// status transitions are dispatch's contract, not gorm hooks.
type TaskRun struct {
	gorm.Model
	TaskID            string `gorm:"size:64;uniqueIndex"`
	FunctionID        string `gorm:"size:128;index"`
	AgentID           string `gorm:"size:128;index"`
	ProviderID        string `gorm:"size:128;index"`
	GameID            string `gorm:"size:64;index"`
	Env               string `gorm:"size:64;index"`
	Status            string `gorm:"size:32;index"`
	Progress          int32
	Message           string `gorm:"size:255"`
	InputPayload      JSON   `gorm:"type:json"`
	ResultPayload     JSON   `gorm:"type:json"`
	ErrorMessage      string `gorm:"type:text"`
	Actor             string `gorm:"size:128;index"` // Operator (admin username)
	Addr              string `gorm:"size:255"`       // Agent service address
	StartedAt         *time.Time
	FinishedAt        *time.Time
	CancelRequestedAt *time.Time
	TraceID           string `gorm:"size:128;index"`
	IdempotencyKey    string `gorm:"size:128;index"`
}

func (TaskRun) TableName() string {
	return "task_runs"
}

type TaskEvent struct {
	gorm.Model
	TaskID    string `gorm:"size:64;index:idx_task_events_task_seq,priority:1"`
	Seq       int64  `gorm:"index:idx_task_events_task_seq,priority:2"`
	Type      string `gorm:"size:32;index"`
	Progress  int32
	Message   string    `gorm:"size:255"`
	Payload   JSON      `gorm:"type:json"`
	CreatedAt time.Time `gorm:"index"`
}

func (TaskEvent) TableName() string {
	return "task_events"
}
