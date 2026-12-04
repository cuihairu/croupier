/** Contract consistency (the hard fields-line-up guarantee): compileTree output's
 * field surface must align exactly with the backend CompositeSectionRequest
 * (internal/service/contract_service.go) json tags -- extra fields are silently
 * dropped by Go; missing fields or wrong shapes are rejected by validation.
 * This test drives a full-feature tree and asserts the field whitelist and
 * value shapes section by section.
 */
import { compileTree, decompileToTree } from '../compiler';
import { type PageNode } from '../model';

/** The backend-allowed field whitelist (mapped against CompositeSectionRequest json tags). */
const SECTION_ALLOWED_KEYS = [
  'key',
  'group',
  'events',
  'functionId',
  'view',
  'title',
  'span',
  'autoRun',
  'refreshOn',
  'static',
  'form',
  'inputAssignments',
  'display',
  'tab',
  'cardTitle',
  'visibleWhen',
  'cascadePolicy',
  'rowActions',
  'toolbarActions',
  'onSuccessRefresh',
  'columns',
] as const;
const ACTION_ALLOWED_KEYS = ['label', 'targetSection', 'params', 'danger', 'chain'] as const;
const ASSIGNMENT_ALLOWED_KEYS = ['target', 'kind', 'key', 'path', 'value'] as const;
const EVENT_ALLOWED_KEYS = ['event', 'action', 'chain'] as const;
const ACTION_STEP_ALLOWED_KEYS = ['kind', 'target', 'params'] as const;
const VIEWS = ['table', 'fields', 'form'];

function keysOf(value: unknown): string[] {
  return value && typeof value === 'object' ? Object.keys(value) : [];
}

function expectKeysWithin(label: string, value: unknown, allowed: readonly string[]) {
  const extra = keysOf(value).filter((k) => !allowed.includes(k));
  if (extra.length > 0) {
    throw new Error(`${label}: 多余字段 [${extra.join(',')}]`);
  }
  expect(extra).toEqual([]);
}

/** The full-feature tree: static / two functions with multiple instances / row
 * actions / toolbar buttons / event chains / explicit param mappings (the
 * page_state branch path + literal) / modal grouping / refreshOn /
 * onSuccessRefresh. */
function buildFullTree(): PageNode[] {
  const table: PageNode = {
    id: 'tbl1',
    type: 'fnTable',
    props: {
      sectionKey: 'playerListTable',
      functionId: 'player.list',
      title: '玩家列表',
      span: 24,
      autoRun: true,
      refreshOnNode: ['sf1'],
      columns: ['uid', 'nickname'],
      rowActions: [
        {
          label: '发邮件',
          targetSection: 'modal1',
          params: { playerId: 'row.uid' },
          danger: false,
        },
        {
          label: '封禁',
          targetSection: 'modal1',
          params: { playerId: 'row.uid' },
          danger: true,
        },
      ],
      onRowClick: {
        kind: 'showMessage',
        target: '',
        params: { message: 'clicked' },
        chain: [
          { kind: 'runBinding', target: 'form1', params: { playerId: '{{row.uid}}' } },
          { kind: 'closeModal', target: '' },
        ],
      },
      onRowSelected: {
        kind: 'openModal',
        target: 'modal1',
        params: { playerId: '{{playerListTable.selectedRow.uid}}' },
      },
    },
  };
  const button1: PageNode = {
    id: 'btn1',
    type: 'button',
    props: {
      title: '刷新列表',
      onClick: { kind: 'refreshNode', target: 'tbl1' },
    },
  };
  const button2: PageNode = {
    id: 'btn2',
    type: 'button',
    props: {
      title: '帮助',
      onClick: {
        kind: 'showMessage',
        target: '',
        params: { message: 'hello' },
        chain: [{ kind: 'navigate', target: '', params: { url: 'https://example.com' } }],
      },
    },
  };
  const button3: PageNode = {
    id: 'btn3',
    type: 'button',
    props: {
      title: '批量发邮件',
      onClick: {
        kind: 'openModal',
        target: 'modal1',
        params: { playerId: '{{playerListTable.selectedRow.uid}}' },
      },
    },
  };
  const staticForm: PageNode = {
    id: 'sf1',
    type: 'staticForm',
    props: {
      sectionKey: 'filterForm',
      title: '筛选',
      span: 8,
      staticSchema: '{"type":"object","properties":{"keyword":{"type":"string"}}}',
    },
  };
  const form: PageNode = {
    id: 'form1',
    type: 'fnForm',
    props: {
      sectionKey: 'mailSendForm',
      functionId: 'mail.send',
      title: '发邮件',
      display: 'dialog',
      inputAssignments: [
        { param: 'playerId', kind: 'page_state', sourceNodeId: 'tbl1', field: 'selectedRow/uid' },
        { param: 'keyword', kind: 'page_state', sourceNodeId: 'sf1', field: 'values/keyword' },
        { param: 'total', kind: 'literal', value: '{{playerListTable.data.total}}' },
        { param: 'title', kind: 'literal', value: '固定标题' },
      ],
      onSuccessRefresh: { kind: 'refreshNode', target: 'tbl1' },
    },
  };
  const modal: PageNode = {
    id: 'modal1',
    type: 'modal',
    props: { sectionKey: 'mailSendModal', title: '发邮件弹窗', width: 'medium' },
    children: [form],
  };
  const fields: PageNode = {
    id: 'fld1',
    type: 'fnFields',
    props: {
      sectionKey: 'playerGetFields',
      functionId: 'player.get',
      title: '玩家详情',
      span: 24,
      // U10 section-level conditional display: the edit-state {expr,op,value} compiles into the wire leaf condition
      visibleWhen: { expr: '{{filterForm.values.mode}}', op: 'equals', value: 'advanced' },
    },
  };
  const table2: PageNode = {
    id: 'tbl2',
    type: 'fnTable',
    props: { functionId: 'player.list', title: '玩家列表副本', span: 24 },
  };
  // V2 tab container: two pages (list page = table + button; filter page = always-on form)
  const tabsNode: PageNode = {
    id: 'tabs1',
    type: 'tabs',
    props: { sectionKey: 'mainTabs' },
    children: [
      {
        id: 'tab-page-1',
        type: 'container',
        props: { title: '列表页', span: 24 },
        children: [
          {
            id: 'tbl3',
            type: 'fnTable',
            props: {
              sectionKey: 'vipListTable',
              functionId: 'vip.rank',
              title: 'VIP 榜',
              span: 24,
            },
          },
          {
            id: 'btn4',
            type: 'button',
            props: { title: '刷新榜单', onClick: { kind: 'refreshNode', target: 'tbl3' } },
          },
        ],
      },
      {
        id: 'tab-page-2',
        type: 'container',
        props: { title: '筛选页', span: 24 },
        children: [
          {
            id: 'sf2',
            type: 'staticForm',
            props: {
              sectionKey: 'vipFilterForm',
              title: 'VIP 筛选',
              span: 12,
              staticSchema: '{"type":"object","properties":{"level":{"type":"string"}}}',
            },
          },
        ],
      },
    ],
  };
  return [table, staticForm, button1, button2, button3, modal, fields, table2, tabsNode];
}

describe('compileTree ↔ CompositeSectionRequest 字段面对齐', () => {
  const { sections } = compileTree(buildFullTree());
  const byKey = Object.fromEntries(sections.map((s) => [s.key, s]));

  it('每个区块字段 ⊆ 后端白名单（Go 不会静默丢字段）', () => {
    for (const section of sections) {
      expectKeysWithin(`section[${section.key}]`, section, SECTION_ALLOWED_KEYS);
      for (const ra of section.rowActions ?? []) {
        expectKeysWithin(`rowAction[${section.key}]`, ra, ACTION_ALLOWED_KEYS);
      }
      for (const ta of section.toolbarActions ?? []) {
        expectKeysWithin(`toolbarAction[${section.key}]`, ta, ACTION_ALLOWED_KEYS);
      }
      for (const ia of section.inputAssignments ?? []) {
        expectKeysWithin(`inputAssignment[${section.key}]`, ia, ASSIGNMENT_ALLOWED_KEYS);
      }
      for (const ev of section.events ?? []) {
        expectKeysWithin(`event[${section.key}]`, ev, EVENT_ALLOWED_KEYS);
        expectKeysWithin(`event.action[${section.key}]`, ev.action, ACTION_STEP_ALLOWED_KEYS);
        for (const st of ev.chain ?? []) {
          expectKeysWithin(`event.chain[${section.key}]`, st, ACTION_STEP_ALLOWED_KEYS);
        }
      }
    }
  });

  it('值形态对齐：view 枚举 / title 字符串 / span 数值 / static 带 jsonSchema', () => {
    for (const section of sections) {
      expect(VIEWS).toContain(section.view);
      expect(typeof section.title).toBe('string');
      expect(typeof section.span).toBe('number');
      expect(typeof section.autoRun).toBe('boolean');
    }
    const sf = byKey['filterForm'];
    expect(sf.static).toBe(true);
    expect(sf.functionId).toBe('');
    expect((sf.form?.jsonSchema as Record<string, unknown>).properties).toBeDefined();
  });

  it('各组合特征如实编译', () => {
    // Table: row actions + events + refreshOn (section key shape) + toolbar buttons
    const table = byKey['playerListTable'];
    expect(table.view).toBe('table');
    expect(table.columns).toEqual(['uid', 'nickname']);
    expect(table.rowActions).toHaveLength(2);
    // The row-action target = the modal group name (the modal sectionKey, stable)
    expect(table.rowActions?.[0]).toMatchObject({
      label: '发邮件',
      targetSection: 'mailSendModal',
      params: { playerId: 'row.uid' },
    });
    expect(table.rowActions?.[1].danger).toBe(true);
    expect(table.refreshOn).toContain('filterForm');
    // Row click event + chain
    const rowClick = table.events?.find((e) => e.event === 'rowClick');
    expect(rowClick?.action).toMatchObject({ kind: 'showMessage', params: { message: 'clicked' } });
    expect(rowClick?.chain?.[0]).toMatchObject({
      kind: 'runBinding',
      target: 'mailSendForm',
      params: { playerId: '{{row.uid}}' },
    });
    // Selection event: expression params pass through verbatim
    const rowSelected = table.events?.find((e) => e.event === 'rowSelected');
    expect(rowSelected?.action.params?.playerId).toBe('{{playerListTable.selectedRow.uid}}');
    // Toolbar buttons (button nodes compile onto the nearest table)
    const toolbar = table.toolbarActions ?? [];
    expect(toolbar.map((t) => t.label)).toEqual(['刷新列表', '帮助', '批量发邮件']);
    expect(toolbar[0].chain?.[0].kind).toBe('refreshNode');
    // Action button without a target: the main action itself compiles to chain[0], extraChain follows
    expect(toolbar[1].chain?.[0]).toMatchObject({
      kind: 'showMessage',
      params: { message: 'hello' },
    });
    expect(toolbar[1].chain?.[1]).toMatchObject({
      kind: 'navigate',
      params: { url: 'https://example.com' },
    });
    // openModal button: prefill params preserved (compilation used to silently drop them -- the contract regression point)
    expect(toolbar[2]).toMatchObject({
      label: '批量发邮件',
      targetSection: 'mailSendModal',
      params: { playerId: '{{playerListTable.selectedRow.uid}}' },
    });

    // Modal form: display/group + the four param mapping kinds
    const form = byKey['mailSendForm'];
    expect(form.display).toBe('dialog');
    expect(form.group).toBe('mailSendModal');
    const ia = Object.fromEntries((form.inputAssignments ?? []).map((a) => [a.target, a]));
    expect(ia['/playerId']).toMatchObject({
      kind: 'page_state',
      key: 'playerListTable',
      path: '/selectedRow/uid',
    });
    expect(ia['/keyword']).toMatchObject({
      kind: 'page_state',
      key: 'filterForm',
      path: '/values/keyword',
    });
    expect(ia['/total']).toMatchObject({
      kind: 'page_state',
      key: 'playerListTable',
      path: '/data/total',
    });
    expect(ia['/title']).toMatchObject({ kind: 'literal', value: '固定标题' });
    expect(form.onSuccessRefresh).toEqual(['playerListTable']);

    // Multi-instance keys of the same function stay distinct
    expect(sections.filter((s) => s.functionId === 'player.list').map((s) => s.key)).toEqual([
      'playerListTable',
      'player.list',
    ]);

    // U10 display condition: the expression splits into key/path with operator/value compiled faithfully
    expect(byKey['playerGetFields'].visibleWhen).toEqual({
      kind: 'equals',
      key: 'filterForm',
      path: '/values/mode',
      value: 'advanced',
    });

    // V2 tab container: in-page sections flatten to display=tab + group + tab;
    // in-page buttons attach to the in-page table's toolbar; staticForm lands as a tab section
    const vipTable = byKey['vipListTable'];
    expect(vipTable.display).toBe('tab');
    expect(vipTable.group).toBe('mainTabs');
    expect(vipTable.tab).toBe('列表页');
    expect(vipTable.toolbarActions?.map((t) => t.label)).toEqual(['刷新榜单']);
    const vipFilter = byKey['vipFilterForm'];
    expect(vipFilter.static).toBe(true);
    expect(vipFilter.display).toBe('tab');
    expect(vipFilter.group).toBe('mainTabs');
    expect(vipFilter.tab).toBe('筛选页');
  });

  it('回读→再编译：字段面与值稳定（round-trip 无损）', () => {
    // Mirror of the server transform: the request's top-level rowActions/toolbarActions
    // -> the spec's table.rowActions / toolbar.actions (the generator's persisted shape)
    const stored = sections.map((s) => {
      const { rowActions, toolbarActions, ...rest } = s;
      const next: Record<string, unknown> = { ...rest };
      if (rowActions?.length) {
        next.table = { ...(rest.table ?? {}), rowActions };
      }
      if (toolbarActions?.length) {
        next.toolbar = { actions: toolbarActions };
      }
      return next;
    });
    const [tree] = decompileToTree(stored as never);
    const { sections: again } = compileTree(tree);
    const before = sections.find((s) => s.key === 'mailSendForm');
    const after = again.find((s) => s.key === 'mailSendForm');
    expect(after?.display).toBe(before?.display);
    // The group name is fully stable after decompile writes back the modal sectionKey (no longer drifting with node ids)
    expect(after?.group).toBe(before?.group);
    expect(after?.inputAssignments).toEqual(before?.inputAssignments);
    const tBefore = sections.find((s) => s.key === 'playerListTable');
    const tAfter = again.find((s) => s.key === 'playerListTable');
    expect(tAfter?.rowActions).toEqual(tBefore?.rowActions);
    expect(tAfter?.events).toEqual(tBefore?.events);
    expect(tAfter?.toolbarActions).toEqual(tBefore?.toolbarActions);
    expect(tAfter?.refreshOn).toEqual(tBefore?.refreshOn);
    // U10 display condition round-trips stably
    const fBefore = sections.find((s) => s.key === 'playerGetFields');
    const fAfter = again.find((s) => s.key === 'playerGetFields');
    expect(fAfter?.visibleWhen).toEqual(fBefore?.visibleWhen);
  });
});
