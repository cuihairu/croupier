package generator

import (
	"encoding/json"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/dbenum"
	"github.com/cuihairu/croupier/internal/model"
)

// Composite page: multiple function sections + page_state linkage + selector skeleton.
func TestGenerateCompositePage_Sections(t *testing.T) {
	contracts := []*model.FunctionContract{
		{
			Model:        gorm.Model{ID: 101},
			FunctionID:   "player.get",
			ResourceKey:  "player",
			Capability:   dbenum.CapabilityItemQuery,
			Execution:    string(spec.FunctionExecutionSync),
			Enabled:      true,
			InputSchema:  model.JSON(`{"type":"object","properties":{"id":{"type":"string"}},"required":["id"]}`),
			OutputSchema: model.JSON(`{"type":"object","properties":{"player":{"type":"object"},"gold":{"type":"integer"}}}`),
		},
		{
			Model:        gorm.Model{ID: 301},
			FunctionID:   "order.list",
			ResourceKey:  "order",
			Capability:   dbenum.CapabilityCollectionQuery,
			Execution:    string(spec.FunctionExecutionSync),
			Enabled:      true,
			InputSchema:  model.JSON(`{"type":"object","properties":{"playerId":{"type":"string"}},"required":["playerId"]}`),
			OutputSchema: model.JSON(`{"type":"object","properties":{"items":{"type":"array"},"total":{"type":"integer"}}}`),
		},
	}
	gen, ok := GenerateCompositePage("composite--player-overview", []CompositeSectionInput{
		{FunctionID: "player.get", View: "fields", AutoRun: false},
		{FunctionID: "order.list", View: "table", RefreshOn: []string{"player.get"}},
	}, contracts, DefaultGenerateOptions())
	if !ok {
		t.Fatal("should generate")
	}
	if gen.Type != spec.PageTypeComposite || len(gen.Composite.Sections) != 2 {
		t.Fatalf("sections = %+v", gen.Composite)
	}
	// bindings map to section keys
	byID := map[string]spec.PageFunctionBinding{}
	for _, b := range gen.Bindings {
		byID[b.ID] = b
	}
	if _, ok := byID["player.get"]; !ok {
		t.Fatalf("expected binding player.get, got %v", byID)
	}
	// required inputs default to the form same-name path (on section execution the renderer only sends context.form)
	get := byID["player.get"]
	found := false
	for _, a := range get.Selectors.Input.Assignments {
		if a.Target == "/id" && a.Source.Kind == spec.SourceForm && a.Source.Path == "/id" {
			found = true
		}
	}
	if !found {
		t.Fatalf("player.get required input should map form same-name pointer, got %+v", get.Selectors)
	}
	// output writes the stateKey (for downstream consumption)
	list := byID["order.list"]
	if len(list.Selectors.Output) == 0 || list.Selectors.Output[0].StateKey != "order.list" {
		t.Fatalf("output should write stateKey=order.list, got %+v", list.Selectors.Output)
	}
	// missing-function diagnostics
	if !strings.Contains(gen.Composite.Sections[1].Key, "order") {
		t.Fatalf("section key unexpected: %s", gen.Composite.Sections[1].Key)
	}
}

// All functions missing -> false.
func TestGenerateCompositePage_AllMissing(t *testing.T) {
	if _, ok := GenerateCompositePage("x", []CompositeSectionInput{{FunctionID: "nope"}}, nil, DefaultGenerateOptions()); ok {
		t.Fatal("all missing should not generate")
	}
}

// TestCompositeRowActionsSurviveListView: row actions must be filled back in after
// buildListView rebuilds section.Table — the previous order was reversed and persisted
// rowActions as null (seen in production, T4.5: proposal spec table.rowActions lost).
func TestCompositeRowActionsSurviveListView(t *testing.T) {
	contracts := []*model.FunctionContract{
		{
			FunctionID:   "player.list",
			ResourceKey:  "player",
			Capability:   dbenum.CapabilityCollectionQuery,
			Execution:    string(spec.FunctionExecutionSync),
			InputSchema:  model.JSON(`{"type":"object","properties":{"playerId":{"type":"string"}}}`),
			OutputSchema: model.JSON(`{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"uid":{"type":"string"},"gold":{"type":"number"}},"required":["uid"]}},"total":{"type":"integer"}}}`),
		},
	}
	inputs := []CompositeSectionInput{{
		FunctionID: "player.list",
		View:       "table",
		RowActions: []CompositeRowActionInput{{
			Label:         "发邮件",
			TargetSection: "mail.send",
			Params:        map[string]string{"playerId": "uid"},
		}},
	}}
	generated, ok := GenerateCompositePage("k", inputs, contracts, DefaultGenerateOptions())
	if !ok {
		t.Fatal("generate failed")
	}
	sec := generated.Composite.Sections[0]
	if len(sec.Table.Columns) == 0 {
		t.Fatal("columns lost after rowActions fix")
	}
	if len(sec.Table.RowActions) != 1 {
		t.Fatalf("rowActions lost: %+v", sec.Table)
	}
	if sec.Table.RowActions[0].Params["playerId"] != "uid" {
		t.Fatalf("params lost: %+v", sec.Table.RowActions[0])
	}
}

func TestCompositeColumnsOverrideKeepsSelectionAndOrder(t *testing.T) {
	contracts := []*model.FunctionContract{{
		FunctionID:   "player.list",
		ResourceKey:  "player",
		Capability:   dbenum.CapabilityCollectionQuery,
		Execution:    string(spec.FunctionExecutionSync),
		OutputSchema: model.JSON(`{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"uid":{"type":"string"},"gold":{"type":"number"},"nickname":{"type":"string"}}}},"total":{"type":"integer"}}}`),
	}}
	inputs := []CompositeSectionInput{{
		FunctionID: "player.list",
		View:       "table",
		Columns:    []string{"gold", "uid"},
	}}
	generated, ok := GenerateCompositePage("k", inputs, contracts, DefaultGenerateOptions())
	if !ok {
		t.Fatal("generate failed")
	}
	columns := generated.Composite.Sections[0].Table.Columns
	if len(columns) != 2 || columns[0].Key != "gold" || columns[1].Key != "uid" {
		t.Fatalf("columns not preserved: %+v", columns)
	}

	inputs[0].Columns = []string{}
	generated, ok = GenerateCompositePage("k", inputs, contracts, DefaultGenerateOptions())
	if !ok {
		t.Fatal("generate failed")
	}
	if columns = generated.Composite.Sections[0].Table.Columns; len(columns) != 0 {
		t.Fatalf("empty override not preserved: %+v", columns)
	}

	inputs[0].Columns = nil
	generated, ok = GenerateCompositePage("k", inputs, contracts, DefaultGenerateOptions())
	if !ok {
		t.Fatal("generate failed")
	}
	if columns = generated.Composite.Sections[0].Table.Columns; len(columns) == 0 {
		t.Fatal("nil override should keep contract columns")
	}
}

// TestCompositeTabPassthrough: V2 tab container — display=tab and group/tab pass through from
// Input to the published spec (Tab wraps the system default language LocalizedText, like Title).
func TestCompositeTabPassthrough(t *testing.T) {
	contracts := []*model.FunctionContract{
		{
			FunctionID:   "player.list",
			ResourceKey:  "player",
			Capability:   dbenum.CapabilityCollectionQuery,
			Execution:    string(spec.FunctionExecutionSync),
			InputSchema:  model.JSON(`{"type":"object","properties":{"playerId":{"type":"string"}}}`),
			OutputSchema: model.JSON(`{"type":"object","properties":{"items":{"type":"array","items":{"type":"object"}},"total":{"type":"integer"}}}`),
		},
	}
	inputs := []CompositeSectionInput{
		{FunctionID: "player.list", View: "table", Display: "tab", Group: "mainTabs", Tab: "列表页"},
		{FunctionID: "player.list", View: "table", Key: "vip.rank", Display: "tab", Group: "mainTabs", Tab: "VIP 页"},
	}
	generated, ok := GenerateCompositePage("k", inputs, contracts, DefaultGenerateOptions())
	if !ok {
		t.Fatal("generate failed")
	}
	for _, sec := range generated.Composite.Sections {
		if sec.Display != "tab" {
			t.Fatalf("display = %q, want tab (section %s)", sec.Display, sec.Key)
		}
		if sec.Group != "mainTabs" {
			t.Fatalf("group = %q, want mainTabs (section %s)", sec.Group, sec.Key)
		}
		want := "列表页"
		if sec.Key == "vip.rank" {
			want = "VIP 页"
		}
		if got := sec.Tab["zh-CN"]; got != want {
			t.Fatalf("tab = %q, want %q (section %s)", got, want, sec.Key)
		}
	}
}

// TestCompositeCardTitlePassthrough #94 card groups: display=card and group/cardTitle
// pass through from Input to the published spec (CardTitle wraps the system default
// language LocalizedText, like Tab); sections without cardTitle do not carry the field.
func TestCompositeCardTitlePassthrough(t *testing.T) {
	contracts := []*model.FunctionContract{
		{
			FunctionID:   "player.list",
			ResourceKey:  "player",
			Capability:   dbenum.CapabilityCollectionQuery,
			Execution:    string(spec.FunctionExecutionSync),
			InputSchema:  model.JSON(`{"type":"object","properties":{"playerId":{"type":"string"}}}`),
			OutputSchema: model.JSON(`{"type":"object","properties":{"items":{"type":"array","items":{"type":"object"}},"total":{"type":"integer"}}}`),
		},
	}
	inputs := []CompositeSectionInput{
		{FunctionID: "player.list", View: "table", Display: "card", Group: "vip-zone", CardTitle: "VIP 专区"},
		{FunctionID: "player.list", View: "table", Key: "vip.detail", Display: "card", Group: "vip-zone"},
	}
	generated, ok := GenerateCompositePage("k", inputs, contracts, DefaultGenerateOptions())
	if !ok {
		t.Fatal("generate failed")
	}
	for _, sec := range generated.Composite.Sections {
		if sec.Display != "card" {
			t.Fatalf("display = %q, want card (section %s)", sec.Display, sec.Key)
		}
		if sec.Group != "vip-zone" {
			t.Fatalf("group = %q, want vip-zone (section %s)", sec.Group, sec.Key)
		}
		if sec.Key == "vip.detail" {
			if len(sec.CardTitle) != 0 {
				t.Fatalf("cardTitle should be absent, got %q (section %s)", sec.CardTitle["zh-CN"], sec.Key)
			}
			continue
		}
		if got := sec.CardTitle["zh-CN"]; got != "VIP 专区" {
			t.Fatalf("cardTitle = %q, want VIP 专区 (section %s)", got, sec.Key)
		}
	}
}

// TestCompositeEventsChainPassthrough: V3.2 — event bindings and action chains (incl. params)
// pass through from Input to the published spec.
func TestCompositeEventsChainPassthrough(t *testing.T) {
	contracts := []*model.FunctionContract{
		{
			FunctionID:   "player.list",
			ResourceKey:  "player",
			Capability:   dbenum.CapabilityCollectionQuery,
			Execution:    string(spec.FunctionExecutionSync),
			InputSchema:  model.JSON(`{"type":"object","properties":{"playerId":{"type":"string"}}}`),
			OutputSchema: model.JSON(`{"type":"object","properties":{"items":{"type":"array","items":{"type":"object"}},"total":{"type":"integer"}}}`),
		},
	}
	inputs := []CompositeSectionInput{{
		FunctionID: "player.list",
		View:       "table",
		Group:      "",
		Events: []spec.CompositeEventBinding{{
			Event:  "rowClick",
			Action: spec.CompositeActionStep{Kind: "openModal", Target: "modal-g1"},
			Chain: []spec.CompositeActionStep{{
				Kind:   "navigate",
				Params: map[string]string{"url": "/docs"},
			}},
		}},
		RowActions: []CompositeRowActionInput{{
			Label:         "行操作",
			TargetSection: "modal-g1",
			Chain: []spec.CompositeActionStep{{
				Kind:   "runBinding",
				Target: "player.list",
				Params: map[string]string{"playerId": "row.uid"},
			}},
		}},
	}}
	generated, ok := GenerateCompositePage("k", inputs, contracts, DefaultGenerateOptions())
	if !ok {
		t.Fatal("generate failed")
	}
	sec := generated.Composite.Sections[0]
	// Events passthrough
	if len(sec.Events) != 1 || sec.Events[0].Event != "rowClick" {
		t.Fatalf("events passthrough lost: %+v", sec.Events)
	}
	if sec.Events[0].Action.Kind != "openModal" || sec.Events[0].Action.Target != "modal-g1" {
		t.Fatalf("event action lost: %+v", sec.Events[0].Action)
	}
	if sec.Events[0].Chain[0].Params["url"] != "/docs" {
		t.Fatalf("event chain params lost: %+v", sec.Events[0].Chain)
	}
	// row action chain params passthrough
	ra := sec.Table.RowActions[0]
	if len(ra.Chain) != 1 || ra.Chain[0].Params["playerId"] != "row.uid" {
		t.Fatalf("rowAction chain params lost: %+v", ra.Chain)
	}
}

// TestCompositeVisibleWhenPassthrough: U10 section-level conditional visibility — visibleWhen
// passes through from Input to the published spec (consumed by renderer sectionVisible; dropping it disables the condition).
func TestCompositeVisibleWhenPassthrough(t *testing.T) {
	contracts := []*model.FunctionContract{
		{
			FunctionID:   "player.list",
			ResourceKey:  "player",
			Capability:   dbenum.CapabilityCollectionQuery,
			Execution:    string(spec.FunctionExecutionSync),
			InputSchema:  model.JSON(`{"type":"object","properties":{"playerId":{"type":"string"}}}`),
			OutputSchema: model.JSON(`{"type":"object","properties":{"items":{"type":"array","items":{"type":"object"}},"total":{"type":"integer"}}}`),
		},
	}
	cond := &spec.ConditionSpec{
		Kind:  "equals",
		Key:   "filter-panel",
		Path:  "/values/mode",
		Value: json.RawMessage(`"advanced"`),
	}
	inputs := []CompositeSectionInput{
		{FunctionID: "player.list", View: "table", VisibleWhen: cond},
		{FunctionID: "player.list", View: "table", Key: "vip.rank"},
	}
	generated, ok := GenerateCompositePage("k", inputs, contracts, DefaultGenerateOptions())
	if !ok {
		t.Fatal("generate failed")
	}
	byKey := map[string]spec.CompositeSection{}
	for _, sec := range generated.Composite.Sections {
		byKey[sec.Key] = sec
	}
	got := byKey["player.list"].VisibleWhen
	if got == nil {
		t.Fatal("visibleWhen lost")
	}
	if got.Kind != "equals" || got.Key != "filter-panel" || got.Path != "/values/mode" || string(got.Value) != `"advanced"` {
		t.Fatalf("visibleWhen wrong: %+v", got)
	}
	if byKey["vip.rank"].VisibleWhen != nil {
		t.Fatalf("unconditional section should not carry visibleWhen: %+v", byKey["vip.rank"].VisibleWhen)
	}
}

// Explicit pagination passthrough: when the editor enables server-side pagination for a published
// table it lands in section table.pagination; with no config the composite page does not infer or guess, keeping nil (off).
func TestCompositePaginationExplicitPassthrough(t *testing.T) {
	contracts := []*model.FunctionContract{
		{
			Model:        gorm.Model{ID: 401},
			FunctionID:   "player.list",
			ResourceKey:  "player",
			Capability:   dbenum.CapabilityCollectionQuery,
			Execution:    string(spec.FunctionExecutionSync),
			Enabled:      true,
			InputSchema:  model.JSON(`{"type":"object","properties":{"page":{"type":"integer"},"pageSize":{"type":"integer"}}}`),
			OutputSchema: model.JSON(`{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"uid":{"type":"string"}}}},"total":{"type":"integer"}}}`),
		},
	}
	gen, ok := GenerateCompositePage("composite--player-list", []CompositeSectionInput{
		{
			FunctionID: "player.list",
			View:       "table",
			Pagination: &spec.PaginationSpec{Enabled: true, DefaultSize: 10, PageSizes: []int{10, 20, 50}},
		},
	}, contracts, DefaultGenerateOptions())
	if !ok {
		t.Fatal("generate failed")
	}
	if len(gen.Composite.Sections) != 1 || gen.Composite.Sections[0].Table == nil {
		t.Fatalf("single table section expected, got %+v", gen.Composite.Sections)
	}
	pg := gen.Composite.Sections[0].Table.Pagination
	if pg == nil {
		t.Fatal("explicit pagination not applied")
	}
	if !pg.Enabled || pg.DefaultSize != 10 || len(pg.PageSizes) != 3 || pg.PageSizes[2] != 50 {
		t.Fatalf("explicit pagination mismatch: %+v", pg)
	}

	// Unconfigured: pagination is not inferred (the composite page has no resource semantic context) and stays off.
	off, ok := GenerateCompositePage("composite--player-list-plain", []CompositeSectionInput{
		{FunctionID: "player.list", View: "table"},
	}, contracts, DefaultGenerateOptions())
	if !ok {
		t.Fatal("generate failed")
	}
	if pg := off.Composite.Sections[0].Table.Pagination; pg != nil {
		t.Fatalf("no explicit config must stay nil: %+v", pg)
	}
}

// Explicit row selection passthrough: when the editor enables multi-select for a published
// table it lands in section table.selection; with no config the composite page does not infer or guess, keeping nil (published state keeps single select).
func TestCompositeSelectionExplicitPassthrough(t *testing.T) {
	contracts := []*model.FunctionContract{
		{
			Model:        gorm.Model{ID: 402},
			FunctionID:   "player.list",
			ResourceKey:  "player",
			Capability:   dbenum.CapabilityCollectionQuery,
			Execution:    string(spec.FunctionExecutionSync),
			Enabled:      true,
			InputSchema:  model.JSON(`{"type":"object","properties":{"page":{"type":"integer"}}}`),
			OutputSchema: model.JSON(`{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"uid":{"type":"string"}}}},"total":{"type":"integer"}}}`),
		},
	}
	gen, ok := GenerateCompositePage("composite--player-list-sel", []CompositeSectionInput{
		{
			FunctionID: "player.list",
			View:       "table",
			Selection:  &spec.CompositeSelectionSpec{Multiple: true, IdentityKey: "uid"},
		},
	}, contracts, DefaultGenerateOptions())
	if !ok {
		t.Fatal("generate failed")
	}
	if len(gen.Composite.Sections) != 1 || gen.Composite.Sections[0].Table == nil {
		t.Fatalf("single table section expected, got %+v", gen.Composite.Sections)
	}
	sel := gen.Composite.Sections[0].Table.Selection
	if sel == nil {
		t.Fatal("explicit selection not applied")
	}
	if !sel.Multiple || sel.IdentityKey != "uid" {
		t.Fatalf("explicit selection mismatch: %+v", sel)
	}

	// Unconfigured: row selection is not inferred (the composite page has no resource semantic context) and stays nil.
	off, ok := GenerateCompositePage("composite--player-list-nosel", []CompositeSectionInput{
		{FunctionID: "player.list", View: "table"},
	}, contracts, DefaultGenerateOptions())
	if !ok {
		t.Fatal("generate failed")
	}
	if sel := off.Composite.Sections[0].Table.Selection; sel != nil {
		t.Fatalf("no explicit config must stay nil: %+v", sel)
	}
}

// D3 column sorting: number/datetime columns are mechanically marked sortable by data type (no resource semantic
// context needed), string columns are not — sorting is an order property of the column data type, not business-semantic inference.
func TestCompositeColumnSortableInference(t *testing.T) {
	contracts := []*model.FunctionContract{
		{
			Model:        gorm.Model{ID: 501},
			FunctionID:   "player.list",
			ResourceKey:  "player",
			Capability:   dbenum.CapabilityCollectionQuery,
			Execution:    string(spec.FunctionExecutionSync),
			Enabled:      true,
			OutputSchema: model.JSON(`{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"uid":{"type":"string"},"nickname":{"type":"string"},"level":{"type":"number"},"createdAt":{"type":"string","format":"date-time"}}}}}}`),
		},
	}
	gen, ok := GenerateCompositePage("composite--player-list-sort", []CompositeSectionInput{
		{FunctionID: "player.list", View: "table"},
	}, contracts, DefaultGenerateOptions())
	if !ok {
		t.Fatal("generate failed")
	}
	if len(gen.Composite.Sections) != 1 || gen.Composite.Sections[0].Table == nil {
		t.Fatalf("single table section expected, got %+v", gen.Composite.Sections)
	}
	byKey := map[string]spec.ColumnSpec{}
	for _, c := range gen.Composite.Sections[0].Table.Columns {
		byKey[c.Key] = c
	}
	if !byKey["level"].Sortable {
		t.Fatalf("number column must be sortable: %+v", byKey["level"])
	}
	if !byKey["createdAt"].Sortable {
		t.Fatalf("datetime column must be sortable: %+v", byKey["createdAt"])
	}
	if byKey["uid"].Sortable {
		t.Fatalf("string identity column must not be sortable: %+v", byKey["uid"])
	}
	if byKey["nickname"].Sortable {
		t.Fatalf("string column must not be sortable: %+v", byKey["nickname"])
	}
}
