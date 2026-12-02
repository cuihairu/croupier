import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Button, Empty, Input, Space, Spin, Tag, Typography } from 'antd';
import { AppstoreOutlined, PlusOutlined, SearchOutlined } from '@ant-design/icons';
import { useDraggable } from '@dnd-kit/core';
import { request, useIntl } from '@umijs/max';
import { nodeId, type PageNode } from './model';
import TemplateThumb from './TemplateThumb';
import { localizedText } from '@/utils/localizedText';
import type { LocalizedText } from '@/types/dashboard';

const { Text, Title } = Typography;

/** Component template DTO (backend /api/v1/component-templates). */
export interface ComponentTemplateDTO {
  key: string;
  name: LocalizedText;
  description?: LocalizedText;
  category?: string;
  icon?: string;
  requiredFunctions?: string[];
  /** Parameter definitions (U6): at instantiation, replace the whitelisted prop of the matching node by value. */
  params?: ComponentTemplateParam[];
  tree: PageNode[];
  builtin: boolean;
  /** Template content digest (U11 update reminder): comparing the page
   * snapshot against it yields "new version available". Old backends or
   * non-migrated rows may lack it. */
  digest?: string;
  /** Last content update time (U11). */
  updatedAt?: string;
  /** The contract has changed; the builtin template needs a "regenerate from contract" refresh. */
  stale?: boolean;
}

/** Template parameter definition (aligned with the backend TemplateParam). */
export interface ComponentTemplateParam {
  key: string;
  label?: LocalizedText;
  nodeId: string;
  prop: string;
  default?: unknown;
}

/** Fetch the component template list. */
async function fetchTemplates(): Promise<ComponentTemplateDTO[]> {
  const resp = (await request('/api/v1/component-templates', {
    skipErrorHandler: true,
  })) as { items?: ComponentTemplateDTO[] } | ComponentTemplateDTO[];
  const items = Array.isArray(resp) ? resp : (resp?.items ?? []);
  return items;
}

/** U7: dangling references that still point outside the template after instantiation (the branch where remapping keeps the old id). */
export interface DanglingTemplateRef {
  /** New node id carrying the dangling reference */
  nodeId: string;
  /** Node title (for locating in hints; falls back to the component type name) */
  nodeTitle: string;
  /** Prop the reference lives in (onClick / refreshOnNode / inputAssignments / rowActions) */
  prop: string;
  /** Reference kind: action target / linkage dependency / parameter mapping source / row-action dialog target */
  kind: 'action' | 'refresh' | 'assignment' | 'rowAction';
  /** Raw dangling reference value (a node id outside the template, kept after instantiation) */
  ref: string;
  /** Location description (main action / chain step N / mapping N / row action N) */
  detail?: string;
}

/**
 * Instantiate a component template: copy the subtree + reallocate ids +
 * remap internal references + apply parameter values (U6).
 * Reference shapes: target=node id in onClick/onSuccess/onRowClick;
 * rowActions.targetSection=node id.
 * Two-pass clone: first pre-assign all new ids (so reference remapping is
 * independent of the order references appear in), then copy and remap;
 * nested objects are copied before remapping (the template cache stays
 * unpolluted). Params replace whitelisted props (title/span/autoRun) keyed
 * by nodeId -> new id; params not provided fall back to default.
 */
export function instantiateTemplate(
  tpl: ComponentTemplateDTO,
  paramValues?: Record<string, unknown>,
): PageNode[] {
  return instantiateTemplateDetailed(tpl, paramValues).nodes;
}

/**
 * Instantiate (with dangling-reference detection, U7): references inside
 * the template are remapped through idMap; references pointing at nodes
 * outside the template (other blocks on the canvas when the template was
 * saved) cannot be remapped, so the old id is kept and recorded in the
 * dangling list — the editor uses it to surface "linkage disconnected"
 * and offer a quick reconnect, instead of silently losing it (previously
 * only a compile-time warning at save time caught this).
 */
export function instantiateTemplateDetailed(
  tpl: ComponentTemplateDTO,
  paramValues?: Record<string, unknown>,
): { nodes: PageNode[]; dangling: DanglingTemplateRef[] } {
  const idMap = new Map<string, string>();
  const preassign = (nodes: PageNode[]) => {
    for (const node of nodes) {
      idMap.set(node.id, nodeId(node.type));
      if (node.children) preassign(node.children);
    }
  };
  preassign(tpl.tree ?? []);

  // Parameter values apply by new node id (nodeId -> paramValues/prop override; missing falls back to default)
  const applyParams = (node: PageNode, props: Record<string, unknown>) => {
    for (const param of tpl.params ?? []) {
      if (param.nodeId !== node.id) continue;
      if (paramValues && param.key in paramValues) {
        props[param.prop] = paramValues[param.key];
      } else if (param.default !== undefined) {
        props[param.prop] = param.default;
      }
    }
  };

  const dangling: DanglingTemplateRef[] = [];
  const report = (
    node: PageNode,
    prop: string,
    kind: DanglingTemplateRef['kind'],
    ref: string,
    detail?: string,
  ) => {
    dangling.push({
      nodeId: idMap.get(node.id) ?? node.id,
      nodeTitle: String(node.props.title ?? node.type),
      prop,
      kind,
      ref,
      detail,
    });
  };

  const clone = (node: PageNode): PageNode => {
    const props = { ...node.props } as Record<string, unknown>;
    // Section keys are not copied with the template (each instance allocates its own, avoiding multi-instance clashes; U5)
    delete props.sectionKey;
    applyParams(node, props);
    for (const key of Object.keys(props)) {
      if (key.startsWith('on') && props[key] && typeof props[key] === 'object') {
        const a = props[key] as { target?: string; chain?: Array<{ target?: string }> };
        const copied: { target?: string; chain?: Array<{ target?: string }> } = {
          ...a,
          chain: a.chain?.map((s) => ({ ...s })),
        };
        if (copied.target) {
          if (idMap.has(copied.target)) {
            copied.target = idMap.get(copied.target);
          } else {
            report(node, key, 'action', copied.target);
          }
        }
        for (const [i, step] of (copied.chain ?? []).entries()) {
          if (!step.target) continue;
          if (idMap.has(step.target)) {
            step.target = idMap.get(step.target);
          } else {
            report(node, key, 'action', step.target, `chain ${i + 1}`);
          }
        }
        props[key] = copied;
      }
      // refreshOnNode: node-id references inside the template -> remap to new-tree node ids
      if (key === 'refreshOnNode' && Array.isArray(props[key])) {
        props[key] = (props[key] as string[]).map((nid) => {
          const mapped = idMap.get(nid);
          if (mapped) return mapped;
          report(node, key, 'refresh', nid);
          return nid;
        });
      }
      // inputAssignments: sourceNodeId is remapped the same way
      if (key === 'inputAssignments' && Array.isArray(props[key])) {
        props[key] = (props[key] as Array<{ sourceNodeId?: string } & Record<string, unknown>>).map(
          (m, i) => {
            if (!m.sourceNodeId) return { ...m };
            const mapped = idMap.get(m.sourceNodeId);
            if (mapped) return { ...m, sourceNodeId: mapped };
            report(node, key, 'assignment', m.sourceNodeId, `assignment ${i + 1}`);
            return { ...m };
          },
        );
      }
      if (key === 'rowActions' && Array.isArray(props[key])) {
        props[key] = (
          props[key] as Array<{ targetSection?: string } & Record<string, unknown>>
        ).map((ra, i) => {
          if (!ra.targetSection || idMap.has(ra.targetSection)) {
            return {
              ...ra,
              targetSection:
                ra.targetSection && idMap.has(ra.targetSection)
                  ? idMap.get(ra.targetSection)
                  : ra.targetSection,
            };
          }
          report(node, key, 'rowAction', ra.targetSection, `rowAction ${i + 1}`);
          return { ...ra };
        });
      }
    }
    return {
      ...node,
      id: idMap.get(node.id) ?? node.id,
      props,
      children: node.children?.map(clone),
    };
  };
  return { nodes: (tpl.tree ?? []).map(clone), dangling };
}

/** One reconnect fix (U7): replace the old reference value inside the node carrying the dangling reference with the target node id. */
export interface TemplateRefFix {
  nodeId: string;
  kind: DanglingTemplateRef['kind'];
  prop: string;
  /** Old reference value (matched and replaced by value; unmatched references are left alone) */
  ref: string;
  /** Reconnect target node id */
  target: string;
}

/** Re-attach dangling references to canvas nodes: locate the node by
 * nodeId, find the reference slot by prop/kind, match and replace by old
 * value (ref). Pure function (does not mutate its input); returns the
 * original array when nothing matches. */
export function reconnectTemplateRefs(nodes: PageNode[], fixes: TemplateRefFix[]): PageNode[] {
  if (fixes.length === 0) return nodes;
  const applyFix = (value: unknown, fix: TemplateRefFix): unknown => {
    switch (fix.kind) {
      case 'action': {
        const a = value as { target?: string; chain?: Array<{ target?: string }> };
        const copied: { target?: string; chain?: Array<{ target?: string }> } = {
          ...a,
          chain: a.chain?.map((s) => ({ ...s })),
        };
        if (copied.target === fix.ref) copied.target = fix.target;
        for (const step of copied.chain ?? []) {
          if (step.target === fix.ref) step.target = fix.target;
        }
        return copied;
      }
      case 'refresh':
        return (value as string[]).map((v) => (v === fix.ref ? fix.target : v));
      case 'assignment':
        return (value as Array<{ sourceNodeId?: string }>).map((m) =>
          m.sourceNodeId === fix.ref ? { ...m, sourceNodeId: fix.target } : m,
        );
      case 'rowAction':
        return (value as Array<{ targetSection?: string }>).map((ra) =>
          ra.targetSection === fix.ref ? { ...ra, targetSection: fix.target } : ra,
        );
      default:
        return value;
    }
  };
  const walk = (list: PageNode[]): PageNode[] =>
    list.map((node) => {
      const mine = fixes.filter((f) => f.nodeId === node.id);
      const props = mine.length > 0 ? { ...(node.props as Record<string, unknown>) } : node.props;
      for (const fix of mine) {
        if (fix.prop in props) props[fix.prop] = applyFix(props[fix.prop], fix);
      }
      return node.children
        ? { ...node, props, children: walk(node.children) }
        : mine.length > 0
          ? { ...node, props }
          : node;
    });
  return walk(nodes);
}

/** Component library panel: browse/search/click-or-drag component templates in. */
export default function ComponentLibrary({
  availableFnIds,
  onInsert,
  onCreateFromCanvas,
}: {
  /** Set of function ids available in the current scope (for checking component dependencies). */
  availableFnIds: Set<string>;
  onInsert: (
    nodes: PageNode[],
    template: ComponentTemplateDTO,
    dangling?: DanglingTemplateRef[],
  ) => void;
  /** "Create from canvas selection" entry (discoverability V1): the editor wires up the save flow. */
  onCreateFromCanvas?: () => void;
}) {
  const intl = useIntl();
  const [templates, setTemplates] = useState<ComponentTemplateDTO[]>([]);
  const [loading, setLoading] = useState(false);
  const [search, setSearch] = useState('');

  useEffect(() => {
    setLoading(true);
    fetchTemplates()
      .then(setTemplates)
      .catch(() => setTemplates([]))
      .finally(() => setLoading(false));
  }, []);

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return templates;
    return templates.filter((t) => {
      // Search matching shares the same source as display: go through localizedText's unified fallback
      const name = localizedText(t.name, 'zh-CN', t.key);
      return (
        name.toLowerCase().includes(q) ||
        (t.category ?? '').toLowerCase().includes(q) ||
        t.key.toLowerCase().includes(q)
      );
    });
  }, [templates, search]);

  const grouped = useMemo(() => {
    const byCat = new Map<string, ComponentTemplateDTO[]>();
    // Display fallback when the category is missing: builtin/custom (group names with the same semantics as templates.tag.builtin)
    const builtinCat = intl.formatMessage({
      id: 'pages.pageStudio.editor.library.category.builtin',
      defaultMessage: '内置',
    });
    const customCat = intl.formatMessage({
      id: 'pages.pageStudio.editor.library.category.custom',
      defaultMessage: '自定义',
    });
    for (const t of filtered) {
      const cat = t.category || (t.builtin ? builtinCat : customCat);
      if (!byCat.has(cat)) byCat.set(cat, []);
      byCat.get(cat)!.push(t);
    }
    return Array.from(byCat.entries()).sort(([a], [b]) => a.localeCompare(b));
  }, [filtered, intl]);

  const checkAvailable = useCallback(
    (tpl: ComponentTemplateDTO): { ok: boolean; missing: string[] } => {
      const missing = (tpl.requiredFunctions ?? []).filter((fid) => !availableFnIds.has(fid));
      return { ok: missing.length === 0, missing };
    },
    [availableFnIds],
  );

  if (loading) {
    return (
      <div style={{ textAlign: 'center', padding: 40 }}>
        <Spin size="small" />
        <Text type="secondary" style={{ marginLeft: 8, fontSize: 12 }}>
          {intl.formatMessage({
            id: 'pages.pageStudio.editor.library.loading',
            defaultMessage: '加载组件库…',
          })}
        </Text>
      </div>
    );
  }

  if (templates.length === 0) {
    return (
      <Empty
        image={Empty.PRESENTED_IMAGE_SIMPLE}
        description={
          <Space orientation="vertical" size={4}>
            <Text type="secondary" style={{ fontSize: 12 }}>
              {intl.formatMessage({
                id: 'pages.pageStudio.editor.library.empty',
                defaultMessage: '暂无组件模板',
              })}
            </Text>
            <Text type="secondary" style={{ fontSize: 11 }}>
              {intl.formatMessage({
                id: 'pages.pageStudio.editor.library.emptyHint',
                defaultMessage: '选中画布多个节点 → 顶栏「保存为组件」可创建',
              })}
            </Text>
          </Space>
        }
        style={{ marginTop: 40 }}
      />
    );
  }

  return (
    <div>
      {onCreateFromCanvas && (
        <Button
          size="small"
          block
          icon={<PlusOutlined />}
          onClick={onCreateFromCanvas}
          style={{ marginBottom: 8 }}
        >
          {intl.formatMessage({
            id: 'pages.pageStudio.editor.library.createFromCanvas',
            defaultMessage: '从画布选中创建',
          })}
        </Button>
      )}
      <Input
        size="small"
        allowClear
        prefix={<SearchOutlined style={{ color: '#999' }} />}
        placeholder={intl.formatMessage({
          id: 'pages.pageStudio.editor.library.searchPlaceholder',
          defaultMessage: '搜索组件',
        })}
        value={search}
        onChange={(e) => setSearch(e.target.value)}
        style={{ marginBottom: 8 }}
      />
      {grouped.map(([category, items]) => (
        <div key={category} style={{ marginBottom: 12 }}>
          <Title level={5} style={{ fontSize: 12, marginBottom: 4, color: '#666' }}>
            {category}
          </Title>
          {items.map((tpl) => {
            const { ok, missing } = checkAvailable(tpl);
            const name = localizedText(tpl.name, 'zh-CN', tpl.key);
            const desc = localizedText(tpl.description, 'zh-CN');
            return (
              <TemplateDraggable
                key={tpl.key}
                tpl={tpl}
                missing={ok ? [] : missing}
                onInsert={onInsert}
              >
                <Space size={6}>
                  <AppstoreOutlined style={{ color: 'var(--brand-2)' }} />
                  <Text strong style={{ fontSize: 12 }}>
                    {name}
                  </Text>
                  {tpl.builtin && (
                    <Tag style={{ marginRight: 0, fontSize: 10 }}>
                      {intl.formatMessage({
                        id: 'pages.pageStudio.templates.tag.builtin',
                        defaultMessage: '内置',
                      })}
                    </Tag>
                  )}
                  {tpl.stale && (
                    <Tag color="orange" style={{ marginRight: 0, fontSize: 10 }}>
                      {intl.formatMessage({
                        id: 'pages.pageStudio.templates.tag.stale',
                        defaultMessage: '已过期',
                      })}
                    </Tag>
                  )}
                </Space>
                {desc && (
                  <div>
                    <Text type="secondary" style={{ fontSize: 11 }}>
                      {desc}
                    </Text>
                  </div>
                )}
                <TemplateThumb tree={tpl.tree ?? []} />
                {!ok && (
                  <div>
                    <Text type="danger" style={{ fontSize: 11 }}>
                      {intl.formatMessage(
                        {
                          id: 'pages.pageStudio.editor.library.missingFunctions',
                          defaultMessage: '缺少函数：{fns}',
                        },
                        { fns: missing.join(', ') },
                      )}
                    </Text>
                  </div>
                )}
              </TemplateDraggable>
            );
          })}
        </div>
      ))}
      <div style={{ marginTop: 8, textAlign: 'center' }}>
        <a
          href="/functions/component-templates"
          target="_blank"
          rel="noreferrer"
          style={{ fontSize: 12 }}
        >
          {intl.formatMessage({
            id: 'pages.pageStudio.editor.library.manageLink',
            defaultMessage: '管理组件模板 →',
          })}
        </a>
      </div>
    </div>
  );
}

function TemplateDraggable({
  tpl,
  missing,
  onInsert,
  children,
}: {
  tpl: ComponentTemplateDTO;
  missing: string[];
  onInsert: (
    nodes: PageNode[],
    template: ComponentTemplateDTO,
    dangling?: DanglingTemplateRef[],
  ) => void;
  children: React.ReactNode;
}) {
  // The id must be stable (see the PanelDraggable comment): if the id
  // changes during an isDragging re-render, onDragEnd cannot get the data
  // and the drag-in silently fails.
  const idRef = useRef(`panel:tpl:${tpl.key}`);
  const { attributes, listeners, setNodeRef, isDragging } = useDraggable({
    id: idRef.current,
    data: { source: 'panel', kind: 'template', tpl, missing },
  });
  const ok = missing.length === 0;
  return (
    <div
      ref={setNodeRef}
      {...attributes}
      {...listeners}
      onClick={() => {
        if (!ok) return;
        // Parameterized template (U6): throw it up to the parent to open the parameter form (onInsert([], tpl)); instantiate after confirmation
        if (tpl.params?.length) {
          onInsert([], tpl);
          return;
        }
        const { nodes, dangling } = instantiateTemplateDetailed(tpl);
        onInsert(nodes, tpl, dangling);
      }}
      style={{
        border: '1px solid #f0f0f0',
        borderRadius: 6,
        padding: '8px 10px',
        marginBottom: 6,
        cursor: ok ? 'grab' : 'not-allowed',
        opacity: isDragging ? 0.4 : ok ? 1 : 0.5,
        background: '#fff',
        touchAction: 'none',
      }}
    >
      {children}
    </div>
  );
}
