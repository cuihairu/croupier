package server

// Server-local probe event inbound seam (R3 server-side kernel assembly): same
// path as agent uplink -- diagnostic ring evidence + window -> Alert lifecycle
// (viewpoint = server, alertID derived from probe:server:<target>).

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
)

// serverWindowEvent: window event from the server viewpoint (empty agentID takes the fallback).
func serverWindowEvent(target, kind string) *opsv1.AlertEvent {
	return &opsv1.AlertEvent{
		Kind:    "probe.window",
		AgentId: "",
		Window: &opsv1.ProbeWindow{
			Target:        target,
			Semantics:     "readiness",
			WindowKind:    kind,
			StartTsUnixMs: 1000,
			LastReason:    "dial refused",
		},
	}
}

// Empty-payload agentID falls back to server; window open -> firing, alertID=probe:server:<target>;
// diagnostic ring keeps evidence (same view as detail queries).
func TestHandleServerProbeEvent_WindowLifecycle(t *testing.T) {
	svc, alertModel := newProbeLifecycleTestService(t)

	svc.HandleServerProbeEvent(context.Background(), serverWindowEvent("billing-api", "unavailable"))

	row, err := alertModel.FindByAlertID(context.Background(), probeAlertID(ServerProbeAgentID, "billing-api"))
	require.NoError(t, err)
	require.NotNil(t, row)
	assert.Equal(t, "firing", row.Status)

	// Diagnostic ring evidence: recent events queryable from the server viewpoint.
	recents := svc.ProbeEventSink().recent(ServerProbeAgentID, 0)
	require.Len(t, recents, 1)
	assert.Equal(t, "billing-api", recents[0].GetWindow().GetTarget())

	// Window close -> resolved (same row transition).
	svc.HandleServerProbeEvent(context.Background(), serverWindowEvent("billing-api", "recovered"))
	row, err = alertModel.FindByAlertID(context.Background(), probeAlertID(ServerProbeAgentID, "billing-api"))
	require.NoError(t, err)
	assert.Equal(t, "resolved", row.Status)
}

// When lifecycle is not assembled (no SetProbeLifecycleModel), only diagnostic ring evidence is kept; no panic.
func TestHandleServerProbeEvent_LifecycleAbsentKeepsSinkOnly(t *testing.T) {
	svc := NewControlService(nil, nil)
	svc.SetLogger(nil)

	svc.HandleServerProbeEvent(context.Background(), serverWindowEvent("lonely-api", "unavailable"))

	assert.Len(t, svc.ProbeEventSink().recent(ServerProbeAgentID, 0), 1)
}

// nil event and nil receiver are safe.
func TestHandleServerProbeEvent_NilSafe(t *testing.T) {
	svc, _ := newProbeLifecycleTestService(t)
	svc.HandleServerProbeEvent(context.Background(), nil)

	var nilSvc *ControlService
	nilSvc.HandleServerProbeEvent(context.Background(), serverWindowEvent("x", "unavailable"))
}

// Viewpoints coexist: server and agent probing the same target do not serialize (alertID isolation, §4.3).
func TestHandleServerProbeEvent_ViewpointsCoexist(t *testing.T) {
	svc, alertModel := newProbeLifecycleTestService(t)

	agentEv := probeWindowEvent("billing-api", "unavailable", 1000, 0, 0)
	agentEv.AgentId = "agent-77"
	if _, err := svc.handleProbeEvent(context.Background(), marshalAlertEvent(t, agentEv)); err != nil {
		t.Fatalf("agent event: %v", err)
	}
	svc.HandleServerProbeEvent(context.Background(), serverWindowEvent("billing-api", "unavailable"))

	for _, id := range []string{"probe:agent-77:billing-api", "probe:server:billing-api"} {
		row, err := alertModel.FindByAlertID(context.Background(), id)
		require.NoError(t, err, id)
		require.NotNil(t, row, id)
		assert.Equal(t, "firing", row.Status, id)
	}
}
