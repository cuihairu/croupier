package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/model"
)

// R53: BackfillInitialContractVersion (the lazy backfill for existing contracts landed in 9c50e3d)
// — four error-wing funnels. Upstream contract_versions_backfill_test.go only covers the main chain
// and the ErrRecordNotFound skip wing (ghost.function); this file fills in:
//  1. :201-203 nil/zero-value service guard (backfill is best-effort derived from the list path,
//     a zero-value receiver skips silently instead of panicking);
//  2. :205-207 version history ListByFunctionPaged error wrapping wing;
//  3. :215-217 contract lookup non-NotFound error wrapping wing (missing-table injection: with the
//     version table intact and empty, total=0 passes; with function_contracts missing, First errors
//     instead of returning ErrRecordNotFound, stopping exactly on the target branch);
//  4. :219-221 snapshot Marshal failure wrapping wing — a shape the validation layer cannot produce
//     via direct DB writes: db.Create bypasses UpsertContract and stuffs invalid JSON straight into
//     input_schema (dbtype.JSON.Value passes it through as-is; sqlite columns do not validate), while
//     normalizeJSONSchema (contract_projection.go:36) passes through text that does not start with a
//     quote, and json.Marshal fails at the compact stage on a struct holding an invalid RawMessage —
//     existing bad rows neither crash nor get swallowed; the error carries the function name.
//
// Injection approach (an existing repo technique): this package's setupTestDB gives every test case
// its own independent `:memory:` database, so DropTable missing-table injection (same technique as
// contract_coverage_v9_test.go:521) is naturally isolated per case; the scope still uses the unique "g-r53" value (isolation hygiene required by the dispatch).

func TestBackfillInitialContractVersion_NilServiceGuard(t *testing.T) {
	var s *ContractService
	created, err := s.BackfillInitialContractVersion(context.Background(), "g-r53", "dev", "player.ban")
	require.NoError(t, err)
	require.False(t, created)
}

func TestBackfillInitialContractVersion_ListErrorWing(t *testing.T) {
	db := setupTestDB(t)
	require.NoError(t, db.Migrator().DropTable(&model.FunctionContractVersion{}))
	s := NewContractService(db)

	created, err := s.BackfillInitialContractVersion(context.Background(), "g-r53", "dev", "player.ban")
	require.ErrorContains(t, err, "list contract versions player.ban")
	require.False(t, created)
}

func TestBackfillInitialContractVersion_FindErrorWing(t *testing.T) {
	// Version table intact and empty (total=0 passes) -> contract table missing -> First errors,
	// diverging from the ErrRecordNotFound skip wing (the existing ghost case) at this branch.
	db := setupTestDB(t)
	require.NoError(t, db.Migrator().DropTable(&model.FunctionContract{}))
	s := NewContractService(db)

	created, err := s.BackfillInitialContractVersion(context.Background(), "g-r53", "dev", "player.ban")
	require.ErrorContains(t, err, "find function contract player.ban")
	require.False(t, created)
}

func TestBackfillInitialContractVersion_MarshalErrorWing(t *testing.T) {
	db := setupTestDB(t)
	require.NoError(t, db.Create(&model.FunctionContract{
		GameID:      "g-r53",
		Env:         "dev",
		FunctionID:  "player.ban",
		Version:     "1.0.0",
		Enabled:     true,
		InputSchema: model.JSON(`{not-json`),
	}).Error)
	s := NewContractService(db)

	created, err := s.BackfillInitialContractVersion(context.Background(), "g-r53", "dev", "player.ban")
	require.ErrorContains(t, err, "marshal contract snapshot player.ban")
	require.False(t, created)
}
