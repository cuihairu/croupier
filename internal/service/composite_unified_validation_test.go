// Unified validation rule regression: proposal creation runs publish-level selector
// validation (single rule source CollectBindingSelectorIssues) — violations are
// surfaced up front as error diagnostics and downgrade to needs_review, no more "saves as publishable, only to 422 at accept-and-publish".
package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func diagnosticsByCode(proposalDiagnostics []byte) map[string]spec.Diagnostic {
	out := map[string]spec.Diagnostic{}
	var diags []spec.Diagnostic
	if json.Unmarshal(proposalDiagnostics, &diags) != nil {
		return out
	}
	for _, d := range diags {
		if d.Code == "publish_validation_failed" {
			out[d.Field] = d
		}
	}
	return out
}

// A required parameter explicitly mapped to an illegal source kind → unified
// validation fails at save time: quality downgraded to needs_review + publish_validation_failed diagnostics (visible before publish).
func TestCreateCompositeProposalPublishValidationDowngradesQuality(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := context.Background()
	svc := NewContractService(db)
	seedCompositeV9(t, svc, ctx)

	proposal, err := svc.CreateCompositeProposal(ctx, "g9", "e9", "composite--unified-check", []CompositeSectionRequest{
		{FunctionID: "player.get", View: "fields", Title: "玩家信息"},
		{
			FunctionID: "order.list", View: "table", Title: "订单",
			// The row source is illegal in a query block context without a detail view →
			// ValidateSelector: "source kind not allowed in this context"
			InputAssignments: []CompositeInputAssignmentRequest{{
				Target: "/playerId", Kind: "row", Path: "/playerId",
			}},
		},
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, proposal)

	assert.Equal(t, string(spec.GeneratedPageQualityNeedsReview), proposal.Quality,
		"发布级违规必须降级为 needs_review（不可标记 ready/basic）")
	issues := diagnosticsByCode(proposal.Diagnostics)
	require.NotEmpty(t, issues, "必须产出 publish_validation_failed 诊断")
	foundInvalidSource := false
	for _, d := range issues {
		if d.Message == "source kind not allowed in this context" {
			foundInvalidSource = true
		}
	}
	assert.True(t, foundInvalidSource, "诊断必须包含 source kind 违规，实际: %v", issues)
}

// Explicit parameter mapping fills the required parameter → no violations, quality not downgraded (passes the same rule source).
func TestCreateCompositeProposalExplicitAssignmentPassesUnifiedCheck(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := context.Background()
	svc := NewContractService(db)
	seedCompositeV9(t, svc, ctx)

	proposal, err := svc.CreateCompositeProposal(ctx, "g9", "e9", "composite--unified-ok", []CompositeSectionRequest{
		{FunctionID: "player.get", View: "fields", Title: "玩家信息"},
		{
			FunctionID: "order.list", View: "table", Title: "订单",
			InputAssignments: []CompositeInputAssignmentRequest{{
				Target: "/playerId", Kind: "literal", Value: []byte(`"demo-player"`),
			}},
		},
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, proposal)

	assert.Empty(t, diagnosticsByCode(proposal.Diagnostics), "显式映射补齐后不应有发布级违规")
	assert.NotEqual(t, string(spec.GeneratedPageQualityNeedsReview), proposal.Quality,
		"通过统一校验的提案不应被降级")
}

// The single rule source itself: disabled functions are surfaced at proposal creation too.
func TestCollectBindingSelectorIssuesDisabledFunction(t *testing.T) {
	page := spec.PageSpec{
		PageKey: "p", Type: spec.PageTypeOperation,
		Bindings: []spec.PageFunctionBinding{{FunctionID: "off.fn", Selectors: nil}},
	}
	issues := CollectBindingSelectorIssues(FunctionSpecsFromContracts(nil), page)
	assert.Equal(t, "bound function contract does not exist", issues["bindings[0].functionId"])
}
