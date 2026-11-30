package svc

// Server-local probe wiring tests: empty sections are not wired, duplicate names are rejected,
// window/detail events reach the inbound callback via the upstream bridge (viewpoint = server), and on-demand diagnostics share the state machine with periodic probing.

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/core/healthprobe"
	"github.com/cuihairu/croupier/core/report"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
)

func serverProbeTargets() []healthprobe.TargetConfig {
	return []healthprobe.TargetConfig{
		{Name: "server-db", Category: healthprobe.TargetCategoryGame, Type: healthprobe.TargetTypeTCP, Address: "127.0.0.1:1",
			FailThreshold: 1, Interval: 20 * time.Second},
		{Name: "platform-api", Category: healthprobe.TargetCategoryThirdParty, Type: healthprobe.TargetTypeTCP, Address: "127.0.0.1:1",
			FailThreshold: 1, Interval: 25 * time.Second},
	}
}

// eventRecorder collects events from the inbound callback (concurrency-safe).
type eventRecorder struct {
	mu     sync.Mutex
	events []*opsv1.AlertEvent
}

func TestServerProbeManager_RejectsInvalidTargetCategory(t *testing.T) {
	m, err := NewServerProbeManager([]healthprobe.TargetConfig{
		{Name: "bad", Type: healthprobe.TargetTypeTCP, Address: "127.0.0.1:1"},
	}, nil, 0, nil)
	assert.Error(t, err)
	assert.Nil(t, m)
}

func (r *eventRecorder) send(_ context.Context, ev *opsv1.AlertEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, ev)
}

func (r *eventRecorder) kinds() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.events))
	for _, ev := range r.events {
		out = append(out, ev.GetKind())
	}
	return out
}

// Empty target set is not wired: nil return, and ServiceContext reports "probe surface not configured" based on it.
func TestServerProbeManager_EmptyTargetsNil(t *testing.T) {
	m, err := NewServerProbeManager(nil, nil, 0, nil)
	require.NoError(t, err)
	assert.Nil(t, m)
	_, ok := m.ProbeOnceByName("any")
	assert.False(t, ok, "nil manager must not panic")
}

// Duplicate target names reject the whole set (same rule as the agent: duplicates let window events bleed across targets).
func TestServerProbeManager_DuplicateTargetRejected(t *testing.T) {
	m, err := NewServerProbeManager([]healthprobe.TargetConfig{
		{Name: "dup", Category: healthprobe.TargetCategoryGame, Type: healthprobe.TargetTypeTCP, Address: "127.0.0.1:1"},
		{Name: "dup", Category: healthprobe.TargetCategoryGame, Type: healthprobe.TargetTypeTCP, Address: "127.0.0.1:1"},
	}, nil, 0, nil)
	require.Error(t, err)
	assert.Nil(t, m)
}

// A single failed probe (failThreshold=1) produces probe.window (window opens) and probe.detail
// (failure detail immediately); the event viewpoint = server, target and semantics travel with the packet.
func TestServerProbeManager_WindowAndDetailEventsRouted(t *testing.T) {
	rec := &eventRecorder{}
	m, err := NewServerProbeManager(serverProbeTargets()[:1], rec.send, 0, nil)
	require.NoError(t, err)
	require.NotNil(t, m)

	res, ok := m.ProbeOnceByName("server-db")
	require.True(t, ok)
	assert.False(t, res.OK, "dead tcp target must fail")
	assert.True(t, res.WindowOpen, "failThreshold=1: first failure opens window")

	kinds := rec.kinds()
	assert.Contains(t, kinds, report.ProbeKindWindow)
	assert.Contains(t, kinds, report.ProbeKindDetail)

	rec.mu.Lock()
	var win *opsv1.AlertEvent
	for _, ev := range rec.events {
		if ev.GetKind() == report.ProbeKindWindow {
			win = ev
		}
	}
	rec.mu.Unlock()
	require.NotNil(t, win)
	assert.Equal(t, report.ServerProbeAgentID, win.GetAgentId(), "server viewpoint stamp")
	assert.Equal(t, "server-db", win.GetWindow().GetTarget())
	assert.Equal(t, "unavailable", win.GetWindow().GetWindowKind())
	assert.Equal(t, "readiness", win.GetWindow().GetSemantics(), "default semantics")
	assert.Equal(t, healthprobe.TargetCategoryGame, win.GetWindow().GetTargetCategory())
	assert.Equal(t, healthprobe.TargetCategoryGame, win.GetTargetCategory())
}

// Unknown target: ok=false; the target list order matches the config declaration order.
func TestServerProbeManager_ProbeOnceByNameUnknown(t *testing.T) {
	rec := &eventRecorder{}
	m, err := NewServerProbeManager(serverProbeTargets(), rec.send, 0, nil)
	require.NoError(t, err)

	_, ok := m.ProbeOnceByName("no-such-target")
	assert.False(t, ok, "unknown target reported by ok=false")
	assert.Equal(t, []string{"server-db", "platform-api"}, m.Targets())
}

// Start is safe on a nil receiver.
func TestServerProbeManager_StartNilSafe(t *testing.T) {
	var m *ServerProbeManager
	m.Start(context.Background())
}

// Statuses exposes the configuration-time static annotation surface (type/adapter name/protocol expectation declarations, §5.5.3):
// it reads the current state without injecting new facts; the declaration bit is carried per target from the config.
func TestServerProbeManager_StatusesCarryProtocolAnnotations(t *testing.T) {
	targets := serverProbeTargets()
	targets[0].ProtocolExpected = true
	m, err := NewServerProbeManager(targets, nil, 0, nil)
	require.NoError(t, err)

	byName := map[string]ServerProbeStatus{}
	for _, st := range m.Statuses() {
		byName[st.Target] = st
	}
	db := byName["server-db"]
	assert.Equal(t, "tcp", db.ProbeType)
	assert.Equal(t, healthprobe.TargetCategoryGame, db.Category)
	assert.True(t, db.ProtocolExpected, "声明位随 Statuses 带出")
	assert.Empty(t, db.Protocol, "tcp 目标无适配器名")

	api := byName["platform-api"]
	assert.False(t, api.ProtocolExpected, "未声明的目标不带该位")
}
