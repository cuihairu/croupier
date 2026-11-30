package report

// Extra tests for report.go / probe_uplink.go: the disconnected (Connected=false) and
// no-connection (getter returns nil) arms of SendMetrics / SendTaskEvent / SendAlertEvent,
// the Marshal failure arm (invalid UTF-8 injected into a proto3 string field triggers a
// proto.Marshal error), RunLoop's interval<=0 default; and the pack-failure nil-return arms
// of marshalWindow / marshalDetail.
//
// No honest skips: all arms are reachable (Marshal failure via invalid UTF-8 injection;
// pack-failure arms via direct in-package calls).

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/core/healthprobe"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	sdkv1 "github.com/cuihairu/croupier/pkg/pb/croupier/sdk/v1"
)

func TestSendDisconnectedAndMarshalFailureArms(t *testing.T) {
	ctx := context.Background()

	// disconnected: Connected=false -> short-circuit with "not connected"
	conn := &fakeConn{connected: false}
	r := New(func() Conn { return conn })
	require.ErrorContains(t, r.SendMetrics(ctx, &opsv1.MetricsReport{}), "not connected")
	require.ErrorContains(t, r.SendTaskEvent(ctx, &sdkv1.TaskEvent{}), "not connected")
	require.ErrorContains(t, r.SendAlertEvent(ctx, &opsv1.AlertEvent{}), "not connected")

	// no connection: getter returns nil
	none := New(func() Conn { return nil })
	require.ErrorContains(t, none.SendTaskEvent(ctx, &sdkv1.TaskEvent{}), "not connected")
	require.ErrorContains(t, none.SendAlertEvent(ctx, &opsv1.AlertEvent{}), "not connected")

	// Marshal failure: invalid UTF-8 in a string field
	good := &fakeConn{connected: true}
	rm := New(func() Conn { return good })
	require.ErrorContains(t, rm.SendMetrics(ctx, &opsv1.MetricsReport{AgentId: "\xff"}),
		"marshal metrics report")
	require.ErrorContains(t, rm.SendTaskEvent(ctx, &sdkv1.TaskEvent{TaskId: "\xff"}),
		"marshal task event")
	require.ErrorContains(t, rm.SendAlertEvent(ctx, &opsv1.AlertEvent{AgentId: "\xff"}),
		"marshal alert event")
}

func TestRunLoopDefaultInterval(t *testing.T) {
	// interval<=0 -> default 30s: only the one fn executed at startup within the test window, no tick
	calls := 0
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(60*time.Millisecond, cancel)
	RunLoop(ctx, 0, func(context.Context) error {
		calls++
		return nil
	})
	require.Equal(t, 1, calls)
}

func TestMarshalUplinkFailureArms(t *testing.T) {
	// invalid UTF-8 in cfg.AgentID -> proto.Marshal fails -> pack returns nil
	u := NewProbeUplink(ProbeUplinkConfig{AgentID: "\xff"}, nil)
	require.Nil(t, u.marshalWindow(healthprobe.WindowEvent{Window: healthprobe.Window{Target: "t"}}))
	require.Nil(t, u.marshalDetail(healthprobe.Result{Err: "boom"}))
}
