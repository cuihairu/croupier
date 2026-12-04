/**
 * The OPS-011 ops dashboard component unit test.
 *
 * Locked contracts:
 * - the mount chain: listOpsNodes + fetchOpsAlerts +
 *   listOpsProvisionRuns polled from three sources
 *   (Promise.allSettled best-effort; one source failing does not sink
 *   the whole); when nodes carry gameId/env, a best-effort
 *   listSyntheticsResults (probe failure -> an overload signal);
 * - the 20-node simulation (acceptance): 1 offline 2 overloaded 1
 *   pressure -> the gray/red/orange Tag counts are correct, offline
 *   sinks to the bottom (last in DOM order);
 * - the aggregate band: 20 network nodes / 95% online rate / today's
 *   scale-ups-and-downs / the active alert count;
 * - stream interruption: the nodes fetch failing -> lastUpdated null
 *   -> the data-stale banner shows; a successful fetch -> no banner;
 * - the alert ticker: active alerts render a severity Tag + summary
 *   text; all silent -> none;
 * - node drill-down: clicking a card -> a Modal opens (node ID/
 *   status/CPU/memory) + getAgentMetricsHistory(agentId,
 *   {window:'hourly', limit:48}) gets called;
 * - the account-load view: a boundary placeholder (depends on the
 *   scheduling-orchestration account distribution data, OPS-002).
 *
 * Mock conventions: the five services/api/ops functions jest.mocked
 * (the service boundary); the @umijs/max local defaultMessage mock +
 * useLocation; antd/pro-components real implementations.
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import OpsDashboardPage from '../index';
import type { OpsNode } from '@/services/api/ops';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/ops', () => ({
  listOpsNodes: jest.fn(),
  fetchOpsAlerts: jest.fn(),
  listOpsProvisionRuns: jest.fn(),
  listSyntheticsResults: jest.fn(),
  getAgentMetricsHistory: jest.fn(),
}));

const mockIntl = {
  formatMessage: (opts: { defaultMessage?: string }) => opts.defaultMessage ?? '',
};
jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => mockIntl,
  useLocation: () => ({ search: '', pathname: '/ops/dashboard' }),
}));

import {
  fetchOpsAlerts,
  getAgentMetricsHistory,
  listOpsNodes,
  listOpsProvisionRuns,
  listSyntheticsResults,
} from '@/services/api/ops';

const mNodes = listOpsNodes as jest.MockedFunction<typeof listOpsNodes>;
const mAlerts = fetchOpsAlerts as jest.MockedFunction<typeof fetchOpsAlerts>;
const mProv = listOpsProvisionRuns as jest.MockedFunction<typeof listOpsProvisionRuns>;
const mProbe = listSyntheticsResults as jest.MockedFunction<typeof listSyntheticsResults>;
const mHist = getAgentMetricsHistory as jest.MockedFunction<typeof getAgentMetricsHistory>;

type PartialNode = {
  id: string;
  hostname?: string;
  status?: string;
  gameId?: string;
  env?: string;
  cpu?: { usagePercent?: number };
  memory?: { usagePercent?: number };
  labels?: Record<string, string>;
};

function mkNode(partial: PartialNode): OpsNode {
  const cpu = partial.cpu
    ? { usagePercent: partial.cpu.usagePercent ?? 0, cores: 0, load1m: 0, load5m: 0, load15m: 0 }
    : undefined;
  const memory = partial.memory
    ? {
        totalBytes: 0,
        usedBytes: 0,
        availableBytes: 0,
        usagePercent: partial.memory.usagePercent ?? 0,
        swapTotal: 0,
        swapUsed: 0,
      }
    : undefined;
  return {
    id: partial.id,
    hostname: partial.hostname,
    status: partial.status,
    gameId: partial.gameId,
    env: partial.env,
    labels: partial.labels,
    cpu,
    memory,
  } as OpsNode;
}

/** The 20-node simulation (the acceptance shape): 16 normal + 1 offline + 2 overloaded + 1 pressure. */
function fleet20(): OpsNode[] {
  const nodes: OpsNode[] = [];
  for (let i = 0; i < 16; i++) {
    nodes.push(
      mkNode({
        id: `n${i}`,
        hostname: `h${i}`,
        status: 'online',
        gameId: 'g',
        env: 'e',
        cpu: { usagePercent: 20 },
        memory: { usagePercent: 30 },
      }),
    );
  }
  nodes.push(mkNode({ id: 'off', hostname: 'h-off', status: 'offline', gameId: 'g', env: 'e' }));
  nodes.push(
    mkNode({
      id: 'ov1',
      hostname: 'h-ov1',
      status: 'online',
      gameId: 'g',
      env: 'e',
      cpu: { usagePercent: 95 },
      memory: { usagePercent: 40 },
    }),
  );
  nodes.push(
    mkNode({
      id: 'ov2',
      hostname: 'h-ov2',
      status: 'online',
      gameId: 'g',
      env: 'e',
      cpu: { usagePercent: 40 },
      memory: { usagePercent: 92 },
    }),
  );
  nodes.push(
    mkNode({
      id: 'pr1',
      hostname: 'h-pr1',
      status: 'online',
      gameId: 'g',
      env: 'e',
      cpu: { usagePercent: 70 },
      memory: { usagePercent: 30 },
    }),
  );
  return nodes;
}

function mockHealthySources() {
  mNodes.mockResolvedValue({ nodes: fleet20() });
  mAlerts.mockResolvedValue({
    alerts: [
      { severity: 'critical', summary: 'CPU 饱和', instance: 'h-ov1', silenced: false },
      { severity: 'warning', summary: '磁盘水位', instance: 'h-pr1', silenced: true },
    ],
  });
  mProv.mockResolvedValue([
    { id: 'r1', state: 'adopted', createdAt: new Date().toISOString() },
    { id: 'r2', state: 'destroyed', createdAt: new Date().toISOString() },
    { id: 'r3', state: 'destroyed', createdAt: '2020-01-01T00:00:00Z' },
  ]);
  mProbe.mockResolvedValue({ items: [] });
  mHist.mockResolvedValue([]);
}

beforeEach(() => {
  jest.clearAllMocks();
});

describe('OpsDashboardPage 20 节点模拟与聚合带', () => {
  it('三色 Tag 计数正确（1 离线 2 过载 1 压力），离线置底', async () => {
    mockHealthySources();
    render(<OpsDashboardPage />);
    await waitFor(() => expect(screen.getByText('全网节点')).toBeInTheDocument());

    // the aggregate band (the Statistic's value and suffix are separate nodes; assert by the value text)
    expect(screen.getByText('20')).toBeInTheDocument(); // all network nodes
    expect(screen.getByText('95')).toBeInTheDocument(); // online rate 19/20
    expect(screen.getByText('2')).toBeInTheDocument(); // today's scale events (r1/r2 today, r3 not today)
    // the status-count Tags: normal 16 / pressure 1 / overloaded 2 / offline 1
    expect(screen.getByText('正常 16')).toBeInTheDocument();
    expect(screen.getByText('压力 1')).toBeInTheDocument();
    expect(screen.getByText('过载 2')).toBeInTheDocument();
    expect(screen.getByText('离线 1')).toBeInTheDocument();

    // the node cards' health-tier Tags: 16 normal + 2 overloaded + 1 pressure + 1 offline
    const wall = screen.getByText('节点健康').closest('.ant-card') as HTMLElement;
    expect(within(wall).getAllByText('正常').length).toBe(16);
    expect(within(wall).getAllByText('过载').length).toBe(2);
    expect(within(wall).getAllByText('压力').length).toBe(1);
    expect(within(wall).getAllByText('离线').length).toBe(1);

    // offline sinks to the bottom: the h-off card is last in DOM order (each card's first <strong> is its hostname)
    const cards = Array.from(wall.querySelectorAll('[data-testid^="node-card-"]'));
    const labels = cards.map((c) => c.querySelector('strong')?.textContent);
    expect(labels[labels.length - 1]).toBe('h-off');
  });

  it('成功拉取后不显示数据过期横幅', async () => {
    mockHealthySources();
    render(<OpsDashboardPage />);
    await waitFor(() => expect(screen.getByText('全网节点')).toBeInTheDocument());
    expect(screen.queryByText(/数据过期/)).not.toBeInTheDocument();
    expect(screen.getByText('实时')).toBeInTheDocument();
  });

  it('nodes 拉取失败 → 数据过期横幅（lastUpdated 为 null）', async () => {
    mNodes.mockRejectedValue(new Error('boom'));
    mAlerts.mockResolvedValue({ alerts: [] });
    mProv.mockResolvedValue([]);
    render(<OpsDashboardPage />);
    await waitFor(() => expect(screen.getAllByText(/数据过期/).length).toBeGreaterThan(0));
  });
});

describe('OpsDashboardPage 告警滚动条', () => {
  it('活动告警渲染 severity + summary；静默告警不计入', async () => {
    mockHealthySources();
    render(<OpsDashboardPage />);
    await waitFor(() => expect(screen.getByText('CPU 饱和')).toBeInTheDocument());
    expect(screen.queryByText('磁盘水位')).not.toBeInTheDocument(); // silenced
    // the active-alerts block (one copy in the aggregate band's Statistic title + one in the card title)
    expect(screen.getAllByText('活动告警').length).toBeGreaterThan(0);
  });
  it('无活动告警 → 暂无提示', async () => {
    mNodes.mockResolvedValue({ nodes: [] });
    mAlerts.mockResolvedValue({ alerts: [] });
    mProv.mockResolvedValue([]);
    render(<OpsDashboardPage />);
    await waitFor(() => expect(screen.getByText('暂无活动告警')).toBeInTheDocument());
    expect(screen.getByText('无节点数据')).toBeInTheDocument();
  });
});

describe('OpsDashboardPage 节点下钻与账号负载边界', () => {
  it('点击节点卡打开详情 Modal 并拉 hourly 历史', async () => {
    mockHealthySources();
    mHist.mockResolvedValue([
      {
        timestamp: '2026-11-03T00:00:00Z',
        cpu: { usagePercent: 42, cores: 4, load1m: 0, load5m: 0, load15m: 0 },
      },
    ]);
    render(<OpsDashboardPage />);
    await waitFor(() => expect(screen.getByTestId('node-card-ov1')).toBeInTheDocument());
    fireEvent.click(screen.getByTestId('node-card-ov1'));
    await waitFor(() => expect(screen.getByText('h-ov1 详情')).toBeInTheDocument());
    expect(mHist).toHaveBeenCalledWith('ov1', { window: 'hourly', limit: 48 });
    expect(screen.getByText('节点 ID')).toBeInTheDocument();
    await waitFor(() => expect(screen.getByTitle(/cpu 42%/)).toBeInTheDocument());
  });

  it('账号负载视图显示待接入边界（不伪造数据）', async () => {
    mockHealthySources();
    render(<OpsDashboardPage />);
    await waitFor(() => expect(screen.getByText('账号负载视图')).toBeInTheDocument());
    expect(screen.getByText(/账号负载分布依赖调度编排的账号分布数据/)).toBeInTheDocument();
  });
});
