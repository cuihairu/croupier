/** SUI-046: the component-template end-to-end walkthrough (regression
 * anchor). Using the server-generator-produced CRUD template (the
 * persisted isomorphic shape of crud--player: a table + a detail dialog
 * + create/edit/delete dialogs) as the representative template, walk
 * the full client chain once: insert (instantiateTemplateDetailed) ->
 * publish payload (compileTree):
 * - insert: every node of the copied page config gets a fresh id,
 *   in-template sectionKeys are stripped (auto re-assigned at compile
 *   time), internal references (row-action targetSection / dialog
 *   onClick.target / write-form onSuccess.refreshNode.target) re-map by
 *   idMap with no danglers, and row identity params pass through
 *   verbatim;
 * - publish: the compiled artifact aligns with the backend
 *   CompositeSectionRequest -- the table's autoRun, row-action targets
 *   resolving into the new dialog group (modal-<id tail 6>, the auto
 *   naming after declared sectionKeys are stripped), the create entry
 *   compiling into a table toolbar button, delete carrying the danger
 *   flag, and the write success chain refreshing the table.
 * The execute side is covered by the PageRenderer composite-renderer
 * suite and online accept-and-publish evidence (see
 * docs/review/composite-component-audit-2026-11-26.md). */
import { instantiateTemplateDetailed } from '../ComponentLibrary';
import type { ComponentTemplateDTO } from '../ComponentLibrary';
import { compileTree } from '../compiler';
import type { PageNode } from '../model';
import type { CompositeSection } from '@/types/dashboard';

/** Isomorphic with the persisted tree of
 * internal/api/component/generator.go:buildCRUDTree (the crud--player
 * measured content, fetched from the demo-game/demo live stack on
 * 2026-11-26). */
function crudPlayerTemplate(): ComponentTemplateDTO {
  const modal = (id: string, title: string, child: PageNode): PageNode => ({
    id,
    type: 'modal',
    props: { title, width: 'medium', sectionKey: id },
    children: [child],
  });
  const form = (id: string, functionId: string): PageNode => ({
    id,
    type: 'fnForm',
    props: {
      functionId,
      span: 24,
      display: 'inline',
      onSuccess: { kind: 'refreshNode', target: 'table' },
    },
  });
  return {
    key: 'crud--player',
    name: { 'zh-CN': '玩家管理', 'en-US': 'Player management' },
    category: '资源管理',
    builtin: true,
    digest: 'f375e4686c93',
    requiredFunctions: [
      'player.list',
      'player.get',
      'player.create',
      'player.update',
      'player.delete',
    ],
    tree: [
      {
        id: 'table',
        type: 'fnTable',
        props: {
          span: 24,
          title: 'player',
          autoRun: true,
          columns: [],
          functionId: 'player.list',
          rowActions: [
            { label: '查看详情', params: { id: '{{row.id}}' }, targetSection: 'detail-modal' },
            { label: '编辑', params: { id: '{{row.id}}' }, targetSection: 'edit-modal' },
            {
              label: '删除',
              danger: true,
              params: { id: '{{row.id}}' },
              targetSection: 'delete-modal',
            },
          ],
        },
      },
      modal('detail-modal', '详情', {
        id: 'detail-fields',
        type: 'fnFields',
        props: { span: 24, autoRun: true, functionId: 'player.get' },
      }),
      {
        id: 'create-btn',
        type: 'button',
        props: { title: '新建', onClick: { kind: 'openModal', target: 'create-modal' } },
      },
      modal('create-modal', '新建', form('create-form', 'player.create')),
      modal('edit-modal', '编辑', form('edit-form', 'player.update')),
      modal('delete-modal', '删除确认', form('delete-form', 'player.delete')),
    ],
  };
}

describe('SUI-046 代表模板走查：插入（复制后的页面配置）', () => {
  it('id 全量重分配 + sectionKey 剥离 + 内部引用重映射无悬空 + 参数原样保留', () => {
    const tpl = crudPlayerTemplate();
    const originalIds = [
      'table',
      'detail-modal',
      'detail-fields',
      'create-btn',
      'create-modal',
      'create-form',
      'edit-modal',
      'edit-form',
      'delete-modal',
      'delete-form',
    ];
    const { nodes, dangling } = instantiateTemplateDetailed(tpl);

    // 6 top-level nodes (the table + 4 dialogs + the create button), all re-id'd
    expect(nodes.map((n) => n.type)).toEqual([
      'fnTable',
      'modal',
      'button',
      'modal',
      'modal',
      'modal',
    ]);
    const allIds: string[] = [];
    const walk = (list: PageNode[]): void => {
      for (const n of list) {
        allIds.push(n.id);
        if (n.children) walk(n.children);
      }
    };
    walk(nodes);
    expect(allIds).toHaveLength(originalIds.length);
    for (const id of allIds) expect(originalIds).not.toContain(id);

    // in-template sectionKeys do not ride along with instance copies (U5): all three dialogs stripped, auto re-assigned at compile time
    for (const n of nodes) {
      if (n.type === 'modal') expect(n.props.sectionKey).toBeUndefined();
    }

    // no dangling references: in-template references (row actions/dialogs/refresh chain) all re-map cleanly
    expect(dangling).toEqual([]);

    // the row action's targetSection re-maps to the target dialog's new node id
    const [table, detailModal, createBtn, createModal, editModal, deleteModal] = nodes;
    expect(table.props.rowActions).toEqual([
      { label: '查看详情', params: { id: '{{row.id}}' }, targetSection: detailModal.id },
      { label: '编辑', params: { id: '{{row.id}}' }, targetSection: editModal.id },
      { label: '删除', danger: true, params: { id: '{{row.id}}' }, targetSection: deleteModal.id },
    ]);
    // the create button's dialog target and the write form's refresh target likewise land on the new ids
    expect(createBtn.props.onClick).toEqual({ kind: 'openModal', target: createModal.id });
    for (const m of [createModal, editModal, deleteModal]) {
      const formNode = (m.children ?? [])[0] as PageNode;
      expect(formNode.props.onSuccess).toEqual({ kind: 'refreshNode', target: table.id });
    }
    // function deps and row identity params preserved item by item (copy semantics must not tamper with bindings)
    expect(table.props.functionId).toBe('player.list');
    expect((createModal.children ?? [])[0].props.functionId).toBe('player.create');
  });
});

describe('SUI-046 代表模板走查：发布 payload（编译产物）', () => {
  it('表格 autoRun + 行操作/工具栏解析为新弹窗组 + 写操作成功链刷新表格', () => {
    const { nodes } = instantiateTemplateDetailed(crudPlayerTemplate());
    const { sections, blockers, warnings } = compileTree(nodes);
    expect(blockers).toEqual([]);
    expect(warnings).toEqual([]);

    const tableSection = sections.find((s) => s.view === 'table') as CompositeSection;
    expect(tableSection.functionId).toBe('player.list');
    expect(tableSection.autoRun).toBe(true);
    // after sectionKey stripping the dialog group auto-names modal-<new id tail 6>; the row-action/toolbar targets
    // correspond one by one (the re-map chain: template old id -> instance new id -> compiled group name)
    const groupOf = (node: PageNode): string => `modal-${node.id.slice(-6)}`;
    const [, detailModal, , createModal, editModal, deleteModal] = nodes;
    expect(tableSection.rowActions).toEqual([
      { label: '查看详情', targetSection: groupOf(detailModal), params: { id: 'row.id' } },
      { label: '编辑', targetSection: groupOf(editModal), params: { id: 'row.id' } },
      {
        label: '删除',
        targetSection: groupOf(deleteModal),
        params: { id: 'row.id' },
        danger: true,
      },
    ]);
    expect(tableSection.toolbarActions).toEqual([
      { label: '新建', targetSection: groupOf(createModal) },
    ]);

    // the four dialog blocks: detail (fields) + create/edit/delete (form), group names matching targets
    const dialogSections = sections.filter((s) => s.display === 'dialog');
    expect(dialogSections.map((s) => s.functionId)).toEqual([
      'player.get',
      'player.create',
      'player.update',
      'player.delete',
    ]);
    expect(dialogSections.map((s) => s.group)).toEqual([
      groupOf(detailModal),
      groupOf(createModal),
      groupOf(editModal),
      groupOf(deleteModal),
    ]);
    // the write success event chain compiles into refreshNode -> the table block's key (function id fallback)
    for (const s of dialogSections.filter((x) => x.view === 'form')) {
      expect(s.events).toEqual([
        { event: 'success', action: { kind: 'refreshNode', target: 'player.list' } },
      ]);
    }
    // the only table block's key is the refresh chain's target (fid-2/fid-3 incrementing when one function has multiple instances)
    expect(tableSection.key).toBe('player.list');
  });
});
