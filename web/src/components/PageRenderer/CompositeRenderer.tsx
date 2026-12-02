import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert,
  App,
  Button,
  Card,
  Col,
  Descriptions,
  Modal,
  Row,
  Space,
  Table,
  Tabs,
  Tag,
  Typography,
} from 'antd';
import { FormattedMessage, history, useIntl } from '@umijs/max';
import { formatDateTime } from '@/utils/format';
import SchemaFormRenderer from '@/components/SchemaFormRenderer';
import ExecutorUnboundAlert, {
  EXECUTOR_UNBOUND_CODE,
  executeErrorToastText,
} from './ExecutorUnboundAlert';
import { localizedText } from '@/utils/localizedText';
import { primarySchemaType } from '@/utils/schemaDialect';
import { confirmFieldTitle, humanizeParamKey } from './confirmContent';
import { isStaleSelection, rowIdentity, selectionFilterFingerprint } from './batchSelection';
import type { ExecFailure } from './execFeedback';
import OperationStageBar from './OperationStageBar';
import { useCompositeRuntime } from './compositeRuntime';
import { sectionVisible } from './sectionCondition';
import type {
  PageExecuteFn,
  CompositeSection,
  PageFunctionBinding,
  FormValues,
  ColumnSpec,
} from '@/types/dashboard';

// The pagination data adapter has moved to the shared runtime module
// (B1 4: the single implementation for state/interaction/action chains);
// the re-export here is kept to preserve existing import paths.
export { paginationRequestParams, estimateTotal } from './compositeRuntime';

/** D3 column sort comparator (client-side sorting when pagination is
 * disabled): number columns compare numerically, everything else by string
 * code point order (lexicographic order of ISO date strings equals time
 * order); missing values sort last. When server-side pagination is enabled,
 * columns use sorter=true (header UI only) and sort state is pushed down to
 * the request. */
function columnSorter(
  c: ColumnSpec,
): (a: Record<string, unknown>, b: Record<string, unknown>) => number {
  const numeric = c.dataType === 'number';
  return (a, b) => {
    const av = a[c.key];
    const bv = b[c.key];
    if (av == null && bv == null) return 0;
    if (av == null) return 1;
    if (bv == null) return -1;
    if (numeric) {
      const an = typeof av === 'number' ? av : Number(av);
      const bn = typeof bv === 'number' ? bv : Number(bv);
      return (Number.isNaN(an) ? 0 : an) - (Number.isNaN(bn) ? 0 : bn);
    }
    const as = String(av);
    const bs = String(bv);
    return as < bs ? -1 : as > bs ? 1 : 0;
  };
}

/** D5 column cell semantic rendering: enum -> Tag label, render copy ->
 * copyable, datetime -> formatted with a browser-timezone tag, unit suffix
 * (number columns). Returns undefined when nothing matches (falls through to
 * the table's default text rendering); empty values are uniformly '- '. */
function compositeColumnRender(
  c: ColumnSpec,
): ((_: unknown, row: Record<string, unknown>) => React.ReactNode) | undefined {
  const hasEnumTag = c.render === 'tag' && !!c.enum?.length;
  const unitText = c.unit ? localizedText(c.unit, 'zh-CN', '') : '';
  const needsRender =
    hasEnumTag ||
    c.render === 'copy' ||
    c.dataType === 'datetime' ||
    (unitText && c.dataType === 'number');
  if (!needsRender) return undefined;
  return (_: unknown, row: Record<string, unknown>) => {
    const value = row[c.key];
    if (value === undefined || value === null || value === '') return '-';
    if (hasEnumTag) {
      const opt = c.enum!.find((e) => e.value === String(value));
      if (opt) {
        return (
          <Tag color={opt.color || 'default'}>
            {localizedText(opt.label, 'zh-CN', String(value))}
          </Tag>
        );
      }
      return String(value);
    }
    if (c.render === 'copy') {
      return <Typography.Text copyable>{String(value)}</Typography.Text>;
    }
    if (c.dataType === 'datetime') {
      return formatDateTime(String(value), true);
    }
    if (unitText) {
      return `${String(value)} ${unitText}`;
    }
    return String(value);
  };
}

/** Composite page renderer: sections laid out on a grid; autoRun executes on
 * load; refreshOn interactions re-run automatically; dialog-shaped sections
 * open as modals triggered by row actions/toolbar buttons (row fields map
 * into form params); on success, target sections refresh per onSuccessRefresh.
 *
 * The state machine/cascading/action chain is not implemented in this file —
 * everything goes through useCompositeRuntime, sharing the same runtime with
 * the editor preview (B1: the three execution surfaces differ only in the
 * injected execute adapter). */
export const CompositeRenderer: React.FC<{
  sections: CompositeSection[];
  bindings: PageFunctionBinding[];
  onExecute: PageExecuteFn;
  preview: boolean;
  /** Static-form/form-submitted values merged into page_state (the data
   * source for explicit param mapping).
   * V5 mode='merge': shallow merge by section key (selectedRow/data branches
   * coexist); defaults to replace. */
  onPageStateMerge?: (
    key: string,
    values: Record<string, unknown>,
    mode?: 'replace' | 'merge',
  ) => void;
}> = ({ sections, bindings, onExecute, preview, onPageStateMerge }) => {
  const { message } = App.useApp();
  const intl = useIntl();
  const {
    results,
    running,
    sectionInputs,
    execFailures,
    execPending,
    dialogKey,
    setDialogKey,
    run: runSection,
    tablePaginationProps,
    handleTableSortChange,
    tableSortStateOf,
    confirmDanger,
    openDialog,
    runChain,
    fireEvent,
    setSelectionState,
    mergeFormValues,
    mergeStaticValues,
    mapRowParams,
    clearExecFeedbackOf,
    submitForm: submitFormSection,
  } = useCompositeRuntime<CompositeSection>({
    sections,
    preview,
    onPageStateMerge,
    // Execute adapter (B1 injection point): published page = executes published snapshot bindings.
    execute: (sec, inputs) => onExecute(sec.bindingId, { form: inputs as never }),
  });

  /** D4: section execution feedback bar — failures get a stable error code +
   * field-level locating, pending states get approval/task entries. Field
   * names render as form display-layer labels (same source as the D2 confirm
   * dialog); raw keys are not shown. */
  const renderExecFeedback = (sec: CompositeSection): React.ReactNode => {
    const failure = execFailures[sec.key];
    const pending = execPending[sec.key];
    // D4: field errors already injected into controls are not listed again in
    // the feedback bar; only unknown fields outside the form remain
    const residualFieldErrors = failure
      ? failure.fieldErrors.filter(
          (fe) => !fe.field || !formFieldErrors(sec.form, failure)[fe.field],
        )
      : [];
    const fieldTitle = (key: string) =>
      confirmFieldTitle(
        sec.form?.fields?.find((f) => f.key === key),
        key,
      );
    return (
      <>
        {/* D1: multi-stage status feedback stage bar, derived from the same source as the Alert/Result below. Composite
         * orchestration does not query approval status (no continuation query channel); approval-pending renders as
         * process; failure terminal state stops at submit-stage error, consistent with the operation page. */}
        <OperationStageBar
          input={{
            loading: running[sec.key] || false,
            // D4: unknown outcome (timeout/network interruption) is not "failed"; the stage bar does not land on submit error
            hasError: !!failure && failure.outcome !== 'unknown',
            resultKind: pending ? (pending.outcome === 'approval' ? 'approval' : 'task') : null,
            approvalStatus: null,
            continuationKind: null,
          }}
        />
        {failure ? (
          failure.outcome === 'unknown' ? (
            // D4: timeout/network interruption — the request may already have
            // executed on the server, outcome unknown; do not prompt "failed"
            // and blindly resubmit. Only retry safely via idempotency keys or
            // query the execution status.
            <Alert
              type="warning"
              showIcon
              title={intl.formatMessage({
                id: 'component.pageRenderer.composite.execUnknownOutcome',
                defaultMessage: '执行结果未知',
              })}
              description={
                <>
                  {failure.message ? <div>{failure.message}</div> : null}
                  <div>
                    {intl.formatMessage({
                      id: 'component.pageRenderer.composite.execUnknownOutcomeHint',
                      defaultMessage:
                        '请求可能已在服务端执行，请勿盲目重复提交；可在服务端幂等保证下安全重试，或稍后查询执行状态。',
                    })}
                  </div>
                </>
              }
            />
          ) : (
            <Alert
              type="error"
              showIcon
              title={intl.formatMessage(
                {
                  id: 'component.pageRenderer.composite.execFailed',
                  defaultMessage: '执行失败{codeSuffix}',
                },
                { codeSuffix: failure.code ? `（${failure.code}）` : '' },
              )}
              description={
                <>
                  {failure.message ? <div>{failure.message}</div> : null}
                  {failure.reason ? <div style={{ marginTop: 4 }}>{failure.reason}</div> : null}
                  {residualFieldErrors.length > 0 ? (
                    <ul style={{ margin: '4px 0 0', paddingLeft: 20 }}>
                      {residualFieldErrors.map((fe, i) => (
                        <li key={i}>
                          {fe.field ? `${fieldTitle(fe.field)}：${fe.message}` : fe.message}
                        </li>
                      ))}
                    </ul>
                  ) : null}
                </>
              }
            />
          )
        ) : null}
        {pending ? (
          pending.outcome === 'approval' ? (
            <Alert
              type="info"
              showIcon
              title={intl.formatMessage({
                id: 'component.pageRenderer.composite.pendingApproval',
                defaultMessage: '已提交审批，等待审批通过后生效',
              })}
              description={
                <Space size={8} wrap>
                  {pending.id ? <Tag color="blue">审批单 {pending.id}</Tag> : null}
                  <Button
                    type="link"
                    size="small"
                    style={{ padding: 0 }}
                    onClick={() =>
                      history.push(
                        pending.id
                          ? `/approvals?approvalId=${encodeURIComponent(pending.id)}`
                          : '/approvals',
                      )
                    }
                  >
                    {intl.formatMessage({
                      id: 'component.pageRenderer.composite.goToApprovals',
                      defaultMessage: '前往审批中心',
                    })}
                  </Button>
                </Space>
              }
            />
          ) : (
            <Alert
              type="warning"
              showIcon
              title={intl.formatMessage({
                id: 'component.pageRenderer.composite.pendingTask',
                defaultMessage: '任务已提交，正在后台执行',
              })}
              description={
                <Space size={8} wrap>
                  {pending.id ? <Tag color="processing">任务 {pending.id}</Tag> : null}
                  <span>
                    {intl.formatMessage({
                      id: 'component.pageRenderer.composite.pendingTaskHint',
                      defaultMessage: '任务执行完成后业务数据才会变更，请避免重复提交',
                    })}
                  </span>
                  <Button
                    type="link"
                    size="small"
                    style={{ padding: 0 }}
                    onClick={() => history.push('/ops/jobs')}
                  >
                    {intl.formatMessage({
                      id: 'component.pageRenderer.composite.goToTaskCenter',
                      defaultMessage: '前往任务中心',
                    })}
                  </Button>
                </Space>
              }
            />
          )
        ) : null}
      </>
    );
  };

  const inline = sections.filter(
    (s) => s.display !== 'dialog' && s.display !== 'tab' && s.display !== 'card',
  );
  const tabbed = sections.filter((s) => s.display === 'tab');
  // #94 card grouping: display='card' sections aggregate by group into the same Card (full row)
  const carded = sections.filter((s) => s.display === 'card');
  const dialogs = sections.filter((s) => s.display === 'dialog');
  /** Dialog groups hit by dialogKey (target can be a group name or a section key). */
  const groupOf = (sec: CompositeSection): string => sec.group ?? sec.key ?? sec.bindingId;
  const activeDialogs = dialogKey
    ? dialogs.filter(
        (d) => groupOf(d) === dialogKey || d.key === dialogKey || d.bindingId === dialogKey,
      )
    : [];

  /** Toolbar buttons of table sections: the editor compiles buttons into the
   * table section's toolbar (compiler compileButton), and the renderer must
   * consume them at the head of the table card — otherwise the buttons vanish
   * after publishing. Behavior is consistent with the standalone
   * view=toolbar section branch. */
  const toolbarButtonsOf = (sec: CompositeSection): React.ReactNode =>
    (sec.toolbar?.actions || []).map((act, i) => (
      <Button
        key={i}
        size="small"
        danger={act.danger}
        onClick={() => {
          if (act.targetSection) {
            openDialog({
              target: act.targetSection,
              params: { ...(act.params || {}) },
              danger: act.danger,
              label: localizedText(act.label, 'zh-CN'),
              steps: act.chain,
              afterOpen: () => runChain(act.chain),
              // D2 cross-target total: the selected target count of this table
              // section (for multi-select, the confirm dialog appends a total
              // entry for x-field-per-target fields).
              targetCount: selRows[sec.key]?.length,
            });
          } else if (act.danger) {
            // D2: dangerous operations without targets (pure action chains) are also confirmed first; the confirm content lists the chain steps
            confirmDanger({
              label: localizedText(act.label, 'zh-CN'),
              steps: act.chain,
              onOk: () => runChain(act.chain),
            });
          } else {
            runChain(act.chain);
          }
        }}
      >
        {localizedText(act.label, 'zh-CN')}
      </Button>
    ));

  /** D2 batch target verification: row selection config (multiple=true
   * enables checkbox multi-select and the selection bar; absent keeps the
   * existing radio single-select semantics). */
  const tableSelectionOf = (sec: CompositeSection) =>
    sec.table?.selection?.multiple ? sec.table.selection : undefined;

  /** D2 row identity basis: selection.identityKey -> the table identity
   * column, the same basis as the target list and selection counts (for
   * multi-select without an identity column, batchSelection.rowIdentity falls
   * back to id/key/data string; cross-page retention can misalign — the editor
   * prompts to configure an identity column). */
  const rowIdKeyOf = (sec: CompositeSection) =>
    sec.table?.selection?.identityKey || sec.table?.identityKey;

  /** D2 target list columns: the identity column goes first, then at most two
   * more columns in display order (missing titles use a humanized key rather
   * than the raw field name — same basis as the resource page target list). */
  const targetListColumnsOf = (sec: CompositeSection, idKey: string | undefined) => {
    const cols = (sec.table?.columns ?? []).slice();
    cols.sort((a, b) => {
      if (a.key === idKey) return -1;
      if (b.key === idKey) return 1;
      return 0;
    });
    return cols.slice(0, 3).map((c) => ({
      title: localizedText(c.title, 'zh-CN', humanizeParamKey(c.key)),
      dataIndex: c.key,
      width: 180,
      ellipsis: true,
    }));
  };

  // D2: selection state is tracked per section key (cross-page retained row
  // objects + keys + filter-change warning + target list modal ownership).
  // Selected rows are written into the runtime (selectedRow/selectedRows) for
  // inputAssignments server-side evaluation and rowSelected event consumption.
  const [selRows, setSelRows] = useState<Record<string, FormValues[]>>({});
  const [selKeys, setSelKeys] = useState<Record<string, React.Key[]>>({});
  const [selStale, setSelStale] = useState<Record<string, boolean>>({});
  const [targetListKey, setTargetListKey] = useState<string | null>(null);
  const selFingerprintRef = useRef<Record<string, string | null>>({});

  // D2: stale-selection check after filter changes. The fingerprint comes from
  // execution inputs (sectionInputs contains upstream-mapped query conditions;
  // pagination params are merged inside run without being recorded — paging is
  // not a filter change). Re-evaluated on every input change; when the
  // selection changes (selRows), the same conditions recompute it back to
  // false.
  useEffect(() => {
    const next: Record<string, boolean> = {};
    for (const sec of sections) {
      if (sec.view !== 'table' || !tableSelectionOf(sec)) continue;
      const key = sec.key;
      const fp = selectionFilterFingerprint(sectionInputs[key] || {});
      next[key] = isStaleSelection(
        selFingerprintRef.current[key] ?? null,
        fp,
        selRows[key]?.length ?? 0,
      );
      selFingerprintRef.current = { ...selFingerprintRef.current, [key]: fp };
    }
    setSelStale((prev) => {
      const changed = Object.keys(next).some((k) => (next[k] ?? false) !== (prev[k] ?? false));
      return changed ? next : prev;
    });
  }, [sectionInputs, sections, selRows]);

  const clearSelection = (sec: CompositeSection): void => {
    setSelRows((prev) => ({ ...prev, [sec.key]: [] }));
    setSelKeys((prev) => ({ ...prev, [sec.key]: [] }));
    setSelStale((prev) => ({ ...prev, [sec.key]: false }));
    setSelectionState(sec.key, []);
  };

  /** Table section rendering (D2 batch target verification: selection bar +
   * target list + multi/single-select differences; the single-select radio
   * path keeps the existing rowSelected event semantics). */
  const renderTable = (sec: CompositeSection): React.ReactNode => {
    const sel = tableSelectionOf(sec);
    const idKey = rowIdKeyOf(sec);
    const rows = selRows[sec.key] ?? [];
    const keys = selKeys[sec.key] ?? [];
    const data = Array.isArray(resultFor(sec)?.items)
      ? (resultFor(sec)?.items as Record<string, unknown>[])
      : [];
    const visibleCount = data.filter((r) =>
      keys.includes(rowIdentity(r as FormValues, idKey)),
    ).length;
    const stale = (selStale[sec.key] ?? false) && rows.length > 0;
    return (
      <>
        {sel && rows.length > 0 ? (
          <Space size={12} wrap style={{ marginBottom: 8 }}>
            <span data-testid="selection-count">
              {intl.formatMessage(
                {
                  id: 'component.pageRenderer.composite.selection.count',
                  defaultMessage: '已选择 {count} 项',
                },
                { count: rows.length },
              )}
            </span>
            {visibleCount !== rows.length ? (
              <span data-testid="selection-visible">
                {intl.formatMessage(
                  {
                    id: 'component.pageRenderer.composite.selection.visible',
                    defaultMessage: '本页可见 {count} 项',
                  },
                  { count: visibleCount },
                )}
              </span>
            ) : null}
            {stale ? (
              <Alert
                type="warning"
                showIcon
                data-testid="selection-stale"
                title={intl.formatMessage({
                  id: 'component.pageRenderer.composite.selection.stale',
                  defaultMessage: '筛选条件已变更，已选对象不在当前结果集，请核对后清除或重新勾选',
                })}
              />
            ) : null}
            <Button
              type="link"
              size="small"
              data-testid="selection-target-list"
              onClick={() => setTargetListKey(sec.key)}
            >
              <FormattedMessage
                id="component.pageRenderer.composite.selection.targetList"
                defaultMessage="查看目标清单"
              />
            </Button>
            <Button type="link" size="small" onClick={() => clearSelection(sec)}>
              <FormattedMessage
                id="component.pageRenderer.composite.selection.clear"
                defaultMessage="取消选择"
              />
            </Button>
          </Space>
        ) : null}
        <Table
          size="small"
          rowKey={
            sel
              ? (record, i) => rowIdentity(record as FormValues, idKey) || String(i)
              : (_record, i) => String(i)
          }
          onRow={(record) => ({
            onClick: () => fireEvent(sec, 'rowClick', record as Record<string, unknown>),
          })}
          rowSelection={
            sel
              ? {
                  type: 'checkbox',
                  preserveSelectedRowKeys: true,
                  selectedRowKeys: keys,
                  onChange: (nextKeys, nextRows) => {
                    setSelRows((prev) => ({ ...prev, [sec.key]: nextRows as FormValues[] }));
                    setSelKeys((prev) => ({ ...prev, [sec.key]: nextKeys }));
                    // V5: selected rows are written into runtime state (the
                    // data source of selectedRow/selectedRows, with
                    // {{var.selectedRows.x}} evaluated server-side).
                    setSelectionState(sec.key, nextRows as Record<string, unknown>[]);
                    if (nextRows[0] && (sec.events ?? []).some((e) => e.event === 'rowSelected')) {
                      fireEvent(sec, 'rowSelected', nextRows[0] as Record<string, unknown>);
                    }
                  },
                }
              : {
                  type: 'radio',
                  onChange: (_keys, nextRows) => {
                    // V5: selected rows are written into runtime state (the
                    // data source of {{var.selectedRow.x}}); the event fires
                    // only when a rowSelected event is bound.
                    setSelectionState(sec.key, nextRows as Record<string, unknown>[]);
                    if (nextRows[0] && (sec.events ?? []).some((e) => e.event === 'rowSelected')) {
                      fireEvent(sec, 'rowSelected', nextRows[0] as Record<string, unknown>);
                    }
                  },
                }
          }
          columns={[
            ...(sec.table?.columns || []).map((c) => {
              const serverPage = sec.table?.pagination?.enabled === true;
              const sortState = tableSortStateOf(sec);
              // Controlled sortOrder is only keyed when it has a value: antd
              // decides controlled sorting via `'sortOrder' in column`; an
              // explicit undefined breaks the internal sort state (clicking
              // the header no longer sorts).
              const sortOrder: 'ascend' | 'descend' | undefined =
                c.sortable && serverPage && sortState?.field === c.key
                  ? sortState.order === 'desc'
                    ? 'descend'
                    : 'ascend'
                  : undefined;
              // D5: column semantic rendering for units/enum tags/copy/timezone labels
              const cellRender = compositeColumnRender(c);
              const unitText = c.unit ? localizedText(c.unit, 'zh-CN', '') : '';
              return {
                title: localizedText(c.title, 'zh-CN', c.key) + (unitText ? ` (${unitText})` : ''),
                dataIndex: c.key,
                ellipsis: true,
                ...(cellRender ? { render: cellRender } : {}),
                // D3: sortable columns get header sort UI. When pagination is
                // disabled, antd sorts locally (compare function); when
                // enabled, sorter=true (UI only) and the sort state is pushed
                // down to the request via controlled sortOrder
                // (sortBy/sortOrder).
                ...(c.sortable
                  ? {
                      sorter: serverPage ? true : columnSorter(c),
                      ...(sortOrder ? { sortOrder } : {}),
                    }
                  : {}),
              };
            }),
            ...(sec.table?.rowActions?.length
              ? [
                  {
                    title: intl.formatMessage({
                      id: 'component.pageRenderer.composite.rowActionsColumn',
                      defaultMessage: '操作',
                    }),
                    key: '__row_actions',
                    render: (_: unknown, row: Record<string, unknown>) => (
                      <Space size={4}>
                        {sec.table!.rowActions!.map((ra, i) => (
                          <Button
                            key={i}
                            size="small"
                            type="link"
                            danger={ra.danger}
                            onClick={() => {
                              if (ra.targetSection) {
                                openDialog({
                                  target: ra.targetSection,
                                  params: mapRowParams(ra.params, row),
                                  danger: ra.danger,
                                  label: localizedText(ra.label, 'zh-CN'),
                                  steps: ra.chain,
                                  afterOpen: () => runChain(ra.chain, row),
                                });
                              } else if (ra.danger) {
                                // D2: row-level dangerous operations confirm first when there is no target dialog (ctx is the current row)
                                confirmDanger({
                                  label: localizedText(ra.label, 'zh-CN'),
                                  steps: ra.chain,
                                  onOk: () => runChain(ra.chain, row),
                                });
                              } else {
                                runChain(ra.chain, row);
                              }
                            }}
                          >
                            {localizedText(ra.label, 'zh-CN')}
                          </Button>
                        ))}
                      </Space>
                    ),
                  },
                ]
              : []),
          ]}
          dataSource={data}
          onChange={(_pagination, _filters, sorter) => {
            // D3: sort changes go through controlled state (with server-side
            // pagination, sortBy/sortOrder are pushed down and the page resets
            // to the first page for a re-run; client-side sorting is done by
            // antd locally, and the runtime falls back to a no-op based on the
            // pagination state). Page changes do not pass through this branch
            // (pagination.onChange already handles them).
            const s = (Array.isArray(sorter) ? sorter[0] : sorter) as
              | {
                  order?: 'ascend' | 'descend' | null;
                  field?: string;
                  sortColumn?: { dataIndex?: unknown; key?: unknown };
                }
              | undefined;
            if (!s) return;
            const field = (s.sortColumn?.dataIndex ?? s.sortColumn?.key ?? s.field) as
              string | undefined;
            handleTableSortChange(
              sec,
              field,
              s.order === 'ascend' ? 'asc' : s.order === 'descend' ? 'desc' : undefined,
            );
          }}
          pagination={tablePaginationProps(sec)}
        />
        <Modal
          title={intl.formatMessage(
            {
              id: 'component.pageRenderer.composite.selection.targetListTitle',
              defaultMessage: '已选目标清单（{count} 项）',
            },
            { count: rows.length },
          )}
          open={targetListKey === sec.key}
          onCancel={() => setTargetListKey(null)}
          footer={null}
          width={720}
        >
          <Table
            size="small"
            rowKey={(record, i) => rowIdentity(record as FormValues, idKey) || String(i)}
            pagination={false}
            columns={targetListColumnsOf(sec, idKey)}
            dataSource={rows as unknown as Record<string, unknown>[]}
          />
        </Modal>
      </>
    );
  };

  const bindingById = useMemo(() => {
    const map: Record<string, PageFunctionBinding> = {};
    for (const binding of bindings) map[binding.id] = binding;
    return map;
  }, [bindings]);
  const renderSection = (sec: CompositeSection): React.ReactNode => (
    <Card
      size="small"
      title={localizedText(sec.title, 'zh-CN', sec.key)}
      // D4: form sections do not enter the full-card skeleton while
      // submitting — the skeleton unmounts the form and filled values would be
      // lost on failure; the in-flight state is expressed by the form's
      // disabled. Non-form sections keep the skeleton.
      loading={(running[sec.key] || false) && !sectionHasForm(sec)}
      extra={
        sec.view === 'table' && (sec.toolbar?.actions?.length ?? 0) > 0 ? (
          <Space size={4}>
            {toolbarButtonsOf(sec)}
            {!sec.autoRun ? (
              <Button size="small" onClick={() => runSection(sec).catch(() => undefined)}>
                <FormattedMessage
                  id="component.pageRenderer.composite.executeButton"
                  defaultMessage="执行"
                />
              </Button>
            ) : null}
          </Space>
        ) : sec.view !== 'actions' && sec.view !== 'toolbar' && !sec.autoRun ? (
          <Button size="small" onClick={() => runSection(sec).catch(() => undefined)}>
            <FormattedMessage
              id="component.pageRenderer.composite.executeButton"
              defaultMessage="执行"
            />
          </Button>
        ) : null
      }
    >
      {/* T8: unbound blocking (409 executor_unbound) renders a section-level empty state + a
          binding entry point; table/field sections stay empty-data with no fake-data fallback */}
      {isExecutorUnboundResult(results[sec.key]) ? (
        <ExecutorUnboundAlert
          functionId={sec.bindingId ? bindingById[sec.bindingId]?.functionId : undefined}
          style={{ marginBottom: 12 }}
        />
      ) : null}
      {sec.view === 'table' ? (
        renderTable(sec)
      ) : sec.view === 'fields' ? (
        <div onClick={() => fireEvent(sec, 'click')}>
          <Descriptions size="small" column={2}>
            {(resultFor(sec) ? Object.entries(resultFor(sec) as Record<string, unknown>) : []).map(
              ([k, v]) => (
                <Descriptions.Item key={k} label={k}>
                  {String(v ?? '-')}
                </Descriptions.Item>
              ),
            )}
          </Descriptions>
        </div>
      ) : sec.view === 'toolbar' ? (
        <Space wrap>
          {(sec.toolbar?.actions || []).map((act, i) => (
            <Button
              key={i}
              size="small"
              danger={act.danger}
              onClick={() => {
                if (act.targetSection) {
                  openDialog({
                    target: act.targetSection,
                    params: { ...(act.params || {}) },
                    danger: act.danger,
                    label: localizedText(act.label, 'zh-CN'),
                    steps: act.chain,
                    afterOpen: () => runChain(act.chain),
                  });
                } else if (act.danger) {
                  // D2: pure-chain dangerous operations confirm first (isomorphic with the table toolbar branch)
                  confirmDanger({
                    label: localizedText(act.label, 'zh-CN'),
                    steps: act.chain,
                    onOk: () => runChain(act.chain),
                  });
                } else {
                  runChain(act.chain);
                }
              }}
            >
              {localizedText(act.label, 'zh-CN')}
            </Button>
          ))}
        </Space>
      ) : sec.static && sectionHasForm(sec) ? (
        // Static form: no bound execution; values merge into page state to drive
        // refreshOn interactions (debounced merge to avoid per-keystroke downstream reruns)
        <SchemaFormRenderer
          spec={sec.form!}
          initialValues={(sectionInputs[sec.key] || {}) as FormValues}
          hideSubmit
          onValuesChange={(_, values) => {
            mergeStaticValues(sec.key, values as Record<string, unknown>);
          }}
        />
      ) : sectionHasForm(sec) ? (
        <>
          {renderExecFeedback(sec)}
          <SchemaFormRenderer
            spec={sec.form!}
            initialValues={(sectionInputs[sec.key] || {}) as FormValues}
            disabled={running[sec.key] || false}
            externalErrors={formFieldErrors(sec.form, execFailures[sec.key])}
            onValuesChange={(_, values) => {
              // V5: fnForm current values are debounced into results[key].values ({{var.values.x}})
              mergeFormValues(sec.key, values as Record<string, unknown>);
              // D4: old failure feedback becomes stale after input changes
              clearExecFeedbackOf(sec.key);
            }}
            onFinish={(values) => {
              // Failures are already recorded into failure feedback by the
              // runtime; this only guards against uncaught rejections
              submitFormSection(sec, values).catch(() => undefined);
            }}
          />
        </>
      ) : (
        <>
          {renderExecFeedback(sec)}
          <Button
            type="primary"
            loading={running[sec.key] || false}
            onClick={() => {
              // Failures are already recorded into failure feedback by the runtime; this only guards against uncaught rejections
              submitFormSection(sec, (sectionInputs[sec.key] || {}) as FormValues).catch(
                () => undefined,
              );
            }}
          >
            {localizedText(sec.title, 'zh-CN', sec.key)}
          </Button>
        </>
      )}
    </Card>
  );

  const resultFor = (sec: CompositeSection): Record<string, unknown> | undefined =>
    (results[sec.key] as { data?: Record<string, unknown> } | null | undefined)?.data;

  /** Tab aggregation (V2): same group -> one Tabs (full row); within a group,
   * sections stack by tab label -> page; in-page sections stack full-row (the
   * published form of the editor's tab page). */
  const tabGroups: Array<{
    group: string;
    pages: Array<{ label: string; sections: CompositeSection[] }>;
  }> = [];
  for (const sec of tabbed) {
    const group = sec.group ?? sec.key ?? sec.bindingId;
    let g = tabGroups.find((x) => x.group === group);
    if (!g) {
      g = { group, pages: [] };
      tabGroups.push(g);
    }
    const label =
      localizedText(sec.tab, 'zh-CN', '') ||
      intl.formatMessage(
        { id: 'component.pageRenderer.composite.tabFallback', defaultMessage: '页签 {n}' },
        { n: g.pages.length + 1 },
      );
    let page = g.pages.find((p) => p.label === label);
    if (!page) {
      page = { label, sections: [] };
      g.pages.push(page);
    }
    page.sections.push(sec);
  }

  /** U10 section-level conditional display: visibleWhen evaluates against the
   * page state (results); false inline/tab sections are not rendered
   * (execution unchanged — autoRun/refreshOn still run). Dialog sections do
   * not participate in conditional show/hide (dialogs are triggered explicitly
   * by actions). */
  const isVisible = (sec: CompositeSection): boolean => sectionVisible(sec.visibleWhen, results);

  /** #94 card group aggregation: card sections in the same group -> one Card
   * (full row), sections stack vertically within the group (a missing title
   * falls back to the group name). */
  const cardGroups: Array<{ group: string; title: string; sections: CompositeSection[] }> = [];
  for (const sec of carded) {
    const group = sec.group ?? sec.key ?? sec.bindingId;
    let g = cardGroups.find((x) => x.group === group);
    if (!g) {
      g = {
        group,
        title: localizedText(sec.cardTitle, 'zh-CN', group),
        sections: [],
      };
      cardGroups.push(g);
    }
    g.sections.push(sec);
  }

  return (
    <>
      <Row gutter={[12, 12]}>
        {inline.filter(isVisible).map((sec) => (
          <Col key={sec.key} span={sec.span && sec.span > 0 && sec.span <= 24 ? sec.span : 24}>
            {renderSection(sec)}
          </Col>
        ))}
        {tabGroups.map((g) => (
          <Col key={`tabs-${g.group}`} span={24}>
            <Tabs
              size="small"
              items={g.pages.map((page) => ({
                key: page.label,
                label: page.label,
                children: (
                  <Space orientation="vertical" size={12} style={{ width: '100%' }}>
                    {page.sections.filter(isVisible).map((sec) => (
                      <React.Fragment key={sec.key}>{renderSection(sec)}</React.Fragment>
                    ))}
                  </Space>
                ),
              }))}
            />
          </Col>
        ))}
        {cardGroups.map((g) => (
          <Col key={`card-${g.group}`} span={24}>
            <Card size="small" title={g.title}>
              <Space orientation="vertical" size={12} style={{ width: '100%' }}>
                {g.sections.filter(isVisible).map((sec) => (
                  <React.Fragment key={sec.key}>{renderSection(sec)}</React.Fragment>
                ))}
              </Space>
            </Card>
          </Col>
        ))}
      </Row>

      {/* Dialog-shaped sections: aggregated by group (one dialog, multiple sections: form submission + display components) */}
      {dialogKey && activeDialogs.length > 0 && (
        <Modal
          title={localizedText(activeDialogs[0].title, 'zh-CN', dialogKey)}
          open
          onCancel={() => {
            activeDialogs.forEach((s) => clearExecFeedbackOf(s.key));
            setDialogKey(null);
          }}
          footer={null}
          destroyOnHidden
        >
          <Space orientation="vertical" size={16} style={{ width: '100%' }}>
            {activeDialogs.map((sec) =>
              sec.view === 'form' ? (
                <DialogForm
                  key={sec.key}
                  section={sec}
                  running={running[sec.key] || false}
                  initialParams={sectionInputs[dialogKey] || {}}
                  feedback={renderExecFeedback(sec)}
                  fieldErrors={formFieldErrors(sec.form, execFailures[sec.key])}
                  onValuesChange={(values) => {
                    mergeFormValues(sec.key, values);
                    // D4: old failure feedback becomes stale after input changes (the dialog keeps pending hints until submit)
                    clearExecFeedbackOf(sec.key);
                  }}
                  onSubmit={async (values) => {
                    try {
                      // D4: approval/task submission != business execution
                      // success — the dialog stays open; pending feedback
                      // (including the approval entry) and field-level errors
                      // all remain inside the dialog.
                      const outcome = await submitFormSection(sec, values as FormValues);
                      if (!outcome.ok) return;
                      setDialogKey(null);
                      const title = localizedText(sec.title, 'zh-CN', sec.key);
                      // D4 idempotent replay: the result comes from the server's already-persisted record; explicitly state it was not re-executed.
                      message.success(
                        intl.formatMessage(
                          outcome.replayed
                            ? {
                                id: 'component.pageRenderer.composite.executeReplayed',
                                defaultMessage: `${title} 已在先前提交过，本次返回服务端记录的结果（未重复执行）`,
                              }
                            : {
                                id: 'component.pageRenderer.composite.executeSuccess',
                                defaultMessage: `${title} 执行成功`,
                              },
                          { title },
                        ),
                      );
                    } catch (e) {
                      // On failure keep the dialog open (preserving filled
                      // params); the App instance toast gives explicit error
                      // feedback (the global interceptor only falls back for
                      // request-layer errors);
                      // T8: unbound blocking swaps the toast for binding guidance text
                      const errMsg = e instanceof Error ? e.message : '';
                      message.error(
                        executeErrorToastText(
                          e,
                          errMsg ||
                            intl.formatMessage({
                              id: 'component.pageRenderer.composite.executeFailed',
                              defaultMessage: '执行失败',
                            }),
                        ),
                      );
                    }
                  }}
                />
              ) : sec.view === 'fields' ? (
                <Descriptions key={sec.key} size="small" column={1} bordered>
                  {Object.entries(resultFor(sec) ?? {})
                    .filter(([k]) => k !== 'items' && k !== 'total')
                    .slice(0, 10)
                    .map(([k, v]) => (
                      <Descriptions.Item key={k} label={k}>
                        {typeof v === 'object' ? JSON.stringify(v) : String(v ?? '-')}
                      </Descriptions.Item>
                    ))}
                </Descriptions>
              ) : sec.view === 'table' ? (
                <Table
                  key={sec.key}
                  size="small"
                  rowKey={(_, i) => String(i)}
                  pagination={false}
                  columns={(sec.table?.columns ?? []).map((c) => {
                    // D5: table columns inside dialogs keep semantic cell
                    // rendering (unit/enum tags/timezone), but no header sort
                    // UI (D3 boundary: dialog tables neither paginate nor sort).
                    const cellRender = compositeColumnRender(c);
                    const unitText = c.unit ? localizedText(c.unit, 'zh-CN', '') : '';
                    return {
                      title:
                        localizedText(c.title, 'zh-CN', c.key) + (unitText ? ` (${unitText})` : ''),
                      dataIndex: c.key,
                      ellipsis: true,
                      ...(cellRender ? { render: cellRender } : {}),
                    };
                  })}
                  dataSource={
                    Array.isArray(resultFor(sec)?.items)
                      ? (resultFor(sec)?.items as Record<string, unknown>[])
                      : []
                  }
                />
              ) : null,
            )}
          </Space>
        </Modal>
      )}
    </>
  );
};

/** Dialog form: reuses SchemaFormRenderer (the same RJSF runtime as the
 * Operation/Task pages) to keep enum/date/validation control behavior
 * consistent with standalone operation pages. */
const DialogForm: React.FC<{
  section: CompositeSection;
  running: boolean;
  initialParams: Record<string, unknown>;
  /** D4: execution feedback bar (failure locating + approval/task pending), rendered by the caller based on section state. */
  feedback?: React.ReactNode;
  /** D4: field-level errors injected under the controls by field name (only fields outside the form remain in the feedback bar). */
  fieldErrors?: Record<string, string[]>;
  /** V5: current value change (the caller handles debouncing into the values runtime state). */
  onValuesChange?: (values: Record<string, unknown>) => void;
  onSubmit: (values: Record<string, unknown>) => Promise<void>;
}> = ({ section, running, initialParams, feedback, fieldErrors, onValuesChange, onSubmit }) => {
  const spec = section.form;
  const properties = spec?.jsonSchema?.properties;
  const hasFields = !!properties && typeof properties === 'object';
  if (!spec || !hasFields) {
    return (
      <>
        {feedback}
        <Button type="primary" block loading={running} onClick={() => void onSubmit({})}>
          <FormattedMessage
            id="component.pageRenderer.composite.confirmExecute"
            defaultMessage="确认执行"
          />
        </Button>
      </>
    );
  }
  return (
    <>
      {feedback}
      <SchemaFormRenderer
        spec={spec}
        initialValues={initialParams as FormValues}
        disabled={running}
        externalErrors={fieldErrors}
        onValuesChange={(_, values) => onValuesChange?.(values as Record<string, unknown>)}
        onFinish={async (values) => {
          await onSubmit(values);
        }}
      />
    </>
  );
};

/** Whether the section has a renderable form schema (degrades to an execute
 * button when there are no fields).
 * SUI-026: schemas declaring a non-object root type (array/scalar/null) are
 * expressed via SchemaFormRenderer's JSON editing mode (same binding and
 * validation) and no longer degrade to a bare execute button; object roots
 * without properties still degrade (an empty form is meaningless). */
function sectionHasForm(sec: CompositeSection): boolean {
  const schema = sec.form?.jsonSchema;
  if (!schema || typeof schema !== 'object' || Array.isArray(schema)) return false;
  const root = primarySchemaType(schema as { type?: string | string[] });
  if (root !== undefined && root !== 'object') return true;
  const properties = schema.properties;
  return !!properties && typeof properties === 'object' && Object.keys(properties).length > 0;
}

/** D4: maps server-side field-level errors into externalErrors injectable by
 * the form — only maps fields that exist at the schema top level and carry a
 * message; the rest stay summarized in the feedback bar (does not fall back to
 * unknown field errors returned by the server). Keys are schema top-level
 * property names, consistent with SchemaFormRenderer's injection basis. */
function formFieldErrors(
  form: CompositeSection['form'],
  failure: ExecFailure | null | undefined,
): Record<string, string[]> {
  if (!failure || failure.fieldErrors.length === 0) return {};
  const properties = form?.jsonSchema?.properties;
  const known =
    properties && typeof properties === 'object' ? new Set(Object.keys(properties)) : undefined;
  const mapped: Record<string, string[]> = {};
  for (const fe of failure.fieldErrors) {
    if (!fe.field || !fe.message || !known || !known.has(fe.field)) continue;
    (mapped[fe.field] ??= []).push(fe.message);
  }
  return mapped;
}

/** T8: whether the section failure marker is executor_unbound (unbound blocking -> binding-guidance empty state). */
function isExecutorUnboundResult(r: unknown): boolean {
  return (
    !!r &&
    typeof r === 'object' &&
    (r as { errorCode?: unknown }).errorCode === EXECUTOR_UNBOUND_CODE
  );
}
