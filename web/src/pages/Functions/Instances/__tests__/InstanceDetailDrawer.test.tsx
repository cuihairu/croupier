/**
 * The instance-detail drawer's change-history tab:
 * 1. reuses the function-detail page's VersionsTab, fetching the
 *    contract version history by the instance's functionId;
 * 2. when the drawer switches to another function's instance,
 *    VersionsTab remounts (key bound to functionId) and internal state
 *    like the page number does not linger -- otherwise after paging
 *    the previous function to page 2 it would request the new function
 *    with page 2.
 */
import React from 'react';
import { App as AntdApp } from 'antd';
import { fireEvent, render, screen, waitFor, configure } from '@testing-library/react';
import InstanceDetailDrawer from '../InstanceDetailDrawer';
import { getFunctionDetail, type FunctionInstance } from '@/services/api';
import { listContractVersions, type ContractVersionItem } from '@/services/api/functions';

configure({ asyncUtilTimeout: 5000 });
jest.setTimeout(20000);

jest.mock('@umijs/max', () => {
  const formatMessage = jest.fn(
    ({ defaultMessage }: { defaultMessage: string }, values?: Record<string, unknown>) =>
      Object.entries(values || {}).reduce(
        (msg: string, [key, val]) => msg.split(`{${key}}`).join(String(val)),
        defaultMessage,
      ),
  );
  return {
    __esModule: true,
    useIntl: () => ({ formatMessage }),
    FormattedMessage: ({ defaultMessage }: { defaultMessage: string }) => defaultMessage,
    history: { push: jest.fn() },
  };
});

jest.mock('@/services/api', () => ({
  getFunctionDetail: jest.fn(),
}));

jest.mock('@/services/api/functions', () => ({
  diffContractVersions: jest.fn(),
  getContractVersion: jest.fn(),
  getFunctionAnalytics: jest.fn(),
  // VersionsTab fetches the function-level version floor on mount (a92f2281e); a missing key in the mock raises TypeError
  getFunctionVersionFloor: jest.fn().mockResolvedValue({ minVersion: '' }),
  listContractVersions: jest.fn(),
  listFunctionWarnings: jest.fn(),
}));

jest.mock('@/services/api/executionLogs', () => ({
  getExecutionLog: jest.fn(),
  listExecutionLogs: jest.fn(),
}));

const mockGetDetail = jest.mocked(getFunctionDetail);
const mockList = jest.mocked(listContractVersions);

const makeInstance = (functionId: string): FunctionInstance => ({
  agentId: 'agent-1',
  serviceId: 'svc-1',
  addr: '10.0.0.1:19091',
  version: 'v1.0.0',
  functionId,
  status: 'running',
});

const versionRow = (seq: number): ContractVersionItem => ({
  seq,
  version: `1.0.${seq}`,
  source: 'sdk',
  changeType: 'updated',
  breaking: false,
  actor: 'admin',
  createdAt: '2026-09-19T08:00:00Z',
});

const noop = () => undefined;

beforeEach(() => {
  jest.clearAllMocks();
  mockGetDetail.mockResolvedValue({
    functionId: 'player.ban',
  } as Awaited<ReturnType<typeof getFunctionDetail>>);
});

describe('InstanceDetailDrawer 变更历史 tab', () => {
  it('点开 tab → 以实例的 functionId 拉取契约版本历史', async () => {
    mockList.mockResolvedValue({ items: [versionRow(3)], total: 1, page: 1, size: 10 });
    render(
      <AntdApp>
        <InstanceDetailDrawer
          open
          instance={makeInstance('player.ban')}
          onClose={noop}
          onOpenLogs={noop}
          onOpenDebug={noop}
        />
      </AntdApp>,
    );

    // the Tabs render only after the detail fetch completes; wait for the tab to appear before clicking
    fireEvent.click(await screen.findByText('变更历史'));
    await waitFor(() =>
      expect(mockList).toHaveBeenCalledWith('player.ban', { page: 1, pageSize: 10 }),
    );
    expect(await screen.findByText('1.0.3')).toBeInTheDocument();
  });

  it('切换到另一函数的实例 → VersionsTab 重挂载，页码不残留（以第 1 页请求新函数）', async () => {
    mockList.mockImplementation((functionId: string) =>
      functionId === 'player.ban'
        ? Promise.resolve({ items: [versionRow(3)], total: 11, page: 1, size: 10 })
        : Promise.resolve({ items: [versionRow(1)], total: 1, page: 1, size: 10 }),
    );
    const { container, rerender } = render(
      <AntdApp>
        <InstanceDetailDrawer
          open
          instance={makeInstance('player.ban')}
          onClose={noop}
          onOpenLogs={noop}
          onOpenDebug={noop}
        />
      </AntdApp>,
    );

    // the Tabs render only after the detail fetch completes; wait for the tab to appear before clicking
    fireEvent.click(await screen.findByText('变更历史'));
    await waitFor(() =>
      expect(mockList).toHaveBeenCalledWith('player.ban', { page: 1, pageSize: 10 }),
    );
    // the pager is in the DOM only after the first screen's rows render; the Drawer renders as a portal,
    // so queries must go through screen (document.body); render's container holds no drawer content
    await screen.findByText('1.0.3');

    // total=11 > pageSize=10 -> turn to page 2 (the pager li's title is the page number)
    fireEvent.click(screen.getByTitle('2'));
    await waitFor(() =>
      expect(mockList).toHaveBeenLastCalledWith('player.ban', { page: 2, pageSize: 10 }),
    );

    // switch instances without closing the drawer: during the switch the Drawer's loading skeleton unloads and remounts the content,
    // and the Tabs return to the default overview tab -- reopen the change history once the content is back.
    // asserting the behavioral contract: the new function requests page 1 (no page-number lingering; if it lingered it would request page 2).
    rerender(
      <AntdApp>
        <InstanceDetailDrawer
          open
          instance={makeInstance('player.kick')}
          onClose={noop}
          onOpenLogs={noop}
          onOpenDebug={noop}
        />
      </AntdApp>,
    );
    fireEvent.click(await screen.findByText('变更历史'));
    await waitFor(() =>
      expect(mockList).toHaveBeenLastCalledWith('player.kick', { page: 1, pageSize: 10 }),
    );
    expect(await screen.findByText('1.0.1')).toBeInTheDocument();
  });
});
