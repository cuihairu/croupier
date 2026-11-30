package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"strings"

	"github.com/cuihairu/croupier/internal/common/errorx"
	"github.com/cuihairu/croupier/internal/dashboard/generator"
	"github.com/cuihairu/croupier/internal/dashboard/spec"
	"github.com/cuihairu/croupier/internal/model"
	"gorm.io/gorm"
)

// CreateCompositeProposal manually creates a composite page proposal: each section
// picks one function (any resource) plus a view form and cascade declarations, generating
// a free-form composite page proposal into the ProposalInbox -- sections link via
// page_state (selecting a player cascades a refresh of orders/inventory, etc.).
func (s *ContractService) CreateCompositeProposal(
	ctx context.Context,
	gameID, env, pageKey string,
	sections []CompositeSectionRequest,
	componentTemplates []spec.ComponentTemplateUsage,
) (proposal *model.PageProposal, err error) {
	// Composite page creation path rework -- panics become explicit errors (with stack)
	// returned to the frontend, avoiding a bare 500 with no diagnostics. BuildCompositePageSpec
	// self-guards the generation part; this guards the upsertGeneratedProposal persistence part (nil model and other deterministic nil pointers).
	defer func() {
		if r := recover(); r != nil {
			slog.Error("CreateCompositeProposal panic", "recover", r, "stack", string(debug.Stack()))
			err = fmt.Errorf("internal error creating composite page: %v", r)
		}
	}()
	generated, contracts, err := s.BuildCompositePageSpec(ctx, gameID, env, pageKey, sections, componentTemplates)
	if err != nil {
		return nil, err
	}
	proposalKey := compositeProposalKey(pageKey)
	if err := s.upsertGeneratedProposal(ctx, gameID, env, proposalKey, nil, contracts, generated); err != nil {
		return nil, err
	}
	return s.proposalModel.FindByScopeAndKey(ctx, gameID, env, proposalKey)
}

// sectionValidationErrors: composite section input validation failure -> a structured
// 400 (error=validation_failed + details). details are keyed by request body wire
// field paths (sections[<i>].key etc.) so the preview/save entries can inline each
// cause into the diagnostics list instead of one vague message the frontend cannot locate.
func sectionValidationErrors(message string, details map[string]any) error {
	return errorx.NewBadRequestWithCode("validation_failed", message, details)
}

// sectionPath builds the section input field path, matching the request body wire shape.
func sectionPath(index int, field string) string {
	if field == "" {
		return fmt.Sprintf("sections[%d]", index)
	}
	return fmt.Sprintf("sections[%d].%s", index, field)
}

// diagnosticsToDetails maps generated diagnostics -> details (field as key, message as value,
// falling back to the diagnostic code when field is empty).
func diagnosticsToDetails(diagnostics []spec.Diagnostic) map[string]any {
	details := map[string]any{}
	for _, d := range diagnostics {
		key := strings.TrimSpace(d.Field)
		if key == "" {
			key = d.Code
		}
		if key == "" {
			continue
		}
		details[key] = d.Message
	}
	return details
}

// BuildCompositePageSpec generates the composite page PageSpec without persisting it:
// consumed by editor live preview and shares one generation chain with "save -> publish" --
// section contract resolution, static section interleaving, template snapshot and publish-level
// selector validation are all shared, so preview output matches proposal/publish output field by field. Read-only side effects only (function contract and term dictionary lookups); it creates no proposal/draft/audit.
// Returns the generated artifact (including quality/diagnostics) and the contracts that participated, for the persistence part to reuse.
func (s *ContractService) BuildCompositePageSpec(
	ctx context.Context,
	gameID, env, pageKey string,
	sections []CompositeSectionRequest,
	componentTemplates []spec.ComponentTemplateUsage,
) (generated spec.GeneratedPageSpec, contracts []*model.FunctionContract, err error) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("BuildCompositePageSpec panic", "recover", r, "stack", string(debug.Stack()))
			err = fmt.Errorf("internal error building composite page: %v", r)
		}
	}()

	gameID = strings.TrimSpace(gameID)
	env = strings.TrimSpace(env)
	pageKey = strings.TrimSpace(pageKey)
	// Upload-as-page (D1): a single-section (single-function) composite page is valid -- only a non-empty pageKey is required.
	if pageKey == "" {
		return spec.GeneratedPageSpec{}, nil, sectionValidationErrors("pageKey is required", map[string]any{"pageKey": "pageKey is required"})
	}

	inputs := make([]generator.CompositeSectionInput, 0, len(sections))
	staticSections := make([]spec.CompositeSection, 0)
	// Position of each static section in the input stream (the number of non-static inputs
	// before it) -- after generation, merge interleaved at this position to keep the input order such as "constant form first".
	staticPos := make([]int, 0)
	genCount := 0
	seenKey := map[string]bool{}
	contractCache := map[string]*model.FunctionContract{}
	for i, sec := range sections {
		key := strings.TrimSpace(sec.Key)
		if sec.Static {
			// Constant form: no contract lookup, no binding generation; the form schema is passed through by the editor.
			if key == "" {
				return spec.GeneratedPageSpec{}, nil, sectionValidationErrors("static section requires key", map[string]any{sectionPath(i, "key"): "static section requires key"})
			}
			if seenKey[key] {
				msg := fmt.Sprintf("duplicate section key %q", key)
				return spec.GeneratedPageSpec{}, nil, sectionValidationErrors(msg, map[string]any{sectionPath(i, "key"): msg})
			}
			seenKey[key] = true
			if sec.Form == nil || len(sec.Form.JSONSchema) == 0 {
				return spec.GeneratedPageSpec{}, nil, sectionValidationErrors(fmt.Sprintf("static section %q requires form.jsonSchema", key), map[string]any{sectionPath(i, "form.jsonSchema"): "static section requires form.jsonSchema"})
			}
			section := spec.CompositeSection{
				Key:       key,
				View:      "form",
				Title:     spec.LocalizedText{"zh-CN": strings.TrimSpace(sec.Title)},
				Span:      sec.Span,
				AutoRun:   false,
				RefreshOn: sec.RefreshOn,
				Static:    true,
				Form:      sec.Form,
				// Dialog/tab/card annotations pass through (display=tab renders the same group into one
				// Tabs with tab aggregated to the matching page; display=card renders the same group into
				// one card) -- static sections bypass the generator, so they must be placed here.
				Display:     sec.Display,
				Group:       sec.Group,
				Tab:         localizedTextOf(sec.Tab),
				CardTitle:   localizedTextOf(sec.CardTitle),
				VisibleWhen: sec.VisibleWhen,
				// Cascade failure policy (U9): static sections do not execute but can be referenced by
				// downstream refreshOn; the field is also passed through to preserve round-trip.
				CascadePolicy: sec.CascadePolicy,
			}
			staticSections = append(staticSections, section)
			staticPos = append(staticPos, genCount)
			continue
		}
		fid := strings.TrimSpace(sec.FunctionID)
		if fid == "" {
			continue
		}
		// Multiple instances of the same function: no longer dropped; they are distinguished
		// uniquely by section key (the same player.list can be dragged into two tables with separate columns/cascades).
		if key == "" {
			key = fid
		}
		if seenKey[key] {
			msg := fmt.Sprintf("duplicate section key %q (同函数多实例请提供不同 key)", key)
			return spec.GeneratedPageSpec{}, nil, sectionValidationErrors(msg, map[string]any{sectionPath(i, "key"): msg})
		}
		seenKey[key] = true
		contract, ok := contractCache[fid]
		if !ok {
			var err error
			contract, err = s.contractModel.FindByScopeAndFunctionID(ctx, gameID, env, fid)
			if err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					// The function referenced by the section has no registered contract: a canvas
					// configuration problem, locatable via sections[i].functionId (DB failures still fall back to 500).
					msg := fmt.Sprintf("function %s contract not found", fid)
					return spec.GeneratedPageSpec{}, nil, sectionValidationErrors(msg, map[string]any{sectionPath(i, "functionId"): msg})
				}
				return spec.GeneratedPageSpec{}, nil, fmt.Errorf("function %s contract not found: %w", fid, err)
			}
			contractCache[fid] = contract
		}
		contracts = append(contracts, contract)
		in := generator.CompositeSectionInput{
			Key: key,
			// Group dialog grouping must pass through: the renderer's openDialog gathers sections of
			// the same group into one dialog (PageRenderer groupOf); once lost the dialog can never
			// open; the tab group name is likewise aggregated into Tabs by the renderer per group.
			Group:       sec.Group,
			FunctionID:  fid,
			View:        sec.View,
			Title:       sec.Title,
			Span:        sec.Span,
			AutoRun:     sec.AutoRun,
			RefreshOn:   sec.RefreshOn,
			Display:     sec.Display,
			Tab:         sec.Tab,
			CardTitle:   sec.CardTitle,
			Columns:     sec.Columns,
			Pagination:  sec.Pagination,
			Selection:   sec.Selection,
			OnSuccess:   sec.OnSuccessRefresh,
			Events:      convEvents(sec.Events),
			VisibleWhen: sec.VisibleWhen,
			// Cascade failure policy (U9): passed through by the editor; the renderer handles upstream failures per policy.
			CascadePolicy: sec.CascadePolicy,
		}
		for _, ra := range sec.RowActions {
			in.RowActions = append(in.RowActions, generator.CompositeRowActionInput{
				Label:         ra.Label,
				TargetSection: ra.TargetSection,
				Params:        ra.Params,
				Danger:        ra.Danger,
				Chain:         convChain(ra.Chain),
			})
		}
		for _, ta := range sec.ToolbarActions {
			in.Toolbar = append(in.Toolbar, generator.CompositeToolbarActionInput{
				Label:         ta.Label,
				TargetSection: ta.TargetSection,
				Params:        ta.Params,
				Danger:        ta.Danger,
				Chain:         convChain(ta.Chain),
			})
		}
		for _, ia := range sec.InputAssignments {
			src := spec.ValueSource{Kind: spec.ValueSourceKind(ia.Kind)}
			switch src.Kind {
			case spec.SourcePageState:
				src.Key = ia.Key
				src.Path = ia.Path
			case spec.SourceRow, spec.SourceForm, spec.SourceDetail:
				src.Path = ia.Path
			case spec.SourceLiteral:
				src.Value = ia.Value
			}
			// U8 transform pass-through: missing this silently drops the default/rename wire compiled
			// by the editor at the proposal entry (the executor never receives the transform).
			src.Transform = ia.Transform
			in.InputAssignments = append(in.InputAssignments, spec.InputAssignment{
				Target: ia.Target,
				Source: src,
			})
		}
		inputs = append(inputs, in)
		genCount++
	}

	opts := generator.DefaultGenerateOptions()
	opts.Terms = s.loadTermDictionary(ctx)
	generated, ok := generator.GenerateCompositePage(pageKey, inputs, contracts, opts)
	if !ok {
		// When the generator rejects (function_missing etc.) the diagnostics already carry the cause
		// and are returned with details; an empty input stream (all static sections or all empty functionId) has no diagnostics, so give this fallback reason.
		details := diagnosticsToDetails(generated.Diagnostics)
		if len(details) == 0 {
			details = map[string]any{"sections": "no functional section to generate (all sections static or functionId empty)"}
		}
		msg := "composite page cannot be generated (see diagnostics)"
		return spec.GeneratedPageSpec{}, nil, sectionValidationErrors(msg, details)
	}
	// Constant form sections (static): they bypass the generator (no contract/binding) and are
	// merged interleaved into the generated sections at their original input-stream position --
	// static-first inputs must not be appended to the page tail; the form schema is defined at editor design time and passed through.
	if len(staticSections) > 0 {
		// GenerateCompositePage's only success return always constructs
		// Composite: &spec.CompositePageSpec{...} (ok=false already returned an error above),
		// so the old Composite==nil defensive branch was dead code and has been removed.
		gen := generated.Composite.Sections
		merged := make([]spec.CompositeSection, 0, len(gen)+len(staticSections))
		gi := 0
		for i, s := range staticSections {
			// Take the generated sections before this static position first (the generator keeps input
			// order; the gi bound converges naturally when function_missing skips items)
			for gi < staticPos[i] && gi < len(gen) {
				merged = append(merged, gen[gi])
				gi++
			}
			merged = append(merged, s)
		}
		merged = append(merged, gen[gi:]...)
		generated.Composite.Sections = merged
	}
	// Page-level template snapshot (U11 update reminder): the key+digest registered by the
	// editor passes through into PageSpec as-is and stays JSON-persisted across proposal -> draft -> publish (used for read-back comparison, not validation).
	if len(componentTemplates) > 0 {
		seenTpl := map[string]bool{}
		normalized := make([]spec.ComponentTemplateUsage, 0, len(componentTemplates))
		for _, usage := range componentTemplates {
			key := strings.TrimSpace(usage.Key)
			if key == "" || seenTpl[key] {
				continue
			}
			seenTpl[key] = true
			normalized = append(normalized, spec.ComponentTemplateUsage{Key: key, Digest: strings.TrimSpace(usage.Digest)})
		}
		if len(normalized) > 0 {
			generated.ComponentTemplates = normalized
		}
	}
	// Unified validation rule (single rule source): proposal creation immediately runs the
	// publish-level selector validation -- the same hard gate as AcceptAndPublishProposal,
	// sharing CollectBindingSelectorIssues. Violations surface up front as error-level
	// diagnostics (visible as Proposal Inbox "needs attention") and quality degrades to needs_review; "save looked publishable, publish then 422" no longer happens.
	if issues := CollectBindingSelectorIssues(FunctionSpecsFromContracts(contracts), generated.PageSpec); len(issues) > 0 {
		for field, message := range issues {
			generated.Diagnostics = append(generated.Diagnostics, spec.Diagnostic{
				Code:     "publish_validation_failed",
				Severity: spec.SeverityError,
				Message:  message,
				Field:    field,
			})
		}
		generated.Quality = spec.GeneratedPageQualityNeedsReview
	}
	return generated, contracts, nil
}

// CompositeSectionRequest is one composite page section input.
type CompositeSectionRequest struct {
	// Key is the section's unique identifier (required to distinguish multiple instances of the same function; defaults to the function id).
	Key        string   `json:"key,omitempty"`
	FunctionID string   `json:"functionId"`
	View       string   `json:"view"` // table|fields|form|actions|toolbar (empty = derived from capabilities)
	Title      string   `json:"title,omitempty"`
	Span       int      `json:"span,omitempty"`
	AutoRun    bool     `json:"autoRun,omitempty"`
	RefreshOn  []string `json:"refreshOn,omitempty"`
	// Group is the dialog grouping: with display=dialog, sections of the same group render
	// into one dialog; with display=tab it is the tab group name (same group renders into one Tabs).
	Group string `json:"group,omitempty"`
	// Tab is the tab label (display=tab): items in the same group aggregate by label into the matching Tabs page.
	Tab string `json:"tab,omitempty"`
	// CardTitle is the card group title (display=card): the group title when sections of the
	// same group render into one card; falls back to the group name when empty.
	CardTitle string `json:"cardTitle,omitempty"`
	// Columns is the explicit display column override (view=table): nil = contract default; empty array = hide all.
	Columns []string `json:"columns,omitempty"`
	// Pagination is the explicit pagination config (view=table): nil = generator default
	// (composite pages disable server-side paging); with enabled=true it lands in the section
	// table.pagination and the published table enables server-side paging (defaultSize/pageSizes pass through as configured).
	Pagination *spec.PaginationSpec `json:"pagination,omitempty"`
	// Selection is the row selection config (view=table, D2 batch target checking): nil or
	// multiple=false = the existing single-choice radio; multiple=true lands in the section
	// table.selection, and the published table enables checkbox multi-select with a selection bar.
	Selection *spec.CompositeSelectionSpec `json:"selection,omitempty"`
	// Static constant form: binds no function, Form.jsonSchema is defined at editor design time,
	// and values only go into page state for refreshOn/action-chain consumption (no execution, no audit surface).
	Static bool `json:"static,omitempty"`
	// Form is the static section's form presentation spec (required when Static=true; non-static
	// sections generate it server-side from the contract and ignore this field).
	Form *spec.FormPresentationSpec `json:"form,omitempty"`
	// InputAssignments is the explicit parameter mapping (overriding the same-named target
	// auto-generated from the contract): target = parameter path; kind=page_state (key = upstream
	// section key, path = field) or literal (value = fixed value). Undeclared required params still auto-map.
	InputAssignments []CompositeInputAssignmentRequest `json:"inputAssignments,omitempty"`
	// Display: inline (default) | dialog (dialog form triggered by a button).
	Display string `json:"display,omitempty"`
	// RowActions are table row actions (view=table).
	RowActions []CompositeRowActionRequest `json:"rowActions,omitempty"`
	// ToolbarActions are toolbar buttons (view=toolbar).
	ToolbarActions []CompositeToolbarActionRequest `json:"toolbarActions,omitempty"`
	// OnSuccessRefresh lists section keys to re-run automatically after a successful action.
	OnSuccessRefresh []string `json:"onSuccessRefresh,omitempty"`
	// Events are generic event bindings (publish trigger points).
	Events []EventBindingReq `json:"events,omitempty"`
	// VisibleWhen is section-level conditional display: evaluated against page state
	// (ConditionSpec.Key = source section key); when false the section is not rendered (execution unchanged).
	VisibleWhen *spec.ConditionSpec `json:"visibleWhen,omitempty"`
	// CascadePolicy is the refreshOn cascade failure policy: this section's behavior when an
	// upstream dependency fails (clear|keep|pause; empty = pause by default).
	CascadePolicy string `json:"cascadePolicy,omitempty"`
}

// CompositeInputAssignmentRequest is one explicit parameter mapping entry:
// target = parameter path; kind=page_state (key = upstream section key, path = field)
// or literal (value = fixed value).
type CompositeInputAssignmentRequest struct {
	Target string          `json:"target"`
	Kind   string          `json:"kind"`
	Key    string          `json:"key,omitempty"`
	Path   string          `json:"path,omitempty"`
	Value  json.RawMessage `json:"value,omitempty"`
	// Transform is the controlled value transform (U8): the editor compiles default (fallback
	// when missing) / rename (rename the whole object) wire; it passes through into the spec's
	// InputAssignments, applied by the executor (console resolveSelectorValue) per TransformSpec.
	Transform *spec.TransformSpec `json:"transform,omitempty"`
}

// EventBindingReq is an event binding request.
type EventBindingReq struct {
	Event  string          `json:"event"`
	Action ActionStepReq   `json:"action"`
	Chain  []ActionStepReq `json:"chain,omitempty"`
}

// CompositeRowActionRequest is a table row action input.
type CompositeRowActionRequest struct {
	Label         string            `json:"label"`
	TargetSection string            `json:"targetSection,omitempty"`
	Params        map[string]string `json:"params,omitempty"`
	Danger        bool              `json:"danger,omitempty"`
	Chain         []ActionStepReq   `json:"chain,omitempty"`
}

// CompositeToolbarActionRequest is a toolbar button input.
type CompositeToolbarActionRequest struct {
	Label         string            `json:"label"`
	TargetSection string            `json:"targetSection,omitempty"`
	Params        map[string]string `json:"params,omitempty"`
	Danger        bool              `json:"danger,omitempty"`
	Chain         []ActionStepReq   `json:"chain,omitempty"`
}

// ActionStepReq is one step of an action chain.
type ActionStepReq struct {
	Kind   string            `json:"kind"`
	Target string            `json:"target"`
	Params map[string]string `json:"params,omitempty"`
}

// convChain converts a request action chain -> generator input.
func convChain(steps []ActionStepReq) []spec.CompositeActionStep {
	if len(steps) == 0 {
		return nil
	}
	out := make([]spec.CompositeActionStep, 0, len(steps))
	for _, st := range steps {
		out = append(out, spec.CompositeActionStep{Kind: st.Kind, Target: st.Target, Params: st.Params})
	}
	return out
}

// localizedTextOf converts a tab label string -> a single entry in the system default language (same pattern as Title).
func localizedTextOf(v string) spec.LocalizedText {
	if t := strings.TrimSpace(v); t != "" {
		return spec.LocalizedText{"zh-CN": t}
	}
	return nil
}

// convEvents converts event binding requests -> generator input.
func convEvents(evs []EventBindingReq) []spec.CompositeEventBinding {
	if len(evs) == 0 {
		return nil
	}
	out := make([]spec.CompositeEventBinding, 0, len(evs))
	for _, ev := range evs {
		out = append(out, spec.CompositeEventBinding{
			Event:  ev.Event,
			Action: spec.CompositeActionStep{Kind: ev.Action.Kind, Target: ev.Action.Target, Params: ev.Action.Params},
			Chain:  convChain(ev.Chain),
		})
	}
	return out
}

func compositeProposalKey(pageKey string) string {
	return "composite--" + strings.TrimSpace(pageKey)
}
