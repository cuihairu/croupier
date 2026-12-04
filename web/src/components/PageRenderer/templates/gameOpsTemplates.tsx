/**
 * gameOpsTemplates - Game ops business template registry (UI generation chain skeleton with
 * "business templates as the main entry")
 *
 * A single catalog maps the five default game business categories (player/mail/ban/payment/operation
 * from docs/design/default-game-menus.md) to their business template pages:
 * each entry carries a stable template key, default menu category key, bilingual copy, page component and
 * PageSpec constant. Console template routes (/console/templates/<key>) map one-to-one onto this registry;
 * the later template -> proposal -> publish -> default-menu mounting chain reuses the same
 * PageSpec constant instead of maintaining separate page copies.
 *
 * Boundaries (aligned with the todo L7 scope):
 * - Only for game ops business pages, not a general low-code platform;
 * - Template pages use the built-in demo executor for style and interaction tuning; production pages go
 *   through the PageSpec publish chain and executePageBinding;
 * - New business pages register here first, then get routes and menu mounting, avoiding scattered definitions.
 *
 * @module components/PageRenderer/templates/gameOpsTemplates
 */

import type { ComponentType } from 'react';
import type { PageSpec } from '@/types/dashboard';
import PlayerManageTemplate, { playerManagePageSpec } from './playerManage';
import MailCompensationTemplate, { mailCompensationPageSpec } from './mailCompensation';
import BanManagementTemplate, { banManagementPageSpec } from './banManagement';
import OrderReviewTemplate, { orderReviewPageSpec } from './orderReview';
import ActivityConfigTemplate, { activityConfigPageSpec } from './activityConfig';

/**
 * Template capability categories (UI generation chain C1: template selection organized into
 * player query / resource management / compensation / task monitoring). A template can belong to multiple
 * categories -- the mail and compensation template carries both compensation and
 * task monitoring (mail_task.* retry_failed / cancel is the task-monitoring face).
 */
export type GameOpsTemplateCategory =
  'player-query' | 'resource-management' | 'compensation' | 'task-monitoring';

/** Stable keys and bilingual copy for the four capability categories (template selection is grouped by these) */
export const gameOpsTemplateCategories: Array<{
  key: GameOpsTemplateCategory;
  label: { 'zh-CN': string; 'en-US': string };
}> = [
  { key: 'player-query', label: { 'zh-CN': '玩家查询', 'en-US': 'Player Query' } },
  {
    key: 'resource-management',
    label: { 'zh-CN': '资源管理', 'en-US': 'Resource Management' },
  },
  { key: 'compensation', label: { 'zh-CN': '补偿操作', 'en-US': 'Compensation' } },
  { key: 'task-monitoring', label: { 'zh-CN': '任务监控', 'en-US': 'Task Monitoring' } },
];

/** Role of a template function binding within the template (CRUD capability axis) */
export type GameOpsTemplateFunctionRole =
  'list' | 'get' | 'create' | 'update' | 'delete' | 'action';

/** Template function binding: game function contract id + role; the dependency declaration for the template -> proposal -> publish chain */
export interface GameOpsTemplateFunction {
  /** Game function contract id */
  id: string;
  /** Role of this function within the template */
  role: GameOpsTemplateFunctionRole;
}

/** CRUD capability axis (C1 acceptance scope: query -> detail -> create/edit/delete confirm -> success refresh) */
export const gameOpsTemplateCrudRoles: GameOpsTemplateFunctionRole[] = [
  'create',
  'update',
  'delete',
];

/** Game ops business template entry */
export interface GameOpsTemplateEntry {
  /** Template key, also the console route segment (/console/templates/<key>) */
  key: string;
  /** Stable key of the matching default menu category (configs/default-menus.json) */
  menuKey: string;
  /** Capability categories (at least one, ordered by gameOpsTemplateCategories) */
  categories: GameOpsTemplateCategory[];
  title: { 'zh-CN': string; 'en-US': string };
  description: { 'zh-CN': string; 'en-US': string };
  /** Game functions bound to the template (must map one-to-one onto pageSpec.bindings.functionId; drift is forbidden) */
  functions: GameOpsTemplateFunction[];
  /** CRUD coverage note: explains why the template omits some of the create/edit/delete roles */
  capabilitiesNote: { 'zh-CN': string; 'en-US': string };
  /** Template preview page component (built-in demo executor) */
  component: ComponentType;
  /** Template PageSpec constant (the publish chain consumes the same definition) */
  pageSpec: PageSpec;
}

/** The five default game business templates (order matches default menu order 10-50) */
export const gameOpsTemplates: GameOpsTemplateEntry[] = [
  {
    key: 'player-manage',
    menuKey: 'player',
    categories: ['player-query'],
    title: { 'zh-CN': '玩家工作台', 'en-US': 'Player Workbench' },
    description: {
      'zh-CN': '玩家列表、详情、封禁、充值与邮件触达',
      'en-US': 'Player list, detail, ban, recharge and mail',
    },
    functions: [
      { id: 'player.list', role: 'list' },
      { id: 'player.get', role: 'get' },
      { id: 'player.create', role: 'create' },
      { id: 'player.update', role: 'update' },
      { id: 'player.delete', role: 'delete' },
      { id: 'player.ban', role: 'action' },
      { id: 'player.batchban', role: 'action' },
      { id: 'player.batchunban', role: 'action' },
      { id: 'player.batchrecharge', role: 'action' },
      { id: 'player.mail', role: 'action' },
      { id: 'player.recharge', role: 'action' },
    ],
    capabilitiesNote: {
      'zh-CN': '新建/编辑/删除齐备；封禁与批量处置走独立 action 角色。',
      'en-US': 'Create/update/delete all covered; bans and batch handling use the action role.',
    },
    component: PlayerManageTemplate,
    pageSpec: playerManagePageSpec,
  },
  {
    key: 'mail-compensation',
    menuKey: 'mail',
    categories: ['compensation', 'task-monitoring'],
    title: { 'zh-CN': '邮件与补偿', 'en-US': 'Mail & Compensation' },
    description: {
      'zh-CN': '邮件任务、补偿任务、目标快照、审批与失败处理',
      'en-US': 'Mail tasks, compensation tasks, target snapshots, approvals and retries',
    },
    functions: [
      { id: 'mail_task.list', role: 'list' },
      { id: 'mail_task.get', role: 'get' },
      { id: 'mail_task.create', role: 'create' },
      { id: 'mail_task.update', role: 'update' },
      { id: 'mail_task.retry_failed', role: 'action' },
      { id: 'mail_task.cancel', role: 'action' },
    ],
    capabilitiesNote: {
      'zh-CN':
        '提供新建与编辑；任务终态不删除而是取消（action.cancel），故无 delete 角色。失败重试为 action 角色。',
      'en-US':
        'Create and update covered; tasks end via cancel (action) rather than delete, so there is no delete role. Retry is an action role.',
    },
    component: MailCompensationTemplate,
    pageSpec: mailCompensationPageSpec,
  },
  {
    key: 'ban-management',
    menuKey: 'ban',
    categories: ['resource-management'],
    title: { 'zh-CN': '封禁管理', 'en-US': 'Ban Management' },
    description: {
      'zh-CN': '封禁列表、封禁/解封申请与处置历史',
      'en-US': 'Ban list, ban/unban requests and disposition history',
    },
    functions: [
      { id: 'ban.list', role: 'list' },
      { id: 'ban.get', role: 'get' },
      { id: 'ban.create', role: 'create' },
      { id: 'ban.extend', role: 'action' },
      { id: 'ban.unban', role: 'action' },
      { id: 'ban.batch_unban', role: 'action' },
    ],
    capabilitiesNote: {
      'zh-CN':
        '封禁记录不提供原地编辑/删除：变更走延长（action.extend）与解除（action.unban / batch_unban），处置历史留痕。',
      'en-US':
        'Ban records are not edited or deleted in place: changes go through extend and unban actions, keeping the disposition history.',
    },
    component: BanManagementTemplate,
    pageSpec: banManagementPageSpec,
  },
  {
    key: 'order-review',
    menuKey: 'payment',
    categories: ['resource-management'],
    title: { 'zh-CN': '订单核查', 'en-US': 'Order Review' },
    description: {
      'zh-CN': '订单查询、发货核查、对账差异与补发',
      'en-US': 'Order query, credit check, reconciliation diffs and re-credit',
    },
    functions: [
      { id: 'order.list', role: 'list' },
      { id: 'order.get', role: 'get' },
      { id: 'order.recredit', role: 'action' },
    ],
    capabilitiesNote: {
      'zh-CN':
        '订单由支付渠道写入，本模板只读：无新建/编辑/删除，仅对缺发货订单补发（action.recredit，仅缺发货可执行）。',
      'en-US':
        'Orders are written by payment channels, so this template is read-only: no create/update/delete, only re-credit for orders missing game credit.',
    },
    component: OrderReviewTemplate,
    pageSpec: orderReviewPageSpec,
  },
  {
    key: 'activity-config',
    menuKey: 'operation',
    categories: ['resource-management'],
    title: { 'zh-CN': '活动配置', 'en-US': 'Activity Config' },
    description: {
      'zh-CN': '活动列表、配置版本、发布计划与回滚',
      'en-US': 'Activity list, config versions, publish plans and rollback',
    },
    functions: [
      { id: 'activity.list', role: 'list' },
      { id: 'activity.get', role: 'get' },
      { id: 'activity.create', role: 'create' },
      { id: 'activity.publish_version', role: 'action' },
      { id: 'activity.activate', role: 'action' },
      { id: 'activity.end', role: 'action' },
      { id: 'activity.rollback', role: 'action' },
    ],
    capabilitiesNote: {
      'zh-CN':
        '活动配置走版本化演进：新建后以发版（action.publish_version）与回滚推进，不提供原地编辑/删除。',
      'en-US':
        'Activity configs evolve through versions: after create, changes go through publish_version and rollback, with no in-place edit or delete.',
    },
    component: ActivityConfigTemplate,
    pageSpec: activityConfigPageSpec,
  },
];

/** Stable keys of default menu categories (same as the first five categories in configs/default-menus.json) */
export const gameOpsDefaultMenuKeys = ['player', 'mail', 'ban', 'payment', 'operation'] as const;

/** Find an entry by template key */
export function findGameOpsTemplate(key: string): GameOpsTemplateEntry | undefined {
  return gameOpsTemplates.find((entry) => entry.key === key);
}

/** Set of roles bound to the template (deduplicated in declaration order, before gameOpsTemplateCrudRoles) */
export function templateFunctionRoles(entry: GameOpsTemplateEntry): GameOpsTemplateFunctionRole[] {
  const roles: GameOpsTemplateFunctionRole[] = [];
  for (const fn of entry.functions) {
    if (!roles.includes(fn.role)) roles.push(fn.role);
  }
  return roles;
}

/**
 * CRUD roles the template lacks (C1: missing capabilities are surfaced explicitly, not papered over
 * by the existence of generated nodes). Returns the create/edit/delete roles the template does not declare,
 * so callers can report the capability gap to users.
 */
export function missingTemplateCrudRoles(
  entry: GameOpsTemplateEntry,
): GameOpsTemplateFunctionRole[] {
  const roles = templateFunctionRoles(entry);
  return gameOpsTemplateCrudRoles.filter((role) => !roles.includes(role));
}

/** Group templates by capability category (category order follows gameOpsTemplateCategories) */
export function gameOpsTemplatesByCategory(): Array<{
  category: GameOpsTemplateCategory;
  label: { 'zh-CN': string; 'en-US': string };
  entries: GameOpsTemplateEntry[];
}> {
  return gameOpsTemplateCategories.map((category) => ({
    category: category.key,
    label: category.label,
    entries: gameOpsTemplates.filter((entry) => entry.categories.includes(category.key)),
  }));
}

/** Console template preview route prefix */
export const gameOpsTemplateRoutePrefix = '/console/templates';
