package server

// probe_lifecycle.go extra tests: onWindow's nil receiver / unwired alert model / nil window payload
// guards, unsupported window_kind alert, alert downgrading for firing/resolved transition persistence
// failures (the lifecycle is a consumer; missing wiring / persistence failure must not escalate into a
// channel error), resolved idempotency for recovered replays, and recentFailures' nil receiver / nil sink guards.

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	gosqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"log/slog"
)

// brokenAlertsLifecycle is a lifecycle with the alerts table missing (persistence-failure alert surface).
func brokenAlertsLifecycle(t *testing.T) *probeLifecycle {
	t.Helper()
	db, err := gorm.Open(gosqlite.Open("file:"+t.Name()+"?mode=memory&cache=private"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.Alert{}))
	require.NoError(t, db.Migrator().DropTable("alerts"))
	return newProbeLifecycle(model.NewAlertModel(db), nil, slog.Default())
}

func TestProbeLifecycleNilGuards(t *testing.T) {
	ctx := context.Background()

	// nil receiver -> return immediately
	var nilLifecycle *probeLifecycle
	nilLifecycle.onWindow(ctx, "agent-1", probeWindowEvent("redis:6379", "unavailable", 1000, 0, 0))
	require.Nil(t, nilLifecycle.recentFailures("agent-1", "redis:6379", 0))

	// alerts not wired -> silently skipped
	unwired := newProbeLifecycle(nil, nil, slog.Default())
	unwired.onWindow(ctx, "agent-1", probeWindowEvent("redis:6379", "unavailable", 1000, 0, 0))

	// nil window payload -> alert returns (alerts must be registered, otherwise the earlier guard returns first)
	_, wiredAlerts := newProbeLifecycleTestService(t)
	wired := newProbeLifecycle(wiredAlerts, nil, slog.Default())
	wired.onWindow(ctx, "agent-1", &opsv1.AlertEvent{Kind: "probe.window"})

	// Unsupported window_kind -> alert returns
	svc, _ := newProbeLifecycleTestService(t)
	_, err := svc.handleProbeEvent(ctx, marshalAlertEvent(t,
		probeWindowEvent("redis:6379", "flapping", 1000, 0, 0)))
	require.NoError(t, err, "unsupported window kind must not fail the channel")

	// recentFailures' nil sink guard
	require.Nil(t, wired.recentFailures("agent-1", "redis:6379", 0))
}

func TestProbeLifecycleTransitionFailWarns(t *testing.T) {
	ctx := context.Background()
	l := brokenAlertsLifecycle(t)

	// firing transition persistence failure -> alert degrades, not escalated to an error
	l.onWindow(ctx, "agent-1", probeWindowEvent("redis:6379", "unavailable", 1000, 0, 0))
	// resolved transition persistence failure -> same as above
	l.onWindow(ctx, "agent-1", probeWindowEvent("redis:6379", "recovered", 1000, 13000, 12000))
}

func TestProbeLifecycleResolvedReplayIdempotent(t *testing.T) {
	svc, alertModel := newProbeLifecycleTestService(t)
	ctx := context.Background()

	_, err := svc.handleProbeEvent(ctx, marshalAlertEvent(t,
		probeWindowEvent("redis:6379", "unavailable", 1000, 0, 0)))
	require.NoError(t, err)
	_, err = svc.handleProbeEvent(ctx, marshalAlertEvent(t,
		probeWindowEvent("redis:6379", "recovered", 1000, 13000, 12000)))
	require.NoError(t, err)
	// recovered replay (reconnect replay) -> resolved idempotency, terminal rows untouched
	_, err = svc.handleProbeEvent(ctx, marshalAlertEvent(t,
		probeWindowEvent("redis:6379", "recovered", 1000, 13000, 12000)))
	require.NoError(t, err)

	row, err := alertModel.FindByAlertID(ctx, probeAlertID("agent-1", "redis:6379"))
	require.NoError(t, err)
	require.Equal(t, "resolved", row.Status)
}
