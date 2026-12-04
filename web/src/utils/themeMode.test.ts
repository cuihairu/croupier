/**
 * The utils/themeMode unit test: reading/parsing/persistence/
 * subscription of the three preference tiers (light/dark/follow
 * the system).
 *
 * Contract:
 * - unwritten or dirty values -> 'system' (follow the system);
 *   the legacy writer only wrote light/dark, treated as an
 *   explicit choice;
 * - setThemePref: localStorage persistence + the data-theme
 *   attribute switching immediately + broadcasting to subscribers;
 * - initThemeAttr: writes only the attribute, nothing persisted
 *   (a user who never chose keeps following the system).
 */
import {
  getResolvedTheme,
  initThemeAttr,
  readThemePreset,
  readThemePref,
  resolveTheme,
  setThemePreset,
  setThemePref,
  subscribeThemePref,
  DEFAULT_THEME_PRESET,
  THEME_PREF_STORAGE_KEY,
  THEME_PRESET_STORAGE_KEY,
} from './themeMode';

// tests/setupTests.jsx's localStorage is a stateless jest.fn stub; this suite needs
// real read/write semantics (preference persistence is the core contract), swapped for a Map-backed implementation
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

const html = () => document.documentElement;

beforeEach(() => {
  window.localStorage.clear();
  html().removeAttribute('data-theme');
  html().removeAttribute('data-preset');
});

describe('readThemePref', () => {
  it('未写入时默认跟随系统', () => {
    expect(readThemePref()).toBe('system');
  });

  it.each(['light', 'dark', 'system'] as const)('合法值 %s 原样读回', (v) => {
    window.localStorage.setItem(THEME_PREF_STORAGE_KEY, v);
    expect(readThemePref()).toBe(v);
  });

  it('脏值回退跟随系统', () => {
    window.localStorage.setItem(THEME_PREF_STORAGE_KEY, 'blue');
    expect(readThemePref()).toBe('system');
  });
});

describe('resolveTheme', () => {
  it('显式档不读系统色', () => {
    expect(resolveTheme('light', true)).toBe('light');
    expect(resolveTheme('dark', false)).toBe('dark');
  });

  it('跟随系统档按系统色解析', () => {
    expect(resolveTheme('system', true)).toBe('dark');
    expect(resolveTheme('system', false)).toBe('light');
  });
});

describe('setThemePref', () => {
  it('持久化 + data-theme 立即生效 + 广播订阅者', () => {
    const listener = jest.fn();
    const unsubscribe = subscribeThemePref(listener);
    // the jsdom matchMedia mock with matches=false -> system resolves to light
    expect(setThemePref('dark')).toBe('dark');
    expect(window.localStorage.getItem(THEME_PREF_STORAGE_KEY)).toBe('dark');
    expect(html().getAttribute('data-theme')).toBe('dark');
    expect(listener).toHaveBeenCalledTimes(1);

    unsubscribe();
    setThemePref('light');
    expect(listener).toHaveBeenCalledTimes(1);
  });

  it('跟随系统档也持久化偏好本身（而非解析结果）', () => {
    setThemePref('system');
    expect(window.localStorage.getItem(THEME_PREF_STORAGE_KEY)).toBe('system');
    expect(html().getAttribute('data-theme')).toBe('light');
  });
});

describe('initThemeAttr', () => {
  it('按当前偏好写属性但不落盘', () => {
    expect(initThemeAttr()).toBe('light');
    expect(html().getAttribute('data-theme')).toBe('light');
    expect(window.localStorage.getItem(THEME_PREF_STORAGE_KEY)).toBeNull();

    setThemePref('dark');
    expect(initThemeAttr()).toBe('dark');
  });

  it('getResolvedTheme 与属性一致', () => {
    setThemePref('dark');
    expect(getResolvedTheme()).toBe('dark');
    expect(html().getAttribute('data-theme')).toBe(getResolvedTheme());
  });
});

describe('readThemePreset', () => {
  it('未写入时默认 blue（出厂默认主题，不随彩蛋主题漂移）', () => {
    expect(readThemePreset()).toBe('blue');
    expect(readThemePreset()).toBe(DEFAULT_THEME_PRESET);
  });

  it.each(['blue', 'inkpink'] as const)('合法值 %s 原样读回', (v) => {
    window.localStorage.setItem(THEME_PRESET_STORAGE_KEY, v);
    expect(readThemePreset()).toBe(v);
  });

  it('脏值回退 blue', () => {
    window.localStorage.setItem(THEME_PRESET_STORAGE_KEY, 'neon');
    expect(readThemePreset()).toBe('blue');
  });
});

describe('setThemePreset', () => {
  it('持久化 + data-preset 立即生效 + 广播订阅者', () => {
    const listener = jest.fn();
    const unsubscribe = subscribeThemePref(listener);
    expect(setThemePreset('inkpink')).toBe('inkpink');
    expect(window.localStorage.getItem(THEME_PRESET_STORAGE_KEY)).toBe('inkpink');
    expect(html().getAttribute('data-preset')).toBe('inkpink');
    expect(listener).toHaveBeenCalledTimes(1);

    unsubscribe();
    setThemePreset('blue');
    expect(listener).toHaveBeenCalledTimes(1);
    expect(html().getAttribute('data-preset')).toBe('blue');
  });
});

describe('双维独立（主题套 × 明暗档）', () => {
  it('换明暗档不动主题套，换主题套不动明暗档', () => {
    setThemePreset('inkpink');
    setThemePref('dark');
    expect(readThemePreset()).toBe('inkpink');
    expect(readThemePref()).toBe('dark');
    expect(html().getAttribute('data-preset')).toBe('inkpink');
    expect(html().getAttribute('data-theme')).toBe('dark');

    setThemePref('light');
    expect(readThemePreset()).toBe('inkpink');
    setThemePreset('blue');
    expect(readThemePref()).toBe('light');
  });
});

describe('initThemeAttr（主题套）', () => {
  it('按当前主题套写 data-preset 但不落盘', () => {
    // no preference: init writes the default set (blue), nothing persisted
    expect(initThemeAttr()).toBe('light');
    expect(html().getAttribute('data-preset')).toBe('blue');
    expect(window.localStorage.getItem(THEME_PRESET_STORAGE_KEY)).toBeNull();
    // an explicit preference: init reads it back and sets the attribute
    setThemePreset('inkpink');
    expect(initThemeAttr()).toBe('light');
    expect(html().getAttribute('data-preset')).toBe('inkpink');
  });
});
