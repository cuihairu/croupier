//go:build !no_otel

// Package agentrec implements the real OTel assembly of core/otelrec.Recorder
// (agent observability, OBS-AGENT-001). Only cmd/* agent entrypoints import it
// (agents/* must not import internal/, core/README.md contract); the agent side
// needs only core/otelrec and noop. It builds the OTLP meter provider per switch;
// the no_otel trimmed build is recorder_trim.go (fail-closed).
//
// Metrics (same semconv style as the server):
//   - agent.lifecycle     counter, phase=start|stop (lifecycle)
//   - agent.connected     counter, state=1|0 (connection state events)
//   - agent.events_total  counter, event=<name> (event/throughput counts)
//   - agent.observe_value histogram, event=<name> (observed values, e.g. probe latency)
//
// Error rate is expressed by callers via events_total{event="errors"} (errors/events ratio).
package agentrec

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.24.0"

	"github.com/cuihairu/croupier/core/otelrec"
)

// instrumentNames is a stable naming contract for tests/dashboards.
const (
	instrumentLifecycle = "agent.lifecycle"
	instrumentConnected = "agent.connected"
	instrumentEvents    = "agent.events_total"
	instrumentObserve   = "agent.observe_value"
)

const (
	meterName      = "croupier.agent"
	exportInterval = 30 * time.Second
)

// Recorder is the OTel SDK implementation of otelrec.Recorder; mp==nil is a
// zero-overhead noop (Enabled=false or no collector), methods and Shutdown pass.
type Recorder struct {
	mp   *sdkmetric.MeterProvider
	base []attribute.KeyValue // Agent identity carried by Start, merged into subsequent metrics

	mu        sync.Mutex
	lifecycle metric.Int64Counter
	connected metric.Int64Counter
	events    metric.Int64Counter
	observes  metric.Float64Histogram
	logger    *slog.Logger
}

// Build assembles per the switch: Enabled=false -> zero-overhead noop;
// Enabled=true with empty endpoint -> warn + noop (no default remote export,
// as on server); Enabled=true -> real OTLP recorder. Under no_otel, Enabled=true
// errors (fail-closed, never a silent absence of export).
func Build(ctx context.Context, cfg otelrec.TelemetryConfig, logger *slog.Logger) (*Recorder, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if !cfg.Enabled {
		return &Recorder{logger: logger}, nil
	}
	if strings.TrimSpace(cfg.OTLPEndpoint) == "" {
		logger.Warn("agent telemetry enabled but no otlpEndpoint configured; export disabled",
			"serviceName", cfg.ServiceName)
		return &Recorder{logger: logger}, nil
	}
	return newOTLP(ctx, cfg, logger)
}

// newOTLP builds the real OTLP periodic-export recorder.
func newOTLP(ctx context.Context, cfg otelrec.TelemetryConfig, logger *slog.Logger) (*Recorder, error) {
	opts := []otlpmetrichttp.Option{}
	if strings.Contains(cfg.OTLPEndpoint, "://") {
		opts = append(opts, otlpmetrichttp.WithEndpointURL(trimEndpoint(cfg.OTLPEndpoint, "/v1/metrics")))
	} else {
		opts = append(opts, otlpmetrichttp.WithEndpoint(cfg.OTLPEndpoint), otlpmetrichttp.WithURLPath("/v1/metrics"))
	}
	if cfg.Insecure {
		opts = append(opts, otlpmetrichttp.WithInsecure())
	}
	exp, err := otlpmetrichttp.New(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("agentrec otlp exporter: %w", err)
	}
	return newWithReader(ctx, cfg, sdkmetric.NewPeriodicReader(exp, sdkmetric.WithInterval(exportInterval)), logger)
}

// newWithReader builds a recorder with an injected reader (tests assert via
// ManualReader, production OTLP PeriodicReader). It does not check whether the
// reader carries a resource -- one is attached uniformly at construction.
func newWithReader(ctx context.Context, cfg otelrec.TelemetryConfig, reader sdkmetric.Reader, logger *slog.Logger) (*Recorder, error) {
	serviceName := cfg.ServiceName
	if strings.TrimSpace(serviceName) == "" {
		serviceName = "croupier-agent"
	}
	res, err := resource.New(ctx, resource.WithAttributes(semconv.ServiceNameKey.String(serviceName)))
	if err != nil {
		return nil, fmt.Errorf("agentrec resource: %w", err)
	}

	mp := sdkmetric.NewMeterProvider(
		sdkmetric.WithResource(res),
		sdkmetric.WithReader(reader),
	)
	meter := mp.Meter(meterName)

	lifecycle, err := meter.Int64Counter(instrumentLifecycle, metric.WithDescription("agent lifecycle events"))
	if err != nil {
		return nil, fmt.Errorf("agentrec instrument %s: %w", instrumentLifecycle, err)
	}
	connected, err := meter.Int64Counter(instrumentConnected, metric.WithDescription("agent upstream connection state events"))
	if err != nil {
		return nil, fmt.Errorf("agentrec instrument %s: %w", instrumentConnected, err)
	}
	events, err := meter.Int64Counter(instrumentEvents, metric.WithDescription("agent event throughput counts"))
	if err != nil {
		return nil, fmt.Errorf("agentrec instrument %s: %w", instrumentEvents, err)
	}
	observes, err := meter.Float64Histogram(instrumentObserve, metric.WithDescription("agent observed values"))
	if err != nil {
		return nil, fmt.Errorf("agentrec instrument %s: %w", instrumentObserve, err)
	}

	return &Recorder{mp: mp, logger: logger, lifecycle: lifecycle, connected: connected, events: events, observes: observes}, nil
}

// Shutdown stops periodic export (idempotent; noop passes through).
func (r *Recorder) Shutdown(ctx context.Context) error {
	if r.mp == nil {
		return nil
	}
	return r.mp.Shutdown(ctx)
}

func (r *Recorder) Start(ctx context.Context, attrs map[string]string) {
	r.mu.Lock()
	r.base = toAttributes(attrs)
	r.mu.Unlock()
	if r.mp == nil {
		return
	}
	r.lifecycle.Add(ctx, 1, metric.WithAttributes(r.withBase("phase", "start")...))
}

func (r *Recorder) Stop(ctx context.Context, err error) {
	if r.mp == nil {
		return
	}
	attrs := r.withBase("phase", "stop")
	if err != nil {
		attrs = append(attrs, attribute.String("error", err.Error()))
	}
	r.lifecycle.Add(ctx, 1, metric.WithAttributes(attrs...))
}

func (r *Recorder) Connected(ctx context.Context) {
	if r.mp == nil {
		return
	}
	r.connected.Add(ctx, 1, metric.WithAttributes(r.withBase("state", "1")...))
}

func (r *Recorder) Disconnected(ctx context.Context, err error) {
	if r.mp == nil {
		return
	}
	attrs := r.withBase("state", "0")
	if err != nil {
		attrs = append(attrs, attribute.String("error", err.Error()))
	}
	r.connected.Add(ctx, 1, metric.WithAttributes(attrs...))
	// A disconnect also counts as one error (error-rate numerator); callers may also Count("errors").
	r.events.Add(ctx, 1, metric.WithAttributes(r.withBase("event", "errors")...))
}

func (r *Recorder) Count(ctx context.Context, event string, n int64, attrs map[string]string) {
	if r.mp == nil {
		return
	}
	r.events.Add(ctx, n, metric.WithAttributes(r.withAttrs(event, attrs)...))
}

func (r *Recorder) Observe(ctx context.Context, event string, value float64, attrs map[string]string) {
	if r.mp == nil {
		return
	}
	r.observes.Record(ctx, value, metric.WithAttributes(r.withAttrs(event, attrs)...))
}

// withBase appends a single attr to the Start base.
func (r *Recorder) withBase(key, val string) []attribute.KeyValue {
	r.mu.Lock()
	base := make([]attribute.KeyValue, len(r.base))
	copy(base, r.base)
	r.mu.Unlock()
	return append(base, attribute.String(key, val))
}

// withAttrs merges the Start base + event dimension + caller attrs.
func (r *Recorder) withAttrs(event string, attrs map[string]string) []attribute.KeyValue {
	out := r.withBase("event", event)
	return append(out, toAttributes(attrs)...)
}

func toAttributes(m map[string]string) []attribute.KeyValue {
	out := make([]attribute.KeyValue, 0, len(m))
	for k, v := range m {
		out = append(out, attribute.String(k, v))
	}
	return out
}

// trimEndpoint follows the same rules as server telemetry.trimOTLPEndpoint
// (normalize the path for endpoints with a scheme, append defaultPath otherwise).
func trimEndpoint(endpoint, defaultPath string) string {
	e := strings.TrimRight(endpoint, "/")
	if !strings.Contains(e, "/v1/") {
		return e + defaultPath
	}
	return e
}
