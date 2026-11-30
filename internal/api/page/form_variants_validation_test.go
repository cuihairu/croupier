package page

import (
	"context"
	"strings"
	"testing"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	reg "github.com/cuihairu/croupier/internal/platform/registry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// SUI-033 acceptance: validate variants against the current contract before publishing —
//  1. Once a contract field referenced by a variant is deleted or renamed, publish
//     and versioned rollback preflight must identify the affected variant with
//     form_variant_contract_stale (the draft schema is frozen in its old shape,
//     so drift can only be detected by comparing against the current contract);
//  2. The save/preview path (publish=false) does not check contract freshness —
//     drafts may lag, and regeneration is the canonical way to sync variants
//     (the stale-draft model boundary).
//
// Variant key conflicts, unresolvable defaultVariant and illegal override keys are
// covered by unit tests in the spec package (form_validation_variants_test.go);
// this file exercises the full service path (SaveDraft → Publish → rollback preflight).

const banContractSchemaWithKeyword = `{"type":"object","properties":{"playerId":{"type":"string"},"reason":{"type":"string"},"keyword":{"type":"string"}},"required":["playerId","reason"]}`

const banContractSchemaWithoutKeyword = `{"type":"object","properties":{"playerId":{"type":"string"},"reason":{"type":"string"}},"required":["playerId","reason"]}`

// The compact variant in staleVariantBanForm references keyword — once the contract
// removes that field, the variant becomes stale (affected variant name = compact).
func staleVariantBanForm() *spec.FormPresentationSpec {
	form := spec.DefaultFormPresentation(spec.JSONSchema(banContractSchemaWithKeyword))
	form.Fields = []spec.FormFieldSpec{
		{Key: "playerId", Widget: spec.FormWidgetInput},
		{Key: "reason", Widget: spec.FormWidgetTextArea},
	}
	form.Variants = []spec.FormVariantSpec{
		{Key: "standard", Title: spec.LocalizedText{"zh-CN": "标准"}},
		{
			Key:    "compact",
			Title:  spec.LocalizedText{"zh-CN": "紧凑"},
			Layout: spec.FormLayoutGrid,
			Fields: []spec.FormVariantFieldSpec{
				{Key: "playerId", Width: 6},
				{Key: "reason", Widget: spec.FormWidgetTextArea, Width: 6},
				{Key: "keyword", Widget: spec.FormWidgetInput, Width: 12},
			},
		},
	}
	form.DefaultVariant = "compact"
	return form
}

// The selectors in staleVariantBanBindings cover all contract required fields
// (playerId/reason, present before and after the rename), so the only difference
// when publish/rollback preflight fails is variant contract freshness, not selectors.
func staleVariantBanBindings() []spec.PageFunctionBinding {
	return []spec.PageFunctionBinding{
		{
			ID:         "player.action",
			FunctionID: "player.action",
			Usage:      spec.BindingUsageAction,
			Selectors: &spec.BindingSelectors{
				Input: spec.SelectorAST{Assignments: []spec.InputAssignment{
					{
						Target: "/playerId",
						Source: spec.ValueSource{Kind: spec.SourceForm, Path: "/playerId"},
					},
					{
						Target: "/reason",
						Source: spec.ValueSource{Kind: spec.SourceForm, Path: "/reason"},
					},
				}},
			},
			Execution: spec.PageBindingExecution{Mode: spec.PageExecutionModeSync},
		},
	}
}

func rebuildBanContract(t *testing.T, service *Service, ctx context.Context, version string, inputSchema string) {
	t.Helper()
	rebuildFunctionContract(t, service.svcCtx.DB, ctx, "player.action", reg.FunctionMeta{
		Enabled:      true,
		Version:      version,
		Risk:         "safe",
		Permission:   "player:action",
		Resource:     "player",
		Operation:    "action",
		InputSchema:  inputSchema,
		OutputSchema: `{"type":"object","properties":{"success":{"type":"boolean"}}}`,
	})
}

func saveStaleVariantDraft(t *testing.T, service *Service, ctx context.Context, revision int) int {
	t.Helper()
	req := &PageSaveRequest{
		PageKey:       "player.ban",
		DraftRevision: &revision,
		Type:          spec.PageTypeOperation,
		ResourceKey:   "player",
		Title:         map[string]string{"zh-CN": "封禁玩家", "en-US": "Ban Player"},
		Category:      spec.PageCategorySpec{Key: "player"},
		Operation: &spec.OperationPageSpec{
			Form: staleVariantBanForm(),
			ResultView: &spec.ResultViewSpec{
				SuccessMessage: spec.LocalizedText{"zh-CN": "操作成功"},
				ErrorMessage:   spec.LocalizedText{"zh-CN": "操作失败"},
			},
		},
		Bindings: staleVariantBanBindings(),
	}
	resp, err := service.SaveDraft(ctx, req)
	require.NoError(t, err)
	return resp.DraftRevision
}

func TestPublishRejectsStaleVariantAgainstCurrentContract(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:read", "pages:publish")
	gameID, env := "demo-game", "development"

	// Contract still has keyword: save + publish all green.
	rebuildBanContract(t, service, ctx, "1.0.0", banContractSchemaWithKeyword)
	rev := saveStaleVariantDraft(t, service, ctx, 0)
	_, err := service.Publish(ctx, &PagePublishRequest{PageKey: "player.ban", DraftRevision: &rev})
	require.NoError(t, err)

	// Contract drops keyword (same shape as a rename): the draft schema stays frozen,
	// save/preview does not report (stale-draft model), but publish must identify the affected variant.
	rebuildBanContract(t, service, ctx, "1.1.0", banContractSchemaWithoutKeyword)

	draft, err := service.GetDraft(ctx, &PageDraftRequest{PageKey: "player.ban"})
	require.NoError(t, err)
	saveDiags := service.ValidatePageSpecInScope(ctx, gameID, env, draft.PageSpec, false)
	for _, diag := range saveDiags {
		assert.NotEqual(t, "form_variant_contract_stale", diag.Code,
			"save/preview must not enforce contract freshness")
	}

	publishDiags := service.ValidatePageSpecInScope(ctx, gameID, env, draft.PageSpec, true)
	found := false
	for _, diag := range publishDiags {
		if diag.Code == "form_variant_contract_stale" {
			found = true
			assert.Equal(t, "operation.form.variants[1].fields[2].key", diag.Field)
			assert.Contains(t, diag.Message, `variant "compact"`)
			assert.Contains(t, diag.Message, "keyword")
			assert.Equal(t, "player.action", diag.FunctionID)
		}
	}
	require.True(t, found, "publish must expose the affected variant, got %#v", publishDiags)

	_, err = service.Publish(ctx, &PagePublishRequest{PageKey: "player.ban", DraftRevision: &rev})
	require.Error(t, err)
	// The details map is organized field→message: both the locating path and the affected variant name are present.
	assert.Contains(t, err.Error(), "operation.form.variants[1].fields[2].key")
	assert.Contains(t, err.Error(), `variant "compact"`)
}

func TestVersioningRollbackPreflightRejectsStaleVariant(t *testing.T) {
	service, ctx, _ := newPageTestService(t, "pages:edit", "pages:read", "pages:publish")
	gameID, env := "demo-game", "development"

	// Publish v1 with the variant (the contract still has keyword, so the rollback target snapshot is valid).
	rebuildBanContract(t, service, ctx, "1.0.0", banContractSchemaWithKeyword)
	rev := saveStaleVariantDraft(t, service, ctx, 0)
	_, err := service.Publish(ctx, &PagePublishRequest{PageKey: "player.ban", DraftRevision: &rev})
	require.NoError(t, err)

	// Rollback preflight passes when the contract is unchanged.
	require.NoError(t, service.ValidateVersioningRollbackTarget(ctx, gameID, env, "player.ban", rev))

	// After the contract drops keyword, the variant in the snapshot points at a deleted
	// field; rollback preflight must reject and name the affected variant — otherwise
	// rollback would revive stale presentation.
	rebuildBanContract(t, service, ctx, "1.1.0", banContractSchemaWithoutKeyword)
	err = service.ValidateVersioningRollbackTarget(ctx, gameID, env, "player.ban", rev)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "operation.form.variants[1].fields[2].key")
	assert.True(t, strings.Contains(err.Error(), `variant "compact"`),
		"rollback preflight must name the affected variant, got %v", err)

	// After the contract restores keyword (field renamed back to its original form), the same snapshot becomes rollback-eligible again.
	rebuildBanContract(t, service, ctx, "1.2.0", banContractSchemaWithKeyword)
	require.NoError(t, service.ValidateVersioningRollbackTarget(ctx, gameID, env, "player.ban", rev))
}
