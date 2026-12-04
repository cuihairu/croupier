/** Measurement pitfalls (antd6 carried over): the ModalForm title shares text with the entry button (anchor the textContent of .ant-modal-title); the dialog footer's primary button goes by class (submitText save renders as the space-padded "save"); the Popconfirm confirm button anchors the un-hidden .ant-popover role=button name=/confirm/ — this page's default button copy is zh (the space-padded confirm), differing from AlertRulesTab's en (OK), so name takes a two-form regex; an icon tool button's accessible name prefixes the icon aria-label ("reload refresh"), so the role query must use a regex; the two dialog Selects go by DOM order [driver, kind], mouseDown on the .ant-select root + click the visible option content; antd Form serialization discards undefined value keys — the undefined-normalization assertions must read the mock.calls payload keys directly rather than objectContaining. */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import DBMonitorPage from '../index';
import type { DBSource, ProbeResult } from '@/services/api/dbmon';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/dbmon', () => ({
  listDBSources: jest.fn(),
  createDBSource: jest.fn(),
  updateDBSource: jest.fn(),
  deleteDBSource: jest.fn(),
  probeAll: jest.fn(),
  // the real module's top-level getIntl; the mock only covers the keys the cases touch
  dbKindLabels: { self: '自建', aliyun: '阿里云', tencent: '腾讯云', huawei: '华为云' },
}));

// mock*-prefixed variables: the babel-jest hoist whitelist; useAccess controllable per case for canManage
const mockIntl = {
  formatMessage: (opts: { defaultMessage?: string }, values?: Record<string, string | number>) => {
    let msg = opts.defaultMessage ?? '';
    if (values) {
      for (const [k, v] of Object.entries(values)) {
        msg = msg.split(`{${k}}`).join(String(v));
      }
    }
    return msg;
  },
};
let mockCanOpsManage = true;

jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => mockIntl,
  useAccess: () => ({ canOpsManage: mockCanOpsManage }),
}));

import {
  listDBSources,
  createDBSource,
  updateDBSource,
  deleteDBSource,
  probeAll,
} from '@/services/api/dbmon';

const mList = listDBSources as jest.MockedFunction<typeof listDBSources>;
const mCreate = createDBSource as jest.MockedFunction<typeof createDBSource>;
const mUpdate = updateDBSource as jest.MockedFunction<typeof updateDBSource>;
const mDelete = deleteDBSource as jest.MockedFunction<typeof deleteDBSource>;
const mProbe = probeAll as jest.MockedFunction<typeof probeAll>;

// coverage wing: enabled, gameId/env, the two threshold fields, the mask
const src1: DBSource = {
  id: 1,
  name: '主库',
  driver: 'mysql',
  kind: 'self',
  dsnMask: 'mysql://***',
  gameId: 'demo',
  env: 'prod',
  enabled: true,
  sort: 0,
  lockWaitWarn: 5,
  connWarnRatio: 80,
  createdAt: '2026-09-01T00:00:00Z',
  updatedAt: '2026-09-01T00:00:00Z',
};
// coverage wing: an unknown kind falls back to the original text, the off Tag, the gameId default → global
const src2: DBSource = {
  id: 2,
  name: '从库',
  driver: 'postgres',
  kind: 'weird' as never,
  dsnMask: 'pg://***',
  enabled: false,
  sort: 1,
  createdAt: '2026-09-01T00:00:00Z',
  updatedAt: '2026-09-01T00:00:00Z',
};
// coverage wing: threshold 0 → edit backfill normalized to undefined
const src3: DBSource = {
  id: 3,
  name: '只读副本',
  driver: 'mysql',
  kind: 'aliyun',
  dsnMask: 'mysql://ro***',
  enabled: true,
  sort: 2,
  lockWaitWarn: 0,
  connWarnRatio: 0,
  createdAt: '2026-09-01T00:00:00Z',
  updatedAt: '2026-09-01T00:00:00Z',
};
// coverage wing: probe ok:false
const src4: DBSource = {
  id: 4,
  name: '报警库',
  driver: 'postgres',
  kind: 'self',
  enabled: true,
  sort: 3,
  createdAt: '2026-09-01T00:00:00Z',
  updatedAt: '2026-09-01T00:00:00Z',
};
// coverage wing: no probe result → a holding hint
const src5: DBSource = {
  id: 5,
  name: '新库',
  driver: 'mysql',
  kind: 'self',
  enabled: true,
  sort: 4,
  createdAt: '2026-09-01T00:00:00Z',
  updatedAt: '2026-09-01T00:00:00Z',
};

const sources = [src1, src2, src3, src4, src5];

// the probe matrix: full metrics + the double-lock-wait row (45s red / 5s normal) + deadlock>0
const pr1: ProbeResult = {
  sourceId: 1,
  name: '主库',
  driver: 'mysql',
  kind: 'self',
  ok: true,
  latencyMs: 12,
  connections: { current: 8, max: 100, active: 2 },
  lockWaits: [
    { waitId: 'w1', blockedBy: 'b1', waitSecs: 45, query: 'SELECT * FROM orders' },
    { waitId: 'w2', blockedBy: 'b2', waitSecs: 5, query: 'UPDATE players SET gold = 1' },
  ],
  deadlockCount: 3,
  probedAt: '2026-09-01T00:00:00Z',
};
// coverage wing: max 0 → '?', empty lockWaits → green 0, deadlockCount null → unavailable,
// latencyMs default → '-'
const pr2: ProbeResult = {
  sourceId: 2,
  name: '从库',
  driver: 'postgres',
  kind: 'weird',
  ok: true,
  connections: { current: 3, max: 0, active: 0 },
  lockWaits: [],
  deadlockCount: null,
  probedAt: '2026-09-01T00:00:00Z',
};
// coverage wing: connections default → current '-' + max '?', deadlockCount default
const pr3: ProbeResult = {
  sourceId: 3,
  name: '只读副本',
  driver: 'mysql',
  kind: 'aliyun',
  ok: true,
  latencyMs: 5,
  deadlockCount: 0,
  probedAt: '2026-09-01T00:00:00Z',
};
// coverage wing: ok:false → danger text
const pr4: ProbeResult = {
  sourceId: 4,
  name: '报警库',
  driver: 'postgres',
  kind: 'self',
  ok: false,
  error: 'dial tcp timeout',
  probedAt: '2026-09-01T00:00:00Z',
};

beforeEach(() => {
  mockCanOpsManage = true;
  jest.clearAllMocks();
  mList.mockResolvedValue({ items: sources });
  mCreate.mockResolvedValue({} as never);
  mUpdate.mockResolvedValue({} as never);
  mDelete.mockResolvedValue(undefined);
  mProbe.mockResolvedValue({ results: [pr1, pr2, pr3, pr4] });
});

function renderPage() {
  return render(
    <App>
      <DBMonitorPage />
    </App>,
  );
}

/** wait for the first fetch to settle */
async function waitLoad() {
  expect(await screen.findByText('主库')).toBeInTheDocument();
  await waitFor(() => expect(mList).toHaveBeenCalledTimes(1));
}

/** anchor the small card by the card title (including the data-source name) */
function cardOf(name: string) {
  const card = Array.from(document.querySelectorAll('.ant-card')).find((c) =>
    c.querySelector('.ant-card-head-title')?.textContent?.includes(name),
  ) as HTMLElement;
  expect(card).not.toBeUndefined();
  return card;
}

/** the metric row's concatenated text: the label span's parent div (connections/lock-wait/deadlock-accumulated/latency) */
function metricText(card: HTMLElement, label: string) {
  const span = within(card).getAllByText(label)[0];
  return span.parentElement?.textContent ?? '';
}

/** the dialog footer's confirm (submitText=save → the space-padded "save") */
function submitModal() {
  const ok = document.querySelector('.ant-modal-footer .ant-btn-primary') as HTMLElement;
  expect(ok).not.toBeNull();
  fireEvent.click(ok);
}

/** inside the dialog, select the idx-th Select's option (antd6: mouseDown on the root + click the visible option content) */
async function pickModalSelect(idx: number, label: string) {
  await new Promise((r) => setTimeout(r, 60));
  const selects = document.querySelectorAll('.ant-modal .ant-select');
  fireEvent.mouseDown(selects[idx] as HTMLElement);
  const dropdown = await waitFor(() => {
    const visible = Array.from(document.querySelectorAll('.ant-select-dropdown')).find(
      (d) => !d.className.includes('ant-select-dropdown-hidden'),
    ) as HTMLElement;
    expect(visible).not.toBeUndefined();
    return visible;
  });
  fireEvent.click(
    within(dropdown).getByText(label, { selector: '.ant-select-item-option-content' }),
  );
}

describe('数据库监控 初始渲染', () => {
  it('卡片矩阵：驱动/类型/停用/游戏/全局/掩码/提示/管理按钮', async () => {
    renderPage();
    await waitLoad();

    // driver Tag blue + the type label lookup table / an unknown kind falls back to the original text
    expect(within(cardOf('主库')).getByText('mysql').closest('.ant-tag')).toHaveClass(
      'ant-tag-blue',
    );
    expect(within(cardOf('主库')).getByText('自建')).toBeInTheDocument();
    expect(within(cardOf('从库')).getByText('weird')).toBeInTheDocument();

    // off Tag + the global Tag (gameId default)
    expect(within(cardOf('从库')).getByText('已停用')).toBeInTheDocument();
    expect(within(cardOf('主库')).getByText('demo/prod').closest('.ant-tag')).toHaveClass(
      'ant-tag-geekblue',
    );
    expect(within(cardOf('从库')).getByText('全局')).toBeInTheDocument();

    // the mask code text + the no-probe-result hint
    expect(within(cardOf('主库')).getByText('mysql://***')).toBeInTheDocument();
    expect(screen.getAllByText('点击「立即探测」获取实时状态')).toHaveLength(5);

    // canManage: register + per-card edit/delete
    expect(screen.getByRole('button', { name: '登记数据库' })).toBeInTheDocument();
    expect(screen.getAllByText('编辑')).toHaveLength(5);
    expect(screen.getAllByText('删除')).toHaveLength(5);

    // the refresh/probe tool buttons
    expect(screen.getByRole('button', { name: /刷新/ })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /立即探测/ })).toBeInTheDocument();
  });

  it('空态：items 缺省 → `res.items || []` 右翼 → Empty 文案', async () => {
    mList.mockResolvedValue({} as never);
    renderPage();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(1));
    expect(
      await screen.findByText(
        '尚未登记游戏数据库。登记只读账号后即可在此查看连接/锁等待/死锁指标。',
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText('登记数据库')).toBeInTheDocument(); // the tool buttons remain
  });

  it('load 失败两翼：Error.message 透传 / 非 object 兜底「加载数据源失败」', async () => {
    mList.mockRejectedValueOnce(new Error('db-down'));
    renderPage();
    expect(await screen.findByText('db-down')).toBeInTheDocument();

    mList.mockRejectedValueOnce('plain' as never);
    renderPage();
    expect(await screen.findByText('加载数据源失败')).toBeInTheDocument();
    expect(mList).toHaveBeenCalledTimes(2);
  });

  it('canManage false：登记/编辑/删除全隐藏，卡面正常', async () => {
    mockCanOpsManage = false;
    renderPage();
    await waitLoad();

    expect(screen.queryByRole('button', { name: '登记数据库' })).not.toBeInTheDocument();
    expect(screen.queryByText('编辑')).not.toBeInTheDocument();
    expect(screen.queryByText('删除')).not.toBeInTheDocument();
    expect(screen.getByText('主库')).toBeInTheDocument();
  });

  it('刷新按钮重拉', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: /刷新/ }));
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
  });
});

describe('数据库监控 立即探测', () => {
  it('主链：results 归并 + 五卡指标矩阵 + 锁等待表双臂', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: /立即探测/ }));
    await waitFor(() => expect(mProbe).toHaveBeenCalledTimes(1));
    expect(await screen.findByText('探测完成')).toBeInTheDocument();

    // main DB: full metrics + red Tag count + volcano deadlock
    const c1 = cardOf('主库');
    expect(metricText(c1, '连接')).toBe('连接8/100');
    expect(within(c1).getByText('2 条').closest('.ant-tag')).toHaveClass('ant-tag-red');
    expect(within(c1).getByText('3').closest('.ant-tag')).toHaveClass('ant-tag-volcano');
    expect(metricText(c1, '延迟')).toBe('延迟12ms');
    // lock-wait table: 45s red Tag / 5s normal text
    expect(within(c1).getByText('45').closest('.ant-tag')).toHaveClass('ant-tag-red');
    expect(within(c1).getByText('5').closest('.ant-tag')).toBeNull();
    expect(within(c1).getByText('SELECT * FROM orders')).toBeInTheDocument();
    expect(within(c1).getByText('UPDATE players SET gold = 1')).toBeInTheDocument();

    // replica: max 0 → '?', empty lock-wait → green 0, null deadlock → unavailable, latency default → '-'
    const c2 = cardOf('从库');
    expect(metricText(c2, '连接')).toBe('连接3/?');
    expect(within(c2).getByText('0').closest('.ant-tag')).toHaveClass('ant-tag-green');
    expect(within(c2).getByText('不可用')).toBeInTheDocument();
    expect(metricText(c2, '延迟')).toBe('延迟-ms');

    // read-only replica: connections default → '-/?', deadlock 0 → green 0
    const c3 = cardOf('只读副本');
    expect(metricText(c3, '连接')).toBe('连接-/?');
    expect(within(c3).getAllByText('0').length).toBeGreaterThanOrEqual(2);
    expect(metricText(c3, '延迟')).toBe('延迟5ms');

    // alert DB: ok:false → danger text
    expect(
      await within(cardOf('报警库')).findByText('探测失败：dial tcp timeout'),
    ).toBeInTheDocument();

    // new DB: no result → a holding hint
    expect(within(cardOf('新库')).getByText('点击「立即探测」获取实时状态')).toBeInTheDocument();
  });

  it('results 缺省 → `res.results || []` 右翼：全卡停留提示', async () => {
    mProbe.mockResolvedValue({} as never);
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: /立即探测/ }));
    await waitFor(() => expect(mProbe).toHaveBeenCalledTimes(1));
    expect(await screen.findByText('探测完成')).toBeInTheDocument();
    expect(screen.getAllByText('点击「立即探测」获取实时状态')).toHaveLength(5);
  });

  it('探测失败两翼：Error.message 透传 / 非 object 兜底「探测失败」', async () => {
    renderPage();
    await waitLoad();

    mProbe.mockRejectedValueOnce(new Error('probe-down'));
    fireEvent.click(screen.getByRole('button', { name: /立即探测/ }));
    expect(await screen.findByText('probe-down')).toBeInTheDocument();
    expect(screen.getAllByText('点击「立即探测」获取实时状态')).toHaveLength(5);

    mProbe.mockRejectedValueOnce('plain' as never);
    fireEvent.click(screen.getByRole('button', { name: /立即探测/ }));
    expect(await screen.findByText('探测失败')).toBeInTheDocument();
  });
});

describe('数据库监控 新建', () => {
  it('required 拦截 → 默认值全量载荷 → 已登记 + 重拉 + 关闭', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: '登记数据库' }));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('登记游戏数据库'),
    );

    // empty submit: name + driver double required interception, not reaching the service
    submitModal();
    await waitFor(() =>
      expect(document.querySelector('.ant-form-item-explain-error')).not.toBeNull(),
    );
    expect(mCreate).not.toHaveBeenCalled();

    // filled values: name + driver choice + dsn + game/env + the two threshold fields
    fireEvent.change(screen.getByPlaceholderText('如 游戏主库-prod'), {
      target: { value: '新库登记' },
    });
    await pickModalSelect(0, 'MySQL');
    fireEvent.change(
      screen.getByPlaceholderText(
        'readonly:pass@tcp(10.0.0.1:3306)/game 或 postgres://ro:pass@10.0.0.2/game',
      ),
      { target: { value: 'mysql://ro@10.0.0.9/game' } },
    );
    fireEvent.change(screen.getByPlaceholderText('归属游戏'), { target: { value: 'demo' } });
    fireEvent.change(screen.getByPlaceholderText('prod'), { target: { value: 'prod' } });
    fireEvent.change(screen.getByPlaceholderText('5'), { target: { value: '7' } });
    fireEvent.change(screen.getByPlaceholderText('80'), { target: { value: '90' } });

    submitModal();
    await waitFor(() => expect(mCreate).toHaveBeenCalledTimes(1));
    expect(mCreate).toHaveBeenCalledWith(
      expect.objectContaining({
        name: '新库登记',
        driver: 'mysql',
        kind: 'self',
        dsn: 'mysql://ro@10.0.0.9/game',
        gameId: 'demo',
        env: 'prod',
        enabled: true,
        lockWaitWarn: 7,
        connWarnRatio: 90,
      }),
    );
    expect(await screen.findByText('数据源已登记')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
    // onFinish true → the dialog closes (destroyOnHidden unmounts the form)
    await waitFor(() =>
      expect(screen.queryByPlaceholderText('如 游戏主库-prod')).not.toBeInTheDocument(),
    );
  });

  it('保存失败两翼：Error.message 透传 / 兜底「保存失败」，弹窗保持打开', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: '登记数据库' }));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('登记游戏数据库'),
    );
    fireEvent.change(screen.getByPlaceholderText('如 游戏主库-prod'), {
      target: { value: 'x' },
    });
    await pickModalSelect(0, 'MySQL');
    fireEvent.change(
      screen.getByPlaceholderText(
        'readonly:pass@tcp(10.0.0.1:3306)/game 或 postgres://ro:pass@10.0.0.2/game',
      ),
      { target: { value: 'mysql://ro@h/x' } },
    );

    mCreate.mockRejectedValueOnce(new Error('save-boom'));
    submitModal();
    expect(await screen.findByText('save-boom')).toBeInTheDocument();
    expect(screen.getByPlaceholderText('如 游戏主库-prod')).toBeInTheDocument();
    expect(mList).toHaveBeenCalledTimes(1);

    mCreate.mockRejectedValueOnce('plain' as never);
    submitModal();
    expect(await screen.findByText('保存失败')).toBeInTheDocument();
    expect(screen.getByPlaceholderText('如 游戏主库-prod')).toBeInTheDocument();
  });
});

describe('数据库监控 编辑与删除', () => {
  it('编辑回填：DSN 掩码不回填 + extra 文案 + 阈值 0 归一 undefined → 已更新', async () => {
    renderPage();
    await waitLoad();

    // threshold 0's source: lockWaitWarn/connWarnRatio → the undefined-normalization arm
    fireEvent.click(within(cardOf('只读副本')).getByText('编辑'));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('编辑数据源：只读副本'),
    );
    // dsn no backfill + the extra hints editing semantics
    const dsnInput = screen.getByPlaceholderText(
      'readonly:pass@tcp(10.0.0.1:3306)/game 或 postgres://ro:pass@10.0.0.2/game',
    );
    expect(dsnInput).toHaveValue('');
    expect(
      screen.getByText('编辑时留空表示不修改。务必使用只读监控账号，禁止 root/superuser'),
    ).toBeInTheDocument();
    expect(screen.getByDisplayValue('只读副本')).toBeInTheDocument();

    submitModal();
    await waitFor(() => expect(mUpdate).toHaveBeenCalledTimes(1));
    expect(mUpdate).toHaveBeenLastCalledWith(
      3,
      expect.objectContaining({
        name: '只读副本',
        driver: 'mysql',
        kind: 'aliyun',
        enabled: true,
      }),
    );
    // threshold 0 → undefined normalization (Form serialization discards undefined keys)
    const payload = mUpdate.mock.calls[0][1] as Record<string, unknown>;
    expect(payload.lockWaitWarn).toBeUndefined();
    expect(payload.connWarnRatio).toBeUndefined();
    expect(await screen.findByText('数据源已更新')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
  });

  it('编辑停用开关：enabled false 透传', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(within(cardOf('主库')).getByText('编辑'));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('编辑数据源：主库'),
    );
    expect(screen.getByDisplayValue('主库')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('switch'));
    submitModal();
    await waitFor(() =>
      expect(mUpdate).toHaveBeenLastCalledWith(1, expect.objectContaining({ enabled: false })),
    );
    expect(await screen.findByText('数据源已更新')).toBeInTheDocument();
  });

  it('删除 Popconfirm：标题 + deleteDBSource + 已删除 + 重拉；失败透传', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(within(cardOf('主库')).getByText('删除'));
    expect(await screen.findByText('删除「主库」？')).toBeInTheDocument();
    const popover = Array.from(document.querySelectorAll('.ant-popover')).find(
      (p) => !p.className.includes('ant-popover-hidden'),
    ) as HTMLElement;
    fireEvent.click(within(popover).getByRole('button', { name: /确/ }));

    await waitFor(() => expect(mDelete).toHaveBeenCalledWith(1));
    expect(await screen.findByText('已删除')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));

    mDelete.mockRejectedValueOnce(new Error('del-boom'));
    fireEvent.click(within(cardOf('从库')).getByText('删除'));
    expect(await screen.findByText('删除「从库」？')).toBeInTheDocument();
    const popover2 = Array.from(document.querySelectorAll('.ant-popover')).find(
      (p) => !p.className.includes('ant-popover-hidden'),
    ) as HTMLElement;
    fireEvent.click(within(popover2).getByRole('button', { name: /确/ }));
    expect(await screen.findByText('del-boom')).toBeInTheDocument();
    expect(mList).toHaveBeenCalledTimes(2);
  });
});
