/** Composite page V5 T5.2: restricted binding expressions — parse, evaluate, JSON Pointer
 * conversion both ways (pure functions).
 *
 * Grammar (docs/dashboard/composite-editor-v5-design.md §4):
 *   expression = variable , { segment }
 *   variable   = <longest-prefix match over the page variable set> | "row"
 *   segment    = "." identifier | "[" integer "]"
 *
 * No JS eval / operators / function calls (V5 boundary).
 */

import { getIntl } from '@umijs/max';

/**
 * Error message localization: a pure-function module cannot useIntl, so messages are
 * resolved through getIntl at the time the error is produced (the consumer ExpressionInput
 * renders error directly as editor diagnostics). Outside the umi runtime (unit tests /
 * exceptions) it falls back to defaultMessage, consistent with the currentLocale() defense precedent.
 */
function exprError(
  id: string,
  defaultMessage: string,
  values?: Record<string, string | number>,
): string {
  try {
    return getIntl().formatMessage({ id, defaultMessage }, values);
  } catch {
    return defaultMessage;
  }
}

/** Expression reference: variable name + path segments (string property / numeric index). */
export type ExprRef = {
  /** Variable name: a page block variable (== the published spec block key) or the reserved word row (row context). */
  variable: string;
  path: Array<string | number>;
};

/** Parse result: when ok=false, error is a user-facing readable reason. */
export type ParseResult = { ok: true; ref: ExprRef } | { ok: false; error: string };

/** Reserved variable for the row context (available inside row action / row click / row select events). */
export const ROW_VARIABLE = 'row';

const EXPR_RE = /^\{\{([\s\S]*)\}\}$/;
const IDENT_RE = /^[a-zA-Z_][a-zA-Z0-9_]*$/;

/** Whether the text is a single-expression form (the whole string is one {{ }} pair; template mixing belongs to the V5.1 boundary and returns false to be treated as a literal). */
export function isSingleExpression(text: string): boolean {
  const m = EXPR_RE.exec(text.trim());
  return !!m && m[1].trim().length > 0;
}

/**
 * Longest-prefix match of variable names: when inner starts with a known variable name (followed by
 * `.`, `[`, or the end), the longest one wins. Legacy page keys containing dots (player.list) also
 * match (§3.3 read-back compatibility).
 */
export function matchVariable(inner: string, variables: Set<string>): string | undefined {
  let best: string | undefined;
  for (const name of variables) {
    if (!name || !inner.startsWith(name)) continue;
    const next = inner.charAt(name.length);
    if (next !== '' && next !== '.' && next !== '[') continue;
    if (!best || name.length > best.length) best = name;
  }
  return best;
}

/** Parses `{{expr}}` into an ExprRef; non-single-expression form / illegal syntax / unknown variable returns error. */
export function parseExpression(text: string, variables: Set<string>): ParseResult {
  const trimmed = text.trim();
  const m = EXPR_RE.exec(trimmed);
  if (!m) {
    // defaultMessage contains literal {{ }}, escaped per ICU syntax (consistent with the locale key values)
    return {
      ok: false,
      error: exprError(
        'component.pageRenderer.expression.error.notExpression',
        "不是表达式（应以 '{{' 开头、'}}' 结尾）",
      ),
    };
  }
  const inner = m[1].trim();
  if (!inner) {
    return {
      ok: false,
      error: exprError('component.pageRenderer.expression.error.empty', '表达式为空'),
    };
  }

  let variable = matchVariable(inner, variables);
  if (
    !variable &&
    (inner === ROW_VARIABLE ||
      inner.startsWith(`${ROW_VARIABLE}.`) ||
      inner.startsWith(`${ROW_VARIABLE}[`))
  ) {
    variable = ROW_VARIABLE;
  }
  if (!variable) {
    const unknown = inner.split(/[.[\]]/)[0];
    return {
      ok: false,
      error: exprError(
        'component.pageRenderer.expression.error.unknownVariable',
        `未知变量：${unknown}`,
        { variable: unknown },
      ),
    };
  }

  const path: Array<string | number> = [];
  let i = variable.length;
  while (i < inner.length) {
    const ch = inner[i];
    if (ch === '.') {
      const start = i + 1;
      let j = start;
      while (j < inner.length && inner[j] !== '.' && inner[j] !== '[') j += 1;
      const seg = inner.slice(start, j);
      if (!IDENT_RE.test(seg)) {
        return {
          ok: false,
          error: exprError(
            'component.pageRenderer.expression.error.illegalSegment',
            `非法路径段「${seg}」`,
            { segment: seg },
          ),
        };
      }
      path.push(seg);
      i = j;
      continue;
    }
    if (ch === '[') {
      const end = inner.indexOf(']', i);
      if (end < 0) {
        return {
          ok: false,
          error: exprError(
            'component.pageRenderer.expression.error.arrayIndexUnterminated',
            '数组下标缺少 ]',
          ),
        };
      }
      const raw = inner.slice(i + 1, end);
      if (!/^\d+$/.test(raw)) {
        return {
          ok: false,
          error: exprError(
            'component.pageRenderer.expression.error.illegalIndex',
            `非法数组下标「${raw}」`,
            { index: raw },
          ),
        };
      }
      path.push(Number(raw));
      i = end + 1;
      continue;
    }
    return {
      ok: false,
      error: exprError(
        'component.pageRenderer.expression.error.illegalCharacter',
        `非法字符「${ch}」`,
        { char: ch },
      ),
    };
  }
  return { ok: true, ref: { variable, path } };
}

/** ExprRef → JSON Pointer (/data/items/0/total; ~ and / are escaped per RFC6901). */
export function pathToPointer(path: Array<string | number>): string {
  if (!path.length) return '';
  return '/' + path.map((seg) => String(seg).replace(/~/g, '~0').replace(/\//g, '~1')).join('/');
}

/** JSON Pointer → path segments (purely numeric segments are restored to indexes; schema field names are never purely numeric, see the note in design §6). */
export function pointerToPath(pointer: string): Array<string | number> {
  if (!pointer || pointer === '/') return [];
  return pointer
    .replace(/^\//, '')
    .split('/')
    .map((token) => {
      const seg = token.replace(/~1/g, '/').replace(/~0/g, '~');
      return /^\d+$/.test(seg) ? Number(seg) : seg;
    });
}

/** ExprRef → dot-path text for display (playerListTable.data.items[0].uid). */
export function refToText(ref: ExprRef): string {
  let out = `{{${ref.variable}`;
  for (const seg of ref.path) {
    out += typeof seg === 'number' ? `[${seg}]` : `.${seg}`;
  }
  return `${out}}}`;
}

/** Evaluates state by ExprRef: if a segment is missing along the way, returns undefined (does not throw). */
export function resolveRef(
  ref: ExprRef,
  state: Record<string, unknown>,
  ctx?: Record<string, unknown>,
): unknown {
  let current: unknown = ref.variable === ROW_VARIABLE ? ctx : state[ref.variable];
  for (const seg of ref.path) {
    if (current === null || current === undefined) return undefined;
    if (typeof seg === 'number') {
      if (!Array.isArray(current) || seg >= current.length) return undefined;
      current = current[seg];
      continue;
    }
    if (typeof current !== 'object' || Array.isArray(current)) return undefined;
    current = (current as Record<string, unknown>)[seg];
  }
  return current;
}

/** Evaluates a bound string: single expression → evaluated; everything else (literal / template mixing) is returned as is. */
export function resolveExpression(
  text: string,
  state: Record<string, unknown>,
  ctx?: Record<string, unknown>,
  variables?: Set<string>,
): unknown {
  if (!isSingleExpression(text)) return text;
  const parsed = parseExpression(text, variables ?? new Set(Object.keys(state)));
  if (!parsed.ok) return text; // Lenient at evaluation time: a parse failure falls back to the literal (at edit time parseExpression diagnostics block it)
  return resolveRef(parsed.ref, state, ctx);
}
