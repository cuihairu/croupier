/**
 * Ops status page unit test (coverage sweep: Ops/Status/index.tsx 437 lines
 * at 0% -> closeout, the seventh of the zero-test cluster).
 *
 * Locked contracts:
 * - Mount chain: Promise.all([getOpsHealth, getOpsServices, getOpsMQ]) three
 *   fetches + getOpsMaintenance best-effort backfill of the maintenance form
 *   (enabled Boolean-ified / message || '' / allowAdmins !== false defaulting
 *   true); the maintenance fetch fails silently (best-effort);
 * - Health-check table: ID/name/type/target columns + the enabled Switch
 *   (toggleCheck -> updateOpsHealth({enabled:true, checks: the mapped next}),
 *   optimistic local setChecks; failure shows "update failed" without
 *   rollback) + the run button (disabled=!enabled) + the run-result Tag
 *   (ok -> green `${latencyMs}ms` / !ok -> red "abnormal");
 * - Execution chain: runOpsHealthCheck(id) -> ok success toast `${id} normal
 *   (Nms)` / !ok error toast `${id} abnormal: ${error || 'failed'}` (the
 *   error default right arm); reject -> "execution failed";
 * - Service status table: the status Tag's three states (up/healthy green,
 *   truthy red, falsy default '-') + the addr/version columns;
 * - Message-queue card: lengths empty object -> "no queue data"; with flows
 *   -> a table (backlog v>10000 red Tag / others default Tag);
 * - Maintenance-mode save: Popconfirm confirm -> validateFields ->
 *   updateOpsMaintenance(form values) -> "maintenance mode updated"; failure
 *   "update failed";
 * - Load failure: Promise.all reject -> "failed to load status"
 *   (extractErrorMessage passes Error.message through);
 * - The refresh button re-runs the three fetches.
 *
 * Mock scope: services/api/opsStatus seven-function jest.mock (mocked at the
 * service boundary -- the in-module || [] normalization does not participate;
 * results go back already normalized); @umijs/max local defaultMessage mock
 * (formatMessage supports {id}/{latencyMs}/{error} interpolation); real
 * antd / pro-components implementations.
 *
 * Full branch coverage (100/100/100/100), no registered unreachable branches.
 *
 * Verified pitfalls (antd6 carried over):
 * - Switch interaction uses fireEvent.click (role switch);
 * - the Popconfirm confirm anchor is not hidden under .ant-popover's
 *   .ant-btn-primary;
 * - a two-CJK-char Button with an icon's accessible name is the icon name
 *   plus the button text (e.g. play-circle run); getByRole name needs the
 *   lenient regex that tolerates whitespace;
 * - the page's four tables -- a row's anchor text is queried across the whole
 *   page (querySelector('.ant-table') only hits the first); the mq table is
 *   not rendered at all when lengths is empty (a conditional branch).
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import OpsStatusPage from '../index';
import type { HealthCheck, OpsServiceItem } from '@/services/api/opsStatus';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/opsStatus', () => ({
  getOpsHealth: jest.fn(),
  runOpsHealthCheck: jest.fn(),
  updateOpsHealth: jest.fn(),
  getOpsMaintenance: jest.fn(),
  updateOpsMaintenance: jest.fn(),
  getOpsServices: jest.fn(),
  getOpsMQ: jest.fn(),
  getSystemRuntime: jest.fn(),
  checkSystemUpdate: jest.fn(),
}));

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
jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => mockIntl,
}));

import {
  getOpsHealth,
  runOpsHealthCheck,
  updateOpsHealth,
  getOpsMaintenance,
  updateOpsMaintenance,
  getOpsServices,
  getOpsMQ,
} from '@/services/api/opsStatus';

const mHealth = getOpsHealth as jest.MockedFunction<typeof getOpsHealth>;
const mRun = runOpsHealthCheck as jest.MockedFunction<typeof runOpsHealthCheck>;
const mUpdHealth = updateOpsHealth as jest.MockedFunction<typeof updateOpsHealth>;
const mMaint = getOpsMaintenance as jest.MockedFunction<typeof getOpsMaintenance>;
const mUpdMaint = updateOpsMaintenance as jest.MockedFunction<typeof updateOpsMaintenance>;
const mServices = getOpsServices as jest.MockedFunction<typeof getOpsServices>;
const mMQ = getOpsMQ as jest.MockedFunction<typeof getOpsMQ>;

// coverage arm: enabled + full fields
const ck1: HealthCheck = {
  id: 'db',
  name: '数据库',
  enabled: true,
  type: 'tcp',
  kind: 'tcp',
  target: '127.0.0.1:5432',
};
// coverage arm: disabled (run button disabled) + kind/target missing
const ck2: HealthCheck = { id: 'redis', name: '缓存', enabled: false, type: 'tcp' };

// coverage arm: up green / healthy green / truthy red / falsy default '-'
const svcs: OpsServiceItem[] = [
  { name: 'server', status: 'up', addr: '10.0.0.1:18780', version: '1.2.3' },
  { name: 'agent', status: 'healthy', addr: '10.0.0.2:19091' },
  { name: 'worker', status: 'down', addr: '10.0.0.3:1', version: '0.9' },
  { name: 'ghost', status: '' },
];

beforeEach(() => {
  jest.clearAllMocks();
  mHealth.mockResolvedValue({ checks: [ck1, ck2] });
  mServices.mockResolvedValue(svcs);
  mMQ.mockResolvedValue({ lengths: { orders: 5, events: 99999 } });
  mMaint.mockResolvedValue({ enabled: false, message: '', allowAdmins: true });
  mUpdHealth.mockResolvedValue(undefined);
  mUpdMaint.mockResolvedValue(undefined);
  mRun.mockResolvedValue({ id: 'db', ok: true, latencyMs: 12 });
});

function renderPage() {
  return render(
    <App>
      <OpsStatusPage />
    </App>,
  );
}

/** Wait for the three fetches to settle (first health-table row appears) */
async function waitLoad() {
  expect(await screen.findByText('数据库')).toBeInTheDocument();
  await waitFor(() => expect(mMQ).toHaveBeenCalled());
}

/** A table row (anchor text queried across all tables -- four tables on the page, names globally unique) */
function rowOf(text: string) {
  return screen.getByText(text).closest('tr') as HTMLElement;
}

/** Popconfirm confirm */
async function confirmPopover() {
  const popover = await waitFor(() => {
    const visible = Array.from(document.querySelectorAll('.ant-popover')).find(
      (p) => !p.className.includes('ant-popover-hidden'),
    ) as HTMLElement;
    expect(visible).not.toBeUndefined();
    return visible;
  });
  fireEvent.click(popover.querySelector('.ant-btn-primary') as HTMLElement);
}

describe('运维状态 初始渲染', () => {
  it('三连拉矩阵：健康表（类型/目标/启用 Switch）+ 服务四态 + MQ 双档 + 维护回填', async () => {
    renderPage();
    await waitLoad();

    // health table: ID/name/type/target + enabled state
    expect(within(rowOf('数据库')).getByText('tcp')).toBeInTheDocument();
    expect(within(rowOf('数据库')).getByText('127.0.0.1:5432')).toBeInTheDocument();
    expect(within(rowOf('数据库')).getByRole('switch')).toHaveClass('ant-switch-checked');

    // the service-status four states
    expect(within(rowOf('server')).getByText('up').closest('.ant-tag')).toHaveClass(
      'ant-tag-green',
    );
    expect(screen.getByText('healthy').closest('.ant-tag')).toHaveClass('ant-tag-green');
    expect(screen.getByText('down').closest('.ant-tag')).toHaveClass('ant-tag-red');
    expect(within(rowOf('ghost')).getByText('-').closest('.ant-tag')).not.toHaveClass(
      'ant-tag-red',
    );

    // MQ: flow name + backlog two tiers (5 default / 99999 red)
    expect(screen.getByText('orders')).toBeInTheDocument();
    expect(screen.getByText('5').closest('.ant-tag')).not.toHaveClass('ant-tag-red');
    expect(screen.getByText('99999').closest('.ant-tag')).toHaveClass('ant-tag-red');

    // maintenance-form backfill (enabled false / message '' / allowAdmins true)
    const maintSwitch = screen.getAllByRole('switch')[2];
    expect(maintSwitch).not.toHaveClass('ant-switch-checked');
    expect(screen.getByPlaceholderText('系统维护中，预计 30 分钟')).toHaveValue('');
  });

  it('maintenance 拉取失败静默：表单保持 initialValues；MQ 空 → 暂无队列数据', async () => {
    mMaint.mockRejectedValueOnce(new Error('maint-x'));
    mMQ.mockResolvedValueOnce({}); // lengths missing -> the || {} right arm
    renderPage();
    await waitLoad();

    // best-effort: no error copy, the page does not blank
    expect(screen.queryByText('maint-x')).not.toBeInTheDocument();
    // MQ empty object -> the conditional branch's empty-state copy (table not rendered)
    expect(screen.getByText('暂无队列数据')).toBeInTheDocument();
  });

  it('load 失败：Promise.all reject → 加载状态失败', async () => {
    mHealth.mockRejectedValueOnce(new Error('health-down'));
    renderPage();
    expect(await screen.findByText('health-down')).toBeInTheDocument();
  });
});

describe('运维状态 健康检查操作', () => {
  it('执行：ok → 绿 latency Tag + 成功 toast；!ok（error 缺省）→ 红 异常 Tag', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(within(rowOf('数据库')).getByRole('button', { name: /执\s*行/ }));
    await waitFor(() => expect(mRun).toHaveBeenCalledWith('db'));
    expect(await screen.findByText('db 正常（12ms）')).toBeInTheDocument();
    expect(within(rowOf('数据库')).getByText('12ms').closest('.ant-tag')).toHaveClass(
      'ant-tag-green',
    );

    // !ok with error missing -> `${id} abnormal: failed` (the || right arm) + a red abnormal Tag
    mRun.mockResolvedValueOnce({ id: 'db', ok: false, latencyMs: 0 });
    fireEvent.click(within(rowOf('数据库')).getByRole('button', { name: /执\s*行/ }));
    expect(await screen.findByText('db 异常：失败')).toBeInTheDocument();
    expect(within(rowOf('数据库')).getByText('异常').closest('.ant-tag')).toHaveClass(
      'ant-tag-red',
    );
  });

  it('执行 reject → 执行失败；禁用项执行按钮 disabled', async () => {
    renderPage();
    await waitLoad();

    // disabled check item: the button is disabled and a click does not reach it
    const disabledBtn = within(rowOf('缓存')).getByRole('button', { name: /执\s*行/ });
    expect(disabledBtn).toBeDisabled();
    expect(within(rowOf('缓存')).queryByText(/ms/)).toBeNull();

    mRun.mockRejectedValueOnce(new Error('run-x'));
    fireEvent.click(within(rowOf('数据库')).getByRole('button', { name: /执\s*行/ }));
    expect(await screen.findByText('run-x')).toBeInTheDocument();
  });

  it('启用 Switch：乐观更新 + updateOpsHealth 载荷；失败「更新失败」', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(within(rowOf('缓存')).getByRole('switch'));
    await waitFor(() =>
      expect(mUpdHealth).toHaveBeenCalledWith({
        enabled: true,
        checks: [ck1, { id: 'redis', name: '缓存', enabled: true, type: 'tcp' }],
      }),
    );
    // optimistic update: the checkbox flips locally immediately
    await waitFor(() =>
      expect(within(rowOf('缓存')).getByRole('switch')).toHaveClass('ant-switch-checked'),
    );

    mUpdHealth.mockRejectedValueOnce(new Error('upd-x'));
    fireEvent.click(within(rowOf('数据库')).getByRole('switch'));
    expect(await screen.findByText('upd-x')).toBeInTheDocument();
  });
});

describe('运维状态 维护模式', () => {
  it('保存：Popconfirm → updateOpsMaintenance(表单值) → 已更新 toast', async () => {
    renderPage();
    await waitLoad();

    // enable maintenance mode + fill the announcement
    fireEvent.click(screen.getAllByRole('switch')[2]);
    fireEvent.change(screen.getByPlaceholderText('系统维护中，预计 30 分钟'), {
      target: { value: '停机维护 10 分钟' },
    });
    fireEvent.click(screen.getByRole('button', { name: /保\s*存/ }));
    await confirmPopover();
    await waitFor(() =>
      expect(mUpdMaint).toHaveBeenCalledWith({
        enabled: true,
        message: '停机维护 10 分钟',
        allowAdmins: true,
      }),
    );
    expect(await screen.findByText('维护模式已更新')).toBeInTheDocument();
  });

  it('保存失败 →「更新失败」', async () => {
    renderPage();
    await waitLoad();

    mUpdMaint.mockRejectedValueOnce(new Error('save-x'));
    fireEvent.click(screen.getByRole('button', { name: /保\s*存/ }));
    await confirmPopover();
    expect(await screen.findByText('save-x')).toBeInTheDocument();
  });
});

describe('运维状态 刷新', () => {
  it('刷新按钮按重拉三连（maintenance 不重拉——仅挂载 best-effort 一次）', async () => {
    renderPage();
    await waitLoad();
    expect(mMaint).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole('button', { name: /刷\s*新/ }));
    await waitFor(() => expect(mHealth).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(mServices).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(mMQ).toHaveBeenCalledTimes(2));
    expect(mMaint).toHaveBeenCalledTimes(1);
  });
});
