package config

import (
	"time"
)

// BackupConfig is the domain config for data-plane backup (OPS-008).
type BackupConfig struct {
	// Schedule is the periodic backup schedule. enabled defaults to false = not assembled (only explicit true
	// starts the background loop, enumerating registered enabled data sources to trigger backups).
	Schedule BackupScheduleConfig `json:"schedule,omitempty" yaml:"schedule,omitempty"`
}

// BackupScheduleConfig is the periodic backup schedule switch and cadence.
type BackupScheduleConfig struct {
	// Enabled defaults to false: does not start the periodic backup background loop (must be explicit true).
	Enabled bool `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	// Interval is the schedule period (e.g. "6h"); empty/invalid/non-positive -> default 6h.
	Interval string `json:"interval,omitempty" yaml:"interval,omitempty"`
}

// DefaultBackupScheduleInterval is the default period for the periodic backup schedule.
const DefaultBackupScheduleInterval = 6 * time.Hour

// EffectiveInterval returns the schedule period, using the default 6h if empty/invalid/non-positive.
func (c BackupScheduleConfig) EffectiveInterval() time.Duration {
	if c.Interval == "" {
		return DefaultBackupScheduleInterval
	}
	d, err := time.ParseDuration(c.Interval)
	if err != nil || d <= 0 {
		return DefaultBackupScheduleInterval
	}
	return d
}
