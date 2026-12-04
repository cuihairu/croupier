/**
 * batchSelection - the auditable logic for batch target selection (D2)
 *
 * The renderer handles interaction only; selection validation is centralized here so it can be
 * tested directly:
 * - Row identity matches the table's rowKey exactly, so the targets shown in the confirm dialog map
 *   one-to-one with the submitted targets
 * - The filter fingerprint strips pagination inputs; paging does not count as a filter change
 * - The target summary shows identity values inside the confirm dialog; beyond the limit only a
 *   count is shown
 */
import type { FormValues } from '@/types/dashboard';

/** Pagination/cursor-type inputs: paging does not count as a filter change (keeping selections across pages is itself a required capability). */
const PAGINATION_PARAM_KEYS = new Set(['current', 'page', 'pageSize', 'size', 'offset', 'total']);

/** Row identity: identity field > id > key, falling back to the data itself when missing (multiple
 * empty-string keys would produce phantom leftover rows under React diff; the data contract guarantees
 * in-row uniqueness). */
export function rowIdentity(record: FormValues, identityKey?: string): string {
  const identity = record[identityKey ?? 'id'] ?? record.id ?? record.key;
  return identity === undefined || identity === null ? JSON.stringify(record) : String(identity);
}

/** The filter fingerprint: strip pagination inputs and empty values, then sort by key, so the same conditions in different page orders yield the same fingerprint. */
export function selectionFilterFingerprint(params: Record<string, unknown>): string {
  return Object.entries(params)
    .filter(
      ([key, value]) =>
        !PAGINATION_PARAM_KEYS.has(key) && value !== undefined && value !== null && value !== '',
    )
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([key, value]) => `${key}=${String(value)}`)
    .join('&');
}

/** Old selections are kept after a filter change. A retained cross-page key cannot distinguish "still on
 * another page" from "excluded by the new filter"; always prompt the operator to verify or clear.
 * previousFingerprint of null means no query has completed yet (the first query does not count); the empty
 * string is a legal fingerprint -- "no filter conditions" is itself a condition, and switching from none
 * to some requires verification just the same. */
export function isStaleSelection(
  previousFingerprint: string | null,
  nextFingerprint: string,
  selectedCount: number,
): boolean {
  return (
    selectedCount > 0 && previousFingerprint !== null && previousFingerprint !== nextFingerprint
  );
}

export interface TargetSummary {
  identities: string[];
  omitted: number;
}

/** The target summary: the confirm dialog shows the first limit identity values; the rest are counted only (the full list lives in the selection bar). */
export function summarizeTargets(
  rows: FormValues[],
  identityKey?: string,
  limit = 5,
): TargetSummary {
  const identities = rows.map((row) => rowIdentity(row, identityKey));
  return {
    identities: identities.slice(0, limit),
    omitted: Math.max(0, identities.length - limit),
  };
}

/** For batch operations, per-person quantity x target count = total (the D2 cross-target total).
 * The per-person quantity must be a finite non-negative safe integer, the target count a positive safe
 * integer, and the product a safe integer; otherwise return undefined -- an uncertain quantity must not
 * be hard-guessed as 0, nor silently produce a fractional or distorted (non-safe-integer / overflowed
 * product) total (the REVIEW-005 contract). */
export function summarizeQuantityTotal(
  perQuantity: number | string | undefined | null,
  targetCount: number,
): number | undefined {
  const per = typeof perQuantity === 'string' ? Number(perQuantity) : perQuantity;
  // Uncertain input is never guessed as 0: Number('') on an empty/whitespace-only string yields 0 and would masquerade as a legal 0; it must be rejected
  // (REVIEW-002: empty/whitespace amounts must not be confirmed and submitted, consistent with the "do not guess 0 for uncertain input, do not execute" comment).
  if (typeof perQuantity === 'string' && perQuantity.trim() === '') {
    return undefined;
  }
  if (
    typeof per !== 'number' ||
    !Number.isFinite(per) ||
    per < 0 ||
    !Number.isInteger(per) ||
    !Number.isSafeInteger(per)
  ) {
    return undefined;
  }
  if (!Number.isInteger(targetCount) || targetCount <= 0 || !Number.isSafeInteger(targetCount)) {
    return undefined;
  }
  const total = per * targetCount;
  if (!Number.isSafeInteger(total)) return undefined;
  return total;
}
