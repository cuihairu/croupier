package agent

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/cuihairu/croupier/core/configsync"
	"github.com/cuihairu/croupier/core/healthprobe"
	agentlocal "github.com/cuihairu/croupier/internal/platform/agentlocal"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
)

// policyTargets provides two targets: down-a/down-b (closed ports, deterministic failure), each with a local interval.
func policyTargets() []healthprobe.TargetConfig {
	return []healthprobe.TargetConfig{
		{Name: "down-a", Category: healthprobe.TargetCategoryGame, Type: healthprobe.TargetTypeTCP, Address: deadTCPTarget,
			FailThreshold: 1, Interval: 20 * time.Second},
		{Name: "down-b", Category: healthprobe.TargetCategoryThirdParty, Type: healthprobe.TargetTypeTCP, Address: deadTCPTarget,
			FailThreshold: 1, Interval: 25 * time.Second},
	}
}

func newPolicyTestManager(t *testing.T) *ProbeManager {
	t.Helper()
	pm, err := NewProbeManager(policyTargets(), ProbeManagerOptions{
		AgentID: "agent-1",
		GameID:  "demo",
		Env:     "prod",
		Send:    (&recordingSend{}).send,
	})
	require.NoError(t, err)
	return pm
}

// With no policy delivered, falls back to the intervals declared in local probe.targets (not hardcoded agent defaults).
func TestProbeManagerIntervalFallsBackToLocalConfig(t *testing.T) {
	pm := newPolicyTestManager(t)
	now := time.Now()
	assert.Nil(t, pm.Policy())
	assert.Equal(t, 20*time.Second, pm.IntervalFor("down-a", now))
	assert.Equal(t, 25*time.Second, pm.IntervalFor("down-b", now))
}

// A policy hot update swaps the snapshot: base interval plus per-target overrides; targets without an override use the policy base interval.
func TestProbeManagerPolicyOverridesLocalConfig(t *testing.T) {
	pm := newPolicyTestManager(t)
	policy, err := healthprobe.ParseProbePolicy(
		`{"interval":"10s","targets":[{"target":"down-b","interval":"3s"}]}`)
	require.NoError(t, err)

	pm.SetPolicy(policy)
	now := time.Now()
	assert.Equal(t, 10*time.Second, pm.IntervalFor("down-a", now))
	assert.Equal(t, 3*time.Second, pm.IntervalFor("down-b", now))
	assert.Equal(t, 10*time.Second, pm.Policy().BaseInterval())
}

// Clearing the policy (nil) falls back to local config intervals — "revoke delivery" has deterministic semantics.
func TestProbeManagerClearPolicyRestoresLocalInterval(t *testing.T) {
	pm := newPolicyTestManager(t)
	policy, err := healthprobe.ParseProbePolicy(`{"interval":"4s"}`)
	require.NoError(t, err)
	pm.SetPolicy(policy)
	require.Equal(t, 4*time.Second, pm.IntervalFor("down-a", time.Now()))

	pm.SetPolicy(nil)
	assert.Nil(t, pm.Policy())
	assert.Equal(t, 20*time.Second, pm.IntervalFor("down-a", time.Now()))
}

// Anomaly boost: while the window is open the target interval is halved with a 5s floor; after recovery the original frequency returns; other targets are unaffected.
func TestProbeManagerBoostWhileWindowOpen(t *testing.T) {
	pm := newPolicyTestManager(t)
	policy, err := healthprobe.ParseProbePolicy(`{"interval":"30s"}`)
	require.NoError(t, err)
	pm.SetPolicy(policy)

	now := time.Now()
	require.Equal(t, 30*time.Second, pm.IntervalFor("down-a", now))

	// down-a fails once (FailThreshold=1) -> window opens -> boosted to 15s; down-b is unprobed and stays at 30s.
	probes := pm.Probes()
	require.Len(t, probes, 2)
	probes[0].ProbeOnce(context.Background())

	assert.Equal(t, 15*time.Second, pm.IntervalFor("down-a", now))
	assert.Equal(t, 30*time.Second, pm.IntervalFor("down-b", now))
}

// Boost floor: with a 6s policy interval, halving to 3s is held up by the 5s floor (never slower than the original).
func TestProbeManagerBoostRespectsFloor(t *testing.T) {
	pm := newPolicyTestManager(t)
	policy, err := healthprobe.ParseProbePolicy(`{"interval":"6s"}`)
	require.NoError(t, err)
	pm.SetPolicy(policy)
	pm.Probes()[0].ProbeOnce(context.Background())

	assert.Equal(t, 5*time.Second, pm.IntervalFor("down-a", time.Now()))
}

// With autoBoost=false the window does not boost (explicitly disabled by the policy).
func TestProbeManagerBoostCanBeDisabled(t *testing.T) {
	pm := newPolicyTestManager(t)
	policy, err := healthprobe.ParseProbePolicy(`{"interval":"30s","autoBoost":false}`)
	require.NoError(t, err)
	pm.SetPolicy(policy)
	pm.Probes()[0].ProbeOnce(context.Background())

	assert.Equal(t, 30*time.Second, pm.IntervalFor("down-a", time.Now()))
}

// fetchSeq returns preset fetch results in order (the last entry is reused repeatedly) and records the call count.
type fetchSeq struct {
	calls int
	resp  []*configsync.Versioned[string]
	errs  []error
}

func (f *fetchSeq) fetch(context.Context) (*configsync.Versioned[string], error) {
	i := f.calls
	f.calls++
	if i >= len(f.resp) {
		i = len(f.resp) - 1
	}
	if i < len(f.errs) && f.errs[i] != nil {
		return nil, f.errs[i]
	}
	return f.resp[i], nil
}

// Applies on delivery; skips when the version is unchanged (saves a polling round, no repeated apply).
func TestProbePolicyPullerAppliesAndSkipsSameVersion(t *testing.T) {
	pm := newPolicyTestManager(t)
	f := &fetchSeq{resp: []*configsync.Versioned[string]{
		{Version: "7", Payload: `{"interval":"10s"}`},
	}}
	p := NewProbePolicyPuller(pm, f.fetch, configsync.DefaultInterval, slog.New(slog.DiscardHandler))

	applied, err := p.PullOnce(context.Background())
	require.NoError(t, err)
	assert.True(t, applied)
	assert.Equal(t, 10*time.Second, pm.IntervalFor("down-a", time.Now()))
	assert.Equal(t, "7", p.LastVersion())

	applied, err = p.PullOnce(context.Background())
	require.NoError(t, err)
	assert.False(t, applied, "same version must not re-apply")
	assert.Equal(t, 10*time.Second, pm.IntervalFor("down-a", time.Now()))
}

// A new version hot-swaps the snapshot.
func TestProbePolicyPullerAppliesNewVersion(t *testing.T) {
	pm := newPolicyTestManager(t)
	f := &fetchSeq{resp: []*configsync.Versioned[string]{
		{Version: "7", Payload: `{"interval":"10s"}`},
		{Version: "8", Payload: `{"interval":"15s"}`},
	}}
	p := NewProbePolicyPuller(pm, f.fetch, configsync.DefaultInterval, slog.New(slog.DiscardHandler))

	_, err := p.PullOnce(context.Background())
	require.NoError(t, err)
	applied, err := p.PullOnce(context.Background())
	require.NoError(t, err)
	assert.True(t, applied)
	assert.Equal(t, 15*time.Second, pm.IntervalFor("down-a", time.Now()))
}

// A bad policy does not apply and the version cursor does not advance: keep the last known policy and retry next round.
func TestProbePolicyPullerKeepsLastGoodOnBadPolicy(t *testing.T) {
	pm := newPolicyTestManager(t)
	good, err := healthprobe.ParseProbePolicy(`{"interval":"10s"}`)
	require.NoError(t, err)
	pm.SetPolicy(good)

	f := &fetchSeq{resp: []*configsync.Versioned[string]{
		{Version: "9", Payload: `{"interval":"not-a-duration"}`},
	}}
	p := NewProbePolicyPuller(pm, f.fetch, configsync.DefaultInterval, slog.New(slog.DiscardHandler))

	applied, err := p.PullOnce(context.Background())
	require.Error(t, err)
	assert.False(t, applied)
	assert.Equal(t, 10*time.Second, pm.IntervalFor("down-a", time.Now()), "last good policy kept")
	assert.Empty(t, p.LastVersion(), "version cursor must not advance on failed apply")
}

// Server not published (empty version and payload) keeps the status quo: not an error and does not clear the existing policy.
func TestProbePolicyPullerEmptyPayloadKeepsCurrent(t *testing.T) {
	pm := newPolicyTestManager(t)
	good, err := healthprobe.ParseProbePolicy(`{"interval":"10s"}`)
	require.NoError(t, err)
	pm.SetPolicy(good)

	f := &fetchSeq{resp: []*configsync.Versioned[string]{{Version: "", Payload: ""}}}
	p := NewProbePolicyPuller(pm, f.fetch, configsync.DefaultInterval, slog.New(slog.DiscardHandler))

	applied, err := p.PullOnce(context.Background())
	require.NoError(t, err)
	assert.False(t, applied)
	assert.Equal(t, 10*time.Second, pm.IntervalFor("down-a", time.Now()))
}

// A fetch failure (channel not connected/read failure) propagates up and keeps the status quo.
func TestProbePolicyPullerFetchErrorPropagates(t *testing.T) {
	pm := newPolicyTestManager(t)
	f := &fetchSeq{
		resp: []*configsync.Versioned[string]{{Version: "1", Payload: `{"interval":"10s"}`}},
		errs: []error{assert.AnError},
	}
	p := NewProbePolicyPuller(pm, f.fetch, configsync.DefaultInterval, slog.New(slog.DiscardHandler))

	applied, err := p.PullOnce(context.Background())
	require.Error(t, err)
	assert.False(t, applied)
	assert.Equal(t, 20*time.Second, pm.IntervalFor("down-a", time.Now()))
}

// Incomplete wiring (no probe surface/no fetch seam) idles without panic: PullOnce errors and Start returns immediately.
func TestProbePolicyPullerNilSafe(t *testing.T) {
	pm := newPolicyTestManager(t)

	var nilPuller *ProbePolicyPuller
	nilPuller.Start(context.Background())
	_, err := nilPuller.PullOnce(context.Background())
	assert.Error(t, err)

	// Has a probe surface but no fetch seam.
	noFetch := NewProbePolicyPuller(pm, nil, 0, nil)
	_, err = noFetch.PullOnce(context.Background())
	assert.Error(t, err)
	noFetch.Start(context.Background())

	// Has a fetch seam but no probe surface: the fetch returns normally but has nowhere to apply (no panic, no silent apply).
	orphan := NewProbePolicyPuller(nil, func(context.Context) (*configsync.Versioned[string], error) {
		return &configsync.Versioned[string]{Version: "3", Payload: `{"interval":"10s"}`}, nil
	}, configsync.DefaultInterval, nil)
	applied, err := orphan.PullOnce(context.Background())
	require.NoError(t, err)
	assert.False(t, applied)
}

// Start launches the polling loop: the policy applies on the first round (without waiting one period).
func TestProbePolicyPullerStartAppliesImmediately(t *testing.T) {
	pm := newPolicyTestManager(t)
	f := &fetchSeq{resp: []*configsync.Versioned[string]{
		{Version: "1", Payload: `{"interval":"9s"}`},
	}}
	p := NewProbePolicyPuller(pm, f.fetch, 20*time.Millisecond, slog.New(slog.DiscardHandler))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p.Start(ctx)

	require.Eventually(t, func() bool {
		return pm.IntervalFor("down-a", time.Now()) == 9*time.Second
	}, 2*time.Second, 10*time.Millisecond)
}

// Downstream wire: the agent-side PullProbePolicy sends AgentId and decodes the response.
func TestUpstreamPullProbePolicyDecodesResponse(t *testing.T) {
	resp := &opsv1.ProbePolicyConfigResponse{Version: "12", PolicyJson: `{"interval":"10s"}`}
	raw, err := proto.Marshal(resp)
	require.NoError(t, err)

	cc := &mockControlClientV9{}
	cc.pullProbePolicy = func(context.Context, []byte) ([]byte, error) { return raw, nil }

	c := NewUpstreamClient("mock", "agent-pp-decode", agentlocal.NewLocalStore(), nil)
	c.setClient(cc)

	got, err := c.PullProbePolicy(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "12", got.GetVersion())
	assert.Equal(t, `{"interval":"10s"}`, got.GetPolicyJson())
}

func TestUpstreamPullProbePolicyErrors(t *testing.T) {
	c := NewUpstreamClient("mock", "agent-pp-err", agentlocal.NewLocalStore(), nil)
	_, err := c.PullProbePolicy(context.Background())
	require.Error(t, err, "not connected must error, not panic")

	var nilClient *UpstreamClient
	_, err = nilClient.PullProbePolicy(context.Background())
	assert.Error(t, err)

	cc := &mockControlClientV9{}
	cc.pullProbePolicy = func(context.Context, []byte) ([]byte, error) { return nil, assert.AnError }
	c.setClient(cc)
	_, err = c.PullProbePolicy(context.Background())
	assert.Error(t, err)
}

// tcp/mux wire exits: when the client is not wired they error rather than panic.
func TestControlClientsPullProbePolicyNilSafe(t *testing.T) {
	var tcp *tcpControlClient
	_, err := tcp.PullProbePolicy(context.Background(), nil)
	assert.Error(t, err)

	var mux *muxControlClient
	_, err = mux.PullProbePolicy(context.Background(), nil)
	assert.Error(t, err)
}
