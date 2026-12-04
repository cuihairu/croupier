import { compileTree } from '../compiler';
import { nodeId, type PageNode } from '../model';

function fn(type: PageNode['type'], fid: string, extra: Record<string, unknown> = {}): PageNode {
  return { id: nodeId(type), type, props: { functionId: fid, title: fid, span: 24, ...extra } };
}

describe('compileTree（区块 key 命名空间，U5）', () => {
  it('声明 sectionKey 优先固化，不随树顺序漂移', () => {
    const a = fn('fnTable', 'player.list', { autoRun: true, sectionKey: 'gold-rank' });
    const b = fn('fnTable', 'player.list');
    // b first: a with a declared key still gets gold-rank; b auto-assigns player.list
    const { sections, warnings } = compileTree([b, a]);
    expect(warnings).toEqual([]);
    expect(sections[0].key).toBe('player.list');
    expect(sections[1].key).toBe('gold-rank');
  });

  it('同函数多实例删除首实例后，已固化 key 不漂移', () => {
    // Simulate a round-tripped artifact: both instance keys are pinned
    const first = fn('fnTable', 'player.list', { sectionKey: 'player.list' });
    const second = fn('fnTable', 'player.list', { sectionKey: 'player.list-2' });
    // Recompile after deleting the first instance: second keeps its key (it must not take over player.list)
    const { sections } = compileTree([second]);
    expect(sections[0].key).toBe('player.list-2');
    // Three instances mixed: declared and auto-assigned keys coexist without conflict
    const third = fn('fnTable', 'player.list');
    const mixed = compileTree([first, second, third]);
    expect(mixed.sections.map((s) => s.key)).toEqual([
      'player.list',
      'player.list-2',
      'player.list-3',
    ]);
    expect(mixed.warnings).toEqual([]);
  });

  it('声明 key 非法或重复时回退自动分配并警告', () => {
    const a = fn('fnFields', 'player.get', { sectionKey: 'bad key!' });
    const b = fn('fnForm', 'mail.send', { sectionKey: 'dup' });
    const c = fn('fnFields', 'player.get', { sectionKey: 'dup' });
    const { sections, warnings } = compileTree([a, b, c]);
    // Illegal characters ignored -> auto-assign player.get; duplicate dup -> first come first served, the later one auto-assigns
    expect(sections.map((s) => s.key)).toEqual(['player.get', 'dup', 'player.get-2']);
    expect(warnings.some((w) => w.includes('bad key!'))).toBe(true);
    expect(warnings.some((w) => w.includes('dup'))).toBe(true);
  });

  it('staticForm 声明 key 优先生效且 refreshOn 透传', () => {
    const staticForm: PageNode = {
      id: nodeId('staticForm'),
      type: 'staticForm',
      props: {
        title: '筛选',
        staticSchema: '{"type":"object","properties":{"kw":{"type":"string"}}}',
        refreshOn: ['player.list'],
        sectionKey: 'filter-panel',
      },
    };
    const { sections, warnings } = compileTree([staticForm]);
    expect(warnings).toEqual([]);
    expect(sections[0].key).toBe('filter-panel');
    expect(sections[0].static).toBe(true);
    expect(sections[0].refreshOn).toEqual(['player.list']);
  });
});

describe('compileTree（树→CompositeSection，防回归快照）', () => {
  it('基础：表格+字段卡+行内表单', () => {
    const { sections, warnings } = compileTree([
      fn('fnTable', 'player.list', { autoRun: true, columns: ['uid'] }),
      fn('fnFields', 'player.get', { autoRun: true }),
      fn('fnForm', 'mail.send', { display: 'inline' }),
    ]);
    expect(sections).toEqual([
      {
        key: 'player.list',
        functionId: 'player.list',
        view: 'table',
        title: 'player.list',
        span: 24,
        autoRun: true,
        columns: ['uid'],
        display: 'inline',
      },
      {
        key: 'player.get',
        functionId: 'player.get',
        view: 'fields',
        title: 'player.get',
        span: 24,
        autoRun: true,
        display: 'inline',
      },
      {
        key: 'mail.send',
        functionId: 'mail.send',
        view: 'form',
        title: 'mail.send',
        span: 24,
        autoRun: false,
        display: 'inline',
      },
    ]);
    expect(warnings).toEqual([]);
  });

  it('玩家管理页典型：表格+行操作+按钮→弹窗+成功刷新', () => {
    const table = fn('fnTable', 'player.list', {
      autoRun: true,
      rowActions: [{ label: '发邮件', targetSection: 'MODAL_ID', params: { player_id: 'uid' } }],
    });
    const modal: PageNode = {
      id: 'MODAL_ID',
      type: 'modal',
      props: { title: '发邮件' },
      children: [
        fn('fnForm', 'mail.send', { onSuccessRefresh: { kind: 'refreshNode', target: 'TBL_ID' } }),
      ],
    };
    table.id = 'TBL_ID';
    const { sections, warnings } = compileTree([table, modal]);
    expect(warnings).toEqual([]);
    expect(sections).toHaveLength(2);
    expect(sections[0].rowActions).toHaveLength(1);
    expect(sections[0].rowActions![0]).toMatchObject({
      label: '发邮件',
      params: { player_id: 'uid' },
    });
    expect(sections[0].rowActions![0].targetSection).toMatch(/^modal-/);
    expect(sections[1]).toMatchObject({
      functionId: 'mail.send',
      display: 'dialog',
      onSuccessRefresh: ['player.list'],
    });
  });

  it('按钮（openModal）编译为前一个表格的顶部按钮', () => {
    const table = fn('fnTable', 'order.list');
    const modal: PageNode = {
      id: 'M1',
      type: 'modal',
      props: { title: '补偿' },
      children: [fn('fnForm', 'order.compensate')],
    };
    const button = fn('button', '', {
      title: '批量补偿',
      onClick: { kind: 'openModal', target: 'M1' },
      btnStyle: 'danger',
    });
    const { sections, warnings } = compileTree([table, button, modal]);
    expect(warnings).toEqual([]);
    expect(sections[0].toolbarActions).toHaveLength(1);
    expect(sections[0].toolbarActions![0]).toMatchObject({ label: '批量补偿', danger: true });
    expect(sections[0].toolbarActions![0].targetSection).toMatch(/^modal-/);
  });

  it('降级与警告：text 忽略 / 无表格按钮 / 空弹窗 / 动作缺失 / 重复函数', () => {
    const modal: PageNode = { id: 'M2', type: 'modal', props: {}, children: [] };
    const { sections, warnings } = compileTree([
      fn('text', '', { content: '说明' }),
      fn('button', '', { title: 'B1', onClick: { kind: 'openModal', target: 'M2' } }),
      modal,
      fn('fnForm', 'a.fn'),
      fn('fnForm', 'a.fn'),
      fn('button', '', { title: 'B2' }),
    ]);
    expect(sections).toHaveLength(2);
    expect(new Set(sections.map((x) => x.key))).toEqual(new Set(['a.fn', 'a.fn-2']));
    expect(warnings.some((w) => w.includes('文本'))).toBe(true);
    expect(warnings.some((w) => w.includes('为空'))).toBe(true);
    expect(warnings.some((w) => w.includes('弹窗目标无效'))).toBe(true);
    expect(warnings.some((w) => w.includes('没有配置动作'))).toBe(true);
  });
});

describe('compileTree 补充：有弹窗但无表格的按钮', () => {
  it('按钮动作 openModal 但页面无表格——警告需放置在表格之后', () => {
    const modal: PageNode = {
      id: 'M3',
      type: 'modal',
      props: {},
      children: [fn('fnForm', 'x.do')],
    };
    const { warnings } = compileTree([
      fn('button', '', { title: 'B', onClick: { kind: 'openModal', target: 'M3' } }),
      modal,
    ]);
    expect(warnings.some((w) => w.includes('需放置在表格之后'))).toBe(true);
  });
});

describe('compileTree 多实例（同函数多组件）', () => {
  it('同一函数两个表格：key 唯一（fid/fid-2），行操作与刷新引用正确 key', () => {
    const t1 = fn('fnTable', 'player.list', { autoRun: true });
    const t2 = fn('fnTable', 'player.list', { autoRun: true, title: '玩家列表(精简)' });
    const modal: PageNode = {
      id: 'M9',
      type: 'modal',
      props: { title: '操作' },
      children: [
        fn('fnForm', 'mail.send', { onSuccessRefresh: { kind: 'refreshNode', target: t2.id } }),
      ],
    };
    t1.props.rowActions = [{ label: '操作', targetSection: 'M9', params: {} }];
    const { sections, warnings } = compileTree([t1, t2, modal]);
    expect(warnings).toEqual([]);
    expect(sections.map((x) => x.key)).toEqual(['player.list', 'player.list-2', 'mail.send']);
    expect(sections[0].rowActions).toHaveLength(1);
    expect(sections[0].rowActions![0].targetSection).toMatch(/^modal-/);
    expect(sections[2].onSuccessRefresh).toEqual(['player.list-2']);
  });
});

describe('compileTree V3.2：分组弹窗 / 动作链 / 通用事件', () => {
  it('弹窗多组件分组：modal 含表单+字段卡 → 两个 dialog section 共享同一 group', () => {
    const modal: PageNode = {
      id: 'M-G',
      type: 'modal',
      props: { title: '详情弹窗' },
      children: [fn('fnForm', 'mail.send'), fn('fnFields', 'player.get')],
    };
    const { sections, warnings } = compileTree([fn('fnTable', 'player.list'), modal]);
    expect(warnings).toEqual([]);
    const dialogs = sections.filter((x) => x.display === 'dialog');
    expect(dialogs).toHaveLength(2);
    const groups = new Set(dialogs.map((d) => d.group));
    expect(groups.size).toBe(1); // same modal
  });

  it('动作链编译：openModal + 后续（刷新 + 跳转带 url）→ toolbarActions chain 含 params', () => {
    const modal: PageNode = {
      id: 'M-C',
      type: 'modal',
      props: {},
      children: [fn('fnForm', 'mail.send')],
    };
    const table = fn('fnTable', 'player.list');
    const tableId = table.id;
    const btn = fn('button', '', {
      title: '发邮件',
      onClick: {
        kind: 'openModal',
        target: 'M-C',
        chain: [
          { kind: 'refreshNode', target: tableId },
          { kind: 'navigate', target: '', params: { url: 'https://example.com' } },
        ],
      },
    });
    const { sections, warnings } = compileTree([table, btn, modal]);
    expect(warnings).toEqual([]);
    const ta = sections[0].toolbarActions![0];
    expect(ta.chain).toEqual([
      { kind: 'refreshNode', target: 'player.list' },
      { kind: 'navigate', target: '', params: { url: 'https://example.com' } },
    ]);
  });

  it('无目标主动作（navigate）→ 发布为链首步带 params', () => {
    const btn = fn('button', '', {
      title: '帮助',
      onClick: { kind: 'navigate', target: '', params: { url: '/docs' } },
    });
    const { sections, warnings } = compileTree([fn('fnTable', 'player.list'), btn]);
    expect(warnings).toEqual([]);
    expect(sections[0].toolbarActions![0]).toMatchObject({
      label: '帮助',
      targetSection: '',
    });
    expect(sections[0].toolbarActions![0].chain![0]).toEqual({
      kind: 'navigate',
      target: '',
      params: { url: '/docs' },
    });
  });

  it('fnForm.onSuccess 事件：只走 events.success（不再双写 onSuccessRefresh）；非刷新步骤如实编译', () => {
    const table = fn('fnTable', 'player.list');
    const form = fn('fnForm', 'mail.send', {
      onSuccess: {
        kind: 'refreshNode',
        target: table.id,
        chain: [{ kind: 'showMessage', target: '', params: { message: 'ok' } }],
      },
    });
    const { sections, warnings } = compileTree([table, form]);
    // Batch B: events.success is the single canonical path -- onSuccessRefresh
    // no longer double-writes synchronously (the earlier double-write made one publisher commit trigger two reruns and inflated the round-trip)
    expect(sections[1].onSuccessRefresh).toBeUndefined();
    const success = sections[1].events?.find((e) => e.event === 'success');
    expect(success?.action).toMatchObject({ kind: 'refreshNode', target: 'player.list' });
    // Non-refresh steps compile through the event chain (the renderer's runChain supports it); no longer ignored/warned
    expect(success?.chain?.[0]).toEqual({
      kind: 'showMessage',
      target: '',
      params: { message: 'ok' },
    });
    expect(warnings.some((w) => w.includes('非刷新动作'))).toBe(false);
  });

  it('通用事件编译：表格行点击/行选中 → section.events', () => {
    const table = fn('fnTable', 'player.list', {
      onRowClick: { kind: 'openModal', target: 'M-E' },
      onRowSelected: { kind: 'refreshNode', target: 'SELF' },
    });
    table.props.onRowSelected = { kind: 'refreshNode', target: table.id };
    const modal: PageNode = {
      id: 'M-E',
      type: 'modal',
      props: {},
      children: [fn('fnForm', 'mail.send')],
    };
    const { sections, warnings } = compileTree([table, modal]);
    expect(warnings).toEqual([]);
    const evs = sections[0].events!;
    expect(evs.find((e) => e.event === 'rowClick')?.action.kind).toBe('openModal');
    expect(evs.find((e) => e.event === 'rowClick')?.action.target).toMatch(/^modal-/);
    expect(evs.find((e) => e.event === 'rowSelected')?.action).toEqual({
      kind: 'refreshNode',
      target: 'player.list',
    });
  });
});

describe('staticForm（常量表单，无绑定）', () => {
  const staticSchema = JSON.stringify({
    type: 'object',
    properties: { env: { type: 'string', title: '环境', enum: ['prod', 'stage'] } },
  });

  it('编译为 static 区块：透传 jsonSchema、无 functionId', () => {
    const { sections, warnings } = compileTree([
      { id: 'sf1', type: 'staticForm', props: { title: '常量筛选', span: 12, staticSchema } },
      fn('fnTable', 'player.list', { autoRun: true }),
    ]);
    expect(warnings).toEqual([]);
    expect(sections).toHaveLength(2);
    const staticSec = sections[0] as unknown as {
      static?: boolean;
      form?: { jsonSchema: Record<string, unknown> };
      functionId: string;
    };
    expect(staticSec.static).toBe(true);
    expect(staticSec.view).toBe('form');
    expect(staticSec.functionId).toBe('');
    expect(staticSec.form?.jsonSchema).toEqual({
      type: 'object',
      properties: { env: { type: 'string', title: '环境', enum: ['prod', 'stage'] } },
    });
  });

  it('staticSchema JSON 无效 → 警告并跳过', () => {
    const { sections, warnings } = compileTree([
      { id: 'sf-bad', type: 'staticForm', props: { staticSchema: '{bad json' } },
      fn('fnTable', 'player.list', {}),
    ]);
    expect(sections).toHaveLength(1);
    expect(warnings.join('')).toContain('JSON 定义无效');
  });

  it('回读：static 区块还原为 staticForm 节点（round-trip）', async () => {
    const { decompileToTree } = await import('../compiler');
    const [nodes] = decompileToTree([
      {
        key: 'consts',
        functionId: '',
        view: 'form',
        title: '常量筛选',
        span: 12,
        autoRun: false,
        static: true,
        form: {
          jsonSchema: { type: 'object', properties: { env: { type: 'string', enum: ['prod'] } } },
        },
      } as unknown as Parameters<typeof decompileToTree>[0][number],
      { key: 't', functionId: 'player.list', view: 'table', title: 't', span: 24, autoRun: true },
    ]);
    expect(nodes[0].type).toBe('staticForm');
    const schema = JSON.parse(String(nodes[0].props.staticSchema));
    expect(schema.properties.env.enum).toEqual(['prod']);
    expect(nodes[1].type).toBe('fnTable');
  });
});

describe('refreshOn 编译（查询组合模板：refreshOnNode 节点引用 → section key）', () => {
  it('refreshOnNode 引用解析为表单区块 key（同函数双实例键位漂移安全）', () => {
    const { sections } = compileTree([
      { id: 'qform', type: 'fnForm', props: { functionId: 'player.list', display: 'inline' } },
      {
        id: 'qtable',
        type: 'fnTable',
        props: { functionId: 'player.list', autoRun: false, refreshOnNode: ['qform'] },
      },
    ]);
    // The form is the first instance of the same function -> key=player.list; the table -> player.list-2
    const table = sections.find((sec) => sec.key === 'player.list-2');
    expect(table?.refreshOn).toEqual(['player.list']);
    expect(sections.find((sec) => sec.key === 'player.list')?.refreshOn).toBeUndefined();
  });
});

describe('compileTree V2：页签容器（tabs）', () => {
  const page = (title: string, kids: PageNode[]): PageNode => ({
    id: nodeId('container'),
    type: 'container',
    props: { title, span: 24 },
    children: kids,
  });

  it('页内区块平铺为 display=tab + group + tab；声明 sectionKey 固化组名', () => {
    const tabs: PageNode = {
      id: 'TAB1',
      type: 'tabs',
      props: { sectionKey: 'main-tabs', span: 24 },
      children: [
        page('列表', [fn('fnTable', 'player.list', { autoRun: true })]),
        page('操作', [fn('fnForm', 'mail.send')]),
      ],
    };
    const { sections, warnings } = compileTree([tabs]);
    expect(warnings).toEqual([]);
    expect(sections).toHaveLength(2);
    expect(sections[0]).toMatchObject({
      key: 'player.list',
      display: 'tab',
      group: 'main-tabs',
      tab: '列表',
    });
    expect(sections[1]).toMatchObject({
      key: 'mail.send',
      display: 'tab',
      group: 'main-tabs',
      tab: '操作',
    });
  });

  it('未声明 sectionKey → 自动组名 tabs-<id尾6>；两个 tabs 组名不冲突', () => {
    const t1: PageNode = {
      id: 'node-aaaa11',
      type: 'tabs',
      props: { span: 24 },
      children: [page('页1', [fn('fnForm', 'a.fn')])],
    };
    const t2: PageNode = {
      id: 'node-aaaa22',
      type: 'tabs',
      props: { span: 24 },
      children: [page('页1', [fn('fnForm', 'b.fn')])],
    };
    const { sections, warnings } = compileTree([t1, t2]);
    expect(warnings).toEqual([]);
    const groups = new Set(sections.map((s) => s.group));
    expect(groups.size).toBe(2);
    expect(sections[0].group).toBe('tabs-aaaa11');
    expect(sections[1].group).toBe('tabs-aaaa22');
  });

  it('页无 title → 默认「页签 N」；页内 text 静默跳过', () => {
    const tabs: PageNode = {
      id: 'TAB2',
      type: 'tabs',
      props: { sectionKey: 't2' },
      children: [
        {
          id: nodeId('container'),
          type: 'container',
          props: { span: 24 },
          children: [fn('fnFields', 'player.get'), fn('text', '', { content: '说明' })],
        },
      ],
    };
    const { sections, warnings } = compileTree([tabs]);
    // In-page text skips silently (same modal), producing no text-component warning
    expect(warnings).toEqual([]);
    expect(sections).toHaveLength(1);
    expect(sections[0].tab).toBe('页签 1');
  });

  it('页内 button 挂最近表格 toolbar；staticForm 落为 tab 区块', () => {
    const staticSchema = '{"type":"object","properties":{"kw":{"type":"string"}}}';
    const table = fn('fnTable', 'player.list', { autoRun: true });
    const tabs: PageNode = {
      id: 'TAB3',
      type: 'tabs',
      props: { sectionKey: 't3' },
      children: [
        page('查询', [
          table,
          fn('button', '', { title: '刷新', onClick: { kind: 'refreshNode', target: table.id } }),
        ]),
        page('筛选', [{ id: 'sf-x', type: 'staticForm', props: { title: '筛选', staticSchema } }]),
      ],
    };
    const { sections, warnings } = compileTree([tabs]);
    expect(warnings).toEqual([]);
    const tableSec = sections.find((s) => s.key === 'player.list')!;
    expect(tableSec.toolbarActions).toHaveLength(1);
    expect(tableSec.toolbarActions![0].label).toBe('刷新');
    const staticSec = sections.find((s) => s.static === true)!;
    expect(staticSec.display).toBe('tab');
    expect(staticSec.group).toBe('t3');
    expect(staticSec.tab).toBe('筛选');
  });

  it('空 tabs（无页/全 text）→ 警告并整体忽略', () => {
    const empty: PageNode = { id: 'TAB4', type: 'tabs', props: {}, children: [] };
    const onlyText: PageNode = {
      id: 'TAB5',
      type: 'tabs',
      props: { sectionKey: 't5' },
      children: [page('页1', [fn('text', '', { content: 'x' })])],
    };
    const { sections, warnings } = compileTree([empty, onlyText, fn('fnTable', 'a.list')]);
    expect(sections).toHaveLength(1); // root-level table only
    expect(warnings.filter((w) => w.includes('为空'))).toHaveLength(2);
  });
});

describe('compileTree U10：区块级条件显示（visibleWhen）', () => {
  it('inline 区块：表达式+运算符+值编译为叶子条件（key/path 拆分）', () => {
    const filter = fn('fnForm', 'query.filter', {
      sectionKey: 'filterPanel',
      display: 'inline',
    });
    const table = fn('fnTable', 'player.list', {
      sectionKey: 'vipTable',
      visibleWhen: { expr: '{{filterPanel.values.mode}}', op: 'equals', value: 'advanced' },
    });
    const { sections, warnings } = compileTree([filter, table]);
    expect(warnings).toEqual([]);
    expect(sections.find((s) => s.key === 'vipTable')?.visibleWhen).toEqual({
      kind: 'equals',
      key: 'filterPanel',
      path: '/values/mode',
      value: 'advanced',
    });
    // Unconditional sections carry no fields
    expect(sections.find((s) => s.key === 'filterPanel')?.visibleWhen).toBeUndefined();
  });

  it('exists 不带 value；notEquals 如实保留', () => {
    const t1 = fn('fnFields', 'player.get', {
      visibleWhen: { expr: '{{q.values.kw}}', op: 'exists' },
    });
    const t2 = fn('fnFields', 'order.list', {
      visibleWhen: { expr: '{{q.values.env}}', op: 'notEquals', value: 'prod' },
    });
    const q = fn('fnForm', 'q.x', { sectionKey: 'q' });
    const { sections, warnings } = compileTree([q, t1, t2]);
    expect(warnings).toEqual([]);
    expect(sections.find((s) => s.key === 'player.get')?.visibleWhen).toEqual({
      kind: 'exists',
      key: 'q',
      path: '/values/kw',
    });
    expect(sections.find((s) => s.key === 'order.list')?.visibleWhen).toEqual({
      kind: 'notEquals',
      key: 'q',
      path: '/values/env',
      value: 'prod',
    });
  });

  it('未知变量或行上下文表达式 → 警告并忽略（不产出半残条件）', () => {
    const a = fn('fnTable', 'player.list', {
      visibleWhen: { expr: '{{ghost.values.mode}}', op: 'equals', value: 'x' },
    });
    const b = fn('fnTable', 'order.list', {
      visibleWhen: { expr: '{{row.uid}}', op: 'equals', value: 'x' },
    });
    const { sections, warnings } = compileTree([a, b]);
    expect(warnings.some((w) => w.includes('ghost'))).toBe(true);
    expect(warnings.some((w) => w.includes('row.uid'))).toBe(true);
    expect(sections.every((s) => s.visibleWhen === undefined)).toBe(true);
  });

  it('dialog 区块不携带条件（弹窗由动作显式触发，不参与显隐）', () => {
    const table = fn('fnTable', 'player.list', { autoRun: true });
    const modal: PageNode = {
      id: 'M-VW',
      type: 'modal',
      props: { title: '操作' },
      children: [
        fn('fnForm', 'mail.send', {
          visibleWhen: { expr: '{{player.list.values.x}}', op: 'equals', value: '1' },
        }),
      ],
    };
    const { sections } = compileTree([table, modal]);
    expect(sections.find((s) => s.display === 'dialog')?.visibleWhen).toBeUndefined();
  });

  it('回读：spec 叶子条件还原为编辑态表达式（round-trip 无损）', async () => {
    const { decompileToTree } = await import('../compiler');
    const [nodes] = decompileToTree([
      { key: 'filterPanel', functionId: 'query.filter', view: 'form', title: 'f', span: 12 },
      {
        key: 'vipTable',
        functionId: 'player.list',
        view: 'table',
        title: 't',
        span: 24,
        visibleWhen: { kind: 'equals', key: 'filterPanel', path: '/values/mode', value: 'adv' },
      },
    ] as unknown as Parameters<typeof decompileToTree>[0][number]);
    const restored = nodes.find((n) => n.type === 'fnTable')?.props.visibleWhen as {
      expr: string;
      op: string;
      value: string;
    };
    expect(restored).toEqual({ expr: '{{filterPanel.values.mode}}', op: 'equals', value: 'adv' });
    // Recompile -> condition equivalent to the original spec
    const { sections } = compileTree(nodes);
    expect(sections.find((s) => s.key === 'vipTable')?.visibleWhen).toEqual({
      kind: 'equals',
      key: 'filterPanel',
      path: '/values/mode',
      value: 'adv',
    });
  });

  it('回读：嵌套组合或残缺条件 → 警告丢弃（不静默）', async () => {
    const { decompileToTree } = await import('../compiler');
    const [nodes, warnings] = decompileToTree([
      {
        key: 't1',
        functionId: 'a.list',
        view: 'table',
        title: 't1',
        span: 24,
        visibleWhen: { kind: 'all' },
      },
      {
        key: 't2',
        functionId: 'b.list',
        view: 'table',
        title: 't2',
        span: 24,
        visibleWhen: { kind: 'equals', path: '/values/mode' },
      },
    ] as unknown as Parameters<typeof decompileToTree>[0][number]);
    expect(warnings.some((w) => w.includes('显示条件无法还原'))).toBe(true);
    expect(nodes.every((n) => n.props.visibleWhen === undefined)).toBe(true);
  });
});

describe('compileTree #94：container 卡片分组（publishAs=card）', () => {
  it('publishAs=card：子区块平铺为 display=card + group + cardTitle；声明 sectionKey 固化组名', () => {
    const card: PageNode = {
      id: 'CARD1',
      type: 'container',
      props: { sectionKey: 'vip-zone', title: 'VIP 专区', publishAs: 'card', span: 24 },
      children: [fn('fnTable', 'vip.rank', { autoRun: true }), fn('fnFields', 'vip.detail')],
    };
    const { sections, warnings } = compileTree([card]);
    expect(warnings).toEqual([]);
    expect(sections).toHaveLength(2);
    expect(sections[0]).toMatchObject({
      key: 'vip.rank',
      display: 'card',
      group: 'vip-zone',
      cardTitle: 'VIP 专区',
    });
    expect(sections[1]).toMatchObject({ display: 'card', group: 'vip-zone' });
    // cardTitle on the first block only? -- both blocks carry it (the renderer takes the title per group; the redundant field is harmless)
    expect(sections[1].cardTitle).toBe('VIP 专区');
  });

  it('未声明 sectionKey → card-<id尾6> 兜底；card 组名与 modal/tabs 不冲突', () => {
    const card: PageNode = {
      id: 'node-cafe99',
      type: 'container',
      props: { publishAs: 'card' },
      children: [fn('fnFields', 'a.get')],
    };
    const modal: PageNode = {
      id: 'M-CARD',
      type: 'modal',
      props: {},
      children: [fn('fnForm', 'b.do')],
    };
    const { sections, warnings } = compileTree([card, modal]);
    expect(warnings).toEqual([]);
    expect(sections.find((s) => s.key === 'a.get')?.group).toBe('card-cafe99');
    expect(sections.find((s) => s.key === 'b.do')?.group).toMatch(/^modal-/);
  });

  it('publishAs 缺省（flat）：容器子节点平铺为 inline（现状不变）', () => {
    const box: PageNode = {
      id: 'BOX1',
      type: 'container',
      props: { title: '普通分组', span: 24 },
      children: [fn('fnFields', 'a.get', { autoRun: true })],
    };
    const { sections, warnings } = compileTree([box]);
    expect(warnings).toEqual([]);
    expect(sections[0]).toMatchObject({ key: 'a.get', display: 'inline' });
    expect(sections[0].group).toBeUndefined();
    expect(sections[0].cardTitle).toBeUndefined();
  });

  it('卡内 staticForm 落为 card 区块；卡内 text 静默跳过', () => {
    const staticSchema = '{"type":"object","properties":{"kw":{"type":"string"}}}';
    const card: PageNode = {
      id: 'CARD2',
      type: 'container',
      props: { sectionKey: 'filters', title: '筛选区', publishAs: 'card' },
      children: [
        { id: 'sf-c', type: 'staticForm', props: { title: '筛选', staticSchema } },
        fn('text', '', { content: '说明' }),
      ],
    };
    const { sections, warnings } = compileTree([card]);
    expect(warnings).toEqual([]); // text inside a card skips silently like modal/tab text
    const staticSec = sections.find((s) => s.static === true)!;
    expect(staticSec.display).toBe('card');
    expect(staticSec.group).toBe('filters');
    expect(staticSec.cardTitle).toBe('筛选区');
  });

  it('回读：display=card 区块按 group 聚合回卡片容器（publishAs/title/sectionKey 还原）', async () => {
    const { decompileToTree } = await import('../compiler');
    const [nodes] = decompileToTree([
      {
        key: 'vip.rank',
        functionId: 'vip.rank',
        view: 'table',
        title: 't1',
        span: 24,
        display: 'card',
        group: 'vip-zone',
        cardTitle: 'VIP 专区',
      },
      {
        key: 'vip.detail',
        functionId: 'vip.detail',
        view: 'fields',
        title: 't2',
        span: 24,
        display: 'card',
        group: 'vip-zone',
        cardTitle: 'VIP 专区',
      },
    ] as unknown as Parameters<typeof decompileToTree>[0][number]);
    expect(nodes).toHaveLength(1);
    const card = nodes[0];
    expect(card.type).toBe('container');
    expect(card.props.publishAs).toBe('card');
    expect(card.props.title).toBe('VIP 专区');
    expect(card.props.sectionKey).toBe('vip-zone');
    expect(card.children).toHaveLength(2);
    // Recompile -> display/group/cardTitle round-trip stays stable
    const { sections } = compileTree([card]);
    expect(sections.map((s) => s.key)).toEqual(['vip.rank', 'vip.detail']);
    expect(sections.every((s) => s.display === 'card' && s.group === 'vip-zone')).toBe(true);
    expect(sections[0].cardTitle).toBe('VIP 专区');
  });
});

describe('编译警告：行操作嵌套行路径 / 参数映射失效（不再静默）', () => {
  it('{{row.a.b}} 多段行路径发布后无法求值 → 警告并按字面量保留；单段仍编译为 row.字段', () => {
    const table = fn('fnTable', 'player.list', {
      autoRun: true,
      rowActions: [
        {
          label: '详情',
          targetSection: 'MODAL_ID',
          params: { nested: '{{row.a.b}}', plain: '{{row.uid}}' },
        },
      ],
    });
    const modal: PageNode = {
      id: 'MODAL_ID',
      type: 'modal',
      props: { title: '详情' },
      children: [fn('fnForm', 'mail.send')],
    };
    const { sections, warnings } = compileTree([table, modal]);
    expect(warnings.some((w) => w.includes('嵌套字段') && w.includes('a.b'))).toBe(true);
    const params = sections[0].rowActions![0].params!;
    expect(params.nested).toBe('{{row.a.b}}');
    expect(params.plain).toBe('row.uid');
  });

  it('inputAssignments 未知 kind → 警告并跳过（不静默归 page_state）；sourceNodeId 失效 → 警告并跳过', () => {
    const table = fn('fnTable', 'player.list', {
      inputAssignments: [
        { param: 'a', kind: 'weird', value: 'x' },
        { param: 'b', kind: 'page_state', sourceNodeId: 'GONE', field: 'env' },
        { param: 'c', kind: 'literal', value: 'ok' },
      ] as unknown as Array<Record<string, unknown>>,
    });
    const { sections, warnings } = compileTree([table, fn('fnForm', 'player.save')]);
    expect(warnings.some((w) => w.includes('映射类型') && w.includes('weird'))).toBe(true);
    expect(warnings.some((w) => w.includes('来源节点已失效'))).toBe(true);
    // Only the literal survives
    expect(sections[0].inputAssignments).toEqual([{ target: '/c', kind: 'literal', value: 'ok' }]);
  });
});

describe('U8 参数映射缺省值（transform default）编译 round-trip', () => {
  it('defaultValue 编译为 wire transform default（数字保持 JSON 类型），decompile 回读不丢', async () => {
    const table = fn('fnTable', 'player.list', { autoRun: true });
    const form = fn('fnForm', 'mail.send', {
      inputAssignments: [
        {
          param: 'player_id',
          kind: 'page_state',
          sourceNodeId: table.id,
          field: 'uid',
          defaultValue: 'fallback-pid',
        },
        {
          param: 'count',
          kind: 'page_state',
          sourceNodeId: table.id,
          field: 'cnt',
          defaultValue: '0',
        },
      ],
    });
    const { sections, warnings } = compileTree([table, form]);
    expect(warnings).toHaveLength(0);
    const mail = sections.find((s) => s.key === 'mail.send')!;
    expect(mail.inputAssignments).toEqual([
      {
        target: '/player_id',
        kind: 'page_state',
        key: 'player.list',
        path: '/uid',
        transform: { type: 'default', params: { value: 'fallback-pid' } },
      },
      {
        target: '/count',
        kind: 'page_state',
        key: 'player.list',
        path: '/cnt',
        transform: { type: 'default', params: { value: 0 } },
      },
    ]);

    // round-trip: decompile reads defaultValue back
    const { decompileToTree } = await import('../compiler');
    const nodes = decompileToTree(sections as unknown as Parameters<typeof decompileToTree>[0])[0];
    const back = nodes.find((n) => n.props.functionId === 'mail.send')!;
    const assignments = back.props.inputAssignments as Array<{
      param: string;
      defaultValue?: unknown;
    }>;
    expect(assignments.find((a) => a.param === 'player_id')?.defaultValue).toBe('fallback-pid');
    expect(assignments.find((a) => a.param === 'count')?.defaultValue).toBe(0);
  });

  it('无 defaultValue 不产 transform（wire 兼容缺省）', () => {
    const table = fn('fnTable', 'player.list', { autoRun: true });
    const form = fn('fnForm', 'mail.send', {
      inputAssignments: [
        { param: 'player_id', kind: 'page_state', sourceNodeId: table.id, field: 'uid' },
      ],
    });
    const { sections } = compileTree([table, form]);
    const mail = sections.find((s) => s.key === 'mail.send')!;
    expect(mail.inputAssignments).toEqual([
      { target: '/player_id', kind: 'page_state', key: 'player.list', path: '/uid' },
    ]);
  });
});

describe('compileTree U9：refreshOn 级联失败策略（cascadePolicy）', () => {
  it('cascadePolicy 白名单值编译透传 + decompile 回读 round-trip', async () => {
    const table = fn('fnTable', 'player.list', {
      autoRun: true,
      cascadePolicy: 'clear',
    });
    const { sections } = compileTree([table]);
    expect(sections.find((s) => s.key === 'player.list')?.cascadePolicy).toBe('clear');

    const { decompileToTree } = await import('../compiler');
    const nodes = decompileToTree(sections as unknown as Parameters<typeof decompileToTree>[0])[0];
    expect(nodes.find((n) => n.props.functionId === 'player.list')?.props.cascadePolicy).toBe(
      'clear',
    );
  });

  it('非白名单值不编译（wire 兼容：空=缺省 pause）', () => {
    const table = fn('fnTable', 'player.list', {
      autoRun: true,
      cascadePolicy: 'bogus',
    });
    const { sections } = compileTree([table]);
    expect(sections.find((s) => s.key === 'player.list')?.cascadePolicy).toBeUndefined();
  });
});

describe('normalizeRowActionParams（行操作参数归一）', () => {
  it('params 缺省/非对象：返回 undefined', () => {
    const { normalizeRowActionParams } = jest.requireActual('../compiler/normalize');
    expect(normalizeRowActionParams(undefined, 't', new Set(), [])).toBeUndefined();
    expect(
      normalizeRowActionParams('x' as unknown as undefined, 't', new Set(), []),
    ).toBeUndefined();
  });

  it('{{row.字段}} → row.字段；混合字面量原样', () => {
    const { normalizeRowActionParams } = jest.requireActual('../compiler/normalize');
    const warnings: string[] = [];
    const out = normalizeRowActionParams(
      { a: '{{row.uid}}', b: 'plain', c: '5' },
      undefined, // table title missing -> empty-string fallback inside the warning copy
      new Set(['row']),
      warnings,
    );
    expect(out).toEqual({ a: 'row.uid', b: 'plain', c: '5' });
    expect(warnings).toEqual([]);
  });

  it('非 row 变量表达式：警告并按字面量保留', () => {
    const { normalizeRowActionParams } = jest.requireActual('../compiler/normalize');
    const warnings: string[] = [];
    const out = normalizeRowActionParams(
      { x: '{{otherVar.uid}}' },
      '玩家列表',
      new Set(['otherVar']),
      warnings,
    );
    expect(out).toEqual({ x: '{{otherVar.uid}}' });
    expect(
      warnings.some((w) => w.includes('玩家列表') && w.includes("仅支持 '{{'row.字段'}}'")),
    ).toBe(true);
  });

  it('嵌套行路径 {{row.a.b}}：警告按字面量保留（发布端只支持单段）', () => {
    const { normalizeRowActionParams } = jest.requireActual('../compiler/normalize');
    const warnings: string[] = [];
    const out = normalizeRowActionParams(
      { x: '{{row.a.b}}' },
      '玩家列表',
      new Set(['row']),
      warnings,
    );
    expect(out).toEqual({ x: '{{row.a.b}}' });
    expect(warnings.some((w) => w.includes('嵌套字段「a.b」'))).toBe(true);
  });

  it('空对象 params：返回 undefined', () => {
    const { normalizeRowActionParams } = jest.requireActual('../compiler/normalize');
    expect(normalizeRowActionParams({}, 't', new Set(), [])).toBeUndefined();
  });

  it('警告文案表标题缺省：空串兜底（嵌套与 row-only 两分支）', () => {
    const { normalizeRowActionParams } = jest.requireActual('../compiler/normalize');
    const warnings: string[] = [];
    normalizeRowActionParams({ x: '{{row.a.b}}' }, undefined, new Set(['row']), warnings);
    normalizeRowActionParams({ y: '{{otherVar.k}}' }, undefined, new Set(['otherVar']), warnings);
    expect(warnings).toHaveLength(2);
    expect(warnings.every((w) => w.startsWith('表格「」'))).toBe(true);
  });
});

describe('compileTree 降级与防御分支补测', () => {
  it('未知组件类型：警告忽略', () => {
    const ghost = { id: 'g1', type: 'ghost', props: {} } as unknown as PageNode;
    const { sections, warnings } = compileTree([ghost]);
    expect(sections).toEqual([]);
    expect(warnings.some((w) => w.includes('未知组件类型'))).toBe(true);
  });

  it('staticSchema 非字符串对象（遗留形态）：直接采用', () => {
    const sf: PageNode = {
      id: nodeId('staticForm'),
      type: 'staticForm',
      props: {
        title: '筛选',
        staticSchema: {
          type: 'object',
          properties: { kw: { type: 'string' } },
        } as unknown as string,
      },
    };
    const { sections, warnings } = compileTree([sf]);
    expect(warnings).toEqual([]);
    expect(sections[0].form).toEqual({
      jsonSchema: { type: 'object', properties: { kw: { type: 'string' } } },
    });
  });

  it('fnForm 未绑定函数：警告忽略', () => {
    const node: PageNode = { id: 'f-nofid', type: 'fnForm', props: { title: '空表单' } };
    const { sections, warnings } = compileTree([node]);
    expect(sections).toEqual([]);
    expect(warnings.some((w) => w.includes('没有绑定函数'))).toBe(true);
  });

  it('字面 refreshOn 数组：编译透传（与 refreshOnNode 去重合并）', () => {
    const a = fn('fnTable', 'up.fn');
    const b = fn('fnForm', 'm.send', {
      refreshOnNode: [a.id],
      refreshOn: ['up.fn', 'lit-only'],
    });
    const { sections, warnings } = compileTree([a, b]);
    expect(warnings).toEqual([]);
    expect(sections.find((s) => s.key === 'm.send')!.refreshOn).toEqual(['up.fn', 'lit-only']);
  });

  it('literal 表达式引用未知变量/行上下文：警告并按字面量保存', () => {
    const node = fn('fnForm', 'm.send', {
      inputAssignments: [
        { param: '/a', kind: 'literal', value: '{{ghostVar.x}}' },
        { param: '/b', kind: 'literal', value: '{{row.uid}}' },
      ],
    });
    const { sections, warnings } = compileTree([node]);
    expect(warnings).toHaveLength(2);
    expect(warnings.every((w) => w.includes('引用未知变量或行上下文'))).toBe(true);
    expect(sections[0].inputAssignments).toEqual([
      { target: '/a', kind: 'literal', value: '{{ghostVar.x}}' },
      { target: '/b', kind: 'literal', value: '{{row.uid}}' },
    ]);
  });

  it('行操作目标无效：警告忽略该行操作', () => {
    const node = fn('fnTable', 'a.list', {
      rowActions: [{ label: '坏', targetSection: 'ghost' }],
    });
    const { sections, warnings } = compileTree([node]);
    expect(warnings.some((w) => w.includes('未配置目标的行操作'))).toBe(true);
    expect(sections[0].rowActions).toBeUndefined();
  });

  it('按钮动作目标无效（refreshNode/openModal）：警告忽略', () => {
    const table = fn('fnTable', 'a.list');
    const badRefresh: PageNode = {
      id: 'btn-bad-refresh',
      type: 'button',
      props: { title: '坏刷新', onClick: { kind: 'refreshNode', target: 'ghost' } },
    };
    const badModal: PageNode = {
      id: 'btn-bad-modal',
      type: 'button',
      props: { title: '坏弹窗', onClick: { kind: 'openModal', target: 'ghost' } },
    };
    const { sections, warnings } = compileTree([table, badRefresh, badModal]);
    expect(warnings.some((w) => w.includes('「坏刷新」动作目标无效'))).toBe(true);
    expect(warnings.some((w) => w.includes('「坏弹窗」的弹窗目标无效'))).toBe(true);
    expect(sections[0].toolbarActions).toBeUndefined();
  });
});

describe('compileTree 分支槽补测（缺省形态矩阵）', () => {
  it('展示列覆盖显式透传：空数组隐藏全部，缺省编译为 null', () => {
    const selected = fn('fnTable', 'a.selected', { columns: ['uid', 'uid', 'gold'] });
    const hidden = fn('fnTable', 'a.hidden', { columns: [] });
    const defaulted = fn('fnTable', 'a.default');
    const { sections, warnings } = compileTree([selected, hidden, defaulted]);
    expect(warnings).toEqual([]);
    expect(sections.find((section) => section.key === 'a.selected')!.columns).toEqual([
      'uid',
      'gold',
    ]);
    expect(sections.find((section) => section.key === 'a.hidden')!.columns).toEqual([]);
    expect(sections.find((section) => section.key === 'a.default')!.columns).toBeNull();
  });

  it('modal/card 容器缺 children：空集兜底（空弹窗警告、卡片静默）', () => {
    const emptyModal: PageNode = { id: 'm-empty', type: 'modal', props: {} };
    const emptyCard: PageNode = { id: 'c-empty', type: 'container', props: { publishAs: 'card' } };
    const { sections, warnings } = compileTree([emptyModal, emptyCard]);
    expect(sections).toEqual([]);
    expect(warnings.some((w) => w.includes('弹窗「m-empty」为空'))).toBe(true);
  });

  it('根级 text 无 content：警告参数空串', () => {
    const text: PageNode = { id: 't-plain', type: 'text', props: {} };
    const { warnings } = compileTree([text]);
    expect(warnings.some((w) => w.includes('文本「」'))).toBe(true);
  });

  it('modal 内 text 子节点：跳过不进 spec', () => {
    const modal: PageNode = {
      id: 'm-with-text',
      type: 'modal',
      props: { title: '弹窗' },
      children: [{ id: 't-in', type: 'text', props: {} }, fn('fnForm', 'm.send')],
    };
    const { sections, warnings } = compileTree([modal]);
    expect(warnings).toEqual([]);
    expect(sections).toHaveLength(1);
    expect(sections[0].display).toBe('dialog');
  });

  it('container 嵌套 modal/tabs：组名兜底空串（非根级容器不登记组）', () => {
    const form = fn('fnForm', 'm.send');
    const sf: PageNode = {
      id: nodeId('staticForm'),
      type: 'staticForm',
      props: {
        title: '筛选',
        staticSchema: '{}',
        sectionKey: 'nested-filter',
        visibleWhen: { expr: '{{m.send.x}}', op: 'equals', value: 'on' },
      },
    };
    const page: PageNode = {
      id: nodeId('container'),
      type: 'container',
      props: { title: '页A', span: 24 },
      children: [sf],
    };
    const box: PageNode = {
      id: 'box-nest',
      type: 'container',
      props: { title: '盒' },
      children: [
        { id: 'm-nest', type: 'modal', props: { title: '弹窗' }, children: [form] },
        { id: 'tabs-nest', type: 'tabs', props: {}, children: [page] },
      ],
    };
    const { sections, warnings } = compileTree([box]);
    expect(warnings).toEqual([]);
    const dialog = sections.find((s) => s.key === 'm.send')!;
    expect(dialog.display).toBe('dialog');
    expect(dialog.group).toBeUndefined();
    const staticSec = sections.find((s) => s.key === 'nested-filter')!;
    expect(staticSec.display).toBe('tab');
    expect(staticSec.group).toBeUndefined();
    expect(staticSec.tab).toBe('页A');
    expect(staticSec.visibleWhen).toEqual({
      kind: 'equals',
      key: 'm.send',
      path: '/x',
      value: 'on',
    });
  });

  it('tabs 内非 container 子节点过滤；页缺 title 兜底「页签 N」；页缺 children 空兜底', () => {
    const emptyPage: PageNode = {
      id: nodeId('container'),
      type: 'container',
      props: { title: '空页', span: 24 },
    };
    const fullPage: PageNode = {
      id: nodeId('container'),
      type: 'container',
      props: { span: 24 },
      children: [fn('fnFields', 'v.f')],
    };
    const tabs: PageNode = {
      id: nodeId('tabs'),
      type: 'tabs',
      props: {},
      children: [emptyPage, fullPage, { id: 'stray', type: 'text', props: {} }],
    };
    const { sections, warnings } = compileTree([tabs]);
    expect(warnings).toEqual([]);
    expect(sections.map((s) => [s.key, s.tab])).toEqual([['v.f', '页签 2']]);
  });

  it('根级 fnForm display=dialog：编译为 dialog 区块（无 group）', () => {
    const node = fn('fnForm', 'm.send', { display: 'dialog' });
    const { sections, warnings } = compileTree([node]);
    expect(warnings).toEqual([]);
    expect(sections[0].display).toBe('dialog');
    expect(sections[0].group).toBeUndefined();
  });

  it('staticForm 无 title/span 非数字：兜底「常量表单」与 12', () => {
    const sf: PageNode = {
      id: nodeId('staticForm'),
      type: 'staticForm',
      props: { staticSchema: '{}', span: 'not-a-number' as unknown as number },
    };
    const { sections, warnings } = compileTree([sf]);
    expect(warnings).toEqual([]);
    expect(sections[0].title).toBe('常量表单');
    expect(sections[0].span).toBe(12);
  });

  it('fnForm 未绑定函数且无 title：警告参数兜底节点 id', () => {
    const nofid: PageNode = { id: 'f-plain', type: 'fnForm', props: {} };
    const { sections, warnings } = compileTree([nofid]);
    expect(sections).toEqual([]);
    expect(warnings.some((w) => w.includes('组件「f-plain」没有绑定函数'))).toBe(true);
  });

  it('非法 sectionKey 节点无 title：警告参数回退 key 本身', () => {
    const plain: PageNode = {
      id: 'k-plain',
      type: 'fnFields',
      props: { functionId: 'v.k', sectionKey: 'bad key!' },
    };
    const { warnings } = compileTree([plain]);
    expect(warnings.some((w) => w.includes('「bad key!」非法或重复'))).toBe(true);
  });

  it('onSuccess 动作链含 refreshNode：链内目标编译为 events.success 链', () => {
    const table = fn('fnTable', 'a.list');
    const form = fn('fnForm', 'm.send', {
      onSuccess: { kind: 'showMessage', chain: [{ kind: 'refreshNode', target: table.id }] },
    });
    const { sections, warnings } = compileTree([table, form]);
    expect(warnings).toEqual([]);
    const ev = sections.find((s) => s.key === 'm.send')!.events!;
    expect(ev[0].event).toBe('success');
    expect(ev[0].action.kind).toBe('showMessage');
    expect(ev[0].chain).toEqual([{ kind: 'refreshNode', target: 'a.list' }]);
  });

  it('事件链步骤缺 kind/target：kind 兜底 refreshNode；全空目标链不产出', () => {
    const withGhost = fn('fnTable', 'a.list', {
      onRowClick: { kind: 'showMessage', chain: [{ target: 'ghost' }] },
    });
    const r1 = compileTree([withGhost]);
    expect(r1.warnings).toEqual([]);
    expect(r1.sections[0].events![0].chain).toEqual([{ kind: 'refreshNode', target: 'ghost' }]);

    const allEmpty = fn('fnTable', 'b.list', {
      onRowClick: { kind: 'showMessage', chain: [{ kind: 'runBinding' }] },
    });
    const r2 = compileTree([allEmpty]);
    expect(r2.warnings).toEqual([]);
    expect(r2.sections[0].events![0].chain).toBeUndefined();
  });

  it('inputAssignments 缺省矩阵：无 param/裸 param 名/无 sourceNodeId/无 field', () => {
    const src = fn('fnTable', 'p.list');
    const form = fn('fnForm', 'm.send', {
      inputAssignments: [
        { kind: 'literal', value: 'x' },
        { param: 'plainName', kind: 'literal', value: 'y' },
        { param: '/noSrc', kind: 'page_state' },
        { param: '/noField', kind: 'page_state', sourceNodeId: src.id },
      ],
    });
    const { sections, warnings } = compileTree([src, form]);
    expect(warnings.some((w) => w.includes('「/noSrc」的来源节点已失效'))).toBe(true);
    const asg = sections.find((s) => s.key === 'm.send')!.inputAssignments!;
    expect(asg[0]).toEqual({ target: '/', kind: 'literal', value: 'x' });
    expect(asg[1]).toEqual({ target: '/plainName', kind: 'literal', value: 'y' });
    expect(asg.find((a) => a.target === '/noField')).toEqual({
      target: '/noField',
      kind: 'page_state',
      key: 'p.list',
    });
  });

  it('defaultValue 类型解析：true/false/null/数字保持 JSON 类型', () => {
    const src = fn('fnTable', 'p.list');
    const form = fn('fnForm', 'm.send', {
      inputAssignments: [
        { param: '/a', kind: 'page_state', sourceNodeId: src.id, field: 'x', defaultValue: 'true' },
        { param: '/b', kind: 'page_state', sourceNodeId: src.id, field: 'x', defaultValue: '42' },
        { param: '/c', kind: 'page_state', sourceNodeId: src.id, field: 'x', defaultValue: '3.14' },
        { param: '/d', kind: 'page_state', sourceNodeId: src.id, field: 'x', defaultValue: '文本' },
      ],
    });
    const { sections, warnings } = compileTree([src, form]);
    expect(warnings).toEqual([]);
    const asg = sections.find((s) => s.key === 'm.send')!.inputAssignments!;
    expect(asg.map((a) => a.transform!.params!.value)).toEqual([true, 42, 3.14, '文本']);
  });

  it('rowAction 缺 targetSection/label/带无 kind 链：降级与链兜底', () => {
    const modal: PageNode = {
      id: 'm-ra',
      type: 'modal',
      props: { title: '弹窗' },
      children: [fn('fnForm', 'm.send')],
    };
    const table = fn('fnTable', 'a.list', {
      rowActions: [
        { label: '无目标', targetSection: 123 as unknown as string },
        { targetSection: 'm-ra', chain: [{ target: 'ghost' }] },
      ],
    });
    const { sections, warnings } = compileTree([table, modal]);
    expect(warnings.some((w) => w.includes('未配置目标的行操作'))).toBe(true);
    const ras = sections.find((s) => s.key === 'a.list')!.rowActions!;
    expect(ras).toHaveLength(1);
    expect(ras[0].label).toBe('');
    expect(ras[0].chain).toEqual([{ kind: 'refreshNode', target: 'ghost' }]);
  });

  it('visibleWhen exists 与非字符串 value：兜底形态；无 title 非法表达式警告回退 id', () => {
    const src = fn('fnTable', 'src.fn');
    const exists = fn('fnFields', 'v.a', {
      visibleWhen: { expr: '{{src.fn.x}}', op: 'exists' },
    });
    const nonStr = fn('fnFields', 'v.b', {
      visibleWhen: { expr: '{{src.fn.x}}', op: 'equals', value: 42 as unknown as string },
    });
    const plain: PageNode = {
      id: 'v-plain',
      type: 'fnFields',
      props: { functionId: 'v.c', visibleWhen: { expr: '{{ghost.x}}' } },
    };
    const { sections, warnings } = compileTree([src, exists, nonStr, plain]);
    expect(warnings).toEqual([
      expect.stringContaining('区块「v-plain」的显示条件表达式「{{ghost.x}}」'),
    ]);
    expect(sections.find((s) => s.key === 'v.a')!.visibleWhen).toEqual({
      kind: 'exists',
      key: 'src.fn',
      path: '/x',
    });
    expect(sections.find((s) => s.key === 'v.b')!.visibleWhen).toEqual({
      kind: 'equals',
      key: 'src.fn',
      path: '/x',
      value: '',
    });
  });

  it('card 容器内 button：编译到页内表格 toolbar；card 无 title：cardTitle 缺省', () => {
    const inner = fn('fnTable', 'a.list');
    const btn: PageNode = {
      id: 'cb-1',
      type: 'button',
      props: {
        title: '顶部按钮',
        onClick: { kind: 'navigate', params: { url: '/z' } },
      },
    };
    const card: PageNode = {
      id: 'card-plain',
      type: 'container',
      props: { publishAs: 'card' },
      children: [inner, btn],
    };
    const { sections, warnings } = compileTree([card]);
    expect(warnings).toEqual([]);
    const tbl = sections.find((s) => s.key === 'a.list')!;
    expect(tbl.display).toBe('card');
    expect(tbl.cardTitle).toBeUndefined();
    expect(tbl.toolbarActions![0].label).toBe('顶部按钮');
  });

  it('按钮缺省矩阵：无动作/表格前/navigate/refreshNode/runBinding 无 title', () => {
    const table = fn('fnTable', 'a.list');
    const noAct: PageNode = { id: 'b-plain-1', type: 'button', props: {} };
    const beforeTable: PageNode = {
      id: 'b-plain-2',
      type: 'button',
      props: { onClick: { kind: 'openModal', target: 'x' } },
    };
    const nav: PageNode = {
      id: 'b-plain-3',
      type: 'button',
      props: { onClick: { kind: 'navigate', params: { url: '/x' } } },
    };
    const refresh: PageNode = {
      id: 'b-plain-4',
      type: 'button',
      props: { onClick: { kind: 'refreshNode', target: table.id } },
    };
    const runB: PageNode = {
      id: 'b-plain-5',
      type: 'button',
      props: { onClick: { kind: 'runBinding', target: table.id } },
    };
    const { sections, warnings } = compileTree([beforeTable, table, noAct, nav, refresh, runB]);
    expect(warnings.some((w) => w.includes('按钮「」没有配置动作'))).toBe(true);
    expect(warnings.some((w) => w.includes('按钮「」需放置在表格之后'))).toBe(true);
    const tas = sections.find((s) => s.key === 'a.list')!.toolbarActions!;
    expect(tas.map((t) => [t.label, t.chain![0].kind])).toEqual([
      ['操作', 'navigate'],
      ['操作', 'refreshNode'],
      ['操作', 'runBinding'],
    ]);
  });

  it('openModal 按钮：仅链无主动作/空弹窗目标/目标有效三种无 title 形态', () => {
    const table = fn('fnTable', 'a.list');
    const modal: PageNode = {
      id: 'm-x',
      type: 'modal',
      props: { title: '弹窗' },
      children: [fn('fnForm', 'm.send')],
    };
    // No children field (treated as empty like children: [], but via the ?? fallback path)
    const bareModal: PageNode = { id: 'm-bare', type: 'modal', props: {} };
    const chainOnly: PageNode = {
      id: 'b-chain-only',
      type: 'button',
      props: { onClick: { chain: [{ kind: 'navigate', params: { url: '/y' } }] } },
    };
    const emptyTarget: PageNode = {
      id: 'b-void',
      type: 'button',
      props: { onClick: { kind: 'openModal', target: 'm-bare' } },
    };
    const plain: PageNode = {
      id: 'b-open-plain',
      type: 'button',
      props: { onClick: { kind: 'openModal', target: 'm-x' } },
    };
    const { sections, warnings } = compileTree([
      table,
      modal,
      bareModal,
      chainOnly,
      emptyTarget,
      plain,
    ]);
    expect(warnings.some((w) => w.includes('按钮「」的弹窗目标无效，已忽略'))).toBe(true);
    expect(warnings.some((w) => w.includes('按钮「」的弹窗目标无效（空弹窗）'))).toBe(true);
    const tas = sections.find((s) => s.key === 'a.list')!.toolbarActions!;
    expect(tas).toHaveLength(1);
    expect(tas[0].label).toBe('操作');
    expect(tas[0].targetSection).toMatch(/^modal-/);
  });

  it('card 容器带 title：cardTitle 产出；函数区块 span 非数字兜底 24', () => {
    const inner = fn('fnForm', 'm.send', { span: 'not-a-number' as unknown as number });
    const card: PageNode = {
      id: 'card-titled',
      type: 'container',
      props: { publishAs: 'card', title: '运营卡片' },
      children: [inner],
    };
    const { sections, warnings } = compileTree([card]);
    expect(warnings).toEqual([]);
    const sec = sections.find((s) => s.key === 'm.send')!;
    expect(sec.display).toBe('card');
    expect(sec.cardTitle).toBe('运营卡片');
    expect(sec.span).toBe(24);
  });

  it('tabs 无 children 字段：空页签警告（?? 兜底侧）', () => {
    const tabs: PageNode = { id: 'tabs-bare', type: 'tabs', props: {} };
    const { sections, warnings } = compileTree([tabs]);
    expect(sections).toEqual([]);
    expect(warnings.some((w) => w.includes('页签容器「tabs-bare」为空'))).toBe(true);
  });

  it('flat 容器无 children 字段：空集兜底（无警告无区块）', () => {
    const box: PageNode = { id: 'box-bare', type: 'container', props: { title: '空盒' } };
    const { sections, warnings } = compileTree([box]);
    expect(sections).toEqual([]);
    expect(warnings).toEqual([]);
  });

  it('navigate 无 params 按钮 + refreshNode 目标无效无 title：降级形态', () => {
    const table = fn('fnTable', 'a.list');
    const navBare: PageNode = {
      id: 'b-nav-bare',
      type: 'button',
      props: { onClick: { kind: 'navigate' } },
    };
    const badNoTitle: PageNode = {
      id: 'b-bad-plain',
      type: 'button',
      props: { onClick: { kind: 'refreshNode', target: 'ghost' } },
    };
    const { sections, warnings } = compileTree([table, navBare, badNoTitle]);
    expect(warnings.some((w) => w.includes('按钮「」动作目标无效'))).toBe(true);
    const tas = sections.find((s) => s.key === 'a.list')!.toolbarActions!;
    expect(tas).toHaveLength(1);
    expect(tas[0].chain).toEqual([{ kind: 'navigate', target: '' }]);
  });

  it('defaultValue 布尔/null 与非字符串输入：parseDefaultValue 全形态', () => {
    const src = fn('fnTable', 'p.list');
    const form = fn('fnForm', 'm.send', {
      inputAssignments: [
        {
          param: '/a',
          kind: 'page_state',
          sourceNodeId: src.id,
          field: 'x',
          defaultValue: 'false',
        },
        { param: '/b', kind: 'page_state', sourceNodeId: src.id, field: 'x', defaultValue: 'null' },
        { param: '/c', kind: 'page_state', sourceNodeId: src.id, field: 'x', defaultValue: false },
      ],
    });
    const { sections, warnings } = compileTree([src, form]);
    expect(warnings).toEqual([]);
    const asg = sections.find((s) => s.key === 'm.send')!.inputAssignments!;
    expect(asg.map((a) => a.transform!.params!.value)).toEqual([false, null, false]);
  });
});

describe('compileTree #94 补充：卡内 staticForm 的 cardTitle 缺省', () => {
  it('card 容器无 title：staticForm 区块 display=card、组名兜底、不带 cardTitle', () => {
    const staticSchema = '{"type":"object","properties":{"kw":{"type":"string"}}}';
    const card: PageNode = {
      id: 'card-bare',
      type: 'container',
      props: { publishAs: 'card' },
      children: [{ id: 'sf-bare', type: 'staticForm', props: { staticSchema } }],
    };
    const { sections, warnings } = compileTree([card]);
    expect(warnings).toEqual([]);
    const staticSec = sections.find((s) => s.static === true)!;
    expect(staticSec.display).toBe('card');
    // No declared sectionKey -> card-<last6-of-id> fallback ('card-bare'.slice(-6)='d-bare')
    expect(staticSec.group).toBe('card-d-bare');
    // Container without a title -> no cardTitle produced (the renderer falls back per group)
    expect(staticSec.cardTitle).toBeUndefined();
  });
});

describe('compileTree 防御：modal 内非视图组件', () => {
  it('modal 内 button 绑定函数：阻断保存', () => {
    const modal: PageNode = {
      id: 'M-BTN',
      type: 'modal',
      props: { title: '弹窗' },
      children: [
        { id: 'btn-fid', type: 'button', props: { title: '按钮表单', functionId: 'btn.fn' } },
      ],
    };
    const { sections, blockers } = compileTree([modal]);
    expect(sections).toEqual([]);
    expect(blockers).toHaveLength(1);
    expect(blockers[0]).toContain('按钮「按钮表单」位于弹窗内');
  });
});

describe('compiler barrel 导出面（index.ts）', () => {
  it('SECTION_KEY_RE 经 barrel 再导出可用（合法/非法判定）', async () => {
    const { SECTION_KEY_RE } = await import('../compiler');
    expect(SECTION_KEY_RE.test('player.list-2')).toBe(true);
    expect(SECTION_KEY_RE.test('filter_panel')).toBe(true);
    expect(SECTION_KEY_RE.test('bad key!')).toBe(false);
    expect(SECTION_KEY_RE.test('-lead')).toBe(false);
    expect(SECTION_KEY_RE.test('')).toBe(false);
  });
});
