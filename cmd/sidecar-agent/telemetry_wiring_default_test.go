//go:build !no_otel

package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// Master switch on -> the sidecar command entry wires up telemetry (todo.md:31
// wires the sidecar command entry config and lifecycle): App owns the service,
// App.Stop performs a single bounded Shutdown.
// No collector endpoint configured -> no exporter or periodic export job is
// created; the service is still created (lightweight path).
func TestStartAgentCore_TelemetryMasterOnWiresService(t *testing.T) {
	saveRootGlobals(t)
	isolateTelemetryEnv(t)
	dir := t.TempDir()
	cfgFile = filepath.Join(dir, "agent.yaml")

	cfg := sidecarTelemetryBaseline()
	cfg.Telemetry.Enabled = true
	cfg.Telemetry.ServiceName = "sidecar-tel"
	cfg.Telemetry.EnableTracing = true
	cfg.Telemetry.EnableMetrics = true

	core, _, _, err := startAgentCore(context.Background(), cfg, dir, nil, "test-agent")
	require.NoError(t, err)
	t.Cleanup(core.Stop)

	tel := core.TelemetryService()
	require.NotNil(t, tel, "master on must wire the telemetry service")
}
