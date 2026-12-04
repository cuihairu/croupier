/**
 * The extension events drawer unit test (coverage inspection:
 * EventsDrawer.tsx 286 lines 0% -> closed, first in the Extensions
 * cluster's remaining order).
 *
 * Locked contracts: the drawer title (displayName falls back to
 * extensionId), the overview's three items (the event total copy,
 * the level/keyword chips), the table column render matrix (time
 * formatUnix second/millisecond auto-adaptation, the empty payload
 * fallback '-'), the no-installation guard (no request + the default
 * empty-state copy), keyword/level filtering (trimmed payload, the
 * Alert stating the effective conditions single/combined, the
 * filtered empty-state copy switch, the clear-filters two-state reset
 * + the button disable gate), switching the installation resets
 * filters and re-fetches by the new id, the request-failure silent
 * arm (success:false raises no error), and the closed state neither
 * mounts content nor fetches.
 *
 * Mock conventions: services/api/extensions' listExtensionEvents
 * jest.mocked; adapter / formatUnix / SummaryOverview / ProTable use
 * the real implementations; the @umijs/max local mock (same as
 * index.test). Filter assertions always anchor the last call -- the
 * open-effect's reload and the first-mount request get merged by
 * ProTable's internal abort, so call counts are not deterministic.
 *
 * Boundary (honest): no unreachable branches -- the `kw?.trim() ||
 * undefined` left arm (kw is always a string) and the
 * `installation?.id` undefined arm are already covered by the guard
 * cases.
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import EventsDrawer from '../EventsDrawer';
import type { ExtensionEventItem, ExtensionInstallationItem } from '@/services/api/extensions';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/extensions', () => ({
  listExtensionEvents: jest.fn(),
}));

jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => ({
    formatMessage: (opts: { defaultMessage?: string }) => opts.defaultMessage ?? '',
  }),
}));

import { listExtensionEvents } from '@/services/api/extensions';

const mEvents = listExtensionEvents as jest.MockedFunction<typeof listExtensionEvents>;

const installation: ExtensionInstallationItem = {
  id: 7,
  installationKey: 'chatops-demo',
  extensionId: 'chatops',
  displayName: 'ChatOps',
  releaseVersion: '1.4.0',
  scopeType: 'game',
  scopeId: 'demo',
  targetType: 'agent',
  targetId: 'agent-1',
  status: 'running',
  desiredState: 'active',
  enabled: true,
  healthStatus: 'healthy',
  lastError: '',
  updatedAt: 1727500000,
};

const ev1: ExtensionEventItem = {
  eventType: 'install.succeeded',
  level: 'info',
  message: '安装成功',
  payload: '{"version":"1.4.0"}',
  createdBy: 'admin',
  createdAt: 1727500000, // seconds
};
const ev2: ExtensionEventItem = {
  eventType: 'health.failed',
  level: 'error',
  message: '健康检查失败',
  payload: '',
  createdBy: 'system',
  createdAt: 2727500000123, // milliseconds (>1e12 used directly)
};

function renderDrawer(props?: Partial<React.ComponentProps<typeof EventsDrawer>>) {
  return render(<EventsDrawer open installation={installation} onClose={jest.fn()} {...props} />);
}

/** The keyword input */
function keywordInput() {
  return screen.getByPlaceholderText('筛选事件/内容/操作者') as HTMLInputElement;
}

/** The level dropdown: antd6's Select has no stable placeholder shape
 * (span/input varies by version); anchor the drawer's first
 * .ant-select instead -- in DOM order the toolbar's Space precedes
 * the table pager's size changer, so the first one is the level
 * filter */
function levelSelectRoot() {
  const drawer = document.querySelector('.ant-drawer') as HTMLElement;
  expect(drawer).not.toBeNull();
  return drawer.querySelector('.ant-select') as HTMLElement;
}

/** Pick an option in the level dropdown (visible option rows have no role; click the content so it bubbles) */
async function pickLevel(label: string) {
  fireEvent.mouseDown(levelSelectRoot());
  const dropdown = document.querySelector('.ant-select-dropdown') as HTMLElement;
  expect(dropdown).not.toBeNull();
  fireEvent.click(
    within(dropdown).getByText(label, { selector: '.ant-select-item-option-content' }),
  );
}

beforeEach(() => {
  jest.clearAllMocks();
  mEvents.mockResolvedValue({ items: [ev1, ev2], total: 2 });
});

describe('扩展事件抽屉 首拉与渲染矩阵', () => {
  it('标题/概览三项/六列矩阵（formatUnix 秒与毫秒、payload 空 -）、request 载荷', async () => {
    renderDrawer();

    expect(await screen.findByText('install.succeeded')).toBeInTheDocument();
    expect(screen.getByText('扩展事件: ChatOps (#7)')).toBeInTheDocument();

    // the overview's three items: the total copy syncs after the request succeeds + the two unfiltered chips
    expect(screen.getByText('事件 2')).toBeInTheDocument();
    expect(screen.getByText('全部级别')).toBeInTheDocument();
    expect(screen.getByText('未设置关键词')).toBeInTheDocument();

    // the column matrix: time (computed with the component's same-process toLocaleString; seconds x1000 / milliseconds used directly)
    expect(screen.getByText(new Date(1727500000 * 1000).toLocaleString())).toBeInTheDocument();
    expect(screen.getByText(new Date(2727500000123).toLocaleString())).toBeInTheDocument();
    expect(screen.getByText('info')).toBeInTheDocument();
    expect(screen.getByText('error')).toBeInTheDocument();
    expect(screen.getByText('安装成功')).toBeInTheDocument();
    expect(screen.getByText('健康检查失败')).toBeInTheDocument();
    expect(screen.getByText('{"version":"1.4.0"}')).toBeInTheDocument();
    expect(screen.getByText('-')).toBeInTheDocument(); // ev2's payload is empty
    expect(screen.getByText('admin')).toBeInTheDocument();
    expect(screen.getByText('system')).toBeInTheDocument();

    await waitFor(() =>
      expect(mEvents).toHaveBeenLastCalledWith(
        7,
        expect.objectContaining({ level: undefined, keyword: undefined, page: 1, pageSize: 10 }),
      ),
    );
  });

  it('displayName 空 → 标题兜底 extensionId', async () => {
    mEvents.mockResolvedValue({ items: [], total: 0 });
    renderDrawer({ installation: { ...installation, displayName: '' } });
    expect(await screen.findByText('扩展事件: chatops (#7)')).toBeInTheDocument();
  });

  it('无安装实例守卫：不发请求 + 默认空态文案（非筛选态）', async () => {
    renderDrawer({ installation: null });
    expect(
      await screen.findByText('暂时没有事件数据，后续有安装动作后会显示在这里。'),
    ).toBeInTheDocument();
    await new Promise((r) => setTimeout(r, 30));
    expect(mEvents).not.toHaveBeenCalled();
  });

  it('request 失败静默翼：success:false 不弹错、总数落零', async () => {
    mEvents.mockRejectedValue(new Error('events down'));
    renderDrawer();
    await waitFor(() => expect(mEvents).toHaveBeenCalled());
    expect(
      await screen.findByText('暂时没有事件数据，后续有安装动作后会显示在这里。'),
    ).toBeInTheDocument();
    expect(screen.getByText('事件 0')).toBeInTheDocument();
  });

  it('关闭态：抽屉内容不挂载、不发起请求', async () => {
    renderDrawer({ open: false, installation: null });
    expect(screen.queryByText('事件筛选')).not.toBeInTheDocument();
    await new Promise((r) => setTimeout(r, 20));
    expect(mEvents).not.toHaveBeenCalled();
  });
});

describe('扩展事件抽屉 筛选', () => {
  it('关键词输入 → trim 载荷 + Alert 单条件拼接', async () => {
    renderDrawer();
    await screen.findByText('install.succeeded');

    fireEvent.change(keywordInput(), { target: { value: '  install  ' } });
    await waitFor(() =>
      expect(mEvents).toHaveBeenLastCalledWith(7, expect.objectContaining({ keyword: 'install' })),
    );
    expect(screen.getByText('当前正在查看筛选后的事件范围')).toBeInTheDocument();
    expect(screen.getByText('已生效条件：关键词 install')).toBeInTheDocument();
    expect(screen.getByText('关键词 install')).toBeInTheDocument();
  });

  it('级别下拉 → level 载荷 + 筛选态空态文案切换', async () => {
    mEvents.mockResolvedValue({ items: [], total: 0 });
    renderDrawer();
    await screen.findByText('未设置关键词');

    await pickLevel('error');
    await waitFor(() =>
      expect(mEvents).toHaveBeenLastCalledWith(7, expect.objectContaining({ level: 'error' })),
    );
    expect(
      await screen.findByText('当前筛选条件下没有匹配事件，请调整筛选后重试。'),
    ).toBeInTheDocument();
    expect(screen.getByText('已生效条件：级别 error')).toBeInTheDocument();
    expect(screen.getByText('级别 error')).toBeInTheDocument();
  });

  it('关键词 + 级别组合：Alert 以 / 拼接；清空筛选双态复位 + 按钮回禁用', async () => {
    renderDrawer();
    await screen.findByText('install.succeeded');

    fireEvent.change(keywordInput(), { target: { value: 'health' } });
    await waitFor(() =>
      expect(mEvents).toHaveBeenLastCalledWith(7, expect.objectContaining({ keyword: 'health' })),
    );
    await pickLevel('warn');
    await waitFor(() =>
      expect(mEvents).toHaveBeenLastCalledWith(7, expect.objectContaining({ level: 'warn' })),
    );
    expect(screen.getByText('已生效条件：关键词 health / 级别 warn')).toBeInTheDocument();

    // usable before clearing, back to disabled after
    const clear = screen.getByRole('button', { name: '清空筛选' });
    expect(clear).toBeEnabled();
    fireEvent.click(clear);
    await waitFor(() =>
      expect(mEvents).toHaveBeenLastCalledWith(
        7,
        expect.objectContaining({ keyword: undefined, level: undefined }),
      ),
    );
    expect(screen.queryByText('当前正在查看筛选后的事件范围')).not.toBeInTheDocument();
    expect(keywordInput().value).toBe('');
    await waitFor(() => expect(screen.getByRole('button', { name: '清空筛选' })).toBeDisabled());
  });

  it('切换安装实例：筛选重置 + 按新实例 id 重拉', async () => {
    const { rerender } = renderDrawer();
    await screen.findByText('install.succeeded');

    fireEvent.change(keywordInput(), { target: { value: 'stale' } });
    await waitFor(() =>
      expect(mEvents).toHaveBeenLastCalledWith(7, expect.objectContaining({ keyword: 'stale' })),
    );

    const other: ExtensionInstallationItem = { ...installation, id: 8, extensionId: 'wiki' };
    rerender(<EventsDrawer open installation={other} onClose={jest.fn()} />);
    await waitFor(() =>
      expect(mEvents).toHaveBeenLastCalledWith(
        8,
        expect.objectContaining({ keyword: undefined, level: undefined }),
      ),
    );
    expect(keywordInput().value).toBe('');
    expect(await screen.findByText('扩展事件: ChatOps (#8)')).toBeInTheDocument();
  });
});
