/** Personal-center page unit test (coverage gap round: Profile entry + data layer at 0% -> closing it).
 * Current state: the six existing suites inside __tests__ are all single-component regressions (GamesTab/InfoTab/MfaSettings/NotificationsTab/PermissionTree/SecurityTab); the page entry index.tsx (452 lines), the data layer useProfileData.ts (323 lines) and shared.ts's page-level wiring are 0% covered end to end. This suite locks the three-file contract via real page rendering.
 * - First chain: loadProfile -> hero render matrix (displayName/Badge/roles/Descriptions unset fallbacks) + loadExtras' seven parallel Promise.allSettled paths (getMyGames / getMyPermissions({}) / listAudit activities{actor,size:8} / listAudit login{actor,kinds,size:20} / listMessages{status:'all',pageSize:8} / listPermissions{page:1,pageSize:500} / fetchMyNotificationChannels) + four stats-card derived values.
 * - Load/failure branches: pending skeleton (profile null wing), getMyProfile reject -> toast + stays on skeleton.
 * - Tab orchestration: URL deep-link initial tab (?tab=games leaves InfoTab unmounted), switch navigates replace to sync ?tab=, hero edit button forces back to the profile page + scrollIntoView.
 * - Profile edit chain (handleProfileSubmit + InfoTab shared form instance): success (payload + toast + exit editing + re-fetch), failure (toast + keep editing), validation (displayName required / phone pattern), cancel backfill.
 * - Message read chain (openMessage/markMessageRead/markAllRead in the data layer): unread detail opened marks it read + status flips, read messages do not trigger, mark-all-read filters by unread, badge/buttons disappear with unreadCount.
 * - Permission derived memo: permissionGroups merges union for same resource+scope, scopeless groups have no Tag, applyPermissionCandidates is catalog-driven (key/id double filter + slice 20), empty catalog list -> six-template fallback but markers stay green (catalogAvailable only judges request outcome, locked as-is), catalog request fails -> gold restricted Tag, apply dialog reason required + createFeedback payload.
 * - loginSessionRows: pickAuditMetaValue multi-key extraction (ip/client_ip), outcome inferred from kind (login_fail/login_rate_limited -> fail), latestLoginIP takes the first IP-bearing row into InfoTab.
 * - loadExtras failure matrix: all seven rejects go settled-silent (no extras.error toast), each Tab's empty-state Alert / stats zero / catalog fallback; perms payload {} nullish right wing; empty username skips the login query (Promise.resolve right wing).
 * Mock conventions: me/audit/messages/permissions/auth/support/storage seven service modules are jest.mock'd; @umijs/max local mock (factory requires the real zh-CN pages locale inside the factory - the page formatMessage is all id-only); pro-components only replaces PageContainer (ModalForm stays real, PermissionsTab's apply dialog depends on the real form); Tabs/child components/AuditList/SimpleList/UserAvatar/PasswordModal/AvatarModal all render really (the dialogs' submit flows belong to each component's own suite domain; this suite only locks open/close wiring).
 * Boundaries (honest list):
 * 1. loadExtras' outer catch ('profile.extras.error' toast) is structurally unreachable - Promise.allSettled never rejects and setStates have no throw path; the all-rejects case proves "no toast, page lands empty state normally". No fake cases.
 * 2. markAllRead's `unread.length === 0` early exit is UI-unreachable - the "mark all as read" button only renders when unreadCount>0. Same family: openMessage/markMessageRead's markMessagesRead reject `.catch(() => undefined)` silent wing (state doesn't flip, current behavior, no fake reject scenario).
 * 3. MfaSettings/PasswordModal/AvatarModal bodies (submit/upload flows) belong to each component's own regression suite domain (MfaSettings.test / InfoTab.regression cover normalizeAvatarSrc); this suite locks open/close wiring + onPersisted/onClose via the SecurityTab/hero entry.
 * 4. loginSessionRows' key fallback (hash/time/idx three levels) never reaches the DOM via rowKey, locked via row render existence; the idx wing is incidentally reached via the time-empty-string event.
 * 5. Contract dead wings registered (no fake cases, no deletion of defensive branches): a. loadExtras' settled value chains' nullish right wing (games/perms/messages/channels shapes are guaranteed by the service normalization layer, listPermissions/listAudit contracts declare required fields - constructing fulfilled-undefined/missing-key shapes violates return types); b. Array.isArray(ids/rolePermissions/actions) false wing - getMyPermissions normalization notes state missing entries are supplemented; c. markMessageRead's read early-exit (mark-read buttons only render for unread rows); d. detailMessage updater's prev mismatch wing (openMessage sets detail first then marks read; the inline mark-read Modal mask blocks the list, each wing keeps one reachable path); e. loginRecords||[] / item.meta||{} (useState stays an array / normalizeAuditEvent's metadata ?? {} stays an object); f. profileText's number wing (all call sites are string|undefined); g. pickAuditMetaValue's !meta guard (the only caller pre-normalizes via (item.meta||{}) before passing). */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import ProfilePage from '../index';
import { formatDateTime } from '@/utils/format';
import type { MeProfile, ProfileGame, ProfilePermission } from '@/services/api/me';
import type { AuditEvent } from '@/services/api/audit';
import type { MessageItem } from '@/services/api/messages';
import type { PermissionRecord } from '@/services/api/permissions';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

// jsdom does not implement scrollIntoView - the hero edit button's setTimeout scroll needs it
if (!Element.prototype.scrollIntoView) {
  Element.prototype.scrollIntoView = jest.fn();
}
const scrollIntoViewMock = Element.prototype.scrollIntoView as jest.Mock;

jest.mock('@/services/api/me', () => ({
  getMyProfile: jest.fn(),
  getMyGames: jest.fn(),
  getMyPermissions: jest.fn(),
  updateMyProfile: jest.fn(),
  fetchMyNotificationChannels: jest.fn(),
  changeMyPassword: jest.fn(),
}));

jest.mock('@/services/api/audit', () => ({ listAudit: jest.fn() }));

jest.mock('@/services/api/messages', () => ({
  listMessages: jest.fn(),
  markMessagesRead: jest.fn(),
}));

jest.mock('@/services/api/permissions', () => ({ listPermissions: jest.fn() }));

jest.mock('@/services/api/auth', () => ({
  fetchMfaStatus: jest.fn(),
  setupMfa: jest.fn(),
  confirmMfa: jest.fn(),
  disableMfa: jest.fn(),
}));

jest.mock('@/services/api/support', () => ({ createFeedback: jest.fn() }));

jest.mock('@/services/api/storage', () => ({
  buildAvatarObjectKey: jest.fn(() => 'avatars/test.png'),
  uploadAsset: jest.fn(),
}));

// mock*-prefixed variables: factory-closure late binding (the factory body itself doesn't read them, no TDZ)
const mockNavigate = jest.fn();
let mockSearch = '';

jest.mock('@umijs/max', () => {
  // Factory self-contained: the locale lookup table is built inside the factory body (the page formatMessage is all id-only,
  // no defaultMessage fallback - the real zh-CN word table must be used)
  const pagesLocale = require('@/locales/zh-CN/pages').default as Record<string, string>;
  const fmt = (
    opts: { id: string; defaultMessage?: string },
    values?: Record<string, unknown>,
  ): string => {
    let msg = pagesLocale[opts.id] ?? opts.defaultMessage ?? opts.id;
    if (values) {
      for (const [k, v] of Object.entries(values)) msg = msg.split(`{${k}}`).join(String(v));
    }
    return msg;
  };
  const intl = { formatMessage: fmt, locale: 'zh-CN' };
  return {
    FormattedMessage: (props: { id: string; defaultMessage?: string }) => (
      <>{fmt({ id: props.id, defaultMessage: props.defaultMessage })}</>
    ),
    useIntl: () => intl,
    getIntl: () => intl,
    useLocation: () => ({ search: mockSearch, pathname: '/profile', hash: '' }),
    useNavigate: () => mockNavigate,
    useModel: () => ({ initialState: {}, loading: false, refresh: jest.fn() }),
  };
});

// Swap PageContainer to a stub; ModalForm stays real (PermissionsTab's apply dialog depends on the real form)
// formRef/validation/destroyOnHidden behavior depends on the real implementation
jest.mock('@ant-design/pro-components', () => ({
  ...jest.requireActual('@ant-design/pro-components'),
  PageContainer: ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
}));

import {
  changeMyPassword,
  fetchMyNotificationChannels,
  getMyGames,
  getMyPermissions,
  getMyProfile,
  updateMyProfile,
} from '@/services/api/me';
import { listAudit } from '@/services/api/audit';
import { listMessages, markMessagesRead } from '@/services/api/messages';
import { listPermissions } from '@/services/api/permissions';
import { fetchMfaStatus } from '@/services/api/auth';
import { createFeedback } from '@/services/api/support';

const mProfile = getMyProfile as jest.MockedFunction<typeof getMyProfile>;
const mGames = getMyGames as jest.MockedFunction<typeof getMyGames>;
const mPerms = getMyPermissions as jest.MockedFunction<typeof getMyPermissions>;
const mUpdate = updateMyProfile as jest.MockedFunction<typeof updateMyProfile>;
const mChannels = fetchMyNotificationChannels as jest.MockedFunction<
  typeof fetchMyNotificationChannels
>;
const mChangePwd = changeMyPassword as jest.MockedFunction<typeof changeMyPassword>;
const mAudit = listAudit as jest.MockedFunction<typeof listAudit>;
const mMessages = listMessages as jest.MockedFunction<typeof listMessages>;
const mMarkRead = markMessagesRead as jest.MockedFunction<typeof markMessagesRead>;
const mCatalog = listPermissions as jest.MockedFunction<typeof listPermissions>;
const mMfaStatus = fetchMfaStatus as jest.MockedFunction<typeof fetchMfaStatus>;
const mFeedback = createFeedback as jest.MockedFunction<typeof createFeedback>;

// avatar fully blank: normalizeAvatarSrc -> undefined (icon/initials placeholder, BUG-007)
const PROFILE: MeProfile = {
  id: 42,
  username: 'alice',
  nickname: 'Ali',
  displayName: 'Alice Admin',
  email: 'alice@example.com',
  phone: '13800138000',
  avatar: '   ',
  active: true,
  roles: ['admin', 'ops'],
  createdAt: '2026-01-01T00:00:00Z',
  updatedAt: '2026-01-02T00:00:00Z',
  lastLoginAt: '2026-09-01T00:00:00Z',
};

// Three shapes: scoped (has perms, no accessLevel) / full (accessLevel given directly) /
// none (all empty -> "no explicit permission" left blank, BUG-018)
const GAMES: ProfileGame[] = [
  { gameId: 'demo', gameName: 'Demo Game', envs: ['prod', 'demo'], permissions: ['players:read'] },
  { gameId: 'ops', gameName: '', envs: [], permissions: ['*'], accessLevel: 'full' },
  { gameId: 'empty', gameName: 'Empty One', envs: [], permissions: [] },
];

// The first two share resource+scope -> permissionGroups merges the union; the third has no scope
const MY_PERMS: {
  permissions: ProfilePermission[];
  permissionIDs: string[];
  rolePermissions: Array<{ role: string; permissionIds: string[] }>;
  fullAccess: boolean;
} = {
  permissions: [
    { resource: 'pages', actions: ['edit', 'publish'], gameId: 'demo', env: 'prod' },
    { resource: 'pages', actions: ['rollback'], gameId: 'demo', env: 'prod' },
    { resource: 'audit', actions: ['read'], gameId: '', env: '' },
  ],
  permissionIDs: ['ops:manage'],
  rolePermissions: [{ role: 'admin', permissionIds: ['pages:edit', 'audit:read'] }],
  fullAccess: false,
};

const ACTIVITIES: AuditEvent[] = [
  {
    id: 'audit_1',
    time: '2026-09-01T10:00:00Z',
    kind: 'page.publish',
    actor: 'alice',
    target: 'home',
    meta: {},
    hash: 'h1',
    prev: '',
  },
  {
    id: 'audit_2',
    time: '2026-09-02T11:00:00Z',
    kind: 'function.invoke',
    actor: 'alice',
    target: 'fn.echo',
    meta: {},
    hash: 'h2',
    prev: '',
  },
];

// ip key-family matrix (ip / client_ip) + both outcome wings + empty time string (key falls to the idx fallback)
const LOGIN_EVENTS: AuditEvent[] = [
  {
    id: 'l1',
    time: '2026-09-01T10:00:00Z',
    kind: 'auth_login',
    actor: 'alice',
    target: 'alice',
    meta: { ip: '1.2.3.4', ipRegion: '上海', userAgent: 'Mozilla/5.0' },
    hash: 'h1',
    prev: '',
  },
  {
    id: 'l2',
    time: '2026-09-02T12:00:00Z',
    kind: 'login_fail',
    actor: 'alice',
    target: 'alice',
    meta: { client_ip: '5.6.7.8', region: '北京', ua: 'curl/8.0' },
    hash: '',
    prev: '',
  },
  {
    id: 'l3',
    time: '',
    kind: 'login_rate_limited',
    actor: 'alice',
    target: 'alice',
    meta: {},
    hash: '',
    prev: '',
  },
  // An empty kind string is the server's real shape (normalizeAuditEvent's action ?? '') -
  // outcome inference falls back to "treat as success if it does not contain fail/rate_limited"
  {
    id: 'l4',
    time: '2026-09-03T09:00:00Z',
    kind: '',
    actor: 'alice',
    target: 'alice',
    meta: {},
    hash: '',
    prev: '',
  },
];

const MESSAGES: MessageItem[] = [
  {
    id: 'm1',
    to: 'alice',
    type: 'system',
    title: '维护通知',
    content: '今晚维护',
    data: { approvalId: 5 },
    status: 'unread',
    createdAt: '2026-09-03T00:00:00Z',
    updatedAt: '2026-09-03T00:00:00Z',
  },
  {
    id: 'm2',
    to: 'alice',
    type: 'approval',
    title: '审批提醒',
    content: '请审批',
    data: null,
    status: 'read',
    readAt: '2026-09-04T00:00:00Z',
    createdAt: '2026-09-04T00:00:00Z',
    updatedAt: '2026-09-04T00:00:00Z',
  },
];

const mkPerm = (
  id: string,
  name: string,
  resource: string,
  action: string,
  category: string,
): PermissionRecord => ({
  id,
  name,
  description: `${name}的描述`,
  resource,
  action,
  category,
  createdAt: '2026-01-01T00:00:00Z',
  updatedAt: '2026-01-01T00:00:00Z',
});

// pages:edit is filtered by key (owned), ops:manage is filtered by id (permissionIDs),
// functions:manage survives, billing:read has an empty name (directory tree name falls back to id) -> two candidates
const CATALOG: PermissionRecord[] = [
  mkPerm('pages:edit', '页面编辑', 'pages', 'edit', 'page'),
  mkPerm('functions:manage', '函数管理', 'functions', 'manage', 'functions'),
  mkPerm('ops:manage', '运维管理', 'ops', 'manage', 'ops'),
  mkPerm('billing:read', '', 'billing', 'read', 'billing'),
];

const CHANNELS = [
  { key: 'in_app', available: true, userEnabled: true },
  {
    key: 'email',
    available: false,
    userEnabled: false,
    reason: 'smtp_missing',
    requiresTarget: true,
    hasTarget: false,
  },
];

const LOGIN_KINDS = 'login,auth_login,login_fail,login_rate_limited';

function renderPage() {
  return render(
    <App>
      <ProfilePage />
    </App>,
  );
}

async function waitHero() {
  expect(await screen.findByText('Alice Admin')).toBeInTheDocument();
  await waitFor(() => expect(mGames).toHaveBeenCalledTimes(1));
}

/** stats card values (title -> .ant-statistic-content text) */
function statValue(title: string): string {
  const card = screen.getByText(title).closest('.ant-statistic');
  expect(card).not.toBeNull();
  return (card?.querySelector('.ant-statistic-content') as HTMLElement)?.textContent ?? '';
}

/** InfoTab card (the card holding the "account info" view / "profile settings" edit title) */
function infoCard(): HTMLElement {
  const el = screen.queryByText('账户信息') ?? screen.getByText('资料设置');
  return (el as HTMLElement).closest('.ant-card') as HTMLElement;
}

/** Dialog closed state: an antd Modal that is not destroyOnClose leaves its shell with display:none after closing (Round-15 pitfall); walk the ancestor chain looking for display:none - covers both the wrap and the root mounts */
function modalWrapHidden(): boolean {
  const modal = document.querySelector('.ant-modal');
  if (modal === null) return true;
  let node: HTMLElement | null = modal as HTMLElement;
  while (node && node !== document.body) {
    if (node.style?.display === 'none') return true;
    node = node.parentElement;
  }
  return false;
}

/** Find the Card by header text ("permission overview" shares its text with the Tab label, so getByText double-hits; anchor on the card to bypass the tab) */
function cardByTitle(title: string): HTMLElement {
  const card = Array.from(document.querySelectorAll('.ant-card')).find((c) =>
    c.querySelector('.ant-card-head')?.textContent?.includes(title),
  );
  expect(card).toBeTruthy();
  return card as HTMLElement;
}

/** Login records table (the only .ant-table on the page - InfoTab/Descriptions have no tables; the active pane's cache does not unmount, so cross-pane same-text assertions are always narrowed to this table) */
function sessionsTable(): HTMLElement {
  const tables = document.querySelectorAll('.ant-table');
  expect(tables.length).toBeGreaterThan(0);
  return tables[tables.length - 1] as HTMLElement;
}

/** Enter edit mode: render the page -> wait for hero -> click the InfoTab card extra's "edit profile" button (the hero's same-named button is earlier in the DOM, narrow with within(card)) */
async function enterEdit() {
  renderPage();
  await waitHero();
  fireEvent.click(within(infoCard()).getByRole('button', { name: /编\s*辑/ }));
  await waitFor(() => expect(screen.getByText('资料设置')).toBeInTheDocument());
}

beforeEach(() => {
  jest.clearAllMocks();
  mockSearch = '';
  mProfile.mockResolvedValue(PROFILE);
  mGames.mockResolvedValue({ games: GAMES });
  mPerms.mockResolvedValue(MY_PERMS);
  mAudit.mockImplementation(async (params?: { kinds?: string }) =>
    params?.kinds ? { events: LOGIN_EVENTS } : { events: ACTIVITIES },
  );
  mMessages.mockResolvedValue({ items: MESSAGES, total: 2, page: 1, pageSize: 8 });
  mMarkRead.mockResolvedValue(undefined);
  mCatalog.mockResolvedValue({ items: CATALOG, total: 3, page: 1, pageSize: 500 });
  mChannels.mockResolvedValue({ channels: CHANNELS });
  mMfaStatus.mockResolvedValue({
    enabled: false,
    local: true,
    recoveryCodesRemaining: 0,
    recoveryCodeTotal: 10,
  });
  mFeedback.mockResolvedValue({} as never);
  mUpdate.mockResolvedValue({ ...PROFILE });
});

describe('个人中心 首拉链与 hero', () => {
  it('首拉七路并行 + hero 字段矩阵 + stats 四卡 + InfoTab 默认面板（含最近登录IP）', async () => {
    renderPage();
    await waitHero();

    // The seven parallel-call arguments
    expect(mProfile).toHaveBeenCalledTimes(1);
    expect(mPerms).toHaveBeenCalledWith({});
    expect(mAudit).toHaveBeenCalledWith({ actor: 'alice', size: 8 });
    expect(mAudit).toHaveBeenCalledWith({ actor: 'alice', kinds: LOGIN_KINDS, size: 20 });
    expect(mMessages).toHaveBeenCalledWith({ status: 'all', pageSize: 8 });
    expect(mCatalog).toHaveBeenCalledWith({ page: 1, pageSize: 500 });
    expect(mChannels).toHaveBeenCalledTimes(1);

    // hero: enabled badge / role Tag / Descriptions formatting
    expect(screen.getByText('启用')).toBeInTheDocument();
    expect(screen.getByText('admin')).toBeInTheDocument();
    expect(screen.getByText('ops')).toBeInTheDocument();
    expect(screen.getAllByText('alice@example.com').length).toBeGreaterThan(0);
    expect(screen.getAllByText('13800138000').length).toBeGreaterThan(0);
    expect(screen.getAllByText(formatDateTime('2026-01-01T00:00:00Z')).length).toBeGreaterThan(0);
    expect(screen.getAllByText(formatDateTime('2026-09-01T00:00:00Z')).length).toBeGreaterThan(0);
    expect(screen.getByRole('button', { name: /更换头像/ })).toBeInTheDocument();

    // stats four-card derived values (authorized games = 3 GAMES items)
    expect(statValue('授权游戏')).toBe('3');
    expect(statValue('角色')).toBe('2');
    expect(statValue('权限项')).toBe('3');
    expect(statValue('近期操作')).toBe('2');

    // InfoTab default mount: seven Descriptions rows + most recent login IP taking the first IP-bearing row
    const card = infoCard();
    expect(within(card).getByText('42')).toBeInTheDocument();
    expect(within(card).getAllByText('alice').length).toBeGreaterThan(0);
    expect(within(card).getByText('1.2.3.4')).toBeInTheDocument();
  });

  it('加载分支与失败分支：pending 骨架、reject toast 且停留加载态', async () => {
    mProfile.mockReturnValueOnce(new Promise(() => {}));
    const { unmount } = renderPage();
    expect(await screen.findByText('正在加载个人信息...')).toBeInTheDocument();
    expect(document.querySelector('.ant-avatar')).not.toBeNull();
    expect(screen.queryByText('Alice Admin')).not.toBeInTheDocument();
    unmount();

    mProfile.mockRejectedValueOnce(new Error('profile down'));
    renderPage();
    expect(await screen.findByText('加载个人信息失败')).toBeInTheDocument();
    // profile stays null: hero does not render, the skeleton is still there
    expect(screen.getByText('正在加载个人信息...')).toBeInTheDocument();
    expect(mGames).not.toHaveBeenCalled();
  });

  it('未设置兜底矩阵：空 displayName/邮箱/手机/时间 + roles undefined + active 未定义/显式 false', async () => {
    mProfile.mockResolvedValueOnce({
      ...PROFILE,
      username: 'bob',
      nickname: 'Bobby',
      displayName: undefined,
      email: '',
      phone: '',
      createdAt: '',
      lastLoginAt: '',
      active: undefined,
      // roles explicitly undefined (spread would carry PROFILE's roles): right-hand coverage
      roles: undefined,
    });
    const { unmount } = renderPage();

    // Title falls back to username (hero/avatar placeholder/InfoTab three places); no boolean active -> no badge
    expect((await screen.findAllByText('bob')).length).toBeGreaterThan(0);
    expect(screen.queryByText('启用')).not.toBeInTheDocument();
    expect(screen.queryByText('未启用')).not.toBeInTheDocument();
    // hero four unset rows (email/phone/joined/last login)
    expect(screen.getAllByText('未设置').length).toBeGreaterThanOrEqual(4);
    // InfoTab rows unset (email/phone/joined/last login)
    const card = infoCard();
    expect(within(card).getAllByText('未设置').length).toBeGreaterThanOrEqual(4);
    unmount();

    // active explicitly false: badge takes the default/disabled wing
    mProfile.mockResolvedValueOnce({
      ...PROFILE,
      username: 'bob',
      nickname: 'Bobby',
      displayName: undefined,
      active: false,
    });
    renderPage();
    expect(await screen.findByText('未启用')).toBeInTheDocument();
    expect(screen.queryByText('启用')).not.toBeInTheDocument();
  });
});

describe('个人中心 Tab 编排与 URL 同步', () => {
  it('切到安全中心：pane 真实渲染（密码入口/通道状态/有记录/MFA 状态拉取）+ navigate replace', async () => {
    renderPage();
    await waitHero();

    fireEvent.click(screen.getByRole('tab', { name: /安全中心/ }));
    await waitFor(() =>
      expect(mockNavigate).toHaveBeenCalledWith('/profile?tab=security', { replace: true }),
    );
    await waitFor(() => expect(screen.getByText('通知渠道偏好')).toBeInTheDocument());

    expect(screen.getByRole('button', { name: '修改密码' })).toBeInTheDocument();
    expect(screen.getByText('有记录')).toBeInTheDocument();
    expect(screen.getByText('已开启')).toBeInTheDocument();
    expect(screen.getByText('未接入')).toBeInTheDocument();
    // Channel toggle shows userEnabled read-only (disabled, BUG-016): enabled+on -> checked;
    // not integrated -> unchecked
    expect(screen.getByTestId('channel-switch-email')).toBeDisabled();
    expect(screen.getByTestId('channel-switch-in_app')).toBeDisabled();
    expect(screen.getByTestId('channel-switch-in_app')).toBeChecked();
    expect(screen.getByTestId('channel-switch-email')).not.toBeChecked();
    expect(mMfaStatus).toHaveBeenCalledTimes(1);
  });

  it('深链 ?tab=games：GamesTab 首挂载、InfoTab 不挂载；切回资料后共存（pane 缓存）', async () => {
    mockSearch = '?tab=games';
    renderPage();

    expect(await screen.findByText('Demo Game')).toBeInTheDocument();
    expect(screen.queryByText('账户信息')).not.toBeInTheDocument();

    // Three-shape permission area (BUG-018 matrix) + environment Tag
    expect(screen.getByTestId('game-permissions-demo').getAttribute('data-access')).toBe('scoped');
    expect(screen.getByTestId('game-access-full-ops')).toBeInTheDocument();
    expect(screen.getByTestId('game-access-none-empty')).toBeInTheDocument();
    expect(screen.getByText('prod')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('tab', { name: /个人信息/ }));
    expect(await screen.findByText('账户信息')).toBeInTheDocument();
    expect(screen.getByText('Demo Game')).toBeInTheDocument();
  });

  it('会话/活动 Tab：登录记录六列矩阵（成败/多键IP/属地/UA/类型）+ 活动审计 + 刷新重拉', async () => {
    renderPage();
    await waitHero();

    fireEvent.click(screen.getByRole('tab', { name: /登录记录/ }));
    await waitFor(() => expect(within(sessionsTable()).getByText('1.2.3.4')).toBeInTheDocument());

    const table = sessionsTable();
    // outcome inferred from kind: auth_login and empty kind string (server action ?? '' shape)
    // both succeed; login_fail/login_rate_limited fail
    expect(within(table).getAllByText('成功')).toHaveLength(2);
    expect(within(table).getAllByText('失败')).toHaveLength(2);
    // ip key family: ip / client_ip; region key family: ipRegion / region; ua key family: userAgent / ua
    expect(within(table).getByText('5.6.7.8')).toBeInTheDocument();
    expect(within(table).getByText('上海')).toBeInTheDocument();
    expect(within(table).getByText('北京')).toBeInTheDocument();
    expect(within(table).getByText('Mozilla/5.0')).toBeInTheDocument();
    expect(within(table).getByText('curl/8.0')).toBeInTheDocument();
    expect(within(table).getByText('auth_login')).toBeInTheDocument();
    expect(within(table).getByText('login_rate_limited')).toBeInTheDocument();
    // time empty string -> formatDateTime('') = '-'
    expect(within(table).getAllByText('-').length).toBeGreaterThan(0);

    fireEvent.click(screen.getByRole('tab', { name: /最近操作/ }));
    expect(await screen.findByText('page.publish')).toBeInTheDocument();
    expect(screen.getByText('function.invoke')).toBeInTheDocument();
    expect(screen.getAllByText(formatDateTime('2026-09-01T10:00:00Z')).length).toBeGreaterThan(0);

    // Refresh button -> loadExtras(username) again for seven paths (two of them anchored by count)
    fireEvent.click(screen.getAllByRole('button', { name: /重新加载/ })[0]);
    await waitFor(() => expect(mGames).toHaveBeenCalledTimes(2));
    expect(mAudit).toHaveBeenCalledTimes(4);
  });

  it('hero 编辑按钮：切回资料 Tab 进编辑态 + navigate ?tab=profile + scrollIntoView', async () => {
    mockSearch = '?tab=notifications';
    renderPage();
    await waitHero();

    // hero's "edit profile" is earlier in the DOM (unique on the page when InfoTab is not mounted)
    fireEvent.click(screen.getByRole('button', { name: /编辑资料/ }));
    await waitFor(() =>
      expect(mockNavigate).toHaveBeenCalledWith('/profile?tab=profile', { replace: true }),
    );
    // Edit form mounted and filled with the profile value
    const input = await screen.findByPlaceholderText('请输入显示名称');
    expect((input as HTMLInputElement).value).toBe('Alice Admin');
    expect(screen.getByText('资料设置')).toBeInTheDocument();
    await waitFor(() => expect(scrollIntoViewMock).toHaveBeenCalled());
  });
});

describe('个人中心 资料编辑链', () => {
  it('保存成功链：updateMyProfile 载荷 + toast + 退出编辑 + 重拉资料', async () => {
    await enterEdit();

    fireEvent.change(screen.getByPlaceholderText('请输入显示名称'), {
      target: { value: 'Alice New' },
    });
    fireEvent.click(screen.getByRole('button', { name: /保\s*存/ }));

    await waitFor(() =>
      expect(mUpdate).toHaveBeenCalledWith({
        displayName: 'Alice New',
        email: 'alice@example.com',
        phone: '13800138000',
      }),
    );
    expect(await screen.findByText('个人信息更新成功')).toBeInTheDocument();
    // Exit edit mode + re-fetch
    await waitFor(() => expect(screen.getByText('账户信息')).toBeInTheDocument());
    await waitFor(() => expect(mProfile).toHaveBeenCalledTimes(2));
  });

  it('保存失败翼 + 校验拦截：error toast 保持编辑态；displayName 必填 / phone pattern', async () => {
    await enterEdit();

    // Failure wing
    mUpdate.mockRejectedValueOnce(new Error('update down'));
    fireEvent.click(screen.getByRole('button', { name: /保\s*存/ }));
    expect(await screen.findByText('更新个人信息失败')).toBeInTheDocument();
    expect(screen.getByText('资料设置')).toBeInTheDocument();

    // Required-field interception
    fireEvent.change(screen.getByPlaceholderText('请输入显示名称'), { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: /保\s*存/ }));
    expect(await screen.findByText('显示名称不能为空')).toBeInTheDocument();

    // phone pattern (displayName has a legal value again)
    fireEvent.change(screen.getByPlaceholderText('请输入显示名称'), {
      target: { value: 'Alice New' },
    });
    fireEvent.change(screen.getByPlaceholderText('请输入手机号'), { target: { value: '123' } });
    fireEvent.click(screen.getByRole('button', { name: /保\s*存/ }));
    expect(await screen.findByText('请输入合法手机号')).toBeInTheDocument();
    expect(mUpdate).toHaveBeenCalledTimes(1);
  });

  it('取消编辑：表单回填 profile 值并退回查看态', async () => {
    await enterEdit();

    fireEvent.change(screen.getByPlaceholderText('请输入显示名称'), {
      target: { value: 'Junk' },
    });
    fireEvent.click(screen.getByRole('button', { name: /取消编辑/ }));
    await waitFor(() => expect(screen.getByText('账户信息')).toBeInTheDocument());

    // Re-enter edit: the values were reset by onCancelEdit's setFieldsValue
    fireEvent.click(within(infoCard()).getByRole('button', { name: /编\s*辑/ }));
    await waitFor(() =>
      expect((screen.getByPlaceholderText('请输入显示名称') as HTMLInputElement).value).toBe(
        'Alice Admin',
      ),
    );
  });

  it('取消回填右翼：displayName 空串时 onCancelEdit 回填 nickname', async () => {
    mProfile.mockResolvedValueOnce({ ...PROFILE, displayName: '' });
    mockSearch = '?tab=notifications';
    renderPage();
    // displayName empty string: hero Title falls back to username (the L191 chain), nickname only goes to
    // Cancel-back fill and avatar placeholder
    expect((await screen.findAllByText('alice')).length).toBeGreaterThan(0);
    await waitFor(() => expect(mGames).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: /编辑资料/ }));
    expect(await screen.findByText('资料设置')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /取消编辑/ }));
    await waitFor(() => expect(screen.getByText('账户信息')).toBeInTheDocument());

    // Re-enter edit: displayName || nickname right-hand - the form value takes nickname 'Ali'
    fireEvent.click(within(infoCard()).getByRole('button', { name: /编\s*辑/ }));
    await waitFor(() =>
      expect((screen.getByPlaceholderText('请输入显示名称') as HTMLInputElement).value).toBe('Ali'),
    );
  });
});

describe('个人中心 消息已读链（openMessage / markMessageRead / markAllRead）', () => {
  async function openNotifications() {
    renderPage();
    await waitHero();
    fireEvent.click(screen.getByRole('tab', { name: /消息通知/ }));
    await waitFor(() => expect(screen.getByTestId('notification-m1')).toBeInTheDocument());
  }

  it('未读徽标 + 行渲染（含数据/审批外链）+ 全部标为已读按 unread 过滤', async () => {
    await openNotifications();

    expect(screen.getByTestId('notifications-unread-count')).toBeInTheDocument();
    expect(screen.getByText('维护通知')).toBeInTheDocument();
    expect(screen.getByText('审批提醒')).toBeInTheDocument();
    expect(screen.getByText('含数据')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: /查看审批/ }).getAttribute('href')).toBe(
      '/approvals?approvalId=5',
    );

    fireEvent.click(screen.getByTestId('notifications-mark-all-read'));
    await waitFor(() => expect(mMarkRead).toHaveBeenCalledWith(['m1']));
    // Badge and buttons disappear as unreadCount reaches zero; the row flips to read
    await waitFor(() =>
      expect(screen.queryByTestId('notifications-unread-count')).not.toBeInTheDocument(),
    );
    expect(screen.queryByTestId('notifications-mark-all-read')).not.toBeInTheDocument();
    await waitFor(() =>
      expect(screen.getByTestId('notification-m1').getAttribute('data-unread')).toBe('false'),
    );
  });

  it('单条标为已读：markMessagesRead([id]) + 状态翻转，不弹详情', async () => {
    await openNotifications();

    fireEvent.click(screen.getByTestId('notification-mark-read-m1'));
    await waitFor(() => expect(mMarkRead).toHaveBeenCalledWith(['m1']));
    await waitFor(() =>
      expect(screen.getByTestId('notification-m1').getAttribute('data-unread')).toBe('false'),
    );
    // No detail dialog opened (stopPropagation semantics): the detail Modal was never mounted
    expect(document.querySelector('.ant-modal')).toBeNull();
  });

  it('详情链：打开未读消息即标读并翻转详情状态；已读消息打开不触发标读', async () => {
    await openNotifications();
    mMarkRead.mockClear();

    // Title anchored to .ant-modal-title - the list row and the detail dialog share the same text (please approve) double-hit
    const modalTitle = () => document.querySelector('.ant-modal-title')?.textContent ?? '';

    // Read message: opening detail does not trigger mark-read (the dialog title takes m2.title)
    fireEvent.click(screen.getByTestId('notification-m2'));
    await waitFor(() => expect(modalTitle()).toBe('审批提醒'));
    expect(mMarkRead).not.toHaveBeenCalled();

    // After closing, open an unread message: the dialog content switches (an observable consequence of closing)
    fireEvent.click(document.querySelector('.ant-modal-close') as HTMLElement);
    fireEvent.click(screen.getByTestId('notification-m1'));
    await waitFor(() => expect(modalTitle()).toBe('维护通知'));
    await waitFor(() => expect(mMarkRead).toHaveBeenCalledWith(['m1']));

    // Unread message: opening detail marks it read at once, the detail state flips from "unread" to "read"
    const modal = document.querySelector('.ant-modal') as HTMLElement;
    await waitFor(() => expect(within(modal).getByText('已读')).toBeInTheDocument());
    // The data approval payload is shown in JSON shape
    expect(modal.querySelector('pre')?.textContent).toContain('approvalId');
    await waitFor(() =>
      expect(screen.getByTestId('notification-m1').getAttribute('data-unread')).toBe('false'),
    );
  });
});

describe('个人中心 权限派生与申请链', () => {
  async function openPermissions() {
    renderPage();
    await waitHero();
    fireEvent.click(screen.getByRole('tab', { name: /权限概览/ }));
    await waitFor(() => expect(screen.getByText('可申请权限')).toBeInTheDocument());
  }

  it('权限 Tab：分组并集合并 + scope Tag + 目录驱动的候选双过滤 + 权限树角色', async () => {
    await openPermissions();

    // Overview card: pages merged into one group (edit/publish/rollback union) + scope Tag
    const summaryCard = cardByTitle('权限概览');
    expect(within(summaryCard).getAllByText('pages')).toHaveLength(1);
    expect(within(summaryCard).getByText('demo prod')).toBeInTheDocument();
    expect(within(summaryCard).getByText('edit')).toBeInTheDocument();
    expect(within(summaryCard).getByText('publish')).toBeInTheDocument();
    expect(within(summaryCard).getByText('rollback')).toBeInTheDocument();

    // Apply card: directory available green mark; candidates = functions:manage (survives both key/id filters) +
    // billing:read (empty name, empty row title, resource:action Tag normal)
    // Functions management double-hits in the permission-tree directory (unowned gray text) - the assertion narrows to the apply card
    expect(screen.getByText('基于系统权限目录')).toBeInTheDocument();
    const applyCard = cardByTitle('可申请权限');
    expect(within(applyCard).getByText('函数管理')).toBeInTheDocument();
    expect(within(applyCard).getByText('functions:manage')).toBeInTheDocument();
    expect(within(applyCard).getByText('billing:read')).toBeInTheDocument();
    expect(within(applyCard).queryByText('页面编辑')).not.toBeInTheDocument();
    expect(within(applyCard).queryByText('运维管理')).not.toBeInTheDocument();
    expect(screen.getAllByRole('button', { name: '申请' })).toHaveLength(2);

    // Permission tree: role name renders (a second place besides the hero's admin Tag)
    expect(screen.getAllByText('admin').length).toBeGreaterThanOrEqual(2);
    // fullAccess=false -> no full badge
    expect(screen.queryByTestId('perm-tree-full-access')).not.toBeInTheDocument();
  });

  it('目录空列表：fallback 模板兜底（经已拥有过滤后仅 functions:manage 存活），标记仍为绿（catalogAvailable 只认请求成败）', async () => {
    mCatalog.mockResolvedValueOnce({ items: [], total: 0, page: 1, pageSize: 500 });
    await openPermissions();

    // Locked behavior: catalogAvailable only flips false when listPermissions rejects -
    // an empty list fulfilled still shows green, but the candidates have already fallen back to the six templates.
    // If the semantics tighten later (empty list also marked restricted), this case flips with it.
    // owned set = permissions(resource:action) union permissionIds: the fixture owns
    // pages:edit/publish/rollback, audit:read, ops:manage; the six templates keep only
    // functions:manage surviving
    expect(screen.getByText('基于系统权限目录')).toBeInTheDocument();
    const applyCard = cardByTitle('可申请权限');
    expect(within(applyCard).getByText('函数管理权限')).toBeInTheDocument();
    expect(within(applyCard).queryByText('页面编辑权限')).not.toBeInTheDocument();
    expect(within(applyCard).queryByText('页面发布权限')).not.toBeInTheDocument();
    expect(within(applyCard).queryByText('审计读取权限')).not.toBeInTheDocument();
    expect(screen.getAllByRole('button', { name: '申请' })).toHaveLength(1);
  });

  it('申请弹窗：reason 必填拦截 + createFeedback 载荷 + 成功 toast + 关闭', async () => {
    await openPermissions();

    // Two candidates each carry an apply button, take the first (functions:manage)
    fireEvent.click(screen.getAllByRole('button', { name: '申请' })[0]);
    await waitFor(() =>
      expect(
        Array.from(document.querySelectorAll('.ant-modal-title')).some(
          (t) => t.textContent === '申请权限',
        ),
      ).toBe(true),
    );

    // Empty reason submit: required intercepts, the service is never reached
    fireEvent.click(screen.getByRole('button', { name: '提交申请' }));
    expect(await screen.findByText('请填写申请理由')).toBeInTheDocument();
    expect(mFeedback).not.toHaveBeenCalled();

    fireEvent.change(screen.getByPlaceholderText('请说明业务场景、影响范围、预计使用时长等信息'), {
      target: { value: '需要函数管理权限' },
    });
    fireEvent.click(screen.getByRole('button', { name: '提交申请' }));

    await waitFor(() =>
      expect(mFeedback).toHaveBeenCalledWith(
        expect.objectContaining({
          category: 'permission_request',
          priority: 'normal',
          source: 'profile_permission_apply',
          content: expect.stringContaining('权限标识: functions:manage'),
        }),
      ),
    );
    expect(await screen.findByText('权限申请已提交')).toBeInTheDocument();
    // destroyOnHidden: the dialog is fully unmounted
    await waitFor(() =>
      expect(
        screen.queryByPlaceholderText('请说明业务场景、影响范围、预计使用时长等信息'),
      ).toBeNull(),
    );
  });

  it('fullAccess=true：权限树全量徽标渲染、页面不炸', async () => {
    mPerms.mockResolvedValueOnce({ ...MY_PERMS, fullAccess: true });
    await openPermissions();

    expect(screen.getByTestId('perm-tree-full-access')).toBeInTheDocument();
    expect(cardByTitle('权限概览')).toBeInTheDocument();
  });

  it('env-only 权限行：gameId 空而 env 有值 → scope 取 env 单值 Tag', async () => {
    mPerms.mockResolvedValueOnce({
      permissions: [{ resource: 'billing', actions: ['read'], gameId: '', env: 'prod' }],
      permissionIDs: [],
      rolePermissions: [],
      fullAccess: false,
    });
    await openPermissions();

    const summaryCard = cardByTitle('权限概览');
    expect(within(summaryCard).getByText('billing')).toBeInTheDocument();
    expect(within(summaryCard).getByText('prod')).toBeInTheDocument();
    expect(statValue('权限项')).toBe('1');
  });
});

describe('个人中心 loadExtras 失败矩阵与兜底', () => {
  it('七路全 reject：settled 静默（无 extras.error toast）、stats 归零、各 Tab 空态、目录回退', async () => {
    mGames.mockRejectedValueOnce(new Error('games down'));
    mPerms.mockRejectedValueOnce(new Error('perms down'));
    // listAudit fires twice per loadExtras round (activities + login), both Once handlers must be queued
    mAudit.mockRejectedValueOnce(new Error('audit down'));
    mAudit.mockRejectedValueOnce(new Error('login audit down'));
    mMessages.mockRejectedValueOnce(new Error('messages down'));
    mCatalog.mockRejectedValueOnce(new Error('catalog down'));
    mChannels.mockRejectedValueOnce(new Error('channels down'));
    renderPage();

    await waitHero();
    // allSettled silent: the outer catch does not fire
    await waitFor(() => expect(mChannels).toHaveBeenCalledTimes(1));
    expect(screen.queryByText('加载账号洞察失败')).not.toBeInTheDocument();

    // stats zeroed (games/perms double reject; activities reject)
    await waitFor(() => expect(statValue('权限项')).toBe('0'));
    expect(statValue('授权游戏')).toBe('0');
    expect(statValue('近期操作')).toBe('0');

    // Each Tab's empty state + directory restricted fallback
    fireEvent.click(screen.getByRole('tab', { name: /权限概览/ }));
    expect(await screen.findByText('权限目录受限，展示推荐清单')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('tab', { name: /登录记录/ }));
    expect(
      await screen.findByText(
        '当前账号还没有可展示的登录审计记录，只有真实登录事件才会出现在这里。',
      ),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole('tab', { name: /最近操作/ }));
    expect(
      await screen.findByText('当前账号还没有可展示的最近操作记录，页面不再伪造示例数据。'),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByRole('tab', { name: /消息通知/ }));
    expect(
      await screen.findByText('当前账号没有站内消息，消息中心仅展示真实消息数据。'),
    ).toBeInTheDocument();
  });

  it('perms 载荷 nullish 右翼（resolve {}）+ username 空串：login 查询不发、会话空态', async () => {
    mPerms.mockResolvedValueOnce({} as never);
    mProfile.mockResolvedValueOnce({ ...PROFILE, username: '' });
    renderPage();
    await waitHero();

    await waitFor(() => expect(statValue('权限项')).toBe('0'));
    // username empty string: the kinds query goes through Promise.resolve right-hand, listAudit fires activities only once
    expect(mAudit).toHaveBeenCalledTimes(1);
    expect(mAudit).toHaveBeenCalledWith({ actor: '', size: 8 });

    fireEvent.click(screen.getByRole('tab', { name: /登录记录/ }));
    expect(
      await screen.findByText(
        '当前账号还没有可展示的登录审计记录，只有真实登录事件才会出现在这里。',
      ),
    ).toBeInTheDocument();
    // Directory still available (catalog succeeded): green mark
    fireEvent.click(screen.getByRole('tab', { name: /权限概览/ }));
    expect(await screen.findByText('基于系统权限目录')).toBeInTheDocument();
  });
});

describe('个人中心 密码/头像弹窗接线', () => {
  it('PasswordModal：安全页「修改密码」入口开合，不触达改密服务', async () => {
    renderPage();
    await waitHero();
    fireEvent.click(screen.getByRole('tab', { name: /安全中心/ }));
    await waitFor(() => expect(screen.getByRole('button', { name: '修改密码' })).toBeEnabled());

    fireEvent.click(screen.getByRole('button', { name: '修改密码' }));
    expect(await screen.findByPlaceholderText('请输入当前密码')).toBeInTheDocument();
    expect(
      Array.from(document.querySelectorAll('.ant-modal-title')).some(
        (t) => t.textContent === '修改密码',
      ),
    ).toBe(true);

    fireEvent.click(document.querySelector('.ant-modal-close') as HTMLElement);
    await waitFor(() => expect(modalWrapHidden()).toBe(true));
    // Reopenable (an observable consequence of the close wiring)
    fireEvent.click(screen.getByRole('button', { name: '修改密码' }));
    expect(await screen.findByPlaceholderText('请输入当前密码')).toBeInTheDocument();
    expect(mChangePwd).not.toHaveBeenCalled();
  });

  it('AvatarModal：hero「更换头像」入口开合（onPersisted 接线在弹窗自有套件域）', async () => {
    renderPage();
    await waitHero();

    fireEvent.click(screen.getByRole('button', { name: /更换头像/ }));
    expect(
      await screen.findByPlaceholderText('https://example.com/avatar.png'),
    ).toBeInTheDocument();
    expect(
      Array.from(document.querySelectorAll('.ant-modal-title')).some(
        (t) => t.textContent === '设置头像 URL',
      ),
    ).toBe(true);

    fireEvent.click(document.querySelector('.ant-modal-close') as HTMLElement);
    await waitFor(() => expect(modalWrapHidden()).toBe(true));
  });
});
