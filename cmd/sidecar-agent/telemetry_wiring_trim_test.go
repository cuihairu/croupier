//go:build no_otel

package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// no_otel trimmed build + master-on config -> sidecar startup fails closed
// (same policy as the no_go_plugin plugin gate, todo.md:31); the error names the build tag.
func TestStartAgentCore_TelemetryTrimBuildFailsClosed(t *testing.T) {
	saveRootGlobals(t)
	isolateTelemetryEnv(t)
	dir := t.TempDir()
	cfgFile = filepath.Join(dir, "agent.yaml")

	cfg := sidecarTelemetryBaseline()
	cfg.Telemetry.Enabled = true

	_, _, _, err := startAgentCore(context.Background(), cfg, dir, nil, "test-agent")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no_otel")
	assert.Contains(t, err.Error(), "built without OTel support")
}

// no_otel trimmed build + off config -> normal startup with no telemetry service wired.
func TestStartAgentCore_TelemetryTrimBuildMasterOffRunsLightweight(t *testing.T) {
	saveRootGlobals(t)
	isolateTelemetryEnv(t)
	dir := t.TempDir()
	cfgFile = filepath.Join(dir, "agent.yaml")

	core, _, _, err := startAgentCore(context.Background(), sidecarTelemetryBaseline(), dir, nil, "test-agent")
	require.NoError(t, err)
	t.Cleanup(core.Stop)
	assert.Nil(t, core.TelemetryService())
}
