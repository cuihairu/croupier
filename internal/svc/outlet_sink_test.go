package svc

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/platform/outlet"
	gsqlite "github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// TestMessageSinkUpsertFoldsRepushAndUpgradesLevel verifies repush idempotency on the in-station side:
// the same (recipient, ref_type, ref_id) creates no new row, the level only ever rises, and different
// recipients never overwrite each other (incident-reports §6 repush chain).
func TestMessageSinkUpsertFoldsRepushAndUpgradesLevel(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	pinMemorySQLite(t, db)
	if err := db.AutoMigrate(&model.Message{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	sink := messageSink{db: db}
	notice := outlet.StationNotice{
		To: "leader-a", Type: "report", Title: "t1", Content: "c1",
		Level: "info", Source: "incident_report", RefType: "report", RefID: "report:week:1:client",
		Scope: map[string]any{"categories": []string{"client"}},
	}
	if err := sink.Create(context.Background(), notice); err != nil {
		t.Fatalf("create: %v", err)
	}
	// Same-key repush: no new row, the level only ever rises.
	notice.Level = "warn"
	notice.Title = "t2"
	if err := sink.Create(context.Background(), notice); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	var count int64
	if err := db.Model(&model.Message{}).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Fatalf("rows = %d, want 1（重推折叠）", count)
	}
	var msg model.Message
	if err := db.First(&msg).Error; err != nil {
		t.Fatalf("read: %v", err)
	}
	if msg.Level != "warn" || msg.Title != "t2" {
		t.Fatalf("msg = %s/%s, want warn/t2", msg.Level, msg.Title)
	}
	// Downgraded repush does not change the level.
	notice.Level = "info"
	if err := sink.Create(context.Background(), notice); err != nil {
		t.Fatalf("downgrade: %v", err)
	}
	if err := db.First(&msg).Error; err != nil {
		t.Fatalf("reread: %v", err)
	}
	if msg.Level != "warn" {
		t.Fatalf("level downgraded to %s, want warn（只升不降）", msg.Level)
	}
	// Same ref for a different recipient: a new row (leader shards never overwrite each other).
	notice.Level = "info"
	notice.To = "leader-b"
	if err := sink.Create(context.Background(), notice); err != nil {
		t.Fatalf("create b: %v", err)
	}
	if err := db.Model(&model.Message{}).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 2 {
		t.Fatalf("rows = %d, want 2", count)
	}
}
