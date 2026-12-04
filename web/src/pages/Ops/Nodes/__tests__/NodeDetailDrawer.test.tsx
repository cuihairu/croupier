/*
 * Ops/Nodes node-detail drawer component tests
 *
 * Coverage: basic info (health/ops-status mapping, TTL/heartbeat), the system
 * metric cards (CPU/memory/disk and empty states), historical metric trends
 * (load success/failure/empty, the loading Spin, the time-window switch's
 * since/limit three tiers), the three action callbacks, and the reload
 * semantics of node being emptied and agentId switching.
 */
import React from 'react';
import { act, configure, fireEvent, render, screen, waitFor } from '@testing-library/react';
import NodeDetailDrawer from '../NodeDetailDrawer';
import type { NodeRow } from '../shared';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/ops', () => ({
  getAgentMetricsHistory: jest.fn(),
  fetchAgentSystemInfo: jest.fn(),
  searchAgentLogs: jest.fn(),
}));
jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { id: string; defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => ({
    formatMessage: (opts: { defaultMessage?: string }, values?: Record<string, string>) => {
      let text = opts.defaultMessage ?? '';
      if (values) {
        for (const [k, v] of Object.entries(values)) text = text.replace(`{${k}}`, v);
      }
      return text;
    },
  }),
}));
// the Line chart depends on canvas, which has no renderer in jsdom; a stand-in exposes the data-point counts for assertions.
jest.mock('@ant-design/charts', () => ({
  Line: ({ data }: { data?: Array<unknown> }) => (
    <div data-testid="mock-line-chart" data-points={data?.length ?? 0} />
  ),
}));

const { getAgentMetricsHistory, fetchAgentSystemInfo, searchAgentLogs } = jest.requireMock(
  '@/services/api/ops',
) as {
  getAgentMetricsHistory: jest.Mock;
  fetchAgentSystemInfo: jest.Mock;
  searchAgentLogs: jest.Mock;
};

const HISTORY = [
  {
    timestamp: '2026-09-30T10:00:00Z',
    cpu: { usagePercent: 42.5 },
    memory: { usagePercent: 60.25 },
    disks: [{ mountPoint: '/', usagePercent: 55.75 }],
  },
  {
    timestamp: '2026-09-30T10:01:00Z',
    cpu: { usagePercent: 31.25 },
    memory: { usagePercent: 58.5 },
    disks: [{ mountPoint: '/', usagePercent: 55.8 }],
  },
];

const makeNode = (over: Partial<NodeRow> = {}): NodeRow =>
  ({
    agentId: 'agent-42',
    addr: '10.1.1.42:19091',
    functions: 3,
    healthy: true,
    expiresInSec: 30,
    gameId: 'demo',
    env: 'dev',
    type: 'agent',
    ip: '10.1.1.42',
    nodeStatus: 'active',
    lastSeen: '2026-09-30 10:00:00',
    labels: {},
    ...over,
  }) as NodeRow;

type Handlers = {
  onClose?: jest.Mock;
  onDrain?: jest.Mock;
  onUndrain?: jest.Mock;
  onRestart?: jest.Mock;
};

const renderDrawer = (node: NodeRow | null, handlers: Handlers = {}) =>
  render(
    <NodeDetailDrawer
      node={node}
      onClose={handlers.onClose ?? jest.fn()}
      onDrain={handlers.onDrain ?? jest.fn()}
      onUndrain={handlers.onUndrain ?? jest.fn()}
      onRestart={handlers.onRestart ?? jest.fn()}
    />,
  );

beforeEach(() => {
  jest.clearAllMocks();
  act(() => {
    getAgentMetricsHistory.mockResolvedValue(HISTORY);
    // the default "none of the four data faces hit" empty-state rendering; the fingerprint cases cover their own.
    fetchAgentSystemInfo.mockResolvedValue(null);
    searchAgentLogs.mockResolvedValue([]);
  });
});

describe('应用日志', () => {
  test('加载并渲染日志列表', async () => {
    searchAgentLogs.mockResolvedValue([
      {
        file: '/var/log/app.log',
        level: 'error',
        message: 'boom',
        tsUnixMs: 0,
        receivedAt: '2026-11-02T10:00:00Z',
        seq: 2,
      },
      {
        file: '/var/log/app.log',
        level: 'info',
        message: 'ok',
        tsUnixMs: 0,
        receivedAt: '2026-11-02T09:59:59Z',
        seq: 1,
      },
    ]);
    renderDrawer(makeNode());

    await waitFor(() => expect(searchAgentLogs).toHaveBeenCalledWith('agent-42', { limit: 100 }));
    expect(await screen.findByText('boom')).toBeInTheDocument();
    expect(screen.getByText('ok')).toBeInTheDocument();
    expect(screen.getByText('ERROR')).toBeInTheDocument();
    expect(screen.getByText('INFO')).toBeInTheDocument();
  });

  test('空日志渲染占位', async () => {
    searchAgentLogs.mockResolvedValue([]);
    renderDrawer(makeNode());
    await waitFor(() => expect(searchAgentLogs).toHaveBeenCalled());
    expect(
      await screen.findByText('暂无应用日志（需配置 logFiles 并开启采集）'),
    ).toBeInTheDocument();
  });
});

describe('基本信息', () => {
  test('字段渲染 + 健康节点 + TTL/心跳', async () => {
    renderDrawer(makeNode());

    await waitFor(() => expect(getAgentMetricsHistory).toHaveBeenCalled());

    expect(screen.getByText('agent-42')).toBeInTheDocument();
    expect(screen.getByText('节点详情 - agent-42')).toBeInTheDocument();
    expect(screen.getByText('10.1.1.42')).toBeInTheDocument();
    expect(screen.getByText('10.1.1.42:19091')).toBeInTheDocument();
    expect(screen.getByText('健康')).toBeInTheDocument();
    expect(screen.getByText('在线')).toBeInTheDocument();
    expect(screen.getByText('30秒')).toBeInTheDocument();
    expect(screen.getByText('2026-09-30 10:00:00')).toBeInTheDocument();
  });

  test('健康异常 + 未知运维状态兜底「未知」', async () => {
    renderDrawer(makeNode({ healthy: false, nodeStatus: 'weird' }));

    await waitFor(() => expect(getAgentMetricsHistory).toHaveBeenCalled());
    expect(screen.getByText('异常')).toBeInTheDocument();
    expect(screen.getByText('未知')).toBeInTheDocument();
  });

  test.each([
    ['active', '在线'],
    ['online', '在线'],
    ['drained', '已下线'],
    ['stale', '离线'],
    ['offline', '离线'],
  ] as const)('运维状态 %s → %s', async (status, label) => {
    renderDrawer(makeNode({ nodeStatus: status }));
    await waitFor(() => expect(getAgentMetricsHistory).toHaveBeenCalled());
    expect(screen.getByText(label)).toBeInTheDocument();
  });

  test('缺省字段：type/gameId/env/ip/addr/lastSeen 空值兜底', async () => {
    renderDrawer(
      makeNode({
        type: '',
        gameId: '',
        env: '',
        ip: '',
        addr: '',
        lastSeen: '',
        nodeStatus: '',
      }),
    );
    await waitFor(() => expect(getAgentMetricsHistory).toHaveBeenCalled());

    expect(screen.getAllByText('agent').length).toBeGreaterThan(0);
    // empty values fall back to "-" (one each of ip/addr/gameId/env/lastSeen).
    expect(screen.getAllByText('-').length).toBeGreaterThanOrEqual(5);
  });

  test('node 为 null：抽屉关闭不渲染内容', () => {
    const { container } = renderDrawer(null);
    expect(screen.queryByText('基本信息')).not.toBeInTheDocument();
    expect(container).toBeInTheDocument();
  });
});

describe('§10.5 agent 二进制指纹锚点', () => {
  const FP = 'abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789';

  test('拉到指纹：版本与截断指纹渲染，按 agentId 拉取', async () => {
    fetchAgentSystemInfo.mockResolvedValue({
      hostname: 'host-a',
      os: 'linux',
      osVersion: '',
      kernelVersion: '',
      arch: 'amd64',
      cpuCores: 8,
      totalMemory: 0,
      bootTime: '',
      agentVersion: 'v1.4.2',
      agentBinarySha256: FP,
    });

    renderDrawer(makeNode());

    await waitFor(() => expect(fetchAgentSystemInfo).toHaveBeenCalledWith('agent-42'));
    await waitFor(() => expect(screen.getByText('v1.4.2')).toBeInTheDocument());
    // display truncates to the first 12 chars; the full text goes through copyable (lost-contact triage copies the full string to compare against the execlog)
    expect(screen.getByText(FP.slice(0, 12))).toBeInTheDocument();
  });

  test('无指纹：空态兜底「-」，标签与旧版 agent 缺省互不干扰', async () => {
    fetchAgentSystemInfo.mockResolvedValue({
      hostname: '',
      os: '',
      osVersion: '',
      kernelVersion: '',
      arch: '',
      cpuCores: 0,
      totalMemory: 0,
      bootTime: '',
      agentVersion: '',
      agentBinarySha256: '',
    });

    renderDrawer(makeNode({ version: 'sdk-1.0.0' }));

    await waitFor(() => expect(fetchAgentSystemInfo).toHaveBeenCalled());
    // when system-info has no version, fall back to the node list's version (the SDK version) instead of an empty '-'
    expect(screen.getByText('sdk-1.0.0')).toBeInTheDocument();
    expect(screen.getByText('Agent 二进制指纹')).toBeInTheDocument();
  });

  test('接口失败（返回 null）：抽屉其余内容照常渲染不崩', async () => {
    fetchAgentSystemInfo.mockResolvedValue(null);

    renderDrawer(makeNode());

    await waitFor(() => expect(fetchAgentSystemInfo).toHaveBeenCalled());
    expect(screen.getByText('agent-42')).toBeInTheDocument();
    expect(screen.getByText('Agent 二进制指纹')).toBeInTheDocument();
  });

  test('node 为 null：不发起指纹请求', () => {
    renderDrawer(null);
    expect(fetchAgentSystemInfo).not.toHaveBeenCalled();
  });

  test('agentId 切换：清空旧指纹并按新 agent 拉取', async () => {
    fetchAgentSystemInfo.mockResolvedValue({
      hostname: 'host-a',
      os: 'linux',
      osVersion: '',
      kernelVersion: '',
      arch: 'amd64',
      cpuCores: 8,
      totalMemory: 0,
      bootTime: '',
      agentVersion: 'v1.4.2',
      agentBinarySha256: FP,
    });

    const { rerender } = renderDrawer(makeNode());
    await waitFor(() => expect(screen.getByText(FP.slice(0, 12))).toBeInTheDocument());

    let resolveSecond: (value: Awaited<ReturnType<typeof fetchAgentSystemInfo>>) => void;
    fetchAgentSystemInfo.mockReturnValue(
      new Promise((resolve) => {
        resolveSecond = resolve;
      }),
    );
    rerender(
      <NodeDetailDrawer
        node={makeNode({ agentId: 'agent-7' })}
        onClose={jest.fn()}
        onDrain={jest.fn()}
        onUndrain={jest.fn()}
        onRestart={jest.fn()}
      />,
    );

    await waitFor(() => expect(fetchAgentSystemInfo).toHaveBeenCalledWith('agent-7'));
    expect(screen.queryByText(FP.slice(0, 12))).not.toBeInTheDocument();

    await act(async () => {
      resolveSecond(null);
    });
  });
});

describe('系统指标', () => {
  test('CPU/内存/磁盘卡片全量渲染', async () => {
    renderDrawer(
      makeNode({
        cpu: {
          usagePercent: 42.456,
          cores: 8,
          load1m: 1.5,
          load5m: 1.2,
          load15m: 0.9,
        },
        memory: {
          totalBytes: 16 * 1024 ** 3,
          usedBytes: 8 * 1024 ** 3,
          availableBytes: 8 * 1024 ** 3,
          usagePercent: 50.5,
          swapTotal: 2 * 1024 ** 3,
          swapUsed: 1024 ** 3,
        },
        disks: [
          {
            mountPoint: '/',
            device: 'sda1',
            fsType: 'ext4',
            totalBytes: 100 * 1024 ** 3,
            usedBytes: 55 * 1024 ** 3,
            availableBytes: 45 * 1024 ** 3,
            usagePercent: 55.25,
          },
          {
            mountPoint: '/data',
            device: '',
            fsType: '',
            totalBytes: 10 * 1024 ** 3,
            usedBytes: 5 * 1024 ** 3,
            availableBytes: 5 * 1024 ** 3,
            usagePercent: 50,
          },
        ],
      }),
    );
    await waitFor(() => expect(getAgentMetricsHistory).toHaveBeenCalled());

    expect(screen.getByText('CPU')).toBeInTheDocument();
    // the body text and the Progress indicator may share text; assert at least one occurrence.
    expect(screen.getAllByText('42.46%').length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText('内存')).toBeInTheDocument();
    // the body text and the Progress indicator may share text; assert at least one occurrence.
    expect(screen.getAllByText('50.50%').length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText('磁盘')).toBeInTheDocument();
    expect(screen.getByText('/')).toBeInTheDocument();
    expect(screen.getByText('/data')).toBeInTheDocument();
    // the body text and the Progress indicator may share text; assert at least one occurrence.
    expect(screen.getAllByText('55.25%').length).toBeGreaterThanOrEqual(1);
    // disk device/filesystem empty-value fallbacks.
    expect(screen.getAllByText('-').length).toBeGreaterThanOrEqual(2);
    // formatBytes rendering (16GB total / 8GB used).
    expect(screen.getByText('16.0 GB')).toBeInTheDocument();
    // used and free are both 8 GiB -> the same text in two places.
    expect(screen.getAllByText('8.00 GB').length).toBeGreaterThanOrEqual(2);
  });

  test('无系统指标 → 空态文案', async () => {
    renderDrawer(makeNode({}));
    await waitFor(() => expect(getAgentMetricsHistory).toHaveBeenCalled());
    expect(screen.getByText('暂无系统指标数据')).toBeInTheDocument();
  });

  test('仅 cpu 无 memory/disks：只渲染 CPU 卡', async () => {
    renderDrawer(
      makeNode({
        cpu: { usagePercent: 12.5, cores: 4, load1m: 0, load5m: 0, load15m: 0 },
      }),
    );
    await waitFor(() => expect(getAgentMetricsHistory).toHaveBeenCalled());

    expect(screen.getByText('CPU')).toBeInTheDocument();
    expect(screen.queryByText('内存')).not.toBeInTheDocument();
    expect(screen.queryByText('磁盘')).not.toBeInTheDocument();
  });

  test('load 负载三元渲染（含 undefined 兜底链）', async () => {
    renderDrawer(
      makeNode({
        cpu: {
          usagePercent: 5,
          cores: 2,
          load1m: 0.25,
          load5m: 0.5,
          load15m: 0.75,
        },
      }),
    );
    await waitFor(() => expect(getAgentMetricsHistory).toHaveBeenCalled());
    expect(screen.getByText('0.25 / 0.50 / 0.75')).toBeInTheDocument();
  });
});

describe('历史指标趋势', () => {
  test('加载成功：三张趋势图（CPU/内存/磁盘）+ 默认 5 分钟窗 limit 50', async () => {
    renderDrawer(makeNode());
    await waitFor(() => {
      expect(getAgentMetricsHistory).toHaveBeenCalledWith('agent-42', {
        limit: 50,
        since: expect.stringMatching(/^\d{4}-\d{2}-\d{2}T/),
      });
    });

    const lines = await screen.findAllByTestId('mock-line-chart');
    expect(lines).toHaveLength(3);
    // CPU/memory trends 2 points each (one per entry); the disk trend flatMaps to 2x1=2 points.
    expect(lines[0]).toHaveAttribute('data-points', '2');
    expect(lines[1]).toHaveAttribute('data-points', '2');
    expect(lines[2]).toHaveAttribute('data-points', '2');
    expect(screen.getByText('CPU 使用率趋势')).toBeInTheDocument();
    expect(screen.getByText('内存使用率趋势')).toBeInTheDocument();
    expect(screen.getByText('磁盘使用率趋势')).toBeInTheDocument();
  });

  test('返回空数组 → 暂无历史数据', async () => {
    act(() => {
      getAgentMetricsHistory.mockResolvedValue([]);
    });
    renderDrawer(makeNode());
    expect(await screen.findByText('暂无历史数据')).toBeInTheDocument();
    expect(screen.queryByTestId('mock-line-chart')).not.toBeInTheDocument();
  });

  test('加载失败：console.error + 空态不崩', async () => {
    const errSpy = jest.spyOn(console, 'error').mockImplementation(() => {});
    act(() => {
      getAgentMetricsHistory.mockRejectedValue(new Error('boom'));
    });
    renderDrawer(makeNode());
    expect(await screen.findByText('暂无历史数据')).toBeInTheDocument();
    expect(errSpy).toHaveBeenCalledWith('Failed to load metrics history:', expect.any(Error));
    errSpy.mockRestore();
  });

  test('加载中：Spin 渲染', async () => {
    act(() => {
      getAgentMetricsHistory.mockImplementation(() => new Promise<typeof HISTORY>(() => {}));
    });
    renderDrawer(makeNode());
    expect(document.querySelector('.ant-spin')).toBeInTheDocument();
  });

  test('时间窗切换：1小时→limit 120、7天→limit 200、5分钟→limit 50 + 选中态', async () => {
    renderDrawer(makeNode());
    await waitFor(() => {
      expect(getAgentMetricsHistory).toHaveBeenCalledWith('agent-42', {
        limit: 50,
        since: expect.stringMatching(/^20\d{2}-/),
      });
    });

    fireEvent.click(screen.getByText('1小时'));
    await waitFor(() => {
      expect(getAgentMetricsHistory).toHaveBeenLastCalledWith('agent-42', {
        limit: 120,
        since: expect.stringMatching(/^20\d{2}-/),
      });
    });
    expect(screen.getByText('1小时').closest('button')).toHaveClass('ant-btn-primary');

    fireEvent.click(screen.getByText('7天'));
    await waitFor(() => {
      expect(getAgentMetricsHistory).toHaveBeenLastCalledWith('agent-42', {
        limit: 200,
        since: expect.stringMatching(/^20\d{2}-/),
      });
    });
    expect(screen.getByText('7天').closest('button')).toHaveClass('ant-btn-primary');

    fireEvent.click(screen.getByText('5分钟'));
    await waitFor(() => {
      expect(getAgentMetricsHistory).toHaveBeenLastCalledWith('agent-42', {
        limit: 50,
        since: expect.stringMatching(/^20\d{2}-/),
      });
    });
  });

  test('agentId 切换触发重载；node 置空清理', async () => {
    const { rerender } = renderDrawer(makeNode({ agentId: 'agent-42' }));
    await waitFor(() => {
      expect(getAgentMetricsHistory).toHaveBeenCalledWith('agent-42', expect.anything());
    });

    rerender(
      <NodeDetailDrawer
        node={makeNode({ agentId: 'agent-7' })}
        onClose={jest.fn()}
        onDrain={jest.fn()}
        onUndrain={jest.fn()}
        onRestart={jest.fn()}
      />,
    );
    await waitFor(() => {
      expect(getAgentMetricsHistory).toHaveBeenCalledWith('agent-7', expect.anything());
    });

    rerender(
      <NodeDetailDrawer
        node={null}
        onClose={jest.fn()}
        onDrain={jest.fn()}
        onUndrain={jest.fn()}
        onRestart={jest.fn()}
      />,
    );
    expect(getAgentMetricsHistory).toHaveBeenCalledTimes(2);
  });

  test('趋势 entries 缺 disks：只渲染 CPU/内存两张图', async () => {
    act(() => {
      getAgentMetricsHistory.mockResolvedValue([
        {
          timestamp: '2026-09-30T10:00:00Z',
          cpu: { usagePercent: 1 },
          memory: { usagePercent: 2 },
        },
      ]);
    });
    renderDrawer(makeNode());
    const lines = await screen.findAllByTestId('mock-line-chart');
    expect(lines).toHaveLength(2);
  });
});

describe('OPS-010 进程/端口/网络面', () => {
  const OPS010_HISTORY = [
    {
      timestamp: '2026-11-01T10:00:00Z',
      cpu: { usagePercent: 10 },
      memory: { usagePercent: 30 },
      disks: [{ mountPoint: '/', usagePercent: 55.75 }],
      networks: [
        { interface: 'eth0', bytesSent: 1, bytesRecv: 2, bytesSentRate: 120.5, bytesRecvRate: 80 },
      ],
      processes: [
        {
          pid: 123,
          name: 'gameserver',
          memoryBytes: 4096,
          cpuPercent: 12.5,
          listeningPorts: [8080, 8081],
        },
      ],
      ports: [
        { port: 8080, protocol: 'tcp', pid: 123, processName: 'gameserver', state: 'LISTEN' },
        { port: 9090, protocol: 'tcp6', pid: 0, processName: '', state: 'LISTEN' },
      ],
    },
    {
      timestamp: '2026-11-01T10:01:00Z',
      cpu: { usagePercent: 20 },
      memory: { usagePercent: 35 },
      disks: [{ mountPoint: '/', usagePercent: 55.8 }],
      networks: [
        { interface: 'eth0', bytesSent: 3, bytesRecv: 4, bytesSentRate: 60.5, bytesRecvRate: 40 },
      ],
    },
  ];

  test('网络速率曲线 + 进程清单 + 端口列表全量渲染', async () => {
    act(() => {
      getAgentMetricsHistory.mockResolvedValue(OPS010_HISTORY);
    });
    renderDrawer(makeNode());

    expect(await screen.findByText('网络收发速率趋势')).toBeInTheDocument();
    // full render: CPU/memory/disk 2 points each (2 entries x 1 face), network 2x1xTX/RX=4 points.
    const lines = await screen.findAllByTestId('mock-line-chart');
    expect(lines).toHaveLength(4);
    expect(lines[0]).toHaveAttribute('data-points', '2');
    expect(lines[1]).toHaveAttribute('data-points', '2');
    expect(lines[2]).toHaveAttribute('data-points', '2');
    expect(lines[3]).toHaveAttribute('data-points', '4');

    // the process list: name/memory (formatBytes 4 KiB)/listening-port tags.
    expect(screen.getByText('进程清单')).toBeInTheDocument();
    // gameserver/8080 each appear across two tables (the process list + the port list's 8080 processName/port).
    expect(screen.getAllByText('gameserver')).toHaveLength(2);
    expect(screen.getByText('4.00 KB')).toBeInTheDocument();
    expect(screen.getAllByText('8080')).toHaveLength(2);
    expect(screen.getByText('8081')).toBeInTheDocument();

    // the port list: port/protocol/process.
    expect(screen.getByText('端口列表')).toBeInTheDocument();
    expect(screen.getByText('9090')).toBeInTheDocument();
    expect(screen.getByText('tcp6')).toBeInTheDocument();
  });

  test('无三面数据：三节不渲染（旧 agent 兼容空态）', async () => {
    renderDrawer(makeNode());
    await waitFor(() => expect(getAgentMetricsHistory).toHaveBeenCalled());
    await screen.findAllByTestId('mock-line-chart');
    expect(screen.queryByText('网络收发速率趋势')).not.toBeInTheDocument();
    expect(screen.queryByText('进程清单')).not.toBeInTheDocument();
    expect(screen.queryByText('端口列表')).not.toBeInTheDocument();
  });
});

describe('动作与关闭', () => {
  test('下线/恢复/重启按钮回调透传 agentId', async () => {
    const handlers: Handlers = {
      onDrain: jest.fn(),
      onUndrain: jest.fn(),
      onRestart: jest.fn(),
    };
    renderDrawer(makeNode(), handlers);
    await waitFor(() => expect(getAgentMetricsHistory).toHaveBeenCalled());

    fireEvent.click(screen.getByText('下线节点'));
    fireEvent.click(screen.getByText('恢复节点'));
    fireEvent.click(screen.getByText('重启节点'));

    expect(handlers.onDrain).toHaveBeenCalledWith('agent-42');
    expect(handlers.onUndrain).toHaveBeenCalledWith('agent-42');
    expect(handlers.onRestart).toHaveBeenCalledWith('agent-42');
  });

  test('onClose 经 Drawer 关闭图标透传', async () => {
    const onClose = jest.fn();
    renderDrawer(makeNode(), { onClose });
    await waitFor(() => expect(getAgentMetricsHistory).toHaveBeenCalled());

    fireEvent.click(document.querySelector('.ant-drawer-close') as HTMLElement);
    expect(onClose).toHaveBeenCalled();
  });
});
