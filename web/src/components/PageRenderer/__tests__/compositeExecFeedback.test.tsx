/** D4 execution-feedback coverage (render side, second half of the pipeline).
 * Three execution-result kinds no longer share one 'success' semantics:
 * 1. approval pending / task submitted is not a business execution success - the dialog stays open, gives approval/task entry points, and triggers neither the success event nor onSuccessRefresh cascades;
 * 2. parameter errors localize details onto the field (display-layer label + server text), insufficient permission shows a stable error code with the server reason;
 * 3. failure keeps the dialog and the filled params (no silent wipe of user input). */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import { history } from '@umijs/max';
import { CompositeRenderer } from '../CompositeRenderer';
import {
  describeExecFailure,
  describeExecOutcome,
  describePermissionReason,
  isErrorExecResult,
} from '../execFeedback';
import type { CompositeSection, FormPresentationSpec } from '@/types/dashboard';

jest.mock('@/services/api/functions', () => ({ invokeFunction: jest.fn() }));

// the re-DOM suite hits the default 5s per-case budget under coverage instrumentation load
jest.setTimeout(20000);

type AppApi = ReturnType<typeof App.useApp>;

/** umi request's non-2xx ResponseError shape: the structured body is in .data. */
const apiError = (
  error: string,
  message: string,
  details?: Record<string, unknown> | Array<{ field: string; message: string }>,
): Error => {
  const e = new Error(message) as Error & { data: Record<string, unknown> };
  e.data = { error, message, ...(details ? { details } : {}) };
  return e;
};

describe('D4 失败反馈构造', () => {
  it('details 映射形态定位字段，稳定错误码取自 body.error', () => {
    const f = describeExecFailure(
      apiError('validation_failed', '请求参数无效', { to: '收件人不能为空' }),
    );
    expect(f).toEqual({
      code: 'validation_failed',
      message: '请求参数无效',
      fieldErrors: [{ field: 'to', message: '收件人不能为空' }],
      outcome: 'failed',
    });
  });

  it('details 数组形态可解析，body 挂在 .response.data 时同样读取', () => {
    const err = apiError('validation_failed', '参数错误', [
      { field: 'durationDays', message: '需为正整数' },
    ]);
    expect(describeExecFailure(err).fieldErrors).toEqual([
      { field: 'durationDays', message: '需为正整数' },
    ]);
    expect(describeExecFailure({ response: { data: err.data } }).fieldErrors).toEqual([
      { field: 'durationDays', message: '需为正整数' },
    ]);
  });

  it('非结构化异常回退 Error.message，字段明细为空', () => {
    expect(describeExecFailure(new Error('网络错误'))).toEqual({
      code: '',
      message: '网络错误',
      fieldErrors: [],
      reason: undefined,
      outcome: 'failed',
    });
  });

  it('传输层失败（超时/网络中断）结果未知，不按「已失败」归类', () => {
    expect(describeExecFailure(new Error('timeout of 5000ms exceeded')).outcome).toBe('unknown');
    expect(describeExecFailure(new TypeError('Failed to fetch')).outcome).toBe('unknown');
    const abort = new Error('aborted');
    abort.name = 'AbortError';
    expect(describeExecFailure(abort).outcome).toBe('unknown');
    // the server has already answered (ResponseError shape) even if the message contains timeout, it is not unknown
    expect(describeExecFailure(apiError('gateway_timeout', '网关超时')).outcome).toBe('failed');
  });

  it('权限不足：稳定错误码、服务端原因与 details 都保留（不暴露原始 key）', () => {
    const f = describeExecFailure(
      apiError('permission_denied', '无权限执行 punish.ban：缺少 ban 权限', {
        required: ['ban:write'],
        allowedRoles: ['operator'],
        functionId: 'punish.ban',
      }),
    );
    expect(f.code).toBe('permission_denied');
    expect(f.fieldErrors).toEqual([]);
    expect(f.reason).toBe('缺少权限：ban:write；需要角色：operator');
  });

  it('权限不足（forbidden 无 details）：稳定码与文案保留，无原因行', () => {
    const f = describeExecFailure(apiError('forbidden', '无权限执行 punish.ban：缺少 ban 权限'));
    expect(f.code).toBe('forbidden');
    expect(f.message).toContain('缺少 ban 权限');
    expect(f.fieldErrors).toEqual([]);
    expect(f.reason).toBeUndefined();
  });

  it('权限 details 收敛：缺 required 时用函数标识，非权限码不解析', () => {
    expect(describePermissionReason('permission_denied', { functionId: 'mail.send' })).toBe(
      '函数：mail.send',
    );
    expect(describePermissionReason('validation_failed', { required: ['x'] })).toBeUndefined();
  });

  it('无效 scope：保留专门原因行，提示重新选择', () => {
    for (const code of ['scope_not_authorized', 'invalid_game_scope', 'scope_required']) {
      const f = describeExecFailure(
        apiError(code, '当前游戏环境无效', { gameId: 'demo', env: 'prod' }),
      );
      expect(f.code).toBe(code);
      expect(f.reason).toBe('当前选择的游戏环境无效，请重新选择');
      expect(f.fieldErrors).toEqual([]);
    }
  });

  it('无效 scope 经 response.data（封装路径）：稳定码与原因行同样可达', () => {
    const f = describeExecFailure({
      response: { data: { error: 'scope_not_authorized', message: '当前游戏环境无效' } },
    });
    expect(f.code).toBe('scope_not_authorized');
    expect(f.reason).toBe('当前选择的游戏环境无效，请重新选择');
  });
});

describe('D4 结果分类', () => {
  it('审批 / 任务与业务执行成功分开归类', () => {
    expect(describeExecOutcome({ kind: 'approval', requestId: 'r1', approvalId: 'a1' })).toBe(
      'approval',
    );
    expect(describeExecOutcome({ kind: 'task', requestId: 'r1', taskId: 't1' })).toBe('task');
    expect(describeExecOutcome({ kind: 'sync', requestId: 'r1', data: {} })).toBe('success');
  });

  it('空结果与顶层 error 标记单独判定，都不算业务执行成功', () => {
    expect(isErrorExecResult({ error: 'boom' })).toBe(true);
    expect(isErrorExecResult({ data: { error: '内层 error 不算' } })).toBe(false);
    expect(isErrorExecResult(undefined)).toBe(false);
    // empty result (preview / stale rejected response) has no kind and needs the caller to gate with !r
    expect(describeExecOutcome(undefined)).toBe('success');
    expect(describeExecOutcome(null)).toBe('success');
  });
});

describe('D4 执行反馈闭环', () => {
  const BAN_FORM: FormPresentationSpec = {
    jsonSchema: {
      type: 'object',
      properties: {
        playerId: { type: 'string' },
        durationDays: { type: 'number' },
      },
    },
    fields: [
      { key: 'playerId', label: { 'zh-CN': '玩家 ID' } },
      { key: 'durationDays', label: { 'zh-CN': '封禁天数' } },
    ],
  };

  const sections: CompositeSection[] = [
    {
      key: 'opBar',
      bindingId: 'b-tb',
      view: 'toolbar',
      title: { 'zh-CN': '操作区' },
      toolbar: { actions: [{ label: { 'zh-CN': '打开处罚' }, targetSection: 'banForm' }] },
    },
    {
      key: 'banForm',
      bindingId: 'b-ban',
      view: 'form',
      display: 'dialog',
      title: { 'zh-CN': '处罚玩家' },
      form: BAN_FORM,
      // the target block should refresh only after a real business execution succeeds - approval/task state must not reach it
      onSuccessRefresh: ['list'],
    },
    {
      key: 'list',
      bindingId: 'b-list',
      view: 'table',
      title: { 'zh-CN': '玩家列表' },
      table: { columns: [{ key: 'uid', title: { 'zh-CN': 'UID' } }] },
    },
  ];

  function renderComposite(onExecute: jest.Mock) {
    const captured: { current?: AppApi } = {};
    const Probe: React.FC = () => {
      captured.current = App.useApp();
      return null;
    };
    const utils = render(
      <App>
        <Probe />
        <CompositeRenderer sections={sections} bindings={[]} onExecute={onExecute as never} />
      </App>,
    );
    return { ...utils, app: captured };
  }

  /** Open the dialog and fill the player ID (the message spy must be installed before clicking submit). */
  async function openBan(onExecute: jest.Mock) {
    const { app } = renderComposite(onExecute);
    fireEvent.click(screen.getByRole('button', { name: /打\s*开\s*处\s*罚/ }));
    await screen.findByText('处罚玩家', { selector: '.ant-modal-title' });
    fireEvent.change(screen.getByLabelText('玩家 ID'), { target: { value: 'u1001' } });
    return { app };
  }

  const clickSubmit = () => fireEvent.click(screen.getByRole('button', { name: /提\s*交/ }));

  /** D1 stage-bar assertion: the ant-steps-item-<status> state class on the Steps item holding the title. The dialog submit button text may also be 'Execute', so look it up inside the .ant-steps container. */
  const expectStage = (title: string, status: string) => {
    const items = Array.from(document.querySelectorAll('.ant-steps-item'));
    const node = items.find((n) => n.textContent?.includes(title)) as HTMLElement | undefined;
    expect(node).toBeDefined();
    expect(node!.className).toContain(`ant-steps-item-${status}`);
  };
  /** whether a given title appears in the stage bar (external same-text dialog buttons do not interfere). */
  const stageHasText = (title: string) =>
    !!Array.from(document.querySelectorAll('.ant-steps-item')).find((n) =>
      n.textContent?.includes(title),
    );

  it('审批待处理：提示已提交审批、弹窗保持开启给审批入口，不刷新目标区块', async () => {
    const onExecute = jest
      .fn()
      .mockResolvedValue({ kind: 'approval', requestId: 'r-1', approvalId: 'ap-101', data: {} });
    const { app } = await openBan(onExecute);
    const infoSpy = jest.spyOn(app.current!.message, 'info');

    clickSubmit();
    await waitFor(() =>
      expect(onExecute).toHaveBeenCalledWith(
        'b-ban',
        expect.objectContaining({ form: expect.objectContaining({ playerId: 'u1001' }) }),
      ),
    );
    await waitFor(() => expect(infoSpy).toHaveBeenCalledWith('操作已提交审批，等待审批通过后生效'));
    // the dialog stays open + pending feedback bar (approval id) + approval-center entry
    expect(screen.getByText('处罚玩家', { selector: '.ant-modal-title' })).toBeInTheDocument();
    expect(screen.getByText('已提交审批，等待审批通过后生效')).toBeInTheDocument();
    expect(screen.getByText('审批单 ap-101')).toBeInTheDocument();
    // D1 stage bar: submit done, approval in progress, execution awaiting approval
    expectStage('提交操作', 'finish');
    expectStage('审批', 'process');
    expectStage('执行', 'wait');
    const pushSpy = jest.spyOn(history, 'push');
    fireEvent.click(screen.getByRole('button', { name: /前\s*往\s*审\s*批\s*中\s*心/ }));
    expect(pushSpy).toHaveBeenCalledWith('/approvals?approvalId=ap-101');
    pushSpy.mockRestore();
    // approval denied -> business unchanged, the refresh cascade must not reach the target block
    expect(onExecute).not.toHaveBeenCalledWith('b-list', expect.anything());
  });

  it('任务已提交：提示任务已提交、弹窗保持开启给任务号，不刷新目标区块', async () => {
    const onExecute = jest
      .fn()
      .mockResolvedValue({ kind: 'task', requestId: 'r-2', taskId: 'task-7', data: {} });
    const { app } = await openBan(onExecute);
    const successSpy = jest.spyOn(app.current!.message, 'success');

    clickSubmit();
    await waitFor(() => expect(successSpy).toHaveBeenCalledWith('任务已提交，正在后台执行'));
    expect(screen.getByText('处罚玩家', { selector: '.ant-modal-title' })).toBeInTheDocument();
    // the hint appears in both the toast and the in-dialog feedback bar (task submitted is not a business success, the dialog stays)
    const notices = screen.getAllByText('任务已提交，正在后台执行');
    expect(notices.length).toBeGreaterThan(1);
    expect(notices.some((n) => !!n.closest('.ant-alert'))).toBe(true);
    expect(screen.getByText('任务 task-7')).toBeInTheDocument();
    const pushSpy = jest.spyOn(history, 'push');
    fireEvent.click(screen.getByRole('button', { name: /前\s*往\s*任\s*务\s*中\s*心/ }));
    expect(pushSpy).toHaveBeenCalledWith('/ops/jobs');
    pushSpy.mockRestore();
    expect(onExecute).not.toHaveBeenCalledWith('b-list', expect.anything());
    // D1 stage bar: submit done, executing in progress (no approval stage)
    expectStage('提交操作', 'finish');
    expectStage('执行', 'process');
    expect(stageHasText('审批')).toBe(false);
  });

  it('参数错误：字段错误注入控件，反馈条只留表单外字段，弹窗与输入保留', async () => {
    const onExecute = jest.fn().mockRejectedValue(
      apiError('validation_failed', '请求参数无效', {
        playerId: '玩家 ID 不能为空',
        durationDays: '封禁天数需为正整数',
        channel: '渠道不可用', // outside the form schema -> no control, left for the feedback-bar summary
      }),
    );
    const { app } = await openBan(onExecute);
    const errorSpy = jest.spyOn(app.current!.message, 'error');

    clickSubmit();
    await waitFor(() => expect(errorSpy).toHaveBeenCalledWith('请求参数无效'));
    expect(screen.getByText('执行失败（validation_failed）')).toBeInTheDocument();
    // in-form field errors are injected below the control by RJSF extraErrors, not duplicated in the feedback bar
    const alert = screen
      .getByText('执行失败（validation_failed）', { selector: '.ant-alert-title' })
      .closest('.ant-alert')!;
    for (const text of ['玩家 ID 不能为空', '封禁天数需为正整数']) {
      expect(screen.getByText(text).closest('.ant-alert')).toBeNull();
      expect(alert).not.toHaveTextContent(text);
    }
    // unknown out-of-form fields stay in the feedback bar, humanized by key
    expect(alert).toHaveTextContent('channel：渠道不可用');
    // D1 stage bar: failure terminal stops at the submit-stage error, unreached stages are not rendered
    expectStage('提交操作', 'error');
    expect(stageHasText('审批')).toBe(false);
    expect(stageHasText('执行')).toBe(false);
    // failure keeps the dialog and the filled params
    expect(screen.getByText('处罚玩家', { selector: '.ant-modal-title' })).toBeInTheDocument();
    expect((screen.getByLabelText('玩家 ID') as HTMLInputElement).value).toBe('u1001');
  });

  it('写操作超时：结果未知提示（不按「已失败」），阶段条不落 submit error', async () => {
    const onExecute = jest.fn().mockRejectedValue(new Error('timeout of 5000ms exceeded'));
    const { app } = await openBan(onExecute);
    const errorSpy = jest.spyOn(app.current!.message, 'error');

    clickSubmit();
    await waitFor(() => expect(errorSpy).toHaveBeenCalled());
    // the feedback bar is an 'execution result unknown' warning, no 'execution failed' error appears
    expect(screen.getByText('执行结果未知', { selector: '.ant-alert-title' })).toBeInTheDocument();
    expect(screen.queryByText(/执行失败/)).toBeNull();
    // explicitly state the request may already have executed server-side (do not blindly resubmit)
    expect(screen.getByText(/可能已在服务端执行/)).toBeInTheDocument();
    // D1 stage bar: unknown result does not land a submit-stage error (no stage rendered)
    expect(screen.queryByText('提交操作')).toBeNull();
    // failure keeps the dialog and the filled params (reusing the failure branch)
    expect(screen.getByText('处罚玩家', { selector: '.ant-modal-title' })).toBeInTheDocument();
  });

  it('参数错误输入改动后：控件下错误消失，反馈条一并清除', async () => {
    const onExecute = jest
      .fn()
      .mockRejectedValue(
        apiError('validation_failed', '请求参数无效', { playerId: '玩家 ID 不能为空' }),
      );
    await openBan(onExecute);

    clickSubmit();
    await waitFor(() => expect(screen.getByText('玩家 ID 不能为空')).toBeInTheDocument());
    // an input change clears the old failure feedback (D4 feedback stays consistent with input state)
    fireEvent.change(screen.getByLabelText('玩家 ID'), { target: { value: 'u1002' } });
    await waitFor(() => expect(screen.queryByText('玩家 ID 不能为空')).toBeNull());
    expect(screen.queryByText('执行失败（validation_failed）')).toBeNull();
  });

  it('权限不足：展示稳定错误码与服务端原因，不落字段明细', async () => {
    const onExecute = jest.fn().mockRejectedValue(
      apiError('permission_denied', '无权限执行 punish.ban：缺少 ban 权限', {
        required: ['ban:write'],
        functionId: 'punish.ban',
      }),
    );
    await openBan(onExecute);

    clickSubmit();
    await waitFor(() =>
      expect(
        screen.getByText('执行失败（permission_denied）', { selector: '.ant-alert-title' }),
      ).toBeInTheDocument(),
    );
    // the reason text appears in both the toast and the in-dialog feedback bar
    const reasons = screen.getAllByText('无权限执行 punish.ban：缺少 ban 权限');
    expect(reasons.length).toBeGreaterThan(1);
    expect(reasons.some((n) => !!n.closest('.ant-alert'))).toBe(true);
    // details converge to a readable reason, no raw key exposure (required no longer counts as a field error)
    expect(screen.getByText('缺少权限：ban:write')).toBeInTheDocument();
    expect(screen.queryByText(/required/)).toBeNull();
    expect(screen.getByText('处罚玩家', { selector: '.ant-modal-title' })).toBeInTheDocument();
  });

  it('同步执行成功：提示执行成功、关闭弹窗并刷新目标区块', async () => {
    const onExecute = jest.fn().mockImplementation((bindingId: string) => {
      if (bindingId === 'b-list') return Promise.resolve({ data: { items: [{ uid: 'u1' }] } });
      return Promise.resolve({ data: { ok: 1 } });
    });
    const { app } = await openBan(onExecute);
    const successSpy = jest.spyOn(app.current!.message, 'success');

    clickSubmit();
    await waitFor(() => expect(successSpy).toHaveBeenCalledWith('处罚玩家 执行成功'));
    await waitFor(() =>
      expect(screen.queryByText('处罚玩家', { selector: '.ant-modal-title' })).toBeNull(),
    );
    // business execution success -> the target block refreshes (D4 gates only approval/task state)
    await waitFor(() => expect(onExecute).toHaveBeenCalledWith('b-list', expect.anything()));
  });

  it('幂等重放：结果带 replayed 标记时明确告知未重复执行（结果取自服务端记录）', async () => {
    const onExecute = jest.fn().mockResolvedValue({
      kind: 'sync',
      requestId: 'r-9',
      replayed: true,
      data: { ok: 1 },
    });
    const { app } = await openBan(onExecute);
    const successSpy = jest.spyOn(app.current!.message, 'success');

    clickSubmit();
    await waitFor(() =>
      expect(successSpy).toHaveBeenCalledWith(
        '处罚玩家 已在先前提交过，本次返回服务端记录的结果（未重复执行）',
      ),
    );
    // replay semantics are still a business execution success: close dialog + refresh the target block
    await waitFor(() =>
      expect(screen.queryByText('处罚玩家', { selector: '.ant-modal-title' })).toBeNull(),
    );
    await waitFor(() => expect(onExecute).toHaveBeenCalledWith('b-list', expect.anything()));
  });
});

describe('D4 参数错误定位字段（inline 表单区块）', () => {
  // non-dialog form blocks take another render branch (CompositeRenderer's inline form),
  // field-error injection shares the formFieldErrors vocabulary with the dialog, both sides must be asserted. inline blocks
  // do not show a full-card skeleton during submit (unmounting the skeleton would drop values, fixed); after failure the filled values are preserved.
  const sections: CompositeSection[] = [
    {
      key: 'inlineBan',
      bindingId: 'b-ban',
      view: 'form',
      title: { 'zh-CN': '封禁玩家' },
      form: {
        jsonSchema: {
          type: 'object',
          properties: {
            playerId: { type: 'string' },
            durationDays: { type: 'number' },
          },
        },
        fields: [
          { key: 'playerId', label: { 'zh-CN': '玩家 ID' } },
          { key: 'durationDays', label: { 'zh-CN': '封禁天数' } },
        ],
      },
    },
  ];

  it('字段错误注入控件下方，反馈条只汇总表单外字段', async () => {
    const onExecute = jest.fn().mockRejectedValue(
      apiError('validation_failed', '请求参数无效', {
        playerId: '玩家 ID 不能为空',
        unknownField: '未知字段错误',
      }),
    );
    const captured: { current?: AppApi } = {};
    const Probe: React.FC = () => {
      captured.current = App.useApp();
      return null;
    };
    render(
      <App>
        <Probe />
        <CompositeRenderer sections={sections} bindings={[]} onExecute={onExecute as never} />
      </App>,
    );
    await waitFor(() => expect(captured.current).toBeTruthy());

    fireEvent.change(screen.getByLabelText('玩家 ID'), { target: { value: 'u9' } });
    fireEvent.click(screen.getByRole('button', { name: /提\s*交/ }));
    await waitFor(() =>
      expect(screen.getByText('执行失败（validation_failed）')).toBeInTheDocument(),
    );

    // the submit payload uses the current input, field errors land below the control (RJSF extraErrors) and do not enter the feedback bar
    await waitFor(() =>
      expect(onExecute).toHaveBeenCalledWith(
        'b-ban',
        expect.objectContaining({ form: expect.objectContaining({ playerId: 'u9' }) }),
      ),
    );
    expect(screen.getByText('玩家 ID 不能为空').closest('.ant-alert')).toBeNull();
    const alert = screen
      .getByText('执行失败（validation_failed）', { selector: '.ant-alert-title' })
      .closest('.ant-alert')!;
    expect(alert).not.toHaveTextContent('玩家 ID 不能为空');
    expect(alert).toHaveTextContent('unknown field：未知字段错误');
  });

  it('提交失败保留已填输入：表单不随整卡骨架卸载，续改后续提交沿用保留值', async () => {
    const onExecute = jest
      .fn()
      .mockRejectedValue(
        apiError('validation_failed', '请求参数无效', { playerId: '玩家 ID 不能为空' }),
      );
    render(
      <App>
        <CompositeRenderer sections={sections} bindings={[]} onExecute={onExecute as never} />
      </App>,
    );

    fireEvent.change(screen.getByLabelText('玩家 ID'), { target: { value: 'u9' } });
    fireEvent.click(screen.getByRole('button', { name: /提\s*交/ }));
    await waitFor(() =>
      expect(screen.getByText('执行失败（validation_failed）')).toBeInTheDocument(),
    );

    // after failure the form is still present (no longer unmounted and remounted by the skeleton), filled values preserved
    expect(screen.getByLabelText('玩家 ID')).toHaveValue('u9');
    fireEvent.change(screen.getByLabelText('封禁天数'), { target: { value: '30' } });
    fireEvent.click(screen.getByRole('button', { name: /提\s*交/ }));
    await waitFor(() =>
      expect(onExecute).toHaveBeenLastCalledWith(
        'b-ban',
        expect.objectContaining({
          form: expect.objectContaining({ playerId: 'u9', durationDays: 30 }),
        }),
      ),
    );
  });
});
