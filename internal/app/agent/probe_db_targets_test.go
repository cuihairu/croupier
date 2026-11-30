package agent

import (
	"context"
	"errors"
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

// dbTargets derived db-target declaration shape (server-derived prefix db:, timeout=5s).
func dbTargets(names ...string) []healthprobe.TargetConfig {
	out := make([]healthprobe.TargetConfig, 0, len(names))
	for _, n := range names {
		out = append(out, healthprobe.TargetConfig{
			Name: "db:" + n, Category: healthprobe.TargetCategoryGame, Type: healthprobe.TargetTypeDB,
			Driver: "pgx", DSN: "postgres://ro:ro@127.0.0.1/db",
			Timeout: healthprobe.DefaultDBTimeout,
		})
	}
	return out
}

// NewProbeManager empty static set = a dynamically add/remove probe surface (R4 participation semantics).
func TestNewProbeManagerEmptyStaticSetIsDynamicOnly(t *testing.T) {
	pm, err := NewProbeManager(nil, ProbeManagerOptions{AgentID: "agent-1", GameID: "demo", Env: "prod"})
	require.NoError(t, err)
	assert.Empty(t, pm.DynamicTargets())
	assert.NotNil(t, pm.Probes(), "manager must exist so Add can start probes")
}

// adding a target assembles it; a missing target unmounts it (unassigns ownership/source removed).
func TestApplyTargetsAddsAndRemovesDynamic(t *testing.T) {
	pm, err := NewProbeManager(nil, ProbeManagerOptions{AgentID: "agent-1", Send: (&recordingSend{}).send})
	require.NoError(t, err)

	require.NoError(t, pm.ApplyTargets(dbTargets("orders")))
	assert.Equal(t, []string{"db:orders"}, pm.DynamicTargets())
	require.Len(t, pm.Probes(), 1)
	assert.True(t, pm.IntervalFor("db:orders", time.Now()) > 0)

	require.NoError(t, pm.ApplyTargets(dbTargets("orders", "audit")))
	assert.Equal(t, []string{"db:audit", "db:orders"}, pm.DynamicTargets())
	require.Len(t, pm.Probes(), 2)

	// empty set = unassign all ownership, must unmount cleanly.
	require.NoError(t, pm.ApplyTargets(nil))
	assert.Empty(t, pm.DynamicTargets())
	assert.Empty(t, pm.Probes())
}

// unchanged config keeps the existing probe (window state is not cleared); a changed config rebuilds it.
func TestApplyTargetsKeepsProbeWhenConfigUnchanged(t *testing.T) {
	pm, err := NewProbeManager(nil, ProbeManagerOptions{AgentID: "agent-1"})
	require.NoError(t, err)

	require.NoError(t, pm.ApplyTargets(dbTargets("orders")))
	before := pm.Probes()[0]

	require.NoError(t, pm.ApplyTargets(dbTargets("orders")))
	assert.Same(t, before, pm.Probes()[0], "unchanged config must keep the running probe")

	changed := dbTargets("orders")
	changed[0].DSN = "postgres://ro2:ro2@127.0.0.1/db"
	require.NoError(t, pm.ApplyTargets(changed))
	assert.NotSame(t, before, pm.Probes()[0], "changed config must rebuild the probe")
	// after rebuild the name stays consistent with dynamic bookkeeping (the DSN belongs to the probe internal checker, not exposed).
	assert.Equal(t, []string{"db:orders"}, pm.DynamicTargets())
}

// a name clash with local probe.targets[] → reject the whole thing (uplink routing dispatches by name, a clash silently cross-talks).
func TestApplyTargetsRejectsCollisionWithLocalTargets(t *testing.T) {
	pm, err := NewProbeManager(tcpTargets(), ProbeManagerOptions{AgentID: "agent-1"})
	require.NoError(t, err)

	require.NoError(t, pm.ApplyTargets(dbTargets("orders"))) // no conflict, the baseline is installable
	require.Len(t, pm.Probes(), 3)                           // 2 static + 1 dynamic

	// a dynamic target name identical to local static down-a → reject and leave the existing assembly untouched.
	clash := append(dbTargets("orders"), healthprobe.TargetConfig{Name: "down-a", Category: healthprobe.TargetCategoryGame, Type: healthprobe.TargetTypeDB, DSN: "x", Driver: "pgx"})
	err = pm.ApplyTargets(clash)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "collides")
	assert.Equal(t, []string{"db:orders"}, pm.DynamicTargets())
	require.Len(t, pm.Probes(), 3)
}

// an invalid target (missing DSN) → reject the whole thing, do not half-assemble.
func TestApplyTargetsRejectsInvalidTargetAtomically(t *testing.T) {
	pm, err := NewProbeManager(nil, ProbeManagerOptions{AgentID: "agent-1"})
	require.NoError(t, err)

	bad := dbTargets("orders")
	bad[0].DSN = "" // a db checker requires dsn + driver
	err = pm.ApplyTargets(bad)
	require.Error(t, err)
	assert.Empty(t, pm.DynamicTargets())
	assert.Empty(t, pm.Probes())

	// a duplicate-name target set is likewise rejected wholesale.
	dup := dbTargets("orders")
	dup = append(dup, dbTargets("orders")[0])
	err = pm.ApplyTargets(dup)
	require.Error(t, err)
	assert.Empty(t, pm.DynamicTargets())
}

// Puller: apply a new version, skip the same version, a bad payload keeps the current, an empty version + empty body keeps the current.
func TestProbeDBTargetsPullerAppliesAndSkips(t *testing.T) {
	pm, err := NewProbeManager(nil, ProbeManagerOptions{AgentID: "agent-1"})
	require.NoError(t, err)

	payload := `[{"name":"db:orders","targetCategory":"game","type":"db","driver":"pgx","dsn":"postgres://ro:ro@127.0.0.1/db","timeout":5000000000}]`
	v := configsync.Versioned[string]{Version: "hash-a", Payload: payload}
	fetch := func(context.Context) (*configsync.Versioned[string], error) { return &v, nil }

	p := NewProbeDBTargetsPuller(pm, fetch, configsync.DefaultInterval, nil)
	changed, err := p.PullOnce(context.Background())
	require.NoError(t, err)
	assert.True(t, changed, "first apply must count as a change")
	assert.Equal(t, "hash-a", p.LastVersion())
	assert.Equal(t, []string{"db:orders"}, pm.DynamicTargets())

	changed, err = p.PullOnce(context.Background()) // skip the same version
	require.NoError(t, err)
	assert.False(t, changed)

	p2 := NewProbeDBTargetsPuller(pm, func(context.Context) (*configsync.Versioned[string], error) {
		return &configsync.Versioned[string]{Version: "hash-b", Payload: `[]`}, nil
	}, configsync.DefaultInterval, nil)
	_, err = p2.PullOnce(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "hash-b", p2.LastVersion())
	assert.Empty(t, pm.DynamicTargets(), "empty set must unload dynamic targets")
}

func TestProbeDBTargetsPullerKeepsLastGoodOnError(t *testing.T) {
	pm, err := NewProbeManager(nil, ProbeManagerOptions{AgentID: "agent-1"})
	require.NoError(t, err)
	payload := `[{"name":"db:orders","targetCategory":"game","type":"db","driver":"pgx","dsn":"postgres://ro:ro@127.0.0.1/db"}]`
	p := NewProbeDBTargetsPuller(pm, func(context.Context) (*configsync.Versioned[string], error) {
		return &configsync.Versioned[string]{Version: "hash-a", Payload: payload}, nil
	}, configsync.DefaultInterval, nil)
	_, err = p.PullOnce(context.Background())
	require.NoError(t, err)
	require.Equal(t, []string{"db:orders"}, pm.DynamicTargets())

	// bad payload: the version cursor does not advance, the existing target set is unchanged.
	p2 := NewProbeDBTargetsPuller(pm, func(context.Context) (*configsync.Versioned[string], error) {
		return &configsync.Versioned[string]{Version: "hash-b", Payload: `{`}, nil
	}, configsync.DefaultInterval, nil)
	_, err = p2.PullOnce(context.Background())
	require.Error(t, err)
	assert.Equal(t, []string{"db:orders"}, pm.DynamicTargets())

	// a pull failure likewise keeps the current.
	p3 := NewProbeDBTargetsPuller(pm, func(context.Context) (*configsync.Versioned[string], error) {
		return nil, errors.New("upstream down")
	}, configsync.DefaultInterval, nil)
	_, err = p3.PullOnce(context.Background())
	require.Error(t, err)
	assert.Equal(t, []string{"db:orders"}, pm.DynamicTargets())
}

// empty version + empty body = the server cannot derive it: normalize to no push (keep the current, not an error).
func TestProbeDBTargetsPullerEmptyVersionAndPayloadKeepsCurrent(t *testing.T) {
	pm, err := NewProbeManager(nil, ProbeManagerOptions{AgentID: "agent-1"})
	require.NoError(t, err)
	payload := `[{"name":"db:orders","targetCategory":"game","type":"db","driver":"pgx","dsn":"postgres://ro:ro@127.0.0.1/db"}]`
	p := NewProbeDBTargetsPuller(pm, func(context.Context) (*configsync.Versioned[string], error) {
		return &configsync.Versioned[string]{Version: "hash-a", Payload: payload}, nil
	}, configsync.DefaultInterval, nil)
	_, err = p.PullOnce(context.Background())
	require.NoError(t, err)
	require.Equal(t, []string{"db:orders"}, pm.DynamicTargets())

	p2 := NewProbeDBTargetsPuller(pm, func(context.Context) (*configsync.Versioned[string], error) {
		return &configsync.Versioned[string]{Version: "", Payload: ""}, nil
	}, configsync.DefaultInterval, nil)
	changed, err := p2.PullOnce(context.Background())
	require.NoError(t, err)
	assert.False(t, changed)
	assert.Empty(t, p2.LastVersion(), "server-undervivable response must not advance version")
	assert.Equal(t, []string{"db:orders"}, pm.DynamicTargets())
}

// an empty body (with a version) is a protocol violation: error rather than silently clearing.
func TestProbeDBTargetsPullerRejectsEmptyPayload(t *testing.T) {
	pm, err := NewProbeManager(nil, ProbeManagerOptions{AgentID: "agent-1"})
	require.NoError(t, err)
	p := NewProbeDBTargetsPuller(pm, func(context.Context) (*configsync.Versioned[string], error) {
		return &configsync.Versioned[string]{Version: "hash-x", Payload: "  "}, nil
	}, configsync.DefaultInterval, nil)
	_, err = p.PullOnce(context.Background())
	require.Error(t, err)
	assert.Empty(t, pm.DynamicTargets())
}

// nil safety and default degradation (no probe surface assembled / no fetch injected).
func TestProbeDBTargetsPullerNilSafe(t *testing.T) {
	var p *ProbeDBTargetsPuller
	_, err := p.PullOnce(context.Background())
	assert.Error(t, err)
	assert.Empty(t, p.LastVersion())
	p.Start(context.Background()) // must not panic

	pm, err := NewProbeManager(nil, ProbeManagerOptions{AgentID: "agent-1"})
	require.NoError(t, err)
	p = NewProbeDBTargetsPuller(pm, nil, configsync.DefaultInterval, nil)
	_, err = p.PullOnce(context.Background())
	require.Error(t, err)

	// when the fetch seam is not injected Start only alerts without panicking, and exits the loop on ctx cancellation.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		p.Start(ctx)
		close(done)
	}()
	time.Sleep(30 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("puller start did not exit after ctx cancel")
	}
}

// UpstreamClient exit: decode the db-target response + the error surfaces.
func TestUpstreamPullProbeDBTargetsDecodesResponse(t *testing.T) {
	resp := &opsv1.ProbeDBTargetsConfigResponse{
		Version:     "hash-1",
		TargetsJson: `[{"name":"db:orders","targetCategory":"game","type":"db","driver":"pgx","dsn":"postgres://ro:ro@127.0.0.1/db"}]`,
	}
	raw, err := proto.Marshal(resp)
	require.NoError(t, err)

	cc := &mockControlClientV9{}
	cc.pullProbeDBTargets = func(context.Context, []byte) ([]byte, error) { return raw, nil }

	c := NewUpstreamClient("mock", "agent-td-decode", agentlocal.NewLocalStore(), nil)
	c.setClient(cc)

	got, err := c.PullProbeDBTargets(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "hash-1", got.GetVersion())
	require.NotEmpty(t, got.GetTargetsJson())

	// fetch seam perspective: return a Versioned payload for configsync to consume.
	gotv, err := (&App{upstream: c}).fetchProbeDBTargets(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "hash-1", gotv.Version)
	assert.Equal(t, got.GetTargetsJson(), gotv.Payload)
}

func TestUpstreamPullProbeDBTargetsErrors(t *testing.T) {
	c := NewUpstreamClient("mock", "agent-td-err", agentlocal.NewLocalStore(), nil)
	_, err := c.PullProbeDBTargets(context.Background())
	require.Error(t, err, "not connected must error, not panic")

	var nilClient *UpstreamClient
	_, err = nilClient.PullProbeDBTargets(context.Background())
	assert.Error(t, err)

	cc := &mockControlClientV9{}
	cc.pullProbeDBTargets = func(context.Context, []byte) ([]byte, error) { return nil, assert.AnError }
	c.setClient(cc)
	_, err = c.PullProbeDBTargets(context.Background())
	assert.Error(t, err)
}

// tcp/mux both wire exits: error rather than panic when the client is not assembled.
func TestControlClientsPullProbeDBTargetsNilSafe(t *testing.T) {
	var tcp *tcpControlClient
	_, err := tcp.PullProbeDBTargets(context.Background(), nil)
	assert.Error(t, err)

	var mux *muxControlClient
	_, err = mux.PullProbeDBTargets(context.Background(), nil)
	assert.Error(t, err)
}

// mockControlClientV9 default exit: empty version + empty body = the server cannot derive it.
func TestMockControlClientPullProbeDBTargetsDefaultEmpty(t *testing.T) {
	cc := &mockControlClientV9{}
	raw, err := cc.PullProbeDBTargets(context.Background(), nil)
	require.NoError(t, err)
	resp := &opsv1.ProbeDBTargetsConfigResponse{}
	require.NoError(t, proto.Unmarshal(raw, resp))
	assert.Empty(t, resp.GetVersion())
	assert.Empty(t, resp.GetTargetsJson())
}
