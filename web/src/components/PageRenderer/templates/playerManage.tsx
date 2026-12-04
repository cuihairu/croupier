/**
 * PlayerManageTemplate - Player management CRUD template page
 *
 * Covers the full resource page shape: list (filter/sort/pagination/column settings), detail drawer,
 * create/edit/delete, row actions (ban/recharge/mail) and batch actions (batch ban/unban).
 *
 * Ships a built-in demo executor (in-memory data) so styles can be rendered and tuned directly; in a real
 * environment replace onExecute with `executePageBinding`.
 *
 * @module components/PageRenderer/templates/playerManage
 */

import React, { useMemo } from 'react';
import { useIntl } from '@umijs/max';
import { PageContainer } from '@ant-design/pro-components';
import PageRenderer from '@/components/PageRenderer';
import { type GameOpsDemoStore, type GameOpsPlayer } from './gameOpsDemoData';
import { gameOpsDemoRuntimeStore } from './gameOpsDemoRuntime';
import type {
  PageSpec,
  PageExecuteFn,
  PageExecutionResult,
  FormValues,
  JSONValue,
} from '@/types/dashboard';

// ---------------------------------------------------------------------------
// PageSpec
// ---------------------------------------------------------------------------

/** Player management resource page spec */
export const playerManagePageSpec: PageSpec = {
  pageKey: 'template--player-manage',
  type: 'resource',
  resourceKey: 'players',
  title: { 'zh-CN': '玩家管理', 'en-US': 'Player Management' },
  description: {
    'zh-CN': '玩家列表、详情、封禁、充值与邮件触达',
    'en-US': 'Player list, detail, ban, recharge and mail',
  },
  category: {
    key: 'players',
  },
  resource: {
    listView: {
      identityKey: 'id',
      columns: [
        {
          key: 'id',
          title: { 'zh-CN': '玩家 ID', 'en-US': 'Player ID' },
          dataType: 'string',
          width: 120,
          fixed: 'left',
          render: 'copy',
          // The player.list contract only supports nickname/status filtering (found in GUX-017 testing),
          // so the ID column stays out of the query bar to avoid a decorative condition
          // that is editable but silently ignored by the backend.
        },
        {
          key: 'nickname',
          title: { 'zh-CN': '昵称', 'en-US': 'Nickname' },
          dataType: 'string',
          filterable: true,
        },
        {
          key: 'level',
          title: { 'zh-CN': '等级', 'en-US': 'Level' },
          dataType: 'number',
          width: 90,
          sortable: true,
        },
        {
          key: 'vip',
          title: { 'zh-CN': 'VIP', 'en-US': 'VIP' },
          dataType: 'number',
          width: 80,
        },
        {
          key: 'status',
          title: { 'zh-CN': '状态', 'en-US': 'Status' },
          dataType: 'enum',
          width: 100,
          filterable: true,
          render: 'tag',
          enum: [
            { value: 'active', label: { 'zh-CN': '正常', 'en-US': 'Active' }, color: 'green' },
            { value: 'banned', label: { 'zh-CN': '已封禁', 'en-US': 'Banned' }, color: 'red' },
          ],
        },
        {
          key: 'balanceGold',
          title: { 'zh-CN': '金币余额', 'en-US': 'Gold Balance' },
          dataType: 'number',
          width: 110,
          unit: { 'zh-CN': '金', 'en-US': 'gold' },
        },
        {
          key: 'lastLoginAt',
          title: { 'zh-CN': '最近登录', 'en-US': 'Last Login' },
          dataType: 'datetime',
          width: 180,
        },
      ],
      // Query-bar conditions must match the player.list input contract (nickname contains / exact status),
      // and also double as the form source list validated against list binding selectors (listQuerySchema).
      filters: [
        { key: 'nickname', title: { 'zh-CN': '昵称', 'en-US': 'Nickname' }, type: 'text' },
        {
          key: 'status',
          title: { 'zh-CN': '状态', 'en-US': 'Status' },
          type: 'select',
          options: [
            { value: 'active', label: { 'zh-CN': '正常', 'en-US': 'Active' } },
            { value: 'banned', label: { 'zh-CN': '已封禁', 'en-US': 'Banned' } },
          ],
        },
      ],
      pagination: { enabled: true, defaultSize: 10, pageSizes: [10, 20, 50] },
      rowActions: [
        {
          key: 'recharge',
          title: { 'zh-CN': '充值', 'en-US': 'Recharge' },
          // GUX-009 action hierarchy: inline row actions are always link style (primary emphasis is reserved for
          // toolbar-level one-off actions), avoiding a repeated primary button on every row squeezing the data columns.
          form: {
            jsonSchema: {
              type: 'object',
              properties: {
                amount: { type: 'number', title: '充值金额' },
                channel: {
                  type: 'string',
                  title: '支付渠道',
                  enum: ['official', 'ios', 'android'],
                  // Form select labels go through the platform contract x-enum-options (found in GUX-017 testing)
                  'x-enum-options': [
                    { value: 'official', label: { 'zh-CN': '官方', 'en-US': 'Official' } },
                    { value: 'ios', label: { 'zh-CN': 'iOS', 'en-US': 'iOS' } },
                    { value: 'android', label: { 'zh-CN': 'Android', 'en-US': 'Android' } },
                  ],
                },
              },
              required: ['amount'],
            },
            layout: 'vertical',
          },
          bindingId: 'action.recharge',
        },
        {
          key: 'mail',
          title: { 'zh-CN': '邮件', 'en-US': 'Mail' },
          form: {
            jsonSchema: {
              type: 'object',
              properties: {
                title: { type: 'string', title: '邮件标题' },
                content: { type: 'string', title: '邮件内容' },
              },
              required: ['title', 'content'],
            },
            layout: 'vertical',
          },
          bindingId: 'action.mail',
        },
        {
          key: 'edit',
          title: { 'zh-CN': '编辑', 'en-US': 'Edit' },
          type: 'link',
          bindingId: 'update',
        },
        {
          // D5 dangerous action placement: danger actions go last in the row actions, clearly separated from routine ones.
          key: 'ban',
          title: { 'zh-CN': '封禁', 'en-US': 'Ban' },
          type: 'danger',
          form: {
            jsonSchema: {
              type: 'object',
              properties: {
                reason: { type: 'string', title: '封禁原因' },
                duration: { type: 'number', title: '封禁时长（小时）' },
              },
              required: ['reason'],
            },
            layout: 'vertical',
          },
          bindingId: 'action.ban',
        },
      ],
      batchActions: [
        {
          key: 'batchUnban',
          title: { 'zh-CN': '批量解封', 'en-US': 'Batch Unban' },
          confirm: true,
          confirmTitle: { 'zh-CN': '批量解封', 'en-US': 'Batch Unban' },
          confirmDescription: {
            'zh-CN': '确认解封选中的玩家？',
            'en-US': 'Unban the selected players?',
          },
          bindingId: 'action.batchUnban',
        },
        {
          // Batch recharge: a warning-level resource action like the single recharge, placed after the recovery
          // actions and before the dangerous ban; D5 dangerous action placement only forces danger actions last.
          key: 'action.batchRecharge',
          title: { 'zh-CN': '批量充值', 'en-US': 'Batch Recharge' },
          type: 'primary',
          confirm: true,
          confirmTitle: { 'zh-CN': '核对批量充值', 'en-US': 'Confirm Batch Recharge' },
          confirmDescription: {
            'zh-CN': '确认按每人数量为选中玩家充值？',
            'en-US': 'Recharge each selected player by this amount?',
          },
          form: {
            jsonSchema: {
              type: 'object',
              properties: {
                amount: { type: 'integer', title: '每人数量（金）', minimum: 0 },
              },
              required: ['amount'],
            },
            fields: [
              {
                key: 'amount',
                label: { 'zh-CN': '每人数量', 'en-US': 'Per-target amount' },
                role: 'amount',
                unit: { 'zh-CN': '金', 'en-US': 'gold' },
                perTarget: true,
              },
            ],
            layout: 'vertical',
          },
          bindingId: 'action.batchRecharge',
        },
        {
          // D5 dangerous action placement: danger batch actions go last, clearly separated from recovery/resource actions.
          key: 'batchBan',
          title: { 'zh-CN': '批量封禁', 'en-US': 'Batch Ban' },
          type: 'danger',
          confirm: true,
          confirmTitle: { 'zh-CN': '批量封禁', 'en-US': 'Batch Ban' },
          confirmDescription: {
            'zh-CN': '确认封禁选中的玩家？',
            'en-US': 'Ban the selected players?',
          },
          bindingId: 'action.batchBan',
        },
      ],
    },
    detailView: {
      layout: 'horizontal',
      fields: [
        { key: 'id', title: { 'zh-CN': '玩家 ID', 'en-US': 'Player ID' }, dataType: 'string' },
        { key: 'nickname', title: { 'zh-CN': '昵称', 'en-US': 'Nickname' }, dataType: 'string' },
        { key: 'level', title: { 'zh-CN': '等级', 'en-US': 'Level' }, dataType: 'number' },
        { key: 'vip', title: { 'zh-CN': 'VIP', 'en-US': 'VIP' }, dataType: 'number' },
        { key: 'status', title: { 'zh-CN': '状态', 'en-US': 'Status' }, dataType: 'string' },
        {
          key: 'balanceGold',
          title: { 'zh-CN': '金币余额（金）', 'en-US': 'Gold Balance (Gold)' },
          dataType: 'number',
        },
        {
          key: 'lastLoginAt',
          title: { 'zh-CN': '最近登录', 'en-US': 'Last Login' },
          dataType: 'datetime',
        },
        {
          key: 'createdAt',
          title: { 'zh-CN': '注册时间', 'en-US': 'Created At' },
          dataType: 'datetime',
        },
      ],
    },
    createForm: {
      jsonSchema: {
        type: 'object',
        properties: {
          nickname: { type: 'string', title: '昵称' },
          level: { type: 'integer', title: '等级' },
          vip: { type: 'integer', title: 'VIP 等级' },
        },
        required: ['nickname'],
      },
      layout: 'vertical',
    },
    updateForm: {
      jsonSchema: {
        type: 'object',
        properties: {
          nickname: { type: 'string', title: '昵称' },
          level: { type: 'integer', title: '等级' },
          vip: { type: 'integer', title: 'VIP 等级' },
        },
        required: ['nickname'],
      },
      layout: 'vertical',
    },
    deleteAction: {
      title: { 'zh-CN': '删除玩家', 'en-US': 'Delete Player' },
      description: {
        'zh-CN': '删除后不可恢复，确认删除该玩家？',
        'en-US': 'This cannot be undone. Delete this player?',
      },
      confirmText: { 'zh-CN': '确认删除', 'en-US': 'Delete' },
      cancelText: { 'zh-CN': '取消', 'en-US': 'Cancel' },
      bindingId: 'delete',
      risk: 'high',
    },
  },
  bindings: [
    {
      id: 'list',
      functionId: 'player.list',
      usage: 'query',
      selectors: {
        // Query-bar conditions and paging inputs pass through to player.list; an empty mapping would reduce the
        // query bar to decoration (found in GUX-017 testing: after clicking query the list always returned the full set).
        input: {
          assignments: [
            { target: '/current', source: { kind: 'form', path: '/current' } },
            { target: '/pageSize', source: { kind: 'form', path: '/pageSize' } },
            { target: '/nickname', source: { kind: 'form', path: '/nickname' } },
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
      functionId: 'player.get',
      usage: 'detail',
      selectors: {
        input: { assignments: [{ target: '/id', source: { kind: 'row', path: '/id' } }] },
        output: [{ stateKey: 'detail', source: '', shape: 'object' }],
      },
      execution: { mode: 'sync' },
    },
    {
      id: 'create',
      functionId: 'player.create',
      usage: 'action',
      selectors: {
        input: {
          assignments: [
            { target: '/nickname', source: { kind: 'form', path: '/nickname' } },
            { target: '/level', source: { kind: 'form', path: '/level' } },
            { target: '/vip', source: { kind: 'form', path: '/vip' } },
          ],
        },
        output: [{ stateKey: 'result', source: '', shape: 'object' }],
      },
      execution: { mode: 'sync' },
    },
    {
      id: 'update',
      functionId: 'player.update',
      usage: 'action',
      selectors: {
        input: {
          assignments: [
            { target: '/id', source: { kind: 'row', path: '/id' } },
            { target: '/nickname', source: { kind: 'form', path: '/nickname' } },
            { target: '/level', source: { kind: 'form', path: '/level' } },
            { target: '/vip', source: { kind: 'form', path: '/vip' } },
          ],
        },
        output: [{ stateKey: 'result', source: '', shape: 'object' }],
      },
      execution: { mode: 'sync' },
    },
    {
      id: 'delete',
      functionId: 'player.delete',
      usage: 'action',
      selectors: {
        input: {
          assignments: [{ target: '/id', source: { kind: 'row', path: '/id' } }],
        },
        output: [{ stateKey: 'result', source: '', shape: 'object' }],
      },
      execution: { mode: 'sync' },
    },
    {
      id: 'action.ban',
      functionId: 'player.ban',
      usage: 'action',
      selectors: {
        input: {
          assignments: [
            { target: '/playerId', source: { kind: 'row', path: '/id' } },
            { target: '/reason', source: { kind: 'form', path: '/reason' } },
            { target: '/duration', source: { kind: 'form', path: '/duration' } },
          ],
        },
        output: [{ stateKey: 'result', source: '', shape: 'object' }],
      },
      execution: { mode: 'sync' },
    },
    {
      id: 'action.recharge',
      functionId: 'player.recharge',
      usage: 'action',
      selectors: {
        input: {
          assignments: [
            { target: '/playerId', source: { kind: 'row', path: '/id' } },
            { target: '/amount', source: { kind: 'form', path: '/amount' } },
            { target: '/channel', source: { kind: 'form', path: '/channel' } },
          ],
        },
        output: [{ stateKey: 'result', source: '', shape: 'object' }],
      },
      execution: { mode: 'sync', requireConfirm: false },
    },
    {
      id: 'action.mail',
      functionId: 'player.mail',
      usage: 'action',
      selectors: {
        input: {
          assignments: [
            { target: '/playerId', source: { kind: 'row', path: '/id' } },
            { target: '/title', source: { kind: 'form', path: '/title' } },
            { target: '/content', source: { kind: 'form', path: '/content' } },
          ],
        },
        output: [{ stateKey: 'result', source: '', shape: 'object' }],
      },
      execution: { mode: 'sync' },
    },
    {
      id: 'action.batchBan',
      functionId: 'player.batchban',
      usage: 'action',
      selectors: {
        input: {
          assignments: [
            {
              target: '/playerIds',
              source: { kind: 'selection', path: '/id', transform: { type: 'pick' } },
            },
          ],
        },
        output: [{ stateKey: 'result', source: '', shape: 'object' }],
      },
      execution: { mode: 'sync', requireConfirm: true },
    },
    {
      id: 'action.batchUnban',
      functionId: 'player.batchunban',
      usage: 'action',
      selectors: {
        input: {
          assignments: [
            {
              target: '/playerIds',
              source: { kind: 'selection', path: '/id', transform: { type: 'pick' } },
            },
          ],
        },
        output: [{ stateKey: 'result', source: '', shape: 'object' }],
      },
      execution: { mode: 'sync', requireConfirm: true },
    },
    {
      id: 'action.batchRecharge',
      functionId: 'player.batchrecharge',
      usage: 'action',
      selectors: {
        input: {
          assignments: [
            {
              target: '/playerIds',
              source: { kind: 'selection', path: '/id', transform: { type: 'pick' } },
            },
            { target: '/amount', source: { kind: 'form', path: '/amount' } },
          ],
        },
        output: [{ stateKey: 'result', source: '', shape: 'object' }],
      },
      execution: { mode: 'sync', requireConfirm: true },
    },
  ],
};

// ---------------------------------------------------------------------------
// Demo executor (in-memory data, for template preview/interop only)
// ---------------------------------------------------------------------------

function asRecord(value: JSONValue | undefined): FormValues {
  return value && typeof value === 'object' && !Array.isArray(value) ? (value as FormValues) : {};
}

/**
 * Creates the player management demo executor: in-memory implementation of
 * list/detail/create/update/delete plus ban/recharge/mail/batch actions, with return
 * structures aligned to PageSpec selectors.
 */
export function createPlayerManageDemoExecute(
  store: GameOpsDemoStore = gameOpsDemoRuntimeStore,
): PageExecuteFn {
  let requestSeq = 0;
  const nextRequestId = () => `demo-${++requestSeq}`;

  // Projected selection rows are arrays of objects (after the selector projects /id each row is {id});
  // a direct map(String) would produce ['[object Object]'] and report success without matching
  // any player ID; resolve row identity the same way rowIdentity does, also accepting bare IDs from direct calls.
  const selectionIds = (selection: JSONValue): string[] => {
    if (!Array.isArray(selection)) return [];
    return selection.map((item) => {
      if (item && typeof item === 'object' && !Array.isArray(item)) {
        const record = item as FormValues;
        const identity = record.id ?? record.key;
        return identity === undefined || identity === null
          ? JSON.stringify(record)
          : String(identity);
      }
      return String(item);
    });
  };

  return async (bindingId, context): Promise<PageExecutionResult> => {
    let players: GameOpsPlayer[] = store.players;
    const form = asRecord(context.form);
    const row = asRecord(context.row);
    const selection = selectionIds(context.selection ?? []);

    try {
      switch (bindingId) {
        case 'list': {
          const current = Number(form.current) || 1;
          const pageSize = Number(form.pageSize) || 10;
          let filtered = players;
          if (form.id) {
            filtered = filtered.filter((player) => player.id === String(form.id));
          }
          if (form.nickname) {
            filtered = filtered.filter((player) => player.nickname.includes(String(form.nickname)));
          }
          if (form.status) {
            filtered = filtered.filter((player) => player.status === form.status);
          }
          const start = (current - 1) * pageSize;
          return {
            kind: 'sync',
            requestId: nextRequestId(),
            data: { items: filtered.slice(start, start + pageSize), total: filtered.length },
          };
        }
        case 'detail': {
          const player = players.find((item) => item.id === String(row.id));
          return { kind: 'sync', requestId: nextRequestId(), data: player ?? null };
        }
        case 'create': {
          const id = String(Math.max(...players.map((p) => Number(p.id)), 10000) + 1);
          players = [
            {
              id,
              nickname: String(form.nickname ?? `玩家${id}`),
              character: String(form.character ?? `角色${id}`),
              serverId: String(form.serverId ?? 's1'),
              level: Number(form.level) || 1,
              vip: Number(form.vip) || 0,
              status: 'active',
              balanceGold: 0,
              lastLoginAt: new Date().toISOString(),
              createdAt: new Date().toISOString(),
            },
            ...players,
          ];
          return { kind: 'sync', requestId: nextRequestId(), data: { id } };
        }
        case 'update': {
          players = players.map((player) =>
            player.id === String(row.id)
              ? {
                  ...player,
                  nickname: String(form.nickname ?? player.nickname),
                  level: Number(form.level ?? player.level),
                  vip: Number(form.vip ?? player.vip),
                }
              : player,
          );
          return { kind: 'sync', requestId: nextRequestId(), data: { success: true } };
        }
        case 'delete': {
          players = players.filter((player) => player.id !== String(row.id));
          return { kind: 'sync', requestId: nextRequestId(), data: { success: true } };
        }
        case 'action.ban': {
          players = players.map((player) =>
            player.id === String(row.id) ? { ...player, status: 'banned' } : player,
          );
          return { kind: 'sync', requestId: nextRequestId(), data: { success: true } };
        }
        case 'action.recharge': {
          const amount = Number(form.amount) || 0;
          players = players.map((player) =>
            player.id === String(row.id)
              ? { ...player, balanceGold: player.balanceGold + amount }
              : player,
          );
          return { kind: 'sync', requestId: nextRequestId(), data: { success: true, amount } };
        }
        case 'action.mail':
          return { kind: 'sync', requestId: nextRequestId(), data: { success: true } };
        case 'action.batchBan': {
          players = players.map((player) =>
            selection.includes(player.id) ? { ...player, status: 'banned' } : player,
          );
          return {
            kind: 'sync',
            requestId: nextRequestId(),
            data: { success: true, count: selection.length },
          };
        }
        case 'action.batchUnban': {
          players = players.map((player) =>
            selection.includes(player.id) ? { ...player, status: 'active' } : player,
          );
          return {
            kind: 'sync',
            requestId: nextRequestId(),
            data: { success: true, count: selection.length },
          };
        }
        case 'action.batchRecharge': {
          const amount = Number(form.amount);
          if (!Number.isInteger(amount) || amount < 0) {
            throw new Error('invalid_per_target_amount');
          }
          players = players.map((player) =>
            selection.includes(player.id)
              ? { ...player, balanceGold: player.balanceGold + amount }
              : player,
          );
          return {
            kind: 'sync',
            requestId: nextRequestId(),
            data: {
              success: true,
              amount,
              count: selection.length,
              total: amount * selection.length,
            },
          };
        }
        default:
          return { kind: 'sync', requestId: nextRequestId(), data: { success: true } };
      }
    } finally {
      store.players = players;
    }
  };
}

// ---------------------------------------------------------------------------
// Template page component
// ---------------------------------------------------------------------------

/**
 * Player management CRUD template page: a directly renderable full example,
 * list + detail + ban + recharge + mail + batch actions.
 */
const PlayerManageTemplate: React.FC = () => {
  const intl = useIntl();
  const execute = useMemo(() => createPlayerManageDemoExecute(), []);
  return (
    <PageContainer
      title={intl.formatMessage({
        id: 'component.pageRenderer.playerManage.pageTitle',
        defaultMessage: '玩家管理',
      })}
      subTitle={intl.formatMessage({
        id: 'component.pageRenderer.playerManage.pageSubtitle',
        defaultMessage: 'CRUD 模板 · 列表 / 详情 / 封禁 / 充值 / 邮件',
      })}
    >
      <PageRenderer pageSpec={playerManagePageSpec} onExecute={execute} />
    </PageContainer>
  );
};

export default PlayerManageTemplate;
