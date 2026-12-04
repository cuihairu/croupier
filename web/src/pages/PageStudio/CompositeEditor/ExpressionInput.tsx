/** Composite page V5 T5.4: ExpressionInput -- expression input + two-level completion + instant validation.
 *
 * Design §5.1:
 * - typing `{{` pops up variable completion (name + title + type); after a variable is picked, path
 *   completion continues (branch -> schema field, level by level);
 * - instant validation: unknown variable / invalid syntax -> error (red border); a path field not in the schema ->
 *   warning (yellow border; the schema may be incomplete, not blocking);
 * - not starting with `{{` = a literal (no validation).
 * Completion is computed from "the token being edited at the tail of the text" (append-style insertion, the usual cursor-at-end usage).
 */
import React, { useMemo, useState } from 'react';
import { AutoComplete, Input, Typography } from 'antd';
import { getIntl, useIntl } from '@umijs/max';
import {
  isSingleExpression,
  matchVariable,
  parseExpression,
  ROW_VARIABLE,
} from '@/components/PageRenderer/expression';
import type { ExprPathNode, ExprVariable } from './exprVariables';

const { Text } = Typography;

export type ExpressionSuggestion = {
  /** The inserted completion text (replaces the trailing unfinished token). */
  insert: string;
  /** Display text. */
  label: string;
  /** Display sub-text (title/type). */
  hint?: string;
};

/** Computes completion candidates for the tail token of the text. */
export function computeSuggestions(
  text: string,
  variables: ExprVariable[],
  rootsOf: (variable: string) => ExprPathNode[],
  rowFields?: string[],
): ExpressionSuggestion[] {
  // unclosed {{ -- an expression is being typed
  const open = text.lastIndexOf('{{');
  if (open < 0 || text.indexOf('}}', open) >= 0) return [];
  const inner = text.slice(open + 2);
  if (inner.includes('}}')) return [];

  const names = new Set(variables.map((v) => v.name));
  const known = [...names, ...(rowFields?.length ? [ROW_VARIABLE] : [])];
  const variable = matchVariable(inner, new Set(known));
  if (!variable) {
    // still typing a variable name: filter the variable list by prefix
    const prefix = inner.toLowerCase();
    return variables
      .filter((v) => !prefix || v.name.toLowerCase().startsWith(prefix))
      .slice(0, 12)
      .concat(
        rowFields?.length && ROW_VARIABLE.startsWith(prefix)
          ? [
              {
                name: ROW_VARIABLE,
                kind: 'row' as const,
                title: getIntl().formatMessage({
                  id: 'pages.pageStudio.editor.expression.rowVariableHint',
                  defaultMessage: '当前行（行操作上下文）',
                }),
              },
            ]
          : [],
      )
      .map((v) => ({
        insert: `{{${v.name}`,
        label: v.name,
        hint: v.title ? `${v.title}（${v.kind}）` : v.kind,
      }));
  }

  // variable decided: complete the path. Walk the tree by the completed segments typed so far, filtering the trailing unfinished segment.
  const rest = inner.slice(variable.length);
  let nodes: ExprPathNode[] =
    variable === ROW_VARIABLE ? (rowFields ?? []).map((f) => ({ segment: f })) : rootsOf(variable);
  const tokens = rest.split('.');
  const partial = tokens[tokens.length - 1] ?? '';
  const walked = tokens.slice(0, -1).filter((t) => t.trim() !== '');
  for (const seg of walked) {
    const clean = seg.replace(/\[\d+\]/g, '');
    const hit = nodes.find((n) => n.segment === clean);
    nodes = hit?.children ?? [];
    if (!nodes.length) break;
  }
  const lower = partial.toLowerCase();
  return nodes
    .filter((n) => !lower || n.segment.toLowerCase().startsWith(lower))
    .slice(0, 16)
    .map((n) => {
      const head = tokens.slice(0, -1).filter(Boolean).join('.');
      const insert = `{{${variable}${head ? `.${head}` : ''}.${n.segment}}}`;
      return { insert, label: n.segment, hint: n.children?.length ? '▸' : undefined };
    });
}

/** Validation: error = syntax / unknown variable; warning = a path field not in the schema. */
export function validateExpressionInput(
  text: string,
  variables: Set<string>,
  rowFields: string[] | undefined,
  rootsOf: (variable: string) => ExprPathNode[],
): { level: 'error' | 'warning'; message: string } | undefined {
  if (!isSingleExpression(text)) return undefined;
  const parsed = parseExpression(text, variables);
  if (!parsed.ok) {
    // a missing row context does not count as an unknown-variable error (it may run inside a row action)
    if (text.trim().startsWith(`{{${ROW_VARIABLE}.`) && !rowFields?.length) return undefined;
    return { level: 'error', message: parsed.error };
  }
  const { variable, path } = parsed.ref;
  if (variable === ROW_VARIABLE) {
    if (!rowFields?.length) return undefined;
    const field = String(path[0] ?? '');
    if (path.length === 1 && field && !rowFields.includes(field)) {
      return {
        level: 'warning',
        message: getIntl().formatMessage(
          {
            id: 'pages.pageStudio.editor.expression.rowFieldMissing',
            defaultMessage: '行字段「{field}」不在当前表格输出 schema 中',
          },
          { field },
        ),
      };
    }
    return undefined;
  }
  // path walks the tree: a missing segment -> warning (the schema may be incomplete, not blocking the save)
  let nodes = rootsOf(variable);
  for (const seg of path) {
    const name = typeof seg === 'number' ? '' : seg;
    const hit = nodes.find((n) => n.segment === name);
    if (!hit) {
      return nodes.length
        ? {
            level: 'warning',
            message: getIntl().formatMessage(
              {
                id: 'pages.pageStudio.editor.expression.pathSegmentMissing',
                defaultMessage: '路径段「{name}」不在 {variable} 的 schema 候选中',
              },
              { name, variable },
            ),
          }
        : undefined;
    }
    nodes = hit.children ?? [];
  }
  return undefined;
}

const ExpressionInput: React.FC<{
  value: string;
  onChange: (v: string) => void;
  /** Page variable list (named components in the tree). */
  variables: ExprVariable[];
  /** Variable -> path-tree root. */
  rootsOf: (variable: string) => ExprPathNode[];
  /** Row-context field (passed when editing row actions / row events). */
  rowFields?: string[];
  placeholder?: string;
  style?: React.CSSProperties;
  size?: 'small' | 'middle';
}> = ({ value, onChange, variables, rootsOf, rowFields, placeholder, style, size }) => {
  const intl = useIntl();
  const [focused, setFocused] = useState(false);
  const nameSet = useMemo(() => new Set(variables.map((v) => v.name)), [variables]);
  const suggestions = useMemo(
    () => computeSuggestions(value, variables, rootsOf, rowFields),
    [value, variables, rootsOf, rowFields],
  );
  const diagnostic = useMemo(
    () => validateExpressionInput(value, nameSet, rowFields, rootsOf),
    [value, nameSet, rowFields, rootsOf],
  );

  return (
    <div style={style}>
      <AutoComplete
        size={size}
        style={{ width: '100%' }}
        open={focused && suggestions.length > 0}
        value={value}
        onSearch={(text) => onChange(text)}
        onChange={(text) => onChange(text)}
        onFocus={() => setFocused(true)}
        onBlur={() => setFocused(false)}
        options={suggestions.map((s) => ({
          value: s.insert,
          label: (
            <span>
              <Text code style={{ fontSize: 12 }}>
                {s.label}
              </Text>
              {s.hint && (
                <Text type="secondary" style={{ fontSize: 11, marginLeft: 8 }}>
                  {s.hint}
                </Text>
              )}
            </span>
          ),
        }))}
      >
        <Input
          size={size}
          placeholder={
            placeholder ??
            intl.formatMessage({
              id: 'pages.pageStudio.editor.expression.placeholder',
              defaultMessage: "字面量，或 '{{' 选择变量 '}}'",
            })
          }
          allowClear
          status={diagnostic?.level === 'error' ? 'error' : undefined}
          suffix={
            diagnostic ? (
              <Text
                type={diagnostic.level === 'error' ? 'danger' : 'warning'}
                style={{ fontSize: 11 }}
                title={diagnostic.message}
              >
                {diagnostic.level === 'error' ? '✕' : '⚠'}
              </Text>
            ) : undefined
          }
        />
      </AutoComplete>
      {diagnostic && (
        <Text
          type={diagnostic.level === 'error' ? 'danger' : 'warning'}
          style={{ fontSize: 11, display: 'block', marginTop: 2 }}
        >
          {diagnostic.message}
        </Text>
      )}
    </div>
  );
};

export default ExpressionInput;
