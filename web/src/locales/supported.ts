/**
 * The globally supported language list -- the single source of truth
 *
 * One-to-one with the root-level *.ts files under src/locales/ (the file name is the BCP47 locale),
 * for components such as LocalizedTextEditor that need to enumerate the global languages.
 * The backend contract (spec.LocalizedText) accepts arbitrary BCP47 keys; this list is the
 * languages "the platform UI already provides translations for" -- the editor dropdown shows the full set by default,
 * and other locales can still be added through the custom BCP47 entry.
 *
 * When adding a language file (e.g. ko-KR.ts), append a line here as well.
 */
export type SupportedLocale = {
  /** The BCP47 locale; matches the src/locales file name */
  value: string;
  /** The language display name (written in its own language) */
  label: string;
};

export const SUPPORTED_LOCALES: SupportedLocale[] = [
  { value: 'zh-CN', label: '简体中文' },
  { value: 'zh-TW', label: '繁體中文' },
  { value: 'en-US', label: 'English (US)' },
  { value: 'ja-JP', label: '日本語' },
  { value: 'pt-BR', label: 'Português (Brasil)' },
  { value: 'bn-BD', label: 'বাংলা' },
  { value: 'fa-IR', label: 'فارسی' },
  { value: 'id-ID', label: 'Bahasa Indonesia' },
];

/** The required baseline language (cannot be removed; the backend LocalizedText falls back to zh-CN first) */
export const REQUIRED_LOCALE = 'zh-CN';

/**
 * The recommended default language (consistent with the backend publish validation, relaxed in T12): publishing only
 * requires "at least one non-empty locale"; zh-CN is the first recommended display language (when missing, the editor
 * prompts to fill it in, no longer blocking the publish); en-US and the other languages are all optional.
 */
export const REQUIRED_LOCALES: readonly string[] = [REQUIRED_LOCALE];

export const SUPPORTED_LOCALE_LABELS: Record<string, string> = Object.fromEntries(
  SUPPORTED_LOCALES.map((item) => [item.value, item.label]),
);
