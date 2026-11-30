package page

import (
	"context"
	"testing"

	reg "github.com/cuihairu/croupier/internal/platform/registry"
	contractsvc "github.com/cuihairu/croupier/internal/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// driftFunctionContract rewrites the player.query contract after the page
// is published (both version and schema change), pushing the published
// page's binding evaluation into stale. The schema uses a real pagination
// contract shape (page+page_size both present, plus a new keyword filter) —
// a contract carrying only page without page_size would hit a generator
// pre-store boundary (pagination selector points at /current but
// pagination is not enabled, so the page cannot be published), which is
// unrelated to this feature.
func driftFunctionContract(t *testing.T, service *Service) {
	t.Helper()
	db := service.svcCtx.DB
	ctx := context.Background()
	rebuildFunctionContract(t, db, ctx, "player.query", reg.FunctionMeta{
		Enabled:      true,
		Version:      "2.0.0",
		Risk:         "safe",
		Permission:   "player:query",
		Resource:     "player",
		Operation:    "list",
		Capability:   "collection_query",
		InputSchema:  `{"type":"object","properties":{"page":{"type":"integer"},"page_size":{"type":"integer"},"keyword":{"type":"string"}}}`,
		OutputSchema: `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"createdAt":{"type":"string"},"keyword":{"type":"string"}}}},"total":{"type":"number"}}}`,
	})
	require.NoError(t, contractsvc.NewContractService(db).RebuildResourceCapability(ctx, "demo-game", "development", "player"))
	require.NoError(t, contractsvc.NewContractService(db).RebuildProposalsForResource(ctx, "demo-game", "development", "player"))
}

// F: republish in one shot on contract change — auto-discover stale
// published pages, regenerate + publish each; after republish the queue
// drains (idempotent, a second run finds no targets).
func TestBulkRepublish_RepublishesStalePublishedPages(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:publish")
	seedResourceProposal(t, service)

	pub, err := service.BulkPublish(ctx, &PageBulkRequest{})
	require.NoError(t, err)
	require.NotEmpty(t, pub.Published)

	// Not drifted: no stale published pages, no targets
	resp, err := service.BulkRepublish(ctx, &PageBulkRepublishRequest{})
	require.NoError(t, err)
	assert.Equal(t, 0, resp.Total)

	driftFunctionContract(t, service)

	resp, err = service.BulkRepublish(ctx, &PageBulkRepublishRequest{})
	require.NoError(t, err)
	assert.Equal(t, 1, resp.Total)
	assert.Contains(t, resp.Published, "resource--player")
	assert.Empty(t, resp.Failed)

	// Aligned to the latest contract: a second run finds no stale targets
	resp2, err := service.BulkRepublish(ctx, &PageBulkRepublishRequest{})
	require.NoError(t, err)
	assert.Equal(t, 0, resp2.Total)
	assert.Empty(t, resp2.Published)
}

// F: explicit pageKeys processes only the named pages; a missing page goes
// into failed without aborting the rest.
func TestBulkRepublish_ExplicitKeys_ReportFailures(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:publish")
	seedResourceProposal(t, service)

	pub, err := service.BulkPublish(ctx, &PageBulkRequest{})
	require.NoError(t, err)
	require.NotEmpty(t, pub.Published)

	driftFunctionContract(t, service)

	resp, err := service.BulkRepublish(ctx, &PageBulkRepublishRequest{PageKeys: []string{"resource:missing", " ", "resource--player"}})
	require.NoError(t, err)
	// Blank keys are filtered out and not counted
	assert.Equal(t, 2, resp.Total)
	assert.Contains(t, resp.Published, "resource--player")
	require.Len(t, resp.Failed, 1)
	assert.Equal(t, "resource:missing", resp.Failed[0]["pageKey"])
}

// F: bulk republish requires the pages:publish permission.
func TestBulkRepublish_RequiresPublishPermission(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit")
	_, err := service.BulkRepublish(ctx, &PageBulkRepublishRequest{})
	require.Error(t, err)
}
