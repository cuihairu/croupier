package game

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/model"
)

// AUD-041: the support-secret registry is admin-managed, write-only, and
// rotates with at most two active versions.

func newSupportSecretFixture(t *testing.T) (*Service, context.Context, uint) {
	t.Helper()
	db := setupTestDB(t)
	seedTestPermissions(t, db)
	svcCtx := setupTestServiceContext(t, db)
	ctx, _ := createTestAdminWithContext(t, db, "secret-admin", "password-123", "admin")
	require.NoError(t, db.Create(&model.Game{Name: "demo", GameID: "demo", AliasName: "demo"}).Error)
	var g model.Game
	require.NoError(t, db.Where("game_id = ?", "demo").First(&g).Error)
	return NewService(svcCtx), ctx, g.ID
}

func TestSupportSecret_RegisterRotateAndMask(t *testing.T) {
	svc, ctx, id := newSupportSecretFixture(t)
	idStr := strconv.FormatUint(uint64(id), 10)

	// Not configured initially.
	st, err := svc.SupportSecretStatus(ctx, idStr)
	require.NoError(t, err)
	assert.False(t, st.Configured)
	assert.Equal(t, 1, st.Version)

	// Register v1.
	st, err = svc.SetSupportSecret(ctx, &SupportSecretSetRequest{ID: idStr, Secret: "first-secret-0123456789"})
	require.NoError(t, err)
	assert.True(t, st.Configured)
	assert.Equal(t, 1, st.Version)
	assert.False(t, st.HasPrevious)

	// Rotate to v2: the old secret becomes the previous version.
	st, err = svc.SetSupportSecret(ctx, &SupportSecretSetRequest{ID: idStr, Secret: "second-secret-0123456789"})
	require.NoError(t, err)
	assert.Equal(t, 2, st.Version)
	assert.True(t, st.HasPrevious)

	// Rotate to v3: only the two newest versions remain.
	st, err = svc.SetSupportSecret(ctx, &SupportSecretSetRequest{ID: idStr, Secret: "third-secret-0123456789"})
	require.NoError(t, err)
	assert.Equal(t, 3, st.Version)

	svcModel := svc.svcCtx.GameModel
	g, err := svcModel.FindOne(context.Background(), id)
	require.NoError(t, err)
	assert.Equal(t, "third-secret-0123456789", g.SupportSecret)
	assert.Equal(t, "second-secret-0123456789", g.SupportSecretPrevious)
	assert.Equal(t, 3, g.SupportSecretVersion)

	// GameInfo never carries the secret — only a boolean.
	info := buildGameInfo(g)
	assert.True(t, info.SupportSecretConfigured)
	rawBytes, err := json.Marshal(info)
	require.NoError(t, err)
	raw := string(rawBytes)
	assert.NotContains(t, raw, "third-secret")
	assert.NotContains(t, raw, "second-secret")
	assert.NotContains(t, raw, "supportSecretPrevious")
}

func TestSupportSecret_RejectsShortSecret(t *testing.T) {
	svc, ctx, id := newSupportSecretFixture(t)
	_, err := svc.SetSupportSecret(ctx, &SupportSecretSetRequest{ID: strconv.FormatUint(uint64(id), 10), Secret: "short"})
	require.Error(t, err)
	_, err = svc.SetSupportSecret(ctx, &SupportSecretSetRequest{ID: strconv.FormatUint(uint64(id), 10), Secret: "   "})
	require.Error(t, err)
}

func TestSupportSecret_PermissionRequired(t *testing.T) {
	svc, _, id := newSupportSecretFixture(t)
	_, err := svc.SetSupportSecret(context.Background(), &SupportSecretSetRequest{ID: strconv.FormatUint(uint64(id), 10), Secret: "first-secret-0123456789"})
	require.Error(t, err, "an unauthenticated context must not set the secret")
}
