package service

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/model"
)

// previewSections is the shared input for the composite preview cases: a
// details + table pair, where the table depends on the details section via
// page_state linkage (same shape as the production proposal cases).
func previewSections() []CompositeSectionRequest {
	return []CompositeSectionRequest{
		{FunctionID: "player.get", View: "fields", Title: "玩家信息"},
		{FunctionID: "order.list", View: "table", Title: "订单", RefreshOn: []string{"player.get"}},
	}
}

// TestBuildCompositePageSpec_NoWrite: the preview generation chain is
// read-only - it produces no proposal rows and no proposal version snapshots,
// fully isolated from the write side effects of the save -> publish path.
func TestBuildCompositePageSpec_NoWrite(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := context.Background()
	svc := NewContractService(db)
	seedCompositeV9(t, svc, ctx)

	require.NoError(t, db.AutoMigrate(&model.PageProposal{}, &model.PageProposalVersion{}))

	count := func(table string) int64 {
		var n int64
		require.NoError(t, db.Table(table).Count(&n).Error)
		return n
	}
	proposalsBefore, versionsBefore := count("page_proposals"), count("page_proposal_versions")

	generated, contracts, err := svc.BuildCompositePageSpec(ctx, "g9", "e9", "preview--no-write", previewSections(), nil)
	require.NoError(t, err)
	require.Len(t, contracts, 2, "预览路径返回参与生成的契约，供持久化段复用")

	assert.Equal(t, spec.PageTypeComposite, generated.Type)
	require.NotNil(t, generated.Composite, "预览产物必须是可渲染的 composite 区块集")
	require.Len(t, generated.Composite.Sections, 2)
	assert.NotEmpty(t, generated.PageSpec.Bindings, "预览产物必须带绑定分配，客户端无法自行拼装")
	assert.NotEmpty(t, generated.Quality)

	assert.Equal(t, proposalsBefore, count("page_proposals"), "预览不得写入提案")
	assert.Equal(t, versionsBefore, count("page_proposal_versions"), "预览不得写入提案版本快照")
}

// TestBuildCompositePageSpec_SameAsPersistedProposal: the preview output is
// field-by-field identical to the saved proposal's PageSpec - the spec the
// editor preview consumes and the published page come from the same generation
// chain, with no drift of "preview one structure, publish another".
func TestBuildCompositePageSpec_SameAsPersistedProposal(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := context.Background()
	svc := NewContractService(db)
	seedCompositeV9(t, svc, ctx)

	const pageKey = "preview--equivalence"
	generated, _, err := svc.BuildCompositePageSpec(ctx, "g9", "e9", pageKey, previewSections(), nil)
	require.NoError(t, err)

	proposal, err := svc.CreateCompositeProposal(ctx, "g9", "e9", pageKey, previewSections(), nil)
	require.NoError(t, err)
	require.NotNil(t, proposal)

	require.JSONEq(t, string(mustJSON(t, generated.PageSpec)), string(proposal.PageSpec))
	assert.Equal(t, generated.Quality, spec.GeneratedPageQuality(proposal.Quality))
	assert.Len(t, generated.Diagnostics, 0)
}

// TestBuildCompositePageSpec_Errors: the preview path inherits every input
// validation of the generation chain instead of a looser set of rules; each
// validation failure carries details that point at the offending input item.
func TestBuildCompositePageSpec_Errors(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := context.Background()
	svc := NewContractService(db)
	seedCompositeV9(t, svc, ctx)

	_, _, err := svc.BuildCompositePageSpec(ctx, "g9", "e9", "  ", previewSections(), nil)
	require.ErrorContains(t, err, "pageKey is required")
	assert.Contains(t, requireValidationErrorDetails(t, err), "pageKey")

	_, _, err = svc.BuildCompositePageSpec(ctx, "g9", "e9", "preview--missing-fn", []CompositeSectionRequest{
		{FunctionID: "player.get"}, {FunctionID: "no.such.fn"},
	}, nil)
	require.ErrorContains(t, err, "contract not found")
	assert.Contains(t, requireValidationErrorDetails(t, err)["sections[1].functionId"], "no.such.fn")

	_, _, err = svc.BuildCompositePageSpec(ctx, "g9", "e9", "preview--dup-key", []CompositeSectionRequest{
		{Key: "same", FunctionID: "player.get"}, {Key: "same", FunctionID: "order.list"},
	}, nil)
	require.ErrorContains(t, err, "duplicate section key")
	assert.Contains(t, requireValidationErrorDetails(t, err)["sections[1].key"], `key "same"`)

	_, _, err = svc.BuildCompositePageSpec(ctx, "g9", "e9", "preview--static", []CompositeSectionRequest{
		{Static: true, Key: "s"}, // missing form.jsonSchema
	}, nil)
	require.ErrorContains(t, err, "requires form.jsonSchema")
	assert.Contains(t, requireValidationErrorDetails(t, err)["sections[0].form.jsonSchema"], "form.jsonSchema")

	// An all-static section set has no contract to generate from: the reason lands
	// on sections rather than a fabricated field path
	_, _, err = svc.BuildCompositePageSpec(ctx, "g9", "e9", "preview--static-only", []CompositeSectionRequest{
		{Static: true, Key: "s", Form: &spec.FormPresentationSpec{JSONSchema: spec.JSONSchema(
			`{"type":"object","properties":{"text":{"type":"string"}}}`)}},
	}, nil)
	require.ErrorContains(t, err, "cannot be generated")
	assert.Contains(t, requireValidationErrorDetails(t, err)["sections"], "no functional section")
}

// requireValidationErrorDetails asserts the generation chain input validation
// error is a structured 400 (Code=400 + StableCode=validation_failed + non-empty
// details) and returns the details for reuse in field-path-level assertions.
func requireValidationErrorDetails(t *testing.T, err error) map[string]any {
	t.Helper()
	var codeErr *errorx.CodeError
	require.ErrorAs(t, err, &codeErr)
	require.Equal(t, http.StatusBadRequest, codeErr.Code)
	require.Equal(t, "validation_failed", codeErr.ErrorCode())
	require.NotEmpty(t, codeErr.Details)
	return codeErr.Details
}

// TestBuildCompositePageSpec_StaticAndTemplateSnapshot: the preview path and the
// proposal path share static section interleaving and template snapshot
// pass-through - constant forms bypass the generator and the template snapshot
// only marks provenance; both keep the same position and content in the preview
// output.
func TestBuildCompositePageSpec_StaticAndTemplateSnapshot(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := context.Background()
	svc := NewContractService(db)
	seedCompositeV9(t, svc, ctx)

	sections := []CompositeSectionRequest{
		{Static: true, Key: "filter", Form: &spec.FormPresentationSpec{JSONSchema: spec.JSONSchema(
			`{"type":"object","properties":{"keyword":{"type":"string"}}}`)}},
		{Key: "orders", FunctionID: "order.list", View: "table", Title: "订单"},
	}
	templates := []spec.ComponentTemplateUsage{{Key: "tpl--table", Digest: "d1"}}

	generated, _, err := svc.BuildCompositePageSpec(ctx, "g9", "e9", "preview--static", sections, templates)
	require.NoError(t, err)
	require.Len(t, generated.Composite.Sections, 2)
	assert.Equal(t, "filter", generated.Composite.Sections[0].Key, "static 区块保持输入流原位置")
	assert.True(t, generated.Composite.Sections[0].Static)
	assert.Equal(t, "orders", generated.Composite.Sections[1].Key)
	require.Len(t, generated.ComponentTemplates, 1)
	assert.Equal(t, "tpl--table", generated.ComponentTemplates[0].Key)
}

func mustJSON(t *testing.T, v interface{}) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return b
}
