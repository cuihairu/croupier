/**
 * LBMonitor component load-branch wings (reconciliation.test.tsx locks
 * the BUG-003 reconciliation card; this file locks the other load-path
 * branches):
 * - Prometheus unconfigured: an empty-state early exit, zero LB queries,
 *   polling/visibility re-fetches stopped;
 * - the LB query failing: message.error degradation, no blank page;
 * - the nodes fetch failing: the error is swallowed without interrupting
 *   the LB charts;
 * - the unhealthy-backend alert card (a server with UP=0);
 * - a re-fetch triggered when the tab becomes visible again.
 */
import React from 'react';
import { act, render, screen, waitFor } from '@testing-library/react';
import { App as AntdApp } from 'antd';

// the component contains a 30s poll + several async loads; rendering and assertions both run slow
jest.setTimeout(60000);

const mockListOpsNodes = jest.fn();
const mockQueryLbStats = jest.fn();
const mockFetchClusterInfo = jest.fn();
const mockMessageError = jest.fn();

jest.mock('@/services/api/ops', () => ({
  listOpsNodes: (...args: unknown[]) => mockListOpsNodes(...args),
  fetchClusterInfo: (...args: unknown[]) => mockFetchClusterInfo(...args),
}));

// the global setup's useIntl mock does no ICU interpolation; this page's copy carries many {values} templates
// ("ownership {nodes} / LB backends {backends}", "unhealthy backends: {backends}"); assert the interpolation by real
// intl semantics
jest.mock('@umijs/max', () => ({
  useIntl: () => ({
    formatMessage: (
      { defaultMessage }: { defaultMessage?: string },
      values?: Record<string, unknown>,
    ) =>
      Object.entries(values || {}).reduce(
        (msg: string, [key, val]) => msg.split(`{${key}}`).join(String(val)),
        defaultMessage,
      ),
  }),
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => defaultMessage ?? '',
}));
jest.mock('@/services/api/lbStats', () => ({
  // params must pass through: the component distinguishes the sessions query from the server_status query by content, two calls
  queryLbStats: (args: { query: string }) => mockQueryLbStats(args),
}));

// message assertions go through the useApp injection point. The reference must be stable: the component's load useCallback depends on
// [message]; a mock returning a fresh object every render would rebuild the effect forever (the test hangs at 60s).
const stableMessageApi = {
  error: mockMessageError,
  success: jest.fn(),
  warning: jest.fn(),
  info: jest.fn(),
};
jest.mock('antd', () => {
  const actual = jest.requireActual<typeof import('antd')>('antd');
  const AppSpy: typeof actual.App = Object.assign(
    (props: { children?: React.ReactNode }) => <actual.App>{props.children}</actual.App>,
    {
      useApp: () => ({ message: stableMessageApi }),
    },
  );
  return { ...actual, App: AppSpy };
});

// the Line chart depends on canvas, which has no render implementation under jsdom; unrelated to the branches under test, replaced with a stub.
jest.mock('@ant-design/charts', () => ({
  Line: () => <div data-testid="mock-line-chart" />,
}));

const nowSec = () => Math.floor(Date.now() / 1000);

beforeEach(() => {
  jest.clearAllMocks();
  mockListOpsNodes.mockResolvedValue({ nodes: [{ agentId: 'a1' }] });
  mockFetchClusterInfo.mockResolvedValue({ lbStats: { enabled: true } });
  mockQueryLbStats.mockImplementation((args: { query: string }) => {
    if (args.query.includes('haproxy_backend_current_sessions')) {
      return Promise.resolve({
        data: {
          result: [
            { metric: { proxy: 'web-1' }, value: [nowSec(), '3'] },
            { metric: { proxy: 'web-2' }, value: [nowSec(), '2'] },
          ],
        },
      });
    }
    // haproxy_server_status: a per-state metric family; UP with value 1 = healthy;
    // web-2 carries an UP=0 row (unhealthy) + a DOWN row (state not UP, not part of the judgment)
    return Promise.resolve({
      data: {
        result: [
          { metric: { proxy: 'web-1', server: 'web-1', state: 'UP' }, value: [nowSec(), '1'] },
          { metric: { proxy: 'web-2', server: 'web-2', state: 'UP' }, value: [nowSec(), '0'] },
          { metric: { proxy: 'web-2', server: 'web-2', state: 'DOWN' }, value: [nowSec(), '0'] },
        ],
      },
    });
  });
});

async function renderPage(): Promise<HTMLElement> {
  const LBMonitor = (await import('../index')).default;
  let container: HTMLElement = document.body;
  await act(async () => {
    ({ container } = render(
      <AntdApp>
        <LBMonitor />
      </AntdApp>,
    ));
  });
  return container;
}

describe('LBMonitor 加载分支翼', () => {
  it('未配置 Prometheus：空态早退，LB 查询零发起且可见性重拉停止', async () => {
    mockFetchClusterInfo.mockResolvedValue({ lbStats: { enabled: false } });
    const container = await renderPage();

    expect(
      await screen.findByText('未配置 Prometheus（ops.lbPrometheusUrl），LB 监控不可用'),
    ).toBeInTheDocument();
    await act(async () => {
      await Promise.resolve();
    });
    expect(mockQueryLbStats).not.toHaveBeenCalled();

    // once disabled, visibilitychange no longer triggers a re-fetch (the zero-background-request contract)
    const callsBefore = mockFetchClusterInfo.mock.calls.length;
    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'));
      await Promise.resolve();
    });
    expect(mockFetchClusterInfo.mock.calls.length).toBe(callsBefore);
    expect(container.textContent).not.toMatch(/NaN|Infinity/);
  });

  it('LB 查询失败：message.error 提示提取到的错误消息，页面不白屏', async () => {
    mockQueryLbStats.mockRejectedValue(new Error('prometheus down'));
    const container = await renderPage();

    await waitFor(() => expect(mockMessageError).toHaveBeenCalledWith('prometheus down'));
    expect(container.textContent).not.toMatch(/NaN|Infinity/);
  });

  it('nodes 拉取失败：吞错不打断 LB 图表，归属计数回落 0', async () => {
    mockListOpsNodes.mockRejectedValue(new Error('nodes down'));
    const container = await renderPage();

    expect(await screen.findByText(/归属\s*0\s*\/\s*LB 后端\s*2/)).toBeInTheDocument();
    expect(screen.getByTestId('mock-line-chart')).toBeInTheDocument();
    expect(container.textContent).not.toMatch(/NaN|Infinity/);
  });

  it('不健康后端告警卡：UP=0 的 server 进告警文本，DOWN 行不参与判定', async () => {
    await renderPage();
    expect(await screen.findByText(/不健康后端：web-2/)).toBeInTheDocument();
    // the unhealthy-count coloring semantics: the stat card's value 1
    expect(screen.getAllByText('1').length).toBeGreaterThan(0);
  });

  it('页签重新可见时触发重拉（disabled=false 侧）', async () => {
    await renderPage();
    await screen.findByText(/归属\s*1\s*\/\s*LB 后端\s*2/);
    const callsBefore = mockFetchClusterInfo.mock.calls.length;

    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'));
      await Promise.resolve();
    });
    expect(mockFetchClusterInfo.mock.calls.length).toBeGreaterThan(callsBefore);
  });
});
