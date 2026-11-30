package agent

// Managed-program binary update (agent-supervisor-design §10.4 update state +
// fingerprint).
//
// v1 landing surface and honest boundaries of the five requirements:
//   - Content hash verification: implemented (sha256 fail-closed,
//     expectedSha256 is required). Signature verification is not implemented
//     (signatures change with key rotation; the hash is the stable, checkable
//     anchor).
//   - In-use file: stop first, then swap (coreStop -> swap file -> coreStart);
//     the old binary is renamed to a backup first for rollback.
//   - Rollback on new-version startup failure: an exit within the stability
//     window (waitDone closed) rolls back to the old version and emits an
//     update_rolled_back event; an exit after the window is a runtime state
//     handled by the existing supervision/recovery loop and does not count as
//     an update failure. The window defaults to 5s (updateStabilityWindow is
//     injectable for tests).
//   - Compatibility checks: no generic implementation (DB/config compatibility
//     is game-side knowledge; the config version is correlated by the caller).
//   - Game-process maintenance window / online-player threshold / traffic
//     drain gate: not verified, decided at first real game integration (already
//     recorded in design doc §10.4).
//
// Fingerprint recording (hard requirement): update results land in supervisor
// events (update_applied / update_rolled_back, with old->new fingerprints in
// the message); the primary persistent-query entry is the server-side execlog
// audit (source=process_update, full input/result text includes fingerprints);
// the snapshot carries the running instance fingerprint. Desired-state
// semantics: a start initiated by the update action itself counts as an
// explicit running intent (desired=true), consistent with a manual restart.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
)

// updateStabilityWindow is the decision window for "rollback on new-version
// startup failure": an exit within the window is judged a startup failure and
// rolled back; an exit after the window is a runtime state handled by the
// existing supervision/recovery loop.
const updateStabilityWindow = 5 * time.Second

// updateBackupSuffix is the suffix for the pre-swap backup of the old binary
// (same directory, atomic rename). After a successful update it is kept as
// last-known-good (rolling overwrite) for manual rollback.
const updateBackupSuffix = ".croupier-bak"

// sha256HexPattern constrains the expected fingerprint to 64 lowercase hex
// chars (fail-closed caller surface).
var sha256HexPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// sha256HexFile computes the file-content sha256 (lowercase hex); returns an
// empty string when unreadable -- a missing fingerprint is itself a visible
// fact, no fabricated value.
func sha256HexFile(path string) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

// UpdateProcess swaps a managed process binary (§10.4). Flow: hash-pin the
// staged file → stop → backup + swap → start → stability window → rollback on
// early exit. Events: update_applied / update_rolled_back (fingerprints in the
// message); the persistent query entry is the server-side execlog audit.
func (s *OpsServer) UpdateProcess(ctx context.Context, req *opsv1.UpdateProcessRequest) (*opsv1.UpdateProcessResponse, error) {
	// Independent authorization gate (§10.7 process operations = explicitly
	// authorized actions): update, restart and exec belong to the same
	// two-gate family, keyed independently.
	if !s.config.Enabled || !s.config.AllowUpdate {
		return nil, fmt.Errorf("ops update is not enabled")
	}

	name := strings.TrimSpace(req.GetProcessName())
	staged := strings.TrimSpace(req.GetStagedPath())
	expected := strings.ToLower(strings.TrimSpace(req.GetExpectedSha256()))
	if name == "" || staged == "" {
		return nil, fmt.Errorf("processName and stagedPath are required")
	}
	if !sha256HexPattern.MatchString(expected) {
		return nil, fmt.Errorf("expectedSha256 must be 64-char lowercase hex (content pin is a hard prerequisite)")
	}

	s.mu.RLock()
	p, ok := s.processes[name]
	s.mu.RUnlock()

	if !ok {
		// The update target must be an already-declared managed process (when not
		// materialized, materialize it as stopped, same as the StartProcess path).
		s.mu.RLock()
		cfg, hasCfg := s.config.ManagedProcesses[name]
		s.mu.RUnlock()
		if !hasCfg {
			return nil, fmt.Errorf("process '%s' not configured", name)
		}
		p = &managedProcess{
			name:   name,
			config: cfg,
			state:  opsv1.ProcessState_PROCESS_STATE_STOPPED,
			stopCh: make(chan struct{}),
		}
		s.mu.Lock()
		s.processes[name] = p
		s.mu.Unlock()
	}

	p.mu.RLock()
	target := p.config.Command
	p.mu.RUnlock()
	if strings.TrimSpace(target) == "" {
		return nil, fmt.Errorf("process '%s' has no command to update", name)
	}

	// Content hash verification (fail-closed): if the staged file's sha256 does
	// not equal the expected value, reject outright and do not touch the
	// running process or the target file.
	newFP := sha256HexFile(staged)
	if newFP == "" {
		return nil, fmt.Errorf("staged file unreadable: %s", staged)
	}
	if newFP != expected {
		return nil, fmt.Errorf("staged file sha256 mismatch: expected %s, got %s (update refused)", expected, newFP)
	}

	oldFP := sha256HexFile(target)

	// Stop first, then swap (handling in-use files): silent on the core (no
	// manual_* events written, desired state untouched -- update success or
	// failure is decided solely by the update_applied / update_rolled_back
	// event).
	s.coreStopProcess(p)

	return s.swapAndStart(p, target, staged, oldFP, newFP), nil
}

// swapAndStart backs up the old binary -> installs the new binary -> starts it
// -> watches the stability window; an exit within the window rolls back to the
// old version. Any failure first restores the target path to the old content
// before restarting (no half-updated state left behind).
func (s *OpsServer) swapAndStart(p *managedProcess, target, staged, oldFP, newFP string) *opsv1.UpdateProcessResponse {
	backup := target + updateBackupSuffix
	hadBackup := false
	if oldFP != "" {
		if err := os.Rename(target, backup); err != nil {
			return s.restoreAndReport(p, target, backup, false, oldFP, newFP, "backup old binary failed: "+err.Error())
		}
		hadBackup = true
	}

	if err := installFile(staged, target); err != nil {
		return s.restoreAndReport(p, target, backup, hadBackup, oldFP, newFP, "install new binary failed: "+err.Error())
	}

	window := s.updateStabilityWindow
	if window <= 0 {
		window = updateStabilityWindow
	}
	if _, _, err := s.coreStartProcess(p); err != nil {
		return s.rollback(p, target, backup, hadBackup, oldFP, newFP, "start new binary failed: "+err.Error())
	}

	// Stability window: waitDone is closed by monitorProcess after the process
	// exits -- closing within the window means a startup failure (the new
	// version crashed); closing after the window is a runtime state (handled by
	// the existing recovery loop).
	p.mu.RLock()
	waitDone := p.waitDone
	p.mu.RUnlock()
	select {
	case <-waitDone:
		return s.rollback(p, target, backup, hadBackup, oldFP, newFP, "new binary exited within stability window")
	case <-time.After(window):
	}

	s.desired.SetRunning(p.name, true)
	// Keep the backup as last-known-good (same directory,
	// <target>.croupier-bak, rolling overwrite): the last resort for manual
	// rollback, not deleted on success.
	ev := newSupervisorEvent(p.name, supervisorEventUpdateApplied)
	ev.Message = fmt.Sprintf("binary updated sha256 %s -> %s", fpOrUnknown(oldFP), newFP)
	s.emitSupervisorEvent(p, ev)

	return &opsv1.UpdateProcessResponse{
		Success:        true,
		Message:        fmt.Sprintf("Process '%s' binary updated", p.name),
		OldFingerprint: oldFP,
		NewFingerprint: newFP,
	}
}

// restoreAndReport handles first-half swap failures (backup/install failure):
// restore the target path to the old content, start the old version again, and
// return the process state to its pre-update value; report the result as-is
// (no event -- the binary did not change).
func (s *OpsServer) restoreAndReport(p *managedProcess, target, backup string, hadBackup bool, oldFP, newFP, reason string) *opsv1.UpdateProcessResponse {
	if hadBackup {
		_ = os.Remove(target)
		_ = os.Rename(backup, target)
	}
	s.restartRestoredBinary(p, target)
	return &opsv1.UpdateProcessResponse{
		Success:        false,
		Message:        "update failed: " + reason,
		OldFingerprint: oldFP,
		NewFingerprint: newFP,
	}
}

// rollback handles second-half swap failures (new-version startup failure /
// exit within the window): restore the old content and start it again, leaving
// an update_rolled_back event (rolledBackTo = old fingerprint; the rollback
// path also leaves a trace).
func (s *OpsServer) rollback(p *managedProcess, target, backup string, hadBackup bool, oldFP, newFP, reason string) *opsv1.UpdateProcessResponse {
	s.coreStopProcess(p)

	if !hadBackup {
		// No old version to roll back to (first install already failed): the
		// target path already holds the new content; do not touch it again.
		// The event closed set is only update_applied / update_rolled_back --
		// this path emits no event; the trace is in the execlog audit (the
		// primary persistent-query entry).
		return &opsv1.UpdateProcessResponse{
			Success:        false,
			Message:        "update failed and no rollback target (no prior binary): " + reason,
			OldFingerprint: oldFP,
			NewFingerprint: newFP,
			RolledBack:     false,
		}
	}

	if err := os.Rename(backup, target); err != nil {
		ev := newSupervisorEvent(p.name, supervisorEventUpdateRolledBack)
		ev.Message = fmt.Sprintf("binary update rollback failed to restore %s: %s", backup, err.Error())
		s.emitSupervisorEvent(p, ev)
		return &opsv1.UpdateProcessResponse{
			Success:        false,
			Message:        "update failed and rollback failed: " + err.Error(),
			OldFingerprint: oldFP,
			NewFingerprint: newFP,
			RolledBack:     false,
		}
	}

	s.restartRestoredBinary(p, target)

	ev := newSupervisorEvent(p.name, supervisorEventUpdateRolledBack)
	ev.Message = fmt.Sprintf("binary update rolled back to sha256 %s (update reason: %s)", fpOrUnknown(oldFP), reason)
	s.emitSupervisorEvent(p, ev)

	return &opsv1.UpdateProcessResponse{
		Success:        false,
		Message:        "update rolled back: " + reason,
		OldFingerprint: oldFP,
		NewFingerprint: newFP,
		RolledBack:     true,
	}
}

// restartRestoredBinary starts the restored old binary again (silent on the
// core + explicit running intent). coreStopProcess has already closed the old
// stopCh, so the recovery loop recognizes a deliberate stop and does not start
// it concurrently.
func (s *OpsServer) restartRestoredBinary(p *managedProcess, target string) {
	if _, _, err := s.coreStartProcess(p); err == nil {
		s.desired.SetRunning(p.name, true)
	}
}

// installFile places the staged content at target: prefer rename (atomic when
// staged is in the same directory); if rename fails (cross-device EXDEV etc.),
// write a temporary file in the same directory and rename it, keeping the
// target-path replacement atomic, and preserve the staged file's executable
// bits where possible.
func installFile(staged, target string) error {
	if err := os.Rename(staged, target); err == nil {
		return nil
	}

	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".croupier-update-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	src, err := os.Open(staged)
	if err != nil {
		_ = tmp.Close()
		return err
	}
	defer func() { _ = src.Close() }()
	if _, err := io.Copy(tmp, src); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if st, err := os.Stat(staged); err == nil && st.Mode()&0111 != 0 {
		if err := os.Chmod(tmpName, st.Mode()&0777); err != nil {
			return err
		}
	} else if err := os.Chmod(tmpName, 0o755); err != nil {
		return err
	}
	return os.Rename(tmpName, target)
}

// fpOrUnknown renders a fingerprint for tracing: unknown (first install) is
// recorded as "-", leaving no ambiguous blank.
func fpOrUnknown(fp string) string {
	if fp == "" {
		return "-"
	}
	return fp
}
