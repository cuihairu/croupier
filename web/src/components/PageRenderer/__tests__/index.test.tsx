/** PageRenderer unified entry (the type router) coverage.
 *
 * Covered paths: the five page types dispatching to their sub-renderers
 * (including the error state when a type's config is missing), the
 * unknown-type fallback, executeWithPageState's output selector landing
 * in page_state and its injection into the next execution,
 * onPageStateMerge's merge/replace modes, and page_state resetting when
 * the pageKey switches. The sub-renderers are mocked as identity stubs
 * to focus on the routing orchestration. */
import React from 'react';
import { act, render, screen } from '@testing-library/react';
import PageRenderer from '../index';
import { CompositeRenderer } from '../CompositeRenderer';
import ResourcePageRenderer from '../ResourcePageRenderer';
import OperationPageRenderer from '../OperationPageRenderer';
import TaskPageRenderer from '../TaskPageRenderer';
import ReportPageRenderer from '../ReportPageRenderer';
import type {
  CompositePageSpec,
  CompositeSection,
  FormPresentationSpec,
  PageExecutionResult,
  PageFunctionBinding,
  PageSpec,
  TaskPageSpec,
} from '@/types/dashboard';

jest.mock('../CompositeRenderer', () => ({
  CompositeRenderer: jest.fn(() => <div data-testid="stub-composite" />),
}));
jest.mock('../ResourcePageRenderer', () => ({
  __esModule: true,
  default: jest.fn(() => <div data-testid="stub-resource" />),
}));
jest.mock('../OperationPageRenderer', () => ({
  __esModule: true,
  default: jest.fn(() => <div data-testid="stub-operation" />),
}));
jest.mock('../TaskPageRenderer', () => ({
  __esModule: true,
  default: jest.fn(() => <div data-testid="stub-task" />),
}));
jest.mock('../ReportPageRenderer', () => ({
  __esModule: true,
  default: jest.fn(() => <div data-testid="stub-report" />),
}));

const mockedComposite = CompositeRenderer as jest.MockedFunction<typeof CompositeRenderer>;
const mockedResource = ResourcePageRenderer as jest.MockedFunction<typeof ResourcePageRenderer>;
const mockedOperation = OperationPageRenderer as jest.MockedFunction<typeof OperationPageRenderer>;
const mockedTask = TaskPageRenderer as jest.MockedFunction<typeof TaskPageRenderer>;
const mockedReport = ReportPageRenderer as jest.MockedFunction<typeof ReportPageRenderer>;

const form: FormPresentationSpec = { fields: [] };
const taskSpec: TaskPageSpec = {
  form,
  taskView: {
    taskIdStateKey: 'taskId',
    statusBindingId: 'b-status',
    statusStatePath: '/status',
  },
};

const base = {
  pageKey: 'p1',
  title: { 'zh-CN': '页面标题' },
  category: { key: 'c', labels: { 'zh-CN': '分类' } },
  bindings: [],
};

const ok = (data?: unknown): PageExecutionResult => ({
  kind: 'invoke',
  requestId: 'r1',
  data,
});

// the props-capture helper: the props from the most recent render
const lastProps = (mock: { mock: { calls: unknown[][] } }) =>
  mock.mock.calls[mock.mock.calls.length - 1][0] as Record<string, unknown>;

beforeEach(() => {
  jest.clearAllMocks();
});

describe('类型路由分发', () => {
  it('composite：sections 透传子渲染器', () => {
    const sections: CompositeSection[] = [{ key: 's1', bindingId: 'b1', view: 'fields' }];
    const spec = {
      ...base,
      type: 'composite',
      composite: { sections },
    } as PageSpec;
    render(<PageRenderer pageSpec={spec} onExecute={jest.fn()} preview />);
    expect(screen.getByTestId('stub-composite')).toBeInTheDocument();
    expect(lastProps(mockedComposite)).toMatchObject({
      sections,
      preview: true,
    });
  });

  it('composite：缺配置与空 sections 都渲染配置错误', () => {
    const missing = { ...base, type: 'composite', composite: undefined } as unknown as PageSpec;
    const { rerender } = render(<PageRenderer pageSpec={missing} onExecute={jest.fn()} />);
    expect(screen.getByText('配置错误')).toBeInTheDocument();
    expect(screen.getByText('组合页面缺少 composite 配置')).toBeInTheDocument();

    const empty = {
      ...base,
      type: 'composite',
      composite: { sections: [] } satisfies CompositePageSpec,
    } as PageSpec;
    rerender(<PageRenderer pageSpec={empty} onExecute={jest.fn()} />);
    expect(screen.getByText('组合页面缺少 composite 配置')).toBeInTheDocument();
  });

  it('resource：spec/title 透传，缺配置渲染错误态', () => {
    render(
      <PageRenderer
        pageSpec={{ ...base, type: 'resource', resource: { listView: {} } } as PageSpec}
        onExecute={jest.fn()}
      />,
    );
    expect(screen.getByTestId('stub-resource')).toBeInTheDocument();
    expect(lastProps(mockedResource)).toMatchObject({ title: '页面标题' });

    render(
      <PageRenderer
        pageSpec={{ ...base, type: 'resource', resource: undefined } as unknown as PageSpec}
        onExecute={jest.fn()}
      />,
    );
    expect(screen.getByText('资源页面缺少 resource 配置')).toBeInTheDocument();
  });

  it('operation：onQueryApprovalStatus 透传，缺配置渲染错误态', () => {
    const onQueryApprovalStatus = jest.fn();
    render(
      <PageRenderer
        pageSpec={{ ...base, type: 'operation', operation: { form } } as PageSpec}
        onExecute={jest.fn()}
        onQueryApprovalStatus={onQueryApprovalStatus}
      />,
    );
    expect(screen.getByTestId('stub-operation')).toBeInTheDocument();
    expect(lastProps(mockedOperation)).toMatchObject({ onQueryApprovalStatus });

    render(
      <PageRenderer
        pageSpec={{ ...base, type: 'operation', operation: undefined } as unknown as PageSpec}
        onExecute={jest.fn()}
      />,
    );
    expect(screen.getByText('操作页面缺少 operation 配置')).toBeInTheDocument();
  });

  it('task：任务回调透传，缺配置渲染错误态', () => {
    const onQueryStatus = jest.fn();
    const onCancelTask = jest.fn();
    render(
      <PageRenderer
        pageSpec={{ ...base, type: 'task', task: taskSpec } as PageSpec}
        onExecute={jest.fn()}
        onQueryStatus={onQueryStatus}
        onCancelTask={onCancelTask}
      />,
    );
    expect(screen.getByTestId('stub-task')).toBeInTheDocument();
    expect(lastProps(mockedTask)).toMatchObject({ onQueryStatus, onCancelTask, spec: taskSpec });

    render(
      <PageRenderer
        pageSpec={{ ...base, type: 'task', task: undefined } as unknown as PageSpec}
        onExecute={jest.fn()}
      />,
    );
    expect(screen.getByText('任务页面缺少 task 配置')).toBeInTheDocument();
  });

  it('report：onExport 透传，缺配置渲染错误态', () => {
    const onExport = jest.fn();
    render(
      <PageRenderer
        pageSpec={
          {
            ...base,
            type: 'report',
            report: { queryForm: form, dataset: { dimensions: [], metrics: [] } },
          } as PageSpec
        }
        onExecute={jest.fn()}
        onExport={onExport}
      />,
    );
    expect(screen.getByTestId('stub-report')).toBeInTheDocument();
    expect(lastProps(mockedReport)).toMatchObject({ onExport });

    render(
      <PageRenderer
        pageSpec={{ ...base, type: 'report', report: undefined } as unknown as PageSpec}
        onExecute={jest.fn()}
      />,
    );
    expect(screen.getByText('报表页面缺少 report 配置')).toBeInTheDocument();
  });

  it('未知类型渲染兜底错误态', () => {
    render(
      <PageRenderer
        pageSpec={{ ...base, type: 'mystery' } as unknown as PageSpec}
        onExecute={jest.fn()}
      />,
    );
    expect(screen.getByText('未知页面类型')).toBeInTheDocument();
    expect(screen.getByText('不支持的页面类型: mystery')).toBeInTheDocument();
  });
});

describe('page_state 编排', () => {
  // the input projection exposes only fields referenced by a path (an empty path is skipped by projectBindingContext):
  // the input reads page_state.out./y; the output lands result.data./x into out
  const bindingWithIO: PageFunctionBinding = {
    id: 'b1',
    functionId: 'fn',
    usage: 'query',
    execution: { mode: 'sync' },
    selectors: {
      input: {
        assignments: [{ target: '/q', source: { kind: 'page_state', key: 'out', path: '/y' } }],
      },
      output: [{ stateKey: 'out', source: '/x', shape: 'object' }],
    },
  };

  // the input reads fields a/b of page_state.k (the two projections deep-merge into the same key, observed by the merge case)
  const bindingWithK: PageFunctionBinding = {
    id: 'b1',
    functionId: 'fn',
    usage: 'query',
    execution: { mode: 'sync' },
    selectors: {
      input: {
        assignments: [
          { target: '/qa', source: { kind: 'page_state', key: 'k', path: '/a' } },
          { target: '/qb', source: { kind: 'page_state', key: 'k', path: '/b' } },
          { target: '/qi', source: { kind: 'page_state', key: 'k', path: '/0' } },
        ],
      },
    },
  };

  const compositeSpec = (bindings: PageFunctionBinding[]) =>
    ({
      ...base,
      type: 'composite',
      bindings,
      composite: { sections: [{ key: 's1', bindingId: 'b1', view: 'fields' }] },
    }) as PageSpec;

  it('executeWithPageState：assignments 为 null 的 binding 投影为空上下文，不抛错', async () => {
    // the real production shape: a server nil slice serializes to "assignments":null (a no-param list function that
    // becomes a page on upload). The projection used to TypeError here; the browser could not even send the execution request,
    // and the page was left with a generic error Alert (a T11 E2E regression, measured)
    const nullAssignments = {
      id: 'b1',
      functionId: 'fn',
      usage: 'query',
      execution: { mode: 'sync' },
      selectors: { input: { assignments: null } },
    } as PageFunctionBinding;
    const onExecute = jest
      .fn<(b: string, c: unknown) => Promise<PageExecutionResult>>()
      .mockResolvedValue(ok());
    render(<PageRenderer pageSpec={compositeSpec([nullAssignments])} onExecute={onExecute} />);

    const props = lastProps(mockedComposite) as {
      onExecute: (b: string, c: unknown) => Promise<PageExecutionResult>;
    };
    await act(async () => props.onExecute('b1', { form: { page: 1 } }));
    expect(onExecute).toHaveBeenCalledWith('b1', {});
  });

  it('executeWithPageState：输出选择器落 page_state 并注入下一次执行上下文', async () => {
    const onExecute = jest
      .fn<(b: string, c: unknown) => Promise<PageExecutionResult>>()
      .mockResolvedValueOnce(ok({ x: { y: 1 } }));
    render(<PageRenderer pageSpec={compositeSpec([bindingWithIO])} onExecute={onExecute} />);

    const props = lastProps(mockedComposite) as {
      onExecute: (b: string, c: { form?: unknown }) => Promise<PageExecutionResult>;
    };
    // wrapped in act: let React flush the setState updater (which syncs pageStateRef inside)
    const first = await act(async () => props.onExecute('b1', { form: 1 }));
    expect(first.data).toEqual({ x: { y: 1 } });
    // first pass: page_state is empty -> after input projection there is nothing to inject (a form not referenced by the selector is filtered too)
    expect(onExecute).toHaveBeenNthCalledWith(1, 'b1', {});

    onExecute.mockResolvedValueOnce(ok());
    await act(async () => props.onExecute('b1', {}));
    // second pass: the out./y landed by the previous output has entered the execution context via the input projection
    expect(onExecute).toHaveBeenNthCalledWith(2, 'b1', { pageState: { out: { y: 1 } } });
  });

  it('onPageStateMerge：merge 模式浅合并既有对象，replace 模式整体覆盖', async () => {
    const onExecute = jest
      .fn<(b: string, c: unknown) => Promise<PageExecutionResult>>()
      .mockResolvedValue(ok());
    render(<PageRenderer pageSpec={compositeSpec([bindingWithK])} onExecute={onExecute} />);

    const props = lastProps(mockedComposite) as {
      onExecute: (b: string, c: { form?: unknown }) => Promise<PageExecutionResult>;
      onPageStateMerge: (
        key: string,
        values: Record<string, unknown>,
        mode: 'merge' | 'replace',
      ) => void;
    };

    act(() => {
      props.onPageStateMerge('k', { a: 1, b: 1 }, 'replace');
      props.onPageStateMerge('k', { b: 2 }, 'merge');
    });
    await act(async () => props.onExecute('b1', {}));
    expect(onExecute).toHaveBeenLastCalledWith('b1', {
      pageState: { k: { a: 1, b: 2 } } as never,
    });

    // merge with an array prev -> the object-merge condition fails, so the whole thing is overwritten (observed via the /0 projection)
    act(() => {
      props.onPageStateMerge('k', ['old'], 'replace');
      props.onPageStateMerge('k', [1, 2], 'merge');
    });
    await act(async () => props.onExecute('b1', {}));
    expect(onExecute).toHaveBeenLastCalledWith('b1', {
      pageState: { k: { 0: 1 } } as never,
    });
  });

  it('pageKey 变化时重置 page_state', async () => {
    const onExecute = jest
      .fn<(b: string, c: unknown) => Promise<PageExecutionResult>>()
      .mockResolvedValue(ok());
    const { rerender } = render(
      <PageRenderer pageSpec={compositeSpec([bindingWithK])} onExecute={onExecute} />,
    );

    const props = lastProps(mockedComposite) as {
      onExecute: (b: string, c: { form?: unknown }) => Promise<PageExecutionResult>;
      onPageStateMerge: (key: string, values: unknown, mode: 'merge' | 'replace') => void;
    };
    act(() => props.onPageStateMerge('k', { a: 1, b: 0 }, 'replace'));

    rerender(
      <PageRenderer pageSpec={compositeSpec([bindingWithK])} onExecute={onExecute} preview />,
    );
    // the same pageKey (p1) -> state kept; then switch the pageKey to verify the reset
    await act(async () =>
      (lastProps(mockedComposite) as { onExecute: (b: string) => Promise<unknown> }).onExecute(
        'b1',
      ),
    );
    expect(onExecute).toHaveBeenLastCalledWith('b1', {
      pageState: { k: { a: 1, b: 0 } } as never,
    });

    rerender(
      <PageRenderer
        pageSpec={{ ...compositeSpec([bindingWithK]), pageKey: 'p2' } as PageSpec}
        onExecute={onExecute}
      />,
    );
    await act(() =>
      (
        lastProps(mockedComposite) as {
          onExecute: (b: string, c: Record<string, never>) => Promise<unknown>;
        }
      ).onExecute('b1', {}),
    );
    expect(onExecute).toHaveBeenLastCalledWith('b1', {});
  });
});
