import {
  buildConsolePagePath,
  buildMenuFromConsoleSpec,
  resolveConsolePageCanonicalPath,
  resolveLocalizedText,
} from '@/utils/consoleMenu';
import type { ConsoleMenuSpec, PublishedPageSpec } from '@/types/dashboard';

describe('console menu model', () => {
  it('从 ConsoleMenuSpec 注入运行控制台动态菜单且禁用 locale key', () => {
    const defaultMenu = [
      {
        key: '/console',
        path: '/console',
        name: 'ControlConsole',
        children: [
          {
            key: '/console/home',
            path: '/console/home',
            name: 'ConsoleHome',
          },
        ],
      },
      {
        key: '/system/functions',
        path: '/system/functions',
        name: 'FunctionsAndPages',
      },
    ];
    const spec: ConsoleMenuSpec = {
      items: [
        {
          key: 'player',
          path: '/console/player',
          title: { 'zh-CN': '玩家', 'en-US': 'Player' },
          locale: false,
          children: [
            {
              key: 'player.ban',
              path: '/console/player/player.ban',
              title: { 'zh-CN': '封禁玩家', 'en-US': 'Ban Player' },
              locale: false,
            },
          ],
        },
      ],
    };

    const menu = buildMenuFromConsoleSpec(defaultMenu, spec, 'zh-CN');
    const consoleRoot = menu.find((item) => item.path === '/console');
    const dynamicCategory = consoleRoot?.children?.find((item) => item.path === '/console/player');
    const dynamicPage = dynamicCategory?.children?.find(
      (item) => item.path === '/console/player/player.ban',
    );

    expect(consoleRoot?.children?.map((item) => item.path)).toEqual([
      '/console/home',
      '/console/player',
    ]);
    expect(dynamicCategory?.name).toBe('玩家');
    expect(dynamicCategory?.locale).toBe(false);
    expect(dynamicPage?.name).toBe('封禁玩家');
    expect(dynamicPage?.locale).toBe(false);
  });

  it('空的已发布菜单不会回退到静态 Console 页面', () => {
    const menu = buildMenuFromConsoleSpec(
      [
        {
          key: '/console',
          path: '/console',
          name: 'ControlConsole',
          children: [
            { key: '/console/home', path: '/console/home', name: 'ConsoleHome' },
            { key: '/console/legacy', path: '/console/legacy', name: 'LegacyConsolePage' },
          ],
        },
      ],
      { items: [] },
      'zh-CN',
    );

    expect(menu[0].children?.map((item) => item.path)).toEqual(['/console/home']);
  });

  it('按语言回退解析动态菜单标题', () => {
    expect(resolveLocalizedText({ 'en-US': 'Mail' }, 'zh-CN', 'mail')).toBe('Mail');
    expect(resolveLocalizedText({ 'zh-CN': '邮件' }, 'en-US', 'mail')).toBe('邮件');
    expect(resolveLocalizedText({}, 'zh-CN', 'mail')).toBe('mail');
  });

  it('根据菜单树生成规范页面路径（menu_items 驱动仲裁）', () => {
    const page: PublishedPageSpec = {
      pageKey: 'player.ban',
      type: 'operation',
      title: { 'zh-CN': '封禁玩家' },
      operation: {
        form: {
          jsonSchema: {
            type: 'object',
            properties: {},
          },
        },
      },
      bindings: [],
      version: 1,
      publishedAt: '2026-07-29T00:00:00Z',
      rendererSchemaVersion: 'page-spec:1',
      bindingContracts: [],
    };
    const menu: ConsoleMenuSpec = {
      items: [
        {
          key: 'player ops',
          path: '/console/player%20ops',
          title: { 'zh-CN': '玩家运营' },
          children: [{ key: 'player.ban', path: '/console/player%20ops/player.ban', title: {} }],
        },
      ],
    };

    expect(page.pageKey).toBe('player.ban');
    expect(buildConsolePagePath('player ops', 'player.ban')).toBe(
      '/console/player%20ops/player.ban',
    );
    // the page is mounted in the menu tree -> the canonical path is decided by the mounting menu (a redirect when the URL segment differs)
    expect(resolveConsolePageCanonicalPath(menu, 'player.ban')).toBe(
      '/console/player%20ops/player.ban',
    );
    // the page has no menu mount -> an empty string (a direct URL does not redirect)
    expect(resolveConsolePageCanonicalPath(menu, 'unmounted.page')).toBe('');
  });
});
