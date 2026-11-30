package openapi

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/cuihairu/croupier/internal/api/component"
	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/model"
	dashboardservice "github.com/cuihairu/croupier/internal/service"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// T5/D4 acceptance: after a single upload request completes the full pipeline
// (contract → component template → page proposal), each response summary count matches
// the actual database output and parsing diagnostics are passed through.
// Not parallel: the injected template regenerator is a process-wide singleton (same
// shape as the routes.go wiring), and parallel cases' contract writes would land in this
// case's database via the global hook (parallel cases only run alongside other parallel
// cases; they start after the sequential case resets it to nil).
// File-backed sqlite: see the setupOpenAPITestServiceWithDSN comment.
func TestService_CreateSourcePipelineSummaryMatchesActualOutput(t *testing.T) {
	service, _, _ := setupOpenAPITestServiceWithDSN(t, filepath.Join(t.TempDir(), "pipeline.db"),
		"openapi_sources:read", "openapi_sources:write")
	db := service.svcCtx.DB

	componentHandler := component.NewHandler(
		model.NewComponentTemplateModel(db),
		model.NewFunctionContractModel(db))
	dashboardservice.SetContractTemplateRegenerator(func(ctx context.Context, gameID, env string) error {
		contracts, err := model.NewFunctionContractModel(db).ListByScope(ctx, gameID, env)
		if err != nil {
			return err
		}
		return componentHandler.RegenerateFromContracts(ctx, contracts)
	})
	t.Cleanup(func() { dashboardservice.SetContractTemplateRegenerator(nil) })

	resp, err := service.CreateSource(openAPITestContext(), &OpenAPISourceCreateRequest{
		Name: "Unbound API",
		Spec: rawSpec(t, unboundSpecFixture()),
	})
	require.NoError(t, err)
	require.NotNil(t, resp.Summary)

	assert.Equal(t, 3, resp.Summary.Operations)
	assert.Equal(t, 3, resp.Summary.ContractsCreated)

	// The template count matches the total number of built-in templates in the database
	// (all created on the first upload).
	_, templateTotal, err := model.NewComponentTemplateModel(db).List(context.Background(),
		model.ComponentTemplateListOptions{
			PaginationOptions: model.PaginationOptions{Page: 1, PageSize: 100},
			BuiltinOnly:       true,
		})
	require.NoError(t, err)
	require.Greater(t, templateTotal, int64(0), "首传应产出内置组件模板")
	assert.Equal(t, int(templateTotal), resp.Summary.TemplatesUpdated)

	// The proposal count matches the total proposals in the scope (all created on the first upload).
	proposals, err := model.NewPageProposalModel(db).ListByScope(openAPITestContext(), "demo-game", "development")
	require.NoError(t, err)
	require.NotEmpty(t, proposals, "首传应产出页面提案")
	assert.Equal(t, len(proposals), resp.Summary.ProposalsCreated)

	// Diagnostics passed through: REST capability inference produces an info-level diagnostic.
	require.NotEmpty(t, resp.Summary.Diagnostics)
	assert.Contains(t, diagnosticCodes(resp.Summary.Diagnostics), "rest_capability_inferred")

	// Re-upload idempotency: no new contracts/proposals, template content unchanged (digest identical).
	updated, err := service.UpdateSource(openAPITestContext(), &OpenAPISourceUpdateRequest{
		SourceID: resp.Source.SourceID,
		Spec:     rawSpec(t, unboundSpecFixture()),
	})
	require.NoError(t, err)
	require.NotNil(t, updated.Summary)
	assert.Equal(t, 3, updated.Summary.Operations)
	assert.Equal(t, 0, updated.Summary.ContractsCreated, "重传无新建契约")
	assert.Equal(t, 0, updated.Summary.TemplatesUpdated, "重传模板内容不变（digest 一致）")
	assert.Equal(t, 0, updated.Summary.ProposalsCreated, "重传无新提案")
}

// T5 acceptance (environment without a regenerator injected): the summary struct is
// carried stably and re-upload counts drop to zero; the GetSource response carries no
// summary (wire compatibility, summary only on create/update responses).
func TestService_UpdateSourcePipelineSummaryIdempotent(t *testing.T) {
	t.Parallel()

	service := setupOpenAPITestService(t)
	created, err := service.CreateSource(openAPITestContext(), &OpenAPISourceCreateRequest{
		Name: "Unbound API",
		Spec: rawSpec(t, unboundSpecFixture()),
	})
	require.NoError(t, err)
	require.NotNil(t, created.Summary)
	assert.Equal(t, 3, created.Summary.Operations)
	assert.Equal(t, 3, created.Summary.ContractsCreated)
	assert.Greater(t, created.Summary.ProposalsCreated, 0)
	require.NotEmpty(t, created.Summary.Diagnostics)

	updated, err := service.UpdateSource(openAPITestContext(), &OpenAPISourceUpdateRequest{
		SourceID: created.Source.SourceID,
		Spec:     rawSpec(t, unboundSpecFixture()),
	})
	require.NoError(t, err)
	require.NotNil(t, updated.Summary)
	assert.Equal(t, 3, updated.Summary.Operations)
	assert.Equal(t, 0, updated.Summary.ContractsCreated, "重传无新建契约")
	assert.Equal(t, 0, updated.Summary.ProposalsCreated, "重传无新提案")
	assert.Equal(t, 0, updated.Summary.TemplatesUpdated, "重传模板内容不变（digest 一致）")
	assert.NotEmpty(t, updated.Summary.Diagnostics, "诊断每次透传")

	got, err := service.GetSource(openAPITestContext(), &OpenAPISourceGetRequest{SourceID: created.Source.SourceID})
	require.NoError(t, err)
	assert.Nil(t, got.Summary, "GetSource 不携带管线摘要")
}

func diagnosticCodes(diags []spec.Diagnostic) []string {
	codes := make([]string, 0, len(diags))
	for _, diag := range diags {
		codes = append(codes, diag.Code)
	}
	return codes
}

// M6 large-document guard: finishUploadPipeline appends a warn-level
// large_document_pipeline diagnostic for documents exceeding the threshold
// (openapi.pipelineOperationGuard; 0=default 500, negative=disabled) — it suggests
// splitting/batching but does not block. Operations count is injected directly via the
// tracker — no real large-document fixture needed. No template regenerator injected,
// so the case can run in parallel.
func TestFinishUploadPipeline_LargeDocumentGuard(t *testing.T) {
	newTracker := func(operations int) *uploadPipelineTracker {
		return &uploadPipelineTracker{
			operations:      operations,
			templatesBefore: map[string]string{},
			proposalsBefore: map[string]struct{}{},
		}
	}
	findGuard := func(diags []spec.Diagnostic) *spec.Diagnostic {
		for i := range diags {
			if diags[i].Code == "large_document_pipeline" {
				return &diags[i]
			}
		}
		return nil
	}

	t.Run("over default threshold appends warning", func(t *testing.T) {
		t.Parallel()
		service := setupOpenAPITestService(t) // zero-value Config → default threshold 500
		summary, err := service.finishUploadPipeline(openAPITestContext(), "demo-game", "development", "src-guard", newTracker(501), nil)
		require.NoError(t, err)
		guard := findGuard(summary.Diagnostics)
		require.NotNil(t, guard, "超默认阈值应有大文档护栏诊断")
		assert.Equal(t, spec.SeverityWarning, guard.Severity)
		assert.Contains(t, guard.Message, "501")
	})

	t.Run("at default threshold omits warning", func(t *testing.T) {
		t.Parallel()
		service := setupOpenAPITestService(t)
		summary, err := service.finishUploadPipeline(openAPITestContext(), "demo-game", "development", "src-guard", newTracker(500), nil)
		require.NoError(t, err)
		assert.Nil(t, findGuard(summary.Diagnostics), "恰好到达阈值不触发（严格大于）")
	})

	t.Run("negative config disables guard even over default", func(t *testing.T) {
		t.Parallel()
		service := setupOpenAPITestService(t)
		service.svcCtx.Config.OpenAPI.PipelineOperationGuard = -1
		summary, err := service.finishUploadPipeline(openAPITestContext(), "demo-game", "development", "src-guard", newTracker(501), nil)
		require.NoError(t, err)
		assert.Nil(t, findGuard(summary.Diagnostics), "负数禁用：超默认阈值也不提示")
	})

	t.Run("injected small threshold warns", func(t *testing.T) {
		t.Parallel()
		service := setupOpenAPITestService(t)
		service.svcCtx.Config.OpenAPI.PipelineOperationGuard = 2
		summary, err := service.finishUploadPipeline(openAPITestContext(), "demo-game", "development", "src-guard", newTracker(3), nil)
		require.NoError(t, err)
		require.NotNil(t, findGuard(summary.Diagnostics), "注入小阈值：3 operations 即触发")
	})
}
