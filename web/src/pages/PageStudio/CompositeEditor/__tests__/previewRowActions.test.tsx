/** V5 preview action data flow: row actions -> dialog prefill,
 * selection events -> expression param evaluation. The scenarios align
 * with the preview-side equivalent of the design §11 acceptance
 * (selected row -> send email -> dialog prefill). */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import { jest } from '@jest/globals';
import PreviewRuntime from '../PreviewRuntime';
import { invokeFunction } from '@/services/api/functions';
import type { FunctionDescriptor } from '@/services/api/functions';
import type { PageNode } from '../model';

// the heavy DOM suite (full PreviewRuntime rendering) under full parallel load hits the default 5s case
// budget (always green in isolation); relaxed the same way as heavy suites like Ops/Jobs and Tickets/Detail
jest.setTimeout(20000);

jest.mock('@/services/api/functions', () => ({
  invokeFunction: jest.fn(async () => ({ result: { items: [] } })),
  listDescriptors: jest.fn(async () => []),
}));

const descriptors: FunctionDescriptor[] = [
  {
    id: 'player.list',
    outputSchema: {
      type: 'object',
      properties: {
        items: {
          type: 'array',
          items: {
            type: 'object',
            properties: { uid: { type: 'string' }, nickname: { type: 'string' } },
          },
        },
      },
    },
  },
  {
    id: 'mail.send',
    inputSchema: {
      type: 'object',
      properties: {
        playerId: { type: 'string', title: '玩家' },
        title: { type: 'string', title: '标题' },
      },
    },
  },
] as unknown as FunctionDescriptor[];

function tree(): PageNode[] {
  const form: PageNode = {
    id: 'form1',
    type: 'fnForm',
    props: {
      functionId: 'mail.send',
      title: '发邮件',
      sectionKey: 'mailSendForm',
      display: 'dialog',
    },
  };
  const table: PageNode = {
    id: 'tbl1',
    type: 'fnTable',
    props: {
      functionId: 'player.list',
      title: '玩家列表',
      sectionKey: 'playerListTable',
      span: 24,
      autoRun: false,
      columns: ['uid', 'nickname'],
      rowActions: [
        {
          label: '发邮件',
          targetSection: 'modal1',
          params: { playerId: 'row.uid', title: '{{row.nickname}} 的邮件' },
        },
      ],
      // selection event: expression param evaluation (the variable space = sectionKey -> runtime state)
      onRowSelected: {
        kind: 'openModal',
        target: 'modal1',
        params: { playerId: '{{playerListTable.selectedRow.uid}}' },
      },
    },
  };
  const modal: PageNode = {
    id: 'modal1',
    type: 'modal',
    props: { title: '发邮件弹窗', width: 'medium' },
    children: [form],
  };
  // the no-param openModal button: opens the same dialog but must leave no prefill behind
  const plainButton: PageNode = {
    id: 'btn1',
    type: 'button',
    props: { title: '打开弹窗', onClick: { kind: 'openModal', target: 'modal1' } },
  };
  return [table, plainButton, modal];
}

function playerIdValue(): string {
  const input = document.querySelector('input[id*="playerId"]') as HTMLInputElement | null;
  return input?.value ?? '';
}

function renderPreview() {
  const fnMap = new Map(descriptors.map((d) => [d.id, d]));
  return render(
    <App>
      <PreviewRuntime tree={tree()} fnById={fnMap} />
    </App>,
  );
}

const mockedInvoke = invokeFunction as unknown as jest.Mock;

async function executeTableWithMockRows() {
  // the preview defaults to mock mode (no switch needed) -- mock row uids start at the fixed u-1001
  fireEvent.click(screen.getByRole('button', { name: /执\s*行/ }));
  await waitFor(() => {
    expect(document.querySelectorAll('input[type="radio"]').length).toBeGreaterThan(0);
  });
}

describe('预览 V5 动作数据流', () => {
  beforeEach(() => {
    mockedInvoke.mockClear();
  });

  it('行操作：行字段映射 → 弹窗表单预填（row.uid / {{row.nickname}}）', async () => {
    renderPreview();
    await executeTableWithMockRows();

    // click the first row's send-email
    fireEvent.click(screen.getAllByText('发邮件')[0]);

    // the dialog opens and playerId is prefilled with the first row's mock uid (u-1001)
    await waitFor(() => expect(screen.getByText('发邮件弹窗')).toBeInTheDocument());
    await waitFor(() => {
      const input = document.querySelector('input[id*="playerId"]') as HTMLInputElement | null;
      expect(input?.value).toBe('u-1001');
    });
  });

  it('无参动作打开同一弹窗：不残留上一次的预填（替换语义）', async () => {
    renderPreview();
    await executeTableWithMockRows();

    // the row action prefills playerId=u-1001
    fireEvent.click(screen.getAllByText('发邮件')[0]);
    await waitFor(() => expect(screen.getByText('发邮件弹窗')).toBeInTheDocument());
    await waitFor(() => expect(playerIdValue()).toBe('u-1001'));

    // close the dialog (the top-right X) -> the no-param button opens it again -> the input should be empty
    const closeBtn = document.querySelector('.ant-modal-close') as HTMLButtonElement | null;
    expect(closeBtn).not.toBeNull();
    fireEvent.click(closeBtn!);
    fireEvent.click(screen.getByRole('button', { name: /打开弹窗/ }));
    await waitFor(() => expect(screen.getByText('发邮件弹窗')).toBeInTheDocument());
    expect(playerIdValue()).toBe('');
  });

  it('选中事件：{{var.selectedRow.uid}} 表达式参数求值 → 弹窗预填', async () => {
    renderPreview();
    await executeTableWithMockRows();

    // select the first row -> the onRowSelected action -> the dialog prefills selectedRow.uid
    fireEvent.click(document.querySelectorAll('input[type="radio"]')[0]);
    await waitFor(() => expect(screen.getByText('发邮件弹窗')).toBeInTheDocument());
    await waitFor(() => {
      const input = document.querySelector('input[id*="playerId"]') as HTMLInputElement | null;
      expect(input?.value).toBe('u-1001');
    });
  });
});
