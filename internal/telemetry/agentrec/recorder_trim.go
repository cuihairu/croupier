//go:build no_otel

package agentrec

import (
	"context"
	"errors"
	"log/slog"

	"github.com/cuihairu/croupier/core/otelrec"
)

// Recorder placeholder for the no_otel trimmed build (satisfies otelrec.Recorder, no SDK).
// Zero overhead when Enabled=false; Build fails closed when Enabled=true (no silent missing
// export, same semantics as the server's provider_sdk_trim.go).
type Recorder struct{}

// Build in a trimmed build: Enabled=true -> fail-closed; otherwise return a noop recorder.
func Build(ctx context.Context, cfg otelrec.TelemetryConfig, logger *slog.Logger) (*Recorder, error) {
	_ = ctx
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.Enabled {
		return nil, errors.New("agent telemetry enabled but binary built with no_otel (trimmed); rebuild without no_otel to export")
	}
	return &Recorder{}, nil
}

// Shutdown in a trimmed build has no export, pass-through.
func (r *Recorder) Shutdown(context.Context) error { return nil }

func (r *Recorder) Start(context.Context, map[string]string)                    {}
func (r *Recorder) Stop(context.Context, error)                                 {}
func (r *Recorder) Connected(context.Context)                                   {}
func (r *Recorder) Disconnected(context.Context, error)                         {}
func (r *Recorder) Count(context.Context, string, int64, map[string]string)     {}
func (r *Recorder) Observe(context.Context, string, float64, map[string]string) {}
