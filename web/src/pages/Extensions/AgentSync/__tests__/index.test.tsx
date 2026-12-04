/**
 * The agent extension-sync debug page unit test (the
 * coverage patrol: AgentSync/index.tsx 93 lines at 0% ->
 * closure, third in the Extensions cluster's remaining
 * order).
 *
 * Locked contract: empty/whitespace-only input is blocked
 * (a warning + the service untouched), the query runs on
 * the trimmed value (getAgentSyncPayload receives the
 * normalized one), the payload is pretty-printed
 * (JSON.stringify null,2) with a missing payload falling
 * back to '{}', onPressEnter queries equivalently,
 * clearing resets both states (input + payload back to
 * the no-data copy), and the Card title and empty-state
 * copy.
 *
 * Mock conventions: services/api/extensions's
 * getAgentSyncPayload jest.mocked; @umijs/max a local
 * mock; PageContainer/antd render for real (wrapped in
 * App for message).
 *
 * Boundary (honest): runSyncQuery is try/finally with no
 * catch -- a query reject would produce an unhandled
 * rejection (current behavior, same family as the
 * InstallationDetailDrawer/openDetail patrol conclusion;
 * the component is not changed), and no fake reject
 * scenario is staged; the right wing of
 * `resp?.payload || {}` is covered via a resolve shape
 * whose payload is undefined.
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import ExtensionAgentSyncPage from '../index';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/extensions', () => ({
  getAgentSyncPayload: jest.fn(),
}));

jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => ({
    formatMessage: (opts: { defaultMessage?: string }) => opts.defaultMessage ?? '',
  }),
}));

import { getAgentSyncPayload } from '@/services/api/extensions';

const mSync = getAgentSyncPayload as jest.MockedFunction<typeof getAgentSyncPayload>;

function renderPage() {
  return render(
    <App>
      <ExtensionAgentSyncPage />
    </App>,
  );
}

function agentInput() {
  return screen.getByPlaceholderText('例如: agent-001') as HTMLInputElement;
}

beforeEach(() => {
  jest.clearAllMocks();
  mSync.mockResolvedValue({ payload: { extensions: ['chatops@1.4.0'], revision: 7 } });
});

describe('Agent 扩展同步调试页', () => {
  it('页头与初始空态：标题/副标题/Agent ID 表单/暂无数据', () => {
    renderPage();
    expect(screen.getByText('Agent 扩展同步调试')).toBeInTheDocument();
    expect(screen.getByText('查看指定 Agent 的扩展同步载荷')).toBeInTheDocument();
    expect(screen.getByText('Agent ID')).toBeInTheDocument();
    expect(screen.getByText('Payload JSON')).toBeInTheDocument();
    expect(screen.getByText('暂无数据')).toBeInTheDocument();
    expect(screen.queryByDisplayValue(/.+/s)).not.toBeInTheDocument();
  });

  it('空输入与纯空白拦截：warning + 不触达服务', async () => {
    renderPage();

    fireEvent.click(screen.getByRole('button', { name: '查询同步载荷' }));
    expect(await screen.findByText('请输入 Agent ID')).toBeInTheDocument();
    expect(mSync).not.toHaveBeenCalled();

    fireEvent.change(agentInput(), { target: { value: '   ' } });
    fireEvent.click(screen.getByRole('button', { name: '查询同步载荷' }));
    expect(await screen.findByText('请输入 Agent ID')).toBeInTheDocument();
    expect(mSync).not.toHaveBeenCalled();
  });

  it('查询主链：trim 归一 + 载荷 pretty-print 到只读 TextArea', async () => {
    renderPage();

    fireEvent.change(agentInput(), { target: { value: '  agent-001  ' } });
    fireEvent.click(screen.getByRole('button', { name: '查询同步载荷' }));

    await waitFor(() => expect(mSync).toHaveBeenCalledWith('agent-001'));
    // getByDisplayValue normalizes whitespace in the value (collapsing consecutive blanks) -- the multi-line
    // pretty JSON is asserted in its "single-space collapsed form" (pit note: a literal-newline regex does not match)
    expect(
      await screen.findByDisplayValue('{ "extensions": [ "chatops@1.4.0" ], "revision": 7 }'),
    ).toBeInTheDocument();
    expect(screen.queryByText('暂无数据')).not.toBeInTheDocument();
  });

  it('payload 缺省兜底：resp.payload undefined → {} 落 TextArea', async () => {
    mSync.mockResolvedValue({ payload: undefined } as never);
    renderPage();

    fireEvent.change(agentInput(), { target: { value: 'agent-002' } });
    fireEvent.click(screen.getByRole('button', { name: '查询同步载荷' }));

    await waitFor(() => expect(mSync).toHaveBeenCalledWith('agent-002'));
    expect(await screen.findByDisplayValue(/^\{\}$/)).toBeInTheDocument();
  });

  it('onPressEnter 等价查询', async () => {
    renderPage();

    fireEvent.change(agentInput(), { target: { value: 'agent-003' } });
    fireEvent.keyDown(agentInput(), { key: 'Enter' });

    await waitFor(() => expect(mSync).toHaveBeenCalledWith('agent-003'));
  });

  it('清空：输入与载荷双复位', async () => {
    renderPage();

    fireEvent.change(agentInput(), { target: { value: 'agent-001' } });
    fireEvent.click(screen.getByRole('button', { name: '查询同步载荷' }));
    await waitFor(() => expect(mSync).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '清空' }));
    expect(agentInput().value).toBe('');
    expect(screen.getByText('暂无数据')).toBeInTheDocument();
  });
});
