/** U9 refreshOn cascade-failure policy (cascadePolicy) coverage.
 *
 * When an upstream section's execution fails (an onExecute reject ->
 * runSection writes the error marker), the downstream handles it per
 * cascadePolicy: pause (the default, no re-run + a notice) / keep (no
 * re-run, silently keeps the old data) / clear (no re-run, clears the
 * data); after the upstream recovers (error->ok) the cascade resumes
 * automatically. */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import { CompositeRenderer } from '../CompositeRenderer';
import type { CompositeSection } from '@/types/dashboard';

jest.mock('@/services/api/functions', () => ({ invokeFunction: jest.fn() }));

type AppApi = ReturnType<typeof App.useApp>;

function renderComposite(sections: CompositeSection[], onExecute: jest.Mock) {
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
  return captured;
}

const upDown = (policy?: 'clear' | 'keep' | 'pause'): CompositeSection[] => [
  { key: 'upstream', bindingId: 'b-up', view: 'fields', title: { 'zh-CN': '上游' } },
  {
    key: 'downstream',
    bindingId: 'b-down',
    view: 'fields',
    refreshOn: ['upstream'],
    title: { 'zh-CN': '下游' },
    ...(policy ? { cascadePolicy: policy } : {}),
  },
];

describe('CompositeRenderer U9 级联失败策略', () => {
  it('pause（缺省）：上游失败下游不重跑，提示「联动已暂停」', async () => {
    const sections: CompositeSection[] = [
      {
        key: 'upstream',
        bindingId: 'b-up',
        view: 'fields',
        autoRun: true,
        title: { 'zh-CN': '上游' },
      },
      {
        key: 'downstream',
        bindingId: 'b-down',
        view: 'fields',
        refreshOn: ['upstream'],
        title: { 'zh-CN': '下游' },
      },
    ];
    const onExecute = jest
      .fn()
      .mockImplementation((bindingId: string) =>
        bindingId === 'b-up'
          ? Promise.reject(new Error('boom'))
          : Promise.resolve({ data: { r: 1 } }),
      );
    const app = renderComposite(sections, onExecute);
    const warningSpy = jest.spyOn(app.current!.message, 'warning');

    await waitFor(() =>
      expect(onExecute).toHaveBeenCalledWith('b-up', expect.objectContaining({})),
    );
    await waitFor(() => expect(warningSpy).toHaveBeenCalled());
    // the downstream is not linkage-triggered (the default pause)
    expect(onExecute).not.toHaveBeenCalledWith('b-down', expect.objectContaining({}));
  });

  it('pause 恢复：上游失败→成功（error→ok）后级联自动续跑', async () => {
    const sections: CompositeSection[] = [
      // autoRun=false: two manual clicks build the fail->recover sequence
      { key: 'upstream', bindingId: 'b-up', view: 'fields', title: { 'zh-CN': '上游' } },
      {
        key: 'downstream',
        bindingId: 'b-down',
        view: 'fields',
        refreshOn: ['upstream'],
        title: { 'zh-CN': '下游' },
      },
    ];
    const onExecute = jest.fn((bindingId: string) =>
      bindingId === 'b-up'
        ? Promise.resolve({ data: { q: 'x' } })
        : Promise.resolve({ data: { r: 1 } }),
    );
    onExecute.mockImplementationOnce(() => Promise.reject(new Error('boom')));
    renderComposite(sections, onExecute);

    const buttons = await screen.findAllByRole('button', { name: '执行' });
    fireEvent.click(buttons[0]); // the upstream's first click: fails
    await waitFor(() =>
      expect(onExecute).toHaveBeenCalledWith('b-up', expect.objectContaining({})),
    );
    expect(onExecute).not.toHaveBeenCalledWith('b-down', expect.objectContaining({}));

    fireEvent.click(buttons[0]); // the upstream's second click: succeeds -> the cascade recovers
    await waitFor(
      () => expect(onExecute).toHaveBeenCalledWith('b-down', expect.objectContaining({})),
      {
        timeout: 2500,
      },
    );
  });

  it('clear：上游失败后下游旧数据被清空', async () => {
    const onExecute = jest.fn((bindingId: string) =>
      bindingId === 'b-up'
        ? Promise.reject(new Error('boom'))
        : Promise.resolve({ data: { stale: '旧数据' } }),
    );
    renderComposite(upDown('clear'), onExecute);

    // run the downstream first, producing old data
    const buttons = await screen.findAllByRole('button', { name: '执行' });
    fireEvent.click(buttons[1]);
    expect(await screen.findByText('stale')).toBeInTheDocument();

    // the upstream fails -> the cascade's clear empties the downstream
    fireEvent.click(buttons[0]);
    await waitFor(() => expect(screen.queryByText('stale')).not.toBeInTheDocument());
    // the downstream was not re-run (clear = no re-run, only clears the data)
    expect(onExecute.mock.calls.filter(([id]) => id === 'b-down')).toHaveLength(1);
  });

  it('keep：上游失败后下游旧数据保留、无提示', async () => {
    const onExecute = jest.fn((bindingId: string) =>
      bindingId === 'b-up'
        ? Promise.reject(new Error('boom'))
        : Promise.resolve({ data: { kept: '保留数据' } }),
    );
    const app = renderComposite(upDown('keep'), onExecute);
    const warningSpy = jest.spyOn(app.current!.message, 'warning');

    const buttons = await screen.findAllByRole('button', { name: '执行' });
    fireEvent.click(buttons[1]);
    expect(await screen.findByText('kept')).toBeInTheDocument();

    fireEvent.click(buttons[0]);
    await waitFor(() =>
      expect(onExecute).toHaveBeenCalledWith('b-up', expect.objectContaining({})),
    );
    // the data kept + no warning notice + no re-run
    expect(screen.getByText('kept')).toBeInTheDocument();
    expect(warningSpy).not.toHaveBeenCalled();
    expect(onExecute.mock.calls.filter(([id]) => id === 'b-down')).toHaveLength(1);
  });
});
