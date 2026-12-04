/**
 * The F11 acceptance test: the async task progress embedded panel
 */
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import TaskProgressPanel from '@/pages/Functions/Invoke/TaskProgressPanel';

jest.mock('@/services/api/functions', () => ({
  fetchTaskResult: jest.fn(),
  cancelTask: jest.fn(),
}));

const { fetchTaskResult, cancelTask } = jest.requireMock('@/services/api/functions') as {
  fetchTaskResult: jest.Mock;
  cancelTask: jest.Mock;
};

beforeEach(() => {
  fetchTaskResult.mockReset();
  cancelTask.mockReset();
});

describe('F11: TaskProgressPanel', () => {
  test('轮询至 succeeded 并回调结果', async () => {
    jest.useFakeTimers();
    fetchTaskResult
      .mockResolvedValueOnce({ state: 'queued' })
      .mockResolvedValueOnce({ state: 'running' })
      .mockResolvedValue({ state: 'succeeded', payload: { done: true } });

    const onCompleted = jest.fn();
    render(<TaskProgressPanel taskId="t1" onCompleted={onCompleted} />);

    await act(async () => {});
    expect(screen.getByTestId('task-status').textContent).toBe('排队中');

    await act(async () => {
      jest.advanceTimersByTime(2100);
    });
    expect(screen.getByTestId('task-status').textContent).toBe('执行中');

    await act(async () => {
      jest.advanceTimersByTime(2100);
    });
    expect(screen.getByTestId('task-status').textContent).toBe('已完成');
    expect(onCompleted).toHaveBeenCalledWith({ done: true });
    // polling stops after the terminal state
    const calls = fetchTaskResult.mock.calls.length;
    await act(async () => {
      jest.advanceTimersByTime(6000);
    });
    expect(fetchTaskResult.mock.calls.length).toBe(calls);
    jest.useRealTimers();
  });

  test('failed 展示错误详情', async () => {
    fetchTaskResult.mockResolvedValue({ state: 'failed', error: 'game server exploded' });
    render(<TaskProgressPanel taskId="t2" />);
    await waitFor(() => expect(screen.getByText('任务执行失败')).toBeTruthy());
    expect(screen.getByText(/game server exploded/)).toBeTruthy();
  });

  test('取消按钮调用 cancelTask', async () => {
    fetchTaskResult.mockResolvedValue({ state: 'running' });
    cancelTask.mockResolvedValue(undefined);
    render(<TaskProgressPanel taskId="t3" />);
    await act(async () => {});
    fireEvent.click(screen.getByTestId('task-cancel'));
    await waitFor(() => expect(cancelTask).toHaveBeenCalledWith('t3'));
  });

  test('终态后不渲染取消/刷新按钮', async () => {
    fetchTaskResult.mockResolvedValue({ state: 'cancelled' });
    render(<TaskProgressPanel taskId="t4" />);
    await waitFor(() => expect(screen.getByTestId('task-status').textContent).toBe('已取消'));
    expect(screen.queryByTestId('task-cancel')).toBeNull();
  });

  test('轮询单次失败不打断（下一轮恢复）', async () => {
    jest.useFakeTimers();
    fetchTaskResult
      .mockRejectedValueOnce(new Error('network blip'))
      .mockResolvedValueOnce({ state: 'succeeded', payload: null });
    const onCompleted = jest.fn();
    render(<TaskProgressPanel taskId="t5" onCompleted={onCompleted} />);
    // the first round rejects -> the catch re-arms the timer; first flush the microtasks so the
    // rejection continuation registers the timer, then advance time to trigger the second round
    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
      jest.advanceTimersByTime(2100);
      await Promise.resolve();
      await Promise.resolve();
      await Promise.resolve();
    });
    await waitFor(() => expect(onCompleted).toHaveBeenCalledWith(null));
    jest.useRealTimers();
  });

  test('timed_out 展示超时告警', async () => {
    fetchTaskResult.mockResolvedValue({ state: 'timed_out' });
    render(<TaskProgressPanel taskId="t6" />);
    await waitFor(() => expect(screen.getByText('任务已超时')).toBeTruthy());
  });

  test('unknown 展示结果未知（ARCH-014 D3 软终态，隐藏取消按钮）', async () => {
    fetchTaskResult.mockResolvedValue({ state: 'unknown' });
    render(<TaskProgressPanel taskId="t-unknown" />);
    await waitFor(() => expect(screen.getByText('结果未知')).toBeTruthy());
    // unknown counts as resolved (waiting/polling stops): the cancel button does not show
    await waitFor(() => expect(screen.queryByTestId('task-cancel')).toBeNull());
  });

  test('取消失败保持面板状态（catch 静默，取消按钮复位）', async () => {
    fetchTaskResult.mockResolvedValue({ state: 'running' });
    cancelTask.mockRejectedValue(new Error('deny'));
    render(<TaskProgressPanel taskId="t7" />);
    await act(async () => {});
    fireEvent.click(screen.getByTestId('task-cancel'));
    await waitFor(() => expect(cancelTask).toHaveBeenCalledWith('t7'));
    // a cancel failure neither throws nor removes the panel's cancel button (not terminal); retryable
    await waitFor(() =>
      expect(screen.getByTestId('task-progress-panel').textContent).toContain('取消任务'),
    );
  });

  test('点击刷新立即重新轮询（onClick 自增 refreshTick 重跑 effect）', async () => {
    fetchTaskResult.mockResolvedValue({ state: 'running' });
    render(<TaskProgressPanel taskId="t-refresh" />);
    await act(async () => {});
    expect(fetchTaskResult).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByText('刷新'));
    // in a non-terminal state the refresh button re-runs the effect: no need to wait out the 2s polling interval
    await waitFor(() => expect(fetchTaskResult).toHaveBeenCalledTimes(2));
    expect(screen.getByTestId('task-status').textContent).toBe('执行中');
  });

  test('taskId 为空：effect 直接早退不发起轮询', async () => {
    render(<TaskProgressPanel taskId="" />);
    await act(async () => {});
    expect(fetchTaskResult).not.toHaveBeenCalled();
    // the panel still renders (an empty task-id placeholder), the state is the initial querying
    expect(screen.getByTestId('task-status').textContent).toBe('查询中');
  });

  test('state 非字符串（缺省）：按空状态处理显示「查询中」', async () => {
    fetchTaskResult.mockResolvedValue({ payload: { partial: true } });
    render(<TaskProgressPanel taskId="t-nostate" />);
    await act(async () => {});
    expect(fetchTaskResult).toHaveBeenCalledWith('t-nostate');
    // state undefined -> falls back to the empty string -> the unknown state takes the querying copy, no throw
    expect(screen.getByTestId('task-status').textContent).toBe('查询中');
  });
});
