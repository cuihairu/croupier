/** Console/Page (the runtime console page renderer) branch coverage.
 *
 * Coverage:
 * - missing params (params undefined / empty) stays in the loading state; a
 *   pageKey change reloads
 * - error-code parsing: 404 (both the '404' and the bare 'not found' hits),
 *   403 ('403' and non-Error reject values hitting 'forbidden' via String()),
 *   the generic error
 * - the "back to console" of the 404/403/error states and the error state's
 *   "retry" (window.location.reload)
 * - canonical redirection arbitrated by the menu tree (jumping to the
 *   canonical path when the URL's menu segment mismatches the mounted menu) /
 *   page data does not participate in canonical (spec.category no longer
 *   affects the jump)
 * - getPublishedPage returning null: PageRenderer not rendered, breadcrumb
 *   fallback
 * - no category: the breadcrumb renders no category entry
 * - the breadcrumb category title takes the menu-tree-delivered LocalizedText
 *   (humanize is only the fallback)
 * - the subtitle renders the localized description; by default the raw pageKey
 *   does not render
 * - the contract-invalidated warning: the functionId present/absent entries,
 *   the three disposition buttons (go handle / open Inbox / one-click sync
 *   Selector toggling the modal)
 * - onExecute passes through executePageBinding; the other callbacks are
 *   forwarded directly
 * - a scope switch reloads the whole page (an equal-value emit does not
 *   trigger); unmount unsubscribes
 * - the mounted guard for resolve / reject after unmount
 *
 * The canonical-redirect regression scenario (the old page must not pop back
 * after a pageKey switch) is guarded separately in page-redirect.test.tsx and
 * is not repeated here.
 */
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { history, useParams } from '@umijs/max';
import ConsolePage from './Page';
import PageRenderer from '@/components/PageRenderer';
import SelectorSyncReportModal from '@/components/SelectorSync/SelectorSyncReportModal';
import {
  cancelTask,
  executePageBinding,
  getConsoleMenu,
  getPublishedPage,
  queryApprovalStatus,
  queryTaskStatus,
} from '@/services/console';
import { getScope, subscribeScope } from '@/stores/scope';
import type { PublishedPageSpec } from '@/types/dashboard';

jest.mock('@umijs/max', () => {
  const interpolate = (msg: string, values?: Record<string, unknown>): string =>
    Object.entries(values || {}).reduce(
      (acc, [key, val]) => acc.split(`{${key}}`).join(String(val)),
      msg,
    );
  return {
    useParams: jest.fn(),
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
  getPublishedPage: jest.fn(),
  executePageBinding: jest.fn(),
  queryTaskStatus: jest.fn(),
  queryApprovalStatus: jest.fn(),
  cancelTask: jest.fn(),
}));

jest.mock('@/stores/scope', () => ({
  getScope: jest.fn(() => ({ gameId: 'game-a', env: 'dev' })),
  subscribeScope: jest.fn(),
}));

jest.mock('@/components/PageRenderer', () => ({
  __esModule: true,
  default: jest.fn(() => <div data-testid="page-renderer" />),
}));

jest.mock('@/components/SelectorSync/SelectorSyncReportModal', () => ({
  __esModule: true,
  default: jest.fn(({ open }: { open: boolean }) => (
    <div data-testid="sync-modal" data-open={String(open)} />
  )),
}));

const mockedUseParams = useParams as unknown as jest.Mock<Record<string, string> | undefined, []>;
const mockedReplace = history.replace as unknown as jest.Mock;
const mockedHistoryPush = history.push as unknown as jest.Mock;
const mockedGetPublishedPage = jest.mocked(getPublishedPage);
const mockedGetConsoleMenu = jest.mocked(getConsoleMenu);
const mockedExecutePageBinding = jest.mocked(executePageBinding);
const mockedRenderer = jest.mocked(PageRenderer);
const mockedSyncModal = jest.mocked(SelectorSyncReportModal);
const mockedSubscribeScope = jest.mocked(subscribeScope);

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

const pageSpec = (overrides: Record<string, unknown> = {}): PublishedPageSpec =>
  ({
    pageKey: 'resource--player',
    title: { 'zh-CN': '玩家管理' },
    category: { key: 'player' },
    version: 3,
    publishedAt: '2026-09-01T00:00:00Z',
    rendererSchemaVersion: 'v1',
    bindingContracts: [],
    bindings: [],
    bindingFreshness: [],
    ...overrides,
  }) as unknown as PublishedPageSpec;

function setParams(value: Record<string, string> | undefined): void {
  mockedUseParams.mockReturnValue(value);
}

/** Menu-tree fixture: player mounts resource--player (canonical
 * /console/player/resource--player); the other pageKeys are not in the tree
 * (no menu mounted -> canonical empty string, no redirect).
 * Categories and children carry LocalizedText: the breadcrumb category title
 * should take the delivered value, not the humanized key. */
function menuSpec(emptyTitle = false) {
  return {
    items: [
      {
        key: 'player',
        path: '/console/player',
        title: emptyTitle ? {} : { 'zh-CN': '玩家运营' },
        children: [
          {
            key: 'resource--player',
            path: '/console/player/resource--player',
            title: emptyTitle ? {} : { 'zh-CN': '玩家管理' },
          },
        ],
      },
    ],
  };
}

/** jsdom's location.reload cannot be overridden; a call emits
 * "Not implemented: navigation" through console.error -- a spy both mutes it
 * and counts it */
function countReloads(spy: jest.SpyInstance): number {
  return spy.mock.calls.filter((call) => String(call[0]).includes('Not implemented: navigation'))
    .length;
}

describe('Console/Page 页面渲染器', () => {
  beforeEach(() => {
    jest.resetAllMocks();
    // resetAllMocks strips the jest.fn(impl) implementations from the module factories; rebuild them here uniformly
    jest.mocked(getScope).mockReturnValue({ gameId: 'game-a', env: 'dev' });
    mockedRenderer.mockImplementation(() => <div data-testid="page-renderer" />);
    mockedSyncModal.mockImplementation(({ open }: { open: boolean }) => (
      <div data-testid="sync-modal" data-open={String(open)} />
    ));
    setParams(undefined);
    mockedGetPublishedPage.mockResolvedValue(pageSpec());
    mockedGetConsoleMenu.mockResolvedValue(menuSpec());
  });

  it('params 为 undefined 时 pageKey 为空，停留加载态且不发请求（可选链回退）', () => {
    setParams(undefined);

    const { container } = render(<ConsolePage />);

    expect(container.querySelector('.ant-spin')).toBeInTheDocument();
    expect(mockedGetPublishedPage).not.toHaveBeenCalled();
  });

  it('params 为空对象时同样停留加载态', () => {
    setParams({});

    const { container } = render(<ConsolePage />);

    expect(container.querySelector('.ant-spin')).toBeInTheDocument();
    expect(mockedGetPublishedPage).not.toHaveBeenCalled();
  });

  it('加载成功：渲染 PageRenderer、透传回调、onExecute 调 executePageBinding', async () => {
    setParams({ categoryKey: 'player', pageKey: 'resource--player' });

    render(<ConsolePage />);

    await waitFor(() => expect(screen.getByTestId('page-renderer')).toBeInTheDocument());

    expect(mockedRenderer).toHaveBeenCalledTimes(1);
    const rendererProps = mockedRenderer.mock.calls[0][0];
    expect(rendererProps.pageSpec.pageKey).toBe('resource--player');
    expect(rendererProps.onQueryStatus).toBe(queryTaskStatus);
    expect(rendererProps.onCancelTask).toBe(cancelTask);
    expect(rendererProps.onQueryApprovalStatus).toBe(queryApprovalStatus);

    // categories match: no canonical redirect
    expect(mockedReplace).not.toHaveBeenCalled();

    // onExecute's closure passes pageKey + bindingId + context through
    await act(async () => {
      await rendererProps.onExecute('binding-1', { form: { vipLevel: 3 } });
    });
    expect(mockedExecutePageBinding).toHaveBeenCalledWith('resource--player', 'binding-1', {
      form: { vipLevel: 3 },
    });

    // no contract invalidation -> no warning rendered; the sync modal stays mounted (open=false)
    expect(screen.queryByText('页面绑定的函数契约已变化，执行已被阻断')).not.toBeInTheDocument();
    expect(screen.getByTestId('sync-modal')).toHaveAttribute('data-open', 'false');
  });

  it('契约失效警示：functionId 有/无两形态 + 三个处置动作', async () => {
    setParams({ categoryKey: 'player', pageKey: 'resource--player' });
    mockedGetPublishedPage.mockResolvedValue(
      pageSpec({
        bindingFreshness: [
          {
            bindingId: 'binding-stale-1',
            functionId: 'fn-player-query',
            status: 'input_schema_stale',
            diagnostic: {
              code: 'input_schema_stale',
              severity: 'error',
              message: '诊断一',
            },
          },
          {
            bindingId: 'binding-stale-2',
            status: 'function_missing',
            diagnostic: {
              code: 'function_missing',
              severity: 'error',
              message: '诊断二',
            },
          },
        ],
      }),
    );

    render(<ConsolePage />);

    await waitFor(() =>
      expect(screen.getByText('页面绑定的函数契约已变化，执行已被阻断')).toBeInTheDocument(),
    );
    expect(screen.getByText('binding-stale-1')).toBeInTheDocument();
    expect(screen.getByText('binding-stale-2')).toBeInTheDocument();
    expect(screen.getByText('fn-player-query')).toBeInTheDocument();
    expect(screen.getByText('诊断一')).toBeInTheDocument();
    expect(screen.getByText('诊断二')).toBeInTheDocument();
    expect(screen.getByText('input_schema_stale')).toBeInTheDocument();
    expect(screen.getByText('function_missing')).toBeInTheDocument();

    // go-handle: focus targeting
    fireEvent.click(screen.getByText('前往处理（diff / 合并 / 重新发布）'));
    expect(mockedHistoryPush).toHaveBeenCalledWith('/functions/pages?focus=resource--player');

    // open Inbox: focus + inbox=1 (targets only, does not auto-open the editor)
    fireEvent.click(screen.getByText('打开 Proposal Inbox'));
    expect(mockedHistoryPush).toHaveBeenCalledWith(
      '/functions/pages?focus=resource--player&inbox=1',
    );

    // one-click sync Selector: opens the report modal; onClose closes it
    fireEvent.click(screen.getByText('一键同步 Selector'));
    expect(screen.getByTestId('sync-modal')).toHaveAttribute('data-open', 'true');
    const lastProps = mockedSyncModal.mock.calls[mockedSyncModal.mock.calls.length - 1][0];
    expect(lastProps.pageKey).toBe('resource--player');
    await act(async () => {
      lastProps.onClose();
    });
    expect(screen.getByTestId('sync-modal')).toHaveAttribute('data-open', 'false');
  });

  it('canonical 重定向：URL 菜单段与挂载菜单不一致时 replace 到菜单树规范路径', async () => {
    setParams({ categoryKey: 'wrongcat', pageKey: 'resource--player' });

    const { container } = render(<ConsolePage />);

    await waitFor(() =>
      expect(mockedReplace).toHaveBeenCalledWith('/console/player/resource--player'),
    );
    // the transitional UI during a redirect: page content not rendered
    expect(screen.queryByTestId('page-renderer')).not.toBeInTheDocument();
    expect(container.querySelector('.ant-spin')).toBeInTheDocument();
  });

  it('页面数据不参与 canonical：spec 分类与路由菜单段不符也不 replace（菜单树唯一仲裁）', async () => {
    setParams({ categoryKey: 'player', pageKey: 'resource--player' });
    // the old implementation read page.category.key and would bounce off because the spec category 'othercat' mismatched the route;
    // after menu-tree arbitration canonical only looks at the mount relation; page data is irrelevant
    mockedGetPublishedPage.mockResolvedValue(
      pageSpec({ pageKey: 'other--page', category: { key: 'othercat' } }),
    );

    const { container } = render(<ConsolePage />);

    await waitFor(() => expect(screen.getByTestId('page-renderer')).toBeInTheDocument());
    expect(mockedReplace).not.toHaveBeenCalled();
  });

  it('404（消息含 404）：渲染页面不存在并可返回控制台', async () => {
    setParams({ categoryKey: 'player', pageKey: 'resource--player' });
    mockedGetPublishedPage.mockRejectedValue(new Error('HTTP 404: nope'));

    render(<ConsolePage />);

    await waitFor(() => expect(screen.getAllByText('页面不存在').length).toBeGreaterThan(0));
    expect(screen.getByText('已发布页面 "resource--player" 未找到')).toBeInTheDocument();
    fireEvent.click(screen.getByText('返回控制台'));
    expect(mockedHistoryPush).toHaveBeenCalledWith('/console');
  });

  it('404（仅命中 not found 字样）：同样进入 not_found 分支', async () => {
    setParams({ pageKey: 'resource--player' });
    mockedGetPublishedPage.mockRejectedValue(new Error('page not found, sorry'));

    render(<ConsolePage />);

    await waitFor(() => expect(screen.getAllByText('页面不存在').length).toBeGreaterThan(0));
  });

  it('403（消息含 403）：渲染无权限并可返回控制台', async () => {
    setParams({ pageKey: 'resource--player' });
    mockedGetPublishedPage.mockRejectedValue(new Error('HTTP 403: denied'));

    render(<ConsolePage />);

    await waitFor(() => expect(screen.getAllByText('无访问权限').length).toBeGreaterThan(0));
    expect(screen.getByText('您没有权限访问此页面')).toBeInTheDocument();
    fireEvent.click(screen.getByText('返回控制台'));
    expect(mockedHistoryPush).toHaveBeenCalledWith('/console');
  });

  it('403（仅命中 forbidden 字样）：同样进入 forbidden 分支', async () => {
    setParams({ pageKey: 'resource--player' });
    mockedGetPublishedPage.mockRejectedValue(new Error('access forbidden, no code'));

    render(<ConsolePage />);

    await waitFor(() => expect(screen.getAllByText('无访问权限').length).toBeGreaterThan(0));
    expect(screen.getByText('您没有权限访问此页面')).toBeInTheDocument();
  });

  it('非 Error 拒绝值回落通用兜底文案并落入通用错误分支', async () => {
    // AUD-030: non-Error reject values no longer surface String(err) verbatim -- they fall back to the generic request-failure copy.
    setParams({ pageKey: 'resource--player' });
    mockedGetPublishedPage.mockRejectedValue(500);

    render(<ConsolePage />);

    await waitFor(() => expect(screen.getByText('请求失败')).toBeInTheDocument());
    expect(screen.getAllByText('加载失败').length).toBeGreaterThan(0);
  });

  it('通用错误：渲染重试/返回，重试触发 window.location.reload', async () => {
    const originalError = console.error;
    const errSpy = jest.spyOn(console, 'error').mockImplementation((...args: unknown[]) => {
      if (!String(args[0]).includes('Not implemented: navigation')) {
        originalError(...args);
      }
    });
    setParams({ pageKey: 'resource--player' });
    mockedGetPublishedPage.mockRejectedValue(new Error('boom'));

    render(<ConsolePage />);

    await waitFor(() => expect(screen.getByText('boom')).toBeInTheDocument());
    fireEvent.click(screen.getByText('重试'));
    expect(countReloads(errSpy)).toBe(1);
    fireEvent.click(screen.getByText('返回控制台'));
    expect(mockedHistoryPush).toHaveBeenCalledWith('/console');
    errSpy.mockRestore();
  });

  it('pageKey 变化（组件复用）触发重新加载', async () => {
    setParams({ categoryKey: 'player', pageKey: 'a--one' });
    mockedGetPublishedPage.mockResolvedValue(
      pageSpec({ pageKey: 'a--one', category: { key: 'player' } }),
    );

    const { rerender } = render(<ConsolePage />);
    await waitFor(() => expect(mockedGetPublishedPage).toHaveBeenCalledWith('a--one'));

    setParams({ categoryKey: 'mail', pageKey: 'b--two' });
    mockedGetPublishedPage.mockResolvedValue(
      pageSpec({ pageKey: 'b--two', category: { key: 'mail' } }),
    );
    rerender(<ConsolePage />);

    await waitFor(() => expect(mockedGetPublishedPage).toHaveBeenCalledWith('b--two'));
    expect(mockedReplace).not.toHaveBeenCalled();
  });

  it('getPublishedPage 返回 null：不渲染 PageRenderer，面包屑回退路由分类', async () => {
    setParams({ categoryKey: 'player', pageKey: 'resource--player' });
    mockedGetPublishedPage.mockResolvedValue(null as unknown as PublishedPageSpec);

    render(<ConsolePage />);

    await waitFor(() => expect(screen.getByTestId('sync-modal')).toBeInTheDocument());
    expect(screen.queryByTestId('page-renderer')).not.toBeInTheDocument();
    expect(mockedReplace).not.toHaveBeenCalled();
  });

  it('页面无 category 且路由无分类参数：面包屑不渲染分类项', async () => {
    setParams({ pageKey: 'bare--page' });
    mockedGetPublishedPage.mockResolvedValue(
      pageSpec({ pageKey: 'bare--page', category: undefined }),
    );

    render(<ConsolePage />);

    await waitFor(() => expect(screen.getByTestId('page-renderer')).toBeInTheDocument());
    expect(mockedReplace).not.toHaveBeenCalled();
  });

  it('副标题渲染本地化 description，raw pageKey 不进展示面', async () => {
    setParams({ categoryKey: 'player', pageKey: 'resource--player' });
    mockedGetPublishedPage.mockResolvedValue(
      pageSpec({ description: { 'zh-CN': '管理玩家数据与资产' } }),
    );

    render(<ConsolePage />);

    await waitFor(() => expect(screen.getByTestId('page-renderer')).toBeInTheDocument());
    expect(screen.getByText('管理玩家数据与资产')).toBeInTheDocument();
    expect(screen.queryByText('resource--player')).not.toBeInTheDocument();
  });

  it('description 缺省：副标题不渲染，raw pageKey 不作为兜底出现', async () => {
    setParams({ categoryKey: 'player', pageKey: 'resource--player' });

    render(<ConsolePage />);

    await waitFor(() => expect(screen.getByTestId('page-renderer')).toBeInTheDocument());
    expect(screen.queryByText('resource--player')).not.toBeInTheDocument();
  });

  it('面包屑分类标题取菜单树下发 LocalizedText，而非 humanize key', async () => {
    setParams({ categoryKey: 'player', pageKey: 'resource--player' });

    render(<ConsolePage />);

    await waitFor(() => expect(screen.getByTestId('page-renderer')).toBeInTheDocument());
    expect(screen.getByText('玩家运营')).toBeInTheDocument();
    expect(screen.queryByText('Player')).not.toBeInTheDocument();
  });

  it('菜单树分类 title 为空：面包屑回退 humanize key', async () => {
    mockedGetConsoleMenu.mockResolvedValue(menuSpec(true));
    setParams({ categoryKey: 'player', pageKey: 'resource--player' });

    render(<ConsolePage />);

    await waitFor(() => expect(screen.getByTestId('page-renderer')).toBeInTheDocument());
    expect(screen.getByText('Player')).toBeInTheDocument();
  });

  it('scope 等值 emit 不刷新、变化触发整页 reload、卸载退订', async () => {
    const originalError = console.error;
    const errSpy = jest.spyOn(console, 'error').mockImplementation((...args: unknown[]) => {
      if (!String(args[0]).includes('Not implemented: navigation')) {
        originalError(...args);
      }
    });
    const unsub = jest.fn();
    mockedSubscribeScope.mockImplementation(() => unsub);
    setParams({ categoryKey: 'player', pageKey: 'resource--player' });

    const { unmount } = render(<ConsolePage />);
    await waitFor(() => expect(screen.getByTestId('page-renderer')).toBeInTheDocument());

    const listener = mockedSubscribeScope.mock.calls[0][0];
    expect(getScope()).toEqual({ gameId: 'game-a', env: 'dev' });

    // an equal-value emit (the login flow's setScope-twice form): no reload
    await act(async () => {
      listener({ gameId: 'game-a', env: 'dev' });
    });
    expect(countReloads(errSpy)).toBe(0);

    // the scope actually changed: a full-page reload
    await act(async () => {
      listener({ gameId: 'game-b', env: 'dev' });
    });
    expect(countReloads(errSpy)).toBe(1);

    unmount();
    expect(unsub).toHaveBeenCalled();
    errSpy.mockRestore();
  });

  it('卸载后 resolve 不触发状态更新（mounted 守卫-成功路径）', async () => {
    const pending = deferred<PublishedPageSpec>();
    mockedGetPublishedPage.mockReturnValue(pending.promise);
    setParams({ pageKey: 'resource--player' });

    const { unmount } = render(<ConsolePage />);
    await waitFor(() => expect(mockedGetPublishedPage).toHaveBeenCalled());
    unmount();

    await act(async () => {
      pending.resolve(pageSpec());
    });
    expect(mockedGetPublishedPage).toHaveBeenCalledTimes(1);
  });

  it('卸载后 reject 不触发状态更新（mounted 守卫-失败路径）', async () => {
    const pending = deferred<PublishedPageSpec>();
    mockedGetPublishedPage.mockReturnValue(pending.promise);
    setParams({ pageKey: 'resource--player' });

    const { unmount } = render(<ConsolePage />);
    await waitFor(() => expect(mockedGetPublishedPage).toHaveBeenCalled());
    unmount();

    await act(async () => {
      pending.reject(new Error('late failure'));
    });
    expect(mockedGetPublishedPage).toHaveBeenCalledTimes(1);
  });

  it('getConsoleMenu 失败：走 catch 分支放弃 canonical 仲裁，不影响页面渲染', async () => {
    mockedGetConsoleMenu.mockRejectedValue(new Error('menu net'));
    setParams({ categoryKey: 'player', pageKey: 'resource--player' });

    render(<ConsolePage />);

    await waitFor(() => expect(mockedGetConsoleMenu).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(screen.getByTestId('page-renderer')).toBeInTheDocument());
    // menu missing -> canonical empty string -> no redirect; the breadcrumb category falls back to the humanized key
    expect(mockedReplace).not.toHaveBeenCalled();
    expect(screen.getByText('Player')).toBeInTheDocument();
  });

  it('契约失效（bindingFreshness 非空）：onExecute 抛错阻断执行', async () => {
    setParams({ categoryKey: 'player', pageKey: 'resource--player' });
    mockedGetPublishedPage.mockResolvedValue(
      pageSpec({
        bindingFreshness: [
          {
            bindingId: 'binding-stale-1',
            functionId: 'fn-player-query',
            status: 'input_schema_stale',
            diagnostic: {
              code: 'input_schema_stale',
              severity: 'error',
              message: '诊断一',
            },
          },
        ],
      }),
    );

    render(<ConsolePage />);

    await waitFor(() => expect(screen.getByTestId('page-renderer')).toBeInTheDocument());
    const rendererProps = mockedRenderer.mock.calls[0][0];
    await expect(rendererProps.onExecute('binding-stale-1', { form: {} })).rejects.toThrow(
      /执行已被阻断/,
    );
    expect(mockedExecutePageBinding).not.toHaveBeenCalled();
  });
});
