// Coverage sweep round 23 (wt-api): three wings of cmd/server cluster.go —
// (1) owner table EnsureTable failure degradation wing (115): built with two
//
//	connections — the writable connection pre-builds the membership table,
//	then reopen in mode=ro; EnsureTable is idempotently fine for the
//	membership table but owner table CREATE is denied (refuting the argument
//	in coverage-exemptions.md cmd-5 that "a single connection cannot build
//	this", with the exemption narrowed to NormalizeConfig only);
//
// (2) reconcile loop Touch failure warn wing (170): a BEFORE UPDATE trigger
//
//	blocks only cluster_agent_owners — membership heartbeats
//	(Renew/Register) are unaffected, and the observable consequence of
//	denied ownership renewal is a stale last_seen_at;
//
// (3) interconnect Serve error warn wing (221): cancel ctx without Close —
//
//	after the Accept deadline (1s) expires, Serve returns
//	ctx.Err()=Canceled and takes the error log path (existing tests call
//	srv.Close first and return nil via the closing channel, so they never
//	reach this wing).
//
// Also recorded: refreshRemoteSnapshots' nil-session continue (439) defense
// is unreachable — LoadActiveSessions (registry/agent_session_db.go:104)
// scans row values and appends, so it never produces nil elements.
package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/cluster"
	"github.com/cuihairu/croupier/internal/config"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	gsqlite "gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Membership table exists, owner table cannot be created: on the read-only
// connection, AutoMigrate is idempotent for the existing cluster_instances
// (pure schema read comparison) but the CREATE for the missing
// cluster_agent_owners is denied → standalone degradation.
func TestStartCluster_OwnerEnsureTableFailure(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "owner_ro.db")
	seed, err := gorm.Open(gsqlite.Open(path), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	require.NoError(t, cluster.NewDBMembership(seed, time.Second).EnsureTable(ctx))

	db, err := gorm.Open(gsqlite.Open("file:"+path+"?mode=ro"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)

	c := &config.Config{}
	c.Cluster = config.ClusterConfig{
		Enabled: true, InstanceID: "server-owner-ro", Store: "db",
		AdvertiseAddr: "127.0.0.1:0",
	}
	lc, srv := startCluster(ctx, c, &svc.ServiceContext{DB: db})
	assert.Nil(t, lc)
	assert.Nil(t, srv)
}

// Touch failure wing of the reconcile fallback loop: the trigger blocks
// ownership table UPDATEs while membership writes
// (Register/Renew/INSERT) are unaffected — the cluster starts normally and
// the ownership row is not renewed.
func TestStartCluster_ReconcileTouchFailure(t *testing.T) {
	old := reconcileTickerInterval
	reconcileTickerInterval = 20 * time.Millisecond
	t.Cleanup(func() { reconcileTickerInterval = old })

	ctx := context.Background()
	svcCtx := newClusterSvcCtx(t)
	now := time.Now()
	require.NoError(t, svcCtx.RegistryStore.UpsertAgent(&reg.AgentSession{
		AgentID: "agent-touchfail", GameID: "demo", Env: "prod",
		ExpireAt: now.Add(time.Hour), LastSeen: now,
	}))

	// Pre-create the ownership row (belonging to this instance) → set it
	// stale → install a trigger to block subsequent UPDATEs.
	resolver := cluster.NewDBOwnerResolver(svcCtx.DB, 0)
	require.NoError(t, resolver.EnsureTable(ctx))
	require.NoError(t, resolver.ClaimOwner(ctx, "agent-touchfail", "demo", "prod", "server-touch", 1, nil))
	stale := now.Add(-2 * time.Minute)
	require.NoError(t, svcCtx.DB.Exec(
		"UPDATE cluster_agent_owners SET last_seen_at = ? WHERE agent_id = ?",
		stale.UTC(), "agent-touchfail").Error)
	require.NoError(t, svcCtx.DB.Exec(
		`CREATE TRIGGER r23_touch_boom BEFORE UPDATE ON cluster_agent_owners `+
			`BEGIN SELECT RAISE(ABORT, 'r23 touch boom'); END`).Error)

	c := &config.Config{}
	c.Cluster = config.ClusterConfig{
		Enabled: true, InstanceID: "server-touch", Store: "db",
		AdvertiseAddr: "127.0.0.1:0", HeartbeatInterval: "200ms",
	}
	cctx, cancel := context.WithCancel(context.Background())
	lc, srv := startCluster(cctx, c, svcCtx)
	require.NotNil(t, lc)
	require.NotNil(t, srv)

	time.Sleep(300 * time.Millisecond) // several ticks all attempt Touch, each denied by the trigger

	var rec cluster.AgentOwnerRecord
	require.NoError(t, svcCtx.DB.Where("agent_id = ?", "agent-touchfail").First(&rec).Error)
	assert.True(t, rec.LastSeenAt.Before(stale.Add(time.Minute)),
		"Touch 被触发器拦截：last_seen_at 保持陈旧（续期失败的可观测后果）")

	cancel()
	stopCluster(t, lc, srv)
}

// Error-log wing of the interconnect Serve: cancel instead of Close — after
// the Accept 1s deadline expires, ctx.Done → returns Canceled (non-nil) →
// the goroutine logs a warning.
func TestStartCluster_InterconnectServeError(t *testing.T) {
	svcCtx := newClusterSvcCtx(t)
	c := &config.Config{}
	c.Cluster = config.ClusterConfig{
		Enabled: true, InstanceID: "server-serve-err", Store: "db",
		AdvertiseAddr: "127.0.0.1:0", HeartbeatInterval: "200ms",
	}
	ctx, cancel := context.WithCancel(context.Background())
	lc, srv := startCluster(ctx, c, svcCtx)
	require.NotNil(t, lc)
	require.NotNil(t, srv)

	cancel()
	time.Sleep(1500 * time.Millisecond) // > Accept deadline: Serve already returned with ctx.Err()

	stopCluster(t, lc, srv) // harmless after srv.Close (Serve already exited)
}
