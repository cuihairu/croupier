package model

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var compTplSeq int

func setupCompTplDB(t *testing.T) *gorm.DB {
	t.Helper()
	compTplSeq++
	db, err := gorm.Open(
		sqlite.Open(fmt.Sprintf("file:ctpl%d?mode=memory&cache=shared", compTplSeq)),
		&gorm.Config{Logger: logger.Default.LogMode(logger.Silent)},
	)
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&ComponentTemplate{}))
	return db
}

func sampleTemplate(key string, builtin bool) *ComponentTemplate {
	return &ComponentTemplate{
		Key:               key,
		Name:              JSON(`{"zh-CN":"玩家管理"}`),
		Description:       JSON(`{"zh-CN":"搜索→详情→操作"}`),
		Category:          "运营",
		Icon:              "TeamOutlined",
		RequiredFunctions: JSON(`["player.list","player.get"]`),
		Tree:              JSON(`[{"type":"fnTable","props":{"functionId":"player.list"}}]`),
		Builtin:           builtin,
		CreatedBy:         "admin",
	}
}

// TestComponentTemplateCRUD full lifecycle.
func TestComponentTemplateCRUD(t *testing.T) {
	db := setupCompTplDB(t)
	m := NewComponentTemplateModel(db)
	ctx := context.Background()

	// Create
	tpl := sampleTemplate("player-mgmt", false)
	require.NoError(t, m.Create(ctx, tpl))
	assert.NotZero(t, tpl.ID)

	// FindByKey
	got, err := m.FindByKey(ctx, "player-mgmt")
	require.NoError(t, err)
	assert.Equal(t, "运营", got.Category)

	// List with filter
	items, total, err := m.List(ctx, ComponentTemplateListOptions{Category: "运营"})
	require.NoError(t, err)
	assert.Equal(t, int64(1), total)
	assert.Len(t, items, 1)

	// Update
	require.NoError(t, m.Update(ctx, tpl.ID, map[string]interface{}{"icon": "UserOutlined"}))

	// Delete non-builtin
	require.NoError(t, m.Delete(ctx, tpl.ID))
	_, err = m.FindByKey(ctx, "player-mgmt")
	assert.Error(t, err)
}

// TestComponentTemplateBuiltinLifecycle: builtin template upsert + delete protection.
func TestComponentTemplateBuiltinLifecycle(t *testing.T) {
	db := setupCompTplDB(t)
	m := NewComponentTemplateModel(db)
	ctx := context.Background()

	// UpsertBuiltin: create
	v1 := sampleTemplate("resource-mgmt", true)
	require.NoError(t, m.UpsertBuiltin(ctx, v1))

	// UpsertBuiltin: update (same key)
	v2 := sampleTemplate("resource-mgmt", true)
	v2.Icon = "AppstoreOutlined"
	require.NoError(t, m.UpsertBuiltin(ctx, v2))

	got, err := m.FindByKey(ctx, "resource-mgmt")
	require.NoError(t, err)
	assert.Equal(t, "AppstoreOutlined", got.Icon)
	assert.True(t, got.Builtin)

	// Builtins cannot be deleted
	err = m.Delete(ctx, got.ID)
	assert.ErrorIs(t, err, ErrComponentTemplateBuiltinDelete)

	// BuiltinOnly filter
	items, _, err := m.List(ctx, ComponentTemplateListOptions{BuiltinOnly: true})
	require.NoError(t, err)
	assert.Len(t, items, 1)
}

// TestComponentTemplateValidation rejects an empty key.
func TestComponentTemplateValidation(t *testing.T) {
	db := setupCompTplDB(t)
	m := NewComponentTemplateModel(db)

	err := m.Create(context.Background(), &ComponentTemplate{Key: "  "})
	assert.ErrorIs(t, err, ErrComponentTemplateKeyRequired)
}

// TestComputeTemplateDigest canonical stability: identical logical content isn't affected by raw JSON
// byte order (key order / whitespace); changed content changes digest; empty/invalid input tolerates empty string.
func TestComputeTemplateDigest(t *testing.T) {
	a := ComputeTemplateDigest(JSON(`[{"type":"fnTable","props":{"functionId":"player.list","span":12}}]`))
	b := ComputeTemplateDigest(JSON(`[ {"props": {"span": 12, "functionId": "player.list"}, "type": "fnTable"} ]`))
	assert.NotEmpty(t, a)
	assert.Equal(t, a, b, "same logical content must share one digest")

	c := ComputeTemplateDigest(JSON(`[{"type":"fnTable","props":{"functionId":"order.list"}}]`))
	assert.NotEqual(t, a, c, "content change must alter the digest")

	assert.Empty(t, ComputeTemplateDigest(JSON(``)))
	assert.Empty(t, ComputeTemplateDigest(JSON(`not json`)))
}

// TestComponentTemplateDeleteHardDeleteRecreateSameKey: recreate the same key after delete.
// Delete must be a hard delete — a physical unique index on key is occupied by soft-deleted rows, so recreation's Create
// would hit duplicate-key 500 directly (proven in production). Recreate succeeds with no residual rows.
func TestComponentTemplateDeleteHardDeleteRecreateSameKey(t *testing.T) {
	db := setupCompTplDB(t)
	m := NewComponentTemplateModel(db)
	ctx := context.Background()

	tpl := sampleTemplate("recreate-me", false)
	require.NoError(t, m.Create(ctx, tpl))
	require.NoError(t, m.Delete(ctx, tpl.ID))

	// Recreating the same key must succeed (soft-deleted residue would make this Create hit the unique index).
	reborn := sampleTemplate("recreate-me", false)
	reborn.Category = "复盘"
	require.NoError(t, m.Create(ctx, reborn))
	got, err := m.FindByKey(ctx, "recreate-me")
	require.NoError(t, err)
	assert.Equal(t, "复盘", got.Category)

	// Hard delete leaves no residue: the whole table (including soft-deleted rows) has only the recreated row.
	var rawCount int64
	require.NoError(t, db.Unscoped().Model(&ComponentTemplate{}).Where("key = ?", "recreate-me").Count(&rawCount).Error)
	assert.Equal(t, int64(1), rawCount, "soft-deleted residue must not linger")
}

// TestComponentTemplateDigestWritePaths covers all three U11 write paths: Create /
// UpsertBuiltin (create + update) persist digest automatically; rewriting unchanged content keeps digest stable,
// and changed content updates the digest.
func TestComponentTemplateDigestWritePaths(t *testing.T) {
	db := setupCompTplDB(t)
	m := NewComponentTemplateModel(db)
	ctx := context.Background()

	tpl := sampleTemplate("digest-create", false)
	require.NoError(t, m.Create(ctx, tpl))
	got, err := m.FindByKey(ctx, "digest-create")
	require.NoError(t, err)
	assert.NotEmpty(t, got.Digest, "Create must persist the digest")
	assert.Equal(t, ComputeTemplateDigest(tpl.Tree), got.Digest)

	v1 := sampleTemplate("digest-builtin", true)
	require.NoError(t, m.UpsertBuiltin(ctx, v1))
	got1, err := m.FindByKey(ctx, "digest-builtin")
	require.NoError(t, err)
	assert.Equal(t, ComputeTemplateDigest(v1.Tree), got1.Digest, "UpsertBuiltin create must persist the digest")

	v2 := sampleTemplate("digest-builtin", true)
	v2.Tree = JSON(`[{"type":"fnForm","props":{"functionId":"mail.send"}}]`)
	require.NoError(t, m.UpsertBuiltin(ctx, v2))
	got2, err := m.FindByKey(ctx, "digest-builtin")
	require.NoError(t, err)
	assert.Equal(t, ComputeTemplateDigest(v2.Tree), got2.Digest, "UpsertBuiltin update must refresh the digest")
	assert.NotEqual(t, got1.Digest, got2.Digest)
}

// TestUpsertBuiltinContentGate checkpoint 6: UpsertBuiltin skips writes when a builtin row's content is unchanged
// (updated_at isn't refreshed); JSON key-order/whitespace-only differences count as unchanged; Tree/
// Name changes write normally; invalid JSON falls back to byte comparison and doesn't wrongly skip; a custom row
// occupying the key doesn't use the gate, preserving overwrite semantics.
func TestUpsertBuiltinContentGate(t *testing.T) {
	db := setupCompTplDB(t)
	m := NewComponentTemplateModel(db)
	ctx := context.Background()

	require.NoError(t, m.UpsertBuiltin(ctx, sampleTemplate("gate-mgmt", true)))
	got1, err := m.FindByKey(ctx, "gate-mgmt")
	require.NoError(t, err)

	time.Sleep(50 * time.Millisecond)
	// Second upsert with identical content: skip the write, updated_at unchanged.
	require.NoError(t, m.UpsertBuiltin(ctx, sampleTemplate("gate-mgmt", true)))
	got2, err := m.FindByKey(ctx, "gate-mgmt")
	require.NoError(t, err)
	assert.True(t, got1.UpdatedAt.Equal(got2.UpdatedAt), "unchanged content must skip the write")

	time.Sleep(50 * time.Millisecond)
	// JSON key order / whitespace differ but semantics identical: skip the write.
	reordered := sampleTemplate("gate-mgmt", true)
	reordered.Name = JSON(`{ "zh-CN" : "玩家管理" }`)
	reordered.Tree = JSON(`[ { "props" : { "functionId" : "player.list" } , "type" : "fnTable" } ]`)
	require.NoError(t, m.UpsertBuiltin(ctx, reordered))
	got3, err := m.FindByKey(ctx, "gate-mgmt")
	require.NoError(t, err)
	assert.True(t, got2.UpdatedAt.Equal(got3.UpdatedAt), "key-order/whitespace-only differences are not content changes")

	time.Sleep(50 * time.Millisecond)
	// Tree content changed: write, digest refreshed.
	changed := sampleTemplate("gate-mgmt", true)
	changed.Tree = JSON(`[{"type":"fnForm","props":{"functionId":"mail.send"}}]`)
	require.NoError(t, m.UpsertBuiltin(ctx, changed))
	got4, err := m.FindByKey(ctx, "gate-mgmt")
	require.NoError(t, err)
	assert.True(t, got4.UpdatedAt.After(got3.UpdatedAt), "tree change must write")
	assert.Equal(t, ComputeTemplateDigest(changed.Tree), got4.Digest)

	time.Sleep(50 * time.Millisecond)
	// Name changed: write.
	renamed := sampleTemplate("gate-mgmt", true)
	renamed.Name = JSON(`{"zh-CN":"玩家管理Pro"}`)
	require.NoError(t, m.UpsertBuiltin(ctx, renamed))
	got5, err := m.FindByKey(ctx, "gate-mgmt")
	require.NoError(t, err)
	assert.True(t, got5.UpdatedAt.After(got4.UpdatedAt), "name change must write")
	assert.Equal(t, renamed.Name, got5.Name)

	time.Sleep(50 * time.Millisecond)
	// Invalid JSON: parse failure falls back to byte comparison, no false skip.
	broken := sampleTemplate("gate-mgmt", true)
	broken.Tree = JSON(`not json at all`)
	require.NoError(t, m.UpsertBuiltin(ctx, broken))
	got6, err := m.FindByKey(ctx, "gate-mgmt")
	require.NoError(t, err)
	assert.True(t, got6.UpdatedAt.After(got5.UpdatedAt), "unparseable JSON must fall back to byte comparison")
	assert.Equal(t, broken.Tree, got6.Tree)

	// A custom row occupies the key: no gate (existing.Builtin=false), its content is overwritten and
	// Builtin stays false (current semantics: UpsertBuiltin doesn't flip the flag).
	customDB := setupCompTplDB(t)
	m2 := NewComponentTemplateModel(customDB)
	custom := sampleTemplate("gate-custom", false)
	custom.Category = "自定义"
	require.NoError(t, m2.Create(ctx, custom))
	time.Sleep(50 * time.Millisecond)
	require.NoError(t, m2.UpsertBuiltin(ctx, sampleTemplate("gate-custom", true)))
	gotC, err := m2.FindByKey(ctx, "gate-custom")
	require.NoError(t, err)
	assert.False(t, gotC.Builtin, "UpsertBuiltin must not flip a custom row's builtin flag")
	assert.Equal(t, "运营", gotC.Category, "custom row occupying the key is still overwritten")
	assert.True(t, gotC.UpdatedAt.After(custom.UpdatedAt))
}

// TestBuiltinContentEqualDirect branch matrix for the pure equivalence function: nil guard,
// scalar column (Category/Icon) changes, JSON column normalized comparison, parse-failure fallback.
func TestBuiltinContentEqualDirect(t *testing.T) {
	base := sampleTemplate("eq-base", true)

	// nil guard
	assert.False(t, builtinContentEqual(nil, base))
	assert.False(t, builtinContentEqual(base, nil))

	// Scalar column change -> not equivalent
	diffCategory := sampleTemplate("eq-base", true)
	diffCategory.Category = "数据"
	assert.False(t, builtinContentEqual(base, diffCategory))
	diffIcon := sampleTemplate("eq-base", true)
	diffIcon.Icon = "FundOutlined"
	assert.False(t, builtinContentEqual(base, diffIcon))

	// JSON column normalization: key order / whitespace differ but semantics identical -> equivalent
	reordered := sampleTemplate("eq-base", true)
	reordered.Name = JSON(`{ "zh-CN" : "玩家管理" }`)
	reordered.RequiredFunctions = JSON(`[ "player.list" , "player.get" ]`)
	assert.True(t, builtinContentEqual(base, reordered))

	// Same bytes -> equivalent
	assert.True(t, builtinContentEqual(base, sampleTemplate("eq-base", true)))

	// Direct jsonEquivalent tests: identical bytes, both sides normalized-equal, one side invalid JSON,
	// different semantics
	assert.True(t, jsonEquivalent(JSON(`{"a":1}`), JSON(`{"a":1}`)))
	assert.True(t, jsonEquivalent(JSON(`{"a":1,"b":2}`), JSON(`{"b":2, "a" : 1}`)))
	assert.False(t, jsonEquivalent(JSON(`{"a":1}`), JSON(`{"a":2}`)))
	assert.False(t, jsonEquivalent(JSON(`not json`), JSON(`{"a":1}`)))
	assert.False(t, jsonEquivalent(JSON(`{"a":1}`), JSON(`not json`)))
	assert.True(t, jsonEquivalent(JSON(`not json`), JSON(`not json`)), "字节相同直接等价")
}

// TestUpsertBuiltinScalarAndExistingSideInvalidJSON gate supplement: Category/
// Icon changes trigger a write; a stored row that itself holds invalid JSON (existing-side parse failure) also
// doesn't wrongly skip.
func TestUpsertBuiltinScalarAndExistingSideInvalidJSON(t *testing.T) {
	db := setupCompTplDB(t)
	m := NewComponentTemplateModel(db)
	ctx := context.Background()

	require.NoError(t, m.UpsertBuiltin(ctx, sampleTemplate("scalar-gate", true)))
	got1, err := m.FindByKey(ctx, "scalar-gate")
	require.NoError(t, err)

	time.Sleep(50 * time.Millisecond)
	// Category change: write
	categoryChanged := sampleTemplate("scalar-gate", true)
	categoryChanged.Category = "配置"
	require.NoError(t, m.UpsertBuiltin(ctx, categoryChanged))
	got2, err := m.FindByKey(ctx, "scalar-gate")
	require.NoError(t, err)
	assert.True(t, got2.UpdatedAt.After(got1.UpdatedAt), "category change must write")
	assert.Equal(t, "配置", got2.Category)

	time.Sleep(50 * time.Millisecond)
	// Icon change: write
	iconChanged := sampleTemplate("scalar-gate", true)
	iconChanged.Icon = "SettingOutlined"
	require.NoError(t, m.UpsertBuiltin(ctx, iconChanged))
	got3, err := m.FindByKey(ctx, "scalar-gate")
	require.NoError(t, err)
	assert.True(t, got3.UpdatedAt.After(got2.UpdatedAt), "icon change must write")
	assert.Equal(t, "SettingOutlined", got3.Icon)

	time.Sleep(50 * time.Millisecond)
	// Stored row holds invalid JSON (landed via Create): existing-side parse failure -> fall back to
	// byte comparison; incoming valid JSON has different bytes -> write.
	brokenRow := sampleTemplate("broken-existing", true)
	brokenRow.Tree = JSON(`{invalid`)
	require.NoError(t, m.Create(ctx, brokenRow))
	time.Sleep(50 * time.Millisecond)
	require.NoError(t, m.UpsertBuiltin(ctx, sampleTemplate("broken-existing", true)))
	gotB, err := m.FindByKey(ctx, "broken-existing")
	require.NoError(t, err)
	assert.True(t, gotB.UpdatedAt.After(brokenRow.UpdatedAt), "existing-side invalid JSON must not skip the write")
	assert.Equal(t, sampleTemplate("broken-existing", true).Tree, gotB.Tree)
}
