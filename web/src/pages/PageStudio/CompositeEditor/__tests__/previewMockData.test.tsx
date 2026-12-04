/** Preview mock-data mode: when enabled, real functions are not called and fake data renders per outputSchema. */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import { jest } from '@jest/globals';
import PreviewRuntime from '../PreviewRuntime';
import { invokeFunction } from '@/services/api/functions';
import type { FunctionDescriptor } from '@/services/api/functions';
import type { PageNode } from '../model';

jest.mock('@/services/api/functions', () => ({
  invokeFunction: jest.fn(async () => {
    throw new Error('real invocation should not happen in mock mode');
  }),
  listDescriptors: jest.fn(async () => []),
}));

// The heavy DOM suite (full PreviewRuntime rendering) hits the default 5s per-test
// budget under coverage instrumentation load (isolated runs stay green); widen it the same way as Ops/Jobs and the other heavy suites
jest.setTimeout(20000);

const mockedInvoke = invokeFunction as unknown as jest.Mock;

const playerListDescriptor: FunctionDescriptor = {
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
      total: { type: 'integer' },
    },
  },
} as unknown as FunctionDescriptor;

function tree(): PageNode[] {
  return [
    {
      id: 'tbl1',
      type: 'fnTable',
      props: {
        functionId: 'player.list',
        title: '玩家列表',
        span: 24,
        autoRun: false,
        columns: ['uid'],
      },
    },
  ];
}

function renderPreview(nodes: PageNode[]) {
  return render(
    <App>
      <PreviewRuntime tree={nodes} fnById={new Map([['player.list', playerListDescriptor]])} />
    </App>,
  );
}

describe('PreviewRuntime 模拟数据模式', () => {
  it('默认即模拟模式：生成假数据且不调用真实函数', async () => {
    renderPreview(tree());
    expect(screen.getByText('数据来源')).toBeInTheDocument();

    // Default on (safe preview) -> click execute -> fake data renders (the radio choice column appears), no real call happened
    fireEvent.click(screen.getByRole('button', { name: /执\s*行/ }));
    await waitFor(() => {
      expect(document.querySelectorAll('input[type="radio"]').length).toBeGreaterThan(0);
    });
    expect(mockedInvoke).not.toHaveBeenCalled();
  });

  it('关闭模拟后回退真实调用', async () => {
    mockedInvoke.mockResolvedValue({ data: { items: [{ uid: 'real-1' }], total: 1 } });
    renderPreview(tree());

    // Mock defaults on -> turn it off first to exercise the real-call path
    fireEvent.click(screen.getByRole('switch')); // off
    fireEvent.click(screen.getByRole('button', { name: /执\s*行/ }));
    await waitFor(() => expect(screen.getByText('real-1')).toBeInTheDocument());
    expect(mockedInvoke).toHaveBeenCalledTimes(1);

    // On -> mock execution (fake data substituted, real-call count unchanged)
    fireEvent.click(screen.getByRole('switch')); // on
    fireEvent.click(screen.getByRole('button', { name: /执\s*行/ }));
    await waitFor(() => {
      expect(document.querySelectorAll('input[type="radio"]').length).toBeGreaterThan(0);
    });
    expect(mockedInvoke).toHaveBeenCalledTimes(1);

    // Off -> back to real calls
    fireEvent.click(screen.getByRole('switch')); // off
    fireEvent.click(screen.getByRole('button', { name: /执\s*行/ }));
    await waitFor(() => expect(mockedInvoke).toHaveBeenCalledTimes(2));
  });
});

describe('PreviewRuntime 模拟数据空态提示', () => {
  it('无 outputSchema：仍生成兜底假数据（不再提示空态）', async () => {
    mockedInvoke.mockClear();
    const bare = { id: 'player.list' } as unknown as FunctionDescriptor;
    render(
      <App>
        <PreviewRuntime tree={tree()} fnById={new Map([['player.list', bare]])} />
      </App>,
    );
    fireEvent.click(screen.getByRole('button', { name: /执\s*行/ }));
    // Fallback fake data: player.list matches the *.list pattern -> an items array is generated -> the table renders rows
    await waitFor(() => {
      expect(document.querySelectorAll('input[type="radio"]').length).toBeGreaterThan(0);
    });
    expect(mockedInvoke).not.toHaveBeenCalled();
  });
});

// BUG-033 regression: the built-in component template (server generator output)
// pins fnTable to columns: [], and the mock fake data was generated but the render
// consumer could not fetch it or fetched the wrong thing -- three prior lesions:
// (1) the column fallback took outputSchema top-level properties (list shapes yielded
// items/total, and a bare-rendered items column of object arrays crashed); (2) row extraction only recognized payload.items (an array field not named items was never found); (3) with the function unregistered, schemaProperties(undefined)=[] produced a zero-column empty table.
describe('PreviewRuntime 组件模板内置形态（BUG-033）', () => {
  // The fnTable shape of the server generator.go built-in template: columns:[] + autoRun:true
  function bareTableTree(): PageNode[] {
    return [
      {
        id: 'tbl1',
        type: 'fnTable',
        props: {
          functionId: 'player.list',
          title: '玩家列表',
          span: 24,
          autoRun: true,
          columns: [],
          rowActions: [],
        },
      },
    ];
  }

  const listSchemaDescriptor = {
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
        total: { type: 'integer' },
      },
    },
  } as unknown as FunctionDescriptor;

  it('内置模板 columns:[] + 列表形态 schema：autoRun 直接渲染假数据行，列为行字段', async () => {
    render(
      <App>
        <PreviewRuntime
          tree={bareTableTree()}
          fnById={new Map([['player.list', listSchemaDescriptor]])}
        />
      </App>,
    );
    // Mock row 0's uid = u-1001 (mockStringByField heuristic)
    await waitFor(() => {
      expect(screen.getByText('u-1001')).toBeInTheDocument();
    });
    // Column headers are the row fields uid/nickname, not the top-level items/total
    expect(screen.getByText('uid')).toBeInTheDocument();
    expect(screen.getByText('nickname')).toBeInTheDocument();
  });

  it('函数未注册：fallback 行数据可见（此前零列空表）', async () => {
    render(
      <App>
        <PreviewRuntime tree={bareTableTree()} fnById={new Map()} />
      </App>,
    );
    // generateFallbackMockData: player.list hits *.list -> items with 3 rows, id=mock-1001...
    await waitFor(() => {
      expect(screen.getByText('mock-1001')).toBeInTheDocument();
    });
  });

  it('数组字段名非 items（如 players）：行提取兜底首个对象数组字段', async () => {
    const playersDescriptor = {
      id: 'player.list',
      outputSchema: {
        type: 'object',
        properties: {
          players: {
            type: 'array',
            items: { type: 'object', properties: { uid: { type: 'string' } } },
          },
        },
      },
    } as unknown as FunctionDescriptor;
    render(
      <App>
        <PreviewRuntime
          tree={bareTableTree()}
          fnById={new Map([['player.list', playersDescriptor]])}
        />
      </App>,
    );
    await waitFor(() => {
      expect(screen.getByText('u-1001')).toBeInTheDocument();
    });
  });

  it('行内含对象字段：列取行字段并把对象值 JSON 序列化渲染（此前取顶层 items 列，整表空）', async () => {
    const nestedSchemaDescriptor = {
      id: 'player.list',
      outputSchema: {
        type: 'object',
        properties: {
          items: {
            type: 'array',
            items: {
              type: 'object',
              properties: {
                uid: { type: 'string' },
                // Nested object in a row: rowFieldsOf lists it as a column, the cell goes through JSON serialization
                meta: { type: 'object', properties: { zone: { type: 'string' } } },
              },
            },
          },
        },
      },
    } as unknown as FunctionDescriptor;
    render(
      <App>
        <PreviewRuntime
          tree={bareTableTree()}
          fnById={new Map([['player.list', nestedSchemaDescriptor]])}
        />
      </App>,
    );
    await waitFor(() => {
      expect(screen.getByText('u-1001')).toBeInTheDocument();
    });
    // meta column object value -> JSON string (zone included), no longer an invalid React child (one per row, 3 total)
    expect(screen.getAllByText(/"zone"/).length).toBe(3);
  });
});
