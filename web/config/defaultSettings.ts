import type { ProLayoutProps } from '@ant-design/pro-components';
import type { ThemePreset, ResolvedTheme } from '../src/utils/themeMode';

/**
 * @name
 * pro-layout static shell tokens keep the neutral default (dawn blue look); the accent colors of the
 * theme presets (default blue / dealer ink pink) are taken over at runtime by global.less CSS variables
 * (html[data-preset] scope) and antd tokens pushed by <ThemeSync>, so no brand color is pinned here.
 */
const Settings: ProLayoutProps & {
  pwa?: boolean;
  logo?: string;
} = {
  navTheme: 'light',
  // dawn blue (antd 6 default seed color)
  colorPrimary: '#1677ff',
  layout: 'mix',
  contentWidth: 'Fluid',
  fixedHeader: true,
  fixSiderbar: true,
  siderWidth: 232,
  colorWeak: false,
  title: 'Croupier',
  pwa: true,
  logo: '/logo.svg',
  iconfontUrl: '',
  token: layoutTokenFor('blue', 'light').token,
};

/**
 * ProLayout shell (sider/header/bgLayout/colorPrimary) tokens keyed by theme preset x active
 * light/dark. The static values in defaultSettings are the light defaults; if the shell still
 * ate static light tokens in dark mode, the sidebar/header text #4b5563/#0f172a on a dark
 * background would violate contrast (axe color-contrast critical/serious family), so the runtime
 * must swap tokens by the active theme.
 *
 * Two consumers (same shape as getAntdThemeConfig):
 * - app.tsx getInitialState: first frame takes the startup theme so ProLayout does not flash a light shell;
 * - <ThemeSync>: pushes layout runtime config through setInitialState on toggle.
 *
 * Colors pass WCAG AA (menu/title 14px body >=4.5:1): light #0f172a/#4b5563 family, and dark
 * rgba(255,255,255,.65~.92) on #1f1f33/#1a1a2e all >=6:1.
 */
export function layoutTokenFor(
  preset: ThemePreset,
  resolved: ResolvedTheme,
): Pick<ProLayoutProps, 'navTheme' | 'colorPrimary' | 'token'> {
  if (resolved === 'dark') {
    return {
      // ProLayout navTheme accepts light | realDark (no 'dark')
      navTheme: 'realDark',
      // Same source as the antd side (antdThemeConfig): dark primary #b8556b (the old #cf6a82
      // composed 4.44:1 with white on solid buttons once ProLayout injected it into the content-area
      // ConfigProvider, below AA; stepped down together with the antd token on 2026-11-12)
      colorPrimary: preset === 'inkpink' ? '#b8556b' : '#1668dc',
      token: {
        bgLayout: '#1a1a2e',
        sider: {
          colorMenuBackground: '#1f1f33',
          colorTextMenu: 'rgba(255, 255, 255, 0.65)',
          colorTextMenuActive: 'rgba(255, 255, 255, 0.88)',
          colorTextMenuSelected: 'rgba(255, 255, 255, 0.92)',
          colorBgMenuItemSelected: 'rgba(255, 255, 255, 0.1)',
          colorBgMenuItemHover: 'rgba(255, 255, 255, 0.06)',
        },
        header: {
          colorBgHeader: 'rgba(26, 26, 46, 0.92)',
          colorHeaderTitle: 'rgba(255, 255, 255, 0.88)',
          colorTextMenu: 'rgba(255, 255, 255, 0.65)',
          colorTextMenuSecondary: 'rgba(255, 255, 255, 0.55)',
          colorTextRightActionsItem: 'rgba(255, 255, 255, 0.65)',
          heightLayoutHeader: 60,
        },
        pageContainer: {
          colorBgPageContainer: 'transparent',
          paddingInlinePageContainerContent: 20,
          paddingBlockPageContainerContent: 16,
        },
      },
    };
  }
  return {
    navTheme: 'light',
    colorPrimary: preset === 'inkpink' ? '#93394d' : '#1677ff',
    token: {
      bgLayout: '#f3f5f7',
      sider: {
        colorMenuBackground: '#fbfbfa',
        colorTextMenu: '#4b5563',
        colorTextMenuActive: '#0f172a',
        // Selected-state text pinned dark: without it ProLayout falls back to colorPrimary (on the
        // light base, #1677ff/#93394d on #e7edf4 is only ~3.5:1, under the 4.5:1 needed for 14px body)
        colorTextMenuSelected: '#0f172a',
        colorBgMenuItemSelected: '#e7edf4',
        colorBgMenuItemHover: '#eef2f6',
      },
      header: {
        colorBgHeader: 'rgba(255,255,255,0.92)',
        colorHeaderTitle: '#0f172a',
        colorTextMenu: '#4b5563',
        colorTextMenuSecondary: '#6b7280',
        colorTextRightActionsItem: '#4b5563',
        heightLayoutHeader: 60,
      },
      pageContainer: {
        colorBgPageContainer: 'transparent',
        paddingInlinePageContainerContent: 20,
        paddingBlockPageContainerContent: 16,
      },
    },
  };
}

export default Settings;
