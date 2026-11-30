package agent

import (
	"fmt"
	"os"
	"os/exec"
	"time"

	processcore "github.com/cuihairu/croupier/core/process"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// startProcess starts a managed process
func (s *OpsServer) startProcess(p *managedProcess) error {
	cmd := exec.Command(p.config.Command, p.config.Args...)
	if p.config.WorkingDir != "" {
		cmd.Dir = p.config.WorkingDir
	}

	// S3 lightweight tier: first create the per-process snapshot directory (0700), then inject per snapshotProfile
	// the language-native switch. a directory failure does not block startup (the env tier still applies).
	p.snapshotDir = ensureProcessSnapshotDir(s.config.SnapshotDirOrDefault(), p.name)

	// Set environment variables
	env := os.Environ()
	for k, v := range p.config.Env {
		env = append(env, k+"="+v)
	}
	cmd.Env = env
	// S3 lightweight-tier injection: the snapshot-tier env is appended after the user env (exec takes the last
	// value for a duplicate key — the explicitly declared tier takes priority), the node tier prepends via argv.
	applySnapshotProfile(cmd, p.config, p.snapshotDir)

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to start command: %w", err)
	}

	p.cmd = cmd
	p.pid = int32(cmd.Process.Pid)
	// fingerprint hard requirement (§10.4): at spawn time compute sha256 of this instance binary and cache it — the snapshot travels with it
	// uplink; the alert/probe timeline is aligned with the update records by (target, time, fingerprint). on computation failure
	// leave it an empty string (does not block startup; a missing fingerprint is itself a visible fact).
	p.fingerprint = sha256HexFile(p.config.Command)
	p.waitDone = make(chan struct{})
	// a new stopCh per instance: a manual stop/restart has already closed the old stopCh,
	// reusing it would make the new instance backoff wait and ownership guard misjudge it as "actively stopped".
	p.stopCh = make(chan struct{})
	// the old gopsutil handle belongs to the dead instance; when the pid happens to be reused, handle validation is unreliable, so discard it directly.
	p.proc = nil

	// Start goroutine to monitor process
	go s.monitorProcess(p)

	return nil
}

// stopProcess stops a managed process
func (s *OpsServer) stopProcess(p *managedProcess) {
	if p.stopCh != nil {
		select {
		case <-p.stopCh:
			// Already closed
		default:
			close(p.stopCh)
		}
	}

	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
		// reaping is handed off to monitorProcess (the sole owner of Wait); here we only wait for it to finish,
		// concurrent double Wait used to be a DATA RACE.
		if wd := p.waitDone; wd != nil {
			select {
			case <-wd:
			case <-time.After(stopProcessWaitTimeout):
			}
		}
	}
}

// stopProcessWaitTimeout is the upper bound for stopProcess waiting on reaping completion. promoted to a package-level
// variable so tests can inject a short timeout, deterministically covering the wait-timeout branch (no one calls close
// waitDone）。
var stopProcessWaitTimeout = 5 * time.Second

// monitorProcess waits for the watched instance and hands the exit to the
// supervisor state machine. Wait remains owned solely by this goroutine.
func (s *OpsServer) monitorProcess(p *managedProcess) {
	// instance ownership: this monitor only represents the cmd/watchDone it Wait()ed on. during Wait
	// an external RestartProcess/StartProcess may replace p.cmd to open a new instance — the old instance
	// death can neither flip the current state nor trigger another launch (inside superviseExit, guarded by p.cmd
	// ownership guard).
	watched := p.cmd
	watchedWaitDone := p.waitDone
	if watched == nil || watched.Process == nil {
		return
	}

	err := watched.Wait()
	if watchedWaitDone != nil {
		close(watchedWaitDone)
	}

	s.superviseExit(p, watched, err)
}

// autoRestartAllowed reports whether automatic restart may proceed: the
// per-process switch AND the ops double gate (Enabled+AllowRestart), mirroring
// the manual start/stop gating. Caller must hold p.mu (reads p.config).
func (s *OpsServer) autoRestartAllowed(p *managedProcess) bool {
	return p.config.AutoRestart && s.config.Enabled && s.config.AllowRestart
}

// superviseExit runs the S2 restart loop after the watched instance exited:
// detect_down → (breaker | exponential backoff → auto restart) — restart
// failures loop back into the breaker count. the backoff sleep happens outside the lock and can be interrupted by stopCh
// interruption; before each state transition the instance ownership is rechecked, and after a manual stop/restart swaps p.cmd the old
// monitor exits directly.
func (s *OpsServer) superviseExit(p *managedProcess, watched *exec.Cmd, waitErr error) {
	exit := processcore.ExitDetail(waitErr)

	// the actively-stopped decision is moved inside the lock (stopProcess close and the new instance stopCh assignment both
	// hold p.mu — a read outside the lock used to race with RestartProcess swapping stopCh): stopProcess already
	// closes stopCh (StopProcess sets STOPPED; RestartProcess subsequently swaps in a new instance)
	// no longer triggers detect_down/launch.
	p.mu.Lock()
	stopped := false
	if p.stopCh != nil {
		select {
		case <-p.stopCh:
			stopped = true
		default:
		}
	}
	if stopped || p.cmd != watched || p.state == opsv1.ProcessState_PROCESS_STATE_STOPPED {
		p.mu.Unlock()
		return
	}
	oldPID := p.pid
	lastRSS := p.lastRSS
	lastSample := p.lastSampleUnix
	snapDir := p.snapshotDir
	p.mu.Unlock()

	detectDown := newSupervisorEvent(p.name, supervisorEventDetectDown)
	detectDown.OldPid = oldPID
	detectDown.ExitCode = exit.Code
	detectDown.Signal = exit.Signal
	detectDown.OomSuspect = processcore.IsOOMSuspect(exit.Signal, lastRSS)
	detectDown.LastRssBytes = lastRSS
	detectDown.LastHeartbeatUnix = lastSample
	// S3: at crash time register the snapshot artifacts (best-effort — an empty/missing directory yields an empty list).
	if snapshotProfileEnabled(p.config.SnapshotProfile) {
		detectDown.SnapshotDir = snapDir
		detectDown.SnapshotFiles = collectSnapshotArtifacts(snapDir, p.config.WorkingDir, p.config.SnapshotProfile)
	}
	s.emitSupervisorEvent(p, detectDown)

	for {
		p.mu.Lock()
		if p.cmd != watched || p.state == opsv1.ProcessState_PROCESS_STATE_STOPPED {
			p.mu.Unlock()
			return
		}
		if !s.autoRestartAllowed(p) {
			p.state = opsv1.ProcessState_PROCESS_STATE_FAILED
			p.nextRestartAt = nil
			p.supervisor.DecideExit(false, time.Now())
			p.mu.Unlock()
			return
		}
		decision := p.supervisor.DecideExit(true, time.Now())
		fails := decision.ConsecutiveFails
		p.consecutiveFails = fails
		if decision.Action == processcore.SupervisorBreak {
			p.state = opsv1.ProcessState_PROCESS_STATE_BROKEN
			p.nextRestartAt = nil
			restarts := p.restarts
			msg := breakerMessage(p.config, fails)
			p.mu.Unlock()
			tripped := newSupervisorEvent(p.name, supervisorEventBreakerTripped)
			tripped.OldPid = oldPID
			tripped.RestartCount = restarts
			tripped.Message = msg
			s.emitSupervisorEvent(p, tripped)
			return
		}
		delay := decision.Delay
		nextAt := p.supervisor.NextRestartAt()
		p.state = opsv1.ProcessState_PROCESS_STATE_BACKOFF
		p.nextRestartAt = &nextAt
		stopCh := p.stopCh
		p.mu.Unlock()

		// the backoff wait happens outside the lock (sleeping under the lock would block state reads, see the S1 fix note),
		// the shutdown signal can interrupt it.
		if stopCh != nil {
			select {
			case <-stopCh:
				p.mu.Lock()
				if p.cmd == watched {
					p.nextRestartAt = nil
				}
				p.mu.Unlock()
				return
			case <-time.After(delay):
			}
		} else {
			time.Sleep(delay)
		}

		p.mu.Lock()
		if p.cmd != watched || p.state == opsv1.ProcessState_PROCESS_STATE_STOPPED {
			p.mu.Unlock()
			return
		}
		p.nextRestartAt = nil
		p.state = opsv1.ProcessState_PROCESS_STATE_STARTING
		spawnErr := s.startProcess(p)
		p.supervisor.MarkRestartAttempted()
		if spawnErr == nil {
			newCmd := p.cmd
			newPID := p.pid
			p.restarts++
			p.lastStart = timestamppb.Now()
			p.state = opsv1.ProcessState_PROCESS_STATE_RUNNING
			restarts := p.restarts
			newStopCh := p.stopCh
			p.mu.Unlock()
			restarted := newSupervisorEvent(p.name, supervisorEventAutoRestart)
			restarted.OldPid = oldPID
			restarted.NewPid = newPID
			restarted.RestartCount = restarts
			s.emitSupervisorEvent(p, restarted)
			// success decision: the consecutive failure count is cleared only once the new instance survives past the backoff cap,
			// preventing a process that crashes on startup from burning through the backoff sequence (design §3.4).
			s.armSuccessTimer(p, newCmd, newStopCh)
			return
		}
		p.state = opsv1.ProcessState_PROCESS_STATE_FAILED
		p.mu.Unlock()
		failed := newSupervisorEvent(p.name, supervisorEventRestartFailed)
		failed.OldPid = oldPID
		failed.Message = spawnErr.Error()
		s.emitSupervisorEvent(p, failed)
		// spawn failure counts as a consecutive failure: the loop returns to the top to recheck the breaker/backoff.
	}
}

// armSuccessTimer clears the consecutive-failure counter once the restarted
// instance (watched) has survived longer than the backoff cap while still
// being the current p.cmd in RUNNING state. ownership guard as in monitor: during this period
// a manual operation or another crash makes this timer invalid.
func (s *OpsServer) armSuccessTimer(p *managedProcess, watched *exec.Cmd, stopCh chan struct{}) {
	delay := p.supervisor.SuccessWindow()
	go func() {
		if stopCh != nil {
			select {
			case <-stopCh:
				return
			case <-time.After(delay):
			}
		} else {
			time.Sleep(delay)
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.cmd == watched && p.state == opsv1.ProcessState_PROCESS_STATE_RUNNING {
			p.consecutiveFails = 0
			p.supervisor.RecordSuccess()
		}
	}()
}
