package model

// Incremental coverage tests (email_verification.go). Main same-domain cases are covered by the parallel
// session's cicd_email_models_test.go (issuance invalidation / four-state lookup / consume idempotency / rate-limit time
// source / missing-table error wing); this file only adds the two **uncovered** spots to avoid duplicate effort:
//  1. TableName contract (no existing case asserts the table name);
//  2. CreateInvalidatingActive's **second write failure** inside the transaction (tx.Create) error wing
//     - missing-table injection only hits the first UPDATE, the Create line previously had zero coverage. Here a
//     sqlite BEFORE INSERT trigger blocks the write, locking down the key invariant: invalidation and creation are
//     in the same transaction, failure of the second write must roll back everything - the old token must not be
//     "eaten" into a used state, otherwise a valid link in the user's hand would expire due to one write failure.
//  3. Consume transaction **first segment** (used_at UPDATE) DB error propagation.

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

var emailVerifGapSeq int

func setupEmailVerifGapDB(t *testing.T) (*gorm.DB, *EmailVerificationModel) {
	t.Helper()
	emailVerifGapSeq++
	db, err := gorm.Open(
		sqlite.Open(fmt.Sprintf("file:emailverifgap%d?mode=memory&cache=shared", emailVerifGapSeq)),
		&gorm.Config{Logger: logger.Default.LogMode(logger.Silent)},
	)
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&EmailVerification{}))
	return db, NewEmailVerificationModel(db)
}

func TestEmailVerificationTableName(t *testing.T) {
	assert.Equal(t, "email_verifications", EmailVerification{}.TableName())
}

func TestCreateInvalidatingActive_CreateErrorRollsBackInvalidation(t *testing.T) {
	db, m := setupEmailVerifGapDB(t)
	ctx := context.Background()

	require.NoError(t, m.CreateInvalidatingActive(ctx, &EmailVerification{
		AdminID: 9, TokenHash: "h-live", Purpose: "register", ExpiresAt: time.Now().Add(time.Hour),
	}))

	// Block the subsequent INSERT: the invalidation UPDATE runs and succeeds first, then Create fails.
	require.NoError(t, db.Exec(
		`CREATE TRIGGER block_email_verif_insert BEFORE INSERT ON email_verifications
		 BEGIN SELECT RAISE(ABORT, 'injected create failure'); END;`).Error)

	assert.Error(t, m.CreateInvalidatingActive(ctx, &EmailVerification{
		AdminID: 9, TokenHash: "h-next", Purpose: "register", ExpiresAt: time.Now().Add(time.Hour),
	}))

	require.NoError(t, db.Exec(`DROP TRIGGER block_email_verif_insert`).Error)
	var live EmailVerification
	require.NoError(t, db.Where("token_hash = ?", "h-live").First(&live).Error)
	assert.Nil(t, live.UsedAt, "回滚后旧令牌须仍未使用（未被误作废）")
	var n int64
	require.NoError(t, db.Model(&EmailVerification{}).Count(&n).Error)
	assert.EqualValues(t, 1, n, "新令牌不得残留")
}

// Consume transaction **first segment** (used_at UPDATE) DB error propagation: triggered by a missing table,
// distinct from the "second write failure rollback" (above) - two different error paths.
func TestConsume_TokenTableMissingSurfacesDBError(t *testing.T) {
	db, m := setupEmailVerifGapDB(t)
	require.NoError(t, db.Migrator().DropTable(&EmailVerification{}))

	consumed, err := m.Consume(context.Background(), &EmailVerification{ID: 1, AdminID: 1})
	assert.False(t, consumed)
	assert.Error(t, err)
}
