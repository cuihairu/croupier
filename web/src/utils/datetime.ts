/**
 * SUI-022: date/time form-value serialization and display-seed normalization.
 *
 * Background: @rjsf/antd's built-in DateWidget serializes date-time with toISOString() on onChange -- the local
 * timezone is forcibly folded to a UTC `Z` suffix and the picker's explicit offset (+08:00) is discarded; clearing
 * passes null through, null lingers in rjsf formData (only undefined removes a key), and then it hits AJV's
 * `type: string` (which must explode when the schema forbids null). @rjsf/core's TimeWidget (the antd theme ships
 * no time widget) concatenates `${value}:00`, producing an illegal string for antd TimePicker's Dayjs values.
 *
 * This module's serialization contract:
 * - date      -> local calendar date `YYYY-MM-DD` (no time, no offset)
 * - date-time -> RFC3339 `YYYY-MM-DDTHH:mm:ssZ` with an explicit local offset (dayjs's `Z` token outputs
 *               ±HH:MM, e.g. `2026-01-31T08:00:00+08:00`).
 *               Difference from toISOString: the picker's local offset is preserved instead of shifting to UTC;
 *               the instant inside the string is equivalent (offsets convert losslessly), and a consumer designed
 *               around UTC still parses the server side to the same moment, second-precision.
 * - time      -> `HH:mm:ss`
 * Clearing (null / undefined / illegal values) always yields undefined and the key is removed from submitted values.
 */

import dayjs, { type Dayjs } from 'dayjs';

const DATE_FORMAT = 'YYYY-MM-DD';
const DATETIME_FORMAT = 'YYYY-MM-DDTHH:mm:ssZ';
const TIME_FORMAT = 'HH:mm:ss';

/** Dayjs -> local calendar date `YYYY-MM-DD`; empty/illegal values -> undefined. */
export function serializeDateValue(value: Dayjs | null | undefined): string | undefined {
  return value?.isValid() ? value.format(DATE_FORMAT) : undefined;
}

/** Dayjs -> RFC3339 `YYYY-MM-DDTHH:mm:ssZ` with an explicit local offset; empty/illegal values -> undefined. */
export function serializeDateTimeValue(value: Dayjs | null | undefined): string | undefined {
  return value?.isValid() ? value.format(DATETIME_FORMAT) : undefined;
}

/** Dayjs -> `HH:mm:ss`; empty/illegal values -> undefined. */
export function serializeTimeValue(value: Dayjs | null | undefined): string | undefined {
  return value?.isValid() ? value.format(TIME_FORMAT) : undefined;
}

/** Timezone-indicator suffix: ends with `Z`/`z`, or an ±HH:MM / ±HHMM offset. */
const TZ_DESIGNATOR = /(?:[Zz]|[+-]\d{2}:?\d{2})$/;

/** Whether the seed string carries timezone info (ends with `Z` or an explicit offset). */
export function hasTimezoneDesignator(value: string): boolean {
  return TZ_DESIGNATOR.test(value.trim());
}

/**
 * Display-seed normalization: the echo seed of date/date-time fields (initialValues / defaultValue / the last
 * submitted value) passes through here before entering the picker.
 *
 * - No timezone info (a DB-style naive string like `2026-01-01T08:00:00`): treated as local wall-clock time and
 *   handed to dayjs's local parsing as-is -- the wall clock is never silently shifted.
 * - Carrying `Z` / an offset: the instant is preserved (dayjs parses to an instant and the display folds to the
 *   browser's local timezone; under a non-UTC timezone the calendar day may cross midnight -- this is the explicit
 *   boundary of "preserve the instant", not a defect).
 *
 * Both paths behave identically today (dayjs's default parsing semantics happen to satisfy the contract above);
 * the explicit dispatch fixes the intent: this function is the single hook point. If naive seeds ever need to be
 * interpreted as UTC, or offset-bearing seeds folded to a business timezone, change only here -- the widgets stay
 * untouched.
 */
export function normalizeDateTimeSeed(seed: string): string {
  const text = seed.trim();
  if (!text) return text;
  return hasTimezoneDesignator(text) ? text : text;
}

/** Display seed -> Dayjs: non-string/empty/illegal values -> undefined (the picker shows empty). */
export function parseDateTimeSeed(value: unknown): Dayjs | undefined {
  if (typeof value !== 'string') return undefined;
  const text = normalizeDateTimeSeed(value);
  if (!text) return undefined;
  const next = dayjs(text);
  return next.isValid() ? next : undefined;
}

/** `HH:mm` / `HH:mm:ss` seed -> a Dayjs at the same time of day (TimePicker consumes the time-of-day only); illegal/out-of-range -> undefined. */
export function parseTimeSeed(value: unknown): Dayjs | undefined {
  if (typeof value !== 'string') return undefined;
  const match = /^(\d{1,2}):(\d{2})(?::(\d{2}))?$/.exec(value.trim());
  if (!match) return undefined;
  const hours = Number(match[1]);
  const minutes = Number(match[2]);
  const seconds = Number(match[3] ?? '0');
  // Date.setHours silently carries over (25:99 -> 1:59 the next day); out-of-range values are judged illegal directly.
  if (hours > 23 || minutes > 59 || seconds > 59) return undefined;
  const next = dayjs().hour(hours).minute(minutes).second(seconds).millisecond(0);
  return next.isValid() ? next : undefined;
}
