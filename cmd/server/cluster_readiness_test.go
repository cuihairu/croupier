package main

import (
	"context"
	"net"
	"testing"

	"github.com/cuihairu/croupier/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ARCH-004: the cluster.enabled startup degradation path must record the
// degradation fact in the readiness surface for /readyz decisions and /healthz
// cluster component observation.

// db store configured but DB missing -> degradation fact recorded in readiness
// (not joined + degradation reason).
func TestStartCluster_ReadinessDegradeNoCoordination(t *testing.T) {
	svcCtx := newClusterSvcCtx(t)
	svcCtx.DB = nil

	c := &config.Config{}
	c.Cluster = config.ClusterConfig{Enabled: true, InstanceID: "server-no-db", Store: "db"}

	lc, srv := startCluster(context.Background(), c, svcCtx)
	assert.Nil(t, lc)
	assert.Nil(t, srv)
	require.NotNil(t, svcCtx.ClusterReadiness)
	snap := svcCtx.ClusterReadiness.Snapshot()
	assert.False(t, snap.Joined)
	assert.Contains(t, snap.Degraded, "db unavailable")
}

// advertiseAddr empty -> cluster.Start refuses -> degradation fact recorded in readiness.
func TestStartCluster_ReadinessEmptyAdvertiseAddr(t *testing.T) {
	svcCtx := newClusterSvcCtx(t)
	c := &config.Config{}
	c.Cluster = config.ClusterConfig{Enabled: true, InstanceID: "server-no-addr", Store: "db"}

	lc, srv := startCluster(context.Background(), c, svcCtx)
	assert.Nil(t, lc)
	assert.Nil(t, srv)
	require.NotNil(t, svcCtx.ClusterReadiness)
	snap := svcCtx.ClusterReadiness.Snapshot()
	assert.False(t, snap.Joined)
	assert.Contains(t, snap.Degraded, "advertiseAddr")
}

// Interconnect listen port occupied -> member joined but interconnect unavailable
// (half-joined state, /readyz returns 503).
func TestStartCluster_ReadinessInterconnectDown(t *testing.T) {
	svcCtx := newClusterSvcCtx(t)
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = busy.Close() })

	c := &config.Config{}
	c.Cluster = config.ClusterConfig{
		Enabled:       true,
		InstanceID:    "server-ic-down",
		Store:         "db",
		AdvertiseAddr: busy.Addr().String(),
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	lc, srv := startCluster(ctx, c, svcCtx)
	require.NotNil(t, lc)
	assert.Nil(t, srv)
	require.NotNil(t, svcCtx.ClusterReadiness)
	snap := svcCtx.ClusterReadiness.Snapshot()
	assert.True(t, snap.Joined, "member registered")
	assert.False(t, snap.InterconnectUp, "listener failed to bind")
	assert.Contains(t, snap.InterconnectErr, "in use")
	assert.False(t, snap.Healthy)

	stopCluster(t, lc, nil)
}

// db store healthy path: member registered + interconnect listener bound -> readiness fully green.
func TestStartCluster_ReadinessHealthy(t *testing.T) {
	svcCtx := newClusterSvcCtx(t)
	c := &config.Config{}
	c.Cluster = config.ClusterConfig{
		Enabled:       true,
		InstanceID:    "server-ready",
		Store:         "db",
		AdvertiseAddr: "127.0.0.1:0",
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	lc, srv := startCluster(ctx, c, svcCtx)
	require.NotNil(t, lc)
	require.NotNil(t, srv)
	require.NotNil(t, svcCtx.ClusterReadiness)

	snap := svcCtx.ClusterReadiness.Snapshot()
	assert.True(t, snap.Joined)
	assert.True(t, snap.InterconnectUp)
	assert.True(t, snap.Healthy)

	stopCluster(t, lc, srv)
}

// Lease window consistent with heartbeat/TTL: the readiness surface is built
// from the config as normalized by startCluster.
func TestStartCluster_ReadinessWindowFromConfig(t *testing.T) {
	svcCtx := newClusterSvcCtx(t)
	c := &config.Config{}
	c.Cluster = config.ClusterConfig{
		Enabled:           true,
		InstanceID:        "server-window",
		Store:             "db",
		AdvertiseAddr:     "127.0.0.1:0",
		HeartbeatInterval: "1s",
		LeaseTTL:          "2s",
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	lc, srv := startCluster(ctx, c, svcCtx)
	require.NotNil(t, lc)
	require.NotNil(t, srv)

	// Normalized config 1s/2s: two consecutive failures (2s >= 2s window) mark
	// the lease unavailable.
	svcCtx.ClusterReadiness.RenewFail(assert.AnError)
	assert.True(t, svcCtx.ClusterReadiness.Snapshot().LeaseHealthy)
	svcCtx.ClusterReadiness.RenewFail(assert.AnError)
	assert.False(t, svcCtx.ClusterReadiness.Snapshot().LeaseHealthy)

	stopCluster(t, lc, srv)
}
