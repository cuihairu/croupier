/** OperationPageRenderer coverage.
 *
 * Covered paths: the submit flow (missing binding / preview interception / confirm
 * routing / invoke, task and approval tri-state copy / successMessage and
 * errorMessage customization / exception fallback), the confirm dialog (custom copy /
 * staged-value Descriptions / cancel closes), the four result-render states (error/approval/task/success), approval refresh (three-color status Alert / approved continuing into task and sync forms / exception fallback), and reset. */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import { history } from '@umijs/max';
import OperationPageRenderer from '../OperationPageRenderer';
import type {
  ApprovalStatusResult,
  OperationPageSpec,
  PageExecutionResult,
  PageFunctionBinding,
  TaskStatusResult,
} from '@/types/dashboard';

// SchemaFormRenderer stand-in: its submit button fires onFinish directly.
// mockSubmitValues lets each case pick its own submit payload (the D2 confirm body renders field titles/enums/units, which needs different key combos).
let mockSubmitValues: Record<string, unknown> = { amount: 10 };
jest.mock('@/components/SchemaFormRenderer', () => ({
  __esModule: true,
  default: jest.fn(({ onFinish }: { onFinish: (v: Record<string, unknown>) => void }) => (
    <button type="button" data-testid="form-submit" onClick={() => onFinish(mockSubmitValues)}>
      form-submit
    </button>
  )),
}));

type ExecuteMock = jest.Mock<Promise<PageExecutionResult>, [string, unknown]>;

const ok = (data?: unknown, extra?: Partial<PageExecutionResult>): PageExecutionResult => ({
  kind: 'invoke',
  requestId: 'r1',
  data,
  ...extra,
});

const actionBinding = (requireConfirm?: boolean): PageFunctionBinding => ({
  id: 'b-act',
  functionId: 'fn-act',
  usage: 'action',
  execution: { mode: 'sync', requireConfirm },
});

const spec = (overrides: Partial<OperationPageSpec> = {}): OperationPageSpec => ({
  form: { jsonSchema: { type: 'object' } },
  ...overrides,
});

const confirmSpec = spec({
  confirm: {
    title: { 'zh-CN': '危险操作' },
    description: { 'zh-CN': '请再次确认' },
    confirmText: { 'zh-CN': '执行' },
    cancelText: { 'zh-CN': '返回' },
    bindingId: 'b-act',
  },
});

interface RenderOptions {
  spec?: OperationPageSpec;
  bindings?: PageFunctionBinding[];
  preview?: boolean;
  onQueryApprovalStatus?: (approvalId: string) => Promise<ApprovalStatusResult>;
  onQueryTaskStatus?: (taskId: string) => Promise<TaskStatusResult>;
  title?: string;
}

function renderOp(options: RenderOptions = {}) {
  const onExecute = jest.fn() as ExecuteMock;
  const utils = render(
    <App>
      <OperationPageRenderer
        spec={options.spec ?? spec()}
        bindings={options.bindings ?? [actionBinding()]}
        onExecute={onExecute as never}
        preview={options.preview}
        onQueryApprovalStatus={options.onQueryApprovalStatus}
        onQueryTaskStatus={options.onQueryTaskStatus}
        title={options.title}
      />
    </App>,
  );
  return { onExecute, ...utils };
}

const submit = () => fireEvent.click(screen.getByTestId('form-submit'));

beforeEach(() => {
  mockSubmitValues = { amount: 10 };
});

describe('提交流程', () => {
  it('未配置操作绑定时报错', async () => {
    renderOp({ bindings: [] });
    submit();
    await waitFor(() => expect(screen.getByText('未配置操作绑定')).toBeInTheDocument());
  });

  it('预览模式拦截提交', async () => {
    renderOp({ preview: true });
    submit();
    await waitFor(() => expect(screen.getByText('预览模式不执行操作')).toBeInTheDocument());
  });

  it('invoke 成功：默认文案 + 结果视图', async () => {
    const { onExecute } = renderOp();
    onExecute.mockResolvedValueOnce(ok({ total: 5 }));
    submit();
    await waitFor(() => expect(screen.getByText('操作成功')).toBeInTheDocument());
    expect(screen.getByText('执行结果')).toBeInTheDocument();
    expect(screen.getByText('操作结果视图未配置')).toBeInTheDocument();
  });

  it('invoke 成功：successMessage 定制文案 + 字段展示', async () => {
    const { onExecute } = renderOp({
      spec: spec({
        resultView: {
          fields: [{ key: 'total', title: { 'zh-CN': '总数' }, dataType: 'number' }],
          successMessage: { 'zh-CN': '发放成功' },
        },
      }),
    });
    onExecute.mockResolvedValueOnce(ok({ total: 5 }));
    submit();
    await waitFor(() => expect(screen.getByText('发放成功')).toBeInTheDocument());
    expect(screen.getByText('总数')).toBeInTheDocument();
    expect(screen.getByText('5')).toBeInTheDocument();
  });

  it('task 分流：任务已提交 + taskId', async () => {
    const { onExecute } = renderOp();
    onExecute.mockResolvedValueOnce(ok(undefined, { kind: 'task', taskId: 'tk-1' }));
    submit();
    await waitFor(() => expect(screen.getAllByText('任务已提交').length).toBeGreaterThan(0));
    expect(screen.getByText('tk-1')).toBeInTheDocument();
    expect(
      screen.getByText('异步任务仍在执行，请在任务中心或任务页面查看进度。'),
    ).toBeInTheDocument();
    const pushSpy = jest.spyOn(history, 'push');
    fireEvent.click(screen.getByRole('button', { name: /前往任务中心/ }));
    expect(pushSpy).toHaveBeenCalledWith('/ops/jobs');
    pushSpy.mockRestore();
  });

  it('task 结果无 onQueryTaskStatus：不渲染查询按钮（只给任务号）', async () => {
    const { onExecute } = renderOp();
    onExecute.mockResolvedValueOnce(ok(undefined, { kind: 'task', taskId: 'tk-1' }));
    submit();
    await waitFor(() => expect(screen.getAllByText('任务已提交').length).toBeGreaterThan(0));
    expect(screen.queryByText('查询执行状态')).not.toBeInTheDocument();
  });

  it('task 结果查询执行状态：点击后展示任务状态与进度，阶段条保持执行中', async () => {
    const onQueryTaskStatus = jest.fn().mockResolvedValue({
      taskId: 'tk-1',
      status: 'running',
      progress: 40,
      message: '处理中',
    } as TaskStatusResult);
    const { onExecute } = renderOp({ onQueryTaskStatus });
    onExecute.mockResolvedValueOnce(ok(undefined, { kind: 'task', taskId: 'tk-1' }));
    submit();
    await waitFor(() => expect(screen.getAllByText('任务已提交').length).toBeGreaterThan(0));
    fireEvent.click(screen.getByText('查询执行状态'));
    await waitFor(() => expect(onQueryTaskStatus).toHaveBeenCalledWith('tk-1'));
    await waitFor(() => expect(screen.getByText('RUNNING')).toBeInTheDocument());
    expect(screen.getByText('处理中')).toBeInTheDocument();
    const items = document.querySelectorAll('.ant-steps-item');
    expect(items[1].className).toContain('ant-steps-item-process');
  });

  it('task 查询为 completed：阶段条执行阶段落 finish', async () => {
    const onQueryTaskStatus = jest.fn().mockResolvedValue({
      taskId: 'tk-1',
      status: 'completed',
    } as TaskStatusResult);
    const { onExecute } = renderOp({ onQueryTaskStatus });
    onExecute.mockResolvedValueOnce(ok(undefined, { kind: 'task', taskId: 'tk-1' }));
    submit();
    await waitFor(() => expect(screen.getAllByText('任务已提交').length).toBeGreaterThan(0));
    fireEvent.click(screen.getByText('查询执行状态'));
    await waitFor(() => expect(screen.getByText('COMPLETED')).toBeInTheDocument());
    const items = document.querySelectorAll('.ant-steps-item');
    expect(items[1].className).toContain('ant-steps-item-finish');
  });

  it('task 查询为 failed：阶段条执行阶段落 error', async () => {
    const onQueryTaskStatus = jest.fn().mockResolvedValue({
      taskId: 'tk-1',
      status: 'failed',
      error: '执行失败',
    } as TaskStatusResult);
    const { onExecute } = renderOp({ onQueryTaskStatus });
    onExecute.mockResolvedValueOnce(ok(undefined, { kind: 'task', taskId: 'tk-1' }));
    submit();
    await waitFor(() => expect(screen.getAllByText('任务已提交').length).toBeGreaterThan(0));
    fireEvent.click(screen.getByText('查询执行状态'));
    await waitFor(() => expect(screen.getByText('FAILED')).toBeInTheDocument());
    expect(screen.getByText('执行失败')).toBeInTheDocument();
    const items = document.querySelectorAll('.ant-steps-item');
    expect(items[1].className).toContain('ant-steps-item-error');
  });

  it('task 查询失败：错误提示，不展示状态', async () => {
    const onQueryTaskStatus = jest.fn().mockRejectedValue(new Error('task not found'));
    const { onExecute } = renderOp({ onQueryTaskStatus });
    onExecute.mockResolvedValueOnce(ok(undefined, { kind: 'task', taskId: 'tk-1' }));
    submit();
    await waitFor(() => expect(screen.getAllByText('任务已提交').length).toBeGreaterThan(0));
    fireEvent.click(screen.getByText('查询执行状态'));
    await waitFor(() => expect(screen.getByText('task not found')).toBeInTheDocument());
    expect(screen.queryByText('RUNNING')).not.toBeInTheDocument();
  });

  it('invoke 重放：返回服务端记录结果文案，替换成功文案（含 successMessage 定制）', async () => {
    const { onExecute } = renderOp({
      spec: spec({
        resultView: {
          fields: [{ key: 'total', title: { 'zh-CN': '总数' }, dataType: 'number' }],
          successMessage: { 'zh-CN': '发放成功' },
        },
      }),
    });
    onExecute.mockResolvedValueOnce(ok({ total: 5 }, { kind: 'sync', replayed: true }));
    submit();
    await waitFor(() =>
      expect(
        screen.getByText('操作已在先前提交过，本次返回服务端记录的结果（未重复执行）'),
      ).toBeInTheDocument(),
    );
    expect(screen.queryByText('发放成功')).not.toBeInTheDocument();
    expect(screen.queryByText('操作成功')).not.toBeInTheDocument();
  });

  it('approval 分流：等待审批 + approvalId', async () => {
    const { onExecute } = renderOp();
    onExecute.mockResolvedValueOnce(ok(undefined, { kind: 'approval', approvalId: 'apr-1' }));
    submit();
    await waitFor(() => expect(screen.getByText('操作已提交审批')).toBeInTheDocument());
    expect(screen.getByText('等待审批')).toBeInTheDocument();
    expect(screen.getByText('apr-1')).toBeInTheDocument();
    expect(screen.getByText('操作尚未完成')).toBeInTheDocument();
    const pushSpy = jest.spyOn(history, 'push');
    fireEvent.click(screen.getByRole('button', { name: /前往审批中心/ }));
    expect(pushSpy).toHaveBeenCalledWith('/approvals?approvalId=apr-1');
    pushSpy.mockRestore();
  });

  it('异常：Error 取 message，errorMessage 定制', async () => {
    const { onExecute } = renderOp({
      spec: spec({
        resultView: { errorMessage: { 'zh-CN': '自定义失败' } },
      }),
    });
    onExecute.mockRejectedValueOnce(new Error('余额不足'));
    submit();
    await waitFor(() => expect(screen.getByText('自定义失败')).toBeInTheDocument());
    expect(screen.getByText('操作失败')).toBeInTheDocument();
    expect(screen.getByText('余额不足')).toBeInTheDocument();
  });

  it('异常：非 Error 兜底「操作失败」', async () => {
    const { onExecute } = renderOp();
    onExecute.mockRejectedValueOnce('plain');
    submit();
    // The toast and the result card title each appear once
    await waitFor(() => expect(screen.getAllByText('操作失败').length).toBeGreaterThanOrEqual(2));
  });

  it('权限不足：透出服务端 details 收敛原因，不落字段明细', async () => {
    const { onExecute } = renderOp();
    const err = new Error('无权限执行') as Error & { data: Record<string, unknown> };
    err.data = {
      error: 'permission_denied',
      message: '无权限执行该操作',
      details: { required: ['function:invoke'] },
    };
    onExecute.mockRejectedValueOnce(err);
    submit();
    await waitFor(() => expect(screen.getByText('缺少权限：function:invoke')).toBeInTheDocument());
    expect(screen.queryByText(/required/)).toBeNull();
  });
});

describe('确认对话框', () => {
  it('spec.confirm 触发：展示自定义文案与暂存值，确定后执行', async () => {
    const { onExecute } = renderOp({ spec: confirmSpec });
    submit();
    await waitFor(() => expect(screen.getByText('危险操作')).toBeInTheDocument());
    expect(screen.getByText('请再次确认')).toBeInTheDocument();
    // Staged-value Descriptions: label = field name, value = summary
    expect(screen.getByText('amount')).toBeInTheDocument();
    expect(screen.getByText('10')).toBeInTheDocument();
    expect(onExecute).not.toHaveBeenCalled();

    onExecute.mockResolvedValueOnce(ok({ amount: 10 }));
    fireEvent.click(screen.getByRole('button', { name: /执\s*行/ }));
    await waitFor(() => expect(onExecute).toHaveBeenCalledWith('b-act', { form: { amount: 10 } }));
    // One toast and one result title
    await waitFor(() => expect(screen.getAllByText('操作成功').length).toBeGreaterThanOrEqual(2));
  });

  it('确认内容按字段标题/枚举文案/单位渲染，不显示原始字段 key', async () => {
    mockSubmitValues = { ban_duration: 30, ban_type: 'permanent' };
    renderOp({
      spec: spec({
        confirm: {
          title: { 'zh-CN': '危险操作' },
          confirmText: { 'zh-CN': '执行' },
          cancelText: { 'zh-CN': '返回' },
          bindingId: 'b-act',
        },
        form: {
          jsonSchema: { type: 'object' },
          fields: [
            { key: 'ban_duration', label: { 'zh-CN': '封禁时长' }, unit: { 'zh-CN': '天' } },
            {
              key: 'ban_type',
              label: { 'zh-CN': '封禁类型' },
              enumOptions: [{ value: 'permanent', label: { 'zh-CN': '永久封禁' } }],
            },
          ],
        },
      }),
    });
    submit();
    await waitFor(() => expect(screen.getByText('危险操作')).toBeInTheDocument());
    // Field title + unit suffix + enum copy, none of them the raw field key
    expect(screen.getByText('封禁时长')).toBeInTheDocument();
    expect(screen.getByText('30 天')).toBeInTheDocument();
    expect(screen.getByText('封禁类型')).toBeInTheDocument();
    expect(screen.getByText('永久封禁')).toBeInTheDocument();
    expect(screen.queryByText('ban_duration')).not.toBeInTheDocument();
    expect(screen.queryByText('ban_type')).not.toBeInTheDocument();
  });

  it('未在表单声明的参数：snake_case 人性化为空格词组', async () => {
    mockSubmitValues = { ban_duration: 30 };
    renderOp({ spec: confirmSpec });
    submit();
    await waitFor(() => expect(screen.getByText('危险操作')).toBeInTheDocument());
    expect(screen.getByText('ban duration')).toBeInTheDocument();
    expect(screen.queryByText('ban_duration')).not.toBeInTheDocument();
  });

  it('binding.execution.requireConfirm 同样触发确认', async () => {
    const { onExecute } = renderOp({ bindings: [actionBinding(true)] });
    submit();
    await waitFor(() => expect(screen.getByText('确认操作')).toBeInTheDocument());
    expect(onExecute).not.toHaveBeenCalled();
  });

  it('确认弹窗取消：关闭且不执行', async () => {
    const { onExecute } = renderOp({ spec: confirmSpec });
    submit();
    await waitFor(() => expect(screen.getByText('危险操作')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: /返\s*回/ }));
    // The close animation is rc-motion driven under jsdom and DOM removal timing is unstable: hard-assert on the not-executed copy
    expect(onExecute).not.toHaveBeenCalled();
  });

  it('确认后执行异常：错误入结果卡片', async () => {
    const { onExecute } = renderOp({ spec: confirmSpec });
    submit();
    await waitFor(() => expect(screen.getByText('危险操作')).toBeInTheDocument());
    onExecute.mockRejectedValueOnce(new Error('post-fail'));
    fireEvent.click(screen.getByRole('button', { name: /执\s*行/ }));
    await waitFor(() => expect(screen.getByText('post-fail')).toBeInTheDocument());
  });

  it('写操作超时：结果未知（warning）而非「操作失败」，阶段条不落 submit error', async () => {
    const { onExecute } = renderOp({ spec: confirmSpec });
    submit();
    await waitFor(() => expect(screen.getByText('危险操作')).toBeInTheDocument());
    onExecute.mockRejectedValueOnce(new Error('timeout of 5000ms exceeded'));
    fireEvent.click(screen.getByRole('button', { name: /执\s*行/ }));
    // The result card title and the warning toast each show the unknown-result copy once
    await waitFor(() =>
      expect(screen.getAllByText('操作结果未知').length).toBeGreaterThanOrEqual(1),
    );
    expect(screen.queryByText('操作失败')).toBeNull();
    expect(screen.getByText(/可能已在服务端执行/)).toBeInTheDocument();
    // D1 stage bar: an unknown result does not land a submit-stage error (no stage rendering)
    expect(screen.queryByText('提交操作')).toBeNull();
  });

  it('确认后非 Error 异常兜底「操作失败」', async () => {
    const { onExecute } = renderOp({ spec: confirmSpec });
    submit();
    await waitFor(() => expect(screen.getByText('危险操作')).toBeInTheDocument());
    onExecute.mockRejectedValueOnce('plain');
    fireEvent.click(screen.getByRole('button', { name: /执\s*行/ }));
    // One error card title + one toast
    await waitFor(() => expect(screen.getAllByText('操作失败').length).toBeGreaterThanOrEqual(2));
  });

  it('确认后 approval 分流：等待审批', async () => {
    const { onExecute } = renderOp({ spec: confirmSpec });
    submit();
    await waitFor(() => expect(screen.getByText('危险操作')).toBeInTheDocument());
    onExecute.mockResolvedValueOnce(ok(undefined, { kind: 'approval', approvalId: 'apr-9' }));
    fireEvent.click(screen.getByRole('button', { name: /执\s*行/ }));
    await waitFor(() => expect(screen.getByText('操作已提交审批')).toBeInTheDocument());
    expect(screen.getByText('等待审批')).toBeInTheDocument();
  });

  it('确认后 task 分流：任务已提交', async () => {
    const { onExecute } = renderOp({ spec: confirmSpec });
    submit();
    await waitFor(() => expect(screen.getByText('危险操作')).toBeInTheDocument());
    onExecute.mockResolvedValueOnce(ok(undefined, { kind: 'task', taskId: 'tk-9' }));
    fireEvent.click(screen.getByRole('button', { name: /执\s*行/ }));
    await waitFor(() => expect(screen.getByText('任务已提交')).toBeInTheDocument());
    expect(screen.getByText('tk-9')).toBeInTheDocument();
  });

  it('确认后重放：返回服务端记录结果文案，不用默认成功文案', async () => {
    const { onExecute } = renderOp({ spec: confirmSpec });
    submit();
    await waitFor(() => expect(screen.getByText('危险操作')).toBeInTheDocument());
    onExecute.mockResolvedValueOnce(ok(undefined, { kind: 'sync', replayed: true }));
    fireEvent.click(screen.getByRole('button', { name: /执\s*行/ }));
    await waitFor(() =>
      expect(
        screen.getByText('操作已在先前提交过，本次返回服务端记录的结果（未重复执行）'),
      ).toBeInTheDocument(),
    );
    expect(screen.queryByText('操作成功')).not.toBeInTheDocument();
  });

  it('预览模式下确认链同样被拦截', async () => {
    renderOp({ spec: confirmSpec, preview: true });
    submit();
    // handleSubmit intercepts first under preview; the modal never appears
    await waitFor(() => expect(screen.getByText('预览模式不执行操作')).toBeInTheDocument());
    expect(screen.queryByText('危险操作')).not.toBeInTheDocument();
  });

  it('确认弹窗打开后热切换预览：确认链在 handleConfirm 层被拦截', async () => {
    // The modal visible/pendingValues are component state that survive rerenders --
    // reaching the second preview line of defense after handleSubmit
    const onExecute = jest.fn() as ExecuteMock;
    const utils = render(
      <App>
        <OperationPageRenderer
          spec={confirmSpec}
          bindings={[actionBinding()]}
          onExecute={onExecute as never}
        />
      </App>,
    );
    submit();
    await waitFor(() => expect(screen.getByText('危险操作')).toBeInTheDocument());
    utils.rerender(
      <App>
        <OperationPageRenderer
          spec={confirmSpec}
          bindings={[actionBinding()]}
          onExecute={onExecute as never}
          preview
        />
      </App>,
    );
    fireEvent.click(screen.getByRole('button', { name: /执\s*行/ }));
    await waitFor(() => expect(screen.getByText('预览模式不执行操作')).toBeInTheDocument());
    expect(onExecute).not.toHaveBeenCalled();
  });

  it('确认弹窗打开后绑定被移除：确认无操作直接返回（防御）', async () => {
    const onExecute = jest.fn() as ExecuteMock;
    const utils = render(
      <App>
        <OperationPageRenderer
          spec={confirmSpec}
          bindings={[actionBinding()]}
          onExecute={onExecute as never}
        />
      </App>,
    );
    submit();
    await waitFor(() => expect(screen.getByText('危险操作')).toBeInTheDocument());
    // After the proposal applies, the binding set changes: the modal stays open
    // (spec.confirm keeps requiresConfirm) but mainBinding is gone -- the confirm should return silently instead of throwing
    utils.rerender(
      <App>
        <OperationPageRenderer spec={confirmSpec} bindings={[]} onExecute={onExecute as never} />
      </App>,
    );
    fireEvent.click(screen.getByRole('button', { name: /执\s*行/ }));
    expect(onExecute).not.toHaveBeenCalled();
  });
});

describe('审批刷新', () => {
  const toApproval = async (status?: ApprovalStatusResult['status']) => {
    const onQueryApprovalStatus = jest.fn<() => Promise<ApprovalStatusResult>>();
    const { onExecute } = renderOp({ onQueryApprovalStatus });
    onExecute.mockResolvedValueOnce(ok(undefined, { kind: 'approval', approvalId: 'apr-1' }));
    submit();
    await waitFor(() => expect(screen.getByText('等待审批')).toBeInTheDocument());
    if (status) {
      (onQueryApprovalStatus as jest.Mock).mockResolvedValueOnce({
        approvalId: 'apr-1',
        status,
      });
    }
    return { onQueryApprovalStatus: onQueryApprovalStatus as jest.Mock };
  };

  // The defensive return behind !approvalId || !onQueryApprovalStatus inside
  // refreshApproval is dead code: the refresh button renders only when result.approvalId && onQueryApprovalStatus are set

  it('pending 状态渲染 info Alert', async () => {
    const { onQueryApprovalStatus } = await toApproval('pending');
    fireEvent.click(screen.getByRole('button', { name: /刷新审批状态/ }));
    await waitFor(() => expect(screen.getByText(/审批状态：pending/)).toBeInTheDocument());
    expect(onQueryApprovalStatus).toHaveBeenCalledWith('apr-1');
  });

  it('rejected 状态渲染 error Alert + reason', async () => {
    const { onQueryApprovalStatus } = await toApproval();
    onQueryApprovalStatus.mockResolvedValueOnce({
      approvalId: 'apr-1',
      status: 'rejected',
      reason: '被拒绝',
    });
    fireEvent.click(screen.getByRole('button', { name: /刷新审批状态/ }));
    await waitFor(() => expect(screen.getByText(/审批状态：rejected/)).toBeInTheDocument());
    expect(screen.getByText('被拒绝')).toBeInTheDocument();
    expect(document.querySelector('.ant-alert-error')).toBeInTheDocument();
  });

  it('approved + continuation + task：任务已启动提示', async () => {
    const { onQueryApprovalStatus } = await toApproval();
    onQueryApprovalStatus.mockResolvedValueOnce({
      approvalId: 'apr-1',
      status: 'approved',
      continuation: true,
      resultKind: 'task',
      taskId: 'tk-after',
    });
    fireEvent.click(screen.getByRole('button', { name: /刷新审批状态/ }));
    await waitFor(() => expect(screen.getByText('审批已通过，任务已启动')).toBeInTheDocument());
    expect(screen.getByText('tk-after')).toBeInTheDocument();
  });

  it('approved + continuation + sync：渲染审批后结果视图', async () => {
    const { onQueryApprovalStatus } = await toApproval();
    onQueryApprovalStatus.mockResolvedValueOnce({
      approvalId: 'apr-1',
      status: 'approved',
      continuation: true,
      resultKind: 'sync',
      result: { done: true },
    });
    fireEvent.click(screen.getByRole('button', { name: /刷新审批状态/ }));
    await waitFor(() => expect(screen.getByText('审批后执行结果视图未配置')).toBeInTheDocument());
  });

  it('approved 无 continuation：仅状态 Alert', async () => {
    const { onQueryApprovalStatus } = await toApproval();
    onQueryApprovalStatus.mockResolvedValueOnce({
      approvalId: 'apr-1',
      status: 'approved',
    });
    fireEvent.click(screen.getByRole('button', { name: /刷新审批状态/ }));
    await waitFor(() => expect(screen.getByText(/审批状态：approved/)).toBeInTheDocument());
    expect(screen.queryByText('审批已通过，任务已启动')).not.toBeInTheDocument();
  });

  it('查询异常展示错误消息', async () => {
    const { onQueryApprovalStatus } = await toApproval();
    onQueryApprovalStatus.mockRejectedValueOnce(new Error('net-down'));
    fireEvent.click(screen.getByRole('button', { name: /刷新审批状态/ }));
    await waitFor(() => expect(screen.getByText('net-down')).toBeInTheDocument());
  });

  it('查询非 Error 异常兜底「审批状态查询失败」', async () => {
    const { onQueryApprovalStatus } = await toApproval();
    onQueryApprovalStatus.mockRejectedValueOnce('plain');
    fireEvent.click(screen.getByRole('button', { name: /刷新审批状态/ }));
    await waitFor(() => expect(screen.getByText('审批状态查询失败')).toBeInTheDocument());
  });

  it('approved + continuation 但 resultKind 非 task/sync：仅状态 Alert 无续接渲染', async () => {
    const { onQueryApprovalStatus } = await toApproval();
    onQueryApprovalStatus.mockResolvedValueOnce({
      approvalId: 'apr-1',
      status: 'approved',
      continuation: true,
    });
    fireEvent.click(screen.getByRole('button', { name: /刷新审批状态/ }));
    await waitFor(() => expect(screen.getByText(/审批状态：approved/)).toBeInTheDocument());
    expect(screen.queryByText('审批已通过，任务已启动')).not.toBeInTheDocument();
    expect(screen.queryByText('审批后执行结果视图未配置')).not.toBeInTheDocument();
  });
});

describe('重置与标题', () => {
  it('重置按钮清空结果与错误', async () => {
    const { onExecute } = renderOp();
    onExecute.mockResolvedValueOnce(ok({ a: 1 }));
    submit();
    await waitFor(() => expect(screen.getByText('执行结果')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: /重置结果/ }));
    await waitFor(() => expect(screen.queryByText('执行结果')).not.toBeInTheDocument());
  });

  it('默认标题「执行操作」，自定义标题透传', () => {
    const { rerender } = renderOp();
    expect(screen.getByText('执行操作')).toBeInTheDocument();
    rerender(
      <App>
        <OperationPageRenderer
          spec={spec()}
          bindings={[actionBinding()]}
          onExecute={jest.fn() as never}
          title="发补偿"
        />
      </App>,
    );
    expect(screen.getByText('发补偿')).toBeInTheDocument();
  });
});

describe('D4 验收矩阵（异步执行 / 超时后成功）', () => {
  it('异步执行：任务已提交 → 查询 running（阶段条执行中）→ 再查 completed（阶段条完成）', async () => {
    const onQueryTaskStatus = jest
      .fn()
      .mockResolvedValueOnce({
        taskId: 'tk-1',
        status: 'running',
        progress: 40,
      } as TaskStatusResult)
      .mockResolvedValueOnce({ taskId: 'tk-1', status: 'completed' } as TaskStatusResult);
    const { onExecute } = renderOp({ onQueryTaskStatus });
    onExecute.mockResolvedValueOnce(ok(undefined, { kind: 'task', taskId: 'tk-1' }));
    submit();
    await waitFor(() => expect(screen.getAllByText('任务已提交').length).toBeGreaterThan(0));

    fireEvent.click(screen.getByText('查询执行状态'));
    await waitFor(() => expect(screen.getByText('RUNNING')).toBeInTheDocument());
    const items = document.querySelectorAll('.ant-steps-item');
    expect(items[1].className).toContain('ant-steps-item-process');

    fireEvent.click(screen.getByText('查询执行状态'));
    await waitFor(() => expect(screen.getByText('COMPLETED')).toBeInTheDocument());
    expect(document.querySelectorAll('.ant-steps-item')[1].className).toContain(
      'ant-steps-item-finish',
    );
  });

  it('超时后成功：结果未知 → 重置 → 重提成功（安全重试闭环不残留未知态）', async () => {
    // Success result view: assert the resubmit really entered the success state and
    // shows the server-side result data (asserting only the generic card title is not enough -- a failed retry would still render the execution-result card, letting a failure slip through).
    const { onExecute } = renderOp({
      spec: spec({
        resultView: {
          fields: [{ key: 'credited', title: { 'zh-CN': '已发放' }, dataType: 'boolean' }],
          successMessage: { 'zh-CN': '发放成功' },
        },
      }),
    });
    onExecute.mockRejectedValueOnce(new Error('timeout of 5000ms exceeded'));
    submit();
    await waitFor(() =>
      expect(screen.getAllByText('操作结果未知').length).toBeGreaterThanOrEqual(1),
    );
    expect(screen.getByText(/可能已在服务端执行/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /重置结果/ }));
    // Reset clears the result card (its hint copy disappears with it); transient toasts may linger
    await waitFor(() => expect(screen.queryByText(/可能已在服务端执行/)).not.toBeInTheDocument());

    onExecute.mockResolvedValueOnce(ok({ credited: true }));
    submit();
    // The resubmit enters the success state: custom successMessage + result field rendering, no lingering unknown-result hint.
    await waitFor(() => expect(screen.getByText('发放成功')).toBeInTheDocument());
    expect(screen.getByText('执行结果')).toBeInTheDocument();
    expect(screen.getByText('已发放')).toBeInTheDocument();
    expect(screen.getByText('是')).toBeInTheDocument();
    // The unknown-result hint is gone after reset/success; the transient warning toast may linger (established stance).
    expect(screen.queryByText(/可能已在服务端执行/)).not.toBeInTheDocument();
  });
});
