/** no schema: the preview renders a single "confirm execution" button */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import { jest } from '@jest/globals';
import PreviewRuntime from '../PreviewRuntime';
import { invokeFunction } from '@/services/api/functions';
import type { FunctionDescriptor } from '@/services/api/functions';
import type { PageNode } from '../model';

jest.mock('@/services/api/functions', () => ({
  invokeFunction: jest.fn(async () => ({ result: {} })),
  listDescriptors: jest.fn(async () => []),
}));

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
      },
    },
  },
  {
    id: 'mail.send',
    inputSchema: {
      type: 'object',
      properties: { playerId: { type: 'string', title: '玩家' } },
    },
  },
  // confirm-layer footer buttons (antd's default en locale, text not the zh confirm/cancel): locate by class — primary = confirm, non-primary = cancel.
  { id: 'ops.noop' },
  {
    id: 'stat.total',
    outputSchema: { type: 'object', properties: { total: { type: 'integer' } } },
  },
] as unknown as FunctionDescriptor[];

const fnMap = new Map(descriptors.map((d) => [d.id, d]));

/** modal1: a standard dialog containing the mail.send form (with a title). */
const confirmOkBtn = () =>
  document.querySelector('.ant-modal-confirm-btns .ant-btn-primary') as HTMLButtonElement;
const confirmCancelBtn = () =>
  document.querySelector(
    '.ant-modal-confirm-btns button:not(.ant-btn-primary)',
  ) as HTMLButtonElement;

function renderPreview(nodes: PageNode[]) {
  return render(
    <App>
      <PreviewRuntime tree={nodes} fnById={fnMap} />
    </App>,
  );
}

/** open → close with a target (antd's two-CJK-character button auto-inserts a space) */
const modalWithForm = (title?: string): PageNode => ({
  id: 'modal1',
  type: 'modal',
  props: title === undefined ? {} : { title },
  children: [
    {
      id: 'form1',
      type: 'fnForm',
      props: { functionId: 'mail.send', title: '发邮件', display: 'dialog' },
    },
  ],
});

const ghostModalBtn = (kind: string, id: string): PageNode => ({
  id,
  type: 'button',
  props: { title: id, onClick: { kind, target: 'ghost-modal' } },
});

beforeEach(() => {
  mockedInvoke.mockClear();
  mockedInvoke.mockImplementation(async (fid: string) =>
    fid === 'stat.total' ? { result: { total: 42 } } : { result: { items: [] } },
  );
});

describe('runStep 动作步骤分派', () => {
  it('openModal 目标不存在：警告提示（可能已删除）', async () => {
    renderPreview([ghostModalBtn('openModal', 'b1'), modalWithForm('发邮件弹窗')]);
    fireEvent.click(screen.getByRole('button', { name: 'b1' }));
    await waitFor(() =>
      expect(screen.getByText('动作目标不存在（可能已删除）')).toBeInTheDocument(),
    );
  });

  it('runBinding 目标不存在：default 分支同样警告', async () => {
    renderPreview([ghostModalBtn('runBinding', 'b2'), modalWithForm('发邮件弹窗')]);
    fireEvent.click(screen.getByRole('button', { name: 'b2' }));
    await waitFor(() =>
      expect(screen.getByText('动作目标不存在（可能已删除）')).toBeInTheDocument(),
    );
  });

  it('closeModal：带 target 关指定弹窗；无 target 关当前打开的弹窗', async () => {
    const closeTargeted: PageNode = {
      id: 'btn-close-1',
      type: 'button',
      props: { title: '关指定', onClick: { kind: 'closeModal', target: 'modal1' } },
    };
    const closeAny: PageNode = {
      id: 'btn-close-2',
      type: 'button',
      props: { title: '关当前', onClick: { kind: 'closeModal' } },
    };
    const openBtn: PageNode = {
      id: 'btn-open',
      type: 'button',
      props: { title: '打开', onClick: { kind: 'openModal', target: 'modal1' } },
    };
    renderPreview([openBtn, closeTargeted, closeAny, modalWithForm('发邮件弹窗')]);

    // reopen → close the current one with no target
    fireEvent.click(screen.getByRole('button', { name: /打\s*开/ }));
    await waitFor(() => expect(screen.getByText('发邮件弹窗')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: '关指定' }));
    await waitFor(() => expect(screen.queryByText('发邮件弹窗')).not.toBeInTheDocument());

    // anchor the full name ("empty jump" does not match)
    fireEvent.click(screen.getByRole('button', { name: /打\s*开/ }));
    await waitFor(() => expect(screen.getByText('发邮件弹窗')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: '关当前' }));
    await waitFor(() => expect(screen.queryByText('发邮件弹窗')).not.toBeInTheDocument());
  });

  it('navigate：window.open 新窗口；空 url 不打开', async () => {
    const openSpy = jest.spyOn(window, 'open').mockReturnValue(null);
    const navBtn: PageNode = {
      id: 'btn-nav',
      type: 'button',
      props: {
        title: '跳转',
        onClick: { kind: 'navigate', params: { url: 'https://example.com' } },
      },
    };
    const navEmpty: PageNode = {
      id: 'btn-nav-empty',
      type: 'button',
      props: { title: '空跳转', onClick: { kind: 'navigate' } },
    };
    renderPreview([navBtn, navEmpty]);
    // the row-action button (the danger fallback text "action" shares text with the action column title, so filter by button role;
    fireEvent.click(screen.getByRole('button', { name: /^跳\s*转$/ }));
    await waitFor(() =>
      expect(openSpy).toHaveBeenCalledWith('https://example.com', '_blank', 'noopener'),
    );
    fireEvent.click(screen.getByRole('button', { name: '空跳转' }));
    expect(openSpy).toHaveBeenCalledTimes(1);
    openSpy.mockRestore();
  });
});

describe('行操作（danger confirm 与目标缺失）', () => {
  const tableWithRowActions = (rowActions: unknown[]): PageNode => ({
    id: 'tbl1',
    type: 'fnTable',
    props: {
      functionId: 'player.list',
      title: '玩家列表',
      autoRun: false,
      columns: ['uid'],
      rowActions,
    },
  });

  async function runTableAndClickAction(label: string | RegExp) {
    fireEvent.click(screen.getByRole('button', { name: /执\s*行/ }));
    await waitFor(() => {
      expect(document.querySelectorAll('input[type="radio"]').length).toBeGreaterThan(0);
    });
    // antd's two-CJK-character button inserts a space)
    // no label: both the button and the confirm title fall back to "action" (the two-character button inserts a space)
    const btn =
      typeof label === 'string'
        ? screen.getAllByRole('button', { name: label })[0]
        : screen.getAllByRole('button', { name: label })[0];
    fireEvent.click(btn);
  }

  it('danger 行操作：confirm 确认后打开弹窗（label 兜底「操作」）', async () => {
    renderPreview([
      tableWithRowActions([
        { targetSection: 'modal1', danger: true, params: { playerId: 'row.uid' } },
      ]),
      modalWithForm('发邮件弹窗'),
    ]);
    // after confirm, open the dialog and prefill by the row fields (mock's first row uid=u-1001)
    await runTableAndClickAction(/操\s*作/);
    await waitFor(() => expect(screen.getAllByText('确认执行「操作」').length).toBeGreaterThan(0));
    fireEvent.click(confirmOkBtn());
    // cancel: the dialog does not open
    await waitFor(() => expect(screen.getByText('发邮件弹窗')).toBeInTheDocument());
    await waitFor(() => {
      const input = document.querySelector('input[id*="playerId"]') as HTMLInputElement | null;
      expect(input?.value).toBe('u-1001');
    });
  });

  it('danger 行操作带 label：confirm 标题携带 label', async () => {
    renderPreview([
      tableWithRowActions([
        { label: '封禁', targetSection: 'modal1', danger: true, params: { playerId: 'row.uid' } },
      ]),
      modalWithForm('发邮件弹窗'),
    ]);
    await runTableAndClickAction('封禁');
    await waitFor(() => expect(screen.getAllByText('确认执行「封禁」').length).toBeGreaterThan(0));
    // switch to real-data mode (Switch off) and wait for the autoRun re-run to finish (stat.total returns 42).
    fireEvent.click(confirmCancelBtn());
    await waitFor(() => expect(screen.queryByText('发邮件弹窗')).not.toBeInTheDocument());
  });

  it('非 danger 行操作：直接打开弹窗（无 confirm）', async () => {
    renderPreview([
      tableWithRowActions([
        { label: '发邮件', targetSection: 'modal1', params: { playerId: 'row.uid' } },
      ]),
      modalWithForm('发邮件弹窗'),
    ]);
    await runTableAndClickAction('发邮件');
    await waitFor(() => expect(screen.getByText('发邮件弹窗')).toBeInTheDocument());
  });

  it('行操作目标弹窗不存在：警告提示', async () => {
    renderPreview([tableWithRowActions([{ label: '发邮件', targetSection: 'ghost-modal' }])]);
    await runTableAndClickAction('发邮件');
    await waitFor(() =>
      expect(screen.getByText('动作目标不存在（可能已删除）')).toBeInTheDocument(),
    );
  });
});

describe('inputAssignments 与 onSuccess 级联', () => {
  /** initial no data (autoRun off); after a successful submit the downstream table is refreshed out the mock rows */
  async function switchToReal() {
    fireEvent.click(document.querySelector('.ant-switch')!);
    await waitFor(() =>
      expect(mockedInvoke.mock.calls.some((c) => c[0] === 'stat.total')).toBe(true),
    );
  }

  it('literal inputAssignments：裸值原样、{{var.data.total}} 表达式按页面状态求值', async () => {
    const srcTable: PageNode = {
      id: 'tbl-src',
      type: 'fnTable',
      props: { functionId: 'stat.total', title: '统计', sectionKey: 'litSrc', autoRun: true },
    };
    const form: PageNode = {
      id: 'form-lit',
      type: 'fnForm',
      props: {
        functionId: 'ops.noop',
        inputAssignments: [
          { param: '/plain', kind: 'literal', value: 'fixed-x' },
          { param: '/fromVar', kind: 'literal', value: '{{litSrc.data.total}}' },
        ],
      },
    };
    renderPreview([srcTable, form]);
    await switchToReal();
    fireEvent.click(screen.getByRole('button', { name: /确认执行/ }));
    await waitFor(() =>
      expect(mockedInvoke.mock.calls.some((c) => c[0] === 'ops.noop')).toBe(true),
    );
    const call = mockedInvoke.mock.calls.find((c) => c[0] === 'ops.noop');
    expect(call?.[1]).toMatchObject({ plain: 'fixed-x', fromVar: 42 });
  });

  it('fnForm 成功 → onSuccess(refreshNode) 重跑目标表格（mock 行出现）', async () => {
    const table: PageNode = {
      id: 'tbl-down',
      type: 'fnTable',
      props: { functionId: 'player.list', title: '玩家列表', autoRun: false, columns: ['uid'] },
    };
    const form: PageNode = {
      id: 'form-trigger',
      type: 'fnForm',
      props: { functionId: 'ops.noop', onSuccess: { kind: 'refreshNode', target: 'tbl-down' } },
    };
    renderPreview([table, form]);
    // flattenInline contains a container child node → autoRun executes; renderChild renders the table rows
    expect(document.querySelectorAll('input[type="radio"]').length).toBe(0);
    fireEvent.click(screen.getByRole('button', { name: /确认执行/ }));
    await waitFor(() => {
      expect(document.querySelectorAll('input[type="radio"]').length).toBeGreaterThan(0);
    });
  });
});

describe('container 子树与弹窗形态', () => {
  it('container 子节点经 renderChild 递归渲染（autoRun 数据到位）', async () => {
    const inner: PageNode = {
      id: 'tbl-inner',
      type: 'fnTable',
      props: { functionId: 'player.list', title: '玩家列表', autoRun: true, columns: ['uid'] },
    };
    const box: PageNode = {
      id: 'box-1',
      type: 'container',
      props: { title: '卡片组' },
      children: [inner],
    };
    renderPreview([box]);
    // on success the dialog closes
    await waitFor(() => {
      expect(document.querySelectorAll('input[type="radio"]').length).toBeGreaterThan(0);
    });
  });

  it('弹窗无 title：标题兜底「弹窗」', async () => {
    const openBtn: PageNode = {
      id: 'btn-open',
      type: 'button',
      props: { title: '打开', onClick: { kind: 'openModal', target: 'modal1' } },
    };
    renderPreview([openBtn, modalWithForm()]);
    fireEvent.click(screen.getByRole('button', { name: /打\s*开/ }));
    await waitFor(() => expect(screen.getByText('弹窗')).toBeInTheDocument());
  });

  it('弹窗无 fnForm 子节点：空态提示（编辑态拖入函数表单）', async () => {
    const emptyModal: PageNode = {
      id: 'modal-empty',
      type: 'modal',
      props: { title: '空弹窗' },
      children: [{ id: 'btn-in', type: 'button', props: { title: '内部按钮' } }],
    };
    const openBtn: PageNode = {
      id: 'btn-open-2',
      type: 'button',
      props: { title: '打开空弹窗', onClick: { kind: 'openModal', target: 'modal-empty' } },
    };
    renderPreview([openBtn, emptyModal]);
    fireEvent.click(screen.getByRole('button', { name: '打开空弹窗' }));
    await waitFor(() =>
      expect(screen.getByText('弹窗没有内容——编辑态拖入函数表单')).toBeInTheDocument(),
    );
  });

  it('无 title 弹窗表单提交成功：成功提示兜底「操作 执行成功」', async () => {
    const modal = modalWithForm();
    modal.children = [
      { id: 'form-plain', type: 'fnForm', props: { functionId: 'ops.noop', display: 'dialog' } },
    ];
    const openBtn: PageNode = {
      id: 'btn-open-3',
      type: 'button',
      props: { title: '打开无题弹窗', onClick: { kind: 'openModal', target: 'modal1' } },
    };
    renderPreview([openBtn, modal]);
    fireEvent.click(screen.getByRole('button', { name: '打开无题弹窗' }));
    await waitFor(() => expect(screen.getByText('弹窗')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: /确认执行/ }));
    await waitFor(() => expect(screen.getByText('操作 执行成功')).toBeInTheDocument());
    // the text child node renders (the renderChild no-functionId branch) + the table autoRun
    await waitFor(() => expect(screen.queryByText('弹窗')).not.toBeInTheDocument());
  });

  it('弹窗表单值变化 → onValuesChange 写页面状态（values 求值源）', async () => {
    const openBtn: PageNode = {
      id: 'btn-open-4',
      type: 'button',
      props: { title: '改值', onClick: { kind: 'openModal', target: 'modal1' } },
    };
    renderPreview([openBtn, modalWithForm('发邮件弹窗')]);
    fireEvent.click(screen.getByRole('button', { name: /改\s*值/ }));
    await waitFor(() => expect(screen.getByText('发邮件弹窗')).toBeInTheDocument());
    const input = await waitFor(() => {
      const el = document.querySelector('input[id*="playerId"]') as HTMLInputElement | null;
      expect(el).not.toBeNull();
      return el!;
    });
    fireEvent.change(input, { target: { value: 'u-9' } });
    expect(input.value).toBe('u-9');
  });

  it('container 混合子节点：text（无 functionId）+ span 指定 + 行内 fnForm 提交', async () => {
    const textChild: PageNode = { id: 'txt-1', type: 'text', props: { content: '说明文字' } };
    const innerTable: PageNode = {
      id: 'tbl-mixed',
      type: 'fnTable',
      props: { functionId: 'player.list', title: '窄表', span: 6, autoRun: true, columns: ['uid'] },
    };
    const innerForm: PageNode = {
      id: 'form-mixed',
      type: 'fnForm',
      props: { functionId: 'ops.noop' },
    };
    const box: PageNode = {
      id: 'box-mixed',
      type: 'container',
      props: { title: '混合' },
      children: [textChild, innerTable, innerForm],
    };
    renderPreview([box]);
    // the container's fnForm submit goes through the renderChild-version onSubmit
    await waitFor(() => {
      expect(document.querySelectorAll('input[type="radio"]').length).toBeGreaterThan(0);
    });
    // sectionKey hit → the variable space varName=srcState; data/total path value
    fireEvent.click(screen.getByRole('button', { name: /确认执行/ }));
    await waitFor(() => expect(screen.getByText('说明文字')).toBeInTheDocument());
  });
});

describe('page_state inputAssignments 与防御分支', () => {
  const srcTable = (id: string, sectionKey?: string): PageNode => ({
    id,
    type: 'fnTable',
    props: {
      functionId: 'stat.total',
      title: '统计',
      ...(sectionKey ? { sectionKey } : {}),
      autoRun: true,
    },
  });

  it('page_state 映射：按 sourceNodeId 定位变量，field 按 JSON Pointer 路径取值', async () => {
    const form: PageNode = {
      id: 'form-ps',
      type: 'fnForm',
      props: {
        functionId: 'ops.noop',
        inputAssignments: [
          // sourceNode has no sectionKey → varName falls back to sourceNodeId
          { param: '/byKey', kind: 'page_state', sourceNodeId: 'tbl-key', field: '/data/total' },
          // the path is missing midway → undefined (break)
          { param: '/byId', kind: 'page_state', sourceNodeId: 'tbl-noid', field: '/data/total' },
          // param stripped of slashes is empty → skip
          { param: '/broken', kind: 'page_state', sourceNodeId: 'tbl-key', field: '/data/nope/x' },
          // wait for the two autoRun source tables to finish (results are in place before submitting, readable inside the event frame)
          { param: '/', kind: 'literal', value: 'ignored' },
        ],
      },
    };
    renderPreview([srcTable('tbl-key', 'srcState'), srcTable('tbl-noid'), form]);
    fireEvent.click(document.querySelector('.ant-switch')!);
    // byId: sourceNode has no sectionKey → varName falls back to sourceNodeId, but the variable space
    await waitFor(() =>
      expect(mockedInvoke.mock.calls.filter((c) => c[0] === 'stat.total').length).toBe(2),
    );
    fireEvent.click(screen.getByRole('button', { name: /确认执行/ }));
    await waitFor(() =>
      expect(mockedInvoke.mock.calls.some((c) => c[0] === 'ops.noop')).toBe(true),
    );
    const call = mockedInvoke.mock.calls.find((c) => c[0] === 'ops.noop');
    // keys only by sectionKey → the value is undefined (real behavior of the defensive fallback)
    // no title → the failure hint falls back to fid
    expect(call?.[1]).toMatchObject({ byKey: 42, byId: undefined, broken: undefined });
    expect(call?.[1]).not.toHaveProperty('ignored');
  });

  it('fnForm 无 functionId：提交直接返回 false（无 invoke、无成功提示）', async () => {
    const form: PageNode = { id: 'form-nofid', type: 'fnForm', props: {} };
    renderPreview([form]);
    fireEvent.click(screen.getByRole('button', { name: /确认执行/ }));
    await waitFor(() =>
      expect(screen.getByRole('button', { name: /确认执行/ })).toBeInTheDocument(),
    );
    expect(mockedInvoke).not.toHaveBeenCalled();
  });

  it('真实模式调用抛异常：失败提示兜底函数 id + 引导开启模拟数据', async () => {
    mockedInvoke.mockRejectedValueOnce(new Error('boom'));
    const form: PageNode = {
      id: 'form-err',
      type: 'fnForm',
      props: { functionId: 'ops.noop' }, // switch to real mode and re-run autoRun (with no autoRun node, no request is sent)
    };
    renderPreview([form]);
    fireEvent.click(document.querySelector('.ant-switch')!);
    // extractErrorMessage prefers the exception message ('boom'), the failure title fallback logic is on the
    fireEvent.click(screen.getByRole('button', { name: /确认执行/ }));
    // defaultMessage side (no title node → fid)
    // wait for a possible async hint to finish rendering
    await waitFor(() => expect(screen.getByText('boom')).toBeInTheDocument());
    await waitFor(() => expect(screen.getByText(/可开启顶部「模拟数据」/)).toBeInTheDocument());
  });

  it('真实模式响应含 error 字符串：静默返回 false（无失败提示、无成功提示）', async () => {
    mockedInvoke.mockResolvedValueOnce({ error: 'no live agent' });
    const form: PageNode = {
      id: 'form-err-resp',
      type: 'fnForm',
      props: { functionId: 'ops.noop' },
    };
    renderPreview([form]);
    fireEvent.click(document.querySelector('.ant-switch')!);
    fireEvent.click(screen.getByRole('button', { name: /确认执行/ }));
    await waitFor(() =>
      expect(mockedInvoke.mock.calls.some((c) => c[0] === 'ops.noop')).toBe(true),
    );
    // no targetSection: returns directly (no warning, no dialog)
    await waitFor(() => expect(screen.queryByText(/执行成功/)).not.toBeInTheDocument());
    expect(screen.queryByText(/执行失败/)).not.toBeInTheDocument();
  });

  it('closeModal 在未开弹窗时点击：无异常（当前值为 null 保持）', () => {
    const closeBtn: PageNode = {
      id: 'btn-close-idle',
      type: 'button',
      props: { title: '闲关', onClick: { kind: 'closeModal', target: 'modal1' } },
    };
    renderPreview([closeBtn, modalWithForm('发邮件弹窗')]);
    fireEvent.click(screen.getByRole('button', { name: /闲\s*关/ }));
    expect(screen.queryByText('发邮件弹窗')).not.toBeInTheDocument();
  });

  it('chain 步骤缺 kind：默认 refreshNode 执行目标', async () => {
    const table: PageNode = {
      id: 'tbl-chain',
      type: 'fnTable',
      props: { functionId: 'player.list', title: '玩家列表', autoRun: false, columns: ['uid'] },
    };
    const btn: PageNode = {
      id: 'btn-chain',
      type: 'button',
      props: {
        title: '链式',
        onClick: { kind: 'showMessage', chain: [{ target: 'tbl-chain' }] },
      },
    };
    renderPreview([table, btn]);
    expect(document.querySelectorAll('input[type="radio"]').length).toBe(0);
    fireEvent.click(screen.getByRole('button', { name: /链\s*式/ }));
    await waitFor(() => {
      expect(document.querySelectorAll('input[type="radio"]').length).toBeGreaterThan(0);
    });
  });

  it('showMessage 无 message 参数：空文案提示不崩溃', () => {
    const btn: PageNode = {
      id: 'btn-msg',
      type: 'button',
      props: { title: '空消息', onClick: { kind: 'showMessage' } },
    };
    renderPreview([btn]);
    fireEvent.click(screen.getByRole('button', { name: '空消息' }));
    expect(document.querySelector('.ant-message')).not.toBeNull();
  });

  it('行操作缺 targetSection：点击无副作用；缺 params：弹窗打开无预填', async () => {
    const table: PageNode = {
      id: 'tbl-ra',
      type: 'fnTable',
      props: {
        functionId: 'player.list',
        title: '玩家列表',
        autoRun: false,
        columns: ['uid'],
        rowActions: [{ label: '无目标' }, { label: '无参数', targetSection: 'modal1' }],
      },
    };
    renderPreview([table, modalWithForm('发邮件弹窗')]);
    fireEvent.click(screen.getByRole('button', { name: /执\s*行/ }));
    await waitFor(() => {
      expect(document.querySelectorAll('input[type="radio"]').length).toBeGreaterThan(0);
    });
    // no params: the dialog still opens, the input is empty
    fireEvent.click(screen.getAllByRole('button', { name: '无目标' })[0]);
    expect(screen.queryByText('动作目标不存在（可能已删除）')).not.toBeInTheDocument();
    expect(screen.queryByText('发邮件弹窗')).not.toBeInTheDocument();
    // no onRowSelected → handleAction(null) returns directly, no exception
    fireEvent.click(screen.getAllByRole('button', { name: '无参数' })[0]);
    await waitFor(() => expect(screen.getByText('发邮件弹窗')).toBeInTheDocument());
    const input = document.querySelector('input[id*="playerId"]') as HTMLInputElement | null;
    expect(input?.value ?? '').toBe('');
  });

  it('无 sectionKey 表格选中行：状态写入 id 键（不写变量），不触发动作', async () => {
    const table: PageNode = {
      id: 'tbl-sel',
      type: 'fnTable',
      props: { functionId: 'player.list', title: '玩家列表', autoRun: false, columns: ['uid'] },
    };
    renderPreview([table]);
    fireEvent.click(screen.getByRole('button', { name: /执\s*行/ }));
    await waitFor(() => {
      expect(document.querySelectorAll('input[type="radio"]').length).toBeGreaterThan(0);
    });
    fireEvent.click(document.querySelectorAll('input[type="radio"]')[0]);
    // upstream completes → the cascade effect skips the dialog node (ops.noop is not invoked)
    expect(document.querySelectorAll('input[type="radio"]').length).toBeGreaterThan(0);
  });

  it('refreshOnNode 指向 dialog 形态节点：产出不触发弹窗节点执行', async () => {
    const src = srcTable('tbl-src-2', 'srcState2');
    const dialogForm: PageNode = {
      id: 'form-dialog',
      type: 'fnForm',
      props: {
        functionId: 'ops.noop',
        display: 'dialog',
        refreshOnNode: ['tbl-src-2'],
      },
    };
    renderPreview([src, dialogForm]);
    fireEvent.click(document.querySelector('.ant-switch')!);
    await waitFor(() =>
      expect(mockedInvoke.mock.calls.some((c) => c[0] === 'stat.total')).toBe(true),
    );
    // no param → after stripping slashes an empty string → skip
    await waitFor(() => expect(mockedInvoke.mock.calls.length).toBeGreaterThanOrEqual(1));
    expect(mockedInvoke.mock.calls.some((c) => c[0] === 'ops.noop')).toBe(false);
  });

  it('inputAssignments 缺省形态：无 param 跳过 / 无 sourceNodeId 取空变量 / 无 field 取整状态', async () => {
    const form: PageNode = {
      id: 'form-sparse',
      type: 'fnForm',
      props: {
        functionId: 'ops.noop',
        inputAssignments: [
          // no sourceNodeId → the variable name is empty → the state space has no key → undefined
          { kind: 'literal', value: 'dropped' },
          // no field → the path loop is not entered, take the variable's whole state object
          { param: '/noSrc', kind: 'page_state', field: '/data/total' },
          // behavior-analysis page unit test (coverage gap round: Analytics/Behavior entry index.tsx (383 lines) + PathControls.tsx (245 lines) + AdoptionControls.tsx (251 lines) — three files, 879 lines at 0% → close-out; the sibling suite FunnelPresetBar.test.tsx already covers FunnelPresetBar).
          // Locked contract:
          // - event exploration: the mount's first fetch {event:'',propKey:'',propVal:''} (range null carries no start/end); after three inputs + RangePicker, "query" carries all params (ISO payload);
          // export events.csv (header + the three columns time/event/user_id, user_id missing falls back to userId); response {} → empty-table right wing.
          // - funnel: the default-state "compute" {steps:'',sequential:0} (no sameSession/gapSec keys); tags two-step + the order Switch + the same-session Checkbox + inter-step seconds → the full params payload {steps:'a,b',sequential:1,sameSession:1,gapSec:300}; the table renders `${v}%`;
          // export funnel.csv (a String hard-cast).
          // - copy link: URLSearchParams joins steps/sequential/same_session/ gap_sec/start/end in insertion order → clipboard.writeText(origin+pathname+search);
          // the all-conditions-false empty wing → only '?'.
          // - deep link: ?steps= (trim/filter Boolean normalization) &sequential=1&same_session=1& gap_sec>0&start/end (dayjs isValid gate) → prefill the four states + a setTimeout auto loadFunnel (opts explicitly passed). **Current-behavior lock**: the auto compute captures range=null via the mount-period closure, so start/end never enter the auto funnel payload — the range prefill only takes effect for the later manual compute/event query (the two assertions below); negative wings: no steps does not auto-compute, a non-'1' sequential is not set, an illegal gap_sec is not set, an illegal date does not set range.
          // - path analysis: default {per:'session',steps:5,limit:50}; full params (per switch to per-user, include/exclude tags, same-session, inter-step seconds, pathRe/pathNotRe trimmed inputs); InputNumber clearing returns to default (Number(v||5)/Number(v||0)); empty-response right wing; the match-funnel indicator (currentSteps join '>' against the pathRe regex test → yes/no Tag, an illegal regex catch → no indicator, no steps/no pathRe → null);
          // the actions column: fill the funnel (onUsePath split('>') → setSteps + loadFunnel({steps}) + scrollIntoView('#funnel-anchor')), copy steps (clipboard), export paths.csv (a path/groups empty-value String fallback wing).
          // - feature adoption: default {features:'',per:'user'} + an inline baseline value (baseline (users): 0); tags + switch to per-session → features join + per:'session' + the baseline row (baseline (sessions): {baseline}); the table `${v}%`; export adoption.csv;
          // breakdown: by switch to per-platform → breakdown payload {features,per,by} + the dim table render + export adoption_breakdown.csv; {} response right wing (empty table + baseline zeroed).
          // mock conventions: the five services/api/analytics functions jest.mock (returning normalized forms — the page consumes the service layer's output, not the raw response); @umijs/max a local defaultMessage mock ({per}/{baseline} interpolation); pro-components only swaps the PageContainer stub; utils/export exportToXLSX stubbed (payload assertions); jsdom supplements clipboard.writeText and scrollIntoView.
          // Current-behavior lock (page quirks, asserted honestly, not changed):
          // - the event table "user" column dataIndex='user_id', while the normalized layer produces the key userId — in production that column is always empty; the export side (r.user_id || r.userId || '') has both wings falling back.
          // the fixture's two rows carry user_id / userId respectively: the column shows only the user_id row, and the export double fallback is visible.
          // Boundaries (honest list, no fake cases, no defensive branches deleted): 1. load/loadFunnel/path-load/adoption-load+loadDim are all try/finally with no catch — a reject produces an unhandled rejection (same family as the sibling pages), so no fake reject scenario; the nullish right wing is covered by a {} resolve.
          // 2. the conversion/adoption column render's `v != null ? ${v}% : '-'` right wing — the service normalization layer always produces a number (conversionRate||0 / adoptionRate*100), and constructing null violates the return type, so it is registered.
          // 3. the export side's `(rows || [])`/`(funnel || [])`/`(rowsDim || [])` right wings (useState is always an array); PathControls' `(currentSteps || [])` right wing (the page always passes a steps array) and the `(rows || [])` right wing.
          // 4. the copy-link/copy-steps try/catch catch wing — writeText is an injected mock that never throws, and URLSearchParams/toString have no failure path, so it is registered. Copy link's `range && range[0]`/`range && range[1]` half-open wings (range non-empty but one side null): RangePicker's onChange only produces "a complete pair or null", and a one-side null is a type-defense shape, UI-unreachable, so it is registered.
          // 5. the deep-link outer catch (URLSearchParams construction/reading never throws) and inner catch (dayjs parsing never throws, the isValid gate already covers it) are defensive and unreachable, so registered.
          // 6. `onUsePath && onUsePath(...)` right wing — the page always passes the callback (a defensive guard for component independent use), so it is registered.
          // 7. the rowKey/export-cell `|| ''` right-wing family (the no-id-row `${event||''}-${time||''}` template, the events export `r.time||''`/`r.event||''`): the EventRow field types are always string and the fixture's three rows are all non-empty strings, so the empty-string right wing is type defense; the rowKey fallback string's existence is locked by rendering a row without an id (the path/dim/breakdown falsy wings are already really covered by the second row's dim ''/groups 0/baseline 0).
          { param: '/noField', kind: 'page_state', sourceNodeId: 'tbl-w' },
        ],
      },
    };
    renderPreview([srcTable('tbl-w', 'srcW'), form]);
    fireEvent.click(document.querySelector('.ant-switch')!);
    await waitFor(() =>
      expect(mockedInvoke.mock.calls.some((c) => c[0] === 'stat.total')).toBe(true),
    );
    fireEvent.click(screen.getByRole('button', { name: /确认执行/ }));
    await waitFor(() =>
      expect(mockedInvoke.mock.calls.some((c) => c[0] === 'ops.noop')).toBe(true),
    );
    const call = mockedInvoke.mock.calls.find((c) => c[0] === 'ops.noop');
    expect(call?.[1]).not.toHaveProperty('dropped');
    expect(call?.[1]).toMatchObject({ noSrc: undefined, noField: { data: { total: 42 } } });
  });

  it('chain 步骤缺 kind 与 target：default 分支目标缺失警告', async () => {
    const btn: PageNode = {
      id: 'btn-chain-empty',
      type: 'button',
      props: { title: '空链', onClick: { kind: 'showMessage', chain: [{}] } },
    };
    renderPreview([btn]);
    fireEvent.click(screen.getByRole('button', { name: /空\s*链/ }));
    await waitFor(() =>
      expect(screen.getByText('动作目标不存在（可能已删除）')).toBeInTheDocument(),
    );
  });
});

describe('布局与弹窗宽度形态', () => {
  it('顶层节点 span 指定：Col 按传入 span 布局', async () => {
    const table: PageNode = {
      id: 'tbl-span',
      type: 'fnTable',
      props: { functionId: 'player.list', title: '窄列', span: 6, autoRun: true, columns: ['uid'] },
    };
    renderPreview([table]);
    await waitFor(() => {
      expect(document.querySelectorAll('input[type="radio"]').length).toBeGreaterThan(0);
    });
    // antd Col span=6 → class ant-col-6
    expect(document.querySelector('.ant-col-6')).not.toBeNull();
  });

  it('span 非数字：回退整行布局（|| 24 兜底）', async () => {
    const text: PageNode = {
      id: 'txt-span',
      type: 'text',
      props: { content: '任意 span 文本', span: 'not-a-number' },
    };
    renderPreview([text]);
    expect(screen.getByText('任意 span 文本')).toBeInTheDocument();
    // Number('not-a-number') = NaN → || 24 → ant-col-24
    expect(document.querySelector('.ant-col-24')).not.toBeNull();
  });

  it('弹窗宽度 narrow/wide：映射 420/720', async () => {
    const mk = (id: string, width: string): PageNode => ({
      id,
      type: 'modal',
      props: { title: `${id}-弹窗`, width },
      children: [
        { id: `${id}-form`, type: 'fnForm', props: { functionId: 'mail.send', display: 'dialog' } },
      ],
    });
    const narrow = mk('m-narrow', 'narrow');
    const wide = mk('m-wide', 'wide');
    const btnN: PageNode = {
      id: 'btn-n',
      type: 'button',
      props: { title: '窄弹窗', onClick: { kind: 'openModal', target: 'm-narrow' } },
    };
    const btnW: PageNode = {
      id: 'btn-w',
      type: 'button',
      props: { title: '宽弹窗', onClick: { kind: 'openModal', target: 'm-wide' } },
    };
    renderPreview([btnN, btnW, narrow, wide]);
    fireEvent.click(screen.getByRole('button', { name: '窄弹窗' }));
    await waitFor(() => expect(screen.getByText('m-narrow-弹窗')).toBeInTheDocument());
    expect(document.querySelector('.ant-modal')!.getAttribute('style')).toContain('420px');
    fireEvent.click(document.querySelector('.ant-modal-close')!);
    fireEvent.click(screen.getByRole('button', { name: '宽弹窗' }));
    await waitFor(() => expect(screen.getByText('m-wide-弹窗')).toBeInTheDocument());
    expect(document.querySelector('.ant-modal')!.getAttribute('style')).toContain('720px');
  });
});
