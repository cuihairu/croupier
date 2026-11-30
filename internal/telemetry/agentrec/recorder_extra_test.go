//go:build !no_otel

package agentrec

// Additional recorder tests: Build nil logger fallback, OTLP endpoint assembly
// (URL form / host:port form / insecure), trimEndpoint normalization, default
// serviceName resource attribute, Stop carrying an error attribute.
//
// Honest skips:
//   - newOTLP exporter construction error arms (91/95): otlpmetrichttp.New silently
//     tolerates invalid URLs; other options are lazily validated, so construction errors cannot be reproduced.
//   - newWithReader resource.New error arm (110) and four instrument creation error
//     arms (121/125/129/133): construction always succeeds with valid resource attributes and valid metric names.

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	semconv "go.opentelemetry.io/otel/semconv/v1.24.0"

	"github.com/cuihairu/croupier/core/otelrec"
)

// Build: falls back to slog.Default() when logger is nil (69).
func TestBuild_NilLoggerDefaults(t *testing.T) {
	rec, err := Build(context.Background(), otelrec.TelemetryConfig{Enabled: false}, nil)
	require.NoError(t, err)
	require.NotNil(t, rec)
	require.NoError(t, rec.Shutdown(context.Background()))
}

// Build: Enabled + URL form endpoint -> real OTLP assembly (79/84-87/88 insecure/90/93).
func TestBuild_OTLPURLEndpoint(t *testing.T) {
	rec, err := Build(context.Background(), otelrec.TelemetryConfig{
		Enabled: true, OTLPEndpoint: "http://127.0.0.1:4318", Insecure: true,
	}, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	require.NotNil(t, rec.mp, "enabled with endpoint must construct SDK")
	// No collector; flush failure does not affect assembly semantics; release exporter promptly.
	_ = rec.Shutdown(context.Background())
}

// Build: Enabled + host:port form endpoint -> else branch assembly (88-89).
func TestBuild_OTLPHostPortEndpoint(t *testing.T) {
	rec, err := Build(context.Background(), otelrec.TelemetryConfig{
		Enabled: true, OTLPEndpoint: "127.0.0.1:4318", Insecure: true,
	}, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	require.NotNil(t, rec.mp)
	_ = rec.Shutdown(context.Background())
}

// trimEndpoint: missing path appends defaultPath (230); already has /v1/ stays as-is (232).
func TestTrimEndpoint(t *testing.T) {
	assert.Equal(t, "127.0.0.1:4318/v1/metrics", trimEndpoint("127.0.0.1:4318", "/v1/metrics"))
	assert.Equal(t, "http://h:4318/v1/metrics", trimEndpoint("http://h:4318/", "/v1/metrics"))
	assert.Equal(t, "http://h:4318/custom/v1/metrics",
		trimEndpoint("http://h:4318/custom/v1/metrics/", "/v1/metrics"))
}

// newWithReader: serviceName defaults to croupier-agent and lands in resource attributes (106).
func TestNewWithReader_DefaultsServiceName(t *testing.T) {
	ctx := context.Background()
	reader := sdkmetric.NewManualReader()
	rec, err := newWithReader(ctx, otelrec.TelemetryConfig{}, reader, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	t.Cleanup(func() { _ = rec.Shutdown(ctx) })

	rec.Count(ctx, "evt", 1, nil)
	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(ctx, &rm))
	v, ok := rm.Resource.Set().Value(semconv.ServiceNameKey)
	require.True(t, ok, "service.name resource attribute missing")
	assert.Equal(t, "croupier-agent", v.AsString())
}

// Stop: with an error, lifecycle adds the error attribute (163).
func TestRecorder_StopWithErrorAttr(t *testing.T) {
	ctx := context.Background()
	reader := sdkmetric.NewManualReader()
	rec, err := newWithReader(ctx, otelrec.TelemetryConfig{ServiceName: "s"}, reader, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	t.Cleanup(func() { _ = rec.Shutdown(ctx) })

	rec.Start(ctx, map[string]string{"agent": "a"})
	rec.Stop(ctx, errors.New("boom"))

	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(ctx, &rm))
	lc, ok := findByName(rm, instrumentLifecycle)
	require.True(t, ok)
	lcSum := lc.Data.(metricdata.Sum[int64])
	found := false
	for _, dp := range lcSum.DataPoints {
		if attrKey(dp.Attributes) == "agent=a,error=boom,phase=stop" {
			found = true
		}
	}
	assert.True(t, found, "stop 数据点必须携带 error 属性")
}
