/**
 * activityConfig - the activity-config business template (default menu, operation class)
 *
 * Covers the business loop: activity list (type/timezone/start-end/status/current version) ->
 * details (version history) -> create activity (create, explicit timezone) -> publish new version /
 * go live / take offline (row actions) -> roll back a version (dangerous operation).
 *
 * A demo executor is built in (in-memory data); to wire a real environment, replace onExecute with
 * `executePageBinding`.
 *
 * @module components/PageRenderer/templates/activityConfig
 */

import React, { useMemo } from 'react';
import { useIntl } from '@umijs/max';
import { PageContainer } from '@ant-design/pro-components';
import PageRenderer from '@/components/PageRenderer';
import type { PageSpec, PageExecuteFn, PageExecutionResult } from '@/types/dashboard';
import { asRecord, createRequestIdFactory, type GameOpsDemoStore } from './gameOpsDemoData';
import { gameOpsDemoRuntimeStore } from './gameOpsDemoRuntime';

/** The activity-config page spec */
export const activityConfigPageSpec: PageSpec = {
  pageKey: 'template--activity-config',
  type: 'resource',
  resourceKey: 'activities',
  title: { 'zh-CN': '活动配置', 'en-US': 'Activity Config' },
  description: {
    'zh-CN': '活动列表、配置版本、发布与回滚（模板示例）',
    'en-US': 'Activity list, config versions, publish and rollback (template demo)',
  },
  category: {
    key: 'operation',
  },
  resource: {
    listView: {
      identityKey: 'id',
      columns: [
        {
          key: 'id',
          title: { 'zh-CN': '活动 ID', 'en-US': 'Activity ID' },
          dataType: 'string',
          width: 120,
          fixed: 'left',
          render: 'copy',
          // the activity.list contract supports only name/type/status filters (found in GUX-017 live testing),
          // identity columns stay out of the query bar, avoiding decorative conditions the backend would silently ignore.
        },
        {
          key: 'name',
          title: { 'zh-CN': '活动名称', 'en-US': 'Name' },
          dataType: 'string',
          filterable: true,
        },
        {
          key: 'type',
          title: { 'zh-CN': '类型', 'en-US': 'Type' },
          dataType: 'enum',
          width: 120,
          filterable: true,
          render: 'tag',
          enum: [
            {
              value: 'login_gift',
              label: { 'zh-CN': '登录礼', 'en-US': 'Login Gift' },
              color: 'blue',
            },
            {
              value: 'rank_reward',
              label: { 'zh-CN': '排行奖励', 'en-US': 'Rank Reward' },
              color: 'purple',
            },
            {
              value: 'shop_discount',
              label: { 'zh-CN': '商店折扣', 'en-US': 'Shop Discount' },
              color: 'cyan',
            },
            {
              value: 'holiday_event',
              label: { 'zh-CN': '节日活动', 'en-US': 'Holiday Event' },
              color: 'magenta',
            },
          ],
        },
        {
          key: 'timezone',
          title: { 'zh-CN': '活动时区', 'en-US': 'Timezone' },
          dataType: 'enum',
          width: 170,
          enum: [
            {
              value: 'Asia/Shanghai',
              label: { 'zh-CN': 'Asia/Shanghai', 'en-US': 'Asia/Shanghai' },
            },
            { value: 'UTC', label: { 'zh-CN': 'UTC', 'en-US': 'UTC' } },
            {
              value: 'America/Los_Angeles',
              label: { 'zh-CN': 'America/Los_Angeles', 'en-US': 'America/Los_Angeles' },
            },
          ],
        },
        {
          key: 'startAt',
          title: { 'zh-CN': '开始时间', 'en-US': 'Start At' },
          dataType: 'datetime',
          width: 180,
          sortable: true,
        },
        {
          key: 'endAt',
          title: { 'zh-CN': '结束时间', 'en-US': 'End At' },
          dataType: 'datetime',
          width: 180,
          sortable: true,
        },
        {
          key: 'status',
          title: { 'zh-CN': '状态', 'en-US': 'Status' },
          dataType: 'enum',
          width: 110,
          filterable: true,
          render: 'tag',
          enum: [
            { value: 'draft', label: { 'zh-CN': '草稿', 'en-US': 'Draft' }, color: 'default' },
            {
              value: 'configured',
              label: { 'zh-CN': '已配置', 'en-US': 'Configured' },
              color: 'geekblue',
            },
            {
              value: 'published',
              label: { 'zh-CN': '已发布', 'en-US': 'Published' },
              color: 'blue',
            },
            { value: 'active', label: { 'zh-CN': '进行中', 'en-US': 'Active' }, color: 'green' },
            { value: 'ended', label: { 'zh-CN': '已结束', 'en-US': 'Ended' }, color: 'default' },
            {
              value: 'rolled_back',
              label: { 'zh-CN': '已回滚', 'en-US': 'Rolled Back' },
              color: 'volcano',
            },
          ],
        },
        {
          key: 'currentVersion',
          title: { 'zh-CN': '当前版本', 'en-US': 'Version' },
          dataType: 'number',
          width: 100,
          sortable: true,
          unit: { 'zh-CN': '版', 'en-US': 'versions' },
        },
      ],
      // the query bar's available conditions must match the activity.list input contract (name contains / type / status
      // exact), while also serving as the form source list for list-binding selectors validation (listQuerySchema).
      filters: [
        { key: 'name', title: { 'zh-CN': '活动名称', 'en-US': 'Name' }, type: 'text' },
        {
          key: 'type',
          title: { 'zh-CN': '类型', 'en-US': 'Type' },
          type: 'select',
          options: [
            { value: 'login_gift', label: { 'zh-CN': '登录礼', 'en-US': 'Login Gift' } },
            { value: 'rank_reward', label: { 'zh-CN': '排行奖励', 'en-US': 'Rank Reward' } },
            { value: 'shop_discount', label: { 'zh-CN': '商店折扣', 'en-US': 'Shop Discount' } },
            { value: 'holiday_event', label: { 'zh-CN': '节日活动', 'en-US': 'Holiday Event' } },
          ],
        },
        {
          key: 'status',
          title: { 'zh-CN': '状态', 'en-US': 'Status' },
          type: 'select',
          options: [
            { value: 'draft', label: { 'zh-CN': '草稿', 'en-US': 'Draft' } },
            { value: 'configured', label: { 'zh-CN': '已配置', 'en-US': 'Configured' } },
            { value: 'published', label: { 'zh-CN': '已发布', 'en-US': 'Published' } },
            { value: 'active', label: { 'zh-CN': '进行中', 'en-US': 'Active' } },
            { value: 'ended', label: { 'zh-CN': '已结束', 'en-US': 'Ended' } },
            { value: 'rolled_back', label: { 'zh-CN': '已回滚', 'en-US': 'Rolled Back' } },
          ],
        },
      ],
      pagination: { enabled: true, defaultSize: 10, pageSizes: [10, 20] },
      rowActions: [
        {
          key: 'publish',
          title: { 'zh-CN': '发布新版本', 'en-US': 'Publish Version' },
          type: 'primary',
          form: {
            jsonSchema: {
              type: 'object',
              properties: {
                note: { type: 'string', title: '版本说明' },
              },
              required: ['note'],
            },
            layout: 'vertical',
          },
          bindingId: 'action.publish',
        },
        {
          key: 'activate',
          title: { 'zh-CN': '上线', 'en-US': 'Activate' },
          confirm: true,
          confirmTitle: { 'zh-CN': '上线活动', 'en-US': 'Activate Activity' },
          confirmDescription: {
            'zh-CN': '上线后活动配置对玩家生效，确认上线？',
            'en-US': 'The published config will take effect for players. Activate?',
          },
          bindingId: 'action.activate',
        },
        {
          key: 'end',
          title: { 'zh-CN': '下线', 'en-US': 'End' },
          confirm: true,
          confirmTitle: { 'zh-CN': '下线活动', 'en-US': 'End Activity' },
          confirmDescription: {
            'zh-CN': '下线后活动立即对玩家不可见，确认下线？',
            'en-US': 'The activity will be hidden from players immediately. End it?',
          },
          bindingId: 'action.end',
        },
        {
          key: 'rollback',
          title: { 'zh-CN': '回滚版本', 'en-US': 'Rollback' },
          type: 'danger',
          form: {
            jsonSchema: {
              type: 'object',
              properties: {
                targetVersion: { type: 'number', title: '回滚目标版本号' },
              },
              required: ['targetVersion'],
            },
            layout: 'vertical',
          },
          bindingId: 'action.rollback',
        },
      ],
    },
    detailView: {
      layout: 'horizontal',
      fields: [
        { key: 'id', title: { 'zh-CN': '活动 ID', 'en-US': 'Activity ID' }, dataType: 'string' },
        { key: 'name', title: { 'zh-CN': '活动名称', 'en-US': 'Name' }, dataType: 'string' },
        { key: 'type', title: { 'zh-CN': '类型', 'en-US': 'Type' }, dataType: 'string' },
        {
          key: 'timezone',
          title: { 'zh-CN': '活动时区', 'en-US': 'Timezone' },
          dataType: 'string',
        },
        {
          key: 'startAt',
          title: { 'zh-CN': '开始时间', 'en-US': 'Start At' },
          dataType: 'datetime',
        },
        { key: 'endAt', title: { 'zh-CN': '结束时间', 'en-US': 'End At' }, dataType: 'datetime' },
        { key: 'status', title: { 'zh-CN': '状态', 'en-US': 'Status' }, dataType: 'string' },
        {
          key: 'versionHistory',
          title: { 'zh-CN': '版本历史', 'en-US': 'Version History' },
          dataType: 'string',
        },
        {
          key: 'currentVersion',
          title: { 'zh-CN': '当前版本', 'en-US': 'Version' },
          dataType: 'number',
        },
      ],
    },
    createForm: {
      jsonSchema: {
        type: 'object',
        properties: {
          name: { type: 'string', title: '活动名称' },
          type: {
            type: 'string',
            title: '活动类型',
            enum: ['login_gift', 'rank_reward', 'shop_discount', 'holiday_event'],
            // the form's dropdown labels go through the platform contract x-enum-options (found in GUX-017 live testing)
            'x-enum-options': [
              { value: 'login_gift', label: { 'zh-CN': '登录礼', 'en-US': 'Login Gift' } },
              { value: 'rank_reward', label: { 'zh-CN': '排行奖励', 'en-US': 'Rank Reward' } },
              { value: 'shop_discount', label: { 'zh-CN': '商店折扣', 'en-US': 'Shop Discount' } },
              { value: 'holiday_event', label: { 'zh-CN': '节日活动', 'en-US': 'Holiday Event' } },
            ],
          },
          timezone: {
            type: 'string',
            title: '活动时区',
            enum: ['Asia/Shanghai', 'UTC', 'America/Los_Angeles'],
            'x-enum-options': [
              {
                value: 'Asia/Shanghai',
                label: { 'zh-CN': 'Asia/Shanghai', 'en-US': 'Asia/Shanghai' },
              },
              { value: 'UTC', label: { 'zh-CN': 'UTC', 'en-US': 'UTC' } },
              {
                value: 'America/Los_Angeles',
                label: { 'zh-CN': 'America/Los_Angeles', 'en-US': 'America/Los_Angeles' },
              },
            ],
          },
          // startAt/endAt stay out of the create form: the activity.create contract
          // (the drift-locked base surface) only accepts name/type/timezone, and the
          // server defaults both times to the creation instant — unmapped form fields
          // would be silently ignored (the GUX-017 anti-pattern).
        },
        required: ['name', 'type', 'timezone'],
      },
      layout: 'vertical',
    },
  },
  bindings: [
    {
      id: 'list',
      functionId: 'activity.list',
      usage: 'query',
      selectors: {
        // the query-bar conditions and pagination inputs pass through to activity.list; an empty mapping turns the query bar
        // into decoration (found in GUX-017 live testing: after clicking query the list always came back full).
        input: {
          assignments: [
            { target: '/current', source: { kind: 'form', path: '/current' } },
            { target: '/pageSize', source: { kind: 'form', path: '/pageSize' } },
            { target: '/name', source: { kind: 'form', path: '/name' } },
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
      functionId: 'activity.get',
      usage: 'detail',
      selectors: {
        input: { assignments: [{ target: '/id', source: { kind: 'row', path: '/id' } }] },
        output: [{ stateKey: 'detail', source: '', shape: 'object' }],
      },
      execution: { mode: 'sync' },
    },
    {
      id: 'create',
      functionId: 'activity.create',
      usage: 'action',
      // Publish validation requires every binding to declare selectors.input (found in GUX-017 testing);
      // form-side fields follow resource.createForm, same mapping shape as mailCompensation.create.
      selectors: {
        input: {
          assignments: [
            { target: '/name', source: { kind: 'form', path: '/name' } },
            { target: '/type', source: { kind: 'form', path: '/type' } },
            { target: '/timezone', source: { kind: 'form', path: '/timezone' } },
          ],
        },
        output: [{ stateKey: 'result', source: '', shape: 'object' }],
      },
      execution: { mode: 'sync' },
    },
    {
      id: 'action.publish',
      functionId: 'activity.publish_version',
      usage: 'action',
      selectors: {
        input: {
          assignments: [
            { target: '/id', source: { kind: 'row', path: '/id' } },
            { target: '/note', source: { kind: 'form', path: '/note' } },
          ],
        },
        output: [{ stateKey: 'result', source: '', shape: 'object' }],
      },
      execution: { mode: 'sync', requireConfirm: false },
    },
    {
      id: 'action.activate',
      functionId: 'activity.activate',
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
      id: 'action.end',
      functionId: 'activity.end',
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
      id: 'action.rollback',
      functionId: 'activity.rollback',
      usage: 'action',
      selectors: {
        input: {
          assignments: [
            { target: '/id', source: { kind: 'row', path: '/id' } },
            { target: '/targetVersion', source: { kind: 'form', path: '/targetVersion' } },
          ],
        },
        output: [{ stateKey: 'result', source: '', shape: 'object' }],
      },
      execution: { mode: 'sync', requireConfirm: true },
    },
  ],
};

/**
 * Creates the activity-config demo executor: an in-memory implementation of list/detail (with a
 * version-history summary)/create plus publish new version, go live, take offline, and roll back.
 * State-machine pre-validation: going live requires published, taking offline requires running,
 * and rolling back requires the target version to exist.
 */
export function createActivityConfigDemoExecute(
  store: GameOpsDemoStore = gameOpsDemoRuntimeStore,
): PageExecuteFn {
  let seq = store.activities.length + 1;
  const nextRequestId = createRequestIdFactory();

  const nextId = () => `act-demo-${++seq}`;

  return async (bindingId, context): Promise<PageExecutionResult> => {
    let activities = store.activities;
    const form = asRecord(context.form);
    const row = asRecord(context.row);

    try {
      switch (bindingId) {
        case 'list': {
          const current = Number(form.current) || 1;
          const pageSize = Number(form.pageSize) || 10;
          let filtered = activities;
          if (form.id) {
            filtered = filtered.filter((activity) => activity.id === String(form.id));
          }
          if (form.name) {
            filtered = filtered.filter((activity) => activity.name.includes(String(form.name)));
          }
          if (form.status) {
            filtered = filtered.filter((activity) => activity.status === form.status);
          }
          if (form.type) {
            filtered = filtered.filter((activity) => activity.type === form.type);
          }
          const start = (current - 1) * pageSize;
          return {
            kind: 'sync',
            requestId: nextRequestId(),
            data: { items: filtered.slice(start, start + pageSize), total: filtered.length },
          };
        }
        case 'detail': {
          const activity = activities.find((item) => item.id === String(row.id));
          if (!activity) {
            return { kind: 'sync', requestId: nextRequestId(), data: null };
          }
          return {
            kind: 'sync',
            requestId: nextRequestId(),
            data: {
              ...activity,
              versionHistory: activity.versions
                .slice()
                .reverse()
                .map((version) => `v${version.version} ${version.note} · ${version.operator}`)
                .join('；'),
            },
          };
        }
        case 'create': {
          const name = String(form.name ?? '').trim();
          if (!name) {
            throw new Error('name_required');
          }
          const type = String(form.type ?? 'login_gift');
          const timezone = String(form.timezone ?? 'Asia/Shanghai');
          const activity = {
            id: nextId(),
            name,
            type: (['login_gift', 'rank_reward', 'shop_discount', 'holiday_event'].includes(type)
              ? type
              : 'login_gift') as 'login_gift',
            timezone: timezone as 'Asia/Shanghai' | 'UTC' | 'America/Los_Angeles',
            // the real handler defaults start/end to the creation instant when the
            // (contract-locked) input omits them — the demo executor mirrors that.
            startAt: String(form.startAt ?? '') || new Date().toISOString(),
            endAt: String(form.endAt ?? '') || new Date().toISOString(),
            status: 'configured' as const,
            currentVersion: 0,
            versions: [],
          };
          activities = [activity, ...activities];
          store.pushOpRecord({
            operator: 'admin',
            action: 'activity.create',
            target: activity.id,
            result: 'success',
          });
          return { kind: 'sync', requestId: nextRequestId(), data: { id: activity.id } };
        }
        case 'action.publish': {
          const activity = activities.find((item) => item.id === String(row.id));
          if (!activity) {
            throw new Error('activity_not_found');
          }
          const version = activity.currentVersion + 1;
          activities = activities.map((item) =>
            item.id === activity.id
              ? {
                  ...item,
                  status: 'published',
                  currentVersion: version,
                  versions: [
                    ...item.versions,
                    {
                      version,
                      note: String(form.note ?? ''),
                      publishedAt: new Date().toISOString(),
                      operator: 'admin',
                    },
                  ],
                }
              : item,
          );
          store.pushOpRecord({
            operator: 'admin',
            action: 'activity.publish',
            target: activity.id,
            result: 'success',
          });
          return { kind: 'sync', requestId: nextRequestId(), data: { version } };
        }
        case 'action.activate': {
          const activity = activities.find((item) => item.id === String(row.id));
          if (!activity) {
            throw new Error('activity_not_found');
          }
          if (activity.status !== 'published' && activity.status !== 'rolled_back') {
            throw new Error('activate_requires_published');
          }
          activities = activities.map((item) =>
            item.id === activity.id ? { ...item, status: 'active' } : item,
          );
          store.pushOpRecord({
            operator: 'admin',
            action: 'activity.activate',
            target: activity.id,
            result: 'success',
          });
          return { kind: 'sync', requestId: nextRequestId(), data: { success: true } };
        }
        case 'action.end': {
          const activity = activities.find((item) => item.id === String(row.id));
          if (!activity) {
            throw new Error('activity_not_found');
          }
          if (activity.status !== 'active' && activity.status !== 'published') {
            throw new Error('end_requires_active');
          }
          activities = activities.map((item) =>
            item.id === activity.id ? { ...item, status: 'ended' } : item,
          );
          store.pushOpRecord({
            operator: 'admin',
            action: 'activity.end',
            target: activity.id,
            result: 'success',
          });
          return { kind: 'sync', requestId: nextRequestId(), data: { success: true } };
        }
        case 'action.rollback': {
          const activity = activities.find((item) => item.id === String(row.id));
          if (!activity) {
            throw new Error('activity_not_found');
          }
          const targetVersion = Number(form.targetVersion) || 0;
          const exists = activity.versions.some((version) => version.version === targetVersion);
          if (!exists) {
            throw new Error('target_version_not_found');
          }
          activities = activities.map((item) =>
            item.id === activity.id
              ? { ...item, status: 'rolled_back', currentVersion: targetVersion }
              : item,
          );
          store.pushOpRecord({
            operator: 'admin',
            action: 'activity.rollback',
            target: activity.id,
            result: 'success',
          });
          return {
            kind: 'sync',
            requestId: nextRequestId(),
            data: { success: true, version: targetVersion },
          };
        }
        default:
          return { kind: 'sync', requestId: nextRequestId(), data: { success: true } };
      }
    } finally {
      store.activities = activities;
    }
  };
}

/**
 * The activity-config template page: activity list + version-history details + publish/go-live/take-offline/rollback.
 */
const ActivityConfigTemplate: React.FC = () => {
  const intl = useIntl();
  const execute = useMemo(() => createActivityConfigDemoExecute(), []);
  return (
    <PageContainer
      title={intl.formatMessage({
        id: 'component.pageRenderer.activityConfig.pageTitle',
        defaultMessage: '活动配置',
      })}
      subTitle={intl.formatMessage({
        id: 'component.pageRenderer.activityConfig.pageSubtitle',
        defaultMessage: '业务模板 · 活动列表 / 配置版本 / 发布 / 回滚',
      })}
    >
      <PageRenderer pageSpec={activityConfigPageSpec} onExecute={execute} />
    </PageContainer>
  );
};

export default ActivityConfigTemplate;
