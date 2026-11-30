// Coverage targets (coverage final):
//  1. Service.resolveLastLoginAt: admin has no last_login_at and audit_records has no
//     successful login → MAX(timestamp) is NULL, falls back to an empty string (service.go:98).
//  2. Service.GetUserGames: the games table contains two records with the same ID after
//     TrimSpace (the unique index dedupes on the raw value, the business key dedupes on
//     TrimSpace) → the second record is skipped by dedup (service.go:181).
//  3. Service.ChangePassword: FindByUsername fails after the old password validates
//     (service.go:276) — a counting query callback injects an error only on the second
//     admins query, reproducing the window where "ValidatePassword's internal query
//     succeeds but the outer query fails".
package profile

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

func TestGetProfile_LastLoginAtEmptyWithoutAuditRecords(t *testing.T) {
	db := setupTestDB(t)
	createTestAdminWithRole(t, db, "nologin-user", "pw123456", "admin")
	// With an empty result set MAX(timestamp) is NULL, Scan fails and takes the err
	// branch; here we add a raw row with an empty-string timestamp so MAX returns ''
	// and the scan succeeds, covering the last=="" branch (SQLite's dynamic typing
	// allows a '' in a datetime column). audit_records is a shared per-package database
	// not cleared by setupTestDB; other cases' seedAuditLogin leaves rows with
	// chain_sequence=1. With -shuffle=on this case may run later, so the table must be
	// cleared first or UNIQUE(chain_sequence) collides (observed in CI on 2026-11-12).
	db.Exec("DELETE FROM audit_records")
	require.NoError(t, db.Exec(`INSERT INTO audit_records
		(event_type, category, severity, outcome, actor_id, chain_hash, chain_sequence, created_at, timestamp)
		VALUES ('auth.login', 'auth', 'info', 'success', 'nologin-user', 'hash-x', 1, CURRENT_TIMESTAMP, '')`).Error)

	svc := NewService(model.NewAdminModel(db), model.NewGameModel(db), model.NewRoleModel(db)).WithDB(db)

	resp, err := svc.GetProfile(context.Background(), "nologin-user")
	require.NoError(t, err)
	// No usable timestamp in the audit table → empty-string fallback.
	assert.Equal(t, "", resp.LastLoginAt)
}

func TestGetUserGames_DuplicateGameIDDeduped(t *testing.T) {
	db := setupTestDB(t)
	createTestAdminWithRole(t, db, "dupgame-admin", "pw123456", "admin")

	// The GameID unique index dedupes on the raw value: a leading space bypasses the
	// index while the business key is identical after TrimSpace. AliasName is also
	// uniquely indexed, so assign distinct explicit values to avoid an empty-string collision.
	g1 := &model.Game{GameID: "dupgame", Name: "Dup A", AliasName: "dup-a"}
	g2 := &model.Game{GameID: " dupgame", Name: "Dup B", AliasName: "dup-b"}
	require.NoError(t, db.Create(g1).Error)
	require.NoError(t, db.Create(g2).Error)
	require.NoError(t, db.Create(&model.GameEnvBinding{
		GameID: "dupgame", Env: "prod", DatabaseName: "db_dupgame",
	}).Error)

	svc := NewService(model.NewAdminModel(db), model.NewGameModel(db), model.NewRoleModel(db))
	resp, err := svc.GetUserGames(context.Background(), "dupgame-admin")
	require.NoError(t, err)

	found := 0
	for _, g := range resp.Games {
		if g.GameId == "dupgame" {
			found++
			assert.Equal(t, []string{"prod"}, g.Envs)
		}
	}
	assert.Equal(t, 1, found, "TrimSpace 后同 GameID 的游戏应去重为一条")
}

// profileCovSchemaCache is reused for statement table-name resolution caching.
var profileCovSchemaCache = &sync.Map{}

// profileCovTable resolves the physical table targeted by the current statement
// (explicit Table first, then Model/Dest schema).
func profileCovTable(tx *gorm.DB) string {
	if tx.Statement == nil {
		return ""
	}
	if tx.Statement.Table != "" {
		return tx.Statement.Table
	}
	for _, v := range []interface{}{tx.Statement.Model, tx.Statement.Dest} {
		if v == nil {
			continue
		}
		if s, err := schema.Parse(v, profileCovSchemaCache, schema.NamingStrategy{}); err == nil {
			return s.Table
		}
	}
	return ""
}

func TestChangePassword_FindByUsernameFailsAfterValidation(t *testing.T) {
	// Independent in-memory database + callback injection, does not affect the shared test database.
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, model.AutoMigrate(db))

	ctx := context.Background()
	adminModel := model.NewAdminModel(db)
	admin := &model.Admin{Username: "chpw-user", Nickname: "CHPW", Status: 1}
	require.NoError(t, adminModel.Create(ctx, admin, "oldpass123"))

	// Count admins queries: the first (inside ValidatePassword) succeeds, the second
	// (outer ChangePassword query) gets an injected failure.
	var adminQueries int
	require.NoError(t, db.Callback().Query().Before("gorm:query").
		Register("profile_cov:second_admin_query_fails", func(tx *gorm.DB) {
			if profileCovTable(tx) != "admins" {
				return
			}
			adminQueries++
			if adminQueries == 2 {
				_ = tx.AddError(errors.New("injected find failure"))
			}
		}))

	svc := NewService(adminModel, model.NewGameModel(db), model.NewRoleModel(db))
	_, err = svc.ChangePassword(ctx, "chpw-user", &ChangePasswordRequest{
		OldPassword: "oldpass123",
		NewPassword: "newpass456",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "用户不存在")
}
