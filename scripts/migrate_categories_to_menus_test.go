package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestMigrateCategoriesToMenusScript runs
// scripts/migrate-categories-to-menus.sql on an in-memory sqlite database, verifying menu
// generation, page attachment, idempotent reruns, and consistency-check queries.
func TestMigrateCategoriesToMenusScript(t *testing.T) {
	scriptPath := filepath.Join("migrate-categories-to-menus.sql")
	raw, err := os.ReadFile(scriptPath)
	require.NoError(t, err, "迁移脚本必须存在且可读: %s", scriptPath)

	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "migrate.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.PageSpec{}, &model.MenuItem{}))

	seedLegacyPages(t, db)

	statements := splitSQLStatements(string(raw))
	require.GreaterOrEqual(t, len(statements), 2, "脚本应包含建菜单+挂载两条写入语句")

	// First pass (write statements + two verification queries)
	for _, stmt := range statements[:2] {
		require.NoError(t, db.Exec(stmt).Error, "执行失败: %.80s", stmt)
	}

	// Check 1: no unattached category pages
	var unmapped int64
	require.NoError(t, db.Raw(statements[2]).Scan(&unmapped).Error)
	assert.Zero(t, unmapped, "所有分类页面都应挂载到菜单")

	// Check 2: menu -> page counts
	type menuCount struct {
		GameID    string
		Env       string
		MenuKey   string
		PageCount int64
	}
	var counts []menuCount
	require.NoError(t, db.Raw(statements[3]).Scan(&counts).Error)
	byKey := map[string]int64{}
	for _, c := range counts {
		byKey[c.GameID+"/"+c.Env+"/"+c.MenuKey] = c.PageCount
	}
	assert.EqualValues(t, 2, byKey["demo-game/development/resource"])
	assert.EqualValues(t, 1, byKey["demo-game/development/operation"])
	assert.EqualValues(t, 1, byKey["other-game/development/resource"])
	assert.Len(t, counts, 3, "三个 (game,env,category) 组合各生成一个菜单")

	// Spot-check attachment correctness
	var playerPage model.PageSpec
	require.NoError(t, db.Where("page_key = ?", "resource--player").First(&playerPage).Error)
	require.NotNil(t, playerPage.MenuID)
	var menu model.MenuItem
	require.NoError(t, db.Where("game_id = ? AND env = ? AND menu_key = ?",
		"demo-game", "development", "resource").First(&menu).Error)
	assert.Equal(t, menu.ID, *playerPage.MenuID)
	// labels take the value from the most recently updated page
	assert.JSONEq(t, `{"zh-CN":"资源管理","en-US":"Resource"}`, menu.Labels)
	assert.True(t, menu.IsVisible)
	assert.Equal(t, 1, menu.SortOrder, "sort_order 继承 category_order 最小值")

	// Idempotence: rerunning the write statements creates no duplicate menus, keeps menu_id
	for _, stmt := range statements[:2] {
		require.NoError(t, db.Exec(stmt).Error)
	}
	var menuTotal int64
	require.NoError(t, db.Model(&model.MenuItem{}).Count(&menuTotal).Error)
	assert.EqualValues(t, 3, menuTotal, "重跑不得产生重复菜单")
	require.NoError(t, db.Raw(statements[2]).Scan(&unmapped).Error)
	assert.Zero(t, unmapped)
}

func seedLegacyPages(t *testing.T, db *gorm.DB) {
	t.Helper()
	// Existing-DB shape: old column category_labels_json is no longer in the model
	// (removed in T-M8); the migration target DB still has it, so add it and seed via raw SQL.
	require.NoError(t, db.Exec("ALTER TABLE page_specs ADD COLUMN category_labels_json TEXT").Error)
	rows := []model.PageSpec{
		{
			GameID: "demo-game", Env: "development", PageKey: "resource--player",
			CategoryKey: "resource", CategoryOrder: 1, SpecJSON: `{}`,
		},
		{
			GameID: "demo-game", Env: "development", PageKey: "resource--order",
			CategoryKey: "resource", CategoryOrder: 2, SpecJSON: `{}`,
		},
		{
			GameID: "demo-game", Env: "development", PageKey: "operation--announce",
			CategoryKey: "operation", CategoryOrder: 2, SpecJSON: `{}`,
		},
		{
			GameID: "other-game", Env: "development", PageKey: "resource--leaderboard",
			CategoryKey: "resource", CategoryOrder: 1, SpecJSON: `{}`,
		},
		{
			// Uncategorized page: not part of the migration
			GameID: "demo-game", Env: "development", PageKey: "uncategorized",
			CategoryKey: "", SpecJSON: `{}`,
		},
	}
	for i := range rows {
		require.NoError(t, db.Create(&rows[i]).Error)
	}
	labels := map[string]string{
		"resource--player":      `{"zh-CN":"资源管理","en-US":"Resource"}`,
		"resource--order":       `{"zh-CN":"资源管理(旧)","en-US":"Resource"}`,
		"operation--announce":   `{"zh-CN":"运营工具"}`,
		"resource--leaderboard": `{"zh-CN":"资源"}`,
	}
	for pageKey, labelJSON := range labels {
		require.NoError(t, db.Exec("UPDATE page_specs SET category_labels_json = ? WHERE page_key = ?", labelJSON, pageKey).Error)
	}
	// Make the "most recently updated" page under resource the one with correct labels
	// (CURRENT_TIMESTAMP has second precision, same-second ties; explicitly shift one day ahead)
	require.NoError(t, db.Exec("UPDATE page_specs SET updated_at = datetime('now', '+1 day') WHERE page_key = 'resource--player'").Error)
}

// splitSQLStatements splits the script on semicolons (the script guarantees no semicolon literals inside statements).
func splitSQLStatements(script string) []string {
	var out []string
	for _, stmt := range strings.Split(script, ";") {
		if strings.TrimSpace(stmt) == "" {
			continue
		}
		out = append(out, stmt)
	}
	return out
}
