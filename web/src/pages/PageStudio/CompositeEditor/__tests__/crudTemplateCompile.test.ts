/** C1: the CRUD composite template tree produced by the
 * server-side component generator must compile into a
 * publishable composite page -- the create entry compiles into a
 * table toolbar button, the row actions (detail/edit/delete)
 * carry row-identity param mappings and delete carries a danger
 * confirmation, and a write dialog's success refreshes the
 * table. Without the write capability the matching entries are
 * not generated. */
import { compileTree } from '../compiler';
import type { PageNode } from '../model';
import type { CompositeSection } from '@/types/dashboard';

type CrudOpts = { create: boolean; update: boolean; delete: boolean };

/** Isomorphic with the output of internal/api/component/generator.go:buildCRUDTree. */
function crudTree(opts: CrudOpts): PageNode[] {
  const nodes: PageNode[] = [
    {
      id: 'table',
      type: 'fnTable',
      props: {
        functionId: 'player.list',
        title: 'player',
        span: 24,
        autoRun: true,
        columns: [],
        rowActions: [
          { label: '查看详情', targetSection: 'detail-modal', params: { uid: '{{row.uid}}' } },
          ...(opts.update
            ? [{ label: '编辑', targetSection: 'edit-modal', params: { uid: '{{row.uid}}' } }]
            : []),
          ...(opts.delete
            ? [
                {
                  label: '删除',
                  targetSection: 'delete-modal',
                  params: { uid: '{{row.uid}}' },
                  danger: true,
                },
              ]
            : []),
        ],
      },
    },
    {
      id: 'detail-modal',
      type: 'modal',
      props: { title: '详情', width: 'medium', sectionKey: 'detail-modal' },
      children: [
        {
          id: 'detail-fields',
          type: 'fnFields',
          props: { functionId: 'player.get', span: 24, autoRun: true },
        },
      ],
    },
  ];
  if (opts.create) {
    nodes.push(
      {
        id: 'create-btn',
        type: 'button',
        props: { title: '新建', onClick: { kind: 'openModal', target: 'create-modal' } },
      },
      {
        id: 'create-modal',
        type: 'modal',
        props: { title: '新建', width: 'medium', sectionKey: 'create-modal' },
        children: [
          {
            id: 'create-form',
            type: 'fnForm',
            props: {
              functionId: 'player.create',
              span: 24,
              display: 'inline',
              onSuccess: { kind: 'refreshNode', target: 'table' },
            },
          },
        ],
      },
    );
  }
  if (opts.update) {
    nodes.push({
      id: 'edit-modal',
      type: 'modal',
      props: { title: '编辑', width: 'medium', sectionKey: 'edit-modal' },
      children: [
        {
          id: 'edit-form',
          type: 'fnForm',
          props: {
            functionId: 'player.update',
            span: 24,
            display: 'inline',
            onSuccess: { kind: 'refreshNode', target: 'table' },
          },
        },
      ],
    });
  }
  if (opts.delete) {
    nodes.push({
      id: 'delete-modal',
      type: 'modal',
      props: { title: '删除确认', width: 'medium', sectionKey: 'delete-modal' },
      children: [
        {
          id: 'delete-form',
          type: 'fnForm',
          props: {
            functionId: 'player.delete',
            span: 24,
            display: 'inline',
            onSuccess: { kind: 'refreshNode', target: 'table' },
          },
        },
      ],
    });
  }
  return nodes;
}

describe('C1 生成的 CRUD 组合模板树可编译', () => {
  it('全能力：工具栏新建入口 + 三个行操作（删除危险确认）+ 弹窗成功刷新', () => {
    const { sections, blockers, warnings } = compileTree(
      crudTree({ create: true, update: true, delete: true }),
    );
    expect(blockers).toEqual([]);
    expect(warnings).toEqual([]);

    const tableSection = sections.find((s) => s.view === 'table') as CompositeSection;
    // row actions all kept (not culled by the "row action with an unconfigured target" warning); row identity mappings compile into row.<field>
    expect(tableSection.rowActions).toEqual([
      { label: '查看详情', targetSection: 'detail-modal', params: { uid: 'row.uid' } },
      { label: '编辑', targetSection: 'edit-modal', params: { uid: 'row.uid' } },
      {
        label: '删除',
        targetSection: 'delete-modal',
        params: { uid: 'row.uid' },
        danger: true,
      },
    ]);
    // the create entry compiles into a table toolbar button
    expect(tableSection.toolbarActions).toEqual([{ label: '新建', targetSection: 'create-modal' }]);
    // the four dialog sections (detail + three write ops); the row actions' targets each resolve to an independent dialog group
    const dialogSections = sections.filter((s) => s.display === 'dialog');
    expect(dialogSections.map((s) => s.functionId)).toEqual([
      'player.get',
      'player.create',
      'player.update',
      'player.delete',
    ]);
    expect(dialogSections.map((s) => s.group)).toEqual([
      'detail-modal',
      'create-modal',
      'edit-modal',
      'delete-modal',
    ]);
    // the write op's success event chain refreshes the table (compiled into a success event -> the refreshNode target section)
    for (const s of dialogSections.filter((x) => x.view === 'form')) {
      expect(s.events).toEqual([
        { event: 'success', action: { kind: 'refreshNode', target: 'player.list' } },
      ]);
    }
  });

  it('缺写能力：不生成对应入口，不留不可达弹窗', () => {
    const { sections, blockers, warnings } = compileTree(
      crudTree({ create: false, update: false, delete: false }),
    );
    expect(blockers).toEqual([]);
    expect(warnings).toEqual([]);
    const tableSection = sections.find((s) => s.view === 'table') as CompositeSection;
    expect(tableSection.rowActions).toEqual([
      { label: '查看详情', targetSection: 'detail-modal', params: { uid: 'row.uid' } },
    ]);
    expect(tableSection.toolbarActions).toBeUndefined();
    expect(sections.filter((s) => s.view === 'form').map((s) => s.functionId)).toEqual([]);
  });
});
