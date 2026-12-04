import { render, waitFor } from '@testing-library/react';
import { useParams, history } from '@umijs/max';
import ConsolePage from './Page';

// canonical-redirect regression: the canonical is arbitrated by the menu tree (the
// menu_items-driven ConsoleMenuSpec) -- when the URL's categoryKey segment disagrees with the page's mount menu, jump to the canonical path;
// after a pageKey switch (the same-route component does not remount) the new page must not be bounced back to the previous page
// (the production bug: after opening /console/player/resource--player, every other mount page
// was bounced back to that page by history.replace).

jest.mock('@umijs/max', () => ({
  useParams: jest.fn(),
  useIntl: () => ({ locale: 'zh-CN', formatMessage: (o: { id: string }) => o.id }),
  FormattedMessage: ({ defaultMessage }) => defaultMessage,
  history: { replace: jest.fn(), push: jest.fn() },
  useModel: () => ({}),
}));

jest.mock('@/services/console', () => ({
  getConsoleMenu: jest.fn(),
  getPublishedPage: jest.fn(),
  executePageBinding: jest.fn(),
  queryTaskStatus: jest.fn(),
  queryApprovalStatus: jest.fn(),
  cancelTask: jest.fn(),
}));

jest.mock('@/stores/scope', () => ({
  getScope: () => ({ gameId: 'g', env: 'dev' }),
  subscribeScope: () => () => {},
}));

jest.mock('@/components/PageRenderer', () => ({
  __esModule: true,
  default: () => <div data-testid="page-renderer" />,
}));

import { getConsoleMenu, getPublishedPage } from '@/services/console';

const mockedUseParams = useParams as unknown as jest.Mock;
const mockedReplace = history.replace as jest.Mock;
const mockedGet = getPublishedPage as jest.Mock;
const mockedGetMenu = getConsoleMenu as unknown as jest.Mock;

function playerSpec() {
  return { pageKey: 'resource--player', category: { key: 'player' }, title: {} };
}

/** The menu-tree fixture: player mounts resource--player, mail mounts operation--mail-send */
function menuSpec() {
  return {
    items: [
      {
        key: 'player',
        path: '/console/player',
        title: {},
        children: [
          { key: 'resource--player', path: '/console/player/resource--player', title: {} },
        ],
      },
      {
        key: 'mail',
        path: '/console/mail',
        title: {},
        children: [
          { key: 'operation--mail-send', path: '/console/mail/operation--mail-send', title: {} },
        ],
      },
    ],
  };
}

describe('ConsolePage canonical 重定向守卫', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockedGetMenu.mockResolvedValue(menuSpec());
  });

  it('URL 菜单段与页面挂载菜单不一致时重定向到菜单树规范路径', async () => {
    mockedUseParams.mockReturnValue({ categoryKey: 'wrongcat', pageKey: 'resource--player' });
    mockedGet.mockResolvedValue(playerSpec());
    render(<ConsolePage />);
    await waitFor(() =>
      expect(mockedReplace).toHaveBeenCalledWith('/console/player/resource--player'),
    );
  });

  it('页面未挂任何菜单（canonical 为空串）时不重定向，直达 URL 正常渲染', async () => {
    mockedUseParams.mockReturnValue({ categoryKey: 'legacy', pageKey: 'orphan.page' });
    mockedGet.mockResolvedValue({ pageKey: 'orphan.page', title: {} });
    render(<ConsolePage />);
    await waitFor(() => expect(mockedGet).toHaveBeenCalledWith('orphan.page'));
    await new Promise((r) => setTimeout(r, 30));
    expect(mockedReplace).not.toHaveBeenCalled();
  });

  it('pageKey 切换后旧 page 不得把新页面弹回旧页（回归）', async () => {
    mockedUseParams.mockReturnValue({ categoryKey: 'player', pageKey: 'resource--player' });
    let resolveSecond: (v: unknown) => void = () => {};
    mockedGet.mockImplementation((key: string) => {
      if (key === 'resource--player') return Promise.resolve(playerSpec());
      // the new page's request hangs: simulating the slow-load window -- the old bug bounced back right inside this window.
      return new Promise((resolve) => {
        resolveSecond = resolve;
      });
    });

    const { rerender } = render(<ConsolePage />);
    await waitFor(() => expect(mockedGet).toHaveBeenCalledWith('resource--player'));

    // the user clicks another mount page: params change, the component is reused (the same route pattern).
    mockedUseParams.mockReturnValue({
      categoryKey: 'mail',
      pageKey: 'operation--mail-send',
    });
    rerender(<ConsolePage />);

    // inside the slow-load window: no replace pointing at the old page may appear.
    await new Promise((r) => setTimeout(r, 50));
    expect(mockedReplace).not.toHaveBeenCalledWith('/console/player/resource--player');

    // the new page's data arrives (mail agrees with the menu tree's canonical): no redirect needed.
    resolveSecond({
      pageKey: 'operation--mail-send',
      title: {},
    });
    await waitFor(() => expect(mockedGet).toHaveBeenCalledWith('operation--mail-send'));
    await new Promise((r) => setTimeout(r, 30));
    expect(mockedReplace).not.toHaveBeenCalled();
  });
});
