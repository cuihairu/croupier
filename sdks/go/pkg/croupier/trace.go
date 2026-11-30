package croupier

import (
	"context"
	"strings"
)

// OTel trace propagation (phase 1, dependency-free): the platform carries the
// W3C traceparent plus a redundant plaintext trace_id in invoke metadata
// (see docs/architecture/sdk-otel-propagation.md). The SDK's only job is to
// extract these values into the handler context — game owners use them for
// log correlation or wire in their own OTel setup (the SDK ships no exporter
// or automatic instrumentation).

// Conventional metadata keys (consistent with the platform's telemetry.InjectContext).
const (
	MetadataTraceparent = "traceparent"
	MetadataTraceID     = "traceId"
)

type traceContextKey struct{}

type traceContext struct {
	traceparent string
	traceID     string
}

// WithTraceMetadata writes the trace fields from invoke metadata into ctx (returns ctx unchanged when absent).
func WithTraceMetadata(ctx context.Context, meta map[string]string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	tp := strings.TrimSpace(meta[MetadataTraceparent])
	tid := strings.TrimSpace(meta[MetadataTraceID])
	if tp == "" && tid == "" {
		return ctx
	}
	return context.WithValue(ctx, traceContextKey{}, traceContext{traceparent: tp, traceID: tid})
}

// TraceParentFromContext returns the current request's W3C traceparent (empty string when absent).
func TraceParentFromContext(ctx context.Context) string {
	if tc, ok := ctx.Value(traceContextKey{}).(traceContext); ok {
		return tc.traceparent
	}
	return ""
}

// TraceIDFromContext returns the current request's plaintext trace_id (empty string when absent).
// It can be embedded directly into game logs/error messages to query the full trace in Jaeger/Grafana.
func TraceIDFromContext(ctx context.Context) string {
	if tc, ok := ctx.Value(traceContextKey{}).(traceContext); ok {
		return tc.traceID
	}
	return ""
}
