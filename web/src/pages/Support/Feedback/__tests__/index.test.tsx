/**
 * Support/Feedback page regression:
 * 1. the "hide triaged" Checkbox defaults to checked; the ProTable request
 *    passes excludeStatus='triaged';
 * 2. unchecking re-queries without excludeStatus (undefined);
 * 3. checked but a status filter selected: excludeStatus yields to status;
 * 4. keyword/category filtering + query-button parameter pass-through (the
 *    game filter only honors the global game selector);
 * 5. the create/edit ModalForm (destroyOnHidden prefill) success and failure
 *    submit paths;
 * 6. delete with a second confirmation (App.useApp modal.confirm);
 * 7. ticket conversion: new conversion success / already-converted idempotent
 *    notice / failure toast;
 * 8. list-load failure degradation (toast + empty table);
 * 9. canSupportManage=false hides the management buttons.
 */
import React from 'react';
import { render, screen, fireEvent, waitFor, configure } from '@testing-library/react';
import { App } from 'antd';
import SupportFeedbackPage from '../index';
import { useAccess } from '@umijs/max';
import {
  listFeedback,
  createFeedback,
  updateFeedback,
  deleteFeedback,
  convertFeedbackToTicket,
  type Feedback,
} from '@/services/api/support';
import { getMessage } from '@/utils/antdApp';

// ProTable re-query has an internal debounce and is slower under coverage instrumentation: relax the async-query and test-case timeouts
// (~5s per case isolated under coverage, amplified to 20s+ under full parallel load; budgeted at 40s)
configure({ asyncUtilTimeout: 5000 });
jest.setTimeout(40000);

jest.mock('@umijs/max', () => ({
  useAccess: jest.fn(),
  // same semantics as tests/setupTests.jsx: return defaultMessage; additionally handle {placeholder}
  // interpolation (real intl behavior), for asserting ICU template strings like "triaged #{ticketId}"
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
  listFeedback: jest.fn(),
  createFeedback: jest.fn(),
  updateFeedback: jest.fn(),
  deleteFeedback: jest.fn(),
  convertFeedbackToTicket: jest.fn(),
}));

// the page uses the App-context message via getMessage(); the factory closure guarantees the assertion sees the same jest.fn the component gets
jest.mock('@/utils/antdApp', () => {
  const success = jest.fn();
  const error = jest.fn();
  return {
    __esModule: true,
    getMessage: () => ({ success, error }),
  };
});

const mockedUseAccess = useAccess as unknown as jest.Mock;
const messageApi = getMessage() as unknown as { success: jest.Mock; error: jest.Mock };
const mockList = listFeedback as unknown as jest.Mock;
const mockCreate = createFeedback as unknown as jest.Mock;
const mockUpdate = updateFeedback as unknown as jest.Mock;
const mockDelete = deleteFeedback as unknown as jest.Mock;
const mockConvert = convertFeedbackToTicket as unknown as jest.Mock;

function makeRow(overrides: Partial<Feedback>): Feedback {
  return {
    id: 0,
    playerId: '',
    contact: '',
    content: '',
    category: '',
    priority: '',
    status: '',
    rating: 0,
    attach: '',
    gameId: '',
    env: '',
    reply: '',
    createdAt: '2026-09-01T10:00:00Z',
    updatedAt: '2026-09-01T11:00:00Z',
    ...overrides,
  };
}

const rowNew = makeRow({
  id: 1,
  playerId: 'p1',
  contact: 'wx',
  content: '内容一',
  category: 'bug',
  priority: 'high',
  status: 'new',
  gameId: 'demo',
  env: 'prod',
});
const rowTriaged = makeRow({
  id: 2,
  playerId: 'p2',
  contact: 'qq',
  content: '内容二',
  category: 'idea',
  priority: 'low',
  status: 'triaged',
  gameId: 'demo',
  env: 'dev',
});
// all-empty-fields row: covers the gameId/env/playerId column rendering and the ticket-conversion note fallback branch,
// updatedAt explicitly missing covers formatDateTime(row.updatedAt ?? '')'s null fallback
const rowEmpty = makeRow({
  id: 3,
  status: 'new',
  updatedAt: undefined as unknown as string,
});

function listResponse(): Awaited<ReturnType<typeof listFeedback>> {
  return {
    feedback: [rowNew, rowTriaged, rowEmpty],
    items: [rowNew, rowTriaged, rowEmpty],
    total: 3,
    page: 1,
    size: 20,
  };
}

function renderPage() {
  return render(
    <App>
      <SupportFeedbackPage />
    </App>,
  );
}

describe('SupportFeedbackPage', () => {
  beforeEach(() => {
    mockList.mockReset().mockImplementation(() => Promise.resolve(listResponse()));
    mockCreate.mockReset();
    mockUpdate.mockReset();
    mockDelete.mockReset().mockResolvedValue(undefined);
    mockConvert.mockReset();
    messageApi.success.mockClear();
    messageApi.error.mockClear();
    mockedUseAccess.mockReset().mockReturnValue({ canSupportManage: true });
  });

  it('默认渲染：隐藏已转工单默认勾选，request 带 excludeStatus=triaged', async () => {
    renderPage();
    await waitFor(() => expect(screen.getByText('p1')).toBeInTheDocument());

    expect((screen.getByRole('checkbox') as HTMLInputElement).checked).toBe(true);
    expect(mockList).toHaveBeenCalledWith({
      q: '',
      category: '',
      status: '',
      page: 1,
      size: 20,
      excludeStatus: 'triaged',
    });
    // triaged rows have the button disabled and show "triaged"; new rows can convert
    expect(screen.getByRole('button', { name: '已转工单' })).toBeDisabled();
    expect(screen.getAllByRole('button', { name: '转工单' }).length).toBe(2);
    expect(screen.getAllByRole('button', { name: '转工单' })[0]).toBeEnabled();
    // admin buttons (antd auto-inserts spaces in two-CJK-char buttons; name uses a regex)
    expect(screen.getByRole('button', { name: '新建反馈' })).toBeInTheDocument();
    expect(screen.getAllByRole('button', { name: /编\s*辑/ })).toHaveLength(3);
    expect(screen.getAllByRole('button', { name: /删\s*除/ })).toHaveLength(3);
    // the game/env columns
    expect(screen.getByText('demo/prod')).toBeInTheDocument();
    expect(screen.getByText('demo/dev')).toBeInTheDocument();
  });

  it('取消勾选「隐藏已转工单」：重查且 excludeStatus 不再传', async () => {
    renderPage();
    await waitFor(() => expect(screen.getByText('p1')).toBeInTheDocument());

    fireEvent.click(screen.getByRole('checkbox'));

    await waitFor(() =>
      expect(mockList).toHaveBeenLastCalledWith({
        q: '',
        category: '',
        status: '',
        page: 1,
        size: 20,
        excludeStatus: undefined,
      }),
    );
    expect((screen.getByRole('checkbox') as HTMLInputElement).checked).toBe(false);
  });

  it('勾选时选择状态筛选：excludeStatus 让位于 status', async () => {
    renderPage();
    await waitFor(() => expect(screen.getByText('p1')).toBeInTheDocument());

    // the page has two Selects (status filter + pagination sizeChanger): exclude the pagination one
    const statusSelect = screen
      .getAllByRole('combobox')
      .map((el) => el.closest('.ant-select') as HTMLElement)
      .find((sel) => !sel.classList.contains('ant-pagination-options-size-changer')) as HTMLElement;
    fireEvent.mouseDown(statusSelect);
    // the dropdown list renders in a body portal; virtual lists have same-role placeholders too, so locate by the real option class
    const option = await waitFor(() => {
      const el = document.querySelector('.ant-select-item-option[title="已分流"]');
      if (!el) throw new Error('状态选项未渲染');
      return el as HTMLElement;
    });
    fireEvent.click(option);

    await waitFor(() =>
      expect(mockList).toHaveBeenLastCalledWith({
        q: '',
        category: '',
        status: 'triaged',
        page: 1,
        size: 20,
        excludeStatus: undefined,
      }),
    );
  });

  it('关键词/分类筛选 + 查询按钮：参数透传', async () => {
    renderPage();
    await waitFor(() => expect(screen.getByText('p1')).toBeInTheDocument());

    fireEvent.change(screen.getByPlaceholderText('关键词'), { target: { value: 'p1' } });
    fireEvent.change(screen.getByPlaceholderText('分类'), { target: { value: 'bug' } });
    fireEvent.click(screen.getByRole('button', { name: /查\s*询/ }));

    // the page no longer provides a game filter: game ownership only honors the global game selector (the request-header scope)
    await waitFor(() =>
      expect(mockList).toHaveBeenLastCalledWith({
        q: 'p1',
        category: 'bug',
        status: '',
        page: 1,
        size: 20,
        excludeStatus: 'triaged',
      }),
    );
  });

  it('新建反馈：提交 createFeedback（含默认优先级/状态）并关闭弹窗', async () => {
    renderPage();
    await waitFor(() => expect(screen.getByText('p1')).toBeInTheDocument());

    fireEvent.click(screen.getByRole('button', { name: '新建反馈' }));
    const content = await screen.findByLabelText('内容');
    fireEvent.change(content, { target: { value: '新反馈内容' } });

    mockCreate.mockResolvedValueOnce(rowNew);
    fireEvent.click(screen.getByRole('button', { name: '确 定' }));

    await waitFor(() =>
      expect(mockCreate).toHaveBeenCalledWith(
        expect.objectContaining({ content: '新反馈内容', priority: 'normal', status: 'new' }),
      ),
    );
    // onFinish returns true: ModalForm auto-closes
    await waitFor(() =>
      expect(screen.queryByRole('button', { name: '确 定' })).not.toBeInTheDocument(),
    );
  });

  it('编辑反馈：按选中行预填（destroyOnHidden 重开不残留）并提交 updateFeedback', async () => {
    renderPage();
    await waitFor(() => expect(screen.getByText('p1')).toBeInTheDocument());

    fireEvent.click(screen.getAllByRole('button', { name: /编\s*辑/ })[0]);
    expect(await screen.findByText('编辑反馈')).toBeInTheDocument();

    const content = screen.getByLabelText('内容');
    expect((content as HTMLTextAreaElement).value).toBe('内容一');
    fireEvent.change(content, { target: { value: '内容一改' } });

    mockUpdate.mockResolvedValueOnce(rowNew);
    fireEvent.click(screen.getByRole('button', { name: '确 定' }));

    await waitFor(() =>
      expect(mockUpdate).toHaveBeenCalledWith(
        1,
        expect.objectContaining({ content: '内容一改', playerId: 'p1' }),
      ),
    );
    await waitFor(() =>
      expect(screen.queryByRole('button', { name: '确 定' })).not.toBeInTheDocument(),
    );
  });

  it('提交失败：onFinish 返回 false，弹窗保持开启', async () => {
    renderPage();
    await waitFor(() => expect(screen.getByText('p1')).toBeInTheDocument());

    fireEvent.click(screen.getByRole('button', { name: '新建反馈' }));
    fireEvent.change(await screen.findByLabelText('内容'), { target: { value: '会失败' } });
    mockCreate.mockRejectedValueOnce(new Error('create failed'));
    fireEvent.click(screen.getByRole('button', { name: '确 定' }));

    await waitFor(() => expect(mockCreate).toHaveBeenCalledTimes(1));
    expect(await screen.findByRole('button', { name: '确 定' })).toBeInTheDocument();
  });

  it('删除：二次确认（modal.confirm）后调用 deleteFeedback', async () => {
    renderPage();
    await waitFor(() => expect(screen.getByText('p1')).toBeInTheDocument());

    fireEvent.click(screen.getAllByRole('button', { name: /删\s*除/ })[0]);
    // antd confirm renders the title in both modal-title and confirm-title, appearing twice
    expect((await screen.findAllByText('删除反馈')).length).toBeGreaterThan(0);

    const okBtn = document.querySelector('.ant-modal-confirm-btns .ant-btn-primary') as HTMLElement;
    fireEvent.click(okBtn);

    await waitFor(() => expect(mockDelete).toHaveBeenCalledWith(1));
  });

  it('转工单：新转成功 / 已转过幂等提示 / 失败 toast / 空玩家ID 注「未知」', async () => {
    renderPage();
    await waitFor(() => expect(screen.getByText('p1')).toBeInTheDocument());

    mockConvert.mockResolvedValueOnce({ ticketId: 'T-9', alreadyConverted: false });
    fireEvent.click(screen.getAllByRole('button', { name: '转工单' })[0]);
    await waitFor(() => expect(messageApi.success).toHaveBeenCalledWith('已转工单 #T-9'));

    mockConvert.mockResolvedValueOnce({ ticketId: 'T-8', alreadyConverted: true });
    fireEvent.click(screen.getAllByRole('button', { name: '转工单' })[0]);
    await waitFor(() => expect(messageApi.success).toHaveBeenCalledWith('该反馈已转过工单 #T-8'));

    mockConvert.mockRejectedValueOnce(new Error('boom'));
    fireEvent.click(screen.getAllByRole('button', { name: '转工单' })[0]);
    await waitFor(() => expect(messageApi.error).toHaveBeenCalledWith('boom'));

    // all-empty-fields row (playerId empty): the ticket-conversion note falls back to "unknown"
    mockConvert.mockResolvedValueOnce({ ticketId: 'T-3', alreadyConverted: false });
    fireEvent.click(screen.getAllByRole('button', { name: '转工单' })[1]);
    await waitFor(() =>
      expect(mockConvert).toHaveBeenCalledWith(3, { note: '来源反馈#3 玩家:未知' }),
    );
  });

  it('列表加载失败：toast 错误并降级为空表', async () => {
    mockList.mockReset();
    mockList
      .mockRejectedValueOnce(new Error('load fail'))
      .mockImplementation(() => Promise.resolve(listResponse()));

    renderPage();
    await waitFor(() => expect(messageApi.error).toHaveBeenCalledWith('load fail'));
    expect(screen.queryByText('p1')).not.toBeInTheDocument();
  });

  it('列表响应缺失 feedback/total 字段：回退空数组与 0', async () => {
    mockList.mockImplementation(() =>
      Promise.resolve({} as unknown as Awaited<ReturnType<typeof listFeedback>>),
    );

    renderPage();
    await waitFor(() => expect(mockList).toHaveBeenCalledTimes(1));
    // the request returns success:true normally, but the row data falls back to empty (the antd Empty placeholder)
    await waitFor(() => expect(document.querySelector('.ant-empty')).toBeInTheDocument());
    expect(screen.queryByText('p1')).not.toBeInTheDocument();
  });

  it('useAccess 未返回权限对象：按无权限渲染（|| {} 回退）', async () => {
    mockedUseAccess.mockReturnValue(undefined);
    renderPage();
    await waitFor(() => expect(screen.getByText('p1')).toBeInTheDocument());

    expect(screen.queryByRole('button', { name: /编\s*辑/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /删\s*除/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '新建反馈' })).not.toBeInTheDocument();
  });

  it('canSupportManage=false：隐藏编辑/删除/新建按钮，转工单仍可用', async () => {
    mockedUseAccess.mockReturnValue({ canSupportManage: false });
    renderPage();
    await waitFor(() => expect(screen.getByText('p1')).toBeInTheDocument());

    expect(screen.queryByRole('button', { name: /编\s*辑/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /删\s*除/ })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '新建反馈' })).not.toBeInTheDocument();
    expect(screen.getAllByRole('button', { name: '转工单' }).length).toBe(2);
  });
});
