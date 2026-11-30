// Coverage sweep round 19 (wt-api): admin_model.go FindEmailsByDomain
// whole-function 0% closure (#51c added normalized duplicate lookup for registration aliases): the LIKE domain-suffix aggregation main path,
// and locks down Unscoped semantics: soft-deleted rows still participate in duplicate checks (to avoid missing
// alias-occupancy decisions when a deleted account's email is reused for a new registration).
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

func TestAdminModel_FindEmailsByDomain(t *testing.T) {
	// This test asserts the full set of emails for a domain; a shared cache=shared DB gets polluted by
	// @example.com rows left by other tests (setupTestDB does not clear tables). Use a per-test isolated in-memory DB so
	// assertions see only this test's data (CI observed "elements differ" with -shuffle=on on
	// 2026-11-12).
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf(
		"file:findemails_%s_%d.db?mode=memory&cache=shared", t.Name(), time.Now().UnixNano())),
		&gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Admin{}))

	m := NewAdminModel(db)
	ctx := context.Background()

	active := &Admin{Username: "fe-active", Nickname: "A", Status: 1}
	require.NoError(t, m.Create(ctx, active, "passWord123"))
	require.NoError(t, db.Model(&Admin{}).Where("id = ?", active.ID).
		Update("email", "active@example.com").Error)

	softDeleted := &Admin{Username: "fe-deleted", Nickname: "D", Status: 1}
	require.NoError(t, m.Create(ctx, softDeleted, "passWord123"))
	require.NoError(t, db.Model(&Admin{}).Where("id = ?", softDeleted.ID).
		Update("email", "deleted@example.com").Error)
	require.NoError(t, db.Delete(&Admin{}, softDeleted.ID).Error)

	other := &Admin{Username: "fe-other", Nickname: "O", Status: 1}
	require.NoError(t, m.Create(ctx, other, "passWord123"))
	require.NoError(t, db.Model(&Admin{}).Where("id = ?", other.ID).
		Update("email", "someone@other.org").Error)

	emails, err := m.FindEmailsByDomain(ctx, "example.com")
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"active@example.com", "deleted@example.com"}, emails,
		"同域邮箱全量返回，软删行不豁免（Unscoped 查重语义）")

	empty, err := m.FindEmailsByDomain(ctx, "nowhere.dev")
	require.NoError(t, err)
	assert.Empty(t, empty, "无匹配域返回空切片")
}
