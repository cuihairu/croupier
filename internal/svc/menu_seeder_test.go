package svc

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Writes the seed file into a temp directory and returns the directory path.
func writeSeedFile(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, DefaultMenusFilename), []byte(content), 0o644))
	return dir
}

func TestLoadSeedMenus(t *testing.T) {
	t.Run("文件缺失 → 禁用不报错", func(t *testing.T) {
		seeds, err := LoadSeedMenus(t.TempDir())
		require.NoError(t, err)
		assert.Nil(t, seeds)
	})

	t.Run("空数组 → 禁用不报错", func(t *testing.T) {
		dir := writeSeedFile(t, "[]")
		seeds, err := LoadSeedMenus(dir)
		require.NoError(t, err)
		assert.Nil(t, seeds)
	})

	t.Run("合法文件解析字段", func(t *testing.T) {
		dir := writeSeedFile(t, `[
			{"menuKey":"player","labels":{"zh-CN":"玩家","en-US":"Players"},"icon":"UserOutlined","sortOrder":10},
			{"menuKey":"audit","labels":{"zh-CN":"审计"},"isVisible":false}
		]`)
		seeds, err := LoadSeedMenus(dir)
		require.NoError(t, err)
		require.Len(t, seeds, 2)
		assert.Equal(t, "player", seeds[0].MenuKey)
		assert.Equal(t, "Players", seeds[0].Labels["en-US"])
		assert.Equal(t, 10, seeds[0].SortOrder)
		assert.True(t, seeds[0].IsVisibleOrDefault())
		// explicit isVisible false takes effect
		assert.False(t, seeds[1].IsVisibleOrDefault())
	})

	t.Run("非法 menuKey → 整体禁用", func(t *testing.T) {
		dir := writeSeedFile(t, `[{"menuKey":"1player","labels":{"zh-CN":"玩家"}}]`)
		_, err := LoadSeedMenus(dir)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid menuKey")
	})

	t.Run("labels 全空 → 整体禁用", func(t *testing.T) {
		dir := writeSeedFile(t, `[{"menuKey":"player","labels":{"zh-CN":""}}]`)
		_, err := LoadSeedMenus(dir)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "non-empty label")
	})

	t.Run("JSON 解析失败 → 报错", func(t *testing.T) {
		dir := writeSeedFile(t, `{not-json`)
		_, err := LoadSeedMenus(dir)
		require.Error(t, err)
	})
}

func TestMenuSeederEnsureSeeded(t *testing.T) {
	ctx := context.Background()

	newSeeder := func(t *testing.T, seeds []SeedMenuItem) (*MenuSeeder, *model.MenuItemModel, *gorm.DB) {
		t.Helper()
		db := setupTestDB(t)
		require.NoError(t, autoMigrate(db))
		mm := model.NewMenuItemModel(db)
		return NewMenuSeeder(mm, model.NewPlatformSettingModel(db), seeds), mm, db
	}

	seeds := []SeedMenuItem{
		{MenuKey: "player", Labels: map[string]string{"zh-CN": "玩家管理", "en-US": "Players"}, Icon: "UserOutlined", SortOrder: 10},
		{MenuKey: "operation", Labels: map[string]string{"zh-CN": "运营", "en-US": "Operations"}, SortOrder: 20},
	}

	t.Run("seeds 为空 → no-op", func(t *testing.T) {
		seeder, mm, _ := newSeeder(t, nil)
		assert.False(t, seeder.Enabled())
		seeder.EnsureSeeded(ctx, "g1", "dev")
		count, err := mm.CountByScope(ctx, "g1", "dev")
		require.NoError(t, err)
		assert.Zero(t, count)
	})

	t.Run("空 scope 首访种入；二次调用幂等", func(t *testing.T) {
		seeder, mm, _ := newSeeder(t, seeds)
		seeder.EnsureSeeded(ctx, "g1", "dev")

		items, err := mm.ListByScope(ctx, "g1", "dev")
		require.NoError(t, err)
		require.Len(t, items, 2)
		assert.Equal(t, "player", items[0].MenuKey)
		assert.Equal(t, 10, items[0].SortOrder)
		assert.Equal(t, "UserOutlined", items[0].Icon)
		assert.True(t, items[0].IsVisible)
		assert.Equal(t, "玩家管理", items[0].GetLabels()["zh-CN"])

		// Second call for the same scope: already marked in-process, no
		// re-import.
		seeder.EnsureSeeded(ctx, "g1", "dev")
		count, err := mm.CountByScope(ctx, "g1", "dev")
		require.NoError(t, err)
		assert.EqualValues(t, 2, count)
	})

	t.Run("scope 已有其它菜单 → 补缺种子且保留用户数据", func(t *testing.T) {
		seeder, mm, _ := newSeeder(t, seeds)
		// The user creates one menu first
		existing := &model.MenuItem{GameID: "g2", Env: "prod", MenuKey: "custom", IsVisible: true}
		require.NoError(t, existing.SetLabels(map[string]string{"zh-CN": "自定义"}))
		require.NoError(t, mm.Create(ctx, existing))

		seeder.EnsureSeeded(ctx, "g2", "prod")
		items, err := mm.ListByScope(ctx, "g2", "prod")
		require.NoError(t, err)
		require.Len(t, items, 3)
		keys := map[string]bool{}
		for _, it := range items {
			keys[it.MenuKey] = true
		}
		assert.True(t, keys["custom"])
		assert.True(t, keys["player"])
		assert.True(t, keys["operation"])
	})

	t.Run("scope 相互独立", func(t *testing.T) {
		seeder, mm, _ := newSeeder(t, seeds)
		seeder.EnsureSeeded(ctx, "g1", "dev")
		seeder.EnsureSeeded(ctx, "g1", "prod")
		for _, env := range []string{"dev", "prod"} {
			count, err := mm.CountByScope(ctx, "g1", env)
			require.NoError(t, err)
			assert.EqualValues(t, 2, count, "env=%s", env)
		}
	})

	t.Run("nil seeder 调用安全", func(t *testing.T) {
		var seeder *MenuSeeder
		assert.False(t, seeder.Enabled())
		seeder.EnsureSeeded(ctx, "g1", "dev") // must not panic
	})

	t.Run("半套残留 → 只补缺失 key", func(t *testing.T) {
		// The previous seed run was interrupted after landing 1 entry: the new
		// semantics backfill the missing operation by key.
		seeder, mm, _ := newSeeder(t, seeds)
		partial := &model.MenuItem{GameID: "g3", Env: "dev", MenuKey: "player", IsVisible: true}
		require.NoError(t, partial.SetLabels(map[string]string{"zh-CN": "玩家管理"}))
		require.NoError(t, mm.Create(ctx, partial))

		seeder.EnsureSeeded(ctx, "g3", "dev")
		count, err := mm.CountByScope(ctx, "g3", "dev")
		require.NoError(t, err)
		assert.EqualValues(t, 2, count)
	})

	t.Run("backfill 标记后用户删除的种子分类不复活", func(t *testing.T) {
		// Empty scope fully seeded → user deletes operation → simulate restart
		// (new seeder instance) → access again: operation must not come back
		// (the persistent marker already exists).
		seeder, mm, db := newSeeder(t, seeds)
		seeder.EnsureSeeded(ctx, "g6", "dev")
		op, err := mm.FindByScopeAndKey(ctx, "g6", "dev", "operation")
		require.NoError(t, err)
		require.NoError(t, mm.Delete(ctx, "g6", "dev", op.ID))

		restarted := NewMenuSeeder(mm, model.NewPlatformSettingModel(db), seeds)
		restarted.EnsureSeeded(ctx, "g6", "dev")
		count, err := mm.CountByScope(ctx, "g6", "dev")
		require.NoError(t, err)
		assert.EqualValues(t, 1, count) // only player remains
	})

	t.Run("种子文件是目录（读取失败）→ 报错禁用", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(dir, DefaultMenusFilename), 0o755))
		_, err := LoadSeedMenus(dir)
		require.Error(t, err)
	})

	t.Run("种子内重复 menuKey → 撞唯一索引跳过该条继续", func(t *testing.T) {
		dupSeeds := []SeedMenuItem{
			{MenuKey: "player", Labels: map[string]string{"zh-CN": "玩家管理"}},
			{MenuKey: "player", Labels: map[string]string{"zh-CN": "玩家管理-重复"}},
		}
		seeder, mm, _ := newSeeder(t, dupSeeds)
		seeder.EnsureSeeded(ctx, "g4", "dev")
		// The second create hits the unique index and is skipped: only the
		// first entry lands (labels are the first definition)
		items, err := mm.ListByScope(ctx, "g4", "dev")
		require.NoError(t, err)
		require.Len(t, items, 1)
		assert.Equal(t, "玩家管理", items[0].GetLabels()["zh-CN"])
	})

	t.Run("list 查询失败 → Warn 跳过不导入不 panic", func(t *testing.T) {
		seeder, _, db := newSeeder(t, seeds)
		sqlDB, err := db.DB()
		require.NoError(t, err)
		require.NoError(t, sqlDB.Close())

		seeder.EnsureSeeded(ctx, "g5", "dev") // must not panic
	})
}
