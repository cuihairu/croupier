import { getIntl } from '@umijs/max';
import type { JSONValue } from '@/types/dashboard';
import type { FunctionDescriptor } from '@/services/api/functions';
import type { PageNode } from './model';

// display metadata is evaluated via getIntl (a pure-constants module cannot useIntl; a SelectLang switch refreshes the whole page
// and re-evaluates afterward; precedent services/api/bugs.ts); the CompositeView enum values are a logical contract and stay untouched
const intl = getIntl();

export type CompositeView = 'table' | 'fields' | 'form' | 'actions';

export const VIEW_META: Record<CompositeView, { label: string; hint: string }> = {
  table: {
    label: intl.formatMessage({
      id: 'pages.pageStudio.compiler.view.table.label',
      defaultMessage: '表格',
    }),
    hint: intl.formatMessage({
      id: 'pages.pageStudio.compiler.view.table.hint',
      defaultMessage: '列表查询，展示多行数据',
    }),
  },
  fields: {
    label: intl.formatMessage({
      id: 'pages.pageStudio.compiler.view.fields.label',
      defaultMessage: '字段卡',
    }),
    hint: intl.formatMessage({
      id: 'pages.pageStudio.compiler.view.fields.hint',
      defaultMessage: '键值详情，单对象展示',
    }),
  },
  form: {
    label: intl.formatMessage({
      id: 'pages.pageStudio.compiler.view.form.label',
      defaultMessage: '操作表单',
    }),
    hint: intl.formatMessage({
      id: 'pages.pageStudio.compiler.view.form.hint',
      defaultMessage: '输入参数执行操作',
    }),
  },
  actions: {
    label: intl.formatMessage({
      id: 'pages.pageStudio.compiler.view.actions.label',
      defaultMessage: '按钮组',
    }),
    hint: intl.formatMessage({
      id: 'pages.pageStudio.compiler.view.actions.hint',
      defaultMessage: '无参动作，点击即执行',
    }),
  },
};

/** Extracts an object shape from a JSONValue (returns null when unsatisfied). */
function asObject(v: JSONValue | undefined): Record<string, JSONValue> | null {
  return v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, JSONValue>) : null;
}

/** The list of JSON Schema top-level property names (ordered). */
export function schemaProperties(schema: JSONValue | undefined): string[] {
  const props = asObject(asObject(schema)?.properties);
  if (!props) return [];
  return Object.keys(props);
}

/** Preview table row-field derivation (BUG-033): a list-shaped schema's top-level properties are container
 * fields like items/total and must not render as table columns. Row fields prefer the element properties of
 * the first "array-of-object" field (semantically the same source as mockData.generateMockOutput's row
 * generation and the compiler-side items selector); with no array field, top-level scalar properties are the
 * fallback (bare-rendering object/array values would crash); if still empty (no schema/unregistered) -> [] is
 * returned and the caller decides the backstop. */
export function rowFieldsOf(schema: JSONValue | undefined): string[] {
  const props = asObject(asObject(schema)?.properties);
  if (!props) return [];
  const entries = Object.entries(props);
  for (const [, ps] of entries) {
    const p = asObject(ps);
    if (p?.type === 'array') {
      const elementProps = asObject(asObject(p.items)?.properties);
      if (elementProps) return Object.keys(elementProps);
    }
  }
  return entries
    .filter(([, ps]) => {
      const t = asObject(ps)?.type;
      return t !== 'object' && t !== 'array';
    })
    .map(([k]) => k);
}

/** The JSON Schema required-field set. */
export function schemaRequired(schema: JSONValue | undefined): Set<string> {
  const req = asObject(schema)?.required;
  if (!Array.isArray(req)) return new Set();
  return new Set(req.filter((x): x is string => typeof x === 'string'));
}

/** Block input parameters (from the function's inputSchema). */
export function sectionParams(fn: FunctionDescriptor | undefined): {
  name: string;
  required: boolean;
}[] {
  if (!fn) return [];
  const req = schemaRequired(fn.inputSchema);
  return schemaProperties(fn.inputSchema).map((name) => ({ name, required: req.has(name) }));
}

/** Block output fields (from the function's outputSchema top-level properties). */
export function sectionOutputFields(fn: FunctionDescriptor | undefined): string[] {
  return schemaProperties(fn?.outputSchema);
}

/**
 * Link-field verification: the upstream output's top-level fields are matched by name against this
 * block's input parameters (at runtime, same-named fields merge into the downstream input). Returns
 * the matchability of each dependency.
 */
export function linkageCheck(
  deps: { key: string; title: string; outputs: string[] }[],
  params: { name: string; required: boolean }[],
): {
  depKey: string;
  depTitle: string;
  matched: string[];
  unmatchedParams: string[];
}[] {
  return deps.map((d) => {
    const outs = new Set(d.outputs);
    const matched = params.filter((p) => outs.has(p.name)).map((p) => p.name);
    const unmatched = params.filter(
      (p) => p.required && !outs.has(p.name) && p.name !== 'game_id' && p.name !== 'env',
    );
    return {
      depKey: d.key,
      depTitle: d.title,
      matched,
      unmatchedParams: unmatched.map((p) => p.name),
    };
  });
}

/** Derives the default view from the function's capabilities. */
export function defaultView(fn: FunctionDescriptor | undefined): CompositeView {
  const op = fn?.operation;
  if (op === 'list' || op === 'query' || op === 'search') return 'table';
  if (op === 'get') return 'fields';
  return 'form';
}

/** Parameterization candidates (U6): whitelisted node props (display-class) can be declared as template parameters. */
export type ParamCandidate = {
  key: string;
  nodeId: string;
  nodeTitle: string;
  prop: 'title' | 'span' | 'autoRun';
  propLabel: string;
  current: unknown;
};

const PARAM_PROPS: Array<{ prop: ParamCandidate['prop']; label: string }> = [
  {
    prop: 'title',
    label: intl.formatMessage({
      id: 'pages.pageStudio.compiler.paramProp.title',
      defaultMessage: '标题',
    }),
  },
  {
    prop: 'span',
    label: intl.formatMessage({
      id: 'pages.pageStudio.compiler.paramProp.span',
      defaultMessage: '栅格宽度',
    }),
  },
  {
    prop: 'autoRun',
    label: intl.formatMessage({
      id: 'pages.pageStudio.compiler.paramProp.autoRun',
      defaultMessage: '自动执行',
    }),
  },
];

/** Scans the node subtree's whitelisted props to build parameterization candidates (title is always listed; others only when present). */
export function scanParamCandidates(nodes: PageNode[]): ParamCandidate[] {
  const out: ParamCandidate[] = [];
  const walk = (list: PageNode[]) => {
    for (const n of list) {
      if (n.type !== 'modal' && n.type !== 'container' && n.type !== 'text') {
        for (const { prop, label } of PARAM_PROPS) {
          if (prop === 'title' || n.props[prop] !== undefined) {
            out.push({
              key: `${n.id}.${prop}`,
              nodeId: n.id,
              nodeTitle: String(n.props.title ?? n.type),
              prop,
              propLabel: label,
              current: n.props[prop],
            });
          }
        }
      }
      if (n.children) walk(n.children);
    }
  };
  walk(nodes);
  return out;
}

export function derivePageKey(functionIds: string[]): string {
  const resources = Array.from(new Set(functionIds.map((id) => id.split('.')[0]).filter(Boolean)));
  return resources.length ? resources.join('-') : '';
}
