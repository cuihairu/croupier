package config

import (
	"strings"
	"time"
)

// ExecutionLogConfig controls execution traces (R1): payload-level requests/responses are stored in execution_logs.
type ExecutionLogConfig struct {
	// Enabled defaults to true; when explicitly false, synchronous execution writes no trace.
	Enabled *bool `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	// MaxPayloadBytes is the per-request/response payload limit; larger payloads are truncated (default 64KB).
	MaxPayloadBytes int `json:"maxPayloadBytes,omitempty" yaml:"maxPayloadBytes,omitempty"`
	// RetentionDays is the retention period in days; unset defaults to 7, explicitly 0 means keep forever (consumed by the R3 cleanup loop).
	RetentionDays *int `json:"retentionDays,omitempty" yaml:"retentionDays,omitempty"`
}

// IsEnabled defaults to true when unset.
func (c ExecutionLogConfig) IsEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}

// EffectiveRetentionDays defaults to 7 days when unset; 0 means forever.
func (c ExecutionLogConfig) EffectiveRetentionDays() int {
	if c.RetentionDays == nil {
		return 7
	}
	return *c.RetentionDays
}

// TaskLogConfig defines the retention policy for async task traces (task_runs/task_events).
type TaskLogConfig struct {
	// RetentionDays is the retention period in days; unset defaults to 7, explicitly 0 means keep forever.
	RetentionDays *int `json:"retentionDays,omitempty" yaml:"retentionDays,omitempty"`
	// ReaperTimeout is the watchdog budget for marking event-less tasks as timed_out (duration string,
	// e.g. "5m"). Unset/invalid/<=0 defaults to 5m. ARCH-018 D3 watchdog reaper.
	ReaperTimeout string `json:"reaperTimeout,omitempty" yaml:"reaperTimeout,omitempty"`
}

// EffectiveRetentionDays defaults to 7 days when unset; 0 means forever.
func (c TaskLogConfig) EffectiveRetentionDays() int {
	if c.RetentionDays == nil {
		return 7
	}
	return *c.RetentionDays
}

// EffectiveReaperTimeout defaults to 5 minutes when unset or unparsable.
func (c TaskLogConfig) EffectiveReaperTimeout() time.Duration {
	if strings.TrimSpace(c.ReaperTimeout) == "" {
		return 5 * time.Minute
	}
	d, err := time.ParseDuration(strings.TrimSpace(c.ReaperTimeout))
	if err != nil || d <= 0 {
		return 5 * time.Minute
	}
	return d
}

// ApprovalConfig configures approval flow behavior.
type ApprovalConfig struct {
	// AllowSelfApprove relaxes the two-person rule that the requester cannot approve their own request.
	// Defaults to false; only enable explicitly for single-admin deployments.
	AllowSelfApprove bool `json:"allowSelfApprove,omitempty" yaml:"allowSelfApprove,omitempty"`
}
