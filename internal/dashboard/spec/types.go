// Package spec defines the canonical strong types for the Dashboard
// Resource/Page model. All API DTOs, normalizer outputs, and storage
// models must converge to these types.
//
// This package must NOT depend on any business logic, database, or
// framework package. It is a pure type-definition layer.
package spec

import (
	"encoding/json"
	"strings"
)

// ---------------------------------------------------------------------------
// Primitive type aliases
// ---------------------------------------------------------------------------

// LocalizedText maps locale codes (e.g. "zh-CN", "en-US") to display text.
// At minimum the system default locale must be present for a spec to be
// publishable.
type LocalizedText map[string]string

// JSONValue represents arbitrary JSON payload at parsing boundaries.
// Go runtime code stores it as raw JSON instead of an untyped map.
type JSONValue = json.RawMessage

// JSONSchema is a raw JSON Schema object. The canonical form follows
// draft-07 / 2020-12 but the type itself does not enforce validation.
type JSONSchema json.RawMessage

// MarshalJSON implements json.Marshaler to serialize JSONSchema as inline JSON
// rather than base64-encoded bytes. Without this method, Go's default encoder
// treats the underlying []byte as binary data and base64-encodes it.
func (s JSONSchema) MarshalJSON() ([]byte, error) {
	if len(s) == 0 {
		return []byte("null"), nil
	}
	return []byte(s), nil
}

// UnmarshalJSON implements json.Unmarshaler to deserialize JSONSchema from
// inline JSON.
func (s *JSONSchema) UnmarshalJSON(data []byte) error {
	*s = data
	return nil
}

// FunctionContractInput is the complete non-presentation registration input
// accepted before normalization. SDK and OpenAPI adapters must construct this
// type explicitly; page and menu presentation are intentionally absent.
type FunctionContractInput struct {
	ID                string
	Version           string
	Enabled           bool
	Deprecated        bool
	Summary           string
	Description       string
	InputSchema       string
	OutputSchema      string
	Resource          string
	Operation         string
	Capability        string
	Execution         string
	ApprovalRequired  bool
	ApprovalPolicyKey string
	Risk              string
	Permission        string
	Tags              []string
	// TimeoutMs declares the synchronous-call contract budget in milliseconds. 0 = not declared (use the global default).
	// For call-chain semantics see docs/architecture/sdk-wire-protocol.md "synchronous call timeout".
	TimeoutMs int
	// RequestDiagnostics carries source-side compatibility findings (SUI-011)
	// about how far the contract's request can be generated and sent. They are
	// merged into the stored contract diagnostics so the proposal quality gate
	// sees them; the projected input schema alone has already lost the media
	// types and parameter locations that produce them.
	RequestDiagnostics []Diagnostic
}

// ---------------------------------------------------------------------------
// Enums
// ---------------------------------------------------------------------------

// RiskLevel indicates the risk tier of a function or operation.
//
//	safe     – read-only, no side effects
//	warning  – may have moderate side effects
//	high     – significant side effects, requires confirmation
//	danger   – destructive or irreversible, requires approval
type RiskLevel string

const (
	RiskSafe    RiskLevel = "safe"
	RiskWarning RiskLevel = "warning"
	RiskHigh    RiskLevel = "high"
	RiskDanger  RiskLevel = "danger"
)

// PageType classifies the overall shape of a page.
type PageType string

const (
	PageTypeResource  PageType = "resource"
	PageTypeOperation PageType = "operation"
	PageTypeTask      PageType = "task"
	PageTypeReport    PageType = "report"
	// PageTypeComposite composite page: one page aggregates views of multiple resources (one
	// view block per resource, rendered by Console as tabs). The bindings array carries all
	// resource functions; bindingId carries a "<resourceKey>." prefix to prevent cross-resource conflicts.
	PageTypeComposite PageType = "composite"
)

// PageBindingUsage is the runtime meaning of a page binding. It belongs to
// PageSpec and is not inferred from function registration.
type PageBindingUsage string

const (
	BindingUsageQuery      PageBindingUsage = "query"
	BindingUsageDetail     PageBindingUsage = "detail"
	BindingUsageAction     PageBindingUsage = "action"
	BindingUsageTask       PageBindingUsage = "task"
	BindingUsageTaskStatus PageBindingUsage = "task_status"
	BindingUsageTaskEvents PageBindingUsage = "task_events"
	BindingUsageTaskResult PageBindingUsage = "task_result"
	BindingUsageTaskCancel PageBindingUsage = "task_cancel"
	BindingUsageTaskRetry  PageBindingUsage = "task_retry"
	BindingUsageReport     PageBindingUsage = "report"
)

// PageExecutionMode describes how a binding is executed.
type PageExecutionMode string

const (
	PageExecutionModeSync PageExecutionMode = "sync"
	PageExecutionModeTask PageExecutionMode = "task"
)

// PageExecutionKind is the normalized result kind returned to the renderer.
type PageExecutionKind string

const (
	PageExecutionKindSync     PageExecutionKind = "sync"
	PageExecutionKindTask     PageExecutionKind = "task"
	PageExecutionKindApproval PageExecutionKind = "approval"
)

// Diagnostic severity levels.
type DiagnosticSeverity string

const (
	SeverityError   DiagnosticSeverity = "error"
	SeverityWarning DiagnosticSeverity = "warning"
	SeverityInfo    DiagnosticSeverity = "info"
)

// CapabilityKind describes what a function does in a resource lifecycle.
// It is capability semantics, not page placement or UI configuration.
type CapabilityKind string

const (
	CapabilityCollectionQuery CapabilityKind = "collection_query"
	CapabilityItemQuery       CapabilityKind = "item_query"
	CapabilityCreate          CapabilityKind = "create"
	CapabilityUpdate          CapabilityKind = "update"
	CapabilityDelete          CapabilityKind = "delete"
	CapabilityAction          CapabilityKind = "action"
	CapabilityTask            CapabilityKind = "task"
	CapabilityReport          CapabilityKind = "report"
)

// IsValidCapabilityKind reports whether capability is one of the controlled
// FunctionContract capability values.
func IsValidCapabilityKind(capability CapabilityKind) bool {
	switch capability {
	case CapabilityCollectionQuery,
		CapabilityItemQuery,
		CapabilityCreate,
		CapabilityUpdate,
		CapabilityDelete,
		CapabilityAction,
		CapabilityTask,
		CapabilityReport:
		return true
	default:
		return false
	}
}

// FunctionExecution describes how a function is executed by the platform.
type FunctionExecution string

const (
	FunctionExecutionSync FunctionExecution = "sync"
	FunctionExecutionTask FunctionExecution = "task"
)

// IsValidFunctionExecution reports whether execution is one of the controlled
// FunctionContract execution values.
func IsValidFunctionExecution(execution FunctionExecution) bool {
	switch execution {
	case FunctionExecutionSync, FunctionExecutionTask:
		return true
	default:
		return false
	}
}

// JsonScalarType is the allowed scalar value type for capability semantics.
type JsonScalarType string

const (
	JsonScalarString  JsonScalarType = "string"
	JsonScalarNumber  JsonScalarType = "number"
	JsonScalarInteger JsonScalarType = "integer"
	JsonScalarBoolean JsonScalarType = "boolean"
)

// IsValidJsonScalarType reports whether valueType is a controlled scalar type.
func IsValidJsonScalarType(valueType JsonScalarType) bool {
	switch valueType {
	case JsonScalarString, JsonScalarNumber, JsonScalarInteger, JsonScalarBoolean:
		return true
	default:
		return false
	}
}

// FunctionRef points at a concrete FunctionContract snapshot.
type FunctionRef struct {
	FunctionID         string `json:"functionId"`
	ContractVersion    string `json:"contractVersion,omitempty"`
	InputSchemaDigest  string `json:"inputSchemaDigest,omitempty"`
	OutputSchemaDigest string `json:"outputSchemaDigest,omitempty"`
}

// ActionSemantic describes resource action context. It does not define button UI.
type ActionSemantic struct {
	Function      FunctionRef `json:"function"`
	Subject       string      `json:"subject"` // resource_item|resource_selection|none
	IdentityInput string      `json:"identityInput,omitempty"`
}

// TaskSemantic describes a task lifecycle around a start function.
type TaskSemantic struct {
	Start  FunctionRef          `json:"start"`
	TaskID TaskIDSemantic       `json:"taskId"`
	Status TaskStatusSemantic   `json:"status"`
	Events *TaskEventsSemantic  `json:"events,omitempty"`
	Result *TaskResultSemantic  `json:"result,omitempty"`
	Cancel *TaskCommandSemantic `json:"cancel,omitempty"`
	Retry  *TaskCommandSemantic `json:"retry,omitempty"`
}

// TaskIDSemantic extracts the task id from the start function result.
type TaskIDSemantic struct {
	ResultPath string         `json:"resultPath"`
	ValueType  JsonScalarType `json:"valueType"`
}

// TaskStatusSemantic describes how to query task state.
type TaskStatusSemantic struct {
	Function    FunctionRef `json:"function"`
	TaskIDInput string      `json:"taskIdInput"`
	StatePath   string      `json:"statePath"`
}

// TaskEventsSemantic describes how to query task events.
type TaskEventsSemantic struct {
	Function    FunctionRef `json:"function"`
	TaskIDInput string      `json:"taskIdInput"`
	EventsPath  string      `json:"eventsPath"`
}

// TaskResultSemantic describes how to query final task result.
type TaskResultSemantic struct {
	Function    FunctionRef `json:"function"`
	TaskIDInput string      `json:"taskIdInput"`
	ResultPath  string      `json:"resultPath"`
}

// TaskCommandSemantic describes a task command function such as cancel/retry.
type TaskCommandSemantic struct {
	Function    FunctionRef `json:"function"`
	TaskIDInput string      `json:"taskIdInput"`
}

// ReportSemantic describes the dataset exposed by a report function.
type ReportSemantic struct {
	Query       FunctionRef `json:"query"`
	DatasetPath string      `json:"datasetPath"`
	Dimensions  []string    `json:"dimensions"`
	Metrics     []string    `json:"metrics"`
}

// ApprovalPolicy is independent from execution mode. A sync or task function
// may require approval before the actual execution starts.
type ApprovalPolicy struct {
	Required  bool   `json:"required"`
	PolicyKey string `json:"policyKey,omitempty"`
}

// ---------------------------------------------------------------------------
// Diagnostic
// ---------------------------------------------------------------------------

// Diagnostic represents a structured validation or readiness message
// attached to a FunctionSpec, ResourceSpec, OperationSpec, or PageSpec.
type Diagnostic struct {
	Code       string             `json:"code"`
	Severity   DiagnosticSeverity `json:"severity"`
	Message    string             `json:"message"`
	FunctionID string             `json:"functionId,omitempty"`
	Field      string             `json:"field,omitempty"`
}

// ---------------------------------------------------------------------------
// SemanticProvenance
// ---------------------------------------------------------------------------

// SemanticSource indicates where a semantic value originated.
type SemanticSource string

const (
	SemanticSourceOpenAPIRest    SemanticSource = "openapi_rest"
	SemanticSourceSDKExplicit    SemanticSource = "sdk_explicit"
	SemanticSourcePlatformReview SemanticSource = "platform_review"
)

// SemanticProvenance tracks the origin and confidence of a single semantic field.
// Each field in CapabilitySemantics can have its own provenance record.
type SemanticProvenance struct {
	// Field is the semantic field name (e.g., "identityField", "collectionQueryID")
	Field string `json:"field"`

	// Source indicates where this value came from
	Source SemanticSource `json:"source"`

	// SourceDigest is the SHA-256 of the source descriptor that provided this value
	SourceDigest string `json:"sourceDigest"`

	// Confidence indicates how confident the platform is in this value
	// "high" = explicit SDK or platform_review
	// "low" = inferred from REST patterns
	Confidence string `json:"confidence"` // high|low

	// Status indicates the current state of this provenance
	// "effective" = this value is currently used
	// "overridden" = replaced by higher-priority source
	// "conflict" = multiple sources disagree
	Status string `json:"status"` // effective|overridden|conflict

	// ConflictingSources lists sources that provided different values (when status=conflict)
	ConflictingSources []SemanticSource `json:"conflictingSources,omitempty"`

	// Value is the current effective value (JSON encoded)
	Value json.RawMessage `json:"value,omitempty"`

	// OverriddenValue is the value that was overridden (when status=overridden)
	OverriddenValue json.RawMessage `json:"overriddenValue,omitempty"`

	// UpdatedAt is when this provenance was last updated
	UpdatedAt string `json:"updatedAt"`

	// UpdatedBy identifies who/what updated this provenance
	UpdatedBy string `json:"updatedBy"`
}

// SemanticConflict represents a conflict between multiple sources for the same field.
type SemanticConflict struct {
	// Field is the semantic field name
	Field string `json:"field"`

	// Values maps each conflicting source to its proposed value
	Values map[SemanticSource]json.RawMessage `json:"values"`

	// Resolution indicates how this conflict was resolved (if at all)
	// "" = unresolved
	// "platform_review" = admin chose platform_review value
	// "sdk_explicit" = admin chose sdk_explicit value
	Resolution SemanticSource `json:"resolution,omitempty"`

	// ResolvedAt is when this conflict was resolved
	ResolvedAt string `json:"resolvedAt,omitempty"`

	// ResolvedBy identifies who resolved this conflict
	ResolvedBy string `json:"resolvedBy,omitempty"`
}

// BindingFreshnessStatus is the current compatibility state of a published
// binding against the latest FunctionSpec. Published pages freeze contracts;
// runtime must never silently switch to a changed function contract.
type BindingFreshnessStatus string

const (
	BindingFreshnessFresh                BindingFreshnessStatus = "fresh"
	BindingFreshnessContractMissing      BindingFreshnessStatus = "contract_missing"
	BindingFreshnessFunctionMissing      BindingFreshnessStatus = "function_missing"
	BindingFreshnessFunctionVersionStale BindingFreshnessStatus = "function_version_stale"
	BindingFreshnessInputSchemaStale     BindingFreshnessStatus = "input_schema_stale"
	BindingFreshnessOutputSchemaStale    BindingFreshnessStatus = "output_schema_stale"
	BindingFreshnessGovernanceStale      BindingFreshnessStatus = "governance_stale"
	BindingFreshnessExecutionModeStale   BindingFreshnessStatus = "execution_mode_stale"
)

// BindingFreshnessDiagnostic explains why a published binding is no longer
// compatible with the latest FunctionSpec. These diagnostics are read-only
// hints for Page Studio and Console; synchronization still requires an
// explicit draft update and re-publish.
type BindingFreshnessDiagnostic struct {
	BindingID  string                 `json:"bindingId"`
	FunctionID string                 `json:"functionId,omitempty"`
	Status     BindingFreshnessStatus `json:"status"`
	Diagnostic Diagnostic             `json:"diagnostic"`
}

// ---------------------------------------------------------------------------
// FunctionSpec
// ---------------------------------------------------------------------------

// FunctionSpec is the normalized representation of a single registered
// function's executable capability. It is produced by the Descriptor
// Normalizer from SDK / OpenAPI / DB template raw descriptors.
type FunctionSpec struct {
	ID         string `json:"id"`
	Version    string `json:"version"`
	Enabled    bool   `json:"enabled"`
	Deprecated bool   `json:"deprecated,omitempty"`
	// ExecutionState execution state (D2 contract/binding orthogonality): bound=executable
	// (registered at runtime); unbound=pure material (produced by the upload pipeline, no
	// execution backend, execution edge returns 409 executor_unbound). The projection layer
	// always writes an explicit value -- bound also appears on the wire (non-empty strings are
	// not omitted by omitempty); consumers treat a missing key (old payload/programmatic construction) as bound (NormalizeExecutionState).
	ExecutionState ExecutionState `json:"executionState,omitempty"`
	InputSchema    JSONSchema     `json:"inputSchema,omitempty"`
	OutputSchema   JSONSchema     `json:"outputSchema,omitempty"`

	// PreviousInputSchema/PreviousOutputSchema are the schemas from the previous registration
	// (projection of the FunctionContract prev columns). Selector sync uses the prev->new
	// field diff for exact rename inference (confidence=high); empty means no history
	// (first registration or legacy rows predating the feature) and sync falls back to heuristics.
	PreviousInputSchema  JSONSchema `json:"previousInputSchema,omitempty"`
	PreviousOutputSchema JSONSchema `json:"previousOutputSchema,omitempty"`

	// Catalog/search text. These fields are not runtime menu labels.
	Summary     LocalizedText `json:"summary,omitempty"`
	Description LocalizedText `json:"description,omitempty"`

	Resource   string            `json:"resource,omitempty"`
	Operation  string            `json:"operation,omitempty"`
	Capability CapabilityKind    `json:"capability,omitempty"`
	Execution  FunctionExecution `json:"execution,omitempty"`
	Approval   ApprovalPolicy    `json:"approval"`

	// Governance
	Risk       RiskLevel `json:"risk,omitempty"`
	Permission string    `json:"permission,omitempty"`
	Tags       []string  `json:"tags,omitempty"`

	// TimeoutMs synchronous-call contract budget in milliseconds. 0 = not declared (use the global default);
	// the execution layer treats it as the upper bound of the caller budget (the declaration is the contract).
	TimeoutMs int `json:"timeoutMs,omitempty"`

	// Diagnostics generated during normalization
	Diagnostics []Diagnostic `json:"diagnostics,omitempty"`
}

// ---------------------------------------------------------------------------
// ExecutionState (D2)
// ---------------------------------------------------------------------------

// ExecutionState is the execution state of a contract (D2: contract/binding orthogonality).
// bound: the contract has an executable backend (registered at runtime by agent/SDK/openapi providers);
// unbound: pure material (produced by the Console upload pipeline), no execution backend, the
// execution edge returns 409 executor_unbound (T8), and the editor re-binds via the binding drawer (T9).
type ExecutionState string

const (
	ExecutionStateBound   ExecutionState = "bound"
	ExecutionStateUnbound ExecutionState = "unbound"
)

// NormalizeExecutionState normalizes empty values of legacy rows to bound (the projection-layer
// counterpart of the migration default-value semantics; new paths always write an explicit value).
func NormalizeExecutionState(v string) ExecutionState {
	if ExecutionState(strings.TrimSpace(v)) == ExecutionStateUnbound {
		return ExecutionStateUnbound
	}
	return ExecutionStateBound
}

// ---------------------------------------------------------------------------
// ResourceSpec
// ---------------------------------------------------------------------------

// ResourceSpec represents a stable business resource or capability domain
// that Dashboard pages are organized around. It is NOT a database table
// and NOT a generic CRUD entity.
type ResourceSpec struct {
	Key         string               `json:"key"`
	Labels      LocalizedText        `json:"labels"`
	Description LocalizedText        `json:"description,omitempty"`
	Category    ResourceCategorySpec `json:"category"`
	Order       int                  `json:"order,omitempty"`
	Tags        []string             `json:"tags,omitempty"`

	Operations  []OperationSpec `json:"operations,omitempty"`
	Diagnostics []Diagnostic    `json:"diagnostics,omitempty"`
}

// ResourceCategorySpec groups resources into navigation categories.
type ResourceCategorySpec struct {
	Key    string        `json:"key"`
	Labels LocalizedText `json:"labels"`
}

// ---------------------------------------------------------------------------
// OperationSpec
// ---------------------------------------------------------------------------

// OperationSpec describes a function capability grouped under a resource.
// It is not a page placement model; PageSpec decides page usage and layout.
type OperationSpec struct {
	FunctionID  string            `json:"functionId"`
	ResourceKey string            `json:"resourceKey,omitempty"`
	Operation   string            `json:"operation"`
	Capability  CapabilityKind    `json:"capability,omitempty"`
	Execution   FunctionExecution `json:"execution,omitempty"`
	Approval    ApprovalPolicy    `json:"approval"`
	Risk        RiskLevel         `json:"risk,omitempty"`
	Permission  string            `json:"permission,omitempty"`
	Enabled     bool              `json:"enabled"`

	Diagnostics []Diagnostic `json:"diagnostics,omitempty"`
}

// ---------------------------------------------------------------------------
// PageSpec
// ---------------------------------------------------------------------------

// PageSpec is the complete page orchestration artifact.
// It is a strong typed business DSL; renderer adapters may translate it to
// ProComponents, but PageSpec never stores React props or component trees.
type PageSpec struct {
	PageKey     string           `json:"pageKey"`
	Type        PageType         `json:"type"`
	ResourceKey string           `json:"resourceKey,omitempty"`
	Title       LocalizedText    `json:"title"`
	Description LocalizedText    `json:"description,omitempty"`
	Category    PageCategorySpec `json:"category"`
	Order       int              `json:"order,omitempty"`
	Icon        string           `json:"icon,omitempty"`

	Navigation *NavigationSpec   `json:"navigation,omitempty"`
	Resource   *ResourcePageSpec `json:"resource,omitempty"`
	// Composite is only valid when PageType=composite: multi-resource view blocks.
	Composite *CompositePageSpec `json:"composite,omitempty"`
	Operation *OperationPageSpec `json:"operation,omitempty"`
	Task      *TaskPageSpec      `json:"task,omitempty"`
	Report    *ReportPageSpec    `json:"report,omitempty"`

	// Bindings lists the functions this page uses. Page content references
	// bindings by bindingId; direct functionId references are invalid in
	// published PageSpec.
	Bindings []PageFunctionBinding `json:"bindings"`

	// ComponentTemplates page-level component template snapshot (U11 update reminder): at
	// instantiation the key + the template digest at that time are recorded; when the editor
	// opens the page it compares against the template library's current digest and, on mismatch,
	// hints "the used template has a newer version". Hint only, no automatic sync (copy semantics); not part of publish validation -- sections define page configuration, the snapshot only marks provenance.
	ComponentTemplates []ComponentTemplateUsage `json:"componentTemplates,omitempty"`
}

// ComponentTemplateUsage records the component template source a page uses (key + the
// template content digest at instantiation time).
type ComponentTemplateUsage struct {
	Key    string `json:"key"`
	Digest string `json:"digest"`
}

// CompositePageSpec is a free-form composite page: section layout, each section bound to one
// function and declaring its view form. Sections interact via page_state -- one section's
// output (OutputAssignment.stateKey) can feed another section's input (SourcePageState),
// realizing "select player -> linked refresh of orders/inventory/actions".
type CompositePageSpec struct {
	Sections []CompositeSection `json:"sections"`
}

// CompositeSection is one section of a composite page.
type CompositeSection struct {
	// Key section identifier (referenced within the layout; recommended to match bindingId).
	Key string `json:"key"`
	// BindingID references a binding in PageSpec.Bindings (any function).
	BindingID string        `json:"bindingId"`
	Title     LocalizedText `json:"title,omitempty"`
	// View section form: table (list) / fields (key-value) / form (form actions) /
	// actions (button group). Rendering consumes the binding output according to the form.
	View string `json:"view"`
	// Span grid width (1-24, antd Col; 0=full row). The span sum of sections in one row is <= 24.
	Span int `json:"span,omitempty"`
	// AutoRun executes on page load (query-type sections); default false.
	AutoRun bool `json:"autoRun,omitempty"`
	// RefreshOn declares the list of dependent stateKeys -- any change re-runs this section automatically.
	RefreshOn []string `json:"refreshOn,omitempty"`
	// Table view parameters (view=table).
	Table *CompositeTableSpec `json:"table,omitempty"`
	// Fields view parameters (view=fields).
	Fields []DetailFieldSpec `json:"fields,omitempty"`
	// Form view parameters (view=form).
	Form *FormPresentationSpec `json:"form,omitempty"`
	// Display display placement: inline (default, within the grid) / dialog (modal, takes no
	// grid space, triggered by row action/toolbar buttons -- the "button -> modal action"
	// combination) / tab (tab page, takes no outer grid space; sections with the same Group
	// are aggregated by Tab label into the matching Tabs page -- the "section grouping" combination).
	Display string `json:"display,omitempty"`
	// Group modal grouping: sections with display=dialog and the same Group render into one
	// modal (it can contain forms + field cards + text and other components); action targets point to the Group.
	// With display=tab, Group is the tab group name -- same-group sections render into the same Tabs.
	Group string `json:"group,omitempty"`
	// Tab tab label (display=tab): sections in the same Group are aggregated by Tab into the
	// matching Tabs page (sections stack full-row within the page).
	Tab LocalizedText `json:"tab,omitempty"`
	// CardTitle card group title (display=card): the group title used when same-Group sections
	// render into the same card (Card component); falls back to the group name when unset.
	CardTitle LocalizedText `json:"cardTitle,omitempty"`
	// Toolbar view parameters (view=toolbar): page-level button group whose actions open a
	// modal or execute directly.
	Toolbar *CompositeToolbarSpec `json:"toolbar,omitempty"`
	// OnSuccessRefresh list of section keys re-run automatically after an action succeeds
	// (e.g. refresh the player table after sending mail succeeds).
	OnSuccessRefresh []string `json:"onSuccessRefresh,omitempty"`
	// Static constant form (no function bound): Form.jsonSchema is defined by the editor at
	// design time (constant options); the value is only written to page state for refreshOn/
	// action chains to consume, executing no bindings. Static=true requires BindingID to be empty.
	Static bool `json:"static,omitempty"`
	// Events generic event bindings (publish trigger points for editor component events):
	// rowClick/rowSelected (table), success/error (form), click (fields/text).
	Events []CompositeEventBinding `json:"events,omitempty"`
	// VisibleWhen section-level conditional display (optional): evaluated against page state
	// (addressed by section key); when false the section does not render (execution unchanged --
	// autoRun/refreshOn proceed as usual). Only inline/tab sections participate; dialog sections ignore it.
	VisibleWhen *ConditionSpec `json:"visibleWhen,omitempty"`
	// CascadePolicy refreshOn cascade failure policy (U9): this section's behavior when the
	// latest result of any upstream dependency fails -- clear (clear this section's data) /
	// keep (keep the last result, silently) / pause (skip this re-run, keep data and notify).
	// An empty value is treated as pause (renderer-side default fallback).
	CascadePolicy string `json:"cascadePolicy,omitempty"`
}

// refreshOn cascade failure policy values (CompositeSection.CascadePolicy).
const (
	// CascadePolicyClear clears this section's data when an upstream fails (table empties, explicit invalidation).
	CascadePolicyClear = "clear"
	// CascadePolicyKeep keeps the last result when an upstream fails (old data stays readable, silent tolerance).
	CascadePolicyKeep = "keep"
	// CascadePolicyPause stops this cascade when an upstream fails (no re-run, data kept with a
	// notice; the default policy).
	CascadePolicyPause = "pause"
)

// IsCascadePolicy reports whether v is a valid cascade failure policy value (empty is valid = default pause).
func IsCascadePolicy(v string) bool {
	switch v {
	case "", CascadePolicyClear, CascadePolicyKeep, CascadePolicyPause:
		return true
	default:
		return false
	}
}

// CompositeEventBinding event binding: event name -> action step (including parameter sources).
type CompositeEventBinding struct {
	// Event event name: rowClick|rowSelected|success|error|click.
	Event string `json:"event"`
	// Action the action to trigger (same shape as a single action-chain step).
	Action CompositeActionStep `json:"action"`
	// Chain subsequent steps.
	Chain []CompositeActionStep `json:"chain,omitempty"`
}

// CompositeTableSpec is the parameter set of a composite page table section.
type CompositeTableSpec struct {
	Columns     []ColumnSpec    `json:"columns"`
	Pagination  *PaginationSpec `json:"pagination,omitempty"`
	RowSchema   JSONSchema      `json:"rowSchema,omitempty"`
	IdentityKey string          `json:"identityKey,omitempty"`
	// Selection row selection config (D2 bulk target verification): default is no selection bar
	// (row selection stays the existing single-select radio, rowSelected event semantics unchanged); with multiple=true the table enables checkbox
	// multi-select + a selection bar (selected count/target list/clear/filter-change verification).
	Selection *CompositeSelectionSpec `json:"selection,omitempty"`
	// RowActions row-end action buttons: open a modal form (row fields mapped into params) or
	// execute the function directly. The most common GM console combination (ban/send mail inline on list rows).
	RowActions []CompositeRowAction `json:"rowActions,omitempty"`
}

// CompositeSelectionSpec composite page table row selection config (D2 bulk target verification).
type CompositeSelectionSpec struct {
	// Multiple enables checkbox multi-select + a selection bar (selected count/visible count on
	// current page/filter-change verification/target list/clear). false or unset = existing single-select radio (rowSelected event).
	Multiple bool `json:"multiple,omitempty"`
	// IdentityKey row identity column key (required for multi-select): the table rowKey,
	// cross-page selection retention, target list and confirmation entries all use the same
	// identity basis -- missing it under multi-select misaligns keys across pages; the renderer falls back to CompositeTableSpec.IdentityKey.
	IdentityKey string `json:"identityKey,omitempty"`
}

// CompositeRowAction a table row action.
type CompositeRowAction struct {
	// Label button text.
	Label LocalizedText `json:"label"`
	// TargetSection section key of the dialog form (display=dialog).
	TargetSection string `json:"targetSection,omitempty"`
	// Params parameter mapping: target form param name -> row field name (e.g.
	// player_id: uid means the modal fills this row's uid into player_id when opened).
	Params map[string]string `json:"params,omitempty"`
	// Danger danger styling + second confirmation.
	Danger bool `json:"danger,omitempty"`
	// Chain action chain: additional steps executed in order after the click (execute/refresh).
	Chain []CompositeActionStep `json:"chain,omitempty"`
}

// CompositeActionStep a single step of an action chain.
type CompositeActionStep struct {
	// Kind runBinding|refreshNode|closeModal|navigate|showMessage|openModal.
	Kind string `json:"kind"`
	// Target target section key / modal group name (empty for actions without a target).
	Target string `json:"target"`
	// Params action parameters: navigate={url}, showMessage={message},
	// runBinding=parameter source mapping ("nodeId.field" / "row.field" / literal).
	Params map[string]string `json:"params,omitempty"`
}

// CompositeToolbarSpec

// CompositeToolbarSpec toolbar button group (view=toolbar).
type CompositeToolbarSpec struct {
	Actions []CompositeToolbarAction `json:"actions"`
}

// CompositeToolbarAction toolbar button action.
type CompositeToolbarAction struct {
	Label LocalizedText `json:"label"`
	// TargetSection section key of the dialog form or modal group name (opens the modal).
	TargetSection string `json:"targetSection,omitempty"`
	// Params static parameters (initial values of the modal form).
	Params map[string]string `json:"params,omitempty"`
	Danger bool              `json:"danger,omitempty"`
	// Chain action chain (same as RowAction.Chain).
	Chain []CompositeActionStep `json:"chain,omitempty"`
}

// PageCategorySpec groups pages into navigation categories.
// Category names (labels) are now owned by the menu system (menu_items.labels) (T-M8):
// key is kept only as the grouping/routing locator key of published pages.
type PageCategorySpec struct {
	Key   string `json:"key"`
	Order int    `json:"order,omitempty"`
}

// PageFunctionBinding ties a function to a stable runtime binding in a page.
type PageFunctionBinding struct {
	ID         string               `json:"id"`
	FunctionID string               `json:"functionId"`
	Usage      PageBindingUsage     `json:"usage"`
	Selectors  *BindingSelectors    `json:"selectors,omitempty"`
	Execution  PageBindingExecution `json:"execution"`
}

// BindingSelectors holds input and output selectors for a binding.
type BindingSelectors struct {
	Input  SelectorAST        `json:"input"`
	Output []OutputAssignment `json:"output,omitempty"`
}

// PageBindingExecution is the execution policy selected by Page Studio.
type PageBindingExecution struct {
	Mode           PageExecutionMode `json:"mode"`
	RequireConfirm bool              `json:"requireConfirm,omitempty"`
}

// BindingContractSnapshot freezes the executable contract used by a published
// binding. Runtime execution compares the latest FunctionSpec against this
// snapshot and refuses stale bindings by default.
type BindingContractSnapshot struct {
	BindingID             string            `json:"bindingId"`
	FunctionID            string            `json:"functionId"`
	FunctionVersion       string            `json:"functionVersion,omitempty"`
	InputSchemaDigest     string            `json:"inputSchemaDigest,omitempty"`
	OutputSchemaDigest    string            `json:"outputSchemaDigest,omitempty"`
	Risk                  RiskLevel         `json:"risk,omitempty"`
	Permission            string            `json:"permission,omitempty"`
	Approval              ApprovalPolicy    `json:"approval"`
	ExecutionMode         PageExecutionMode `json:"executionMode"`
	RendererSchemaVersion string            `json:"rendererSchemaVersion"`
}

// ---------------------------------------------------------------------------
// PublishedPageSpec
// ---------------------------------------------------------------------------

// PublishedPageSpec is an immutable snapshot of a PageSpec that has passed
// validation and is consumable by the runtime console. Once published the
// snapshot must not be mutated; a new version is created on each publish.
type PublishedPageSpec struct {
	PageSpec

	// GameID and Env are the scope part of PageIdentity.
	GameID string `json:"gameId,omitempty"`
	Env    string `json:"env,omitempty"`

	// Version is the monotonic publish version number.
	Version int `json:"version"`

	// PublishedAt is the RFC 3339 timestamp of publication.
	PublishedAt string `json:"publishedAt"`

	// PublishedBy identifies the user or system that published.
	PublishedBy string `json:"publishedBy,omitempty"`

	// RendererSchemaVersion identifies the server-validated page renderer ABI.
	RendererSchemaVersion string `json:"rendererSchemaVersion"`

	// Proposal/source tracking freezes how this page was produced.
	BaseProposalKey     string `json:"baseProposalKey,omitempty"`
	BaseProposalVersion int    `json:"baseProposalVersion,omitempty"`
	FunctionDigest      string `json:"functionDigest,omitempty"`
	SemanticsDigest     string `json:"semanticsDigest,omitempty"`
	GeneratorVersion    string `json:"generatorVersion,omitempty"`

	// BindingContracts freezes the function contract for every binding.
	BindingContracts []BindingContractSnapshot `json:"bindingContracts"`

	// BindingFreshness reports contract drift against the latest FunctionSpec.
	// Empty means all bindings are fresh.
	BindingFreshness []BindingFreshnessDiagnostic `json:"bindingFreshness,omitempty"`
}

// PageExecutionResult is the only response shape exposed to Page renderer
// execution. Raw function responses are wrapped in Data for sync calls.
type PageExecutionResult struct {
	Kind        PageExecutionKind `json:"kind"`
	RequestID   string            `json:"requestId"`
	TraceID     string            `json:"traceId,omitempty"`
	Data        json.RawMessage   `json:"data,omitempty"`
	TaskID      string            `json:"taskId,omitempty"`
	ApprovalID  string            `json:"approvalId,omitempty"`
	Diagnostics []Diagnostic      `json:"diagnostics,omitempty"`
}

// ---------------------------------------------------------------------------
// ConsoleMenuSpec
// ---------------------------------------------------------------------------

// ConsoleMenuSpec is the runtime console's left-side navigation menu.
// It is generated from PublishedPageSpec[] and must not store business
// configuration.
type ConsoleMenuSpec struct {
	Items []ConsoleMenuItem `json:"items"`
}

// ConsoleMenuItem is a single entry in the console menu tree.
type ConsoleMenuItem struct {
	Key      string            `json:"key"`
	Path     string            `json:"path"`
	Title    LocalizedText     `json:"title"`
	Locale   bool              `json:"locale"` // dynamic items are always false
	Icon     string            `json:"icon,omitempty"`
	Order    int               `json:"order,omitempty"`
	Children []ConsoleMenuItem `json:"children,omitempty"`
}

// ---------------------------------------------------------------------------
// Generated page suggestion (pre-publish)
// ---------------------------------------------------------------------------

// GeneratedPageQuality indicates how much review is needed before publication.
type GeneratedPageQuality string

const (
	GeneratedPageQualityReady       GeneratedPageQuality = "ready"
	GeneratedPageQualityBasic       GeneratedPageQuality = "basic"
	GeneratedPageQualityNeedsReview GeneratedPageQuality = "needs_review"
)

// GeneratedPageSpec is a PageSpec suggestion produced by the normalizer /
// generator before the user confirms it. It carries a quality indicator
// and diagnostics explaining why it may not be ready for publication.
type GeneratedPageSpec struct {
	PageSpec

	// Quality indicates readiness: "ready", "basic", or "needs_review".
	Quality     GeneratedPageQuality `json:"quality"`
	Diagnostics []Diagnostic         `json:"diagnostics,omitempty"`
}

// BlockedProposalIssue represents a proposal that cannot be materialized into
// a PageSpec. It only contains diagnostics and repair hints, not a spec.
// "blocked" is NOT a Proposal quality; it's a separate issue type.
type BlockedProposalIssue struct {
	// ID is the unique identifier for this issue.
	ID string `json:"id"`

	// GameID and Env identify the scope.
	GameID string `json:"gameId"`
	Env    string `json:"env"`

	// ResourceKey identifies the resource (if applicable).
	ResourceKey string `json:"resourceKey,omitempty"`

	// FunctionID identifies the function (if applicable).
	FunctionID string `json:"functionId,omitempty"`

	// Diagnostics explains why the proposal cannot be materialized.
	Diagnostics []Diagnostic `json:"diagnostics"`

	// RepairHint provides guidance on how to resolve the issue.
	RepairHint LocalizedText `json:"repairHint"`

	// CreatedAt is when this issue was created.
	CreatedAt string `json:"createdAt"`

	// Status tracks whether this issue has been addressed.
	// "open" | "resolved" | "dismissed"
	Status string `json:"status"`
}

// ---------------------------------------------------------------------------
// Page draft
// ---------------------------------------------------------------------------

// PageDraftStatus represents the status of a page draft.
type PageDraftStatus string

const (
	PageDraftStatusDraft     PageDraftStatus = "draft"
	PageDraftStatusPublished PageDraftStatus = "published"
	PageDraftStatusArchived  PageDraftStatus = "archived"
)

// PageSpecDraftSummary is a summary of a page draft for list views.
type PageSpecDraftSummary struct {
	GameID      string   `json:"gameId,omitempty"`
	Env         string   `json:"env,omitempty"`
	PageKey     string   `json:"pageKey"`
	Type        PageType `json:"type"`
	ResourceKey string   `json:"resourceKey,omitempty"`
	// Resources holds all resources the page involves (OPEN-ISSUES #30): the union of the
	// resourceKey column and binding function contract resources, computed at server read time
	// (no dedicated column/table -- page volume is small, read-time aggregation suffices, avoids goose migration surface), deduplicated ascending. The list's resourceKey filter
	// and the /pages/resources aggregation both rely on this; a multi-resource page counts once per involved resource.
	Resources []string         `json:"resources,omitempty"`
	Title     LocalizedText    `json:"title"`
	Category  PageCategorySpec `json:"category"`
	// MenuID is the menu the page is mounted on (menu_items.id); nil means unmounted.
	// Menu association is a dashboard ops attribute, stored in page_specs columns, not part of the SpecJSON DSL.
	MenuID           *int64          `json:"menuId,omitempty"`
	Status           PageDraftStatus `json:"status"`
	DraftRevision    int             `json:"draftRevision"`
	PublishedVersion int             `json:"publishedVersion,omitempty"`
	UpdatedAt        string          `json:"updatedAt"`
	UpdatedBy        string          `json:"updatedBy,omitempty"`
}

// PageVersionItem represents a single version in the page version history.
type PageVersionItem struct {
	Version            int    `json:"version"`
	Status             string `json:"status"`
	Message            string `json:"message,omitempty"`
	IsCurrentDraft     bool   `json:"isCurrentDraft"`
	IsCurrentPublished bool   `json:"isCurrentPublished"`
	CreatedAt          string `json:"createdAt"`
	CreatedBy          string `json:"createdBy,omitempty"`
}
