package model

import (
	"gorm.io/gorm"
	"time"
)

// RetentionCohort stores cohort retention metrics.
//
// DATA-005 adds three columns on top of the legacy shape:
//   - WindowStates: the per-window state array (JSON) produced by the
//     retention mechanism (computed / immature / unavailable). The legacy
//     Retention []float64 stays as the computed-only projection so existing
//     readers keep working, but it cannot distinguish "immature" from a real
//     zero — WindowStates is the authoritative field (D6: immature is not 0%).
//   - Timezone: the business timezone the cohort days were bucketed in (D4).
//   - ComputedAt: when this row was last written by a backfill run.
type RetentionCohort struct {
	gorm.Model
	GameID       string `gorm:"size:64;index"`
	Env          string `gorm:"size:32;index"`
	ServerID     string `gorm:"size:64;index"` // MMORPG multi-server support
	Cohort       string `gorm:"size:32;index"`
	Users        int    `gorm:"default:0"`
	Retention    JSON   `gorm:"type:json"`
	WindowStates JSON   `gorm:"type:json"`
	Timezone     string `gorm:"size:64"`
	ComputedAt   *time.Time
	WindowStart  time.Time
	WindowEnd    time.Time
}

func (RetentionCohort) TableName() string {
	return "retention_cohorts"
}
