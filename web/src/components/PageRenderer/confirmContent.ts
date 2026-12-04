import { localizedText } from '@/utils/localizedText';
import { summarizeQuantityTotal } from './batchSelection';
import type { FormFieldSpec, FormPresentationSpec, LocalizedText } from '@/types/dashboard';

/** The confirm-dialog content entry: title is a human title (field display label > humanized key), value is the
 * display value after enum copy mapping (an enumOptions hit uses its label; arrays map item by item). role/unit are
 * D5 explicit field semantics driving semantic emphasis (identity first, deadline in red, amount unit suffix). */
export interface ConfirmEntry {
  key: string;
  title: string;
  value: string;
  role?: FormFieldSpec['role'];
  unit?: LocalizedText;
}

/** Parameter-name humanization: snake_case / kebab-case / camelCase -> space-separated lowercase words.
 * Showing only the raw field key in the confirm dialog is a form D2 explicitly forbids. */
export function humanizeParamKey(key: string): string {
  return key
    .replace(/[_-]+/g, ' ')
    .replace(/([a-z0-9])([A-Z])/g, '$1 $2')
    .trim()
    .toLowerCase();
}

/** The field display title: display-layer label (zh-CN) > humanized key > the raw key. */
export function confirmFieldTitle(field: FormFieldSpec | undefined, key: string): string {
  const label = field ? localizedText(field.label, 'zh-CN', '') : '';
  return label || humanizeParamKey(key) || key;
}

/** Value display: enum hits map to option copy; arrays map item by item and join with a separator; objects go through JSON. */
export function confirmValueText(field: FormFieldSpec | undefined, value: unknown): string {
  if (value === undefined || value === null || value === '') return '-';
  const labelOf = (item: unknown): string | undefined => {
    const option = field?.enumOptions?.find((o) => o.value === String(item));
    return option ? localizedText(option.label, 'zh-CN', option.value) : undefined;
  };
  if (Array.isArray(value)) {
    return value.map((item) => labelOf(item) ?? String(item ?? '-')).join('、');
  }
  if (typeof value === 'object') return JSON.stringify(value);
  return labelOf(value) ?? String(value);
}

/** Value normalization: key-order-independent stable serialization, for the "does the confirm content match the actual submission" comparison.
 * undefined / null / empty string normalize to "not filled in" -- empty values produced by form initialization do not count as changes. */
const canonicalConfirmValue = (value: unknown): string => {
  if (value === undefined || value === null || value === '') return JSON.stringify(null);
  if (Array.isArray(value)) return JSON.stringify(value.map(canonicalConfirmValue));
  if (typeof value === 'object') {
    const sorted: Record<string, unknown> = {};
    for (const key of Object.keys(value as Record<string, unknown>).sort()) {
      sorted[key] = (value as Record<string, unknown>)[key];
    }
    return JSON.stringify(sorted);
  }
  return JSON.stringify(value);
};

/** Whether the confirm content differs from the final submission (D2: after a dangerous action opens the dialog, a user
 * editing parameters inside the dialog submits content beyond the original confirmation scope; re-confirm with the final
 * values before executing). Keys take the union of both sides -- add, remove, or rewrite all count as inconsistent; values compare normalized. */
export function confirmPayloadChanged(
  confirmed: Record<string, unknown> | undefined,
  final: Record<string, unknown>,
): boolean {
  const keys = new Set([...Object.keys(confirmed ?? {}), ...Object.keys(final)]);
  for (const key of keys) {
    if (canonicalConfirmValue(confirmed?.[key]) !== canonicalConfirmValue(final[key])) {
      return true;
    }
  }
  return false;
}

/** The batch total entry (the D2 cross-target total): when the field declares x-field-per-target (quantity/amount counted
 * per selected target) and the target count >1 and the value is a finite non-negative safe integer, append one
 * "total = value x target count" entry -- the unit and semantic emphasis reuse that field's declaration, with no semantic
 * guessing (a field not declared per-target is never multiplied into a total even in batch). The safe-integer /
 * product-overflow contract matches summarizeQuantityTotal (REVIEW-005): a non-safe-integer or distorted product never
 * shows a confirmable total. */
function batchTotalEntry(
  field: FormFieldSpec | undefined,
  key: string,
  rawValue: unknown,
  targetCount: number,
  totalSuffix: string,
): ConfirmEntry | null {
  if (!field?.perTarget || targetCount <= 1) return null;
  const total = summarizeQuantityTotal(rawValue as number | string | undefined | null, targetCount);
  if (total === undefined) return null;
  return {
    key: `${key}__batchTotal`,
    title: `${confirmFieldTitle(field, key)}${totalSuffix}`,
    value: String(total),
    role: field.role,
    unit: field.unit,
  };
}

/** The confirm-dialog entries: params ordered by form field declaration order (parameters not declared in the form are
 * appended in original order). Empty-value entries are kept -- "confirm content matches the actual submission" takes
 * priority over visual trimming. When opts.targetCount >1, a total entry is appended for x-field-per-target fields (the D2 cross-target total). */
export function describeConfirmEntries(
  spec: FormPresentationSpec | undefined,
  params: Record<string, unknown> | undefined,
  opts?: { targetCount?: number; totalSuffix?: string },
): ConfirmEntry[] {
  const targetCount = opts?.targetCount ?? 1;
  const totalSuffix = opts?.totalSuffix ?? '总量';
  const entries: ConfirmEntry[] = Object.entries(params ?? {}).map(([key, value]) => {
    const field = spec?.fields?.find((f) => f.key === key);
    return {
      key,
      title: confirmFieldTitle(field, key),
      value: confirmValueText(field, value),
      role: field?.role,
      unit: field?.unit,
    };
  });
  let ordered = entries;
  if (spec?.fields?.length) {
    const order = new Map(spec.fields.map((field, index) => [field.key, index]));
    ordered = [...entries].sort(
      (a, b) =>
        (order.get(a.key) ?? Number.MAX_SAFE_INTEGER) -
        (order.get(b.key) ?? Number.MAX_SAFE_INTEGER),
    );
  }
  // Keep each total adjacent to its source field instead of appending all
  // totals after the sorted params (which breaks multi-field declaration order).
  ordered = ordered.flatMap((entry) => {
    const total = batchTotalEntry(
      spec?.fields?.find((f) => f.key === entry.key),
      entry.key,
      params?.[entry.key],
      targetCount,
      totalSuffix,
    );
    return total ? [entry, total] : [entry];
  });
  return ordered;
}
