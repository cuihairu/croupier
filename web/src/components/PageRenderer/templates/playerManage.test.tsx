/** The playerManage template page coverage.
 *
 * Covered paths:
 * - the PageSpec constant shape (list columns / row actions / batch
 *   actions / binding shapes);
 * - the demo executor's full branches: list (pagination / filtering
 *   / invalid paging params fallback), detail (hit / miss / a
 *   non-object row), create (full / the defaults fallback), update
 *   (hit / miss / missing-field fallback), delete, action.ban,
 *   action.recharge (amount defaulting 0), action.mail,
 *   action.batchBan/batchUnban (selection array-ized / non-array
 *   fallback), the unknown binding fallback, requestId
 *   incrementing;
 * - the template component: the PageContainer title (intl
 *   defaultMessage), PageRenderer receiving the pageSpec and a
 *   working demo executor */
import React from 'react';
import { render, screen, waitFor } from '@testing-library/react';
import PageRenderer from '@/components/PageRenderer';
import PlayerManageTemplate, {
  createPlayerManageDemoExecute,
  playerManagePageSpec,
} from './playerManage';
import { createGameOpsDemoStore } from './gameOpsDemoData';
import { resetGameOpsDemoRuntime } from './gameOpsDemoRuntime';
import type { BindingExecutionContext, JSONValue, PageExecutionResult } from '@/types/dashboard';

jest.mock('@ant-design/pro-components', () => ({
  PageContainer: ({
    title,
    subTitle,
    children,
  }: {
    title?: React.ReactNode;
    subTitle?: React.ReactNode;
    children?: React.ReactNode;
  }) => (
    <div data-testid="page-container">
      <h1>{title}</h1>
      <p>{subTitle}</p>
      {children}
    </div>
  ),
}));

jest.mock('@/components/PageRenderer', () => ({
  __esModule: true,
  default: jest.fn(
    (props: {
      pageSpec: { pageKey: string };
      onExecute?: (
        bindingId: string,
        context: BindingExecutionContext,
      ) => void | Promise<PageExecutionResult>;
    }) => <div data-testid="page-renderer" data-pagekey={props.pageSpec.pageKey} />,
  ),
}));

const mockedPageRenderer = PageRenderer as jest.MockedFunction<typeof PageRenderer>;

/** The data shape the list returns (the demo executor's in-memory implementation) */
interface ListData {
  items: PlayerRow[];
  total: number;
}

interface PlayerRow {
  id: string;
  nickname: string;
  level: number;
  vip: number;
  status: 'active' | 'banned';
  balanceGold: number;
}

type DemoExecute = ReturnType<typeof createPlayerManageDemoExecute>;

const ctx = (
  form?: JSONValue,
  row?: JSONValue,
  selection?: JSONValue,
): BindingExecutionContext => ({ form, row, selection });

const listData = async (execute: DemoExecute, form?: JSONValue): Promise<ListData> =>
  (await execute('list', ctx(form))).data as ListData;

const playerById = async (execute: DemoExecute, id: string): Promise<PlayerRow | null> =>
  (await execute('detail', ctx(undefined, { id }))).data as PlayerRow | null;

const newExecute = () => createPlayerManageDemoExecute(createGameOpsDemoStore());

describe('PageSpec 常量', () => {
  it('resource 列表页形状：列、分页、行操作与批量操作', () => {
    expect(playerManagePageSpec.pageKey).toBe('template--player-manage');
    expect(playerManagePageSpec.type).toBe('resource');
    expect(playerManagePageSpec.resource?.listView.columns.map((c) => c.key)).toEqual([
      'id',
      'nickname',
      'level',
      'vip',
      'status',
      'balanceGold',
      'lastLoginAt',
    ]);
    expect(playerManagePageSpec.resource?.listView.pagination).toEqual({
      enabled: true,
      defaultSize: 10,
      pageSizes: [10, 20, 50],
    });
    expect(playerManagePageSpec.resource?.listView.rowActions?.map((a) => a.key)).toEqual([
      'recharge',
      'mail',
      'edit',
      'ban',
    ]);
    // D5 the dangerous-action position: the danger action (ban) sorts to the end of the row actions.
    const rowActions = playerManagePageSpec.resource?.listView.rowActions ?? [];
    expect(rowActions.at(-1)).toMatchObject({ key: 'ban', type: 'danger' });
    expect(rowActions.slice(0, -1).every((a) => a.type !== 'danger')).toBe(true);
    expect(playerManagePageSpec.resource?.listView.batchActions?.map((a) => a.key)).toEqual([
      'batchUnban',
      'action.batchRecharge',
      'batchBan',
    ]);
    // D5 the dangerous-action position: the danger batch action (batch ban) sorts to the end.
    const batchActions = playerManagePageSpec.resource?.listView.batchActions ?? [];
    expect(batchActions.at(-1)).toMatchObject({ key: 'batchBan', type: 'danger' });
    expect(batchActions.slice(0, -1).every((a) => a.type !== 'danger')).toBe(true);
  });

  it('绑定覆盖 CRUD 与行/批量动作', () => {
    expect(playerManagePageSpec.bindings.map((b) => b.id)).toEqual([
      'list',
      'detail',
      'create',
      'update',
      'delete',
      'action.ban',
      'action.recharge',
      'action.mail',
      'action.batchBan',
      'action.batchUnban',
      'action.batchRecharge',
    ]);
  });
});

describe('demo 执行器：list', () => {
  it('默认分页：第 1 页 10 条、总数 26、requestId 递增', async () => {
    const execute = newExecute();
    const first = await execute('list', ctx());
    const second = await execute('list', ctx());
    const data = first.data as ListData;
    expect(data.items).toHaveLength(10);
    expect(data.total).toBe(26);
    expect(data.items[0]).toMatchObject({ id: '20001', nickname: '玩家1号', status: 'active' });
    expect(data.items[9].id).toBe('20010');
    expect(first.kind).toBe('sync');
    expect(first.requestId).toBe('demo-1');
    expect(second.requestId).toBe('demo-2');
  });

  it('指定 current/pageSize 翻页截取', async () => {
    const execute = newExecute();
    const page3 = await listData(execute, { current: 3, pageSize: 10 });
    expect(page3.items.map((p) => p.id)).toEqual([
      '20021',
      '20022',
      '20023',
      '20024',
      '20025',
      '20026',
    ]);
    const page2 = await listData(execute, { current: 2, pageSize: 5 });
    expect(page2.items.map((p) => p.id)).toEqual(['20006', '20007', '20008', '20009', '20010']);
  });

  it('current/pageSize 非法时回退 1/10（含 form 为数组的兜底）', async () => {
    const execute = newExecute();
    const bad = await listData(execute, { current: 'abc', pageSize: 'x' });
    expect(bad.items).toHaveLength(10);
    expect(bad.items[0].id).toBe('20001');
    const arrayForm = await listData(execute, [1, 2, 3]);
    expect(arrayForm.items).toHaveLength(10);
  });

  it('nickname/status 筛选与组合', async () => {
    const execute = newExecute();
    // D5 identity-column pre-positioned query: exactly one hit
    const byId = await listData(execute, { id: '20013' });
    expect(byId.items.map((p) => p.id)).toEqual(['20013']);

    const byNickname = await listData(execute, { nickname: '玩家2' });
    // player no.2 and players no.20-26
    expect(byNickname.items.map((p) => p.id)).toEqual([
      '20002',
      '20020',
      '20021',
      '20022',
      '20023',
      '20024',
      '20025',
      '20026',
    ]);

    const banned = await listData(execute, { status: 'banned' });
    expect(banned.items.map((p) => p.id)).toEqual(['20007', '20014', '20021']);

    const combined = await listData(execute, { nickname: '玩家2', status: 'banned' });
    expect(combined.items.map((p) => p.id)).toEqual(['20021']);
  });
});

describe('demo 执行器：detail', () => {
  it('命中玩家返回明细', async () => {
    const execute = newExecute();
    const result = await execute('detail', ctx(undefined, { id: '20007' }));
    expect(result.data).toMatchObject({ id: '20007', status: 'banned', nickname: '玩家7号' });
  });

  it('未命中与 row 缺省/非对象都返回 null', async () => {
    const execute = newExecute();
    expect((await execute('detail', ctx(undefined, { id: 'nope' }))).data).toBeNull();
    expect((await execute('detail', ctx(undefined, undefined))).data).toBeNull();
    expect((await execute('detail', ctx(undefined, ['array']))).data).toBeNull();
  });
});

describe('demo 执行器：create', () => {
  it('全量字段：新玩家插入队首，id 取最大值 +1', async () => {
    const execute = newExecute();
    const created = await execute('create', ctx({ nickname: '新玩家', level: 10, vip: 3 }));
    expect(created.data).toEqual({ id: '20027' });
    const seeded = await listData(execute);
    expect(seeded.total).toBe(27);
    expect(seeded.items[0]).toMatchObject({
      id: '20027',
      nickname: '新玩家',
      level: 10,
      vip: 3,
      status: 'active',
      balanceGold: 0,
    });
    expect(seeded.items[1].id).toBe('20001');
  });

  it('字段缺省：nickname 回退玩家{id}、level 0 回退 1、vip 回退 0', async () => {
    const execute = newExecute();
    await execute('create', ctx());
    const withDefaults = await playerById(execute, '20027');
    expect(withDefaults).toMatchObject({ nickname: '玩家20027', level: 1, vip: 0 });

    const execute2 = newExecute();
    await execute2('create', ctx({ nickname: '零级', level: 0, vip: 0 }));
    const zeroLevel = await playerById(execute2, '20027');
    expect(zeroLevel).toMatchObject({ nickname: '零级', level: 1, vip: 0 });
  });
});

describe('demo 执行器：update', () => {
  it('命中行更新，未命中行不受影响', async () => {
    const execute = newExecute();
    const result = await execute(
      'update',
      ctx({ nickname: '改名', level: 99, vip: 8 }, { id: '20002' }),
    );
    expect(result.data).toEqual({ success: true });
    expect(await playerById(execute, '20002')).toMatchObject({
      nickname: '改名',
      level: 99,
      vip: 8,
    });
    expect(await playerById(execute, '20003')).toMatchObject({ nickname: '玩家3号', level: 26 });
    const miss = await execute('update', ctx({ nickname: '无效' }, { id: 'nope' }));
    expect(miss.data).toEqual({ success: true });
    expect(await playerById(execute, '20003')).toMatchObject({ nickname: '玩家3号' });
  });

  it('字段缺省回退原值', async () => {
    const execute = newExecute();
    await execute('update', ctx(undefined, { id: '20005' }));
    expect(await playerById(execute, '20005')).toMatchObject({
      nickname: '玩家5号',
      level: 5 + ((5 * 7) % 55),
      vip: 5 % 6,
    });
  });
});

describe('demo 执行器：delete / 行动作', () => {
  it('delete 移除玩家', async () => {
    const execute = newExecute();
    const result = await execute('delete', ctx(undefined, { id: '20001' }));
    expect(result.data).toEqual({ success: true });
    expect(await playerById(execute, '20001')).toBeNull();
    expect((await listData(execute)).total).toBe(25);
  });

  it('action.ban 命中行封禁，未命中行不变', async () => {
    const execute = newExecute();
    const result = await execute('action.ban', ctx(undefined, { id: '20001' }));
    expect(result.data).toEqual({ success: true });
    expect((await playerById(execute, '20001'))?.status).toBe('banned');
    await execute('action.ban', ctx(undefined, { id: 'nope' }));
    expect((await playerById(execute, '20002'))?.status).toBe('active');
  });

  it('action.recharge 累加余额；amount 缺省按 0', async () => {
    const execute = newExecute();
    const before = (await playerById(execute, '20001'))?.balanceGold ?? 0;
    const result = await execute('action.recharge', ctx({ amount: 500 }, { id: '20001' }));
    expect(result.data).toEqual({ success: true, amount: 500 });
    expect((await playerById(execute, '20001'))?.balanceGold).toBe(before + 500);

    const zero = await execute('action.recharge', ctx(undefined, { id: '20001' }));
    expect(zero.data).toEqual({ success: true, amount: 0 });
    expect((await playerById(execute, '20001'))?.balanceGold).toBe(before + 500);
  });

  it('action.mail 返回成功', async () => {
    const execute = newExecute();
    const result = await execute('action.mail', ctx({ title: 't', content: 'c' }, { id: '20001' }));
    expect(result.data).toEqual({ success: true });
  });
});

describe('demo 执行器：批量动作与兜底', () => {
  it('batchBan/batchUnban 按 selection 生效，selection 数字被 String 化', async () => {
    const execute = newExecute();
    const ban = await execute('action.batchBan', ctx(undefined, undefined, [20001, 20002]));
    expect(ban.data).toEqual({ success: true, count: 2 });
    expect((await playerById(execute, '20001'))?.status).toBe('banned');
    expect((await playerById(execute, '20002'))?.status).toBe('banned');
    expect((await playerById(execute, '20003'))?.status).toBe('active');

    const unban = await execute('action.batchUnban', ctx(undefined, undefined, ['20001']));
    expect(unban.data).toEqual({ success: true, count: 1 });
    expect((await playerById(execute, '20001'))?.status).toBe('active');
    expect((await playerById(execute, '20002'))?.status).toBe('banned');
  });

  it('action.batchRecharge 按 selection 与每人数量累加，非法数量抛错', async () => {
    const execute = newExecute();
    const before1 = (await playerById(execute, '20001'))?.balanceGold ?? 0;
    const before3 = (await playerById(execute, '20003'))?.balanceGold ?? 0;
    const result = await execute(
      'action.batchRecharge',
      ctx({ amount: 100 }, undefined, [20001, 20003]),
    );
    expect(result.data).toEqual({ success: true, amount: 100, count: 2, total: 200 });
    expect((await playerById(execute, '20001'))?.balanceGold).toBe(before1 + 100);
    expect((await playerById(execute, '20003'))?.balanceGold).toBe(before3 + 100);

    await expect(
      execute('action.batchRecharge', ctx({ amount: -1 }, undefined, ['20001'])),
    ).rejects.toThrow('invalid_per_target_amount');
  });

  it('selection 非数组时按空集处理', async () => {
    const execute = newExecute();
    const result = await execute('action.batchBan', ctx(undefined, undefined, undefined));
    expect(result.data).toEqual({ success: true, count: 0 });
    expect((await playerById(execute, '20001'))?.status).toBe('active');
  });

  it('未知 bindingId 兜底返回成功', async () => {
    const execute = newExecute();
    const result = await execute('action.unknown', ctx());
    expect(result.data).toEqual({ success: true });
    expect(result.requestId).toBe('demo-1');
  });
});

describe('模板组件', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    resetGameOpsDemoRuntime();
  });

  it('渲染 PageContainer 标题与 PageRenderer（传入 pageSpec 与 demo 执行器）', async () => {
    render(<PlayerManageTemplate />);
    expect(screen.getByTestId('page-container')).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: '玩家管理' })).toBeInTheDocument();
    expect(screen.getByText('CRUD 模板 · 列表 / 详情 / 封禁 / 充值 / 邮件')).toBeInTheDocument();
    expect(screen.getByTestId('page-renderer')).toHaveAttribute(
      'data-pagekey',
      'template--player-manage',
    );

    expect(mockedPageRenderer).toHaveBeenCalledTimes(1);
    const props = mockedPageRenderer.mock.calls[0][0];
    expect(props.pageSpec).toBe(playerManagePageSpec);
    expect(typeof props.onExecute).toBe('function');

    // the executor passed through is the demo implementation
    const result = await props.onExecute?.('list', ctx());
    const data = result?.data as ListData;
    expect(data.total).toBe(26);
    await waitFor(() => expect(screen.getByTestId('page-renderer')).toBeInTheDocument());
  });
});
