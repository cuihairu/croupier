/**
 * The React binding for the theme preference (useSyncExternalStore subscribing to the external
 * store in utils/themeMode). The snapshot is the raw string (a stable reference); a change to
 * either the preset or the light/dark choice triggers a re-render.
 */
import { useSyncExternalStore } from 'react';
import {
  readThemePreset,
  readThemePref,
  resolveTheme,
  subscribeThemePref,
  DEFAULT_THEME_PRESET,
  type ResolvedTheme,
  type ThemePref,
  type ThemePreset,
} from '@/utils/themeMode';
import { getPresetAccent } from '@/utils/antdThemeConfig';

function getPrefSnapshot(): ThemePref {
  return readThemePref();
}

function getResolvedSnapshot(): ResolvedTheme {
  return resolveTheme(readThemePref());
}

function getPresetSnapshot(): ThemePreset {
  return readThemePreset();
}

/** The theme-set preference ('blue' default | 'inkpink'); bound directly by the settings page's Segmented */
export function useThemePreset(): ThemePreset {
  return useSyncExternalStore(subscribeThemePref, getPresetSnapshot, () => DEFAULT_THEME_PRESET);
}

/** The user's three-valued light/dark preference ('light' | 'dark' | 'system'); bound directly by the settings page's Segmented */
export function useThemePref(): ThemePref {
  return useSyncExternalStore(subscribeThemePref, getPrefSnapshot, () => 'system');
}

/** The currently effective theme (the follow-system choice is already resolved per prefers-color-scheme) */
export function useResolvedTheme(): ResolvedTheme {
  return useSyncExternalStore(subscribeThemePref, getResolvedSnapshot, () => 'light');
}

/** Theme set + effective light/dark taken in one call (for ThemeSync and other components that consume both dimensions) */
export function usePresetAndResolvedTheme(): { preset: ThemePreset; resolved: ResolvedTheme } {
  const preset = useThemePreset();
  const resolved = useResolvedTheme();
  return { preset, resolved };
}

/**
 * The current theme set's primary color hex (blue #1677ff / ink pink #93394d). For scenarios that
 * cannot go through CSS variables: SVG attributes (fill/stroke do not understand var()), chart
 * series colors, the antd Tag color prop, and other entries that need a real color value. In CSS
 * contexts use var(--brand-*).
 */
export function useThemeAccent(): string {
  const preset = useThemePreset();
  return getPresetAccent(preset);
}
