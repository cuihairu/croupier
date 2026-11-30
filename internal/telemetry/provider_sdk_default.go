//go:build !no_otel

package telemetry

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	"go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.24.0"
)

// otelAssemblyTrimmed reports whether this binary trimmed OTel SDK/exporter assembly
// (no_otel build tag). Default builds (!no_otel, enabled by default per todo.md:31) always set this to
// false, so full assembly is available.
const otelAssemblyTrimmed = false

// Injectable seams: the error branches of OTel SDK resource.New (no failing input
// when only WithAttributes is used) and OTLP HTTP exporter construction (this package never
// combines WithTLSClientConfig, making errInsecureEndpointWithTLS unreachable) can only be triggered via test injection.
var (
	resourceNew    = resource.New
	newTraceExpor  = otlptracehttp.New
	newMetricExpor = otlpmetrichttp.New
)

// assembleSDK assembles the OTel SDK tracer/meter providers and registers them globally. It is called only
// when the master switch is on and the build is not trimmed; if a sub-switch is on but no collector is configured,
// that signal's exporter and periodic export task are skipped (do not export to a default remote when no collector is configured,
// todo.md:31), and warn the operator that the signal is not actually exported.
func assembleSDK(ctx context.Context, config TelemetryConfig, logger *slog.Logger) (shutdowner, shutdowner, error) {
	res, err := newSDKResource(ctx, config)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create resource: %w", err)
	}

	var tracerProvider shutdowner
	if config.EnableTracing {
		if strings.TrimSpace(config.CollectorURL) == "" {
			warnCollectorMissing(logger, "tracing")
		} else {
			tp, err := initTracing(ctx, res, config)
			if err != nil {
				return nil, nil, fmt.Errorf("failed to init tracing: %w", err)
			}
			otel.SetTracerProvider(tp)
			tracerProvider = tp
		}
	}

	var meterProvider shutdowner
	if config.EnableMetrics {
		if strings.TrimSpace(config.CollectorURL) == "" {
			warnCollectorMissing(logger, "metrics")
		} else {
			mp, err := initMetrics(ctx, res, config)
			if err != nil {
				return nil, nil, fmt.Errorf("failed to init metrics: %w", err)
			}
			otel.SetMeterProvider(mp)
			meterProvider = mp
		}
	}

	return tracerProvider, meterProvider, nil
}

func warnCollectorMissing(logger *slog.Logger, signal string) {
	msg := "telemetry signal enabled but no collector endpoint configured; export disabled " +
		"(set telemetry.collector_url / OTEL_EXPORTER_OTLP_ENDPOINT to export)"
	if logger != nil {
		logger.Warn(msg, "signal", signal)
		return
	}
	slog.Warn(msg, "signal", signal)
}

// newSDKResource creates the resource identity
func newSDKResource(ctx context.Context, config TelemetryConfig) (*resource.Resource, error) {
	return resourceNew(ctx,
		resource.WithAttributes(
			semconv.ServiceNameKey.String(config.ServiceName),
			semconv.ServiceVersionKey.String(config.ServiceVersion),
			semconv.DeploymentEnvironmentKey.String(config.Environment),
			GameIDKey.String(config.GameID),
		),
	)
}

// initTracing initializes tracing
func initTracing(ctx context.Context, res *resource.Resource, config TelemetryConfig) (*trace.TracerProvider, error) {
	// Build OTLP HTTP exporter options
	opts := []otlptracehttp.Option{}
	if strings.Contains(config.CollectorURL, "://") {
		opts = append(opts, otlptracehttp.WithEndpointURL(trimOTLPEndpoint(config.CollectorURL, "/v1/traces")))
	} else {
		opts = append(opts,
			otlptracehttp.WithEndpoint(config.CollectorURL),
			otlptracehttp.WithURLPath("/v1/traces"),
		)
	}

	// Decide whether to use TLS based on the config
	if config.UseTLS {
		// Production uses HTTPS (HTTPS is the default without WithInsecure)
		// No extra options are needed because otlptracehttp is secure by default
	} else {
		// Development uses HTTP
		opts = append(opts, otlptracehttp.WithInsecure())
	}

	traceExporter, err := newTraceExpor(ctx, opts...)
	if err != nil {
		return nil, err
	}

	// Create the TracerProvider
	tp := trace.NewTracerProvider(
		trace.WithResource(res),
		trace.WithBatcher(traceExporter,
			trace.WithBatchTimeout(time.Second*5),
			trace.WithMaxExportBatchSize(512),
		),
		trace.WithSampler(trace.TraceIDRatioBased(config.SamplingRatio)),
	)

	return tp, nil
}

// initMetrics initializes metric collection
func initMetrics(ctx context.Context, res *resource.Resource, config TelemetryConfig) (*metric.MeterProvider, error) {
	// Build OTLP HTTP exporter options
	opts := []otlpmetrichttp.Option{}
	if strings.Contains(config.CollectorURL, "://") {
		opts = append(opts, otlpmetrichttp.WithEndpointURL(trimOTLPEndpoint(config.CollectorURL, "/v1/metrics")))
	} else {
		opts = append(opts,
			otlpmetrichttp.WithEndpoint(config.CollectorURL),
			otlpmetrichttp.WithURLPath("/v1/metrics"),
		)
	}

	// Decide whether to use TLS based on the config
	if config.UseTLS {
		// Production uses HTTPS (secure by default)
	} else {
		// Development uses HTTP
		opts = append(opts, otlpmetrichttp.WithInsecure())
	}

	metricExporter, err := newMetricExpor(ctx, opts...)
	if err != nil {
		return nil, err
	}

	// Create the MeterProvider
	mp := metric.NewMeterProvider(
		metric.WithResource(res),
		metric.WithReader(metric.NewPeriodicReader(
			metricExporter,
			metric.WithInterval(time.Second*30), // Push metrics every 30 seconds
		)),
	)

	return mp, nil
}
