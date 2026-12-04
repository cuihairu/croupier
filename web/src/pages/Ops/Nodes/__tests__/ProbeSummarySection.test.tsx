/*
 * Probe online summary card tests (agent-health-recovery-review §13.2)
 *
 * Regression points:
 *  - unhealthy rows sort first (problems surface first)
 *  - checked=0 shows no 100% (never tested is not all-success)
 *  - the online trend's not-integrated gray state persists and never silently
 *    disappears
 *  - load failure renders the inline Alert and clears stale data without
 *    leaving stale conclusions
 *  - protocol targets distinguish unreachable / protocol-failure / verified by
 *    failure phase (the §5.5.3 label surface)
 *  - L1 targets declaring protocol expectations are labeled reachable-not-
 *    usable + not-integrated protocol probing (reachable-unverified)
 *  - no fabricated type values when a legacy agent reports no type
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App, ConfigProvider } from 'antd';
import ProbeSummarySection from '../ProbeSummarySection';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/opsProbe', () => ({
  getOpsProbeSummary: jest.fn(),
}));
jest.mock('@/hooks/useScopeReload', () => ({
  useScopeReload: jest.fn(),
}));
jest.mock('@umijs/max', () => ({
  useIntl: () => ({
    formatMessage: (
      opts: { defaultMessage?: string },
      values?: Record<string, string | number>,
    ) => {
      let text = opts.defaultMessage ?? '';
      if (values) {
        for (const [k, v] of Object.entries(values)) text = text.replace(`{${k}}`, String(v));
      }
      return text;
    },
  }),
}));

const { getOpsProbeSummary } = jest.requireMock('@/services/api/opsProbe') as {
  getOpsProbeSummary: jest.Mock;
};

const renderSection = () =>
  render(
    <App>
      <ConfigProvider>
        <ProbeSummarySection />
      </ConfigProvider>
    </App>,
  );

const ROW_OK = {
  agentId: 'agent-a',
  target: 'mysql',
  semantics: 'liveness',
  gameId: 'demo',
  env: 'prod',
  available: true,
  windowOpen: false,
  checked: 20,
  failed: 0,
  successRate: 1,
  lastReportAt: '2026-10-14T12:00:00Z',
};

const ROW_BAD = {
  agentId: 'agent-a',
  target: 'redis',
  semantics: 'readiness',
  gameId: 'demo',
  env: 'prod',
  available: false,
  windowOpen: true,
  windowDurationMs: 4200,
  checked: 10,
  failed: 2,
  successRate: 0.8,
  lastReason: 'dial tcp: i/o timeout',
  lastReportAt: '2026-10-14T12:00:00Z',
};

const ROW_NO_SAMPLE = {
  agentId: 'server',
  target: 'postgres',
  semantics: 'readiness',
  available: true,
  windowOpen: false,
  checked: 0,
  failed: 0,
  successRate: 0,
  lastReportAt: '2026-10-14T12:00:00Z',
};

// Protocol targets: phase=dial = never entered protocol interaction (unreachable),
// phase=login = handshake failed midway, no phase + available = verified.
const ROW_PROTOCOL_FAILED = {
  agentId: 'agent-b',
  target: 'mc-login',
  semantics: 'readiness',
  gameId: 'demo',
  env: 'prod',
  available: false,
  windowOpen: true,
  checked: 10,
  failed: 3,
  successRate: 0.7,
  lastReason: 'protocol failed at step 2 (login): timeout waiting for match',
  probeType: 'protocol',
  protocol: 'minecraft',
  phase: 'login',
  lastReportAt: '2026-10-14T12:00:00Z',
};

const ROW_PROTOCOL_UNREACHABLE = {
  ...ROW_PROTOCOL_FAILED,
  target: 'mc-dial',
  failed: 10,
  successRate: 0,
  phase: 'dial',
  lastReason: 'dial tcp 10.0.0.6:25565: connect: connection refused',
};

const ROW_PROTOCOL_OK = {
  ...ROW_PROTOCOL_FAILED,
  target: 'mc-ok',
  available: true,
  windowOpen: false,
  failed: 0,
  successRate: 1,
  phase: undefined,
  lastReason: undefined,
};

// reachable-unverified (§5.5.3 state 2): the target declares protocol expectations (protocolExpected)
// but only lands at the tcp layer -- an L1 hit is not protocol usability, so the card shows the gray annotation instead of pretending verified.
const ROW_REACHABLE_UNVERIFIED = {
  agentId: 'agent-b',
  target: 'gw-tcp',
  semantics: 'readiness',
  gameId: 'demo',
  env: 'prod',
  available: true,
  windowOpen: false,
  checked: 20,
  failed: 0,
  successRate: 1,
  probeType: 'tcp',
  protocolExpected: true,
  lastReportAt: '2026-10-14T12:00:00Z',
};

beforeEach(() => {
  jest.clearAllMocks();
});

describe('Ops/Nodes 探针汇总卡', () => {
  it('渲染行数据，异常行排在正常行之前', async () => {
    getOpsProbeSummary.mockResolvedValue({
      onlineDataIntegrated: false,
      rows: [ROW_OK, ROW_BAD],
    });
    renderSection();

    await screen.findByText('redis');
    expect(screen.getByText('mysql')).toBeInTheDocument();
    // Unhealthy evidence presented as-is: the unavailable label + window seconds + the failure reason
    expect(screen.getByText('不可用')).toBeInTheDocument();
    expect(screen.getByText('4.2s')).toBeInTheDocument();
    expect(screen.getByText('dial tcp: i/o timeout')).toBeInTheDocument();
    expect(screen.getByText('可用')).toBeInTheDocument();

    const rows = screen.getAllByRole('row');
    // Header + two data rows, unhealthy row first
    expect(rows[1]).toHaveTextContent('redis');
    expect(rows[2]).toHaveTextContent('mysql');
  });

  it('checked=0 不渲染 100%（指标缺失）', async () => {
    getOpsProbeSummary.mockResolvedValue({
      onlineDataIntegrated: false,
      rows: [ROW_NO_SAMPLE],
    });
    renderSection();

    await screen.findByText('postgres');
    expect(screen.queryByText('100.0%')).not.toBeInTheDocument();
    // Platform-level rows get a label instead of a blank
    expect(screen.getByText('平台级')).toBeInTheDocument();
  });

  it('在线趋势未接入常驻灰态提示', async () => {
    getOpsProbeSummary.mockResolvedValue({
      onlineDataIntegrated: false,
      rows: [ROW_OK],
    });
    renderSection();

    await screen.findByText('在线趋势：未接入在线数据');
  });

  it('空态给出配置侧排查提示', async () => {
    getOpsProbeSummary.mockResolvedValue({ onlineDataIntegrated: false, rows: [] });
    renderSection();

    await screen.findByText(/暂无探针数据/);
  });

  it('加载失败走行内 Alert 并清空旧数据', async () => {
    getOpsProbeSummary.mockResolvedValueOnce({
      onlineDataIntegrated: false,
      rows: [ROW_BAD],
    });
    renderSection();
    await screen.findByText('redis');

    getOpsProbeSummary.mockRejectedValueOnce(new Error('boom'));
    fireEvent.click(screen.getByRole('button', { name: /刷新探针汇总/ }));

    await waitFor(() => expect(screen.getByText('boom')).toBeInTheDocument());
    expect(screen.queryByText('redis')).not.toBeInTheDocument();
  });

  it('协议目标按失败阶段区分 不可达 / 协议失败 / 已验证（§5.5.3 标注面）', async () => {
    getOpsProbeSummary.mockResolvedValue({
      onlineDataIntegrated: false,
      rows: [ROW_PROTOCOL_UNREACHABLE, ROW_PROTOCOL_FAILED, ROW_PROTOCOL_OK],
    });
    renderSection();

    await screen.findByText('mc-login');
    // dial failure = never entered protocol interaction -> unreachable; login failing midway -> protocol-failure with the phase name
    expect(screen.getByText('不可达')).toBeInTheDocument();
    expect(screen.getByText('协议失败·login')).toBeInTheDocument();
    // Protocol target success = verified (state 4), never regressing to the vague available label
    expect(screen.getByText('已验证')).toBeInTheDocument();
    expect(screen.queryByText('可用')).not.toBeInTheDocument();
    // The annotation does not replace evidence: the failure reason text stays on the same row
    expect(screen.getByText(/protocol failed at step 2 \(login\)/)).toBeInTheDocument();
  });

  it('协议目标标出适配器名；旧版 agent 未上报类型不伪造', async () => {
    getOpsProbeSummary.mockResolvedValue({
      onlineDataIntegrated: false,
      rows: [ROW_PROTOCOL_OK, ROW_OK],
    });
    renderSection();

    await screen.findByText('mc-ok');
    expect(screen.getByText('mysql')).toBeInTheDocument();
    // Only protocol rows carry type column text: rows without a reported type get no guessed type (exactly one spot)
    expect(screen.getAllByText('protocol:minecraft')).toHaveLength(1);
    // The protocol row is labeled verified; the L1 row without declared protocol expectations still gets the available label (no wrongful gray state)
    expect(screen.getByText('已验证')).toBeInTheDocument();
    expect(screen.getByText('可用')).toBeInTheDocument();
    expect(screen.queryByText('未接入协议探测')).not.toBeInTheDocument();
  });

  it('声明协议期望的 L1 目标标 可达≠可用 + 未接入协议探测（reachable-unverified）', async () => {
    getOpsProbeSummary.mockResolvedValue({
      onlineDataIntegrated: false,
      rows: [ROW_REACHABLE_UNVERIFIED, ROW_OK],
    });
    renderSection();

    await screen.findByText('gw-tcp');
    // Exactly one reachable-unverified + one secondary gray label: declaration-driven, no guessed types
    expect(screen.getByText('可达≠可用')).toBeInTheDocument();
    expect(screen.getByText('未接入协议探测')).toBeInTheDocument();
    expect(screen.getByText('可用')).toBeInTheDocument();
    expect(screen.queryByText('已验证')).not.toBeInTheDocument();
    // The declaration bit does not pollute healthy evidence: counts as-is, no failure reason
    expect(screen.getAllByText('20 / 0')).toHaveLength(2);
  });

  it('类别列渲染 游戏 / 第三方服务；旧版未分类行不猜类别（目标分类 §4.4）', async () => {
    getOpsProbeSummary.mockResolvedValue({
      onlineDataIntegrated: false,
      rows: [
        { ...ROW_OK, target: 'login-gw', targetCategory: 'game' },
        { ...ROW_BAD, target: 'payment', targetCategory: 'third_party' },
        { ...ROW_NO_SAMPLE, target: 'legacy' }, // no category bit = unclassified
      ],
    });
    renderSection();

    await screen.findByText('login-gw');
    expect(screen.getByText('游戏')).toBeInTheDocument();
    expect(screen.getByText('第三方服务')).toBeInTheDocument();
    expect(screen.getByText('未分类')).toBeInTheDocument();
  });

  it('类别筛选：切到 游戏 重查并带 targetCategory 参数（服务端聚合）', async () => {
    getOpsProbeSummary.mockResolvedValue({
      onlineDataIntegrated: false,
      rows: [ROW_OK],
    });
    renderSection();

    // First load: no category param (all).
    await screen.findByText('mysql');
    expect(getOpsProbeSummary).toHaveBeenLastCalledWith(undefined);

    // Open the filter dropdown and pick the game option (antd6 has no
    // .ant-select-selector: mouseDown lands on the .ant-select root; the option lives in the dropdown portal, clicking its visible content bubbles to onSelect).
    fireEvent.mouseDown(document.querySelector('.ant-select') as HTMLElement);
    const dropdown = document.querySelector('.ant-select-dropdown') as HTMLElement;
    expect(dropdown).not.toBeNull();
    fireEvent.click(
      within(dropdown).getByText('游戏', { selector: '.ant-select-item-option-content' }),
    );

    await waitFor(() => {
      expect(getOpsProbeSummary).toHaveBeenLastCalledWith('game');
    });
    // After filtering the data renders as usual (the mock reuses the same row set).
    await screen.findByText('mysql');
  });

  it('类别筛选：切回 全部 时不带类别参数', async () => {
    getOpsProbeSummary.mockResolvedValue({
      onlineDataIntegrated: false,
      rows: [ROW_OK],
    });
    renderSection();

    await screen.findByText('mysql');
    expect(getOpsProbeSummary).toHaveBeenLastCalledWith(undefined);

    fireEvent.mouseDown(document.querySelector('.ant-select') as HTMLElement);
    let dropdown = document.querySelector('.ant-select-dropdown') as HTMLElement;
    fireEvent.click(
      within(dropdown).getByText('游戏', { selector: '.ant-select-item-option-content' }),
    );
    await waitFor(() => {
      expect(getOpsProbeSummary).toHaveBeenLastCalledWith('game');
    });

    // Switch back to all: re-query without the category param.
    fireEvent.mouseDown(document.querySelector('.ant-select') as HTMLElement);
    dropdown = document.querySelector('.ant-select-dropdown') as HTMLElement;
    fireEvent.click(
      within(dropdown).getByText('全部', { selector: '.ant-select-item-option-content' }),
    );
    await waitFor(() => {
      expect(getOpsProbeSummary).toHaveBeenLastCalledWith(undefined);
    });
  });
});
