/**
 * The upgrade-extension dialog unit test (coverage inspection:
 * UpgradeModal.tsx 151 lines 0% -> closed, second in the Extensions
 * cluster's remaining order).
 *
 * Locked contracts: opening fetches the catalog's version list
 * (loading settles), the current-version backfill arm (when releases
 * lack row.releaseVersion and releases is non-empty, one item is
 * fronted; an empty releaseVersion fronts nothing), the empty-version
 * submit interception (a warning, upgradeExtension never reached),
 * the success chain (upgrade -> a success message -> onClose ->
 * onUpgraded), the failure arm's four branches (missing_dependency /
 * version_mismatch / dependency_cycle's structured copy + the unknown
 * fallback message; the three structured branches keep the dialog
 * open), and the close/empty-row guard (no request sent).
 *
 * Mock conventions: the two services/api/extensions functions
 * jest.mocked; adapter / mapExtensionError use the real
 * implementations (same as index.test); the @umijs/max local mock.
 * App.useApp's message renders really under the <App> wrapper.
 *
 * Boundary (honest): handleOk's `if (!row) return` guard is
 * UI-unreachable (the OK button is clickable only while the dialog
 * is open and the effect has already fetched by row; when row is
 * null the same guard already blocks the effect); the open=false
 * guard case's no-request locks the equivalent premise.
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import UpgradeModal from '../UpgradeModal';
import type { ExtensionInstallationItem } from '@/services/api/extensions';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/extensions', () => ({
  listExtensionCatalogReleases: jest.fn(),
  upgradeExtension: jest.fn(),
}));

jest.mock('@umijs/max', () => ({
  useIntl: () => ({
    formatMessage: (opts: { defaultMessage?: string }) => opts.defaultMessage ?? '',
  }),
}));

import { listExtensionCatalogReleases, upgradeExtension } from '@/services/api/extensions';

const mReleases = listExtensionCatalogReleases as jest.MockedFunction<
  typeof listExtensionCatalogReleases
>;
const mUpgrade = upgradeExtension as jest.MockedFunction<typeof upgradeExtension>;

const row: ExtensionInstallationItem = {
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

function renderModal(props?: Partial<React.ComponentProps<typeof UpgradeModal>>) {
  const onClose = jest.fn();
  const onUpgraded = jest.fn().mockResolvedValue(undefined);
  const utils = render(
    <App>
      <UpgradeModal open row={row} onClose={onClose} onUpgraded={onUpgraded} {...props} />
    </App>,
  );
  return { ...utils, onClose, onUpgraded };
}

/** Pick an option in the version dropdown (click the visible content so it bubbles to the option's onClick) */
async function pickVersion(label: string) {
  fireEvent.mouseDown(document.querySelector('.ant-select') as HTMLElement);
  const dropdown = document.querySelector('.ant-select-dropdown') as HTMLElement;
  expect(dropdown).not.toBeNull();
  fireEvent.click(
    within(dropdown).getByText(label, { selector: '.ant-select-item-option-content' }),
  );
}

/** Click the dialog footer's primary button (the OK label gets antd's two-character spacing, so click by selector) */
function clickOk() {
  const ok = document.querySelector('.ant-modal-footer .ant-btn-primary') as HTMLButtonElement;
  expect(ok).not.toBeNull();
  fireEvent.click(ok);
}

beforeEach(() => {
  jest.clearAllMocks();
  mReleases.mockResolvedValue({
    total: 2,
    releases: [
      {
        version: '1.5.0',
        releaseChannel: 'stable',
        minCoreVersion: '0.0.1',
        publishedAt: 1,
        changelog: '',
      },
      {
        version: '1.4.0',
        releaseChannel: 'stable',
        minCoreVersion: '0.0.1',
        publishedAt: 1,
        changelog: '',
      },
    ],
  });
  mUpgrade.mockResolvedValue({ status: 'upgrading' } as never);
});

describe('升级扩展弹窗 版本列表加载', () => {
  it('打开拉取目录 releases；当前版本已在列表 → 不重复前置', async () => {
    renderModal();
    await waitFor(() => expect(mReleases).toHaveBeenCalledWith('chatops'));

    await pickVersion('1.5.0');
    await pickVersion('1.4.0');
    // the dropdown shows no backfilled duplicate (the backfill arm not triggered: hasCurrent=true)
    fireEvent.mouseDown(document.querySelector('.ant-select') as HTMLElement);
    const dropdown = document.querySelector('.ant-select-dropdown') as HTMLElement;
    expect(
      within(dropdown).getAllByText('1.4.0', { selector: '.ant-select-item-option-content' }),
    ).toHaveLength(1);
  });

  it('当前版本补齐翼：releases 不含 row.releaseVersion → 前置补一项', async () => {
    mReleases.mockResolvedValue({
      total: 1,
      releases: [
        {
          version: '2.0.0',
          releaseChannel: 'stable',
          minCoreVersion: '0.0.1',
          publishedAt: 1,
          changelog: '',
        },
      ],
    });
    renderModal();
    await waitFor(() => expect(mReleases).toHaveBeenCalledTimes(1));

    await pickVersion('1.4.0'); // the backfilled item being pickable proves it is listed
    await pickVersion('2.0.0');
  });

  it('releaseVersion 为空 → 不补齐，选项即 releases 原集', async () => {
    mReleases.mockResolvedValue({
      total: 1,
      releases: [
        {
          version: '2.0.0',
          releaseChannel: 'stable',
          minCoreVersion: '0.0.1',
          publishedAt: 1,
          changelog: '',
        },
      ],
    });
    renderModal({ row: { ...row, releaseVersion: '' } });
    await waitFor(() => expect(mReleases).toHaveBeenCalledTimes(1));

    fireEvent.mouseDown(document.querySelector('.ant-select') as HTMLElement);
    const dropdown = document.querySelector('.ant-select-dropdown') as HTMLElement;
    // the options are exactly releases' original set: no backfilled current version (an empty releaseVersion fronts nothing)
    expect(
      within(dropdown).getAllByText('2.0.0', { selector: '.ant-select-item-option-content' }),
    ).toHaveLength(1);
    expect(within(dropdown).queryByText('1.4.0')).not.toBeInTheDocument();
  });

  it('open=false 守卫：不发请求', async () => {
    renderModal({ open: false, row: null });
    await new Promise((r) => setTimeout(r, 20));
    expect(mReleases).not.toHaveBeenCalled();
    expect(mUpgrade).not.toHaveBeenCalled();
  });
});

describe('升级扩展弹窗 提交链', () => {
  it('空版本提交拦截：warning + 不触达 upgradeExtension', async () => {
    renderModal();
    await waitFor(() => expect(mReleases).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(document.querySelector('.ant-select')).not.toBeNull());

    clickOk();
    expect(await screen.findByText('请输入目标版本')).toBeInTheDocument();
    expect(mUpgrade).not.toHaveBeenCalled();
  });

  it('成功链：选版本 → upgradeExtension → 成功 message → onClose + onUpgraded', async () => {
    const { onClose, onUpgraded } = renderModal();
    await waitFor(() => expect(mReleases).toHaveBeenCalledTimes(1));

    await pickVersion('1.5.0');
    clickOk();

    await waitFor(() => expect(mUpgrade).toHaveBeenCalledWith(7, '1.5.0'));
    expect(await screen.findByText('升级请求已提交')).toBeInTheDocument();
    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(onUpgraded).toHaveBeenCalledTimes(1));
  });

  it('missing_dependency：结构化文案 + 弹窗保持开启', async () => {
    mUpgrade.mockRejectedValue({
      response: { data: { details: { code: 'missing_dependency', dependency: 'audit-log' } } },
    });
    const { onClose } = renderModal();
    await waitFor(() => expect(mReleases).toHaveBeenCalledTimes(1));

    await pickVersion('1.5.0');
    clickOk();

    await waitFor(() => expect(mUpgrade).toHaveBeenCalledWith(7, '1.5.0'));
    expect(await screen.findByText('升级失败，缺少依赖扩展：audit-log')).toBeInTheDocument();
    expect(onClose).not.toHaveBeenCalled();

    // details without dependency -> the unknown fallback arm
    mUpgrade.mockRejectedValue({
      response: { data: { details: { code: 'missing_dependency' } } },
    });
    await pickVersion('1.5.0');
    clickOk();
    expect(await screen.findByText('升级失败，缺少依赖扩展：unknown')).toBeInTheDocument();
  });

  it('version_mismatch：依赖/要求/当前三段文案', async () => {
    mUpgrade.mockRejectedValue({
      response: {
        data: {
          details: {
            code: 'version_mismatch',
            dependency: 'chat-bridge',
            requiredVersion: '2.0.0',
            currentVersion: '1.0.0',
          },
        },
      },
    });
    renderModal();
    await waitFor(() => expect(mReleases).toHaveBeenCalledTimes(1));

    await pickVersion('1.5.0');
    clickOk();

    expect(
      await screen.findByText('升级失败，依赖版本不匹配：chat-bridge，要求 2.0.0，当前 1.0.0'),
    ).toBeInTheDocument();

    // all three details fields missing -> the unknown / - / - fallback arm
    mUpgrade.mockRejectedValue({
      response: { data: { details: { code: 'version_mismatch' } } },
    });
    await pickVersion('1.5.0');
    clickOk();
    expect(
      await screen.findByText('升级失败，依赖版本不匹配：unknown，要求 -，当前 -'),
    ).toBeInTheDocument();
  });

  it('dependency_cycle：循环依赖文案', async () => {
    mUpgrade.mockRejectedValue({
      response: { data: { details: { code: 'dependency_cycle', dependency: 'loop-ext' } } },
    });
    renderModal();
    await waitFor(() => expect(mReleases).toHaveBeenCalledTimes(1));

    await pickVersion('1.5.0');
    clickOk();

    expect(await screen.findByText('升级失败，检测到循环依赖：loop-ext')).toBeInTheDocument();

    // details without dependency -> the unknown fallback arm
    mUpgrade.mockRejectedValue({
      response: { data: { details: { code: 'dependency_cycle' } } },
    });
    await pickVersion('1.5.0');
    clickOk();
    expect(await screen.findByText('升级失败，检测到循环依赖：unknown')).toBeInTheDocument();
  });

  it('unknown 兜底：非 HTTP 错误走 uiErr.message', async () => {
    mUpgrade.mockRejectedValue(new Error('plain'));
    renderModal();
    await waitFor(() => expect(mReleases).toHaveBeenCalledTimes(1));

    await pickVersion('1.5.0');
    clickOk();

    expect(
      await screen.findByText('Please retry or contact an administrator.'),
    ).toBeInTheDocument();
  });
});
