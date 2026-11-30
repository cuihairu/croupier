package ops

// Route-level cases for GET /ops/agents/:agentId/system-info: cache first →
// tunnel live RPC backfill (§10.5: the fingerprint travels with SystemInfo up
// to the API DTO; a warm cache for an offline agent anchors the last known
// info). Previously this route only returned registry label stubs, so the
// fingerprint never reached the API surface.

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/svc"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func sysInfoResp(hostname, fp string) *opsv1.SystemInfo {
	return &opsv1.SystemInfo{
		Hostname:          hostname,
		Os:                "linux",
		Arch:              "amd64",
		CpuCores:          8,
		AgentVersion:      "v2.0.0",
		AgentBinarySha256: fp,
	}
}

func TestOpsAgentSystemInfoLiveAndCached(t *testing.T) {
	store := registry.NewStore()
	for _, agentID := range []string{"agent-1", "agent-2"} {
		require.NoError(t, store.UpsertAgent(&registry.AgentSession{AgentID: agentID, GameID: "demo", Env: "prod"}))
	}
	svcCtx := &svc.ServiceContext{RegistryStore: store, SystemInfoCache: registry.NewSystemInfoCache()}
	ctx := context.Background()

	// Cold cache: tunnel live RPC, fingerprint reaches the DTO with the response.
	setExecCaller(t, "agent-1", &fakeCaller{respFor: map[uint32]proto.Message{
		protocol.MsgGetSystemInfoRequest: sysInfoResp("host-1", "1111111111111111111111111111111111111111111111111111111111111111"),
	}})
	resp, err := opsAgentSystemInfo(ctx, svcCtx, &OpsAgentSystemInfoRequest{AgentID: "agent-1"})
	require.NoError(t, err)
	assert.Equal(t, "host-1", resp.SystemInfo.Hostname)
	assert.Equal(t, "v2.0.0", resp.SystemInfo.AgentVersion)
	assert.Equal(t, "1111111111111111111111111111111111111111111111111111111111111111", resp.SystemInfo.AgentBinarySha256)

	// Warm cache: with a caller that always fails, the cache still hits (no tunnel call is made).
	svcCtx.SystemInfoCache.Set("agent-2", sysInfoResp("host-2", "22222222222222222222222222222222222222222222222222222222222222222"))
	setExecCaller(t, "agent-2", &fakeCaller{errOn: map[uint32]error{
		protocol.MsgGetSystemInfoRequest: assert.AnError,
	}})
	resp2, err := opsAgentSystemInfo(ctx, svcCtx, &OpsAgentSystemInfoRequest{AgentID: "agent-2"})
	require.NoError(t, err)
	assert.Equal(t, "host-2", resp2.SystemInfo.Hostname)
	assert.Equal(t, "22222222222222222222222222222222222222222222222222222222222222222", resp2.SystemInfo.AgentBinarySha256)
}

func TestOpsAgentSystemInfoTunnelError(t *testing.T) {
	store := registry.NewStore()
	svcCtx := &svc.ServiceContext{RegistryStore: store, SystemInfoCache: registry.NewSystemInfoCache()}

	setExecCaller(t, "agent-err", &fakeCaller{errOn: map[uint32]error{
		protocol.MsgGetSystemInfoRequest: assert.AnError,
	}})
	_, err := opsAgentSystemInfo(context.Background(), svcCtx, &OpsAgentSystemInfoRequest{AgentID: "agent-err"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not found")
}

func TestOpsAgentSystemInfoBootTimeFormat(t *testing.T) {
	// bootTime RFC3339 serialization (DTO contract).
	store := registry.NewStore()
	require.NoError(t, store.UpsertAgent(&registry.AgentSession{AgentID: "agent-3", GameID: "demo", Env: "prod"}))
	svcCtx := &svc.ServiceContext{RegistryStore: store, SystemInfoCache: registry.NewSystemInfoCache()}
	info := sysInfoResp("h", "")
	info.BootTime = timestamppb.New(timestamppb.Now().AsTime().Add(-3600))
	svcCtx.SystemInfoCache.Set("agent-3", info)

	resp, err := opsAgentSystemInfo(context.Background(), svcCtx, &OpsAgentSystemInfoRequest{AgentID: "agent-3"})
	require.NoError(t, err)
	assert.NotEmpty(t, resp.SystemInfo.BootTime)
}

func TestOpsAgentSystemInfoRejectsCrossScopeAndUnscopedCache(t *testing.T) {
	store := registry.NewStore()
	require.NoError(t, store.UpsertAgent(&registry.AgentSession{AgentID: "agent-demo", GameID: "demo", Env: "prod"}))
	svcCtx := &svc.ServiceContext{RegistryStore: store, SystemInfoCache: registry.NewSystemInfoCache()}
	svcCtx.SystemInfoCache.Set("ghost", sysInfoResp("ghost-host", "3333333333333333333333333333333333333333333333333333333333333333"))
	scoped := svc.WithGameScope(context.Background(), svc.GameScope{GameID: "demo", Env: "prod"})

	_, err := opsAgentSystemInfo(scoped, svcCtx, &OpsAgentSystemInfoRequest{AgentID: "ghost"})
	require.ErrorContains(t, err, "not found")
	_, err = opsAgentSystemInfo(scoped, svcCtx, &OpsAgentSystemInfoRequest{AgentID: "agent-demo"})
	require.NoError(t, err)

	wrongScope := svc.WithGameScope(context.Background(), svc.GameScope{GameID: "demo", Env: "dev"})
	_, err = opsAgentSystemInfo(wrongScope, svcCtx, &OpsAgentSystemInfoRequest{AgentID: "agent-demo"})
	require.ErrorContains(t, err, "does not belong")
}
