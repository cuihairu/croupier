package agent

// Scheduled action dispatch (agent-supervisor-design §10.6 scheduling state): the
// dispatch entry shares a single schedule model (same ParseCron as the server-side
// internal/tasks/scheduler), but timed firing and the recovery loop are two separate
// execution paths — this file only does "fire-on-schedule", with firing going through
// the same funnel as explicit actions (doStart/doStop/doRestart; desired-state and
// supervisor events ride along); a scheduled stop shares the same signal (stopCh)
// with a manual stop, so the recovery loop never mistakes a scheduled stop for a
// crash restart; probe windows do not feed into scheduling (the two paths never
// exchange state).

import (
	"fmt"
	"sort"
	"time"

	processcore "github.com/cuihairu/croupier/core/process"
)

type processScheduleEntry = processcore.ScheduleEntry

// compileProcessSchedules parses schedule declarations once at construction.
// Validate rejects bad entries at config load; compile skips defensively so a
// bad entry can never panic the loop.
func compileProcessSchedules(configs map[string]ManagedProcessConfig) map[string][]processScheduleEntry {
	out := make(map[string][]processScheduleEntry, len(configs))
	for name, cfg := range configs {
		if len(cfg.Schedule) == 0 {
			continue
		}
		entries := processcore.CompileSchedule(map[string][]processcore.ScheduleAction{name: cfg.Schedule})[name]
		if len(entries) > 0 {
			out[name] = entries
		}
	}
	return out
}

// nextScheduleEntry returns the soonest upcoming fire across a process's
// schedule entries (zero time when none matches within the cron horizon).
func nextScheduleEntry(entries []processScheduleEntry, now time.Time) (time.Time, string) {
	return processcore.NextSchedule(entries, now)
}

// startScheduleLoop launches the minute-slot scanner when any schedule is
// declared. Caller holds s.mu (Start).
func (s *OpsServer) startScheduleLoopLocked() {
	if len(s.scheds) == 0 || s.schedStop != nil {
		return
	}
	if s.schedTick <= 0 {
		s.schedTick = 30 * time.Second
	}
	s.schedFired = make(map[string]string, 8)
	schedStop := make(chan struct{})
	s.schedStop = schedStop
	go s.scheduleLoop(schedStop)
}

// scheduleLoop scans on a fixed tick; per-minute slot dedupe makes each
// matching minute fire exactly once regardless of tick phase.
func (s *OpsServer) scheduleLoop(schedStop <-chan struct{}) {
	ticker := time.NewTicker(s.schedTick)
	defer ticker.Stop()
	for {
		select {
		case <-schedStop:
			return
		case now := <-ticker.C:
			s.scheduleTick(now)
		}
	}
}

// scheduleTick fires every schedule action whose cron matches the current
// minute slot. Dedupe keys are (process, action, slot): the 30s scanner is
// idempotent, and slots missed while the agent was down never fire (no
// catch-up, crond semantics). Runs on the schedule loop goroutine only
// (schedFired is loop-owned); tests drive it directly with the real loop
// tick parked.
func (s *OpsServer) scheduleTick(now time.Time) {
	slot := fmt.Sprint(processcore.Slot(now).Unix())
	names := make([]string, 0, len(s.scheds))
	for name := range s.scheds {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		// §10.2 schedule pause: cron is frozen during a maintenance window while
		// the process run state stays untouched. schedFired is not written during
		// the pause — after resume the next matching slot fires as usual (no
		// catch-up, crond semantics).
		if s.isSchedulePaused(name) {
			continue
		}
		for _, entry := range s.scheds[name] {
			if !entry.Spec.Matches(now) {
				continue
			}
			key := name + "\x00" + entry.Action
			if s.schedFired[key] == slot {
				continue
			}
			s.schedFired[key] = slot
			s.fireScheduled(name, entry)
		}
	}
}

// fireScheduled executes one scheduled action through the same funnel as the
// panel's explicit actions (desired state + supervisor events ride along).
// Local schedule is declared intent from the agent's own config — same trust
// root as autoRestart/boot auto-start — so allowRestart (the remote-operation
// gate) does not apply (documented in config-agent.md).
func (s *OpsServer) fireScheduled(name string, entry processScheduleEntry) {
	s.mu.RLock()
	p, ok := s.processes[name]
	s.mu.RUnlock()

	if !ok {
		if entry.Action == ScheduleActionStop {
			// Idempotent: no instance means nothing to stop (never started / already
			// stopped); no events, no side effects.
			return
		}
		// start/restart target a not-yet-materialized instance: materialize it
		// through the same path as StartProcess.
		s.mu.RLock()
		cfg, hasCfg := s.config.ManagedProcesses[name]
		s.mu.RUnlock()
		if !hasCfg {
			return
		}
		p = newManagedProcess(name, cfg)
		s.mu.Lock()
		s.processes[name] = p
		s.mu.Unlock()
	}

	switch entry.Action {
	case ScheduleActionStart:
		if _, err := s.doStartProcess(p, supervisorEventScheduleAction, "scheduled start ("+entry.Cron+")"); err != nil {
			s.emitScheduleFireError(p, entry, err)
		}
	case ScheduleActionStop:
		s.doStopProcess(p, supervisorEventScheduleAction, "scheduled stop ("+entry.Cron+")")
	case ScheduleActionRestart:
		if err := s.doRestartProcess(p, supervisorEventScheduleAction, "scheduled restart ("+entry.Cron+")"); err != nil {
			s.emitScheduleFireError(p, entry, err)
		}
	}
}

// emitScheduleFireError records a failed scheduled action (including gate /
// already-running rejections) — the event log is the full-truth audit trail.
func (s *OpsServer) emitScheduleFireError(p *managedProcess, entry processScheduleEntry, err error) {
	ev := newSupervisorEvent(p.name, supervisorEventScheduleAction)
	ev.Message = "scheduled " + entry.Action + " (" + entry.Cron + ") failed: " + err.Error()
	s.emitSupervisorEvent(p, ev)
}
