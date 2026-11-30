package svc

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/service/permission"
	gsqlite "github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestSeedBootstrapAdminsRepairsExistingAdminRoleBindings(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "admins.json"), []byte(`[{"username":"admin","password":"admin123","roles":["admin"]}]`), 0o644); err != nil {
		t.Fatalf("write admins.json failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "permissions.json"), []byte(`[
		{"code":"admin:all","name":"All","description":"all","category":"admin","module":"system"},
		{"code":"*","name":"Wildcard","description":"all","category":"admin","module":"system"}
	]`), 0o644); err != nil {
		t.Fatalf("write permissions.json failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "roles.json"), []byte(`[
		{"code":"admin","name":"Admin","description":"admin role","level":100,"permissions":["admin:all","*"]}
	]`), 0o644); err != nil {
		t.Fatalf("write roles.json failed: %v", err)
	}

	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	pinMemorySQLite(t, db)
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("auto migrate failed: %v", err)
	}

	ctx := &ServiceContext{
		DB:              db,
		AdminManager:    NewAdminManager(dir),
		AdminModel:      model.NewAdminModel(db),
		RoleModel:       model.NewRoleModel(db),
		PermissionModel: model.NewPermissionModel(db),
	}
	if err := ctx.AdminManager.Initialize(); err != nil {
		t.Fatalf("admin manager init failed: %v", err)
	}

	// Simulate an existing migrated admin row with no admin_roles binding.
	existing := &model.Admin{
		Username: "admin",
		Status:   0,
	}
	if err := ctx.AdminModel.Create(context.Background(), existing, "admin123"); err != nil {
		t.Fatalf("create existing admin failed: %v", err)
	}

	if err := seedBootstrapPermissions(ctx); err != nil {
		t.Fatalf("seedBootstrapPermissions failed: %v", err)
	}
	if err := seedBootstrapRoles(ctx); err != nil {
		t.Fatalf("seedBootstrapRoles failed: %v", err)
	}
	if err := seedBootstrapAdmins(ctx); err != nil {
		t.Fatalf("seedBootstrapAdmins failed: %v", err)
	}

	admin, err := ctx.AdminModel.FindByUsername(context.Background(), "admin")
	if err != nil {
		t.Fatalf("FindByUsername failed: %v", err)
	}
	if admin.Status != 1 {
		t.Fatalf("expected bootstrap admin status=1, got %d", admin.Status)
	}

	roles, err := ctx.AdminModel.GetAdminRoles(context.Background(), admin.ID)
	if err != nil {
		t.Fatalf("GetAdminRoles failed: %v", err)
	}
	if len(roles) != 1 || roles[0].Name != "admin" {
		t.Fatalf("expected admin role binding, got %#v", roles)
	}

	permIDs, err := ctx.RoleModel.GetRolePermissionIDs(context.Background(), roles[0].ID)
	if err != nil {
		t.Fatalf("GetRolePermissionIDs failed: %v", err)
	}
	if len(permIDs) != 2 {
		t.Fatalf("expected 2 permissions, got %#v", permIDs)
	}

	permSvc := permission.NewPermissionService(db)
	allowed, err := permSvc.CheckPermission(context.Background(), admin.ID, "admin", "read")
	if err != nil {
		t.Fatalf("CheckPermission failed: %v", err)
	}
	if !allowed {
		t.Fatal("expected bootstrap admin to pass admin read permission")
	}
}

func TestSeedBootstrapAdminsBackfillsEmptyProfileFields(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	// admins.json: minimal identity definition (no profile fields); users.json: profile
	// backfill for the same username
	if err := os.WriteFile(filepath.Join(dir, "admins.json"), []byte(`[{"username":"admin","password":"admin123","roles":["admin"]}]`), 0o644); err != nil {
		t.Fatalf("write admins.json failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "users.json"), []byte(`[{"username":"admin","password":"admin123","nickname":"系统管理员","email":"admin@croupier.local","roles":["admin"]}]`), 0o644); err != nil {
		t.Fatalf("write users.json failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "roles.json"), []byte(`[]`), 0o644); err != nil {
		t.Fatalf("write roles.json failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "permissions.json"), []byte(`[]`), 0o644); err != nil {
		t.Fatalf("write permissions.json failed: %v", err)
	}

	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	pinMemorySQLite(t, db)
	if err := model.AutoMigrate(db); err != nil {
		t.Fatalf("auto migrate failed: %v", err)
	}

	ctx := &ServiceContext{
		DB:              db,
		AdminManager:    NewAdminManager(dir),
		AdminModel:      model.NewAdminModel(db),
		RoleModel:       model.NewRoleModel(db),
		PermissionModel: model.NewPermissionModel(db),
	}
	if err := ctx.AdminManager.Initialize(); err != nil {
		t.Fatalf("admin manager init failed: %v", err)
	}

	// Simulate an existing deployment: the DB row exists but profile fields are empty
	existing := &model.Admin{Username: "admin", Status: 1}
	if err := ctx.AdminModel.Create(context.Background(), existing, "admin123"); err != nil {
		t.Fatalf("create existing admin failed: %v", err)
	}
	// Pre-set a non-empty nickname to verify backfill does not overwrite user-set values
	other := &model.Admin{Username: "keeper", Nickname: "保留昵称", Status: 1}
	if err := ctx.AdminModel.Create(context.Background(), other, "keeper123"); err != nil {
		t.Fatalf("create keeper admin failed: %v", err)
	}
	// keeper is not in the bootstrap config (AdminManager only has admin), so seed leaves it
	// untouched — to verify "non-empty values are not overwritten", simulate directly with a
	// row in the same DB: treat keeper's nickname as the user-data baseline.

	if err := seedBootstrapAdmins(ctx); err != nil {
		t.Fatalf("seedBootstrapAdmins failed: %v", err)
	}

	admin, err := ctx.AdminModel.FindByUsername(context.Background(), "admin")
	if err != nil {
		t.Fatalf("FindByUsername failed: %v", err)
	}
	if admin.Nickname != "系统管理员" {
		t.Fatalf("expected nickname backfilled from users.json, got %q", admin.Nickname)
	}
	if admin.Email != "admin@croupier.local" {
		t.Fatalf("expected email backfilled from users.json, got %q", admin.Email)
	}

	// Second seed is idempotent: fields already non-empty stay unchanged
	if err := ctx.AdminModel.Update(context.Background(), admin.ID, map[string]interface{}{"nickname": "用户改名"}); err != nil {
		t.Fatalf("update nickname failed: %v", err)
	}
	if err := seedBootstrapAdmins(ctx); err != nil {
		t.Fatalf("second seedBootstrapAdmins failed: %v", err)
	}
	admin, err = ctx.AdminModel.FindByUsername(context.Background(), "admin")
	if err != nil {
		t.Fatalf("FindByUsername(2) failed: %v", err)
	}
	if admin.Nickname != "用户改名" {
		t.Fatalf("expected user-set nickname preserved on re-seed, got %q", admin.Nickname)
	}
}
