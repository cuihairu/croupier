package main

// Additional coverage sweep (dev-seed package 82%, main 0%, runMain 35%, seeder error wings all empty):
//
//  1. All main()/runMain branches -- exit injection point + os.Args cover the main body; dead-port
//     postgres dsn -> database open failure (1); junk-file dsn -> table creation failure (1); games table
//     preloaded with a NOT NULL column without a default -> AutoMigrate tolerates it but seedGames INSERT violates it
//     -> seedAll failure (1); empty dsn + t.Chdir temp dir -> success (0).
//  2. Double injection on seeder error wings (same approach as internal/svc batch C):
//     read wing (sentinel Count / Pluck) -> DropTable makes the table missing, causing an error;
//     write wing (FirstOrCreate / Create / CreateInBatches) -> after full preload,
//     Unscoped hard-delete the k-th group of rows + PRAGMA query_only rejects writes -- earlier groups read-hit,
//     the k-th group read-misses and the write is rejected. Iterating k over all groups covers every write wing of that seeder.
//  3. seedHeavy 10k full dataset is preloaded once; later error wings build missing-table/write-refusal variants on it.

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/db"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/require"
)

// seededDB is a fully pre-seeded database (seedAll lightweight mode), used as the base for error injection.
func seededDB(t *testing.T) *gorm.DB {
	t.Helper()
	gdb := openTestDB(t)
	require.NoError(t, seedAll(gdb, false))
	return gdb
}

// delAll hard-deletes all rows in a table (Unscoped bypasses soft delete so soft-deleted rows cannot skew read-hit checks).
func delAll(m interface{}) func(*gorm.DB) error {
	return func(gdb *gorm.DB) error {
		return gdb.Unscoped().Where("1 = 1").Delete(m).Error
	}
}

// writeRefusingDB switches the connection to read-only: PRAGMA applies per connection, so the pool is locked to 1
// to ensure later operations reuse the same write-refusing connection (same injection as internal/svc coverage_c).
func writeRefusingDB(t *testing.T, gdb *gorm.DB) {
	t.Helper()
	sqlDB, err := gdb.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, gdb.Exec("PRAGMA query_only = ON").Error)
}

// ---- main / runMain ----

// The main body was previously at 0%: cover the exit injection point -> runMain (-h -> 0) -> injection point receives the exit code.
func TestMain_OverridesExitAndCallsRunMain(t *testing.T) {
	called := -1
	origExit, origArgs := exit, os.Args
	t.Cleanup(func() { exit, os.Args = origExit, origArgs })
	exit = func(code int) { called = code }
	os.Args = []string{"dev-seed", "-h"}
	main()
	require.Equal(t, 0, called, "main 应把 runMain 返回码交给 exit")
}

func TestRunMain_HelpFlagReturnsZero(t *testing.T) {
	require.Equal(t, 0, runMain("dev-seed", []string{"-h"}, io.Discard))
}

// Dead-port postgres: gorm.Open fails its init ping -> "open database failed" -> 1.
func TestRunMain_OpenDatabaseFailed(t *testing.T) {
	var out bytes.Buffer
	code := runMain("dev-seed", []string{
		"-dsn", "postgres://croupier:croupier@127.0.0.1:1/croupier?sslmode=disable",
	}, &out)
	require.Equal(t, 1, code)
	require.Contains(t, out.String(), "打开数据库失败")
}

// Read-only database file: a valid empty DB chmod 0400 -> Open falls back to read-only and succeeds, then the first
// AutoMigrate CREATE TABLE hits "attempt to write a readonly database" -> "table creation failed" -> 1.
// (A junk file cannot reach this branch: glebarez validates the file header during Open and lands in open failure.)
func TestRunMain_AutoMigrateFailed(t *testing.T) {
	dsn := "file:" + filepath.Join(t.TempDir(), "readonly.db")
	gdb, err := db.Open(dsn)
	require.NoError(t, err)
	sqlDB, err := gdb.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())
	require.NoError(t, os.Chmod(strings.TrimPrefix(dsn, "file:"), 0o400))

	var out bytes.Buffer
	code := runMain("dev-seed", []string{"-dsn", dsn}, &out)
	require.Equal(t, 1, code)
	require.Contains(t, out.String(), "建表失败")
}

// The games table is preloaded with a NOT NULL column without a default that the model does not know: AutoMigrate only adds columns and never drops them
// (table creation passes), and seedGames' INSERT omits that column -> constraint violation -> seedAll wraps -> 1.
func TestRunMain_SeedAllFailed(t *testing.T) {
	dsn := "file:" + filepath.Join(t.TempDir(), "partial-schema.db")
	gdb, err := db.Open(dsn)
	require.NoError(t, err)
	require.NoError(t, gdb.Exec(
		"CREATE TABLE games (id INTEGER PRIMARY KEY AUTOINCREMENT, extra_required TEXT NOT NULL)",
	).Error)
	sqlDB, err := gdb.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	var out bytes.Buffer
	code := runMain("dev-seed", []string{"-dsn", dsn}, &out)
	require.Equal(t, 1, code)
	require.Contains(t, out.String(), "games:", "seedAll 包装错误应带 step 名")
}

// Success path: empty dsn falls back to the default data/croupier.db (t.Chdir isolates CWD) -> 0 plus a completion message.
func TestRunMain_SuccessOnFreshDefaultDSN(t *testing.T) {
	t.Chdir(t.TempDir())
	var out bytes.Buffer
	code := runMain("dev-seed", nil, &out)
	require.Equal(t, 0, code)
	require.Contains(t, out.String(), "完成")
}

// ---- seedAll wiring wing ----

// seedAll(heavy=true) on a write-refusing DB: the steps append block plus the wrapper branch for the first seeder failure.
func TestSeedAll_AppendsHeavyAndWrapsSeederFailure(t *testing.T) {
	gdb := seededDB(t)
	writeRefusingDB(t, gdb)
	err := seedAll(gdb, true)
	require.Error(t, err)
	require.Contains(t, err.Error(), "games:", "包装错误应带首个失败 step 名")
}

// ---- seeder write wing: preload -> hard-delete the k-th group -> rerun with writes refused ----

func TestSeeders_WriteGroupRefusedByQueryOnly(t *testing.T) {
	cases := []struct {
		name   string
		seeder func(*gorm.DB) error
		wipe   func(*gorm.DB) error
	}{
		{"seedGames/games", seedGames, delAll(&model.Game{})},
		{"seedGames/env_bindings", seedGames, delAll(&model.GameEnvBinding{})},
		{"seedAccounts/roles", seedAccounts, delAll(&model.Role{})},
		{"seedAccounts/permissions", seedAccounts, delAll(&model.Permission{})},
		{"seedAccounts/role_permissions", seedAccounts, delAll(&model.RolePermission{})},
		{"seedAccounts/admins", seedAccounts, delAll(&model.Admin{})},
		{"seedAccounts/admin_roles", seedAccounts, delAll(&model.AdminRole{})},
		{"seedAnnouncements/announcements", seedAnnouncements, delAll(&model.Announcement{})},
		{"seedAnnouncements/reads", seedAnnouncements, delAll(&model.AnnouncementRead{})},
		{"seedMessages/messages", seedMessages, delAll(&model.Message{})},
		{"seedFAQ/categories", seedFAQ, delAll(&model.FAQCategory{})},
		{"seedFAQ/faqs", seedFAQ, delAll(&model.FAQ{})},
		{"seedFunctions/functions", seedFunctions, delAll(&model.Function{})},
		{"seedPages/page_specs", seedPages, delAll(&model.PageSpec{})},
		{"seedPlayers/players", seedPlayers, delAll(&model.Player{})},
		{"seedTickets/tickets", seedTickets, delAll(&model.Ticket{})},
		{"seedFeedback/feedbacks", seedFeedback, delAll(&model.Feedback{})},
		{"seedBugs/bugs", seedBugs, delAll(&model.Bug{})},
		{"seedSchedules/task_schedules", seedSchedules, delAll(&model.TaskSchedule{})},
		{"seedConfigVersions/versions", seedConfigVersions, func(gdb *gorm.DB) error {
			return gdb.Unscoped().Where("key LIKE ?", "seed.%").Delete(&model.ConfigVersion{}).Error
		}},
		{"seedEdges/edge_p0_game", seedEdges, func(gdb *gorm.DB) error {
			return gdb.Unscoped().Where("game_id = ?", "edge-p0").Delete(&model.Game{}).Error
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gdb := seededDB(t)
			require.NoError(t, tc.wipe(gdb), "擦除第 k 组基底行")
			writeRefusingDB(t, gdb)
			require.Error(t, tc.seeder(gdb), "第 k 组读未命中后写入应被 query_only 拒绝")
		})
	}
}

// seedEdges write-wing special case: on an empty DB count 0 < target -> the first edge group is refused by CreateInBatches.
func TestSeedEdges_CreateInBatchesRefusedOnEmpty(t *testing.T) {
	gdb := openTestDB(t)
	writeRefusingDB(t, gdb)
	require.Error(t, seedEdges(gdb))
}

// Comment write-wing special case: comments are written after the ticket sentinel early-return, so write refusal cannot reach it -- use missing-table injection instead:
// hard-delete ticket rows (sentinel misses -> ticket Create succeeds) + drop the comment table -> comment Create hits the missing table.
func TestSeedTickets_CommentCreateFailsOnMissingTable(t *testing.T) {
	gdb := seededDB(t)
	require.NoError(t, delAll(&model.Ticket{})(gdb))
	require.NoError(t, gdb.Migrator().DropTable(&model.TicketComment{}))
	require.Error(t, seedTickets(gdb))
}

// admins/adminRoles write-wing special case: role_permissions' OnConflict Create has no existence
// check (replayed as INSERT...DO NOTHING), so under write refusal the links wing fails first and both target wings are
// never reached -- use missing-table injection instead (links replay is a no-op and passes).
func TestSeedAccounts_AdminGroupsFailOnMissingTables(t *testing.T) {
	t.Run("admins_first_or_create_missing_table", func(t *testing.T) {
		gdb := seededDB(t)
		require.NoError(t, gdb.Migrator().DropTable(&model.Admin{}))
		require.Error(t, seedAccounts(gdb), "links no-op 后 admins FirstOrCreate 撞缺表")
	})
	t.Run("admin_roles_create_missing_table", func(t *testing.T) {
		gdb := seededDB(t)
		require.NoError(t, gdb.Migrator().DropTable(&model.AdminRole{}))
		require.Error(t, seedAccounts(gdb), "links/admins 放行后 adminRoles Create 撞缺表")
	})
}

// ---- read wing: missing table means error ----

func TestSeeder_ReadSentinels_FailOnMissingTables(t *testing.T) {
	cases := []struct {
		name   string
		seeder func(*gorm.DB) error
		drop   interface{}
	}{
		{"seedTickets/sentinel_count", seedTickets, &model.Ticket{}},
		{"seedFeedback/sentinel_count", seedFeedback, &model.Feedback{}},
		{"seedBugs/sentinel_count", seedBugs, &model.Bug{}},
		{"seedBugs/ticket_pluck", seedBugs, &model.Ticket{}}, // bugs sentinel passes on an empty DB -> Pluck hits the missing table
		{"seedConfigVersions/sentinel_count", seedConfigVersions, &model.ConfigVersion{}},
		{"seedEdges/player_count", seedEdges, &model.Player{}},
		{"seedHeavy/player_count", seedHeavy, &model.Player{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gdb := openTestDB(t)
			require.NoError(t, gdb.Migrator().DropTable(tc.drop))
			require.Error(t, tc.seeder(gdb), "读哨兵/Pluck 撞缺表应报错")
		})
	}
}

// ---- seedHeavy 10k: one preload covers the remaining two wings ----

// Write refusal on an empty DB: player count 0 < total -> the first CreateInBatches is refused (no need to preload 10k rows).
func TestSeedHeavy_PlayersCreateRefusedOnEmpty(t *testing.T) {
	gdb := openTestDB(t)
	writeRefusingDB(t, gdb)
	require.Error(t, seedHeavy(gdb))
}

// After a full 10k preload: tickets table missing -> player sentinel hits and skips, ticket count hits the missing table;
// after recreating an empty table and refusing writes -> ticket count 0 -> final CreateInBatches is refused.
func TestSeedHeavy_TicketsCountErrorAndFinalCreateRefused(t *testing.T) {
	gdb := openTestDB(t)
	require.NoError(t, seedHeavy(gdb))

	require.NoError(t, gdb.Migrator().DropTable(&model.Ticket{}))
	require.Error(t, seedHeavy(gdb), "玩家哨兵命中跳过 → 工单计数撞缺表")

	require.NoError(t, gdb.AutoMigrate(&model.Ticket{}))
	writeRefusingDB(t, gdb)
	require.Error(t, seedHeavy(gdb), "工单计数 0 → 尾部 CreateInBatches 应被拒")
}

// ---- helpers ----

// Invalid JSON returns an empty map (all seed data is literals, so invalid JSON is a bug).
func TestModelJSONMap_InvalidJSONReturnsEmpty(t *testing.T) {
	require.Empty(t, modelJSONMap("{bad"))
	m := modelJSONMap(`{"a":1}`)
	require.Equal(t, float64(1), m["a"])
}
