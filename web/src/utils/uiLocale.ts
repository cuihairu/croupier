/**
 * SUI-024: the locale source for form copy.
 *
 * Inside the umi runtime it returns the current platform locale
 * (getLocale); when umi is unavailable (test doubles/failures) it falls back
 * to zh-CN. Lives in utils because both index.tsx and templates.tsx of
 * SchemaFormRenderer need it, avoiding renderer-internal cycles.
 *
 * The unified fallback chain is guaranteed by localizedText (current locale
 * -> zh/en mutual backup -> legacy short keys -> whichever value is
 * non-empty -> the fallback argument); this module only answers "what the
 * current locale is".
 */
import { getLocale } from '@umijs/max';

export function currentUiLocale(): string {
  try {
    return getLocale() || 'zh-CN';
  } catch {
    return 'zh-CN';
  }
}
