package server

// control_handler.go handleDevopsAllowlistConfig supplementary tests: bad payload, missing wiring,
// session guards (missing id / unknown agent / no game scope), game DB resolution failure degradation,
// config_versions unpublished and published retrieval surfaces, and the handleRequest dispatch arm.

import (
	"context"
	"errors"
	"path/filepath"

	"log/slog"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/testdb"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	gosqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type denyAllResolver struct{}

func (denyAllResolver) Resolve(context.Context, string, string) (context.Context, *gorm.DB, error) {
	return nil, nil, errors.New("game db down")
}

func newAllowlistTestService(t *testing.T) (*ControlService, *registry.Store, *gorm.DB) {
	t.Helper()
	store := registry.NewStore()
	svc := NewControlService(store, nil)
	svc.SetLogger(slog.New(slog.NewTextHandler(&testingWriter{t}, nil)))
	db, err := gorm.Open(gosqlite.Open(filepath.Join(t.TempDir(), "allow.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	testdb.CloseOnCleanup(t, db)
	require.NoError(t, db.AutoMigrate(&model.ConfigVersion{}))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	svc.SetConfigVersionModel(model.NewConfigVersionModel(db))
	return svc, store, db
}

// testingWriter routes slog output to t.Log to avoid interleaved test logs.
type testingWriter struct{ t *testing.T }

func (w *testingWriter) Write(p []byte) (int, error) { return len(p), nil }

func TestHandleDevopsAllowlistConfig_Guards(t *testing.T) {
	svc, store, _ := newAllowlistTestService(t)
	ctx := context.Background()

	// bad payload
	_, err := svc.handleDevopsAllowlistConfig(ctx, []byte("not protobuf"))
	require.ErrorContains(t, err, "unmarshal DevopsAllowlistConfigRequest")

	// agent_id missing
	data, _ := proto.Marshal(&opsv1.DevopsAllowlistConfigRequest{})
	_, err = svc.handleDevopsAllowlistConfig(ctx, data)
	require.ErrorContains(t, err, "agent_id is required")

	// unknown agent session
	data, _ = proto.Marshal(&opsv1.DevopsAllowlistConfigRequest{AgentId: "ghost"})
	_, err = svc.handleDevopsAllowlistConfig(ctx, data)
	require.ErrorContains(t, err, "agent session not found")

	// session missing game scope
	store.UpsertAgent(&registry.AgentSession{AgentID: "scopeless"})
	data, _ = proto.Marshal(&opsv1.DevopsAllowlistConfigRequest{AgentId: "scopeless"})
	_, err = svc.handleDevopsAllowlistConfig(ctx, data)
	require.ErrorContains(t, err, "missing game scope")

	// config model not wired: use a bare service
	bare := &ControlService{logger: slog.Default()}
	data, _ = proto.Marshal(&opsv1.DevopsAllowlistConfigRequest{AgentId: "x"})
	_, err = bare.handleDevopsAllowlistConfig(ctx, data)
	require.ErrorContains(t, err, "config model not configured")
}

func TestHandleDevopsAllowlistConfig_PublishAndDegrade(t *testing.T) {
	svc, store, db := newAllowlistTestService(t)
	ctx := context.Background()
	store.UpsertAgent(&registry.AgentSession{AgentID: "a-1", GameID: "demo", Env: "prod"})
	req := &opsv1.DevopsAllowlistConfigRequest{AgentId: "a-1"}
	data, _ := proto.Marshal(req)

	// no version published -> empty response (ErrRecordNotFound branch does not error)
	respData, err := svc.handleDevopsAllowlistConfig(ctx, data)
	require.NoError(t, err)
	var resp opsv1.DevopsAllowlistConfigResponse
	require.NoError(t, proto.Unmarshal(respData, &resp))
	require.Empty(t, resp.GetVersion())

	// two versions published -> latest is served
	require.NoError(t, db.Create(&model.ConfigVersion{
		Key: devopsAllowlistConfigKey, Version: 3, Value: `{"hosts":["h1"]}`,
		GameID: "demo", Env: "prod",
	}).Error)
	require.NoError(t, db.Create(&model.ConfigVersion{
		Key: devopsAllowlistConfigKey, Version: 7, Value: `{"hosts":["h1","h2"]}`,
		GameID: "demo", Env: "prod",
	}).Error)
	respData, err = svc.handleDevopsAllowlistConfig(ctx, data)
	require.NoError(t, err)
	require.NoError(t, proto.Unmarshal(respData, &resp))
	require.Equal(t, "7", resp.GetVersion())
	require.Contains(t, resp.GetAllowlistJson(), "h2")

	// other scopes do not see this publication
	store.UpsertAgent(&registry.AgentSession{AgentID: "a-2", GameID: "other", Env: "prod"})
	data2, _ := proto.Marshal(&opsv1.DevopsAllowlistConfigRequest{AgentId: "a-2"})
	respData, err = svc.handleDevopsAllowlistConfig(ctx, data2)
	require.NoError(t, err)
	require.NoError(t, proto.Unmarshal(respData, &resp))
	require.Empty(t, resp.GetVersion())

	// game DB resolution failure -> degraded to empty response, no error
	svc.SetGameDBResolver(denyAllResolver{})
	respData, err = svc.handleDevopsAllowlistConfig(ctx, data)
	require.NoError(t, err)
	require.NoError(t, proto.Unmarshal(respData, &resp))
	require.Empty(t, resp.GetVersion())

	// table dropped (non-notfound error) -> likewise degraded to empty response
	require.NoError(t, db.Migrator().DropTable("config_versions"))
	respData, err = svc.handleDevopsAllowlistConfig(ctx, data)
	require.NoError(t, err)
	require.NoError(t, proto.Unmarshal(respData, &resp))
	require.Empty(t, resp.GetVersion())
}

func TestHandleRequestRoutesDevopsAllowlistConfig(t *testing.T) {
	svc, store, _ := newAllowlistTestService(t)
	store.UpsertAgent(&registry.AgentSession{AgentID: "a-1", GameID: "demo", Env: "prod"})
	data, _ := proto.Marshal(&opsv1.DevopsAllowlistConfigRequest{AgentId: "a-1"})
	resp, err := svc.handleRequest(context.Background(), protocol.MsgDevopsAllowlistConfigRequest, data)
	require.NoError(t, err)
	require.NotNil(t, resp)
}
