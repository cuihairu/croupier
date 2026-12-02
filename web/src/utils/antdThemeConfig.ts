/**
 * antd ConfigProvider theme: theme preset (preset) x resolved light/dark = four sets.
 *
 * - blue (Dawn Blue, factory default): only colorPrimary is given, the rest of the tokens use
 *   antd 6 defaults (#1677ff seed derives hover/active, dark is brightened by darkAlgorithm)
 *   - i.e. the original default look before the "croupier ink pink" change;
 * - inkpink (Croupier Ink Pink, optionally kept): both token sets share the CSS variables of
 *   docs/.vitepress/theme/custom.css and global.less:
 *   light #93394d series buttons + ink-black body text #262626; dark #b8556b series (the old #cf6a82
 *   solid button with white text was 4.44:1, short of AA, stepped down on 2026-11-12).
 *
 * Contrast red line: body text / button / link combinations are always >=4.5:1 (axe color-contrast
 * serious is a hard CI gate). The antd 6 default palette misses in several places (#1677ff solid
 * button and link 4.1:1, placeholder 1.8:1, dark link 3.55:1, dark danger 3.85:1), so each group is
 * overridden explicitly here; the brand seed (menu selection / charts / SVG accent) stays untouched.
 *
 * Two consumers: the antd runtime export in app.tsx (correct from the first frame) and <ThemeSync>
 * (live push on switch). algorithm is always passed a full-length array (one default/dark) -
 * useAntdConfigSetter merges by index internally, so switching back to light overrides cleanly.
 */
import { theme as antdTheme, type ThemeConfig } from 'antd';
import type { ThemePreset, ResolvedTheme } from './themeMode';

export const blueLightAntdTheme: ThemeConfig = {
  algorithm: [antdTheme.defaultAlgorithm],
  token: {
    colorPrimary: '#1677ff',
    // Link text on white: antd default colorLink follows seed #1677ff at only 4.1:1
    // (axe color-contrast serious; the dark-mode sweep proved inline links in the menu tree are
    // exactly this pair; light is a latent violation when the tree is not rendered); blue-7 gives >=6:1
    colorLink: '#0958d9',
    // antd default placeholder #bfbfbf on white is 1.8:1, far below 4.5:1 (resource
    // directory "select category" CI evidence 2026-11-12); gray-7 gives >=6.4:1
    colorTextPlaceholder: '#595959',
    // antd default #8c8c8c on white is 3.3:1, short of 4.5:1 for 14px body text (axe
    // color-contrast serious); gray-7 gives >=7:1. antd 6's
    // Typography.Text secondary / Empty description consume
    // colorTextDescription (default rgba(0,0,0,0.45)~#8c8c8c), stepped up in the same batch
    colorTextSecondary: '#595959',
    colorTextDescription: '#595959',
  },
  components: {
    Button: {
      // Solid primary button with white text on #1677ff is only 4.1:1; step down to blue-7 >=6:1
      // within the button scope, while the global brand seed (menu selection / charts / SVG accent) keeps #1677ff
      colorPrimary: '#0958d9',
      // danger link text antd default #ff4d4f on white is only 3.26:1 (menu tree delete,
      // local evidence 2026-11-12); red-7 gives link/solid (white text) both >=5.5:1
      colorError: '#cf1322',
    },
    Menu: {
      // Expanded submenu title defaults to colorPrimary (#1677ff on #e7edf4 is only 3.5:1);
      // menu item text is owned by ProLayout sider tokens, so this only fills the submenu title gap
      subMenuItemSelectedColor: '#0f172a',
    },
  },
};

export const blueDarkAntdTheme: ThemeConfig = {
  algorithm: [antdTheme.darkAlgorithm],
  token: {
    colorPrimary: '#1677ff',
    // Dark link antd default #1668dc on #141414 is only 3.55:1 (menu tree edit / add
    // submenu CI evidence 2026-11-12). Note the antd6 dark algorithm re-runs palette
    // derivation on hex seeds: #4096ff actually renders as #3983dc (only 4.24:1 on the
    // ink-pink dark container, local probe evidence); use blue-4 #69b1ff as the seed,
    // which renders #5c99dc and reaches >=5.4:1 on both dark backgrounds
    colorLink: '#69b1ff',
    // Dark placeholder defaults to rgba(255,255,255,0.25), ~2.5:1 composed; raised to
    // 0.62 it is >=6.6:1 (keeps a level below secondary 0.72 while both pass AA)
    colorTextPlaceholder: 'rgba(255, 255, 255, 0.62)',
    // antd default dark secondary rgba(235,235,245,0.58) on dark cards is ~4:1;
    // raised to 0.72 it is >=7.5:1 (colorTextDescription stepped up for the same reason)
    colorTextSecondary: 'rgba(255, 255, 255, 0.72)',
    colorTextDescription: 'rgba(255, 255, 255, 0.72)',
  },
  components: {
    Button: {
      // Dark danger link text antd default #dc4446 on dark backgrounds is 3.85~4.35:1
      // (menu tree delete CI evidence 2026-11-12); raised to the dark red it is >=5.4:1. Side effect: the danger
      // solid button background lightens with it, so dangerColor switches to dark red text to keep the pair >=5.8:1
      // (antd default white text on #dc4446 is only 4.24:1, already short of AA)
      colorError: '#e8706d',
      dangerColor: '#2a1215',
    },
    Menu: {
      subMenuItemSelectedColor: 'rgba(255, 255, 255, 0.92)',
    },
  },
};

export const inkPinkLightAntdTheme: ThemeConfig = {
  algorithm: [antdTheme.defaultAlgorithm],
  token: {
    colorPrimary: '#93394d',
    colorPrimaryHover: '#b8556b',
    colorPrimaryActive: '#7a2b3e',
    colorPrimaryTextHover: '#b8556b',
    // Link follows the ink-pink brand color (same source as the docs site --vp-c-brand-1): without
    // this antd falls back to default blue #1677ff at only 4.1:1 on white (menu tree edit / add
    // submenu local evidence 2026-11-12); #93394d on white is 7.16:1
    colorLink: '#93394d',
    colorText: '#262626',
    // Same as blueLight: antd default placeholder #bfbfbf on white is 1.8:1, raised to gray-7
    colorTextPlaceholder: '#595959',
    colorTextSecondary: '#595959',
    colorTextDescription: '#595959',
    colorBgLayout: '#f3f5f7',
    colorBgContainer: 'rgba(255, 255, 255, 0.9)',
    colorBorder: '#e6eaf0',
  },
  components: {
    Button: {
      // Same as blueLight: danger link text #ff4d4f on white is 3.26:1, step down to red-7
      colorError: '#cf1322',
    },
    Menu: {
      // Same source as global.less --menu-selected-text: the darker ink pink on pink reaches 7:1
      subMenuItemSelectedColor: '#7a2b3e',
    },
  },
};

export const inkPinkDarkAntdTheme: ThemeConfig = {
  algorithm: [antdTheme.darkAlgorithm],
  token: {
    // The old dark primary #cf6a82 with white text (composed bg #b35d72) was only 4.44:1, half a step short of AA
    // (CI evidence 2026-11-12 contrast sweep); the seed was stepped down to #b8556b, and after the antd6 dark
    // palette re-derives it actually renders #9f4b5e, measured 5.77:1 with white text; active steps down one
    // more level with it (hover/active explicit values skip derivation and render as set)
    colorPrimary: '#b8556b',
    colorPrimaryHover: '#e58aa0',
    colorPrimaryActive: '#a53f5c',
    colorPrimaryTextHover: '#e58aa0',
    colorText: 'rgba(255, 255, 255, 0.87)',
    // Same as blueDark: the link does not follow the pink primary (antd derived blue on ink-blue is 3.14:1),
    // the placeholder composes to ~2.3:1 by default, overridden in the same batch; seed #69b1ff renders through
    // the dark palette as #5c99dc (antd6 re-derives hex seeds), >=5.4:1 on ink-blue
    colorLink: '#69b1ff',
    colorTextPlaceholder: 'rgba(255, 255, 255, 0.62)',
    colorTextSecondary: 'rgba(255, 255, 255, 0.72)',
    colorTextDescription: 'rgba(255, 255, 255, 0.72)',
    colorBgLayout: '#1a1a2e',
    colorBgContainer: 'rgba(30, 30, 50, 0.92)',
    colorBorder: 'rgba(255, 255, 255, 0.14)',
  },
  components: {
    Button: {
      // Same as blueDark: danger links/text brightened to pass AA, solid switched to dark red text to keep the pair
      colorError: '#e8706d',
      dangerColor: '#2a1215',
    },
    Menu: {
      subMenuItemSelectedColor: 'rgba(255, 255, 255, 0.92)',
    },
  },
};

export function getAntdThemeConfig(preset: ThemePreset, resolved: ResolvedTheme): ThemeConfig {
  if (preset === 'inkpink')
    return resolved === 'dark' ? inkPinkDarkAntdTheme : inkPinkLightAntdTheme;
  return resolved === 'dark' ? blueDarkAntdTheme : blueLightAntdTheme;
}

/** Primary hex of the theme preset (used for non-CSS cases: SVG attributes / chart series colors / Tag color) */
export function getPresetAccent(preset: ThemePreset): string {
  return preset === 'inkpink' ? '#93394d' : '#1677ff';
}
