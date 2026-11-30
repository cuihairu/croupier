//go:build no_otel

package telemetry

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
)

// --- no_otel trimmed build (todo.md:31 build can be disabled) ---

// Trimmed build + config enabled -> fail-closed explicit error (same policy as
// the no_go_plugin gate); it names the no_otel build tag so operators can rebuild.
func TestTrimBuildEnabledConfigFailsClosed(t *testing.T) {
	cfg := TelemetryConfig{
		Enabled:       true,
		ServiceName:   "svc",
		CollectorURL:  "localhost:4318",
		EnableTracing: true,
		EnableMetrics: true,
	}
	_, err := NewProvider(context.Background(), cfg, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no_otel")
	assert.Contains(t, err.Error(), "built without OTel support")

	_, err = NewGameTelemetryService(cfg, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to create telemetry provider")
}

// Trimmed build + config disabled -> lightweight surface starts normally: no
// provider/export, but metric call sites (noop meter) and trace-context still work.
func TestTrimBuildDisabledConfigKeepsLightweightSurface(t *testing.T) {
	assert.True(t, otelAssemblyTrimmed, "no_otel build must report trimmed assembly")

	cfg := TelemetryConfig{Enabled: false, EnableTracing: true, EnableMetrics: true, CollectorURL: "localhost:4318"}
	p, err := NewProvider(context.Background(), cfg, nil)
	require.NoError(t, err)
	require.NotNil(t, p)
	assert.Nil(t, p.TracerProvider)
	assert.Nil(t, p.MeterProvider)
	assert.NotNil(t, p.GameMetrics)
	assert.NotNil(t, p.GameTracer)
	assert.NotNil(t, p.Bridge)
	require.NoError(t, p.Shutdown(context.Background()))
}

// Lightweight API/trace-context retention: trimmed builds still inject/extract
// the remote span context (cross-process trace chaining does not depend on SDK).
func TestTrimBuildRetainsTraceContextPropagation(t *testing.T) {
	cfg := TelemetryConfig{Enabled: false}
	_, err := NewProvider(context.Background(), cfg, nil)
	require.NoError(t, err)

	remoteSC := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    trace.TraceID{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f, 0x10},
		SpanID:     trace.SpanID{0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18},
		TraceFlags: trace.FlagsSampled,
		Remote:     true,
	})
	metadata := InjectContext(trace.ContextWithSpanContext(context.Background(), remoteSC), nil)
	require.NotEmpty(t, metadata[MetadataTraceparent], "traceparent must be injected in trimmed build")

	got := ExtractContext(context.Background(), metadata)
	extracted := trace.SpanContextFromContext(got)
	require.True(t, extracted.IsValid())
	assert.Equal(t, remoteSC.TraceID(), extracted.TraceID())
	assert.Equal(t, remoteSC.SpanID(), extracted.SpanID())
	assert.Equal(t, remoteSC.TraceID().String(), TraceIDFromMetadata(metadata))
}
