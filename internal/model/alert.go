package model

import (
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// Alert captures runtime system alerts for ops center.
type Alert struct {
	gorm.Model
	AlertID string `gorm:"size:64;uniqueIndex"`
	Type    string `gorm:"size:64"`
	Level   string `gorm:"size:32"`
	Message string `gorm:"type:text"`
	Source  string `gorm:"size:64"`
	Status  string `gorm:"size:32;index"`
	// HandleStatus is the risk event workflow status (manual handling surface), independent of Status -
	// Status is taken by AlertManager inbound lifecycle semantics (firing/resolved),
	// mixing manual handling status in would overwrite it. Values: pending (unhandled) / acknowledged
	// (confirmed) / ignored (ignored) / escalated (escalated); default pending.
	HandleStatus  string `gorm:"size:32;index;default:pending"`
	HandledBy     string `gorm:"size:64"`
	HandledRemark string `gorm:"size:255"`
	HandledAt     *time.Time
	Details       datatypes.JSONMap `gorm:"type:json"`
	Metadata      datatypes.JSONMap `gorm:"type:json"`
	CreatedBy     string            `gorm:"size:64"`
	// GameID/Env alert ownership scope (empty = platform-level, globally visible). Same semantics as AlertRule's
	// GameID/Env columns: empty string means platform-level alert, non-empty means game/env-level alert.
	// List filtering: when scope is non-empty, (game_id=? AND env=?) OR (game_id='' AND env='');
	// when scope is empty, no filter (global view, dashboard alert page).
	// Stamping points: alertrule evaluator (rule.GameID/Env), inbound generic
	// payload (scope.gameId/env), control_handler capture alerts (req fields).
	// dbmon/pipeline_monitor are infrastructure alerts, unstamped (platform-level).
	GameID string `gorm:"size:64;index"`
	Env    string `gorm:"size:64;index"`
}

// HandleStatus workflow status values (risk event extension, risk-control-panel-design.md §3.3).
const (
	AlertHandlePending      = "pending"
	AlertHandleAcknowledged = "acknowledged"
	AlertHandleIgnored      = "ignored"
	AlertHandleEscalated    = "escalated"
)

// AlertSilence stores silence windows for alerts.
type AlertSilence struct {
	gorm.Model
	AlertID        uint      `gorm:"index"`
	Reason         string    `gorm:"size:255"`
	DurationMinute int       `gorm:"default:0"`
	ExpiresAt      time.Time `gorm:"index"`
	CreatedBy      string    `gorm:"size:64"`
}

func (Alert) TableName() string {
	return "alerts"
}

func (AlertSilence) TableName() string {
	return "alert_silences"
}
