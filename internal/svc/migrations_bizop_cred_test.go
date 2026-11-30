package svc

// 0069 business_operation_credentials table (GAME-009 approval protocol D2 /
// GAME-010 platform half): new table via CreateTable, idempotent, skip when
// the table is missing; the unique scope index idx_biz_op_cred_scope is the
// physical precondition for the "same operationId executed repeatedly"
// check — if the index tag drifts, Register would always judge "new row"
// and idempotency would silently fail, so the assertion that a second row
// with the same key must hit the unique index is kept too (same defense as
// page_execute_idempotency).
import (
	"context"
	"testing"
	"time"

	gsqlite "github.com/glebarez/sqlite"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/model"
)

func TestBusinessOperationCredentialsMigration_CreatesTableIdempotent(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	ctx := context.Background()

	// New-table migration: an empty DB goes straight to CreateTable
	// (0019/0028 pattern; "missing table is skipped" semantics belong to
	// add-column migrations — the empty-DB behavior of a create-table
	// migration is just to create it).
	require.NoError(t, migrateBusinessOperationCredentials(ctx, sqlDB))
	assert.True(t, db.Migrator().HasTable("business_operation_credentials"))

	// AutoMigrate takes the dev path (the model is the source of truth) —
	// 0069 matches its output: table + unique scope index both present;
	// rerunning the migration is idempotent.
	require.NoError(t, db.AutoMigrate(&model.BusinessOperationCredential{}))
	require.NoError(t, migrateBusinessOperationCredentials(ctx, sqlDB))
	assert.True(t, db.Migrator().HasTable(&model.BusinessOperationCredential{}))
	if !db.Migrator().HasIndex(&model.BusinessOperationCredential{}, "idx_biz_op_cred_scope") {
		t.Fatal("unique index idx_biz_op_cred_scope missing: exactly-once relies on the physical unique key")
	}

	// Physical criterion for unique scope: a second row with the same
	// (game_id, env, operation_id) must hit the index.
	row := model.BusinessOperationCredential{
		GameID: "demo", Env: "prod", OperationID: "demo:prod:player:018f3b27-5c2e-7b10-8000-000000000001",
		Domain: "player", FunctionID: "player.ban", RequestFingerprint: "fp",
		Outcome: model.BizOpOutcomePending, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	require.NoError(t, db.Create(&row).Error)
	row.ID = 0
	assert.Error(t, db.Create(&row).Error, "同 operationId 第二行必须被唯一索引拒绝")
	// A different scope with the same literal ID does not interfere.
	row.ID = 0
	row.GameID = "beta"
	assert.NoError(t, db.Create(&row).Error, "不同游戏同字面 operationId 不冲突")
}

// The migration registry must contain 0069 (guards against
// registerSvcMigrations omitting it: a model change with a missing migration
// is the "all green locally, broken on deploy" family of incidents).
func TestRegisterSvcMigrations_ContainsBusinessOperationCredentials(t *testing.T) {
	goose.ResetGlobalMigrations()
	registerSvcMigrations()
	err := goose.SetGlobalMigrations(businessOperationCredentialsTableMigration())
	require.Error(t, err, "0069 must already be registered; duplicate registration must fail")
	err = goose.SetGlobalMigrations(businessOperationCredentialPayloadColumnMigration())
	require.Error(t, err, "0070 must already be registered; duplicate registration must fail")
}

// 0070 add-column migration (D4 retry snapshot column): adds the column
// idempotently to a legacy-shape DB (0069 table created, no request_payload);
// skips when the column is already present; skips missing tables without
// creating empty shells.
func TestBusinessOperationCredentialPayloadColumnMigration(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	ctx := context.Background()

	// Missing table is skipped: no empty shell is created.
	require.NoError(t, migrateBusinessOperationCredentialPayloadColumn(ctx, sqlDB))
	assert.False(t, db.Migrator().HasTable("business_operation_credentials"))

	// 0069 creates the table (the model still has the payload column, so
	// simulating a 0069-shape table before adding the column is impractical;
	// judge idempotency directly with HasColumn: running 0070 twice must not
	// error and the column must exist).
	require.NoError(t, migrateBusinessOperationCredentials(ctx, sqlDB))
	require.NoError(t, migrateBusinessOperationCredentialPayloadColumn(ctx, sqlDB))
	require.NoError(t, migrateBusinessOperationCredentialPayloadColumn(ctx, sqlDB), "重复运行幂等")
	assert.True(t, db.Migrator().HasColumn(&model.BusinessOperationCredential{}, "request_payload"))
}
