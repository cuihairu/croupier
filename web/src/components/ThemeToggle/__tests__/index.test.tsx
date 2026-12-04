/**
 * The ThemeToggle top-bar theme menu regression: the moon button
 * opens the full theme-set x light/dark combination menu (default
 * blue / dealer ink-pink x light/dark + follow system); a click
 * writes the two-axis preference (immediate effect + persistence),
 * and the current selection carries the check (the aria/check icon
 * flips with the effective combination). The preference state
 * machine lives in utils/themeMode (two-axis).
 */
import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { ThemeToggle } from '../index';
import {
  initThemeAttr,
  readThemePreset,
  readThemePref,
  THEME_PREF_STORAGE_KEY,
  THEME_PRESET_STORAGE_KEY,
} from '@/utils/themeMode';

// setupTests's localStorage is a stateless jest.fn stub; real read/write semantics are needed here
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

// ThemeToggle takes the menu copy via useIntl/FormattedMessage (the copy comes from the locale;
// assertions use defaultMessage)
jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => <>{defaultMessage}</>,
  useIntl: () => ({
    formatMessage: (opts: { defaultMessage?: string }) => opts.defaultMessage ?? '',
  }),
}));

beforeEach(() => {
  window.localStorage.clear();
  document.documentElement.removeAttribute('data-theme');
  document.documentElement.removeAttribute('data-preset');
});

function openMenu() {
  const btn = screen.getByRole('button', { name: '主题' });
  act(() => {
    fireEvent.mouseEnter(btn);
    fireEvent.click(btn);
  });
}

describe('ThemeToggle（主题菜单）', () => {
  it('点开菜单列出全部主题套 × 明暗组合与跟随系统', async () => {
    render(<ThemeToggle />);
    openMenu();
    // the antd Dropdown renders into a portal; query via document
    const bodyText = await waitFor(() => {
      const t = document.body.textContent;
      if (!t?.includes('跟随系统')) throw new Error('not ready');
      return t;
    });
    expect(bodyText).toContain('默认蓝 · 亮色');
    expect(bodyText).toContain('默认蓝 · 暗色');
    expect(bodyText).toContain('荷官墨粉 · 亮色');
    expect(bodyText).toContain('荷官墨粉 · 暗色');
  });

  it('默认（无偏好）：跟随系统带选中勾，四个组合无勾', async () => {
    render(<ThemeToggle />);
    openMenu();
    await waitFor(() => expect(document.querySelectorAll('.ant-dropdown-menu-item')).toBeTruthy());
    const items = Array.from(document.querySelectorAll('.ant-dropdown-menu-item'));
    const checked = items.filter((el) => el.querySelector('.anticon-check'));
    expect(checked).toHaveLength(1);
    expect(checked[0].textContent).toContain('跟随系统');
  });

  it('点「荷官墨粉 · 暗色」：两维偏好持久化 + data 属性立即生效', async () => {
    render(<ThemeToggle />);
    openMenu();
    const item = await waitFor(() => {
      const el = Array.from(document.querySelectorAll('.ant-dropdown-menu-item')).find((n) =>
        n.textContent?.includes('荷官墨粉 · 暗色'),
      );
      if (!el) throw new Error('not ready');
      return el;
    });
    act(() => {
      fireEvent.click(item);
    });
    expect(window.localStorage.getItem(THEME_PRESET_STORAGE_KEY)).toBe('inkpink');
    expect(window.localStorage.getItem(THEME_PREF_STORAGE_KEY)).toBe('dark');
    expect(document.documentElement.getAttribute('data-preset')).toBe('inkpink');
    expect(document.documentElement.getAttribute('data-theme')).toBe('dark');
  });

  it('点「默认蓝 · 亮色」后选中态迁移（勾唯一且指向新组合）', async () => {
    window.localStorage.setItem(THEME_PRESET_STORAGE_KEY, 'inkpink');
    window.localStorage.setItem(THEME_PREF_STORAGE_KEY, 'dark');
    render(<ThemeToggle />);
    openMenu();
    let item = await waitFor(() => {
      const el = Array.from(document.querySelectorAll('.ant-dropdown-menu-item')).find((n) =>
        n.textContent?.includes('荷官墨粉 · 暗色'),
      );
      if (!el) throw new Error('not ready');
      return el;
    });
    expect(item.querySelector('.anticon-check')).toBeTruthy();

    // clicking default-blue light completes the migration
    const target = await waitFor(() => {
      const el = Array.from(document.querySelectorAll('.ant-dropdown-menu-item')).find((n) =>
        n.textContent?.includes('默认蓝 · 亮色'),
      );
      if (!el) throw new Error('not ready');
      return el;
    });
    act(() => {
      fireEvent.click(target);
    });
    // re-expand (the menu closes on selection) and confirm the check points at default blue light
    openMenu();
    await waitFor(() => {
      const items = Array.from(document.querySelectorAll('.ant-dropdown-menu-item'));
      const checked = items.filter((el) => el.querySelector('.anticon-check'));
      if (checked.length !== 1 || !checked[0].textContent?.includes('默认蓝 · 亮色')) {
        throw new Error('not ready');
      }
    });
    expect(readThemePreset()).toBe('blue');
    expect(readThemePref()).toBe('light');
  });

  it('点「跟随系统」只改明暗档，保留当前主题套', async () => {
    window.localStorage.setItem(THEME_PRESET_STORAGE_KEY, 'inkpink');
    // simulating the app startup chain: before app.tsx renders, initThemeAttr() writes the persisted set onto data-preset
    initThemeAttr();
    render(<ThemeToggle />);
    openMenu();
    const item = await waitFor(() => {
      const el = Array.from(document.querySelectorAll('.ant-dropdown-menu-item')).find((n) =>
        n.textContent?.includes('跟随系统'),
      );
      if (!el) throw new Error('not ready');
      return el;
    });
    act(() => {
      fireEvent.click(item);
    });
    expect(readThemePreset()).toBe('inkpink');
    expect(readThemePref()).toBe('system');
    // the jsdom matchMedia mock is light -> light takes effect
    expect(document.documentElement.getAttribute('data-theme')).toBe('light');
    expect(document.documentElement.getAttribute('data-preset')).toBe('inkpink');
  });
});
