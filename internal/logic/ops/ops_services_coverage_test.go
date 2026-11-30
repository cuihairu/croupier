// Coverage target: the full OpsServices path of the logic/ops package (permission pass +
// server/agent aggregation) and the proto.Marshal failure branch of OpsClientWrapper.ReportMetrics.
package ops

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/svc"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// newOpsPermSvcCtx builds a sqlite context with an admin user/role/permissions so that
// RequireAnyPermission passes (see internal/logic/utils/permission_guard_test.go).
func newOpsPermSvcCtx(t *testing.T) *svc.ServiceContext {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, model.AutoMigrate(db))

	adminModel := model.NewAdminModel(db)
	roleModel := model.NewRoleModel(db)

	admin := &model.Admin{Username: "ops-admin", Status: 1}
	require.NoError(t, adminModel.Create(context.Background(), admin, "pass1234"))
	role := &model.Role{Name: "ops-admin", Description: "ops"}
	require.NoError(t, roleModel.Create(context.Background(), role))
	require.NoError(t, adminModel.AssignRole(context.Background(), admin.ID, role.ID))
	require.NoError(t, roleModel.ReplacePermissions(context.Background(), role.ID, []string{"ops:read"}))

	return &svc.ServiceContext{
		DB:              db,
		AdminModel:      adminModel,
		RoleModel:       roleModel,
		PermissionModel: model.NewPermissionModel(db),
	}
}

func TestOpsServicesLogic_OpsServices_FullPath(t *testing.T) {
	svcCtx := newOpsPermSvcCtx(t)
	store := registry.NewStore()

	// Healthy agent: with providers / labels / functions.
	_ = store.UpsertAgent(&registry.AgentSession{
		AgentID:  "agent-healthy",
		Addr:     "10.0.0.1:19090",
		GameID:   "demo",
		Env:      "prod",
		Version:  "v1.2.3",
		Region:   "cn-north",
		Zone:     "zone-a",
		ExpireAt: time.Now().Add(time.Minute),
		LastSeen: time.Now(),
		Labels:   map[string]string{"os": "linux"},
		Functions: map[string]registry.FunctionMeta{
			"fn.enabled":  {Enabled: true},
			"fn.disabled": {Enabled: false},
		},
		Providers: []registry.ProviderSession{
			{
				ProviderID:   "provider-1",
				Addr:         "10.0.0.1:8081",
				Version:      "v1",
				LastSeenUnix: time.Now().Unix(),
				FunctionIDs:  []string{"fn.enabled", "fn.disabled"},
			},
		},
	})

	// Expired agent (ExpireAt already in the past).
	_ = store.UpsertAgent(&registry.AgentSession{
		AgentID:  "agent-expired",
		ExpireAt: time.Now().Add(-time.Hour),
		LastSeen: time.Now().Add(-2 * time.Hour),
		Labels:   nil,
	})

	// Blank AgentID is skipped; zero LastSeen falls back to ExpireAt.
	_ = store.UpsertAgent(&registry.AgentSession{
		AgentID:  "   ",
		ExpireAt: time.Now().Add(time.Minute),
	})
	_ = store.UpsertAgent(&registry.AgentSession{
		AgentID:  "agent-nolastseen",
		ExpireAt: time.Now().Add(time.Minute),
		LastSeen: time.Time{},
	})

	svcCtx.Config = config.Config{
		Server: config.ServerConfig{Host: "0.0.0.0", Port: 18780},
		Region: "cn-north",
		Zone:   "zone-a",
		Labels: map[string]string{"team": "platform"},
	}
	svcCtx.ServerVersion = "v9.9.9"
	svcCtx.StartTime = time.Now()
	svcCtx.RegistryStore = store

	ctx := context.WithValue(context.Background(), "username", "ops-admin")
	logic := NewOpsServicesLogic(ctx, svcCtx)
	resp, err := logic.OpsServices(&OpsServicesRequest{})
	require.NoError(t, err)

	// server + 3 valid agents (blank IDs skipped).
	require.Len(t, resp.Services, 4)
	assert.Equal(t, 4, resp.Total)

	var server, healthy, expired, noLast *OpsServiceItem
	for i := range resp.Services {
		switch resp.Services[i].ID {
		case "server":
			server = &resp.Services[i]
		case "agent-healthy":
			healthy = &resp.Services[i]
		case "agent-expired":
			expired = &resp.Services[i]
		case "agent-nolastseen":
			noLast = &resp.Services[i]
		}
	}

	require.NotNil(t, server)
	assert.Equal(t, "localhost:18780", server.Address) // 0.0.0.0 → localhost
	assert.Equal(t, "v9.9.9", server.Version)
	assert.Equal(t, "platform", server.Labels["team"])
	assert.NotEmpty(t, server.LastSeen)

	require.NotNil(t, healthy)
	assert.Equal(t, "healthy", healthy.Status)
	assert.Equal(t, "agent", healthy.Type)
	assert.Equal(t, 1, healthy.FunctionsCount) // count enabled functions only
	require.NotNil(t, healthy.Metadata)
	assert.Equal(t, 1, healthy.Metadata.ProcessesCount)
	assert.Equal(t, "provider-1", healthy.Metadata.Processes[0].ServiceID)
	assert.Equal(t, 2, healthy.Metadata.Processes[0].Functions)

	require.NotNil(t, expired)
	assert.Equal(t, "expired", expired.Status)
	assert.NotNil(t, expired.Labels) // nil labels normalized to an empty map

	require.NotNil(t, noLast)
	assert.NotEmpty(t, noLast.LastSeen) // zero LastSeen falls back to ExpireAt-30s

	// Address format when the host is not 0.0.0.0.
	svcCtx.Config.Server.Host = "10.1.2.3"
	resp2, err := logic.OpsServices(&OpsServicesRequest{})
	require.NoError(t, err)
	assert.Equal(t, "10.1.2.3:18780", resp2.Services[0].Address)
}

// TestOpsServicesLogic_StatusTwoStates mirrors the design debt: ttlAndHealth's healthy ≡ ttl>0
// (no independent health signal). The original `else if !healthy { status = "unhealthy" }` branch
// was unreachable because healthy is always true when ttl>0, and has been removed. status now has
// only two states, healthy/expired: ExpireAt in the future → healthy; ExpireAt in the past or
// zero → expired; sessions with a blank AgentID are skipped in the loop and produce no service entry.
func TestOpsServicesLogic_StatusTwoStates(t *testing.T) {
	svcCtx := newOpsPermSvcCtx(t)
	store := registry.NewStore()

	_ = store.UpsertAgent(&registry.AgentSession{
		AgentID:  "agent-past",
		ExpireAt: time.Now().Add(-time.Hour),
	})
	_ = store.UpsertAgent(&registry.AgentSession{
		AgentID:  "agent-future",
		ExpireAt: time.Now().Add(time.Hour),
	})
	_ = store.UpsertAgent(&registry.AgentSession{
		AgentID: "agent-zeroexpire", // zero ExpireAt → ttlAndHealth returns (0,false)
	})
	// Blank AgentID is skipped by the loop.
	_ = store.UpsertAgent(&registry.AgentSession{
		AgentID:  "  ",
		ExpireAt: time.Now().Add(time.Hour),
	})

	svcCtx.Config = config.Config{
		Server: config.ServerConfig{Host: "localhost", Port: 18780},
	}
	svcCtx.ServerVersion = "v9.9.9"
	svcCtx.StartTime = time.Now()
	svcCtx.RegistryStore = store

	ctx := context.WithValue(context.Background(), "username", "ops-admin")
	logic := NewOpsServicesLogic(ctx, svcCtx)
	resp, err := logic.OpsServices(&OpsServicesRequest{})
	require.NoError(t, err)

	statusByID := make(map[string]string, len(resp.Services))
	for _, svcItem := range resp.Services {
		statusByID[svcItem.ID] = svcItem.Status
		// The unhealthy state is unreachable: no entry should ever report that value again.
		assert.NotEqual(t, "unhealthy", svcItem.Status, "service %s status = unhealthy", svcItem.ID)
	}

	assert.Equal(t, "expired", statusByID["agent-past"])
	assert.Equal(t, "healthy", statusByID["agent-future"])
	assert.Equal(t, "expired", statusByID["agent-zeroexpire"])
	// Blank AgentID skipped; only server + 3 agents remain.
	assert.Len(t, resp.Services, 4)
}

func TestOpsServicesLogic_OpsServices_PermissionDenied(t *testing.T) {
	svcCtx := newOpsPermSvcCtx(t)
	// The role only grants ops:read, but the user does not exist here → a 401-class error.
	logic := NewOpsServicesLogic(context.WithValue(context.Background(), "username", "ghost"), svcCtx)
	_, err := logic.OpsServices(&OpsServicesRequest{})
	require.Error(t, err)
}

func TestOpsClientWrapper_ReportMetrics_MarshalError(t *testing.T) {
	wrapper := &OpsClientWrapper{caller: &opsTestCaller{responses: map[uint32][]byte{}}}
	// proto.Marshal fails when a proto3 string field contains invalid UTF-8.
	_, err := wrapper.ReportMetrics(context.Background(), &opsv1.MetricsReport{
		AgentId: "\xff\xfe",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "marshal metrics report failed")
}

var _ = fmt.Sprintf
