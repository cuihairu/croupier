/** The editor toolbar's always-present save-as-component button (the V1
 * discoverability, full-page integration render).
 * Regression point: the button previously rendered only when
 * multiIds.size > 0 -- the capability entry was completely invisible.
 * Now it is always present even without a multi-selection (disabled +
 * a teaching Tooltip), and enables with a count after multi-select.
 */
import React from 'react';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { App } from 'antd';
import CompositeEditorPage from '../index';
import { listDescriptors } from '@/services/api/functions';

jest.mock('@/services/api/functions', () => ({
  invokeFunction: jest.fn(async () => ({ result: {} })),
  listDescriptors: jest.fn(async () => []),
}));

// full-page render (DndContext + PageContainer + template-guide/function-panel fetches), relaxed budget
jest.setTimeout(20000);
const FIND = { timeout: 5000 } as const;

describe('顶栏「保存为组件」常驻按钮（V1 发现性）', () => {
  it('未多选时渲染禁用态按钮（不再消失）', async () => {
    render(
      <App>
        <CompositeEditorPage />
      </App>,
    );
    // the empty-canvas template guide (the request mock returns {} -> no composite templates)
    await screen.findByText(/从模板开始/, undefined, FIND);
    // the name uses a regex: the antd icon's aria-label (appstore) joins the accessible name
    const btn = screen.getByRole('button', { name: /保存为组件$/ });
    expect(btn).toBeDisabled();
  });

  it('悬停禁用按钮显示多选教学 Tooltip', async () => {
    render(
      <App>
        <CompositeEditorPage />
      </App>,
    );
    await screen.findByText(/从模板开始/, undefined, FIND);
    // hover lands on the wrapping span (a disabled button dispatches no mouse events)
    const btn = screen.getByRole('button', { name: /保存为组件$/ });
    fireEvent.mouseEnter(btn.parentElement as HTMLElement);
    await waitFor(() => expect(screen.getByText(/Shift\+点击 多选画布节点/)).toBeInTheDocument(), {
      timeout: 5000,
    });
  });

  it('多选画布节点后按钮转为启用态并显示计数', async () => {
    (listDescriptors as unknown as jest.Mock).mockImplementation(async () => [
      {
        id: 'player.list',
        resource: 'player',
        summary: { 'zh-CN': '玩家列表' },
        outputSchema: {
          type: 'object',
          properties: { items: { type: 'array', items: { type: 'object' } } },
        },
      },
    ]);
    render(
      <App>
        <CompositeEditorPage />
      </App>,
    );
    // blank start: skip the template guide and enter the editable canvas
    fireEvent.click(await screen.findByRole('button', { name: '从空白开始' }, FIND));
    // the left column switches to the functions tab: a function-tree node's label = the operation||id tail segment (here 'list')
    fireEvent.click(await screen.findByRole('tab', { name: '函数' }, FIND));
    const fnNode = await screen.findByText('list', undefined, FIND);
    fireEvent.click(fnNode);
    // the fnTable card appears on the canvas (the scaffold title takes the summary); Shift+click joins the multi-selection set
    // (the card title shares its name with the Preview's internal title; take the first = the card header, on the onSelect bubble path)
    const cards = await screen.findAllByText('玩家列表', undefined, FIND);
    fireEvent.click(cards[0], { shiftKey: true });
    // the FormattedMessage test mock does no ICU interpolation -> the enabled copy is the save-as-component ({count}) form
    const active = await screen.findByRole('button', { name: /保存为组件（\{count\}）/ }, FIND);
    expect(active).toBeEnabled();
  });
});
