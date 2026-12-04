/** V5 T5.3 acceptance: a selected row -> the action's param values (the CompositeRenderer component-level linkage). */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import { CompositeRenderer } from '../index';
import type { CompositeSection } from '@/types/dashboard';

jest.mock('@/services/api/functions', () => ({ invokeFunction: jest.fn() }));

// the heavy-DOM suite hits the default 5s per-case budget under coverage instrumentation load
// (isolated runs stay green); relaxed the same way as the Ops/Jobs heavy suites
jest.setTimeout(20000);

const sections: CompositeSection[] = [
  {
    key: 'playerListTable',
    bindingId: 'b-table',
    view: 'table',
    title: { 'zh-CN': '玩家列表' },
    autoRun: true,
    table: {
      columns: [
        { key: 'uid', title: { 'zh-CN': 'UID' } },
        { key: 'nickname', title: { 'zh-CN': '昵称' } },
      ],
    },
    events: [
      {
        event: 'rowSelected',
        action: {
          kind: 'runBinding',
          target: 'mailForm',
          params: { nickname: '{{playerListTable.selectedRow.nickname}}' },
        },
      },
    ],
  },
  {
    key: 'mailForm',
    bindingId: 'b-form',
    view: 'form',
    title: { 'zh-CN': '发邮件' },
    form: {
      jsonSchema: {
        type: 'object',
        properties: { nickname: { type: 'string', title: '昵称' } },
      },
    },
  },
];

function renderComposite(onExecute: jest.Mock) {
  const utils = render(
    <App>
      <CompositeRenderer
        sections={sections}
        bindings={[]}
        onExecute={onExecute as never}
        preview={false}
      />
    </App>,
  );
  return utils;
}

describe('CompositeRenderer 选中行联动（V5）', () => {
  it('选中表格行后，rowSelected 事件的 {{var.selectedRow.x}} 参数正确取值', async () => {
    const onExecute = jest.fn().mockResolvedValue({
      data: { items: [{ uid: 'u1', nickname: 'bob' }], total: 1 },
    });
    renderComposite(onExecute);

    // autoRun: executes as soon as the table loads
    await waitFor(() =>
      expect(onExecute).toHaveBeenCalledWith('b-table', expect.objectContaining({})),
    );
    await waitFor(() => expect(screen.getByText('bob')).toBeInTheDocument());

    // select the first row (radio)
    const radios = document.querySelectorAll('input[type="radio"]');
    expect(radios.length).toBeGreaterThan(0);
    fireEvent.click(radios[0]);

    // rowSelected -> runBinding mailForm, with nickname taken from selectedRow
    await waitFor(() =>
      expect(onExecute).toHaveBeenCalledWith(
        'b-form',
        expect.objectContaining({ form: { nickname: 'bob' } }),
      ),
    );
  });
});
