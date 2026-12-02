/** Shared compiler types and constants (used by both compile and decompile). */
import type { PaginationSpec } from '@/types/dashboard';

/** Compile output: aligned with the backend CompositeSectionRequest (POST /versioning/pages/composite). */
export type CompiledSection = {
  /** Unique section key (multiple instances of the same function: fid, fid-2, fid-3…); references always use the key. */
  key: string;
  /** Group name: dialog sections are aggregated by group into one dialog; tab sections into one Tabs. */
  group?: string;
  /** Tab label (display='tab'): sections in the same group aggregate to the corresponding Tabs page by label. */
  tab?: string;
  /** Generic event bindings (publish-time trigger points). */
  events?: Array<{
    event: string;
    action: { kind: string; target: string; params?: Record<string, string> };
    chain?: Array<{ kind: string; target: string; params?: Record<string, string> }>;
  }>;
  functionId: string;
  view: 'table' | 'fields' | 'form';
  title: string;
  span: number;
  autoRun: boolean;
  refreshOn?: string[];
  /** Static form (staticForm): no function binding; form.jsonSchema is defined by the editor. */
  static?: boolean;
  form?: { jsonSchema: Record<string, unknown> };
  /** Explicit parameter mappings (sourceNodeId resolves to a section key at compile time). */
  inputAssignments?: Array<{
    target: string;
    kind: 'page_state' | 'literal';
    key?: string;
    path?: string;
    value?: unknown;
    /** Default fallback (U8): literal used when the page_state source value is missing/null. */
    transform?: { type: 'default'; params?: { value?: unknown } };
  }>;
  display?: 'inline' | 'dialog' | 'tab' | 'card';
  /** Card group title (display='card'): sections in the same group render into the same card. */
  cardTitle?: string;
  /** Section-level conditional visibility (U10): evaluated against page state; not rendered when false (execution unchanged).
   * Editor-state props.visibleWhen {expr,op,value} is split into key/path at compile time. */
  visibleWhen?: CompiledCondition;
  /** refreshOn cascade failure policy (U9): clear/keep/pause (empty = pause default). */
  cascadePolicy?: 'clear' | 'keep' | 'pause';
  rowActions?: CompiledAction[];
  toolbarActions?: CompiledAction[];
  onSuccessRefresh?: string[];
  /** User-overridden display columns (view=table): array = selection and order; [] = hide all; null = contract default. */
  columns?: string[] | null;
  /** Server-side pagination (view=table, D3): when enabled the published table fetches with
   * page/pageSize/offset; default = off (composite pages do not infer it, same contract as resource page listView.pagination). */
  pagination?: PaginationSpec;
  /** Row selection (view=table, D2 bulk-target verification): multiple=true enables checkbox
   * multi-select + selection bar (cross-page retention/count/target list/clear/filter-change verification); default =
   * existing single-select radio. identityKey is the row identity column (required for multi-select; falls back to the table identity column). */
  selection?: { multiple?: boolean; identityKey?: string };
};

/** Conditional shape of the compile output (wire ConditionSpec leaf): key = source section key. */
export type CompiledCondition = {
  kind: 'equals' | 'notEquals' | 'exists';
  key: string;
  path: string;
  value?: unknown;
};

export type CompiledAction = {
  label: string;
  targetSection: string;
  params?: Record<string, string>;
  danger?: boolean;
  chain?: Array<{ kind: string; target: string; params?: Record<string, string> }>;
};

export interface CompileResult {
  sections: CompiledSection[];
  warnings: string[];
  /** Canvas nodes that cannot be losslessly mapped to a PageSpec; saving must abort before the request is sent. */
  blockers: string[];
}

export const VIEW_MAP: Record<string, 'table' | 'fields' | 'form'> = {
  fnTable: 'table',
  fnFields: 'fields',
  fnForm: 'form',
  staticForm: 'form',
};

/** Legal section key characters (same rule as backend pageKey/section key: starts alphanumeric, may contain . _ -). */
export const SECTION_KEY_RE = /^[a-zA-Z0-9][a-zA-Z0-9._-]*$/;

/** Lenient shape of a spec section (read back from proposal/published PageSpec). */
export interface SpecSectionLike {
  key?: string;
  group?: string;
  /** Tab label (display=tab; LocalizedText or legacy string). */
  tab?: unknown;
  /** Card group title (display=card; LocalizedText or legacy string). */
  cardTitle?: unknown;
  events?: Array<{
    event: string;
    action: { kind: string; target: string; params?: Record<string, string> };
    chain?: Array<{ kind: string; target: string; params?: Record<string, string> }>;
  }>;
  bindingId?: string;
  functionId?: string;
  view?: string;
  title?: unknown;
  span?: number;
  /** Static form (staticForm): no binding; schema is defined by the editor. */
  static?: boolean;
  form?: { jsonSchema?: Record<string, unknown> };
  /** Explicit parameter mappings. */
  inputAssignments?: Array<{
    target: string;
    kind: 'page_state' | 'literal';
    key?: string;
    path?: string;
    value?: unknown;
    /** Default fallback (U8): literal used when the page_state source value is missing/null. */
    transform?: { type: 'default'; params?: { value?: unknown } };
  }>;
  autoRun?: boolean;
  refreshOn?: string[];
  display?: string;
  /** Section-level conditional visibility (lenient shape: kind/key/path/value; the nested composite
   * condition editor never produces it; decompile drops it with a warning when encountered). */
  visibleWhen?: { kind?: string; key?: string; path?: string; value?: unknown };
  /** refreshOn cascade failure policy (U9): clear/keep/pause (lenient shape). */
  cascadePolicy?: string;
  onSuccessRefresh?: string[];
  columns?: string[] | null;
  /** Row selection (view=table, D2): request-body shape (section level); decompile prefers
   * table.selection (published shape). */
  selection?: { multiple?: boolean; identityKey?: string };
  table?: {
    columns?: Array<{ key?: string }>;
    rowActions?: Array<Record<string, unknown>>;
    /** Server-side pagination (D3): lenient shape; decompile restores whitelist fields. */
    pagination?: { enabled?: boolean; defaultSize?: number; pageSizes?: number[] };
    /** Row selection (D2): published shape (CompositeSection.table.selection);
     * decompile restores whitelist fields back to node props. */
    selection?: { multiple?: boolean; identityKey?: string };
  };
  toolbar?: { actions?: Array<Record<string, unknown>> };
}
