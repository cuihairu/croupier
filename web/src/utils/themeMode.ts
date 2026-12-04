/**
 * The single source of truth for the console theme: a two-dimensional preference of theme preset x light/dark mode.
 *
 * - Preset: 'blue' (dawn blue, the factory default) | 'inkpink' (dealer ink pink, kept as an option).
 *   The preference persists in localStorage (key `croupier-theme-preset`); unwritten/dirty values
 *   always count as 'blue' -- the theme work only "adds themes", never "switches themes"; the default stays blue.
 * - Mode: 'light' | 'dark' | 'system', key `croupier-theme` (the historical key is kept;
 *   old versions only ever wrote light/dark, so the semantics are naturally compatible; unwritten counts as follow-system).
 * - Applying = writing <html data-preset> (the preset CSS variable switch) and
 *   <html data-theme> (the light/dark CSS variable switch); the antd component side's algorithm/token is synced separately
 *   by <ThemeSync> and app.tsx's antd runtime export according to (preset, mode).
 * - The follow-system mode resolves light/dark within the "current preset" via prefers-color-scheme; the
 *   storage event keeps the two-dimensional preference consistent across tabs.
 */
export type ThemePreset = 'blue' | 'inkpink';
export type ThemePref = 'light' | 'dark' | 'system';
export type ResolvedTheme = 'light' | 'dark';

export const THEME_PREF_STORAGE_KEY = 'croupier-theme';
export const THEME_PRESET_STORAGE_KEY = 'croupier-theme-preset';
export const DEFAULT_THEME_PRESET: ThemePreset = 'blue';

const THEME_PREFS: readonly ThemePref[] = ['light', 'dark', 'system'];
const THEME_PRESET_LIST: readonly ThemePreset[] = ['blue', 'inkpink'];

type Listener = () => void;
const listeners = new Set<Listener>();
let systemWatchInstalled = false;

export function getSystemPrefersDark(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return false;
  return window.matchMedia('(prefers-color-scheme: dark)').matches;
}

export function readThemePref(): ThemePref {
  if (typeof window === 'undefined') return 'system';
  try {
    const raw = window.localStorage.getItem(THEME_PREF_STORAGE_KEY);
    return THEME_PREFS.includes(raw as ThemePref) ? (raw as ThemePref) : 'system';
  } catch {
    // When localStorage is unavailable (private mode etc.): fall back to the default mode without throwing
    return 'system';
  }
}

export function readThemePreset(): ThemePreset {
  if (typeof window === 'undefined') return DEFAULT_THEME_PRESET;
  try {
    const raw = window.localStorage.getItem(THEME_PRESET_STORAGE_KEY);
    return THEME_PRESET_LIST.includes(raw as ThemePreset)
      ? (raw as ThemePreset)
      : DEFAULT_THEME_PRESET;
  } catch {
    return DEFAULT_THEME_PRESET;
  }
}

export function resolveTheme(pref: ThemePref, systemDark = getSystemPrefersDark()): ResolvedTheme {
  if (pref === 'system') return systemDark ? 'dark' : 'light';
  return pref;
}

export function getResolvedTheme(): ResolvedTheme {
  return resolveTheme(readThemePref());
}

function notify(): void {
  listeners.forEach((l) => l());
}

function writeAttr(name: string, value: string): void {
  if (typeof document === 'undefined') return;
  document.documentElement.setAttribute(name, value);
}

function ensureSystemWatch(): void {
  if (
    systemWatchInstalled ||
    typeof window === 'undefined' ||
    typeof window.matchMedia !== 'function'
  ) {
    return;
  }
  systemWatchInstalled = true;
  const mql = window.matchMedia('(prefers-color-scheme: dark)');
  const onChange = () => {
    if (readThemePref() !== 'system') return;
    writeAttr('data-theme', resolveTheme('system'));
    notify();
  };
  if (typeof mql.addEventListener === 'function') mql.addEventListener('change', onChange);
  else mql.addListener(onChange);
  // Cross-tab sync: when another tab changes the two-dimensional preference, this page follows
  window.addEventListener('storage', (e) => {
    if (e.key !== THEME_PREF_STORAGE_KEY && e.key !== THEME_PRESET_STORAGE_KEY) return;
    writeAttr('data-theme', getResolvedTheme());
    writeAttr('data-preset', readThemePreset());
    notify();
  });
}

/**
 * Startup initialization (called early in global.tsx so users with non-default preferences never see the default flash first).
 * Only writes attributes and listeners, never persists -- users who "never chose" keep the defaults (blue x follow-system).
 */
export function initThemeAttr(): ResolvedTheme {
  writeAttr('data-preset', readThemePreset());
  const resolved = getResolvedTheme();
  writeAttr('data-theme', resolved);
  ensureSystemWatch();
  return resolved;
}

/** Set the light/dark mode: persist + apply immediately + broadcast to subscribers (shared entry for the settings page and top bar) */
export function setThemePref(pref: ThemePref): ResolvedTheme {
  ensureSystemWatch();
  try {
    window.localStorage.setItem(THEME_PREF_STORAGE_KEY, pref);
  } catch {
    // On persist failure still switch this page's effective value
  }
  const resolved = resolveTheme(pref);
  writeAttr('data-theme', resolved);
  notify();
  return resolved;
}

/** Set the preset: persist + apply via data-preset immediately + broadcast to subscribers */
export function setThemePreset(preset: ThemePreset): ThemePreset {
  ensureSystemWatch();
  try {
    window.localStorage.setItem(THEME_PRESET_STORAGE_KEY, preset);
  } catch {
    // On persist failure still switch this page's effective value
  }
  writeAttr('data-preset', preset);
  notify();
  return preset;
}

export function subscribeThemePref(listener: Listener): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}
