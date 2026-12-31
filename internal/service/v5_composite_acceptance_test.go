package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cuihairu/croupier/internal/testdb"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/db/dbctx"
	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/model"
)

// TestV5CompositeProposalRoundTrip T5.7 acceptance: V5-specific wire shapes
// (inputAssignments multi-segment page_state paths, row.x row action params,
// event params verbatim expressions) round-trip through
// CreateCompositeProposal -> AcceptAndPublishProposal unchanged and stay
// unchanged in PublishedPageSpec - the server does not interpret expressions,
// it only passes compiled artifacts through (design D2).
func TestV5CompositeProposalRoundTrip(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/v5.db"), &gorm.Config{})
	require.NoError(t, err)
	testdb.CloseOnCleanup(t, db)
	require.NoError(t, db.AutoMigrate(
		&model.Admin{},
		&model.Role{},
		&model.Permission{},
		&model.AdminRole{},
		&model.RolePermission{},
		&model.FunctionContract{},
		&model.CapabilitySemantics{},
		&model.ResourceCapability{},
		&model.CapabilitySemanticVersion{},
		&model.PageProposal{},
		&model.PageProposalVersion{},
		&model.BlockedProposalIssue{},
		&model.PageSpec{},
		&model.PublishedPageSpec{},
		&model.PageVersion{},
		&model.TermDictionary{},
		&model.Alert{},
	))

	svc := NewContractService(db)
	proposalSvc := NewProposalService(db)
	proposalSvc.SetProposalDraftPublisher(acceptAndPublishFallback{db: db})
	ctx := newPublishAuthorizedContext(t, db, "v5_composite_publisher")

	// Seed contracts: player.list (table) + mail.send (action form)
	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "demo", "prod", "sdk", spec.FunctionContractInput{
		ID: "player.list", Resource: "player", Capability: "collection_query", Execution: "sync", Enabled: true,
		InputSchema:  `{"type":"object","properties":{"keyword":{"type":"string"}}}`,
		OutputSchema: `{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"uid":{"type":"string"},"nickname":{"type":"string"}}}},"total":{"type":"integer"}}}`,
	}))
	require.NoError(t, svc.RebuildContractFromFunctionMeta(ctx, "demo", "prod", "sdk", spec.FunctionContractInput{
		ID: "mail.send", Resource: "mail", Capability: "action", Execution: "sync", Enabled: true,
		InputSchema: `{"type":"object","properties":{"playerId":{"type":"string"},"title":{"type":"string"},"keyword":{"type":"string"},"total":{"type":"integer"}},"required":["playerId"]}`,
	}))

	// Create the composite page proposal - including the V5 wire shapes
	v5Sections := []CompositeSectionRequest{
		{
			Key:        "playerListTable",
			FunctionID: "player.list",
			View:       "table",
			Title:      "玩家列表",
			Span:       16,
			AutoRun:    true,
			RowActions: []CompositeRowActionRequest{
				{
					Label:         "发邮件",
					TargetSection: "mailSendModal",
					Params: map[string]string{
						"playerId": "row.uid",      // compiled artifact of {{row.uid}}
						"nickname": "row.nickname", // compiled artifact of {{row.nickname}}
					},
				},
			},
			Events: []EventBindingReq{
				{
					Event: "rowSelected",
					Action: ActionStepReq{
						Kind:   "runBinding",
						Target: "mailSendForm",
						Params: map[string]string{
							"nickname": "{{playerListTable.selectedRow.nickname}}", // verbatim V5 expression
						},
					},
				},
			},
		},
		{
			Key:        "filterForm",
			FunctionID: "player.list",
			View:       "form",
			Title:      "筛选",
			Span:       8,
			Static:     true,
			Form: &spec.FormPresentationSpec{
				JSONSchema: spec.JSONSchema(`{"type":"object","properties":{"keyword":{"type":"string"}}}`),
			},
		},
		{
			Key:        "mailSendForm",
			FunctionID: "mail.send",
			View:       "form",
			Title:      "发邮件",
			Display:    "dialog",
			Group:      "mailSendModal",
			InputAssignments: []CompositeInputAssignmentRequest{
				// V5 page_state multi-segment paths (§6 compile rules): selectedRow / values / data branches
				{Target: "/playerId", Kind: "page_state", Key: "playerListTable", Path: "/selectedRow/uid"},
				{Target: "/keyword", Kind: "page_state", Key: "filterForm", Path: "/values/keyword"},
				{Target: "/total", Kind: "page_state", Key: "playerListTable", Path: "/data/total"},
				{Target: "/title", Kind: "literal", Value: json.RawMessage(`"固定标题"`)},
			},
		},
	}

	proposal, err := svc.CreateCompositeProposal(ctx, "demo", "prod", "composite--v5-player", v5Sections, nil)
	require.NoError(t, err, "CreateCompositeProposal must accept V5 wire format")
	require.NotNil(t, proposal)

	// Accept and publish
	result, err := proposalSvc.AcceptAndPublishProposal(ctx, "demo", "prod", proposal.ProposalKey)
	require.NoError(t, err, "AcceptAndPublishProposal must not reject V5 wire format")
	assert.NotEqual(t, 0, result.DraftRevision, "draft revision should be set")

	// Read the draft snapshot and verify the V5 wire shapes are fully preserved
	draft, err := model.NewPageSpecModel(db).
		FindByScopeAndPageKey(ctx, "demo", "prod", proposal.PageKey)
	require.NoError(t, err, "draft should exist with isolated publisher")

	var pageSpec spec.PageSpec
	require.NoError(t, json.Unmarshal([]byte(draft.SpecJSON), &pageSpec))
	require.NotNil(t, pageSpec.Composite, "composite spec should be present")

	secMap := map[string]spec.CompositeSection{}
	for _, s := range pageSpec.Composite.Sections {
		secMap[s.Key] = s
	}
	bindingByID := map[string]spec.PageFunctionBinding{}
	for _, b := range pageSpec.Bindings {
		bindingByID[b.ID] = b
	}

	// ---- inputAssignments: multi-segment page_state paths are preserved on binding selectors ----
	form := secMap["mailSendForm"]
	require.NotEmpty(t, form.BindingID, "dialog form section must reference a binding")
	formBinding := bindingByID[form.BindingID]
	require.NotNil(t, formBinding.Selectors, "mail.send binding must carry selectors")
	require.Len(t, formBinding.Selectors.Input.Assignments, 4, "4 explicit assignments expected")

	byTarget := map[string]spec.InputAssignment{}
	for _, a := range formBinding.Selectors.Input.Assignments {
		byTarget[a.Target] = a
	}
	assert.Equal(t, "playerListTable", byTarget["/playerId"].Source.Key)
	assert.Equal(t, "/selectedRow/uid", byTarget["/playerId"].Source.Path)
	assert.Equal(t, spec.SourcePageState, byTarget["/playerId"].Source.Kind)

	assert.Equal(t, "filterForm", byTarget["/keyword"].Source.Key)
	assert.Equal(t, "/values/keyword", byTarget["/keyword"].Source.Path)

	assert.Equal(t, "/data/total", byTarget["/total"].Source.Path)
	assert.Equal(t, "literal", string(byTarget["/title"].Source.Kind))
	assert.JSONEq(t, `"固定标题"`, string(byTarget["/title"].Source.Value))

	// ---- rowActions: row.x params are preserved ----
	table := secMap["playerListTable"]
	require.NotNil(t, table.Table, "table section must have table spec")
	require.Len(t, table.Table.RowActions, 1)
	ra := table.Table.RowActions[0]
	assert.Equal(t, "row.uid", ra.Params["playerId"], "rowAction playerId preserves row.uid")
	assert.Equal(t, "row.nickname", ra.Params["nickname"], "rowAction nickname preserves row.nickname")

	// ---- event bindings: expression params are preserved verbatim ----
	require.Len(t, table.Events, 1)
	ev := table.Events[0]
	assert.Equal(t, "rowSelected", ev.Event)
	assert.Equal(t, "{{playerListTable.selectedRow.nickname}}", ev.Action.Params["nickname"],
		"event params preserve expression string verbatim")

	// ---- section order: static sections (filterForm in the middle of the input)
	// are kept at their input position; after the full accept-and-publish chain
	// the published snapshot order matches the request ----
	order := make([]string, 0, len(pageSpec.Composite.Sections))
	for _, s := range pageSpec.Composite.Sections {
		order = append(order, s.Key)
	}
	assert.Equal(t, []string{"playerListTable", "filterForm", "mailSendForm"}, order,
		"static section must stay at its input position after accept-and-publish")
}

type acceptAndPublishFallback struct {
	db *gorm.DB
}

func (s acceptAndPublishFallback) PublishProposalDraft(ctx context.Context, gameID, env, actor, pageKey string, expectedDraftRevision int, proposalKey string) error {
	proposalModel := model.NewPageProposalModel(dbctx.Resolve(ctx, s.db))
	proposal, err := proposalModel.FindByScopeAndKey(ctx, gameID, env, proposalKey)
	if err != nil {
		return err
	}
	proposal.Status = dbenum.ProposalStatusAccepted
	if err := proposalModel.UpsertProposal(ctx, proposal); err != nil {
		return err
	}
	return nil
}
