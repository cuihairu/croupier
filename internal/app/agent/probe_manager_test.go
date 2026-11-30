package agent

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/cuihairu/croupier/core/healthprobe"
	"github.com/cuihairu/croupier/core/report"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
)

// recordingSend collects uplink AlertEvent payloads (concurrency-safe).
type recordingSend struct {
	mu  sync.Mutex
	buf [][]byte
}

func (r *recordingSend) send(_ context.Context, body []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.buf = append(r.buf, append([]byte(nil), body...))
	return nil
}

func (r *recordingSend) events(t *testing.T) []*opsv1.AlertEvent {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*opsv1.AlertEvent, 0, len(r.buf))
	for _, b := range r.buf {
		ev := &opsv1.AlertEvent{}
		require.NoError(t, proto.Unmarshal(b, ev))
		out = append(out, ev)
	}
	return out
}

// deadTCPTarget points to a closed port (RFC capture section: definite refusal/timeout), ensuring the tcp Checker fails.
const deadTCPTarget = "127.0.0.1:1"

func tcpTargets() []healthprobe.TargetConfig {
	return []healthprobe.TargetConfig{
		{Name: "down-a", Category: healthprobe.TargetCategoryGame, Type: healthprobe.TargetTypeTCP, Address: deadTCPTarget, FailThreshold: 1},
		{Name: "down-b", Category: healthprobe.TargetCategoryThirdParty, Type: healthprobe.TargetTypeTCP, Address: deadTCPTarget, FailThreshold: 1},
	}
}

func targetOf(ev *opsv1.AlertEvent) string {
	if ev.Window != nil {
		return ev.Window.Target
	}
	return ev.Detail.Target
}

func TestProbeManagerRejectsInvalidConfigs(t *testing.T) {
	// An "empty set" has been valid since R4 (empty static set + dynamically adjustable probe surface, see
	// TestNewProbeManagerEmptyStaticSetIsDynamicOnly); it is no longer part of the rejection surface.
	cases := map[string][]healthprobe.TargetConfig{
		"duplicate name": {
			{Name: "dup", Category: healthprobe.TargetCategoryGame, Type: healthprobe.TargetTypeTCP, Address: deadTCPTarget},
			{Name: "dup", Category: healthprobe.TargetCategoryGame, Type: healthprobe.TargetTypeTCP, Address: deadTCPTarget},
		},
		"unknown type":     {{Name: "x", Category: healthprobe.TargetCategoryGame, Type: "carrier-pigeon"}},
		"missing category": {{Name: "x", Type: healthprobe.TargetTypeTCP, Address: deadTCPTarget}},
		"unknown category": {{Name: "x", Category: "external", Type: healthprobe.TargetTypeTCP, Address: deadTCPTarget}},
		"missing address":  {{Name: "x", Category: healthprobe.TargetCategoryGame, Type: healthprobe.TargetTypeTCP}},
	}
	for name, cfgs := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := NewProbeManager(cfgs, ProbeManagerOptions{AgentID: "agent-1"})
			assert.Error(t, err)
		})
	}
}

func TestProbeManagerUplinksPerTarget(t *testing.T) {
	s := &recordingSend{}
	pm, err := NewProbeManager(tcpTargets(), ProbeManagerOptions{
		AgentID: "agent-1",
		GameID:  "demo",
		Env:     "prod",
		Send:    s.send,
	})
	require.NoError(t, err)
	require.Len(t, pm.Probes(), 2)

	pm.ProbeManagerOnce(context.Background())

	evs := s.events(t)
	require.NotEmpty(t, evs)

	windows := map[string]int{}
	details := map[string]int{}
	for _, ev := range evs {
		assert.Equal(t, "agent-1", ev.AgentId)
		assert.Equal(t, "demo", ev.GameId)
		assert.Equal(t, "prod", ev.Env)
		if targetOf(ev) == "down-a" {
			assert.Equal(t, healthprobe.TargetCategoryGame, ev.TargetCategory)
		}
		if targetOf(ev) == "down-b" {
			assert.Equal(t, healthprobe.TargetCategoryThirdParty, ev.TargetCategory)
		}
		switch ev.Kind {
		case report.ProbeKindWindow:
			windows[ev.Window.Target]++
		case report.ProbeKindDetail:
			details[ev.Detail.Target]++
			assert.NotEmpty(t, ev.Detail.Err, "failure detail must carry the reason, never a bare bool")
		default:
			t.Fatalf("unexpected kind %q", ev.Kind)
		}
	}
	// Each target opens its own window -> one probe.window each, with no cross-talk.
	assert.Equal(t, 1, windows["down-a"])
	assert.Equal(t, 1, windows["down-b"])
	// Failure details and window events are both uplinked immediately (asymmetric uplink: failures do not wait for the batched window).
	assert.GreaterOrEqual(t, details["down-a"], 1)
	assert.GreaterOrEqual(t, details["down-b"], 1)

	// The window consumer only uplinks: no recovery/restart side effects -- here we assert that the window count
	// matches the probe count one-to-one (one extra means a side-effect path).
	assert.Len(t, pm.currentWindow(), 2)
}

func TestProbeManagerDrainStats(t *testing.T) {
	s := &recordingSend{}
	pm, err := NewProbeManager(tcpTargets(), ProbeManagerOptions{
		AgentID: "agent-1",
		GameID:  "demo",
		Send:    s.send,
	})
	require.NoError(t, err)

	assert.Empty(t, pm.DrainProbeStats(), "no probe yet → no stats row")

	pm.ProbeManagerOnce(context.Background())
	stats := pm.DrainProbeStats()
	require.Len(t, stats, 2, "one row per target")
	byTarget := map[string]*opsv1.ProbeStats{}
	for _, st := range stats {
		byTarget[st.Target] = st
	}
	require.Contains(t, byTarget, "down-a")
	assert.EqualValues(t, 1, byTarget["down-a"].Checked)
	assert.EqualValues(t, 1, byTarget["down-a"].Failed)
	assert.Equal(t, 0.0, byTarget["down-a"].SuccessRate)
	assert.True(t, byTarget["down-a"].WindowOpen)
	assert.NotEmpty(t, byTarget["down-a"].LastReason)
	assert.Equal(t, "demo", byTarget["down-a"].GameId)

	// Drain has been reset: with no new probes, the next round does not report again.
	assert.Empty(t, pm.DrainProbeStats())
}

func TestProbeManagerWithoutSendStillProbes(t *testing.T) {
	// The agent keeps running when the server is unavailable (M2 fallback semantics).
	pm, err := NewProbeManager([]healthprobe.TargetConfig{
		{Name: "down", Category: healthprobe.TargetCategoryGame, Type: healthprobe.TargetTypeTCP, Address: deadTCPTarget, FailThreshold: 1},
	}, ProbeManagerOptions{AgentID: "agent-1"})
	require.NoError(t, err)
	pm.ProbeManagerOnce(context.Background())
	stats := pm.DrainProbeStats()
	require.Len(t, stats, 1)
	assert.EqualValues(t, 1, stats[0].Failed)
}

// TestProbeManagerCarriesTypeProtocolPhase: both the static and dynamic (R4 downlink) assembly paths
// carry probeType/protocol into aggregated stats (§5.5.3 annotation surface); the adapter name is set only
// on the `protocol:` subpath when non-empty, and left empty on the declarative steps path.
func TestProbeManagerCarriesTypeProtocolPhase(t *testing.T) {
	s := &recordingSend{}
	pm, err := NewProbeManager([]healthprobe.TargetConfig{
		{Name: "mc", Category: healthprobe.TargetCategoryGame, Type: healthprobe.TargetTypeProtocol, Address: deadTCPTarget,
			Steps:         []healthprobe.StepSpec{{Name: "handshake", Send: []byte("HELO")}},
			FailThreshold: 1},
	}, ProbeManagerOptions{AgentID: "agent-1", Send: s.send})
	require.NoError(t, err)
	pm.ProbeManagerOnce(context.Background())
	stats := pm.DrainProbeStats()
	require.Len(t, stats, 1)
	assert.Equal(t, "protocol", stats[0].ProbeType)
	assert.Equal(t, healthprobe.TargetCategoryGame, stats[0].TargetCategory)
	assert.Empty(t, stats[0].Protocol, "声明式 steps 未绑定适配器，不造名")
	assert.Equal(t, "dial", stats[0].Phase)

	// Dynamic targets use the same funnel: the adapter path carries the protocol name; the protocol-expectation flag
	// (triggered by reachable-unverified) is propagated the same way on both static and dynamic paths.
	pm2, err := NewProbeManager(nil, ProbeManagerOptions{AgentID: "agent-2"})
	require.NoError(t, err)
	require.NoError(t, pm2.ApplyTargets([]healthprobe.TargetConfig{
		{Name: "gw", Category: healthprobe.TargetCategoryGame, Type: healthprobe.TargetTypeProtocol, Address: deadTCPTarget,
			Protocol: "minecraft", FailThreshold: 1, Interval: time.Minute},
	}))
	pm2.ProbeManagerOnce(context.Background())
	stats = pm2.DrainProbeStats()
	require.Len(t, stats, 1)
	assert.Equal(t, "gw", stats[0].Target)
	assert.Equal(t, "protocol", stats[0].ProbeType)
	assert.Equal(t, healthprobe.TargetCategoryGame, stats[0].TargetCategory, "动态下行路径同样透传类别")
	assert.Equal(t, "minecraft", stats[0].Protocol)
	assert.Equal(t, "dial", stats[0].Phase)
}

// TestProbeManagerCarriesProtocolExpected: both static and dynamic assembly paths carry the protocol-expectation
// flag into aggregated stats (§5.5.3 reachable-unverified): only after an L1 target declares it can the panel
// mark "reachable != usable"; undeclared targets do not carry it.
func TestProbeManagerCarriesProtocolExpected(t *testing.T) {
	pm, err := NewProbeManager([]healthprobe.TargetConfig{
		{Name: "gw-tcp", Category: healthprobe.TargetCategoryGame, Type: healthprobe.TargetTypeTCP, Address: deadTCPTarget,
			ProtocolExpected: true, FailThreshold: 1},
	}, ProbeManagerOptions{AgentID: "agent-1"})
	require.NoError(t, err)
	pm.ProbeManagerOnce(context.Background())
	stats := pm.DrainProbeStats()
	require.Len(t, stats, 1)
	assert.True(t, stats[0].ProtocolExpected)
	assert.Equal(t, "tcp", stats[0].ProbeType, "声明位不改写实际探测类型")

	pm2, err := NewProbeManager(nil, ProbeManagerOptions{AgentID: "agent-2"})
	require.NoError(t, err)
	require.NoError(t, pm2.ApplyTargets([]healthprobe.TargetConfig{
		{Name: "gw-http", Category: healthprobe.TargetCategoryThirdParty, Type: healthprobe.TargetTypeHTTP, URL: "http://127.0.0.1:1/hz",
			ProtocolExpected: true, FailThreshold: 1, Interval: time.Minute},
	}))
	pm2.ProbeManagerOnce(context.Background())
	stats = pm2.DrainProbeStats()
	require.Len(t, stats, 1)
	assert.True(t, stats[0].ProtocolExpected, "动态（R4 下行）路径同样透传声明位")

	// A static target without the declaration does not carry the flag (zero value false).
	pm3, err := NewProbeManager([]healthprobe.TargetConfig{
		{Name: "plain", Category: healthprobe.TargetCategoryGame, Type: healthprobe.TargetTypeTCP, Address: deadTCPTarget,
			FailThreshold: 1},
	}, ProbeManagerOptions{AgentID: "agent-3"})
	require.NoError(t, err)
	pm3.ProbeManagerOnce(context.Background())
	stats = pm3.DrainProbeStats()
	require.Len(t, stats, 1)
	assert.False(t, stats[0].ProtocolExpected)
}

func TestProbeManagerNilSafe(t *testing.T) {
	var pm *ProbeManager
	assert.Nil(t, pm.DrainProbeStats())
	assert.Nil(t, pm.Probes())
	pm.Start(context.Background())
	pm.ProbeManagerOnce(context.Background())
}

func TestProbeManagerStartRespectsContext(t *testing.T) {
	pm, err := NewProbeManager([]healthprobe.TargetConfig{
		{Name: "up", Category: healthprobe.TargetCategoryThirdParty, Type: healthprobe.TargetTypeHTTP, URL: "http://127.0.0.1:1/healthz", Interval: 10 * time.Millisecond},
	}, ProbeManagerOptions{AgentID: "agent-1"})
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		pm.Start(ctx)
		close(done)
	}()
	time.Sleep(30 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("ProbeManager.Start did not stop on context cancel")
	}
}
