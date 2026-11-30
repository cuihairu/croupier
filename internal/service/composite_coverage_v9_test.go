package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func jsonUnmarshalV9(raw []byte, v interface{}) error {
	return json.Unmarshal(raw, v)
}

// seedCompositeV9 registers the player.get / order.list contracts for reuse by composite page test cases.
func seedCompositeV9(t *testing.T, svc *ContractService, ctx context.Context) {
	t.Helper()
	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "g9", "e9", "agent-1", spec.FunctionContractInput{
		ID: "player.get", Resource: "player", Capability: "item_query", Execution: "sync", Enabled: true,
		InputSchema:  `{"type":"object","properties":{"id":{"type":"string"}},"required":["id"]}`,
		OutputSchema: `{"type":"object","properties":{"player":{"type":"object"},"gold":{"type":"integer"}}}`,
	}))
	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "g9", "e9", "agent-1", spec.FunctionContractInput{
		ID: "order.list", Resource: "order", Capability: "collection_query", Execution: "sync", Enabled: true,
		InputSchema:  `{"type":"object","properties":{"playerId":{"type":"string"}},"required":["playerId"]}`,
		OutputSchema: `{"type":"object","properties":{"items":{"type":"array"},"total":{"type":"integer"}}}`,
	}))
}

// CreateCompositeProposal validation failure branches: empty pageKey, too few sections, duplicate key,
// missing contract, all-empty FunctionID (cannot generate), and proposal write failure.
func TestCreateCompositeProposalValidationBranchesV9(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := context.Background()
	svc := NewContractService(db)
	seedCompositeV9(t, svc, ctx)

	_, err := svc.CreateCompositeProposal(ctx, "g9", "e9", "  ", []CompositeSectionRequest{
		{FunctionID: "player.get"}, {FunctionID: "order.list"},
	}, nil)
	assert.ErrorContains(t, err, "pageKey is required")

	// D1: a single-section (single-function) composite page is legal — it can be created and published.
	single, err := svc.CreateCompositeProposal(ctx, "g9", "e9", "composite--one", []CompositeSectionRequest{
		{FunctionID: "player.get"},
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, single)
	assert.NotEmpty(t, single.ProposalKey)
	publishCtx := newPublishAuthorizedContext(t, db, "composite_single_publisher")
	proposalSvc := NewProposalService(db)
	proposalSvc.SetPermissionGuard(InternalTestProposalPermissionGuard())
	proposalSvc.SetProposalDraftPublisher(acceptAndPublishFallback{db: db})
	pubRes, err := proposalSvc.AcceptAndPublishProposal(publishCtx, "g9", "e9", single.ProposalKey)
	require.NoError(t, err)
	assert.Equal(t, "composite--one", pubRes.PageKey)

	// Sections with an empty FunctionID are skipped: two valid sections remain and generation succeeds.
	proposal, err := svc.CreateCompositeProposal(ctx, "g9", "e9", "composite--skip-empty", []CompositeSectionRequest{
		{FunctionID: "   "},
		{FunctionID: "player.get", View: "fields", Title: "玩家信息"},
		{FunctionID: "order.list", View: "table", Title: "订单"},
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, proposal)
	assert.NotEmpty(t, proposal.ProposalKey)

	// Duplicate section key.
	_, err = svc.CreateCompositeProposal(ctx, "g9", "e9", "composite--dup", []CompositeSectionRequest{
		{Key: "k", FunctionID: "player.get"},
		{Key: "k", FunctionID: "order.list"},
	}, nil)
	assert.ErrorContains(t, err, "duplicate section key")

	// Contract does not exist.
	_, err = svc.CreateCompositeProposal(ctx, "g9", "e9", "composite--ghost", []CompositeSectionRequest{
		{FunctionID: "player.get"},
		{FunctionID: "ghost.fn"},
	}, nil)
	assert.ErrorContains(t, err, "ghost.fn contract not found")

	// All-empty FunctionID -> no valid sections -> cannot generate.
	_, err = svc.CreateCompositeProposal(ctx, "g9", "e9", "composite--empty", []CompositeSectionRequest{
		{FunctionID: " "}, {FunctionID: "  "},
	}, nil)
	assert.ErrorContains(t, err, "composite page cannot be generated")
}

// CreateCompositeProposal: row action/toolbar button requests are converted and written into the generated proposal.
func TestCreateCompositeProposalWithActionsV9(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := context.Background()
	svc := NewContractService(db)
	seedCompositeV9(t, svc, ctx)

	proposal, err := svc.CreateCompositeProposal(ctx, "g9", "e9", "composite--actions", []CompositeSectionRequest{
		{FunctionID: "player.get", View: "fields", Title: "玩家信息"},
		{
			FunctionID: "order.list", View: "table", Title: "订单",
			RowActions: []CompositeRowActionRequest{{
				Label:         "查看玩家",
				TargetSection: "player.get",
				Params:        map[string]string{"id": "row.playerId"},
				Chain:         []ActionStepReq{{Kind: "navigate", Target: "player.get", Params: map[string]string{"id": "row.uid"}}},
			}},
			ToolbarActions: []CompositeToolbarActionRequest{{
				Label:  "刷新",
				Danger: true,
				Chain:  []ActionStepReq{{Kind: "reload"}},
			}},
			Events: []EventBindingReq{{
				Event:  "rowClick",
				Action: ActionStepReq{Kind: "openModal", Target: "detail"},
			}},
		},
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, proposal)

	var page spec.PageSpec
	require.NoError(t, jsonUnmarshalV9(proposal.PageSpec, &page))
	require.NotNil(t, page.Composite)
	require.NotEmpty(t, page.Composite.Sections)
}

// CreateCompositeProposal: proposal write failure (trigger blocks INSERT).
func TestCreateCompositeProposalUpsertErrorV9(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := context.Background()
	svc := NewContractService(db)
	seedCompositeV9(t, svc, ctx)
	abortWritesV9(t, db, &model.PageProposal{}, "INSERT")

	_, err := svc.CreateCompositeProposal(ctx, "g9", "e9", "composite--fail", []CompositeSectionRequest{
		{FunctionID: "player.get", View: "fields"},
		{FunctionID: "order.list", View: "table"},
	}, nil)
	assert.Error(t, err)
}

// Constant form (static) section: no contract/binding, the editor passes form.jsonSchema through;
// mixed creation with bound sections -> publish shape validation passes (static without bindingId is legal).
func TestCreateCompositeProposalWithStaticSectionV9(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := context.Background()
	svc := NewContractService(db)
	seedCompositeV9(t, svc, ctx)

	_, err := svc.CreateCompositeProposal(ctx, "g9", "e9", "static-missing-form", []CompositeSectionRequest{
		{FunctionID: "player.get"},
		{FunctionID: "order.list"},
		{Key: "consts", Static: true, Title: "常量"},
	}, nil)
	assert.ErrorContains(t, err, "requires form.jsonSchema")

	proposal, err := svc.CreateCompositeProposal(ctx, "g9", "e9", "static-mix", []CompositeSectionRequest{
		{FunctionID: "player.get", View: "fields"},
		{FunctionID: "order.list", View: "table", RefreshOn: []string{"consts"}},
		{
			Key:    "consts",
			Title:  "常量筛选",
			Static: true,
			Form: &spec.FormPresentationSpec{
				JSONSchema: spec.JSONSchema(`{"type":"object","properties":{"env":{"type":"string","title":"环境","enum":["prod","stage"]}}}`),
			},
		},
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, proposal)

	var pageSpec spec.PageSpec
	require.NoError(t, jsonUnmarshalV9(proposal.PageSpec, &pageSpec))
	require.NotNil(t, pageSpec.Composite)

	// static section: no bindingId, schema preserved
	var staticSec *spec.CompositeSection
	bindingKeys := map[string]bool{}
	for i := range pageSpec.Composite.Sections {
		sec := &pageSpec.Composite.Sections[i]
		if sec.Static {
			staticSec = sec
		} else {
			bindingKeys[sec.BindingID] = true
		}
	}
	require.NotNil(t, staticSec, "static section should be appended")
	assert.Equal(t, "consts", staticSec.Key)
	assert.Equal(t, "form", staticSec.View)
	assert.Empty(t, staticSec.BindingID)
	require.NotNil(t, staticSec.Form)
	assert.Contains(t, string(staticSec.Form.JSONSchema), "prod")

	// every non-static section has its own binding; the static section is not among bindings
	assert.Len(t, bindingKeys, 2)
	for _, b := range pageSpec.Bindings {
		assert.False(t, staticSec.Key == b.ID, "static section must not produce a binding")
	}

	// publish shape validation: static without bindingId no longer reports binding_missing
	diags := spec.ValidatePublishablePageShape(pageSpec)
	for _, d := range diags {
		assert.NotContains(t, d.Code, "binding_missing", "static section must not trigger binding_missing")
	}
}

// static sections are interleaved by their input-stream position: at the start/middle they are not
// appended to the page tail; published section order matches request order (editor canvas order = publish render order).
func TestCreateCompositeProposalStaticOrderV9(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := context.Background()
	svc := NewContractService(db)
	seedCompositeV9(t, svc, ctx)

	staticForm := &spec.FormPresentationSpec{
		JSONSchema: spec.JSONSchema(`{"type":"object","properties":{"env":{"type":"string","enum":["prod","stage"]}}}`),
	}
	proposal, err := svc.CreateCompositeProposal(ctx, "g9", "e9", "static-order", []CompositeSectionRequest{
		{Key: "consts", Title: "常量筛选", Static: true, Form: staticForm},
		{FunctionID: "player.get", View: "fields"},
		{Key: "consts2", Title: "常量二", Static: true, Form: staticForm},
		{FunctionID: "order.list", View: "table", RefreshOn: []string{"consts"}},
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, proposal)

	var pageSpec spec.PageSpec
	require.NoError(t, jsonUnmarshalV9(proposal.PageSpec, &pageSpec))
	require.NotNil(t, pageSpec.Composite)
	require.Len(t, pageSpec.Composite.Sections, 4)

	// Order assertion: the first static sits in position one and the second static sits between the two generated sections.
	keys := make([]string, 0, len(pageSpec.Composite.Sections))
	for _, sec := range pageSpec.Composite.Sections {
		keys = append(keys, sec.Key)
	}
	assert.Equal(t, []string{"consts", "player.get", "consts2", "order.list"}, keys)
}

// Explicit input mapping (P0): upstream constant form field -> downstream table parameter (page_state),
// overriding automatic mapping by target; literal is a fixed value.
func TestCreateCompositeProposalWithInputMappingV9(t *testing.T) {
	db := setupTestDBFileV9(t)
	ctx := context.Background()
	svc := NewContractService(db)
	seedCompositeV9(t, svc, ctx)

	proposal, err := svc.CreateCompositeProposal(ctx, "g9", "e9", "mapped", []CompositeSectionRequest{
		{
			Key:       "consts",
			Static:    true,
			Title:     "常量筛选",
			RefreshOn: []string{},
			Form: &spec.FormPresentationSpec{
				JSONSchema: spec.JSONSchema(`{"type":"object","properties":{"currency":{"type":"string","title":"货币","enum":["gold","diamond"]}}}`),
			},
		},
		{
			FunctionID: "order.list",
			View:       "table",
			RefreshOn:  []string{"consts"},
			InputAssignments: []CompositeInputAssignmentRequest{
				{Target: "/playerId", Kind: "page_state", Key: "consts", Path: "/currency"},
			},
		},
	}, nil)
	require.NoError(t, err)

	var pageSpec spec.PageSpec
	require.NoError(t, jsonUnmarshalV9(proposal.PageSpec, &pageSpec))
	require.NotNil(t, pageSpec.Bindings)

	// Find the order.list binding: the playerId parameter source should be overridden to page_state(consts)/currency
	var found bool
	for _, b := range pageSpec.Bindings {
		if b.FunctionID != "order.list" || b.Selectors == nil || len(b.Selectors.Input.Assignments) == 0 {
			continue
		}
		for _, a := range b.Selectors.Input.Assignments {
			if a.Target == "/playerId" {
				found = true
				assert.Equal(t, spec.SourcePageState, a.Source.Kind)
				assert.Equal(t, "consts", a.Source.Key)
				assert.Equal(t, "/currency", a.Source.Path)
			}
		}
	}
	assert.True(t, found, "playerId assignment should exist")
}
