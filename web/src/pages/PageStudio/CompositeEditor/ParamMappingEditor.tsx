import React, { useCallback, useMemo } from 'react';
import { Input, Select, Space, Typography } from 'antd';
import { useIntl } from '@umijs/max';
import type { PageNode } from './model';
import type { FunctionDescriptor } from '@/services/api/functions';
import ExpressionInput from './ExpressionInput';
import { buildExprVariables, buildPathRoots, type ExprPathNode } from './exprVariables';

const { Text } = Typography;

export type InputAssignment = {
  param: string;
  kind: 'page_state' | 'literal';
  sourceNodeId?: string;
  field?: string;
  value?: unknown;
  /** Default fallback (U8): the literal used when an upstream field is missing/null (compiles to a transform default). */
  defaultValue?: unknown;
};

type ParamInfo = { name: string; required: boolean };

/** Fields available to source blocks (other nodes): fn* uses outputSchema, staticForm uses staticSchema. */
function fieldsOf(node: PageNode | undefined, fnById: Map<string, FunctionDescriptor>): string[] {
  if (!node) return [];
  if (node.type === 'staticForm') {
    const raw = node.props.staticSchema;
    try {
      const schema = typeof raw === 'string' ? JSON.parse(raw) : (raw as Record<string, unknown>);
      return Object.keys((schema?.properties ?? {}) as Record<string, unknown>);
    } catch {
      return [];
    }
  }
  const fid = String(node.props.functionId ?? '');
  const fn = fnById.get(fid);
  const raw = fn?.outputSchema;
  if (!raw) return [];
  try {
    const schema = typeof raw === 'string' ? JSON.parse(raw) : (raw as Record<string, unknown>);
    return Object.keys((schema?.properties ?? {}) as Record<string, unknown>);
  } catch {
    return [];
  }
}

/** The explicit parameter mapping editor (P0): each parameter <- source block.field / a fixed value; unlisted = auto. */
export default function ParamMappingEditor({
  fn,
  nodes,
  selfId,
  fnById,
  value,
  onChange,
}: {
  fn: FunctionDescriptor | undefined;
  nodes: PageNode[];
  selfId: string;
  fnById: Map<string, FunctionDescriptor>;
  value?: InputAssignment[];
  onChange: (v: InputAssignment[]) => void;
}) {
  const intl = useIntl();
  const params = useMemo<ParamInfo[]>(() => {
    const raw = fn?.inputSchema;
    let props: Record<string, unknown> = {};
    let required: string[] = [];
    try {
      const schema = typeof raw === 'string' ? JSON.parse(raw) : (raw as Record<string, unknown>);
      props = (schema?.properties ?? {}) as Record<string, unknown>;
      required = Array.isArray(schema?.required) ? (schema?.required as string[]) : [];
    } catch {
      props = {};
    }
    return Object.entries(props).map(([name]) => {
      return {
        name,
        required: required.includes(name),
      };
    });
  }, [fn?.inputSchema]);

  const sources = useMemo(
    () =>
      nodes
        .filter((n) => n.id !== selfId)
        .map((n) => ({ node: n, fields: fieldsOf(n, fnById) }))
        .filter((s) => s.fields.length > 0),
    [nodes, fnById, selfId],
  );

  // V5: the expression completion context (page variables + each variable's path tree; self is excluded to prevent self-reference)
  const exprVariables = useMemo(
    () => buildExprVariables(nodes.filter((n) => n.id !== selfId)),
    [nodes, selfId],
  );
  const nodeByVar = useMemo(() => {
    const map = new Map<string, PageNode>();
    const walk = (list: PageNode[]) => {
      for (const n of list) {
        const name = typeof n.props.sectionKey === 'string' ? n.props.sectionKey.trim() : '';
        if (name && !map.has(name)) map.set(name, n);
        if (n.children) walk(n.children);
      }
    };
    walk(nodes);
    return map;
  }, [nodes]);
  const rootsOf = useCallback(
    (name: string): ExprPathNode[] => buildPathRoots(nodeByVar.get(name), fnById),
    [nodeByVar, fnById],
  );

  const assignmentFor = (param: string) => (value ?? []).find((a) => a.param === param);

  const setAssignment = (param: string, next: InputAssignment | null) => {
    const rest = (value ?? []).filter((a) => a.param !== param);
    onChange(next ? [...rest, next] : rest);
  };

  if (!fn || params.length === 0) return null;

  return (
    <Space orientation="vertical" size={8} style={{ width: '100%' }}>
      <Text type="secondary" style={{ fontSize: 11, display: 'block' }}>
        {intl.formatMessage({
          id: 'pages.pageStudio.editor.paramMapping.hint',
          defaultMessage:
            '参数映射：默认取本区块表单值；跨区块取数在此显式声明（未列出的参数保持自动）。',
        })}
      </Text>
      {params.map((p) => {
        const a = assignmentFor(p.name);
        const kind = a?.kind ?? 'auto';
        const sourceNode = sources.find((s) => s.node.id === a?.sourceNodeId)?.node;
        const fieldOptions = fieldsOf(sourceNode, fnById).map((f) => ({ label: f, value: f }));
        return (
          <div
            key={p.name}
            style={{ border: '1px solid #f0f0f0', borderRadius: 6, padding: '6px 8px' }}
          >
            <Space size={4} wrap style={{ width: '100%' }}>
              <Text code style={{ fontSize: 12 }}>
                {p.name}
                {p.required ? ' *' : ''}
              </Text>
              <Select
                size="small"
                style={{ width: 110 }}
                value={kind}
                onChange={(v) => {
                  if (v === 'auto') setAssignment(p.name, null);
                  else if (v === 'literal')
                    setAssignment(p.name, { param: p.name, kind: 'literal', value: '' });
                  else {
                    const first = sources[0];
                    setAssignment(p.name, {
                      param: p.name,
                      kind: 'page_state',
                      sourceNodeId: first?.node.id ?? '',
                      field: first?.fields[0] ?? '',
                    });
                  }
                }}
                options={[
                  {
                    label: intl.formatMessage({
                      id: 'pages.pageStudio.editor.paramMapping.kind.auto',
                      defaultMessage: '自动',
                    }),
                    value: 'auto',
                  },
                  {
                    label: intl.formatMessage({
                      id: 'pages.pageStudio.editor.paramMapping.kind.upstream',
                      defaultMessage: '上游区块',
                    }),
                    value: 'page_state',
                  },
                  {
                    label: intl.formatMessage({
                      id: 'pages.pageStudio.editor.paramMapping.kind.literal',
                      defaultMessage: '固定值',
                    }),
                    value: 'literal',
                  },
                ]}
              />
            </Space>
            {kind === 'page_state' && (
              <Space size={4} style={{ marginTop: 4 }} wrap>
                <Select
                  size="small"
                  style={{ width: 150 }}
                  placeholder={intl.formatMessage({
                    id: 'pages.pageStudio.editor.paramMapping.sourcePlaceholder',
                    defaultMessage: '来源区块',
                  })}
                  value={a?.sourceNodeId || undefined}
                  onChange={(v) => {
                    const src = sources.find((s) => s.node.id === v);
                    setAssignment(p.name, {
                      param: p.name,
                      kind: 'page_state',
                      sourceNodeId: String(v),
                      field: fieldsOf(src?.node, fnById)[0] ?? '',
                    });
                  }}
                  options={sources.map((s) => ({
                    label: String(s.node.props.title ?? s.node.id),
                    value: s.node.id,
                  }))}
                />
                <Select
                  size="small"
                  style={{ width: 130 }}
                  placeholder={intl.formatMessage({
                    id: 'pages.pageStudio.editor.paramMapping.fieldPlaceholder',
                    defaultMessage: '字段',
                  })}
                  value={a?.field || undefined}
                  onChange={(v) =>
                    setAssignment(p.name, {
                      param: p.name,
                      kind: 'page_state',
                      sourceNodeId: a?.sourceNodeId ?? '',
                      field: String(v),
                      defaultValue: a?.defaultValue,
                    })
                  }
                  options={fieldOptions}
                />
                {a?.field && a.field !== p.name && (
                  <Text type="secondary" style={{ fontSize: 11 }}>
                    {intl.formatMessage(
                      {
                        id: 'pages.pageStudio.editor.paramMapping.renameHint',
                        defaultMessage: '改名 {field} → {param}',
                      },
                      { field: a.field, param: p.name },
                    )}
                  </Text>
                )}
                <Input
                  size="small"
                  style={{ width: 110 }}
                  placeholder={intl.formatMessage({
                    id: 'pages.pageStudio.editor.paramMapping.defaultPlaceholder',
                    defaultMessage: '缺省值（可选）',
                  })}
                  value={
                    a?.defaultValue === undefined || a.defaultValue === null
                      ? ''
                      : String(a.defaultValue)
                  }
                  onChange={(e) =>
                    setAssignment(p.name, {
                      param: p.name,
                      kind: 'page_state',
                      sourceNodeId: a?.sourceNodeId ?? '',
                      field: a?.field,
                      defaultValue: e.target.value === '' ? undefined : e.target.value,
                    })
                  }
                />
              </Space>
            )}
            {kind === 'literal' && (
              <ExpressionInput
                size="small"
                style={{ marginTop: 4 }}
                value={a?.value === undefined || a.value === null ? '' : String(a.value)}
                onChange={(v) =>
                  setAssignment(p.name, {
                    param: p.name,
                    kind: 'literal',
                    value: v,
                  })
                }
                variables={exprVariables}
                rootsOf={rootsOf}
                placeholder={intl.formatMessage({
                  id: 'pages.pageStudio.editor.paramMapping.literalPlaceholder',
                  defaultMessage: "固定值，或 '{{' 选择变量 '}}'",
                })}
              />
            )}
          </div>
        );
      })}
    </Space>
  );
}
