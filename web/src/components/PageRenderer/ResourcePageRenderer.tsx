/**
 * ResourcePageRenderer - Resource page renderer
 *
 * Renders a complete resource CRUD page from a ResourcePageSpec, including:
 * - ProTable list view
 * - ProDescriptions detail view
 * - ModalForm + SchemaFormRenderer create/edit forms
 * - DrawerForm + SchemaFormRenderer row-action forms
 * - Popconfirm delete confirmation
 *
 * @module components/PageRenderer/ResourcePageRenderer
 */

import React, { useState, useCallback, useRef } from 'react';
import { ProTable, ProDescriptions, ModalForm, DrawerForm } from '@ant-design/pro-components';
import {
  App,
  Button,
  Descriptions,
  Dropdown,
  Space,
  Modal,
  Alert,
  Drawer,
  Table,
  Popconfirm,
  Skeleton,
  Typography,
} from 'antd';
import {
  DownOutlined,
  PlusOutlined,
  EditOutlined,
  DeleteOutlined,
  EyeOutlined,
  UserOutlined,
} from '@ant-design/icons';
import { FormattedMessage, useIntl } from '@umijs/max';
import SchemaFormRenderer, { type SchemaFormRendererHandle } from '@/components/SchemaFormRenderer';
import {
  isStaleSelection,
  rowIdentity,
  selectionFilterFingerprint,
  summarizeTargets,
  summarizeQuantityTotal,
} from './batchSelection';
import { humanizeParamKey, type ConfirmEntry } from './confirmContent';
import { mergeFieldSemantic, renderFieldSemantic } from './resourceFieldSemantic';
import { renderJSONValueSummary } from './ResultViewRenderer';
import ExecutorUnboundAlert, {
  EXECUTOR_UNBOUND_CODE,
  executeErrorToastText,
} from './ExecutorUnboundAlert';
import ResourceMutationFeedback, {
  type ResourceMutationFeedbackState,
  type ResourceMutationReceiptEntry,
} from './ResourceMutationFeedback';
import { extractApiErrorCode } from '@/utils/apiError';
import {
  getPageStateArray,
  getPageStateObject,
  getPageStateNumber,
  mergePageState,
  outputPatchFromResult,
} from './runtime';
import type {
  ResourcePageSpec,
  ColumnSpec,
  ActionSpec,
  PageFunctionBinding,
  PageExecuteFn,
  FormValues,
} from '@/types/dashboard';
import type { ProColumns, ActionType } from '@ant-design/pro-components';

import { localizedText } from '@/utils/localizedText';

type TableRequestParams = FormValues & {
  current?: number;
  pageSize?: number;
};

/** ProTable native request params -> binding execution params: page number and offset are derived uniformly in the adapter layer. */
function normalizeTableRequestParams(params: TableRequestParams): TableRequestParams {
  const { current, pageSize, ...rest } = params;
  if (typeof pageSize !== 'number' || pageSize <= 0) return params;
  const page = typeof current === 'number' && current > 0 ? current : 1;
  return { ...rest, current: page, page, pageSize, offset: (page - 1) * pageSize };
}

// ---------------------------------------------------------------------------
// Props
// ---------------------------------------------------------------------------

export interface ResourcePageRendererProps {
  /** Resource page spec */
  spec: ResourcePageSpec;
  /** Page bindings */
  bindings: PageFunctionBinding[];
  /** Execute a bound function */
  onExecute: PageExecuteFn;
  /** Preview mode only shows the page structure; real function execution is forbidden */
  preview?: boolean;
  /** Page title */
  title?: string;
}

// ---------------------------------------------------------------------------
// Column spec conversion
// ---------------------------------------------------------------------------

/** Minimal structure received by module-level text helpers from intl (@umijs/max does not export the IntlShape type) */
type IntlFormatter = {
  locale?: string;
  formatMessage: (descriptor: { id: string; defaultMessage: string }) => string;
};

/**
 * UI locale normalization: umi only deploys zh-CN / en-US text sets; other
 * locales fall back to the default zh (same rule as the resourceFieldSemantic
 * semantic layer, GUX-007/009/010).
 */
function uiLocale(intl: IntlFormatter): 'zh-CN' | 'en-US' {
  return intl.locale === 'en-US' ? 'en-US' : 'zh-CN';
}

/** GUX-013 receipt field whitelist: only known traceable identifiers are
 * extracted; unknown keys and booleans are always ignored (no field guessing,
 * no inventing partial-success states); values accept only non-empty strings
 * and finite numbers. */
const MUTATION_RECEIPT_KEYS: ReadonlyArray<{
  key: string;
  messageId: string;
  defaultMessage: string;
}> = [
  { key: 'id', messageId: 'component.resourceRenderer.receipt.id', defaultMessage: 'ID' },
  {
    key: 'taskId',
    messageId: 'component.resourceRenderer.receipt.taskId',
    defaultMessage: '任务 ID',
  },
  {
    key: 'approvalId',
    messageId: 'component.resourceRenderer.receipt.approvalId',
    defaultMessage: '审批单号',
  },
  {
    key: 'count',
    messageId: 'component.resourceRenderer.receipt.count',
    defaultMessage: '数量',
  },
  {
    key: 'total',
    messageId: 'component.resourceRenderer.receipt.total',
    defaultMessage: '总量',
  },
  {
    key: 'amount',
    messageId: 'component.resourceRenderer.receipt.amount',
    defaultMessage: '数量',
  },
  {
    key: 'retried',
    messageId: 'component.resourceRenderer.receipt.retried',
    defaultMessage: '重试数',
  },
  {
    key: 'sentCount',
    messageId: 'component.resourceRenderer.receipt.sentCount',
    defaultMessage: '已送达',
  },
  {
    key: 'failedCount',
    messageId: 'component.resourceRenderer.receipt.failedCount',
    defaultMessage: '失败数',
  },
];

/** Extract receipt entries from a mutation result's data object (only whitelist hits are shown). */
function extractMutationReceipt(result: unknown, intl: IntlFormatter | null) {
  if (!intl) return [];
  const data = (result as { data?: unknown } | null | undefined)?.data;
  const source =
    data && typeof data === 'object' && !Array.isArray(data)
      ? (data as Record<string, unknown>)
      : null;
  if (!source) return [];
  const entries: ResourceMutationReceiptEntry[] = [];
  for (const receiptKey of MUTATION_RECEIPT_KEYS) {
    const value = source[receiptKey.key];
    if (
      (typeof value === 'string' && value !== '') ||
      (typeof value === 'number' && Number.isFinite(value))
    ) {
      entries.push({
        label: intl.formatMessage({
          id: receiptKey.messageId,
          defaultMessage: receiptKey.defaultMessage,
        }),
        value: String(value),
      });
    }
  }
  return entries;
}

function columnSpecToProColumn(col: ColumnSpec, intl: IntlFormatter): ProColumns<FormValues> {
  // UI locale normalization (GUX-007/010): column headers, units, and enum text follow the current language.
  const locale = uiLocale(intl);
  // D5 unit suffix (x-field-unit): appended to the column header
  const unitText = col.unit ? localizedText(col.unit, locale, '') : '';
  const column: ProColumns<FormValues> = {
    title: localizedText(col.title, locale, col.key) + (unitText ? ` (${unitText})` : ''),
    dataIndex: col.key,
    key: col.key,
    width: col.width,
    fixed: col.fixed,
    sorter: col.sortable,
    // GUX-009 number/time alignment: mechanically derived from dataType (same
    // derivation basis as D3 sortable, no business semantics guessing); numbers
    // and times are right-aligned for easier vertical scanning.
    align:
      col.dataType === 'number' || col.dataType === 'datetime' || col.dataType === 'date'
        ? 'right'
        : undefined,
    // pro-components 3.x query forms exclude fields with `search === false`
    // (`hideInSearch` is not wired in that version); non-filterable columns do
    // not enter the native query and are only table columns.
    search: col.filterable ? undefined : false,
    hideInTable: col.visible === false,
  };

  // Query form shape is still driven by valueType/valueEnum (enum filter
  // dropdowns, etc.), text follows locale; cell rendering goes through the
  // shared semantic layer uniformly (GUX-010: same basis for list and detail —
  // unknown enums flagged, invalid times flagged, boolean yes/no, copyable,
  // number+unit), falling back to string when no semantic matches.
  switch (col.dataType) {
    case 'boolean':
      column.valueType = 'switch';
      break;
    case 'date':
    case 'datetime':
      column.valueType = 'date';
      break;
    case 'enum':
      column.valueType = 'select';
      column.valueEnum = col.enum?.reduce(
        (acc, opt) => {
          acc[opt.value] = {
            text: localizedText(opt.label, locale, opt.value),
            status: opt.color === 'green' ? 'Success' : opt.color === 'red' ? 'Error' : 'Default',
          };
          return acc;
        },
        {} as Record<string, { text: string; status?: string }>,
      );
      break;
    case 'number':
      column.valueType = 'digit';
      break;
    default:
      column.valueType = 'text';
  }
  column.render = (_, record) => {
    const value = record[col.key];
    return renderFieldSemantic(col, value) ?? String(value ?? '-');
  };

  return column;
}

// ---------------------------------------------------------------------------
// ResourcePageRenderer component
// ---------------------------------------------------------------------------

const ResourcePageRenderer: React.FC<ResourcePageRendererProps> = ({
  spec,
  bindings,
  onExecute,
  preview = false,
  title,
}) => {
  const { message, modal } = App.useApp();
  const intl = useIntl();
  // useIntl returns a new reference on every render under the test mock;
  // putting it directly into useCallback dependencies makes the ProTable
  // request chain rebuild infinitely. Forwarding through a ref keeps callback
  // dependencies stable while still reading the latest instance on execution.
  const intlRef = useRef(intl);
  intlRef.current = intl;
  // UI locale (GUX-009/010): resource page column headers/actions/confirmations/details follow the current language
  const locale = uiLocale(intl);
  const actionRef = useRef<ActionType>(null);
  const createFormRef = useRef<SchemaFormRendererHandle | null>(null);
  const updateFormRef = useRef<SchemaFormRendererHandle | null>(null);
  const [createModalVisible, setCreateModalVisible] = useState(false);
  // Row actions with forms (e.g. ban/recharge): identity is injected from the row, remaining fields pop a form
  const [actionFormState, setActionFormState] = useState<{
    action: ActionSpec;
    record?: FormValues;
    selection?: FormValues[];
  } | null>(null);
  const [editModalVisible, setEditModalVisible] = useState(false);
  const [detailDrawerVisible, setDetailDrawerVisible] = useState(false);
  const [currentRecord, setCurrentRecord] = useState<FormValues | null>(null);
  const [detailRecord, setDetailRecord] = useState<FormValues | null>(null);
  const [selectedRows, setSelectedRows] = useState<FormValues[]>([]);
  const [formSubmitting, setFormSubmitting] = useState(false);
  const [mutationFeedback, setMutationFeedback] = useState<ResourceMutationFeedbackState | null>(
    null,
  );
  // GUX-013 execution receipt: real return identifiers from the latest write operation (whitelist extraction)
  const [mutationReceipt, setMutationReceipt] = useState<ResourceMutationReceiptEntry[]>([]);
  // Business error text (data.error): shown persistently in the failure panel, not only via toast (GUX-017)
  const [mutationErrorText, setMutationErrorText] = useState<string>('');
  const mutationRunRef = useRef(0);
  const [detailLoading, setDetailLoading] = useState(false);
  const [listError, setListError] = useState<string | null>(null);
  // T8: stable error code companion (executor_unbound -> structured empty state instead of a generic error Alert)
  const [listErrorCode, setListErrorCode] = useState<string>('');
  const [detailError, setDetailError] = useState<string | null>(null);
  const [detailErrorCode, setDetailErrorCode] = useState<string>('');
  // D2: selections preserved across pages must be re-checked together with the
  // filter conditions. In-page row count, selection state, and filter
  // fingerprint are read in the request callback; refs avoid stuffing
  // render-time state into useCallback dependencies.
  const [selectionStale, setSelectionStale] = useState(false);
  const [targetListVisible, setTargetListVisible] = useState(false);
  const selectedRowsRef = useRef<FormValues[]>([]);
  const pageRowsRef = useRef<FormValues[]>([]);
  // null = no query has completed yet; empty string is a valid fingerprint (no filter conditions)
  const filterFingerprintRef = useRef<string | null>(null);
  const trackSelectedRows = useCallback((rows: FormValues[]) => {
    selectedRowsRef.current = rows;
    setSelectedRows(rows);
  }, []);

  // Unified feedback for write operations: reset to "running" at start; keep
  // the result after success/failure until the next operation or user close.
  // With concurrent writes, only the last run may overwrite the result.
  // When a business error is passed through with a 200 (the unified error
  // contract's data.error), throw it as a failure: the caller's catch keeps
  // the "keep dialog open + failure toast" semantics, never faking success
  // (GUX-017).
  const runMutation = useCallback(async <T,>(operation: () => Promise<T>): Promise<T> => {
    const runId = mutationRunRef.current + 1;
    mutationRunRef.current = runId;
    setMutationFeedback('running');
    setMutationReceipt([]);
    setMutationErrorText('');
    try {
      const result = await operation();
      const data = (result as { data?: unknown } | null | undefined)?.data;
      const bizError =
        data && typeof data === 'object' && !Array.isArray(data)
          ? (data as Record<string, unknown>).error
          : undefined;
      if (mutationRunRef.current === runId && typeof bizError === 'string' && bizError !== '') {
        setMutationErrorText(bizError);
        throw new Error(bizError);
      }
      if (mutationRunRef.current === runId) {
        setMutationFeedback('success');
        setMutationReceipt(extractMutationReceipt(result, intlRef.current));
      }
      return result;
    } catch (err) {
      if (mutationRunRef.current === runId) setMutationFeedback('error');
      throw err;
    }
  }, []);

  // Find bindings
  const listBinding = bindings.find((b) => b.usage === 'query');
  const detailBinding = bindings.find((b) => b.usage === 'detail');
  const createBinding = bindings.find((b) => b.id === 'create');
  const updateBinding = bindings.find((b) => b.id === 'update');
  const deleteBinding = bindings.find((b) => b.id === spec.deleteAction?.bindingId);
  const hasBinding = useCallback(
    (action: ActionSpec) =>
      Boolean(action.bindingId && bindings.some((binding) => binding.id === action.bindingId)),
    [bindings],
  );
  const rowActions = (spec.listView?.rowActions || []).filter(hasBinding);
  const batchActions = (spec.listView?.batchActions || []).filter(hasBinding);
  const toolbarActions = (spec.listView?.toolbarActions || []).filter(hasBinding);
  const rowIdentityKey =
    spec.listView?.identityKey ||
    spec.listView?.columns.find((column) => column.fixed === 'left')?.key ||
    'id';
  const paginationEnabled = Boolean(spec.listView?.pagination?.enabled);

  // D2: confirm-dialog target entries. Identities come from the selection
  // state itself, the same source as the selection submitted to onExecute;
  // the overflow is reported as a count only, with the full list accessible
  // via the selection bar's list entry.
  const targetEntries = useCallback(
    (rows: FormValues[]): ConfirmEntry[] => {
      const intl = intlRef.current;
      if (rows.length === 0) return [];
      const summary = summarizeTargets(rows, rowIdentityKey);
      const overflow =
        summary.omitted > 0
          ? intl.formatMessage(
              {
                id: 'component.resourceRenderer.confirm.targetsOverflow',
                defaultMessage: ' 等 {count} 项',
              },
              { count: rows.length },
            )
          : '';
      const entries: ConfirmEntry[] = [
        {
          key: 'targets',
          title: intl.formatMessage({
            id: 'component.resourceRenderer.confirm.targets',
            defaultMessage: '目标对象',
          }),
          value: summary.identities.join('、') + overflow,
        },
      ];
      if (rows.length > 1) {
        entries.push({
          key: 'count',
          title: intl.formatMessage({
            id: 'component.resourceRenderer.confirm.targetCount',
            defaultMessage: '目标数量',
          }),
          value: String(rows.length),
        });
      }
      return entries;
    },
    [rowIdentityKey],
  );

  // D2: confirm-dialog content — prompt text + target entries (Descriptions). Falls back to plain text when there are no targets.
  const confirmContentWithTargets = useCallback(
    (confirmText: string, rows: FormValues[]): React.ReactNode => {
      const entries = targetEntries(rows);
      if (entries.length === 0) return confirmText;
      return (
        <div>
          <p style={{ margin: 0 }}>{confirmText}</p>
          <Descriptions size="small" column={1} bordered style={{ marginTop: 12 }}>
            {entries.map((entry) => (
              <Descriptions.Item key={entry.key} label={entry.title}>
                {entry.value}
              </Descriptions.Item>
            ))}
          </Descriptions>
        </div>
      );
    },
    [targetEntries],
  );

  // Handle list data request
  const handleRequest = useCallback(
    async (params: TableRequestParams) => {
      const intl = intlRef.current;
      const requestParams = paginationEnabled ? normalizeTableRequestParams(params) : params;
      setListErrorCode('');
      if (!listBinding) {
        setListError(
          intl.formatMessage({
            id: 'component.resourceRenderer.list.missingBinding',
            defaultMessage: '资源页面缺少列表查询绑定',
          }),
        );
        return { data: [], total: 0 };
      }
      if (preview) {
        setListError(null);
        return { data: [], total: 0 };
      }
      try {
        const result = await onExecute(listBinding.id, { form: requestParams });
        const nextState = mergePageState({}, outputPatchFromResult(listBinding, result));
        const itemsAssignment = listBinding.selectors?.output?.find(
          (assignment) => assignment.stateKey === 'items',
        );
        if (!itemsAssignment) {
          setListError(
            intl.formatMessage({
              id: 'component.resourceRenderer.list.missingItemsSelector',
              defaultMessage: '列表绑定缺少 pageState.items 输出 selector，无法渲染查询结果',
            }),
          );
          return { data: [], total: 0 };
        }
        if (!Object.prototype.hasOwnProperty.call(nextState, 'items')) {
          setListError(
            intl.formatMessage(
              {
                id: 'component.resourceRenderer.list.selectorMissed',
                defaultMessage: `列表结果未命中 items selector：${itemsAssignment.source}`,
              },
              { source: itemsAssignment.source },
            ),
          );
          return { data: [], total: 0 };
        }
        const rows = getPageStateArray(nextState, 'items');
        if (!Array.isArray(nextState.items)) {
          setListError(
            intl.formatMessage({
              id: 'component.resourceRenderer.list.invalidShape',
              defaultMessage: '列表 items selector 的结果不是数组，无法渲染资源行',
            }),
          );
          return { data: [], total: 0 };
        }
        setListError(null);
        // D2: when the filters changed but cross-page selections remain, prompt
        // for re-checking. Pagination params are excluded from the fingerprint,
        // so paging alone is not a change; retained keys cannot distinguish
        // "still on another page" from "excluded by the new filters", so the
        // check is re-evaluated on every query rather than set once and never
        // cleared.
        const nextFingerprint = selectionFilterFingerprint(requestParams);
        setSelectionStale(
          isStaleSelection(
            filterFingerprintRef.current,
            nextFingerprint,
            selectedRowsRef.current.length,
          ),
        );
        filterFingerprintRef.current = nextFingerprint;
        pageRowsRef.current = rows;
        const total = getPageStateNumber(nextState, 'total');
        return {
          data: rows,
          total: total ?? rows.length,
        };
      } catch (err) {
        // T8: structured errors such as unbound blocking (409 executor_unbound)
        // keep a stable code; empty data means empty state — no fake-data
        // fallback
        setListErrorCode(extractApiErrorCode(err));
        setListError(
          intl.formatMessage({
            id: 'component.resourceRenderer.list.loadFailed',
            defaultMessage: '获取资源列表失败，请检查查询绑定或稍后重试',
          }),
        );
        message.error(
          intl.formatMessage({
            id: 'component.resourceRenderer.list.fetchError',
            defaultMessage: '获取数据失败',
          }),
        );
        return { data: [], total: 0 };
      }
    },
    [listBinding, message, onExecute, paginationEnabled, preview],
  );

  // Handle create
  const handleCreate = useCallback(
    async (values: FormValues) => {
      const intl = intlRef.current;
      if (!createBinding) {
        message.error(
          intl.formatMessage({
            id: 'component.resourceRenderer.create.missingBinding',
            defaultMessage: '未配置创建操作',
          }),
        );
        return false;
      }
      if (preview) {
        message.info(
          intl.formatMessage({
            id: 'component.resourceRenderer.create.previewBlocked',
            defaultMessage: '预览模式不执行创建操作',
          }),
        );
        return false;
      }
      try {
        await runMutation(() => onExecute(createBinding.id, { form: values }));
        message.success(
          intl.formatMessage({
            id: 'component.resourceRenderer.create.success',
            defaultMessage: '创建成功',
          }),
        );
        setCreateModalVisible(false);
        trackSelectedRows([]);
        actionRef.current?.reload();
        return true;
      } catch (err) {
        message.error(
          executeErrorToastText(
            err,
            intl.formatMessage({
              id: 'component.resourceRenderer.create.failed',
              defaultMessage: '创建失败',
            }),
          ),
        );
        return false;
      }
    },
    [createBinding, message, onExecute, preview, runMutation, trackSelectedRows],
  );

  // Handle edit
  const handleEdit = useCallback(
    async (values: FormValues) => {
      const intl = intlRef.current;
      if (!updateBinding || !currentRecord) {
        message.error(
          intl.formatMessage({
            id: 'component.resourceRenderer.edit.missingBinding',
            defaultMessage: '未配置编辑操作',
          }),
        );
        return false;
      }
      if (preview) {
        message.info(
          intl.formatMessage({
            id: 'component.resourceRenderer.edit.previewBlocked',
            defaultMessage: '预览模式不执行编辑操作',
          }),
        );
        return false;
      }
      try {
        await runMutation(() => onExecute(updateBinding.id, { form: values, row: currentRecord }));
        message.success(
          intl.formatMessage({
            id: 'component.resourceRenderer.edit.success',
            defaultMessage: '更新成功',
          }),
        );
        setEditModalVisible(false);
        setCurrentRecord(null);
        trackSelectedRows([]);
        actionRef.current?.reload();
        return true;
      } catch (err) {
        message.error(
          executeErrorToastText(
            err,
            intl.formatMessage({
              id: 'component.resourceRenderer.edit.failed',
              defaultMessage: '更新失败',
            }),
          ),
        );
        return false;
      }
    },
    [currentRecord, message, onExecute, preview, runMutation, trackSelectedRows, updateBinding],
  );

  // Submit a row action with a form: form values + row identity are passed together to the selector for assembly
  const submitActionForm = useCallback(
    async (values: FormValues) => {
      const intl = intlRef.current;
      if (!actionFormState) return false;
      const { action, record, selection } = actionFormState;
      const binding = bindings.find((item) => item.id === action.bindingId);
      if (!binding) {
        message.error(
          intl.formatMessage({
            id: 'component.resourceRenderer.rowAction.missingBinding',
            defaultMessage: '未配置操作绑定',
          }),
        );
        return false;
      }
      if (preview) {
        message.info(
          intl.formatMessage({
            id: 'component.resourceRenderer.action.previewBlocked',
            defaultMessage: '预览模式不执行资源动作',
          }),
        );
        return false;
      }
      // D2 batch confirmation (single confirmation, avoiding double confirm
      // dialogs): when the form declares quantity/per-target semantic fields,
      // first compute "total = per-quantity x target count"; non-safe integers
      // or overflow are rejected by summarizeQuantityTotal. The total entry is
      // then merged, together with the action-level confirmation text and
      // target list, into the same confirm dialog so the confirmed content
      // covers the actual submission scope and the user confirms only once.
      const quantityField = action.form?.fields?.find(
        (field) => field.role === 'quantity' || field.perTarget === true,
      );
      const perQuantity = quantityField ? values[quantityField.key] : undefined;
      const total =
        selection && quantityField
          ? summarizeQuantityTotal(perQuantity as number | string | undefined, selection.length)
          : undefined;
      if (selection && quantityField && total === undefined) {
        message.error(
          intl.formatMessage({
            id: 'component.resourceRenderer.confirm.invalidQuantity',
            defaultMessage: '每人数量必须是不小于 0 的整数',
          }),
        );
        return false;
      }
      const needsTotal = selection && quantityField && total !== undefined;
      const needsActionConfirm = selection && (action.confirm || binding.execution.requireConfirm);
      if (needsTotal || needsActionConfirm) {
        const unit = quantityField?.unit ? localizedText(quantityField.unit, locale, '') : '';
        const actionText = localizedText(
          action.confirmDescription,
          locale,
          intl.formatMessage({
            id: 'component.resourceRenderer.confirm.content',
            defaultMessage: '确定要执行此操作吗？',
          }),
        );
        const totalBlock = needsTotal ? (
          <Descriptions size="small" column={1} bordered style={{ marginBottom: 12 }}>
            <Descriptions.Item
              label={intl.formatMessage({
                id: 'component.resourceRenderer.confirm.perQuantity',
                defaultMessage: '每人数量',
              })}
            >
              {String(perQuantity)}
              {unit ? ` ${unit}` : ''}
            </Descriptions.Item>
            <Descriptions.Item
              label={intl.formatMessage({
                id: 'component.resourceRenderer.confirm.targetCount',
                defaultMessage: '目标数量',
              })}
            >
              {String(selection.length)}
            </Descriptions.Item>
            <Descriptions.Item
              label={intl.formatMessage({
                id: 'component.resourceRenderer.confirm.totalAmount',
                defaultMessage: '总量',
              })}
            >
              {String(total)}
              {unit ? ` ${unit}` : ''}
            </Descriptions.Item>
          </Descriptions>
        ) : null;
        const actionBlock = needsActionConfirm
          ? confirmContentWithTargets(actionText, selection)
          : null;
        const ok = await new Promise<boolean>((resolve) => {
          modal.confirm({
            title: needsActionConfirm
              ? localizedText(
                  action.confirmTitle,
                  locale,
                  intl.formatMessage({
                    id: 'component.resourceRenderer.confirm.title',
                    defaultMessage: '确认操作',
                  }),
                )
              : intl.formatMessage({
                  id: 'component.resourceRenderer.confirm.totalTitle',
                  defaultMessage: '核对跨目标总量',
                }),
            content: (
              <div>
                {totalBlock}
                {actionBlock}
              </div>
            ),
            onOk: () => resolve(true),
            onCancel: () => resolve(false),
          });
        });
        if (!ok) return false;
      }
      try {
        await runMutation(() =>
          onExecute(
            binding.id,
            selection ? { form: values, selection } : { form: values, row: record },
          ),
        );
        message.success(
          intl.formatMessage({
            id: 'component.resourceRenderer.action.success',
            defaultMessage: '操作成功',
          }),
        );
        setActionFormState(null);
        trackSelectedRows([]);
        actionRef.current?.reload();
        return true;
      } catch (err) {
        message.error(
          executeErrorToastText(
            err,
            intl.formatMessage({
              id: 'component.resourceRenderer.action.failed',
              defaultMessage: '操作失败',
            }),
          ),
        );
        return false;
      }
    },
    [
      actionFormState,
      bindings,
      confirmContentWithTargets,
      message,
      modal,
      onExecute,
      preview,
      runMutation,
      trackSelectedRows,
    ],
  );

  const submitCreateForm = useCallback(async (): Promise<boolean> => {
    if (!createFormRef.current?.validate()) return false;
    setFormSubmitting(true);
    try {
      // SUI-014: imperative submission goes through getSubmitValues uniformly (the same projection as native submission)
      return await handleCreate(createFormRef.current.getSubmitValues());
    } finally {
      setFormSubmitting(false);
    }
  }, [handleCreate]);

  const submitUpdateForm = useCallback(async (): Promise<boolean> => {
    if (!updateFormRef.current?.validate()) return false;
    setFormSubmitting(true);
    try {
      return await handleEdit(updateFormRef.current.getSubmitValues());
    } finally {
      setFormSubmitting(false);
    }
  }, [handleEdit]);

  // Handle delete
  const handleDelete = useCallback(
    async (record: FormValues) => {
      const intl = intlRef.current;
      if (!deleteBinding) {
        message.error(
          intl.formatMessage({
            id: 'component.resourceRenderer.delete.missingBinding',
            defaultMessage: '未配置删除操作',
          }),
        );
        return;
      }
      if (preview) {
        message.info(
          intl.formatMessage({
            id: 'component.resourceRenderer.delete.previewBlocked',
            defaultMessage: '预览模式不执行删除操作',
          }),
        );
        return;
      }
      try {
        await runMutation(() => onExecute(deleteBinding.id, { row: record }));
        message.success(
          intl.formatMessage({
            id: 'component.resourceRenderer.delete.success',
            defaultMessage: '删除成功',
          }),
        );
        trackSelectedRows([]);
        actionRef.current?.reload();
      } catch (err) {
        message.error(
          executeErrorToastText(
            err,
            intl.formatMessage({
              id: 'component.resourceRenderer.delete.failed',
              defaultMessage: '删除失败',
            }),
          ),
        );
      }
    },
    [deleteBinding, message, onExecute, preview, runMutation, trackSelectedRows],
  );

  // Handle row action
  const handleRowAction = useCallback(
    async (action: ActionSpec, record: FormValues) => {
      const intl = intlRef.current;
      const binding = bindings.find((item) => item.id === action.bindingId);
      if (!binding) {
        message.error(
          intl.formatMessage({
            id: 'component.resourceRenderer.rowAction.missingBinding',
            defaultMessage: '未配置操作绑定',
          }),
        );
        return;
      }
      if (preview) {
        message.info(
          intl.formatMessage({
            id: 'component.resourceRenderer.action.previewBlocked',
            defaultMessage: '预览模式不执行资源动作',
          }),
        );
        return;
      }
      // Actions with a form: pop the SchemaFormRenderer first, merge the row identity on submit
      if (action.form) {
        setActionFormState({ action, record });
        return;
      }
      if (action.confirm || binding.execution.requireConfirm) {
        modal.confirm({
          title: localizedText(
            action.confirmTitle,
            locale,
            intl.formatMessage({
              id: 'component.resourceRenderer.confirm.title',
              defaultMessage: '确认操作',
            }),
          ),
          content: confirmContentWithTargets(
            localizedText(
              action.confirmDescription,
              locale,
              intl.formatMessage({
                id: 'component.resourceRenderer.confirm.content',
                defaultMessage: '确定要执行此操作吗？',
              }),
            ),
            [record],
          ),
          onOk: async () => {
            try {
              await runMutation(() => onExecute(binding.id, { row: record }));
              message.success(
                intl.formatMessage({
                  id: 'component.resourceRenderer.action.success',
                  defaultMessage: '操作成功',
                }),
              );
              trackSelectedRows([]);
              actionRef.current?.reload();
            } catch (err) {
              message.error(
                executeErrorToastText(
                  err,
                  intl.formatMessage({
                    id: 'component.resourceRenderer.action.failed',
                    defaultMessage: '操作失败',
                  }),
                ),
              );
            }
          },
        });
      } else {
        try {
          await runMutation(() => onExecute(binding.id, { row: record }));
          message.success(
            intl.formatMessage({
              id: 'component.resourceRenderer.action.success',
              defaultMessage: '操作成功',
            }),
          );
          trackSelectedRows([]);
          actionRef.current?.reload();
        } catch (err) {
          message.error(
            executeErrorToastText(
              err,
              intl.formatMessage({
                id: 'component.resourceRenderer.action.failed',
                defaultMessage: '操作失败',
              }),
            ),
          );
        }
      }
    },
    [
      bindings,
      confirmContentWithTargets,
      message,
      modal,
      onExecute,
      preview,
      runMutation,
      trackSelectedRows,
    ],
  );

  const executeListAction = useCallback(
    async (action: ActionSpec, context: { row?: FormValues; selection?: FormValues[] }) => {
      const intl = intlRef.current;
      const binding = bindings.find((item) => item.id === action.bindingId);
      if (!binding) {
        message.error(
          intl.formatMessage({
            id: 'component.resourceRenderer.rowAction.missingBinding',
            defaultMessage: '未配置操作绑定',
          }),
        );
        return;
      }
      if (preview) {
        message.info(
          intl.formatMessage({
            id: 'component.resourceRenderer.action.previewBlocked',
            defaultMessage: '预览模式不执行资源动作',
          }),
        );
        return;
      }
      const run = async () => {
        try {
          await runMutation(() => onExecute(binding.id, context));
          message.success(
            intl.formatMessage({
              id: 'component.resourceRenderer.action.success',
              defaultMessage: '操作成功',
            }),
          );
          trackSelectedRows([]);
          actionRef.current?.reload();
        } catch (err) {
          message.error(
            executeErrorToastText(
              err,
              intl.formatMessage({
                id: 'component.resourceRenderer.action.failed',
                defaultMessage: '操作失败',
              }),
            ),
          );
        }
      };
      if (action.confirm || binding.execution.requireConfirm) {
        modal.confirm({
          title: localizedText(
            action.confirmTitle,
            locale,
            intl.formatMessage({
              id: 'component.resourceRenderer.confirm.title',
              defaultMessage: '确认操作',
            }),
          ),
          content: confirmContentWithTargets(
            localizedText(
              action.confirmDescription,
              locale,
              intl.formatMessage({
                id: 'component.resourceRenderer.confirm.content',
                defaultMessage: '确定要执行此操作吗？',
              }),
            ),
            context.selection || (context.row ? [context.row] : []),
          ),
          onOk: run,
        });
        return;
      }
      await run();
    },
    [
      bindings,
      confirmContentWithTargets,
      message,
      modal,
      onExecute,
      preview,
      runMutation,
      trackSelectedRows,
    ],
  );

  const openDetail = useCallback(
    async (record: FormValues) => {
      const intl = intlRef.current;
      setCurrentRecord(record);
      setDetailRecord(record);
      setDetailError(null);
      setDetailErrorCode('');
      setDetailDrawerVisible(true);
      if (!detailBinding || preview) {
        return;
      }
      setDetailLoading(true);
      try {
        const result = await onExecute(detailBinding.id, { row: record });
        const patch = outputPatchFromResult(detailBinding, result);
        const detailAssignment = detailBinding.selectors?.output?.find(
          (assignment) => assignment.stateKey === 'detail',
        );
        if (!detailAssignment) {
          setDetailError(
            intl.formatMessage({
              id: 'component.resourceRenderer.detail.missingSelector',
              defaultMessage: '详情绑定缺少 pageState.detail 输出 selector，无法渲染详情结果',
            }),
          );
          return;
        }
        if (!Object.prototype.hasOwnProperty.call(patch, 'detail')) {
          setDetailError(
            intl.formatMessage(
              {
                id: 'component.resourceRenderer.detail.selectorMissed',
                defaultMessage: `详情结果未命中 detail selector：${detailAssignment.source}`,
              },
              { source: detailAssignment.source },
            ),
          );
          return;
        }
        const detail = getPageStateObject(patch, 'detail');
        if (!detail) {
          setDetailError(
            intl.formatMessage({
              id: 'component.resourceRenderer.detail.invalidShape',
              defaultMessage: '详情 detail selector 的结果不是对象，无法渲染详情字段',
            }),
          );
          return;
        }
        setDetailRecord(detail);
      } catch (err) {
        setDetailErrorCode(extractApiErrorCode(err));
        setDetailError(
          intl.formatMessage({
            id: 'component.resourceRenderer.detail.failed',
            defaultMessage: '加载详情失败，请稍后重试',
          }),
        );
      } finally {
        setDetailLoading(false);
      }
    },
    [detailBinding, onExecute, preview],
  );

  // Build table columns
  const columns: ProColumns<FormValues>[] =
    spec.listView?.columns.map((col) => columnSpecToProColumn(col, intl)) || [];

  // Add the actions column (fixed right: actions stay visible during horizontal scrolling on narrow screens, consistent with other platform ProTables)
  if (spec.detailView || rowActions.length > 0 || deleteBinding) {
    // GUX-009 action hierarchy: when view + row actions + delete exceed 4
    // entries, only view + the first two row actions stay inline and the rest
    // collapse into a "more" dropdown — a full row of repeated buttons crowds
    // out data columns. After collapsing, delete switches from Popconfirm to a
    // menu-triggered modal confirmation (same deleteAction text, confirmation
    // semantics not downgraded).
    const actionEntryCount =
      (spec.detailView ? 1 : 0) + rowActions.length + (deleteBinding && spec.deleteAction ? 1 : 0);
    const collapseActions = actionEntryCount > 4;
    const flatRowActions = collapseActions ? rowActions.slice(0, 2) : rowActions;
    const menuRowActions = collapseActions ? rowActions.slice(2) : [];
    const deleteInMenu = collapseActions && Boolean(deleteBinding && spec.deleteAction);
    const deleteButtonLabel = intl.formatMessage({
      id: 'component.resourceRenderer.delete.button',
      defaultMessage: '删除',
    });
    const runRowAction = (action: ActionSpec, record: FormValues) => {
      if (action.bindingId === updateBinding?.id && spec.updateForm) {
        setCurrentRecord(record);
        setEditModalVisible(true);
      } else {
        void handleRowAction(action, record);
      }
    };
    const confirmDeleteInMenu = (record: FormValues) => {
      if (!spec.deleteAction) return;
      modal.confirm({
        title: localizedText(
          spec.deleteAction.title,
          locale,
          intl.formatMessage({
            id: 'component.resourceRenderer.confirm.deleteTitle',
            defaultMessage: '确认删除',
          }),
        ),
        content: localizedText(
          spec.deleteAction.description,
          locale,
          intl.formatMessage({
            id: 'component.resourceRenderer.confirm.deleteDescription',
            defaultMessage: '确认删除此记录？',
          }),
        ),
        okText: localizedText(
          spec.deleteAction.confirmText,
          locale,
          intl.formatMessage({
            id: 'component.resourceRenderer.confirm.okText',
            defaultMessage: '确认',
          }),
        ),
        okButtonProps: { danger: true },
        cancelText: localizedText(
          spec.deleteAction.cancelText,
          locale,
          intl.formatMessage({
            id: 'component.resourceRenderer.confirm.cancelText',
            defaultMessage: '取消',
          }),
        ),
        onOk: () => void handleDelete(record),
      });
    };
    columns.push({
      title: intl.formatMessage({
        id: 'component.resourceRenderer.column.actions',
        defaultMessage: '操作',
      }),
      valueType: 'option',
      key: 'action',
      fixed: 'right',
      width: spec.detailView && rowActions.length > 0 ? 160 : undefined,
      render: (_, record) => (
        <Space>
          {spec.detailView ? (
            <Button
              type="link"
              size="small"
              icon={<EyeOutlined />}
              onClick={() => void openDetail(record)}
            >
              <FormattedMessage id="component.resourceRenderer.action.view" defaultMessage="查看" />
            </Button>
          ) : null}
          {flatRowActions.map((action) => (
            <Button
              key={action.key}
              type={action.type === 'primary' ? 'primary' : 'link'}
              size="small"
              danger={action.type === 'danger'}
              icon={action.key === 'edit' ? <EditOutlined /> : undefined}
              onClick={() => runRowAction(action, record)}
            >
              {localizedText(action.title, locale, action.key)}
            </Button>
          ))}
          {deleteBinding && spec.deleteAction && !deleteInMenu ? (
            <Popconfirm
              title={localizedText(
                spec.deleteAction.title,
                locale,
                intl.formatMessage({
                  id: 'component.resourceRenderer.confirm.deleteTitle',
                  defaultMessage: '确认删除',
                }),
              )}
              description={localizedText(
                spec.deleteAction.description,
                locale,
                intl.formatMessage({
                  id: 'component.resourceRenderer.confirm.deleteDescription',
                  defaultMessage: '确认删除此记录？',
                }),
              )}
              okText={localizedText(
                spec.deleteAction.confirmText,
                locale,
                intl.formatMessage({
                  id: 'component.resourceRenderer.confirm.okText',
                  defaultMessage: '确认',
                }),
              )}
              cancelText={localizedText(
                spec.deleteAction.cancelText,
                locale,
                intl.formatMessage({
                  id: 'component.resourceRenderer.confirm.cancelText',
                  defaultMessage: '取消',
                }),
              )}
              onConfirm={() => void handleDelete(record)}
            >
              <Button type="link" size="small" danger icon={<DeleteOutlined />}>
                <FormattedMessage
                  id="component.resourceRenderer.delete.button"
                  defaultMessage="删除"
                />
              </Button>
            </Popconfirm>
          ) : null}
          {collapseActions && (menuRowActions.length > 0 || deleteInMenu) ? (
            <Dropdown
              menu={{
                items: [
                  ...menuRowActions.map((action) => ({
                    key: action.key,
                    label: localizedText(action.title, locale, action.key),
                    danger: action.type === 'danger',
                  })),
                  ...(deleteInMenu
                    ? [{ key: '__delete__', label: deleteButtonLabel, danger: true }]
                    : []),
                ],
                onClick: ({ key }) => {
                  if (key === '__delete__') {
                    confirmDeleteInMenu(record);
                    return;
                  }
                  const action = menuRowActions.find((item) => item.key === key);
                  if (action) runRowAction(action, record);
                },
              }}
              trigger={['click']}
            >
              <Button type="link" size="small" data-testid="row-action-more">
                <FormattedMessage
                  id="component.resourceRenderer.action.more"
                  defaultMessage="更多"
                />
                <DownOutlined style={{ marginLeft: 4, fontSize: 10 }} />
              </Button>
            </Dropdown>
          ) : null}
        </Space>
      ),
    });
  }

  // D2: of the selections preserved across pages, only these objects appear on
  // the current page — when the two counts differ, the operator cannot verify
  // targets from the current page alone, so both the selection bar and the
  // confirm dialog must show the total.
  const pageRowIdentities = new Set(
    pageRowsRef.current.map((row) => rowIdentity(row, rowIdentityKey)),
  );
  const visibleSelectedCount = selectedRows.filter((row) =>
    pageRowIdentities.has(rowIdentity(row, rowIdentityKey)),
  ).length;

  // D2: target list columns — the identity column moves first, followed by at
  // most three auxiliary columns; titles use display-layer text, falling back
  // to a humanized key instead of exposing the raw field name.
  const specColumns = (spec.listView?.columns || []).slice();
  specColumns.sort((a, b) => {
    if (a.key === rowIdentityKey) return -1;
    if (b.key === rowIdentityKey) return 1;
    return 0;
  });
  const targetListColumns = specColumns.slice(0, 3).map((column) => ({
    title: localizedText(column.title, locale, humanizeParamKey(column.key)),
    dataIndex: column.key,
    width: 180,
    ellipsis: true,
  }));

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
      {listError ? (
        // T8: unbound blocking renders a structured empty state + a binding entry point (empty data means empty state, no fake-data fallback)
        listErrorCode === EXECUTOR_UNBOUND_CODE ? (
          <ExecutorUnboundAlert functionId={listBinding?.functionId} />
        ) : (
          <Alert
            type="error"
            showIcon
            title={listError}
            closable
            onClose={() => setListError(null)}
          />
        )
      ) : null}
      {mutationFeedback ? (
        <ResourceMutationFeedback
          state={mutationFeedback}
          onClose={() => setMutationFeedback(null)}
          receipt={mutationReceipt}
          errorText={mutationFeedback === 'error' ? mutationErrorText : ''}
        />
      ) : null}
      {/* List view */}
      <ProTable<FormValues, TableRequestParams>
        headerTitle={
          title ||
          localizedText(
            spec.listView?.columns[0]?.title,
            locale,
            intl.formatMessage({
              id: 'component.resourceRenderer.list.fallbackTitle',
              defaultMessage: '资源列表',
            }),
          )
        }
        actionRef={actionRef}
        rowKey={(record) => {
          // Same basis as the selection state and confirm-dialog targets; falls back to the data itself when identity is missing
          return rowIdentity(record, rowIdentityKey);
        }}
        columns={columns}
        request={handleRequest}
        search={{
          labelWidth: 'auto',
          // D5 template defaults: common query conditions come first, advanced conditions are collapsed by default.
          // When collapsed, the first search field is kept (the column order decides "common first").
          defaultCollapsed: true,
        }}
        options={{
          reload: true,
          density: true,
          fullScreen: true,
          setting: true,
        }}
        scroll={{ x: 'max-content' }}
        toolBarRender={() => [
          createBinding && spec.createForm ? (
            <Button
              key="create"
              type="primary"
              icon={<PlusOutlined />}
              disabled={preview}
              onClick={() => setCreateModalVisible(true)}
            >
              <FormattedMessage
                id="component.resourceRenderer.create.button"
                defaultMessage="新建"
              />
            </Button>
          ) : null,
          ...toolbarActions.map((action) => (
            <Button
              key={action.key}
              danger={action.type === 'danger'}
              type={action.type === 'primary' ? 'primary' : 'default'}
              disabled={preview}
              onClick={() => void executeListAction(action, {})}
            >
              {localizedText(action.title, locale, action.key)}
            </Button>
          )),
        ]}
        rowSelection={
          batchActions.length > 0
            ? {
                preserveSelectedRowKeys: true,
                onChange: (_, rows) => {
                  trackSelectedRows(rows);
                },
              }
            : undefined
        }
        tableAlertRender={
          batchActions.length > 0
            ? ({ selectedRowKeys, onCleanSelected }) => (
                <Space size={16} wrap>
                  <span data-testid="selection-count">
                    {intl.formatMessage(
                      {
                        id: 'component.resourceRenderer.selection.count',
                        defaultMessage: '已选择 {count} 项',
                      },
                      { count: selectedRowKeys.length },
                    )}
                  </span>
                  {/* Of the selections preserved across pages, only these are visible on the current page: when the two counts differ, the operator cannot verify targets from the current page alone and must use the list. */}
                  {visibleSelectedCount !== selectedRows.length ? (
                    <span data-testid="selection-visible">
                      {intl.formatMessage(
                        {
                          id: 'component.resourceRenderer.selection.visible',
                          defaultMessage: '本页可见 {count} 项',
                        },
                        { count: visibleSelectedCount },
                      )}
                    </span>
                  ) : null}
                  {selectionStale ? (
                    <Alert
                      type="warning"
                      showIcon
                      data-testid="selection-stale"
                      title={intl.formatMessage({
                        id: 'component.resourceRenderer.selection.stale',
                        defaultMessage:
                          '筛选条件已变更，已选对象不在当前结果集，请核对后清除或重新勾选',
                      })}
                    />
                  ) : null}
                  <Button
                    type="link"
                    size="small"
                    disabled={selectedRows.length === 0}
                    data-testid="selection-target-list"
                    onClick={() => setTargetListVisible(true)}
                  >
                    <FormattedMessage
                      id="component.resourceRenderer.selection.targetList"
                      defaultMessage="查看目标清单"
                    />
                  </Button>
                  <Button
                    type="link"
                    size="small"
                    onClick={() => {
                      trackSelectedRows([]);
                      setSelectionStale(false);
                      onCleanSelected();
                    }}
                  >
                    <FormattedMessage
                      id="component.resourceRenderer.selection.clear"
                      defaultMessage="取消选择"
                    />
                  </Button>
                </Space>
              )
            : undefined
        }
        tableAlertOptionRender={
          batchActions.length > 0
            ? () => (
                <Space size={8}>
                  {batchActions.map((action) => (
                    <Button
                      key={action.key}
                      size="small"
                      danger={action.type === 'danger'}
                      type={action.type === 'primary' ? 'primary' : 'default'}
                      disabled={preview}
                      onClick={() => {
                        // D2 cross-target total: batch operations with a
                        // quantity form pop the form first; on submit the total
                        // is confirmed and the operation runs with the
                        // selection and form values.
                        if (action.form) {
                          setActionFormState({ action, selection: selectedRows });
                          return;
                        }
                        void executeListAction(action, { selection: selectedRows });
                      }}
                    >
                      {localizedText(action.title, locale, action.key)}
                    </Button>
                  ))}
                </Space>
              )
            : undefined
        }
        pagination={
          spec.listView?.pagination?.enabled
            ? {
                defaultPageSize: spec.listView.pagination.defaultSize || 20,
                showSizeChanger: true,
                showQuickJumper: true,
                showTotal: (total) =>
                  intl.formatMessage(
                    {
                      id: 'component.resourceRenderer.pagination.total',
                      defaultMessage: `共 ${total} 条`,
                    },
                    { total },
                  ),
                pageSizeOptions: spec.listView.pagination.pageSizes?.map(String) || [
                  '10',
                  '20',
                  '50',
                  '100',
                ],
              }
            : false
        }
      />

      {/* D2: target list — the cross-page selection verification entry; columns share the same source as the main table with the identity column first */}
      <Modal
        title={intl.formatMessage(
          {
            id: 'component.resourceRenderer.selection.targetListTitle',
            defaultMessage: '已选目标清单（{count} 项）',
          },
          { count: selectedRows.length },
        )}
        open={targetListVisible}
        onCancel={() => setTargetListVisible(false)}
        footer={null}
        width={560}
        destroyOnHidden
      >
        <Table<FormValues>
          rowKey={(record) => rowIdentity(record, rowIdentityKey)}
          columns={targetListColumns}
          dataSource={selectedRows}
          pagination={false}
          size="small"
          data-testid="target-list-table"
          scroll={{ y: 320 }}
        />
      </Modal>

      {/* Create form */}
      {spec.createForm && (
        <ModalForm
          title={intl.formatMessage({
            id: 'component.resourceRenderer.create.modalTitle',
            defaultMessage: '新建',
          })}
          open={createModalVisible}
          onOpenChange={setCreateModalVisible}
          onFinish={submitCreateForm}
          submitter={{ submitButtonProps: { loading: formSubmitting } }}
          modalProps={{ destroyOnHidden: true, width: 560 }}
        >
          <SchemaFormRenderer
            ref={createFormRef}
            spec={spec.createForm}
            hideSubmit
            containerTagName="div"
          />
        </ModalForm>
      )}

      {/* Row actions with a form (ban/recharge, etc.): identity injected from the row + user-filled extra fields */}
      {actionFormState?.action.form && (
        <ActionFormModal
          title={localizedText(
            actionFormState.action.title,
            locale,
            intl.formatMessage({
              id: 'component.resourceRenderer.actionForm.title',
              defaultMessage: '执行操作',
            }),
          )}
          formSpec={actionFormState.action.form}
          submitting={formSubmitting}
          onCancel={() => setActionFormState(null)}
          onSubmit={submitActionForm}
        />
      )}

      {/* Edit form */}
      {spec.updateForm && (
        <ModalForm
          title={intl.formatMessage({
            id: 'component.resourceRenderer.edit.modalTitle',
            defaultMessage: '编辑',
          })}
          open={editModalVisible}
          onOpenChange={setEditModalVisible}
          onFinish={submitUpdateForm}
          submitter={{ submitButtonProps: { loading: formSubmitting } }}
          modalProps={{ destroyOnHidden: true, width: 560 }}
        >
          <SchemaFormRenderer
            ref={updateFormRef}
            spec={spec.updateForm}
            initialValues={currentRecord || {}}
            hideSubmit
            containerTagName="div"
          />
        </ModalForm>
      )}

      {/* Detail drawer */}
      {spec.detailView && currentRecord && (
        <Drawer
          title={intl.formatMessage({
            id: 'component.resourceRenderer.detail.title',
            defaultMessage: '详情',
          })}
          open={detailDrawerVisible}
          onClose={() => {
            setDetailDrawerVisible(false);
            setDetailRecord(null);
          }}
          size={640}
        >
          <Skeleton active loading={detailLoading}>
            {/* GUX-010 detail identity anchor: show the row identity by the
                declared identityKey (contract-driven, no field-name guessing),
                reusing that column's semantic rendering (copy/tag, etc.) and
                locale. */}
            {(() => {
              const identityValue = (detailRecord || currentRecord)[rowIdentityKey];
              if (identityValue === undefined || identityValue === null || identityValue === '') {
                return null;
              }
              const identityCol = spec.listView?.columns.find((col) => col.key === rowIdentityKey);
              return (
                <div style={{ marginBottom: 12 }} data-testid="detail-identity">
                  <Typography.Text type="secondary">
                    <UserOutlined />
                    {identityCol
                      ? ` ${localizedText(identityCol.title, locale, rowIdentityKey)}：`
                      : ' '}
                  </Typography.Text>
                  <Typography.Text strong>
                    {renderFieldSemantic(identityCol ?? { key: rowIdentityKey }, identityValue) ??
                      String(identityValue)}
                  </Typography.Text>
                </div>
              );
            })()}
            {detailError ? (
              detailErrorCode === EXECUTOR_UNBOUND_CODE ? (
                <ExecutorUnboundAlert functionId={detailBinding?.functionId} />
              ) : (
                <Alert type="error" showIcon title={detailError} />
              )
            ) : null}
            {!detailError ? (
              <ProDescriptions column={spec.detailView.layout === 'horizontal' ? 2 : 1}>
                {spec.detailView.fields
                  .filter((f) => f.visible !== false)
                  .map((field) => (
                    <ProDescriptions.Item
                      key={field.key}
                      label={localizedText(field.title, locale, field.key)}
                      span={field.span}
                    >
                      {renderFieldSemantic(
                        mergeFieldSemantic(
                          spec.listView?.columns.find((col) => col.key === field.key),
                          field,
                        ),
                        (detailRecord || currentRecord)[field.key],
                      ) ?? renderJSONValueSummary((detailRecord || currentRecord)[field.key])}
                    </ProDescriptions.Item>
                  ))}
              </ProDescriptions>
            ) : null}
          </Skeleton>
        </Drawer>
      )}
    </div>
  );
};

export default ResourcePageRenderer;

// ActionFormModal is the modal for "row actions with a form":
// SchemaFormRenderer collects the extra fields (identity is stripped and
// injected from the row data).
const ActionFormModal: React.FC<{
  title: string;
  formSpec: NonNullable<ActionSpec['form']>;
  submitting: boolean;
  onCancel: () => void;
  onSubmit: (values: FormValues) => Promise<boolean>;
}> = ({ title, formSpec, submitting, onCancel, onSubmit }) => {
  const formRef = useRef<SchemaFormRendererHandle | null>(null);
  return (
    <DrawerForm
      title={title}
      open
      onOpenChange={(nextOpen) => {
        if (!nextOpen) onCancel();
      }}
      onFinish={async () => {
        if (formRef.current && !formRef.current.validate()) return false;
        // SUI-014: the row-action form shares the same projected value retrieval as native submission
        return onSubmit(formRef.current?.getSubmitValues() ?? {});
      }}
      submitter={{ submitButtonProps: { loading: submitting } }}
      drawerProps={{ destroyOnHidden: true, width: 560 }}
    >
      <SchemaFormRenderer ref={formRef} spec={formSpec} hideSubmit containerTagName="div" />
    </DrawerForm>
  );
};
