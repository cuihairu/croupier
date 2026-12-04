/**
 * Settings page theme item (AppearanceTab) regression (two dimensions:
 * theme preset x light/dark):
 * - Two Segmented groups render: theme presets (default blue / dealer ink
 *   pink) + light/dark (light/dark/follow system); with no stored
 *   preference blue is selected and follow-system is selected;
 * - Clicking the dealer-ink-pink preset persists the theme preset and
 *   data-preset takes effect immediately; the light/dark setting is
 *   unaffected;
 * - Clicking dark persists the light/dark setting and data-theme takes
 *   effect immediately; the theme preset is unaffected;
 * - The active Tag copy follows both dimensions (the default-blue + dark
 *   form);
 * - After a remount (simulating a refresh) the values are read back from
 *   localStorage; persistence is not lost.
 */
import React from 'react';
import { act, fireEvent, render, screen } from '@testing-library/react';
import AppearanceTab from '../AppearanceTab';
import {
  initThemeAttr,
  readThemePref,
  readThemePreset,
  THEME_PREF_STORAGE_KEY,
  THEME_PRESET_STORAGE_KEY,
} from '@/utils/themeMode';

// setupTests' localStorage is a stateless jest.fn stub; persistence assertions need real read/write semantics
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

// @umijs/max has no jest mapping; mock per the repo's page-test convention (see index.test.tsx)
jest.mock('@umijs/max', () => ({
  FormattedMessage: ({
    defaultMessage,
    values,
  }: {
    defaultMessage?: string;
    values?: Record<string, React.ReactNode>;
  }) => {
    let text = defaultMessage ?? '';
    if (values) {
      for (const [k, v] of Object.entries(values)) text = text.replace(`{${k}}`, String(v));
    }
    return <>{text}</>;
  },
  useIntl: () => ({
    formatMessage: (opts: { defaultMessage?: string }, values?: Record<string, string>) => {
      let text = opts.defaultMessage ?? '';
      if (values) {
        for (const [k, v] of Object.entries(values)) text = text.replace(`{${k}}`, v);
      }
      return text;
    },
  }),
}));

beforeEach(() => {
  window.localStorage.clear();
  document.documentElement.removeAttribute('data-theme');
  document.documentElement.removeAttribute('data-preset');
});

function setup() {
  return render(<AppearanceTab />);
}

/** Take the currently selected item copy of the Segmented identified by testid */
function selectedLabelOf(testId: string): string {
  const seg = screen.getByTestId(testId);
  const selected = seg.querySelector('.ant-segmented-item-selected');
  return selected?.textContent ?? '';
}

describe('AppearanceTab（双维主题偏好）', () => {
  it('渲染两组 Segmented，默认 blue + 跟随系统选中', () => {
    setup();
    // theme preset
    expect(screen.getByText('默认蓝')).toBeInTheDocument();
    expect(screen.getByText('荷官墨粉')).toBeInTheDocument();
    // light/dark
    expect(screen.getByText('亮色')).toBeInTheDocument();
    expect(screen.getByText('暗色')).toBeInTheDocument();
    expect(screen.getByText('跟随系统')).toBeInTheDocument();
    // default selection: blue + system
    expect(selectedLabelOf('theme-preset-segmented')).toContain('默认蓝');
    expect(selectedLabelOf('theme-mode-segmented')).toContain('跟随系统');
    // the active Tag: default blue, light (jsdom matchMedia mocks light)
    expect(screen.getByText('当前生效：默认蓝 · 亮色')).toBeInTheDocument();
  });

  it('点「荷官墨粉」：主题套持久化 + data-preset 生效，明暗档不牵连', () => {
    setup();
    act(() => {
      fireEvent.click(screen.getByText('荷官墨粉'));
    });
    expect(window.localStorage.getItem(THEME_PRESET_STORAGE_KEY)).toBe('inkpink');
    expect(document.documentElement.getAttribute('data-preset')).toBe('inkpink');
    expect(readThemePreset()).toBe('inkpink');
    // light/dark keeps following the system
    expect(readThemePref()).toBe('system');
    expect(selectedLabelOf('theme-mode-segmented')).toContain('跟随系统');
    // the active Tag switches preset
    expect(screen.getByText('当前生效：荷官墨粉 · 亮色')).toBeInTheDocument();
  });

  it('点「暗色」：明暗持久化 + data-theme 生效，主题套不牵连', () => {
    setup();
    act(() => {
      fireEvent.click(screen.getByText('暗色'));
    });
    expect(window.localStorage.getItem(THEME_PREF_STORAGE_KEY)).toBe('dark');
    expect(document.documentElement.getAttribute('data-theme')).toBe('dark');
    // the theme preset keeps default blue
    expect(readThemePreset()).toBe('blue');
    expect(selectedLabelOf('theme-preset-segmented')).toContain('默认蓝');
    expect(screen.getByText('当前生效：默认蓝 · 暗色')).toBeInTheDocument();
  });

  it('跟随系统档显示系统跟随提示', () => {
    setup();
    expect(screen.getByText('当前生效：默认蓝 · 亮色')).toBeInTheDocument();
    // pref=system -> the notice is visible
    expect(screen.getByText(/操作系统切换深浅色时界面实时跟随/)).toBeInTheDocument();
    act(() => {
      fireEvent.click(screen.getByText('亮色'));
    });
    // with an explicit setting the notice leaves
    expect(screen.queryByText(/操作系统切换深浅色时界面实时跟随/)).not.toBeInTheDocument();
  });

  it('重挂载读回持久化两维偏好（刷新不丢）', () => {
    // prefill: ink-pink + dark (simulating a setting made elsewhere / in the top-bar menu)
    window.localStorage.setItem(THEME_PRESET_STORAGE_KEY, 'inkpink');
    window.localStorage.setItem(THEME_PREF_STORAGE_KEY, 'dark');
    // simulate the app startup chain: initThemeAttr writes data-preset
    initThemeAttr();

    setup();
    expect(selectedLabelOf('theme-preset-segmented')).toContain('荷官墨粉');
    expect(selectedLabelOf('theme-mode-segmented')).toContain('暗色');
    expect(screen.getByText('当前生效：荷官墨粉 · 暗色')).toBeInTheDocument();
  });
});
