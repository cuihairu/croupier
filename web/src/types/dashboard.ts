/**
 * Strongly-typed definitions for the Dashboard Resource/Page model
 *
 * This file is the single TypeScript type entry point for the Dashboard model.
 * All API DTOs, page components, and the service layer must reference the types here; defining duplicate structures is not allowed.
 *
 * JSON field names stay in sync with the Go spec package (internal/dashboard/spec/types.go).
 *
 * @module types/dashboard
 */

// ---------------------------------------------------------------------------
// Primitive type aliases
// ---------------------------------------------------------------------------

/** Multilingual text: locale code -> display text */
/**
 * Localized text contract (matching the backend spec.LocalizedText):
 * keys are BCP47 locales ("zh-CN" / "en-US"), the single shape the backend emits.
 * After service-layer normalization, self-invented short keys (zh/en/zh_cn) must not appear;
 * bare string values are only allowed in raw DTOs and must be normalized into this type.
 */
export type LocalizedText = {
  'zh-CN'?: string;
  'en-US'?: string;
  [locale: string]: string | undefined;
};

/** Extract localized text for the current locale; when absent, fall back to the system default language, then to any non-empty value. */
export function pickLocalizedText(
  value: LocalizedText | string | undefined | null,
  locale: string,
): string {
  if (!value) return '';
  if (typeof value === 'string') return value;
  const zh = value['zh-CN'];
  const en = value['en-US'];
  const name = locale.toLowerCase().startsWith('zh') ? zh || en : en || zh;
  if (name) return name;
  for (const text of Object.values(value)) {
    if (typeof text === 'string' && text) return text;
  }
  return '';
}

/** JSON primitive values, keeping core DTOs off unconstrained dynamic types */
export type JSONValue =
  null | boolean | number | string | JSONValue[] | { [key: string]: JSONValue };

/** JSON Schema object (draft-07 / 2020-12) */
export type JSONSchema = { [key: string]: JSONValue };

/** RFC 6901 JSON Pointer */
export type JsonPointer = string;

/** JSON scalar types */
export type JsonScalarType = 'string' | 'number' | 'integer' | 'boolean';

// ---------------------------------------------------------------------------
// Enums
// ---------------------------------------------------------------------------

/** Risk level */
export type RiskLevel = 'safe' | 'warning' | 'high' | 'danger';

/** Capability semantics of a function in the resource lifecycle */
export type CapabilityKind =
  'collection_query' | 'item_query' | 'create' | 'update' | 'delete' | 'action' | 'task' | 'report';

/** Function execution mode */
export type FunctionExecution = 'sync' | 'task';

/** Page type */
export type PageType = 'resource' | 'operation' | 'task' | 'report' | 'composite';

/** Purpose of a page binding at runtime */
export type PageBindingUsage =
  | 'query'
  | 'detail'
  | 'action'
  | 'task'
  | 'task_status'
  | 'task_events'
  | 'task_result'
  | 'task_cancel'
  | 'task_retry'
  | 'report';

/** Page binding execution mode */
export type PageExecutionMode = 'sync' | 'task';

/** Page execution result kind */
export type PageExecutionKind = 'sync' | 'task' | 'approval';

/** Page binding execution context; the server builds the function payload from the typed selectors. */
export interface BindingExecutionContext {
  form?: JSONValue;
  row?: JSONValue;
  selection?: JSONValue;
  detail?: JSONValue;
  pageState?: Record<string, JSONValue>;
}

/** Page execution function signature - used uniformly by all renderers */
export type PageExecuteFn = (
  bindingId: string,
  context: BindingExecutionContext,
) => Promise<PageExecutionResult>;

/** Task status query result */
export interface TaskStatusResult {
  taskId: string;
  // ARCH-014 D3: unknown = result not established after the agent session is lost (soft terminal state, not a failure).
  status: 'pending' | 'running' | 'completed' | 'failed' | 'cancelled' | 'unknown';
  progress?: number;
  message?: string;
  result?: JSONValue;
  error?: string;
  events?: TaskEvent[];
}

/** Approval status query result */
export interface ApprovalStatusResult {
  approvalId: string;
  status: 'pending' | 'approved' | 'rejected' | 'expired';
  functionId?: string;
  actor?: string;
  reason?: string;
  continuation?: boolean;
  resultKind?: 'sync' | 'task';
  taskId?: string;
  result?: JSONValue;
  updatedAt?: string;
}

/** Task event */
export interface TaskEvent {
  timestamp: string;
  type: 'info' | 'warning' | 'error' | 'progress';
  message: string;
  data?: JSONValue;
}

/** Form value type - used uniformly by all forms */
export type FormValues = Record<string, JSONValue>;

/** Diagnostic severity level */
export type DiagnosticSeverity = 'error' | 'warning' | 'info';

/** Semantic source precedence: platform_review > sdk_explicit > openapi_rest */
export type SemanticSource = 'openapi_rest' | 'sdk_explicit' | 'platform_review';

/** Match state between a published binding and the latest function contract */
export type BindingFreshnessStatus =
  | 'fresh'
  | 'contract_missing'
  | 'function_missing'
  | 'function_version_stale'
  | 'input_schema_stale'
  | 'output_schema_stale'
  | 'governance_stale'
  | 'execution_mode_stale';

// ---------------------------------------------------------------------------
// Diagnostic
// ---------------------------------------------------------------------------

/** Structured validation/readiness diagnostic message */
export interface Diagnostic {
  code: string;
  severity: DiagnosticSeverity;
  message: string;
  functionId?: string;
  field?: string;
}

/** Diagnostic for function contract changes against a published binding */
export interface BindingFreshnessDiagnostic {
  bindingId: string;
  functionId?: string;
  status: BindingFreshnessStatus;
  diagnostic: Diagnostic;
}

// ---------------------------------------------------------------------------
// Selector one-click sync (sync-selectors)
// ---------------------------------------------------------------------------

/** Sync report entry action: kept = retained / renamed = remapped / removed = dropped / added = filled in */
export type SelectorSyncAction =
  'kept' | 'renamed' | 'removed' | 'added' | 'type_changed' | 'shape_updated' | 'manual_required';

/** Remap confidence: high = exact match on the prev schema; low = heuristic */
export type SelectorSyncConfidence = 'high' | 'low';

/** Sync decision for an input assignment */
export interface SelectorSyncInputEntry {
  target: string;
  action: SelectorSyncAction;
  newTarget?: string;
  sourceKind?: string;
  confidence?: SelectorSyncConfidence;
  reason: string;
}

/** Sync decision for an output assignment */
export interface SelectorSyncOutputEntry {
  stateKey: string;
  source: string;
  action: SelectorSyncAction;
  newSource?: string;
  newShape?: string;
  required: boolean;
  confidence?: SelectorSyncConfidence;
  reason: string;
}

/** Selector sync report for a single binding */
export interface BindingSelectorSyncReport {
  bindingId: string;
  functionId?: string;
  changed: boolean;
  executionModeFixed?: boolean;
  input?: SelectorSyncInputEntry[];
  output?: SelectorSyncOutputEntry[];
  manual?: Diagnostic[];
}

/** Function approval policy, independent of the sync/task execution mode */
export interface ApprovalPolicy {
  required: boolean;
  policyKey?: string;
}

/** Function contract snapshot reference */
export interface FunctionRef {
  functionId: string;
  contractVersion?: string;
  inputSchemaDigest?: string;
  outputSchemaDigest?: string;
}

// ---------------------------------------------------------------------------
// FunctionSpec
// ---------------------------------------------------------------------------

/** Normalized capability spec for a single function */
export interface FunctionSpec {
  id: string;
  version: string;
  enabled: boolean;
  deprecated?: boolean;
  inputSchema?: JSONSchema;
  outputSchema?: JSONSchema;

  // Catalog/search text. These fields are not runtime menu or page labels.
  summary?: LocalizedText;
  description?: LocalizedText;

  // Executable capability contract.
  resource?: string;
  operation?: string;
  capability?: CapabilityKind;
  execution?: FunctionExecution;
  approval: ApprovalPolicy;

  // Governance
  risk?: RiskLevel;
  permission?: string;
  tags?: string[];

  // Normalization diagnostics
  diagnostics?: Diagnostic[];
}

// ---------------------------------------------------------------------------
// ResourceSpec
// ---------------------------------------------------------------------------

/** Resource category spec */
export interface ResourceCategorySpec {
  key: string;
  labels: LocalizedText;
}

/** Stable business resource or capability-domain spec */
export interface ResourceSpec {
  key: string;
  labels: LocalizedText;
  description?: LocalizedText;
  category: ResourceCategorySpec;
  order?: number;
  tags?: string[];
  operations?: OperationSpec[];
  diagnostics?: Diagnostic[];
}

// ---------------------------------------------------------------------------
// OperationSpec
// ---------------------------------------------------------------------------

/** Operation semantics of a function within a resource/page */
export interface OperationSpec {
  functionId: string;
  resourceKey?: string;
  operation: string;
  capability?: CapabilityKind;
  execution?: FunctionExecution;
  approval: ApprovalPolicy;
  risk?: RiskLevel;
  permission?: string;
  enabled: boolean;
  diagnostics?: Diagnostic[];
}

// ---------------------------------------------------------------------------
// PageSpec
// ---------------------------------------------------------------------------

/** Page category spec (T-M8: category names come from menu_items.labels; only the positioning key is kept) */
export interface PageCategorySpec {
  key: string;
  order?: number;
}

/** Page function binding */
export interface PageFunctionBinding {
  id: string;
  functionId: string;
  usage: PageBindingUsage;
  selectors?: BindingSelectors;
  execution: PageBindingExecution;
}

/** Page binding selector set */
export interface BindingSelectors {
  input: SelectorAST;
  output?: OutputAssignment[];
}

/** Selector AST */
export interface SelectorAST {
  // A nil slice on the Go side serializes to null (e.g. a list binding with no params); consumers must treat it as nullable
  assignments: InputAssignment[] | null;
}

/** Input selector assignment */
export interface InputAssignment {
  target: JsonPointer;
  source: ValueSource;
}

/** Output selector assignment */
export interface OutputAssignment {
  stateKey: string;
  source: JsonPointer;
  shape: OutputResultShape;
}

/** Output result shape */
export type OutputResultShape = 'scalar' | 'object' | 'collection' | 'task' | 'dataset';

/** Value source */
export interface ValueSource {
  kind: ValueSourceKind;
  path?: JsonPointer;
  key?: string;
  value?: JSONValue;
  transform?: TransformSpec;
}

/** Value source kind */
export type ValueSourceKind = 'form' | 'row' | 'selection' | 'detail' | 'page_state' | 'literal';

/** Selector transform */
export interface TransformSpec {
  /** Controlled transform whitelist: pick = extract fields from the selected row / rename = rename fields of the whole object (U8)/
   * default = fall back when the value is missing or null (U8). */
  type: 'pick' | 'rename' | 'default';
  /** rename: mapping table of source field name -> target field name (output contains only mapped fields; controlled whitelist);
   * default: { value: fallback literal }. */
  params?: Record<string, JSONValue>;
}

/** Page binding execution policy */
export interface PageBindingExecution {
  mode: PageExecutionMode;
  requireConfirm?: boolean;
}

/** Orchestration fields shared by the four page types. */
interface PageSpecBase {
  pageKey: string;
  resourceKey?: string;
  title: LocalizedText;
  description?: LocalizedText;
  category: PageCategorySpec;
  order?: number;
  icon?: string;
  navigation?: NavigationSpec;
  bindings: PageFunctionBinding[];
  /** Page-level component template snapshot (U11 update notice): the key + the template
   * digest at instantiation time are recorded; when the editor opens the page it compares
   * against the template library's current value and shows "the template in use has a newer version" on mismatch. Notice only, no auto sync (copy semantics); not part of publish validation. */
  componentTemplates?: ComponentTemplateUsage[];
}

/** Marker for the component template a page uses (key + the template content digest at instantiation time). */
export interface ComponentTemplateUsage {
  key: string;
  digest: string;
}

/** Composite page: section layout, one function bound per section, sections linked via page_state. */
export interface CompositePageSpec {
  sections: CompositeSection[];
}

/** Composite page section: binding + view shape + linkage declaration. */
export interface CompositeSection {
  key: string;
  bindingId: string;
  title?: LocalizedText;
  view: 'table' | 'fields' | 'form' | 'actions' | 'toolbar';
  span?: number;
  autoRun?: boolean;
  refreshOn?: string[];
  /** inline (default, inside the grid) | dialog (modal, triggered by button/row action) | tab (tab page,
   * sections in the same group are aggregated by tab label into the corresponding Tabs page). */
  display?: 'inline' | 'dialog' | 'tab' | 'card';
  /** Dialog grouping: dialog sections with the same group render into the same dialog; action targets point at the group.
   * With display=tab it is the tab group name (the same group renders into one Tabs); with display=card it is the
   * card group name (the same group renders into one Card). */
  group?: string;
  /** Tab label (display=tab): sections in the same group are aggregated by label into the corresponding Tabs page. */
  tab?: LocalizedText;
  /** Card group title (display=card): the group title used when sections of the same
   * group render into one card; falls back to the group name when absent. */
  cardTitle?: LocalizedText;
  /** Static form: not bound to a function; its values only merge into page state for refreshOn/action-chain consumption. */
  static?: boolean;
  /** Explicit parameter mapping (P0): target = /param path, overriding same-name auto mapping.
   * kind = page_state (key = upstream section key, path = /field) or literal (value). */
  inputAssignments?: Array<{
    target: string;
    kind: 'page_state' | 'literal';
    key?: string;
    path?: string;
    value?: unknown;
  }>;
  /** General event bindings (publish trigger points): rowClick/rowSelected/success/error/click. */
  events?: CompositeEventBinding[];
  /** Section-level conditional visibility (U10): evaluated against page state
   * (ConditionSpec.key = source section key); when false the section is not rendered
   * (execution unchanged - autoRun/refreshOn still run). Only inline/tab sections participate; dialog sections ignore it. */
  visibleWhen?: ConditionSpec;
  /** refreshOn cascade failure policy (U9): this section's behavior when the latest result of any
   * upstream dependency failed - clear = clear this section's data / keep = keep the last result
   * (silently) / pause = skip this rerun, keep data and notify. Default is pause. */
  cascadePolicy?: 'clear' | 'keep' | 'pause';
  /** List of section keys to re-run automatically after the operation succeeds. */
  onSuccessRefresh?: string[];
  table?: {
    columns: ColumnSpec[];
    /** Server-side pagination (isomorphic with the resource page PaginationSpec): when enabled the renderer
     * requests by page/pageSize and derives offset; by default client-side pagination applies (no paging request). */
    pagination?: PaginationSpec;
    rowSchema?: Record<string, unknown>;
    identityKey?: string;
    /** Row selection (D2 batch target verification): single-select radio by default (rowSelected
     * event semantics unchanged); multiple=true enables checkbox multi-select plus a selection bar
     * (keeps selection/count/target list/clear across pages, and verifies on filter changes); row identity is taken
     * in selection.identityKey -> identityKey order (multi-select requires a stable identity column, otherwise keys misalign across pages). */
    selection?: { multiple?: boolean; identityKey?: string };
    rowActions?: CompositeRowAction[];
  };
  fields?: DetailFieldSpec[];
  form?: FormPresentationSpec;
  toolbar?: CompositeToolbarSpec;
}

/** Event binding: event name -> action step (including chain and parameter sources). */
export interface CompositeEventBinding {
  event: string;
  action: { kind: string; target: string; params?: Record<string, string> };
  chain?: Array<{ kind: string; target: string; params?: Record<string, string> }>;
}

/** Table row action: opens a modal form (row fields are mapped into parameters). */
export interface CompositeRowAction {
  label: LocalizedText;
  targetSection?: string;
  /** Target form parameter name -> this row's field name. */
  params?: Record<string, string>;
  danger?: boolean;
  /** Action chain: executed in order after the primary action (runBinding/refreshNode). */
  chain?: Array<{ kind: 'runBinding' | 'refreshNode'; target: string }>;
}

/** Toolbar button group. */
export interface CompositeToolbarSpec {
  actions: Array<{
    label: LocalizedText;
    targetSection?: string;
    params?: Record<string, string>;
    danger?: boolean;
    chain?: Array<{ kind: 'runBinding' | 'refreshNode'; target: string }>;
  }>;
}

/** Complete page orchestration spec. Page type and page body must correspond one-to-one. */
export type PageSpec =
  | (PageSpecBase & {
      type: 'resource';
      resource: ResourcePageSpec;
      operation?: never;
      task?: never;
      report?: never;
    })
  | (PageSpecBase & {
      type: 'operation';
      resource?: never;
      operation: OperationPageSpec;
      task?: never;
      report?: never;
    })
  | (PageSpecBase & {
      type: 'task';
      resource?: never;
      operation?: never;
      task: TaskPageSpec;
      report?: never;
    })
  | (PageSpecBase & {
      type: 'report';
      resource?: never;
      operation?: never;
      task?: never;
      report: ReportPageSpec;
      composite?: never;
    })
  | (PageSpecBase & {
      type: 'composite';
      resource?: never;
      operation?: never;
      task?: never;
      report?: never;
      composite: CompositePageSpec;
    });

/** Page navigation spec */
export interface NavigationSpec {
  title: LocalizedText;
  breadcrumb?: BreadcrumbItem[];
  showBack?: boolean;
  backPath?: string;
}

/** Breadcrumb item */
export interface BreadcrumbItem {
  title: LocalizedText;
  path?: string;
}

/** Resource page spec */
export interface ResourcePageSpec {
  listView?: ListViewSpec;
  detailView?: DetailViewSpec;
  actions?: ActionSpec[];
  createForm?: FormPresentationSpec;
  updateForm?: FormPresentationSpec;
  deleteAction?: ConfirmActionSpec;
}

/** List view spec */
export interface ListViewSpec {
  identityKey?: string;
  rowSchema?: JSONSchema;
  columns: ColumnSpec[];
  defaultSort?: SortSpec;
  filters?: FilterSpec[];
  pagination?: PaginationSpec;
  rowActions?: ActionSpec[];
  batchActions?: ActionSpec[];
  toolbarActions?: ActionSpec[];
}

/** Column spec */
export interface ColumnSpec {
  key: string;
  title: LocalizedText;
  dataType: 'string' | 'number' | 'boolean' | 'date' | 'datetime' | 'enum';
  width?: number;
  fixed?: 'left' | 'right';
  sortable?: boolean;
  filterable?: boolean;
  visible?: boolean;
  enum?: EnumOption[];
  format?: string;
  render?: 'tag' | 'link' | 'copy' | 'status';
  /** Column unit suffix (x-field-unit hint, D5), e.g. gold/piece */
  unit?: LocalizedText;
}

/** Enum option */
export interface EnumOption {
  value: string;
  label: LocalizedText;
  color?: string;
}

/** Remote option source (F9): points at a collection_query function registered in the same scope */
export interface RemoteOptionsSpec {
  /** Data source function ID, e.g. "player.list"; the call goes through existing RBAC */
  functionId: string;
  // Path to the result label value; supports * as a wildcard array segment, e.g. "/items/*/name"
  labelPath?: string;
  // Path to the result value, e.g. "/items/*/id"
  valuePath?: string;
  /** Search keyword parameter name; once set, dropdown search re-invokes with this parameter */
  searchParam?: string;
}

/** Sort spec */
export interface SortSpec {
  field: string;
  order: 'asc' | 'desc';
}

/** Filter spec */
export interface FilterSpec {
  key: string;
  title: LocalizedText;
  type: 'text' | 'select' | 'date' | 'daterange' | 'number';
  options?: EnumOption[];
}

/** Pagination spec */
export interface PaginationSpec {
  enabled: boolean;
  defaultSize?: number;
  pageSizes?: number[];
}

/** Detail view spec */
export interface DetailViewSpec {
  fields: DetailFieldSpec[];
  actions?: ActionSpec[];
  layout?: 'vertical' | 'horizontal' | 'grid';
}

/** Detail field spec */
export interface DetailFieldSpec {
  key: string;
  title: LocalizedText;
  dataType: string;
  span?: number;
  render?: string;
  visible?: boolean;
}

/** Action spec */
export interface ActionSpec {
  key: string;
  title: LocalizedText;
  icon?: string;
  type?: 'primary' | 'default' | 'danger' | 'link';
  confirm?: boolean;
  confirmTitle?: LocalizedText;
  confirmDescription?: LocalizedText;
  bindingId?: string;
  permission?: string;
  risk?: RiskLevel;
  /** Row action with a form: identity is injected from the row; the remaining fields are collected by a SchemaFormRenderer popup */
  form?: FormPresentationSpec;
}

/** Confirmation action spec */
export interface ConfirmActionSpec {
  title: LocalizedText;
  description?: LocalizedText;
  confirmText: LocalizedText;
  cancelText?: LocalizedText;
  bindingId: string;
  permission?: string;
  risk?: RiskLevel;
}

/** Operation page spec */
export interface OperationPageSpec {
  form: FormPresentationSpec;
  confirm?: ConfirmActionSpec;
  resultView?: ResultViewSpec;
}

/** Task page spec */
export interface TaskPageSpec {
  form: FormPresentationSpec;
  taskView: TaskViewSpec;
  resultView?: ResultViewSpec;
}

/** Task view spec */
export interface TaskViewSpec {
  taskIdStateKey: string;
  statusBindingId: string;
  statusStatePath: JsonPointer;
  eventsBindingId?: string;
  resultBindingId?: string;
  cancelBindingId?: string;
  retryBindingId?: string;
  showTimeline: boolean;
  showProgress: boolean;
  showEvents: boolean;
  cancelable: boolean;
  retryable: boolean;
}

/** Report page spec */
export interface ReportPageSpec {
  queryForm: FormPresentationSpec;
  dataset: DatasetSpec;
  charts?: ChartSpec[];
  table?: ListViewSpec;
  exportable?: boolean;
}

/** Dataset spec */
export interface DatasetSpec {
  dimensions: DimensionSpec[];
  metrics: MetricSpec[];
}

/** Dimension spec */
export interface DimensionSpec {
  key: string;
  title: LocalizedText;
  dataType: 'string' | 'number' | 'date';
}

/** Metric spec */
export interface MetricSpec {
  key: string;
  title: LocalizedText;
  dataType: 'number';
  aggType?: 'sum' | 'avg' | 'count' | 'min' | 'max';
  format?: 'number' | 'percent' | 'currency';
}

/** Chart spec */
export interface ChartSpec {
  type: 'line' | 'bar' | 'pie' | 'area' | 'scatter';
  title: LocalizedText;
  xField?: string;
  yField?: string;
  seriesField?: string;
  groupField?: string;
}

/** Result view spec */
export interface ResultViewSpec {
  fields?: ResultFieldSpec[];
  successMessage?: LocalizedText;
  errorMessage?: LocalizedText;
}

/** Result field spec */
export interface ResultFieldSpec {
  key: string;
  title: LocalizedText;
  dataType: string;
  render?: string;
}

/** Form presentation spec */
export interface FormPresentationSpec {
  jsonSchema: JSONSchema;
  layout?: FormLayout;
  groups?: FormGroupSpec[];
  fields?: FormFieldSpec[];
  submitButton?: FormButtonSpec;
  cancelButton?: FormButtonSpec;
  /** Named presentation variants (SUI-031): array order is the management list order; additive optional fields */
  variants?: FormVariantSpec[];
  /** Default variant key in effect; undeclared = the base presentation (original form) applies */
  defaultVariant?: string;
}

/** Form layout */
export type FormLayout = 'vertical' | 'horizontal' | 'inline' | 'grid';

/** Form group spec */
export interface FormGroupSpec {
  key: string;
  title?: LocalizedText;
  fields: string[];
  collapsible?: boolean;
  collapsed?: boolean;
}

/** Form field spec */
export interface FormFieldSpec {
  key: string;
  widget?: FormWidget;
  label?: LocalizedText;
  placeholder?: LocalizedText;
  description?: LocalizedText;
  /** Explicit field semantics (x-field-role, D5): identity|status|reason|expiry|amount|quantity */
  role?: 'identity' | 'status' | 'reason' | 'expiry' | 'amount' | 'quantity';
  /** Display unit suffix (x-field-unit, D5), e.g. gold/piece */
  unit?: LocalizedText;
  /** Quantity/amount counted per selected target individually (x-field-per-target, D2): batch confirmation shows the total separately when target count > 1 */
  perTarget?: boolean;
  width?: number;
  order?: number;
  visible?: boolean;
  visibleWhen?: ConditionSpec;
  disabled?: boolean;
  required?: boolean;
  defaultValue?: JSONValue;
  enumOptions?: EnumOption[];
  /** Remote option source (derived from x-options-source); mutually exclusive with enumOptions, remoteOptions takes precedence */
  remoteOptions?: RemoteOptionsSpec;
  widgetProps?: Record<string, JSONValue>;
  validationRules?: ValidationRule[];
}

/** Field visibility condition (key = identifier of the source section for a section-level condition:
 * when non-empty, evaluated by addressing page state results[key]; empty = relative path within the form - the original field-level semantics) */
export type ConditionSpec =
  | { kind: 'equals'; path: JsonPointer; key?: string; value: JSONValue }
  | { kind: 'notEquals'; path: JsonPointer; key?: string; value: JSONValue }
  | { kind: 'exists'; path: JsonPointer; key?: string }
  | { kind: 'all'; conditions: ConditionSpec[] }
  | { kind: 'any'; conditions: ConditionSpec[] };

/** Form widget type */
export type FormWidget =
  | 'Input'
  | 'TextArea'
  | 'InputNumber'
  | 'Password'
  | 'Select'
  | 'MultiSelect'
  | 'Radio'
  | 'Checkbox'
  | 'Switch'
  | 'DatePicker'
  | 'TimePicker'
  | 'DateRange'
  | 'Upload'
  | 'ImageUpload'
  | 'FileUpload'
  | 'RichText'
  | 'Code'
  | 'Cascader'
  | 'TreeSelect'
  | 'Color'
  | 'Slider'
  | 'Rate'
  | 'JSON'
  | 'KeyValue'
  | 'Array'
  | 'Object';

/** Validation rule */
export interface ValidationRule {
  type: 'required' | 'min' | 'max' | 'pattern' | 'custom';
  value?: JSONValue;
  message: LocalizedText;
}

/** Form button spec */
export interface FormButtonSpec {
  text: LocalizedText;
  type?: 'primary' | 'default' | 'danger' | 'link';
  icon?: string;
  loading?: boolean;
}

/** Named presentation variants (SUI-031): multiple named presentation shapes of the same form,
 * sharing schema, Binding, and invocation governance; they only carry SUI-045 pure presentation
 * overrides. Invocation-related items (required/
 * defaultValue/visible/visibleWhen/disabled/validationRules) and jsonSchema are not on the type surface - no variant may alter the invocation contract */
export interface FormVariantSpec {
  /** Variant key: unique within this form (no reserved keys; "standard"/"compact" are ordinary user-chosen keys) */
  key: string;
  /** Operator-visible name (style list / switch UI) */
  title?: LocalizedText;
  /** Page-level layout override; inherited from the base when undeclared */
  layout?: FormLayout;
  /** Group override; inherited from the base when undeclared (replaced wholesale, not merged per group) */
  groups?: FormGroupSpec[];
  /** Per-field pure presentation overrides (keys same as SUI-019; entries with the same key as the base are merged by attribute) */
  fields?: FormVariantFieldSpec[];
  /** Submit button override; inherited from the base when undeclared */
  submitButton?: FormButtonSpec;
  /** Cancel button override; inherited from the base when undeclared */
  cancelButton?: FormButtonSpec;
}

/** Variant per-field pure presentation subset: publish validation rejects invocation-related keys (form_variant_illegal_override) */
export interface FormVariantFieldSpec {
  /** Same as FormFieldSpec.key: bare top-level property name or JSON Pointer (RFC 6901) */
  key: string;
  widget?: FormWidget;
  label?: LocalizedText;
  placeholder?: LocalizedText;
  description?: LocalizedText;
  /** Explicit field semantics (D5): identity|status|reason|expiry|amount|quantity */
  role?: 'identity' | 'status' | 'reason' | 'expiry' | 'amount' | 'quantity';
  /** Display unit suffix (D5) */
  unit?: LocalizedText;
  /** Quantity/amount counted per selected target individually (D2) */
  perTarget?: boolean;
  /** 12-column protocol value 1-12 (SUI-028) */
  width?: number;
  order?: number;
  enumOptions?: EnumOption[];
  /** Remote option source; mutually exclusive with enumOptions, remoteOptions takes precedence */
  remoteOptions?: RemoteOptionsSpec;
  widgetProps?: Record<string, JSONValue>;
}

// ---------------------------------------------------------------------------
// PublishedPageSpec
// ---------------------------------------------------------------------------

/** Published immutable page snapshot */
export type PublishedPageSpec = PageSpec & {
  gameId?: string;
  env?: string;
  version: number;
  publishedAt: string;
  publishedBy?: string;
  rendererSchemaVersion: string;
  baseProposalKey?: string;
  baseProposalVersion?: number;
  functionDigest?: string;
  semanticsDigest?: string;
  generatorVersion?: string;
  bindingContracts: BindingContractSnapshot[];
  bindingFreshness?: BindingFreshnessDiagnostic[];
};

/** Function contract snapshot of a published page binding */
export interface BindingContractSnapshot {
  bindingId: string;
  functionId: string;
  functionVersion?: string;
  inputSchemaDigest?: string;
  outputSchemaDigest?: string;
  risk?: RiskLevel;
  permission?: string;
  approval: ApprovalPolicy;
  executionMode: PageExecutionMode;
  rendererSchemaVersion: string;
}

/** The page renderer only consumes this execution result structure, not the raw function response */
export interface PageExecutionResult {
  kind: PageExecutionKind;
  requestId: string;
  traceId?: string;
  data?: JSONValue;
  taskId?: string;
  approvalId?: string;
  diagnostics?: Diagnostic[];
  /**
   * Idempotent replay marker (filled in by the client; the server result body has no such field):
   * this return was read back from an execution record already persisted on the server rather than a new dispatch; the console service sets it when unwrapping the response envelope.
   */
  replayed?: boolean;
}

// ---------------------------------------------------------------------------
// ConsoleMenuSpec
// ---------------------------------------------------------------------------

/** Runtime console menu item */
export interface ConsoleMenuItem {
  key: string;
  path: string;
  title: LocalizedText;
  locale: boolean; // dynamic menu items are always false
  icon?: string;
  order?: number;
  children?: ConsoleMenuItem[];
}

/** Runtime console menu spec */
export interface ConsoleMenuSpec {
  items: ConsoleMenuItem[];
}

// ---------------------------------------------------------------------------
// Page proposal quality
// ---------------------------------------------------------------------------

/** Generated page proposal quality */
export type GeneratedPageQuality = 'ready' | 'basic' | 'needs_review';

// ---------------------------------------------------------------------------
// Page draft
// ---------------------------------------------------------------------------

/** Page draft status */
export type PageDraftStatus = 'draft' | 'published' | 'archived';

/** Page draft summary (for lists) */
export interface PageSpecDraftSummary {
  gameId?: string;
  env?: string;
  pageKey: string;
  type: PageType;
  /** All resources involved in the page (#30): resourceKey union the binding function contract
   *  resources; computed by the server on read, deduplicated and sorted ascending; multi-resource pages are expanded here. */
  resources?: string[];
  resourceKey?: string;
  title: LocalizedText;
  category: PageCategorySpec;
  /** Attached menu (menu_items.id); null/absent = not attached (excluded from console navigation). */
  menuId?: number | null;
  status: PageDraftStatus;
  draftRevision: number;
  publishedVersion?: number;
  updatedAt: string;
  updatedBy?: string;
}

/** Page draft detail */
export type PageSpecDraft = PageSpec & {
  gameId?: string;
  env?: string;
  status: PageDraftStatus;
  draftRevision: number;
  /** Attached menu (menu_items.id); null/absent = not attached (excluded from console navigation). */
  menuId?: number | null;
  publishedVersion?: number;
  diagnostics?: Diagnostic[];
  bindingFreshness?: BindingFreshnessDiagnostic[];
  updatedAt: string;
  updatedBy?: string;
};

/** Page version record */
export interface PageVersionItem {
  version: number;
  status: string;
  message?: string;
  isCurrentDraft: boolean;
  isCurrentPublished: boolean;
  createdAt: string;
  createdBy?: string;
}

// ---------------------------------------------------------------------------
// Resource catalog
// ---------------------------------------------------------------------------

/** Resource catalog item */
export interface ResourceCatalogItem {
  resourceKey: string;
  labels: LocalizedText;
  description?: LocalizedText;
  categoryKey?: string;
  status: 'identified' | 'pending' | 'conflict' | 'not_executable';
  functions: FunctionInfo[];
  semantics?: SemanticsInfo;
  diagnostics?: DiagnosticInfo[];
  affectedPages?: AffectedPageInfo[];
}

/** Resource category aggregate item (GET /resource-catalog/categories, server-side distinct + count) */
export interface ResourceCategoryOption {
  categoryKey: string;
  count: number;
}

/** Function info */
export interface FunctionInfo {
  id: number;
  functionId: string;
  version: string;
  capability: CapabilityKind;
  execution: FunctionExecution;
  risk: RiskLevel;
  enabled: boolean;
  source: string;
}

/** Semantics info */
export interface SemanticsInfo {
  version: number;
  hasIdentity: boolean;
  hasCollection: boolean;
  hasCreate: boolean;
  hasUpdate: boolean;
  hasDelete: boolean;
  hasActions: boolean;
  hasTasks: boolean;
  hasReports: boolean;
  source: string;
  sourceDigest?: string;
  identityField?: string;
  identityFieldType?: 'string' | 'number' | 'integer' | 'boolean';
  identityPath?: string;
  collectionQueryId?: number;
  collectionPath?: string;
  pageFieldName?: string;
  pageSizeFieldName?: string;
  itemsFieldName?: string;
  totalFieldName?: string;
  itemQueryId?: number;
  itemPath?: string;
  createId?: number;
  updateId?: number;
  deleteId?: number;
  actions?: ActionSemanticInfo[];
  tasks?: TaskSemanticInfo[];
  reports?: ReportSemanticInfo[];
  unresolvedConflicts: number;
}

/** Resource action semantics: describes capability context only, not button UI */
export interface ActionSemanticInfo {
  functionId: string;
  subject: 'resource_item' | 'resource_selection' | 'none';
  identityInput?: string;
}

/** Task semantics: describes task lifecycle capability only, not page UI */
export interface TaskSemanticInfo {
  start: FunctionRef;
  taskId: TaskIdSemanticInfo;
  status: TaskStatusSemanticInfo;
  events?: TaskEventsSemanticInfo;
  result?: TaskResultSemanticInfo;
  cancel?: TaskCommandSemanticInfo;
  retry?: TaskCommandSemanticInfo;
}

export interface TaskIdSemanticInfo {
  resultPath: JsonPointer;
  valueType: JsonScalarType;
}

export interface TaskStatusSemanticInfo {
  function: FunctionRef;
  taskIdInput: JsonPointer;
  statePath: JsonPointer;
}

export interface TaskEventsSemanticInfo {
  function: FunctionRef;
  taskIdInput: JsonPointer;
  eventsPath: JsonPointer;
}

export interface TaskResultSemanticInfo {
  function: FunctionRef;
  taskIdInput: JsonPointer;
  resultPath: JsonPointer;
}

export interface TaskCommandSemanticInfo {
  function: FunctionRef;
  taskIdInput: JsonPointer;
}

/** Report semantics: describes dataset semantics only, not chart UI */
export interface ReportSemanticInfo {
  query: FunctionRef;
  datasetPath: JsonPointer;
  dimensions: JsonPointer[];
  metrics: JsonPointer[];
}

/** Diagnostic info */
export interface DiagnosticInfo {
  code: string;
  severity: DiagnosticSeverity;
  message: string;
  functionId?: string;
  field?: string;
}

/** Admin request to supplement resource semantics; describes capability semantics only, not page UI */
export interface UpdateResourceSemanticsRequest {
  identityField?: string;
  identityFieldType?: 'string' | 'number' | 'integer' | 'boolean';
  identityPath?: string;
  collectionQueryId?: number;
  collectionPath?: string;
  pageFieldName?: string;
  pageSizeFieldName?: string;
  itemsFieldName?: string;
  totalFieldName?: string;
  itemQueryId?: number;
  itemPath?: string;
  createId?: number;
  updateId?: number;
  deleteId?: number;
  actions?: ActionSemanticInfo[];
  tasks?: TaskSemanticInfo[];
  reports?: ReportSemanticInfo[];
  changeReason?: string;
}

/** Single-field semantics conflict */
export interface SemanticConflictInfo {
  field: string;
  values: Partial<Record<SemanticSource, string>>;
  resolution?: SemanticSource;
  resolvedAt?: string;
  resolvedBy?: string;
}

/** Single-field semantics provenance */
export interface SemanticProvenanceInfo {
  field: string;
  source: SemanticSource;
  confidence: 'high' | 'low';
  status: 'effective' | 'overridden' | 'conflict';
  value?: string;
  updatedAt: string;
  updatedBy: string;
}

/** Resource semantics conflict and provenance response */
export interface ResourceSemanticConflicts {
  conflicts: SemanticConflictInfo[];
  provenance: SemanticProvenanceInfo[];
}

/** Semantics conflict resolution request */
export interface ResolveSemanticConflictRequest {
  chosenSource: SemanticSource;
  reason?: string;
}

/** Resource semantics version record */
export interface ResourceSemanticVersionInfo {
  version: number;
  sourceDigest?: string;
  changeReason?: string;
  createdAt: string;
  createdBy?: string;
}

/** Resource semantics versions response */
export interface ResourceSemanticVersions {
  items: ResourceSemanticVersionInfo[];
  total: number;
}

/** Affected page kind */
export type AffectedPageKind = 'draft' | 'published' | 'proposal';

/** Summary of pages/proposals affected by a resource change */
export interface AffectedPageInfo {
  pageKey: string;
  pageType?: PageType | string;
  title?: LocalizedText;
  kind: AffectedPageKind;
  status?: string;
  draftRevision?: number;
  publishedVersion?: number;
  proposalKey?: string;
  proposalQuality?: ProposalQuality;
  proposalStatus?: ProposalStatus;
  stale?: boolean;
  bindingFreshness?: BindingFreshnessDiagnostic[];
  updatedAt?: string;
}

// ---------------------------------------------------------------------------
// Page proposal
// ---------------------------------------------------------------------------

/** Proposal status */
export type ProposalStatus = 'pending' | 'accepted' | 'rejected' | 'expired';

/** Proposal quality */
export type ProposalQuality = GeneratedPageQuality;

/** Page proposal */
export interface PageProposal {
  id: number;
  gameId?: string;
  env?: string;
  proposalKey: string;
  pageKey: string;
  pageType: PageType;
  resourceKey?: string;
  quality: ProposalQuality;
  generatorVersion: string;
  functionDigest?: string;
  semanticsDigest?: string;
  title: LocalizedText;
  description?: LocalizedText;
  categoryKey?: string;
  pageSpec: PageSpec;
  diagnostics?: DiagnosticInfo[];
  status: ProposalStatus;
  /** The target page has been materialized (draft or published): the publish entry should switch to the Page Studio editing flow */
  pageExists?: boolean;
  updatedAt: string;
  updatedBy?: string;
}

/** Default page issue that cannot be materialized; carries no PageSpec */
export interface BlockedProposalIssue {
  id: number;
  gameId?: string;
  env?: string;
  resourceKey?: string;
  functionId?: string;
  sourceDigests?: string[];
  diagnostics?: DiagnosticInfo[];
  repairHint?: LocalizedText;
  status: 'open' | 'resolved' | 'dismissed';
  updatedAt: string;
  updatedBy?: string;
}

/** Stale Draft/Published page summary */
export interface ContractChangeInfo {
  pageKey: string;
  pageType: PageType;
  resourceKey?: string;
  title?: LocalizedText;
  categoryKey?: string;
  kind: 'draft' | 'published';
  status?: string;
  draftRevision?: number;
  publishedVersion?: number;
  bindingFreshness?: BindingFreshnessDiagnostic[];
  updatedAt?: string;
  updatedBy?: string;
}

/** Page Studio three-queue inbox */
export interface ProposalInbox {
  publishable: PageProposal[];
  needsReview: PageProposal[];
  blockedIssues: BlockedProposalIssue[];
  contractChanges: ContractChangeInfo[];
  summary: {
    publishable: number;
    needsReview: number;
    blockedIssues: number;
    contractChanges: number;
  };
}

// ---------------------------------------------------------------------------
// Versioning
// ---------------------------------------------------------------------------

/** Change type */
export type ChangeType =
  'function_update' | 'semantic_update' | 'proposal_update' | 'draft_update' | 'publish';

/** Change item */
export interface ChangeItem {
  type: ChangeType;
  timestamp: string;
  version?: number;
  summary: string;
  details?: JSONValue;
  actor?: string;
}

/** Current state */
export interface CurrentState {
  functionVersion?: string;
  semanticVersion?: number;
  proposalVersion?: number;
  draftRevision?: number;
  publishedVersion?: number;
}

/** Change chain */
export interface ChangeChain {
  pageKey: string;
  resourceKey: string;
  items: ChangeItem[];
  current: CurrentState;
}

/** Merge strategy */
export type MergeStrategy = 'auto' | 'accept' | 'reject' | 'manual';

/** Conflict resolution */
export interface ConflictResolution {
  path: string;
  acceptNew: boolean;
  value?: JSONValue;
}

/** Merge request */
export interface MergeRequest {
  /** Non-dry-run write operations must carry the current draft revision. */
  expectedDraftRevision?: number;
  strategy: MergeStrategy;
  dryRun?: boolean;
  conflicts?: ConflictResolution[];
  reason?: string;
}

/** Merge response */
export interface MergeResponse {
  merged: number;
  conflicts: number;
  message: string;
  draftRevision?: number;
  autoMergeItems?: MergeItemInfo[];
  conflictItems?: MergeConflictInfo[];
}

/** Auto-merged display field */
export interface MergeItemInfo {
  field: string;
  baseValue?: JSONValue;
  draftValue?: JSONValue;
  latestValue?: JSONValue;
  mergedValue?: JSONValue;
  reason: string;
}

/** Merge conflict requiring manual confirmation */
export interface MergeConflictInfo {
  field: string;
  baseValue?: JSONValue;
  draftValue?: JSONValue;
  latestValue?: JSONValue;
  reason: string;
}
