package page

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/model"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// SUI-032 acceptance: named presentation variants (SUI-031 protocol) are written
// into existing tables with drafts and published snapshots (the SpecJSON blob of
// page_specs / published_page_specs); draft readback, old-version snapshot readback,
// and data after a "server restart re-query" all agree. Zero schema changes:
// variants live inside the form node and are persisted with the SpecJSON blob via
// the existing typed serialization chain; pre-publish validation, editor, and
// render parsing land in SUI-033/034/035 respectively.

func banFormWithVariants() *spec.FormPresentationSpec {
	form := spec.DefaultFormPresentation(spec.JSONSchema(`{
		"type":"object",
		"properties":{"playerId":{"type":"string"},"reason":{"type":"string"},"keyword":{"type":"string"}},
		"required":["playerId","reason"]
	}`))
	form.Variants = []spec.FormVariantSpec{
		{
			Key:   "standard",
			Title: spec.LocalizedText{"zh-CN": "标准", "en-US": "Standard"},
			Fields: []spec.FormVariantFieldSpec{
				{Key: "playerId", Width: 12},
			},
		},
		{
			Key:    "compact",
			Title:  spec.LocalizedText{"zh-CN": "紧凑", "en-US": "Compact"},
			Layout: spec.FormLayoutGrid,
			Fields: []spec.FormVariantFieldSpec{
				{Key: "playerId", Width: 6},
				{Key: "reason", Widget: spec.FormWidgetTextArea, Width: 6},
			},
			SubmitButton: &spec.FormButtonSpec{Text: spec.LocalizedText{"zh-CN": "封禁"}, Type: "primary"},
		},
	}
	form.DefaultVariant = "compact"
	return form
}

func saveBanDraftRevision(t *testing.T, service *Service, ctx context.Context, revision int, form *spec.FormPresentationSpec) int {
	t.Helper()
	req := &PageSaveRequest{
		PageKey:       "player.ban",
		DraftRevision: &revision,
		Type:          spec.PageTypeOperation,
		ResourceKey:   "player",
		Title:         map[string]string{"zh-CN": "封禁玩家", "en-US": "Ban Player"},
		Category:      spec.PageCategorySpec{Key: "player"},
		Operation: &spec.OperationPageSpec{
			Form: form,
			ResultView: &spec.ResultViewSpec{
				SuccessMessage: spec.LocalizedText{"zh-CN": "操作成功"},
				ErrorMessage:   spec.LocalizedText{"zh-CN": "操作失败"},
			},
		},
		Bindings: testPageBindings(),
	}
	resp, err := service.SaveDraft(ctx, req)
	require.NoError(t, err)
	return resp.DraftRevision
}

func parsePageSpecJSON(t *testing.T, raw string) spec.PageSpec {
	t.Helper()
	var pageSpec spec.PageSpec
	require.NoError(t, json.Unmarshal([]byte(raw), &pageSpec))
	return pageSpec
}

func TestFormVariantsDraftAndSnapshotRoundtrip(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:read", "pages:publish")
	gameID, env := "demo-game", "development"

	// SUI-033 contract freshness: at publish time variant field keys are re-parsed
	// against the current input schema of player.action -- align the test contract to
	// the form fixture's field set (playerId/reason/keyword) so the only difference
	// in this test comes from the storage chain.
	rebuildFunctionContract(t, service.svcCtx.DB, ctx, "player.action", reg.FunctionMeta{
		Enabled:      true,
		Version:      "1.0.0",
		Risk:         "safe",
		Permission:   "player:action",
		Resource:     "player",
		Operation:    "action",
		InputSchema:  `{"type":"object","properties":{"playerId":{"type":"string"},"reason":{"type":"string"},"keyword":{"type":"string"}}}`,
		OutputSchema: `{"type":"object","properties":{"success":{"type":"boolean"}}}`,
	})

	// v1: legacy form with no variants (pages published before SUI-031 keep their original presentation); publish first to leave a snapshot.
	legacyForm := spec.DefaultFormPresentation(spec.JSONSchema(`{
		"type":"object",
		"properties":{"playerId":{"type":"string"},"reason":{"type":"string"},"keyword":{"type":"string"}},
		"required":["playerId","reason"]
	}`))
	rev1 := saveBanDraftRevision(t, service, ctx, 0, legacyForm)
	_, err := service.Publish(ctx, &PagePublishRequest{PageKey: "player.ban", DraftRevision: &rev1})
	require.NoError(t, err)

	// v2: the same form with named variants plus a default.
	rev2 := saveBanDraftRevision(t, service, ctx, rev1, banFormWithVariants())
	require.Greater(t, rev2, rev1)

	// Draft readback: variants and the default key are unchanged.
	draft, err := service.GetDraft(ctx, &PageDraftRequest{PageKey: "player.ban"})
	require.NoError(t, err)
	require.NotNil(t, draft.Operation)
	require.NotNil(t, draft.Operation.Form)
	require.Len(t, draft.Operation.Form.Variants, 2)
	assert.Equal(t, "compact", draft.Operation.Form.DefaultVariant)
	assert.Equal(t, "standard", draft.Operation.Form.Variants[0].Key)
	assert.Equal(t, spec.FormLayoutGrid, draft.Operation.Form.Variants[1].Layout)
	assert.Equal(t, spec.FormWidgetTextArea, draft.Operation.Form.Variants[1].Fields[1].Widget)
	require.NotNil(t, draft.Operation.Form.Variants[1].SubmitButton)
	assert.Equal(t, spec.LocalizedText{"zh-CN": "封禁"}, draft.Operation.Form.Variants[1].SubmitButton.Text)

	// Publish v2 (DeactivatePage sets the v1 snapshot to active=false, keeping the row).
	_, err = service.Publish(ctx, &PagePublishRequest{PageKey: "player.ban", DraftRevision: &rev2})
	require.NoError(t, err)

	// Published snapshot readback (existing table published_page_specs, no new tables).
	publishedModel := model.NewPublishedPageSpecModel(service.svcCtx.DB)
	v2row, err := publishedModel.FindByScopePageKeyAndVersion(ctx, gameID, env, "player.ban", rev2)
	require.NoError(t, err)
	v2spec := parsePageSpecJSON(t, v2row.SpecJSON)
	require.NotNil(t, v2spec.Operation)
	require.NotNil(t, v2spec.Operation.Form)
	assert.Equal(t, draft.Operation.Form.Variants, v2spec.Operation.Form.Variants)
	assert.Equal(t, "compact", v2spec.Operation.Form.DefaultVariant)

	// Old version (v1) snapshot readback: no variants/defaultVariant keys, byte-stable.
	v1row, err := publishedModel.FindByScopePageKeyAndVersion(ctx, gameID, env, "player.ban", rev1)
	require.NoError(t, err)
	v1spec := parsePageSpecJSON(t, v1row.SpecJSON)
	require.NotNil(t, v1spec.Operation)
	require.NotNil(t, v1spec.Operation.Form)
	assert.Empty(t, v1spec.Operation.Form.Variants)
	assert.Empty(t, v1spec.Operation.Form.DefaultVariant)
	assert.NotContains(t, v1row.SpecJSON, `"variants"`)
	assert.NotContains(t, v1row.SpecJSON, `"defaultVariant"`)

	// Server restart simulation: a fresh model instance (models are stateless; state
	// lives in the DB) deserializes the draft row again and matches the published
	// snapshot content.
	freshPageModel := model.NewPageSpecModel(service.svcCtx.DB)
	freshDraft, err := freshPageModel.FindByScopeAndPageKey(ctx, gameID, env, "player.ban")
	require.NoError(t, err)
	restartSpec := parsePageSpecJSON(t, freshDraft.SpecJSON)
	require.NotNil(t, restartSpec.Operation)
	require.NotNil(t, restartSpec.Operation.Form)
	assert.Equal(t, v2spec.Operation.Form.Variants, restartSpec.Operation.Form.Variants)
	assert.Equal(t, v2spec.Operation.Form.DefaultVariant, restartSpec.Operation.Form.DefaultVariant)
}
