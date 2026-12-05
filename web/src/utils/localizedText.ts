import type { LocalizedText } from '@/types/dashboard';

/**
 * The single entry point for localized text rendering.
 *
 * Contract (see types/dashboard.ts LocalizedText): keys are BCP47 locales,
 * matching the backend spec.LocalizedText. Legacy zh/en short keys are
 * tolerated read-only for compatibility; new data outlets (service
 * normalize) must never produce short keys.
 *
 * Selection order: current locale -> system defaults (zh-CN -> en-US) ->
 * legacy short keys -> whichever value is non-empty -> fallback.
 */
export function localizedText(
  value: LocalizedText | Record<string, string> | string | undefined | null,
  locale: string,
  fallback = '',
): string {
  if (!value) return fallback;
  if (typeof value === 'string') return value || fallback;
  const zh = value['zh-CN'];
  const en = value['en-US'];
  const primary = locale.toLowerCase().startsWith('zh') ? zh || en : en || zh;
  if (primary) return primary;
  const legacyZh = (value as Record<string, string | undefined>).zh;
  const legacyEn = (value as Record<string, string | undefined>).en;
  const legacy = legacyZh || legacyEn;
  if (legacy) return legacy;
  for (const text of Object.values(value)) {
    if (typeof text === 'string' && text.trim()) return text;
  }
  return fallback;
}
