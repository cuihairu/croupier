package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/cluster"
	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/db/dbctx"
	"github.com/cuihairu/croupier/internal/db/router"
	"github.com/cuihairu/croupier/internal/model"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/server"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	gsqlite "gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// ---- taskRunAgentLookup ----

func newTaskLookupDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open(filepath.Join(t.TempDir(), "task.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	require.NoError(t, model.AutoMigrate(db))
	return db
}

func TestTaskRunAgentLookup(t *testing.T) {
	ctx := context.Background()
	db := newTaskLookupDB(t)
	m := model.NewTaskRunModel(db)

	// nil receiver and nil model → defensive error
	var nilLookup *taskRunAgentLookup
	_, err := nilLookup.AgentForTask(ctx, "t1")
	assert.EqualError(t, err, "task run model unavailable")
	_, err = (&taskRunAgentLookup{}).AgentForTask(ctx, "t1")
	assert.EqualError(t, err, "task run model unavailable")

	lookup := &taskRunAgentLookup{m: m}

	// No rows → FindByTaskID's record-not-found is passed through
	_, err = lookup.AgentForTask(ctx, "missing")
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)

	// Row exists but AgentID is empty (dispatch wrote no agent) → has no agent
	require.NoError(t, m.Create(ctx, &model.TaskRun{TaskID: "t1", AgentID: ""}))
	_, err = lookup.AgentForTask(ctx, "t1")
	assert.ErrorContains(t, err, "has no agent")

	// Normal: the AgentID written by dispatch can be resolved by the peer
	require.NoError(t, m.Create(ctx, &model.TaskRun{TaskID: "t2", AgentID: "agent-7"}))
	agentID, err := lookup.AgentForTask(ctx, "t2")
	require.NoError(t, err)
	assert.Equal(t, "agent-7", agentID)
}

// ---- activeAgentIDDirectory + ownerAgentSource guards ----

func TestActiveAgentIDDirectory(t *testing.T) {
	ctx := context.Background()

	// nil resolver → empty set
	ids, err := activeAgentIDDirectory{}.ActiveAgentIDs(ctx)
	require.NoError(t, err)
	assert.Nil(t, ids)

	// Same agent held by multiple instances (cross-instance reconnect race) → dedup
	d := activeAgentIDDirectory{resolver: &refreshOwnerFake{recs: []cluster.AgentOwnerRecord{
		{AgentID: "a1", InstanceID: "s1"},
		{AgentID: "a1", InstanceID: "s2"},
		{AgentID: "a2", InstanceID: "s2"},
	}}}
	ids, err = d.ActiveAgentIDs(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"a1", "a2"}, ids)
}

func TestOwnerAgentSource_Guards(t *testing.T) {
	ctx := context.Background()
	src, db := newRemoteSourceFixture(t)

	// owners/db guards → (nil, nil)
	sessions, err := src.RemoteAgentSessions(ctx, "demo", "prod", false)
	require.NoError(t, err)
	assert.Nil(t, sessions)
	src.owners = ownersFunc()
	sessions, err = src.RemoteAgentSessions(ctx, "demo", "prod", false)
	require.NoError(t, err)
	assert.Nil(t, sessions)
	src.db = db
	sessions, err = src.RemoteAgentSessions(ctx, "demo", "prod", false)
	require.NoError(t, err)
	assert.Nil(t, sessions)

	// Owner-table failures are passed through
	src.owners = func(context.Context) ([]cluster.AgentOwnerRecord, error) {
		return nil, context.DeadlineExceeded
	}
	_, err = src.RemoteAgentSessions(ctx, "demo", "prod", false)
	assert.ErrorIs(t, err, context.DeadlineExceeded)

	// var _ assertion's interface implementation surface
	var _ interface {
		RemoteAgentSessions(context.Context, string, string, bool) ([]*reg.AgentSession, error)
	} = src
}

// ---- registrationContractPipeline scopedDB / guards / delegation ----

func newSingleDBPipeline(t *testing.T) (*registrationContractPipeline, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open(filepath.Join(t.TempDir(), "pipe.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, model.AutoMigrate(db))
	require.NoError(t, reg.MigrateAgentSessions(db))
	svcCtx := &svc.ServiceContext{DB: db, RegistryStore: reg.NewStoreWithDB(db)}
	wireDashboardRegistrationPipeline(svcCtx)
	return &registrationContractPipeline{svcCtx: svcCtx}, db
}

func TestRegistrationPipeline_ScopedDBBranches(t *testing.T) {
	ctx := context.Background()
	p, db := newSingleDBPipeline(t)

	// Uninitialized guard
	var nilP *registrationContractPipeline
	_, err := nilP.scopedDB(ctx, "g", "e")
	assert.EqualError(t, err, "dashboard registration pipeline is not initialized")
	_, err = (&registrationContractPipeline{}).scopedDB(ctx, "g", "e")
	assert.EqualError(t, err, "dashboard registration pipeline is not initialized")
	_, err = (&registrationContractPipeline{svcCtx: &svc.ServiceContext{}}).scopedDB(ctx, "g", "e")
	assert.EqualError(t, err, "dashboard registration pipeline is not initialized")

	// ctx already carries a scoped transaction → returned unchanged
	scoped := svc.WithGameScope(ctx, svc.GameScope{GameID: "g", Env: "e"})
	got, err := p.scopedDB(dbctx.WithDB(scoped, db), "g", "e")
	require.NoError(t, err)
	assert.Same(t, db, got)

	// Router nil (single-DB) → straight to the meta DB
	got, err = p.scopedDB(ctx, "g", "e")
	require.NoError(t, err)
	assert.Same(t, db, got)
}

// scopedDB's three error branches in multi-database mode: empty scope / missing binding / per-delegation passthrough.
func TestRegistrationPipeline_ScopedDBGameRouterErrors(t *testing.T) {
	dir := t.TempDir()
	metaDB, err := gorm.Open(gsqlite.Open(filepath.Join(dir, "meta.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, metaDB.AutoMigrate(&model.Game{}, &model.GameEnvBinding{}))

	rt := router.New(router.Config{
		Driver:         "sqlite",
		MetaDSN:        filepath.Join(dir, "meta.db"),
		NameForGame:    func(gameID, env string) string { return "game_" + gameID + "_" + env },
		DSNForDatabase: func(_, dbName string) string { return filepath.Join(dir, dbName+".db") },
		EnsureDatabase: func(_ context.Context, _ string, _ string, dbName string) (string, error) {
			return filepath.Join(dir, dbName+".db"), nil
		},
		Open: func(driver, dsn string) (*gorm.DB, error) {
			return gorm.Open(gsqlite.Open(dsn), &gorm.Config{})
		},
	}, metaDB)

	svcCtx := &svc.ServiceContext{
		DB:        metaDB,
		Router:    rt,
		GameModel: model.NewGameModel(metaDB),
	}
	p := &registrationContractPipeline{svcCtx: svcCtx}
	ctx := context.Background()

	// Multi-database mode with an empty scope → explicit error
	_, err = p.scopedDB(ctx, "  ", "e")
	assert.ErrorContains(t, err, "game_id and env are required")
	_, err = p.scopedDB(ctx, "g", " ")
	assert.ErrorContains(t, err, "game_id and env are required")

	// Binding missing → game scope not found
	_, err = p.scopedDB(ctx, "ghost", "prod")
	assert.ErrorContains(t, err, "game scope not found")

	// Binding present → resolves to the corresponding game database
	require.NoError(t, metaDB.Create(&model.GameEnvBinding{
		GameID: "demo", Env: "prod", DatabaseName: "game_demo_prod",
	}).Error)
	got, err := p.scopedDB(ctx, "demo", "prod")
	require.NoError(t, err)
	require.NotNil(t, got)

	// All six delegation methods uniformly pass through the error when scopedDB fails (triggered by an empty scope)
	empty := " "
	_, err = p.RemoveFunctionContract(ctx, empty, "e", "fn")
	assert.ErrorContains(t, err, "game_id and env are required")
	err = p.RebuildContractFromFunctionMeta(ctx, empty, "e", "test", spec.FunctionContractInput{})
	assert.ErrorContains(t, err, "game_id and env are required")
	err = p.MarkContractRemovalPending(ctx, empty, "e", "fn")
	assert.ErrorContains(t, err, "game_id and env are required")
	err = p.RebuildResourceCapability(ctx, empty, "e", "players")
	assert.ErrorContains(t, err, "game_id and env are required")
	err = p.RebuildProposalsForResource(ctx, empty, "e", "players")
	assert.ErrorContains(t, err, "game_id and env are required")
	err = p.RebuildProposalForFunction(ctx, empty, "e", "fn")
	assert.ErrorContains(t, err, "game_id and env are required")

	// Uninitialized pipeline goes through delegation and likewise passes the error through
	emptyP := &registrationContractPipeline{}
	_, err = emptyP.RemoveFunctionContract(ctx, "g", "e", "fn")
	assert.Error(t, err)
}

// FinalizeExpiredContractRemovals defensive-branch matrix.
func TestRegistrationPipeline_FinalizeGuards(t *testing.T) {
	ctx := context.Background()

	// nil receiver / nil svcCtx / nil DB → (0, nil) silently skipped
	var nilP *registrationContractPipeline
	n, err := nilP.FinalizeExpiredContractRemovals(ctx, time.Minute)
	require.NoError(t, err)
	assert.Zero(t, n)
	n, err = (&registrationContractPipeline{}).FinalizeExpiredContractRemovals(ctx, time.Minute)
	require.NoError(t, err)
	assert.Zero(t, n)
	n, err = (&registrationContractPipeline{svcCtx: &svc.ServiceContext{}}).FinalizeExpiredContractRemovals(ctx, time.Minute)
	require.NoError(t, err)
	assert.Zero(t, n)

	// Multi-database mode but GameModel not wired → explicit error
	p, _ := newSingleDBPipeline(t)
	p.svcCtx.Router = &router.Router{}
	_, err = p.FinalizeExpiredContractRemovals(ctx, time.Minute)
	assert.ErrorContains(t, err, "game model is not initialized")

	// Binding table missing → ListAllEnvBindings error passed through
	dir := t.TempDir()
	metaDB, err := gorm.Open(gsqlite.Open(filepath.Join(dir, "meta.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, metaDB.AutoMigrate(&model.Game{})) // GameEnvBinding is not migrated
	rt := router.New(router.Config{
		Driver:         "sqlite",
		MetaDSN:        filepath.Join(dir, "meta.db"),
		NameForGame:    func(gameID, env string) string { return "game_x" },
		DSNForDatabase: func(_, dbName string) string { return filepath.Join(dir, dbName+".db") },
		EnsureDatabase: func(_ context.Context, _ string, _ string, dbName string) (string, error) {
			return filepath.Join(dir, dbName+".db"), nil
		},
		Open: func(driver, dsn string) (*gorm.DB, error) {
			return gorm.Open(gsqlite.Open(dsn), &gorm.Config{})
		},
	}, metaDB)
	p2 := &registrationContractPipeline{svcCtx: &svc.ServiceContext{
		DB: metaDB, Router: rt, GameModel: model.NewGameModel(metaDB),
	}}
	_, err = p2.FinalizeExpiredContractRemovals(ctx, time.Minute)
	assert.ErrorContains(t, err, "list game env bindings")

	// A binding row points at an unopenable database → warn per scope, collect firstErr, but continue with the rest
	require.NoError(t, metaDB.AutoMigrate(&model.GameEnvBinding{}))
	require.NoError(t, metaDB.Create(&model.GameEnvBinding{
		GameID: "bad", Env: "prod", DatabaseName: "barrier",
	}).Error)
	barrier := filepath.Join(dir, "barrier")
	require.NoError(t, os.WriteFile(barrier, []byte("x"), 0o644)) // The database name is occupied by a file → open fails
	n, err = p2.FinalizeExpiredContractRemovals(ctx, time.Minute)
	require.Error(t, err)
	assert.Zero(t, n)
}

// RegenerateContractTemplates returns nil as a no-op when no closure was injected (template
// consolidation after the registration transaction is wired at process level;
// the test process has no injection → a safe direct call).
func TestRegistrationPipeline_RegenerateTemplatesNoop(t *testing.T) {
	p, _ := newSingleDBPipeline(t)
	assert.NoError(t, p.RegenerateContractTemplates(context.Background(), "g", "e"))
}

// wireDashboardRegistrationPipeline assembly guards: nil context / missing RegistryStore
// / missing DB is silently skipped; with everything present the pipeline is
// injected.
func TestWireDashboardRegistrationPipeline(t *testing.T) {
	wireDashboardRegistrationPipeline(nil)
	wireDashboardRegistrationPipeline(&svc.ServiceContext{})

	db, err := gorm.Open(gsqlite.Open(filepath.Join(t.TempDir(), "wire.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, model.AutoMigrate(db))
	partial := &svc.ServiceContext{DB: db}
	wireDashboardRegistrationPipeline(partial)

	store := reg.NewStoreWithDB(db)
	full := &svc.ServiceContext{DB: db, RegistryStore: store}
	wireDashboardRegistrationPipeline(full) // Injection not panicking means the assembly path took effect
}

// Single-database-mode delegation success paths: deleting a ghost function returns
// silently, and rebuilding a nonexistent resource goes through the no-op
// cleanup.
func TestRegistrationPipeline_DelegateSuccessPaths(t *testing.T) {
	ctx := context.Background()
	p, _ := newSingleDBPipeline(t)

	resourceKey, err := p.RemoveFunctionContract(ctx, "g", "e", "ghost-fn")
	require.NoError(t, err)
	assert.Empty(t, resourceKey)

	assert.NoError(t, p.RebuildResourceCapability(ctx, "g", "e", "ghost-resource"))
	assert.NoError(t, p.RebuildProposalsForResource(ctx, "g", "e", "ghost-resource"))
}

// scopedDB multi-database error surface: binding-table query failure / binding present but game-database resolution failure.
func TestRegistrationPipeline_ScopedDBResolveErrors(t *testing.T) {
	dir := t.TempDir()

	// 1. LookupDatabaseName query failure: the Game table was migrated but game_envs was not
	metaDB, err := gorm.Open(gsqlite.Open(filepath.Join(dir, "m1.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, metaDB.AutoMigrate(&model.Game{}))
	rt := newRouterFixture(t, dir, "m1.db", func(_ context.Context, _ string, _ string, _ string) (string, error) { return "", nil })
	p := &registrationContractPipeline{svcCtx: &svc.ServiceContext{
		DB: metaDB, Router: rt, GameModel: model.NewGameModel(metaDB),
	}}
	_, err = p.scopedDB(context.Background(), "demo", "prod")
	assert.ErrorContains(t, err, "lookup game database binding")

	// 2. Binding present but EnsureDatabase fails → Router.GameDB error passed through
	metaDB2, err := gorm.Open(gsqlite.Open(filepath.Join(dir, "m2.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, metaDB2.AutoMigrate(&model.Game{}, &model.GameEnvBinding{}))
	require.NoError(t, metaDB2.Create(&model.GameEnvBinding{
		GameID: "demo", Env: "prod", DatabaseName: "game_demo_prod",
	}).Error)
	rt2 := newRouterFixture(t, dir, "m2.db", func(_ context.Context, _ string, _ string, _ string) (string, error) {
		return "", context.DeadlineExceeded
	})
	p2 := &registrationContractPipeline{svcCtx: &svc.ServiceContext{
		DB: metaDB2, Router: rt2, GameModel: model.NewGameModel(metaDB2),
	}}
	_, err = p2.scopedDB(context.Background(), "demo", "prod")
	assert.ErrorContains(t, err, "resolve game database")
}

// FinalizeExpiredContractRemovals per-scope cleanup: a bad scope collecting firstErr
// does not drag down good scopes (continue semantics).
func TestRegistrationPipeline_FinalizeMixedScopes(t *testing.T) {
	dir := t.TempDir()
	metaDB, err := gorm.Open(gsqlite.Open(filepath.Join(dir, "meta.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, metaDB.AutoMigrate(&model.Game{}, &model.GameEnvBinding{}))
	for _, b := range []model.GameEnvBinding{
		{GameID: "bad", Env: "prod", DatabaseName: "game_bad_prod"},
		{GameID: "good", Env: "prod", DatabaseName: "game_good_prod"},
	} {
		require.NoError(t, metaDB.Create(&b).Error)
	}
	ensureCalls := 0
	rt := newRouterFixture(t, dir, "meta.db", func(_ context.Context, _ string, _ string, dbName string) (string, error) {
		ensureCalls++
		if dbName == "game_bad_prod" {
			return "", context.DeadlineExceeded
		}
		return filepath.Join(dir, dbName+".db"), nil
	})
	p := &registrationContractPipeline{svcCtx: &svc.ServiceContext{
		DB: metaDB, Router: rt, GameModel: model.NewGameModel(metaDB),
	}}

	n, err := p.FinalizeExpiredContractRemovals(context.Background(), time.Minute)
	require.ErrorIs(t, err, context.DeadlineExceeded, "坏 scope 的错误被记为 firstErr")
	assert.Equal(t, 2, ensureCalls, "坏 scope 不中断好 scope 清扫")
	assert.Zero(t, n)
}

// newRouterFixture builds a sqlite multi-database router (the open callback connects to files directly; ensure can inject errors).
func newRouterFixture(t *testing.T, dir, metaName string, ensure func(_ context.Context, _ string, _ string, dbName string) (string, error)) *router.Router {
	t.Helper()
	metaDB, err := gorm.Open(gsqlite.Open(filepath.Join(dir, metaName)), &gorm.Config{})
	require.NoError(t, err)
	return router.New(router.Config{
		Driver:         "sqlite",
		MetaDSN:        filepath.Join(dir, metaName),
		NameForGame:    func(gameID, env string) string { return "game_" + gameID + "_" + env },
		DSNForDatabase: func(_, dbName string) string { return filepath.Join(dir, dbName+".db") },
		EnsureDatabase: ensure,
		Open: func(driver, dsn string) (*gorm.DB, error) {
			return gorm.Open(gsqlite.Open(dsn), &gorm.Config{})
		},
	}, metaDB)
}

// ---- startPipelineMonitor ----

func TestStartPipelineMonitor(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancelled immediately: monitor.Run returns at the first select

	// nil svcCtx / nil AlertModel → no-op
	startPipelineMonitor(ctx, nil)
	startPipelineMonitor(ctx, &svc.ServiceContext{})

	// Valid AlertModel: a bad REDIS_URL only downgrades alerting; the monitor loop still starts and exits with ctx
	db, err := gorm.Open(gsqlite.Open(filepath.Join(t.TempDir(), "alert.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Alert{}))
	svcCtx := &svc.ServiceContext{AlertModel: model.NewAlertModel(db)}
	t.Setenv("REDIS_URL", "http://[::bad-addr")
	startPipelineMonitor(ctx, svcCtx)

	// Valid REDIS_URL → deadCounter client is wired (no proactive connection)
	t.Setenv("REDIS_URL", "redis://127.0.0.1:1/0")
	startPipelineMonitor(ctx, svcCtx)
	cancel()
}

// ---- startRegistryCleanup / wrapHTTPHandler ----

func TestStartRegistryCleanup(t *testing.T) {
	// nil store → prints a skip notice
	startRegistryCleanup(context.Background(), &svc.ServiceContext{})

	// Real store: the cleanup routine responds to ctx cancellation
	store := reg.NewStore()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		startRegistryCleanup(ctx, &svc.ServiceContext{RegistryStore: store})
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("cleanup routine did not exit on ctx cancel")
	}
}

// ---- startControlServer ----

func newControlServerSvcCtx(t *testing.T) (*svc.ServiceContext, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open(filepath.Join(t.TempDir(), "ctl.db")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, model.AutoMigrate(db))
	require.NoError(t, reg.MigrateAgentSessions(db))
	return &svc.ServiceContext{
		Config:            config.Config{},
		DB:                db,
		RegistryStore:     reg.NewStoreWithDB(db),
		AgentSessionModel: reg.NewAgentSessionModel(db),
	}, db
}

// startControlServer end to end: insecure listener ready, MetricsStore synced,
// listener exits after ctx cancel; resource handles can be Closed.
func TestStartControlServer_InsecureListen(t *testing.T) {
	svcCtx, _ := newControlServerSvcCtx(t)
	c := &config.Config{}
	c.Control.Addr = "127.0.0.1:0"

	ctx, cancel := context.WithCancel(context.Background())
	rt := startControlServer(ctx, c, svcCtx, server.NewAgentSessionStore())
	require.NotNil(t, rt)
	require.NotNil(t, rt.tcpListener)
	require.NotNil(t, rt.controlService)
	require.NotNil(t, svcCtx.MetricsStore)

	cancel()
	require.NoError(t, rt.tcpListener.Close())
	rt.controlService.Stop()
}

// Certificate file missing → TCP listener creation fails, but a runtime containing only the controlService is still returned.
func TestStartControlServer_CertFailure(t *testing.T) {
	svcCtx, _ := newControlServerSvcCtx(t)
	c := &config.Config{}
	c.Control.Addr = "127.0.0.1:0"
	c.Control.Cert = filepath.Join(t.TempDir(), "missing.crt")
	c.Control.Key = filepath.Join(t.TempDir(), "missing.key")

	rt := startControlServer(context.Background(), c, svcCtx, server.NewAgentSessionStore())
	require.NotNil(t, rt)
	assert.Nil(t, rt.tcpListener)
	require.NotNil(t, rt.controlService)
	rt.controlService.Stop()
}

// wireClusterHooks guard matrix: nil resources / nil Cluster / injecting the real
// ControlService when hooks are present (the branch where tcpListener is nil).
func TestWireClusterHooks_Guards(t *testing.T) {
	// nil svcCtx / nil Cluster / nil OwnerHooks
	wireClusterHooks(nil, nil)
	wireClusterHooks(&svc.ServiceContext{}, &controlRuntime{})
	db := newTaskLookupDB(t)
	svcCtx := &svc.ServiceContext{DB: db, RegistryStore: reg.NewStoreWithDB(db)}
	wireClusterHooks(svcCtx, &controlRuntime{})

	// With OwnerHooks: nil resources do not crash; injection succeeds when a controlService is present
	svcCtx.Cluster = &svc.ClusterRuntime{OwnerHooks: cluster.NewOwnerHooks(&refreshOwnerFake{}, "self", 1)}
	wireClusterHooks(svcCtx, nil)
	control := server.NewControlService(svcCtx.RegistryStore, reg.NewAgentSessionModel(db))
	wireClusterHooks(svcCtx, &controlRuntime{controlService: control})
}
