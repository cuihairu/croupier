/** Extension store page unit test (coverage sweep: index.tsx 512 lines at 0% -> line-coverage close).
 * Contract locked: the 7-column render matrix (displayName falling back to name, kind/version empty falling back to '-', active status green Tag, tags with the defaultInstall gold mark + slice(0,3) + all-empty '-' fallback, installed yes/no, install button double-gated by canManage+installed with the "installed" copy), the draft/submit dual-state filter (a draft does not trigger a fetch, query-submit three states + the unchanged-params reload fallback, reset clears both states), the detail-dialog load chain (adapter fallbackItem + capabilities/releases Tags), the install-dialog chain (latestVersion fallback chain detail->releases[0]->item, manifest.configSchema double typeof extraction, setFieldsValue prefill, SchemaFields default display, an empty releases warning), handleInstall (success payload + invalid configJson interception + merge override + the four error-code branch copies + the fallback message), and the history.push that locates the Alert.
 * Mock conventions: the four services/api/extensions functions are jest.mock'd; InstallModal/CatalogDetailModal/SchemaFields/shared/adapters/mapper are real implementations - the install form's Form instance is held by the page, so mocking InstallModal would leave validateFields forever empty; real rendering is required to walk the submit chain. @umijs/max is mocked locally (including history.push).
 * Boundaries (honest):
 * 1. openDetail's try/finally has no catch - a rejecting detail API produces an unhandled rejection (an existing component defect, same as the InstallationDetailDrawer sweep finding); no fake reject case; the adapter's fallbackItem wing is covered via a resolved `{}` instead.
 * 2. handleInstall's `if (!installItem) return` guard is UI-unreachable (the OK button is only visible when the dialog is open and installItem is set); no fake case; the latestVersion fallback chain's `|| ''` tail wing is likewise unreachable - an empty item.latestVersion prefills an empty string and the submit is intercepted by releaseVersion's required rule (validateFields runs before installExtension), measured as "please select a version".
 * 3. handlePublish's `if (!publishItem) return` guard and the manifest-parse catch fallback (432-440) are UI-unreachable - submission is only reachable when the dialog is open and publishItem is set; an invalid manifestJson shape is already intercepted by ReleasePublishModal's form validator (locked by the four wings of the CatalogManageModals suite), and a string that passes the validator must JSON.parse successfully - the same-source double insurance; no fake case.
 * 4. The non-empty wing of the registration payload's `values.name?.trim()` is UI-unreachable - CatalogRegisterValues includes a name field but the registration form has no name input, so the submitted value is always undefined (the backend derives it from extensionId); no fake case.
 * 5. Defensive right wings (runtime-unreachable, not faked): the latestVersion fallback chain's L125 `detailVM.item?.` left wing (the adapter's fallbackItem guarantees detailVM.item is non-empty) and its `|| ''` tail wing; the table tags column's L542/545 `row.tags || []` right wing (tags is a required type, undefined is runtime-only defense); the request's L795 `kw ?? ''` right wing (ProTable always passes a keyword string). */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import ExtensionsStorePage from '../index';
import type { ExtensionCatalogItem, ExtensionReleaseItem } from '@/services/api/extensions';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/extensions', () => ({
  listExtensionCatalog: jest.fn(),
  getExtensionCatalogDetail: jest.fn(),
  listExtensionCatalogReleases: jest.fn(),
  installExtension: jest.fn(),
  createExtensionCatalog: jest.fn(),
  updateExtensionCatalog: jest.fn(),
  deleteExtensionCatalog: jest.fn(),
  publishExtensionRelease: jest.fn(),
  importExtensionPack: jest.fn(),
}));

// mock*-prefixed variables: the babel-jest hoist whitelist allows mock factories to bind late
const mockCanManage = jest.fn(() => true);
const mockHistoryPush = jest.fn();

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
  history: { push: (...args: unknown[]) => mockHistoryPush(...(args as [])) },
  PageContainer: ({ children, title }: { children?: React.ReactNode; title?: React.ReactNode }) => (
    <div>
      <h1>{title}</h1>
      {children}
    </div>
  ),
}));

import {
  createExtensionCatalog,
  deleteExtensionCatalog,
  getExtensionCatalogDetail,
  importExtensionPack,
  installExtension,
  listExtensionCatalog,
  listExtensionCatalogReleases,
  publishExtensionRelease,
  updateExtensionCatalog,
} from '@/services/api/extensions';

const mList = listExtensionCatalog as jest.MockedFunction<typeof listExtensionCatalog>;
const mDetail = getExtensionCatalogDetail as jest.MockedFunction<typeof getExtensionCatalogDetail>;
const mReleases = listExtensionCatalogReleases as jest.MockedFunction<
  typeof listExtensionCatalogReleases
>;
const mInstall = installExtension as jest.MockedFunction<typeof installExtension>;
const mCreate = createExtensionCatalog as jest.MockedFunction<typeof createExtensionCatalog>;
const mUpdate = updateExtensionCatalog as jest.MockedFunction<typeof updateExtensionCatalog>;
const mDelete = deleteExtensionCatalog as jest.MockedFunction<typeof deleteExtensionCatalog>;
const mPublish = publishExtensionRelease as jest.MockedFunction<typeof publishExtensionRelease>;
const mImport = importExtensionPack as jest.MockedFunction<typeof importExtensionPack>;

const item1: ExtensionCatalogItem = {
  id: 'chatops',
  name: 'chatops',
  displayName: 'ChatOps',
  vendor: 'croupier',
  kind: 'integration',
  summary: 'Chat ops pack',
  iconUrl: '',
  status: 'active',
  latestVersion: '1.4.0',
  installed: false,
  defaultInstall: true,
  tags: ['ai', 'chat', 'ops', 'extra1', 'extra2'],
};

// displayName empty -> falls back to name; installed=true -> the disabled "installed" button
const item2: ExtensionCatalogItem = {
  id: 'wiki',
  name: 'wiki',
  displayName: '',
  vendor: '',
  kind: 'ui',
  summary: '',
  iconUrl: '',
  status: 'active',
  latestVersion: '0.9.1',
  installed: true,
  defaultInstall: false,
  tags: [],
};

// kind/version empty -> '-' fallback; a non-active status; no tags and no default -> the tags column '-'
const item3: ExtensionCatalogItem = {
  id: 'legacy',
  name: 'legacy',
  displayName: 'Legacy',
  vendor: '',
  kind: '',
  summary: '',
  iconUrl: '',
  status: 'inactive',
  latestVersion: '',
  installed: false,
  defaultInstall: false,
  tags: [],
};

// latestVersion empty -> openInstall's latestVersion fallback chain takes releases[0]
const item4: ExtensionCatalogItem = {
  ...item1,
  id: 'nopad',
  name: 'nopad',
  displayName: 'NoPad',
  latestVersion: '',
};

const releaseOf = (version: string): ExtensionReleaseItem => ({
  version,
  releaseChannel: 'stable',
  minCoreVersion: '0.0.1',
  publishedAt: 1,
  changelog: '',
});

const configSchema = {
  properties: {
    endpoint: { type: 'string', title: '端点', default: 'http://localhost:9' },
    retries: { type: 'number', title: '重试', default: 3 },
    mode: { type: 'string', title: '模式', enum: ['fast', 'safe'] },
  },
  required: ['endpoint'],
};

function renderPage() {
  return render(
    <App>
      <ExtensionsStorePage />
    </App>,
  );
}

async function waitFirstLoad() {
  expect(await screen.findByText('ChatOps')).toBeInTheDocument();
  await waitFor(() => expect(mList).toHaveBeenCalledTimes(1));
}

/** Open a row's install dialog and wait for the prefill to finish (a reflected scopeType means the Promise.all chain has settled) */
async function openInstallAndWait(rowTitle: string) {
  const row = screen.getByText(rowTitle).closest('tr') as HTMLElement;
  fireEvent.click(within(row).getByRole('button', { name: '安装' }));
  expect(await screen.findByText('安装扩展: ChatOps')).toBeInTheDocument();
  expect(await screen.findByDisplayValue('system')).toBeInTheDocument();
}

/** Click the install dialog's primary button (footer primary = OK) */
function clickInstallOk() {
  const ok = document.querySelector('.ant-modal-footer .ant-btn-primary') as HTMLButtonElement;
  expect(ok).not.toBeNull();
  fireEvent.click(ok);
}

/** Install-API error fixture (the mapper reads code/fields from response.data.details) */
const errWith = (details: Record<string, unknown>) => ({
  response: { data: { details } },
});

beforeEach(() => {
  jest.clearAllMocks();
  mockCanManage.mockReturnValue(true);
  mList.mockResolvedValue({ total: 4, items: [item1, item2, item3, item4] });
  mDetail.mockResolvedValue({
    item: item1,
    releases: [releaseOf('1.4.0'), releaseOf('1.5.0')],
    manifest: { configSchema },
    capabilities: ['cap.echo'],
  });
  mReleases.mockResolvedValue({ total: 2, releases: [releaseOf('1.4.0'), releaseOf('1.5.0')] });
  mInstall.mockResolvedValue({ installationId: 9, status: 'installing' });
  mCreate.mockResolvedValue({ item: item1 });
  mUpdate.mockResolvedValue({ item: item1 });
  mDelete.mockResolvedValue({ deleted: true });
  mPublish.mockResolvedValue({ release: releaseOf('1.5.0') });
  mImport.mockResolvedValue({
    catalog: item1,
    release: releaseOf('2.0.0'),
    catalogCreated: true,
    packageRef: 'extension-packs/chatops/2.0.0.tgz',
    checksum: 'sha256:' + 'a'.repeat(64),
    size: 1024,
  });
});

describe('扩展商店 列表与筛选', () => {
  it('7 列渲染矩阵：displayName 兜底、kind/版本空兜底、标签三态、已安装两翼、安装按钮门控', async () => {
    renderPage();
    await waitFirstLoad();

    // Extension column: displayName shown directly / empty -> name fallback
    expect(screen.getByText('ChatOps')).toBeInTheDocument();
    expect(screen.getByText('chatops', { selector: 'td span' })).toBeInTheDocument();
    expect(screen.getByText('wiki', { selector: 'strong' })).toBeInTheDocument();
    expect(screen.getByText('Legacy')).toBeInTheDocument();

    // Kind column (item1 and item4 share the same kind)
    expect(screen.getAllByText('integration')).toHaveLength(2);
    expect(screen.getByText('ui')).toBeInTheDocument();

    // Tags column: the defaultInstall gold mark + slice(0,3) (item1/item4 share a fixture; extra1/extra2 are truncated)
    expect(screen.getAllByText('默认安装')).toHaveLength(2);
    expect(screen.getAllByText('ai')).toHaveLength(2);
    expect(screen.getAllByText('chat')).toHaveLength(2);
    expect(screen.getAllByText('ops')).toHaveLength(2);
    expect(screen.queryByText('extra1')).not.toBeInTheDocument();

    // Installed column: yes (blue) / no
    expect(screen.getByText('是')).toBeInTheDocument();
    expect(screen.getAllByText('否')).toHaveLength(3);

    // Actions column: detail x4; install (not installed x3) and the disabled "installed" (row2)
    expect(screen.getAllByRole('button', { name: '详情' })).toHaveLength(4);
    const rowChat = screen.getByText('ChatOps').closest('tr') as HTMLElement;
    expect(within(rowChat).getByRole('button', { name: '安装' })).toBeEnabled();
    const rowWiki = screen.getByText('wiki', { selector: 'strong' }).closest('tr') as HTMLElement;
    expect(within(rowWiki).getByRole('button', { name: '已安装' })).toBeDisabled();

    // Row-level empty-fallback wing: row3 kind '-' + version '-' + tags '-'
    const rowLegacy = screen.getByText('Legacy').closest('tr') as HTMLElement;
    expect(within(rowLegacy).getAllByText('-').length).toBeGreaterThanOrEqual(2);
    expect(within(rowLegacy).getByRole('button', { name: '安装' })).toBeEnabled();

    // First-fetch payload: keyword empty string, the rest undefined
    expect(mList).toHaveBeenCalledWith({
      keyword: '',
      kind: undefined,
      status: undefined,
      page: 1,
      pageSize: 10,
    });

    // Locate the Alert + the page header
    expect(screen.getByText('商店只负责发现与安装扩展物料')).toBeInTheDocument();
    expect(screen.getByText('扩展商店')).toBeInTheDocument();
  });

  it('request 失败静默翼：catch 返回 success:false、空表无 crash', async () => {
    mList.mockRejectedValue(new Error('list down'));
    renderPage();

    await waitFor(() => expect(mList).toHaveBeenCalledTimes(1));
    expect(screen.queryByText('ChatOps')).not.toBeInTheDocument();
    expect(screen.queryByText('商店只负责发现与安装扩展物料')).not.toBeNull();
  });

  it('草稿/提交双态：草稿变更不触发拉取，查询提交三态，params 未变再查询仍 reload 兜底', async () => {
    renderPage();
    await waitFirstLoad();

    // Draft input + kind selection: params (the submitted state) unchanged -> no second fetch
    // (antd6 visible option rows have no role: click .ant-select-item-option-content)
    fireEvent.change(screen.getByPlaceholderText('关键字'), { target: { value: 'chat' } });
    fireEvent.mouseDown(document.querySelectorAll('.ant-select')[0]);
    fireEvent.click(
      within(document.querySelector('.ant-select-dropdown') as HTMLElement).getByText('ops', {
        selector: '.ant-select-item-option-content',
      }),
    );
    await new Promise((r) => setTimeout(r, 60));
    expect(mList).toHaveBeenCalledTimes(1);

    // Query: submit the draft + return to page 1
    fireEvent.click(screen.getByRole('button', { name: '查询' }));
    await waitFor(() =>
      expect(mList).toHaveBeenLastCalledWith(
        expect.objectContaining({ keyword: 'chat', kind: 'ops', status: undefined }),
      ),
    );

    // Query with unchanged params: the reload fallback still triggers a re-query
    const before = mList.mock.calls.length;
    fireEvent.click(screen.getByRole('button', { name: '查询' }));
    await waitFor(() => expect(mList.mock.calls.length).toBeGreaterThan(before));
  });

  it('重置：草稿与提交双态同时清空 + 触发回空载荷的重查', async () => {
    renderPage();
    await waitFirstLoad();

    fireEvent.change(screen.getByPlaceholderText('关键字'), { target: { value: 'chat' } });
    fireEvent.click(screen.getByRole('button', { name: '查询' }));
    await waitFor(() =>
      expect(mList).toHaveBeenLastCalledWith(expect.objectContaining({ keyword: 'chat' })),
    );

    fireEvent.click(screen.getByRole('button', { name: '重置' }));
    await waitFor(() =>
      expect(mList).toHaveBeenLastCalledWith(
        expect.objectContaining({ keyword: '', kind: undefined, status: undefined }),
      ),
    );
    expect((screen.getByPlaceholderText('关键字') as HTMLInputElement).value).toBe('');
  });
});

describe('扩展商店 详情弹窗（openDetail）', () => {
  it('加载链：标题、ID、描述、能力 Tag、版本 Tags；adapter fallbackItem 兜底（resolve `{}`）', async () => {
    renderPage();
    await waitFirstLoad();

    // Normal chain
    const rowChat = screen.getByText('ChatOps').closest('tr') as HTMLElement;
    fireEvent.click(within(rowChat).getByRole('button', { name: '详情' }));
    const modal = (await screen.findByText('ChatOps', { selector: '.ant-modal-title' })).closest(
      '.ant-modal',
    ) as HTMLElement;
    expect(within(modal).getByText('chatops')).toBeInTheDocument();
    expect(within(modal).getByText('Chat ops pack')).toBeInTheDocument();
    expect(within(modal).getByText('cap.echo')).toBeInTheDocument();
    expect(within(modal).getByText('1.4.0')).toBeInTheDocument();
    expect(within(modal).getByText('1.5.0')).toBeInTheDocument();
    expect(within(modal).queryByText('加载中...')).not.toBeInTheDocument();

    // Reopen row3 after closing (no same-text interference) and make detail return `{}`: the item lands in fallbackItem
    fireEvent.click(modal.querySelector('.ant-modal-close') as HTMLElement);
    await waitFor(() => expect(screen.queryByText('描述: ')).not.toBeInTheDocument());
    mDetail.mockResolvedValue({
      item: undefined,
      releases: [],
      manifest: undefined,
      capabilities: [],
    });
    fireEvent.click(within(rowChat).getByRole('button', { name: '详情' }));
    const modal2 = (await screen.findByText('ChatOps', { selector: '.ant-modal-title' })).closest(
      '.ant-modal',
    ) as HTMLElement;
    expect(within(modal2).getByText('Chat ops pack')).toBeInTheDocument();
    expect(within(modal2).getAllByText('无')).toHaveLength(2);
    expect(within(modal2).queryByText('加载中...')).not.toBeInTheDocument();
  });
});

describe('扩展商店 安装弹窗（openInstall / handleInstall）', () => {
  it('打开链：latestVersion 预填、五字段预填回显、configSchema 提取 + SchemaFields 默认值回显', async () => {
    renderPage();
    await waitFirstLoad();
    await openInstallAndWait('ChatOps');

    // Prefill display: scope/scopeId/targetType/targetId Inputs + schema defaults
    expect(screen.getByDisplayValue('global')).toBeInTheDocument();
    expect(screen.getByDisplayValue('agent_group')).toBeInTheDocument();
    expect(screen.getByDisplayValue('default')).toBeInTheDocument();
    expect(screen.getByDisplayValue('http://localhost:9')).toBeInTheDocument();
    // SchemaFields card title (configSchema passes the double typeof check)
    expect(screen.getByText('配置字段（来自 manifest.configSchema）')).toBeInTheDocument();
    // releaseVersion is prefilled via Select (the value is in the selection text)
    expect(document.querySelector('.ant-modal')?.textContent).toContain('1.4.0');
  });

  it('latestVersion 兜底链：detail item 缺失 + item.latestVersion 空 → 落 releases[0].version', async () => {
    mDetail.mockResolvedValue({
      item: undefined,
      releases: [],
      manifest: undefined,
      capabilities: [],
    });
    mReleases.mockResolvedValue({ total: 1, releases: [releaseOf('2.0.0')] });
    renderPage();
    await waitFirstLoad();

    const row = screen.getByText('NoPad').closest('tr') as HTMLElement;
    fireEvent.click(within(row).getByRole('button', { name: '安装' }));
    expect(await screen.findByText('安装扩展: NoPad')).toBeInTheDocument();
    expect(await screen.findByDisplayValue('system')).toBeInTheDocument();

    const ok = document.querySelector('.ant-modal-footer .ant-btn-primary') as HTMLButtonElement;
    fireEvent.click(ok);

    await waitFor(() =>
      expect(mInstall).toHaveBeenCalledWith(expect.objectContaining({ releaseVersion: '2.0.0' })),
    );
    // schema not extracted -> no SchemaFields card
    expect(screen.queryByText('配置字段（来自 manifest.configSchema）')).not.toBeInTheDocument();
  });

  it('成功链：预填直接提交 → 载荷（含 schema 默认 config）+ 「已提交安装：ChatOps」+ reload + 关闭', async () => {
    renderPage();
    await waitFirstLoad();
    await openInstallAndWait('ChatOps');

    clickInstallOk();

    await waitFor(() =>
      expect(mInstall).toHaveBeenCalledWith({
        extensionId: 'chatops',
        releaseVersion: '1.4.0',
        scopeType: 'system',
        scopeId: 'global',
        targetType: 'agent_group',
        targetId: 'default',
        config: { endpoint: 'http://localhost:9', retries: 3 },
      }),
    );
    expect(await screen.findByText('已提交安装：ChatOps')).toBeInTheDocument();
    // Close semantics: the antd6 Modal shell lingers (no destroyOnHidden); reachability via reload is the criterion
    await waitFor(() => expect(mList.mock.calls.length).toBeGreaterThan(1));
  });

  it('configJson 非法翼：「配置 JSON 格式不正确」拦截、不调安装接口、弹窗不关', async () => {
    renderPage();
    await waitFirstLoad();
    await openInstallAndWait('ChatOps');

    fireEvent.change(screen.getByPlaceholderText('{"enabled": true}'), {
      target: { value: '{oops' },
    });
    clickInstallOk();

    expect(await screen.findByText('配置 JSON 格式不正确')).toBeInTheDocument();
    expect(mInstall).not.toHaveBeenCalled();
    expect(screen.queryByText('已提交安装：ChatOps')).not.toBeInTheDocument();
  });

  it('configJson 合并翼：合法 JSON 覆盖 schema 默认值后进入载荷', async () => {
    renderPage();
    await waitFirstLoad();
    await openInstallAndWait('ChatOps');

    fireEvent.change(screen.getByPlaceholderText('{"enabled": true}'), {
      target: { value: '{"endpoint":"http://override","tls":true}' },
    });
    clickInstallOk();

    await waitFor(() =>
      expect(mInstall).toHaveBeenCalledWith(
        expect.objectContaining({
          config: { endpoint: 'http://override', retries: 3, tls: true },
        }),
      ),
    );
  });

  it('错误码 already_installed：details 六字段透出详情串', async () => {
    mInstall.mockRejectedValue(
      errWith({
        code: 'extension_already_installed',
        installationId: 3,
        scopeType: 'system',
        scopeId: 'global',
        targetType: 'agent_group',
        targetId: 'default',
        releaseVersion: '1.4.0',
      }),
    );
    renderPage();
    await waitFirstLoad();
    await openInstallAndWait('ChatOps');

    clickInstallOk();
    expect(
      await screen.findByText(
        '该扩展已安装（实例 3）。范围 system:global，目标 agent_group:default，版本 1.4.0',
      ),
    ).toBeInTheDocument();
    expect(screen.queryByText('已提交安装：ChatOps')).not.toBeInTheDocument();
  });

  it('错误码三连：missing_dependency / dependency_version_mismatch / dependency_cycle 文案', async () => {
    renderPage();
    await waitFirstLoad();
    await openInstallAndWait('ChatOps');

    // 1) missing_dependency (dependency absent -> unknown fallback)
    mInstall.mockRejectedValue(errWith({ code: 'missing_dependency' }));
    clickInstallOk();
    expect(await screen.findByText('缺少依赖扩展：unknown')).toBeInTheDocument();

    // 2) dependency_version_mismatch
    mInstall.mockRejectedValue(
      errWith({
        code: 'dependency_version_mismatch',
        dependency: 'audit',
        requiredVersion: '^1.0',
        currentVersion: '0.9',
      }),
    );
    clickInstallOk();
    expect(
      await screen.findByText('依赖版本不匹配：audit，要求 ^1.0，当前 0.9'),
    ).toBeInTheDocument();

    // 3) dependency_cycle
    mInstall.mockRejectedValue(errWith({ code: 'dependency_cycle', dependency: 'audit' }));
    clickInstallOk();
    expect(await screen.findByText('检测到循环依赖：audit')).toBeInTheDocument();

    expect(mInstall).toHaveBeenCalledTimes(3);
  });

  it('错误兜底翼：未知 code → message.error 透传 mapExtensionError 的英文 message', async () => {
    mInstall.mockRejectedValue(errWith({ code: 'forbidden' }));
    renderPage();
    await waitFirstLoad();
    await openInstallAndWait('ChatOps');

    clickInstallOk();
    expect(
      await screen.findByText('You do not have permission for this operation.'),
    ).toBeInTheDocument();
  });

  it('错误 details 缺省兜底：already_installed 六字段全缺落 -，mismatch/cycle dependency 缺落 unknown/-', async () => {
    renderPage();
    await waitFirstLoad();
    await openInstallAndWait('ChatOps');

    mInstall.mockRejectedValue(errWith({ code: 'extension_already_installed' }));
    clickInstallOk();
    expect(
      await screen.findByText('该扩展已安装（实例 -）。范围 -:-，目标 -:-，版本 -'),
    ).toBeInTheDocument();

    mInstall.mockRejectedValue(errWith({ code: 'dependency_version_mismatch' }));
    clickInstallOk();
    expect(await screen.findByText('依赖版本不匹配：unknown，要求 -，当前 -')).toBeInTheDocument();

    mInstall.mockRejectedValue(errWith({ code: 'dependency_cycle' }));
    clickInstallOk();
    expect(await screen.findByText('检测到循环依赖：unknown')).toBeInTheDocument();

    // A non-HTTP error (no response.data.details) -> unknown fallback message
    mInstall.mockRejectedValue(new Error('net'));
    clickInstallOk();
    expect(
      await screen.findByText('Please retry or contact an administrator.'),
    ).toBeInTheDocument();
  });

  it('latestVersion 尾链：releases 空落 item.latestVersion（`|| item.latestVersion` 右翼）', async () => {
    mDetail.mockResolvedValue({
      item: undefined,
      releases: [],
      manifest: undefined,
      capabilities: [],
    });
    mReleases.mockResolvedValue({ total: 0, releases: [] });
    renderPage();
    await waitFirstLoad();

    // item1.latestVersion='1.4.0': both detail and releases are empty -> falls to item.latestVersion
    await openInstallAndWait('ChatOps');
    clickInstallOk();
    await waitFor(() =>
      expect(mInstall).toHaveBeenCalledWith(expect.objectContaining({ releaseVersion: '1.4.0' })),
    );
    expect(await screen.findByText('已提交安装：ChatOps')).toBeInTheDocument();
  });

  it('成功 message 的 displayName 空兜底 name：安装 wiki → 「已提交安装：wiki」', async () => {
    // The same fixture also covers the tags-column combination wing: tags empty + defaultInstall true -> only the gold mark, no '-' fallback
    mList.mockResolvedValue({
      total: 1,
      items: [{ ...item2, installed: false, defaultInstall: true }],
    });
    mDetail.mockResolvedValue({
      item: undefined,
      releases: [],
      manifest: undefined,
      capabilities: [],
    });
    mReleases.mockResolvedValue({ total: 0, releases: [] });
    renderPage();

    expect(await screen.findByText('wiki', { selector: 'strong' })).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(1));

    // wiki and the id column's secondary text are identical: locate the row with a strong selector (openInstallAndWait does not apply)
    expect(screen.getByText('默认安装')).toBeInTheDocument();
    expect(screen.queryByText('-', { selector: 'td span' })).not.toBeInTheDocument();
    const row = screen.getByText('wiki', { selector: 'strong' }).closest('tr') as HTMLElement;
    fireEvent.click(within(row).getByRole('button', { name: '安装' }));
    expect(await screen.findByText('安装扩展: wiki')).toBeInTheDocument();
    expect(await screen.findByDisplayValue('system')).toBeInTheDocument();
    clickInstallOk();

    expect(await screen.findByText('已提交安装：wiki')).toBeInTheDocument();
  });
});

describe('扩展商店 权限与跳转', () => {
  it('canExtensionsManage=false：未安装行的安装按钮也禁用，详情仍可用', async () => {
    mockCanManage.mockReturnValue(false);
    renderPage();
    await waitFirstLoad();

    const rowChat = screen.getByText('ChatOps').closest('tr') as HTMLElement;
    expect(within(rowChat).getByRole('button', { name: '安装' })).toBeDisabled();
    expect(within(rowChat).getByRole('button', { name: '详情' })).toBeEnabled();

    fireEvent.click(within(rowChat).getByRole('button', { name: '安装' }));
    await new Promise((r) => setTimeout(r, 30));
    expect(mDetail).not.toHaveBeenCalled();
    expect(mReleases).not.toHaveBeenCalled();
  });

  it('定位 Alert 的「查看安装列表」→ history.push 安装页', async () => {
    renderPage();
    await waitFirstLoad();

    fireEvent.click(screen.getByRole('button', { name: '查看安装列表' }));
    expect(mockHistoryPush).toHaveBeenCalledWith('/system/extensions/installations');
  });
});

// ---- OPEN-ISSUES #46 batch 3 write-path UI wiring: register / list-unlist / publish version / delete ----

/** Open a row's "more" menu and click the given item (a previous menu may linger in the DOM; take the target item in the last visible menu; row anchor text may double-hit within the row - e.g. the wiki row's displayName and ID columns each carry one - take the first, both belong to the same row) */
async function openMoreAndClick(rowTitle: string, menuItem: string) {
  const row = screen.getAllByText(rowTitle)[0].closest('tr') as HTMLElement;
  fireEvent.click(within(row).getByRole('button', { name: 'more-actions' }));
  const item = await waitFor(() => {
    const items = Array.from(
      document.querySelectorAll(
        '.ant-dropdown:not(.ant-dropdown-hidden) .ant-dropdown-menu-title-content',
      ),
    ).filter((el) => el.textContent === menuItem);
    expect(items.length).toBeGreaterThan(0);
    return items[items.length - 1] as HTMLElement;
  });
  fireEvent.click(item);
}

/** Click the latest dialog footer's primary button (the "OK" text gets antd's double-CJK-character spacing; click by selector) */
function clickModalOk() {
  const ok = document.querySelector('.ant-modal-footer .ant-btn-primary') as HTMLButtonElement;
  expect(ok).not.toBeNull();
  fireEvent.click(ok);
}

/** Locate the delete confirm dialog: antd 6's modal.confirm renders the title into both .ant-modal-title and .ant-modal-confirm-title (a global findByText hits two copies), so anchor the target dialog by the .ant-modal-confirm container + the entry name inside its content. */
async function findDeleteConfirm(itemName: string) {
  return await waitFor(() => {
    const confirms = Array.from(document.querySelectorAll('.ant-modal-confirm'));
    const target = confirms.find((c) => c.textContent?.includes(itemName));
    expect(target).toBeTruthy();
    return target as HTMLElement;
  });
}

/** Mapper fallback copy (a plain Error -> code unknown -> the fixed message) */
const GENERIC_MSG = 'Please retry or contact an administrator.';

/** Toast assertion convention: antd message nodes mount on body, disappear after 3s and cannot be removed (removing the container makes later toasts render into a detached node and the internal removeChild throw NotFoundError - first-version measurement). Switch to counting assertions - take a baseline before the action, wait for the count to grow after; notices mid-leave-animation (className contains leave) are not counted. */
function toastCount(text: string) {
  return Array.from(document.querySelectorAll('.ant-message-notice')).filter(
    (n) => !n.className.includes('leave') && n.textContent?.includes(text),
  ).length;
}

async function expectToastGrew(text: string, before: number) {
  await waitFor(() => expect(toastCount(text)).toBeGreaterThan(before));
}

describe('扩展商店 管理动作（登记/上下架/发布/删除）', () => {
  it('登记：表单提交载荷（extensionId trim + 默认 kind/status + 全可选字段 trim）+ 成功提示 + reload', async () => {
    renderPage();
    await waitFirstLoad();

    fireEvent.click(screen.getByRole('button', { name: /登记扩展/ }));
    expect(await screen.findByText('登记扩展到目录')).toBeInTheDocument();
    fireEvent.change(screen.getByPlaceholderText('com.example.myextension'), {
      target: { value: '  com.example.new  ' },
    });
    // Fill every optional field (whitespace on both sides to verify trim); summary has no placeholder, anchor by label
    fireEvent.change(screen.getByPlaceholderText('My Extension'), {
      target: { value: '  My Extension  ' },
    });
    fireEvent.change(screen.getByPlaceholderText('external'), {
      target: { value: '  external  ' },
    });
    fireEvent.change(screen.getByLabelText('简介'), {
      target: { value: '  A chat extension  ' },
    });
    fireEvent.change(screen.getByPlaceholderText('https://example.com/icon.png'), {
      target: { value: '  https://example.com/icon.png  ' },
    });
    fireEvent.change(screen.getByPlaceholderText('https://example.com'), {
      target: { value: '  https://example.com  ' },
    });
    clickModalOk();

    await waitFor(() =>
      expect(mCreate).toHaveBeenCalledWith(
        expect.objectContaining({
          extensionId: 'com.example.new',
          displayName: 'My Extension',
          vendor: 'external',
          summary: 'A chat extension',
          iconUrl: 'https://example.com/icon.png',
          homepageUrl: 'https://example.com',
          kind: 'community',
          status: 'active',
        }),
      ),
    );
    expect(await screen.findByText('已登记到目录')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
  });

  it('登记重复 409：冲突文案、弹窗不关、不 reload', async () => {
    mCreate.mockRejectedValueOnce({ response: { status: 409 } });
    renderPage();
    await waitFirstLoad();

    fireEvent.click(screen.getByRole('button', { name: /登记扩展/ }));
    fireEvent.change(await screen.findByPlaceholderText('com.example.myextension'), {
      target: { value: 'com.example.dup' },
    });
    clickModalOk();

    expect(await screen.findByText('登记失败：该扩展 ID 已存在于目录')).toBeInTheDocument();
    expect(screen.getByText('登记扩展到目录')).toBeInTheDocument();
    expect(mList).toHaveBeenCalledTimes(1);
  });

  it('下架：行更多菜单提交 status=delisted 并 reload；上架对称（inactive 行）；displayName 空回退 name', async () => {
    renderPage();
    await waitFirstLoad();

    await openMoreAndClick('ChatOps', '下架');
    await waitFor(() => expect(mUpdate).toHaveBeenCalledWith('chatops', { status: 'delisted' }));
    expect(await screen.findByText('已下架：ChatOps')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));

    await openMoreAndClick('Legacy', '上架');
    await waitFor(() => expect(mUpdate).toHaveBeenCalledWith('legacy', { status: 'active' }));
    expect(await screen.findByText('已上架：Legacy')).toBeInTheDocument();

    // wiki row displayName empty -> the success toast falls back to name (the L371 `displayName || name` empty wing)
    await openMoreAndClick('wiki', '下架');
    await waitFor(() => expect(mUpdate).toHaveBeenCalledWith('wiki', { status: 'delisted' }));
    expect(await screen.findByText('已下架：wiki')).toBeInTheDocument();
  });

  it('发布版本：manifest 非法被前端拦截不调接口；合法 JSON 解析进载荷', async () => {
    renderPage();
    await waitFirstLoad();

    await openMoreAndClick('ChatOps', '发布版本');
    expect(await screen.findByText('发布版本: ChatOps')).toBeInTheDocument();

    // Invalid manifest: the validator intercepts, the API is not called
    fireEvent.change(screen.getByPlaceholderText('1.2.3'), { target: { value: '1.5.0' } });
    fireEvent.change(screen.getByPlaceholderText('{"capabilities": []}'), {
      target: { value: 'not-json' },
    });
    clickModalOk();
    await waitFor(() => expect(screen.getByText('Manifest JSON 格式不正确')).toBeInTheDocument());
    expect(mPublish).not.toHaveBeenCalled();

    // Valid manifest: parsed into an object in the payload (all optional fields filled + the trim wing)
    fireEvent.change(screen.getByPlaceholderText('{"capabilities": []}'), {
      target: { value: '{"capabilities":["cap.echo"]}' },
    });
    fireEvent.change(screen.getByPlaceholderText('0.0.1'), {
      target: { value: '  0.0.9  ' },
    });
    fireEvent.change(screen.getByPlaceholderText('packs/com.example-1.2.3.tgz'), {
      target: { value: '  packs/chatops-1.5.0.tgz  ' },
    });
    fireEvent.change(screen.getByPlaceholderText('sha256:...'), {
      target: { value: '  sha256:abc123  ' },
    });
    fireEvent.change(screen.getByLabelText('Changelog'), {
      target: { value: '  first release  ' },
    });
    clickModalOk();
    await waitFor(() =>
      expect(mPublish).toHaveBeenCalledWith(
        'chatops',
        expect.objectContaining({
          version: '1.5.0',
          releaseChannel: 'stable',
          minCoreVersion: '0.0.9',
          packageRef: 'packs/chatops-1.5.0.tgz',
          checksum: 'sha256:abc123',
          changelog: 'first release',
          manifest: { capabilities: ['cap.echo'] },
        }),
      ),
    );
    expect(await screen.findByText('版本已发布')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
  });

  it('删除：确认弹窗后调用删除；409 冲突透出「先卸载」文案', async () => {
    renderPage();
    await waitFirstLoad();

    await openMoreAndClick('ChatOps', '删除');
    const confirm1 = await findDeleteConfirm('ChatOps');
    fireEvent.click(
      confirm1.querySelector('.ant-modal-confirm-btns .ant-btn-dangerous') as HTMLButtonElement,
    );
    await waitFor(() => expect(mDelete).toHaveBeenCalledWith('chatops'));
    expect(await screen.findByText('已删除（含历史版本）')).toBeInTheDocument();

    // Active install blocks it: 409 (wiki row displayName empty -> the confirm title's name fallback wing)
    mDelete.mockRejectedValueOnce({ response: { status: 409 } });
    await openMoreAndClick('wiki', '删除');
    const confirm2 = await findDeleteConfirm('wiki');
    fireEvent.click(
      confirm2.querySelector('.ant-modal-confirm-btns .ant-btn-dangerous') as HTMLButtonElement,
    );
    expect(await screen.findByText('删除失败：存在活跃安装实例，请先卸载')).toBeInTheDocument();
  });

  it('导入扩展包：上传 .tgz 调导入接口，成功提示带版本号并 reload', async () => {
    renderPage();
    await waitFirstLoad();

    expect(screen.getByText('导入扩展包')).toBeInTheDocument();
    const input = document.querySelector('input[type="file"]') as HTMLInputElement;
    expect(input).not.toBeNull();
    const pack = new File([new Uint8Array([0x1f, 0x8b])], 'chatops-2.0.0.tgz', {
      type: 'application/gzip',
    });
    fireEvent.change(input, { target: { files: [pack] } });

    await waitFor(() => expect(mImport).toHaveBeenCalledWith(pack));
    expect(await screen.findByText('已导入并发布版本 2.0.0')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
  });

  it('导入扩展包 409：版本已存在透出冲突文案，不 reload', async () => {
    mImport.mockRejectedValueOnce({ response: { status: 409 } });
    renderPage();
    await waitFirstLoad();

    const input = document.querySelector('input[type="file"]') as HTMLInputElement;
    fireEvent.change(input, {
      target: {
        files: [new File([new Uint8Array([0x1f, 0x8b])], 'chatops-2.0.0.tgz')],
      },
    });
    expect(await screen.findByText('导入失败：该版本已存在')).toBeInTheDocument();
    expect(mList).toHaveBeenCalledTimes(1);
  });

  it('通用错误翼：导入/上下架/删除 非 409 → mapper 兜底文案', async () => {
    // fake timers freeze antd message's 3s auto-dismiss: this case's three steps share the counting
    // toast assertions; under load when the event loop stalls >5s the assertion window misses the toast entirely (an existing
    // flake, registered in todo.md). RTL waitFor detects fake timers and steps by interval
    // (wait-for.js advanceTimersByTime), so the message render chain is unaffected;
    // toast-dismiss timing is frozen and the count is monotonic, so assertions no longer depend on a real 3s window.
    jest.useFakeTimers();
    try {
      await runGenericErrorFlow();
    } finally {
      jest.useRealTimers();
    }
  });

  async function runGenericErrorFlow() {
    mImport.mockRejectedValueOnce(new Error('network down'));
    mUpdate.mockRejectedValueOnce(new Error('network down'));
    mDelete.mockRejectedValueOnce(new Error('network down'));
    renderPage();
    await waitFirstLoad();

    // Import: plain Error (no response.data) -> unknown fallback
    let before = toastCount(GENERIC_MSG);
    const input = document.querySelector('input[type="file"]') as HTMLInputElement;
    fireEvent.change(input, {
      target: { files: [new File([new Uint8Array([0x1f, 0x8b])], 'p.tgz')] },
    });
    await waitFor(() => expect(mImport).toHaveBeenCalled());
    await expectToastGrew(GENERIC_MSG, before);

    // List/unlist: the catch goes through mapExtensionError (no 409 special-case branch)
    before = toastCount(GENERIC_MSG);
    await openMoreAndClick('ChatOps', '下架');
    await waitFor(() => expect(mUpdate).toHaveBeenCalledWith('chatops', { status: 'delisted' }));
    await expectToastGrew(GENERIC_MSG, before);

    // Delete: the generic failure wing after confirming
    before = toastCount(GENERIC_MSG);
    await openMoreAndClick('ChatOps', '删除');
    const confirm = await findDeleteConfirm('ChatOps');
    fireEvent.click(
      confirm.querySelector('.ant-modal-confirm-btns .ant-btn-dangerous') as HTMLButtonElement,
    );
    await waitFor(() => expect(mDelete).toHaveBeenCalledWith('chatops'));
    await expectToastGrew(GENERIC_MSG, before);
  }

  it('登记通用错误翼：兜底文案、弹窗保持', async () => {
    mCreate.mockRejectedValueOnce(new Error('server down'));
    renderPage();
    await waitFirstLoad();

    fireEvent.click(screen.getByRole('button', { name: /登记扩展/ }));
    fireEvent.change(await screen.findByPlaceholderText('com.example.myextension'), {
      target: { value: 'com.example.new' },
    });
    const before = toastCount(GENERIC_MSG);
    clickModalOk();

    await expectToastGrew(GENERIC_MSG, before);
    expect(screen.getByText('登记扩展到目录')).toBeInTheDocument();
  });

  it('发布 409 与通用错误翼：冲突/兜底文案、弹窗保持', async () => {
    mPublish
      .mockRejectedValueOnce({ response: { status: 409 } })
      .mockRejectedValueOnce(new Error('publish down'));
    renderPage();
    await waitFirstLoad();

    await openMoreAndClick('ChatOps', '发布版本');
    expect(await screen.findByText('发布版本: ChatOps')).toBeInTheDocument();
    fireEvent.change(screen.getByPlaceholderText('1.2.3'), { target: { value: '1.5.0' } });
    fireEvent.change(screen.getByPlaceholderText('{"capabilities": []}'), {
      target: { value: '{"capabilities":["cap.echo"]}' },
    });
    const conflict = '发布失败：该版本已存在';
    let before = toastCount(conflict);
    clickModalOk();

    // 409: the dedicated conflict copy, the dialog stays open
    await expectToastGrew(conflict, before);
    expect(screen.getByText('发布版本: ChatOps')).toBeInTheDocument();

    // The form values are kept, resubmitting -> the generic fallback wing
    before = toastCount(GENERIC_MSG);
    clickModalOk();
    await waitFor(() => expect(mPublish).toHaveBeenCalledTimes(2));
    await expectToastGrew(GENERIC_MSG, before);
    expect(screen.getByText('发布版本: ChatOps')).toBeInTheDocument();
  });

  it('发布 onClose：关闭后弹窗内容卸载（destroyOnHidden）', async () => {
    renderPage();
    await waitFirstLoad();

    await openMoreAndClick('ChatOps', '发布版本');
    expect(await screen.findByText('发布版本: ChatOps')).toBeInTheDocument();
    fireEvent.click(document.querySelector('.ant-modal-close') as HTMLButtonElement);
    await waitFor(() => expect(screen.queryByText('发布版本: ChatOps')).toBeNull());
  });

  it('登记 onClose：点 X 关闭登记弹窗（destroyOnHidden 卸载）', async () => {
    renderPage();
    await waitFirstLoad();

    fireEvent.click(screen.getByRole('button', { name: /登记扩展/ }));
    expect(await screen.findByText('登记扩展到目录')).toBeInTheDocument();
    fireEvent.click(document.querySelector('.ant-modal-close') as HTMLButtonElement);
    await waitFor(() => expect(screen.queryByText('登记扩展到目录')).toBeNull());
  });

  it('安装弹窗 onCancel：点 X 后弹窗隐藏（无 destroyOnHidden，壳残留 display:none）', async () => {
    renderPage();
    await waitFirstLoad();
    await openInstallAndWait('ChatOps');

    fireEvent.click(document.querySelector('.ant-modal-close') as HTMLButtonElement);
    // antd6 leaves the closed shell in the DOM (display:none); assert visibility rather than null
    await waitFor(() => expect(screen.getByText('安装扩展: ChatOps')).not.toBeVisible());
  });
});
