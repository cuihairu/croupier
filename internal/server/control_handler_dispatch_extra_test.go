package server

// control_handler.go supplementary tests: handleRequest dispatch cases (alert event/probe
// event/capture gates/probe DB targets), deserialize-failure passthrough of
// normalize{Alert,Probe,Metric}Event, missing params and config_versions read-failure
// degradation for capture gates / probe policy / synthetics / devops allowlist, synthetics
// missing-scope rejection and game-db resolution success/failure states, devops allowlist
// game-db resolution success path, probe DB targets db_sources read failure, capture alert
// persist failure, probe event persist failure, SetProbeLifecycleModel nil guard,
// runTaskWatchdog reap success/failure states, StartBackgroundTasks taskWatchdogLoop wiring
// and zero-interval fallback, probe diagnostic-ring clock fallback.
//
// Honestly skipped (not triggerable): proto.Marshal failure branches (657/1196/1306, not
// triggerable for valid pb messages), deriveProbeDBTargets marshal fallback (1018) and
// devops empty-set fallback (973) - target payloads only hold scalar fields, noted as such.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	"github.com/cuihairu/croupier/pkg/protocol"
	gosqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// dispatchTestDB is a single-connection :memory: DB for all surfaces
// (config_versions/alerts/probe_events/db_sources); tests drop tables to simulate faults.
func dispatchTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(gosqlite.Open("file:"+t.Name()+"?mode=memory&cache=private"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.ConfigVersion{}, &model.Alert{}, &model.ProbeEvent{}, &model.DBSource{}))
	return db
}

// dispatchSvc builds a full-model ControlService (registry has a capture-01 session).
func dispatchSvc(t *testing.T) (*ControlService, *gorm.DB) {
	t.Helper()
	db := dispatchTestDB(t)
	svc := NewControlService(reg.NewStore(), nil)
	svc.SetConfigVersionModel(model.NewConfigVersionModel(db))
	svc.SetAlertModel(model.NewAlertModel(db))
	svc.SetProbeEventModel(model.NewProbeEventModel(db))
	svc.SetDBSourceModel(model.NewDBSourceModel(db))
	seedCaptureAgent(t, svc, "capture-01", "demo", "prod")
	return svc, db
}

// seedConfigVersion inserts one scoped config version (namespace=ops wire contract).
func seedConfigVersion(t *testing.T, db *gorm.DB, key, value string, version int) {
	t.Helper()
	require.NoError(t, db.Create(&model.ConfigVersion{
		Key: key, Version: version, Value: value, GameID: "demo", Env: "prod", Namespace: "ops",
	}).Error)
}

// hitReport returns a legal capture rule hit report.
func hitReport() *opsv1.CaptureRuleHitReport {
	return &opsv1.CaptureRuleHitReport{
		AgentId: "capture-01", GameId: "demo", Env: "prod",
		Rule: "item-ledger", Severity: "warn", Table: "game.items",
		Key: "42", Detail: "no ledger credit", Gtid: "1-2-33", EventOp: "update",
		EventTsUnixMs: 1760000000000,
	}
}

func TestHandleRequestDispatchCases(t *testing.T) {
	svc, db := dispatchSvc(t)
	ctx := context.Background()

	// capture rule hit (MsgAlertEventRequest) -> persisted + accepted ack
	resp, err := svc.handleRequest(ctx, protocol.MsgAlertEventRequest, mustProto(t, hitReport()))
	require.NoError(t, err)
	ack := &opsv1.CaptureRuleHitAck{}
	require.NoError(t, proto.Unmarshal(resp, ack))
	require.True(t, ack.GetAccepted())
	require.False(t, ack.GetDuplicate())

	// probe one-way event (MsgAlertEvent)
	_, err = svc.handleRequest(ctx, protocol.MsgAlertEvent,
		marshalAlertEvent(t, probeWindowEvent("redis:6379", "unavailable", 1000, 0, 0)))
	require.NoError(t, err)

	// capture gates pull (MsgCaptureConfigRequest)
	seedConfigVersion(t, db, captureConfigKey, `{"reconcile":{"rules":[]}}`, 5)
	resp, err = svc.handleRequest(ctx, protocol.MsgCaptureConfigRequest,
		mustProto(t, &opsv1.CaptureGatesConfigRequest{AgentId: "capture-01"}))
	require.NoError(t, err)
	gates := &opsv1.CaptureGatesConfigResponse{}
	require.NoError(t, proto.Unmarshal(resp, gates))
	require.Equal(t, "5", gates.GetVersion())

	// probe DB targets pull (MsgProbeDBTargetsRequest)
	resp, err = svc.handleRequest(ctx, protocol.MsgProbeDBTargetsRequest,
		mustProto(t, &opsv1.ProbeDBTargetsConfigRequest{AgentId: "capture-01"}))
	require.NoError(t, err)
	targets := &opsv1.ProbeDBTargetsConfigResponse{}
	require.NoError(t, proto.Unmarshal(resp, targets))

	// unrecognized message type
	_, err = svc.handleRequest(ctx, 0xFFFFFF, []byte{1})
	require.ErrorContains(t, err, "unknown message type")
}

func TestNormalizeAgentEventsUnmarshalErrors(t *testing.T) {
	svc, _ := dispatchSvc(t)
	identity := &AgentIdentity{AgentID: "capture-01", GameID: "demo", Env: "prod"}

	_, err := svc.handleAlertEventAsAgent(context.Background(), []byte("junk"), identity)
	require.ErrorContains(t, err, "unmarshal CaptureRuleHitReport")

	_, err = svc.handleProbeEventAsAgent(context.Background(), []byte("junk"), identity)
	require.ErrorContains(t, err, "unmarshal AlertEvent")

	_, err = svc.handleMetricEventAsAgent(context.Background(), []byte("junk"), identity)
	require.ErrorContains(t, err, "unmarshal MetricsReport")
}

func TestCaptureConfigParamAndReadFailBranches(t *testing.T) {
	svc, db := dispatchSvc(t)
	ctx := context.Background()

	// deserialization failure
	_, err := svc.handleRequest(ctx, protocol.MsgCaptureConfigRequest, []byte("junk"))
	require.ErrorContains(t, err, "unmarshal CaptureGatesConfigRequest")

	// missing agent_id
	_, err = svc.handleCaptureConfig(ctx, mustProto(t, &opsv1.CaptureGatesConfigRequest{}))
	require.ErrorContains(t, err, "agent_id is required")

	// session not found
	_, err = svc.handleCaptureConfig(ctx, mustProto(t, &opsv1.CaptureGatesConfigRequest{AgentId: "ghost"}))
	require.ErrorContains(t, err, "agent session not found: ghost")

	// config_versions read failure -> degrade to empty version (no cadence break)
	require.NoError(t, db.Migrator().DropTable("config_versions"))
	resp, err := svc.handleCaptureConfig(ctx, mustProto(t, &opsv1.CaptureGatesConfigRequest{AgentId: "capture-01"}))
	require.NoError(t, err, "read failure must degrade to empty version, not channel error")
	require.Empty(t, resp)
}

func TestProbePolicyUnmarshalAndReadFail(t *testing.T) {
	svc, db := dispatchSvc(t)
	ctx := context.Background()

	_, err := svc.handleProbePolicyConfig(ctx, []byte("junk"))
	require.ErrorContains(t, err, "unmarshal ProbePolicyConfigRequest")

	// session not found -> error passthrough
	_, err = svc.handleProbePolicyConfig(ctx,
		mustProto(t, &opsv1.ProbePolicyConfigRequest{AgentId: "ghost"}))
	require.ErrorContains(t, err, "agent session not found: ghost")

	// config_versions read failure -> empty version degradation
	require.NoError(t, db.Migrator().DropTable("config_versions"))
	resp, err := svc.handleProbePolicyConfig(ctx,
		mustProto(t, &opsv1.ProbePolicyConfigRequest{AgentId: "capture-01"}))
	require.NoError(t, err)
	require.Empty(t, resp)
}

func TestSyntheticsScopeResolveAndReadFail(t *testing.T) {
	svc, db := dispatchSvc(t)
	ctx := context.Background()

	// deserialization failure
	_, err := svc.handleSyntheticsTargetsConfig(ctx, []byte("junk"))
	require.ErrorContains(t, err, "unmarshal SyntheticsTargetsConfigRequest")

	// session missing scope
	svc.registry.Mu().Lock()
	svc.registry.AgentsUnsafe()["scopeless"] = &reg.AgentSession{AgentID: "scopeless", GameID: "demo", Env: " "}
	svc.registry.Mu().Unlock()
	_, err = svc.handleSyntheticsTargetsConfig(ctx,
		mustProto(t, &opsv1.SyntheticsTargetsConfigRequest{AgentId: "scopeless"}))
	require.ErrorContains(t, err, "missing game scope")

	// game-db resolution failure -> degrade to empty targets (keep last-good)
	svc.SetGameDBResolver(stubGameDBs{err: errors.New("game db down")})
	resp, err := svc.handleSyntheticsTargetsConfig(ctx,
		mustProto(t, &opsv1.SyntheticsTargetsConfigRequest{AgentId: "capture-01"}))
	require.NoError(t, err)
	require.Empty(t, resp)
	svc.SetGameDBResolver(nil)

	// game-db resolution success path (dbCtx switches to the resolved ctx) + hits the config version
	seedConfigVersion(t, db, syntheticsTargetsConfigKey, `[{"name":"lobby","target":"10.0.0.9:80"}]`, 2)
	svc.SetGameDBResolver(stubGameDBs{ctx: ctx})
	resp, err = svc.handleSyntheticsTargetsConfig(ctx,
		mustProto(t, &opsv1.SyntheticsTargetsConfigRequest{AgentId: "capture-01"}))
	require.NoError(t, err)
	syn := &opsv1.SyntheticsTargetsConfigResponse{}
	require.NoError(t, proto.Unmarshal(resp, syn))
	require.Equal(t, "2", syn.GetVersion())
	svc.SetGameDBResolver(nil)

	// config_versions read failure -> empty version degradation
	require.NoError(t, db.Migrator().DropTable("config_versions"))
	resp, err = svc.handleSyntheticsTargetsConfig(ctx,
		mustProto(t, &opsv1.SyntheticsTargetsConfigRequest{AgentId: "capture-01"}))
	require.NoError(t, err)
	require.Empty(t, resp)
}

func TestDevopsAllowlistResolveAndReadFail(t *testing.T) {
	svc, db := dispatchSvc(t)
	ctx := context.Background()

	// game-db resolution success path + hits the allowlist config version
	seedConfigVersion(t, db, devopsAllowlistConfigKey, `[{"user":"alice"}]`, 4)
	svc.SetGameDBResolver(stubGameDBs{ctx: ctx})
	resp, err := svc.handleDevopsAllowlistConfig(ctx,
		mustProto(t, &opsv1.DevopsAllowlistConfigRequest{AgentId: "capture-01"}))
	require.NoError(t, err)
	list := &opsv1.DevopsAllowlistConfigResponse{}
	require.NoError(t, proto.Unmarshal(resp, list))
	require.Equal(t, "4", list.GetVersion())
	svc.SetGameDBResolver(nil)

	// read failure -> empty config degradation
	require.NoError(t, db.Migrator().DropTable("config_versions"))
	resp, err = svc.handleDevopsAllowlistConfig(ctx,
		mustProto(t, &opsv1.DevopsAllowlistConfigRequest{AgentId: "capture-01"}))
	require.NoError(t, err)
	require.Empty(t, resp)
}

func TestProbeDBTargetsReadFail(t *testing.T) {
	svc, db := dispatchSvc(t)

	require.NoError(t, db.Migrator().DropTable("db_sources"))
	_, err := svc.handleProbeDBTargets(context.Background(),
		mustProto(t, &opsv1.ProbeDBTargetsConfigRequest{AgentId: "capture-01"}))
	require.ErrorContains(t, err, "read db sources")
}

func TestCaptureAlertPersistError(t *testing.T) {
	svc, db := dispatchSvc(t)
	require.NoError(t, db.Migrator().DropTable("alerts"))
	_, err := svc.handleAlertEvent(context.Background(), mustProto(t, hitReport()))
	require.ErrorContains(t, err, "persist capture alert")
}

func TestProbeEventPersistError(t *testing.T) {
	svc, db := dispatchSvc(t)
	require.NoError(t, db.Migrator().DropTable("probe_events"))
	_, err := svc.handleProbeEvent(context.Background(),
		marshalAlertEvent(t, probeWindowEvent("redis:6379", "unavailable", 1000, 0, 0)))
	require.ErrorContains(t, err, "persist probe event")
}

func TestSetProbeLifecycleModelNilGuard(t *testing.T) {
	svc, _ := dispatchSvc(t)
	svc.SetProbeLifecycleModel(nil) // must not panic
}

// stubReaper is a watchdog reaper stand-in: err != nil always fails, otherwise returns n.
type stubReaper struct {
	n   int64
	err error
}

func (f stubReaper) ReapStale(context.Context, time.Duration, string, string) (int64, error) {
	return f.n, f.err
}

func TestRunTaskWatchdogReapError(t *testing.T) {
	svc, _ := dispatchSvc(t)

	// no reaper wired -> return directly
	svc.runTaskWatchdog()

	// reap failure only logs, must not panic
	svc.SetTaskReaper(stubReaper{err: errors.New("task db down")}, time.Second)
	svc.runTaskWatchdog()

	// reap hit -> logs Info
	svc.SetTaskReaper(stubReaper{n: 3}, time.Second)
	svc.runTaskWatchdog()
}

func TestStartBackgroundTasksSpawnsWatchdog(t *testing.T) {
	svc, _ := dispatchSvc(t)
	svc.SetTaskReaper(stubReaper{}, time.Second)
	// zeroing the interval directly -> taskWatchdogLoop zero-interval fallback branch
	svc.mu.Lock()
	svc.watchdogInterval = 0
	svc.mu.Unlock()
	svc.StartBackgroundTasks()
	svc.Stop()
}

// stubGameDBs is a game-db resolver stand-in: passes the injected ctx on success, returns err on failure.
type stubGameDBs struct {
	ctx context.Context
	err error
}

func (s stubGameDBs) Resolve(ctx context.Context, gameID, env string) (context.Context, *gorm.DB, error) {
	if s.err != nil {
		return nil, nil, s.err
	}
	return s.ctx, nil, nil
}

func TestProbeEventSinkClockFallback(t *testing.T) {
	// now not injected -> bare time.Now fallback
	sink := &probeEventSink{}
	require.False(t, sink.clock().IsZero())
}
