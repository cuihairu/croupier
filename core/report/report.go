// Package report unifies uplink (agent-core K3): serialization and single-send
// envelopes for task events, metrics reports and alert/probe events, plus a periodic
// loop. The core only gathers pack-and-send; callers inject the connection via Conn
// getter (snapshots follow reconnect). Probe uplink (§13.1 asymmetric reporting)
// = ProbeUplink: window/failure details are sent immediately, statistics are drained for the sampler.
package report

import (
	"context"
	"fmt"
	"time"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
	"google.golang.org/protobuf/proto"
)

// Conn is the minimal surface of an uplink connection (single-send messages);
// Connected short-circuits on disconnect (sidecar semantics: report "not connected" rather than passing the transport error).
type Conn interface {
	Connected() bool
	SendTaskEvent(ctx context.Context, body []byte) error
	SendMetricEvent(ctx context.Context, body []byte) error
	SendAlertEvent(ctx context.Context, body []byte) error
}

// ConnGetter returns the current uplink connection (follows automatically after reconnect); returns nil when no connection.
type ConnGetter func() Conn

// Reporter is the unified uplink envelope.
type Reporter struct {
	get ConnGetter
}

// New builds a Reporter.
func New(get ConnGetter) *Reporter { return &Reporter{get: get} }

// SendMetrics serializes MetricsReport and sends it once.
func (r *Reporter) SendMetrics(ctx context.Context, report *opsv1.MetricsReport) error {
	if r == nil || r.get == nil {
		return fmt.Errorf("reporter is nil")
	}
	conn := r.get()
	if conn == nil {
		return fmt.Errorf("upstream client not connected")
	}
	if !conn.Connected() {
		return fmt.Errorf("upstream client not connected")
	}
	if report == nil {
		return fmt.Errorf("metrics report is nil")
	}
	data, err := proto.Marshal(report)
	if err != nil {
		return fmt.Errorf("marshal metrics report: %w", err)
	}
	return conn.SendMetricEvent(ctx, data)
}

// SendTaskEvent serializes TaskEvent and sends it once.
func (r *Reporter) SendTaskEvent(ctx context.Context, event *sdkv1.TaskEvent) error {
	if r == nil || r.get == nil {
		return fmt.Errorf("reporter is nil")
	}
	conn := r.get()
	if conn == nil {
		return fmt.Errorf("upstream client not connected")
	}
	if !conn.Connected() {
		return fmt.Errorf("upstream client not connected")
	}
	if event == nil {
		return fmt.Errorf("task event is nil")
	}
	data, err := proto.Marshal(event)
	if err != nil {
		return fmt.Errorf("marshal task event: %w", err)
	}
	return conn.SendTaskEvent(ctx, data)
}

// SendAlertEvent serializes AlertEvent (probe/alert event stream) and sends it once.
func (r *Reporter) SendAlertEvent(ctx context.Context, event *opsv1.AlertEvent) error {
	if r == nil || r.get == nil {
		return fmt.Errorf("reporter is nil")
	}
	conn := r.get()
	if conn == nil {
		return fmt.Errorf("upstream client not connected")
	}
	if !conn.Connected() {
		return fmt.Errorf("upstream client not connected")
	}
	if event == nil {
		return fmt.Errorf("alert event is nil")
	}
	data, err := proto.Marshal(event)
	if err != nil {
		return fmt.Errorf("marshal alert event: %w", err)
	}
	return conn.SendAlertEvent(ctx, data)
}

// RunLoop is the periodic uplink loop: runs fn once at startup, then on interval,
// exits on ctx cancellation; single failures are left to fn to swallow, the loop never stops.
func RunLoop(ctx context.Context, interval time.Duration, fn func(ctx context.Context) error) {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	_ = fn(ctx)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = fn(ctx)
		}
	}
}
