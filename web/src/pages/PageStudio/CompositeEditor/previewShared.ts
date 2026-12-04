/** Preview-runtime shared types and response-normalization helpers (used by the engine's PreviewRuntime and the
 * rendering child PreviewNode): response normalization payloadOf, table entries itemsOf, tree lookup findIn. */

import type { PageNode } from './model';

/** The unified object-record shape on the preview side (function responses / row data / form values). */
export type JSONRecord = Record<string, unknown>;

/** Function-response normalization: the function output is FunctionInvokeResponse's result/data. */
export function payloadOf(resp: unknown): JSONRecord {
  const r = resp as JSONRecord | undefined;
  if (!r) return {};
  const inner = (r.result ?? r.data) as JSONRecord | undefined;
  return inner && typeof inner === 'object' ? inner : r;
}

/** Table data entries: payload.items; when missing, fall back to the first "array of objects" field (BUG-033:
 * outputs whose array field is not named items (e.g. players) used to never yield rows) -- aligned with the compile
 * side's items selector semantics ("map the list field to pageState.items"). */
export function itemsOf(payload: JSONRecord): JSONRecord[] {
  const items = payload.items;
  if (Array.isArray(items)) return items as JSONRecord[];
  for (const v of Object.values(payload)) {
    if (
      Array.isArray(v) &&
      v.length > 0 &&
      v.every((x) => x !== null && typeof x === 'object' && !Array.isArray(x))
    ) {
      return v as JSONRecord[];
    }
  }
  return [];
}

/** The lenient shape of an action step (shared by the main action ActionSpec and chain steps ActionStep). */
export type StepLike = { kind?: string; target?: string; params?: Record<string, string> };

/** Recursively finds a node by id (including dialog/container subtrees). */
export function findIn(nodes: PageNode[], id: string): PageNode | undefined {
  for (const n of nodes) {
    if (n.id === id) return n;
    if (n.children) {
      const hit = findIn(n.children, id);
      if (hit) return hit;
    }
  }
  return undefined;
}
