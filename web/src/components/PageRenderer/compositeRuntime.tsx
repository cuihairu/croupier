import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { MutableRefObject, ReactNode } from 'react';
import { App, Descriptions, Typography } from 'antd';
import { ExclamationCircleOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import { extractErrorMessage } from '@/utils/errors';
import { localizedText } from '@/utils/localizedText';
import { safeExternalHref } from '@/utils/safeUrl';
import { extractApiErrorCode } from '@/utils/apiError';
import { resolveStepParams } from './runtime';
import { describeExecFailure, describeExecOutcome, isErrorExecResult } from './execFeedback';
import type { ExecFailure, ExecOutcome } from './execFeedback';
import { confirmPayloadChanged, describeConfirmEntries } from './confirmContent';
import type { ConfirmEntry } from './confirmContent';
import type {
  FormPresentationSpec,
  FormValues,
  LocalizedText,
  PageExecutionResult,
  PaginationSpec,
} from '@/types/dashboard';

/**
 * Form section submission outcome: ok=true only means the business execution succeeded (sync result), and the caller
 * closes the dialog on that basis; replayed=true means this return is an idempotent replay (read back from a
 * server-persisted result, not newly dispatched) - the result is still a success, but the feedback copy must state it was not re-executed.
 */
export type SubmitFormOutcome = { ok: true; replayed: boolean } | { ok: false };

/**
 * B1 runtime core (the single implementation of state/cascading/action chains): the published composite page
 * renderer (CompositeRenderer) and the editor preview (PreviewRuntime) share one state machine - result ledger,
 * revision-number cascading, failure policy, action chains, danger confirmation, form submission outlet, server-side pagination.
 * The three execution surfaces (mock preview / real draft preview / published snapshot execution)
 * differ only in the injected execute adapter and a few projection options; interactive behavior is no longer maintained separately in each.
 *
 * The section contract is a structural minimal set (RuntimeSection): the published-side CompositeSection satisfies it directly;
 * the editor preview projects canvas tree nodes into sections of the same shape (key = node id, refreshOn = refreshOnNode).
 */

/** Action chain step (the common shape of published event bindings and editor action specs). */
export interface RuntimeStep {
  kind: string;
  target: string;
  params?: Record<string, string>;
}

/** Common shape of event bindings. */
export interface RuntimeEventBinding {
  event: string;
  action: RuntimeStep;
  chain?: RuntimeStep[];
}

/** Minimal runtime section contract (structurally compatible with CompositeSection). */
export interface RuntimeSection {
  key: string;
  /** Execution key (binding id on the published side). */
  bindingId?: string;
  title?: LocalizedText | string;
  view?: string;
  autoRun?: boolean;
  display?: string;
  group?: string;
  refreshOn?: string[];
  cascadePolicy?: 'clear' | 'keep' | 'pause';
  onSuccessRefresh?: string[];
  events?: RuntimeEventBinding[];
  form?: FormPresentationSpec;
  table?: { pagination?: PaginationSpec };
  static?: boolean;
}

/** Runtime state entry: union of function result / auxiliary writes (selection, form values) / failure marker. */
export type RuntimeResult =
  | PageExecutionResult
  | {
      data?: Record<string, unknown>;
      selectedRow?: Record<string, unknown>;
      selectedRows?: Record<string, unknown>[];
      values?: Record<string, unknown>;
    }
  | { error: string; errorCode?: string }
  | null;

/** Danger action confirmation content: submission parameter entries + action chain steps to execute. */
export interface ConfirmContentModel {
  entries?: ConfirmEntry[];
  steps?: Array<{ kind: string; target: string }>;
}

/** Whether the section belongs to the given dialog (target can be a dialog group name or a section key) -
 * same criterion as the renderer's dialog membership check, used to attribute the danger confirmation baseline to the section actually submitted. */
export function sectionInDialog(
  sec: { key: string; group?: string; bindingId?: string },
  target: string,
): boolean {
  return (
    (sec.group ?? sec.key ?? sec.bindingId) === target ||
    sec.key === target ||
    sec.bindingId === target
  );
}

/** Semantic ordering of confirmation entries: identity first (D5 identity emphasis); the rest stay stable in original order behind it. */
function confirmEntryRank(role: ConfirmEntry['role']): number {
  return role === 'identity' ? 0 : 1;
}

/** Confirmation entry value rendering (D5 semantic emphasis): identity bold, expiry in red, unit suffix when unit is declared. */
function renderConfirmEntryValue(entry: ConfirmEntry): ReactNode {
  const unit = entry.unit ? localizedText(entry.unit, 'zh-CN', '') : '';
  const text = unit ? `${entry.value} ${unit}` : entry.value;
  switch (entry.role) {
    case 'identity':
      return <Typography.Text strong>{text}</Typography.Text>;
    case 'expiry':
      return <Typography.Text type="danger">{text}</Typography.Text>;
    default:
      return text;
  }
}

/** Confirmation content: parameter entries rendered by field title (Descriptions), chain steps list targets line by line. */
/** Confirmation entry Descriptions: renders parameter entries in semantic order (identity first). Empty entries return
 * null. Shared with renderConfirmContent - the standalone operation page confirmation dialog
 * (OperationPageRenderer) also uses the same rendering, keeping "confirmation content by field title/enum copy/unit/semantic emphasis" consistent on both sides. */
export function renderConfirmEntries(entries: ConfirmEntry[]): ReactNode {
  if (!entries.length) return null;
  const ordered = entries
    .map((entry, index) => ({ entry, index }))
    .sort((a, b) => {
      const rank = confirmEntryRank(a.entry.role) - confirmEntryRank(b.entry.role);
      return rank === 0 ? a.index - b.index : rank;
    })
    .map(({ entry }) => entry);
  return (
    <Descriptions size="small" column={1} bordered>
      {ordered.map((entry) => (
        <Descriptions.Item key={entry.key} label={entry.title}>
          {renderConfirmEntryValue(entry)}
        </Descriptions.Item>
      ))}
    </Descriptions>
  );
}

export function renderConfirmContent(model: ConfirmContentModel): ReactNode {
  const { entries = [], steps = [] } = model;
  if (entries.length === 0 && steps.length === 0) return null;
  return (
    <div style={{ maxHeight: 320, overflowY: 'auto' }}>
      {renderConfirmEntries(entries)}
      {steps.length > 0 ? (
        <ul style={{ margin: '12px 0 0', paddingLeft: 18 }}>
          {steps.map((step, index) => (
            <li key={index}>
              {step.kind} → {step.target}
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}

/** D3 composite page table sort state (controlled sorting when server-side pagination is enabled). field is the column key,
 * order is asc/desc (the renderer UI's ascend/descend is normalized at the entry point). */
export interface TableSortState {
  field: string;
  order: 'asc' | 'desc';
}

/** D3 composite page table pagination state (held only by table sections with enabled server-side pagination).
 * page is a 1-based page number; inputFingerprint is the non-pagination input fingerprint of the last request (= upstream
 * filter/query conditions) - changed inputs reset to page 1, unchanged inputs (refresh after a successful operation, manual rerun) keep
 * the current page and page size; total comes from the executor; when absent, an upper bound is estimated by
 * "a full page means there may be a next page" (no total boundary), avoiding misreading a missing total as "only the current page". Sort state is saved along with
 * pagination state: a sort change resets to page 1, but sorting is not part of the filter fingerprint (sorting only reorders the result set,
 * it does not change membership, so selected rows stay valid), and it is not written into sectionInputs (no selection verification prompt). */
export interface TablePageState {
  page: number;
  pageSize: number;
  inputFingerprint: string;
  total: number;
  sort?: TableSortState;
}

/** Table pagination props (controlled server-side pagination shape + default client-side pagination shape). */
export interface TablePaginationProps {
  current?: number;
  pageSize?: number;
  total?: number;
  showSizeChanger?: boolean;
  showQuickJumper?: boolean;
  pageSizeOptions?: string[];
  showTotal?: (total: number) => ReactNode;
  onChange?: (page: number, pageSize: number) => void;
}

const TABLE_DEFAULT_SIZE = 20;
const TABLE_MAX_SIZE = 200;
const TABLE_DEFAULT_PAGE_SIZES: number[] = [10, 20, 50];

/** Clamps page size to [1, TABLE_MAX_SIZE]: even an oversized spec value never sends an oversized request. */
function clampPageSize(size: number): number {
  return Math.min(Math.max(1, Math.floor(size)), TABLE_MAX_SIZE);
}

/** Reads table pagination config (PaginationSpec defaults: defaultSize 20, pageSizes 10/20/50). */
export function tablePaginationOf(sec: RuntimeSection): PaginationSpec {
  const cfg = sec.table?.pagination;
  const pageSizes = (cfg?.pageSizes ?? TABLE_DEFAULT_PAGE_SIZES).map(clampPageSize);
  return {
    enabled: !!cfg?.enabled,
    defaultSize: cfg?.defaultSize ? clampPageSize(cfg.defaultSize) : undefined,
    pageSizes: [...new Set(pageSizes)].sort((a, b) => a - b),
  };
}

/** Data adapter layer: pagination semantics -> request params. offset is derived from (page-1)*pageSize and sent
 * together with page/pageSize - never pass the offset as a page number, nor the page number as an offset. */
export function paginationRequestParams(page: number, pageSize: number): Record<string, number> {
  const p = Math.max(1, Math.floor(page));
  const size = clampPageSize(pageSize);
  return { page: p, pageSize: size, offset: (p - 1) * size };
}

/** Data adapter layer: sorting semantics -> request params (D3). sortBy is the column key, sortOrder is
 * asc/desc (same criterion as the pagination params: the platform passes extra input keys through, and the bound function consumes them as needed).
 * When there is no sort state, no keys are sent. */
export function sortRequestParams(sort: TableSortState | undefined): Record<string, string> {
  if (!sort || !sort.field) return {};
  return { sortBy: sort.field, sortOrder: sort.order === 'desc' ? 'desc' : 'asc' };
}

/** No total boundary: when the result lacks total, an upper bound is estimated by "a full page means there may be a next page"; a non-full page closes the range. */
export function estimateTotal(page: number, pageSize: number, itemCount: number, total: unknown) {
  if (typeof total === 'number' && Number.isFinite(total) && total >= 0) {
    return Math.floor(total);
  }
  const full = itemCount >= pageSize;
  return Math.max(0, page - 1) * pageSize + itemCount + (full ? 1 : 0);
}

/** U9: failure result detection - the {error} marker written by run's catch, or the defensive shape of an
 * execution result that carries a top-level error field itself (a normal result without an error field besides
 * kind/data, a null placeholder, and undefined all do not count as failures). */
export function isFailedResult(r: unknown): boolean {
  return !!r && typeof r === 'object' && !!(r as { error?: unknown }).error;
}

export interface CompositeRuntimeOptions<T extends RuntimeSection> {
  sections: T[];
  /** Execution adapter (B1's injection point): mock preview / real draft preview / published snapshot execution
   * each implement it; failures must throw (run writes the failure marker and applies the failure policy on that basis). */
  execute: (sec: T, inputs: Record<string, unknown>) => Promise<PageExecutionResult | null>;
  /** Pure preview mode (the existing semantics of the published-side preview input): no execution; run returns null directly. */
  preview?: boolean;
  /** Static form / form submission values merged into page state (the data source for explicit parameter mapping).
   * V5 mode='merge': shallow-merges by section key (selectedRow/data branches coexist); default is replace. */
  onPageStateMerge?: (
    key: string,
    values: Record<string, unknown>,
    mode?: 'replace' | 'merge',
  ) => void;
  /** Action target -> section resolution (by default matched via key|group|bindingId). */
  resolveSection?: (target: string) => T | undefined;
  /** Explicit parameter mapping evaluation for a section (editor preview: inputAssignments evaluated in place). */
  inputsForSection?: (sec: T) => Record<string, unknown>;
  /** Evaluation space for action parameter expressions (editor preview: sectionKey -> node state); defaults to results. */
  paramsSpace?: () => Record<string, unknown>;
  /** Auto-run predicate (defaults to autoRun and not a dialog section). */
  shouldAutoRun?: (sec: T) => boolean;
  /** Debounce milliseconds for writing current form values (default 300; preview passes 0 to write immediately). */
  valuesFlushMs?: number;
  /** Debounce milliseconds for writing static form values (default 400; preview passes 0 to write immediately). */
  staticFlushMs?: number;
  /** Keep table selection on rerun (editor preview semantics: rerunning mock data does not interrupt the selection). */
  preserveSelection?: boolean;
}

/** Runtime handle: field names map one-to-one to the local variables inside the original CompositeRenderer;
 * migrating the renderer is just renaming, with unchanged behavior. */
export interface CompositeRuntime<T extends RuntimeSection> {
  results: Record<string, RuntimeResult>;
  resultsRef: MutableRefObject<Record<string, RuntimeResult>>;
  running: Record<string, boolean>;
  sectionInputs: Record<string, Record<string, unknown>>;
  revisions: Record<string, number>;
  /** Execution feedback ledger (D4): failure location + approval/task pending. */
  execFailures: Record<string, ExecFailure | null>;
  execPending: Record<string, { outcome: ExecOutcome; id?: string } | undefined>;
  tablePages: Record<string, TablePageState>;
  dialogKey: string | null;
  /** Open/close the dialog (key=null closes); closing also invalidates the danger confirmation baseline. */
  setDialogKey: (key: string | null) => void;
  /** Execute a section (inputs = section inputs merged with overrides); failures propagate up. */
  run: (sec: T, overrides?: Record<string, unknown>) => Promise<PageExecutionResult | null>;
  runRef: MutableRefObject<
    (sec: T, overrides?: Record<string, unknown>) => Promise<PageExecutionResult | null>
  >;
  /** Action target resolution (key|group|bindingId / custom resolver). */
  resolveTarget: (target: string) => T | undefined;
  resolveParams: (
    params: Record<string, string> | undefined,
    ctx?: Record<string, unknown>,
  ) => Record<string, unknown>;
  handleTablePageChange: (sec: T, page: number, size: number) => void;
  tablePaginationProps: (sec: T) => TablePaginationProps;
  handleTableSortChange: (
    sec: T,
    field: string | undefined,
    order: 'asc' | 'desc' | undefined,
  ) => void;
  tableSortStateOf: (sec: T) => TableSortState | undefined;
  confirmDanger: (opts: {
    label: string;
    entries?: ConfirmEntry[];
    steps?: ConfirmContentModel['steps'];
    onOk: () => void;
  }) => void;
  formSpecOfTarget: (target: string) => FormPresentationSpec | undefined;
  openDialog: (opts: {
    target: string;
    params: Record<string, unknown>;
    danger?: boolean;
    label?: string;
    steps?: ConfirmContentModel['steps'];
    afterOpen?: () => void;
    /** D2 cross-target total: the number of selected targets in the source table section when the danger confirmation
     * opens (when >1 the confirmation dialog appends a total entry for x-field-per-target fields; re-confirmation after in-dialog edits reuses the same count). */
    targetCount?: number;
  }) => void;
  runChain: (chain: RuntimeStep[] | undefined, ctx?: Record<string, unknown>) => Promise<void>;
  fireEvent: (sec: T, eventName: string, ctx?: Record<string, unknown>) => void;
  setSelectionState: (key: string, rows: Record<string, unknown>[]) => void;
  /** Buffered write of current form values (into results[key].values after the debounce). */
  mergeFormValues: (key: string, values: Record<string, unknown>) => void;
  /** Buffered write of static form values (into results[key] + page state after the debounce). */
  mergeStaticValues: (key: string, values: Record<string, unknown>) => void;
  /** Row field mapping: params target parameter name -> this row's field name (row.x / {{row.x}} / bare field). */
  mapRowParams: (
    mapping: Record<string, string> | undefined,
    row: Record<string, unknown>,
  ) => Record<string, unknown>;
  clearExecFeedbackOf: (key: string) => void;
  /** Unified submit-form exit (D4): returning true only means synchronous business success (the caller closes the dialog). */
  submitForm: (sec: T, values: FormValues) => Promise<SubmitFormOutcome>;
}

/** B1 runtime core (see the module comment): the single implementation of state/cascading/action chains. */
export function useCompositeRuntime<T extends RuntimeSection>(
  options: CompositeRuntimeOptions<T>,
): CompositeRuntime<T> {
  const {
    sections,
    execute,
    preview = false,
    onPageStateMerge,
    resolveSection,
    inputsForSection,
    paramsSpace,
    shouldAutoRun,
    valuesFlushMs = 300,
    staticFlushMs = 400,
    preserveSelection = false,
  } = options;
  const { message, modal } = App.useApp();
  const intl = useIntl();
  const [results, setResults] = useState<Record<string, RuntimeResult>>({});
  const [running, setRunning] = useState<Record<string, boolean>>({});
  const [sectionInputs, setSectionInputs] = useState<Record<string, Record<string, unknown>>>({});
  // B2: result revision numbers - each section increments by 1 for every new result it produces (success or failure).
  // Written only by run / static form writes; auxiliary writes such as selection do not touch revision numbers.
  // Cascading is driven by revision numbers: new upstream data in the same state also changes the revision, so downstream reruns follow (the old key-set signal cannot see "success -> success with new data").
  const [revisions, setRevisions] = useState<Record<string, number>>({});
  // B2: request sequence (ref, claimed synchronously) - when the same section reruns concurrently, only the latest
  // attempt may be committed to the ledger (stale responses are rejected). Kept separate from result revision
  // numbers: a revision advances only when a result actually lands, so the signal reflects only committed results and is never pre-polluted by in-flight requests.
  const execSeqRef = useRef<Record<string, number>>({});
  // B2: cascade linkage ledger - per section, the upstream revision already consumed + the last failure state
  // (consecutive failures in the same state do not re-notify). An upstream result seen for the first time links as usual (refreshOn semantics preserved).
  const cascadeSeenRef = useRef<Record<string, { rev: number; failed: boolean }>>({});
  // D3: table server-side pagination state (the ref is the source of truth for requests - run reads it
  // within the same event frame; the state copy only drives the Table's current/total display)
  const tablePagesRef = useRef<Record<string, TablePageState>>({});
  const [tablePages, setTablePages] = useState<Record<string, TablePageState>>({});
  const [dialogKey, setDialogKeyState] = useState<string | null>(null);
  // D2: the parameter baseline confirmed when a danger action opens the dialog (target = dialog target,
  // confirmed = confirmed params). After the user edits params inside the dialog, what is actually submitted
  // exceeds the original confirmation scope - re-confirm against the final values before executing. The baseline expires when the dialog closes or switches; non-danger opens must not reuse an old baseline.
  const [dangerConfirm, setDangerConfirm] = useState<{
    target: string;
    confirmed: Record<string, unknown>;
    /** D2 cross-target total: the number of selected targets in the source table section when the danger confirmation
     * opens (when >1 the confirmation dialog appends a total entry for x-field-per-target fields; re-confirmation after in-dialog edits reuses the same count). */
    targetCount?: number;
  } | null>(null);
  const setDialogKey = useCallback((key: string | null) => {
    setDialogKeyState(key);
    if (key === null) setDangerConfirm(null);
  }, []);
  // D4: execution feedback kept per section - failures (stable error code + field-level location) and pending
  // results (approval / task). approval/task never trigger the success event or refresh cascades: task
  // submission and business execution success are two different things and must not share one message semantic.
  const [execFailures, setExecFailures] = useState<Record<string, ExecFailure | null>>({});
  const [execPending, setExecPending] = useState<
    Record<string, { outcome: ExecOutcome; id?: string } | undefined>
  >({});
  // Runtime state snapshot ref (read during evaluation/execution within an event frame, avoiding stale same-frame reads from async setState)
  const resultsRef = useRef(results);
  // Static form value buffer: merged into results after the debounce to drive refreshOn linkage.
  // Dual data+values shape: data serves the upstream merge for refreshOn linkage (the existing read),
  // values aligns with the expression language ({{sf.values.x}} / the addressing segment of section-level visibleWhen).
  const staticMergeRef = useRef<
    Record<string, { data: Record<string, unknown>; values: Record<string, unknown> }>
  >({});
  const staticTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  // V5 fnForm current-value buffer: written to results[key].values after the debounce (for evaluation, does not trigger refreshOn)
  const valuesMergeRef = useRef<Record<string, Record<string, unknown>>>({});
  const valuesTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const scheduleValuesFlush = useCallback(() => {
    if (valuesTimerRef.current) clearTimeout(valuesTimerRef.current);
    valuesTimerRef.current = setTimeout(
      () => {
        valuesTimerRef.current = null;
        setResults((prev) => {
          let next = prev;
          for (const [key, values] of Object.entries(valuesMergeRef.current)) {
            const cur = (next[key] ?? {}) as Record<string, unknown>;
            next = { ...next, [key]: { ...cur, values } };
          }
          return next;
        });
        valuesMergeRef.current = {};
      },
      valuesFlushMs > 0 ? valuesFlushMs : 0,
    );
  }, [valuesFlushMs]);
  /** V5 table selected-row state write (selectedRow/selectedRows; does not trigger refreshOn auto-rerun).
   * Refreshes resultsRef synchronously - action chain evaluation within the same event frame (runChain)
   * sees it immediately; also merged into page state in merge mode (server-side inputAssignment /selectedRow/* evaluation). */
  const setSelectionState = useCallback(
    (key: string, rows: Record<string, unknown>[]) => {
      const cur = (resultsRef.current[key] ?? {}) as Record<string, unknown>;
      const entry = { ...cur, selectedRow: rows[0], selectedRows: rows };
      resultsRef.current = { ...resultsRef.current, [key]: entry };
      setResults(resultsRef.current);
      onPageStateMerge?.(key, { selectedRow: rows[0], selectedRows: rows }, 'merge');
    },
    [onPageStateMerge],
  );
  const scheduleStaticFlush = useCallback(() => {
    if (staticTimerRef.current) clearTimeout(staticTimerRef.current);
    staticTimerRef.current = setTimeout(
      () => {
        staticTimerRef.current = null;
        setResults((prev) => ({ ...prev, ...staticMergeRef.current }));
        // Static form output counts as a new result: revision +1 drives refreshOn linkage
        // ("static form value change -> downstream table rerun" has the same semantics in preview and published pages).
        setRevisions((prev) => {
          let next = prev;
          for (const key of Object.keys(staticMergeRef.current)) {
            next = { ...next, [key]: (next[key] ?? 0) + 1 };
          }
          return next;
        });
        for (const [key, v] of Object.entries(staticMergeRef.current)) {
          // Dual-shape snapshot: flat values for legacy /field paths + values wrapper for {{var.values.x}}
          onPageStateMerge?.(key, { ...v.data, values: v.data });
        }
      },
      staticFlushMs > 0 ? staticFlushMs : 0,
    );
  }, [staticFlushMs, onPageStateMerge]);
  useEffect(
    () => () => {
      if (staticTimerRef.current) clearTimeout(staticTimerRef.current);
      if (valuesTimerRef.current) clearTimeout(valuesTimerRef.current);
    },
    [],
  );

  const sectionsRef = useRef(sections);
  sectionsRef.current = sections;
  const inputsRef = useRef(sectionInputs);
  inputsRef.current = sectionInputs;

  const run = useCallback(
    async (sec: T, overrides?: Record<string, unknown>) => {
      if (preview) return null;
      // SUI-026: the submitted value of a JSON root section is an array/scalar (no object shell) - when
      // overrides is an array, pass it through as the inputs as-is (object spread would flatten the array into {0:…,1:…}, breaking the SUI-017 semantics).
      const baseInputs = Array.isArray(overrides)
        ? (overrides as unknown as Record<string, unknown>)
        : {
            ...(inputsRef.current[sec.key] || {}),
            ...(inputsForSection ? inputsForSection(sec) : {}),
            ...(overrides || {}),
          };
      // D3: table section inputs = upstream filter/query conditions + derived pagination params (page/pageSize/
      // offset) + sort params (sortBy/sortOrder, server-side pagination only). The fingerprint covers only
      // non-pagination inputs - changed filters reset to page 1, unchanged inputs (refresh after a successful
      // operation, manual rerun) keep the current page and page size; sorting is not part of the filter fingerprint (it only reorders the result set).
      let merged = baseInputs;
      const pagination = tablePaginationOf(sec);
      if (sec.view === 'table' && pagination.enabled) {
        const fingerprint = JSON.stringify(baseInputs);
        const prev = tablePagesRef.current[sec.key];
        const sameFilter = !!prev && prev.inputFingerprint === fingerprint;
        const next: TablePageState = {
          page: sameFilter ? prev.page : 1,
          pageSize: clampPageSize(prev?.pageSize ?? pagination.defaultSize ?? TABLE_DEFAULT_SIZE),
          inputFingerprint: fingerprint,
          total: prev?.total ?? 0,
          sort: prev?.sort,
        };
        tablePagesRef.current = { ...tablePagesRef.current, [sec.key]: next };
        setTablePages(tablePagesRef.current);
        merged = {
          ...baseInputs,
          ...paginationRequestParams(next.page, next.pageSize),
          ...sortRequestParams(next.sort),
        };
      }
      setRunning((prev) => ({ ...prev, [sec.key]: true }));
      // B2: the request sequence is claimed synchronously before sending - when the same section reruns
      // concurrently, only the attempt matching the current sequence may be committed to the ledger (stale
      // responses are rejected). The revision is left to +1 at commit time (success/failure each count as one new result, keeping downstream cascadePolicy semantics), so the cascade signal reflects only committed results.
      const execSeq = (execSeqRef.current[sec.key] ?? 0) + 1;
      execSeqRef.current[sec.key] = execSeq;
      const isCurrent = () => execSeqRef.current[sec.key] === execSeq;
      try {
        const result = await execute(sec, merged);
        if (!isCurrent()) return null; // stale response rejected
        setRevisions((prev) => ({ ...prev, [sec.key]: (prev[sec.key] ?? 0) + 1 }));
        setResults((prev) => {
          let next: RuntimeResult = result || null;
          // Editor preview semantics: rerunning mock data does not interrupt table selection
          if (preserveSelection) {
            const prevEntry = (prev[sec.key] ?? {}) as Record<string, unknown>;
            if (prevEntry.selectedRow || prevEntry.selectedRows) {
              next = {
                ...(next as unknown as Record<string, unknown>),
                selectedRow: prevEntry.selectedRow,
                selectedRows: prevEntry.selectedRows,
              } as RuntimeResult;
            }
          }
          return { ...prev, [sec.key]: next };
        });
        // V5: function output merged into page state data (the server evaluation source for {{var.data.x}})
        onPageStateMerge?.(
          sec.key,
          { data: (result as { data?: unknown })?.data ?? null },
          'merge',
        );
        // D3: refresh the pagination display after a server-side page commits - if the executor provides
        // total, use it as-is; when total is absent, estimate the upper bound by "a full page means there may be a next page" (a non-full page closes the range).
        if (sec.view === 'table' && tablePaginationOf(sec).enabled) {
          const data = ((result || {}) as { data?: Record<string, unknown> }).data ?? {};
          const items = Array.isArray(data.items) ? data.items : [];
          const cur = tablePagesRef.current[sec.key];
          if (cur) {
            tablePagesRef.current = {
              ...tablePagesRef.current,
              [sec.key]: {
                ...cur,
                total: estimateTotal(cur.page, cur.pageSize, items.length, data.total),
              },
            };
            setTablePages(tablePagesRef.current);
          }
        }
        // After an operation-type section succeeds, refresh its targets (email sent -> refresh the player table).
        // D4: approval pending / task submitted != business execution success - the business side has not changed
        // yet, so a refresh would only pull back stale data; gate on the result category for this reason.
        if (
          (sec.view === 'form' || sec.view === 'actions') &&
          sec.onSuccessRefresh?.length &&
          describeExecOutcome(result) === 'success'
        ) {
          for (const target of sec.onSuccessRefresh) {
            const t = sectionsRef.current.find((x) => x.key === target);
            if (t) runRef.current(t).catch(() => undefined);
          }
        }
        return result;
      } catch (e) {
        // U9: failures are also written into results (the error marker) - downstream cascadePolicy decides the
        // cascade behavior on that basis; the error continues to propagate (the dialog path relies on catch to keep it open and toast).
        // T8: attach a stable error code (executor_unbound -> render a binding onboarding empty state inside the section)
        if (!isCurrent()) throw e; // a stale failure does not overwrite the new result
        setRevisions((prev) => ({ ...prev, [sec.key]: (prev[sec.key] ?? 0) + 1 }));
        setResults((prev) => ({
          ...prev,
          [sec.key]: {
            // AUD-030: do not surface the raw exception message directly - prefer the message of the backend's unified error body.
            error: extractErrorMessage(
              e,
              intl.formatMessage({ id: 'app.request.error.default', defaultMessage: '请求失败' }),
            ),
            errorCode: extractApiErrorCode(e),
          },
        }));
        throw e;
      } finally {
        setRunning((prev) => ({ ...prev, [sec.key]: false }));
      }
    },
    [execute, onPageStateMerge, preview, inputsForSection, preserveSelection],
  );

  const runRef = useRef(run);
  runRef.current = run;

  // autoRun: execute on load (inline sections)
  useEffect(() => {
    for (const sec of sections) {
      const auto = shouldAutoRun ? shouldAutoRun(sec) : !!sec.autoRun && sec.display !== 'dialog';
      if (auto) runRef.current(sec).catch(() => undefined);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // refreshOn linkage: rerun this section automatically when upstream produces a new result (cross-function linkage).
  useEffect(() => {
    resultsRef.current = results;
  }, [results]);

  /** U9 refreshOn cascade failure policy: this section's behavior when the latest result of an upstream
   * dependency failed - pause (default) = skip this rerun, keep data and notify; keep = no rerun, silently keep
   * the last result; clear = no rerun, clear this section's data (explicit invalidation). */
  const applyCascadePolicy = useCallback(
    (sec: T, failedDep: string) => {
      const policy = sec.cascadePolicy ?? 'pause';
      if (policy === 'clear') {
        setResults((prev) => ({ ...prev, [sec.key]: null }));
        return;
      }
      if (policy === 'pause') {
        message.warning(
          intl.formatMessage(
            {
              id: 'component.pageRenderer.composite.cascadePaused',
              defaultMessage: '区块「{upstream}」执行失败，「{section}」联动已暂停',
            },
            { upstream: failedDep, section: localizedText(sec.title, 'zh-CN', sec.key) },
          ),
        );
      }
      // keep: silently keep the last result
    },
    [message, intl],
  );

  // B2: the cascade signal = each section's "revision:success/failure marker". The revision is a monotonic
  // counter incremented for every new result (success/failure both count), so "two consecutive successes with
  // different data" also changes the signal - the old signal only looked at the key set + o/e flips, and same-state new values never reached downstream.
  const cascadeSignal = Object.keys(results)
    .sort()
    .map((k) => `${k}:${revisions[k] ?? 0}:${isFailedResult(results[k]) ? 'e' : 'o'}`)
    .join(',');

  // B2: dependency cycle detection - if the refreshOn graph traces back to the section itself, reject the linkage (A→B→A).
  // Only sections inside a cycle are marked; all other cascades run as usual.
  const cyclicSections = useMemo(() => {
    const graph = new Map<string, string[]>();
    for (const sec of sections) graph.set(sec.key, sec.refreshOn || []);
    const result = new Set<string>();
    for (const sec of sections) {
      if (!sec.refreshOn?.length) continue;
      const visiting = new Set<string>();
      const visited = new Set<string>();
      const dfs = (node: string): boolean => {
        for (const next of graph.get(node) || []) {
          if (next === sec.key) return true;
          if (visited.has(next) || visiting.has(next)) continue;
          visiting.add(next);
          if (dfs(next)) return true;
          visiting.delete(next);
          visited.add(next);
        }
        return false;
      };
      visiting.add(sec.key);
      if (dfs(sec.key)) result.add(sec.key);
    }
    return result;
  }, [sections]);

  useEffect(() => {
    const seen = cascadeSeenRef.current;
    for (const sec of sections) {
      if (!sec.refreshOn?.length || sec.display === 'dialog') continue;
      const depRev = sec.refreshOn
        .filter((dep) => dep in results)
        .reduce((max, dep) => Math.max(max, revisions[dep] ?? 0), 0);
      if (depRev === 0) continue; // upstream has no result yet
      // Do not consume the revision while running: re-enter this effect after running flips, rerunning with the latest upstream data
      if (running[sec.key]) continue;
      if (seen[sec.key]?.rev >= depRev) continue; // this revision already triggered the linkage
      const failedDep = sec.refreshOn.find((dep) => isFailedResult(results[dep]));
      const prevFailed = seen[sec.key]?.failed ?? false;
      seen[sec.key] = { rev: depRev, failed: !!failedDep };
      if (cyclicSections.has(sec.key)) continue; // cyclic dependency: linkage rejected
      if (failedDep) {
        // U9: notify only when the failure state first appears (consecutive failures in the same state do not re-disturb)
        if (!prevFailed) applyCascadePolicy(sec, failedDep);
        continue;
      }
      // Before dispatching, synchronously merge the upstream's latest output into inputsRef (the state copy
      // of sectionInputs is not visible until the next render, so reading it directly yields old inputs - the key to the "same-state new data" acceptance).
      const merged: Record<string, unknown> = { ...(inputsRef.current[sec.key] || {}) };
      for (const dep of sec.refreshOn) {
        const depData = (results[dep] as { data?: Record<string, unknown> } | null | undefined)
          ?.data;
        if (depData) Object.assign(merged, depData);
      }
      inputsRef.current = { ...inputsRef.current, [sec.key]: merged };
      setSectionInputs((prev) => ({ ...prev, [sec.key]: merged }));
      runRef.current(sec).catch(() => undefined);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [cascadeSignal, running]);

  // Merge same-named upstream output fields into downstream inputs (return only on actual differences to avoid needless re-renders)
  useEffect(() => {
    setSectionInputs((prev) => {
      const next = { ...prev };
      let changed = false;
      for (const sec of sections) {
        if (!sec.refreshOn?.length) continue;
        const merged: Record<string, unknown> = { ...(prev[sec.key] || {}) };
        for (const dep of sec.refreshOn) {
          const depData = (results[dep] as { data?: Record<string, unknown> } | null | undefined)
            ?.data;
          if (depData) Object.assign(merged, depData);
        }
        if (JSON.stringify(next[sec.key]) !== JSON.stringify(merged)) {
          next[sec.key] = merged;
          changed = true;
        }
      }
      return changed ? next : prev;
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [cascadeSignal]);

  /** D3 page change / page size change: synchronously write the pagination state first (read by run in the
   * same frame), then rerun the section with the new page/pageSize - filters and column settings stay unchanged; only pagination params change. */
  const handleTablePageChange = useCallback((sec: T, page: number, size: number) => {
    const cur = tablePagesRef.current[sec.key];
    if (!cur) return;
    const next = { ...cur, page: Math.max(1, page), pageSize: Math.max(1, size) };
    tablePagesRef.current = { ...tablePagesRef.current, [sec.key]: next };
    setTablePages(tablePagesRef.current);
    runRef.current(sec).catch(() => undefined);
  }, []);

  /** D3 header sorting (controlled only when server-side pagination is enabled): sorting only reorders the
   * result set, so it resets to page 1 but is not part of the filter fingerprint; the sort state does not
   * enter sectionInputs, so selected rows are not deemed stale because of sorting (same criterion as the pagination params). Do not rerun again when the field is unchanged or sorting is cancelled. */
  const handleTableSortChange = useCallback(
    (sec: T, field: string | undefined, order: 'asc' | 'desc' | undefined) => {
      const cur = tablePagesRef.current[sec.key];
      if (!cur) return;
      const next = field && order ? { field, order } : undefined;
      const same =
        !!cur.sort === !!next && cur.sort?.field === next?.field && cur.sort?.order === next?.order;
      if (same) return;
      tablePagesRef.current = {
        ...tablePagesRef.current,
        [sec.key]: { ...cur, page: 1, sort: next },
      };
      setTablePages(tablePagesRef.current);
      runRef.current(sec).catch(() => undefined);
    },
    [],
  );

  /** Table pagination UI: when enabled, server-side pagination (controlled current/pageSize, total from the ledger);
   * otherwise client-side pagination stays in place (no paging request, avoiding a full fetch being misread as a single page). */
  const tablePaginationProps = useCallback(
    (sec: T): TablePaginationProps => {
      const cfg = tablePaginationOf(sec);
      if (!cfg.enabled) return { pageSize: 10, showSizeChanger: false };
      const st = tablePages[sec.key];
      return {
        current: st?.page ?? 1,
        pageSize: st?.pageSize ?? cfg.defaultSize ?? TABLE_DEFAULT_SIZE,
        total: st?.total ?? 0,
        showSizeChanger: true,
        showQuickJumper: true,
        pageSizeOptions: (cfg.pageSizes ?? TABLE_DEFAULT_PAGE_SIZES).map(String),
        showTotal: (total: number) =>
          intl.formatMessage(
            {
              id: 'component.pageRenderer.composite.pagination.total',
              defaultMessage: '共 {total} 条',
            },
            { total },
          ),
        onChange: (page: number, size: number) => handleTablePageChange(sec, page, size),
      };
    },
    [handleTablePageChange, intl, tablePages],
  );

  /** D3 current table sort (the data source for the renderer's controlled column sortOrder; non-server-pagination
   * sections have no pagination state, return undefined, and sorting is done locally by antd). */
  const tableSortStateOf = useCallback(
    (sec: T): TableSortState | undefined => {
      return tablePages[sec.key]?.sort;
    },
    [tablePages],
  );

  /** Danger operation confirmation (D2): the dialog shows the complete content about to be submitted/executed -
   * parameters rendered by field title and enum copy (raw field keys are not shown), chain steps list targets line by line; executes after confirmation. */
  const confirmDanger = useCallback(
    (opts: {
      label: string;
      entries?: ConfirmEntry[];
      steps?: ConfirmContentModel['steps'];
      onOk: () => void;
      /** The in-dialog second confirmation (D2) needs an onCancel callback: on cancel, let the submission path know it was not confirmed. */
      onCancel?: () => void;
    }) => {
      modal.confirm({
        title: intl.formatMessage(
          {
            id: 'component.pageRenderer.composite.confirmDangerTitle',
            defaultMessage: `确认执行「${opts.label}」`,
          },
          { label: opts.label },
        ),
        icon: <ExclamationCircleOutlined />,
        okButtonProps: { danger: true },
        content: renderConfirmContent({ entries: opts.entries, steps: opts.steps }),
        onOk: opts.onOk,
        onCancel: opts.onCancel,
      });
    },
    [modal, intl],
  );

  /** Action parameter expression evaluation (preview can inject a custom evaluation space). */
  const resolveParams = useCallback(
    (params: Record<string, string> | undefined, ctx?: Record<string, unknown>) =>
      resolveStepParams(params, paramsSpace ? paramsSpace() : resultsRef.current, ctx) as Record<
        string,
        unknown
      >,
    [paramsSpace],
  );

  /** Form presentation spec of the target (section key / dialog group name): the confirmation dialog uses it
   * to render the parameters about to be submitted by field title and enum copy. */
  const formSpecOfTarget = useCallback(
    (target: string): FormPresentationSpec | undefined => {
      const hits = sectionsRef.current.filter(
        (s) => s.key === target || s.group === target || s.bindingId === target,
      );
      return (hits.find((s) => s.form) ?? hits[0])?.form;
    },
    [sectionsRef],
  );

  /** Open a dialog: the target can be a section key or a dialog group name (Group).
   * Danger operations confirm first (confirmation content = prefilled params + the action chain steps to
   * execute); after confirmation the dialog opens and the action chain executes; non-danger opens the dialog and executes the chain directly. */
  const openDialog = useCallback(
    (opts: {
      target: string;
      params: Record<string, unknown>;
      danger?: boolean;
      label?: string;
      steps?: ConfirmContentModel['steps'];
      afterOpen?: () => void;
      /** D2 cross-target total: the number of selected targets in the source table section (batch confirmation
       * appends a total entry for x-field-per-target fields on this basis). */
      targetCount?: number;
    }) => {
      setSectionInputs((prev) => ({ ...prev, [opts.target]: opts.params }));
      const open = () => {
        setDialogKey(opts.target);
        // The danger confirmation baseline belongs only to this dialog open; non-danger opens must clear the old baseline.
        setDangerConfirm(
          opts.danger && opts.label
            ? { target: opts.target, confirmed: opts.params, targetCount: opts.targetCount }
            : null,
        );
        opts.afterOpen?.();
      };
      if (opts.danger && opts.label) {
        confirmDanger({
          label: opts.label,
          entries: describeConfirmEntries(formSpecOfTarget(opts.target), opts.params, {
            targetCount: opts.targetCount,
          }),
          steps: opts.steps,
          onOk: open,
        });
        return;
      }
      open();
    },
    [confirmDanger, formSpecOfTarget, setDialogKey],
  );

  const resolveTarget = useCallback(
    (target: string): T | undefined => {
      if (resolveSection) return resolveSection(target);
      return sectionsRef.current.find(
        (x) => x.key === target || x.group === target || x.bindingId === target,
      );
    },
    [resolveSection],
  );

  /** Action chain execution: run/refresh (param source resolution)/openModal/closeModal/navigate/showMessage. */
  const runChain = useCallback(
    async (chain: RuntimeStep[] | undefined, ctx?: Record<string, unknown>): Promise<void> => {
      for (const step of chain ?? []) {
        if (step.kind === 'closeModal') {
          setDialogKey(null);
          continue;
        }
        if (step.kind === 'navigate') {
          // C-018: navigate goes through a scheme whitelist + noopener - illegal schemes
          // (javascript:/data: etc.) never open a window, and the new window cannot reverse-control the opener.
          const safeUrl = safeExternalHref(step.params?.url);
          if (safeUrl) window.open(safeUrl, '_blank', 'noopener');
          continue;
        }
        if (step.kind === 'showMessage') {
          message.info(step.params?.message ?? '');
          continue;
        }
        if (step.kind === 'openModal' && step.target) {
          // Open a dialog from within a chain (e.g. a multi-step wizard "close current -> open next"):
          // params are evaluated by expression as the dialog's prefilled initial values - without this branch, openModal chain steps would be silently dropped after publish.
          openDialog({
            target: step.target,
            params: resolveParams(step.params, ctx),
          });
          continue;
        }
        if (step.kind === 'runBinding' || step.kind === 'refreshNode') {
          const target = resolveTarget(step.target);
          if (!target) continue;
          // B2: chain steps execute in order and abort on failure - a failing execution step terminates the
          // whole chain instead of swallowing the error and running later steps (avoiding fake successes like "the operation failed but it navigated to the success page").
          try {
            await runRef.current(target, resolveParams(step.params, ctx));
          } catch {
            return;
          }
        }
      }
    },
    [message, openDialog, resolveParams, resolveTarget, setDialogKey],
  );

  /** Section event execution: find the event name in events -> primary action + chain. */
  const fireEvent = useCallback(
    (sec: T, eventName: string, ctx?: Record<string, unknown>) => {
      const binding = (sec.events ?? []).find((e) => e.event === eventName);
      if (!binding) return;
      void runChain([{ ...binding.action }, ...(binding.chain ?? [])], ctx);
    },
    [runChain],
  );

  /** Clear the section's execution feedback (old feedback becomes invalid when inputs change or the dialog closes). */
  const clearExecFeedbackOf = useCallback((key: string) => {
    setExecFailures((prev) => (prev[key] ? { ...prev, [key]: null } : prev));
    setExecPending((prev) => (prev[key] ? { ...prev, [key]: undefined } : prev));
  }, []);

  /** D4: unified submission outlet for form sections. ok=true only means the business execution succeeded (sync
   * result), and the caller closes the dialog on that basis; approval pending / task submitted / execution
   * failure all keep the dialog open, leaving the pending entry and field-level errors in front of the user.
   *
   * D2: for a dialog opened by a danger action, once the user edits params inside the dialog, what is actually
   * submitted exceeds the original confirmation scope - re-confirm against the final values before executing
   * (if unchanged, the original confirmation stands; do not re-disturb). During re-confirmation it returns false: nothing is written to page state, nothing executes, and the dialog stays. */
  const submitForm = useCallback(
    async (sec: T, values: FormValues): Promise<SubmitFormOutcome> => {
      const plain = values as Record<string, unknown>;
      const execute = async (): Promise<SubmitFormOutcome> => {
        clearExecFeedbackOf(sec.key);
        // Sections without a form (degraded execute button) do not write page state: aligned with the existing submission path behavior.
        // SUI-026: the whole value of a JSON root section is an array/scalar and must not be object-spread - it lands in values as-is.
        if (sec.form) {
          if (Array.isArray(plain)) {
            onPageStateMerge?.(sec.key, { values: plain });
          } else {
            onPageStateMerge?.(sec.key, { ...plain, values: plain });
          }
        }
        try {
          const r = await runRef.current(sec, plain);
          // No result (preview / stale response rejected) and a result body carrying its own error marker are
          // both not a success: without gating the latter, an error body returned by the executor (without throwing) would wrongly trigger the success cascade.
          if (!r || isErrorExecResult(r)) return { ok: false };
          const outcome = describeExecOutcome(r);
          if (outcome === 'approval') {
            setExecPending((prev) => ({ ...prev, [sec.key]: { outcome, id: r?.approvalId } }));
            message.info(
              intl.formatMessage({
                id: 'component.pageRenderer.composite.submittedForApproval',
                defaultMessage: '操作已提交审批，等待审批通过后生效',
              }),
            );
            return { ok: false };
          }
          if (outcome === 'task') {
            setExecPending((prev) => ({ ...prev, [sec.key]: { outcome, id: r?.taskId } }));
            message.success(
              intl.formatMessage({
                id: 'component.pageRenderer.composite.taskSubmitted',
                defaultMessage: '任务已提交，正在后台执行',
              }),
            );
            return { ok: false };
          }
          setExecPending((prev) => ({ ...prev, [sec.key]: undefined }));
          fireEvent(sec, 'success');
          return { ok: true, replayed: r.replayed === true };
        } catch (e) {
          setExecFailures((prev) => ({ ...prev, [sec.key]: describeExecFailure(e) }));
          // Re-throw: the dialog submission path keeps its existing failure toast branch (including the T8 unbound guidance copy)
          throw e;
        }
      };
      const dc = dangerConfirm;
      if (dc && sectionInDialog(sec, dc.target) && confirmPayloadChanged(dc.confirmed, plain)) {
        // The caller awaits the final conclusion of this return: only an execution success after confirmation
        // closes the dialog; cancelling keeps the dialog and the edited params (nothing executes). Failures propagate up and reuse the existing toast branch.
        return new Promise<SubmitFormOutcome>((resolve, reject) => {
          confirmDanger({
            label: localizedText(sec.title, 'zh-CN', sec.key),
            entries: describeConfirmEntries(sec.form, plain, { targetCount: dc.targetCount }),
            onOk: () => {
              execute().then(resolve, reject);
            },
            onCancel: () => resolve({ ok: false }),
          });
        });
      }
      return execute();
    },
    [message, intl, onPageStateMerge, fireEvent, clearExecFeedbackOf, dangerConfirm, confirmDanger],
  );

  /** V5: buffered write of current form values (into results[key].values after the debounce, for {{var.values.x}}). */
  const mergeFormValues = useCallback(
    (key: string, values: Record<string, unknown>) => {
      valuesMergeRef.current[key] = values;
      scheduleValuesFlush();
    },
    [scheduleValuesFlush],
  );

  /** Buffered write of static form values (into results[key] after the debounce, driving refreshOn linkage). */
  const mergeStaticValues = useCallback(
    (key: string, values: Record<string, unknown>) => {
      staticMergeRef.current[key] = { data: values, values };
      scheduleStaticFlush();
    },
    [scheduleStaticFlush],
  );

  /** Row field mapping: params target parameter name -> this row's field name.
   * V5 accepts both shapes: bare field names (V3 editor output) and `row.field` (compiled from {{row.x}}). */
  const mapRowParams = useCallback(
    (mapping: Record<string, string> | undefined, row: Record<string, unknown>) => {
      const out: Record<string, unknown> = {};
      for (const [param, rowField] of Object.entries(mapping || {})) {
        const field = rowField.startsWith('row.') ? rowField.slice('row.'.length) : rowField;
        out[param] = row[field];
      }
      return out;
    },
    [],
  );

  return {
    results,
    resultsRef,
    running,
    sectionInputs,
    revisions,
    execFailures,
    execPending,
    tablePages,
    dialogKey,
    setDialogKey,
    run,
    runRef,
    resolveTarget,
    resolveParams,
    handleTablePageChange,
    tablePaginationProps,
    handleTableSortChange,
    tableSortStateOf,
    confirmDanger,
    formSpecOfTarget,
    openDialog,
    runChain,
    fireEvent,
    setSelectionState,
    mergeFormValues,
    mergeStaticValues,
    mapRowParams,
    clearExecFeedbackOf,
    submitForm,
  };
}
