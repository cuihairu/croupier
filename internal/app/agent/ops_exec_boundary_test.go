package agent

// Remote shell boundary materialization (agent-supervisor-design §10.7, the whitelist is
// one of the three prerequisites). allowExec=true with an empty execAllowedCommands once
// meant "allow everything" at runtime — the opposite of the "whitelist first" boundary.
// These cases pin two lines of defense: config validation fail-fast + runtime fail-closed
// (instances built directly, bypassing Validate, are rejected too).

import (
	"context"
	"testing"
	"time"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateAllowExecRequiresWhitelist(t *testing.T) {
	// allowExec on + empty whitelist → config validation fails (the whitelist is a hard prerequisite; no implicit allow-everything).
	allowAll := DefaultOpsConfig()
	allowAll.Enabled = true
	allowAll.AllowExec = true
	err := allowAll.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "execAllowedCommands")

	// Non-empty whitelist → passes.
	whitelisted := DefaultOpsConfig()
	whitelisted.Enabled = true
	whitelisted.AllowExec = true
	whitelisted.ExecAllowedCommands = []string{"echo"}
	assert.NoError(t, whitelisted.Validate())

	// allowExec off + empty whitelist → fine (the exec face is fully closed).
	closed := DefaultOpsConfig()
	closed.Enabled = true
	assert.NoError(t, closed.Validate())
}

func TestExecuteCommandFailsClosedWithoutWhitelist(t *testing.T) {
	// Runtime defense: direct construction bypassing Validate (the in-process assembly
	// path) must be rejected too — an empty whitelist rejects everything, no fallback to the old "allow everything" semantics.
	s := NewOpsServer(&OpsConfig{
		Enabled:     true,
		AllowExec:   true,
		ExecTimeout: 5 * time.Second,
		// ExecAllowedCommands intentionally left empty
	}, "agent-exec-boundary", "test", nil)

	_, err := s.ExecuteCommand(context.Background(), &opsv1.ExecuteCommandRequest{Command: "echo"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "whitelist")
}

func TestExecuteCommandWhitelistStillAllowsListed(t *testing.T) {
	// Commands inside the whitelist still run (fail-closed must not hurt explicit declarations).
	s := NewOpsServer(&OpsConfig{
		Enabled:             true,
		AllowExec:           true,
		ExecTimeout:         5 * time.Second,
		ExecAllowedCommands: []string{"echo"},
	}, "agent-exec-boundary", "test", nil)

	resp, err := s.ExecuteCommand(context.Background(), &opsv1.ExecuteCommandRequest{Command: "echo"})
	require.NoError(t, err)
	assert.Zero(t, resp.ExitCode)
}
