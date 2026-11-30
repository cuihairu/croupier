// Unit coverage for herald alert outlet wiring (plugin-mechanism §5/M2) and
// supervisor event-to-envelope mapping: off by default, missing baseUrl/token
// degrades without registering, registers immediately when enabled, and only
// breaker_tripped is consumed (other closed-set types ignored with zero outlet changes).
package svc

import (
	"context"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/config"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/outlet"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	opsv1 "github.com/cuihairu/croupier/pkg/pb/croupier/ops/v1"
	gsqlite "github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func svcWithHerald(t *testing.T, cfg config.HeraldConfig) (*ServiceContext, *reg.MetricsStore) {
	t.Helper()
	store := reg.NewMetricsStoreWithConfig(reg.MetricsStoreConfig{MaxMemoryEntries: 2, MaxTotalEntries: 10})
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	pinMemorySQLite(t, db)
	if err := db.AutoMigrate(&model.Message{}); err != nil {
		t.Fatalf("migrate messages: %v", err)
	}
	ctx := &ServiceContext{Config: config.Config{Herald: cfg}, MetricsStore: store, DB: db}
	return ctx, store
}

// pinMemorySQLite pins a single connection: each :memory: sqlite connection is an
// independent empty database, so concurrent outlet async-delivery writes and test
// assertion reads can open a second connection in the pool (false "no such table"
// failures); pinning to one connection keeps migration and reads/writes on the
// same connection (same pattern used in the coverage tests).
func pinMemorySQLite(t *testing.T, db *gorm.DB) {
	t.Helper()
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("wrap sqlite pool: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
}

func TestRegisterOutletsDisabledByDefault(t *testing.T) {
	t.Setenv("HERALD_TRIGGER_TOKEN", "tok")
	ctx, store := svcWithHerald(t, config.HeraldConfig{Enabled: false, BaseURL: "http://herald:8080"})
	registerOutlets(ctx)

	// off = no external outlet: noop registered, in-app outlet still present - supervisor
	// events still land in the messages table via the hook (level=critical mapping,
	// source=agent-1).
	store.Add("agent-1", &opsv1.MetricsReport{SupervisorEvents: []*opsv1.SupervisorEvent{
		{Seq: 1, TsUnix: 100, Event: "breaker_tripped"},
	}})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var count int64
		if err := ctx.DB.Model(&model.Message{}).Count(&count).Error; err != nil {
			t.Fatalf("count messages: %v", err)
		}
		if count > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	var msg model.Message
	if err := ctx.DB.Order("id DESC").First(&msg).Error; err != nil {
		t.Fatalf("read message: %v", err)
	}
	if msg.Level != "critical" || msg.Source != "agent-1" || msg.Type != "alert" {
		t.Fatalf("message = %+v, want level=critical source=agent-1 type=alert", msg)
	}
	if msg.Scope == nil || string(msg.Scope) == "null" || string(msg.Scope) == "" {
		t.Fatalf("scope must carry agentId: %s", msg.Scope)
	}
}

func TestRegisterOutletsMissingBaseUrlSkips(t *testing.T) {
	t.Setenv("HERALD_TRIGGER_TOKEN", "tok")
	ctx, store := svcWithHerald(t, config.HeraldConfig{Enabled: true})
	registerOutlets(ctx)

	// baseUrl missing: herald is not registered, degrades to noop (events are
	// still stored, no panic).
	store.Add("agent-1", &opsv1.MetricsReport{SupervisorEvents: []*opsv1.SupervisorEvent{
		{Seq: 1, TsUnix: 100, Event: "breaker_tripped"},
	}})
}

func TestRegisterOutletsMissingTokenSkips(t *testing.T) {
	// HERALD_TRIGGER_TOKEN unset: degrade to warning log + noop registration.
	t.Setenv("HERALD_TRIGGER_TOKEN", "")
	ctx, _ := svcWithHerald(t, config.HeraldConfig{Enabled: true, BaseURL: "http://herald:8080"})
	registerOutlets(ctx)
}

func TestSupervisorEventToOutletIgnoresNonBreaker(t *testing.T) {
	// Non-breaker_tripped and nil events silently ignored (zero consumption
	// outside the closed set); nil manager falls back without panic.
	man := outlet.NewManager()
	hook := supervisorEventToOutlet(man)
	hook(context.Background(), "agent-1", &opsv1.SupervisorEvent{Seq: 1, Event: "detect_down"})
	hook(context.Background(), "agent-1", nil)
	nilHook := supervisorEventToOutlet(nil)
	nilHook(context.Background(), "agent-1", &opsv1.SupervisorEvent{Seq: 2, Event: "breaker_tripped"})
}

func TestSupervisorEventToOutletEnvelopeFields(t *testing.T) {
	ch := make(chan outlet.AlertEvent, 4)
	man := outlet.NewManager()
	man.Register(&captureOutlet{out: ch})
	hook := supervisorEventToOutlet(man)
	waitFor := func() outlet.AlertEvent {
		select {
		case ev := <-ch:
			return ev
		case <-time.After(2 * time.Second):
			t.Fatal("no envelope delivered within 2s")
			return outlet.AlertEvent{}
		}
	}

	hook(context.Background(), "agent-1", &opsv1.SupervisorEvent{
		Seq:     42,
		TsUnix:  1760000000,
		Event:   "breaker_tripped",
		Process: "gameserver",
		Message: "too many restart failures",
	})

	ev := waitFor()
	if ev.Kind != outlet.KindSupervisorBreaker || ev.Severity != outlet.SeverityCritical {
		t.Fatalf("kind/severity = %s/%s", ev.Kind, ev.Severity)
	}
	if ev.EventID != "agent-1:42" {
		t.Fatalf("EventID = %s, want agent-1:42（seq 跨 agent 重启归零，必携前缀）", ev.EventID)
	}
	if ev.DedupKey != "supervisor.breaker_tripped:agent-1:42" {
		t.Fatalf("DedupKey = %s", ev.DedupKey)
	}
	if ev.Title == "" || ev.Body != "too many restart failures" {
		t.Fatalf("title/body = %q / %q", ev.Title, ev.Body)
	}
	if ev.OccurredAtUnixMs != 1760000000000 {
		t.Fatalf("OccurredAtUnixMs = %d", ev.OccurredAtUnixMs)
	}
	if ev.Scope.AgentID != "agent-1" {
		t.Fatalf("Scope.AgentID = %s", ev.Scope.AgentID)
	}

	// Empty message -> body fallback text.
	hook(context.Background(), "agent-1", &opsv1.SupervisorEvent{
		Seq: 43, TsUnix: 1760000001, Event: "breaker_tripped", Process: "gameserver",
	})
	if ev := waitFor(); ev.Body == "" {
		t.Fatal("empty message must fall back to default body")
	}
}

// captureOutlet sends the envelope into the channel (test-only, no shared state
// across goroutines).
type captureOutlet struct {
	out chan<- outlet.AlertEvent
}

func (c *captureOutlet) Name() string { return "capture" }

func (c *captureOutlet) Deliver(ctx context.Context, ev outlet.AlertEvent) (outlet.DeliveryOutcome, error) {
	c.out <- ev
	return outlet.DeliveryOutcome{Delivered: true, Channel: "capture"}, nil
}
