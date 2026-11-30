package service

import (
	"context"
	"testing"

	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/datatypes"
)

// HasBlockingDiagnostics wrapper: nil proposals do not block; error-level
// diagnostics block; warn-only does not block; invalid JSON does not block
// (reusing the hasBlockingDiagnostics semantics).
func TestHasBlockingDiagnosticsProposalWrapper(t *testing.T) {
	assert.False(t, HasBlockingDiagnostics(nil))

	warnOnly := &model.PageProposal{Diagnostics: []byte(`[{"severity":"warn","code":"x"}]`)}
	assert.False(t, HasBlockingDiagnostics(warnOnly))

	errLevel := &model.PageProposal{Diagnostics: []byte(`[{"severity":"warn"},{"severity":"error"}]`)}
	assert.True(t, HasBlockingDiagnostics(errLevel))

	badJSON := &model.PageProposal{Diagnostics: []byte(`{not-json`)}
	assert.False(t, HasBlockingDiagnostics(badJSON))

	empty := &model.PageProposal{}
	assert.False(t, HasBlockingDiagnostics(empty))
}

// localizedStringFromJSONMap: an empty map yields an empty string; zh-CN takes
// precedence over en-US; blank values are skipped; any non-empty locale is used as
// a fallback; non-string values are ignored.
func TestLocalizedStringFromJSONMap(t *testing.T) {
	assert.Equal(t, "", localizedStringFromJSONMap(datatypes.JSONMap{}))

	both := datatypes.JSONMap{"zh-CN": "玩家管理", "en-US": "Players"}
	assert.Equal(t, "玩家管理", localizedStringFromJSONMap(both))

	enOnly := datatypes.JSONMap{"en-US": "Players"}
	assert.Equal(t, "Players", localizedStringFromJSONMap(enOnly))

	// zh-CN blank only -> falls back to en-US
	blankZh := datatypes.JSONMap{"zh-CN": "   ", "en-US": "Players"}
	assert.Equal(t, "Players", localizedStringFromJSONMap(blankZh))

	// Non-preset locale: any non-empty string is used as a fallback
	other := datatypes.JSONMap{"ja-JP": "プレイヤー", "count": 3.0}
	assert.Equal(t, "プレイヤー", localizedStringFromJSONMap(other))

	// All non-string values -> empty string
	nonString := datatypes.JSONMap{"count": 3.0}
	assert.Equal(t, "", localizedStringFromJSONMap(nonString))
}

// CreateUnboundContract entry guards and failure branches: an empty functionId is
// rejected, a contract schema carrying presentation fields is rejected, and a
// failed find query wraps the error (nothing is persisted).
func TestCreateUnboundContractGuards(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := context.Background()
	service := NewContractService(db)

	// Empty functionId
	created, err := service.CreateUnboundContract(ctx, "g-u1", "e-u1", "openapi", unboundMaterialInput("  "))
	require.Error(t, err)
	assert.False(t, created)

	// Schema carrying forbidden presentation fields -> rebuildContract rejects
	bad := unboundMaterialInput("player.bad")
	bad.InputSchema = `{"type":"object","x-menu":"Players"}`
	created, err = service.CreateUnboundContract(ctx, "g-u1", "e-u1", "openapi", bad)
	require.Error(t, err)
	assert.ErrorContains(t, err, "forbidden presentation field")
	assert.False(t, created)

	// find query failure (connection closed) -> wrapped error
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())
	created, err = service.CreateUnboundContract(ctx, "g-u1", "e-u1", "openapi", unboundMaterialInput("player.x"))
	require.Error(t, err)
	assert.False(t, created)
}
