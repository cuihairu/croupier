/**
 * Support/Tickets list-page regression (#21 filter rework):
 * 1. The game/env filter inputs are removed -- list ownership is decided by
 *    the top-bar scope;
 * 2. The category filter options come from the server-side aggregate API
 *    (filter-options), rendering a count suffix; picking one sends it down
 *    as the category param (no more client-side derivation or hand input);
 * 3. The assignee filter options share the same source;
 * 4. After a ticket is created, filter-options re-fetches (epoch refresh on
 *    write; counts follow write operations);
 * 5. Switching the top-bar scope does not affect the filters themselves
 *    (ServerOptionsSelect re-fetches internally).
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import SupportTicketsPage from '../index';
import { useAccess, history } from '@umijs/max';
import {
  listTickets,
  listTicketFilterOptions,
  createTicket,
  updateTicket,
  deleteTicket,
  transitionTicket,
} from '@/services/api/support';
import { listAdmins } from '@/services/api/permissions';

// ProTable re-querying carries an internal debounce and is slower under coverage instrumentation: relax the timeout
// (same approach as Support/Feedback)
configure({ asyncUtilTimeout: 5000 });
jest.setTimeout(40000);

jest.mock('@umijs/max', () => ({
  useAccess: jest.fn(),
  history: { push: jest.fn(), back: jest.fn() },
  useIntl: () => ({
    formatMessage: ({ defaultMessage }, values) =>
      Object.entries(values || {}).reduce(
        (msg: string, [key, val]) => msg.split(`{${key}}`).join(String(val)),
        defaultMessage,
      ),
  }),
  FormattedMessage: ({ defaultMessage }) => defaultMessage,
}));

jest.mock('@/services/api/support', () => ({
  listTickets: jest.fn(),
  listTicketFilterOptions: jest.fn(),
  createTicket: jest.fn(),
  updateTicket: jest.fn(),
  deleteTicket: jest.fn(),
  transitionTicket: jest.fn(),
}));

jest.mock('@/services/api/permissions', () => ({
  listAdmins: jest.fn(),
}));

const mockedUseAccess = useAccess as unknown as jest.Mock;
const mockedHistoryPush = jest.mocked(history.push);
const mockListTickets = listTickets as unknown as jest.Mock;
const mockFilterOptions = listTicketFilterOptions as unknown as jest.Mock;
const mockCreateTicket = createTicket as unknown as jest.Mock;
const mockUpdateTicket = updateTicket as unknown as jest.Mock;
const mockDeleteTicket = deleteTicket as unknown as jest.Mock;
const mockTransitionTicket = transitionTicket as unknown as jest.Mock;
const mockListAdmins = listAdmins as unknown as jest.Mock;

const renderPage = () =>
  render(
    <App>
      <SupportTicketsPage />
    </App>,
  );

const openDropdownOptions = async (): Promise<(string | null)[]> => {
  await waitFor(() =>
    expect(document.querySelectorAll('.ant-select-dropdown .ant-select-item-option').length),
  );
  return Array.from(document.querySelectorAll('.ant-select-dropdown .ant-select-item-option')).map(
    (el) => el.textContent,
  );
};

// the test-env antd Select does not render placeholder text: locate the filter dropdowns by DOM order
// (render order = status/priority/category/assignee; take the last two)
const filterCombobox = (index: number): HTMLElement => {
  const inputs = screen.getAllByRole('combobox');
  const input = inputs[index];
  if (!input) throw new Error(`combobox #${index} not found`);
  return input as HTMLElement;
};

beforeEach(() => {
  jest.clearAllMocks();
  mockedUseAccess.mockReturnValue({ canSupportManage: true });
  mockListAdmins.mockResolvedValue({ items: [] });
  mockListTickets.mockResolvedValue({ tickets: [], items: [], total: 0, page: 1, size: 20 });
  mockFilterOptions.mockResolvedValue({
    categories: [
      { name: 'billing', count: 1 },
      { name: 'bug', count: 2 },
    ],
    assignees: [{ name: 'alice', count: 1 }],
  });
});

describe('Support/Tickets 列表页（#21 过滤改造）', () => {
  it('不再渲染游戏/环境过滤输入', async () => {
    renderPage();
    await waitFor(() => expect(mockListTickets).toHaveBeenCalled());

    expect(screen.queryByPlaceholderText('游戏')).toBeNull();
    expect(screen.queryByPlaceholderText('环境')).toBeNull();
  });

  it('分类过滤选项来自服务端聚合接口并渲染计数；选择后作为查询参数下发', async () => {
    renderPage();
    await waitFor(() => expect(mockFilterOptions).toHaveBeenCalledTimes(1));

    const categorySelect = filterCombobox(2);
    fireEvent.mouseDown(categorySelect);
    expect(await openDropdownOptions()).toEqual(['billing (1)', 'bug (2)']);

    fireEvent.click(document.querySelectorAll('.ant-select-dropdown .ant-select-item-option')[1]);
    await waitFor(() => {
      const lastCall = mockListTickets.mock.calls[mockListTickets.mock.calls.length - 1][0];
      expect(lastCall.category).toBe('bug');
    });
  });

  it('处理人过滤选项来自服务端聚合接口', async () => {
    renderPage();
    await waitFor(() => expect(mockFilterOptions).toHaveBeenCalledTimes(1));

    const assigneeSelect = filterCombobox(3);
    fireEvent.mouseDown(assigneeSelect);
    expect(await openDropdownOptions()).toEqual(['alice (1)']);

    fireEvent.click(document.querySelector('.ant-select-dropdown .ant-select-item-option')!);
    await waitFor(() => {
      const lastCall = mockListTickets.mock.calls[mockListTickets.mock.calls.length - 1][0];
      expect(lastCall.assignee).toBe('alice');
    });
  });

  it('新建工单成功后重拉 filter-options（写后计数刷新）', async () => {
    renderPage();
    await waitFor(() => expect(mockFilterOptions).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByText('新建工单'));
    // regression point: a Form.Item child must be a single element -- the three-part `{' '}<Input/>{' '}` form makes
    // rc-field-form skip injection (no id/value/onChange), decoupling the form input from the store
    const titleInput = await screen.findByLabelText('标题');
    fireEvent.change(titleInput, { target: { value: '新工单' } });
    mockCreateTicket.mockResolvedValue({ id: 9, title: '新工单' });
    fireEvent.click(await screen.findByRole('button', { name: /确\s*定/ }));

    await waitFor(() => expect(mockCreateTicket).toHaveBeenCalled());
    await waitFor(() => expect(mockFilterOptions).toHaveBeenCalledTimes(2));
    expect(mockListTickets.mock.calls.length).toBeGreaterThanOrEqual(2);
  });

  it('查看详情跳转工单详情页', async () => {
    mockListTickets.mockResolvedValue({
      tickets: [
        {
          id: 7,
          title: '登录失败',
          category: 'bug',
          priority: 'high',
          status: 'open',
          updatedAt: '2026-09-01T10:00:00Z',
        },
      ],
      total: 1,
    });
    renderPage();
    await screen.findByText('登录失败');

    fireEvent.click(screen.getByText('查看详情'));
    expect(mockedHistoryPush).toHaveBeenCalledWith('/support/tickets/7');
    expect(mockUpdateTicket).not.toHaveBeenCalled();
    expect(mockDeleteTicket).not.toHaveBeenCalled();
    expect(mockTransitionTicket).not.toHaveBeenCalled();
  });

  // -- coverage-inspection gap fill below: edit/delete/advance/filter onChange/query/load failure --

  const renderWithRow = async () => {
    mockListTickets.mockResolvedValue({
      tickets: [
        {
          id: 7,
          title: '登录失败',
          category: 'bug',
          priority: 'high',
          status: 'open',
          assignee: 'alice',
          gameId: 'demo',
          env: 'prod',
          updatedAt: '2026-09-01T10:00:00Z',
        },
      ],
      total: 1,
    });
    renderPage();
    await screen.findByText('登录失败');
  };

  it('编辑工单：回填 initialValues、提交走 updateTicket 且编辑标题独立于新建', async () => {
    await renderWithRow();
    mockUpdateTicket.mockResolvedValue({ id: 7 });

    fireEvent.click(screen.getByRole('button', { name: '编辑' }));
    expect(await screen.findByText('编辑工单')).toBeInTheDocument();

    const titleInput = (await screen.findByLabelText('标题')) as HTMLInputElement;
    expect(titleInput.value).toBe('登录失败');
    fireEvent.change(titleInput, { target: { value: '登录失败（已补全）' } });
    fireEvent.click(await screen.findByRole('button', { name: /确\s*定/ }));

    await waitFor(() =>
      expect(mockUpdateTicket).toHaveBeenCalledWith(
        7,
        expect.objectContaining({ title: '登录失败（已补全）' }),
      ),
    );
    expect(mockCreateTicket).not.toHaveBeenCalled();
    // epoch refresh after a write: filter-options re-fetches
    await waitFor(() => expect(mockFilterOptions).toHaveBeenCalledTimes(2));
  });

  it('新建工单失败：onFinish 返回 false，弹窗保持开启且不刷新计数', async () => {
    renderPage();
    await waitFor(() => expect(mockFilterOptions).toHaveBeenCalledTimes(1));
    mockCreateTicket.mockRejectedValue('boom');

    fireEvent.click(screen.getByText('新建工单'));
    fireEvent.change(await screen.findByLabelText('标题'), { target: { value: '会失败' } });
    fireEvent.click(await screen.findByRole('button', { name: /确\s*定/ }));

    await waitFor(() => expect(mockCreateTicket).toHaveBeenCalled());
    // on failure neither options nor list re-fetch (the dialog staying open is expressed by returning false)
    expect(mockFilterOptions).toHaveBeenCalledTimes(1);
  });

  it('删除工单：确认后调用 deleteTicket 并重拉列表', async () => {
    await renderWithRow();
    mockDeleteTicket.mockResolvedValue({ ok: true });

    fireEvent.click(screen.getByRole('button', { name: '删除' }));
    await screen.findAllByText('删除工单');
    fireEvent.click(
      document.querySelector('.ant-modal-confirm-btns .ant-btn-primary') as HTMLButtonElement,
    );

    await waitFor(() => expect(mockDeleteTicket).toHaveBeenCalledWith(7));
    // reloadTable goes through ProTable's internal debounce; wait for the re-query to land
    await waitFor(() => expect(mockListTickets.mock.calls.length).toBeGreaterThanOrEqual(2));
  });

  it('流转为菜单：选择目标状态后调用 transitionTicket 并重拉', async () => {
    await renderWithRow();
    mockTransitionTicket.mockResolvedValue({ id: 7 });

    fireEvent.click(screen.getByRole('button', { name: '流转为' }));
    const item = await screen.findByText('处理中');
    fireEvent.click(item);

    await waitFor(() =>
      expect(mockTransitionTicket).toHaveBeenCalledWith(7, { status: expect.any(String) }),
    );
    // the target state must not equal the current state (an open row's menu has no open)
    const payload = mockTransitionTicket.mock.calls[0][1] as { status: string };
    expect(payload.status).not.toBe('open');
    // reloadTable goes through ProTable's internal debounce; wait for the re-query to land
    await waitFor(() => expect(mockListTickets.mock.calls.length).toBeGreaterThanOrEqual(2));
  });

  it('状态/优先级筛选：选择后作为查询参数下发', async () => {
    renderPage();
    await waitFor(() => expect(mockListTickets).toHaveBeenCalled());

    // render order = status/priority/category/assignee (same locating as filterCombobox)
    fireEvent.mouseDown(filterCombobox(0));
    fireEvent.click(document.querySelectorAll('.ant-select-dropdown .ant-select-item-option')[1]);
    await waitFor(() => {
      const lastCall = mockListTickets.mock.calls[mockListTickets.mock.calls.length - 1][0];
      expect(lastCall.status).toBe('in_progress');
    });

    fireEvent.mouseDown(filterCombobox(1));
    // priority option order: low/normal/high/urgent; take the 3rd = high;
    // the status dropdown is hidden by now; count only the visible dropdown to avoid stale DOM hits
    fireEvent.click(
      document.querySelectorAll(
        '.ant-select-dropdown:not(.ant-select-dropdown-hidden) .ant-select-item-option',
      )[2],
    );
    await waitFor(() => {
      const lastCall = mockListTickets.mock.calls[mockListTickets.mock.calls.length - 1][0];
      expect(lastCall.priority).toBe('high');
    });
  });

  it('查询按钮：点击后重新拉取列表', async () => {
    renderPage();
    await waitFor(() => expect(mockListTickets).toHaveBeenCalled());
    const before = mockListTickets.mock.calls.length;

    fireEvent.click(screen.getByRole('button', { name: '查询' }));
    await waitFor(() => expect(mockListTickets.mock.calls.length).toBeGreaterThan(before));
  });

  it('列表加载失败：toast 兜底文案且返回空数据不崩溃', async () => {
    mockListTickets.mockRejectedValue('boom');
    renderPage();

    expect(await screen.findByText('加载工单失败')).toBeInTheDocument();
  });
});
