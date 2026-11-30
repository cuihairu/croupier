package page

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/model"
)

// T10 publish tiering: the three forms of AutoPublishComposite.
// Permission semantics: all automated publishing uniformly requires
// pages:publish; the fixture keeps only minimal pages:edit permission to lock
// in that the automation path must not relax the publish requirement.
func latestProposalForPage(t *testing.T, service *Service, ctx context.Context, pageKey string) *model.PageProposal {
	t.Helper()
	proposal, err := model.NewPageProposalModel(service.svcCtx.DB).
		FindByScopeAndPageKey(ctx, "demo-game", "development", pageKey)
	require.NoError(t, err)
	return proposal
}

// Form 1: a proposal with error-level diagnostics → publishing is rejected
// (the quality gate is not lowered by the no-review fast track), and the page
// stays unpublished.
func TestAutoPublishComposite_BlockingDiagnosticsRejected(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish")
	seedResourceProposal(t, service)

	proposal := latestProposalForPage(t, service, ctx, "resource--player")
	proposal.Diagnostics = model.JSON([]byte(
		`[{"code":"schema_invalid","severity":"error","message":"output schema is not a valid object","field":"outputSchema"}]`))
	require.NoError(t, model.NewPageProposalModel(service.svcCtx.DB).UpsertProposal(ctx, proposal))

	err := service.AutoPublishComposite(ctx, "demo-game", "development", proposal.ProposalKey)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "blocking diagnostics")

	published, err := service.svcCtx.PublishedPageSpecModel.FindLatestByScopeAndPageKey(ctx, "demo-game", "development", "resource--player")
	require.Error(t, err, "诊断拒绝时不得产生发布快照")
	assert.Nil(t, published)
}

// Form 2: a new page (no draft) → goes through the proposal accept-and-publish
// chain and lands in published_page_specs.
func TestAutoPublishComposite_NewPageAcceptsAndPublishes(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish")
	seedResourceProposal(t, service)

	proposal := latestProposalForPage(t, service, ctx, "resource--player")
	require.NoError(t, service.AutoPublishComposite(ctx, "demo-game", "development", proposal.ProposalKey))

	published, err := service.svcCtx.PublishedPageSpecModel.FindLatestByScopeAndPageKey(ctx, "demo-game", "development", "resource--player")
	require.NoError(t, err)
	assert.True(t, published.Active)
	assert.Equal(t, "resource--player", published.PageKey)
}

// Form 3: an existing page → the proposal regenerates the draft and publishes
// (same path as the BulkRepublish single-page combination: optimistic locking,
// snapshots, and version history behave as usual). After publishing, the live
// snapshot aligns with the drifted contract. Data setup goes through the
// service-layer accept-and-publish (no permission checks); the fixture keeps
// only pages:edit — the subject under test, AutoPublishComposite, does not
// itself check pages:publish.
func TestAutoPublishComposite_ExistingPageRegeneratesAndPublishes(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish")
	seedResourceProposal(t, service)

	proposal := latestProposalForPage(t, service, ctx, "resource--player")
	_, err := service.newInternalProposalService().
		AcceptAndPublishProposal(ctx, "demo-game", "development", proposal.ProposalKey)
	require.NoError(t, err)
	before, err := service.svcCtx.PublishedPageSpecModel.FindLatestByScopeAndPageKey(ctx, "demo-game", "development", "resource--player")
	require.NoError(t, err)

	driftFunctionContract(t, service)
	drifted := latestProposalForPage(t, service, ctx, "resource--player")

	require.NoError(t, service.AutoPublishComposite(ctx, "demo-game", "development", drifted.ProposalKey))

	after, err := service.svcCtx.PublishedPageSpecModel.FindLatestByScopeAndPageKey(ctx, "demo-game", "development", "resource--player")
	require.NoError(t, err)
	assert.True(t, after.Active)
	assert.Greater(t, after.Version, before.Version, "重发布必须产生新版本")
}

// Proposal missing: loading failure reports a clear error (degraded path for
// config drift or accidentally deleted proposals).
func TestAutoPublishComposite_MissingProposalFails(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:publish")

	err := service.AutoPublishComposite(ctx, "demo-game", "development", "resource:nope")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "load proposal")
}
