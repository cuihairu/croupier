package registry

import (
	"context"

	"sync"
	"sync/atomic"
	"time"

	"github.com/cuihairu/croupier/internal/common/dbtype"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"gorm.io/gorm"
)

// MetricsEntry stores a single metrics report from an agent.
type MetricsEntry struct {
	AgentID  string
	Report   *opsv1.MetricsReport
	Received time.Time
}

// AgentMetricsHistory is the database model for persisting metrics.
type AgentMetricsHistory struct {
	ID        uint      `gorm:"primaryKey"`
	AgentID   string    `gorm:"index:idx_agent_time,not null"`
	Timestamp time.Time `gorm:"index:idx_agent_time,not null"`
	CPUJSON   dbtype.JSON

	MemoryJSON dbtype.JSON

	DisksJSON dbtype.JSON

	// ProbeJSON is a probe statistics snapshot (probe_stats, review profile section 13.1 statistics surface;
	// column added by migration 0044). Empty = no probe statistics in that report (e.g. capture/devops agent).
	ProbeJSON dbtype.JSON

	// NetworksJSON is a network send/receive rate snapshot (network_rate, OPS-010; column added by
	// migration 0051). Empty = no network metrics in that report, or none produced (old agent version / collection off).
	NetworksJSON dbtype.JSON

	// ProcessesJSON is a process list snapshot (processes, OPS-010; column added by migration 0051).
	// Empty = no process-surface data (collection off, not enumerable).
	ProcessesJSON dbtype.JSON

	// PortsJSON is a listening port list snapshot (ports, OPS-010; column added by migration 0051).
	// Empty = no port-surface data.
	PortsJSON dbtype.JSON
}

// AgentMetricsHourly is the 90-day hourly rollup row for an agent (OPS-010 server-side aggregation: raw 7 days + 90-day aggregate). One row per (agent, hour)
// carries the window-averaged resource metrics; the raw agent_metrics_history
// rows are pruned at 7 days while this table survives to 90.
type AgentMetricsHourly struct {
	ID        uint      `gorm:"primaryKey"`
	AgentID   string    `gorm:"size:64;uniqueIndex:uidx_agent_hour,not null"`
	HourStart time.Time `gorm:"uniqueIndex:uidx_agent_hour,not null"`
	// CPUUsageAvg is the window-average CPU usage (0-100).
	CPUUsageAvg float64
	// MemUsageAvg is the window-average memory usage (0-100).
	MemUsageAvg float64
	// DisksJSON is per-mount-point average usage ([ {mount_point, usage_percent} ]).
	DisksJSON dbtype.JSON
	// NetRatesJSON is per-interface average send/receive rate ([ {interface, bytes_sent_rate,
	// bytes_recv_rate} ]).
	NetRatesJSON dbtype.JSON
	// ProcessCountAvg is the window-average process count (top-N surface).
	ProcessCountAvg float64
	// PortCountAvg is the window-average listening port count.
	PortCountAvg float64
	// SampleCount is the number of raw reports folded into this hour.
	SampleCount int
}

func (AgentMetricsHistory) TableName() string {
	return "agent_metrics_history"
}

func (AgentMetricsHourly) TableName() string {
	return "agent_metrics_hourly"
}

// MetricsRetention is the raw metrics retention period (OPS-010: raw 7 days).
const MetricsRetention = 7 * 24 * time.Hour

// MetricsHourlyRetention is the hourly aggregate retention period (OPS-010: aggregate 90 days).
const MetricsHourlyRetention = 90 * 24 * time.Hour

// MetricsStoreConfig configures the metrics store behavior.
type MetricsStoreConfig struct {
	// MaxMemoryEntries is the max entries in memory per agent.
	// Default: 10 (5 minutes @ 30s interval)
	MaxMemoryEntries int `json:"maxMemoryEntries" yaml:"maxMemoryEntries"`
	// MaxTotalEntries is the max total entries in memory across all agents.
	// Default: 2000
	MaxTotalEntries int `json:"maxTotalEntries" yaml:"maxTotalEntries"`
	// Retention is how long to keep metrics in the database.
	// Default: 7 days
	Retention time.Duration `json:"retention" yaml:"retention"`
	// CleanupInterval is how often to run the cleanup routine.
	// Default: 1 hour
	CleanupInterval time.Duration `json:"cleanupInterval" yaml:"cleanupInterval"`
}

// DefaultMetricsStoreConfig returns the default configuration.
func DefaultMetricsStoreConfig() MetricsStoreConfig {
	return MetricsStoreConfig{
		MaxMemoryEntries: 10, // 5 minutes @ 15s interval
		MaxTotalEntries:  2000,
		Retention:        MetricsRetention, // 7 days
		CleanupInterval:  1 * time.Hour,
	}
}

// supervisorEventRingSize is the per-agent in-memory ring limit for supervisor events (consistent with
// the agent-side supervisorEventLog ring depth).
const supervisorEventRingSize = 500

// MetricsStore stores metrics with memory + database hybrid approach.
type MetricsStore struct {
	db      atomic.Pointer[gorm.DB]
	mu      sync.RWMutex
	config  MetricsStoreConfig
	entries []MetricsEntry
	byAgent map[string][]int
	head    int
	// onReport is a post-report callback (alert rule evaluation, etc). Runs asynchronously with recover
	// protection, so evaluation errors do not affect the storage path.
	onReport func(ctx context.Context, agentID string, report *opsv1.MetricsReport)
	// onSupervisorEvent is a post-ingest callback for newly persisted supervisor events (herald alert
	// fan-out, etc; only fired for deduped new events). Runs asynchronously with recover protection, so
	// callback errors do not affect the storage path.
	onSupervisorEvent func(ctx context.Context, agentID string, ev *opsv1.SupervisorEvent)
	// supervisor event ring (carried by the agent's metrics report, server memory cache).
	// lastSeq/lastTs are used for dedup: an old seq and an old ts are treated as a discarded retransmission;
	// an old seq with a newer ts means the agent's cursor reset after restart, and the event is re-ingested
	supEvents  map[string][]*opsv1.SupervisorEvent
	supLastSeq map[string]int64
	supLastTs  map[string]int64
	// persistWG tracks in-flight async DB persistence so callers can drain
	// writes before the database is closed or removed (e.g. tests using
	// t.TempDir).
	persistWG sync.WaitGroup
}

// SetOnReport sets the post-report callback (e.g. alert rule evaluation).
func (s *MetricsStore) SetOnReport(fn func(ctx context.Context, agentID string, report *opsv1.MetricsReport)) {
	s.mu.Lock()
	s.onReport = fn
	s.mu.Unlock()
}

// SetOnSupervisorEvent sets the post-ingest callback fired for each NEW
// SetOnSupervisorEvent sets the post-ingest callback fired for each NEW supervisor event (after retransmission dedup; consumed by the herald alert fan-out).
func (s *MetricsStore) SetOnSupervisorEvent(fn func(ctx context.Context, agentID string, ev *opsv1.SupervisorEvent)) {
	s.mu.Lock()
	s.onSupervisorEvent = fn
	s.mu.Unlock()
}

// NewMetricsStore creates a new metrics store with default config.
func NewMetricsStore() *MetricsStore {
	return NewMetricsStoreWithConfig(DefaultMetricsStoreConfig())
}

// NewMetricsStoreWithConfig creates a new metrics store with custom config.
func NewMetricsStoreWithConfig(config MetricsStoreConfig) *MetricsStore {
	// Apply defaults for zero values
	if config.MaxMemoryEntries <= 0 {
		config.MaxMemoryEntries = 10
	}
	if config.MaxTotalEntries <= 0 {
		config.MaxTotalEntries = 2000
	}
	if config.Retention <= 0 {
		config.Retention = MetricsRetention
	}
	if config.CleanupInterval <= 0 {
		config.CleanupInterval = 1 * time.Hour
	}

	return &MetricsStore{
		config:  config,
		entries: make([]MetricsEntry, config.MaxTotalEntries),
		byAgent: make(map[string][]int),
	}
}

// SetDB sets the database connection for persistence.
func (s *MetricsStore) SetDB(db *gorm.DB) {
	s.db.Store(db)
}

// WaitPersists blocks until all in-flight async persistence writes finish.
// Callers must stop accepting new reports first (ctx cancel + Stop), then
// drain before closing the DB.
func (s *MetricsStore) WaitPersists() {
	s.persistWG.Wait()
}
