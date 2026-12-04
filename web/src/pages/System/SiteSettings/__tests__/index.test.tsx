/**
 * The system-settings / system-info page regression (the main tree's
 * largest zero-coverage module, 2118 lines, entry file).
 *
 * Core contract: the three configuration layers (code defaults <-
 * config file <- database override, highest) --
 * a. fields with source==='database' in sources show the database
 *    override badge + a restore button; 'config' shows follows-the-
 *    config-file; no source shows no badge.
 * b. saving goes through setSiteSetting(L3 key, the trimmed value)
 *    and re-fetches the list on success; empty/whitespace-only values
 *    are not submitted.
 * c. restore goes through clearSiteSetting(L3 key) and re-fetches on
 *    success.
 * d. load/save failures leave the page uncrashed and do not
 *    re-fetch.
 *
 * Boundary (honest): the four sub-tabs (FeatureFlags/Auth/
 * Notification/Observability) are stub-replaced this round and
 * uncovered; each one's service mock matrix is left for a separate
 * batch.
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App, ConfigProvider } from 'antd';
import SiteSettingsPage from '../index';
import type { ReactNode } from 'react';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/sites', () => ({
  fetchSiteConfig: jest.fn(),
  setSiteSetting: jest.fn(),
  clearSiteSetting: jest.fn(),
}));

jest.mock('@ant-design/pro-components', () => ({
  PageContainer: (props: { children?: ReactNode }) => <div>{props.children}</div>,
}));

jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => ({
    formatMessage: (opts: { defaultMessage?: string }, values?: Record<string, string>) => {
      let text = opts.defaultMessage ?? '';
      if (values) {
        for (const [k, v] of Object.entries(values)) text = text.replace(`{${k}}`, v);
      }
      return text;
    },
  }),
}));

// the four sub-tabs stub-replaced: antd Tabs does not mount inactive panels; the stubs are only a hermetic backstop
jest.mock('../FeatureFlagsTab', () => () => <div data-testid="tab-features" />);
jest.mock('../AuthTab', () => () => <div data-testid="tab-auth" />);
jest.mock('../NotificationTab', () => () => <div data-testid="tab-notification" />);
jest.mock('../ObservabilityTab', () => () => <div data-testid="tab-observability" />);

import { clearSiteSetting, fetchSiteConfig, setSiteSetting } from '@/services/api/sites';

const mFetch = fetchSiteConfig as jest.MockedFunction<typeof fetchSiteConfig>;
const mSet = setSiteSetting as jest.MockedFunction<typeof setSiteSetting>;
const mClear = clearSiteSetting as jest.MockedFunction<typeof clearSiteSetting>;

const baseConfig = {
  siteName: 'Croupier',
  logoUrl: '/logo.svg',
  faviconUrl: '/favicon.ico',
  description: '游戏运营平台',
  serverUrl: 'https://gm.example.com',
  taskPublicUrl: 'https://tasks.example.com',
  docsUrl: 'https://docs.example.com',
  homeContent: '欢迎接入',
  userAgreement: '协议全文示例',
  privacyPolicy: '隐私政策全文示例',
  footerCopyright: '© 2026 Croupier',
  footerIcp: '京ICP备12345678号',
};

function renderPage() {
  return render(
    <App>
      <ConfigProvider>
        <SiteSettingsPage />
      </ConfigProvider>
    </App>,
  );
}

beforeEach(() => {
  jest.clearAllMocks();
  mFetch.mockResolvedValue({ ...baseConfig });
  mSet.mockResolvedValue(undefined);
  mClear.mockResolvedValue(undefined);
});

describe('SiteSettings 系统信息', () => {
  it('加载回填表单并按来源渲染分层徽标：database→覆盖+恢复、config→跟随', async () => {
    mFetch.mockResolvedValue({
      ...baseConfig,
      sources: { 'site.name': 'database', 'footer.icp': 'config' },
    });
    renderPage();

    expect(await screen.findByDisplayValue('Croupier')).toBeInTheDocument();
    expect(screen.getByDisplayValue('/logo.svg')).toBeInTheDocument();
    expect(screen.getByDisplayValue('京ICP备12345678号')).toBeInTheDocument();

    // site.name=database: the database-override badge + the restore button
    expect(screen.getByText('数据库覆盖')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '恢复' })).toBeInTheDocument();
    // footer.icp=config: the follows-the-config-file badge, no restore button
    expect(screen.getByText('跟随配置文件')).toBeInTheDocument();
    expect(screen.getAllByRole('button', { name: '保存' })).toHaveLength(12);
    // the system-info extended fields (OPEN-ISSUES #49) backfill
    expect(screen.getByDisplayValue('https://gm.example.com')).toBeInTheDocument();
    expect(screen.getByDisplayValue('https://tasks.example.com')).toBeInTheDocument();
    expect(screen.getByDisplayValue('https://docs.example.com')).toBeInTheDocument();
    expect(screen.getByDisplayValue('欢迎接入')).toBeInTheDocument();
    expect(screen.getByDisplayValue('协议全文示例')).toBeInTheDocument();
    expect(screen.getByDisplayValue('隐私政策全文示例')).toBeInTheDocument();
  });

  it('系统信息扩展字段保存：docsUrl 提交 trim 后的值，homeContent 清空不提交', async () => {
    renderPage();
    const docs = await screen.findByDisplayValue('https://docs.example.com');
    fireEvent.change(docs, { target: { value: '  https://docs.new  ' } });
    // the fields' DOM order: siteName(0) logoUrl(1) faviconUrl(2) description(3)
    // serverUrl(4) taskPublicUrl(5) docsUrl(6)…
    fireEvent.click(screen.getAllByRole('button', { name: '保存' })[6]);
    await waitFor(() => expect(mSet).toHaveBeenCalledWith('site.docsUrl', 'https://docs.new'));
    expect(mFetch).toHaveBeenCalledTimes(2);

    // an empty value is not submitted (saveField's empty-value guard); the homeContent save button is index 7
    const home = screen.getByDisplayValue('欢迎接入');
    fireEvent.change(home, { target: { value: '   ' } });
    fireEvent.click(screen.getAllByRole('button', { name: '保存' })[7]);
    expect(mSet).not.toHaveBeenCalledWith('site.homeContent', '');
  });

  it('保存：提交 trim 后的值并重拉；空值不提交', async () => {
    renderPage();
    const input = await screen.findByDisplayValue('Croupier');
    fireEvent.change(input, { target: { value: '  新站名  ' } });
    fireEvent.click(screen.getAllByRole('button', { name: '保存' })[0]);

    await waitFor(() => expect(mSet).toHaveBeenCalledWith('site.name', '新站名'));
    // re-fetch on success (1 initial + 1 after save)
    await waitFor(() => expect(mFetch).toHaveBeenCalledTimes(2));

    // save after clearing: the empty-value guard, not submitted
    fireEvent.change(input, { target: { value: '   ' } });
    fireEvent.click(screen.getAllByRole('button', { name: '保存' })[0]);
    expect(mSet).toHaveBeenCalledTimes(1);
  });

  it('恢复：clearSiteSetting 删除覆盖并重拉', async () => {
    mFetch.mockResolvedValue({
      ...baseConfig,
      sources: { 'site.name': 'database' },
    });
    renderPage();
    fireEvent.click(await screen.findByRole('button', { name: '恢复' }));

    await waitFor(() => expect(mClear).toHaveBeenCalledWith('site.name'));
    await waitFor(() => expect(mFetch).toHaveBeenCalledTimes(2));
    expect(mSet).not.toHaveBeenCalled();
  });

  it('保存失败：页面不崩、不重拉、按钮退出 loading', async () => {
    mSet.mockRejectedValue(new Error('boom'));
    renderPage();
    const input = await screen.findByDisplayValue('Croupier');
    fireEvent.change(input, { target: { value: 'X' } });
    fireEvent.click(screen.getAllByRole('button', { name: '保存' })[0]);

    await waitFor(() => expect(mSet).toHaveBeenCalled());
    expect(screen.getAllByRole('button', { name: '保存' })[0]).not.toBeDisabled();
    expect(mFetch).toHaveBeenCalledTimes(1);
    expect(screen.getByDisplayValue('X')).toBeInTheDocument();
  });

  it('恢复失败：页面不崩、不重拉（clearSiteSetting 拒绝路径）', async () => {
    mClear.mockRejectedValue(new Error('boom'));
    mFetch.mockResolvedValue({
      ...baseConfig,
      sources: { 'site.name': 'database' },
    });
    renderPage();
    fireEvent.click(await screen.findByRole('button', { name: '恢复' }));

    await waitFor(() => expect(mClear).toHaveBeenCalledWith('site.name'));
    expect(mFetch).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('button', { name: '恢复' })).toBeInTheDocument();
  });

  it('无来源字段渲染「默认」徽标（三层最低层可见）', async () => {
    mFetch.mockResolvedValue({
      ...baseConfig,
      sources: { 'site.logoUrl': 'default' },
    });
    renderPage();
    expect(await screen.findByDisplayValue('Croupier')).toBeInTheDocument();
    expect(screen.getByText('默认')).toBeInTheDocument();
    // the default source offers no restore button
    expect(screen.queryByRole('button', { name: '恢复' })).not.toBeInTheDocument();
  });

  it('加载失败：页面仍渲染（空表单），不白屏', async () => {
    mFetch.mockRejectedValue(new Error('boom'));
    renderPage();

    await waitFor(() => expect(mFetch).toHaveBeenCalled());
    expect(screen.getByText('系统信息')).toBeInTheDocument();
    expect(screen.getAllByRole('button', { name: '保存' })).toHaveLength(12);
    expect(screen.queryByDisplayValue('Croupier')).not.toBeInTheDocument();
  });
});
