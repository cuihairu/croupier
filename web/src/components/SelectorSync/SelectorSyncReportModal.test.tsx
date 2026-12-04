/** SelectorSyncReportModal coverage: dry-run plan loading (open/pageKey guards, bindingIds passthrough), load failure (Error / non-Error two err shapes) and retry, empty plan and field defaults (|| fallbacks), full report rendering (7 action tags, high/low confidence, changed/executionModeFixed/functionId, input/output/manual blocks and newTarget/newSource/required default shapes), change counts, remaining error-level diagnostic warnings (with slice(0,8)) and clearing to success, Popconfirm-confirmed apply success (message.success/onApplied/withdraw the button) and apply failure (Error / non-Error), apply's auto-publish feedback three states (autoPublished success / autoPublishError=publish_permission_required / autoPublishError other cause). */
import React from 'react';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { message } from 'antd';
import SelectorSyncReportModal from './SelectorSyncReportModal';
import { getPageDraft, syncPageSelectors } from '@/services/api/pages';
import type { BindingSelectorSyncReport, Diagnostic, PageSpecDraft } from '@/types/dashboard';

jest.mock('@/services/api/pages');

const mockedGetDraft = jest.mocked(getPageDraft);
const mockedSync = jest.mocked(syncPageSelectors);
const successSpy = jest.spyOn(message, 'success');
const warningSpy = jest.spyOn(message, 'warning');
const errorSpy = jest.spyOn(message, 'error');

const PAGE_KEY = 'demo-page';
type SyncResp = Awaited<ReturnType<typeof syncPageSelectors>>;

const syncResponse = (partial: Partial<SyncResp>): SyncResp =>
  ({
    pageKey: PAGE_KEY,
    dryRun: true,
    applied: false,
    draftRevision: 7,
    ...partial,
  }) as SyncResp;

const errorDiag = (code: string): Diagnostic => ({
  code,
  severity: 'error',
  message: `错误-${code}`,
});

/** full report: cover all actions, three confidence states, required/newTarget/newSource present or not */
const fullReport: BindingSelectorSyncReport[] = [
  {
    bindingId: 'bind-1',
    functionId: 'player.list',
    changed: true,
    executionModeFixed: true,
    input: [
      { target: 'uid', action: 'kept', reason: '输入-保留' },
      {
        target: 'oldName',
        action: 'renamed',
        newTarget: 'newName',
        confidence: 'high',
        reason: '输入-重映射',
      },
      { target: 'legacy', action: 'removed', confidence: 'low', reason: '输入-摘除' },
      { target: 'extra', action: 'added', reason: '输入-补齐' },
      { target: 'score', action: 'type_changed', reason: '输入-类型变化' },
    ],
    output: [
      {
        stateKey: 'rows',
        source: 'items',
        action: 'shape_updated',
        required: true,
        confidence: 'high',
        reason: '输出-形状更新',
      },
      {
        stateKey: 'total',
        source: 'count',
        action: 'renamed',
        newSource: 'count.v2',
        required: false,
        reason: '输出-重映射',
      },
      {
        stateKey: 'flag',
        source: 'ok',
        action: 'manual_required',
        required: false,
        reason: '输出-需人工',
      },
    ],
    manual: [{ code: 'M001', severity: 'warning', message: '人工项-1' }],
  },
  {
    bindingId: 'bind-2',
    changed: false,
    output: [
      {
        stateKey: 'empty-src',
        source: '',
        action: 'kept',
        newSource: '',
        required: false,
        reason: '输出-空串',
      },
    ],
  },
  { bindingId: 'bind-3', changed: false },
];

const renderModal = (props?: Partial<React.ComponentProps<typeof SelectorSyncReportModal>>) =>
  render(<SelectorSyncReportModal open pageKey={PAGE_KEY} onClose={jest.fn()} {...props} />);

/** the Popconfirm overlay's OK button (antd default English locale) */
const clickPopconfirmOk = async (title: string) => {
  const root = await waitFor(() => {
    const node = Array.from(document.querySelectorAll('.ant-popover')).find((n) =>
      n.textContent?.includes(title),
    );
    if (!node) throw new Error(`popconfirm ${title} 未渲染`);
    return node as HTMLElement;
  });
  fireEvent.click(within(root).getByRole('button', { name: 'OK' }));
};

beforeEach(() => {
  jest.clearAllMocks();
  mockedGetDraft.mockResolvedValue({ draftRevision: 7 } as unknown as PageSpecDraft);
});

describe('SelectorSyncReportModal：dry-run 计划加载', () => {
  it('open=false / pageKey 为空 不触发加载；随后打开才请求', async () => {
    const { rerender } = render(
      <SelectorSyncReportModal open={false} pageKey={PAGE_KEY} onClose={jest.fn()} />,
    );
    expect(mockedGetDraft).not.toHaveBeenCalled();

    rerender(<SelectorSyncReportModal open pageKey={PAGE_KEY} onClose={jest.fn()} />);
    await waitFor(() => expect(mockedGetDraft).toHaveBeenCalledWith(PAGE_KEY));
  });

  it('pageKey 为空字符串时同样短路', () => {
    renderModal({ pageKey: '' });
    expect(mockedGetDraft).not.toHaveBeenCalled();
  });

  it('打开即 dry-run：带 draftRevision 与 bindingIds，标题含 pageKey', async () => {
    mockedSync.mockResolvedValueOnce(syncResponse({ syncedBindings: fullReport }));
    renderModal({ bindingIds: ['bind-1'] });

    await screen.findByText('bind-1');
    expect(mockedSync).toHaveBeenCalledWith(PAGE_KEY, {
      draftRevision: 7,
      dryRun: true,
      bindingIds: ['bind-1'],
    });
    expect(screen.getByText('一键同步 Selector（demo-page）')).toBeInTheDocument();
  });

  it('加载失败（Error）：错误 Alert 展示 message，重试后恢复', async () => {
    mockedGetDraft.mockRejectedValueOnce(new Error('后端 500'));
    renderModal();

    expect(await screen.findByText('加载同步计划失败')).toBeInTheDocument();
    expect(screen.getByText('后端 500')).toBeInTheDocument();
    fireEvent.click(screen.getByText('重试'));
    mockedSync.mockResolvedValueOnce(syncResponse({}));
    expect(await screen.findByText('没有需要同步的 binding')).toBeInTheDocument();
    expect(mockedGetDraft).toHaveBeenCalledTimes(2);
  });

  it('dry-run 抛非 Error：errorText 回落通用兜底文案（AUD-030）', async () => {
    // AUD-030: a non-Error reject value no longer outputs String(err) directly - extractErrorMessage falls back to generic text.
    mockedSync.mockRejectedValueOnce('裸字符串错误');
    renderModal();

    expect(await screen.findByText('请求失败')).toBeInTheDocument();
    expect(screen.getByText('加载同步计划失败')).toBeInTheDocument();
  });
});

describe('SelectorSyncReportModal：报告渲染', () => {
  it('空计划（响应缺字段走 || 兜底）：info Alert、无应用按钮、无尾部 Alert', async () => {
    mockedSync.mockResolvedValueOnce({
      pageKey: PAGE_KEY,
      dryRun: true,
      applied: false,
      draftRevision: 7,
    } as SyncResp);
    renderModal();

    expect(await screen.findByText('没有需要同步的 binding')).toBeInTheDocument();
    expect(screen.queryByText('应用同步到草稿')).toBeNull();
    expect(screen.queryByText('同步后无错误级诊断，可尝试发布')).toBeNull();
    expect(screen.queryByText(/条错误级诊断/)).toBeNull();
  });

  it('完整报告：7 种动作 tag、双置信度、区块与计数', async () => {
    mockedSync.mockResolvedValueOnce(
      syncResponse({
        syncedBindings: fullReport,
        remainingDiagnostics: [
          errorDiag('E1'),
          { code: 'W1', severity: 'warning', message: '警告-1' },
        ],
      }),
    );
    renderModal();

    expect(await screen.findByText('bind-1')).toBeInTheDocument();
    // the action-tag full set (kept appears once in the bind-1 input and once in the bind-2 output, use AllBy)
    for (const label of ['保留', '重映射', '摘除', '补齐', '类型变化', '形状更新']) {
      expect(screen.getAllByText(label).length).toBeGreaterThan(0);
    }
    expect(screen.getAllByText('需人工处理').length).toBeGreaterThanOrEqual(2);
    // confidence (high appears once in the input and once in the output, use AllBy)
    expect(screen.getAllByText('精确匹配').length).toBeGreaterThan(0);
    expect(screen.getByText('启发式')).toBeInTheDocument();
    // binding-level marks
    expect(screen.getByText('有变更')).toBeInTheDocument();
    expect(screen.getAllByText('无变更').length).toBe(2);
    expect(screen.getByText('执行模式已修正')).toBeInTheDocument();
    expect(screen.getByText('player.list')).toBeInTheDocument();
    // block titles and the remap arrow on both sides (the output mapping appears once in bind-1 and once in bind-2)
    expect(screen.getByText('输入映射')).toBeInTheDocument();
    expect(screen.getAllByText('输出映射').length).toBe(2);
    expect(screen.getByText('oldName')).toBeInTheDocument();
    expect(screen.getByText('newName')).toBeInTheDocument();
    // output required, empty-string placeholder (newSource:'' ternary false does not render -> only the source side) and a non-empty newSource
    expect(screen.getByText('必需')).toBeInTheDocument();
    expect(screen.getAllByText('""').length).toBe(1);
    expect(screen.getByText('count.v2')).toBeInTheDocument();
    // manual items
    expect(screen.getByText('M001')).toBeInTheDocument();
    expect(screen.getByText('人工项-1')).toBeInTheDocument();
    // change counts (FormattedMessage does not interpolate, assert literally)
    expect(screen.getByText('{count} 个 binding 将被修改；其余保留原样')).toBeInTheDocument();
    // remaining error-level diagnostic warnings (only error is counted, warning is filtered)
    const alert = screen
      .getByText('同步后仍有 1 条错误级诊断，发布会继续被阻断；请处理「需人工处理」项后重试')
      .closest('.ant-alert');
    expect(alert).not.toBeNull();
    expect(within(alert as HTMLElement).getByText('E1')).toBeInTheDocument();
    expect(within(alert as HTMLElement).queryByText('W1')).toBeNull();
    // the apply button is visible
    expect(screen.getByRole('button', { name: '应用同步到草稿' })).toBeInTheDocument();
  });

  it('剩余错误超 8 条时仅展示前 8 条', async () => {
    mockedSync.mockResolvedValueOnce(
      syncResponse({
        syncedBindings: fullReport,
        remainingDiagnostics: Array.from({ length: 9 }, (_, i) => errorDiag(`E${i + 1}`)),
      }),
    );
    renderModal();

    const alert = await waitFor(() => {
      const node = screen
        .getByText('同步后仍有 9 条错误级诊断，发布会继续被阻断；请处理「需人工处理」项后重试')
        .closest('.ant-alert');
      if (!node) throw new Error('warning alert 未渲染');
      return node as HTMLElement;
    });
    const items = within(alert).getAllByRole('listitem');
    expect(items.length).toBe(8);
    expect(within(alert).queryByText('E9')).toBeNull();
  });
});

describe('SelectorSyncReportModal：应用同步', () => {
  it('Popconfirm 确认后 apply：message.success、onApplied、按钮撤下、成功 Alert', async () => {
    mockedSync
      // dry-run
      .mockResolvedValueOnce(syncResponse({ syncedBindings: fullReport, remainingDiagnostics: [] }))
      // apply (the response missing syncedBindings/remainingDiagnostics -> || falls back to [])
      .mockResolvedValueOnce(syncResponse({ dryRun: false, applied: true, draftRevision: 8 }));
    const onApplied = jest.fn();
    renderModal({ onApplied });

    expect(await screen.findByText('同步后无错误级诊断，可尝试发布')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '应用同步到草稿' }));
    await clickPopconfirmOk('应用同步到草稿？');

    await waitFor(() => expect(mockedSync).toHaveBeenCalledTimes(2));
    expect(mockedSync).toHaveBeenLastCalledWith(PAGE_KEY, {
      draftRevision: 7,
      dryRun: false,
      bindingIds: undefined,
    });
    await waitFor(() =>
      expect(successSpy).toHaveBeenCalledWith('已应用到草稿（版本 8），请检查后手动发布'),
    );
    expect(onApplied).toHaveBeenCalledWith(8);
    // Alert and message toast (spy passthrough real rendering) each once
    expect(
      screen.getAllByText('已应用到草稿（版本 8），请检查后手动发布').length,
    ).toBeGreaterThanOrEqual(1);
    await waitFor(() =>
      expect(screen.queryByRole('button', { name: '应用同步到草稿' })).toBeNull(),
    );
  });

  it('apply 失败（Error）：message.error 带原因，按钮保留', async () => {
    mockedSync
      .mockResolvedValueOnce(syncResponse({ syncedBindings: fullReport, remainingDiagnostics: [] }))
      .mockRejectedValueOnce(new Error('版本冲突'));
    renderModal();

    await screen.findByText('bind-1');
    fireEvent.click(screen.getByRole('button', { name: '应用同步到草稿' }));
    await clickPopconfirmOk('应用同步到草稿？');

    await waitFor(() => expect(errorSpy).toHaveBeenCalledWith('应用同步失败：版本冲突'));
    expect(screen.getByRole('button', { name: '应用同步到草稿' })).toBeInTheDocument();
  });

  it('apply 失败（非 Error）：回落通用兜底文案拼接（AUD-030）', async () => {
    // AUD-030: a non-Error reject value no longer outputs String(err) directly - the concatenated paragraph falls back to generic text.
    mockedSync
      .mockResolvedValueOnce(syncResponse({ syncedBindings: fullReport, remainingDiagnostics: [] }))
      .mockRejectedValueOnce('oops');
    renderModal();

    await screen.findByText('bind-1');
    fireEvent.click(screen.getByRole('button', { name: '应用同步到草稿' }));
    await clickPopconfirmOk('应用同步到草稿？');

    await waitFor(() => expect(errorSpy).toHaveBeenCalledWith('应用同步失败：请求失败'));
  });

  it('关闭按钮与右上角 X 均回调 onClose', async () => {
    const onClose = jest.fn();
    mockedSync.mockResolvedValueOnce(syncResponse({}));
    renderModal({ onClose });

    await screen.findByText('没有需要同步的 binding');
    // antd two-CJK-char buttons auto-insert a space, tolerate with a regex
    fireEvent.click(screen.getByRole('button', { name: /关\s*闭/ }));
    expect(onClose).toHaveBeenCalledTimes(1);

    const closeIcon = document.querySelector('.ant-modal-close') as HTMLElement;
    expect(closeIcon).not.toBeNull();
    fireEvent.click(closeIcon);
    expect(onClose).toHaveBeenCalledTimes(2);
  });

  it('草稿版本缺失（draftRevision 为 null）：apply 前置守卫直接返回，不发起第二次同步', async () => {
    mockedGetDraft.mockResolvedValue({ draftRevision: null } as unknown as PageSpecDraft);
    mockedSync.mockResolvedValueOnce(syncResponse({ syncedBindings: fullReport }));
    renderModal();

    expect(await screen.findByText('bind-1')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: '应用同步到草稿' }));
    await clickPopconfirmOk('应用同步到草稿？');

    // guard returns: no second syncPageSelectors, no success hint, the apply button stays
    // (antd v6 Popconfirm's overlay leave animation does not unmount the node under jsdom, the close assertion is unreliable,
    // the guard semantics are carried by the sync count and the button's staying)
    await act(async () => {
      await Promise.resolve();
    });
    expect(mockedSync).toHaveBeenCalledTimes(1);
    expect(successSpy).not.toHaveBeenCalled();
    expect(screen.getByRole('button', { name: '应用同步到草稿' })).toBeInTheDocument();
  });

  it('apply 成功且未传 onApplied：可选回调安全跳过，成功提示照常', async () => {
    mockedSync
      .mockResolvedValueOnce(syncResponse({ syncedBindings: fullReport, remainingDiagnostics: [] }))
      .mockResolvedValueOnce(syncResponse({ dryRun: false, applied: true, draftRevision: 9 }));
    renderModal();

    await screen.findByText('bind-1');
    fireEvent.click(screen.getByRole('button', { name: '应用同步到草稿' }));
    await clickPopconfirmOk('应用同步到草稿？');

    await waitFor(() => expect(mockedSync).toHaveBeenCalledTimes(2));
    await waitFor(() =>
      expect(successSpy).toHaveBeenCalledWith('已应用到草稿（版本 9），请检查后手动发布'),
    );
    // the success Alert and the message toast each render once, assert with AllBy
    expect(await screen.findAllByText('已应用到草稿（版本 9），请检查后手动发布')).not.toHaveLength(
      0,
    );
  });
});

describe('SelectorSyncReportModal：apply 的自动发布反馈', () => {
  /** dry-run plan ready + click confirm-apply; the apply response is injected by the caller */
  const applyWithResponse = async (applyResponse: Partial<SyncResp>) => {
    mockedSync
      .mockResolvedValueOnce(syncResponse({ syncedBindings: fullReport, remainingDiagnostics: [] }))
      .mockResolvedValueOnce(
        syncResponse({ dryRun: false, applied: true, draftRevision: 8, ...applyResponse }),
      );
    renderModal();

    await screen.findByText('bind-1');
    fireEvent.click(screen.getByRole('button', { name: '应用同步到草稿' }));
    await clickPopconfirmOk('应用同步到草稿？');
    await waitFor(() => expect(mockedSync).toHaveBeenCalledTimes(2));
  };

  it('autoPublished：提示已同步并自动发布（版本号插值）', async () => {
    await applyWithResponse({ autoPublished: true });

    await waitFor(() =>
      expect(successSpy).toHaveBeenCalledWith('已同步并自动发布（版本 8），控制台即时生效'),
    );
  });

  it('autoPublishError=publish_permission_required：提示转由有权限成员发布', async () => {
    await applyWithResponse({ autoPublishError: 'publish_permission_required' });

    await waitFor(() =>
      expect(warningSpy).toHaveBeenCalledWith(
        '已同步到草稿，但当前账号无发布权限，请转由有权限成员发布',
      ),
    );
  });

  it('autoPublishError=其它原因：提示自动发布失败并带原因与版本号', async () => {
    await applyWithResponse({ autoPublishError: 'publish_denied' });

    await waitFor(() =>
      expect(warningSpy).toHaveBeenCalledWith(
        '已同步到草稿（版本 8）；自动发布失败：publish_denied，请检查后手动发布',
      ),
    );
  });
});

// ---------------------------------------------------------------------------
// judged as unreachable defensive branches (coverage abandoned):
// - L336 / L368 / L410's `binding.input|output|manual || []` right branches: all three sit inside their
// respective `(binding.x || []).length > 0 ?` guard's truthy side, the guard is always truthy before reaching
// map, the `[]` fallback is never evaluated;
// - L378 `entry.newSource || '""'` right branch: sits at L375 `entry.newSource ?`'s truthy side,
// at render time newSource is always truthy.
// ---------------------------------------------------------------------------
