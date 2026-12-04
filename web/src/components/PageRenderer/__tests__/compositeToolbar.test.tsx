/** The publish render side: the editor compiles buttons into the
 * table section's toolbar (compiler compileButton), and the render
 * side must consume them at the table card's header -- otherwise
 * the buttons vanish after publishing. Also covers dialog group
 * aggregation: toolbar buttons target the section named by the
 * group. */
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
    toolbar: {
      actions: [
        // the openModal kind: targetSection = the dialog group's name
        { label: { 'zh-CN': '发邮件' }, targetSection: 'mailModal' },
        // the refresh kind: refreshNode inside the chain
        {
          label: { 'zh-CN': '刷新列表' },
          chain: [{ kind: 'refreshNode', target: 'playerListTable' }],
        },
      ],
    },
  },
  {
    key: 'mailForm',
    bindingId: 'b-form',
    view: 'form',
    title: { 'zh-CN': '发邮件表单' },
    display: 'dialog',
    group: 'mailModal',
    form: {
      jsonSchema: {
        type: 'object',
        properties: { to: { type: 'string', title: '收件人' } },
      },
    },
  },
];

function renderComposite(onExecute: jest.Mock) {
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

describe('CompositeRenderer 表格工具栏按钮', () => {
  it('view=table 区块的 toolbar.actions 在表格卡片头部渲染', async () => {
    const onExecute = jest.fn().mockResolvedValue({
      data: { items: [{ uid: 'u1', nickname: 'bob' }], total: 1 },
    });
    renderComposite(onExecute);
    await waitFor(() => expect(screen.getByText('bob')).toBeInTheDocument());

    expect(screen.getByRole('button', { name: '发邮件' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '刷新列表' })).toBeInTheDocument();
  });

  it('openModal 型按钮按 group 打开弹窗', async () => {
    const onExecute = jest.fn().mockResolvedValue({
      data: { items: [{ uid: 'u1', nickname: 'bob' }], total: 1 },
    });
    renderComposite(onExecute);
    await waitFor(() => expect(screen.getByText('bob')).toBeInTheDocument());

    fireEvent.click(screen.getByRole('button', { name: '发邮件' }));
    // the dialog title comes from the group's first matching dialog section
    await waitFor(() => expect(screen.getByText('发邮件表单')).toBeInTheDocument());
  });

  it('刷新型按钮执行 chain 内 refreshNode', async () => {
    const onExecute = jest.fn().mockResolvedValue({
      data: { items: [{ uid: 'u1', nickname: 'bob' }], total: 1 },
    });
    renderComposite(onExecute);
    // the autoRun's first execution
    await waitFor(() =>
      expect(onExecute).toHaveBeenCalledWith('b-table', expect.objectContaining({})),
    );
    expect(onExecute).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole('button', { name: '刷新列表' }));
    await waitFor(() => expect(onExecute).toHaveBeenCalledTimes(2));
  });
});
