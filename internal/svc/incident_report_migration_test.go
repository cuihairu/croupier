package svc

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/cuihairu/croupier/internal/db/migrate"
	"github.com/cuihairu/croupier/internal/model"
	gsqlite "github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestGoMigrations_ReportDistributionCatchUp regression: an existing database
// past baseline (no incident_reports/external_tokens tables, no five notification
// columns on messages, no task_schedules.kind column, rows in both existing
// tables) is caught up by 0041, creating tables and backfilling columns;
// existing rows are preserved and writable - model columns alone are not a
// completed migration (0027 incident family defense,
// docs/design/incident-reports.md §2.5).
func TestGoMigrations_ReportDistributionCatchUp(t *testing.T) {
	db := openMigrationTestDB(t)
	ctx := context.Background()

	if err := autoMigrate(db); err != nil {
		t.Fatalf("autoMigrate: %v", err)
	}
	// Seed the pre-0041 shape: one row each in messages/task_schedules (old
	// columns only), then drop the new columns and two new tables to simulate the
	// existing database (sqlite's DropColumn rebuilds the table but preserves rows).
	if err := db.Exec(`INSERT INTO messages (created_at, updated_at, recipient, type, title, content, status)
		VALUES (datetime('now'), datetime('now'), 'alice', 'system', 'legacy notice', 'body', 0)`).Error; err != nil {
		t.Fatalf("seed legacy message: %v", err)
	}
	if err := db.Exec(`INSERT INTO task_schedules (created_at, updated_at, name, cron_expr, game_id, env, function_id, status)
		VALUES (datetime('now'), datetime('now'), 'legacy job', '0 9 * * 1', 'demo', 'prod', 'game.kick', 'active')`).Error; err != nil {
		t.Fatalf("seed legacy schedule: %v", err)
	}
	if err := db.Migrator().DropTable(&model.IncidentReport{}); err != nil {
		t.Fatalf("drop incident_reports: %v", err)
	}
	if err := db.Migrator().DropTable(&model.ExternalToken{}); err != nil {
		t.Fatalf("drop external_tokens: %v", err)
	}
	for _, col := range []string{"Level", "Source", "RefType", "RefID", "Scope"} {
		if err := db.Migrator().DropColumn(&model.Message{}, col); err != nil {
			t.Fatalf("drop messages.%s: %v", col, err)
		}
	}
	if err := db.Migrator().DropColumn(&model.TaskSchedule{}, "Kind"); err != nil {
		t.Fatalf("drop task_schedules.kind: %v", err)
	}
	if _, err := migrate.EnsureUpToDate(ctx, db, migrate.ScopeSingle, func(db *gorm.DB) error {
		return nil // baseline already done; AutoMigrate must not run again
	}); err != nil {
		t.Fatalf("EnsureUpToDate: %v", err)
	}
	if !db.Migrator().HasTable(&model.IncidentReport{}) {
		t.Fatal("incident_reports table not created by 0041")
	}
	if !db.Migrator().HasTable(&model.ExternalToken{}) {
		t.Fatal("external_tokens table not created by 0041")
	}
	for _, col := range []string{"Level", "Source", "RefType", "RefID", "Scope"} {
		if !db.Migrator().HasColumn(&model.Message{}, col) {
			t.Fatalf("messages.%s not backfilled by 0041", col)
		}
	}
	if !db.Migrator().HasColumn(&model.TaskSchedule{}, "Kind") {
		t.Fatal("task_schedules.kind not backfilled by 0041")
	}
	// Backfill contract: existing rows get level=info / kind=function
	var level string
	if err := db.Raw("SELECT level FROM messages WHERE type = 'system'").Scan(&level).Error; err != nil {
		t.Fatalf("read legacy message level: %v", err)
	}
	if level != model.MessageLevelInfo {
		t.Fatalf("legacy message level = %q, want %q", level, model.MessageLevelInfo)
	}
	var kind string
	if err := db.Raw("SELECT kind FROM task_schedules WHERE name = 'legacy job'").Scan(&kind).Error; err != nil {
		t.Fatalf("read legacy schedule kind: %v", err)
	}
	if kind != model.ScheduleKindFunction {
		t.Fatalf("legacy schedule kind = %q, want %q", kind, model.ScheduleKindFunction)
	}
	// Writable after backfill (reproves the write path that breaks when
	// the columns are missing)
	if err := db.Exec("UPDATE messages SET ref_type = 'incident', ref_id = '7' WHERE type = 'system'").Error; err != nil {
		t.Fatalf("update legacy message refs: %v", err)
	}
	if err := db.Exec("UPDATE task_schedules SET kind = 'incident_report' WHERE name = 'legacy job'").Error; err != nil {
		t.Fatalf("update legacy schedule kind: %v", err)
	}
}

// TestMigrateReportDistributionIdempotent: an empty database does not error
// (new tables are created); rows whose columns exist but hold empty values
// (simulating historical shape without default backfill) are backfilled, and
// repeated runs neither error nor rewrite values.
func TestMigrateReportDistributionIdempotent(t *testing.T) {
	sqlDB := openRawSQLiteDBG(t)
	if err := migrateReportDistribution(context.Background(), sqlDB); err != nil {
		t.Fatalf("empty db should not error, got %v", err)
	}

	db, err := gorm.Open(gsqlite.Open(filepath.Join(t.TempDir(), "m41.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := db.AutoMigrate(&model.Message{}, &model.TaskSchedule{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// Explicitly write empty values to bypass column defaults, constructing
	// the "backfilled-later" historical shape
	if err := db.Exec(`INSERT INTO messages (created_at, updated_at, recipient, type, status, level)
		VALUES (datetime('now'), datetime('now'), 'bob', 'system', 0, '')`).Error; err != nil {
		t.Fatalf("seed empty-level message: %v", err)
	}
	if err := db.Exec(`INSERT INTO task_schedules (created_at, updated_at, name, cron_expr, game_id, env, function_id, status, kind)
		VALUES (datetime('now'), datetime('now'), 'empty kind', '0 9 * * 1', 'demo', 'prod', 'game.kick', 'active', '')`).Error; err != nil {
		t.Fatalf("seed empty-kind schedule: %v", err)
	}
	sqlDB2, err := db.DB()
	if err != nil {
		t.Fatalf("sql.DB: %v", err)
	}
	for i := 0; i < 2; i++ {
		if err := migrateReportDistribution(context.Background(), sqlDB2); err != nil {
			t.Fatalf("run %d: %v", i+1, err)
		}
	}
	var level string
	if err := db.Raw("SELECT level FROM messages WHERE recipient = 'bob'").Scan(&level).Error; err != nil {
		t.Fatalf("read level: %v", err)
	}
	if level != model.MessageLevelInfo {
		t.Fatalf("level = %q, want backfilled %q", level, model.MessageLevelInfo)
	}
	var kind string
	if err := db.Raw("SELECT kind FROM task_schedules WHERE name = 'empty kind'").Scan(&kind).Error; err != nil {
		t.Fatalf("read kind: %v", err)
	}
	if kind != model.ScheduleKindFunction {
		t.Fatalf("kind = %q, want backfilled %q", kind, model.ScheduleKindFunction)
	}
	var msgs, schedules int64
	if err := db.Model(&model.Message{}).Count(&msgs).Error; err != nil {
		t.Fatalf("count messages: %v", err)
	}
	if msgs != 1 {
		t.Fatalf("messages = %d, want 1 (backfill must not duplicate rows)", msgs)
	}
	if err := db.Model(&model.TaskSchedule{}).Count(&schedules).Error; err != nil {
		t.Fatalf("count schedules: %v", err)
	}
	if schedules != 1 {
		t.Fatalf("task_schedules = %d, want 1", schedules)
	}
}
