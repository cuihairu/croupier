import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App as AntdApp } from 'antd';
import DevopsSessionsPanel from '../DevopsSessionsPanel';
import {
  closeDevopsSession,
  listDevopsSessions,
  openDevopsSession,
  type DevopsSessionItem,
} from '@/services/api/devopsSessions';
import { listOpsAgentsByType } from '@/services/api/ops';
import { getScope, setScope, type Scope } from '@/stores/scope';

// antd Table/Modal/cssinjs first render can exceed jest's default 5s under this machine's high load (CI is milliseconds);
// the 1s default of findBy*/waitFor is not enough either (Modal/Select portals render late via the scheduler).
jest.setTimeout(60000);
configure({ asyncUtilTimeout: 15000 });

// antd v6 auto-inserts spaces in two-CJK-char buttons ("access" / "close"); queries always use a space-tolerant regex;
// Select open relies on mouseDown (repo Certificates precedent); options are clicked from the non-hidden
// dropdown (the IncidentReports sibling helper, Select edition).
const button = (name: RegExp) => screen.findByRole('button', { name });

async function pickAgentOption(label: string) {
  fireEvent.mouseDown(await screen.findByRole('combobox'));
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

jest.mock('@/services/api/devopsSessions', () => ({
  listDevopsSessions: jest.fn(),
  openDevopsSession: jest.fn(),
  closeDevopsSession: jest.fn(),
}));
jest.mock('@/services/api/ops', () => ({
  listOpsAgentsByType: jest.fn(),
}));
// stable intl reference (after AUD-034 the component depends on intl identity via useCallback([intl]),
// a fresh object per render rebuilds the useEffect endlessly); formatMessage is a jest.fn so
// assertions target i18n key extraction (not inline hard-coding).
const mockFormatMessage = jest.fn(
  ({ defaultMessage }: { defaultMessage?: string }, values?: Record<string, unknown>) =>
    Object.entries(values || {}).reduce(
      (msg: string, [key, val]) => msg.split(`{${key}}`).join(String(val)),
      defaultMessage ?? '',
    ),
);
const mockIntl = { formatMessage: mockFormatMessage };
jest.mock('@umijs/max', () => ({
  __esModule: true,
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => mockIntl,
}));
// the terminal itself is covered by devopsTerminal.test.tsx; the panel tests only verify session orchestration.
jest.mock('../DevopsTerminal', () => ({
  __esModule: true,
  default: ({ sessionId }: { sessionId: string }) => (
    <div data-testid="devops-terminal-stub">{sessionId}</div>
  ),
}));

const mockedList = listDevopsSessions as jest.MockedFunction<typeof listDevopsSessions>;
const mockedOpen = openDevopsSession as jest.MockedFunction<typeof openDevopsSession>;
const mockedClose = closeDevopsSession as jest.MockedFunction<typeof closeDevopsSession>;
const mockedAgents = listOpsAgentsByType as jest.MockedFunction<typeof listOpsAgentsByType>;

const renderPanel = () =>
  render(
    <AntdApp>
      <DevopsSessionsPanel />
    </AntdApp>,
  );

describe('DevopsSessionsPanel', () => {
  beforeEach(() => {
    mockedList.mockReset().mockResolvedValue([]);
    mockedOpen.mockReset();
    mockedClose.mockReset().mockResolvedValue(undefined);
    mockedAgents.mockReset().mockResolvedValue({ nodes: [] } as never);
  });

  it('lists real sessions with target and protocol', async () => {
    mockedList.mockResolvedValue([
      {
        sessionId: 'sess-1',
        agentId: 'agent-a',
        operator: 'admin',
        protocol: 'ssh',
        host: '10.0.0.11',
        port: 22,
        channel: 'exec',
        createdAt: '2026-11-15 01:02:03',
      },
    ]);
    renderPanel();
    expect(await screen.findByText('sess-1')).toBeInTheDocument();
    expect(screen.getByText('10.0.0.11:22')).toBeInTheDocument();
    expect(screen.getByText('agent-a')).toBeInTheDocument();
    expect(screen.getByText('2026-11-15 01:02:03')).toBeInTheDocument();
  });

  it('shows an honest empty state instead of a fake session', async () => {
    renderPanel();
    expect(await screen.findByText('当前 scope 下没有进行中的 SSH 会话。')).toBeInTheDocument();
    expect(screen.queryByTestId('devops-terminal-stub')).not.toBeInTheDocument();
  });

  it('extracts panel strings through intl ids (AUD-034, no inline hardcode)', async () => {
    renderPanel();
    await screen.findByText('当前 scope 下没有进行中的 SSH 会话。');
    const ids = mockFormatMessage.mock.calls.map((c) => c[0]?.id);
    // the panel title / refresh / open-session / empty state / column headers / row actions all go through i18n keys, not inline strings.
    expect(ids).toContain('pages.opsAgents.sessions.title');
    expect(ids).toContain('pages.opsAgents.sessions.refresh');
    expect(ids).toContain('pages.opsAgents.sessions.open');
    expect(ids).toContain('pages.opsAgents.sessions.empty');
    expect(ids).toContain('pages.opsAgents.sessions.column.actions');
    expect(ids).toContain('pages.opsAgents.sessions.action.attach');
    expect(ids).toContain('pages.opsAgents.sessions.action.close');
  });

  it('opens a session and attaches the terminal', async () => {
    mockedAgents.mockResolvedValue({ nodes: [{ id: 'agent-a', status: 'active' }] } as never);
    mockedOpen.mockResolvedValue({
      sessionId: 'sess-2',
      agentId: 'agent-a',
      protocol: 'ssh',
      host: '10.0.0.12',
      port: 2222,
    });
    renderPanel();
    fireEvent.click(await screen.findByRole('button', { name: '开会话' }));
    await pickAgentOption('agent-a');
    fireEvent.change(await screen.findByPlaceholderText('例如 10.0.0.11'), {
      target: { value: '10.0.0.12' },
    });
    fireEvent.click(await button(/打\s?开/));
    await waitFor(() =>
      expect(mockedOpen).toHaveBeenCalledWith(
        expect.objectContaining({
          agentId: 'agent-a',
          protocol: 'ssh',
          host: '10.0.0.12',
          port: 22,
        }),
      ),
    );
    expect(await screen.findByTestId('devops-terminal-stub')).toHaveTextContent('sess-2');
  });

  it('does not open a session when the form is invalid', async () => {
    renderPanel();
    fireEvent.click(await screen.findByRole('button', { name: '开会话' }));
    fireEvent.click(await button(/打\s?开/));
    await waitFor(() => expect(screen.getByText('请输入主机')).toBeInTheDocument());
    expect(mockedOpen).not.toHaveBeenCalled();
  });

  it('closes a session through the confirm dialog and reloads', async () => {
    mockedList.mockResolvedValue([
      {
        sessionId: 'sess-3',
        agentId: 'agent-a',
        operator: 'admin',
        protocol: 'ssh',
        host: '10.0.0.13',
        port: 22,
        createdAt: '2026-11-15 02:00:00',
      },
    ]);
    renderPanel();
    fireEvent.click(await button(/关\s?闭/));
    const confirm = await screen.findByRole('button', { name: '关闭会话' });
    fireEvent.click(confirm);
    await waitFor(() => expect(mockedClose).toHaveBeenCalledWith('sess-3'));
    await waitFor(() => expect(mockedList.mock.calls.length).toBeGreaterThan(1));
  });

  // an old-scope request returning first must not overwrite the new scope's data (requestId guard).
  it('drops a stale session list response after a scope switch', async () => {
    const initial = getScope();
    const switchEnv = initial.env === 'demo-env' ? 'demo-env-b' : 'demo-env';
    const row = (id: string, host: string, at: string): DevopsSessionItem => ({
      sessionId: id,
      agentId: 'agent-a',
      operator: 'admin',
      protocol: 'ssh',
      host,
      port: 22,
      createdAt: at,
    });
    let resolveStale!: (value: DevopsSessionItem[]) => void;
    let resolveFresh!: (value: DevopsSessionItem[]) => void;
    mockedList
      .mockImplementationOnce(
        () =>
          new Promise<DevopsSessionItem[]>((resolve) => {
            resolveStale = resolve;
          }),
      )
      .mockImplementationOnce(
        () =>
          new Promise<DevopsSessionItem[]>((resolve) => {
            resolveFresh = resolve;
          }),
      )
      .mockResolvedValue([]);

    renderPanel();
    // the first fetch (mount) has been issued; switching scope triggers the second.
    await waitFor(() => expect(mockedList).toHaveBeenCalledTimes(1));
    setScope({ ...initial, env: switchEnv }, { persist: false });
    await waitFor(() => expect(mockedList).toHaveBeenCalledTimes(2));

    // the new scope's result lands first.
    resolveFresh([row('sess-fresh', '10.0.0.99', '2026-11-16 00:00:00')]);
    expect(await screen.findByText('sess-fresh')).toBeInTheDocument();
    // the old scope's request returns afterward: it must not overwrite.
    resolveStale([row('sess-stale', '10.0.0.1', '2026-11-16 01:00:00')]);
    expect(await screen.findByText('sess-fresh')).toBeInTheDocument();
    expect(screen.queryByText('sess-stale')).not.toBeInTheDocument();

    setScope({ ...initial, env: initial.env }, { persist: false });
  });

  it('shows loading on refresh while the session list request is in flight (AUD-035)', async () => {
    let resolveList!: (value: DevopsSessionItem[]) => void;
    mockedList.mockImplementationOnce(
      () =>
        new Promise<DevopsSessionItem[]>((resolve) => {
          resolveList = resolve;
        }),
    );
    renderPanel();
    const refresh = await screen.findByRole('button', { name: /刷\s?新/ });
    // the initial fetch is in flight: the refresh button shows loading (reuses the loading state; antd loading buttons do not set the disabled attribute).
    await waitFor(() => expect(refresh.className).toContain('ant-btn-loading'));
    resolveList([]);
    await waitFor(() => expect(refresh.className).not.toContain('ant-btn-loading'));
  });

  it('marks the closing row button per session id and disables other closes (AUD-035)', async () => {
    mockedList.mockResolvedValue([
      {
        sessionId: 'sess-a',
        agentId: 'agent-a',
        operator: 'admin',
        protocol: 'ssh',
        host: '10.0.0.1',
        port: 22,
        channel: 'exec',
        createdAt: '2026-11-15 01:00:00',
      },
      {
        sessionId: 'sess-b',
        agentId: 'agent-b',
        operator: 'admin',
        protocol: 'ssh',
        host: '10.0.0.2',
        port: 22,
        channel: 'exec',
        createdAt: '2026-11-15 02:00:00',
      },
    ]);
    let resolveClose!: () => void;
    mockedClose.mockImplementationOnce(
      () =>
        new Promise<void>((resolve) => {
          resolveClose = resolve;
        }),
    );
    renderPanel();
    await screen.findByText('sess-a');
    // two rows' close buttons: click the close button in the sess-a row.
    const closeButtons = await screen.findAllByRole('button', { name: /关\s?闭/ });
    fireEvent.click(closeButtons[0]);
    fireEvent.click(await screen.findByRole('button', { name: '关闭会话' }));
    await waitFor(() => expect(mockedClose).toHaveBeenCalledWith('sess-a'));
    // the sess-a row button shows loading (per-session-ID granularity); the sess-b row button is disabled (debounced).
    const rowA = screen.getByText('sess-a').closest('.ant-table-row') as HTMLElement;
    const rowB = screen.getByText('sess-b').closest('.ant-table-row') as HTMLElement;
    const btnA = within(rowA).getByRole('button', { name: /关\s?闭/ });
    const btnB = within(rowB).getByRole('button', { name: /关\s?闭/ });
    expect(btnA.className).toContain('ant-btn-loading');
    expect(btnB).toBeDisabled();
    resolveClose();
    await waitFor(() => expect(mockedList.mock.calls.length).toBeGreaterThan(1));
    // a re-render may replace the row node: re-fetch the DOM and assert loading was cleared (antd Table reuses
    // nodes by key, but node references after refresh are unreliable).
    await waitFor(() => {
      const freshRowA = within(
        screen.getByText('sess-a').closest('.ant-table-row') as HTMLElement,
      ).getByRole('button', { name: /关\s?闭/ });
      expect(freshRowA.className).not.toContain('ant-btn-loading');
    });
  });
});
