//go:build !no_otel

package telemetry

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
)

// --- provider_sdk_default.go seam injection: unreachable error branches (default build only) ---

// resource.New has no failing input with WithAttributes alone, so the error branch must
// be injected; the same failure also covers NewGameTelemetryService's provider wrapping.
func TestNewProvider_ResourceErrorSeam(t *testing.T) {
	orig := resourceNew
	resourceNew = func(ctx context.Context, opts ...resource.Option) (*resource.Resource, error) {
		return nil, errors.New("injected resource failure")
	}
	t.Cleanup(func() { resourceNew = orig })

	cfg := TelemetryConfig{Enabled: true, ServiceName: "svc"}
	_, err := NewProvider(context.Background(), cfg, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to create resource")
	assert.Contains(t, err.Error(), "injected resource failure")

	_, err = NewGameTelemetryService(cfg, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to create telemetry provider")
}

// otlptracehttp.New cannot fail with this package's option combination (no
// WithTLSClientConfig), so initTracing's error branch must be injected.
func TestNewProvider_TraceExporterErrorSeam(t *testing.T) {
	orig := newTraceExpor
	newTraceExpor = func(ctx context.Context, opts ...otlptracehttp.Option) (*otlptrace.Exporter, error) {
		return nil, errors.New("injected trace exporter failure")
	}
	t.Cleanup(func() { newTraceExpor = orig })

	cfg := TelemetryConfig{Enabled: true, ServiceName: "svc", EnableTracing: true, CollectorURL: "localhost:4318"}
	_, err := NewProvider(context.Background(), cfg, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to init tracing")
	assert.Contains(t, err.Error(), "injected trace exporter failure")
}

// otlpmetrichttp.New likewise cannot fail; initMetrics error branch must be injected.
func TestNewProvider_MetricExporterErrorSeam(t *testing.T) {
	orig := newMetricExpor
	newMetricExpor = func(ctx context.Context, opts ...otlpmetrichttp.Option) (*otlpmetrichttp.Exporter, error) {
		return nil, errors.New("injected metric exporter failure")
	}
	t.Cleanup(func() { newMetricExpor = orig })

	cfg := TelemetryConfig{Enabled: true, ServiceName: "svc", EnableMetrics: true, CollectorURL: "localhost:4318"}
	_, err := NewProvider(context.Background(), cfg, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to init metrics")
	assert.Contains(t, err.Error(), "injected metric exporter failure")
}

// --- master/sub switch assembly behavior (default build, proven by hook counts) ---

// exporterCallCount uses injection seams to count exporter constructions, wrapping the
// real constructors so the counting tests follow the same production assembly path.
type exporterCallCount struct {
	traceCalls  int
	metricCalls int
	origTrace   func(ctx context.Context, opts ...otlptracehttp.Option) (*otlptrace.Exporter, error)
	origMetric  func(ctx context.Context, opts ...otlpmetrichttp.Option) (*otlpmetrichttp.Exporter, error)
}

func newExporterCallCount(t *testing.T) *exporterCallCount {
	t.Helper()
	c := &exporterCallCount{origTrace: newTraceExpor, origMetric: newMetricExpor}
	newTraceExpor = func(ctx context.Context, opts ...otlptracehttp.Option) (*otlptrace.Exporter, error) {
		c.traceCalls++
		return c.origTrace(ctx, opts...)
	}
	newMetricExpor = func(ctx context.Context, opts ...otlpmetrichttp.Option) (*otlpmetrichttp.Exporter, error) {
		c.metricCalls++
		return c.origMetric(ctx, opts...)
	}
	t.Cleanup(func() { newTraceExpor = c.origTrace; newMetricExpor = c.origMetric })
	return c
}

// With master on, sub switches act independently: tracing only -> trace exporter
// only; metrics only -> metric exporter; both -> both; all off -> zero exporters.
func TestNewProvider_MasterOnSubSwitchesIndependent(t *testing.T) {
	requireFullAssembly(t)
	base := TelemetryConfig{ServiceName: "svc", CollectorURL: "http://" + newOTLPStub(t)}

	c := newExporterCallCount(t)
	p, err := NewProvider(context.Background(), TelemetryConfig{ServiceName: base.ServiceName, CollectorURL: base.CollectorURL, Enabled: true}, nil)
	require.NoError(t, err)
	require.NoError(t, p.Shutdown(context.Background()))
	assert.Equal(t, 0, c.traceCalls, "no sub-switch on must construct no exporter")
	assert.Equal(t, 0, c.metricCalls)

	p, err = NewProvider(context.Background(), TelemetryConfig{ServiceName: base.ServiceName, CollectorURL: base.CollectorURL, Enabled: true, EnableTracing: true}, nil)
	require.NoError(t, err)
	assert.NotNil(t, p.TracerProvider, "tracing sub-switch on must assemble tracer provider")
	assert.Nil(t, p.MeterProvider, "metrics sub-switch off must leave meter provider nil")
	require.NoError(t, p.Shutdown(context.Background()))
	assert.Equal(t, 1, c.traceCalls, "tracing sub-switch on must construct exactly one trace exporter")
	assert.Equal(t, 0, c.metricCalls)

	p, err = NewProvider(context.Background(), TelemetryConfig{ServiceName: base.ServiceName, CollectorURL: base.CollectorURL, Enabled: true, EnableMetrics: true}, nil)
	require.NoError(t, err)
	assert.Nil(t, p.TracerProvider, "tracing sub-switch off must leave tracer provider nil")
	assert.NotNil(t, p.MeterProvider, "metrics sub-switch on must assemble meter provider")
	require.NoError(t, p.Shutdown(context.Background()))
	assert.Equal(t, 1, c.traceCalls)
	assert.Equal(t, 1, c.metricCalls, "metrics sub-switch on must construct exactly one metric exporter")
}

// No collector configured must not export to any default remote (todo.md:31):
// master on + all sub switches on + empty CollectorURL -> no exporter or periodic export task; lightweight path unchanged.
func TestNewProvider_MasterOnNoCollectorNeverExports(t *testing.T) {
	requireFullAssembly(t)
	c := newExporterCallCount(t)

	cfg := TelemetryConfig{Enabled: true, ServiceName: "svc", EnableTracing: true, EnableMetrics: true, CollectorURL: ""}
	p, err := NewProvider(context.Background(), cfg, nil)
	require.NoError(t, err)
	require.NotNil(t, p)
	assert.Nil(t, p.TracerProvider, "no collector configured must not assemble tracer provider")
	assert.Nil(t, p.MeterProvider, "no collector configured must not assemble meter provider")
	assert.Equal(t, 0, c.traceCalls, "no collector configured must construct no trace exporter")
	assert.Equal(t, 0, c.metricCalls, "no collector configured must construct no metric exporter")
	require.NoError(t, p.Shutdown(context.Background()))
}

// Default integration behavior (todo.md:31): default build (no no_otel tag) always includes full assembly.
func TestDefaultBuildIncludesFullOTelAssembly(t *testing.T) {
	requireFullAssembly(t)
	assert.False(t, otelAssemblyTrimmed, "default build must include the OTel SDK/exporter assembly")

	c := newExporterCallCount(t)
	cfg := TelemetryConfig{Enabled: true, ServiceName: "svc", CollectorURL: "http://" + newOTLPStub(t), EnableTracing: true, EnableMetrics: true}
	p, err := NewProvider(context.Background(), cfg, nil)
	require.NoError(t, err)
	assert.NotNil(t, p.TracerProvider)
	assert.NotNil(t, p.MeterProvider)
	assert.Equal(t, 1, c.traceCalls)
	assert.Equal(t, 1, c.metricCalls)
	require.NoError(t, p.Shutdown(context.Background()))
}
