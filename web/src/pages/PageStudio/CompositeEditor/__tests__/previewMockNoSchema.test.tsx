/** The PreviewRuntime simulated mode "cannot synthesize data"
 *  warning contract (the round-7 coverage patrol, covering the
 *  L168-180 warn-once branch):
 *  - when generateMockResponse returns undefined, warn once per
 *    node; the result still writes the {data:{}} empty state and
 *    no real call is triggered;
 *  - repeated executions of the same node do not warn again (the
 *    mockWarnedRef dedup).
 *
 *  Reachability boundary (honestly registered): the current
 *  mockData.generateMockResponse always has a fallback for a
 *  non-empty functionId (L155-164), and runNode guarantees fid is
 *  non-empty -- this branch is unreachable in production, kept as
 *  a defense (the legacy descriptor shapes with a missing
 *  function contract or an unsupported top-level structure). This
 *  suite locks PreviewRuntime's own warn-once and empty-state
 *  write-back logic with a module-boundary mock, not a fabricated
 *  business path.
 *
 *  Residual registration (round-9):
 *  - the L170 title ?? fid fallback arm: covered by the "node
 *    without a title" case;
 *  - the L403 handleSelection results[id] ?? {} fallback arm is
 *    constructively unreachable -- onSelectionChange fires only
 *    from PreviewNode's Table row selection, and the row rendering
 *    takes results[id].data as its data source, so when a
 *    selection happens the results entry must already exist
 *    (runNode's success path writes results first); an empty table
 *    has no rows to select, so the ?? left side always hits --
 *    not forced. */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import PreviewRuntime from '../PreviewRuntime';
import { generateMockResponse } from '../mockData';
import { invokeFunction } from '@/services/api/functions';
import type { FunctionDescriptor } from '@/services/api/functions';
import type { PageNode } from '../model';

jest.mock('@/services/api/functions', () => ({
  invokeFunction: jest.fn(async () => {
    throw new Error('real invocation should not happen in mock mode');
  }),
  listDescriptors: jest.fn(async () => []),
}));

jest.mock('../mockData', () => ({
  generateMockResponse: jest.fn((): { data: unknown } | undefined => undefined),
}));

// the heavy-DOM suite (PreviewRuntime's full rendering) hits the default 5s per-case budget under coverage instrumentation load
// (isolated runs stay green); relaxed the same way as previewMockData
jest.setTimeout(20000);
const FIND = { timeout: 5000 } as const;

const mockedGenerate = generateMockResponse as unknown as jest.Mock;
const mockedInvoke = invokeFunction as unknown as jest.Mock;

// the missing-contract shape: the descriptor has only an id (no outputSchema) -- the real shape that historically triggered
// this branch; generateMockResponse is already mocked, so it exists here only as an fnById key
const noSchemaDescriptor = { id: 'player.list' } as FunctionDescriptor;

function tree(autoRun: boolean): PageNode[] {
  return [
    {
      id: 'tbl1',
      type: 'fnTable',
      props: {
        functionId: 'player.list',
        title: '玩家列表',
        span: 24,
        autoRun,
        columns: ['uid'],
      },
    },
  ];
}

function renderPreview(nodes: PageNode[]) {
  return render(
    <App>
      <PreviewRuntime tree={nodes} fnById={new Map([['player.list', noSchemaDescriptor]])} />
    </App>,
  );
}

beforeEach(() => {
  mockedGenerate.mockClear();
  mockedInvoke.mockClear();
});

describe('PreviewRuntime 模拟数据合成失败告警', () => {
  it('autoRun 触发合成失败 → 警告一次且带节点标题，结果写 {data:{}} 空态，不真实调用', async () => {
    renderPreview(tree(true));
    expect(
      await screen.findByText(
        /无可用 outputSchema（或顶层结构不支持），模拟数据为空/,
        undefined,
        FIND,
      ),
    ).toBeInTheDocument();
    expect(screen.getAllByText(/「玩家列表」无可用 outputSchema/)).toHaveLength(1);
    expect(mockedGenerate).toHaveBeenCalledWith(noSchemaDescriptor, 'player.list');
    expect(mockedInvoke).not.toHaveBeenCalled();
  });

  it('同节点重复执行仅警告一次（mockWarnedRef 去重），仍不触发真实调用', async () => {
    renderPreview(tree(false));
    fireEvent.click(await screen.findByRole('button', { name: /执\s*行/ }, FIND));
    await screen.findByText(/无可用 outputSchema/, undefined, FIND);
    fireEvent.click(screen.getByRole('button', { name: /执\s*行/ }));
    await waitFor(() => expect(mockedGenerate).toHaveBeenCalledTimes(2), FIND);
    // the second execution appends no more warnings -- still the first one
    expect(screen.getAllByText(/无可用 outputSchema/)).toHaveLength(1);
    expect(mockedInvoke).not.toHaveBeenCalled();
  });

  it('节点无 title → 警告文案兜底用 functionId（round-9：L170 ?? fid 臂）', async () => {
    const noTitle: PageNode[] = [
      {
        id: 'tbl2',
        type: 'fnTable',
        props: { functionId: 'player.list', span: 24, autoRun: true, columns: ['uid'] },
      },
    ];
    renderPreview(noTitle);
    expect(
      await screen.findByText(/「player\.list」无可用 outputSchema/, undefined, FIND),
    ).toBeInTheDocument();
    expect(mockedInvoke).not.toHaveBeenCalled();
  });
});
