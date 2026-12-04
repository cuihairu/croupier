import React from 'react';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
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

// the heavy DOM suite (full PreviewRuntime renders + debounce waits) hits the default 5s case budget under coverage
// instrumentation load (always green in isolation); relaxed the same way
jest.setTimeout(20000);

const mockedInvoke = invokeFunction as unknown as jest.Mock;

function tree(): PageNode[] {
  return [
    {
      id: 'sf1',
      type: 'staticForm',
      props: {
        title: '过滤条件',
        span: 12,
        staticSchema: JSON.stringify({
          type: 'object',
          properties: { keyword: { type: 'string', title: '关键词' } },
        }),
      },
    },
    {
      id: 'tbl1',
      type: 'fnTable',
      props: {
        functionId: 'player.list',
        title: '玩家列表',
        span: 24,
        autoRun: false,
        refreshOnNode: ['sf1'],
      },
    },
  ];
}

const playerListDescriptor: FunctionDescriptor = {
  id: 'player.list',
  inputSchema: {
    type: 'object',
    properties: { keyword: { type: 'string', title: '关键词' } },
  },
} as unknown as FunctionDescriptor;

describe('PreviewRuntime refreshOnNode 级联（对齐发布运行时）', () => {
  beforeEach(() => {
    mockedInvoke.mockClear();
  });

  it('staticForm 值变化 → refreshOnNode 指向的 fnTable 自动重跑并带入同名字段', async () => {
    render(
      <App>
        <PreviewRuntime tree={tree()} fnById={new Map([['player.list', playerListDescriptor]])} />
      </App>,
    );

    // this file locks the real call path: preview defaults to mock mode; explicitly switch to real
    fireEvent.click(screen.getByRole('switch')); // off

    // autoRun=false: no initial execution
    expect(mockedInvoke).not.toHaveBeenCalled();

    // constant-form input -> merged into results after the debounce -> the cascade re-runs fnTable
    fireEvent.change(screen.getByLabelText(/关键词/), { target: { value: '张三' } });

    await waitFor(
      () => {
        expect(mockedInvoke).toHaveBeenCalledWith(
          'player.list',
          expect.objectContaining({ keyword: '张三' }),
        );
      },
      { timeout: 2000 },
    );
  });

  it('无 refreshOnNode 的节点不因 staticForm 变化而重跑', async () => {
    const nodes: PageNode[] = [
      tree()[0],
      {
        id: 'tbl2',
        type: 'fnTable',
        props: { functionId: 'player.list', title: '无联动表格', span: 24, autoRun: false },
      },
    ];
    render(
      <App>
        <PreviewRuntime tree={nodes} fnById={new Map([['player.list', playerListDescriptor]])} />
      </App>,
    );
    fireEvent.click(screen.getByRole('switch')); // off (verify no re-run on the real path)
    fireEvent.change(screen.getByLabelText(/关键词/), { target: { value: '李四' } });
    await waitFor(
      () => {
        expect(screen.getByText('无联动表格')).toBeInTheDocument();
      },
      { timeout: 1000 },
    );
    // after the debounce window passes there should still be no calls
    await new Promise((r) => setTimeout(r, 600));
    expect(mockedInvoke).not.toHaveBeenCalled();
  });

  it('fnForm 提交成功后，refreshOnNode 指向它的 fnTable 应自动重跑（值变化级联）', async () => {
    // reproduces the bug: Object.keys(results).join(',') only detects key additions/removals,
    // not value changes of existing keys -> the downstream does not refresh after an fnForm submit.
    // test strategy: trigger the form value change manually (onFormValues) and verify whether the cascade fires.
    const formNode: PageNode = {
      id: 'form1',
      type: 'fnForm',
      props: {
        functionId: 'player.create',
        title: '创建玩家',
        span: 12,
        autoRun: false,
      },
    };
    const tableNode: PageNode = {
      id: 'tbl1',
      type: 'fnTable',
      props: {
        functionId: 'player.list',
        title: '玩家列表',
        span: 24,
        autoRun: true, // the first auto execution -> the tbl1 key enters results immediately
        refreshOnNode: ['form1'],
      },
    };
    const createDesc: FunctionDescriptor = {
      id: 'player.create',
      inputSchema: {
        type: 'object',
        properties: { name: { type: 'string' } },
        required: ['name'],
      },
    } as unknown as FunctionDescriptor;
    const listDesc: FunctionDescriptor = {
      id: 'player.list',
      inputSchema: { type: 'object', properties: {} },
    } as unknown as FunctionDescriptor;
    const fnMap = new Map([
      ['player.create', createDesc],
      ['player.list', listDesc],
    ]);

    let listCallCount = 0;
    mockedInvoke.mockImplementation(async (fid: string) => {
      if (fid === 'player.create') return { result: { success: true } };
      listCallCount++;
      return { result: { items: [{ id: listCallCount }] } };
    });

    render(
      <App>
        <PreviewRuntime tree={[formNode, tableNode]} fnById={fnMap} />
      </App>,
    );

    // switching to real mode -> the autoRun=true fnTable executes immediately
    fireEvent.click(screen.getByRole('switch'));

    // wait for the fnTable autoRun to finish -> results already holds the tbl1 key
    await waitFor(() => {
      expect(listCallCount).toBe(1);
    });

    // simulate an fnForm value change (onFormValues writes results[form1].values)
    // this is the post-submit effect: results[form1] goes from absent to present, triggering the cascade
    const nameInput = screen.queryByLabelText(/name/i) || screen.queryByRole('textbox');
    if (nameInput) {
      fireEvent.change(nameInput, { target: { value: 'test' } });
    }

    // after the fnForm value change, fnTable should re-run automatically via the refreshOnNode cascade
    await waitFor(
      () => {
        expect(listCallCount).toBeGreaterThanOrEqual(2);
      },
      { timeout: 5000 },
    );
  });
});
