// Package crash holds shared pieces for lightweight crash capture (agent-core K4; tiering
// basis in docs/research/crash-capture-survey-2026-10.md: light = spawn-injected native
// language switches by default, medium = optional OS-level core_pattern fallback,
// heavy = Crashpad rejected, no project).
//
// Scope: this package only provides (1) snapshot profile -> spawn injection mapping
// (env/args) and (2) the agent-managed dump output directory (listing/retention/quota).
// Wiring with supervisor's ManagedProcesses (snapshotProfile field, download panel)
// lands with #67 S3; the light tier requires an explicit profile with no language
// auto-detection -- a misdetection would mean ineffective injection or a polluted environment.
package crash

import "fmt"

// Profile is a snapshot tier (explicitly declared with the process config, no language auto-detection).
type Profile string

const (
	ProfileNone   Profile = "none"
	ProfileGo     Profile = "go"
	ProfileNode   Profile = "node"
	ProfilePython Profile = "python"
	ProfileJVM    Profile = "jvm"
)

// Injection is one light-tier injection: env and args merged into the process before spawn.
type Injection struct {
	Env  []string // KEY=VALUE form
	Args []string // appended to the end of the command line
}

// Inject returns the spawn injection for the given tier. dumpDir is the agent-managed
// snapshot output directory (JVM HeapDumpPath / Node report directory semantics).
// none returns an empty injection; an unknown tier returns an error (refuse rather than guess the language).
func Inject(profile Profile, dumpDir string) (Injection, error) {
	switch profile {
	case ProfileNone, "":
		return Injection{}, nil
	case ProfileGo:
		// GOTRACEBACK=crash: triggers a core dump on panic (produces output only
		// with medium-tier core_pattern) and keeps full goroutine stack output.
		return Injection{Env: []string{"GOTRACEBACK=crash"}}, nil
	case ProfileNode:
		// --report-exclude-env is forced: Diagnostic Report embeds environment variables
		// by default, which often contain secrets (survey §7 sensitive-data discipline).
		if dumpDir == "" {
			return Injection{}, fmt.Errorf("crash: node profile requires dumpDir")
		}
		return Injection{Args: []string{
			"--report-on-fatalerror",
			"--report-exclude-env",
			"--report-directory=" + dumpDir,
		}}, nil
	case ProfilePython:
		// PYTHONFAULTHANDLER=1: dumps the Python stack to stderr on fatal errors.
		return Injection{Env: []string{"PYTHONFAULTHANDLER=1"}}, nil
	case ProfileJVM:
		if dumpDir == "" {
			return Injection{}, fmt.Errorf("crash: jvm profile requires dumpDir")
		}
		return Injection{Args: []string{
			"-XX:+HeapDumpOnOutOfMemoryError",
			"-XX:HeapDumpPath=" + dumpDir,
		}}, nil
	default:
		return Injection{}, fmt.Errorf("crash: unknown snapshot profile %q", profile)
	}
}
