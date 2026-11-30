package agent

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
)

// Crash snapshots (S3, per the crash-capture research tiered plan):
//   - Light tier = inject language-native switches at spawn (snapshotProfile
//     closed set of none/go/node/python/jvm), artifacts land in a per-process
//     snapshot directory (0700, contains process memory which is sensitive
//     data);
//   - Medium tier = core_pattern fallback, agent emits a read-only hint
//     (scans the host state + suggested command, does not write host config
//     directly -- permission/security boundary);
//   - Retention/quota/download permissions are undecided and not implemented
//     in this batch (artifacts are registered in events, with a placeholder
//     for the download chain).

// snapshotProfileNone is the default profile (no switches injected).
const snapshotProfileNone = "none"

// snapshotEventHint is the core_pattern read-only hint event (host level,
// process is empty).
const snapshotEventHint = "snapshot_hint"

// snapshotDirMode is the snapshot directory permission (artifacts contain
// plaintext process memory, so the ACL is tightened).
const snapshotDirMode os.FileMode = 0o700

// snapshotReportMax is the cap on node reports registered in WorkingDir
// (prevents directory bloat).
const snapshotReportMax = 5

// snapshotNodeReportGlob is the artifact filename pattern for node
// --report-on-fatalerror.
const snapshotNodeReportGlob = "report*.json"

// snapshotNodeArgs are the crash-report switches injected for the node
// profile (NODE_OPTIONS does not allow these two flags, so they must go via
// argv; already-present flags are not injected twice).
var snapshotNodeArgs = []string{"--report-on-fatalerror", "--report-exclude-env"}

// snapshotEnv returns the environment variables injected by the light tier
// according to the profile (K=V form). The caller appends the return value
// after os.Environ() and the user env (exec de-duplicates, taking the last
// value).
func snapshotEnv(cfg ManagedProcessConfig, snapDir string) []string {
	switch cfg.SnapshotProfile {
	case "go":
		// GOTRACEBACK=crash: dump all goroutine stacks and attempt a core dump
		// on crash (where the core lands depends on the host's core_pattern,
		// i.e. the medium tier).
		return []string{"GOTRACEBACK=crash"}
	case "python":
		// faulthandler prints the Python stack to stderr (visible on the
		// process-log side).
		return []string{"PYTHONFAULTHANDLER=1"}
	case "jvm":
		// JAVA_TOOL_OPTIONS is read automatically by the JVM; HeapDumpPath
		// points to the snapshot directory.
		// Known side effect: the JVM prints "Picked up JAVA_TOOL_OPTIONS" to
		// stderr at startup.
		return []string{"JAVA_TOOL_OPTIONS=-XX:+HeapDumpOnOutOfMemoryError -XX:HeapDumpPath=" + snapDir}
	default:
		return nil
	}
}

// snapshotArgs returns argv prefix arguments injected by the light tier per
// profile (only the node profile needs it).
func snapshotArgs(cfg ManagedProcessConfig) []string {
	if cfg.SnapshotProfile != "node" {
		return nil
	}
	return snapshotNodeArgs
}

// applySnapshotProfile injects light-tier switches into cmd (env appended
// after the caller's env -- exec takes the last value for duplicate keys, so
// an explicitly declared profile wins; the node profile also gets an argv
// prefix).
func applySnapshotProfile(cmd *exec.Cmd, cfg ManagedProcessConfig, snapDir string) {
	cmd.Env = append(cmd.Env, snapshotEnv(cfg, snapDir)...)
	extra := snapshotArgs(cfg)
	if len(extra) == 0 || len(cmd.Args) == 0 {
		return
	}
	for _, a := range extra {
		if argHas(cmd.Args, a) {
			return
		}
	}
	cmd.Args = append([]string{cmd.Args[0]}, append(append([]string{}, extra...), cmd.Args[1:]...)...)
}

func argHas(args []string, flag string) bool {
	for _, a := range args {
		if a == flag {
			return true
		}
	}
	return false
}

// ensureProcessSnapshotDir creates the per-process snapshot directory (0700)
// and returns its path. A directory-creation failure does not block startup
// (the env-tier switches still take effect, just without an on-disk location).
func ensureProcessSnapshotDir(base, name string) string {
	dir := filepath.Join(base, name)
	if err := os.MkdirAll(dir, snapshotDirMode); err != nil {
		return ""
	}
	return dir
}

// readCorePattern scans the host's current core_pattern read-only (prerequisite
// for the medium tier). Non-Linux or read failure returns an empty string --
// best-effort, does not block supervision.
// A package-level variable so tests can inject a deterministic value.
var readCorePattern = func() string {
	raw, err := os.ReadFile("/proc/sys/kernel/core_pattern")
	if err != nil {
		return ""
	}
	return strings.TrimRight(string(raw), "\x00\n")
}

// corePatternPipeMode reports whether core_pattern is in pipe mode ("|..." =
// handed to systemd-coredump or a custom handler; the medium tier is
// available).
func corePatternPipeMode(v string) bool {
	return strings.HasPrefix(v, "|")
}

// corePatternSuggestedCommand is the suggested command for the medium tier
// (one-click copy for ops; the agent only displays it and does not execute it
// -- it is a host-global resource whose modification is beyond the agent's
// remit).
func corePatternSuggestedCommand() string {
	return "sudo sysctl -w kernel.core_pattern='|/usr/lib/systemd/systemd-coredump %P %u %g %s %t %c %e'"
}

// snapshotHintNeeded reports whether a read-only hint should be emitted: some
// process has a light tier enabled and the host's core_pattern is not in pipe
// mode (medium tier unavailable, no core fallback).
func snapshotHintNeeded(corePattern string, anyProfileEnabled bool) bool {
	return anyProfileEnabled && corePattern != "" && !corePatternPipeMode(corePattern)
}

// snapshotHintEvent constructs the host-level read-only hint event (process
// is empty).
func snapshotHintEvent(corePattern string) *opsv1.SupervisorEvent {
	ev := newSupervisorEvent("", snapshotEventHint)
	ev.Message = fmt.Sprintf(
		"宿主机 core_pattern=%q 非管道模式，core 兜底不可用；如需中档快照请执行（agent 不会自动修改宿主配置）：%s",
		corePattern, corePatternSuggestedCommand())
	return ev
}

// collectSnapshotArtifacts registers the snapshot artifact filenames available
// after a crash (filenames only; the caller reconstructs paths with
// snapshot_dir). The scan surface is bounded: all files in the snapshot
// directory + the newest snapshotReportMax node reports in WorkingDir by
// descending mtime.
func collectSnapshotArtifacts(snapDir, workDir, profile string) []string {
	if snapDir == "" {
		return nil
	}
	var files []string
	if entries, err := os.ReadDir(snapDir); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			info, err := e.Info()
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			files = append(files, e.Name())
		}
	}
	if profile == "node" && workDir != "" {
		files = append(files, nodeReportFiles(workDir)...)
	}
	sort.Strings(files)
	return files
}

// nodeReportFiles returns at most snapshotReportMax of the newest report
// filenames in WorkingDir (descending mtime). node reports land in the
// process cwd by default.
func nodeReportFiles(workDir string) []string {
	entries, err := filepath.Glob(filepath.Join(workDir, snapshotNodeReportGlob))
	if err != nil || len(entries) == 0 {
		return nil
	}
	type namedMod struct {
		name string
		mod  time.Time
	}
	var mods []namedMod
	for _, p := range entries {
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			mods = append(mods, namedMod{name: filepath.Base(p), mod: fi.ModTime()})
		}
	}
	sort.Slice(mods, func(i, j int) bool { return mods[i].mod.After(mods[j].mod) })
	if len(mods) > snapshotReportMax {
		mods = mods[:snapshotReportMax]
	}
	out := make([]string, 0, len(mods))
	for _, m := range mods {
		out = append(out, m.name)
	}
	return out
}

// snapshotProfileEnabled reports whether a snapshot profile is enabled (not
// none/empty).
func snapshotProfileEnabled(v string) bool {
	return v != "" && v != snapshotProfileNone
}

// anySnapshotProfileEnabled reports whether any process has a light tier
// enabled (not none/empty).
func anySnapshotProfileEnabled(processes map[string]ManagedProcessConfig) bool {
	for _, cfg := range processes {
		if snapshotProfileEnabled(cfg.SnapshotProfile) {
			return true
		}
	}
	return false
}

// emitSnapshotHintOnce emits the core_pattern read-only hint once at agent
// startup / first manual process start (once prevents log flooding).
func (s *OpsServer) emitSnapshotHintOnce() {
	s.hintOnce.Do(func() {
		cp := readCorePattern()
		if !snapshotHintNeeded(cp, anySnapshotProfileEnabled(s.config.ManagedProcesses)) {
			return
		}
		s.supLog.emit(snapshotHintEvent(cp))
	})
}
