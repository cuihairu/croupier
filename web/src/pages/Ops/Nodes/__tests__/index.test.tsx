/**
 * The Ops/Nodes node-maintenance page regression test.
 *
 * #27 item 4: the ?agentId= deep link (the source-Agent jump from
 * OpenAPI Sources' runtime imports) is supported; entering the
 * page prefills agentId into the keyword filter and the list
 * keeps only the matching nodes.
 */
import React from 'react';
import { act, configure, fireEvent, render, screen } from '@testing-library/react';
import { App, ConfigProvider } from 'antd';
import OpsNodesPage from '../index';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/ops', () => ({
  // the requireActual spread: the SupervisorDrawer closed-state rendering also consumes the exported constant
  // (SUPERVISOR_EVENT_TYPES); a partial mock missing that key would crash the page render outright.
  ...jest.requireActual('@/services/api/ops'),
  listOpsNodes: jest.fn(),
  drainOpsNode: jest.fn(),
  restartOpsNode: jest.fn(),
  undrainOpsNode: jest.fn(),
}));
jest.mock('@/services/api/registry', () => ({
  fetchRegistry: jest.fn(),
}));
// the probe summary card is assembled on the same page: its data source is mocked so the page does not degrade into an inline error bar on a real request.
jest.mock('@/services/api/opsProbe', () => ({
  getOpsProbeSummary: jest.fn(),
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
  useLocation: () => ({ search: mockLocationSearch }),
}));

const { listOpsNodes } = jest.requireMock('@/services/api/ops') as {
  listOpsNodes: jest.Mock;
};
const { getOpsProbeSummary } = jest.requireMock('@/services/api/opsProbe') as {
  getOpsProbeSummary: jest.Mock;
};

// rewritten by the cases to simulate different entry URLs
let mockLocationSearch = '';

const NODES = [
  {
    id: 'agent-42',
    addr: '10.1.1.42:19091',
    status: 'active',
    gameId: 'demo',
    env: 'dev',
  },
  {
    id: 'agent-7',
    addr: '10.1.1.7:19091',
    status: 'active',
    gameId: 'demo',
    env: 'dev',
  },
];

const renderPage = () =>
  render(
    <App>
      <ConfigProvider>
        <OpsNodesPage />
      </ConfigProvider>
    </App>,
  );

beforeEach(() => {
  jest.clearAllMocks();
  mockLocationSearch = '';
  act(() => {
    listOpsNodes.mockResolvedValue({ nodes: NODES });
    getOpsProbeSummary.mockResolvedValue({
      onlineDataIntegrated: false,
      rows: [
        {
          agentId: 'agent-probe-1',
          target: 'mysql',
          semantics: 'liveness',
          gameId: 'demo',
          env: 'dev',
          available: false,
          windowOpen: true,
          windowDurationMs: 1500,
          checked: 4,
          failed: 1,
          successRate: 0.75,
          lastReason: 'dial tcp: connection refused',
          lastReportAt: '2026-10-14T12:00:00Z',
        },
      ],
    });
  });
});

describe('Ops/Nodes 节点维护页（#27④ 深链）', () => {
  it('无 query 时展示全部节点，关键字为空', async () => {
    renderPage();
    expect(await screen.findByText('agent-42')).toBeInTheDocument();
    expect(screen.getByText('agent-7')).toBeInTheDocument();
    const input = screen.getByPlaceholderText('搜索节点 ID / IP') as HTMLInputElement;
    expect(input.value).toBe('');
  });

  it('?agentId= 深链预填关键字过滤，只留匹配节点', async () => {
    mockLocationSearch = '?agentId=agent-42';
    renderPage();
    expect(await screen.findByText('agent-42')).toBeInTheDocument();

    const input = screen.getByPlaceholderText('搜索节点 ID / IP') as HTMLInputElement;
    expect(input.value).toBe('agent-42');
    expect(screen.queryByText('agent-7')).not.toBeInTheDocument();

    // the deep link only prefills; the user can still change the keyword by hand to restore the full view
    fireEvent.change(input, { target: { value: '' } });
    await screen.findByText('agent-7');
  });

  it('页面内装配探针汇总卡（状态矩阵挂节点维护页）', async () => {
    renderPage();
    expect(await screen.findByText('探针汇总')).toBeInTheDocument();
    expect(await screen.findByText('mysql')).toBeInTheDocument();
    expect(screen.getByText('dial tcp: connection refused')).toBeInTheDocument();
    expect(screen.getByText('不可用')).toBeInTheDocument();
  });
});
