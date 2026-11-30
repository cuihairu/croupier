package model

import (
	"time"

	"github.com/cuihairu/croupier/internal/dbenum"
	"gorm.io/gorm"
)

// Message represents system/user notifications.
type Message struct {
	gorm.Model
	To      string               `gorm:"column:recipient;size:255;not null;index:idx_messages_to_status,priority:1;index:idx_messages_to_created"`
	Type    string               `gorm:"size:64;not null;index"`
	Title   string               `gorm:"size:255"`
	Content string               `gorm:"type:text"`
	Data    JSON                 `gorm:"type:json"`
	Status  dbenum.MessageStatus `gorm:"index:idx_messages_to_status,priority:2;index:idx_messages_status_created"`
	ReadAt  *time.Time           `gorm:"index"`
	// The following five columns are from the 0041 in-app notification enhancement
	// (incident-reports.md §2.5 + plugin mechanism §5.1): severity, source/relation tracing, visibility. Backfilled by migration.
	Level   string `gorm:"size:16;index;default:info"` // info|warn|critical
	Source  string `gorm:"size:64"`                    // producer, e.g. incident_report|alert|supervisor
	RefType string `gorm:"size:32"`                    // relation type, e.g. incident|report|server
	RefID   string `gorm:"size:128;index"`             // related object ID
	Scope   JSON   `gorm:"type:json"`                  // visibility scope {categories:[slug...]}; null=all
}

// Notification severity constants (closed set for the level column).
const (
	MessageLevelInfo     = "info"
	MessageLevelWarn     = "warn"
	MessageLevelCritical = "critical"
)

// TableName implements gorm's tabler interface.
func (Message) TableName() string {
	return "messages"
}
