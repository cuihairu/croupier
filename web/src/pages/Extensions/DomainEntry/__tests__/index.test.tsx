/**
 * The Extensions/DomainEntry page regression (OPEN-ISSUES
 * #46 batch 4).
 *
 * After the batch-1 fix (the canonical endpoint
 * installations/:id/pages + removing the .catch silence),
 * this batch adds page-level real-rendering cases,
 * replacing the old status quo where the entry section
 * always showed Empty:
 * 1) with an installed instance -> fetch the page bindings
 *    -> the entry cards render title/route;
 * 2) no installed instance -> the Empty copy and no pages
 *    endpoint call;
 * 3) fetch failure -> a message.error toast (silently
 *    swallowed before batch 1), the page does not crash.
 */
import { configure, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import React from 'react';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@umijs/max', () => ({
  __esModule: true,
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => ({
    formatMessage: (opts: { defaultMessage?: string }) => opts.defaultMessage ?? '',
  }),
  useLocation: () => ({ pathname: '/extensions/domain/notifications' }),
  history: { push: jest.fn() },
}));

jest.mock('@ant-design/pro-components', () => ({
  PageContainer: ({ children, title }: { children?: React.ReactNode; title?: React.ReactNode }) => (
    <div>
      <h1>{title}</h1>
      {children}
    </div>
  ),
}));

jest.mock('@/services/api/extensions', () => ({
  __esModule: true,
  listExtensionInstallations: jest.fn(),
  listExtensionPages: jest.fn(),
}));

import { listExtensionInstallations, listExtensionPages } from '@/services/api/extensions';
import DomainEntryPage from '../index';

const mInstalls = jest.mocked(listExtensionInstallations);
const mPages = jest.mocked(listExtensionPages);

/** Wraps the real antd App; Probe renders before the page, swapping message.error for a spy for the page to destructure */
function renderPage() {
  const messageError = jest.fn();
  const Probe: React.FC = () => {
    const api = App.useApp();
    api.message.error = messageError;
    return null;
  };
  const utils = render(
    <App>
      <Probe />
      <DomainEntryPage />
    </App>,
  );
  return { messageError, ...utils };
}

beforeEach(() => {
  jest.clearAllMocks();
});

describe('Extensions/DomainEntry 页面（#46 批次 4）', () => {
  it('有安装实例：拉页面绑定并渲染入口卡（title + route）', async () => {
    mInstalls.mockResolvedValue({
      total: 1,
      items: [{ id: 7, extensionId: 'official.notification' } as never],
    });
    mPages.mockResolvedValue({
      items: [{ title: '通知概览', route: '/ext/notif/overview' }],
    });
    renderPage();

    expect(await screen.findByText('扩展页面入口')).toBeInTheDocument();
    expect(screen.getByText('通知概览')).toBeInTheDocument();
    expect(screen.getByText('/ext/notif/overview')).toBeInTheDocument();
    expect(mPages).toHaveBeenCalledWith(7);
  });

  it('无安装实例：Empty 引导且不调 pages 端点', async () => {
    mInstalls.mockResolvedValue({ total: 0, items: [] });
    renderPage();

    expect(
      await screen.findByText('尚未发现扩展页面绑定，请先安装扩展或完成绑定。'),
    ).toBeInTheDocument();
    expect(mPages).not.toHaveBeenCalled();
  });

  it('拉取失败：message.error 提示（不再静默吞错）且页面不崩', async () => {
    mInstalls.mockRejectedValue(new Error('boom'));
    const { messageError } = renderPage();

    // the first-screen useEffect already failed once; click "refresh" to trigger again and catch the spy
    fireEvent.click(await screen.findByRole('button', { name: '刷新' }));
    await waitFor(() => expect(messageError).toHaveBeenCalled());
    // the page structure is still there: the three action buttons
    expect(screen.getByRole('button', { name: '前往扩展商店' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '前往安装管理' })).toBeInTheDocument();
  });
});
