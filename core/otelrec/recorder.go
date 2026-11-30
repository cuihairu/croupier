// Package otelrec defines the common OTel observability surface for agents (todo.md OBS-AGENT-001).
//
// agents/* production code must not import internal/ (core/README.md contract), so
// the recorder surface lives in core: the four agent kinds depend only on the interface
// and the noop default; real OTel wiring is injected by cmd/* entry points via internal/.
//
// Master-switch semantics match the server: telemetry.enabled=false means no exporters /
// periodic jobs and call sites go through NoopRecorder (zero-allocation passthrough);
// enabled=true in a no_otel trimmed build makes cmd fail closed (no silent zero-export).
package otelrec

import "context"

// Recorder is the minimal agent observation surface. Implementations must be
// concurrency-safe; NoopRecorder is the zero-overhead path. Agents call it at key events.
type Recorder interface {
	// Start marks the start of the agent lifecycle (once per process).
	Start(ctx context.Context, attrs map[string]string)
	// Stop marks the end of the agent lifecycle.
	Stop(ctx context.Context, err error)
	// Connected reports successful upstream control-channel registration (reconnect may fire repeatedly).
	Connected(ctx context.Context)
	// Disconnected reports an upstream control-channel disconnect or registration failure.
	Disconnected(ctx context.Context, err error)
	// Count records a generic event count (agent name + event name + dimensions).
	Count(ctx context.Context, event string, n int64, attrs map[string]string)
	// Observe records a generic observed value (e.g. probe latency, throughput count).
	Observe(ctx context.Context, event string, value float64, attrs map[string]string)
}

// NoopRecorder is the zero-overhead implementation when globally disabled or unwired.
type NoopRecorder struct{}

func (NoopRecorder) Start(context.Context, map[string]string)                    {}
func (NoopRecorder) Stop(context.Context, error)                                 {}
func (NoopRecorder) Connected(context.Context)                                   {}
func (NoopRecorder) Disconnected(context.Context, error)                         {}
func (NoopRecorder) Count(context.Context, string, int64, map[string]string)     {}
func (NoopRecorder) Observe(context.Context, string, float64, map[string]string) {}

// Discard returns the shared noop instance (avoiding per-agent allocation).
func Discard() Recorder { return NoopRecorder{} }
