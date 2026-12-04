import React, { useMemo, useRef, useState } from 'react';
import { useDraggable } from '@dnd-kit/core';
import { Button, Empty, Input, Space, Tag, Tooltip, Typography } from 'antd';
import { SearchOutlined } from '@ant-design/icons';
import type { DataNode } from 'antd/es/tree';
import { Tree } from 'antd';
import type { FunctionDescriptor } from '@/services/api/functions';
import { allComponents } from './registry';
import { getScope, setScope, subscribeScope } from '@/stores/scope';
import { getMyGames } from '@/services/api/me';
import { request, useIntl } from '@umijs/max';
import { listDescriptors } from '@/services/api/functions';
import { defaultView } from './types';
import { viewTypeToComponent } from './components/builtin';

const { Text, Title } = Typography;

export interface AddFnEvent {
  fn: FunctionDescriptor;
  componentType: 'fnTable' | 'fnFields' | 'fnForm';
}

async function probeDescriptorCount(gameId: string, env: string): Promise<number> {
  try {
    const resp = await request<{ functions?: unknown[] } | unknown[]>(
      '/api/v1/functions/descriptors',
      { headers: { 'X-Game-ID': gameId, 'X-Env': env }, skipErrorHandler: true },
    );
    const list = Array.isArray(resp) ? resp : (resp?.functions ?? []);
    return Array.isArray(list) ? list.length : 0;
  } catch {
    return 0;
  }
}

/** Empty-state scope guide (T0.1 behavior migrated here). */
function ScopeGuide({ onReload }: { onReload: () => void }) {
  const intl = useIntl();
  const [scopes, setScopes] = useState<{ gameId: string; env: string; count: number }[]>([]);
  const [probing, setProbing] = useState(true);
  const current = getScope();

  React.useEffect(() => {
    let alive = true;
    void (async () => {
      try {
        const { games } = await getMyGames();
        const tasks: { gameId: string; env: string }[] = [];
        for (const g of games ?? [])
          for (const env of g.envs ?? []) tasks.push({ gameId: g.gameId ?? '', env });
        const results = await Promise.all(
          tasks
            .slice(0, 16)
            .map(async (t) => ({ ...t, count: await probeDescriptorCount(t.gameId, t.env) })),
        );
        if (alive) setScopes(results.filter((r) => r.count > 0 && r.gameId));
      } catch {
        if (alive) setScopes([]);
      } finally {
        if (alive) setProbing(false);
      }
    })();
    return () => {
      alive = false;
    };
  }, []);

  return (
    <div style={{ padding: 8 }}>
      <Empty
        image={Empty.PRESENTED_IMAGE_SIMPLE}
        description={intl.formatMessage(
          {
            id: 'pages.pageStudio.editor.panel.scopeEmpty',
            defaultMessage: '当前 scope（{gameId}/{env}）没有函数契约',
          },
          { gameId: current.gameId ?? '?', env: current.env ?? '?' },
        )}
      />
      {probing ? (
        <Text type="secondary" style={{ fontSize: 11 }}>
          {intl.formatMessage({
            id: 'pages.pageStudio.editor.panel.probing',
            defaultMessage: '正在探测各 scope 函数分布…',
          })}
        </Text>
      ) : scopes.filter((s) => s.gameId !== current.gameId || s.env !== current.env).length ===
        0 ? (
        <Text type="secondary" style={{ fontSize: 11 }}>
          {intl.formatMessage({
            id: 'pages.pageStudio.editor.panel.scopeEmptyOtherHint',
            defaultMessage: '其他 scope 也没有函数——请先通过 SDK/OpenAPI 注册函数',
          })}
        </Text>
      ) : (
        <Space orientation="vertical" size={4} style={{ width: '100%', marginTop: 8 }}>
          {scopes
            .filter((s) => s.gameId !== current.gameId || s.env !== current.env)
            .map((s) => (
              <Button
                key={`${s.gameId}/${s.env}`}
                type="link"
                onClick={() => {
                  setScope({ gameId: s.gameId, env: s.env });
                  onReload();
                }}
                style={{ fontSize: 12 }}
              >
                {intl.formatMessage(
                  {
                    id: 'pages.pageStudio.editor.panel.switchScope',
                    defaultMessage: '切换到 {gameId}/{env}（{count} 函数）',
                  },
                  { gameId: s.gameId, env: s.env, count: s.count },
                )}
              </Button>
            ))}
        </Space>
      )}
    </div>
  );
}

/** Component panel: basic component grid (scaffold instantiation) + function contract list (grouped by resource). */
export default function ComponentPanel({
  onAddBasic,
  onAddFunction,
  refreshKey,
}: {
  onAddBasic: (type: 'button' | 'modal' | 'container' | 'tabs' | 'text') => void;
  onAddFunction: (e: AddFnEvent) => void;
  /** External refresh signal (T9: re-fetch contracts after a successful in-editor binding,
   * so the "Unbound" Tag disappears). Skipped on first mount (the initial reloadKey effect
   * already fetched once on mount). */
  refreshKey?: number;
}) {
  const intl = useIntl();
  const [descriptors, setDescriptors] = useState<FunctionDescriptor[]>([]);
  const [loading, setLoading] = useState(false);
  const [search, setSearch] = useState('');
  const [reloadKey, setReloadKey] = useState(0);
  const firstRefresh = React.useRef(true);

  React.useEffect(() => {
    void (async () => {
      setLoading(true);
      try {
        setDescriptors(await listDescriptors());
      } catch {
        /* Global error toast */
      } finally {
        setLoading(false);
      }
    })();
  }, [reloadKey]);

  React.useEffect(() => {
    if (firstRefresh.current) {
      firstRefresh.current = false;
      return;
    }
    setReloadKey((k) => k + 1);
  }, [refreshKey]);

  React.useEffect(() => subscribeScope(() => setReloadKey((k) => k + 1)), []);

  // Constant forms do not appear under basic components: their creation entry is unified as the component
  // template page "Import constant" (saved as a constant template, then picked from the component library),
  // to avoid nudging users into producing empty forms that have no constant definition.
  const basics = useMemo(
    () => allComponents().filter((c) => c.category === 'basic' && c.type !== 'staticForm'),
    [],
  );

  const treeData = useMemo<DataNode[]>(() => {
    const byResource = new Map<string, FunctionDescriptor[]>();
    // Display group name used when resource is missing ("Other")
    const otherCat = intl.formatMessage({
      id: 'pages.pageStudio.editor.panel.categoryOther',
      defaultMessage: '其他',
    });
    for (const d of descriptors) {
      const rk = (d.resource || '').trim() || otherCat;
      if (!byResource.has(rk)) byResource.set(rk, []);
      byResource.get(rk)!.push(d);
    }
    const q = search.trim().toLowerCase();
    return Array.from(byResource.entries())
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([rk, fns]) => ({
        title: `${rk} (${fns.length})`,
        key: rk,
        selectable: false,
        children: fns
          .sort((a, b) => a.id.localeCompare(b.id))
          .filter((f) => !q || f.id.toLowerCase().includes(q))
          .map((f) => ({
            key: f.id,
            title: (
              <PanelDraggable
                data={{
                  source: 'panel',
                  kind: 'fn',
                  fn: f,
                  componentType: viewTypeToComponent(defaultView(f)),
                }}
                label={f.operation || f.id.split('.').pop() || f.id}
                compact
                suffix={
                  // T7/D2: unbound materials are tagged "Unbound". They can be dragged onto the canvas at
                  // design time and are not greyed out; a runtime must be bound before execution
                  // (T8 execution boundary fallback).
                  f.executionState === 'unbound' ? (
                    <Tooltip
                      title={intl.formatMessage({
                        id: 'pages.pageStudio.editor.panel.unboundTag.tooltip',
                        defaultMessage: '上传物料未绑定运行时：设计可用，执行前需绑定',
                      })}
                    >
                      <Tag color="gold" style={{ marginRight: 0, fontSize: 10 }}>
                        {intl.formatMessage({
                          id: 'pages.pageStudio.editor.panel.unboundTag',
                          defaultMessage: '未绑定',
                        })}
                      </Tag>
                    </Tooltip>
                  ) : undefined
                }
                onClick={() =>
                  onAddFunction({ fn: f, componentType: viewTypeToComponent(defaultView(f)) })
                }
              />
            ),
            isLeaf: true,
          })),
      }))
      .filter((n) => n.children.length > 0);
  }, [descriptors, search, intl, onAddFunction]);

  const fnMap = useMemo(() => {
    const m = new Map<string, FunctionDescriptor>();
    for (const d of descriptors) m.set(d.id, d);
    return m;
  }, [descriptors]);

  return (
    <div>
      <Title level={5} style={{ marginTop: 0, marginBottom: 8 }}>
        {intl.formatMessage({
          id: 'pages.pageStudio.editor.panel.basicsTitle',
          defaultMessage: '基础组件',
        })}
      </Title>
      <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 6, marginBottom: 16 }}>
        {basics.map((c) => (
          <button
            key={c.type}
            type="button"
            onClick={() => onAddBasic(c.type as 'button' | 'modal' | 'container' | 'tabs' | 'text')}
            style={{
              border: '1px solid #f0f0f0',
              borderRadius: 6,
              padding: '6px 8px',
              fontSize: 12,
              textAlign: 'center',
              background: '#fff',
              cursor: 'pointer',
            }}
          >
            {c.icon} {c.name}
          </button>
        ))}
      </div>

      <Title level={5} style={{ marginBottom: 8 }}>
        {intl.formatMessage({
          id: 'pages.pageStudio.editor.panel.fnTitle',
          defaultMessage: '函数组件',
        })}{' '}
        <Text type="secondary" style={{ fontSize: 11 }}>
          {descriptors.length}
        </Text>
      </Title>
      <Input
        size="small"
        allowClear
        prefix={<SearchOutlined style={{ color: '#999' }} />}
        placeholder={intl.formatMessage({
          id: 'pages.pageStudio.editor.panel.searchPlaceholder',
          defaultMessage: '搜索函数 / 资源',
        })}
        value={search}
        onChange={(e) => setSearch(e.target.value)}
        style={{ marginBottom: 8 }}
      />
      {loading ? (
        <Text type="secondary" style={{ fontSize: 11 }}>
          {intl.formatMessage({
            id: 'pages.pageStudio.editor.panel.loading',
            defaultMessage: '加载中…',
          })}
        </Text>
      ) : descriptors.length === 0 ? (
        <ScopeGuide onReload={() => setReloadKey((k) => k + 1)} />
      ) : treeData.length === 0 ? (
        <Empty
          description={intl.formatMessage({
            id: 'pages.pageStudio.editor.panel.noMatch',
            defaultMessage: '无匹配函数',
          })}
          image={Empty.PRESENTED_IMAGE_SIMPLE}
        />
      ) : (
        <Tree
          treeData={treeData}
          defaultExpandAll
          showLine={false}
          blockNode
          onSelect={(keys) => {
            const id = String(keys[0] || '');
            const fn = fnMap.get(id);
            if (fn) onAddFunction({ fn, componentType: viewTypeToComponent(defaultView(fn)) });
          }}
        />
      )}
    </div>
  );
}

/** Panel drag source: click = add to the canvas directly; drag = drop onto a chosen canvas landing point. */
function PanelDraggable({
  data,
  label,
  icon,
  suffix,
  compact,
  onClick,
}: {
  data: Record<string, unknown>;
  label: string;
  icon?: React.ReactNode;
  /** Label suffix (such as the unbound "Unbound" Tag, T7). */
  suffix?: React.ReactNode;
  compact?: boolean;
  onClick: () => void;
}) {
  // The id must be stable: if it changed on the re-render triggered by isDragging (previously Math.random()),
  // dnd-kit's active item became stale -> onDragEnd could not get data -> dragging into the canvas failed
  // silently (observed in production).
  const idRef = useRef(`panel:${label}:${Math.random().toString(36).slice(2, 7)}`);
  const { attributes, listeners, setNodeRef, isDragging } = useDraggable({
    id: idRef.current,
    data,
  });
  return (
    // dnd-kit's attributes/listeners provide role="button", tabIndex and keyboard listeners
    // (the drag handle is the keyboard entry point); jsx-a11y static analysis cannot see into
    // the spread listener object, so the two warnings are waived here as already keyboard-interactive.
    // eslint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-static-element-interactions
    <div
      ref={setNodeRef}
      {...attributes}
      {...listeners}
      onClick={onClick}
      style={{
        border: compact ? 'none' : '1px solid #f0f0f0',
        borderRadius: 6,
        padding: compact ? '1px 4px' : '6px 8px',
        fontSize: 12,
        textAlign: compact ? 'left' : 'center',
        background: '#fff',
        cursor: 'grab',
        opacity: isDragging ? 0.4 : 1,
        display: compact ? 'flex' : 'block',
        gap: 6,
        alignItems: 'center',
        touchAction: 'none',
      }}
    >
      {icon ? <span>{icon}</span> : null}
      <Text code={compact} style={{ fontSize: compact ? 12 : undefined }}>
        {label}
      </Text>
      {suffix}
    </div>
  );
}
