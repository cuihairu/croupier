/**
 * ThemeSync theme-activation regression: when either the theme preset or the
 * resolved light/dark changes, push the corresponding algorithm/tokens to
 * useAntdConfigSetter (antd component re-skinning) and sync the static-method
 * config (ConfigProvider.config -- message/notification/Modal.confirm live
 * outside the React tree). The algorithm is always passed as the full-length
 * array; toggling back and forth leaves no stale algorithm. Also pushes the
 * ProLayout shell tokens (navTheme/sider/header/bgLayout) into the layout
 * runtime config via setInitialState (defaultSettings is statically light;
 * not pushing on dark would leak a light shell).
 */
import React from 'react';
import { act, render } from '@testing-library/react';
import { theme as antdTheme } from 'antd';

const setAntdConfig = jest.fn();
const setInitialState = jest.fn();
// mirrors the umi template's shape: useAntdConfigSetter returns a wrapper with a fresh reference on every render
// (created inline inside AntdProvider, not memoized). By default it forwards to a shared spy; the regression case
// points the implementation at the "a push triggers an upstream re-render" shape (see the infinite-loop case).
let setterImpl: (...args: unknown[]) => void = (...args: unknown[]) =>
  void setAntdConfig(...(args as Parameters<typeof setAntdConfig>));
jest.mock('@umijs/max', () => ({
  useAntdConfigSetter:
    () =>
    (...args: unknown[]) =>
      setterImpl(...args),
  useModel: () => ({ setInitialState }),
}));

import { ConfigProvider } from 'antd';
import { ThemeSync } from '../index';
import { setThemePreset, setThemePref } from '@/utils/themeMode';

// setupTests' localStorage is a stateless jest.fn stub; the toggling assertions need real read/write semantics
const storageBacking = new Map<string, string>();
Object.defineProperty(window, 'localStorage', {
  value: {
    getItem: (k: string) => (storageBacking.has(k) ? (storageBacking.get(k) ?? null) : null),
    setItem: (k: string, v: string) => void storageBacking.set(k, v),
    removeItem: (k: string) => void storageBacking.delete(k),
    clear: () => storageBacking.clear(),
  },
  writable: true,
  configurable: true,
});

const staticConfigSpy = jest.spyOn(ConfigProvider, 'config').mockImplementation(() => {});

beforeEach(() => {
  window.localStorage.clear();
  document.documentElement.removeAttribute('data-theme');
  document.documentElement.removeAttribute('data-preset');
  setAntdConfig.mockClear();
  setInitialState.mockClear();
  staticConfigSpy.mockClear();
  setterImpl = (...args: unknown[]) =>
    void setAntdConfig(...(args as Parameters<typeof setAntdConfig>));
});

/** Take the setter's most recent updater and apply it to the given prev to inspect the result */
function applyLastUpdate(prev: Record<string, unknown>) {
  const last = setAntdConfig.mock.calls[setAntdConfig.mock.calls.length - 1];
  const updater = last[0] as (p: Record<string, unknown>) => Record<string, unknown>;
  return updater(prev);
}

/** Take setInitialState's most recent updater and apply it to the given prev to inspect the result */
function applyLastStateUpdate(prev: Record<string, unknown>) {
  const last = setInitialState.mock.calls[setInitialState.mock.calls.length - 1];
  const updater = last[0] as (p: Record<string, unknown>) => Record<string, unknown>;
  return updater(prev);
}

describe('ThemeSync', () => {
  it('默认（blue 亮色）：推送 defaultAlgorithm + 拂晓蓝主色，并同步静态配置', () => {
    render(<ThemeSync />);
    expect(setAntdConfig).toHaveBeenCalledTimes(1);
    const merged = applyLastUpdate({ theme: { token: { borderRadius: 8 } } });
    expect(merged.theme.algorithm).toEqual([antdTheme.defaultAlgorithm]);
    expect(merged.theme.token.colorPrimary).toBe('#1677ff');
    // the existing token (config.ts's borderRadius) is not wiped
    expect(merged.theme.token.borderRadius).toBe(8);
    expect(staticConfigSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        theme: expect.objectContaining({ algorithm: [antdTheme.defaultAlgorithm] }),
      }),
    );
  });

  it('墨粉套切到暗色：darkAlgorithm + 提亮色板；再切回亮色不残留 dark', () => {
    render(<ThemeSync />);
    act(() => {
      setThemePreset('inkpink');
    });
    expect(applyLastUpdate({ theme: {} }).theme.token.colorPrimary).toBe('#93394d');

    act(() => {
      setThemePref('dark');
    });
    let merged = applyLastUpdate({ theme: {} });
    expect(merged.theme.algorithm).toEqual([antdTheme.darkAlgorithm]);
    // the dark primary color stepped down to #b8556b: the original #cf6a82 solid button with white text at 4.44:1 missed AA
    expect(merged.theme.token.colorPrimary).toBe('#b8556b');

    act(() => {
      setThemePref('light');
    });
    merged = applyLastUpdate({ theme: {} });
    expect(merged.theme.algorithm).toEqual([antdTheme.defaultAlgorithm]);
  });

  it('同明暗换主题套：blue↔inkpink 主色切换，algorithm 不变', () => {
    render(<ThemeSync />);
    act(() => {
      setThemePreset('inkpink');
    });
    expect(applyLastUpdate({ theme: {} }).theme.token.colorPrimary).toBe('#93394d');

    act(() => {
      setThemePreset('blue');
    });
    expect(applyLastUpdate({ theme: {} }).theme.token.colorPrimary).toBe('#1677ff');
    const merged = applyLastUpdate({ theme: { token: { borderRadius: 8 } } });
    expect(merged.theme.algorithm).toEqual([antdTheme.defaultAlgorithm]);
  });

  it('壳层 token 随明暗切换推进 initialState.settings（ProLayout 暗色不漏亮壳）', () => {
    render(<ThemeSync />);
    // the default blue light theme: settings gets the light shell; existing fields like title are kept
    let settings = applyLastStateUpdate({
      settings: { title: 'Croupier', token: { legacy: true } },
    }).settings as Record<string, unknown>;
    expect(settings.navTheme).toBe('light');
    expect(settings.title).toBe('Croupier');
    let token = settings.token as Record<string, unknown>;
    expect(token.bgLayout).toBe('#f3f5f7');
    expect((token.sider as Record<string, unknown>).colorTextMenu).toBe('#4b5563');

    act(() => {
      setThemePref('dark');
    });
    settings = applyLastStateUpdate({
      settings: { title: 'Croupier', token: { legacy: true } },
    }).settings as Record<string, unknown>;
    expect(settings.navTheme).toBe('realDark');
    token = settings.token as Record<string, unknown>;
    expect(token.bgLayout).toBe('#1a1a2e');
    // stale token fields do not linger: the whole object is replaced, no deep merge
    expect((token.sider as Record<string, unknown>).colorTextMenu).toBe(
      'rgba(255, 255, 255, 0.65)',
    );
    expect(token.legacy).toBeUndefined();

    act(() => {
      setThemePref('light');
    });
    settings = applyLastStateUpdate({ settings: {} }).settings as Record<string, unknown>;
    expect(settings.navTheme).toBe('light');
    expect(
      ((settings.token as Record<string, unknown>).sider as Record<string, unknown>).colorTextMenu,
    ).toBe('#4b5563');
  });

  it('墨粉套亮色壳层 colorPrimary 换 #93394d，暗色换 #b8556b', () => {
    render(<ThemeSync />);
    act(() => {
      setThemePreset('inkpink');
    });
    let settings = applyLastStateUpdate({ settings: {} }).settings as Record<string, unknown>;
    expect(settings.colorPrimary).toBe('#93394d');
    act(() => {
      setThemePref('dark');
    });
    settings = applyLastStateUpdate({ settings: {} }).settings as Record<string, unknown>;
    expect(settings.colorPrimary).toBe('#b8556b');
    expect(settings.navTheme).toBe('realDark');
  });

  it('setter 引用不稳定且推送触发上层重渲染：不陷入无限循环（线上白屏回归）', () => {
    // simulate AntdProvider's real shape: a fresh setter reference per render, and a push immediately triggers
    // an upstream state update (a re-render). The old implementation put the unstable setter in the effect deps,
    // producing "push -> re-render -> new reference -> push again" until React throws Maximum update
    // depth exceeded and unmounts the whole tree (the production site-wide blank page).
    let renderCount = 0;
    const Harness: React.FC = () => {
      const [, bump] = React.useReducer((c: number) => c + 1, 0);
      renderCount += 1;
      setterImpl = () => {
        setAntdConfig();
        bump();
      };
      return <ThemeSync />;
    };
    const { unmount } = render(<Harness />);
    expect(renderCount).toBe(2); // one round from the first render + the first push
    expect(setAntdConfig).toHaveBeenCalledTimes(1);
    unmount();
  });
});
