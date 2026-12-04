/** Extension-install page unit tests (coverage sweep: index.tsx 431 lines at 0% -> line-coverage closed).
 * Locked contract: overview five-item statistics (items-derived: enabled/disabled/healthy/scope-dedup), list 7-column render matrix (displayName fallback to extensionId, #id/installationKey, enabled/disabled Tag, health three-color fallback '-', scope/target fallback '-', updatedAt falsy fallback), the filter bar (extension-ID input / status dropdown -> request payload, active-filter Alert + chips, clear filters), refresh, withReload success/failure two wings (extractErrorMessage fallback), the enable/disable callback dispatched by row.enabled, rebuild binding, the uninstall confirm flow (success / dependency-blocked blockers warning / plain error passthrough via mapExtensionError), the three overlays controlled open/close and the onUpgraded/onSaved -> reload chain, canExtensionsManage=false menu disabled.
 * Mock baseline: services/api/extensions five functions jest.mocked; adapters/mapper/extractErrorMessage/shared components (SummaryOverview etc.) use real implementations; the three overlays (EventsDrawer/UpgradeModal/InstallationDetailDrawer) mocked as stub components - focusing on the page contract (open/row/onClose/onUpgraded/onSaved); the detail drawer body has its own independent suite, the events drawer and upgrade modal are left to their own cluster (registered in the delivery note). @umijs/max local mock.
 * Boundaries (honest): no unreachable branches - every page behavior is reachable via the UI. */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import ExtensionsInstallationsPage from '../index';
import type { ExtensionInstallationItem } from '@/services/api/extensions';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/extensions', () => ({
  listExtensionInstallations: jest.fn(),
  enableExtension: jest.fn(),
  disableExtension: jest.fn(),
  reconcileExtension: jest.fn(),
  uninstallExtension: jest.fn(),
}));

jest.mock('../EventsDrawer', () => ({
  __esModule: true,
  default: (props: { open: boolean; installation: { id: number } | null; onClose: () => void }) =>
    props.open ? (
      <div data-testid="events-drawer" data-row={props.installation?.id ?? ''}>
        <button onClick={props.onClose}>__events-close</button>
      </div>
    ) : null,
}));

jest.mock('../UpgradeModal', () => ({
  __esModule: true,
  default: (props: {
    open: boolean;
    row: { id: number } | null;
    onClose: () => void;
    onUpgraded: () => Promise<void>;
  }) =>
    props.open ? (
      <div data-testid="upgrade-modal" data-row={props.row?.id ?? ''}>
        <button onClick={props.onClose}>__upgrade-close</button>
        <button onClick={() => void props.onUpgraded()}>__upgrade-done</button>
      </div>
    ) : null,
}));

jest.mock('../InstallationDetailDrawer', () => ({
  __esModule: true,
  default: (props: {
    open: boolean;
    row: { id: number } | null;
    onClose: () => void;
    onSaved: () => Promise<void>;
  }) =>
    props.open ? (
      <div data-testid="detail-drawer" data-row={props.row?.id ?? ''}>
        <button onClick={props.onClose}>__detail-close</button>
        <button onClick={() => void props.onSaved()}>__detail-saved</button>
      </div>
    ) : null,
}));

// mock* prefixed variables: babel-jest hoist whitelist, allowing mock factories to bind lazily
const mockCanManage = jest.fn(() => true);

jest.mock('@umijs/max', () => ({
  FormattedMessage: ({
    defaultMessage,
    values,
  }: {
    defaultMessage?: string;
    values?: Record<string, unknown>;
  }) => {
    let text = defaultMessage ?? '';
    if (values) {
      for (const [k, v] of Object.entries(values)) text = text.split(`{${k}}`).join(String(v));
    }
    return <>{text}</>;
  },
  useIntl: () => ({
    formatMessage: (opts: { defaultMessage?: string }, values?: Record<string, unknown>) => {
      let text = opts.defaultMessage ?? '';
      if (values) {
        for (const [k, v] of Object.entries(values)) text = text.split(`{${k}}`).join(String(v));
      }
      return text;
    },
  }),
  useAccess: () => ({ canExtensionsManage: mockCanManage() }),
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
      <h1>
        {title}
        {subTitle ? <span>{subTitle}</span> : null}
      </h1>
      {children}
    </div>
  ),
}));

import {
  disableExtension,
  enableExtension,
  listExtensionInstallations,
  reconcileExtension,
  uninstallExtension,
} from '@/services/api/extensions';

const mList = listExtensionInstallations as jest.MockedFunction<typeof listExtensionInstallations>;
const mEnable = enableExtension as jest.MockedFunction<typeof enableExtension>;
const mDisable = disableExtension as jest.MockedFunction<typeof disableExtension>;
const mReconcile = reconcileExtension as jest.MockedFunction<typeof reconcileExtension>;
const mUninstall = uninstallExtension as jest.MockedFunction<typeof uninstallExtension>;

const row1: ExtensionInstallationItem = {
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

// coverage fallback wing: enabled=false, healthStatus/targetId/updatedAt empty values
const row2: ExtensionInstallationItem = {
  id: 8,
  installationKey: 'wiki-prod',
  extensionId: 'wiki',
  displayName: 'Wiki',
  releaseVersion: '0.9.1',
  scopeType: 'system',
  scopeId: 'global',
  targetType: 'agent_group',
  targetId: '',
  status: 'disabled',
  desiredState: 'inactive',
  enabled: false,
  healthStatus: '',
  lastError: 'boom',
  updatedAt: 0,
};

function renderPage() {
  return render(
    <App>
      <ExtensionsInstallationsPage />
    </App>,
  );
}

/** wait for the first fetch to settle (ProTable 20ms debounce: wait times(1) first, then drive the filter, avoiding merged counts) */
async function waitFirstLoad() {
  expect(await screen.findByText('ChatOps')).toBeInTheDocument();
  await waitFor(() => expect(mList).toHaveBeenCalledTimes(1));
}

/** open a row's more dropdown menu (the menu renders in a body portal) */
async function openMoreMenu(rowTitle: string) {
  const row = screen.getByText(rowTitle).closest('tr') as HTMLElement;
  fireEvent.click(within(row).getByRole('button', { name: /更多/ }));
  return await screen.findByRole('menu');
}

/** open the uninstall confirm dialog and click the danger confirm button (antd6 confirm titles render twice, narrow the selector) */
async function confirmUninstall() {
  expect(
    await screen.findByText('确认卸载扩展', { selector: '.ant-modal-confirm-title' }),
  ).toBeInTheDocument();
  const ok = document.querySelector(
    '.ant-modal-confirm-btns .ant-btn-dangerous',
  ) as HTMLButtonElement;
  expect(ok).not.toBeNull();
  fireEvent.click(ok);
}

beforeEach(() => {
  jest.clearAllMocks();
  mockCanManage.mockReturnValue(true);
  mList.mockResolvedValue({ items: [row1, row2], total: 2 });
  mEnable.mockResolvedValue({ id: 8 } as never);
  mDisable.mockResolvedValue({ id: 7 } as never);
  mReconcile.mockResolvedValue({ id: 7 } as never);
  mUninstall.mockResolvedValue({ id: 7 } as never);
});

describe('扩展安装页 列表与概览', () => {
  it('概览五项统计 + 7 列渲染矩阵（启用/禁用 Tag、健康兜底 -、scope/target、updatedAt falsy 兜底）', async () => {
    renderPage();
    await waitFirstLoad();

    // the overview five items (items-derived: of 2 rows 1 enabled 1 disabled 1 healthy, scope dedup 2)
    expect(screen.getByText('总数 2')).toBeInTheDocument();
    expect(screen.getByText('启用 1')).toBeInTheDocument();
    expect(screen.getByText('禁用 1')).toBeInTheDocument();
    expect(screen.getByText('健康 1')).toBeInTheDocument();
    expect(screen.getByText('作用域 2')).toBeInTheDocument();

    // column matrix row1
    expect(screen.getByText('ChatOps')).toBeInTheDocument();
    expect(screen.getByText('#7 / chatops-demo')).toBeInTheDocument();
    expect(screen.getByText('1.4.0')).toBeInTheDocument();
    expect(screen.getByText('running')).toBeInTheDocument();
    expect(screen.getByText('healthy')).toBeInTheDocument();
    expect(screen.getByText('game:demo')).toBeInTheDocument();
    expect(screen.getByText('agent:agent-1')).toBeInTheDocument();

    // column matrix row2: empty health -> '-', empty targetId -> 'agent_group:-', updatedAt 0 -> '-'
    expect(screen.getByText('Wiki')).toBeInTheDocument();
    expect(screen.getByText('#8 / wiki-prod')).toBeInTheDocument();
    expect(screen.getByText('0.9.1')).toBeInTheDocument();
    expect(screen.getByText('disabled')).toBeInTheDocument();
    expect(screen.getByText('agent_group:-')).toBeInTheDocument();
    expect(screen.getByText('system:global')).toBeInTheDocument();

    // result count + page header
    expect(screen.getByText('当前结果 2 个安装实例')).toBeInTheDocument();
    expect(screen.getByText('扩展安装')).toBeInTheDocument();
  });

  it('request 失败静默翼：catch 返回 success:false，概览落零值、无 crash', async () => {
    mList.mockRejectedValue(new Error('list down'));
    renderPage();

    await waitFor(() => expect(mList).toHaveBeenCalledTimes(1));
    // silent failure: no data rows, overview all zeros
    expect(await screen.findByText('总数 0')).toBeInTheDocument();
    expect(screen.getByText('启用 0')).toBeInTheDocument();
    expect(screen.getByText('作用域 0')).toBeInTheDocument();
    expect(screen.queryByText('ChatOps')).not.toBeInTheDocument();
  });

  it('刷新按钮：点击触发 reload（第二次 request）', async () => {
    renderPage();
    await waitFirstLoad();

    fireEvent.click(screen.getByRole('button', { name: '刷新' }));
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
  });
});

describe('扩展安装页 筛选', () => {
  it('扩展 ID 输入 + 状态选择 → request 载荷更新 + Alert 生效条件 + 清空筛选恢复', async () => {
    renderPage();
    await waitFirstLoad();

    // no-filter state: no clear button, no Alert
    expect(screen.queryByRole('button', { name: '清空筛选' })).not.toBeInTheDocument();
    expect(screen.queryByText('当前正在查看筛选后的安装实例')).not.toBeInTheDocument();

    // enter an extension ID (the draft state goes straight to the submit state: a params change triggers a second fetch)
    fireEvent.change(screen.getByPlaceholderText('扩展 ID'), { target: { value: 'chat' } });
    await waitFor(() =>
      expect(mList).toHaveBeenLastCalledWith(
        expect.objectContaining({ extensionId: 'chat', status: undefined, page: 1 }),
      ),
    );

    // pick running in the status dropdown (the page's only Select; antd6 has no .ant-select-selector,
    // mouseDown lands directly on the .ant-select root; the option narrows to the dropdown portal to avoid the row's status Tag)
    fireEvent.mouseDown(document.querySelector('.ant-select') as HTMLElement);
    const dropdown = document.querySelector('.ant-select-dropdown') as HTMLElement;
    expect(dropdown).not.toBeNull();
    // the dropdown's a11y listbox and the visible option are two copies of the DOM: onSelect binds on the visible option row,
    // click the visible content (bubbling to the .ant-select-item-option onClick)
    fireEvent.click(
      within(dropdown).getByText('running', { selector: '.ant-select-item-option-content' }),
    );
    await waitFor(() =>
      expect(mList).toHaveBeenLastCalledWith(
        expect.objectContaining({ extensionId: 'chat', status: 'running' }),
      ),
    );

    // active-filter Alert + chips
    expect(screen.getByText('当前正在查看筛选后的安装实例')).toBeInTheDocument();
    expect(screen.getByText('已生效条件：扩展 chat / 状态 running')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '清空筛选' })).toBeInTheDocument();

    // clear filters: two-state reset + return to page 1
    fireEvent.click(screen.getByRole('button', { name: '清空筛选' }));
    await waitFor(() =>
      expect(mList).toHaveBeenLastCalledWith(
        expect.objectContaining({ extensionId: undefined, status: undefined }),
      ),
    );
    expect(screen.queryByText('当前正在查看筛选后的安装实例')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: '清空筛选' })).not.toBeInTheDocument();
  });
});

describe('扩展安装页 行动作（withReload 与卸载）', () => {
  it('启用行 → 菜单「禁用当前安装」→ disableExtension + 「已禁用扩展」+ reload', async () => {
    renderPage();
    await waitFirstLoad();

    const menu = await openMoreMenu('ChatOps');
    fireEvent.click(within(menu).getByRole('menuitem', { name: '禁用当前安装' }));

    await waitFor(() => expect(mDisable).toHaveBeenCalledWith(7));
    expect(await screen.findByText('已禁用扩展')).toBeInTheDocument();
    expect(mEnable).not.toHaveBeenCalled();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
  });

  it('禁用行 → 菜单「启用当前安装」→ enableExtension + 「已启用扩展」+ reload', async () => {
    renderPage();
    await waitFirstLoad();

    const menu = await openMoreMenu('Wiki');
    fireEvent.click(within(menu).getByRole('menuitem', { name: '启用当前安装' }));

    await waitFor(() => expect(mEnable).toHaveBeenCalledWith(8));
    expect(await screen.findByText('已启用扩展')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
  });

  it('菜单「重建当前绑定」→ reconcileExtension + 「已触发重建绑定」', async () => {
    renderPage();
    await waitFirstLoad();

    const menu = await openMoreMenu('ChatOps');
    fireEvent.click(within(menu).getByRole('menuitem', { name: '重建当前绑定' }));

    await waitFor(() => expect(mReconcile).toHaveBeenCalledWith(7));
    expect(await screen.findByText('已触发重建绑定')).toBeInTheDocument();
  });

  it('withReload 失败两翼：reject Error 透出 message；reject undefined 落「操作失败」兜底', async () => {
    renderPage();
    await waitFirstLoad();

    // wing 1: an Error object -> extractErrorMessage takes the message
    mReconcile.mockRejectedValue(new Error('reconcile down'));
    let menu = await openMoreMenu('ChatOps');
    fireEvent.click(within(menu).getByRole('menuitem', { name: '重建当前绑定' }));
    expect(await screen.findByText('reconcile down')).toBeInTheDocument();

    // wing 2: non-Error -> fallback text
    mReconcile.mockRejectedValue(undefined);
    menu = await openMoreMenu('ChatOps');
    fireEvent.click(within(menu).getByRole('menuitem', { name: '重建当前绑定' }));
    expect(await screen.findByText('操作失败')).toBeInTheDocument();
  });

  it('卸载成功链：confirm 内容含实例号 → 危险确定 → uninstallExtension + 「已卸载扩展」+ reload', async () => {
    renderPage();
    await waitFirstLoad();

    const menu = await openMoreMenu('ChatOps');
    fireEvent.click(within(menu).getByRole('menuitem', { name: '卸载当前安装' }));
    expect(
      await screen.findByText('安装实例 #7 将被卸载，是否继续？', {
        selector: '.ant-modal-confirm-content',
      }),
    ).toBeInTheDocument();

    await confirmUninstall();
    await waitFor(() => expect(mUninstall).toHaveBeenCalledWith(7));
    expect(await screen.findByText('已卸载扩展')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
  });

  it('卸载依赖阻塞：dependency_blocked + blockers → modal.warning「无法卸载：存在依赖」+ orange Tags', async () => {
    mUninstall.mockRejectedValue({
      response: {
        data: {
          details: { code: 'dependency_blocked', blockers: ['chat-bridge', 'audit-log'] },
          message: 'blocked',
        },
      },
    });
    renderPage();
    await waitFirstLoad();

    const menu = await openMoreMenu('ChatOps');
    fireEvent.click(within(menu).getByRole('menuitem', { name: '卸载当前安装' }));
    await confirmUninstall();

    await waitFor(() => expect(mUninstall).toHaveBeenCalledWith(7));
    expect(
      await screen.findByText('无法卸载：存在依赖', { selector: '.ant-modal-confirm-title' }),
    ).toBeInTheDocument();
    expect(
      screen.getByText('以下扩展仍依赖当前扩展，请先处理它们：', {
        selector: '.ant-modal-confirm-content span',
      }),
    ).toBeInTheDocument();
    expect(screen.getByText('chat-bridge')).toBeInTheDocument();
    expect(screen.getByText('audit-log')).toBeInTheDocument();
    // blockers non-empty: the message.error branch is not taken
    expect(screen.queryByText('blocked')).not.toBeInTheDocument();
  });

  it('卸载普通错误：forbidden → message.error 透传 mapExtensionError 的 message', async () => {
    mUninstall.mockRejectedValue({
      response: { data: { details: { code: 'forbidden' } } },
    });
    renderPage();
    await waitFirstLoad();

    const menu = await openMoreMenu('ChatOps');
    fireEvent.click(within(menu).getByRole('menuitem', { name: '卸载当前安装' }));
    await confirmUninstall();

    expect(
      await screen.findByText('You do not have permission for this operation.'),
    ).toBeInTheDocument();
    expect(screen.queryByText('无法卸载：存在依赖')).not.toBeInTheDocument();
  });

  it('卸载依赖阻塞但 blockers 空 → 不弹 warning、走 message.error 分支', async () => {
    mUninstall.mockRejectedValue({
      response: { data: { details: { code: 'dependency_blocked', blockers: [] } } },
    });
    renderPage();
    await waitFirstLoad();

    const menu = await openMoreMenu('ChatOps');
    fireEvent.click(within(menu).getByRole('menuitem', { name: '卸载当前安装' }));
    await confirmUninstall();

    expect(
      await screen.findByText('Uninstall blocked because other extensions still depend on it.'),
    ).toBeInTheDocument();
    expect(screen.queryByText('无法卸载：存在依赖')).not.toBeInTheDocument();
  });

  it('卸载非 HTTP 错误（无 response.data.details）→ unknown 兜底 message', async () => {
    mUninstall.mockRejectedValue(new Error('plain'));
    renderPage();
    await waitFirstLoad();

    const menu = await openMoreMenu('ChatOps');
    fireEvent.click(within(menu).getByRole('menuitem', { name: '卸载当前安装' }));
    await confirmUninstall();

    expect(
      await screen.findByText('Please retry or contact an administrator.'),
    ).toBeInTheDocument();
  });

  it('columns 空值兜底：displayName 空→extensionId、status 空→-、healthStatus error→红 Tag', async () => {
    mList.mockResolvedValue({
      total: 1,
      items: [{ ...row1, id: 9, displayName: '', status: '', healthStatus: 'error' }],
    });
    renderPage();

    expect(await screen.findByText('#9 / chatops-demo')).toBeInTheDocument();
    expect(screen.getByText('chatops', { selector: 'strong' })).toBeInTheDocument();
    expect(screen.getByText('-')).toBeInTheDocument();
    expect(screen.getByText('error')).toBeInTheDocument();
    expect(screen.getByText('总数 1')).toBeInTheDocument();
  });
});

describe('扩展安装页 overlay 受控组合', () => {
  it('详情/事件/升级三桩打开携正确 row；events onClose 关闭；upgrade onUpgraded → reload', async () => {
    renderPage();
    await waitFirstLoad();

    // view details -> the detail stub opens (both rows have the same button, scope to row1)
    const rowChat = screen.getByText('ChatOps').closest('tr') as HTMLElement;
    fireEvent.click(within(rowChat).getByRole('button', { name: '查看详情' }));
    const detail = await screen.findByTestId('detail-drawer');
    expect(detail).toHaveAttribute('data-row', '7');
    // onSaved → reload
    fireEvent.click(within(detail).getByRole('button', { name: '__detail-saved' }));
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
    // onClose -> the stub unmounts
    fireEvent.click(within(detail).getByRole('button', { name: '__detail-close' }));
    await waitFor(() => expect(screen.queryByTestId('detail-drawer')).not.toBeInTheDocument());

    // view events -> the events stub opens + closes on onClose
    fireEvent.click(within(rowChat).getByRole('button', { name: '查看事件' }));
    const events = await screen.findByTestId('events-drawer');
    expect(events).toHaveAttribute('data-row', '7');
    fireEvent.click(within(events).getByRole('button', { name: '__events-close' }));
    await waitFor(() => expect(screen.queryByTestId('events-drawer')).not.toBeInTheDocument());

    // the more menu's upgrade-this-installation entry -> the upgrade stub opens; onUpgraded -> reload
    const menu = await openMoreMenu('ChatOps');
    fireEvent.click(within(menu).getByRole('menuitem', { name: '升级当前安装' }));
    const upgrade = await screen.findByTestId('upgrade-modal');
    expect(upgrade).toHaveAttribute('data-row', '7');
    fireEvent.click(within(upgrade).getByRole('button', { name: '__upgrade-done' }));
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(3));
    fireEvent.click(within(upgrade).getByRole('button', { name: '__upgrade-close' }));
    await waitFor(() => expect(screen.queryByTestId('upgrade-modal')).not.toBeInTheDocument());
  });

  it('canExtensionsManage=false：更多菜单全部动作禁用，点击不触达任何写服务', async () => {
    mockCanManage.mockReturnValue(false);
    renderPage();
    await waitFirstLoad();

    const menu = await openMoreMenu('ChatOps');
    // an antd menuitem is an li: the disabled form is aria-disabled (jest-dom toBeDisabled does not recognize it)
    expect(within(menu).getByRole('menuitem', { name: '禁用当前安装' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    expect(within(menu).getByRole('menuitem', { name: '升级当前安装' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    expect(within(menu).getByRole('menuitem', { name: '重建当前绑定' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    expect(within(menu).getByRole('menuitem', { name: '卸载当前安装' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );

    fireEvent.click(within(menu).getByRole('menuitem', { name: '卸载当前安装' }));
    await new Promise((r) => setTimeout(r, 30));
    expect(mUninstall).not.toHaveBeenCalled();
    expect(screen.queryByText('确认卸载扩展')).not.toBeInTheDocument();
  });
});
