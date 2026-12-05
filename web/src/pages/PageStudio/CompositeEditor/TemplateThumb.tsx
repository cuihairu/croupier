import React from 'react';
import type { PageNode } from './model';

/**
 * Template structure thumbnails: PageNode[] -> lightweight wireframes (pure divs, class names tpl-thumb-* for test targeting).
 * Design tradeoff: no real components are instantiated (rendering antd live for dozens of cards costs too much);
 * structure semantics alone conveys the template shape -- table = header + row lines, form = label/input rows,
 * button = rounded block, modal = purple frame + inner form rows, container = nested frame. Widths follow span share.
 */

const BOX_GAP = 3;

function spanPct(node: PageNode): number {
  const raw = Number(node.props.span ?? 24);
  const span = Number.isFinite(raw) && raw >= 4 && raw <= 24 ? raw : 24;
  return (span / 24) * 100;
}

function Rows({ count, className }: { count: number; className: string }) {
  return (
    <>
      {Array.from({ length: count }, (_, i) => (
        <div key={i} className={className} style={{ height: 3, borderRadius: 1 }} />
      ))}
    </>
  );
}

function NodeThumb({ node }: { node: PageNode }) {
  const common: React.CSSProperties = {
    borderRadius: 3,
    border: '1px solid #d9d9d9',
    background: '#fff',
    padding: 3,
    display: 'flex',
    flexDirection: 'column',
    gap: 2,
  };

  if (node.type === 'button') {
    return (
      <div
        className="tpl-thumb__btn"
        style={{
          width: 36,
          height: 12,
          borderRadius: 6,
          background: 'var(--brand-2)',
          opacity: 0.75,
        }}
      />
    );
  }
  if (node.type === 'text') {
    return (
      <div
        className="tpl-thumb__text"
        style={{ height: 4, borderRadius: 2, background: '#bfbfbf' }}
      />
    );
  }
  if (node.type === 'modal') {
    return (
      <div
        className="tpl-thumb__modal"
        style={{ ...common, width: `${spanPct(node)}%`, border: '1px solid #b37feb' }}
      >
        <div style={{ height: 4, borderRadius: 2, background: '#d3b8f5' }} />
        <div style={{ height: 3, borderRadius: 1, background: '#f0f0f0' }} />
        <div style={{ height: 3, borderRadius: 1, background: '#f0f0f0' }} />
      </div>
    );
  }
  if (node.type === 'container' && node.children?.length) {
    return (
      <div
        className="tpl-thumb__container"
        style={{ ...common, width: `${spanPct(node)}%`, gap: BOX_GAP }}
      >
        {node.children.slice(0, 3).map((c) => (
          <NodeThumb key={c.id} node={c} />
        ))}
      </div>
    );
  }
  // fnTable (header + row lines) / fnForm, staticForm, fnFields (label/input rows)
  const isTable = node.type === 'fnTable';
  const cls = isTable
    ? 'tpl-thumb__table'
    : node.type === 'fnFields'
      ? 'tpl-thumb__fields'
      : 'tpl-thumb__form';
  return (
    <div className={cls} style={{ ...common, width: `${spanPct(node)}%` }}>
      {isTable && <div style={{ height: 4, borderRadius: 1, background: '#91caff' }} />}
      <Rows count={isTable ? 3 : 2} className={isTable ? 'tpl-thumb__trow' : 'tpl-thumb__frow'} />
    </div>
  );
}

/** The thumbnail container: root-level nodes laid out in order; beyond 4 an overflow "+N" badge shows. */
export default function TemplateThumb({ tree }: { tree: PageNode[] }) {
  if (!tree.length) return null;
  return (
    <div
      className="tpl-thumb"
      style={{
        display: 'flex',
        flexWrap: 'wrap',
        gap: BOX_GAP,
        padding: '5px 4px',
        background: '#f5f5f5',
        borderRadius: 4,
        marginBottom: 4,
      }}
    >
      {tree.slice(0, 4).map((n) => (
        <NodeThumb key={n.id} node={n} />
      ))}
      {tree.length > 4 && (
        <div
          className="tpl-thumb__more"
          style={{ fontSize: 10, color: '#999', alignSelf: 'center' }}
        >
          +{tree.length - 4}
        </div>
      )}
    </div>
  );
}
