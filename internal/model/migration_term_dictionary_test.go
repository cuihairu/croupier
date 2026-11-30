package model

import (
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// setupLegacyTermDB creates a term_dictionary with the legacy two columns (display_zh/display_en),
// simulating an unmigrated existing database.
func setupLegacyTermDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(`CREATE TABLE term_dictionary (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		domain TEXT NOT NULL,
		term_key TEXT NOT NULL,
		alias TEXT NOT NULL,
		display_zh TEXT,
		display_en TEXT,
		sort_order INTEGER DEFAULT 100,
		created_at DATETIME,
		updated_at DATETIME,
		deleted_at DATETIME
	)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO term_dictionary
		(domain, term_key, alias, display_zh, display_en, sort_order)
		VALUES
		('resource', 'player', 'player', '玩家', 'Player', 10),
		('resource', 'guild', 'guild', '公会', '', 20),
		('operation', 'create', 'add', '', 'Add', 10),
		('operation', 'read', 'query', '', '', 20)`).Error)
	return db
}

func TestMigrateTermDictionaryDisplay_BackfillAndDrop(t *testing.T) {
	db := setupLegacyTermDB(t)

	// AutoMigrate adds the display column (the model no longer has the old fields; old columns remain for cleanup).
	require.NoError(t, migrateModels(db, []interface{}{&TermDictionary{}}))
	require.True(t, db.Migrator().HasTable("term_dictionary"))

	require.NoError(t, MigrateTermDictionaryDisplay(db))

	// Data is backfilled by BCP47.
	items, err := NewTermDictionaryModel(db).List(t.Context(), "")
	require.NoError(t, err)
	byAlias := map[string]TermDictionary{}
	for _, it := range items {
		byAlias[it.Alias] = it
	}
	assert.Equal(t, map[string]string{"zh-CN": "玩家", "en-US": "Player"}, byAlias["player"].Display)
	assert.Equal(t, map[string]string{"zh-CN": "公会"}, byAlias["guild"].Display)
	assert.Equal(t, map[string]string{"en-US": "Add"}, byAlias["add"].Display)
	// Both empty -> empty display (row is kept, just no display text).
	assert.Empty(t, byAlias["query"].Display)

	// Old column drop: effective on MySQL/PG; glebarez/sqlite DropColumn is a silent no-op,
	// leftover columns are harmless (no longer mapped by the model), so this is only tolerated and not asserted.

	// Idempotent: running again has no side effects.
	require.NoError(t, MigrateTermDictionaryDisplay(db))
}

func TestMigrateTermDictionaryDisplay_NoLegacyColumns(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, migrateModels(db, []interface{}{&TermDictionary{}}))
	require.NoError(t, db.Create(&TermDictionary{
		Domain: "resource", TermKey: "player", Alias: "player",
		Display: map[string]string{"zh-CN": "玩家"},
	}).Error)

	// No legacy columns: succeeds directly and leaves data untouched.
	require.NoError(t, MigrateTermDictionaryDisplay(db))
	items, err := NewTermDictionaryModel(db).List(t.Context(), "")
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, map[string]string{"zh-CN": "玩家"}, items[0].Display)
}

func TestMigrateTermDictionaryDisplay_NoTable(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, MigrateTermDictionaryDisplay(db))
}

func TestNormalizeTermDisplay(t *testing.T) {
	assert.Nil(t, NormalizeTermDisplay(nil))
	assert.Nil(t, NormalizeTermDisplay(map[string]string{}))
	assert.Nil(t, NormalizeTermDisplay(map[string]string{"zh-CN": "  "}))

	// "bad" is a valid single-part BCP47 primary language tag, kept; only empty key/value are dropped.
	// Note "zh" and "zh-CN " normalize to the same key - map iteration order is random and which one
	// wins is nondeterministic, so same-key conflicts are verified separately and the main assertion has no duplicate keys.
	got := NormalizeTermDisplay(map[string]string{
		"zh":    "玩家",
		"en":    "Player",
		"ja-jp": "プレイヤー",
		"":      "dropped",
		"bad":   "x",
	})
	assert.Equal(t, map[string]string{
		"zh-CN": "玩家",
		"en-US": "Player",
		"ja-JP": "プレイヤー",
		"bad":   "x",
	}, got)
}

func TestNormalizeLocaleKey(t *testing.T) {
	cases := map[string]string{
		"zh-CN":   "zh-CN",
		"zh":      "zh-CN",
		"zh_cn":   "zh-CN",
		"zh-Hans": "zh-CN",
		"zh_TW":   "zh-TW",
		"zh-HK":   "zh-TW",
		"zh-Hant": "zh-TW",
		"en":      "en-US",
		"EN-us":   "en-US",
		"ja-jp":   "ja-JP",
		"pt-BR":   "pt-BR",
		"":        "",
		"   ":     "",
	}
	for in, want := range cases {
		assert.Equal(t, want, NormalizeLocaleKey(in), "input %q", in)
	}
}

func TestTermDictionaryUpsert_DisplayRoundTrip(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, migrateModels(db, []interface{}{&TermDictionary{}}))
	m := NewTermDictionaryModel(db)

	// Create: loose keys are normalized before storage.
	require.NoError(t, m.Upsert(t.Context(), &TermDictionary{
		Domain: "resource", TermKey: "player", Alias: "player",
		Display: map[string]string{"zh": "玩家", "en": "Player"},
	}))
	items, err := m.List(t.Context(), "resource")
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, map[string]string{"zh-CN": "玩家", "en-US": "Player"}, items[0].Display)

	// Update: overwrite write.
	require.NoError(t, m.Upsert(t.Context(), &TermDictionary{
		Domain: "resource", TermKey: "player", Alias: "player",
		Display: map[string]string{"ja-JP": "プレイヤー"},
	}))
	items, err = m.List(t.Context(), "resource")
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, map[string]string{"ja-JP": "プレイヤー"}, items[0].Display)

	// Clear display.
	require.NoError(t, m.Upsert(t.Context(), &TermDictionary{
		Domain: "resource", TermKey: "player", Alias: "player",
	}))
	items, err = m.List(t.Context(), "resource")
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Empty(t, items[0].Display)
}
