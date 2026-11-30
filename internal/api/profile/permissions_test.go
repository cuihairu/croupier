package profile

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/security/rbac"
)

// splitForTest goes straight to rbac's parsing so the profile side stays
// consistent with the rest of the backend.
func splitForTest(id string) (string, string) { return rbac.SplitLogicalPermission(id) }

// newPermService builds a Service that only uses the models needed for
// permission resolution.
func newPermService(t *testing.T, db *gorm.DB) *Service {
	t.Helper()
	return NewService(model.NewAdminModel(db), model.NewGameModel(db), model.NewRoleModel(db))
}

// createRoleWithPermissions creates a role and attaches the given permission
// ids (no permissions rows are created: role→permission resolution only reads
// role_permissions).
func createRoleWithPermissions(t *testing.T, db *gorm.DB, name string, permIDs ...string) model.Role {
	t.Helper()
	ctx := context.Background()
	role := model.Role{Name: name}
	require.NoError(t, db.Where("name = ?", name).FirstOrCreate(&role).Error)
	require.NoError(t, model.NewRoleModel(db).ReplacePermissions(ctx, role.ID, permIDs))
	return role
}

// seedGameEnvScope creates the account + game + env binding and (for admins)
// grants the game's env scope. Returns the service and gameID.
func seedGameEnvScope(t *testing.T, username string, isAdmin bool) (*Service, *model.Admin, string) {
	t.Helper()
	db := setupTestDB(t)
	svcCtx := setupTestServiceContext(t, db)
	roleName := "viewer"
	if isAdmin {
		roleName = "admin"
	}
	adminID := createTestAdminWithRole(t, db, username, "password123", roleName)

	game := &model.Game{GameID: username + "-game", Name: "G", Status: "dev"}
	require.NoError(t, svcCtx.GameModel.Create(context.Background(), game))
	// game_envs is the sole source of truth for selectable environments: no
	// binding means no environment to choose
	require.NoError(t, svcCtx.GameModel.AddEnvBinding(context.Background(), game.GameID, "production", "test", "", ""))
	require.NoError(t, svcCtx.AdminModel.SetGameEnvScope(context.Background(), adminID, game.ID, "production"))

	admin, err := svcCtx.AdminModel.FindOne(context.Background(), adminID)
	require.NoError(t, err)
	return newPermService(t, db), admin, game.GameID
}

// ------------------------------------------------------------ pure logic layer

func TestSplitLogicalPermission_ReusedFromRBAC(t *testing.T) {
	// The resource axis comes from the id prefix; this is what allows the
	// permission tree to render the 38 catalog-mapped nodes.
	cases := []struct {
		id, wantRes, wantAct string
	}{
		{"user:read", "user", "read"},
		{"pages:write", "pages", "write"},
		{"*", "*", "*"},
		{"admin:all", "*", "*"},
		{"", "*", "*"},
		{"dashboard", "dashboard", "*"},
		{"USER:READ", "user", "read"},     // case normalization
		{"  user:read  ", "user", "read"}, // whitespace normalization
		{"user:", "user", "*"},
		{":read", "*", "read"},
	}
	for _, c := range cases {
		res, act := splitForTest(c.id)
		assert.Equal(t, c.wantRes, res, "id=%q resource", c.id)
		assert.Equal(t, c.wantAct, act, "id=%q action", c.id)
	}
}

func TestResolvePermissions_GroupsByResource(t *testing.T) {
	r := resolvePermissions([]string{
		"user:read", "user:write", "pages:read", "log:read", "user:read",
	})
	assert.Equal(t, []string{"log:read", "pages:read", "user:read", "user:write"}, r.IDs,
		"id 应去重并排序")
	require.Len(t, r.Groups, 3)
	assert.Equal(t, ProfilePermission{Resource: "log", Actions: []string{"read"}}, r.Groups[0])
	assert.Equal(t, ProfilePermission{Resource: "pages", Actions: []string{"read"}}, r.Groups[1])
	assert.Equal(t, ProfilePermission{Resource: "user", Actions: []string{"read", "write"}}, r.Groups[2])
	assert.False(t, r.FullAccess)
	assert.Equal(t, accessScoped, r.AccessLevel)
}

// The resource axis must come from the id prefix. If it used the permissions
// table's resource column (which stores the module), the 38 catalog entries
// would collapse into 7 values — this test locks in "no collapsing".
func TestResolvePermissions_ResourceFromIDPrefixNotModule(t *testing.T) {
	// In real data the modules of these ids are account / system, but the
	// resource axis must keep the three distinct nodes user / role /
	// openapi_source.
	r := resolvePermissions([]string{"user:read", "role:write", "openapi_source:read"})
	require.Len(t, r.Groups, 3, "必须按 id 前缀分成 3 个资源节点")
	got := []string{r.Groups[0].Resource, r.Groups[1].Resource, r.Groups[2].Resource}
	assert.Equal(t, []string{"openapi_source", "role", "user"}, got)
	for _, g := range r.Groups {
		assert.NotEqual(t, "account", g.Resource, "不得回落到 module 值")
		assert.NotEqual(t, "system", g.Resource)
	}
}

func TestResolvePermissions_WildcardSetsFullAccess(t *testing.T) {
	// admin:all is explicitly special-cased in rbac as ("*","*"); the same
	// holds after case normalization
	for _, id := range []string{"*", "admin:all", "ADMIN:ALL", "  admin:all  "} {
		r := resolvePermissions([]string{"user:read", id})
		assert.True(t, r.FullAccess, "id=%q 应被识别为通配", id)
		assert.Equal(t, accessFull, r.AccessLevel)
		// The wildcard must not render as a fake "*" resource node
		for _, g := range r.Groups {
			assert.NotEqual(t, "*", g.Resource, "通配不得变成资源节点")
		}
	}
}

// Counter-example: user:* only means "all actions on the user resource" and is
// **not** global full access.
// Counting it as fullAccess would make the frontend render every entry as
// "granted" — yet another fake state.
func TestResolvePermissions_PartialWildcardIsNotFullAccess(t *testing.T) {
	r := resolvePermissions([]string{"user:*", "log:read"})
	assert.False(t, r.FullAccess, "user:* 只覆盖单个资源，不得当成全部权限")
	assert.Equal(t, accessScoped, r.AccessLevel)
	// But it must still land as the wildcard action under the user node,
	// otherwise "all user actions allowed" would be lost
	require.Len(t, r.Groups, 2)
	assert.Equal(t, "log", r.Groups[0].Resource)
	assert.Equal(t, ProfilePermission{Resource: "user", Actions: []string{"*"}}, r.Groups[1])
}

// An empty set must report none rather than full, otherwise the frontend would
// show "no permissions" as "full access".
func TestResolvePermissions_EmptyIsNone(t *testing.T) {
	r := resolvePermissions(nil)
	assert.Empty(t, r.IDs)
	assert.Empty(t, r.Groups)
	assert.False(t, r.FullAccess)
	assert.Equal(t, accessNoAccess, r.AccessLevel)
}

func TestResolvePermissions_BlankAndDuplicateIDsDropped(t *testing.T) {
	r := resolvePermissions([]string{"", "   ", "user:read", "user:read"})
	assert.Equal(t, []string{"user:read"}, r.IDs)
}

// A single-segment id (no colon) is treated as "the whole string is the
// resource, the action is wildcard", and the node name is the id itself.
// In the real catalog (configs/permissions.json) there are 37 entries with a
// colon + 1 "*", and the only colon-less id is the wildcard itself; this locks
// in that a legacy single-segment id is neither dropped nor wrongly split in
// two.
func TestResolvePermissions_SingleSegmentIDBecomesItsOwnResource(t *testing.T) {
	r := resolvePermissions([]string{"legacy.flag"})
	require.Len(t, r.Groups, 1)
	assert.Equal(t, "legacy.flag", r.Groups[0].Resource, "不得按 '.' 切分")
	assert.Equal(t, []string{"*"}, r.Groups[0].Actions)
	assert.Equal(t, accessScoped, r.AccessLevel, "单段 id 不是通配（只有纯 * 才是）")
}

func TestPerGamePermissions_FullAccessReportsWildcard(t *testing.T) {
	got := perGamePermissions(resolvePermissions([]string{"*", "admin:all"}))
	assert.Equal(t, []string{"*"}, got, "持通配时每个游戏应报「全部权限」")
}

func TestPerGamePermissions_ScopedReportsRealIDs(t *testing.T) {
	got := perGamePermissions(resolvePermissions([]string{"user:read", "pages:read"}))
	assert.Equal(t, []string{"pages:read", "user:read"}, got)
}

// Callers mutating the returned value must not pollute the underlying slice.
func TestPerGamePermissions_ReturnsCopy(t *testing.T) {
	resolved := resolvePermissions([]string{"user:read"})
	got := perGamePermissions(resolved)
	got[0] = "tampered"
	assert.Equal(t, []string{"user:read"}, resolved.IDs)
}

// ------------------------------------------------------- role / permission collection

// Core regression (BUG-019): role names must not leak into PermissionIDs.
func TestCollectUserPermissionSet_KeepsRoleNamesOut(t *testing.T) {
	db := setupTestDB(t)
	svc := newPermService(t, db)
	role := createRoleWithPermissions(t, db, "ops", "log:read", "log:write")

	set := collectUserPermissionSet(context.Background(), svc, []model.Role{role})
	assert.Equal(t, []string{"ops"}, set.Roles)
	assert.Equal(t, []string{"log:read", "log:write"}, set.PermissionIDs)
	assert.NotContains(t, set.PermissionIDs, "ops",
		"角色名曾被 appendPermission(role) 塞进 permissionIDs，前端会当成不存在的权限")
	assert.False(t, set.IsAdmin)
	require.Len(t, set.Resolved.Groups, 1)
	assert.Equal(t, "log", set.Resolved.Groups[0].Resource)
}

func TestCollectUserPermissionSet_AdminGetsWildcard(t *testing.T) {
	db := setupTestDB(t)
	svc := newPermService(t, db)
	role := createRoleWithPermissions(t, db, "admin", "user:read")

	set := collectUserPermissionSet(context.Background(), svc, []model.Role{role})
	assert.True(t, set.IsAdmin)
	assert.True(t, set.Resolved.FullAccess)
	assert.Equal(t, accessFull, set.Resolved.AccessLevel)
	// The wildcard ids themselves may appear in the list (both are in
	// configs/permissions.json), but role names may not
	assert.Contains(t, set.PermissionIDs, "*")
	assert.Contains(t, set.PermissionIDs, "admin:all")
	assert.NotContains(t, set.PermissionIDs, "admin")
}

func TestCollectUserPermissionSet_SuperAdminCaseInsensitive(t *testing.T) {
	db := setupTestDB(t)
	svc := newPermService(t, db)
	role := createRoleWithPermissions(t, db, "Super_Admin")

	set := collectUserPermissionSet(context.Background(), svc, []model.Role{role})
	assert.True(t, set.IsAdmin, "角色名应大小写无关")
	assert.Equal(t, []string{"Super_Admin"}, set.Roles, "展示用角色名保留原样")
}

// Permissions from multiple roles must merge (union) — that is exactly the
// expected RBAC semantics.
func TestCollectUserPermissionSet_MergesMultipleRoles(t *testing.T) {
	db := setupTestDB(t)
	svc := newPermService(t, db)
	r1 := createRoleWithPermissions(t, db, "viewer", "user:read")
	r2 := createRoleWithPermissions(t, db, "auditor", "log:read", "user:read")

	set := collectUserPermissionSet(context.Background(), svc, []model.Role{r1, r2})
	assert.Equal(t, []string{"auditor", "viewer"}, set.Roles, "角色名排序且去重")
	assert.Equal(t, []string{"log:read", "user:read"}, set.PermissionIDs, "权限取并集并去重")
}

// When the same-named role appears multiple times in the input, the display
// role names must not repeat.
func TestCollectUserPermissionSet_DedupesRoleNames(t *testing.T) {
	db := setupTestDB(t)
	svc := newPermService(t, db)
	r := createRoleWithPermissions(t, db, "viewer", "user:read")

	set := collectUserPermissionSet(context.Background(), svc, []model.Role{r, r, r})
	assert.Equal(t, []string{"viewer"}, set.Roles, "同名角色只出现一次")
	assert.Equal(t, []string{"user:read"}, set.PermissionIDs, "重复角色不得放大权限列表")
}

func TestCollectUserPermissionSet_NoRolesIsNone(t *testing.T) {
	db := setupTestDB(t)
	svc := newPermService(t, db)
	set := collectUserPermissionSet(context.Background(), svc, nil)
	assert.Empty(t, set.Roles)
	assert.Empty(t, set.PermissionIDs)
	assert.False(t, set.IsAdmin)
	assert.Equal(t, accessNoAccess, set.Resolved.AccessLevel)
}

// A role with no permissions attached: PermissionIDs is empty and the level
// must be none.
func TestCollectUserPermissionSet_RoleWithoutPermissions(t *testing.T) {
	db := setupTestDB(t)
	svc := newPermService(t, db)
	role := createRoleWithPermissions(t, db, "guest")

	set := collectUserPermissionSet(context.Background(), svc, []model.Role{role})
	assert.Equal(t, []string{"guest"}, set.Roles)
	assert.Empty(t, set.PermissionIDs)
	assert.Equal(t, accessNoAccess, set.Resolved.AccessLevel)
}

// ------------------------------------------------------------ endpoint contracts

// BUG-018: admin /profile/games rows used to always carry an empty permissions
// array.
func TestGetUserGames_AdminSeesFullAccessPerGame(t *testing.T) {
	svc, _, gameID := seedGameEnvScope(t, "gameadmin", true)

	resp, err := svc.GetUserGames(context.Background(), "gameadmin")
	require.NoError(t, err)
	require.NotEmpty(t, resp.Games, "admin 应看到全部游戏")

	var target *ProfileGame
	for i := range resp.Games {
		if resp.Games[i].GameId == gameID {
			target = &resp.Games[i]
		}
	}
	require.NotNil(t, target, "新建的游戏必须出现在列表里")
	assert.Equal(t, []string{"*"}, target.Permissions,
		"admin 的游戏权限应是「全部权限」，而不是空数组")
	assert.Equal(t, accessFull, target.AccessLevel)
	assert.Equal(t, accessScopeRole, target.PermissionScope)
}

// A non-admin with no explicit permissions must report none + an empty array
// (explainable), not a blank.
func TestGetUserGames_NonAdminWithoutPermissionsIsNone(t *testing.T) {
	svc, _, gameID := seedGameEnvScope(t, "plainuser", false)

	resp, err := svc.GetUserGames(context.Background(), "plainuser")
	require.NoError(t, err)
	var target *ProfileGame
	for i := range resp.Games {
		if resp.Games[i].GameId == gameID {
			target = &resp.Games[i]
		}
	}
	require.NotNil(t, target, "已授权环境的游戏应出现在列表里")
	assert.Empty(t, target.Permissions)
	assert.Equal(t, accessNoAccess, target.AccessLevel,
		"空权限必须有可解释的级别，前端据此显示说明而不是留白")
	assert.Equal(t, accessScopeRole, target.PermissionScope)
}

// BUG-019: /profile/permissions' permissions[] used to be fabricated data with
// resource:"role".
func TestGetPermissions_ReturnsRealResourceGroups(t *testing.T) {
	db := setupTestDB(t)
	adminID := createTestAdminWithRole(t, db, "permview", "password123", "placeholder")
	createRoleWithPermissions(t, db, "permview_role", "user:read", "pages:write")
	assignRole(t, db, adminID, "permview_role")

	resp, err := newPermService(t, db).GetPermissions(context.Background(), "permview")
	require.NoError(t, err)
	require.NotEmpty(t, resp.Permissions)

	resources := map[string]bool{}
	for _, p := range resp.Permissions {
		assert.NotEqual(t, "role", p.Resource,
			"resource 恒为字面量 \"role\" 是旧实现的编造数据")
		assert.NotEmpty(t, p.Actions)
		resources[p.Resource] = true
	}
	assert.True(t, resources["user"] && resources["pages"],
		"应按真实 id 前缀分组，得到 %v", resources)
	assert.Equal(t, accessScoped, resp.AccessLevel)
	assert.False(t, resp.FullAccess)
	assert.Equal(t, accessScopeRole, resp.PermissionScope)
	assert.Equal(t, []string{"pages:write", "user:read"}, resp.PermissionIDs)
	assert.Contains(t, resp.Roles, "permview_role")
	assert.NotContains(t, resp.PermissionIDs, "permview_role", "角色名不得进 permissionIDs")
}

func TestGetPermissions_AdminReportsFullAccess(t *testing.T) {
	db := setupTestDB(t)
	adminID := createTestAdminWithRole(t, db, "permadmin", "password123", "placeholder")
	createRoleWithPermissions(t, db, "admin", "user:read")
	assignRole(t, db, adminID, "admin")

	resp, err := newPermService(t, db).GetPermissions(context.Background(), "permadmin")
	require.NoError(t, err)
	assert.True(t, resp.Admin)
	assert.True(t, resp.FullAccess)
	assert.Equal(t, accessFull, resp.AccessLevel)
	// admin's groups should still keep concrete resource nodes; the wildcard
	// must not empty out the whole list
	assert.NotEmpty(t, resp.Permissions, "admin 也应看到具体资源分组")
}

// Tree rendering needs to know "which role granted which permissions"; a union
// alone cannot answer that.
func TestGetPermissions_RoleGrantsAttributeIDs(t *testing.T) {
	db := setupTestDB(t)
	adminID := createPlainAdmin(t, db, "treeuser").ID
	createRoleWithPermissions(t, db, "reader", "user:read", "pages:read")
	createRoleWithPermissions(t, db, "writer", "pages:write")
	assignRole(t, db, adminID, "reader")
	assignRole(t, db, adminID, "writer")

	resp, err := newPermService(t, db).GetPermissions(context.Background(), "treeuser")
	require.NoError(t, err)
	require.Len(t, resp.RolePermissions, 2, "两个角色都应出现在树里")

	byRole := map[string][]string{}
	for _, g := range resp.RolePermissions {
		byRole[g.Role] = g.PermissionIDs
	}
	assert.Equal(t, []string{"pages:read", "user:read"}, byRole["reader"])
	assert.Equal(t, []string{"pages:write"}, byRole["writer"])
	// The union should still contain everything
	assert.Equal(t, []string{"pages:read", "pages:write", "user:read"}, resp.PermissionIDs)
}

// A role with zero permissions must still appear in the tree, otherwise users
// cannot find their role on it.
func TestGetPermissions_RoleGrantsIncludeEmptyRoles(t *testing.T) {
	db := setupTestDB(t)
	adminID := createPlainAdmin(t, db, "treeempty").ID
	createRoleWithPermissions(t, db, "guest")
	assignRole(t, db, adminID, "guest")

	resp, err := newPermService(t, db).GetPermissions(context.Background(), "treeempty")
	require.NoError(t, err)
	require.Len(t, resp.RolePermissions, 1)
	assert.Equal(t, "guest", resp.RolePermissions[0].Role)
	assert.Empty(t, resp.RolePermissions[0].PermissionIDs)
}
