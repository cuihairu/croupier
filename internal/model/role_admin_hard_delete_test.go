package model

import (
	"context"
	"fmt"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Soft-delete + physical unique index regression (0026 family): the unique indexes on roles.name and admins.username
// are physical; after the delete path switched to hard delete (Unscoped), recreating the same name must succeed and leave no
// residual rows. A soft-deleted row holding the index slot makes the recreate INSERT fail with duplicate-key 500
//(T-M9 menu E2E evidence: recreating a deleted role reported UNIQUE constraint failed: roles.name).

var roleAdminHardDeleteSeq int

func setupRoleAdminHardDeleteDB(t *testing.T) *gorm.DB {
	t.Helper()
	roleAdminHardDeleteSeq++
	db, err := gorm.Open(
		sqlite.Open(fmt.Sprintf("file:roledel%d?mode=memory&cache=shared", roleAdminHardDeleteSeq)),
		&gorm.Config{Logger: logger.Default.LogMode(logger.Silent)},
	)
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Role{}, &Admin{}, &AdminRole{}, &RolePermission{}))
	return db
}

// TestRoleDeleteThenRecreateSameName recreating a role with the same name after deletion must not hit the unique index.
func TestRoleDeleteThenRecreateSameName(t *testing.T) {
	db := setupRoleAdminHardDeleteDB(t)
	m := NewRoleModel(db)
	ctx := context.Background()

	first := &Role{Name: "e2e-viewer", Description: "first"}
	require.NoError(t, m.Create(ctx, first))
	require.NoError(t, m.Delete(ctx, first.ID))

	reborn := &Role{Name: "e2e-viewer", Description: "reborn"}
	require.NoError(t, m.Create(ctx, reborn), "recreating the same role name after delete must not hit the unique index")

	var rawCount int64
	require.NoError(t, db.Unscoped().Model(&Role{}).Where("name = ?", "e2e-viewer").Count(&rawCount).Error)
	assert.Equal(t, int64(1), rawCount, "soft-deleted residue must not linger")
}

// TestAdminDeleteThenRecreateSameUsername recreating an admin with the same username after deletion must not hit the unique index.
func TestAdminDeleteThenRecreateSameUsername(t *testing.T) {
	db := setupRoleAdminHardDeleteDB(t)
	m := NewAdminModel(db)
	ctx := context.Background()

	first := &Admin{Username: "e2e_menu_viewer", Nickname: "first", Status: 1}
	require.NoError(t, m.Create(ctx, first, "Croupier#E2E1"))
	require.NoError(t, m.Delete(ctx, first.ID))

	reborn := &Admin{Username: "e2e_menu_viewer", Nickname: "reborn", Status: 1}
	require.NoError(t, m.Create(ctx, reborn, "Croupier#E2E1"), "recreating the same username after delete must not hit the unique index")

	var rawCount int64
	require.NoError(t, db.Unscoped().Model(&Admin{}).Where("username = ?", "e2e_menu_viewer").Count(&rawCount).Error)
	assert.Equal(t, int64(1), rawCount, "soft-deleted residue must not linger")
}
