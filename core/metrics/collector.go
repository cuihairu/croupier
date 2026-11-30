// Package metrics is a gopsutil v4 system metrics collector (matrix-picked library,
// taken over from sidecar-agent's ops_metrics.go, agent-core K3). It runs
// standalone: core agents like capture/devops without a function channel can
// still collect and report; supervised process snapshots are injected via Sampler
// (sidecar's OpsServer implements it); without injection, pure system metrics are collected.
package metrics

import (
	"context"
	"runtime"
	"sync"
	"time"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Sampler provides supervised process snapshots and event deltas, folded into each
// metrics report (supervisor events carry an incremental cursor; server dedups by seq into an in-memory ring).
type Sampler interface {
	SampleSupervisedProcesses() []*opsv1.SupervisedProcessSnapshot
	SupervisorEventsSince(lastSeq int64) []*opsv1.SupervisorEvent
}

// ProbeStatsSampler provides probe stats deltas (review §13.1 normal-state aggregate face):
// per reporting window, drained and reset once per target, folded into the same MetricsReport.
// Defined separately from Sampler: agents without supervised processes (e.g. capture) must
// still be able to report probe stats alone, and the supervisor provider should not be forced into probe duties.
type ProbeStatsSampler interface {
	DrainProbeStats() []*opsv1.ProbeStats
}

// Collector collects system metrics.
type Collector struct {
	agentID string
	// sampler provides supervised process snapshots; assigned only during assembly
	// before Collect, read without a lock (pointer assignment atomicity is guaranteed by the caller's assembly timing, as before sidecar takeover).
	sampler Sampler
	// probeSampler provides probe stats (normal-state aggregate face, §13.1); assigned during assembly.
	probeSampler ProbeStatsSampler
	// sampler event delta cursor and lock: Collect is called by a single goroutine
	// in the reporting loop, but immediate reporting may trigger a concurrent call, so
	// cursor read/write is guarded by a lock.
	supEventSeq   int64
	supEventSeqMu sync.Mutex
	// netPrevMu/netPrev holds the previous scan's network interface cumulative counters,
	// used to derive send/receive rates (OPS-010). Collect runs on a single goroutine
	// but immediate reporting may be concurrent, so it is locked.
	netPrevMu sync.Mutex
	netPrev   map[string]netCounterSample
}

// NewCollector creates a new metrics collector.
func NewCollector(agentID string) *Collector {
	return &Collector{agentID: agentID}
}

// WithSampler attaches a supervised-process sampler. Call before the
// reporting loop starts.
func (c *Collector) WithSampler(s Sampler) *Collector {
	if c != nil {
		c.sampler = s
	}
	return c
}

// WithProbeSampler attaches a probe-stats sampler folded into every metrics
// report (normal-state aggregate face, review §13.1). Call during assembly,
// before the reporting loop starts.
func (c *Collector) WithProbeSampler(s ProbeStatsSampler) *Collector {
	if c != nil {
		c.probeSampler = s
	}
	return c
}

func (c *Collector) lastSamplerSeq() int64 {
	if c == nil {
		return 0
	}
	c.supEventSeqMu.Lock()
	defer c.supEventSeqMu.Unlock()
	return c.supEventSeq
}

func (c *Collector) setLastSamplerSeq(seq int64) {
	if c == nil {
		return
	}
	c.supEventSeqMu.Lock()
	c.supEventSeq = seq
	c.supEventSeqMu.Unlock()
}

// Collect gathers current system metrics.
func (c *Collector) Collect(ctx context.Context) *opsv1.MetricsReport {
	report := &opsv1.MetricsReport{
		AgentId:   c.agentID,
		Timestamp: timestamppb.Now(),
		Cpu:       c.collectCPU(ctx),
		Memory:    c.collectMemory(),
		Disks:     c.collectDisks(),
		Networks:  c.collectNetworks(),
		Custom:    make(map[string]float64),
	}
	// OPS-010 process list + port list: one scan derives both faces (top-N
	// processes each with listening ports + full-node listening port table). Without
	// enumeration permissions both faces are empty (honest missing face, not fabricated lists).
	report.Processes, report.Ports = c.collectProcesses(ctx)
	if c.sampler != nil {
		report.SupervisedProcesses = c.sampler.SampleSupervisedProcesses()
		if evs := c.sampler.SupervisorEventsSince(c.lastSamplerSeq()); len(evs) > 0 {
			report.SupervisorEvents = evs
			c.setLastSamplerSeq(evs[len(evs)-1].Seq)
		}
	}
	if c.probeSampler != nil {
		// Drain semantics: take-and-reset, one entry per reporting window, never double-carry.
		if stats := c.probeSampler.DrainProbeStats(); len(stats) > 0 {
			report.ProbeStats = stats
		}
	}

	// Add Go runtime metrics
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	report.Custom["go_alloc_bytes"] = float64(m.Alloc)
	report.Custom["go_sys_bytes"] = float64(m.Sys)
	report.Custom["go_num_goroutines"] = float64(runtime.NumGoroutine())

	return report
}

// StartReporting starts periodic metrics reporting.
func (c *Collector) StartReporting(ctx context.Context, interval time.Duration, handler func(*opsv1.MetricsReport)) {
	if interval <= 0 {
		interval = 30 * time.Second
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	// Report immediately on start
	report := c.Collect(ctx)
	handler(report)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			report := c.Collect(ctx)
			handler(report)
		}
	}
}
