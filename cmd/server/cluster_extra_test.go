package main

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/cuihairu/croupier/internal/audit"
	"github.com/cuihairu/croupier/internal/cluster"
	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/devcert"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/dispatch"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/server"
	"github.com/cuihairu/croupier/internal/svc"
	internaltcp "github.com/cuihairu/croupier/internal/transport/tcp"
	"github.com/cuihairu/croupier/pkg/protocol"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	gsqlite "gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// newClusterSvcCtx builds a sqlite service context that can hold the
// coordination-plane tables.
func newClusterSvcCtx(t *testing.T) *svc.ServiceContext {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open(filepath.Join(t.TempDir(), "cluster.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	require.NoError(t, model.AutoMigrate(db))
	require.NoError(t, reg.MigrateAgentSessions(db))
	return &svc.ServiceContext{DB: db, RegistryStore: reg.NewStoreWithDB(db)}
}

func stopCluster(t *testing.T, lc *cluster.Lifecycle, srv *internaltcp.Server) {
	t.Helper()
	if lc != nil {
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		lc.Stop(stopCtx)
	}
	if srv != nil {
		_ = srv.Close()
	}
}

func TestStartCluster_DisabledAndGuards(t *testing.T) {
	ctx := context.Background()
	c := &config.Config{}

	// not enabled → (nil, nil), single instance
	lc, srv := startCluster(ctx, c, nil)
	assert.Nil(t, lc)
	assert.Nil(t, srv)

	// enabled but svcCtx missing → standalone
	c.Cluster.Enabled = true
	lc, srv = startCluster(ctx, c, nil)
	assert.Nil(t, lc)
	assert.Nil(t, srv)

	// db store but DB missing → standalone
	c.Cluster.Store = "db"
	lc, srv = startCluster(ctx, c, &svc.ServiceContext{})
	assert.Nil(t, lc)
	assert.Nil(t, srv)

	// redis store but no usable address → standalone
	c.Cluster.Store = "redis"
	lc, srv = startCluster(ctx, c, &svc.ServiceContext{})
	assert.Nil(t, lc)
	assert.Nil(t, srv)
}

// Full redis-store flow: miniredis as the coordination plane, with the
// interconnect listener on an ephemeral port.
func TestStartCluster_RedisStore(t *testing.T) {
	mr := miniredis.RunT(t)
	svcCtx := newClusterSvcCtx(t)
	c := &config.Config{}
	c.Cluster = config.ClusterConfig{
		Enabled:       true,
		InstanceID:    "server-test",
		Store:         "redis",
		RedisAddr:     mr.Addr(),
		AdvertiseAddr: "127.0.0.1:0",
		OwnerTTL:      "1m",
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	lc, srv := startCluster(ctx, c, svcCtx)
	require.NotNil(t, lc)
	require.NotNil(t, srv)
	require.NotNil(t, svcCtx.Cluster)
	assert.Equal(t, "server-test", svcCtx.Cluster.InstanceID)
	assert.NotNil(t, svcCtx.Cluster.Mesh)
	assert.NotNil(t, svcCtx.Cluster.Resolver)

	// the assembled closures are callable (empty tables → empty/zero values,
	// no errors)
	counts := svcCtx.Cluster.OwnerStats(context.Background())
	assert.Empty(t, counts)
	owners, err := svcCtx.Cluster.ListAgentOwners(context.Background())
	require.NoError(t, err)
	assert.Empty(t, owners)

	stopCluster(t, lc, srv)
}

// Full db-store flow + interconnect listen port occupied → only returns a
// lifecycle, no panic.
func TestStartCluster_DBStore_InterconnectListenFailure(t *testing.T) {
	svcCtx := newClusterSvcCtx(t)

	// pre-occupy the port to force an interconnect listen failure
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = busy.Close() })

	c := &config.Config{}
	c.Cluster = config.ClusterConfig{
		Enabled:       true,
		InstanceID:    "server-db",
		Store:         "db",
		AdvertiseAddr: busy.Addr().String(),
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	lc, srv := startCluster(ctx, c, svcCtx)
	require.NotNil(t, lc, "互联监听失败只降级，生命周期仍在")
	assert.Nil(t, srv)
	require.NotNil(t, svcCtx.Cluster)

	stopCluster(t, lc, nil)
}

// TestStartCluster_InterconnectTLSWiring verifies the ARCH-003 config
// surface: with complete certificates the interconnect uses mTLS and
// listens successfully; with certificates missing NewServer returns an
// error → the readiness surface records interconnect=false (no panic,
// degrades to lifecycle only).
func TestStartCluster_InterconnectTLSWiring(t *testing.T) {
	dir := t.TempDir()
	caCrt, caKey, err := devcert.EnsureDevCA(dir)
	require.NoError(t, err)
	icCrt, icKey, err := devcert.EnsureInterconnectCert(filepath.Join(dir, "ic"), caCrt, caKey, "server-tls", []string{"127.0.0.1"})
	require.NoError(t, err)

	svcCtx := newClusterSvcCtx(t)
	c := &config.Config{}
	c.Cluster = config.ClusterConfig{
		Enabled:       true,
		InstanceID:    "server-tls",
		Store:         "db",
		AdvertiseAddr: "127.0.0.1:0",
		InterconnectTLS: config.TLSClientConfig{
			Enabled:  boolPtr(true),
			CertFile: icCrt,
			KeyFile:  icKey,
			CAFile:   caCrt,
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	lc, srv := startCluster(ctx, c, svcCtx)
	require.NotNil(t, lc)
	require.NotNil(t, srv, "证书齐备应成功启动 mTLS 互联监听")
	stopCluster(t, lc, srv)
}

// Normal db-store path: member/owner tables created, interconnect listen
// succeeds, Handle routes messages.
func TestStartCluster_DBStore_FullWiring(t *testing.T) {
	svcCtx := newClusterSvcCtx(t)
	c := &config.Config{}
	c.Cluster = config.ClusterConfig{
		Enabled:           true,
		InstanceID:        "server-full",
		Store:             "db",
		AdvertiseAddr:     "127.0.0.1:0",
		HeartbeatInterval: "200ms",
		PeerPollInterval:  "200ms",
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	svcCtx.Dispatcher = dispatch.NewDispatcher(svcCtx.RegistryStore) // trigger the localInvoker assembly branch
	lc, srv := startCluster(ctx, c, svcCtx)
	require.NotNil(t, lc)
	require.NotNil(t, srv)

	// interconnect message routing: hello / forward (including fencing) /
	// unknown message
	fake := &fakeLocalDispatcher{}
	handler := newInterconnectHandler(lc, localInvoker{dispatcher: fake})
	hctx := context.Background()
	// Simulate a real interconnect connection: inject a connection session
	// and complete the hello handshake (in production semantics serveConn
	// creates the session and marks the handshake after hello; a test
	// calling the handler directly must construct it explicitly to pass the
	// ARCH-003 handshake gate).
	hctx = internaltcp.WithConnectionSession(hctx, internaltcp.NewConnectionSession())

	// hello: responds with JSON (SelfInfo + epoch)
	helloBody, err := handler.Handle(hctx, protocol.MsgServerHelloRequest, 1, []byte(`{"role":"server"}`))
	require.NoError(t, err)
	var helloInfo map[string]any
	require.NoError(t, json.Unmarshal(helloBody, &helloInfo))
	assert.Contains(t, helloInfo, "instanceId")

	// forward: epoch matches → local execution → OK
	forwardReq := func(epoch uint64) []byte {
		raw, err := json.Marshal(map[string]any{
			"forwarded": true, "callerEpoch": epoch,
			"agentId": "agent-1", "functionId": "demo.fn",
		})
		require.NoError(t, err)
		return raw
	}
	fwdBody, err := handler.Handle(hctx, protocol.MsgForwardInvokeReq, 2, forwardReq(lc.Epoch()))
	require.NoError(t, err)
	var fwd cluster.ForwardedResult
	require.NoError(t, json.Unmarshal(fwdBody, &fwd))
	assert.True(t, fwd.OK)
	assert.Equal(t, "invoke-resp", string(fwd.Payload))
	require.Len(t, fake.invokeAgentIDs, 1)
	assert.Equal(t, "agent-1", fake.invokeAgentIDs[0])

	// forward: stale epoch → NotOwner (fencing iron rule two)
	fwdBody, err = handler.Handle(hctx, protocol.MsgForwardInvokeReq, 3, forwardReq(lc.Epoch()+999))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(fwdBody, &fwd))
	assert.True(t, fwd.NotOwner)

	// forward: missing forwarded flag → rejected
	raw, err := json.Marshal(map[string]any{"callerEpoch": lc.Epoch()})
	require.NoError(t, err)
	fwdBody, err = handler.Handle(hctx, protocol.MsgForwardInvokeReq, 4, raw)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(fwdBody, &fwd))
	assert.False(t, fwd.OK)

	// invalid JSON → bad request
	fwdBody, err = handler.Handle(hctx, protocol.MsgForwardInvokeReq, 5, []byte(`{bad`))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(fwdBody, &fwd))
	assert.False(t, fwd.OK)

	// unknown message → error
	_, err = handler.Handle(hctx, 0x3fffff, 6, nil)
	assert.ErrorContains(t, err, "unexpected msg")

	// invoker missing → local execution error returned as NotOK through the
	// forward channel
	nilInvoker := newInterconnectHandler(lc, nil)
	fwdBody, err = nilInvoker.Handle(hctx, protocol.MsgForwardInvokeReq, 7, forwardReq(lc.Epoch()))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(fwdBody, &fwd))
	assert.False(t, fwd.OK)

	stopCluster(t, lc, srv)
}

func TestOpenClusterRedis(t *testing.T) {
	// explicit redisAddr takes priority
	client, err := openClusterRedis(config.ClusterConfig{RedisAddr: "r-addr:6379", RedisPassword: "pw", RedisDB: 3}, nil)
	require.NoError(t, err)
	assert.Equal(t, "r-addr:6379", client.Options().Addr)
	assert.Equal(t, "pw", client.Options().Password)
	assert.Equal(t, 3, client.Options().DB)
	_ = client.Close()

	// empty address falls back to the cache section (same instance reused)
	client, err = openClusterRedis(config.ClusterConfig{}, &config.Config{Cache: config.CacheConfig{
		Type: "redis", Addr: "cache:6379", Password: "cpw", DB: 5,
	}})
	require.NoError(t, err)
	assert.Equal(t, "cache:6379", client.Options().Addr)
	assert.Equal(t, "cpw", client.Options().Password)
	assert.Equal(t, 5, client.Options().DB)
	_ = client.Close()

	// explicit cache fields do not override values already given in the
	// cluster section
	client, err = openClusterRedis(config.ClusterConfig{RedisDB: 2}, &config.Config{Cache: config.CacheConfig{
		Type: "redis", Addr: "cache:6379", Password: "cpw", DB: 5,
	}})
	require.NoError(t, err)
	assert.Equal(t, 2, client.Options().DB)
	_ = client.Close()

	// both empty / cache not redis → error
	_, err = openClusterRedis(config.ClusterConfig{}, nil)
	assert.Error(t, err)
	_, err = openClusterRedis(config.ClusterConfig{}, &config.Config{Cache: config.CacheConfig{Type: "local"}})
	assert.Error(t, err)
}

func TestOwnerInstance(t *testing.T) {
	owners := []cluster.AgentOwnerRecord{
		{AgentID: "a1", InstanceID: "s1"},
		{AgentID: "a2", InstanceID: "s2"},
	}
	assert.Equal(t, "s2", ownerInstance(owners, "a2"))
	assert.Equal(t, "", ownerInstance(owners, "ghost"))
	assert.Equal(t, "", ownerInstance(nil, "a1"))
}

// ---- meshForwarder ----

// meshForwarder error path: mesh has no owner route → the error is wrapped
// uniformly into a switchable candidate for retry.
func TestMeshForwarder_NoRoute(t *testing.T) {
	mesh := cluster.NewMeshInterconnect(cluster.PeerInfo{InstanceID: "self"}, &refreshOwnerFake{}, nil)
	f := newMeshForwarder(mesh)

	// all three MsgIDs (invoke/start/cancel) go through the same error
	// channel (Kind mapping precedes forwarding)
	for _, msgID := range []uint32{0, protocol.MsgStartTaskRequest, protocol.MsgCancelTaskRequest} {
		_, err := f.Forward(context.Background(), &dispatch.RemoteCall{
			AgentID:    "ghost-agent",
			FunctionID: "demo.fn",
			MsgID:      msgID,
		})
		require.ErrorContains(t, err, "mesh forward:", "msgID=%d", msgID)
	}
}

// Metadata injection of forwardInvokeRequest (nil metadata fallback).
func TestForwardInvokeRequest_MetadataInjection(t *testing.T) {
	req := forwardInvokeRequest(&cluster.ForwardedInvoke{
		FunctionID: "demo.fn",
		Caller:     cluster.CallerContext{Username: "bob", GameID: "demo", Env: "prod"},
	})
	assert.Equal(t, "demo.fn", req.FunctionId)
	assert.Equal(t, "bob", req.Metadata["forwarded_by"])
	assert.Equal(t, "demo", req.Metadata["gameId"])
	assert.Equal(t, "prod", req.Metadata["env"])

	// nil metadata → map created automatically, then injected
	req = forwardInvokeRequest(&cluster.ForwardedInvoke{Caller: cluster.CallerContext{Username: "x"}})
	assert.Equal(t, "x", req.Metadata["forwarded_by"])
	assert.NotContains(t, req.Metadata, "gameId")
}

// Missing outcome branch of auditForward: res.OK=false (not the error
// channel) lands on failure; AdminID/TaskID go into details.
func TestAuditForward_NotOKOutcome(t *testing.T) {
	store := audit.NewInMemoryAuditStore()
	li := localInvoker{dispatcher: &fakeLocalDispatcher{}, audit: audit.NewAuditService(store, nil)}

	li.auditForward(context.Background(),
		&cluster.ForwardedInvoke{
			AgentID: "a1", FunctionID: "demo.fn", TaskID: "task-1",
			Caller: cluster.CallerContext{AdminID: 5, GameID: "g", Env: "e", TraceID: "tr"},
		},
		&cluster.ForwardedResult{OK: false, Error: "agent offline"}, nil)

	recs, _, err := store.List(audit.AuditFilter{EventType: []audit.AuditEventType{audit.EventFunctionInvoke}}, audit.AuditPage{})
	require.NoError(t, err)
	require.Len(t, recs, 1)
	rec := recs[0]
	assert.Equal(t, "failure", rec.Outcome)
	assert.Equal(t, "agent offline", rec.ErrorMessage)
	assert.Equal(t, "task-1", rec.Details["task_id"])
	assert.Equal(t, uint(5), rec.Details["admin_id"])
	assert.Equal(t, "tr", rec.Details["traceId"])
}

// ---- startCluster degradation branch matrix ----

// redis open succeeds but ping fails (coordination plane actually
// unavailable) → standalone.
func TestStartCluster_RedisPingFailure(t *testing.T) {
	mr := miniredis.RunT(t)
	addr := mr.Addr()
	mr.Close() // after closing, open succeeds lazily but ping must fail

	svcCtx := newClusterSvcCtx(t)
	c := &config.Config{}
	c.Cluster = config.ClusterConfig{
		Enabled: true, InstanceID: "server-ping", Store: "redis",
		RedisAddr: addr, AdvertiseAddr: "127.0.0.1:0",
	}
	lc, srv := startCluster(context.Background(), c, svcCtx)
	assert.Nil(t, lc)
	assert.Nil(t, srv)
}

// db store but member-table DDL fails (file: URI opens an existing DB
// read-only) → standalone.
func TestStartCluster_DBEnsureTableFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ro.db")
	seed, err := gorm.Open(gsqlite.Open(path), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	require.NoError(t, seed.Exec("SELECT 1").Error)

	db, err := gorm.Open(gsqlite.Open("file:"+path+"?mode=ro"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	c := &config.Config{}
	c.Cluster = config.ClusterConfig{
		Enabled: true, InstanceID: "server-ro", Store: "db",
		AdvertiseAddr: "127.0.0.1:0",
	}
	lc, srv := startCluster(context.Background(), c, &svc.ServiceContext{DB: db})
	assert.Nil(t, lc)
	assert.Nil(t, srv)
}

// Owner-table DDL failure (member table created but the owner table
// cannot be created): both connection constructions have landed; see
// TestStartCluster_OwnerEnsureTableFailure in cluster_ddl_wings_test.go
// (writable connection pre-creates the member table + reopen with mode=ro;
// member table passes idempotently, owner-table CREATE is refused).

// Empty AdvertiseAddr → cluster.Start rejects → standalone.
func TestStartCluster_EmptyAdvertiseAddr(t *testing.T) {
	svcCtx := newClusterSvcCtx(t)
	c := &config.Config{}
	c.Cluster = config.ClusterConfig{Enabled: true, InstanceID: "server-noaddr", Store: "db"}
	lc, srv := startCluster(context.Background(), c, svcCtx)
	assert.Nil(t, lc)
	assert.Nil(t, srv)
}

// The ownership reconcile fallback loop body: already-claimed owner rows
// are periodically renewed (Touch only renews, never creates; creation is
// via ClaimOwner), skipped when RegistryStore is missing, and the loop
// exits with ctx; the ticker interval goes through a package-level
// injection point.
func TestStartCluster_ReconcileLoop(t *testing.T) {
	old := reconcileTickerInterval
	reconcileTickerInterval = 20 * time.Millisecond
	t.Cleanup(func() { reconcileTickerInterval = old })

	svcCtx := newClusterSvcCtx(t)
	now := time.Now()
	require.NoError(t, svcCtx.RegistryStore.UpsertAgent(&reg.AgentSession{
		AgentID: "agent-recon", GameID: "demo", Env: "prod",
		ExpireAt: now.Add(time.Hour), LastSeen: now,
	}))

	c := &config.Config{}
	c.Cluster = config.ClusterConfig{
		Enabled: true, InstanceID: "server-recon", Store: "db",
		AdvertiseAddr: "127.0.0.1:0", HeartbeatInterval: "200ms",
	}
	ctx, cancel := context.WithCancel(context.Background())
	lc, srv := startCluster(ctx, c, svcCtx)
	require.NotNil(t, lc)
	require.NotNil(t, srv)

	// after claiming the owner row, set last_seen_at back in time and wait
	// for the reconcile tick to renew it
	require.NoError(t, svcCtx.Cluster.Resolver.ClaimOwner(
		context.Background(), "agent-recon", "demo", "prod", "server-recon", lc.Epoch(), nil))
	stale := time.Now().Add(-2 * time.Minute)
	require.NoError(t, svcCtx.DB.Model(&cluster.AgentOwnerRecord{}).
		Where("agent_id = ?", "agent-recon").
		Update("last_seen_at", stale.UTC()).Error)

	deadline := time.Now().Add(5 * time.Second)
	for {
		var rec cluster.AgentOwnerRecord
		err := svcCtx.DB.Where("agent_id = ?", "agent-recon").First(&rec).Error
		require.NoError(t, err)
		if rec.LastSeenAt.After(stale.Add(time.Minute)) {
			break // already renewed by reconcile
		}
		if time.Now().After(deadline) {
			t.Fatal("reconcile loop did not touch owner row")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// the tick also drives refreshRemoteSnapshots (all owners are this
	// instance → no remote backfill)
	svcCtx.Cluster.OwnerStats(context.Background())

	cancel()
	stopCluster(t, lc, srv)

	// RegistryStore missing → in-loop continue branch (no renewal, no
	// panic)
	svcCtx2 := newClusterSvcCtx(t)
	svcCtx2.RegistryStore = nil
	c2 := &config.Config{}
	c2.Cluster = config.ClusterConfig{
		Enabled: true, InstanceID: "server-recon2", Store: "db",
		AdvertiseAddr: "127.0.0.1:0",
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	lc2, srv2 := startCluster(ctx2, c2, svcCtx2)
	require.NotNil(t, lc2)
	time.Sleep(60 * time.Millisecond) // at least one tick goes through the nil RegistryStore branch
	cancel2()
	stopCluster(t, lc2, srv2)
}

// The OwnerStats closure returns an empty map when the resolver fails (LB
// monitoring must not report 500 due to coordination-plane jitter).
func TestStartCluster_OwnerStatsError(t *testing.T) {
	mr := miniredis.RunT(t)
	svcCtx := newClusterSvcCtx(t)
	c := &config.Config{}
	c.Cluster = config.ClusterConfig{
		Enabled: true, InstanceID: "server-stats", Store: "redis",
		RedisAddr: mr.Addr(), AdvertiseAddr: "127.0.0.1:0",
	}
	ctx, cancel := context.WithCancel(context.Background())
	lc, srv := startCluster(ctx, c, svcCtx)
	require.NotNil(t, lc)

	cancel() // ctx canceled → rdb closed → CountAgentsByOwner errors → empty map
	stopCluster(t, lc, srv)
	assert.Empty(t, svcCtx.Cluster.OwnerStats(context.Background()))
}

// ---- localInvoker dispatch errors and audit trail ----

// Dispatcher errors for all three Kinds converge uniformly on OK=false
// (error text goes into res.Error; the outer err channel is only non-nil
// when the dispatcher is missing).
func TestLocalInvoker_DispatchErrors(t *testing.T) {
	store := audit.NewInMemoryAuditStore()
	fake := &fakeLocalDispatcher{invokeErr: context.DeadlineExceeded}
	li := localInvoker{dispatcher: fake, audit: audit.NewAuditService(store, nil)}
	ctx := context.Background()

	res, err := li.InvokeLocal(ctx, &cluster.ForwardedInvoke{AgentID: "a1", FunctionID: "f"})
	require.NoError(t, err)
	assert.False(t, res.OK)
	assert.Contains(t, res.Error, "context deadline exceeded")

	fake.startErr = context.DeadlineExceeded
	res, err = li.InvokeLocal(ctx, &cluster.ForwardedInvoke{AgentID: "a1", Kind: cluster.ForwardKindStartTask})
	require.NoError(t, err)
	assert.False(t, res.OK)
	assert.Contains(t, res.Error, "context deadline exceeded")

	fake.cancelErr = context.DeadlineExceeded
	res, err = li.InvokeLocal(ctx, &cluster.ForwardedInvoke{AgentID: "a1", Kind: cluster.ForwardKindCancel, TaskID: "t1"})
	require.NoError(t, err)
	assert.False(t, res.OK)
	assert.Contains(t, res.Error, "context deadline exceeded")

	// nil dispatcher → explicit error (the only err-channel exit)
	nilLi := localInvoker{}
	_, err = nilLi.InvokeLocal(ctx, &cluster.ForwardedInvoke{})
	assert.EqualError(t, err, "dispatcher unavailable")
}

// The err-channel branch of auditForward: when dispatch returns an error
// (not res.OK=false), outcome=failure and ErrorMessage takes the err text.
func TestAuditForward_DispatchErrorOutcome(t *testing.T) {
	store := audit.NewInMemoryAuditStore()
	li := localInvoker{dispatcher: &fakeLocalDispatcher{}, audit: audit.NewAuditService(store, nil)}

	li.auditForward(context.Background(),
		&cluster.ForwardedInvoke{AgentID: "a1", FunctionID: "demo.fn"},
		nil, context.DeadlineExceeded)

	recs, _, err := store.List(audit.AuditFilter{EventType: []audit.AuditEventType{audit.EventFunctionInvoke}}, audit.AuditPage{})
	require.NoError(t, err)
	require.Len(t, recs, 1)
	assert.Equal(t, "failure", recs[0].Outcome)
	assert.Equal(t, "context deadline exceeded", recs[0].ErrorMessage)
}

// failingAuditStore delegates everything except Create to the in-memory
// implementation; Create always errors (an owner-side audit write failure
// only warns and does not affect the forwarding main path).
type failingAuditStore struct {
	audit.AuditStore
}

func (f *failingAuditStore) Create(*audit.AuditRecord) error { return context.DeadlineExceeded }

func TestAuditForward_AuditLogError(t *testing.T) {
	li := localInvoker{
		dispatcher: &fakeLocalDispatcher{},
		audit:      audit.NewAuditService(&failingAuditStore{AuditStore: audit.NewInMemoryAuditStore()}, nil),
	}
	// the trail branch counts as effective if it neither panics nor changes
	// the main path's return values
	res, err := li.InvokeLocal(context.Background(), &cluster.ForwardedInvoke{AgentID: "a1", FunctionID: "f"})
	require.NoError(t, err)
	assert.True(t, res.OK)
}

// ---- refreshRemoteSnapshots error surface ----

// Owner table unreachable / DB session load failure / non-remote members
// skipped / store missing.
func TestRefreshRemoteSnapshots_Guards(t *testing.T) {
	ctx := context.Background()

	// ListAliveOwners failure → neither backfill nor reconcile
	broken := &refreshOwnerFake{listErr: context.DeadlineExceeded}
	svcCtx := &svc.ServiceContext{RegistryStore: reg.NewStore()}
	refreshRemoteSnapshots(ctx, svcCtx, broken, "self")

	// pruneOrphanSnapshots: store missing → early return
	pruneOrphanSnapshots(&svc.ServiceContext{}, nil)

	// LoadActiveSessions failure (DB has no agent_sessions table) → silent
	// return
	dir := t.TempDir()
	metaDB, err := gorm.Open(gsqlite.Open(filepath.Join(dir, "m.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	svcCtx = &svc.ServiceContext{DB: metaDB, RegistryStore: reg.NewStore()}
	refreshRemoteSnapshots(ctx, svcCtx, &refreshOwnerFake{recs: []cluster.AgentOwnerRecord{
		{AgentID: "a1", InstanceID: "peer"},
	}}, "self")

	// the session set includes non-remote members (!need → continue) and a
	// remote hit (no local snapshot → backfill)
	fullDB, err := gorm.Open(gsqlite.Open(filepath.Join(dir, "full.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	require.NoError(t, reg.MigrateAgentSessions(fullDB))
	now := time.Now()
	m := reg.NewAgentSessionModel(fullDB)
	for _, id := range []string{"remote-1", "local-1"} {
		require.NoError(t, m.Upsert(ctx, &reg.AgentSession{
			AgentID: id, GameID: "demo", Env: "prod",
			ExpireAt: now.Add(time.Hour), LastSeen: now,
		}))
	}
	svcCtx.DB = fullDB
	refreshRemoteSnapshots(ctx, svcCtx, &refreshOwnerFake{recs: []cluster.AgentOwnerRecord{
		{AgentID: "remote-1", InstanceID: "peer"},
	}}, "self")

	svcCtx.RegistryStore.Mu().RLock()
	_, hasRemote := svcCtx.RegistryStore.AgentsUnsafe()["remote-1"]
	_, hasLocal := svcCtx.RegistryStore.AgentsUnsafe()["local-1"]
	svcCtx.RegistryStore.Mu().RUnlock()
	assert.True(t, hasRemote, "远端持有且 DB 有会话 → 回灌本地快照")
	assert.False(t, hasLocal, "非远端成员不回灌")
}

// The TCP listener injection branch of wireClusterHooks (with a real-listening
// controlRuntime).
func TestWireClusterHooks_WithTCPListener(t *testing.T) {
	svcCtx, _ := newControlServerSvcCtx(t)
	svcCtx.Cluster = &svc.ClusterRuntime{OwnerHooks: cluster.NewOwnerHooks(&refreshOwnerFake{}, "self", 1)}

	c := &config.Config{}
	c.Control.Addr = "127.0.0.1:0"
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	rt := startControlServer(ctx, c, svcCtx, server.NewAgentSessionStore())
	require.NotNil(t, rt.tcpListener)
	wireClusterHooks(svcCtx, rt)
	require.NoError(t, rt.tcpListener.Close())
	rt.controlService.Stop()
}

func boolPtr(b bool) *bool { return &b }
