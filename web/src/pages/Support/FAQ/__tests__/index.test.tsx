/**
 * The Support/FAQ list page regression (#22 category filter options
 * server-side):
 * 1. the category filter is no longer a free-text input; options come
 *    from the server-side aggregate API (GET /api/v1/faqs/categories),
 *    rendering count suffixes, and a selection is sent down as the
 *    category query param (not derived client-side from the currently
 *    filtered list);
 * 2. after a create/edit save succeeds the category options re-fetch (an
 *    epoch refresh after write, counts updating with the write);
 * 3. the dialog form's Form.Item child is a single element -- a
 *    regression against the historic defect where `{' '}` whitespace
 *    children made rc-field-form skip injection (value/onChange
 *    decoupled).
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import SupportFAQPage from '../index';
import { useAccess } from '@umijs/max';
import {
  listFAQ,
  listFAQCategories,
  createFAQ,
  updateFAQ,
  deleteFAQ,
} from '@/services/api/support';

// ProTable re-queries carry an internal debounce, slower under coverage instrumentation: relaxed timeout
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
  listFAQ: jest.fn(),
  listFAQCategories: jest.fn(),
  createFAQ: jest.fn(),
  updateFAQ: jest.fn(),
  deleteFAQ: jest.fn(),
}));

const mockedUseAccess = useAccess as unknown as jest.Mock;
const mockListFAQ = listFAQ as unknown as jest.Mock;
const mockCategories = listFAQCategories as unknown as jest.Mock;
const mockCreateFAQ = createFAQ as unknown as jest.Mock;
const mockUpdateFAQ = updateFAQ as unknown as jest.Mock;
const mockDeleteFAQ = deleteFAQ as unknown as jest.Mock;

const renderPage = () =>
  render(
    <App>
      <SupportFAQPage />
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

// under test the antd Select renders no placeholder text: locate the filter-area dropdown by DOM order
// (render order = category filter -> pageSize switcher; take the first)
const categoryCombobox = (): HTMLElement => {
  const inputs = screen.getAllByRole('combobox');
  const input = inputs[0];
  if (!input) throw new Error('category combobox not found');
  return input as HTMLElement;
};

beforeEach(() => {
  jest.clearAllMocks();
  mockedUseAccess.mockReturnValue({ canSupportManage: true });
  mockListFAQ.mockResolvedValue({ faq: [], items: [], total: 0 });
  mockCategories.mockResolvedValue([
    { name: 'general', count: 5 },
    { name: 'technical', count: 2 },
  ]);
});

describe('Support/FAQ 列表页（#22 分类过滤选项服务端化）', () => {
  it('分类过滤不再是自由文本输入', async () => {
    renderPage();
    await waitFor(() => expect(mockListFAQ).toHaveBeenCalled());

    // the old <Input placeholder="category"> is gone (the placeholder no longer exists as an input)
    expect(screen.queryByPlaceholderText('分类')).toBeNull();
  });

  it('分类选项来自服务端聚合接口并渲染计数；选择后作为查询参数下发', async () => {
    renderPage();
    await waitFor(() => expect(mockCategories).toHaveBeenCalledTimes(1));

    fireEvent.mouseDown(categoryCombobox());
    expect(await openDropdownOptions()).toEqual(['general (5)', 'technical (2)']);

    fireEvent.click(document.querySelectorAll('.ant-select-dropdown .ant-select-item-option')[0]);
    await waitFor(() => {
      const lastCall = mockListFAQ.mock.calls[mockListFAQ.mock.calls.length - 1][0];
      expect(lastCall.category).toBe('general');
    });
  });

  it('新建 FAQ 成功后重拉分类选项（写后计数刷新），且表单控件已绑定 store', async () => {
    renderPage();
    await waitFor(() => expect(mockCategories).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByText('新建 FAQ'));
    // the regression point: a Form.Item child must be a single element -- a `{' '}<Input/>{' '}` three-part child makes
    // rc-field-form skip injection (no id/value/onChange), decoupling the form input from the store
    const questionInput = await screen.findByLabelText('问题');
    fireEvent.change(questionInput, { target: { value: '如何退款？' } });
    const answerInput = await screen.findByLabelText('答案');
    fireEvent.change(answerInput, { target: { value: '联系客服。' } });
    mockCreateFAQ.mockResolvedValue({ id: 3 });
    fireEvent.click(await screen.findByRole('button', { name: /确\s*定/ }));

    await waitFor(() =>
      expect(mockCreateFAQ).toHaveBeenCalledWith(
        expect.objectContaining({ question: '如何退款？', answer: '联系客服。' }),
      ),
    );
    await waitFor(() => expect(mockCategories).toHaveBeenCalledTimes(2));
    expect(mockListFAQ.mock.calls.length).toBeGreaterThanOrEqual(2);
  });

  it('编辑既有 FAQ 走 updateFAQ 而非 createFAQ', async () => {
    mockListFAQ.mockResolvedValue({
      faq: [{ id: 8, question: '旧问题', answer: '旧答案', category: 'general' }],
      total: 1,
    });
    renderPage();
    await screen.findByText('旧问题');

    fireEvent.click(screen.getByText('编辑'));
    const questionInput = await screen.findByLabelText('问题');
    expect(questionInput).toHaveValue('旧问题');
    fireEvent.change(questionInput, { target: { value: '新问题' } });
    mockUpdateFAQ.mockResolvedValue({ id: 8 });
    fireEvent.click(await screen.findByRole('button', { name: /确\s*定/ }));

    await waitFor(() =>
      expect(mockUpdateFAQ).toHaveBeenCalledWith(
        8,
        expect.objectContaining({ question: '新问题' }),
      ),
    );
    expect(mockCreateFAQ).not.toHaveBeenCalled();
  });

  // -- coverage-inspection gaps filled below: delete / keyword and visibility filters / query / load failure / create failure --

  it('创建 FAQ 失败：onFinish 返回 false，弹窗保持开启且不重拉分类选项', async () => {
    renderPage();
    await waitFor(() => expect(mockCategories).toHaveBeenCalledTimes(1));
    mockCreateFAQ.mockRejectedValue('boom');

    fireEvent.click(screen.getByText('新建 FAQ'));
    fireEvent.change(await screen.findByLabelText('问题'), { target: { value: '会失败' } });
    fireEvent.change(await screen.findByLabelText('答案'), { target: { value: '答案' } });
    fireEvent.click(await screen.findByRole('button', { name: /确\s*定/ }));

    await waitFor(() => expect(mockCreateFAQ).toHaveBeenCalled());
    expect(mockCategories).toHaveBeenCalledTimes(1);
  });

  it('删除 FAQ：确认后调用 deleteFAQ 并重拉列表', async () => {
    mockListFAQ.mockResolvedValue({
      faq: [{ id: 8, question: '旧问题', answer: '旧答案', category: 'general' }],
      total: 1,
    });
    renderPage();
    await screen.findByText('旧问题');
    mockDeleteFAQ.mockResolvedValue({ ok: true });

    fireEvent.click(screen.getByText('删除'));
    await screen.findAllByText('删除 FAQ');
    fireEvent.click(
      document.querySelector('.ant-modal-confirm-btns .ant-btn-primary') as HTMLButtonElement,
    );

    await waitFor(() => expect(mockDeleteFAQ).toHaveBeenCalledWith(8));
    await waitFor(() => expect(mockListFAQ.mock.calls.length).toBeGreaterThanOrEqual(2));
  });

  it('关键词与可见性筛选：输入后作为查询参数下发', async () => {
    renderPage();
    await waitFor(() => expect(mockListFAQ).toHaveBeenCalled());

    fireEvent.change(screen.getByPlaceholderText('关键词'), { target: { value: '退款' } });
    await waitFor(() => {
      const lastCall = mockListFAQ.mock.calls[mockListFAQ.mock.calls.length - 1][0];
      expect(lastCall.q).toBe('退款');
    });

    // visibility moved from free text to a dropdown (visible/hidden), guarding against arbitrary strings;
    // under test the antd Select renders no placeholder text; locate by combobox order
    // (render order = category/visibility; take the 2nd)
    const comboboxes = screen.getAllByRole('combobox');
    fireEvent.mouseDown(comboboxes[1]);
    fireEvent.click(
      document.querySelectorAll(
        '.ant-select-dropdown:not(.ant-select-dropdown-hidden) .ant-select-item-option',
      )[0],
    );
    await waitFor(() => {
      const lastCall = mockListFAQ.mock.calls[mockListFAQ.mock.calls.length - 1][0];
      expect(lastCall.visible).toBe('true');
    });
  });

  it('查询按钮：点击后重新拉取列表', async () => {
    renderPage();
    await waitFor(() => expect(mockListFAQ).toHaveBeenCalled());
    const before = mockListFAQ.mock.calls.length;

    fireEvent.click(screen.getByRole('button', { name: '查询' }));
    await waitFor(() => expect(mockListFAQ.mock.calls.length).toBeGreaterThan(before));
  });

  it('列表加载失败：toast 兜底文案且返回空数据不崩溃', async () => {
    mockListFAQ.mockRejectedValue('boom');
    renderPage();

    expect(await screen.findByText('加载 FAQ 失败')).toBeInTheDocument();
  });
});
