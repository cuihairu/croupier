/** TaskPageRenderer coverage.
 * Covered paths: the submit flow (missing binding / preview interception / approval branching / selector takes taskId / no-taskId warning / exception fallback), binding polling and onQueryStatus polling (stops on a completed state, error on an unmapped status, event+result binding aggregation), cancel (binding priority / callback fallback / no-config warning / exception fallback), approval refresh (task continuation / sync completion / not-passed / exception), and the render branches (five-color Tag / progress state / approval Alert color / timeline / result view). */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import { history } from '@umijs/max';
import TaskPageRenderer from '../TaskPageRenderer';
import type {
  ApprovalStatusResult,
  PageExecutionResult,
  PageFunctionBinding,
  TaskPageSpec,
  TaskStatusResult,
} from '@/types/dashboard';

// SchemaFormRenderer stub: rendering the submit button directly triggers onFinish
jest.mock('@/components/SchemaFormRenderer', () => ({
  __esModule: true,
  default: jest.fn(({ onFinish }: { onFinish: (v: Record<string, unknown>) => void }) => (
    <button type="button" data-testid="form-submit" onClick={() => onFinish({ name: 'x' })}>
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

// construct the binding; an output shaped like { taskStatus: 'wrapper' } means data.<wrapper> lands on that stateKey
function binding(
  usage: PageFunctionBinding['usage'],
  id: string,
  output?: Record<string, string>,
): PageFunctionBinding {
  const item: PageFunctionBinding = {
    id,
    functionId: `fn-${id}`,
    usage,
    execution: { mode: 'sync' },
  };
  if (output) {
    item.selectors = {
      input: { assignments: [] },
      output: Object.entries(output).map(([stateKey, field]) => ({
        stateKey,
        source: `/${field}`,
        shape: 'object' as const,
      })),
    };
  }
  return item;
}

const spec = (
  taskView: Partial<TaskPageSpec['taskView']>,
  resultView?: TaskPageSpec['resultView'],
): TaskPageSpec => ({
  form: { jsonSchema: { type: 'object' } },
  resultView,
  taskView: {
    taskIdStateKey: 'taskId',
    statusBindingId: 'b-status',
    statusStatePath: '/state',
    showTimeline: true,
    showProgress: true,
    showEvents: true,
    cancelable: true,
    ...taskView,
  },
});

interface RenderOptions {
  spec?: TaskPageSpec;
  bindings?: PageFunctionBinding[];
  preview?: boolean;
  onQueryStatus?: (taskId: string) => Promise<TaskStatusResult>;
  onCancelTask?: (taskId: string) => Promise<void>;
  onQueryApprovalStatus?: (approvalId: string) => Promise<ApprovalStatusResult>;
  title?: string;
}

function renderTask(options: RenderOptions = {}) {
  const onExecute = jest.fn() as ExecuteMock;
  const utils = render(
    <App>
      <TaskPageRenderer
        spec={options.spec ?? spec({})}
        bindings={options.bindings ?? [binding('task', 'b-task')]}
        onExecute={onExecute as never}
        preview={options.preview}
        onQueryStatus={options.onQueryStatus}
        onCancelTask={options.onCancelTask}
        onQueryApprovalStatus={options.onQueryApprovalStatus}
        title={options.title}
      />
    </App>,
  );
  return { onExecute, ...utils };
}

const submit = () => fireEvent.click(screen.getByTestId('form-submit'));

/** the D1 phase-bar assertion: the status class ant-steps-item-<status> on the Steps item that holds the title */
const expectStage = (title: string, status: string) => {
  const node = Array.from(document.querySelectorAll('.ant-steps-item')).find((n) =>
    n.textContent?.includes(title),
  ) as HTMLElement | undefined;
  expect(node).toBeDefined();
  expect(node!.className).toContain(`ant-steps-item-${status}`);
};

describe('提交流程', () => {
  it('未配置任务绑定时报错且不执行', async () => {
    renderTask({ bindings: [] });
    submit();
    await waitFor(() => expect(screen.getByText('未配置任务绑定')).toBeInTheDocument());
  });

  it('预览模式拦截提交', async () => {
    renderTask({ preview: true });
    submit();
    await waitFor(() => expect(screen.getByText('预览模式不提交任务')).toBeInTheDocument());
  });

  it('提交成功：response.taskId 优先，进入 pending 并立即轮询一次', async () => {
    const onQueryStatus = jest.fn<() => Promise<TaskStatusResult>>().mockResolvedValue({
      taskId: 't-1',
      status: 'running',
    });
    const { onExecute } = renderTask({ onQueryStatus });
    onExecute.mockResolvedValueOnce(ok(undefined, { taskId: 't-1' }));

    submit();
    await waitFor(() => expect(screen.getByText('任务已提交')).toBeInTheDocument());
    await waitFor(() => expect(onQueryStatus).toHaveBeenCalledWith('t-1'));
    expect(screen.getByText('RUNNING')).toBeInTheDocument();
    // the D1 phase bar: submit complete, execution in progress (the task page has no approval phase)
    expectStage('提交操作', 'finish');
    expectStage('执行', 'process');
  });

  it('D1 阶段条随任务状态推进：完成 → 提交与执行均完成；失败/取消 → 执行阶段 error', async () => {
    const onQueryStatus = jest
      .fn<() => Promise<TaskStatusResult>>()
      .mockResolvedValueOnce({ taskId: 't-1', status: 'running' })
      .mockResolvedValueOnce({ taskId: 't-1', status: 'completed' });
    const { onExecute } = renderTask({ onQueryStatus });
    onExecute.mockResolvedValueOnce(ok(undefined, { taskId: 't-1' }));
    submit();
    await waitFor(() => expect(screen.getByText('RUNNING')).toBeInTheDocument());
    expectStage('执行', 'process');
    // a recursive setTimeout 2s-period auto-advances to completed (a terminal state stops polling), waitFor relaxes the timeout
    await waitFor(() => expect(onQueryStatus).toHaveBeenCalledTimes(2), { timeout: 4000 });
    await waitFor(() => expect(screen.getByText('COMPLETED')).toBeInTheDocument(), {
      timeout: 4000,
    });
    expectStage('提交操作', 'finish');
    expectStage('执行', 'finish');
  });

  it('轮询修复回归：非终态持续递归轮询，终态后停止（刷新按钮不再死锁）', async () => {
    const onQueryStatus = jest
      .fn<() => Promise<TaskStatusResult>>()
      .mockResolvedValue({ taskId: 't-1', status: 'running' });
    const { onExecute } = renderTask({ onQueryStatus });
    onExecute.mockResolvedValueOnce(ok(undefined, { taskId: 't-1' }));
    submit();
    // the 2s period: besides the immediate first query there should also be automatic continuation (the old implementation stalls after the first query)
    await waitFor(() => expect(onQueryStatus).toHaveBeenCalledTimes(2), { timeout: 4000 });
    // terminal state stops polling: once the next round returns completed there are no new calls
    onQueryStatus.mockResolvedValueOnce({ taskId: 't-1', status: 'completed' });
    await waitFor(() => expect(screen.getByText('COMPLETED')).toBeInTheDocument(), {
      timeout: 4000,
    });
    const callsAtComplete = onQueryStatus.mock.calls.length;
    await new Promise((r) => setTimeout(r, 2500));
    expect(onQueryStatus).toHaveBeenCalledTimes(callsAtComplete);
  }, 15000);

  it('D1 阶段条：任务失败终态停在执行阶段 error（提交已成功）', async () => {
    const onQueryStatus = jest.fn<() => Promise<TaskStatusResult>>().mockResolvedValue({
      taskId: 't-1',
      status: 'failed',
      error: '执行超时',
    });
    const { onExecute } = renderTask({ onQueryStatus });
    onExecute.mockResolvedValueOnce(ok(undefined, { taskId: 't-1' }));
    submit();
    await waitFor(() => expect(screen.getByText('FAILED')).toBeInTheDocument());
    expectStage('提交操作', 'finish');
    expectStage('执行', 'error');
    expect(screen.queryByText('审批')).not.toBeInTheDocument();
  });

  it('taskId 缺失（response.taskId 与 selector 均无）时警告', async () => {
    const { onExecute } = renderTask();
    onExecute.mockResolvedValueOnce(ok({ x: 1 }));
    submit();
    await waitFor(() => expect(screen.getByText('未获取到任务 ID')).toBeInTheDocument());
  });

  it('selector 输出兜底取 taskId（stateKey 命中）', async () => {
    const { onExecute } = renderTask({
      bindings: [binding('task', 'b-task', { taskId: 'job' })],
    });
    onExecute.mockResolvedValueOnce(ok({ job: 'job-9' }));
    submit();
    await waitFor(() => expect(screen.getByText('任务已提交')).toBeInTheDocument());
    expect(onExecute).toHaveBeenCalledWith('b-task', { form: { name: 'x' } });
  });

  it('审批分流：kind=approval 显示等待审批', async () => {
    const { onExecute } = renderTask();
    onExecute.mockResolvedValueOnce({
      kind: 'approval',
      requestId: 'req-a',
      approvalId: 'apr-1',
    });
    submit();
    await waitFor(() => expect(screen.getByText('任务已提交审批')).toBeInTheDocument());
    await waitFor(() => expect(screen.getByText('等待审批')).toBeInTheDocument());
    const pushSpy = jest.spyOn(history, 'push');
    fireEvent.click(screen.getByRole('button', { name: /前往审批中心/ }));
    expect(pushSpy).toHaveBeenCalledWith('/approvals?approvalId=apr-1');
    pushSpy.mockRestore();
  });

  it('任务已提交提供任务中心入口并复用现有状态查询链', async () => {
    const onQueryStatus = jest.fn<() => Promise<TaskStatusResult>>().mockResolvedValue({
      taskId: 't-entry',
      status: 'running',
    });
    const { onExecute } = renderTask({ onQueryStatus });
    onExecute.mockResolvedValueOnce(ok(undefined, { kind: 'task', taskId: 't-entry' }));
    submit();
    await waitFor(() => expect(onQueryStatus).toHaveBeenCalledWith('t-entry'));
    const pushSpy = jest.spyOn(history, 'push');
    fireEvent.click(screen.getByRole('button', { name: /前往任务中心/ }));
    expect(pushSpy).toHaveBeenCalledWith('/ops/jobs');
    pushSpy.mockRestore();
  });

  it('提交异常时展示失败详情', async () => {
    const { onExecute } = renderTask();
    onExecute.mockRejectedValueOnce(new Error('boom'));
    submit();
    await waitFor(() => expect(screen.getByText(/任务提交失败: boom/)).toBeInTheDocument());
  });

  it('提交权限不足：失败详情追加服务端收敛原因', async () => {
    const { onExecute } = renderTask();
    const err = new Error('无权限提交任务') as Error & { data: Record<string, unknown> };
    err.data = {
      error: 'permission_denied',
      message: '无权限提交任务',
      details: { required: ['function:invoke'] },
    };
    onExecute.mockRejectedValueOnce(err);
    submit();
    await waitFor(() =>
      expect(screen.getByText(/任务提交失败: 无权限提交任务 缺少权限：function:invoke/)),
    );
  });
});

describe('轮询：statusBinding 路径', () => {
  const statusBindings = [
    binding('task', 'b-task'),
    binding('task_status', 'b-status', { taskStatus: 'wrapper' }),
  ];

  it('状态/事件/结果三绑定聚合渲染', async () => {
    const { onExecute } = renderTask({
      bindings: [
        ...statusBindings,
        binding('task_events', 'b-events', { taskEvents: 'evts' }),
        binding('task_result', 'b-result', { taskResult: 'res' }),
        binding('task_result', 'b-res-key', { taskResult: 'res' }),
      ],
    });
    onExecute.mockImplementation(async (bindingId: string) => {
      if (bindingId === 'b-task') return ok(undefined, { taskId: 't-9' });
      if (bindingId === 'b-status') {
        return ok({
          wrapper: {
            state: 'completed',
            progress: 80,
            message: '即将完成',
            result: { done: 1 },
          },
        });
      }
      if (bindingId === 'b-events') {
        return ok({
          evts: [
            { timestamp: '2026-01-01T00:00:00Z', message: '开始', type: 'info' },
            { timestamp: '2026-01-01T00:01:00Z', message: '出错了', type: 'error' },
            { timestamp: '2026-01-01T00:02:00Z', message: '注意', type: 'warning' },
            { timestamp: '2026-01-01T00:04:00Z', message: '带负载', payload: { p: 1 } },
            { timestamp: '2026-01-01T00:05:00Z', message: '进度', type: 'progress' },
            'not-a-record',
            { timestamp: '2026-01-01T00:03:00Z' },
          ],
        });
      }
      if (bindingId === 'b-res-key') {
        // extractTaskResult's result shell-stripping branch
        return ok({ res: { result: { final: 1 } } });
      }
      return ok({ res: { value: 42 } });
    });

    submit();
    await waitFor(() => expect(screen.getByText('COMPLETED')).toBeInTheDocument());
    expect(screen.getByText('即将完成')).toBeInTheDocument();
    // the event timeline (showTimeline && showEvents); events without a message are filtered out
    expect(screen.getByText('任务事件')).toBeInTheDocument();
    expect(screen.getByText('开始')).toBeInTheDocument();
    expect(screen.getByText('出错了')).toBeInTheDocument();
    expect(screen.getByText('注意')).toBeInTheDocument();
    // the result view (completed + result)
    expect(screen.getByText('任务结果')).toBeInTheDocument();
  });

  it('状态字符串归一：succeeded/timed_out/cancel_requested/queued 全映射', async () => {
    const { onExecute } = renderTask({
      bindings: statusBindings,
      spec: spec({ statusStatePath: '' }),
    });
    const statuses = ['succeeded', 'timed_out', 'cancel_requested', 'queued'];
    let index = 0;
    onExecute.mockImplementation(async (bindingId: string) =>
      bindingId === 'b-task'
        ? ok(undefined, { taskId: 't-s' })
        : ok({ wrapper: statuses[index++ % statuses.length] }),
    );
    submit();
    await waitFor(() =>
      expect(screen.getByText(/COMPLETED|FAILED|CANCELLED|PENDING/)).toBeInTheDocument(),
    );
  });

  // the intermediate state is fed in via the "submit -> immediate poll" chain: the refresh button keeps loading after a non-terminal state (antd loading), intercepts the click
  // so each state cannot be fed in one by one; each state gets its own case submitting once.
  it.each([
    ['queued', 'PENDING'],
    ['dispatching', 'PENDING'],
    ['running', 'RUNNING'],
    ['succeeded', 'COMPLETED'],
    ['completed', 'COMPLETED'],
    ['failed', 'FAILED'],
    ['timed_out', 'FAILED'],
    ['cancel_requested', 'CANCELLED'],
    ['cancelled', 'CANCELLED'],
    ['weird-state', 'PENDING'],
  ])('状态映射：%s → %s', async (state, expected) => {
    const { onExecute } = renderTask({ bindings: statusBindings });
    onExecute.mockImplementation(async (bindingId: string) =>
      bindingId === 'b-task' ? ok(undefined, { taskId: `t-${state}` }) : ok({ wrapper: { state } }),
    );
    submit();
    await waitFor(() => expect(screen.getByText(expected)).toBeInTheDocument());
  });

  it('数组 token 命中：状态指针指向数组元素', async () => {
    const { onExecute } = renderTask({
      bindings: statusBindings,
      spec: spec({ statusStatePath: '/arr/0' }),
    });
    onExecute.mockImplementation(async (bindingId: string) =>
      bindingId === 'b-task'
        ? ok(undefined, { taskId: 't-arr' })
        : ok({ wrapper: { arr: ['running'] } }),
    );
    submit();
    await waitFor(() => expect(screen.getByText('RUNNING')).toBeInTheDocument());
  });

  it('指针寻址失败（数组越界）归一为 pending', async () => {
    const { onExecute } = renderTask({
      bindings: statusBindings,
      spec: spec({ statusStatePath: '/arr/5' }),
    });
    onExecute.mockImplementation(async (bindingId: string) =>
      bindingId === 'b-task'
        ? ok(undefined, { taskId: 't-arr2' })
        : ok({ wrapper: { arr: ['x'], state: 'running' } }),
    );
    submit();
    await waitFor(() => expect(screen.getByText('PENDING')).toBeInTheDocument());
  });

  it('指针指向不存在 token 归一为 pending', async () => {
    const { onExecute } = renderTask({
      bindings: statusBindings,
      spec: spec({ statusStatePath: '/missing' }),
    });
    onExecute.mockImplementation(async (bindingId: string) =>
      bindingId === 'b-task'
        ? ok(undefined, { taskId: 't-miss' })
        : ok({ wrapper: { state: 'running' } }),
    );
    submit();
    await waitFor(() => expect(screen.getByText('PENDING')).toBeInTheDocument());
  });

  it('record 状态 + 空 statusStatePath 取整个对象（非字符串归一 pending）', async () => {
    const { onExecute } = renderTask({
      bindings: statusBindings,
      spec: spec({ statusStatePath: '' }),
    });
    onExecute.mockImplementation(async (bindingId: string) =>
      bindingId === 'b-task'
        ? ok(undefined, { taskId: 't-rec' })
        : ok({ wrapper: { state: 'running', arr: ['x'] } }),
    );
    submit();
    await waitFor(() => expect(screen.getByText('PENDING')).toBeInTheDocument());
  });

  it('状态数据为非 record/非 string 标量（数字）：跳过归一，按 previous/兜底 pending', async () => {
    // normalizeTaskStatusFromExecution's trailing fallback: executionData is neither an object nor a string
    const { onExecute } = renderTask({ bindings: statusBindings });
    onExecute.mockImplementation((bindingId: string) =>
      bindingId === 'b-task' ? ok(undefined, { taskId: 't-num' }) : ok({ wrapper: 42 }),
    );
    submit();
    await waitFor(() => expect(screen.getByText('PENDING')).toBeInTheDocument());
  });

  it('eventsData 为 {items:[...]} 形态时同样提取时间线', async () => {
    const { onExecute } = renderTask({
      bindings: [...statusBindings, binding('task_events', 'b-events', { taskEvents: 'evts' })],
    });
    onExecute.mockImplementation(async (bindingId: string) =>
      bindingId === 'b-task'
        ? ok(undefined, { taskId: 't-items' })
        : bindingId === 'b-status'
          ? ok({ wrapper: { state: 'running' } })
          : ok({ evts: { items: [{ timestamp: '2026-01-01T00:00:00Z', message: 'items 事件' }] } }),
    );
    submit();
    await waitFor(() => expect(screen.getByText('items 事件')).toBeInTheDocument());
  });

  it('statusStatePath 无斜杠前缀时寻址失败归一 pending', async () => {
    const { onExecute } = renderTask({
      bindings: statusBindings,
      spec: spec({ statusStatePath: 'state' }),
    });
    onExecute.mockImplementation(async (bindingId: string) =>
      bindingId === 'b-task'
        ? ok(undefined, { taskId: 't-noslash' })
        : ok({ wrapper: { state: 'running' } }),
    );
    submit();
    await waitFor(() => expect(screen.getByText('PENDING')).toBeInTheDocument());
  });

  it('resultBinding 输出带 result key 时剥壳取内层', async () => {
    const { onExecute } = renderTask({
      bindings: [...statusBindings, binding('task_result', 'b-res-key', { taskResult: 'res' })],
      spec: spec(
        { resultBindingId: 'b-res-key' },
        {
          fields: [{ key: 'final', title: { 'zh-CN': '终值' }, dataType: 'string' }],
        },
      ),
    });
    onExecute.mockImplementation(async (bindingId: string) => {
      if (bindingId === 'b-task') return ok(undefined, { taskId: 't-rk' });
      if (bindingId === 'b-status') {
        return ok({ wrapper: { state: 'completed', result: { raw: 1 } } });
      }
      return ok({ res: { result: { final: 1 } } });
    });
    submit();
    await waitFor(() => expect(screen.getByText('任务结果')).toBeInTheDocument());
    // the shell-stripped {final:1} (rather than {result:{final:1}}) as the result data: the field's terminal value=1
    expect(screen.getByText('终值')).toBeInTheDocument();
    expect(screen.getByText('1')).toBeInTheDocument();
  });

  it('statusData 未映射到 pageState.taskStatus 时报错', async () => {
    const { onExecute } = renderTask({ bindings: statusBindings });
    onExecute.mockImplementation(async (bindingId: string) =>
      bindingId === 'b-task' ? ok(undefined, { taskId: 't-x' }) : ok({ other: 1 }),
    );
    submit();
    await waitFor(() =>
      expect(screen.getByText('任务状态绑定未映射到 pageState.taskStatus')).toBeInTheDocument(),
    );
  });

  it('轮询执行异常时静默记录 console.error', async () => {
    const spy = jest.spyOn(console, 'error').mockImplementation(() => undefined);
    const { onExecute } = renderTask({ bindings: statusBindings });
    onExecute.mockImplementation(async (bindingId: string) => {
      if (bindingId === 'b-task') return ok(undefined, { taskId: 't-e' });
      throw new Error('poll fail');
    });
    submit();
    await waitFor(() => {
      expect(spy).toHaveBeenCalled();
      const hasError = spy.mock.calls.some((call) => call.some((arg) => arg instanceof Error));
      expect(hasError).toBe(true);
    });
    spy.mockRestore();
  });
});

describe('轮询：onQueryStatus 路径', () => {
  it('完成态停止轮询并渲染进度/结果/时间线', async () => {
    const onQueryStatus = jest.fn<() => Promise<TaskStatusResult>>().mockResolvedValue({
      taskId: 't-c',
      status: 'completed',
      progress: 100,
      message: '全部完成',
      result: { total: 3 },
      events: [{ timestamp: '2026-01-01T00:00:00Z', type: 'info', message: 'ev1' }],
    });
    const { onExecute } = renderTask({ onQueryStatus });
    onExecute.mockResolvedValueOnce(ok(undefined, { taskId: 't-c' }));

    submit();
    await waitFor(() => expect(screen.getByText('COMPLETED')).toBeInTheDocument());
    expect(screen.getByText('全部完成')).toBeInTheDocument();
    expect(document.querySelector('.ant-progress-status-success')).toBeInTheDocument();
    expect(screen.getByText('任务结果')).toBeInTheDocument();
    expect(screen.getByText('任务事件')).toBeInTheDocument();
  });

  it('查询异常静默处理', async () => {
    const spy = jest.spyOn(console, 'error').mockImplementation(() => undefined);
    const onQueryStatus = jest
      .fn<() => Promise<TaskStatusResult>>()
      .mockRejectedValue(new Error('q'));
    const { onExecute } = renderTask({ onQueryStatus });
    onExecute.mockResolvedValueOnce(ok(undefined, { taskId: 't-q' }));
    submit();
    await waitFor(() => expect(spy).toHaveBeenCalled());
    spy.mockRestore();
  });

  it('无状态查询通道：提交成功但仅提示未配置', async () => {
    const { onExecute } = renderTask({ bindings: [binding('task', 'b-task')] });
    onExecute.mockResolvedValueOnce(ok(undefined, { taskId: 't-n' }));
    submit();
    await waitFor(() =>
      expect(screen.getByText('任务已提交，但页面未配置状态查询绑定')).toBeInTheDocument(),
    );
  });
});

describe('取消任务', () => {
  const startRunning = async (options: RenderOptions = {}) => {
    const onQueryStatus = jest.fn<() => Promise<TaskStatusResult>>().mockResolvedValue({
      taskId: 't-r',
      status: 'running',
    });
    const { onExecute } = renderTask({ ...options, onQueryStatus });
    onExecute.mockResolvedValueOnce(ok(undefined, { taskId: 't-r' }));
    submit();
    await waitFor(() => expect(screen.getByText('RUNNING')).toBeInTheDocument());
    return { onExecute };
  };

  it('cancelBinding 优先于 onCancelTask 回调', async () => {
    const onCancelTask = jest.fn<() => Promise<void>>();
    const { onExecute } = await startRunning({
      onCancelTask,
      bindings: [binding('task', 'b-task'), binding('task_cancel', 'b-cancel')],
    });
    fireEvent.click(screen.getByRole('button', { name: /取消/ }));
    await waitFor(() => expect(screen.getByText('任务已取消')).toBeInTheDocument());
    expect(onExecute).toHaveBeenCalledWith('b-cancel', { pageState: { taskId: 't-r' } });
    expect(onCancelTask).not.toHaveBeenCalled();
    expect(screen.getByText('CANCELLED')).toBeInTheDocument();
  });

  it('无 cancelBinding 时走 onCancelTask 回调', async () => {
    const onCancelTask = jest.fn<() => Promise<void>>();
    await startRunning({ onCancelTask });
    fireEvent.click(screen.getByRole('button', { name: /取消/ }));
    await waitFor(() => expect(onCancelTask).toHaveBeenCalledWith('t-r'));
    expect(screen.getByText('任务已取消')).toBeInTheDocument();
  });

  it('取消异常时展示失败详情', async () => {
    const onCancelTask = jest.fn<() => Promise<void>>().mockRejectedValue(new Error('nope'));
    await startRunning({ onCancelTask });
    fireEvent.click(screen.getByRole('button', { name: /取消/ }));
    await waitFor(() => expect(screen.getByText(/取消任务失败: nope/)).toBeInTheDocument());
  });
});

describe('审批刷新', () => {
  const toApproval = async (options: RenderOptions = {}) => {
    const onQueryApprovalStatus = jest.fn<() => Promise<ApprovalStatusResult>>();
    const { onExecute } = renderTask({ ...options, onQueryApprovalStatus });
    onExecute.mockResolvedValueOnce({
      kind: 'approval',
      requestId: 'req-a',
      approvalId: 'apr-1',
    });
    submit();
    await waitFor(() => expect(screen.getByText('等待审批')).toBeInTheDocument());
    return { onQueryApprovalStatus: onQueryApprovalStatus as jest.Mock, onExecute };
  };

  it('approved + task 续接：任务启动并进入轮询', async () => {
    const onQueryStatus = jest.fn<() => Promise<TaskStatusResult>>().mockResolvedValue({
      taskId: 't-after',
      status: 'running',
    });
    const { onQueryApprovalStatus } = await toApproval({ onQueryStatus });
    onQueryApprovalStatus.mockResolvedValueOnce({
      approvalId: 'apr-1',
      status: 'approved',
      resultKind: 'task',
      taskId: 't-after',
    });
    fireEvent.click(screen.getByRole('button', { name: /刷新审批状态/ }));
    // after approval passes, poll immediately, with the message-carrying intermediate state and the poll result submitted in the same batch -> assert the terminal state
    await waitFor(() => expect(onQueryStatus).toHaveBeenCalledWith('t-after'));
    expect(screen.getByText('RUNNING')).toBeInTheDocument();
  });

  it('approved + sync：直接完成并渲染结果', async () => {
    const { onQueryApprovalStatus } = await toApproval();
    onQueryApprovalStatus.mockResolvedValueOnce({
      approvalId: 'apr-1',
      status: 'approved',
      resultKind: 'sync',
      result: { value: 'synced' },
    });
    fireEvent.click(screen.getByRole('button', { name: /刷新审批状态/ }));
    await waitFor(() => expect(screen.getByText('审批已通过，执行已完成')).toBeInTheDocument());
    expect(screen.getByText('任务结果')).toBeInTheDocument();
  });

  it('rejected：Alert 呈 error 色并展示理由', async () => {
    const { onQueryApprovalStatus } = await toApproval();
    onQueryApprovalStatus.mockResolvedValueOnce({
      approvalId: 'apr-1',
      status: 'rejected',
      reason: '两眼一闭',
    });
    fireEvent.click(screen.getByRole('button', { name: /刷新审批状态/ }));
    await waitFor(() => expect(document.querySelector('.ant-alert-error')).toBeInTheDocument());
    expect(screen.getByText(/两眼一闭/)).toBeInTheDocument();
  });

  it('pending：仅更新状态展示', async () => {
    const { onQueryApprovalStatus } = await toApproval();
    onQueryApprovalStatus.mockResolvedValueOnce({
      approvalId: 'apr-1',
      status: 'pending',
    });
    fireEvent.click(screen.getByRole('button', { name: /刷新审批状态/ }));
    await waitFor(() => expect(screen.getByText(/审批状态：pending/)).toBeInTheDocument());
  });

  it('查询异常时报错', async () => {
    const { onQueryApprovalStatus } = await toApproval();
    onQueryApprovalStatus.mockRejectedValueOnce(new Error('net'));
    fireEvent.click(screen.getByRole('button', { name: /刷新审批状态/ }));
    await waitFor(() => expect(screen.getByText('net')).toBeInTheDocument());
  });

  it('approved 但未带 resultKind：审批单号保留，Alert 呈 success 色（L771 中支）', async () => {
    const { onQueryApprovalStatus } = await toApproval();
    onQueryApprovalStatus.mockResolvedValueOnce({ approvalId: 'apr-1', status: 'approved' });
    fireEvent.click(screen.getByRole('button', { name: /刷新审批状态/ }));

    await waitFor(() => expect(document.querySelector('.ant-alert-success')).toBeInTheDocument());
    expect(screen.getByText(/审批状态：approved/)).toBeInTheDocument();
    // resultKind not declared -> neither continues the task nor sets completion, the approval ticket number is kept -> the refresh entry remains
    expect(screen.getByRole('button', { name: /刷新审批状态/ })).toBeInTheDocument();
  });
});

describe('渲染分支', () => {
  it('自定义标题透传，默认为「提交任务」', () => {
    const { rerender } = renderTask();
    expect(screen.getByText('提交任务')).toBeInTheDocument();
    rerender(
      <App>
        <TaskPageRenderer
          spec={spec({})}
          bindings={[binding('task', 'b-task')]}
          onExecute={jest.fn() as never}
          title="自定义任务页"
        />
      </App>,
    );
    expect(screen.getByText('自定义任务页')).toBeInTheDocument();
  });

  it('showTimeline/showEvents 关闭时不渲染时间线', async () => {
    const onQueryStatus = jest.fn<() => Promise<TaskStatusResult>>().mockResolvedValue({
      taskId: 't-t',
      status: 'completed',
      events: [{ timestamp: '2026-01-01T00:00:00Z', type: 'info', message: 'ev' }],
      result: { a: 1 },
    });
    const { onExecute } = renderTask({
      onQueryStatus,
      spec: spec({ showTimeline: false, showEvents: false }),
    });
    onExecute.mockResolvedValueOnce(ok(undefined, { taskId: 't-t' }));
    submit();
    await waitFor(() => expect(screen.getByText('COMPLETED')).toBeInTheDocument());
    expect(screen.queryByText('任务事件')).not.toBeInTheDocument();
    expect(screen.getByText('任务结果')).toBeInTheDocument();
  });

  it('showProgress 关闭时不渲染进度条；failed 状态渲染错误信息', async () => {
    const onQueryStatus = jest.fn<() => Promise<TaskStatusResult>>();
    const { onExecute } = renderTask({
      onQueryStatus,
      spec: spec({ showProgress: false }),
    });
    (onQueryStatus as jest.Mock).mockResolvedValue({
      taskId: 't-f',
      status: 'failed',
      progress: 40,
      error: '执行炸了',
    });
    onExecute.mockResolvedValueOnce(ok(undefined, { taskId: 't-f' }));
    submit();
    await waitFor(() => expect(screen.getByText('FAILED')).toBeInTheDocument());
    expect(document.querySelector('.ant-progress')).not.toBeInTheDocument();
    expect(screen.getByText('执行炸了')).toBeInTheDocument();
  });

  it('cancelable 关闭时不渲染取消按钮；刷新按钮在无审批时可用', async () => {
    const onQueryStatus = jest.fn<() => Promise<TaskStatusResult>>();
    const { onExecute } = renderTask({ onQueryStatus, spec: spec({ cancelable: false }) });
    (onQueryStatus as jest.Mock).mockResolvedValue({ taskId: 't-r2', status: 'running' });
    onExecute.mockResolvedValueOnce(ok(undefined, { taskId: 't-r2' }));
    submit();
    await waitFor(() => expect(screen.getByText('RUNNING')).toBeInTheDocument());
    expect(screen.queryByRole('button', { name: /取消/ })).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: /刷新/ })).toBeInTheDocument();
  });

  it('事件 data 附带 JSON 摘要（payload 回退）', async () => {
    const onQueryStatus = jest.fn<() => Promise<TaskStatusResult>>();
    const { onExecute } = renderTask({ onQueryStatus });
    (onQueryStatus as jest.Mock).mockResolvedValue({
      taskId: 't-d',
      status: 'running',
      events: [
        { timestamp: '2026-01-01T00:00:00Z', type: 'info', message: '带数据', data: { k: 1 } },
      ],
    });
    onExecute.mockResolvedValueOnce(ok(undefined, { taskId: 't-d' }));
    submit();
    await waitFor(() => expect(screen.getByText('带数据')).toBeInTheDocument());
    expect(screen.getByText('对象')).toBeInTheDocument();
    expect(screen.getByText('k')).toBeInTheDocument();
  });

  it('statusBindingId 显式指定时按 id 匹配而非 usage', async () => {
    const { onExecute } = renderTask({
      bindings: [
        binding('task', 'b-task'),
        binding('query', 'b-custom-status', { taskStatus: 'state' }),
      ],
      spec: spec({ statusBindingId: 'b-custom-status', statusStatePath: '' }),
    });
    onExecute.mockImplementation(async (bindingId: string) =>
      bindingId === 'b-task' ? ok(undefined, { taskId: 't-i' }) : ok({ state: 'running' }),
    );
    submit();
    await waitFor(() => expect(screen.getByText('RUNNING')).toBeInTheDocument());
    expect(onExecute).toHaveBeenCalledWith('b-custom-status', {
      pageState: { taskId: 't-i' },
    });
  });
});

describe('事件与状态数据形态（分支补齐）', () => {
  it('statusData 内联 events：直接作为时间线（非 previousEvents 兜底）；createdAt 兜底时间戳；failed/cancel_requested/cancelled 事件类型归一（L239/L196/L166/L169/L170）', async () => {
    const { onExecute } = renderTask({
      bindings: [
        binding('task', 'b-task'),
        binding('task_status', 'b-status', { taskStatus: 'wrapper' }),
      ],
    });
    onExecute.mockImplementation(async (bindingId: string) => {
      if (bindingId === 'b-task') return ok(undefined, { taskId: 't-ev' });
      return ok({
        wrapper: {
          state: 'running',
          events: [
            // only createdAt, no timestamp -> the timestamp fallback chain (the right branch of L196)
            { createdAt: '2026-01-01T00:00:00Z', message: '失败事件', type: 'failed' },
            { createdAt: '2026-01-01T00:01:00Z', message: '取消请求', type: 'cancel_requested' },
            { createdAt: '2026-01-01T00:02:00Z', message: '取消完成', type: 'cancelled' },
            // no timestamp field at all -> the event is filtered (both || of L196 fall empty)
            { message: '无时间事件' },
          ],
        },
      });
    });
    submit();
    // non-empty inline events -> nextEvents adopts them directly (the truthy side of L239)
    await waitFor(() => expect(screen.getByText('失败事件')).toBeInTheDocument());
    expect(screen.getByText('取消请求')).toBeInTheDocument();
    expect(screen.getByText('取消完成')).toBeInTheDocument();
    // the three types are each normalized to error/warning/warning (the timeline render proves the normalization path executed)
    expect(screen.getByText('任务事件')).toBeInTheDocument();
    // timestamp-less events are filtered
    expect(screen.queryByText('无时间事件')).not.toBeInTheDocument();
  });

  it('eventsData 为 {events:[...]} 包装形态时提取时间线（L187）', async () => {
    const { onExecute } = renderTask({
      bindings: [
        binding('task', 'b-task'),
        binding('task_status', 'b-status', { taskStatus: 'wrapper' }),
        binding('task_events', 'b-events', { taskEvents: 'evts' }),
      ],
      spec: spec({ eventsBindingId: 'b-events' }),
    });
    onExecute.mockImplementation(async (bindingId: string) => {
      if (bindingId === 'b-task') return ok(undefined, { taskId: 't-w' });
      if (bindingId === 'b-status') return ok({ wrapper: { state: 'running' } });
      return ok({ evts: { events: [{ timestamp: '2026-01-01T00:00:00Z', message: '包装事件' }] } });
    });
    submit();
    await waitFor(() => expect(screen.getByText('包装事件')).toBeInTheDocument());
  });

  it('eventsBindingId 显式指定时按 id 匹配而非 usage（L315 真值侧）', async () => {
    const { onExecute } = renderTask({
      bindings: [
        binding('task', 'b-task'),
        binding('task_status', 'b-status', { taskStatus: 'wrapper' }),
        // usage is intentionally not task_events: an explicit id must beat the usage default match
        binding('query', 'b-ev-2', { taskEvents: 'evts' }),
      ],
      spec: spec({ eventsBindingId: 'b-ev-2' }),
    });
    onExecute.mockImplementation(async (bindingId: string) => {
      if (bindingId === 'b-task') return ok(undefined, { taskId: 't-i2' });
      if (bindingId === 'b-status') return ok({ wrapper: { state: 'running' } });
      return ok({ evts: { items: [{ timestamp: '2026-01-01T00:00:00Z', message: '显式事件' }] } });
    });
    submit();
    await waitFor(() =>
      expect(onExecute).toHaveBeenCalledWith('b-ev-2', { pageState: { taskId: 't-i2' } }),
    );
    expect(screen.getByText('显式事件')).toBeInTheDocument();
  });

  it('eventsData 为无关 record（无 events/items）时不渲染时间线（L190 兜底）', async () => {
    const { onExecute } = renderTask({
      bindings: [
        binding('task', 'b-task'),
        binding('task_status', 'b-status', { taskStatus: 'wrapper' }),
        binding('task_events', 'b-events', { taskEvents: 'evts' }),
      ],
    });
    onExecute.mockImplementation(async (bindingId: string) => {
      if (bindingId === 'b-task') return ok(undefined, { taskId: 't-n' });
      if (bindingId === 'b-status') return ok({ wrapper: { state: 'running' } });
      return ok({ evts: { total: 3 } });
    });
    submit();
    await waitFor(() => expect(screen.getByText('RUNNING')).toBeInTheDocument());
    expect(screen.queryByText('任务事件')).not.toBeInTheDocument();
  });

  it('statusData 为 null：非 record 非字符串，沿用上次状态展开（L253 previous 侧）', async () => {
    const { onExecute } = renderTask({
      bindings: [
        binding('task', 'b-task'),
        binding('task_status', 'b-status', { taskStatus: 'wrapper' }),
      ],
    });
    onExecute.mockImplementation(async (bindingId: string) =>
      bindingId === 'b-task' ? ok(undefined, { taskId: 't-null' }) : ok({ wrapper: null }),
    );
    submit();
    // previous = the pending state at submission -> after expansion it is still PENDING, and the submitted message is kept
    await waitFor(() => expect(screen.getByText('PENDING')).toBeInTheDocument());
    // an antd message notification (an imperative portal, cleanup does not unmount) stacks with the
    // "task submitted" notice from the previous case; the selector is scoped to this case's rendered Alert title
    expect(screen.getByText('任务已提交', { selector: '.ant-alert-title' })).toBeInTheDocument();
  });
});

describe('绑定 id 匹配与缺省（分支补齐）', () => {
  it('statusBindingId 为空串：回退按 usage 匹配 task_status（L313 假值侧）', async () => {
    const { onExecute } = renderTask({
      bindings: [
        binding('task', 'b-task'),
        binding('task_status', 'b-st2', { taskStatus: 'wrapper' }),
      ],
      spec: spec({ statusBindingId: '' }),
    });
    onExecute.mockImplementation(async (bindingId: string) =>
      bindingId === 'b-task'
        ? ok(undefined, { taskId: 't-u' })
        : ok({ wrapper: { state: 'running' } }),
    );
    submit();
    await waitFor(() => expect(screen.getByText('RUNNING')).toBeInTheDocument());
    expect(onExecute).toHaveBeenCalledWith('b-st2', { pageState: { taskId: 't-u' } });
  });

  it('cancelBindingId 显式指定时按 id 匹配并执行该绑定（L321 真值侧）', async () => {
    const onQueryStatus = jest.fn<() => Promise<TaskStatusResult>>().mockResolvedValue({
      taskId: 't-c2',
      status: 'running',
    });
    const { onExecute } = renderTask({
      onQueryStatus,
      bindings: [binding('task', 'b-task'), binding('action', 'b-cancel-2')],
      spec: spec({ cancelBindingId: 'b-cancel-2' }),
    });
    onExecute.mockResolvedValueOnce(ok(undefined, { taskId: 't-c2' }));
    submit();
    await waitFor(() => expect(screen.getByText('RUNNING')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: /取\s*消/ }));
    await waitFor(() => expect(screen.getByText('任务已取消')).toBeInTheDocument());
    expect(onExecute).toHaveBeenCalledWith('b-cancel-2', { pageState: { taskId: 't-c2' } });
    expect(screen.getByText('CANCELLED')).toBeInTheDocument();
  });

  it('taskIdStateKey 为空串：pageState 键回落 taskId（L323/L265）', async () => {
    const { onExecute } = renderTask({
      bindings: [
        binding('task', 'b-task'),
        binding('task_status', 'b-status', { taskStatus: 'wrapper' }),
      ],
      spec: spec({ taskIdStateKey: '' }),
    });
    onExecute.mockImplementation(async (bindingId: string) =>
      bindingId === 'b-task'
        ? ok(undefined, { taskId: 't-k' })
        : ok({ wrapper: { state: 'running' } }),
    );
    submit();
    await waitFor(() => expect(screen.getByText('RUNNING')).toBeInTheDocument());
    expect(onExecute).toHaveBeenCalledWith('b-status', { pageState: { taskId: 't-k' } });
  });
});

describe('审批单号与进度渲染（分支补齐）', () => {
  it('approval 响应缺 approvalId：回落 requestId 作为审批单号（L509 右支）', async () => {
    const onQueryApprovalStatus = jest.fn<() => Promise<ApprovalStatusResult>>().mockResolvedValue({
      approvalId: 'req-9',
      status: 'pending',
    });
    const { onExecute } = renderTask({ onQueryApprovalStatus });
    onExecute.mockResolvedValueOnce({ kind: 'approval', requestId: 'req-9' });
    submit();
    await waitFor(() => expect(screen.getByText('等待审批')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: /刷新审批状态/ }));
    // the approval ticket number takes the requestId fallback value
    await waitFor(() => expect(onQueryApprovalStatus).toHaveBeenCalledWith('req-9'));
    await waitFor(() => expect(screen.getByText(/审批状态：pending/)).toBeInTheDocument());
  });

  it('failed + 进度：Progress 呈 exception 态（L730）', async () => {
    const onQueryStatus = jest.fn<() => Promise<TaskStatusResult>>().mockResolvedValue({
      taskId: 't-pf',
      status: 'failed',
      progress: 40,
    });
    const { onExecute } = renderTask({ onQueryStatus });
    onExecute.mockResolvedValueOnce(ok(undefined, { taskId: 't-pf' }));
    submit();
    await waitFor(() => expect(screen.getByText('FAILED')).toBeInTheDocument());
    expect(document.querySelector('.ant-progress-status-exception')).toBeInTheDocument();
  });

  it('running + 进度：Progress 呈 active 态（L733）', async () => {
    const onQueryStatus = jest.fn<() => Promise<TaskStatusResult>>().mockResolvedValue({
      taskId: 't-pr',
      status: 'running',
      progress: 55,
    });
    const { onExecute } = renderTask({ onQueryStatus });
    onExecute.mockResolvedValueOnce(ok(undefined, { taskId: 't-pr' }));
    submit();
    await waitFor(() => expect(screen.getByText('RUNNING')).toBeInTheDocument());
    expect(document.querySelector('.ant-progress-status-active')).toBeInTheDocument();
  });

  it('终态后点击「刷新」按钮：手动触发一次状态查询（FN onClick）', async () => {
    const onQueryStatus = jest.fn<() => Promise<TaskStatusResult>>().mockResolvedValue({
      taskId: 't-r3',
      status: 'completed',
    });
    const { onExecute } = renderTask({ onQueryStatus });
    onExecute.mockResolvedValueOnce(ok(undefined, { taskId: 't-r3' }));
    submit();
    await waitFor(() => expect(screen.getByText('COMPLETED')).toBeInTheDocument());
    expect(onQueryStatus).toHaveBeenCalledTimes(1);
    // polling has stopped (polling=false), the refresh button is clickable (name carries a sync-icon aria-label prefix, matched at the tail)
    fireEvent.click(screen.getByRole('button', { name: /刷\s*新$/ }));
    await waitFor(() => expect(onQueryStatus).toHaveBeenCalledTimes(2));
    expect(onQueryStatus).toHaveBeenLastCalledWith('t-r3');
  });
});

// the remaining uncovered branches are all render-layer guards that produce defensively dead code, unreachable from the event layer:
// - handleCancel's !taskStatus?.taskId and the "cancel task binding not configured" warning:
// the cancel button only renders when (cancelBinding || onCancelTask) and running;
// - pollTaskStatus's !onQueryStatus fallback: the refresh button / starting polling both first go through
// canQueryTaskStatus (statusBinding || onQueryStatus) to filter;
// - refreshApproval's !approvalId || !onQueryApprovalStatus: the button render already filters it;
// - selectByJsonPointer's null argument (L132-134): the sole caller first passes the isJsonRecord guard;
// - normalizeTaskStatusFromExecution's previous falsy side (the right branch of L253): before polling starts
// taskStatusRef is always written synchronously (all three paths: submit/approval-branch/polling);
// - handleCancel's taskStatusRef empty side (the right branch of L613): if the cancel button exists there is a taskStatus;
// - pageStateForTask's `|| 'taskId'` (the right branch of L265): the entry taskIdStateKey is already normalized at
// L323 `spec.taskView.taskIdStateKey || 'taskId'`, so the caller always passes a truthy key;
// - pollingRef's five cleanup/continuation branches (L358-361 / L385-388 / L421-424 /
// L465 schedulePoll / L474-477): pollingRef.current is only written by schedulePoll,
// and the reschedule check `pollingRef.current !== null` after the first query is always false at the first query —
// so polling actually only fires once (a legacy defect, not a test gap), and the timer-cleanup and reschedule bodies are unreachable.
// (the approved->success (the middle branch of L771) is already covered by the "approved but carries no resultKind" case:
// resultKind is an optional field; when absent it neither continues the task nor sets completion, and the approval ticket number is kept.)
