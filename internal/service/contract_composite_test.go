package service

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/cuihairu/croupier/internal/testdb"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/model"
)

// Reproduce the composite page creation panic: full-model sqlite environment (meta database shape matches production).
func TestCreateCompositeProposal_Repro(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/meta.db"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	testdb.CloseOnCleanup(t, db)
	if err := db.AutoMigrate(
		&model.FunctionContract{},
		&model.CapabilitySemantics{},
		&model.PageProposal{},
		&model.PageProposalVersion{},
		&model.TermDictionary{},
	); err != nil {
		t.Fatal(err)
	}
	svc := NewContractService(db)

	ctx := context.Background()
	// Seed contracts (player.get + order.list, shapes matching production)
	if err := svc.RebuildContractFromFunctionMeta(ctx, "demo_game", "development", "agent-1", spec.FunctionContractInput{ID: "player.get", Resource: "player", Capability: "item_query", Execution: "sync", Enabled: true, InputSchema: `{"type":"object","properties":{"id":{"type":"string"}},"required":["id"]}`, OutputSchema: `{"type":"object","properties":{"player":{"type":"object"},"gold":{"type":"integer"}}}`}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RebuildContractFromFunctionMeta(ctx, "demo_game", "development", "agent-1", spec.FunctionContractInput{ID: "order.list", Resource: "order", Capability: "collection_query", Execution: "sync", Enabled: true, InputSchema: `{"type":"object","properties":{"playerId":{"type":"string"}},"required":["playerId"]}`, OutputSchema: `{"type":"object","properties":{"items":{"type":"array"},"total":{"type":"integer"}}}`}); err != nil {
		t.Fatal(err)
	}

	proposal, err := svc.CreateCompositeProposal(ctx, "demo_game", "development", "composite--player-overview", []CompositeSectionRequest{
		{FunctionID: "player.get", View: "fields", Title: "玩家信息"},
		{FunctionID: "order.list", View: "table", Title: "订单", RefreshOn: []string{"player.get"}},
	}, nil)
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	if proposal == nil || proposal.ProposalKey == "" {
		t.Fatalf("proposal = %+v", proposal)
	}
}

// Production routing shape: the ctx carries a per-game DB override (the GameDBMiddleware path).
func TestCreateCompositeProposal_ScopedCtxRepro(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/scoped.db"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	testdb.CloseOnCleanup(t, db)
	if err := db.AutoMigrate(
		&model.FunctionContract{},
		&model.CapabilitySemantics{},
		&model.PageProposal{},
		&model.PageProposalVersion{},
		&model.TermDictionary{},
		&model.ResourceCapability{},
		&model.CapabilitySemanticVersion{},
		&model.BlockedProposalIssue{},
	); err != nil {
		t.Fatal(err)
	}
	svc := NewContractService(db)

	ctx := context.Background()
	if err := svc.RebuildContractFromFunctionMeta(ctx, "demo_game", "development", "agent-1", spec.FunctionContractInput{ID: "player.get", Resource: "player", Capability: "item_query", Execution: "sync", Enabled: true, InputSchema: `{"type":"object","properties":{"id":{"type":"string"}},"required":["id"]}`, OutputSchema: `{"type":"object","properties":{"player":{"type":"object"}}}`}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RebuildContractFromFunctionMeta(ctx, "demo_game", "development", "agent-1", spec.FunctionContractInput{ID: "order.list", Resource: "order", Capability: "collection_query", Execution: "sync", Enabled: true, InputSchema: `{"type":"object","properties":{"playerId":{"type":"string"}},"required":["playerId"]}`, OutputSchema: `{"type":"object","properties":{"items":{"type":"array"},"total":{"type":"integer"}}}`}); err != nil {
		t.Fatal(err)
	}

	proposal, err := svc.CreateCompositeProposal(ctx, "demo_game", "development", "composite--scoped", []CompositeSectionRequest{
		{FunctionID: "player.get", View: "fields"},
		{FunctionID: "order.list", View: "table", RefreshOn: []string{"player.get"}},
	}, nil)
	if err != nil {
		t.Fatalf("scoped create failed: %v", err)
	}
	if proposal == nil || proposal.PageKey != "composite--scoped" {
		t.Fatalf("proposal = %+v", proposal)
	}
}

// TestConvChainAndEvents V3.2: request action chain/event binding -> generator input pass-through.
func TestConvChainAndEvents(t *testing.T) {
	chain := convChain([]ActionStepReq{
		{Kind: "navigate", Params: map[string]string{"url": "/x"}},
		{Kind: "runBinding", Target: "player.list", Params: map[string]string{"playerId": "row.uid"}},
	})
	if len(chain) != 2 {
		t.Fatalf("chain lost: %+v", chain)
	}
	if chain[0].Kind != "navigate" || chain[0].Params["url"] != "/x" {
		t.Fatalf("chain[0] wrong: %+v", chain[0])
	}
	if chain[1].Target != "player.list" || chain[1].Params["playerId"] != "row.uid" {
		t.Fatalf("chain[1] wrong: %+v", chain[1])
	}

	evs := convEvents([]EventBindingReq{{
		Event:  "rowClick",
		Action: ActionStepReq{Kind: "openModal", Target: "modal-g1"},
		Chain:  []ActionStepReq{{Kind: "showMessage", Params: map[string]string{"message": "ok"}}},
	}})
	if len(evs) != 1 || evs[0].Event != "rowClick" {
		t.Fatalf("events lost: %+v", evs)
	}
	if evs[0].Action.Target != "modal-g1" {
		t.Fatalf("event action wrong: %+v", evs[0].Action)
	}
	if evs[0].Chain[0].Params["message"] != "ok" {
		t.Fatalf("event chain wrong: %+v", evs[0].Chain)
	}
}

// Group dialog grouping must pass through to the generated spec: the renderer's openDialog gathers
// dialog sections by group (PageRenderer groupOf); if the service conversion layer drops it, the dialog can never open.
func TestCreateCompositeProposal_GroupPassthrough(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/group.db"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	testdb.CloseOnCleanup(t, db)
	if err := db.AutoMigrate(
		&model.FunctionContract{},
		&model.CapabilitySemantics{},
		&model.PageProposal{},
		&model.PageProposalVersion{},
		&model.TermDictionary{},
		&model.ResourceCapability{},
		&model.CapabilitySemanticVersion{},
		&model.BlockedProposalIssue{},
	); err != nil {
		t.Fatal(err)
	}
	svc := NewContractService(db)

	ctx := context.Background()
	if err := svc.RebuildContractFromFunctionMeta(ctx, "demo_game", "development", "agent-1", spec.FunctionContractInput{ID: "player.get", Resource: "player", Capability: "item_query", Execution: "sync", Enabled: true, InputSchema: `{"type":"object","properties":{"id":{"type":"string"}},"required":["id"]}`, OutputSchema: `{"type":"object","properties":{"player":{"type":"object"}}}`}); err != nil {
		t.Fatal(err)
	}

	proposal, err := svc.CreateCompositeProposal(ctx, "demo_game", "development", "composite--group-pass", []CompositeSectionRequest{
		{FunctionID: "player.get", View: "fields", Display: "dialog", Group: "mailModal"},
		{FunctionID: "player.get", View: "fields", Key: "playerDetail", Title: "玩家"},
	}, nil)
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}

	var page spec.PageSpec
	if err := jsonUnmarshalV9(proposal.PageSpec, &page); err != nil {
		t.Fatalf("unmarshal pageSpec: %v", err)
	}
	if len(page.Composite.Sections) != 2 {
		t.Fatalf("sections = %+v", page.Composite.Sections)
	}
	if got := page.Composite.Sections[0].Group; got != "mailModal" {
		t.Fatalf("group lost in generated spec: got %q, want %q", got, "mailModal")
	}
}

// TestCreateCompositeProposal_TabPassthrough V2 tab container: display=tab and group/tab must
// pass through to the generated spec (fn sections via the generator, static sections placed
// manually in the service) -- the renderer aggregates group->Tabs and tab->page; dropping it scatters tab pages flat.
func TestCreateCompositeProposal_TabPassthrough(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/tab.db"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	testdb.CloseOnCleanup(t, db)
	if err := db.AutoMigrate(
		&model.FunctionContract{},
		&model.CapabilitySemantics{},
		&model.PageProposal{},
		&model.PageProposalVersion{},
		&model.TermDictionary{},
		&model.ResourceCapability{},
		&model.CapabilitySemanticVersion{},
		&model.BlockedProposalIssue{},
	); err != nil {
		t.Fatal(err)
	}
	svc := NewContractService(db)

	ctx := context.Background()
	if err := svc.RebuildContractFromFunctionMeta(ctx, "demo_game", "development", "agent-1", spec.FunctionContractInput{ID: "player.get", Resource: "player", Capability: "item_query", Execution: "sync", Enabled: true, InputSchema: `{"type":"object","properties":{"id":{"type":"string"}},"required":["id"]}`, OutputSchema: `{"type":"object","properties":{"player":{"type":"object"}}}`}); err != nil {
		t.Fatal(err)
	}

	proposal, err := svc.CreateCompositeProposal(ctx, "demo_game", "development", "composite--tab-pass", []CompositeSectionRequest{
		{FunctionID: "player.get", View: "fields", Display: "tab", Group: "mainTabs", Tab: "详情页"},
		{
			Key: "filter-panel", Static: true, View: "form", Title: "筛选",
			Display: "tab", Group: "mainTabs", Tab: "筛选页",
			Form: &spec.FormPresentationSpec{JSONSchema: spec.JSONSchema(`{"type":"object","properties":{"kw":{"type":"string"}}}`)},
		},
	}, nil)
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}

	var page spec.PageSpec
	if err := jsonUnmarshalV9(proposal.PageSpec, &page); err != nil {
		t.Fatalf("unmarshal pageSpec: %v", err)
	}
	if len(page.Composite.Sections) != 2 {
		t.Fatalf("sections = %+v", page.Composite.Sections)
	}
	byKey := map[string]spec.CompositeSection{}
	for _, s := range page.Composite.Sections {
		byKey[s.Key] = s
	}
	fnSec := byKey["player.get"]
	if fnSec.Display != "tab" {
		t.Fatalf("fn section display = %q, want tab", fnSec.Display)
	}
	if fnSec.Group != "mainTabs" {
		t.Fatalf("fn section group = %q, want mainTabs", fnSec.Group)
	}
	if got := fnSec.Tab["zh-CN"]; got != "详情页" {
		t.Fatalf("fn section tab = %q, want 详情页", got)
	}
	staticSec := byKey["filter-panel"]
	if staticSec.Display != "tab" {
		t.Fatalf("static section display = %q, want tab", staticSec.Display)
	}
	if staticSec.Group != "mainTabs" {
		t.Fatalf("static section group = %q, want mainTabs", staticSec.Group)
	}
	if got := staticSec.Tab["zh-CN"]; got != "筛选页" {
		t.Fatalf("static section tab = %q, want 筛选页", got)
	}
}

// TestCreateCompositeProposal_CardTitlePassthrough #94 card grouping: display=card and cardTitle
// must pass through to the generated spec (fn sections via the generator, static sections placed
// manually in the service) -- the renderer aggregates into Card by group with cardTitle as the card
// title; dropping it scatters card groups flat or falls the title back to the group name.
func TestCreateCompositeProposal_CardTitlePassthrough(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/card-title.db"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	testdb.CloseOnCleanup(t, db)
	if err := db.AutoMigrate(
		&model.FunctionContract{},
		&model.CapabilitySemantics{},
		&model.PageProposal{},
		&model.PageProposalVersion{},
		&model.TermDictionary{},
		&model.ResourceCapability{},
		&model.CapabilitySemanticVersion{},
		&model.BlockedProposalIssue{},
	); err != nil {
		t.Fatal(err)
	}
	svc := NewContractService(db)

	ctx := context.Background()
	if err := svc.RebuildContractFromFunctionMeta(ctx, "demo_game", "development", "agent-1", spec.FunctionContractInput{ID: "player.get", Resource: "player", Capability: "item_query", Execution: "sync", Enabled: true, InputSchema: `{"type":"object","properties":{"id":{"type":"string"}}}`, OutputSchema: `{"type":"object","properties":{"player":{"type":"object"}}}`}); err != nil {
		t.Fatal(err)
	}

	proposal, err := svc.CreateCompositeProposal(ctx, "demo_game", "development", "composite--card-pass", []CompositeSectionRequest{
		{FunctionID: "player.get", View: "fields", Display: "card", Group: "vip-zone", CardTitle: "VIP 专区"},
		{
			Key: "filter-panel", Static: true, View: "form", Title: "筛选",
			Display: "card", Group: "vip-zone", CardTitle: "VIP 专区",
			Form: &spec.FormPresentationSpec{JSONSchema: spec.JSONSchema(`{"type":"object","properties":{"kw":{"type":"string"}}}`)},
		},
	}, nil)
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}

	var page spec.PageSpec
	if err := jsonUnmarshalV9(proposal.PageSpec, &page); err != nil {
		t.Fatalf("unmarshal pageSpec: %v", err)
	}
	if len(page.Composite.Sections) != 2 {
		t.Fatalf("sections = %+v", page.Composite.Sections)
	}
	byKey := map[string]spec.CompositeSection{}
	for _, s := range page.Composite.Sections {
		byKey[s.Key] = s
	}
	for name, sec := range map[string]spec.CompositeSection{
		"fn":     byKey["player.get"],
		"static": byKey["filter-panel"],
	} {
		if sec.Display != "card" {
			t.Fatalf("%s section display = %q, want card", name, sec.Display)
		}
		if sec.Group != "vip-zone" {
			t.Fatalf("%s section group = %q, want vip-zone", name, sec.Group)
		}
		if got := sec.CardTitle["zh-CN"]; got != "VIP 专区" {
			t.Fatalf("%s section cardTitle = %q, want VIP 专区", name, got)
		}
	}
}

// TestCreateCompositeProposal_VisibleWhenPassthrough U10 section-level conditional display:
// visibleWhen must pass through to the generated spec (fn sections via the generator, static
// sections placed manually in the service) -- the renderer's sectionVisible evaluates by leaf key+path;
// dropping it makes conditional sections always visible/hidden.
func TestCreateCompositeProposal_VisibleWhenPassthrough(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/visible-when.db"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	testdb.CloseOnCleanup(t, db)
	if err := db.AutoMigrate(
		&model.FunctionContract{},
		&model.CapabilitySemantics{},
		&model.PageProposal{},
		&model.PageProposalVersion{},
		&model.TermDictionary{},
		&model.ResourceCapability{},
		&model.CapabilitySemanticVersion{},
		&model.BlockedProposalIssue{},
	); err != nil {
		t.Fatal(err)
	}
	svc := NewContractService(db)

	ctx := context.Background()
	if err := svc.RebuildContractFromFunctionMeta(ctx, "demo_game", "development", "agent-1", spec.FunctionContractInput{ID: "player.get", Resource: "player", Capability: "item_query", Execution: "sync", Enabled: true, InputSchema: `{"type":"object","properties":{"id":{"type":"string"}}}`, OutputSchema: `{"type":"object","properties":{"player":{"type":"object"}}}`}); err != nil {
		t.Fatal(err)
	}

	cond := &spec.ConditionSpec{
		Kind:  "equals",
		Key:   "filter-panel",
		Path:  "/values/mode",
		Value: json.RawMessage(`"advanced"`),
	}
	proposal, err := svc.CreateCompositeProposal(ctx, "demo_game", "development", "composite--visible-when", []CompositeSectionRequest{
		{
			Key: "player.get", FunctionID: "player.get", View: "fields",
			VisibleWhen: cond,
		},
		{
			Key: "filter-panel", Static: true, View: "form", Title: "筛选",
			Form:        &spec.FormPresentationSpec{JSONSchema: spec.JSONSchema(`{"type":"object","properties":{"mode":{"type":"string"}}}`)},
			VisibleWhen: &spec.ConditionSpec{Kind: "exists", Key: "player.get", Path: "/data/player"},
		},
	}, nil)
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}

	var page spec.PageSpec
	if err := jsonUnmarshalV9(proposal.PageSpec, &page); err != nil {
		t.Fatalf("unmarshal pageSpec: %v", err)
	}
	if len(page.Composite.Sections) != 2 {
		t.Fatalf("sections = %+v", page.Composite.Sections)
	}
	byKey := map[string]spec.CompositeSection{}
	for _, s := range page.Composite.Sections {
		byKey[s.Key] = s
	}
	fnCond := byKey["player.get"].VisibleWhen
	if fnCond == nil {
		t.Fatal("fn section visibleWhen lost")
	}
	if fnCond.Kind != "equals" || fnCond.Key != "filter-panel" || fnCond.Path != "/values/mode" {
		t.Fatalf("fn section condition wrong: %+v", fnCond)
	}
	if string(fnCond.Value) != `"advanced"` {
		t.Fatalf("fn section condition value = %s", fnCond.Value)
	}
	staticCond := byKey["filter-panel"].VisibleWhen
	if staticCond == nil {
		t.Fatal("static section visibleWhen lost")
	}
	if staticCond.Kind != "exists" || staticCond.Key != "player.get" || staticCond.Path != "/data/player" {
		t.Fatalf("static section condition wrong: %+v", staticCond)
	}
}

// U8 transform pass-through: inputAssignments[].transform (default as the fallback when missing /
// rename to rename the whole object) must land in binding.Selectors.Input.Assignments'
// Source.Transform -- dropping it silently discards the editor-compiled transforms at the proposal
// entry, and the executor (console resolveSelectorValue) never receives them.
func TestCreateCompositeProposal_InputAssignmentTransformPassthrough(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/ia-transform.db"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	testdb.CloseOnCleanup(t, db)
	if err := db.AutoMigrate(
		&model.FunctionContract{},
		&model.CapabilitySemantics{},
		&model.PageProposal{},
		&model.PageProposalVersion{},
		&model.TermDictionary{},
		&model.ResourceCapability{},
		&model.CapabilitySemanticVersion{},
		&model.BlockedProposalIssue{},
	); err != nil {
		t.Fatal(err)
	}
	svc := NewContractService(db)

	ctx := context.Background()
	if err := svc.RebuildContractFromFunctionMeta(ctx, "demo_game", "development", "agent-1", spec.FunctionContractInput{ID: "player.get", Resource: "player", Capability: "item_query", Execution: "sync", Enabled: true, InputSchema: `{"type":"object","properties":{"id":{"type":"string"}},"required":["id"]}`, OutputSchema: `{"type":"object","properties":{"player":{"type":"object"}}}`}); err != nil {
		t.Fatal(err)
	}

	proposal, err := svc.CreateCompositeProposal(ctx, "demo_game", "development", "composite--ia-transform", []CompositeSectionRequest{
		{Key: "players", FunctionID: "player.get", View: "fields"},
		{
			Key: "detail", FunctionID: "player.get", View: "form",
			InputAssignments: []CompositeInputAssignmentRequest{
				{
					Target: "/id", Kind: "page_state", Key: "players", Path: "/data/player/id",
					Transform: &spec.TransformSpec{
						Type:   spec.TransformDefault,
						Params: map[string]json.RawMessage{"value": json.RawMessage(`"unknown"`)},
					},
				},
				{
					Target: "/extra", Kind: "literal",
					Value:     json.RawMessage(`{"a":1}`),
					Transform: &spec.TransformSpec{Type: spec.TransformPick, Params: map[string]json.RawMessage{"field": json.RawMessage(`"a"`)}},
				},
			},
		},
	}, nil)
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}

	var page spec.PageSpec
	if err := jsonUnmarshalV9(proposal.PageSpec, &page); err != nil {
		t.Fatalf("unmarshal pageSpec: %v", err)
	}
	// Find the detail binding's selector assignments (overriding auto-mapping by target);
	// only look at detail -- players' auto-mapped /id having no transform is expected
	var found int
	for _, b := range page.Bindings {
		if b.ID != "detail" || b.Selectors == nil {
			continue
		}
		for _, a := range b.Selectors.Input.Assignments {
			if a.Target == "/id" {
				found++
				tr := a.Source.Transform
				if tr == nil {
					t.Fatal("page_state assignment transform lost (default)")
				}
				if tr.Type != spec.TransformDefault || string(tr.Params["value"]) != `"unknown"` {
					t.Fatalf("default transform wrong: %+v", tr)
				}
			}
			if a.Target == "/extra" {
				found++
				tr := a.Source.Transform
				if tr == nil {
					t.Fatal("literal assignment transform lost (pick)")
				}
				if tr.Type != spec.TransformPick || string(tr.Params["field"]) != `"a"` {
					t.Fatalf("pick transform wrong: %+v", tr)
				}
			}
		}
	}
	if found != 2 {
		t.Fatalf("assignments with target /id,/extra not both present (found %d)", found)
	}
}

// U11 template snapshot pass-through: componentTemplates (key+digest) land in PageSpec as-is
// (dedup/trim normalization); empty-key entries are dropped; nil produces no field.
func TestCreateCompositeProposal_ComponentTemplatesSnapshot(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/ctpl-snap.db"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	testdb.CloseOnCleanup(t, db)
	if err := db.AutoMigrate(&model.FunctionContract{}, &model.PageProposal{}, &model.PageProposalVersion{}); err != nil {
		t.Fatal(err)
	}
	svc := NewContractService(db)
	ctx := context.Background()
	if err := svc.RebuildContractFromFunctionMeta(ctx, "demo_game", "development", "agent-1", spec.FunctionContractInput{ID: "player.get", Resource: "player", Capability: "item_query", Enabled: true, InputSchema: `{"type":"object","properties":{"id":{"type":"string"}}}`}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RebuildContractFromFunctionMeta(ctx, "demo_game", "development", "agent-1", spec.FunctionContractInput{ID: "order.list", Resource: "order", Capability: "collection_query", Enabled: true}); err != nil {
		t.Fatal(err)
	}

	proposal, err := svc.CreateCompositeProposal(ctx, "demo_game", "development", "composite--tpl-snap", []CompositeSectionRequest{
		{FunctionID: "player.get", View: "fields"},
		{FunctionID: "order.list", View: "table"},
	}, []spec.ComponentTemplateUsage{
		{Key: "player.crud", Digest: "d1"},
		{Key: "  player.crud  ", Digest: "dup"}, // dedup by key (keep the first)
		{Key: "   ", Digest: "x"},               // whitespace key dropped
		{Key: "mail.quick", Digest: "  d2  "},   // digest trim
	})
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}

	var page spec.PageSpec
	if err := jsonUnmarshalV9(proposal.PageSpec, &page); err != nil {
		t.Fatalf("unmarshal pageSpec: %v", err)
	}
	if len(page.ComponentTemplates) != 2 {
		t.Fatalf("componentTemplates = %+v", page.ComponentTemplates)
	}
	if page.ComponentTemplates[0] != (spec.ComponentTemplateUsage{Key: "player.crud", Digest: "d1"}) {
		t.Fatalf("first usage = %+v", page.ComponentTemplates[0])
	}
	if page.ComponentTemplates[1] != (spec.ComponentTemplateUsage{Key: "mail.quick", Digest: "d2"}) {
		t.Fatalf("second usage = %+v", page.ComponentTemplates[1])
	}

	// nil/empty snapshot produces no field (zero impact on existing requests)
	proposal2, err := svc.CreateCompositeProposal(ctx, "demo_game", "development", "composite--tpl-none", []CompositeSectionRequest{
		{FunctionID: "player.get", View: "fields"},
		{FunctionID: "order.list", View: "table"},
	}, nil)
	if err != nil {
		t.Fatalf("create without templates failed: %v", err)
	}
	var page2 spec.PageSpec
	if err := jsonUnmarshalV9(proposal2.PageSpec, &page2); err != nil {
		t.Fatalf("unmarshal pageSpec: %v", err)
	}
	if len(page2.ComponentTemplates) != 0 {
		t.Fatalf("componentTemplates should be empty, got %+v", page2.ComponentTemplates)
	}
	if strings.Contains(string(proposal2.PageSpec), "componentTemplates") {
		t.Fatal("nil snapshots must not emit the componentTemplates field")
	}
}

// Declarative timeout contract round-trip: input TimeoutMs -> stored readable in the contract column (the execution layer wiring depends on it).
func TestContractTimeoutMsRoundTrip(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/meta.db"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	testdb.CloseOnCleanup(t, db)
	if err := db.AutoMigrate(&model.FunctionContract{}); err != nil {
		t.Fatal(err)
	}
	svc := NewContractService(db)
	ctx := context.Background()

	if err := svc.RebuildContractFromFunctionMeta(ctx, "demo", "prod", "openapi", spec.FunctionContractInput{
		ID: "player.ban", Resource: "player", Capability: "update", Execution: "sync",
		Enabled: true, TimeoutMs: 25000,
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RebuildContractFromFunctionMeta(ctx, "demo", "prod", "openapi", spec.FunctionContractInput{
		ID: "player.query", Resource: "player", Capability: "item_query", Execution: "sync",
		Enabled: true, // not declared -> 0
	}); err != nil {
		t.Fatal(err)
	}

	contractModel := model.NewFunctionContractModel(db)
	withTimeout, err := contractModel.FindByScopeAndFunctionID(ctx, "demo", "prod", "player.ban")
	if err != nil {
		t.Fatal(err)
	}
	if withTimeout.TimeoutMs != 25000 {
		t.Fatalf("timeout_ms = %d, want 25000", withTimeout.TimeoutMs)
	}
	without, err := contractModel.FindByScopeAndFunctionID(ctx, "demo", "prod", "player.query")
	if err != nil {
		t.Fatal(err)
	}
	if without.TimeoutMs != 0 {
		t.Fatalf("undeclared timeout_ms = %d, want 0", without.TimeoutMs)
	}

	// Declare again (re-registration overrides): the clamped value is updated in storage
	if err := svc.RebuildContractFromFunctionMeta(ctx, "demo", "prod", "openapi", spec.FunctionContractInput{
		ID: "player.ban", Resource: "player", Capability: "update", Execution: "sync",
		Enabled: true, TimeoutMs: 300000, // out of range -> 60000
	}); err != nil {
		t.Fatal(err)
	}
	withTimeout, err = contractModel.FindByScopeAndFunctionID(ctx, "demo", "prod", "player.ban")
	if err != nil {
		t.Fatal(err)
	}
	if withTimeout.TimeoutMs != 60000 {
		t.Fatalf("clamped timeout_ms = %d, want 60000", withTimeout.TimeoutMs)
	}
}

// timeoutMsToInt32: the narrowing conversion is explicitly bounded (CodeQL go/incorrect-integer-conversion).
func TestTimeoutMsToInt32Bounds(t *testing.T) {
	if got := timeoutMsToInt32(-5); got != 0 {
		t.Fatalf("negative = %d, want 0", got)
	}
	if got := timeoutMsToInt32(25000); got != 25000 {
		t.Fatalf("normal = %d, want 25000", got)
	}
	if got := timeoutMsToInt32(1 << 40); got != math.MaxInt32 {
		t.Fatalf("overflow = %d, want MaxInt32", got)
	}
}

// TestCreateCompositeProposal_CascadePolicyPassthrough U9 cascade failure policy:
// cascadePolicy must pass through to the generated spec (fn sections via the generator, static
// sections placed in the service) -- the renderer handles upstream refreshOn failures per policy;
// dropping it makes downstream fall back to the default pause and the editor round-trip lose the config.
func TestCreateCompositeProposal_CascadePolicyPassthrough(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/cascade-policy.db"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	testdb.CloseOnCleanup(t, db)
	if err := db.AutoMigrate(
		&model.FunctionContract{},
		&model.CapabilitySemantics{},
		&model.PageProposal{},
		&model.PageProposalVersion{},
		&model.TermDictionary{},
		&model.ResourceCapability{},
		&model.CapabilitySemanticVersion{},
		&model.BlockedProposalIssue{},
	); err != nil {
		t.Fatal(err)
	}
	svc := NewContractService(db)

	ctx := context.Background()
	if err := svc.RebuildContractFromFunctionMeta(ctx, "demo_game", "development", "agent-1", spec.FunctionContractInput{ID: "player.get", Resource: "player", Capability: "item_query", Execution: "sync", Enabled: true, InputSchema: `{"type":"object","properties":{"id":{"type":"string"}}}`, OutputSchema: `{"type":"object","properties":{"player":{"type":"object"}}}`}); err != nil {
		t.Fatal(err)
	}

	proposal, err := svc.CreateCompositeProposal(ctx, "demo_game", "development", "composite--cascade-policy", []CompositeSectionRequest{
		{
			Key: "player.get", FunctionID: "player.get", View: "fields",
			CascadePolicy: spec.CascadePolicyKeep,
		},
		{
			Key: "filter-panel", Static: true, View: "form", Title: "筛选",
			Form: &spec.FormPresentationSpec{JSONSchema: spec.JSONSchema(`{"type":"object","properties":{"mode":{"type":"string"}}}`)},
		},
	}, nil)
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}

	var page spec.PageSpec
	if err := jsonUnmarshalV9(proposal.PageSpec, &page); err != nil {
		t.Fatalf("unmarshal pageSpec: %v", err)
	}
	byKey := map[string]spec.CompositeSection{}
	for _, s := range page.Composite.Sections {
		byKey[s.Key] = s
	}
	if got := byKey["player.get"].CascadePolicy; got != spec.CascadePolicyKeep {
		t.Fatalf("fn section cascadePolicy = %q, want keep", got)
	}
	// Not declared -> empty (the renderer falls back to pause by default)
	if got := byKey["filter-panel"].CascadePolicy; got != "" {
		t.Fatalf("static section cascadePolicy = %q, want empty (default pause)", got)
	}
}

// TestCreateCompositeProposal_PaginationPassthrough: the request DTO's explicit pagination config
// must reach the generated spec's section table.pagination -- if the editor's server-side paging
// switch is dropped at this hop, the published table never gets the pagination config.
func TestCreateCompositeProposal_PaginationPassthrough(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/pagination.db"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	testdb.CloseOnCleanup(t, db)
	if err := db.AutoMigrate(
		&model.FunctionContract{},
		&model.CapabilitySemantics{},
		&model.PageProposal{},
		&model.PageProposalVersion{},
		&model.TermDictionary{},
		&model.ResourceCapability{},
		&model.CapabilitySemanticVersion{},
		&model.BlockedProposalIssue{},
	); err != nil {
		t.Fatal(err)
	}
	svc := NewContractService(db)

	ctx := context.Background()
	if err := svc.RebuildContractFromFunctionMeta(ctx, "demo_game", "development", "agent-1", spec.FunctionContractInput{ID: "player.list", Resource: "player", Capability: "collection_query", Execution: "sync", Enabled: true, InputSchema: `{"type":"object","properties":{"page":{"type":"integer"},"pageSize":{"type":"integer"}}}`, OutputSchema: `{"type":"object","properties":{"items":{"type":"array"},"total":{"type":"integer"}}}`}); err != nil {
		t.Fatal(err)
	}

	proposal, err := svc.CreateCompositeProposal(ctx, "demo_game", "development", "composite--pagination-pass", []CompositeSectionRequest{
		{
			FunctionID: "player.list",
			View:       "table",
			Pagination: &spec.PaginationSpec{Enabled: true, DefaultSize: 10, PageSizes: []int{10, 20, 50}},
		},
		{FunctionID: "player.list", View: "table", Key: "player.plain"},
	}, nil)
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}

	var page spec.PageSpec
	if err := jsonUnmarshalV9(proposal.PageSpec, &page); err != nil {
		t.Fatalf("unmarshal pageSpec: %v", err)
	}
	byKey := map[string]spec.CompositeSection{}
	for _, s := range page.Composite.Sections {
		byKey[s.Key] = s
	}
	pg := byKey["player.list"].Table.Pagination
	if pg == nil || !pg.Enabled {
		t.Fatalf("pagination lost in generated spec: %+v", byKey["player.list"].Table)
	}
	if pg.DefaultSize != 10 || len(pg.PageSizes) != 3 || pg.PageSizes[2] != 50 {
		t.Fatalf("pagination detail mismatch: %+v", pg)
	}
	// Not configured -> the composite page does not derive it and keeps it off
	if pg := byKey["player.plain"].Table.Pagination; pg != nil {
		t.Fatalf("unconfigured table must not carry pagination: %+v", pg)
	}
}
