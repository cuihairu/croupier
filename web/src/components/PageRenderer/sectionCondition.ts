import type { ConditionSpec, FormValues, JSONValue } from '@/types/dashboard';

/** Restricted condition evaluation (equals/notEquals/exists leaves + all/anyOf nested combinations) --
 * one implementation shared by SchemaFormRenderer's field-level visibleWhen and
 * CompositeRenderer's section-level visibleWhen (extracted in U10; a single semantic source). */

/** JSON Pointer lookup (~0/~1 escaping; integer index when the container is an array). */
export function valueAtPointer(
  value: JSONValue | undefined,
  pointer: string,
): JSONValue | undefined {
  if (value === undefined || !pointer.startsWith('/')) return undefined;
  let current = value;
  for (const token of pointer.slice(1).split('/')) {
    const key = token.replace(/~1/g, '/').replace(/~0/g, '~');
    if (Array.isArray(current)) {
      const index = Number(key);
      if (!Number.isInteger(index) || index < 0 || index >= current.length) return undefined;
      current = current[index];
      continue;
    }
    if (
      typeof current !== 'object' ||
      current === null ||
      !Object.prototype.hasOwnProperty.call(current, key)
    ) {
      return undefined;
    }
    current = (current as Record<string, JSONValue>)[key];
  }
  return current;
}

function sameJsonValue(left: JSONValue | undefined, right: JSONValue): boolean {
  return JSON.stringify(left) === JSON.stringify(right);
}

type LeafCondition = Extract<ConditionSpec, { path: string }>;

/** Evaluates via the per-leaf value function (resolve decides the data source -- field level = form values,
 * section level = the page state container; see below). */
function matchesConditionWith(
  condition: ConditionSpec | undefined,
  resolve: (leaf: LeafCondition) => JSONValue | undefined,
): boolean {
  if (!condition) return true;
  switch (condition.kind) {
    case 'equals':
      return sameJsonValue(resolve(condition), condition.value);
    case 'notEquals':
      return !sameJsonValue(resolve(condition), condition.value);
    case 'exists':
      return resolve(condition) !== undefined;
    case 'all':
      return condition.conditions.every((item) => matchesConditionWith(item, resolve));
    case 'any':
      return condition.conditions.some((item) => matchesConditionWith(item, resolve));
  }
}

/** Field-level conditions (the original semantics of FormPresentation's field visibleWhen):
 * relative paths within the form, evaluated against the form values. */
export function matchesCondition(
  condition: ConditionSpec | undefined,
  values: FormValues,
): boolean {
  return matchesConditionWith(condition, (leaf) => valueAtPointer(values, leaf.path));
}

/** Section runtime state (isomorphic to page_state): key = section key; the value holds
 * data (function output) / selectedRow / selectedRows / values (the form's current values). */
export type SectionRuntimeState = Record<string, unknown>;

/** Section-level conditions (CompositeSection.visibleWhen): a leaf key = the source section key,
 * evaluated by path against the results[key] container (e.g. /values/mode, /data/total).
 * A missing key (stale data / field-level misuse) is treated as non-evaluable -> the condition fails. */
export function sectionVisible(
  condition: ConditionSpec | undefined,
  results: SectionRuntimeState,
): boolean {
  return matchesConditionWith(condition, (leaf) => {
    if (!leaf.key) return undefined;
    const state = results[leaf.key];
    if (state === undefined || state === null) return undefined;
    return valueAtPointer(state as JSONValue, leaf.path);
  });
}
