import React, { useMemo } from 'react';
import { Empty, Tree } from 'antd';
import { FormattedMessage } from '@umijs/max';
import type { DataNode } from 'antd/es/tree';
import { getComponent } from './registry';
import type { PageNode } from './model';

/** The node label: title first, with the declared block key appended (instance identification, U5). */
function labelOf(n: PageNode, fallback: string): string {
  const base = String(n.props.title ?? fallback);
  const sk = typeof n.props.sectionKey === 'string' ? n.props.sectionKey.trim() : '';
  return sk ? `${base} (${sk})` : base;
}

/** Recursively full-depth (V2: components inside a tabs-page container must also be visible/selectable in the outline --
 * fine-grained canvas interaction inside a tab is limited, so the outline is the main entry for acting on in-page nodes).
 * Defined at module level: all references are stable symbols, so a useMemo dependency of [tree] is complete. */
const toData = (n: PageNode): DataNode => ({
  key: n.id,
  title: labelOf(
    n,
    String(n.props.content ?? n.props.functionId ?? getComponent(n.type)?.name ?? n.type),
  ),
  children: n.children?.length ? n.children.map(toData) : undefined,
});

/** The outline tree: component-tree navigation (click to locate and select; two-way synced with the canvas). */
export default function OutlinePanel({
  tree,
  selectedId,
  onSelect,
}: {
  tree: PageNode[];
  selectedId: string | null;
  onSelect: (id: string) => void;
}) {
  const data = useMemo<DataNode[]>(() => tree.map(toData), [tree]);

  if (tree.length === 0) {
    return (
      <Empty
        image={Empty.PRESENTED_IMAGE_SIMPLE}
        description={
          <FormattedMessage id="pages.pageStudio.editor.outline.empty" defaultMessage="页面为空" />
        }
        style={{ marginTop: 40 }}
      />
    );
  }

  return (
    <Tree
      treeData={data}
      defaultExpandAll
      blockNode
      selectedKeys={selectedId ? [selectedId] : []}
      onSelect={(keys) => {
        const id = String(keys[0] || '');
        if (id) onSelect(id);
      }}
    />
  );
}
