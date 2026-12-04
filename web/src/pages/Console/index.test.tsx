/** Console/index (operations console home) branch coverage.
 * Coverage surface:
 * - permissions (canConsoleRead true/false, useAccess returns undefined)
 * - data loading (success/Error failure/non-Error failure/loading/unmount-then-resolve/unmount-then-reject)
 * - pages non-array fallback, menu null, menu.items empty array
 * - category-title parsing three branches (no title / string title / LocalizedText exact hit and locale-missing fallback)
 * - root view / categoryKey filter hit / categoryKey no match Empty
 * - contract-invalid Tag (with/without freshness, unpublished page), empty-category placeholder, card click navigation
 * - GUX-014 merged empty state: all menus have no page -> one merged card (distinguishing no-published-page / not-mounted), per-menu placeholders kept only when some menus have pages; the next step is by role (canPageRead -> page workbench / menu management buttons, operations role -> contact admin); a link menu that does not exist -> 'menu does not exist or is not published' + return to home */
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { history, useAccess, useParams } from '@umijs/max';
import ConsoleIndex from './index';
import { getConsoleMenu, listPublishedPages } from '@/services/console';
import { listApprovals } from '@/services/api/approvals';
import { unreadCount } from '@/services/api/messages';
import { listAlerts } from '@/services/api/alerts';
import { listExecutionLogs } from '@/services/api/executionLogs';
import type {
  BindingFreshnessDiagnostic,
  ConsoleMenuSpec,
  PublishedPageSpec,
} from '@/types/dashboard';

jest.mock('@umijs/max', () => {
  // same semantics as Support/Tickets Detail.test.tsx: returns defaultMessage and does
  // {placeholder} interpolation (assertions like 'contract invalid {count}', 'category "{categoryKey}"' depend on it)
  const interpolate = (msg: string, values?: Record<string, unknown>): string =>
    Object.entries(values || {}).reduce(
      (acc, [key, val]) => acc.split(`{${key}}`).join(String(val)),
      msg,
    );
  return {
    useParams: jest.fn(),
    useAccess: jest.fn(),
    useIntl: () => ({
      locale: 'zh-CN',
      formatMessage: (
        { defaultMessage }: { defaultMessage: string },
        values?: Record<string, unknown>,
      ) => interpolate(defaultMessage, values),
    }),
    FormattedMessage: ({
      defaultMessage,
      values,
    }: {
      defaultMessage: string;
      values?: Record<string, unknown>;
    }) => interpolate(defaultMessage, values),
    history: { push: jest.fn(), replace: jest.fn() },
  };
});

jest.mock('@/services/console', () => ({
  getConsoleMenu: jest.fn(),
  listPublishedPages: jest.fn(),
}));

// GUX-003: the root view mounts the operations workbench, its panel requests close out here (existing cases' access
// only contains canConsoleRead, the approval/alert panels are hidden, the message and execution-record panels return an empty state).
// beforeEach's resetAllMocks wipes the factory-level implementation, the empty-state return value is re-set in beforeEach.
jest.mock('@/services/api/approvals', () => ({
  listApprovals: jest.fn(),
}));
jest.mock('@/services/api/messages', () => ({
  unreadCount: jest.fn(),
}));
jest.mock('@/services/api/alerts', () => ({
  listAlerts: jest.fn(),
}));
jest.mock('@/services/api/executionLogs', () => ({
  listExecutionLogs: jest.fn(),
}));

const mockedUseParams = useParams as unknown as jest.Mock<Record<string, string> | undefined, []>;
const mockedUseAccess = useAccess as unknown as jest.Mock<Record<string, boolean> | undefined, []>;
const mockedHistoryPush = history.push as unknown as jest.Mock;
const mockedGetConsoleMenu = jest.mocked(getConsoleMenu);
const mockedListPublishedPages = jest.mocked(listPublishedPages);
const mockedListApprovals = jest.mocked(listApprovals);
const mockedUnreadCount = jest.mocked(unreadCount);
const mockedListAlerts = jest.mocked(listAlerts);
const mockedListExecutionLogs = jest.mocked(listExecutionLogs);

function deferred<T>(): {
  promise: Promise<T>;
  resolve: (value: T) => void;
  reject: (reason: unknown) => void;
} {
  let resolve: (value: T) => void = () => {};
  let reject: (reason: unknown) => void = () => {};
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

/** the menu fixture allows loose runtime shapes (title as string/undefined etc.), unified conversion happens here */
const asMenu = (items: Array<Record<string, unknown>>): ConsoleMenuSpec =>
  ({ items }) as unknown as ConsoleMenuSpec;

const menuItem = (overrides: Record<string, unknown>): Record<string, unknown> => ({
  key: 'item',
  path: '/console/item',
  locale: false,
  ...overrides,
});

const publishedPage = (
  pageKey: string,
  bindingFreshness: BindingFreshnessDiagnostic[] = [],
): PublishedPageSpec => ({ pageKey, bindingFreshness }) as unknown as PublishedPageSpec;

const freshness = (bindingId: string, functionId?: string): BindingFreshnessDiagnostic => ({
  bindingId,
  functionId,
  status: 'input_schema_stale',
  diagnostic: {
    code: 'input_schema_stale',
    severity: 'error',
    message: `诊断-${bindingId}`,
  },
});

/** main fixture: 4 categories covering all getCategoryTitle branches - catA: LocalizedText exact hit zh-CN; three sub-pages cover stale/fresh/unpublished - catB: title missing (fall back to key), children empty array - catC: title is a string - catD: LocalizedText without zh-CN (falls back to localizedText -> en-US) */
const mainMenu = (): ConsoleMenuSpec =>
  asMenu([
    menuItem({
      key: 'catA',
      path: '/console/catA',
      title: { 'zh-CN': '分类甲' },
      children: [
        menuItem({
          key: 'page-stale',
          path: '/console/catA/page-stale',
          title: { 'zh-CN': '玩家管理' },
        }),
        menuItem({
          key: 'page-fresh',
          path: '/console/catA/page-fresh',
          title: { 'zh-CN': '邮件发送' },
        }),
        menuItem({
          key: 'page-nopub',
          path: '/console/catA/page-nopub',
          title: { 'zh-CN': '草稿页' },
        }),
      ],
    }),
    menuItem({ key: 'catB', path: '/console/catB', children: [] }),
    menuItem({ key: 'catC', path: '/console/catC', title: '字符串分类' }),
    menuItem({ key: 'catD', path: '/console/catD', title: { 'en-US': 'Ops' } }),
  ]);

const mainPages = (): PublishedPageSpec[] => [
  publishedPage('page-stale', [freshness('binding-1', 'fn-a'), freshness('binding-2')]),
  publishedPage('page-fresh'),
];

function setAccess(value: Record<string, boolean> | undefined): void {
  mockedUseAccess.mockReturnValue(value);
}

function setParams(value: Record<string, string> | undefined): void {
  mockedUseParams.mockReturnValue(value);
}

describe('Console/index 运行控制台首页', () => {
  beforeEach(() => {
    jest.resetAllMocks();
    setAccess({ canConsoleRead: true });
    setParams(undefined);
    mockedGetConsoleMenu.mockResolvedValue(asMenu([]));
    mockedListPublishedPages.mockResolvedValue([]);
    // the workbench panel's empty state (resetAllMocks wipes the implementation, re-set item by item)
    mockedListApprovals.mockResolvedValue({ approvals: [], total: 0 });
    mockedUnreadCount.mockResolvedValue({ count: 0 });
    mockedListAlerts.mockResolvedValue({ items: [], total: 0, page: 1, pageSize: 5 });
    mockedListExecutionLogs.mockResolvedValue({ items: [], total: 0, page: 1, size: 5 });
  });

  it('无权限（canConsoleRead=false）时渲染权限受限卡片', () => {
    setAccess({ canConsoleRead: false });
    setParams({});

    render(<ConsoleIndex />);

    expect(screen.getByText('权限受限')).toBeInTheDocument();
    expect(screen.getByText('你没有查看运行控制台的权限。')).toBeInTheDocument();
  });

  it('useAccess 返回 undefined 时同样视为无权限（可选链回退）', () => {
    setAccess(undefined);
    setParams({});

    render(<ConsoleIndex />);

    expect(screen.getByText('权限受限')).toBeInTheDocument();
  });

  it('加载中渲染 Spin 且不渲染列表内容', () => {
    const menu = deferred<ConsoleMenuSpec>();
    mockedGetConsoleMenu.mockReturnValue(menu.promise);
    mockedListPublishedPages.mockResolvedValue([]);
    setParams({});

    const { container } = render(<ConsoleIndex />);

    expect(container.querySelector('.ant-spin')).toBeInTheDocument();
    expect(screen.queryByText('已发布 0 个页面')).not.toBeInTheDocument();
  });

  it('根视图：分类/页面 Tag、stale 与已发布 Tag、分类标题四形态、空分类占位、卡片点击跳转', async () => {
    mockedGetConsoleMenu.mockResolvedValue(mainMenu());
    mockedListPublishedPages.mockResolvedValue(mainPages());
    setParams(undefined);

    const { container } = render(<ConsoleIndex />);

    // the overview area
    await waitFor(() => expect(screen.getByText('分类甲')).toBeInTheDocument());
    expect(screen.getByText('运行控制台')).toBeInTheDocument();
    expect(screen.getByText('已发布 2 个页面')).toBeInTheDocument();
    expect(screen.getByText('4 个菜单')).toBeInTheDocument();

    // sub-page cards: the contract-invalid Tag (count interpolated) and the published Tag (two sources: fresh / unpublished)
    expect(screen.getByText('契约失效 2')).toBeInTheDocument();
    expect(screen.getAllByText('已发布').length).toBeGreaterThanOrEqual(2);

    // category title: LocalizedText exact hit / title missing falls back to key / string title / no-current-locale fallback
    expect(screen.getByText('分类甲')).toBeInTheDocument();
    // GUX-015: category cards no longer display the inner key code string side by side; catB (no title) appears only
    // once via getCategoryTitle's key fallback
    expect(screen.getAllByText('catB').length).toBe(1);
    expect(screen.getByText('字符串分类')).toBeInTheDocument();
    expect(screen.getByText('Ops')).toBeInTheDocument();

    // catB/catC/catD all have no sub-pages: the empty-category placeholder (catB children=[], catC/catD children missing)
    expect(screen.getAllByText('该菜单下暂无页面').length).toBe(3);

    // card click navigation
    fireEvent.click(screen.getByText('玩家管理'));
    expect(mockedHistoryPush).toHaveBeenCalledWith('/console/catA/page-stale');

    // the root view does not render the 'category unmatched' Empty
    expect(screen.queryByText(/下暂无已发布页面/)).not.toBeInTheDocument();
    // no full Empty is rendered when category data exists (after GUX-003 the root view also mounts the operations workbench, whose panels
    // return an empty state like 'no execution records yet')
    expect(screen.queryByText('暂无菜单')).not.toBeInTheDocument();
  });

  it('子菜单组（pagesByKey 未命中且带 children）渲染菜单组卡并跳转其 categoryKey 页', async () => {
    mockedGetConsoleMenu.mockResolvedValue(
      asMenu([
        menuItem({
          key: 'root',
          path: '/console/root',
          title: { 'zh-CN': '运营' },
          children: [
            menuItem({
              key: 'sub-audit',
              path: '/console/sub-audit',
              title: { 'zh-CN': '审计中心' },
              children: [
                menuItem({
                  key: 'page-x',
                  path: '/console/sub-audit/page-x',
                  title: { 'zh-CN': '审计页' },
                }),
              ],
            }),
          ],
        }),
      ]),
    );
    mockedListPublishedPages.mockResolvedValue([publishedPage('page-x')]);
    setParams(undefined);

    render(<ConsoleIndex />);

    // sub-menu nodes render as menu-group cards (Tag carries the child count), not mis-marked 'published'
    await waitFor(() => expect(screen.getByText('菜单组 · 1 项')).toBeInTheDocument());
    expect(screen.getByText('审计中心')).toBeInTheDocument();
    // clicking a menu-group card enters the sub-menu's categoryKey page
    fireEvent.click(screen.getByText('审计中心'));
    expect(mockedHistoryPush).toHaveBeenCalledWith('/console/sub-audit');
  });

  it('categoryKey 为子菜单 key 时递归命中（任意层级），渲染该子菜单的挂载页面', async () => {
    mockedGetConsoleMenu.mockResolvedValue(
      asMenu([
        menuItem({
          key: 'root',
          path: '/console/root',
          title: { 'zh-CN': '运营' },
          children: [
            menuItem({
              key: 'sub-deep',
              path: '/console/sub-deep',
              title: { 'zh-CN': '深层菜单' },
              children: [
                menuItem({
                  key: 'page-deep',
                  path: '/console/sub-deep/page-deep',
                  title: { 'zh-CN': '深层页面' },
                }),
              ],
            }),
          ],
        }),
      ]),
    );
    mockedListPublishedPages.mockResolvedValue([publishedPage('page-deep')]);
    setParams({ categoryKey: 'sub-deep' });

    render(<ConsoleIndex />);

    await waitFor(() => expect(screen.getByText('运行控制台 / 深层菜单')).toBeInTheDocument());
    expect(screen.getByText('深层页面')).toBeInTheDocument();
    // root-level other menus do not appear
    expect(screen.queryByText('运营')).not.toBeInTheDocument();
  });

  it('空菜单空态：有页面管理权限时渲染「去菜单管理」并跳转', async () => {
    setAccess({ canConsoleRead: true, canPageRead: true });
    mockedGetConsoleMenu.mockResolvedValue(asMenu([]));
    mockedListPublishedPages.mockResolvedValue([]);
    setParams(undefined);

    render(<ConsoleIndex />);

    await waitFor(() => expect(screen.getByText('暂无菜单')).toBeInTheDocument());
    const goButton = screen.getByRole('button', { name: '去菜单管理' });
    fireEvent.click(goButton);
    expect(mockedHistoryPush).toHaveBeenCalledWith('/functions/menus');
  });

  it('空菜单空态：无页面管理权限时不给管理入口，提示联系管理员（GUX-014）', async () => {
    mockedGetConsoleMenu.mockResolvedValue(asMenu([]));
    mockedListPublishedPages.mockResolvedValue([]);
    setParams(undefined);

    render(<ConsoleIndex />);

    await waitFor(() => expect(screen.getByText('暂无菜单')).toBeInTheDocument());
    expect(screen.queryByRole('button', { name: '去菜单管理' })).not.toBeInTheDocument();
    expect(screen.getByText('如需启用页面，请联系管理员。')).toBeInTheDocument();
  });

  it('categoryKey 命中时只渲染该分类并按分类标题拼 pageTitle', async () => {
    mockedGetConsoleMenu.mockResolvedValue(mainMenu());
    mockedListPublishedPages.mockResolvedValue(mainPages());
    setParams({ categoryKey: 'catA' });

    render(<ConsoleIndex />);

    await waitFor(() => expect(screen.getByText('运行控制台 / 分类甲')).toBeInTheDocument());
    expect(screen.getByText('分类甲')).toBeInTheDocument();
    expect(screen.queryByText('字符串分类')).not.toBeInTheDocument();
    expect(screen.queryByText('Ops')).not.toBeInTheDocument();
  });

  it('categoryKey 无匹配时渲染「菜单不存在或未发布」并返回首页（GUX-014）', async () => {
    mockedGetConsoleMenu.mockResolvedValue(mainMenu());
    mockedListPublishedPages.mockResolvedValue(mainPages());
    setParams({ categoryKey: 'ghost' });

    render(<ConsoleIndex />);

    await waitFor(() => expect(screen.getByText('运行控制台 / ghost')).toBeInTheDocument());
    expect(screen.getByText('菜单不存在或未发布')).toBeInTheDocument();
    expect(
      screen.getByText('链接指向的菜单可能已被删除、尚未创建，或没有已发布页面。'),
    ).toBeInTheDocument();
    expect(screen.queryByText('分类甲')).not.toBeInTheDocument();
    // the category view's merged empty state does not appear (the menu exists and has pages, only the key does not hit)
    expect(screen.queryByTestId('console-empty-state')).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: '返回控制台首页' }));
    expect(mockedHistoryPush).toHaveBeenCalledWith('/console/home');
  });

  it('categoryKey 命中但该菜单无页面：渲染合并空态而非逐菜单占位（GUX-014）', async () => {
    mockedGetConsoleMenu.mockResolvedValue(mainMenu());
    mockedListPublishedPages.mockResolvedValue(mainPages());
    setParams({ categoryKey: 'catB' });

    render(<ConsoleIndex />);

    await waitFor(() => expect(screen.getByText('运行控制台 / catB')).toBeInTheDocument());
    // the global 2 published pages exist but are not mounted to catB -> the notMounted branch (with a count hint)
    expect(screen.getByTestId('console-empty-state')).toBeInTheDocument();
    expect(screen.getByText('页面尚未挂载到菜单')).toBeInTheDocument();
    expect(
      screen.getByText('已发布 2 个页面，但还没有挂载到任何菜单；挂载后会显示在这里。'),
    ).toBeInTheDocument();
    expect(screen.queryByText('该菜单下暂无页面')).not.toBeInTheDocument();
  });

  it('pages 返回非数组时回退空数组；menu.items 为空数组时渲染全量 Empty', async () => {
    setAccess({ canConsoleRead: true, canPageRead: true });
    mockedGetConsoleMenu.mockResolvedValue(asMenu([]));
    mockedListPublishedPages.mockResolvedValue(undefined as unknown as PublishedPageSpec[]);
    setParams(undefined);

    render(<ConsoleIndex />);

    await waitFor(() => expect(screen.getByText('0 个菜单')).toBeInTheDocument());
    expect(screen.getByText('已发布 0 个页面')).toBeInTheDocument();
    expect(screen.getByText('暂无菜单')).toBeInTheDocument();
    expect(screen.getByText('去菜单管理')).toBeInTheDocument();
    expect(
      screen.getByText(
        '请先在菜单管理中创建菜单并挂载已发布页面（页面工作台发布），然后在这里查看。',
      ),
    ).toBeInTheDocument();
  });

  it('menu 为 null 时不渲染分类 Tag，渲染全量 Empty', async () => {
    mockedGetConsoleMenu.mockResolvedValue(null as unknown as ConsoleMenuSpec);
    mockedListPublishedPages.mockResolvedValue([]);
    setParams(undefined);

    render(<ConsoleIndex />);

    await waitFor(() => expect(screen.getByText('暂无菜单')).toBeInTheDocument());
    expect(screen.queryByText(/个菜单/)).not.toBeInTheDocument();
  });

  it('全部菜单无页面且无已发布页：合并为一张空态卡，特权角色给双入口（GUX-014）', async () => {
    setAccess({ canConsoleRead: true, canPageRead: true });
    mockedGetConsoleMenu.mockResolvedValue(
      asMenu([menuItem({ key: 'catB', path: '/console/catB', children: [] })]),
    );
    mockedListPublishedPages.mockResolvedValue([]);
    setParams(undefined);

    render(<ConsoleIndex />);

    // the merged empty state replaces the per-menu placeholder (no longer one empty card per menu)
    await waitFor(() => expect(screen.getByTestId('console-empty-state')).toBeInTheDocument());
    expect(screen.getByText('暂无已发布页面')).toBeInTheDocument();
    expect(screen.queryByText('该菜单下暂无页面')).not.toBeInTheDocument();

    // privileged role: remove both the page-workbench and menu-management entries
    fireEvent.click(screen.getByRole('button', { name: '去页面工作台' }));
    expect(mockedHistoryPush).toHaveBeenCalledWith('/functions/pages');
    fireEvent.click(screen.getByRole('button', { name: '去菜单管理' }));
    expect(mockedHistoryPush).toHaveBeenCalledWith('/functions/menus');
  });

  it('全部菜单无页面但已有发布页：合并空态标注未挂载计数，只给菜单管理入口（GUX-014）', async () => {
    setAccess({ canConsoleRead: true, canPageRead: true });
    mockedGetConsoleMenu.mockResolvedValue(
      asMenu([menuItem({ key: 'catB', path: '/console/catB', children: [] })]),
    );
    mockedListPublishedPages.mockResolvedValue([publishedPage('p-1'), publishedPage('p-2')]);
    setParams(undefined);

    render(<ConsoleIndex />);

    await waitFor(() => expect(screen.getByText('页面尚未挂载到菜单')).toBeInTheDocument());
    expect(
      screen.getByText('已发布 2 个页面，但还没有挂载到任何菜单；挂载后会显示在这里。'),
    ).toBeInTheDocument();
    // published pages exist -> do not guide to the page workbench to publish, only guide to mounting
    expect(screen.queryByRole('button', { name: '去页面工作台' })).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: '去菜单管理' })).toBeInTheDocument();
  });

  it('合并空态：无页面管理权限时不给管理入口，提示联系管理员（GUX-014）', async () => {
    mockedGetConsoleMenu.mockResolvedValue(
      asMenu([menuItem({ key: 'catB', path: '/console/catB', children: [] })]),
    );
    mockedListPublishedPages.mockResolvedValue([]);
    setParams(undefined);

    render(<ConsoleIndex />);

    await waitFor(() => expect(screen.getByTestId('console-empty-state')).toBeInTheDocument());
    expect(screen.queryByRole('button', { name: '去菜单管理' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '去页面工作台' })).not.toBeInTheDocument();
    expect(screen.getByText('如需启用页面，请联系管理员。')).toBeInTheDocument();
  });

  it('加载失败（Error 实例）渲染错误 Alert 与错误消息', async () => {
    mockedGetConsoleMenu.mockRejectedValue(new Error('网络错误'));
    mockedListPublishedPages.mockResolvedValue([]);
    setParams(undefined);

    render(<ConsoleIndex />);

    await waitFor(() => expect(screen.getByText('加载失败')).toBeInTheDocument());
    expect(screen.getByText('网络错误')).toBeInTheDocument();
  });

  it('加载失败（非 Error）回退 intl 默认文案', async () => {
    mockedGetConsoleMenu.mockRejectedValue('服务端炸了');
    mockedListPublishedPages.mockResolvedValue([]);
    setParams(undefined);

    render(<ConsoleIndex />);

    await waitFor(() => expect(screen.getByText('加载失败')).toBeInTheDocument());
    expect(screen.getByText('加载控制台失败')).toBeInTheDocument();
  });

  it('卸载后 resolve 不触发状态更新（mounted 守卫-成功路径）', async () => {
    const menu = deferred<ConsoleMenuSpec>();
    mockedGetConsoleMenu.mockReturnValue(menu.promise);
    mockedListPublishedPages.mockResolvedValue([]);
    setParams({});

    const { unmount } = render(<ConsoleIndex />);
    unmount();

    await act(async () => {
      menu.resolve(asMenu([]));
    });
    expect(mockedGetConsoleMenu).toHaveBeenCalled();
  });

  it('卸载后 reject 不触发状态更新（mounted 守卫-失败路径）', async () => {
    const menu = deferred<ConsoleMenuSpec>();
    mockedGetConsoleMenu.mockReturnValue(menu.promise);
    mockedListPublishedPages.mockResolvedValue([]);
    setParams({});

    const { unmount } = render(<ConsoleIndex />);
    unmount();

    await act(async () => {
      menu.reject(new Error('late failure'));
    });
    expect(mockedGetConsoleMenu).toHaveBeenCalled();
  });
});
