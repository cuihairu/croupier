//go:build no_otel

package telemetry

import (
	"context"
	"log/slog"
)

// otelAssemblyTrimmed indicates whether the current binary has the OTel SDK/exporter assembly trimmed.
// Always true for no_otel builds: contains no assembly code for OTel SDK tracer/meter provider, OTLP
// exporter, or periodic export tasks (todo.md:31, disableable build).
//
// Retained lightweight API/trace-context surface (still present in trimmed builds):
//   - go.opentelemetry.io/otel API (noop tracer/meter, business metric call sites still compile and
//     record to noop, with no export);
//   - W3C TraceContext/Baggage propagator and metadata injection/extraction
//     (InjectContext/ExtractContext/TraceIDFromContext), cross-process trace correlation unaffected;
//   - otelhttp HTTP middleware (API-level instrumentation, degrades to pass-through without SDK);
//   - Analytics bridge (Redis event pipeline, independent of the OTel SDK, self-gated).
const otelAssemblyTrimmed = true

// assembleSDK is unreachable in trimmed builds: NewProvider fails closed first for enabled config.
// Keep a stub with the same signature so the untagged call surface compiles without SDK types.
func assembleSDK(ctx context.Context, config TelemetryConfig, logger *slog.Logger) (shutdowner, shutdowner, error) {
	return nil, nil, nil
}
