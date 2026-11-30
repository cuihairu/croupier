package agent

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
)

// execSensitiveEnvKeys is the set of environment variable names that can rewrite allowlisted-command behavior (C-008).
// LD_PRELOAD/LD_LIBRARY_PATH/LD_AUDIT inject shared libraries; PATH redirects binary resolution;
// PYTHON*/PERL*/RUBY*/NODE_* inject interpreter startup code; BASH_ENV/ENV inject the shell
// startup file; GIT_* redirect the git object store; IFS/SHELLOPTS/BASHOPTS/CDPATH rewrite
// shell behavior. Reject any hit (env var names are conventionally uppercase; comparison upper-normalizes).
var execSensitiveEnvKeys = map[string]struct{}{
	"LD_PRELOAD": {}, "LD_LIBRARY_PATH": {}, "LD_AUDIT": {}, "LD_DEBUG": {},
	"DYLD_INSERT_LIBRARIES": {}, "DYLD_LIBRARY_PATH": {},
	"PATH": {}, "CDPATH": {},
	"PYTHONPATH": {}, "PYTHONSTARTUP": {}, "PYTHONHOME": {}, "PYTHONINSPECT": {},
	"BASH_ENV": {}, "ENV": {}, "SHELLOPTS": {}, "BASHOPTS": {}, "IFS": {},
	"GIT_DIR": {}, "GIT_WORK_TREE": {}, "GIT_INDEX_FILE": {}, "GIT_OBJECT_DIRECTORY": {},
	"PERL5LIB": {}, "PERL5OPT": {},
	"NODE_OPTIONS": {},
	"RUBYOPT":      {}, "RUBYLIB": {},
	"RUSTC_BOOTSTRAP": {},
}

// execInlineCodeInterpreters is the set of binary basenames where "the command is an interpreter and args are scripts"
// (C-008). If the allowlist matches one of these and it carries inline/interactive/privileged args (-c/-i/-p/-e) that is arbitrary
// execution, making the command allowlist meaningless — reject rather than allow.
var execInlineCodeInterpreters = map[string]struct{}{
	"sh": {}, "bash": {}, "dash": {}, "zsh": {}, "ksh": {}, "ash": {},
	"fish": {}, "csh": {}, "tcsh": {},
	"cmd": {}, "cmd.exe": {}, "powershell": {}, "pwsh": {},
	"python": {}, "python2": {}, "python3": {},
	"perl": {}, "ruby": {}, "node": {}, "php": {}, "lua": {},
}

// execInlineCodeFlags are the switches in the above interpreters that execute args as inline code.
var execInlineCodeFlags = map[string]struct{}{
	"-c": {}, "-i": {}, "-p": {}, "-e": {}, "-r": {},
}

// validateExecBoundary checks that an allowlisted command's Args/Env/WorkingDir are not used to rewrite behavior.
// fail-closed: any hit returns an error and the caller must not execute.
func validateExecBoundary(req *opsv1.ExecuteCommandRequest) error {
	// 1) Environment variables: reject sensitive keys (LD_PRELOAD/PATH etc.).
	for k := range req.Env {
		upper := strings.ToUpper(k)
		if _, bad := execSensitiveEnvKeys[upper]; bad {
			return fmt.Errorf("exec env variable '%s' is not allowed (sensitive key)", k)
		}
	}

	// 2) Arguments: interpreter + inline-code switch = arbitrary execution, reject.
	base := filepath.Base(req.Command)
	if _, isInterp := execInlineCodeInterpreters[base]; isInterp {
		for _, a := range req.Args {
			if _, bad := execInlineCodeFlags[a]; bad {
				return fmt.Errorf("exec command '%s' is an interpreter: arg '%s' allows arbitrary execution", base, a)
			}
		}
	}

	// 3) Working directory: must be an absolute path and the raw path must not contain a .. segment (Clean resolves .. away,
	// so check raw segments before cleaning, otherwise /tmp/../../etc silently becomes /etc and escapes).
	if req.WorkingDir != "" {
		if !filepath.IsAbs(req.WorkingDir) {
			return fmt.Errorf("exec working dir must be absolute")
		}
		for _, seg := range strings.Split(req.WorkingDir, string(os.PathSeparator)) {
			if seg == ".." {
				return fmt.Errorf("exec working dir must not contain '..'")
			}
		}
	}

	return nil
}

// ExecuteCommand executes a command on the agent.
func (s *OpsServer) ExecuteCommand(ctx context.Context, req *opsv1.ExecuteCommandRequest) (*opsv1.ExecuteCommandResponse, error) {
	if !s.config.Enabled || !s.config.AllowExec {
		return nil, fmt.Errorf("ops exec is not enabled")
	}

	// Allowlist precondition (§10.7 remote shell boundary): only a hit is allowed; an empty list is rejected outright
	// (fail-closed) — Validate already guards the config surface; this is the backstop for in-program direct construction.
	allowed := false
	for _, cmd := range s.config.ExecAllowedCommands {
		if cmd == req.Command {
			allowed = true
			break
		}
	}
	if !allowed {
		if len(s.config.ExecAllowedCommands) == 0 {
			return nil, fmt.Errorf("exec whitelist is empty: allowExec requires execAllowedCommands")
		}
		return nil, fmt.Errorf("command '%s' is not allowed", req.Command)
	}

	// C-008: the allowlist locks only the command name. Passing Args/Env/WorkingDir through verbatim would turn "ls is allowed"
	// into arbitrary behavior (LD_PRELOAD injects shared libraries, PATH redirects binaries, shell -c arbitrary
	// commands, WorkingDir escape). All three validation layers are fail-closed and reject on hit.
	if err := validateExecBoundary(req); err != nil {
		return nil, err
	}

	// Create command with timeout
	timeout := s.config.ExecTimeout
	if req.TimeoutSeconds > 0 {
		timeout = time.Duration(req.TimeoutSeconds) * time.Second
	}
	if timeout > 300*time.Second {
		timeout = 300 * time.Second
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, req.Command, req.Args...)
	if req.WorkingDir != "" {
		cmd.Dir = req.WorkingDir
	}

	// Set environment variables if provided
	if len(req.Env) > 0 {
		env := os.Environ()
		for k, v := range req.Env {
			env = append(env, k+"="+v)
		}
		cmd.Env = env
	}

	output, err := cmd.CombinedOutput()

	exitCode := int32(0)
	if err != nil {
		if exitError, ok := err.(*exec.ExitError); ok {
			exitCode = int32(exitError.ExitCode())
		} else {
			exitCode = -1
		}
	}

	return &opsv1.ExecuteCommandResponse{
		ExitCode: exitCode,
		StdOut:   string(output),
		StdErr:   "", // Combined in stdout
	}, nil
}
