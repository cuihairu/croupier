/** The U10 block-level conditional display render coverage.
 *
 * Covered paths: when visibleWhen is unsatisfied the block does
 * not render but autoRun still executes; staticForm values (the
 * values addressing segment) drive the condition flipping a
 * block in/out; tab block conditional filtering (inside a
 * tabbed page). */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import { CompositeRenderer } from '../CompositeRenderer';
import type { CompositeSection } from '@/types/dashboard';

jest.mock('@/services/api/functions', () => ({ invokeFunction: jest.fn() }));

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

function renderComposite(sections: CompositeSection[], onExecute: jest.Mock) {
  return render(
    <App>
      <CompositeRenderer
        sections={sections}
        bindings={[]}
        onExecute={onExecute as never}
        preview={false}
      />
    </App>,
  );
}

describe('CompositeRenderer U10：区块级条件显示', () => {
  it('条件不满足：区块不渲染，但 autoRun 执行照常（显隐不剔除执行）', async () => {
    const sections: CompositeSection[] = [
      {
        key: 'vipTable',
        bindingId: 'b-vip',
        view: 'fields',
        autoRun: true,
        title: { 'zh-CN': 'VIP 视图' },
        visibleWhen: {
          kind: 'equals',
          key: 'modeFilter',
          path: '/values/mode',
          value: 'advanced',
        },
      },
    ];
    const onExecute = jest.fn().mockResolvedValue({ data: { x: 1 } });
    renderComposite(sections, onExecute);
    await waitFor(() =>
      expect(onExecute).toHaveBeenCalledWith('b-vip', expect.objectContaining({})),
    );
    await sleep(100);
    // the source block has no value (undefined is not 'advanced') -> does not render
    expect(screen.queryByText('VIP 视图')).not.toBeInTheDocument();
  });

  it('staticForm 值变化驱动：条件满足后区块出现，改回后消失', async () => {
    const sections: CompositeSection[] = [
      {
        key: 'modeFilter',
        bindingId: 'b-filter',
        view: 'form',
        static: true,
        title: { 'zh-CN': '模式筛选' },
        form: {
          jsonSchema: {
            type: 'object',
            properties: { mode: { type: 'string', title: '模式' } },
          },
        },
      },
      {
        key: 'vipTable',
        bindingId: 'b-vip',
        view: 'fields',
        autoRun: true,
        title: { 'zh-CN': 'VIP 视图' },
        visibleWhen: {
          kind: 'equals',
          key: 'modeFilter',
          path: '/values/mode',
          value: 'advanced',
        },
      },
    ];
    const onExecute = jest.fn().mockResolvedValue({ data: {} });
    renderComposite(sections, onExecute);
    expect(screen.queryByText('VIP 视图')).not.toBeInTheDocument();

    const modeInput = (await screen.findByLabelText('模式')) as HTMLInputElement;
    fireEvent.change(modeInput, { target: { value: 'advanced' } });
    // the static value writes into results after the 400ms debounce -> the condition flips
    await waitFor(() => expect(screen.getByText('VIP 视图')).toBeInTheDocument(), {
      timeout: 1500,
    });

    fireEvent.change(modeInput, { target: { value: 'basic' } });
    await waitFor(() => expect(screen.queryByText('VIP 视图')).not.toBeInTheDocument(), {
      timeout: 1500,
    });
  });

  it('函数输出驱动（data 寻址段）：exists 条件命中后渲染', async () => {
    const sections: CompositeSection[] = [
      {
        key: 'playerTable',
        bindingId: 'b-player',
        view: 'fields',
        autoRun: true,
        title: { 'zh-CN': '玩家概览' },
      },
      {
        key: 'detailPanel',
        bindingId: 'b-detail',
        view: 'fields',
        title: { 'zh-CN': '详情面板' },
        visibleWhen: { kind: 'exists', key: 'playerTable', path: '/data/selected' },
      },
    ];
    const onExecute = jest.fn().mockResolvedValue({ data: { selected: { uid: 'u1' } } });
    renderComposite(sections, onExecute);
    // the upstream autoRun result writes into results -> the downstream condition evaluation hits
    await waitFor(() => expect(screen.getByText('详情面板')).toBeInTheDocument(), {
      timeout: 2000,
    });
  });

  it('tab 区块条件不满足：页签页内不渲染（Tabs 本身保留）', async () => {
    const sections: CompositeSection[] = [
      {
        key: 'hiddenTab',
        bindingId: 'b-t1',
        view: 'fields',
        display: 'tab',
        group: 'main',
        tab: { 'zh-CN': '隐藏页' },
        title: { 'zh-CN': '隐藏区块' },
        visibleWhen: {
          kind: 'equals',
          key: 'modeFilter',
          path: '/values/mode',
          value: 'never',
        },
      },
      {
        key: 'shownTab',
        bindingId: 'b-t2',
        view: 'fields',
        display: 'tab',
        group: 'main',
        tab: { 'zh-CN': '展示页' },
        title: { 'zh-CN': '展示区块' },
      },
    ];
    const onExecute = jest.fn().mockResolvedValue({ data: {} });
    renderComposite(sections, onExecute);
    expect(await screen.findByText('展示页')).toBeInTheDocument();
    expect(screen.getByText('隐藏页')).toBeInTheDocument();
    // the unsatisfied block is absent from the document (its tab container remains)
    expect(screen.queryByText('隐藏区块')).not.toBeInTheDocument();
    expect(screen.queryByText('展示区块')).not.toBeInTheDocument(); // a non-active page not rendering is Tabs' laziness
  });
});
