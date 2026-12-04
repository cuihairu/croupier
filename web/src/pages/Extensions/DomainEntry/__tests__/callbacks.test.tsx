/**
 * The Extensions/DomainEntry callbacks-and-dispatch
 * residual unit test (the coverage patrol: the Extensions
 * cluster's seventh remaining batch, index.tsx funcs from
 * 50% -> closure).
 *
 * Completes the face untouched by the existing
 * index.test.tsx (#46 batch 4):
 * 1) the three true wings of resolveDomainMeta -- the
 *    domain meta dispatch (title/subtitle/extension ID
 *    Tag) for pathnames containing /approvals, /alerts,
 *    /backups; the missing wing is covered by the existing
 *    file;
 * 2) the two navigation callbacks -- the history.push
 *    targets of the go-to-store and go-to-installations
 *    entries;
 * 3) the refresh button's onClick={load} re-entering the
 *    load chain;
 * 4) the fallback wing of the pages map -- title
 *    defaulting to `Page ${idx+1}` and route defaulting to
 *    '-';
 * 5) the two wings of the installed-instances Tag color
 *    (>0 green/blue).
 *
 * Mock conventions: isomorphic with the existing file (an
 * @umijs/pro-components stub, the two services functions
 * mocked, wrapped in App); useLocation is injected via
 * globalThis.__pathname for per-case switching (the
 * jest.mock factory is hoisted; closure variables would
 * hit TDZ).
 *
 * Boundary (honest): after this file merges with
 * index.test.tsx, index.tsx has no unreachable branches
 * (the full try/catch/finally chain of load is already
 * covered by the existing failure cases).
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
  useLocation: () => ({
    pathname:
      ((globalThis as Record<string, unknown>).__pathname as string | undefined) ??
      '/extensions/domain/notifications',
  }),
  history: { push: jest.fn() },
}));

jest.mock('@ant-design/pro-components', () => ({
  PageContainer: ({
    children,
    title,
    subTitle,
  }: {
    children?: React.ReactNode;
    title?: React.ReactNode;
    subTitle?: React.ReactNode;
  }) => (
    <div>
      <h1>{title}</h1>
      <p>{subTitle}</p>
      {children}
    </div>
  ),
}));

jest.mock('@/services/api/extensions', () => ({
  __esModule: true,
  listExtensionInstallations: jest.fn(),
  listExtensionPages: jest.fn(),
}));

import { history } from '@umijs/max';
import { listExtensionInstallations, listExtensionPages } from '@/services/api/extensions';
import DomainEntryPage from '../index';

const mInstalls = jest.mocked(listExtensionInstallations);
const mPages = jest.mocked(listExtensionPages);
const mPush = history.push as jest.Mock;

function setPathname(p: string) {
  (globalThis as Record<string, unknown>).__pathname = p;
}

function renderPage() {
  return render(
    <App>
      <DomainEntryPage />
    </App>,
  );
}

beforeEach(() => {
  jest.clearAllMocks();
  delete (globalThis as Record<string, unknown>).__pathname;
  mInstalls.mockResolvedValue({ total: 0, items: [] });
});

describe('DomainEntry resolveDomainMeta 分派翼', () => {
  it.each([
    ['/approvals', '审批中心（扩展化）', 'official.approval'],
    ['/alerts', '告警中心（扩展化）', 'official.alerting'],
    ['/backups', '备份管理（扩展化）', 'official.backup-advanced'],
    ['/notifications', '通知中心（扩展化）', 'official.notification'],
  ])('pathname 含 %s → 标题 + 扩展 ID Tag', async (frag, title, extId) => {
    setPathname(`/extensions/domain${frag}`);
    renderPage();

    expect(await screen.findByText(title)).toBeInTheDocument();
    expect(await screen.findByText(`扩展: ${extId}`)).toBeInTheDocument();
    expect(mInstalls).toHaveBeenCalledWith(expect.objectContaining({ extensionId: extId }));
  });
});

describe('DomainEntry 导航与刷新回调', () => {
  it('点「前往扩展商店」/「前往安装管理」→ history.push 对应路由', async () => {
    renderPage();
    await screen.findByText('尚未发现扩展页面绑定，请先安装扩展或完成绑定。');

    fireEvent.click(screen.getByRole('button', { name: '前往扩展商店' }));
    expect(mPush).toHaveBeenCalledWith('/system/extensions/store');

    fireEvent.click(screen.getByRole('button', { name: '前往安装管理' }));
    expect(mPush).toHaveBeenCalledWith('/system/extensions/installations');
  });

  it('点「刷新」→ load 再入：installations 再次拉取', async () => {
    renderPage();
    await waitFor(() => expect(mInstalls).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: '刷新' }));
    await waitFor(() => expect(mInstalls).toHaveBeenCalledTimes(2));
    expect(mPush).not.toHaveBeenCalled();
  });
});

describe('DomainEntry pages fallback 翼与 Tag 颜色', () => {
  it('title/route 缺省回退：Page 序号 + ' - '；有实例时 Tag green/blue', async () => {
    mInstalls.mockResolvedValue({
      total: 2,
      items: [{ id: 7, extensionId: 'official.notification' } as never],
    });
    mPages.mockResolvedValue({
      items: [{ title: '通知概览', route: '/ext/notif/overview' }, {}],
    });
    renderPage();

    expect(await screen.findByText('通知概览')).toBeInTheDocument();
    expect(screen.getByText('/ext/notif/overview')).toBeInTheDocument();
    // an item missing title/route -> `Page ${idx+1}` and '-'
    expect(screen.getByText('Page 2')).toBeInTheDocument();
    expect(screen.getByText('-')).toBeInTheDocument();
    expect(mPages).toHaveBeenCalledWith(7);

    // the installedCount > 0 double-Tag coloring wing
    expect(document.querySelector('.ant-tag-green')).not.toBeNull();
    expect(document.querySelector('.ant-tag-blue')).not.toBeNull();
  });

  it('pagesResp.items 缺省 → `|| []` 右翼回空态', async () => {
    mInstalls.mockResolvedValue({
      total: 1,
      items: [{ id: 7, extensionId: 'official.notification' } as never],
    });
    mPages.mockResolvedValue({} as never);
    renderPage();

    expect(
      await screen.findByText('尚未发现扩展页面绑定，请先安装扩展或完成绑定。'),
    ).toBeInTheDocument();
  });
});
