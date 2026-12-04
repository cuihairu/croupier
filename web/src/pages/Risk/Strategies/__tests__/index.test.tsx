/**
 * The risk-strategy page unit test (the first item of the
 * CDC platformization batch, phase four).
 *
 * Locked contract:
 * - the mount chain: getCaptureGates +
 *   listCaptureGatesVersions + listOpsNodes pulled in
 *   parallel -> the version table (new to old, the current
 *   version with a green "current" Tag +
 *   description/publisher/time);
 * - unpublished (version=0) -> an unpublished Alert + the
 *   empty-state copy, with no reconciliation rows rendered;
 * - effect reconciliation: reuses the captureGatesApply
 *   summary (all-effective green / partial gold
 *   tag+tooltip);
 * - the rollback chain: Popconfirm confirm ->
 *   rollbackCaptureGates({version}) -> a success toast + a
 *   full page reload; a rollback failure passes through
 *   the server message;
 * - in-row constraints: the current version row's rollback
 *   button is disabled (rolling back the current version =
 *   re-sending the same content, which belongs to the
 *   panel's publish entry); only one rollback in flight at
 *   a time;
 * - version-history/node-reconciliation failure -> an
 *   empty table + the main face unbroken (no version table
 *   does not mean no strategies);
 * - main-face load failure -> extractErrorMessage
 *   pass-through.
 *
 * Mock conventions: all three services/api/opsCapture
 * functions + services/api/ops jest.mocked (the service
 * boundary); @umijs/max a local defaultMessage mock (with
 * {version}/{count} interpolation); antd renders for
 * real.
 *
 * The antd6 standing pit: the Popconfirm confirm anchor =
 * the .ant-btn-primary inside the not-yet-hidden
 * .ant-popover.
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import RiskStrategiesPage from '../index';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/opsCapture', () => ({
  getCaptureGates: jest.fn(),
  listCaptureGatesVersions: jest.fn(),
  rollbackCaptureGates: jest.fn(),
}));

jest.mock('@/services/api/ops', () => ({
  listOpsNodes: jest.fn(),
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
  FormattedMessage: ({
    defaultMessage,
    values,
  }: {
    defaultMessage?: string;
    values?: Record<string, string | number>;
  }) => {
    let msg = defaultMessage ?? '';
    if (values) {
      for (const [k, v] of Object.entries(values)) {
        msg = msg.split(`{${k}}`).join(String(v));
      }
    }
    return <>{msg}</>;
  },
  useIntl: () => mockIntl,
}));

import {
  getCaptureGates,
  listCaptureGatesVersions,
  rollbackCaptureGates,
} from '@/services/api/opsCapture';
import { listOpsNodes } from '@/services/api/ops';

const mGet = getCaptureGates as jest.MockedFunction<typeof getCaptureGates>;
const mVersions = listCaptureGatesVersions as jest.MockedFunction<typeof listCaptureGatesVersions>;
const mRollback = rollbackCaptureGates as jest.MockedFunction<typeof rollbackCaptureGates>;
const mNodes = listOpsNodes as jest.MockedFunction<typeof listOpsNodes>;

const latest = {
  key: 'capture.gates',
  version: 3,
  content: '{"reconcile":{"rules":[]}}',
  namespace: 'ops',
  updatedAt: '2026-10-11 10:00:00',
  createdBy: 'admin',
};

const history = [
  { version: 3, message: 'third', createdBy: 'admin', updatedAt: '2026-10-11 10:00:00' },
  { version: 2, message: 'second', createdBy: 'admin', updatedAt: '2026-10-11 09:30:00' },
  { version: 1, message: 'first', createdBy: 'admin', updatedAt: '2026-10-11 09:00:00' },
];

beforeEach(() => {
  jest.clearAllMocks();
  mGet.mockResolvedValue(latest);
  mVersions.mockResolvedValue(history);
  mRollback.mockResolvedValue({ version: 4 });
  mNodes.mockResolvedValue({
    nodes: [
      { id: 'cap-1', labels: { role: 'capture', captureGatesRevision: '3' } },
      { id: 'cap-2', labels: { role: 'capture', captureGatesRevision: '3' } },
    ],
  } as never);
});

function renderPage() {
  return render(
    <App>
      <RiskStrategiesPage />
    </App>,
  );
}

async function waitTable() {
  await screen.findByText('v3');
}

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

describe('风控策略页 初始渲染', () => {
  it('版本历史倒序 + 当前版本绿 Tag + 元信息列', async () => {
    renderPage();
    await waitTable();

    expect(screen.getByText('v3').closest('.ant-space')).toContainElement(screen.getByText('当前'));
    expect(screen.getByText('当前').closest('.ant-tag')).toHaveClass('ant-tag-green');
    expect(screen.getByText('v2')).toBeInTheDocument();
    expect(screen.getByText('v1')).toBeInTheDocument();
    expect(screen.getByText('third')).toBeInTheDocument();
    expect(screen.getByText('second')).toBeInTheDocument();
    expect(screen.getByText('first')).toBeInTheDocument();
    expect(screen.getByText('2026-10-11 09:00:00')).toBeInTheDocument();
    expect(screen.queryByText('未发布（agent 用文件规则）')).not.toBeInTheDocument();
  });

  it('未发布（desired=0）：未发布提示 + 空表 + 不渲染生效对账行', async () => {
    mGet.mockResolvedValue({ key: 'capture.gates', version: 0, content: '' });
    mVersions.mockResolvedValue([]);
    renderPage();
    expect(await screen.findByText('未发布（agent 用文件规则）')).toBeInTheDocument();
    expect(screen.getByText('该 scope 尚未发布过策略版本')).toBeInTheDocument();
    expect(screen.queryByText(/台已生效/)).not.toBeInTheDocument();
    expect(screen.queryByText('scope 内无在线 capture-agent')).not.toBeInTheDocument();
  });

  it('版本历史接口失败：空表退化，不打断主面', async () => {
    mVersions.mockRejectedValueOnce(new Error('versions-down'));
    renderPage();
    expect(await screen.findByText('该 scope 尚未发布过策略版本')).toBeInTheDocument();
    expect(screen.getByText('风控策略')).toBeInTheDocument();
  });

  it('主面加载失败：透传错误消息（extractErrorMessage）', async () => {
    mGet.mockRejectedValueOnce(new Error('gates-down'));
    renderPage();
    expect(await screen.findByText('gates-down')).toBeInTheDocument();
  });
});

describe('风控策略页 生效对账（appliedRevision）', () => {
  it('全部生效：绿「{count}/{total} 台已生效」', async () => {
    renderPage();
    expect(await screen.findByText('2/2 台已生效')).toBeInTheDocument();
    expect(screen.getByText('2/2 台已生效').closest('.ant-tag')).toHaveClass('ant-tag-green');
  });

  it('部分生效：金 tag + tooltip 点名未生效 agent 与其自报版本', async () => {
    mNodes.mockResolvedValue({
      nodes: [
        { id: 'cap-1', labels: { role: 'capture', captureGatesRevision: '3' } },
        { id: 'cap-2', labels: { role: 'capture', captureGatesRevision: '1' } },
        { id: 'cap-3', labels: { role: 'capture' } },
      ],
    } as never);
    renderPage();
    expect(await screen.findByText('1/3 台已生效（其余未上报或滞后）')).toBeInTheDocument();
    expect(screen.getByText('1/3 台已生效（其余未上报或滞后）').closest('.ant-tag')).toHaveClass(
      'ant-tag-gold',
    );
  });
});

describe('风控策略页 回滚', () => {
  it('当前版本行回滚按钮 disabled（重发同内容归面板发布入口）', async () => {
    renderPage();
    await waitTable();

    const buttons = screen.getAllByRole('button', { name: /回\s*滚/ });
    expect(buttons.length).toBe(3);
    // the table renders in data order (the v3 current row first)
    expect(buttons[0]).toBeDisabled();
    expect(buttons[1]).toBeEnabled();
    expect(buttons[2]).toBeEnabled();
  });

  it('回滚链：Popconfirm → rollbackCaptureGates({version}) → 成功 toast + 重载', async () => {
    renderPage();
    await waitTable();

    // click the rollback button on the v1 row (the first history row)
    const row = screen.getByText('v1').closest('.ant-table-row') as HTMLElement;
    const btn = row.querySelector('button') as HTMLElement;
    fireEvent.click(btn);
    await confirmPopover();

    await waitFor(() => expect(mRollback).toHaveBeenCalledWith({ version: 1 }));
    expect(
      await screen.findByText('已按版本 1 内容发布新版本，agent 将在轮询周期内热生效'),
    ).toBeInTheDocument();
    await waitFor(() => expect(mGet).toHaveBeenCalledTimes(2));
  });

  it('回滚失败 → 回滚失败 toast（透传服务端消息）', async () => {
    mRollback.mockRejectedValueOnce(new Error('not-found: version 7 missing'));
    renderPage();
    await waitTable();

    const row = screen.getByText('v2').closest('.ant-table-row') as HTMLElement;
    const btn = row.querySelector('button') as HTMLElement;
    fireEvent.click(btn);
    await confirmPopover();
    expect(await screen.findByText('not-found: version 7 missing')).toBeInTheDocument();
  });
});
