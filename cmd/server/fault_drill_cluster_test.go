// ARCH-005 cluster fault drill: inject four classes of cluster fault into a two-instance setup,
// recording rejection / draining / recovery / side-effect counts for each case.
//
//  1. Coordination store disconnect: miniredis SetError makes all coordination commands fail ->
//     consecutive lease renewals fail past the TTL window -> readiness lease unavailable ->
//     /readyz 503 (draining); forwarding fails to resolve the owner (rejection); after the store
//     recovers the instances rejoin with the same IDs (reconnect) -> readiness recovers ->
//     /readyz 200 and forwarding resumes (recovery).
//  2. Interconnect port occupied: pre-occupy an instance's interconnect port -> that instance's
//     interconnect listener fails to bind -> half-joined state with readiness interconnect=false
//     -> /readyz 503 (draining); the peer resolves the instance's owner row and its dial is
//     refused (rejection, 0 side effects); after the port is released, restart with the same ID
//     -> interconnect binds successfully -> /readyz 200 (recovery).
//  3. Owner exit: the owner instance Stop/Resign -> the peer's discovered directory no longer
//     contains an owner -> resolution finds no live owner -> ErrNoRoute (rejection, side effects
//     do not grow); the owner restarts with the same ID and Claims again -> the peer rediscovers
//     it -> forwarding succeeds (recovery, side effects grow again).
//  4. Stale epoch: the owner-side ServeForwardHandler receives a CallerEpoch that differs from
//     this instance's current epoch -> NotOwner rejection with no increase in local execution
//     (0 side effects); a frame carrying the correct epoch -> local execution (recovery, side
//     effects grow).
//
// Boundary honesty: this drill runs against the real startCluster assembly (member registration,
// lease renewal, discovery, interconnect TCP listener and forwarding handler are all production
// code), with the Agent session layer counted by fakeLocalDispatcher -- the drill only asserts
// platform convergence behavior (rejection / draining / recovery / side-effect counts), not game
// exactly-once (same boundary as ARCH-018).
package main

import (
	"context"
	"encoding/json"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/cuihairu/croupier/internal/api/monitoring"
	"github.com/cuihairu/croupier/internal/cluster"
	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/svc"
	internaltcp "github.com/cuihairu/croupier/internal/transport/tcp"
	"github.com/cuihairu/croupier/pkg/protocol"
	"github.com/stretchr/testify/require"
)

// drillClusterInst is a handle for a cluster instance started by startCluster (idempotent stop).
type drillClusterInst struct {
	id     string
	addr   string
	ctx    context.Context
	cancel context.CancelFunc
	lc     *cluster.Lifecycle
	srv    *internaltcp.Server
	svcCtx *svc.ServiceContext

	stopOnce sync.Once
}

// stop is an idempotent shutdown: cancel the loop + member Resign + close the interconnect
// listener. Safe to call multiple times.
func (d *drillClusterInst) stop() {
	if d == nil {
		return
	}
	d.stopOnce.Do(func() {
		// Resign before cancelling the loop: Resign needs the coordination client to still be
		// alive (production root.go shuts down in the order clusterLifecycle.Stop then rootCancel;
		// keep that here), otherwise the Redis client is closed early by the ctx.Done goroutine,
		// the member key lingers, and the peer's discovered directory still contains this instance
		// (a stale peer in the owner-exit case).
		if d.lc != nil {
			stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			d.lc.Stop(stopCtx)
		}
		if d.srv != nil {
			_ = d.srv.Close()
		}
		d.cancel()
	})
}

// drillClusterSvcCtx builds a full service context that can carry the coordination layer + readyz.
func drillClusterSvcCtx(t *testing.T) *svc.ServiceContext {
	t.Helper()
	sc := newClusterSvcCtx(t)
	sc.OpsStateStore = svc.NewOpsStateStore(t.TempDir())
	return sc
}

// startDrillClusterAt starts a cluster instance with a Redis coordination layer at the given
// advertise address. When fake is non-nil, this instance's owner-side local execution uses a
// counting stand-in (only for this instance -- the injection point is read and immediately
// cleared in the synchronous section of startCluster, so it does not leak to later instances).
func startDrillClusterAt(t *testing.T, mr *miniredis.Miniredis, id, addr string, fake *fakeLocalDispatcher) *drillClusterInst {
	t.Helper()
	sc := drillClusterSvcCtx(t)
	c := &config.Config{}
	c.Cluster = config.ClusterConfig{
		Enabled:           true,
		InstanceID:        id,
		Store:             "redis",
		RedisAddr:         mr.Addr(),
		AdvertiseAddr:     addr,
		HeartbeatInterval: "50ms",
		LeaseTTL:          "2s",
		PeerPollInterval:  "100ms",
	}
	ctx, cancel := context.WithCancel(context.Background())
	if fake != nil {
		clusterInvokerOverride = localInvoker{dispatcher: fake}
		defer func() { clusterInvokerOverride = nil }()
	}
	lc, srv := startCluster(ctx, c, sc)
	require.NotNil(t, lc, "instance %s must join", id)
	inst := &drillClusterInst{
		id: id, addr: addr, ctx: ctx, cancel: cancel,
		lc: lc, srv: srv, svcCtx: sc,
	}
	t.Cleanup(inst.stop)
	return inst
}

func freeDrillAddr(t *testing.T) string {
	t.Helper()
	return "127.0.0.1:" + strconv.Itoa(drillFreePort(t))
}

func readyStatus(t *testing.T, sc *svc.ServiceContext) string {
	t.Helper()
	resp, err := monitoring.NewService(sc).Ready(context.Background(), &monitoring.ReadyRequest{})
	require.NoError(t, err)
	return resp.Status
}

func waitForPeer(t *testing.T, inst *drillClusterInst, peerID string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, p := range inst.lc.Mesh().Peers() {
			if p.InstanceID == peerID {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("instance %s never discovered peer %s", inst.id, peerID)
}

func waitPeerGone(t *testing.T, inst *drillClusterInst, peerID string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		gone := true
		for _, p := range inst.lc.Mesh().Peers() {
			if p.InstanceID == peerID {
				gone = false
				break
			}
		}
		if gone {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("peer %s still present in %s peers after exit", peerID, inst.id)
}

// handshakedDrillCtx builds a context that has completed the interconnect hello handshake
// (ARCH-003 gate).
func handshakedDrillCtx() context.Context {
	ctx := internaltcp.WithConnectionSession(context.Background(), internaltcp.NewConnectionSession())
	internaltcp.ConnectionSessionFromContext(ctx).Set(internaltcp.ConnectionHandshakeKey, true)
	return ctx
}

// --- Fault 1: coordination store disconnect -> lease draining -> reconnect recovery ---

func TestDrillCluster_CoordinationDisconnect_DrainRecover(t *testing.T) {
	mr := miniredis.RunT(t)
	fake := &fakeLocalDispatcher{}
	a := startDrillClusterAt(t, mr, "inst-coord-a", freeDrillAddr(t), fake)
	b := startDrillClusterAt(t, mr, "inst-coord-b", freeDrillAddr(t), nil)

	// Baseline: both instances are fully ready.
	require.Equal(t, "ok", readyStatus(t, a.svcCtx))
	require.Equal(t, "ok", readyStatus(t, b.svcCtx))

	// Inject: all coordination commands fail (simulating a coordination store disconnect).
	mr.SetError("LOADING coordination store down")

	// Draining: consecutive lease renewal failures cross the TTL window -> lease unavailable ->
	// both instances not_ready.
	require.Eventually(t, func() bool {
		return !a.svcCtx.ClusterReadiness.Snapshot().LeaseHealthy &&
			!b.svcCtx.ClusterReadiness.Snapshot().LeaseHealthy
	}, 10*time.Second, 20*time.Millisecond, "lease must drain after coordination disconnect")

	require.Equal(t, "not_ready", readyStatus(t, a.svcCtx), "coord-down instance A must be drained")
	require.Equal(t, "not_ready", readyStatus(t, b.svcCtx), "coord-down instance B must be drained")

	// Rejection: the coordination layer is unreachable -> forwarding fails to resolve the owner
	// (the request is rejected, not successfully routed).
	_, err := a.lc.Mesh().Forward(context.Background(), "any-agent", &cluster.ForwardedInvoke{FunctionID: "demo.fn"})
	require.Error(t, err, "forward must be rejected while coordination is down")

	// Recovery: the store recovers but the lease has expired -- the Redis member key has TTL'd
	// out, renewal returns lease lost, and runtime does not automatically re-register. Recorded
	// honestly: the only recovery path is a restart with the same ID (reconnect -> re-register
	// with a new epoch).
	mr.SetError("")
	a.stop()
	b.stop()
	a2 := startDrillClusterAt(t, mr, "inst-coord-a", freeDrillAddr(t), fake)
	b2 := startDrillClusterAt(t, mr, "inst-coord-b", freeDrillAddr(t), nil)
	require.Equal(t, "ok", readyStatus(t, a2.svcCtx), "reconnected instance A must be ready")
	require.Equal(t, "ok", readyStatus(t, b2.svcCtx), "reconnected instance B must be ready")

	// Forwarding recovery: the owner reconnects and Claims again -> the peer rediscovers it ->
	// success, side effects grow.
	require.NoError(t, a2.svcCtx.Cluster.Resolver.ClaimOwner(
		context.Background(), "agent-recover", "demo", "prod", a2.id, a2.lc.Epoch(), nil))
	waitForPeer(t, b2, a2.id)
	res, err := b2.svcCtx.Cluster.Mesh.Forward(context.Background(), "agent-recover", &cluster.ForwardedInvoke{
		FunctionID: "demo.fn", Payload: []byte(`{}`),
	})
	require.NoError(t, err)
	require.True(t, res.OK)
	require.Len(t, fake.invokeAgentIDs, 1, "forward must resume after reconnect")
}

// --- Fault 2: interconnect port occupied -> half-joined draining -> recovery ---

func TestDrillCluster_InterconnectPortOccupied_DrainRecover(t *testing.T) {
	mr := miniredis.RunT(t)
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	occupied := busy.Addr().String()

	fake := &fakeLocalDispatcher{}
	a := startDrillClusterAt(t, mr, "inst-ic-a", occupied, fake)
	b := startDrillClusterAt(t, mr, "inst-ic-b", freeDrillAddr(t), nil)

	// Draining: A's interconnect port is occupied -> the listener fails to bind -> half-joined
	// state (joined but interconnect unavailable).
	require.NotNil(t, a.lc, "member still registers even when interconnect port occupied")
	require.Nil(t, a.srv, "interconnect listener must fail to bind on occupied port")
	snap := a.svcCtx.ClusterReadiness.Snapshot()
	require.True(t, snap.Joined)
	require.False(t, snap.InterconnectUp)
	require.False(t, snap.Healthy)
	require.Equal(t, "not_ready", readyStatus(t, a.svcCtx), "port-occupied instance A must be drained")
	require.Equal(t, "ok", readyStatus(t, b.svcCtx), "healthy instance B unaffected")

	// Rejection: the peer B resolves A's owner row and dials A's interconnect address -- A's
	// listener never bound (the port was occupied); after the occupation is released the dial is
	// refused; no side effects may occur.
	require.NoError(t, a.svcCtx.Cluster.Resolver.ClaimOwner(
		context.Background(), "agent-ic", "demo", "prod", a.id, a.lc.Epoch(), nil))
	waitForPeer(t, b, a.id)
	require.NoError(t, busy.Close())
	_, err = b.svcCtx.Cluster.Mesh.Forward(context.Background(), "agent-ic", &cluster.ForwardedInvoke{
		FunctionID: "demo.fn", Payload: []byte(`{}`),
	})
	require.Error(t, err, "forward to drained owner must be rejected")
	require.Empty(t, fake.invokeAgentIDs, "drained owner must not execute side effects")

	// Recovery: after the port is released, restart with the same ID -> the interconnect listener
	// binds successfully -> readyz ok.
	a.stop()
	a2 := startDrillClusterAt(t, mr, "inst-ic-a", occupied, fake)
	require.NotNil(t, a2.srv, "restart on freed port must bind interconnect")
	require.True(t, a2.svcCtx.ClusterReadiness.Snapshot().InterconnectUp)
	require.Equal(t, "ok", readyStatus(t, a2.svcCtx), "restarted instance must be ready")
}

// --- Fault 3: owner exit -> no-route rejection -> reconnect recovery ---

func TestDrillCluster_OwnerExit_NoRouteThenRecover(t *testing.T) {
	mr := miniredis.RunT(t)
	fake := &fakeLocalDispatcher{}
	a := startDrillClusterAt(t, mr, "inst-own-a", freeDrillAddr(t), fake)
	b := startDrillClusterAt(t, mr, "inst-own-b", freeDrillAddr(t), nil)

	require.NoError(t, a.svcCtx.Cluster.Resolver.ClaimOwner(
		context.Background(), "agent-own", "demo", "prod", a.id, a.lc.Epoch(), nil))
	waitForPeer(t, b, a.id)

	// Baseline: forwarding succeeds while the owner is alive, with one local execution on the
	// owner side.
	res, err := b.svcCtx.Cluster.Mesh.Forward(context.Background(), "agent-own", &cluster.ForwardedInvoke{
		FunctionID: "demo.fn", Payload: []byte(`{}`),
	})
	require.NoError(t, err)
	require.True(t, res.OK)
	require.Len(t, fake.invokeAgentIDs, 1, "owner-side invoke must execute once")

	// Owner exit: Resign inside Stop clears the member record.
	a.stop()
	waitPeerGone(t, b, a.id)

	// Rejection: no live owner in the directory -> ErrNoRoute; the side-effect count does not grow.
	_, err = b.svcCtx.Cluster.Mesh.Forward(context.Background(), "agent-own", &cluster.ForwardedInvoke{
		FunctionID: "demo.fn", Payload: []byte(`{}`),
	})
	require.ErrorIs(t, err, cluster.ErrNoRoute, "forward after owner exit must be no-route")
	require.Len(t, fake.invokeAgentIDs, 1, "no side effect while owner is dead")

	// Recovery: the owner restarts with the same ID (epoch increments) and Claims again -> the
	// peer rediscovers it -> success.
	a2 := startDrillClusterAt(t, mr, "inst-own-a", freeDrillAddr(t), fake)
	require.NoError(t, a2.svcCtx.Cluster.Resolver.ClaimOwner(
		context.Background(), "agent-own", "demo", "prod", a2.id, a2.lc.Epoch(), nil))
	waitForPeer(t, b, a2.id)
	res, err = b.svcCtx.Cluster.Mesh.Forward(context.Background(), "agent-own", &cluster.ForwardedInvoke{
		FunctionID: "demo.fn", Payload: []byte(`{}`),
	})
	require.NoError(t, err)
	require.True(t, res.OK)
	require.Len(t, fake.invokeAgentIDs, 2, "owner-side invoke must resume after reconnect")
}

// --- Fault 4: stale epoch -> fencing rejection (0 side effects) -> recovery ---

func TestDrillCluster_StaleEpoch_FencingRejectsThenRecovers(t *testing.T) {
	mr := miniredis.RunT(t)
	fake := &fakeLocalDispatcher{}
	a := startDrillClusterAt(t, mr, "inst-stale-a", freeDrillAddr(t), fake)

	handler := newInterconnectHandler(a.lc, localInvoker{dispatcher: fake})
	current := a.lc.Epoch()

	// Stale epoch (from a zombie owner's perspective): CallerEpoch lags this instance -> NotOwner
	// rejection, and no local execution (side effect) may occur.
	staleBody, err := json.Marshal(cluster.ForwardedInvoke{
		Forwarded: true, CallerEpoch: current - 1,
		AgentID: "agent-stale", FunctionID: "demo.fn", Payload: []byte(`{}`),
	})
	require.NoError(t, err)
	fwdBody, err := handler.Handle(handshakedDrillCtx(), protocol.MsgForwardInvokeReq, 1, staleBody)
	require.NoError(t, err)
	var staleRes cluster.ForwardedResult
	require.NoError(t, json.Unmarshal(fwdBody, &staleRes))
	require.True(t, staleRes.NotOwner, "stale epoch must be fenced out")
	require.False(t, staleRes.OK)
	require.Empty(t, fake.invokeAgentIDs, "fenced request must not reach local invoke")

	// Recovery: the correct epoch is carried -> local execution succeeds, side-effect count grows.
	okBody, err := json.Marshal(cluster.ForwardedInvoke{
		Forwarded: true, CallerEpoch: current,
		AgentID: "agent-stale", FunctionID: "demo.fn", Payload: []byte(`{}`),
	})
	require.NoError(t, err)
	fwdBody, err = handler.Handle(handshakedDrillCtx(), protocol.MsgForwardInvokeReq, 2, okBody)
	require.NoError(t, err)
	var okRes cluster.ForwardedResult
	require.NoError(t, json.Unmarshal(fwdBody, &okRes))
	require.True(t, okRes.OK)
	require.Len(t, fake.invokeAgentIDs, 1, "correct epoch must reach local invoke")
}
