/**
 * The AnnouncementPopup (post-login announcement dialog)
 * regression -- OPEN-ISSUES #17.
 *
 * The backend /announcements/active +
 * /announcements/:id/dismiss have existed all along and
 * the admin side could tick the show-on-login checkbox,
 * but the frontend had zero consumers -- popup
 * announcements never actually popped (this component is
 * the fix).
 *
 * Coverage:
 * - a shouldPopup announcement pops a Modal (title/body
 *   visible); after confirm it POSTs dismiss and dequeues
 * - shouldPopup=false does not pop
 * - one already confirmed this session (the dismiss-failure
 *   fallback path) does not pop again in this session
 * - an active fetch failure stays silent (no pop, no throw)
 */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { request } from '@umijs/max';
import AnnouncementPopup from '../index';

jest.mock('@umijs/max', () => {
  const interpolate = (msg: string, values?: Record<string, unknown>): string =>
    Object.entries(values || {}).reduce(
      (acc, [key, val]) => acc.split(`{${key}}`).join(String(val)),
      msg,
    );
  return {
    request: jest.fn(),
    useIntl: () => ({
      locale: 'zh-CN',
      formatMessage: (
        { defaultMessage }: { defaultMessage: string },
        values?: Record<string, unknown>,
      ) => interpolate(defaultMessage, values),
    }),
    FormattedMessage: ({
      defaultMessage,
      values,
    }: {
      defaultMessage: string;
      values?: Record<string, unknown>;
    }) => interpolate(defaultMessage, values),
  };
});

const mockedRequest = request as unknown as jest.Mock;

const activeItem = (over: Record<string, unknown>) => ({
  id: 3,
  title: '停机维护通知',
  contentMd: '今晚 02:00 停机维护',
  audience: 'all',
  shouldPopup: true,
  ...over,
});

const respondActive = (items: Record<string, unknown>[]) => {
  mockedRequest.mockImplementation(async (url: string) => {
    if (String(url).includes('/api/v1/announcements/active')) {
      return { items };
    }
    return { dismissed: true };
  });
};

describe('AnnouncementPopup', () => {
  beforeEach(() => {
    mockedRequest.mockReset();
    sessionStorage.clear();
  });

  it('shouldPopup 公告弹窗展示，确认后调用 dismiss 并关闭', async () => {
    respondActive([activeItem({})]);
    render(<AnnouncementPopup />);
    expect(await screen.findByTestId('announcement-popup-title')).toHaveTextContent('停机维护通知');
    expect(screen.getByText('今晚 02:00 停机维护')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('announcement-popup-ack'));
    await waitFor(() =>
      expect(mockedRequest).toHaveBeenCalledWith('/api/v1/announcements/3/dismiss', {
        method: 'POST',
      }),
    );
    // after dequeuing the dialog closes (antd Modal's close animation may leave the DOM behind; assert by invisibility)
    await waitFor(() => expect(screen.getByTestId('announcement-popup-title')).not.toBeVisible());
  });

  it('contentMd 按 Markdown 渲染（粗体语法出 strong，不露星号）— #50', async () => {
    respondActive([activeItem({ contentMd: '## 维护窗口\n**02:00** 开始停机' })]);
    render(<AnnouncementPopup />);
    expect(await screen.findByTestId('announcement-popup-title')).toHaveTextContent('停机维护通知');
    // `**02:00**` renders as strong; the bare asterisks do not appear
    const strong = await screen.findByText('02:00');
    expect(strong.tagName).toBe('STRONG');
    expect(screen.queryByText('**02:00**')).not.toBeInTheDocument();
    // a ## heading renders at the heading level (in the dialog context, Title level 5 -> h5)
    expect(document.querySelector('h5')?.textContent).toContain('维护窗口');
  });

  it('多条 popup 公告逐条弹出', async () => {
    respondActive([activeItem({ id: 3, title: '第一条' }), activeItem({ id: 4, title: '第二条' })]);
    render(<AnnouncementPopup />);
    expect(await screen.findByTestId('announcement-popup-title')).toHaveTextContent('第一条');
    fireEvent.click(screen.getByTestId('announcement-popup-ack'));
    expect(await screen.findByTestId('announcement-popup-title')).toHaveTextContent('第二条');
  });

  it('shouldPopup=false 不弹窗', async () => {
    respondActive([activeItem({ shouldPopup: false })]);
    render(<AnnouncementPopup />);
    await waitFor(() => expect(mockedRequest).toHaveBeenCalled());
    expect(screen.queryByTestId('announcement-popup-title')).not.toBeInTheDocument();
  });

  it('sessionStorage 已确认的本会话不再弹（dismiss 失败兜底）', async () => {
    sessionStorage.setItem('announcement_popup_shown', JSON.stringify([3]));
    respondActive([activeItem({})]);
    render(<AnnouncementPopup />);
    await waitFor(() => expect(mockedRequest).toHaveBeenCalled());
    expect(screen.queryByTestId('announcement-popup-title')).not.toBeInTheDocument();
  });

  it('active 拉取失败保持静默', async () => {
    mockedRequest.mockRejectedValue(new Error('network down'));
    render(<AnnouncementPopup />);
    await waitFor(() => expect(mockedRequest).toHaveBeenCalled());
    expect(screen.queryByTestId('announcement-popup-title')).not.toBeInTheDocument();
  });
});
