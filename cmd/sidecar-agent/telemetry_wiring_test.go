package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/telemetry"
)

// sidecarTelemetryBaseline returns a minimal bootable config (no telemetry section).
func sidecarTelemetryBaseline() *AgentConfig {
	return &AgentConfig{
		Server: AgentServerConfig{Insecure: true},
		Agent:  AgentInfoConfig{GameID: "g", Env: "e", LocalAddr: "127.0.0.1:0", ID: "tel-agent"},
	}
}

// Clear OTEL_* environment variables so cases only depend on the YAML section.
func isolateTelemetryEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"OTEL_ENABLED", "CROUPIER_TELEMETRY_ENABLED", "OTEL_ENABLE_TRACING",
		"OTEL_ENABLE_METRICS", "ANALYTICS_BRIDGE_ENABLED", "OTEL_EXPORTER_OTLP_ENDPOINT",
	} {
		if old, ok := os.LookupEnv(key); ok {
			require.NoError(t, os.Unsetenv(key))
			t.Cleanup(func() { _ = os.Setenv(key, old) })
		}
	}
}

// Default (no telemetry section) = master switch off: no telemetry service,
// zero in-process exporters, zero periodic export jobs (todo.md:31 default-integration:
// OTel is compiled in, gated at runtime).
func TestStartAgentCore_TelemetryMasterOffByDefault(t *testing.T) {
	saveRootGlobals(t)
	isolateTelemetryEnv(t)
	dir := t.TempDir()
	cfgFile = filepath.Join(dir, "agent.yaml")

	core, _, _, err := startAgentCore(context.Background(), sidecarTelemetryBaseline(), dir, nil, "test-agent")
	require.NoError(t, err)
	t.Cleanup(core.Stop)
	assert.Nil(t, core.TelemetryService(), "master off must not wire a telemetry service")
}

// buildAgentTelemetryConfig: service name defaults to croupier-agent, sub-switches
// pass through, and the master switch is still decided only by enabled
// (sub-switches must not light up the master).
func TestBuildAgentTelemetryConfigDefaultsAndMasterGate(t *testing.T) {
	isolateTelemetryEnv(t)

	cfg := buildAgentTelemetryConfig(&AgentConfig{})
	assert.Equal(t, "croupier-agent", cfg.ServiceName)
	assert.False(t, cfg.Enabled)

	in := &AgentConfig{Telemetry: telemetry.TelemetryConfig{
		Enabled:       false,
		EnableTracing: true,
		EnableMetrics: true,
	}}
	resolved := buildAgentTelemetryConfig(in)
	assert.False(t, resolved.Enabled, "sub-switches must not light the master switch")
	assert.True(t, resolved.EnableTracing)
	assert.True(t, resolved.EnableMetrics)
}
