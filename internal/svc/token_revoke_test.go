package svc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/cuihairu/croupier/internal/security/jwtutil"
	gsqlite "github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// setupTokenRevokeFixture builds an AuthMiddleware with a real AdminModel.
func setupTokenRevokeFixture(t *testing.T) (*AuthMiddleware, *model.AdminModel, uint) {
	t.Helper()
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pinMemorySQLite(t, db)
	require.NoError(t, db.AutoMigrate(&model.Admin{}, &model.Role{}, &model.AdminRole{}))

	adminModel := model.NewAdminModel(db)
	admin := &model.Admin{Username: "revoker", Status: 1}
	require.NoError(t, adminModel.Create(context.Background(), admin, "Passw0rd!x"))

	// The global secret uses sync.Once: other tests in the same process may initialize it first.
	// Use the test-only reset hook to install this case's secret and restore it afterwards, avoiding order dependence.
	t.Cleanup(jwtutil.ResetGlobalSecretForTesting("revoke-test-secret"))
	mw := NewAuthMiddlewareImpl(&ServiceContext{AdminModel: adminModel})
	return mw, adminModel, admin.ID
}

func TestAuthMiddleware_TokenRevokedAfterBump(t *testing.T) {
	mw, adminModel, adminID := setupTokenRevokeFixture(t)
	ctx := context.Background()

	// A token signed at version 0 is initially valid
	token, err := jwtutil.Sign("revoke-test-secret", "revoker", []string{"admin"}, adminID, 0, time.Now())
	require.NoError(t, err)
	_, _, _, err = mw.authenticate(ctx, token)
	require.NoError(t, err)

	// Simulate revocation (logout/password change/disable): version +1
	require.NoError(t, adminModel.BumpTokenVersion(ctx, adminID))

	// Old versions are still accepted within the cache TTL (the 30s propagation window is a known design tradeoff);
	// clear the cache to simulate behaviour after TTL expiry
	mw.tokenVersions.Delete(adminID)

	_, _, _, err = mw.authenticate(ctx, token)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "token revoked")

	// A token signed at the new version is accepted
	fresh, err := jwtutil.Sign("revoke-test-secret", "revoker", []string{"admin"}, adminID, 1, time.Now())
	require.NoError(t, err)
	_, _, _, err = mw.authenticate(ctx, fresh)
	require.NoError(t, err)
}

func TestAuthMiddleware_LegacyTokenWithoutVersion(t *testing.T) {
	mw, _, adminID := setupTokenRevokeFixture(t)

	// Legacy tokens have no tokenVersion field -> parsed as 0, matching the initial stored version 0 for smooth compatibility
	token, err := jwtutil.Sign("revoke-test-secret", "revoker", nil, adminID, 0, time.Now())
	require.NoError(t, err)
	_, _, _, err = mw.authenticate(context.Background(), token)
	require.NoError(t, err)
}

func TestAuthMiddleware_VersionCacheHit(t *testing.T) {
	mw, _, adminID := setupTokenRevokeFixture(t)
	ctx := context.Background()

	token, err := jwtutil.Sign("revoke-test-secret", "revoker", nil, adminID, 0, time.Now())
	require.NoError(t, err)

	// First authentication populates the cache
	_, _, _, err = mw.authenticate(ctx, token)
	require.NoError(t, err)
	_, ok := mw.tokenVersions.Load(adminID)
	assert.True(t, ok, "first authenticate should populate the version cache")
}

// TestAuthMiddleware_RejectsDeletedAccountToken is an AUD-010 regression: after an account is deleted
// (hard or soft; gorm First returns ErrRecordNotFound when there is no row), its old JWT must no longer
// be accepted. Previously checkTokenVersion misclassified ErrRecordNotFound as a "storage failure", logged it
// and let the request through, so a deleted account's old token still counted as a valid admin identity.
// This case takes the no-cache path (explicitly clearing tokenVersions) to cover cache-miss / fresh-instance decisions.
func TestAuthMiddleware_RejectsDeletedAccountToken(t *testing.T) {
	mw, adminModel, adminID := setupTokenRevokeFixture(t)
	ctx := context.Background()

	token, err := jwtutil.Sign("revoke-test-secret", "revoker", []string{"admin"}, adminID, 0, time.Now())
	require.NoError(t, err)
	// Valid before deletion
	_, _, _, err = mw.authenticate(ctx, token)
	require.NoError(t, err)

	// Soft delete (gorm.Model default, writes deleted_at; hard delete takes the same branch, both yield no row)
	require.NoError(t, adminModel.Delete(ctx, adminID))

	// Clear the cache for the no-cache path: a RecordNotFound from the DB means reject, not bypass
	mw.tokenVersions.Delete(adminID)

	_, _, _, err = mw.authenticate(ctx, token)
	require.Error(t, err, "deleted account's old JWT must not be accepted")
	assert.Contains(t, err.Error(), "account not found")
}

// TestAuthMiddleware_GenuineDBFailureStillBypasses: a genuine storage failure (other than
// RecordNotFound) still keeps the availability-first bypass, proving the fix is not over-tightened - it only rejects "account not found".
func TestAuthMiddleware_GenuineDBFailureStillBypasses(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pinMemorySQLite(t, db)
	require.NoError(t, db.AutoMigrate(&model.Admin{}, &model.Role{}, &model.AdminRole{}))

	adminModel := model.NewAdminModel(db)
	admin := &model.Admin{Username: "dbfail", Status: 1}
	require.NoError(t, adminModel.Create(context.Background(), admin, "Passw0rd!x"))

	t.Cleanup(jwtutil.ResetGlobalSecretForTesting("revoke-test-secret"))
	mw := NewAuthMiddlewareImpl(&ServiceContext{AdminModel: adminModel})

	token, err := jwtutil.Sign("revoke-test-secret", "dbfail", []string{"admin"}, admin.ID, 0, time.Now())
	require.NoError(t, err)

	// Inject a non-RecordNotFound query error to simulate a real storage failure.
	injectErr := errors.New("db connection refused")
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register("test:force_db_failure",
		func(tx *gorm.DB) { _ = tx.AddError(injectErr) }))
	t.Cleanup(func() {
		_ = db.Callback().Query().Remove("test:force_db_failure")
	})

	// Storage failure: log and bypass, do not escalate to 401 (availability first).
	_, _, _, err = mw.authenticate(context.Background(), token)
	require.NoError(t, err, "genuine storage failure must stay availability-first bypass")
}

func TestAdminModel_BumpAndGetTokenVersion(t *testing.T) {
	db, err := gorm.Open(gsqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pinMemorySQLite(t, db)
	require.NoError(t, db.AutoMigrate(&model.Admin{}))

	adminModel := model.NewAdminModel(db)
	admin := &model.Admin{Username: "v", Status: 1}
	require.NoError(t, adminModel.Create(context.Background(), admin, "Passw0rd!x"))

	ctx := context.Background()
	v, err := adminModel.GetTokenVersion(ctx, admin.ID)
	require.NoError(t, err)
	assert.Equal(t, 0, v)

	require.NoError(t, adminModel.BumpTokenVersion(ctx, admin.ID))
	require.NoError(t, adminModel.BumpTokenVersion(ctx, admin.ID))
	v, err = adminModel.GetTokenVersion(ctx, admin.ID)
	require.NoError(t, err)
	assert.Equal(t, 2, v)
}
