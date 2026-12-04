/**
 * mailCompensation - Mail and compensation business template (default menu mail)
 *
 * Covers the business loop: task list (mail/compensation share one list, split by type) -> detail
 * (target count snapshot, per-target amount and total, approval ID) -> create mail/compensation task (create,
 * compensation enters pending-approval state) -> retry failed / withdraw (row actions).
 *
 * Ships a built-in demo executor (in-memory data, gameOpsDemoData shared store); in a real environment
 * replace onExecute with `executePageBinding`.
 *
 * @module components/PageRenderer/templates/mailCompensation
 */

import React, { useMemo, useState } from 'react';
import { useIntl } from '@umijs/max';
import { PageContainer } from '@ant-design/pro-components';
import PageRenderer from '@/components/PageRenderer';
import type { PageSpec, PageExecuteFn, PageExecutionResult } from '@/types/dashboard';
import { asRecord, createRequestIdFactory, type GameOpsDemoStore } from './gameOpsDemoData';
import { gameOpsDemoRuntimeStore } from './gameOpsDemoRuntime';
import CompensationWizard from './compensationWizard';

/** Mail and compensation task page spec */
export const mailCompensationPageSpec: PageSpec = {
  pageKey: 'template--mail-compensation',
  type: 'resource',
  resourceKey: 'ops_tasks',
  title: { 'zh-CN': '邮件与补偿', 'en-US': 'Mail & Compensation' },
  description: {
    'zh-CN': '邮件任务、补偿任务、目标快照与失败处理（模板示例）',
    'en-US':
      'Mail tasks, compensation tasks, target snapshots and failure handling (template demo)',
  },
  category: {
    key: 'mail',
  },
  resource: {
    listView: {
      identityKey: 'id',
      columns: [
        {
          key: 'id',
          title: { 'zh-CN': '任务 ID', 'en-US': 'Task ID' },
          dataType: 'string',
          width: 150,
          fixed: 'left',
          render: 'copy',
          // The mail_task.list contract only supports type/status filtering (found in GUX-017 testing),
          // so the ID column stays out of the query bar to avoid a decorative condition
          // that is editable but silently ignored by the backend.
        },
        {
          key: 'type',
          title: { 'zh-CN': '类型', 'en-US': 'Type' },
          dataType: 'enum',
          width: 100,
          filterable: true,
          render: 'tag',
          enum: [
            { value: 'mail', label: { 'zh-CN': '邮件', 'en-US': 'Mail' }, color: 'blue' },
            {
              value: 'compensation',
              label: { 'zh-CN': '补偿', 'en-US': 'Compensation' },
              color: 'purple',
            },
          ],
        },
        {
          key: 'title',
          title: { 'zh-CN': '标题/事由', 'en-US': 'Title / Reason' },
          dataType: 'string',
        },
        {
          key: 'receiverRange',
          title: { 'zh-CN': '发放范围', 'en-US': 'Receiver Range' },
          dataType: 'enum',
          width: 110,
          render: 'tag',
          enum: [
            { value: 'all', label: { 'zh-CN': '全服', 'en-US': 'All' }, color: 'cyan' },
            {
              value: 'server',
              label: { 'zh-CN': '指定区服', 'en-US': 'Server' },
              color: 'geekblue',
            },
            {
              value: 'players',
              label: { 'zh-CN': '指定玩家', 'en-US': 'Players' },
              color: 'default',
            },
          ],
        },
        {
          key: 'targetCount',
          title: { 'zh-CN': '目标人数', 'en-US': 'Targets' },
          dataType: 'number',
          width: 100,
          sortable: true,
          unit: { 'zh-CN': '人', 'en-US': 'people' },
        },
        {
          key: 'perAmount',
          title: { 'zh-CN': '每人数量', 'en-US': 'Per Target' },
          dataType: 'number',
          width: 100,
          unit: { 'zh-CN': '金', 'en-US': 'gold' },
        },
        {
          key: 'totalAmount',
          title: { 'zh-CN': '总量', 'en-US': 'Total' },
          dataType: 'number',
          width: 120,
          unit: { 'zh-CN': '金', 'en-US': 'gold' },
        },
        {
          key: 'status',
          title: { 'zh-CN': '状态', 'en-US': 'Status' },
          dataType: 'enum',
          width: 120,
          filterable: true,
          render: 'tag',
          enum: [
            {
              value: 'pending_approval',
              label: { 'zh-CN': '待审批', 'en-US': 'Pending Approval' },
              color: 'orange',
            },
            { value: 'sending', label: { 'zh-CN': '发送中', 'en-US': 'Sending' }, color: 'blue' },
            { value: 'sent', label: { 'zh-CN': '已发送', 'en-US': 'Sent' }, color: 'green' },
            {
              value: 'partial_failed',
              label: { 'zh-CN': '部分失败', 'en-US': 'Partial Failed' },
              color: 'volcano',
            },
            {
              value: 'executing',
              label: { 'zh-CN': '执行中', 'en-US': 'Executing' },
              color: 'blue',
            },
            {
              value: 'completed',
              label: { 'zh-CN': '已完成', 'en-US': 'Completed' },
              color: 'green',
            },
            { value: 'failed', label: { 'zh-CN': '失败', 'en-US': 'Failed' }, color: 'red' },
            {
              value: 'cancelled',
              label: { 'zh-CN': '已撤回', 'en-US': 'Cancelled' },
              color: 'default',
            },
          ],
        },
        {
          key: 'sentCount',
          title: { 'zh-CN': '已送达', 'en-US': 'Delivered' },
          dataType: 'number',
          width: 110,
          unit: { 'zh-CN': '人', 'en-US': 'people' },
        },
        {
          key: 'failedCount',
          title: { 'zh-CN': '失败', 'en-US': 'Failed' },
          dataType: 'number',
          width: 90,
          unit: { 'zh-CN': '人', 'en-US': 'people' },
        },
        {
          key: 'operator',
          title: { 'zh-CN': '操作人', 'en-US': 'Operator' },
          dataType: 'string',
          width: 100,
        },
        {
          key: 'createdAt',
          title: { 'zh-CN': '创建时间', 'en-US': 'Created At' },
          dataType: 'datetime',
          width: 180,
        },
      ],
      // Query-bar conditions must match the mail_task.list input contract (exact type/status),
      // and also double as the form source list validated against list binding selectors (listQuerySchema).
      filters: [
        {
          key: 'type',
          title: { 'zh-CN': '类型', 'en-US': 'Type' },
          type: 'select',
          options: [
            { value: 'mail', label: { 'zh-CN': '邮件', 'en-US': 'Mail' } },
            { value: 'compensation', label: { 'zh-CN': '补偿', 'en-US': 'Compensation' } },
          ],
        },
        {
          key: 'status',
          title: { 'zh-CN': '状态', 'en-US': 'Status' },
          type: 'select',
          options: [
            {
              value: 'pending_approval',
              label: { 'zh-CN': '待审批', 'en-US': 'Pending Approval' },
            },
            { value: 'sending', label: { 'zh-CN': '发送中', 'en-US': 'Sending' } },
            { value: 'sent', label: { 'zh-CN': '已发送', 'en-US': 'Sent' } },
            { value: 'partial_failed', label: { 'zh-CN': '部分失败', 'en-US': 'Partial Failed' } },
            { value: 'executing', label: { 'zh-CN': '执行中', 'en-US': 'Executing' } },
            { value: 'completed', label: { 'zh-CN': '已完成', 'en-US': 'Completed' } },
            { value: 'failed', label: { 'zh-CN': '失败', 'en-US': 'Failed' } },
            { value: 'cancelled', label: { 'zh-CN': '已撤回', 'en-US': 'Cancelled' } },
          ],
        },
      ],
      pagination: { enabled: true, defaultSize: 10, pageSizes: [10, 20, 50] },
      rowActions: [
        {
          key: 'retryFailed',
          title: { 'zh-CN': '重试失败', 'en-US': 'Retry Failed' },
          // GUX-009 action hierarchy: inline row actions are always link style; primary emphasis stays in the toolbar.
          confirm: true,
          confirmTitle: { 'zh-CN': '重试失败投递', 'en-US': 'Retry Failed Deliveries' },
          confirmDescription: {
            'zh-CN': '仅对失败目标重新投递，已送达目标不会重复收到。',
            'en-US':
              'Only failed targets are retried; delivered targets will not receive duplicates.',
          },
          bindingId: 'action.retryFailed',
        },
        {
          key: 'edit',
          title: { 'zh-CN': '编辑', 'en-US': 'Edit' },
          type: 'link',
          bindingId: 'update',
        },
        {
          // D5 dangerous action placement: danger actions go last in the row actions, clearly separated from routine ones.
          key: 'cancelTask',
          title: { 'zh-CN': '撤回', 'en-US': 'Withdraw' },
          type: 'danger',
          confirm: true,
          confirmTitle: { 'zh-CN': '撤回任务', 'en-US': 'Withdraw Task' },
          confirmDescription: {
            'zh-CN': '撤回后未送达目标不再收到，已送达部分不回收。',
            'en-US':
              'Undelivered targets will no longer receive it; delivered parts are not recalled.',
          },
          bindingId: 'action.cancelTask',
        },
      ],
    },
    detailView: {
      layout: 'horizontal',
      fields: [
        { key: 'id', title: { 'zh-CN': '任务 ID', 'en-US': 'Task ID' }, dataType: 'string' },
        { key: 'type', title: { 'zh-CN': '类型', 'en-US': 'Type' }, dataType: 'string' },
        {
          key: 'title',
          title: { 'zh-CN': '标题/事由', 'en-US': 'Title / Reason' },
          dataType: 'string',
        },
        {
          key: 'detail',
          title: { 'zh-CN': '正文/原因', 'en-US': 'Content / Reason' },
          dataType: 'string',
        },
        {
          key: 'receiverRange',
          title: { 'zh-CN': '发放范围', 'en-US': 'Receiver Range' },
          dataType: 'string',
        },
        {
          key: 'targetCount',
          title: { 'zh-CN': '目标人数快照', 'en-US': 'Target Snapshot' },
          dataType: 'number',
        },
        {
          key: 'perAmount',
          title: { 'zh-CN': '每人数量', 'en-US': 'Per Target' },
          dataType: 'number',
        },
        {
          key: 'totalAmount',
          title: { 'zh-CN': '总量（金）', 'en-US': 'Total (gold)' },
          dataType: 'number',
        },
        {
          key: 'approvalId',
          title: { 'zh-CN': '审批单号', 'en-US': 'Approval ID' },
          dataType: 'string',
        },
        { key: 'status', title: { 'zh-CN': '状态', 'en-US': 'Status' }, dataType: 'string' },
        {
          key: 'sentCount',
          title: { 'zh-CN': '已送达/人', 'en-US': 'Delivered' },
          dataType: 'number',
        },
        {
          key: 'failedCount',
          title: { 'zh-CN': '失败/人', 'en-US': 'Failed' },
          dataType: 'number',
        },
        { key: 'operator', title: { 'zh-CN': '操作人', 'en-US': 'Operator' }, dataType: 'string' },
        {
          key: 'createdAt',
          title: { 'zh-CN': '创建时间', 'en-US': 'Created At' },
          dataType: 'datetime',
        },
      ],
    },
    createForm: {
      jsonSchema: {
        type: 'object',
        properties: {
          type: {
            type: 'string',
            title: '任务类型',
            enum: ['mail', 'compensation'],
            // Form select labels go through the platform contract x-enum-options (schemaHints);
            // the renderer does not consume bare enumNames, so the select would leak raw values (found in GUX-017 testing).
            'x-enum-options': [
              { value: 'mail', label: { 'zh-CN': '邮件', 'en-US': 'Mail' } },
              { value: 'compensation', label: { 'zh-CN': '补偿', 'en-US': 'Compensation' } },
            ],
          },
          title: { type: 'string', title: '邮件标题/补偿事由' },
          detail: { type: 'string', title: '邮件正文/补偿原因' },
          receiverRange: {
            type: 'string',
            title: '发放范围',
            enum: ['all', 'server', 'players'],
            'x-enum-options': [
              { value: 'all', label: { 'zh-CN': '全服', 'en-US': 'All' } },
              { value: 'server', label: { 'zh-CN': '指定区服', 'en-US': 'Server' } },
              { value: 'players', label: { 'zh-CN': '指定玩家', 'en-US': 'Players' } },
            ],
          },
          // Matches the mail_task.create contract (integer); publish selector validation requires
          // the form field type to be assignable to the function parameter (found in GUX-017 testing).
          perAmount: { type: 'integer', title: '补偿每人数量（金，邮件留空）' },
        },
        required: ['type', 'title'],
      },
      layout: 'vertical',
    },
    updateForm: {
      jsonSchema: {
        type: 'object',
        properties: {
          title: { type: 'string', title: '邮件标题/补偿事由' },
          detail: { type: 'string', title: '邮件正文/补偿原因' },
        },
        required: ['title'],
      },
      layout: 'vertical',
    },
  },
  bindings: [
    {
      id: 'list',
      functionId: 'mail_task.list',
      usage: 'query',
      selectors: {
        // Query-bar conditions and paging inputs pass through to mail_task.list; an empty mapping would reduce the
        // query bar to decoration (found in GUX-017 testing: after clicking query the list always returned the full set).
        input: {
          assignments: [
            { target: '/current', source: { kind: 'form', path: '/current' } },
            { target: '/pageSize', source: { kind: 'form', path: '/pageSize' } },
            { target: '/type', source: { kind: 'form', path: '/type' } },
            { target: '/status', source: { kind: 'form', path: '/status' } },
          ],
        },
        output: [
          { stateKey: 'items', source: '/items', shape: 'collection' },
          { stateKey: 'total', source: '/total', shape: 'scalar' },
        ],
      },
      execution: { mode: 'sync' },
    },
    {
      id: 'detail',
      functionId: 'mail_task.get',
      usage: 'detail',
      selectors: {
        input: { assignments: [{ target: '/id', source: { kind: 'row', path: '/id' } }] },
        output: [{ stateKey: 'detail', source: '', shape: 'object' }],
      },
      execution: { mode: 'sync' },
    },
    {
      id: 'create',
      functionId: 'mail_task.create',
      usage: 'action',
      // Publish validation requires every binding to declare selectors.input (found in GUX-017 testing);
      // form-side fields follow resource.createForm (contract fields such as targetPlayerIds
      // stay out of the form and are filled in by the server), same mapping shape as playerManage.create.
      selectors: {
        input: {
          assignments: [
            { target: '/type', source: { kind: 'form', path: '/type' } },
            { target: '/title', source: { kind: 'form', path: '/title' } },
            { target: '/detail', source: { kind: 'form', path: '/detail' } },
            { target: '/receiverRange', source: { kind: 'form', path: '/receiverRange' } },
            { target: '/perAmount', source: { kind: 'form', path: '/perAmount' } },
          ],
        },
        output: [{ stateKey: 'result', source: '', shape: 'object' }],
      },
      execution: { mode: 'sync' },
    },
    {
      id: 'update',
      functionId: 'mail_task.update',
      usage: 'action',
      selectors: {
        input: {
          assignments: [
            { target: '/id', source: { kind: 'row', path: '/id' } },
            { target: '/title', source: { kind: 'form', path: '/title' } },
            { target: '/detail', source: { kind: 'form', path: '/detail' } },
          ],
        },
        output: [{ stateKey: 'result', source: '', shape: 'object' }],
      },
      execution: { mode: 'sync' },
    },
    {
      id: 'action.retryFailed',
      functionId: 'mail_task.retry_failed',
      usage: 'action',
      selectors: {
        input: {
          assignments: [{ target: '/id', source: { kind: 'row', path: '/id' } }],
        },
        output: [{ stateKey: 'result', source: '', shape: 'object' }],
      },
      execution: { mode: 'sync', requireConfirm: true },
    },
    {
      id: 'action.cancelTask',
      functionId: 'mail_task.cancel',
      usage: 'action',
      selectors: {
        input: {
          assignments: [{ target: '/id', source: { kind: 'row', path: '/id' } }],
        },
        output: [{ stateKey: 'result', source: '', shape: 'object' }],
      },
      execution: { mode: 'sync', requireConfirm: true },
    },
  ],
};

/**
 * Creates the mail and compensation demo executor: in-memory implementation of
 * list/detail/create/update plus failed retry and withdraw. Compensation creation enters the pending-approval
 * state with an approval ID; mail goes straight to sent.
 */
export function createMailCompensationDemoExecute(
  store: GameOpsDemoStore = gameOpsDemoRuntimeStore,
): PageExecuteFn {
  let seq = store.tasks.length + 1;
  const nextId = () => `task-demo-${++seq}`;
  const nextRequestId = createRequestIdFactory();

  return async (bindingId, context): Promise<PageExecutionResult> => {
    let tasks = store.tasks;
    const form = asRecord(context.form);
    const row = asRecord(context.row);

    try {
      switch (bindingId) {
        case 'list': {
          const current = Number(form.current) || 1;
          const pageSize = Number(form.pageSize) || 10;
          let filtered = tasks;
          if (form.id) {
            filtered = filtered.filter((task) => task.id === String(form.id));
          }
          if (form.type) {
            filtered = filtered.filter((task) => task.type === form.type);
          }
          if (form.status) {
            filtered = filtered.filter((task) => task.status === form.status);
          }
          const start = (current - 1) * pageSize;
          return {
            kind: 'sync',
            requestId: nextRequestId(),
            data: { items: filtered.slice(start, start + pageSize), total: filtered.length },
          };
        }
        case 'detail': {
          const task = tasks.find((item) => item.id === String(row.id));
          return { kind: 'sync', requestId: nextRequestId(), data: task ?? null };
        }
        case 'create': {
          const type = String(form.type) === 'compensation' ? 'compensation' : 'mail';
          const perAmount = type === 'compensation' ? Number(form.perAmount) || 0 : null;
          const id = nextId();
          const approvalId = type === 'compensation' ? `approval-${id}` : null;
          const receiverRange =
            form.receiverRange === 'server' || form.receiverRange === 'players'
              ? form.receiverRange
              : 'all';
          // D2 batch compensation: with the players range and a targetPlayerIds array, the target snapshot
          // and compensation total are computed from the unique player count; otherwise fall back to the
          // single targetPlayerId (single-player path compatibility).
          // Review finding: players range without any target identifier (both array and single value empty)
          // is fail-closed and creation is refused -- do not persist a distorted snapshot that
          // "declares 1 target but has no target identifier" (targetCount=1 with targetPlayerIds=[]); the form
          // required gate only partially mitigates this, so this is the last line of defense.
          const rawTargetIds = Array.isArray(form.targetPlayerIds)
            ? (form.targetPlayerIds as unknown[]).map(String)
            : [];
          // Snapshot contract: only the players range persists the target array (empty array = non-player scope) --
          // leftover IDs after switching from players back to all/server are not written to non-player tasks; the legacy
          // single targetPlayerId is backfilled into the array so "players scope always has a non-empty target snapshot".
          const targetPlayerIds =
            receiverRange === 'players'
              ? [
                  ...new Set(
                    rawTargetIds.length > 0
                      ? rawTargetIds
                      : form.targetPlayerId
                        ? [String(form.targetPlayerId)]
                        : [],
                  ),
                ]
              : [];
          if (
            type === 'compensation' &&
            receiverRange === 'players' &&
            targetPlayerIds.length === 0
          ) {
            throw new Error('指定玩家补偿必须选择至少一名玩家');
          }
          let targetCount = type === 'mail' ? 26 : 1;
          if (
            type === 'compensation' &&
            receiverRange === 'players' &&
            targetPlayerIds.length > 0
          ) {
            targetCount = targetPlayerIds.length;
          }
          tasks = [
            {
              id,
              type,
              title: String(form.title ?? '未命名任务'),
              detail: String(form.detail ?? ''),
              receiverRange,
              targetServerId:
                receiverRange === 'server' ? String(form.targetServerId ?? 's1') : null,
              targetPlayerId:
                receiverRange === 'players' && form.targetPlayerId
                  ? String(form.targetPlayerId)
                  : null,
              targetPlayerIds,
              targetOrderNo: form.targetOrderNo ? String(form.targetOrderNo) : null,
              targetCount,
              perAmount,
              totalAmount: perAmount === null ? null : perAmount * targetCount,
              currency: type === 'compensation' ? '金' : null,
              status: type === 'compensation' ? 'pending_approval' : 'sent',
              sentCount: type === 'mail' ? targetCount : 0,
              failedCount: 0,
              operator: 'admin',
              approvalId,
              createdAt: new Date().toISOString(),
            },
            ...tasks,
          ];
          if (approvalId) {
            store.pushOpRecord({
              operator: 'admin',
              action: 'compensation.grant',
              target: tasks[0].id,
              result: 'pending_approval',
              approvalId,
            });
          }
          return {
            kind: 'sync',
            requestId: nextRequestId(),
            data: { id: tasks[0].id, approvalId },
          };
        }
        case 'update': {
          tasks = tasks.map((task) =>
            task.id === String(row.id)
              ? {
                  ...task,
                  title: String(form.title ?? task.title),
                  detail: String(form.detail ?? task.detail),
                }
              : task,
          );
          return { kind: 'sync', requestId: nextRequestId(), data: { success: true } };
        }
        case 'action.retryFailed': {
          const task = tasks.find((item) => item.id === String(row.id));
          if (!task) {
            throw new Error('task_not_found');
          }
          if (task.failedCount === 0) {
            throw new Error('no_failed_targets');
          }
          tasks = tasks.map((item) =>
            item.id === task.id
              ? {
                  ...item,
                  sentCount: item.sentCount + item.failedCount,
                  failedCount: 0,
                  status: 'sent',
                }
              : item,
          );
          store.pushOpRecord({
            operator: 'admin',
            action: 'mail_task.retry_failed',
            target: task.id,
            result: 'success',
          });
          return {
            kind: 'sync',
            requestId: nextRequestId(),
            data: { success: true, retried: task.failedCount },
          };
        }
        case 'action.cancelTask': {
          const task = tasks.find((item) => item.id === String(row.id));
          if (!task) {
            throw new Error('task_not_found');
          }
          if (task.status === 'sent' || task.status === 'completed') {
            throw new Error('task_already_finished');
          }
          tasks = tasks.map((item) =>
            item.id === task.id ? { ...item, status: 'cancelled' } : item,
          );
          store.pushOpRecord({
            operator: 'admin',
            action: 'mail_task.cancel',
            target: task.id,
            result: 'success',
          });
          return { kind: 'sync', requestId: nextRequestId(), data: { success: true } };
        }
        default:
          return { kind: 'sync', requestId: nextRequestId(), data: { success: true } };
      }
    } finally {
      store.tasks = tasks;
    }
  };
}

/**
 * Mail and compensation template page: task list + detail + create (mail sends immediately /
 * compensation goes to approval) + failed retry + withdraw.
 */
const MailCompensationTemplate: React.FC = () => {
  const intl = useIntl();
  const execute = useMemo(() => createMailCompensationDemoExecute(), []);
  const [listKey, setListKey] = useState(0);
  return (
    <PageContainer
      title={intl.formatMessage({
        id: 'component.pageRenderer.mailCompensation.pageTitle',
        defaultMessage: '邮件与补偿',
      })}
      subTitle={intl.formatMessage({
        id: 'component.pageRenderer.mailCompensation.pageSubtitle',
        defaultMessage: '业务模板 · 任务列表 / 目标快照 / 审批 / 失败重试',
      })}
    >
      {/* GUX-011: pass the create binding function into the receipt area; show a go-bind entry when the executor is unbound */}
      <CompensationWizard
        execute={execute}
        createFunctionId="mail_task.create"
        onCreate={() => setListKey((key) => key + 1)}
      />
      <PageRenderer key={listKey} pageSpec={mailCompensationPageSpec} onExecute={execute} />
    </PageContainer>
  );
};

export default MailCompensationTemplate;
