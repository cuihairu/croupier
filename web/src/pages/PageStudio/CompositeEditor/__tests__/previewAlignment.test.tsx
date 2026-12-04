/** Batch C regression locks: the preview runtime aligning the key data flows
 * of the published runtime.
 * - A1 real-response normalization: invokeFunction returns {result} (the
 *   FunctionInvokeResponse contract) and the preview must normalize it into
 *   {data} page state for {{var.data.x}} to evaluate;
 * - A2 row-action {{row.x}} expression source text -> row field lookup (slice
 *   boundary);
 * - A3 inputAssignments explicit mapping evaluation (page_state via page
 *   state + field path);
 * - A5 modal submit failure stays open / success closes;
 * - A6 action chain steps dispatch by kind (showMessage main action +
 *   refreshNode chain step);
 * - A7 table row click (onRowClick) / field card click (onClick) events;
 * - A8 the row-action chain runs after the modal opens (row as context);
 * - A9 form current values write into the values runtime state
 *   ({{var.values.x}} evaluation). */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import { jest } from '@jest/globals';
import PreviewRuntime from '../PreviewRuntime';
import { invokeFunction } from '@/services/api/functions';
import type { FunctionDescriptor } from '@/services/api/functions';
import type { PageNode } from '../model';

jest.mock('@/services/api/functions', () => ({
  invokeFunction: jest.fn(async () => ({ result: { items: [] } })),
  listDescriptors: jest.fn(async () => []),
}));

// PreviewRuntime renders the full tree plus multiple waitFor rounds; under full parallel load this hit the default 5s
// per-test timeout (isolated runs stay green) -- widen the per-case budget, same method as Ops/Jobs and the other heavy suites.
jest.setTimeout(20000);

const mockedInvoke = invokeFunction as unknown as jest.Mock;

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
        total: { type: 'number' },
      },
    },
  },
  {
    id: 'player.search',
    inputSchema: {
      type: 'object',
      properties: { kw: { type: 'string', title: '关键词' } },
    },
  },
  {
    id: 'player.get',
    inputSchema: {
      type: 'object',
      properties: { uid: { type: 'string', title: '玩家' } },
    },
  },
  {
    id: 'mail.send',
    inputSchema: {
      type: 'object',
      properties: { playerId: { type: 'string', title: '玩家' } },
    },
  },
] as unknown as FunctionDescriptor[];

/** The modal (row-action / row-click target). */
const mailModal: PageNode = {
  id: 'm1',
  type: 'modal',
  props: { title: '发邮件弹窗', width: 'medium' },
  children: [
    {
      id: 'mailForm1',
      type: 'fnForm',
      props: { functionId: 'mail.send', title: '发邮件', sectionKey: 'mailSendForm' },
    },
  ],
};

/** The auto-run table (its sectionKey is the expression variable-space entry). */
function tableNode(extra: Record<string, unknown> = {}): PageNode {
  return {
    id: 'tbl1',
    type: 'fnTable',
    props: {
      functionId: 'player.list',
      title: '玩家列表',
      sectionKey: 'playerListTable',
      span: 24,
      autoRun: true,
      columns: ['uid', 'nickname'],
      ...extra,
    },
  };
}

/** The detail field card (the runBinding target). */
function fieldsNode(extra: Record<string, unknown> = {}): PageNode {
  return {
    id: 'f2',
    type: 'fnFields',
    props: {
      functionId: 'player.get',
      title: '玩家详情',
      sectionKey: 'playerDetail',
      span: 24,
      ...extra,
    },
  };
}

function buttonNode(title: string, onClick: Record<string, unknown>): PageNode {
  return { id: `btn-${title}`, type: 'button', props: { title, onClick } };
}

function renderPreview(nodes: PageNode[]) {
  const utils = render(
    <App>
      <PreviewRuntime tree={nodes} fnById={new Map(descriptors.map((d) => [d.id, d]))} />
    </App>,
  );
  // This file locks the real-call path data flows: the preview defaults to mock mode, so switch to real explicitly
  // (applyMockMode clears state and re-runs autoRun in real mode)
  fireEvent.click(screen.getByRole('switch')); // off
  return utils;
}

/** Default mock: player.list returns two rows + total=2 (the real {result} response shape). */
function mockListOk(extra: Record<string, unknown> = {}) {
  mockedInvoke.mockImplementation(async (fid: string) => {
    if (fid === 'mail.send') return { result: { ok: true } };
    return {
      result: {
        items: [
          { uid: 'u1', nickname: 'alice' },
          { uid: 'u2', nickname: 'bob' },
        ],
        total: 2,
      },
      ...extra,
    };
  });
}

describe('预览对齐发布运行时（批次 C）', () => {
  beforeEach(() => {
    mockedInvoke.mockReset();
    mockListOk();
  });

  it('A1：真实响应 {result} 归一为 {data} 页面状态，{{var.data.total}} 可求值', async () => {
    renderPreview([
      tableNode(),
      fieldsNode(),
      buttonNode('查详情', {
        kind: 'runBinding',
        target: 'f2',
        params: { uid: '{{playerListTable.data.total}}' },
      }),
    ]);
    // The autoRun table renders row data
    await waitFor(() => expect(screen.getByText('alice')).toBeInTheDocument());

    fireEvent.click(screen.getByRole('button', { name: /查详情/ }));
    // total=2 (a number) evaluates from the normalized data -- before the fix the raw response was stored, always undefined
    await waitFor(() =>
      expect(mockedInvoke).toHaveBeenCalledWith('player.get', expect.objectContaining({ uid: 2 })),
    );
  });

  it('A2+A8：行操作 {{row.uid}} 预填弹窗 + 链内 refreshNode 重跑表格', async () => {
    renderPreview([
      tableNode({
        rowActions: [
          {
            label: '发邮件',
            targetSection: 'm1',
            params: { playerId: '{{row.uid}}' },
            chain: [{ kind: 'refreshNode', target: 'tbl1' }],
          },
        ],
      }),
      mailModal,
    ]);
    await waitFor(() => expect(screen.getByText('alice')).toBeInTheDocument());
    expect(mockedInvoke).toHaveBeenCalledTimes(1); // autoRun only

    fireEvent.click(screen.getAllByText('发邮件')[0]);
    await waitFor(() => expect(screen.getByText('发邮件弹窗')).toBeInTheDocument());
    // The {{row.uid}} expression source text -> the first row's uid (slice boundary fix)
    await waitFor(() => {
      const input = document.querySelector('input[id*="playerId"]') as HTMLInputElement | null;
      expect(input?.value).toBe('u1');
    });
    // The row-action chain runs refreshNode after the modal opens
    await waitFor(() => expect(mockedInvoke).toHaveBeenCalledTimes(2));
    expect(mockedInvoke.mock.calls[1][0]).toBe('player.list');
  });

  it('A3：inputAssignments（page_state）按 selectedRow/uid 路径求值', async () => {
    renderPreview([
      tableNode(),
      fieldsNode({
        inputAssignments: [
          { param: 'uid', kind: 'page_state', sourceNodeId: 'tbl1', field: 'selectedRow/uid' },
        ],
      }),
    ]);
    await waitFor(() => expect(screen.getByText('alice')).toBeInTheDocument());

    // Select the first row (writes page state synchronously) -> run the field card
    fireEvent.click(document.querySelectorAll('input[type="radio"]')[0]);
    fireEvent.click(screen.getByRole('button', { name: /执\s*行/ }));
    await waitFor(() =>
      expect(mockedInvoke).toHaveBeenCalledWith(
        'player.get',
        expect.objectContaining({ uid: 'u1' }),
      ),
    );
  });

  it('A5：弹窗提交失败保持打开（可重试），成功才关闭', async () => {
    renderPreview([
      tableNode({
        rowActions: [{ label: '发邮件', targetSection: 'm1', params: { playerId: '{{row.uid}}' } }],
      }),
      mailModal,
    ]);
    await waitFor(() => expect(screen.getByText('alice')).toBeInTheDocument());

    // Failure path: mail.send rejects -> the modal stays open
    mockedInvoke.mockImplementation(async (fid: string) => {
      if (fid === 'mail.send') throw new Error('agent 离线');
      return {
        result: {
          items: [
            { uid: 'u1', nickname: 'alice' },
            { uid: 'u2', nickname: 'bob' },
          ],
          total: 2,
        },
      };
    });
    fireEvent.click(screen.getAllByText('发邮件')[0]);
    await waitFor(() => expect(screen.getByText('发邮件弹窗')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: /提\s*交/ }));
    await waitFor(() =>
      expect(mockedInvoke).toHaveBeenCalledWith('mail.send', expect.objectContaining({})),
    );
    expect(screen.getByText('发邮件弹窗')).toBeInTheDocument(); // still open

    // Success path: restore a parseable response -> the modal closes after submit
    mockListOk();
    fireEvent.click(screen.getByRole('button', { name: /提\s*交/ }));
    await waitFor(() => expect(screen.queryByText('发邮件弹窗')).toBeNull());
  });

  it('A6：showMessage 主动作 + refreshNode 链步骤都执行（链按 kind 分派）', async () => {
    renderPreview([
      tableNode(),
      buttonNode('提示并刷新', {
        kind: 'showMessage',
        target: '',
        params: { message: '操作成功' },
        chain: [{ kind: 'refreshNode', target: 'tbl1' }],
      }),
    ]);
    await waitFor(() => expect(screen.getByText('alice')).toBeInTheDocument());
    expect(mockedInvoke).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole('button', { name: /提示并刷新/ }));
    await waitFor(() => expect(screen.getByText('操作成功')).toBeInTheDocument());
    await waitFor(() => expect(mockedInvoke).toHaveBeenCalledTimes(2));
  });

  it('A7：表格行点击触发 onRowClick（row 作上下文打开弹窗）', async () => {
    renderPreview([tableNode({ onRowClick: { kind: 'openModal', target: 'm1' } }), mailModal]);
    await waitFor(() => expect(screen.getByText('alice')).toBeInTheDocument());

    fireEvent.click(screen.getByText('alice'));
    await waitFor(() => expect(screen.getByText('发邮件弹窗')).toBeInTheDocument());
  });

  it('A9：表单当前值写入 values 状态，{{var.values.kw}} 可求值', async () => {
    renderPreview([
      {
        id: 'sf1',
        type: 'fnForm',
        props: {
          functionId: 'player.search',
          title: '搜索',
          sectionKey: 'searchForm',
          span: 24,
        },
      },
      fieldsNode(),
      buttonNode('按值查详情', {
        kind: 'runBinding',
        target: 'f2',
        params: { uid: '{{searchForm.values.kw}}' },
      }),
    ]);

    fireEvent.change(screen.getByLabelText(/关键词/), { target: { value: 'abc' } });
    fireEvent.click(screen.getByRole('button', { name: /按值查详情/ }));
    await waitFor(() =>
      expect(mockedInvoke).toHaveBeenCalledWith(
        'player.get',
        expect.objectContaining({ uid: 'abc' }),
      ),
    );
  });
});
