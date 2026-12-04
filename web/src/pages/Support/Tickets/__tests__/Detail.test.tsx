/** Support/Tickets/Detail regression and main-path coverage.
 * Regression points (this round's fixes, must stay guarded):
 * 1. empty comment (empty after trim) submit -> getMessage().warning and no request sent;
 * 2. the submittingCmt state controls the 'submit comment' button loading, preventing double submits;
 * 3. button disabled={!cmt.trim()}: disabled on pure-whitespace input.
 * Other main paths: detail rendering and enum fallbacks, comment attachments (image/file/bad JSON), the transition dialog, the edit dialog (ModalForm), delete confirmation, assign to me, escalate to defect, satisfaction rating, attachment upload and removal. */
import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import { useParams, history, useModel } from '@umijs/max';
import { uploadAsset } from '@/services/api/storage';
import {
  addTicketComment,
  convertTicketToBug,
  deleteTicket,
  getTicket,
  linkTicketBug,
  listTicketBugs,
  listTicketComments,
  rateTicket,
  transitionTicket,
  unlinkTicketBug,
  updateTicket,
} from '@/services/api/support';
import Detail from '../Detail';

// 27 cases share heavyweight ModalForm/Descriptions rendering and once hit the
// default 5s timeout under full parallel load (always green in isolation) - widen the per-case budget, same method as the heavy Ops/Jobs suites.
jest.setTimeout(20000);

jest.mock('@umijs/max', () => ({
  useParams: jest.fn(),
  history: { push: jest.fn(), back: jest.fn() },
  useModel: jest.fn(),
  // same semantics as tests/setupTests.jsx: returns defaultMessage;
  // plus {placeholder} interpolation (real intl behavior), for the 'ticket detail #{id}'
  // 'escalated to defect #{bugId} ...' two ICU template-string assertions
  useIntl: () => ({
    formatMessage: ({ defaultMessage }, values) =>
      Object.entries(values || {}).reduce(
        (msg: string, [key, val]) => msg.split(`{${key}}`).join(String(val)),
        defaultMessage,
      ),
  }),
  FormattedMessage: ({ defaultMessage }) => defaultMessage,
}));

const mockMessageApi = {
  success: jest.fn(),
  error: jest.fn(),
  warning: jest.fn(),
  info: jest.fn(),
};
jest.mock('@/utils/antdApp', () => ({ getMessage: () => mockMessageApi }));

jest.mock('@/services/api/support');
jest.mock('@/services/api/storage', () => ({ uploadAsset: jest.fn() }));

const mockedUseParams = jest.mocked(useParams);
const mockedUseModel = jest.mocked(useModel);
const mockedHistoryPush = jest.mocked(history.push);
const mockedHistoryBack = jest.mocked(history.back);
const mockedGetTicket = jest.mocked(getTicket);
const mockedListTicketComments = jest.mocked(listTicketComments);
const mockedAddTicketComment = jest.mocked(addTicketComment);
const mockedUpdateTicket = jest.mocked(updateTicket);
const mockedDeleteTicket = jest.mocked(deleteTicket);
const mockedConvertTicketToBug = jest.mocked(convertTicketToBug);
const mockedRateTicket = jest.mocked(rateTicket);
const mockedTransitionTicket = jest.mocked(transitionTicket);
const mockedListTicketBugs = jest.mocked(listTicketBugs);
const mockedLinkTicketBug = jest.mocked(linkTicketBug);
const mockedUnlinkTicketBug = jest.mocked(unlinkTicketBug);
const mockedUploadAsset = jest.mocked(uploadAsset);

const baseTicket = {
  id: 1,
  title: '登录失败',
  status: 'in_progress',
  priority: 'high',
  assignee: 'bob',
  tags: ['lag'],
  playerId: 'p-1',
  gameId: 'demo',
  createdAt: '2024-01-01T00:00:00Z',
  updatedAt: '2024-01-02T00:00:00Z',
  content: '无法登录',
  contact: 'wechat:x',
  env: 'prod',
  source: 'web',
};

function renderDetail() {
  return render(
    <App>
      <Detail />
    </App>,
  );
}

function cmtTextarea(): HTMLTextAreaElement {
  return screen.getByPlaceholderText('输入评论内容') as HTMLTextAreaElement;
}

function submitCmtButton(): HTMLButtonElement {
  return screen.getByRole('button', { name: '提交评论' }) as HTMLButtonElement;
}

describe('Support/Tickets/Detail', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    window.open = jest.fn();
    mockedUseParams.mockReturnValue({ id: '1' });
    mockedUseModel.mockReturnValue({ initialState: { currentUser: { name: 'alice' } } });
    mockedGetTicket.mockResolvedValue(baseTicket);
    mockedListTicketComments.mockResolvedValue({ comments: [] });
    mockedListTicketBugs.mockResolvedValue([]);
    mockedLinkTicketBug.mockResolvedValue(undefined);
    mockedUnlinkTicketBug.mockResolvedValue(undefined);
    mockedAddTicketComment.mockResolvedValue({ comments: [], items: [] });
    mockedUpdateTicket.mockResolvedValue(baseTicket);
    mockedDeleteTicket.mockResolvedValue(undefined);
    mockedTransitionTicket.mockResolvedValue({});
  });

  it('渲染工单详情：标题/状态/优先级标签与字段', async () => {
    renderDetail();
    expect(await screen.findByText('工单详情 #1')).toBeInTheDocument();
    expect(screen.getByText('登录失败')).toBeInTheDocument();
    expect(screen.getByText('处理中')).toBeInTheDocument();
    expect(screen.getByText('高')).toBeInTheDocument();
    expect(screen.getByText('bob')).toBeInTheDocument();
    expect(screen.getByText('demo/prod')).toBeInTheDocument();
    expect(screen.getByText('无法登录')).toBeInTheDocument();
    expect(mockedGetTicket).toHaveBeenCalledWith('1');
    expect(mockedListTicketComments).toHaveBeenCalledWith('1');
  });

  it('字段布局：Descriptions 行内 span 和等于列数，不触发 antd 告警（BUG-027）', async () => {
    const errSpy = jest.spyOn(console, 'error').mockImplementation(() => {});
    try {
      renderDetail();
      expect(await screen.findByText('工单详情 #1')).toBeInTheDocument();
      // wait for the 'contact info' field to really render (it is the out-of-bounds span cell)
      expect(screen.getByText('wechat:x')).toBeInTheDocument();
      const all = errSpy.mock.calls.map((c) => c.join(' ')).join('\n');
      expect(all).not.toContain('[antd: Descriptions]');
    } finally {
      errSpy.mockRestore();
    }
  });

  it('可选字段缺失时以 - 兜底；未知枚举显示原值', async () => {
    mockedGetTicket.mockResolvedValue({
      ...baseTicket,
      priority: undefined,
      assignee: undefined,
      tags: undefined,
      playerId: undefined,
      contact: undefined,
      content: undefined,
      createdAt: '',
      updatedAt: '',
      status: 'weird',
      source: undefined,
    });
    renderDetail();
    await screen.findByText('工单详情 #1');
    const dashCells = screen.getAllByText('-');
    expect(dashCells.length).toBeGreaterThanOrEqual(5);
    expect(screen.getByText('weird')).toBeInTheDocument();
  });

  it('路由无 id 时渲染空且不发请求', () => {
    mockedUseParams.mockReturnValue({});
    const { container } = renderDetail();
    expect(container.querySelector('.ant-card')).not.toBeInTheDocument();
    expect(mockedGetTicket).not.toHaveBeenCalled();
  });

  it('返回按钮调用 history.back', async () => {
    renderDetail();
    await screen.findByText('工单详情 #1');
    fireEvent.click(screen.getByRole('button', { name: '< 返回' }));
    expect(mockedHistoryBack).toHaveBeenCalled();
  });

  describe('评论列表', () => {
    it('渲染图片/文件附件；坏 JSON 与无附件评论安全降级', async () => {
      mockedListTicketComments.mockResolvedValue({
        comments: [
          {
            id: 1,
            content: '看截图',
            author: 'alice',
            createdAt: '2024-01-03T00:00:00Z',
            attach: JSON.stringify([{ name: 'shot', url: 'http://x/a.png' }]),
          },
          {
            id: 2,
            content: '日志文件',
            createdAt: '2024-01-04T00:00:00Z',
            attach: JSON.stringify([{ name: 'log', url: 'http://x/log.txt' }]),
          },
          { id: 3, content: '坏数据', attach: '{bad json' },
          { id: 4, content: '无附件内容' },
        ],
      });
      const { container } = renderDetail();
      await screen.findByText('看截图');
      const img = container.querySelector('img[src="http://x/a.png"]');
      expect(img).toBeInTheDocument();
      expect(screen.getByText('log')).toHaveAttribute('href', 'http://x/log.txt');
      expect(screen.getByText('坏数据')).toBeInTheDocument();
      expect(screen.getByText('无附件内容')).toBeInTheDocument();

      fireEvent.click(img as HTMLElement);
      expect(window.open).toHaveBeenCalledWith('http://x/a.png', '_blank');
    });

    it('C-006：非法 scheme 附件（javascript:/data:）渲染为无链接文本且不弹窗', async () => {
      mockedListTicketComments.mockResolvedValue({
        comments: [
          {
            id: 1,
            content: '恶意附件',
            author: 'alice',
            createdAt: '2024-01-03T00:00:00Z',
            attach: JSON.stringify([
              { name: 'evil-js', url: 'javascript:alert(document.cookie)' },
              { name: 'evil-data', url: 'data:image/svg+xml;base64,PHN2ZyBvbmxvYWQ9YWxlcnQoMSk+' },
              { name: 'ok-pdf', url: 'https://cdn.example.com/report.pdf' },
            ]),
          },
        ],
      });
      const { container } = renderDetail();
      await screen.findByText('恶意附件');
      // javascript:/data: render as plain text (no link surface)
      expect(screen.getByText('evil-js').tagName).toBe('SPAN');
      expect(screen.getByText('evil-data').tagName).toBe('SPAN');
      expect(container.querySelector('a[href^="javascript:"]')).toBeNull();
      expect(container.querySelector('a[href^="data:"]')).toBeNull();
      expect(container.querySelector('img[src^="data:"]')).toBeNull();
      // a legal http still links
      expect(screen.getByText('ok-pdf')).toHaveAttribute(
        'href',
        'https://cdn.example.com/report.pdf',
      );
      // no dialog triggered
      expect(window.open).not.toHaveBeenCalled();
    });
  });

  describe('提交评论（回归点）', () => {
    it('空内容（纯空白）点提交：warning 且不发请求；按钮同时处于 disabled', async () => {
      renderDetail();
      await screen.findByText('工单详情 #1');
      fireEvent.change(cmtTextarea(), { target: { value: '   ' } });
      const btn = submitCmtButton();
      expect(btn).toBeDisabled();
      expect(mockedAddTicketComment).not.toHaveBeenCalled();
      // disabled is the first line of defense (React does not dispatch synthetic clicks on disabled elements,
      // the DOM layer cannot simulate the click); call the mounted onClick directly to verify submitComment
      // 's empty-check fallback: warning and no request
      // the onClick on the DOM element's fiber is antd's internal handleClick (disabled branch
      // intercept), walk up to the business component's mounted user onClick
      const fiberKey = Object.keys(btn).find((k) => k.startsWith('__reactFiber$')) as string;
      expect(fiberKey).toBeTruthy();
      type FiberNode = {
        memoizedProps?: { onClick?: (e: unknown) => void };
        return?: FiberNode | null;
      };
      let cursor = (btn as unknown as Record<string, unknown>)[fiberKey] as FiberNode | undefined;
      let userClick: ((e: unknown) => void) | undefined;
      while (cursor) {
        const candidate = cursor.memoizedProps?.onClick;
        if (typeof candidate === 'function') userClick = candidate;
        cursor = cursor.return ?? undefined;
      }
      expect(userClick).toBeInstanceOf(Function);
      await act(async () => {
        userClick?.({
          preventDefault: () => undefined,
          stopPropagation: () => undefined,
        });
      });
      expect(mockMessageApi.warning).toHaveBeenCalledWith('评论内容不能为空');
      expect(mockedAddTicketComment).not.toHaveBeenCalled();
    });

    it('填内容提交：addTicketComment 被调、输入框清空、刷新详情', async () => {
      renderDetail();
      await screen.findByText('工单详情 #1');
      fireEvent.change(cmtTextarea(), { target: { value: 'hello' } });
      fireEvent.click(submitCmtButton());
      await waitFor(() =>
        expect(mockedAddTicketComment).toHaveBeenCalledWith('1', {
          content: 'hello',
          attach: '[]',
        }),
      );
      await waitFor(() => expect(cmtTextarea().value).toBe(''));
      // after a successful submit load() refetches detail and comments
      await waitFor(() => expect(mockedGetTicket).toHaveBeenCalledTimes(2));
    });

    it('提交中按钮 loading 且 disabled（防双击重复提交）', async () => {
      let release: () => void = () => {};
      mockedAddTicketComment.mockImplementationOnce(
        () =>
          new Promise<{ comments: []; items: [] }>((resolve) => {
            release = () => resolve({ comments: [], items: [] });
          }),
      );
      renderDetail();
      await screen.findByText('工单详情 #1');
      fireEvent.change(cmtTextarea(), { target: { value: 'slow' } });
      const btn = submitCmtButton();
      fireEvent.click(btn);
      // during loading the button's accessible name changes with the icon, switch to a DOM-ref assertion
      await waitFor(() => expect(btn.className).toContain('ant-btn-loading'));
      // antd intercepts clicks while loading: a second click during submit produces no second request
      fireEvent.click(btn);
      expect(mockedAddTicketComment).toHaveBeenCalledTimes(1);
      await act(async () => {
        release();
      });
      // exactly one request across the whole run (no double submits during the loading intercept window or after release)
      expect(mockedAddTicketComment).toHaveBeenCalledTimes(1);
    });

    it('提交失败：error 提示且输入内容保留', async () => {
      mockedAddTicketComment.mockRejectedValueOnce(new Error('网络错误'));
      renderDetail();
      await screen.findByText('工单详情 #1');
      fireEvent.change(cmtTextarea(), { target: { value: 'again' } });
      fireEvent.click(submitCmtButton());
      await waitFor(() => expect(mockMessageApi.error).toHaveBeenCalledWith('网络错误'));
      expect(cmtTextarea().value).toBe('again');
    });

    it('清空按钮重置输入与附件', async () => {
      renderDetail();
      await screen.findByText('工单详情 #1');
      fireEvent.change(cmtTextarea(), { target: { value: 'draft' } });
      fireEvent.click(screen.getByRole('button', { name: /清\s*空/ }));
      expect(cmtTextarea().value).toBe('');
    });
  });

  describe('附件上传', () => {
    function fileInput(container: HTMLElement): HTMLInputElement {
      return container.querySelector('input[type="file"]') as HTMLInputElement;
    }

    it('上传成功进入 fileList，提交评论携带附件 url', async () => {
      mockedUploadAsset.mockResolvedValueOnce({ Key: 'k1', URL: 'http://cdn/a.png' });
      const { container } = renderDetail();
      await screen.findByText('工单详情 #1');
      const file = new File(['x'], 'a.png', { type: 'image/png' });
      fireEvent.change(fileInput(container), { target: { files: [file] } });
      await waitFor(() => expect(mockedUploadAsset).toHaveBeenCalledWith(file));
      await screen.findByText('a.png');

      fireEvent.change(cmtTextarea(), { target: { value: '看图' } });
      fireEvent.click(submitCmtButton());
      await waitFor(() => expect(mockedAddTicketComment).toHaveBeenCalled());
      const payload = mockedAddTicketComment.mock.calls[0][1];
      const attach = JSON.parse(String(payload.attach)) as Array<{
        name?: string;
        url?: string;
      }>;
      expect(attach).toEqual([{ name: 'a.png', url: 'http://cdn/a.png', key: undefined }]);
    });

    it('移除附件后提交不带附件', async () => {
      mockedUploadAsset.mockResolvedValueOnce({ Key: 'k1', URL: 'http://cdn/b.png' });
      const { container } = renderDetail();
      await screen.findByText('工单详情 #1');
      fireEvent.change(fileInput(container), {
        target: { files: [new File(['x'], 'b.png', { type: 'image/png' })] },
      });
      await screen.findByText('b.png');
      fireEvent.click(container.querySelector('.anticon-delete') as HTMLElement);
      await waitFor(() => expect(screen.queryByText('b.png')).toBeNull());

      fireEvent.change(cmtTextarea(), { target: { value: 'no attach' } });
      fireEvent.click(submitCmtButton());
      await waitFor(() =>
        expect(mockedAddTicketComment).toHaveBeenCalledWith('1', {
          content: 'no attach',
          attach: '[]',
        }),
      );
    });

    it('上传失败：error 提示', async () => {
      mockedUploadAsset.mockRejectedValueOnce(new Error('存储不可用'));
      const { container } = renderDetail();
      await screen.findByText('工单详情 #1');
      fireEvent.change(fileInput(container), {
        target: { files: [new File(['x'], 'c.png', { type: 'image/png' })] },
      });
      await waitFor(() => expect(mockMessageApi.error).toHaveBeenCalledWith('存储不可用'));
    });
  });

  describe('工单流转', () => {
    it('提交流转：transitionTicket 被调、弹窗关闭、刷新详情', async () => {
      renderDetail();
      await screen.findByText('工单详情 #1');
      fireEvent.click(screen.getByRole('button', { name: /流\s*转/ }));
      const note = await screen.findByPlaceholderText('流转备注（可选）');
      fireEvent.change(note, { target: { value: '等待修复发布' } });
      fireEvent.click(screen.getByRole('button', { name: 'OK' }));
      await waitFor(() =>
        expect(mockedTransitionTicket).toHaveBeenCalledWith('1', {
          status: '',
          comment: '等待修复发布',
        }),
      );
      await waitFor(() => expect(screen.queryByPlaceholderText('选择状态')).toBeNull());
      await waitFor(() => expect(mockedGetTicket).toHaveBeenCalledTimes(2));
    });

    it('流转失败：error 提示且弹窗保持开启', async () => {
      mockedTransitionTicket.mockRejectedValueOnce(new Error('流转失败'));
      renderDetail();
      await screen.findByText('工单详情 #1');
      fireEvent.click(screen.getByRole('button', { name: /流\s*转/ }));
      await screen.findByPlaceholderText('流转备注（可选）');
      fireEvent.click(screen.getByRole('button', { name: 'OK' }));
      await waitFor(() => expect(mockMessageApi.error).toHaveBeenCalledWith('流转失败'));
      expect(screen.getByPlaceholderText('流转备注（可选）')).toBeInTheDocument();
    });
  });

  describe('编辑工单', () => {
    it('提交编辑：updateTicket 被调（已注册字段原值透传）并刷新详情', async () => {
      renderDetail();
      await screen.findByText('工单详情 #1');
      fireEvent.click(screen.getByRole('button', { name: '编辑工单' }));
      await screen.findByText('编辑工单', { selector: '.ant-modal-title' });
      // under jsdom pro-components ModalForm input values do not echo (environment limitation),
      // input interaction is unavailable; assert the submit chain here: initialValues registered-field passthrough + refresh
      fireEvent.click(screen.getByRole('button', { name: /确\s*定/ }));
      await waitFor(() =>
        expect(mockedUpdateTicket).toHaveBeenCalledWith(
          1,
          expect.objectContaining({ title: '登录失败', status: 'in_progress' }),
        ),
      );
      await waitFor(() => expect(mockedGetTicket).toHaveBeenCalledTimes(2));
    });

    it('编辑失败：error 提示', async () => {
      mockedUpdateTicket.mockRejectedValueOnce(new Error('更新失败'));
      renderDetail();
      await screen.findByText('工单详情 #1');
      fireEvent.click(screen.getByRole('button', { name: '编辑工单' }));
      await screen.findByText('编辑工单', { selector: '.ant-modal-title' });
      fireEvent.click(screen.getByRole('button', { name: /确\s*定/ }));
      await waitFor(() => expect(mockMessageApi.error).toHaveBeenCalledWith('更新失败'));
    });
  });

  describe('删除工单', () => {
    it('确认删除：deleteTicket 被调并跳转列表', async () => {
      renderDetail();
      await screen.findByText('工单详情 #1');
      fireEvent.click(screen.getByRole('button', { name: '删除工单' }));
      await screen.findByText('确定删除该工单？');
      fireEvent.click(screen.getByRole('button', { name: 'OK' }));
      await waitFor(() => expect(mockedDeleteTicket).toHaveBeenCalledWith(1));
      await waitFor(() => expect(mockedHistoryPush).toHaveBeenCalledWith('/support/tickets'));
    });
  });

  describe('指派给我', () => {
    it('指派成功：以当前用户为处理人并刷新', async () => {
      renderDetail();
      await screen.findByText('工单详情 #1');
      fireEvent.click(screen.getByRole('button', { name: '指派给我' }));
      await waitFor(() =>
        expect(mockedUpdateTicket).toHaveBeenCalledWith(1, { assignee: 'alice' }),
      );
      await waitFor(() => expect(mockMessageApi.success).toHaveBeenCalledWith('已指派给我'));
      await waitFor(() => expect(mockedGetTicket).toHaveBeenCalledTimes(2));
    });

    it('未获取到当前用户：warning 且不请求', async () => {
      mockedUseModel.mockReturnValue({ initialState: {} });
      renderDetail();
      await screen.findByText('工单详情 #1');
      fireEvent.click(screen.getByRole('button', { name: '指派给我' }));
      await waitFor(() => expect(mockMessageApi.warning).toHaveBeenCalledWith('未获取到当前用户'));
      expect(mockedUpdateTicket).not.toHaveBeenCalled();
    });

    it('指派失败：error 提示', async () => {
      mockedUpdateTicket.mockRejectedValueOnce(new Error('指派失败'));
      renderDetail();
      await screen.findByText('工单详情 #1');
      fireEvent.click(screen.getByRole('button', { name: '指派给我' }));
      await waitFor(() => expect(mockMessageApi.error).toHaveBeenCalledWith('指派失败'));
    });
  });

  describe('升级为缺陷', () => {
    it('升级成功：success 提示带缺陷号并刷新', async () => {
      mockedConvertTicketToBug.mockResolvedValueOnce({ bugId: 77 });
      renderDetail();
      await screen.findByText('工单详情 #1');
      fireEvent.click(screen.getByRole('button', { name: '升级为缺陷' }));
      await waitFor(() =>
        expect(mockedConvertTicketToBug).toHaveBeenCalledWith(1, { steps: '无法登录' }),
      );
      await waitFor(() =>
        expect(mockMessageApi.success).toHaveBeenCalledWith('已升级为缺陷 #77（研发 → 缺陷追踪）'),
      );
      await waitFor(() => expect(mockedGetTicket).toHaveBeenCalledTimes(2));
    });

    it('升级失败：error 提示', async () => {
      mockedConvertTicketToBug.mockRejectedValueOnce(new Error('升级失败'));
      renderDetail();
      await screen.findByText('工单详情 #1');
      fireEvent.click(screen.getByRole('button', { name: '升级为缺陷' }));
      await waitFor(() => expect(mockMessageApi.error).toHaveBeenCalledWith('升级失败'));
    });
  });

  describe('满意度评价', () => {
    it('非 resolved/closed 状态显示提示文案不可评价', async () => {
      renderDetail();
      await screen.findByText('工单解决/关闭后可评价');
      expect(document.querySelectorAll('.ant-rate-star').length).toBe(0);
    });

    it('resolved 工单可评价：rateTicket 被调并刷新', async () => {
      mockedGetTicket.mockResolvedValue({ ...baseTicket, status: 'resolved' });
      renderDetail();
      await screen.findByText('已解决');
      const stars = document.querySelectorAll('.ant-rate-star');
      expect(stars.length).toBe(5);
      fireEvent.click((stars[2] as HTMLElement).querySelector('span') as HTMLElement);
      await waitFor(() => expect(mockedRateTicket).toHaveBeenCalledWith(1, 3));
      await waitFor(() => expect(mockMessageApi.success).toHaveBeenCalledWith('已记录评价'));
      await waitFor(() => expect(mockedGetTicket).toHaveBeenCalledTimes(2));
    });

    it('评价失败：error 提示', async () => {
      mockedGetTicket.mockResolvedValue({ ...baseTicket, status: 'closed' });
      mockedRateTicket.mockRejectedValueOnce(new Error('评价失败'));
      renderDetail();
      await screen.findByText('已关闭');
      fireEvent.click(
        document.querySelectorAll('.ant-rate-star')[1].querySelector('span') as HTMLElement,
      );
      await waitFor(() => expect(mockMessageApi.error).toHaveBeenCalledWith('评价失败'));
    });
  });

  describe('错误 toast 兜底（catch 非 Error / 空 message 分支）', () => {
    it('非 Error 拒绝统一回退「操作失败」（升级走专属文案）', async () => {
      // each of the six operation chains' catch: the e instanceof Error false branch
      mockedUploadAsset.mockRejectedValueOnce('cdn down');
      mockedAddTicketComment.mockRejectedValueOnce('api down');
      mockedTransitionTicket.mockRejectedValueOnce('503');
      mockedUpdateTicket.mockRejectedValueOnce('edit down');
      mockedUpdateTicket.mockRejectedValueOnce('assign down');
      mockedConvertTicketToBug.mockRejectedValueOnce('boom');
      const { container } = renderDetail();
      await screen.findByText('工单详情 #1');

      fireEvent.change(container.querySelector('input[type="file"]') as HTMLInputElement, {
        target: { files: [new File(['x'], 'e.png', { type: 'image/png' })] },
      });
      await waitFor(() => expect(mockedUploadAsset).toHaveBeenCalled());

      fireEvent.change(cmtTextarea(), { target: { value: '内容' } });
      fireEvent.click(submitCmtButton());
      await waitFor(() => expect(mockedAddTicketComment).toHaveBeenCalled());

      fireEvent.click(screen.getByRole('button', { name: /流\s*转/ }));
      await screen.findByPlaceholderText('流转备注（可选）');
      fireEvent.click(screen.getByRole('button', { name: 'OK' }));
      await waitFor(() => expect(mockedTransitionTicket).toHaveBeenCalled());

      fireEvent.click(screen.getByRole('button', { name: '编辑工单' }));
      await screen.findByText('编辑工单', { selector: '.ant-modal-title' });
      fireEvent.click(screen.getByRole('button', { name: /确\s*定/ }));
      await waitFor(() => expect(mockedUpdateTicket).toHaveBeenCalledTimes(1));

      fireEvent.click(screen.getByRole('button', { name: '指派给我' }));
      await waitFor(() => expect(mockedUpdateTicket).toHaveBeenCalledTimes(2));

      fireEvent.click(screen.getByRole('button', { name: '升级为缺陷' }));
      await waitFor(() => expect(mockedConvertTicketToBug).toHaveBeenCalled());

      const errors = mockMessageApi.error.mock.calls.map((c) => c[0]);
      expect(errors.filter((m) => m === '操作失败')).toHaveLength(5);
      expect(errors).toContain('升级失败');
    });

    it('Error message 为空时回退各操作专属兜底文案', async () => {
      mockedUploadAsset.mockRejectedValueOnce(new Error(''));
      mockedAddTicketComment.mockRejectedValueOnce(new Error(''));
      mockedTransitionTicket.mockRejectedValueOnce(new Error(''));
      mockedUpdateTicket.mockRejectedValueOnce(new Error(''));
      mockedUpdateTicket.mockRejectedValueOnce(new Error(''));
      const { container } = renderDetail();
      await screen.findByText('工单详情 #1');

      fireEvent.change(container.querySelector('input[type="file"]') as HTMLInputElement, {
        target: { files: [new File(['x'], 'f.png', { type: 'image/png' })] },
      });
      await waitFor(() => expect(mockMessageApi.error).toHaveBeenCalledWith('上传失败'));

      fireEvent.change(cmtTextarea(), { target: { value: '内容' } });
      fireEvent.click(submitCmtButton());
      await waitFor(() => expect(mockMessageApi.error).toHaveBeenCalledWith('评论失败'));

      fireEvent.click(screen.getByRole('button', { name: /流\s*转/ }));
      await screen.findByPlaceholderText('流转备注（可选）');
      fireEvent.click(screen.getByRole('button', { name: 'OK' }));
      await waitFor(() => expect(mockMessageApi.error).toHaveBeenCalledWith('流转失败'));

      fireEvent.click(screen.getByRole('button', { name: '编辑工单' }));
      await screen.findByText('编辑工单', { selector: '.ant-modal-title' });
      fireEvent.click(screen.getByRole('button', { name: /确\s*定/ }));
      await waitFor(() => expect(mockMessageApi.error).toHaveBeenCalledWith('更新失败'));

      fireEvent.click(screen.getByRole('button', { name: '指派给我' }));
      await waitFor(() => expect(mockMessageApi.error).toHaveBeenCalledWith('指派失败'));
    });

    it('评价被非 Error 值拒绝时回退「评价失败」', async () => {
      mockedGetTicket.mockResolvedValue({ ...baseTicket, status: 'resolved' });
      mockedRateTicket.mockRejectedValueOnce('rate down');
      renderDetail();
      await screen.findByText('已解决');
      fireEvent.click(
        document.querySelectorAll('.ant-rate-star')[1].querySelector('span') as HTMLElement,
      );
      await waitFor(() => expect(mockMessageApi.error).toHaveBeenCalledWith('评价失败'));
    });

    it('status 缺失时状态枚举同样以 - 兜底', async () => {
      mockedGetTicket.mockResolvedValueOnce({ ...baseTicket, status: undefined });
      renderDetail();
      await screen.findByText('工单详情 #1');
      expect(screen.getAllByText('-').length).toBeGreaterThanOrEqual(1);
    });
  });

  describe('渲染兜底与取消路径（覆盖补充）', () => {
    it('未知优先级枚举：Tag 颜色回退 default、文本显示原值', async () => {
      mockedGetTicket.mockResolvedValue({ ...baseTicket, priority: 'p0-plus' });
      renderDetail();
      const tag = await screen.findByText('p0-plus');
      expect(tag.closest('.ant-tag')).not.toBeNull();
    });

    it('评论响应缺 comments 字段：回退空数组渲染不崩', async () => {
      mockedListTicketComments.mockResolvedValueOnce({
        comments: undefined,
        items: [],
      } as unknown as Awaited<ReturnType<typeof listTicketComments>>);
      renderDetail();
      await screen.findByText('工单详情 #1');
      expect(document.querySelectorAll('.ant-list-item').length).toBe(0);
    });

    it('上传成功但响应缺 URL：附件被过滤，提交评论不带附件', async () => {
      mockedUploadAsset.mockResolvedValueOnce({ Key: 'k2' } as unknown as Awaited<
        ReturnType<typeof uploadAsset>
      >);
      const { container } = renderDetail();
      await screen.findByText('工单详情 #1');
      fireEvent.change(container.querySelector('input[type="file"]') as HTMLInputElement, {
        target: { files: [new File(['x'], 'd.png', { type: 'image/png' })] },
      });
      await waitFor(() => expect(mockedUploadAsset).toHaveBeenCalled());
      await screen.findByText('d.png');

      fireEvent.change(cmtTextarea(), { target: { value: 'no url' } });
      fireEvent.click(submitCmtButton());
      await waitFor(() =>
        expect(mockedAddTicketComment).toHaveBeenCalledWith('1', {
          content: 'no url',
          attach: '[]',
        }),
      );
    });

    it('评论内容为空与附件缺名：正文渲染空串、图片 alt 与链接文本兜底 url', async () => {
      mockedListTicketComments.mockResolvedValue({
        comments: [
          {
            id: 9,
            content: '',
            createdAt: '2024-01-05T00:00:00Z',
            attach: JSON.stringify([{ url: 'http://x/noname.png' }, { url: 'http://x/doc.txt' }]),
          },
        ],
      });
      const { container } = renderDetail();
      await screen.findByText('工单详情 #1');
      const img = container.querySelector('img[src="http://x/noname.png"]') as HTMLImageElement;
      expect(img).toBeInTheDocument();
      expect(img.alt).toBe('');
      const link = screen.getByText('http://x/doc.txt');
      expect(link).toHaveAttribute('href', 'http://x/doc.txt');
    });

    it('详情未返回前：「编辑工单」被守卫拦截，「升级为缺陷」steps 兜底 undefined', async () => {
      // getTicket never resolves: ticket stays null (the Card extra operations area still renders)
      mockedGetTicket.mockImplementation(
        () => new Promise<Awaited<ReturnType<typeof getTicket>>>(() => {}),
      );
      mockedConvertTicketToBug.mockResolvedValueOnce({ bugId: '42' });
      renderDetail();

      // openEdit guard: ticket null -> direct return, the edit dialog does not open
      fireEvent.click(screen.getByRole('button', { name: '编辑工单' }));
      await act(async () => {});
      expect(screen.queryByText('编辑工单', { selector: '.ant-modal-title' })).toBeNull();

      // escalate-to-defect: ticket?.content optional-chain empty side -> steps receives undefined
      fireEvent.click(screen.getByRole('button', { name: '升级为缺陷' }));
      await waitFor(() =>
        expect(mockedConvertTicketToBug).toHaveBeenCalledWith(1, { steps: undefined }),
      );
      await waitFor(() =>
        expect(mockMessageApi.success).toHaveBeenCalledWith('已升级为缺陷 #42（研发 → 缺陷追踪）'),
      );
    });

    it('流转弹窗点 Cancel：onCancel 关闭弹窗且不发流转请求', async () => {
      renderDetail();
      await screen.findByText('工单详情 #1');
      fireEvent.click(screen.getByRole('button', { name: /流\s*转/ }));
      await screen.findByPlaceholderText('流转备注（可选）');
      fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
      // after antd Modal closes, nodes remain with display:none (destroyOnClose not set),
      // judge closure by visibility
      await waitFor(() =>
        expect(screen.getByPlaceholderText('流转备注（可选）')).not.toBeVisible(),
      );
      expect(mockedTransitionTicket).not.toHaveBeenCalled();
    });
  });

  // #25: ticket <-> defect many-to-many association (ticket side)
  describe('关联缺陷（#25）', () => {
    const linkedBugs = [
      { id: 7, title: '副本加载超时', status: 'triage', severity: 'critical', priority: 'urgent' },
      { id: 9, title: '结算金额错误', status: 'fixing', severity: 'major', priority: 'high' },
    ];

    it('渲染关联缺陷列表：摘要可点击跳转到缺陷追踪页', async () => {
      mockedListTicketBugs.mockResolvedValue(linkedBugs);
      renderDetail();
      expect(await screen.findByText('#7 副本加载超时')).toBeInTheDocument();

      fireEvent.click(screen.getByText('#9 结算金额错误'));
      expect(mockedHistoryPush).toHaveBeenCalledWith('/dev/bugs?bugId=9');
    });

    it('空关联显示占位文案', async () => {
      renderDetail();
      expect(await screen.findByText('暂无关联缺陷')).toBeInTheDocument();
    });

    it('按 ID 关联缺陷：调用 linkTicketBug 并刷新列表', async () => {
      mockedListTicketBugs.mockResolvedValueOnce([]).mockResolvedValueOnce(linkedBugs.slice(0, 1));
      renderDetail();
      await screen.findByText('暂无关联缺陷');

      const input = screen.getByPlaceholderText('缺陷 ID') as HTMLInputElement;
      fireEvent.change(input, { target: { value: '7' } });
      fireEvent.click(screen.getByRole('button', { name: '关联缺陷' }));
      await waitFor(() => expect(mockedLinkTicketBug).toHaveBeenCalledWith('1', 7));
      // after refresh the list shows the new association, the placeholder text disappears
      expect(await screen.findByText('#7 副本加载超时')).toBeInTheDocument();
      expect(screen.queryByText('暂无关联缺陷')).toBeNull();
    });

    it('解除关联：确认后调用 unlinkTicketBug 且行消失', async () => {
      mockedListTicketBugs.mockResolvedValue(linkedBugs);
      renderDetail();
      await screen.findByText('#7 副本加载超时');

      // the two rows' unlink buttons share a name, take the first row (#7); under the antd test locale the confirm key is OK
      const rows = screen.getAllByText('解除关联');
      fireEvent.click(rows[0]);
      fireEvent.click(await screen.findByRole('button', { name: 'OK' }));
      await waitFor(() => expect(mockedUnlinkTicketBug).toHaveBeenCalledWith('1', 7));
      await waitFor(() => expect(screen.queryByText('#7 副本加载超时')).toBeNull());
    });

    it('关联失败：error 提示', async () => {
      mockedLinkTicketBug.mockRejectedValueOnce(new Error('bug 不存在'));
      renderDetail();
      await screen.findByText('暂无关联缺陷');

      fireEvent.change(screen.getByPlaceholderText('缺陷 ID') as HTMLInputElement, {
        target: { value: '4242' },
      });
      fireEvent.click(screen.getByRole('button', { name: '关联缺陷' }));
      await waitFor(() => expect(mockMessageApi.error).toHaveBeenCalledWith('bug 不存在'));
    });
  });

  // #42 regression point: a Form.Item with name requires a single child element -
  // the `{' '}<Input/>{' '}` three-segment form makes rc-field-form skip injection (no id/value/onChange),
  // the input decouples from the store and required never passes (BUG-028 family). Verify the real submit payload binding.
  describe('编辑工单（#42 回归点：Form.Item 单一子元素绑定）', () => {
    it('提交载荷携带表单输入的编辑值', async () => {
      renderDetail();
      await screen.findByText('工单详情 #1');

      fireEvent.click(screen.getByRole('button', { name: '编辑工单' }));
      const titleInput = (await screen.findByLabelText('标题')) as HTMLInputElement;
      expect(titleInput.value).toBe('登录失败');
      fireEvent.change(titleInput, { target: { value: '登录失败-已改' } });
      fireEvent.click(await screen.findByRole('button', { name: /确\s*定/ }));

      await waitFor(() => expect(mockedUpdateTicket).toHaveBeenCalledTimes(1));
      const payload = mockedUpdateTicket.mock.calls[0][1] as { title?: string };
      expect(payload.title).toBe('登录失败-已改');
    });
  });
});
