/** B2 refreshOn cascade revision-driven coverage.
 *
 * The old cascade signal only looked at the block key set plus each
 * block's o/e failure marks: when the upstream succeeded twice in a row
 * with different data the signal stayed the same and the downstream
 * never refreshed. The signal is now revision:failure-mark -- every
 * newly produced result (success or failure) bumps the revision, so new
 * data in the same state drives the downstream too. Accepted in the
 * same round: request cancellation / stale-response rejection
 * (concurrent re-runs of the same block settle only the latest response)
 * and dependency-cycle refusal to cascade. The existing pause/keep/clear
 * failure policies and the failure-to-recovery resumption live in
 * compositeCascade.test.tsx.
 */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import { CompositeRenderer } from '../CompositeRenderer';
import type { CompositeSection } from '@/types/dashboard';

jest.mock('@/services/api/functions', () => ({ invokeFunction: jest.fn() }));

const upDown = (upstreamAutoRun = false): CompositeSection[] => [
  {
    key: 'upstream',
    bindingId: 'b-up',
    view: 'fields',
    title: { 'zh-CN': '上游' },
    ...(upstreamAutoRun ? { autoRun: true } : {}),
  },
  {
    key: 'downstream',
    bindingId: 'b-down',
    view: 'fields',
    refreshOn: ['upstream'],
    title: { 'zh-CN': '下游' },
  },
];

describe('CompositeRenderer B2 级联修订号', () => {
  it('连续两次成功但结果不同：下游用新上游数据重跑', async () => {
    const onExecute = jest.fn((bindingId: string) =>
      bindingId === 'b-up'
        ? Promise.resolve({ data: { q: '第一次' } })
        : Promise.resolve({ data: { r: 1 } }),
    );
    render(
      <App>
        <CompositeRenderer sections={upDown()} bindings={[]} onExecute={onExecute as never} />
      </App>,
    );

    const buttons = await screen.findAllByRole('button', { name: '执行' });
    fireEvent.click(buttons[0]); // the upstream's first success -> cascade
    await waitFor(() =>
      expect(onExecute).toHaveBeenCalledWith(
        'b-down',
        expect.objectContaining({ form: { q: '第一次' } }),
      ),
    );
    expect(onExecute.mock.calls.filter(([id]) => id === 'b-down')).toHaveLength(1);

    // the upstream's second success (still a success state, different data) -- the old signal would not change and the downstream would not refresh;
    // revision-driven, the downstream must re-run with the new params
    onExecute.mockImplementationOnce((bindingId: string) =>
      bindingId === 'b-up'
        ? Promise.resolve({ data: { q: '第二次' } })
        : Promise.resolve({ data: { r: 1 } }),
    );
    fireEvent.click(buttons[0]);
    await waitFor(() =>
      expect(onExecute).toHaveBeenCalledWith(
        'b-down',
        expect.objectContaining({ form: { q: '第二次' } }),
      ),
    );
    expect(onExecute.mock.calls.filter(([id]) => id === 'b-down')).toHaveLength(2);
  });

  it('旧响应拒收：并发同区块重跑仅最新响应落账', async () => {
    const resolves: Array<(v: unknown) => void> = [];
    const onExecute = jest.fn((bindingId: string) =>
      bindingId === 'b-up'
        ? new Promise((resolve) => resolves.push(resolve))
        : Promise.resolve({ data: {} }),
    );
    render(
      <App>
        <CompositeRenderer sections={upDown()} bindings={[]} onExecute={onExecute as never} />
      </App>,
    );

    const buttons = await screen.findAllByRole('button', { name: '执行' });
    fireEvent.click(buttons[0]); // the first request (pending)
    fireEvent.click(buttons[0]); // re-run immediately (pending)
    await waitFor(() =>
      expect(onExecute.mock.calls.filter(([id]) => id === 'b-up')).toHaveLength(2),
    );

    resolves[0]({ data: { latest: '旧响应' } }); // the oldest response arrives last: it must be rejected
    resolves[1]({ data: { latest: '最新响应' } }); // the latest response settles
    await screen.findByText('最新响应');
    expect(screen.queryByText('旧响应')).not.toBeInTheDocument();
    expect(onExecute.mock.calls.filter(([id]) => id === 'b-up')).toHaveLength(2);
    // cascades once, keyed by the latest revision only
    expect(onExecute.mock.calls.filter(([id]) => id === 'b-down')).toHaveLength(1);
  });

  it('依赖循环拒绝：A→B→A 不形成无限级联', async () => {
    const sections: CompositeSection[] = [
      { key: 'a', bindingId: 'b-a', view: 'fields', title: { 'zh-CN': 'A' } },
      {
        key: 'b',
        bindingId: 'b-b',
        view: 'fields',
        refreshOn: ['a'],
        title: { 'zh-CN': 'B' },
      },
      {
        key: 'a2',
        bindingId: 'b-a2',
        view: 'fields',
        refreshOn: ['b'],
        title: { 'zh-CN': 'A2' },
      },
    ];
    // a2 depends on b, b depends on a, a depends on a2 -- a closed loop
    sections[0].refreshOn = ['a2'];

    const onExecute = jest.fn(() => Promise.resolve({ data: {} }));
    render(
      <App>
        <CompositeRenderer sections={sections} bindings={[]} onExecute={onExecute as never} />
      </App>,
    );

    const buttons = await screen.findAllByRole('button', { name: '执行' });
    fireEvent.click(buttons[0]); // trigger a manually
    await waitFor(() =>
      expect(onExecute).toHaveBeenCalledWith('b-a', expect.objectContaining({ form: {} })),
    );
    // the whole ring (a->a2->b->a) is judged a cycle: apart from manual triggers every block on the ring refuses to cascade
    await new Promise((r) => setTimeout(r, 0));
    expect(onExecute.mock.calls.filter(([id]) => id === 'b-a')).toHaveLength(1);
    expect(onExecute.mock.calls.filter(([id]) => id === 'b-b')).toHaveLength(0);
    expect(onExecute.mock.calls.filter(([id]) => id === 'b-a2')).toHaveLength(0);
  });

  it('动作链失败中止：执行类步骤失败即终止后续步骤', async () => {
    const sections: CompositeSection[] = [
      {
        key: 'list',
        bindingId: 'b-list',
        view: 'table',
        title: { 'zh-CN': '列表' },
        table: { columns: [{ key: 'uid', title: { 'zh-CN': 'UID' } }] },
        toolbar: {
          actions: [
            {
              label: { 'zh-CN': '链式操作' },
              chain: [
                { kind: 'runBinding', target: 'willFail' },
                { kind: 'runBinding', target: 'neverRuns' },
              ],
            },
          ],
        },
      },
      { key: 'willFail', bindingId: 'b-fail', view: 'fields', title: { 'zh-CN': '必失败' } },
      { key: 'neverRuns', bindingId: 'b-after', view: 'fields', title: { 'zh-CN': '后续' } },
    ];
    const onExecute = jest.fn((bindingId: string) =>
      bindingId === 'b-fail' ? Promise.reject(new Error('boom')) : Promise.resolve({ data: {} }),
    );
    render(
      <App>
        <CompositeRenderer sections={sections} bindings={[]} onExecute={onExecute as never} />
      </App>,
    );

    fireEvent.click(await screen.findByRole('button', { name: '链式操作' }));
    await waitFor(() =>
      expect(onExecute).toHaveBeenCalledWith('b-fail', expect.objectContaining({ form: {} })),
    );
    // chain steps after a failed step no longer execute (errors are not swallowed to keep running)
    await new Promise((r) => setTimeout(r, 0));
    expect(onExecute.mock.calls.filter(([id]) => id === 'b-after')).toHaveLength(0);
  });
});
