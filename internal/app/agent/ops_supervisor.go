package agent

import (
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/process"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
)

// Out-of-limit markers (closed set of SupervisedProcessSnapshot.flags).
const (
	flagMemOverLimit = "mem_over_limit"
	flagCPUOverLimit = "cpu_over_limit"
)

// SampleSupervisedProcesses samples every managed process and returns a
// snapshot per process (RUNNING ones carry live RSS/CPU). It is called once
// per metrics interval; results are also cached on each managedProcess so
// ListProcesses can expose the latest resource values without re-sampling.
//
// Difference in scope from ListProcesses: snapshots cover "configured set ∪ materialized set" — processes that are configured but were never
// started also appear as STOPPED (the panel sees the full configured set), while ListProcesses still
// lists only materialized instances (existing semantics, see TestOpsServerStart_SkipsNonAutoRestartV9).
func (s *OpsServer) SampleSupervisedProcesses() []*opsv1.SupervisedProcessSnapshot {
	s.mu.RLock()
	procs := make([]*managedProcess, 0, len(s.processes)+len(s.config.ManagedProcesses))
	seen := make(map[string]bool, len(s.processes))
	for _, p := range s.processes {
		procs = append(procs, p)
		seen[p.name] = true
	}
	for name, cfg := range s.config.ManagedProcesses {
		if !seen[name] {
			// Read-only synthetic entry: do not write back to s.processes (materialization remains StartProcess/Start's job).
			procs = append(procs, &managedProcess{
				name:   name,
				config: cfg,
				state:  opsv1.ProcessState_PROCESS_STATE_STOPPED,
			})
		}
	}
	s.mu.RUnlock()

	now := time.Now()
	out := make([]*opsv1.SupervisedProcessSnapshot, 0, len(procs))
	for _, p := range procs {
		var pendingEvents []*opsv1.SupervisorEvent
		p.mu.Lock()
		snap := &opsv1.SupervisedProcessSnapshot{
			Name:            p.name,
			Pid:             p.pid,
			State:           p.state,
			RestartCount:    p.restarts,
			LastEventUnix:   p.lastEventUnix,
			SnapshotProfile: p.config.SnapshotProfile,
			Kind:            p.config.EffectiveKind(),
			// §10.4 fingerprint: cached at spawn, running instance binary sha256 (empty = not running/not computed).
			Fingerprint: p.fingerprint,
		}
		if p.config.EffectiveKind() == ManagedKindProbeAdapter {
			snap.AdapterId = strings.TrimSpace(p.config.AdapterID)
		}
		// §10.6 schedule state visible in advance: next scheduled trigger time and action ride along with the snapshot.
		// scheds is compiled at construction and read-only afterwards, so p.mu is unnecessary.
		if entries := s.scheds[p.name]; len(entries) > 0 {
			if nextAt, nextAction := nextScheduleEntry(entries, now); !nextAt.IsZero() {
				snap.NextScheduleAtUnix = nextAt.Unix()
				snap.NextScheduleAction = nextAction
			}
			// §10.2 schedule pause: freezes cron triggers within the window; the paused state rides along with the snapshot to the panel.
			if s.isSchedulePaused(p.name) {
				snap.ScheduleSuspended = true
			}
		}
		if p.state == opsv1.ProcessState_PROCESS_STATE_RUNNING {
			if p.lastStart != nil {
				if up := int64(now.Sub(p.lastStart.AsTime()).Seconds()); up > 0 {
					snap.UptimeSeconds = up
				}
			}
			if p.pid > 0 {
				sampleProcessResources(p, snap)
			}
			snap.Flags = supervisorFlags(p.config, snap.RssBytes, snap.CpuPercent)
			// resource_over_limit only records an event when the marker first appears (rising edge);
			// sustained over-limit does not flood, and re-reporting happens only after it drops back and exceeds again.
			pendingEvents = risingEdgeFlagEvents(p, snap.Flags, snap.RssBytes)
		}
		if p.state == opsv1.ProcessState_PROCESS_STATE_BACKOFF && p.nextRestartAt != nil {
			snap.NextRestartAtUnix = p.nextRestartAt.Unix()
		}
		if p.state == opsv1.ProcessState_PROCESS_STATE_BROKEN {
			snap.Flags = append(snap.Flags, flagBreakerTripped)
		}
		// Cache the latest sample for ListProcesses display (the RPC path no longer triggers /proc reads).
		p.lastRSS = snap.RssBytes
		p.lastCPU = snap.CpuPercent
		p.lastFlags = snap.Flags
		p.lastSampleUnix = now.Unix()
		p.mu.Unlock()
		out = append(out, snap)
		for _, ev := range pendingEvents {
			s.emitSupervisorEvent(p, ev)
		}
	}
	return out
}

// SupervisorEventsSince exposes the event ring for the metrics-report
// piggyback (SupervisorSampler interface).
func (s *OpsServer) SupervisorEventsSince(lastSeq int64) []*opsv1.SupervisorEvent {
	return s.supLog.EventsSince(lastSeq)
}

// risingEdgeFlagEvents builds resource_over_limit events for flags that
// appeared since the previous sample. Caller must hold p.mu; events are
// emitted by the caller after unlocking.
func risingEdgeFlagEvents(p *managedProcess, flags []string, rss int64) []*opsv1.SupervisorEvent {
	if len(flags) == 0 {
		return nil
	}
	prev := make(map[string]bool, len(p.lastFlags))
	for _, f := range p.lastFlags {
		prev[f] = true
	}
	var evs []*opsv1.SupervisorEvent
	for _, f := range flags {
		if prev[f] {
			continue
		}
		ev := newSupervisorEvent(p.name, supervisorEventResourceOverLimit)
		ev.Message = f
		ev.LastRssBytes = rss
		evs = append(evs, ev)
	}
	return evs
}

// sampleProcessResources reads RSS and CPU% for a running process. The
// gopsutil handle is cached on the managedProcess so CPUPercent reports the
// delta since the previous sample; the first sample covers the span since
// process start. The handle is refreshed when the pid changed (restart).
// Caller must hold p.mu.
func sampleProcessResources(p *managedProcess, snap *opsv1.SupervisedProcessSnapshot) {
	if p.proc == nil || p.proc.Pid != p.pid {
		proc, err := process.NewProcess(p.pid)
		if err != nil {
			return
		}
		p.proc = proc
	}
	if mi, err := p.proc.MemoryInfo(); err == nil && mi != nil {
		snap.RssBytes = int64(mi.RSS)
	}
	// v4 CPUPercent has no interval parameter: the first call reports the average since process start,
	// later calls diff against the previous call on the same handle.
	if cp, err := p.proc.CPUPercent(); err == nil {
		snap.CpuPercent = cp
	}
}

// supervisorFlags evaluates threshold markers. A threshold of 0 disables the
// corresponding check. Markers only expose the anomaly; killing or restarting
// the process stays a human decision.
func supervisorFlags(cfg ManagedProcessConfig, rssBytes int64, cpuPercent float64) []string {
	var flags []string
	if cfg.MemThresholdBytes > 0 && rssBytes >= cfg.MemThresholdBytes {
		flags = append(flags, flagMemOverLimit)
	}
	if cfg.CpuThresholdPercent > 0 && cpuPercent >= cfg.CpuThresholdPercent {
		flags = append(flags, flagCPUOverLimit)
	}
	return flags
}
