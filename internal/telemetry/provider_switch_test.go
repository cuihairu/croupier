package telemetry

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// requireFullAssembly skips tests that depend on OTel SDK/exporter assembly
// in no_otel trimmed builds (they run normally in default builds; skips are counted honestly).
func requireFullAssembly(t *testing.T) {
	t.Helper()
	if otelAssemblyTrimmed {
		t.Skip("OTel SDK/exporter assembly trimmed (no_otel build)")
	}
}

// --- Master switch gating (todo.md:31, same policy as go-plugin) ---

// Master off must override sub-switches: with Enabled=false, enable_tracing/enable_metrics
// must not create a TracerProvider/MeterProvider even when fully enabled (no exporter, no periodic
// export task); the business layer (GameMetrics noop / Bridge self-gate / GameTracer) stays
// available. This must hold in both default and no_otel trimmed builds.
func TestNewProvider_MasterOffBeatsSubSwitches(t *testing.T) {
	cfg := TelemetryConfig{
		Enabled:       false,
		EnableTracing: true,
		EnableMetrics: true,
		CollectorURL:  "localhost:4318",
	}
	p, err := NewProvider(context.Background(), cfg, nil)
	require.NoError(t, err)
	require.NotNil(t, p)
	assert.Nil(t, p.TracerProvider, "master off must not assemble tracer provider")
	assert.Nil(t, p.MeterProvider, "master off must not assemble meter provider")
	assert.NotNil(t, p.GameMetrics, "lightweight business metrics stay available on noop meter")
	assert.NotNil(t, p.GameTracer)
	assert.NotNil(t, p.Bridge)
	require.NoError(t, p.Shutdown(context.Background()))
}

// At the MergeEnv level: sub-switch env vars must not re-enable the master (master off cannot be
// turned back on by sub-switches, todo.md:31).
func TestMergeEnv_SubSwitchesCannotLightMaster(t *testing.T) {
	_ = os.Setenv("OTEL_ENABLE_TRACING", "true")
	_ = os.Setenv("OTEL_ENABLE_METRICS", "1")
	_ = os.Setenv("ANALYTICS_BRIDGE_ENABLED", "true")
	defer func() {
		_ = os.Unsetenv("OTEL_ENABLE_TRACING")
		_ = os.Unsetenv("OTEL_ENABLE_METRICS")
		_ = os.Unsetenv("ANALYTICS_BRIDGE_ENABLED")
	}()

	result := MergeEnv(TelemetryConfig{Enabled: false})

	assert.False(t, result.Enabled, "sub-switches must not re-enable the master switch")
	assert.True(t, result.EnableTracing)
	assert.True(t, result.EnableMetrics)
	assert.True(t, result.Analytics.Enabled)
}

// At the LoadConfigFromEnv level: only OTEL_ENABLED/CROUPIER_TELEMETRY_ENABLED can
// enable the master switch; CollectorURL stays empty when no collector is configured (no default remote).
func TestLoadConfigFromEnv_SubSwitchesCannotLightMaster(t *testing.T) {
	for _, key := range []string{
		"OTEL_ENABLED", "CROUPIER_TELEMETRY_ENABLED",
		"OTEL_ENABLE_TRACING", "OTEL_ENABLE_METRICS",
		"ANALYTICS_BRIDGE_ENABLED", "OTEL_EXPORTER_OTLP_ENDPOINT",
	} {
		_ = os.Unsetenv(key)
	}
	_ = os.Setenv("OTEL_ENABLE_TRACING", "true")
	_ = os.Setenv("OTEL_ENABLE_METRICS", "true")
	_ = os.Setenv("ANALYTICS_BRIDGE_ENABLED", "true")
	defer func() {
		_ = os.Unsetenv("OTEL_ENABLE_TRACING")
		_ = os.Unsetenv("OTEL_ENABLE_METRICS")
		_ = os.Unsetenv("ANALYTICS_BRIDGE_ENABLED")
	}()

	cfg := LoadConfigFromEnv()

	assert.False(t, cfg.Enabled, "sub-switch envs must not light the master switch")
	assert.True(t, cfg.EnableTracing)
	assert.True(t, cfg.EnableMetrics)
	assert.Empty(t, cfg.CollectorURL, "unconfigured collector must stay empty (no default remote)")
}
