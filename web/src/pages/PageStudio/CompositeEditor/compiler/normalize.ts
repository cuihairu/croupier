import { getIntl } from '@umijs/max';
import {
  isSingleExpression,
  parseExpression,
  ROW_VARIABLE,
} from '@/components/PageRenderer/expression';
import type { PaginationSpec } from '@/types/dashboard';

// A pure-function module cannot useIntl: diagnostic copy resolves via getIntl (precedent services/api/bugs.ts)
const intl = getIntl();

/** Row-action parameter normalization (a standalone compile-side step). */
/**
 * Row-action parameter normalization (V5 §6): {{row.field}} -> row.field (keeping the existing row.field semantics);
 * variable expressions outside the row context are not supported by the runtime (row-action parameters read only the current row) --
 * warn and keep them as literals, never silently drop.
 */
export function normalizeRowActionParams(
  params: Record<string, string> | undefined,
  tableTitle: unknown,
  sectionKeys: Set<string>,
  warnings: string[],
): Record<string, string> | undefined {
  if (!params || typeof params !== 'object') return undefined;
  const out: Record<string, string> = {};
  for (const [param, value] of Object.entries(params)) {
    if (typeof value === 'string' && isSingleExpression(value)) {
      const parsed = parseExpression(value, sectionKeys);
      if (parsed.ok && parsed.ref.variable === ROW_VARIABLE) {
        const [head, ...rest] = parsed.ref.path;
        if (rest.length === 0) {
          out[param] = `row.${String(head)}`;
        } else {
          // Nested row paths ({{row.a.b}}): the publish side only supports single-segment row.field; multi-segment evaluation is always undefined
          warnings.push(
            intl.formatMessage(
              {
                id: 'pages.pageStudio.compiler.warning.rowActionParamNestedPath',
                defaultMessage:
                  '表格「{title}」行操作参数「{param}」的嵌套字段「{path}」发布后无法求值，已按字面量保存',
              },
              {
                title: String(tableTitle ?? ''),
                param,
                path: parsed.ref.path.map(String).join('.'),
              },
            ),
          );
          out[param] = value;
        }
        continue;
      }
      warnings.push(
        intl.formatMessage(
          {
            id: 'pages.pageStudio.compiler.warning.rowActionParamRowOnly',
            // Literal {{ }} inside defaultMessage is escaped per ICU syntax as '{{' '}}' (the rendered result matches the original text)
            defaultMessage:
              "表格「{title}」行操作参数「{param}」的表达式「{value}」仅支持 '{{'row.字段'}}'，已按字面量保存",
          },
          { title: String(tableTitle ?? ''), param, value },
        ),
      );
    }
    out[param] = String(value);
  }
  return Object.keys(out).length ? out : undefined;
}

const PAGINATION_MAX_SIZE = 200;

/** Server-side pagination normalization (D3, compile side): only an explicit enabled=true passes through; every other shape
 * (missing/off/non-object/array) counts as off -- composite pages never infer pagination, and a mistaken enable makes
 * functions that ignore page/pageSize return everything, giving identical content per page and a page count inflated to the upper bound.
 * defaultSize/pageSizes normalize with the same clamp as the renderer ([1,200]): empty and illegal values
 * are dropped, duplicates deduped, counts ascending.
 */
export function normalizePaginationProp(raw: unknown): PaginationSpec | undefined {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return undefined;
  const cfg = raw as { enabled?: unknown; defaultSize?: unknown; pageSizes?: unknown };
  if (cfg.enabled !== true) return undefined;
  const clamp = (n: number): number => Math.min(PAGINATION_MAX_SIZE, Math.max(1, Math.floor(n)));
  const size = Number(cfg.defaultSize);
  const sizes = Array.isArray(cfg.pageSizes)
    ? cfg.pageSizes
        .map((v) => Number(v))
        .filter((v) => Number.isFinite(v) && v > 0)
        .map(clamp)
    : [];
  return {
    enabled: true,
    ...(Number.isFinite(size) && size > 0 ? { defaultSize: clamp(size) } : {}),
    ...(sizes.length > 0 ? { pageSizes: [...new Set(sizes)].sort((a, b) => a - b) } : {}),
  };
}

/** Row-selection normalization (D2, compile side): only an explicit multiple=true enables checkbox multi-select
 * and the selection bar; missing/off/non-object/array all count as not enabled -- composite pages never infer row selection,
 * keeping the existing single-select radio (the rowSelected event semantics unchanged). identityKey passes through
 * non-empty strings as-is; when absent the renderer falls back from table.identityKey to row-index order (cross-page
 * selection retention needs a stable identity column; without one, keys can misalign across pages -- the editor warns).
 */
export function normalizeSelectionProp(
  raw: unknown,
): { multiple?: boolean; identityKey?: string } | undefined {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return undefined;
  const cfg = raw as { multiple?: unknown; identityKey?: unknown };
  if (cfg.multiple !== true) return undefined;
  const identityKey =
    typeof cfg.identityKey === 'string' && cfg.identityKey.trim()
      ? cfg.identityKey.trim()
      : undefined;
  return identityKey ? { multiple: true, identityKey } : { multiple: true };
}
