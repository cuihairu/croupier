package menu

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/svc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ptrString(v string) *string { return &v }

// Permission denial matrix: every write path is uniformly denied without the matching permission.
func TestMenuServicePermissionDenied(t *testing.T) {
	service, ctx := newMenuTestService(t) // no permissions at all

	_, err := service.List(ctx)
	assert.Error(t, err, "List 无 menu:read 应拒绝")
	_, err = service.Create(ctx, &CreateMenuRequest{MenuKey: "x", Labels: menuLabels()})
	assert.Error(t, err, "Create 无 menu:create 应拒绝")
	_, err = service.Update(ctx, &UpdateMenuRequest{ID: "1"})
	assert.Error(t, err, "Update 无 menu:update 应拒绝")
	err = service.Delete(ctx, &UpdateMenuRequest{ID: "1"})
	assert.Error(t, err, "Delete 无 menu:delete 应拒绝")
	_, err = service.UpdateSort(ctx, &SortMenuRequest{ID: "1"})
	assert.Error(t, err, "UpdateSort 无 menu:sort 应拒绝")
}

// Missing scope: every entry point requires X-Game-ID uniformly; a missing env is reported separately.
// Permission checks run before scope checks, so the context must carry an authorized, logged-in user (newMenuTestService
// always creates username=menu_tester) with the game scope stripped.
func TestMenuServiceScopeMissing(t *testing.T) {
	service, _ := newMenuTestService(t, "admin:all")
	noScope := context.WithValue(context.Background(), "username", "menu_tester")

	_, err := service.List(noScope)
	assert.ErrorContains(t, err, "X-Game-ID")
	_, err = service.Create(noScope, &CreateMenuRequest{MenuKey: "x", Labels: menuLabels()})
	assert.ErrorContains(t, err, "X-Game-ID")
	_, err = service.Update(noScope, &UpdateMenuRequest{ID: "1"})
	assert.ErrorContains(t, err, "X-Game-ID")
	err = service.Delete(noScope, &UpdateMenuRequest{ID: "1"})
	assert.ErrorContains(t, err, "X-Game-ID")
	_, err = service.UpdateSort(noScope, &SortMenuRequest{ID: "1"})
	assert.ErrorContains(t, err, "X-Game-ID")
	_, err = AccessibleTree(noScope, service.svcCtx)
	assert.ErrorContains(t, err, "X-Game-ID")
	_, err = service.Accessible(noScope)
	assert.ErrorContains(t, err, "X-Game-ID")

	// gameId present but env missing: requireScope second guard
	noEnv := svc.WithGameScope(context.Background(), svc.GameScope{GameID: "demo-game", Env: ""})
	noEnv = context.WithValue(noEnv, "username", "menu_tester")
	_, err = service.List(noEnv)
	assert.ErrorContains(t, err, "X-Env")
}

// Parameter and state validation for update/delete paths: invalid ID, invalid key, key conflict, invalid labels, missing target.
func TestMenuServiceUpdateValidation(t *testing.T) {
	service, ctx := newMenuTestService(t, "menu:create", "menu:update")

	first, err := service.Create(ctx, &CreateMenuRequest{MenuKey: "first", Labels: menuLabels()})
	require.NoError(t, err)
	_, err = service.Create(ctx, &CreateMenuRequest{MenuKey: "second", Labels: menuLabels()})
	require.NoError(t, err)

	// invalid numeric ID
	_, err = service.Update(ctx, &UpdateMenuRequest{ID: "abc"})
	assert.Error(t, err)
	err = service.Delete(ctx, &UpdateMenuRequest{ID: "abc"})
	assert.Error(t, err)
	_, err = service.UpdateSort(ctx, &SortMenuRequest{ID: "abc", SortOrder: 1})
	assert.Error(t, err)

	// update to an invalid menuKey
	badKey := "bad key!"
	_, err = service.Update(ctx, &UpdateMenuRequest{ID: formatID(int64(first.ID)), MenuKey: &badKey})
	assert.Error(t, err)

	// update to an existing key -> conflict
	dup := "second"
	_, err = service.Update(ctx, &UpdateMenuRequest{ID: formatID(int64(first.ID)), MenuKey: &dup})
	assert.Error(t, err)

	// update labels to all-empty -> validation failure
	emptyLabels := spec.LocalizedText{"zh-CN": ""}
	_, err = service.Update(ctx, &UpdateMenuRequest{ID: formatID(int64(first.ID)), Labels: &emptyLabels})
	assert.Error(t, err)

	// target menu does not exist
	_, err = service.Update(ctx, &UpdateMenuRequest{ID: "424242"})
	assert.Error(t, err)
	_, err = service.UpdateSort(ctx, &SortMenuRequest{ID: "424242", SortOrder: 3})
	assert.Error(t, err)
	err = service.Delete(ctx, &UpdateMenuRequest{ID: "424242"})
	assert.Error(t, err)
}

// Partial update pointer fields: sending permission/sortOrder/isVisible alone takes effect.
func TestMenuServiceUpdatePartialPointerFields(t *testing.T) {
	service, ctx := newMenuTestService(t, "menu:create", "menu:update")

	created, err := service.Create(ctx, &CreateMenuRequest{MenuKey: "partial", Labels: menuLabels()})
	require.NoError(t, err)

	permission := "secret:read"
	sortOrder := 9
	invisible := false
	updated, err := service.Update(ctx, &UpdateMenuRequest{
		ID:         formatID(int64(created.ID)),
		Permission: &permission,
		SortOrder:  &sortOrder,
		IsVisible:  &invisible,
	})
	require.NoError(t, err)
	assert.Equal(t, "secret:read", updated.Permission)
	assert.EqualValues(t, 9, updated.SortOrder)
	assert.False(t, updated.IsVisible)
}

// Parent menu validation: missing / self / cycle rejected, acyclic move succeeds, orphaned parent records in the chain tolerated.
func TestMenuServiceParentResolution(t *testing.T) {
	service, ctx := newMenuTestService(t, "menu:create", "menu:update")
	const gameID, env = "demo-game", "development"

	root, err := service.Create(ctx, &CreateMenuRequest{MenuKey: "root", Labels: menuLabels()})
	require.NoError(t, err)
	child, err := service.Create(ctx, &CreateMenuRequest{MenuKey: "child", ParentID: &root.ID, Labels: menuLabels()})
	require.NoError(t, err)
	other, err := service.Create(ctx, &CreateMenuRequest{MenuKey: "other", Labels: menuLabels()})
	require.NoError(t, err)

	// parent missing
	missing := int64(424242)
	_, err = service.Create(ctx, &CreateMenuRequest{MenuKey: "orphan", ParentID: &missing, Labels: menuLabels()})
	assert.ErrorContains(t, err, "父菜单不存在")
	_, err = service.Update(ctx, &UpdateMenuRequest{ID: formatID(int64(other.ID)), ParentID: &missing})
	assert.ErrorContains(t, err, "父菜单不存在")

	// parent is self
	selfID := int64(root.ID)
	_, err = service.Update(ctx, &UpdateMenuRequest{ID: formatID(int64(root.ID)), ParentID: &selfID})
	assert.ErrorContains(t, err, "父菜单不能是自身")

	// cycle: moving an ancestor under its own descendant
	_, err = service.Update(ctx, &UpdateMenuRequest{ID: formatID(int64(root.ID)), ParentID: &child.ID})
	assert.ErrorContains(t, err, "子级")

	// acyclic move: other under child; walking up to root forms no cycle -> succeeds
	_, err = service.Update(ctx, &UpdateMenuRequest{ID: formatID(int64(other.ID)), ParentID: &child.ID})
	require.NoError(t, err)

	// Missing parent record in the chain (dangling parentId): hard-delete the
	// intermediate parent to create a dangling chain; the cycle detection
	// treats the walk as acyclic when it reaches the missing row (orphan
	// tolerance).
	dangParent, err := service.Create(ctx, &CreateMenuRequest{MenuKey: "dang-parent", Labels: menuLabels()})
	require.NoError(t, err)
	dangChild, err := service.Create(ctx, &CreateMenuRequest{MenuKey: "dang-child", ParentID: &dangParent.ID, Labels: menuLabels()})
	require.NoError(t, err)
	require.NoError(t, service.menuModel().Delete(ctx, gameID, env, uint(dangParent.ID)))
	mover, err := service.Create(ctx, &CreateMenuRequest{MenuKey: "mover", Labels: menuLabels()})
	require.NoError(t, err)
	_, err = service.Update(ctx, &UpdateMenuRequest{ID: formatID(int64(mover.ID)), ParentID: &dangChild.ID})
	require.NoError(t, err, "环检测走到缺失父记录应视为无环")
}

// DB fault injection (close the underlying connection): every read/write error branch returns an error instead of panicking.
func TestMenuServiceDBFailureBranches(t *testing.T) {
	service, ctx := newMenuTestService(t, "admin:all", "menu:create", "menu:read", "menu:update", "menu:delete", "menu:sort")
	const gameID, env = "demo-game", "development"

	created, err := service.Create(ctx, &CreateMenuRequest{MenuKey: "seedroot", Labels: menuLabels()})
	require.NoError(t, err)

	sqlDB, err := service.svcCtx.DB.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	_, err = service.List(ctx)
	assert.Error(t, err)
	_, err = service.Create(ctx, &CreateMenuRequest{MenuKey: "another", Labels: menuLabels()})
	assert.Error(t, err)
	_, err = service.Update(ctx, &UpdateMenuRequest{ID: formatID(int64(created.ID)), Icon: ptrString("X")})
	assert.Error(t, err)
	_, err = service.UpdateSort(ctx, &SortMenuRequest{ID: formatID(int64(created.ID)), SortOrder: 2})
	assert.Error(t, err)
	err = service.Delete(ctx, &UpdateMenuRequest{ID: formatID(int64(created.ID))})
	assert.Error(t, err)
	_, err = AccessibleTree(ctx, service.svcCtx)
	assert.Error(t, err)
}
