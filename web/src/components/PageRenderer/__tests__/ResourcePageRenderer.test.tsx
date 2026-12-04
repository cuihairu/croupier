/** ResourcePageRenderer coverage.
 * Coverage paths: column spec transform (boolean/date/enum/number/text, tag hit-miss, copy, visible hidden), list request (missing binding/preview/success/missing selector/no hit/non-array/exception/Alert close), create-edit (preview block/success reload/failure/row context), row actions (preview/form modal/confirm flow/requireConfirm/direct execute success-fail/form-execute failure), delete (preview/success/fail), toolbar and batch (preview/direct/confirm/selection context/selected count), detail drawer (no binding direct display/preview/success/missing selector/no hit/non-object/exception/field filter - horizontal), executor_unbound structured empty state (list Alert + unbind entry/detail drawer), preview interception (hot preview-switch while the dialog is open/submit preview/disabled button event dispatch under preview), binding hot-update missing-binding guard after dialog submit (the binding set changed after a proposal was applied), rowKey fallback, three title states, pagination toggle. */
import React from 'react';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import { history } from '@umijs/max';
import { ProTable } from '@ant-design/pro-components';
import * as SchemaFormModule from '@/components/SchemaFormRenderer';
import ResourcePageRenderer from '../ResourcePageRenderer';
import { formatDateTime } from '@/utils/format';

// The date-column assertion ('2026/01/01 10:00:00') depends on the local timezone: UTC runner green, UTC+8 local red.
// This suite tests column wiring (has value -> formatDateTime, null -> '-'); the formatting implementation has its own unit tests
// (mocks it to a fixed value to decouple the assertion from the runner timezone). Setting process.env.TZ at runtime is ineffective
// (the V8/ICU timezone is fixed at process start), the only reliable approach.
jest.mock('@/utils/format', () => ({
  ...jest.requireActual('@/utils/format'),
  formatDateTime: jest.fn(() => '2026/01/01 10:00:00'),
}));
void formatDateTime;
import type {
  ActionSpec,
  ColumnSpec,
  PageExecutionResult,
  PageFunctionBinding,
  ResourcePageSpec,
} from '@/types/dashboard';

// SchemaFormRenderer stub: forwardRef exposes validate/getValues/getSubmitValues
// (controlled by formMockState), the onValuesChange scenario feeds values via the render button
jest.mock('@/components/SchemaFormRenderer', () => {
  const formMockState = { validate: true, values: {} as Record<string, unknown> };
  const Stub = React.forwardRef<unknown, Record<string, unknown>>((props, ref) => {
    React.useImperativeHandle(ref, () => ({
      validate: () => formMockState.validate,
      getValues: () => formMockState.values,
      getSubmitValues: () => formMockState.values,
    }));
    return (
      <div>
        <div data-testid="schema-form-stub" />
        {typeof props.onValuesChange === 'function' ? (
          <button
            type="button"
            data-testid="form-change"
            onClick={() =>
              (props.onValuesChange as (v: unknown, all: Record<string, unknown>) => void)(
                {},
                { days: 3 },
              )
            }
          >
            change
          </button>
        ) : null}
      </div>
    );
  });
  Stub.displayName = 'SchemaFormRendererStub';
  return { __esModule: true, default: Stub, formMockState };
});

// ProTable stub: requests on mount, renders rows and column render, toolbar, row selection, alert counts,
// pagination total, actionRef.reload; ProDescriptions renders children directly
jest.mock('@ant-design/pro-components', () => {
  const ProTableStub = ({
    request,
    columns,
    rowKey,
    actionRef,
    toolBarRender,
    headerTitle,
    tableAlertRender,
    tableAlertOptionRender,
    rowSelection,
    pagination,
  }: {
    request?: (params: Record<string, unknown>) => Promise<{ data: unknown[]; total: number }>;
    columns?: Array<{
      key?: string;
      dataIndex?: string;
      render?: (dom: unknown, record: Record<string, unknown>) => React.ReactNode;
    }>;
    rowKey?: (record: Record<string, unknown>) => string;
    actionRef?: React.MutableRefObject<{ reload?: () => void } | null>;
    toolBarRender?: () => React.ReactNode[];
    headerTitle?: React.ReactNode;
    tableAlertRender?: (info: {
      selectedRowKeys: React.Key[];
      onCleanSelected: () => void;
    }) => React.ReactNode;
    tableAlertOptionRender?: () => React.ReactNode;
    rowSelection?: { onChange: (keys: React.Key[], rows: Record<string, unknown>[]) => void };
    pagination?:
      false | { showTotal?: (total: number) => React.ReactNode; defaultPageSize?: number };
  }) => {
    const [rows, setRows] = React.useState<Record<string, unknown>[]>([]);
    const [selected, setSelected] = React.useState<number[]>([]);
    const reload = React.useCallback(() => {
      void request?.({}).then((r) => setRows(r.data as Record<string, unknown>[]));
    }, [request]);
    React.useEffect(() => {
      void reload();
    }, [reload]);
    React.useEffect(() => {
      if (actionRef) actionRef.current = { reload };
    }, [actionRef, reload]);
    return (
      <div>
        <div data-testid="protable-title">{headerTitle}</div>
        <div>{toolBarRender?.()}</div>
        <button type="button" data-testid="protable-reload" onClick={reload}>
          reload
        </button>
        {rowSelection
          ? rows.map((_, index) => (
              <input
                key={String(index)}
                type="checkbox"
                data-testid={`row-check-${index}`}
                checked={selected.includes(index)}
                onChange={() => {
                  const next = selected.includes(index)
                    ? selected.filter((k) => k !== index)
                    : [...selected, index];
                  setSelected(next);
                  rowSelection.onChange(
                    next.map(String),
                    next.map((k) => rows[k]),
                  );
                }}
              />
            ))
          : null}
        {selected.length > 0 ? (
          <div data-testid="selection-bar">
            {tableAlertRender?.({
              selectedRowKeys: selected.map(String),
              onCleanSelected: () => setSelected([]),
            })}
            {tableAlertOptionRender?.()}
          </div>
        ) : null}
        <div data-testid="rows-loaded" data-count={String(rows.length)} />
        {pagination ? (
          <div data-testid="pagination-bar">{pagination.showTotal?.(rows.length)}</div>
        ) : null}
        <table>
          <tbody>
            {rows.map((row) => (
              <tr key={rowKey?.(row) ?? 'row'}>
                {columns?.map((column) => (
                  <td key={column.key ?? ''}>
                    {column.render
                      ? column.render(null, row)
                      : String(row[column.dataIndex ?? ''] ?? '')}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    );
  };
  const ProDescriptionsStub = ({ children }: { children?: React.ReactNode }) => (
    <div data-testid="prodescriptions">{children}</div>
  );
  (
    ProDescriptionsStub as unknown as {
      Item: React.FC<{ label?: React.ReactNode; children?: React.ReactNode }>;
    }
  ).Item = ({ label, children }) => (
    <div data-testid="prodescriptions-item">
      <span>{label}</span>
      <span>{children}</span>
    </div>
  );
  const ModalFormStub: React.FC<{
    open?: boolean;
    title?: React.ReactNode;
    children?: React.ReactNode;
    onOpenChange?: (open: boolean) => void;
    onFinish?: (values: Record<string, unknown>) => Promise<boolean>;
    submitter?: { submitButtonProps?: Record<string, unknown> };
  }> = ({ open, title, children, onOpenChange, onFinish, submitter }) => {
    if (!open) return null;
    return (
      <div data-testid="modal-form">
        {title}
        {children}
        <button type="button" onClick={() => onOpenChange?.(false)}>
          Cancel
        </button>
        <button
          type="button"
          onClick={() => void onFinish?.({})}
          {...(submitter?.submitButtonProps as Record<string, unknown>)}
        >
          OK
        </button>
      </div>
    );
  };
  const DrawerFormStub: React.FC<{
    open?: boolean;
    title?: React.ReactNode;
    children?: React.ReactNode;
    onOpenChange?: (open: boolean) => void;
    onFinish?: (values: Record<string, unknown>) => Promise<boolean>;
    submitter?: { submitButtonProps?: Record<string, unknown> };
  }> = ({ open, title, children, onOpenChange, onFinish, submitter }) => {
    if (!open) return null;
    return (
      <div data-testid="drawer-form">
        {title}
        {children}
        <button type="button" onClick={() => onOpenChange?.(false)}>
          Cancel
        </button>
        <button
          type="button"
          onClick={() => void onFinish?.({})}
          {...(submitter?.submitButtonProps as Record<string, unknown>)}
        >
          OK
        </button>
      </div>
    );
  };
  return {
    ProTable: jest.fn(ProTableStub),
    ProDescriptions: ProDescriptionsStub,
    ModalForm: ModalFormStub,
    DrawerForm: DrawerFormStub,
  };
});

const { formMockState } = SchemaFormModule as unknown as {
  formMockState: { validate: boolean; values: Record<string, unknown> };
};

// @umijs/max is globally mocked by setupTests (history.push becomes jest.fn)
const historyPush = history.push as unknown as jest.Mock;

type ExecuteMock = jest.Mock<Promise<PageExecutionResult>, [string, unknown]>;

const ok = (data?: unknown): PageExecutionResult => ({ kind: 'invoke', requestId: 'r1', data });

const binding = (id: string, usage: PageFunctionBinding['usage'], output?: unknown) => {
  const item: PageFunctionBinding = {
    id,
    functionId: `fn-${id}`,
    usage,
    execution: { mode: 'sync' },
  };
  if (output) item.selectors = { input: { assignments: [] }, output: output as never };
  return item;
};

// List binding: items array + total
const listBinding = binding('b-list', 'query', [
  { stateKey: 'items', source: '/data', shape: 'collection' },
  { stateKey: 'total', source: '/total', shape: 'scalar' },
]);
const detailBinding = binding('b-detail', 'detail', [
  { stateKey: 'detail', source: '/detail', shape: 'object' },
]);

const rows = [
  {
    id: 'p1',
    name: 'Alice',
    level: 60,
    vip: true,
    state: 'active',
    createdAt: '2026-01-01T10:00:00Z',
  },
  { id: 'p2', name: 'Bob', level: 1, vip: false, state: 'ghost', createdAt: null },
];

const columns: ColumnSpec[] = [
  { key: 'id', title: { 'zh-CN': 'ID' }, dataType: 'string', render: 'copy' },
  { key: 'name', title: { 'zh-CN': '名称' }, dataType: 'string' },
  { key: 'level', title: { 'zh-CN': '等级' }, dataType: 'number' },
  { key: 'vip', title: { 'zh-CN': 'VIP' }, dataType: 'boolean' },
  {
    key: 'state',
    title: { 'zh-CN': '状态' },
    dataType: 'enum',
    render: 'tag',
    enum: [
      { value: 'active', label: { 'zh-CN': '活跃' }, color: 'green' },
      { value: 'banned', label: { 'zh-CN': '封禁' }, color: 'red' },
      { value: 'pending', label: { 'zh-CN': '待定' } },
    ],
  },
  { key: 'createdAt', title: { 'zh-CN': '创建时间' }, dataType: 'date' },
  { key: 'secret', title: { 'zh-CN': '隐藏列' }, dataType: 'string', visible: false },
];

const banAction: ActionSpec = {
  key: 'ban',
  title: { 'zh-CN': '封禁' },
  type: 'danger',
  bindingId: 'b-ban',
};

const spec = (overrides: Partial<ResourcePageSpec> = {}): ResourcePageSpec => ({
  listView: {
    columns,
    rowActions: [banAction],
    pagination: { enabled: true },
    ...overrides.listView,
  } as ResourcePageSpec['listView'],
  ...overrides,
});

interface RenderOptions {
  spec?: ResourcePageSpec;
  bindings?: PageFunctionBinding[];
  preview?: boolean;
  title?: string;
  /** Implementation injected before render (ProTable requests on mount; the mock must take effect before render) */
  executeImpl?: (bindingId: string) => Promise<PageExecutionResult>;
}

function renderResource(options: RenderOptions = {}) {
  const onExecute = jest.fn() as ExecuteMock;
  if (options.executeImpl) onExecute.mockImplementation(options.executeImpl);
  const utils = render(
    <App>
      <ResourcePageRenderer
        spec={options.spec ?? spec()}
        bindings={options.bindings ?? [listBinding]}
        onExecute={onExecute as never}
        preview={options.preview}
        title={options.title}
      />
    </App>,
  );
  return { onExecute, ...utils };
}

// Default execute implementation: two list rows, remote detail data, other empty results
const defaultImpl = async (bindingId: string): Promise<PageExecutionResult> => {
  if (bindingId === 'b-list') return ok({ data: rows, total: 2 });
  if (bindingId === 'b-detail') return ok({ detail: { id: 'p1', name: 'Alice-remote' } });
  return ok({});
};

// Standard list-ready chain (overridable data / full implementation)
const loadList = async (options: RenderOptions = {}, data?: unknown) => {
  const impl =
    options.executeImpl ??
    (async (bindingId: string) =>
      bindingId === 'b-list'
        ? ok(data ?? { data: rows, total: 2 })
        : bindingId === 'b-detail'
          ? ok({ detail: { id: 'p1', name: 'Alice-remote' } })
          : ok({}));
  const rendered = renderResource({ ...options, executeImpl: impl });
  if (data === undefined) {
    await waitFor(() => expect(screen.getByText('Alice')).toBeInTheDocument());
  } else {
    await waitFor(() => expect(screen.getByTestId('rows-loaded')).toBeInTheDocument());
  }
  return rendered;
};

const clickRowAction = async (name: RegExp) => {
  await waitFor(() => expect(screen.getAllByRole('button', { name }).length).toBeGreaterThan(0));
  fireEvent.click(screen.getAllByRole('button', { name })[0]);
};

describe('列规格转换', () => {
  it('boolean/date/enum·tag/copy/number 各形态渲染', async () => {
    await loadList();
    // boolean: true -> Tag yes / false -> Tag no
    expect(screen.getByText('是')).toBeInTheDocument();
    expect(screen.getByText('否')).toBeInTheDocument();
    // date: has value -> formatDateTime, null -> '-'; GUX-010 unified empty value: no semantic hit's
    // empty cell is also normalized to '-' (the stub doesn't know hideInTable; both rows of the secret column contribute one each)
    expect(screen.getByText('2026/01/01 10:00:00')).toBeInTheDocument();
    expect(screen.getAllByText('-')).toHaveLength(3);
    // enum + render=tag: hit -> Tag active; miss -> GUX-005 explicit unknown marking (keeps the original value)
    expect(screen.getByText('活跃')).toBeInTheDocument();
    expect(screen.getByText('未知（ghost）')).toBeInTheDocument();
    // copy：Text copyable
    expect(screen.getByText('p1')).toBeInTheDocument();
    expect(document.querySelector('.ant-typography-copy')).toBeInTheDocument();
  });

  it('valueEnum 三色映射与 visible 列隐藏', async () => {
    await loadList();
    const call = (ProTable as unknown as jest.Mock).mock.calls[
      (ProTable as unknown as jest.Mock).mock.calls.length - 1
    ][0] as {
      columns: Array<{
        key?: string;
        valueType?: string;
        hideInTable?: boolean;
        valueEnum?: Record<string, { status?: string }>;
      }>;
    };
    const byKey = Object.fromEntries(call.columns.map((c) => [c.key, c]));
    expect(byKey.level.valueType).toBe('digit');
    expect(byKey.name.valueType).toBe('text');
    expect(byKey.secret.hideInTable).toBe(true);
    expect(byKey.state.valueEnum).toMatchObject({
      active: { status: 'Success' },
      banned: { status: 'Error' },
      pending: { status: 'Default' },
    });
  });
});

describe('D5 资源页列 unit/tz 接线', () => {
  it('number 列 unit：单元格值追加单位后缀', async () => {
    await loadList(
      {
        spec: spec({
          listView: {
            columns: [
              { key: 'name', title: { 'zh-CN': '名称' }, dataType: 'string' },
              {
                key: 'level',
                title: { 'zh-CN': '等级' },
                dataType: 'number',
                unit: { 'zh-CN': '金币' },
              },
            ],
          },
        }),
      },
      { data: [{ name: 'Alice', level: 100 }], total: 1 },
    );
    expect(screen.getByText('100 金币')).toBeInTheDocument();
  });

  it('datetime 列：formatDateTime 收到 withTz=true', async () => {
    (formatDateTime as jest.Mock).mockClear();
    await loadList(
      {
        spec: spec({
          listView: {
            columns: [
              { key: 'name', title: { 'zh-CN': '名称' }, dataType: 'string' },
              { key: 'createdAt', title: { 'zh-CN': '创建时间' }, dataType: 'datetime' },
            ],
          },
        }),
      },
      { data: [{ name: 'Alice', createdAt: '2026-01-01T10:00:00Z' }], total: 1 },
    );
    const calls = (formatDateTime as jest.Mock).mock.calls as Array<[string, boolean]>;
    expect(calls.some((args) => args[0] === '2026-01-01T10:00:00Z' && args[1] === true)).toBe(true);
  });

  it('D5 模板默认呈现：查询条件默认折叠高级（search.defaultCollapsed=true）', async () => {
    await loadList();
    const call = (ProTable as unknown as jest.Mock).mock.calls[
      (ProTable as unknown as jest.Mock).mock.calls.length - 1
    ][0] as { search?: { defaultCollapsed?: boolean } };
    expect(call.search?.defaultCollapsed).toBe(true);
  });
});

describe('列表请求', () => {
  it('缺少列表绑定：Alert 报错', async () => {
    renderResource({ bindings: [] });
    await waitFor(() => expect(screen.getByText('资源页面缺少列表查询绑定')).toBeInTheDocument());
    expect(document.querySelector('.ant-alert-error')).toBeInTheDocument();
  });

  it('预览模式：返回空数据且不报错', async () => {
    renderResource({ preview: true });
    await waitFor(() => expect(screen.getByTestId('protable-title')).toBeInTheDocument());
    expect(screen.queryByText('资源页面缺少列表查询绑定')).not.toBeInTheDocument();
    expect(document.querySelectorAll('tr')).toHaveLength(0);
  });

  it('成功：行渲染 + 分页 total', async () => {
    await loadList();
    expect(screen.getByText('Alice')).toBeInTheDocument();
    expect(screen.getByText('Bob')).toBeInTheDocument();
    expect(screen.getByText('共 2 条')).toBeInTheDocument();
  });

  it('绑定缺 items selector：Alert 报错', async () => {
    const noSelector = binding('b-list', 'query', [
      { stateKey: 'other', source: '/data', shape: 'collection' },
    ]);
    await loadList({ bindings: [noSelector] }, { data: rows, total: 2 });
    await waitFor(() =>
      expect(screen.getByText(/列表绑定缺少 pageState.items 输出 selector/)).toBeInTheDocument(),
    );
  });

  it('结果未命中 items selector：Alert 报错', async () => {
    await loadList({}, { other: 1 });
    await waitFor(() =>
      expect(screen.getByText(/列表结果未命中 items selector/)).toBeInTheDocument(),
    );
  });

  it('items 非数组：Alert 报错', async () => {
    // source hit an object (non-array)
    await loadList({}, { data: { nested: true }, total: 1 });
    await waitFor(() =>
      expect(screen.getByText(/列表 items selector 的结果不是数组/)).toBeInTheDocument(),
    );
  });

  it('无参数 list binding（assignments 为 null）不抛错，照常发出执行', async () => {
    // Real online shape: the server nil slice serializes to "assignments":null (an upload-then-page no-params list function).
    // The projection layer must treat it as an empty set - otherwise the browser side throws a TypeError directly,
    // the execute request never even goes out, the list only shows the generic error Alert (T11 E2E measured regression)
    const nullInput = {
      ...listBinding,
      selectors: {
        input: { assignments: null },
        output: listBinding.selectors?.output,
      },
    } as PageFunctionBinding;
    const rendered = await loadList({ bindings: [nullInput] });
    expect(rendered.onExecute).toHaveBeenCalledWith('b-list', { form: {} });
    expect(screen.queryByText(/获取资源列表失败/)).not.toBeInTheDocument();
  });

  it('请求异常：Alert + toast', async () => {
    renderResource({
      executeImpl: async () => {
        throw new Error('net');
      },
    });
    await waitFor(() => expect(screen.getByText(/获取资源列表失败/)).toBeInTheDocument());
    expect(screen.getByText('获取数据失败')).toBeInTheDocument();
  });

  it('Alert 可关闭', async () => {
    renderResource({
      executeImpl: async () => {
        throw new Error('net');
      },
    });
    await waitFor(() => expect(screen.getByText(/获取资源列表失败/)).toBeInTheDocument());
    fireEvent.click(document.querySelector('.ant-alert-close-icon') as HTMLElement);
    await waitFor(() => expect(screen.queryByText(/获取资源列表失败/)).not.toBeInTheDocument());
  });
});

describe('创建', () => {
  const createSpec = spec({ createForm: { jsonSchema: { type: 'object' } } });
  const withCreate = [listBinding, binding('create', 'action')];

  const openCreateModal = async (options: RenderOptions = {}) => {
    const rendered = renderResource({
      spec: createSpec,
      bindings: withCreate,
      executeImpl: defaultImpl,
      ...options,
    });
    await waitFor(() => expect(screen.getByText('Alice')).toBeInTheDocument());
    // The new button is disabled -> React does not dispatch onClick, only non-preview scenarios can click
    fireEvent.click(screen.getByRole('button', { name: /新\s*建/ }));
    await waitFor(() => expect(screen.getByTestId('schema-form-stub')).toBeInTheDocument());
    return rendered;
  };

  it('成功：toast + 关闭 + reload', async () => {
    formMockState.validate = true;
    formMockState.values = { name: 'New' };
    const { onExecute } = await openCreateModal();
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() => expect(screen.getByText('创建成功')).toBeInTheDocument());
    expect(screen.getByText('资源操作已完成')).toBeInTheDocument();
    expect(onExecute).toHaveBeenCalledWith('create', { form: { name: 'New' } });
    await waitFor(() =>
      expect(onExecute.mock.calls.filter(([id]) => id === 'b-list')).toHaveLength(2),
    );
  });

  it('失败：toast「创建失败」', async () => {
    formMockState.validate = true;
    formMockState.values = {};
    await openCreateModal({
      executeImpl: async (id: string) => {
        if (id === 'create') throw new Error('dup');
        return defaultImpl(id);
      },
    });
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() => expect(screen.getByText('创建失败')).toBeInTheDocument());
    expect(screen.getByText('资源操作未完成')).toBeInTheDocument();
  });

  // GUX-017 acceptance finding: a business error passed through with a 200 (the unified error contract's data.error) must
  // render as a failure, not render the success panel, and show no receipt
  it('业务错误 data.error：失败面板 + 无回执', async () => {
    formMockState.validate = true;
    formMockState.values = { name: 'New' };
    await openCreateModal({
      executeImpl: async (id: string) => {
        if (id === 'create') return ok({ error: 'no_failed_targets' });
        return defaultImpl(id);
      },
    });
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() => expect(screen.getByText('资源操作未完成')).toBeInTheDocument());
    expect(screen.queryByTestId('resource-mutation-receipt')).not.toBeInTheDocument();
    expect(screen.getByText('no_failed_targets')).toBeInTheDocument();
  });

  // GUX-013 execute receipt: whitelist extraction of the real returned identifier - unknown keys and boolean values (success/ok)
  // do not enter the receipt; only string / finite-number whitelist hits are shown
  it('成功回执按白名单提取字段', async () => {
    formMockState.validate = true;
    formMockState.values = { name: 'New' };
    await openCreateModal({
      executeImpl: async (id: string) => {
        if (id === 'create')
          return ok({
            id: 'new-1',
            taskId: 'task-9',
            approvalId: 'ap-9',
            sentCount: 12,
            success: true,
            unknownKey: 'x',
          });
        return defaultImpl(id);
      },
    });
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() => expect(screen.getByText('创建成功')).toBeInTheDocument());
    const receipt = screen.getByTestId('resource-mutation-receipt');
    expect(receipt).toHaveTextContent('任务 ID');
    expect(receipt).toHaveTextContent('task-9');
    expect(receipt).toHaveTextContent('审批单号');
    expect(receipt).toHaveTextContent('ap-9');
    expect(receipt).toHaveTextContent('已送达');
    expect(receipt).toHaveTextContent('12');
    expect(receipt).toHaveTextContent('new-1');
    expect(receipt).not.toHaveTextContent('unknownKey');
  });

  // Note: handleCreate's preview interception is unreachable in the UI - the new button has disabled={preview},
  // React does not dispatch onClick on a disabled button, so the Modal cannot open under preview.
});

describe('编辑', () => {
  const editSpec = spec({
    createForm: { jsonSchema: { type: 'object' } },
    updateForm: { jsonSchema: { type: 'object' } },
    listView: {
      columns,
      rowActions: [{ key: 'edit', title: { 'zh-CN': '编辑' }, bindingId: 'update' }],
    },
  });
  const withEdit = [listBinding, binding('update', 'action')];

  const openEditModal = async (options: RenderOptions = {}) => {
    const rendered = renderResource({
      spec: editSpec,
      bindings: withEdit,
      executeImpl: async (id: string) => (id === 'b-list' ? ok({ data: rows, total: 2 }) : ok({})),
      ...options,
    });
    await waitFor(() =>
      expect(screen.getAllByRole('button', { name: /编\s*辑/ }).length).toBeGreaterThan(0),
    );
    fireEvent.click(screen.getAllByRole('button', { name: /编\s*辑/ })[0]);
    await waitFor(() => expect(screen.getByTestId('schema-form-stub')).toBeInTheDocument());
    return rendered;
  };

  it('成功：form + row 上下文 + reload', async () => {
    formMockState.validate = true;
    formMockState.values = { name: 'Renamed' };
    const { onExecute } = await openEditModal();
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() => expect(screen.getByText('更新成功')).toBeInTheDocument());
    expect(onExecute).toHaveBeenCalledWith('update', {
      form: { name: 'Renamed' },
      row: rows[0],
    });
    await waitFor(() =>
      expect(onExecute.mock.calls.filter(([id]) => id === 'b-list')).toHaveLength(2),
    );
  });

  it('失败：toast「更新失败」', async () => {
    formMockState.validate = true;
    formMockState.values = {};
    await openEditModal({
      executeImpl: async (id: string) => {
        if (id === 'update') throw new Error('x');
        return id === 'b-list' ? ok({ data: rows, total: 2 }) : ok({});
      },
    });
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() => expect(screen.getByText('更新失败')).toBeInTheDocument());
  });

  // Note: handleEdit's preview interception is unreachable in the UI - the edit button is inline in the row,
  // under preview mode the list is always empty (handleRequest intercepts first), so the button cannot appear.
});

describe('行操作', () => {
  // Note: handleRowAction / submitActionForm's preview interception is unreachable in the UI -
  // the row-action buttons are inline in the row; under preview mode the list is always empty.

  it('直接执行成功：toast + reload', async () => {
    const { onExecute } = await loadList({
      bindings: [listBinding, binding('b-ban', 'action')],
    });
    onExecute.mockResolvedValueOnce(ok({}));
    await clickRowAction(/封\s*禁/);
    await waitFor(() => expect(screen.getByText('操作成功')).toBeInTheDocument());
    expect(onExecute).toHaveBeenCalledWith('b-ban', { row: rows[0] });
    await waitFor(() =>
      expect(onExecute.mock.calls.filter(([id]) => id === 'b-list')).toHaveLength(2),
    );
  });

  it('直接执行失败：toast「操作失败」', async () => {
    const { onExecute } = await loadList({
      bindings: [listBinding, binding('b-ban', 'action')],
    });
    onExecute.mockRejectedValueOnce(new Error('nope'));
    await clickRowAction(/封\s*禁/);
    await waitFor(() => expect(screen.getByText('操作失败')).toBeInTheDocument());
  });

  it('confirm=true：弹确认框后执行', async () => {
    const confirmAction: ActionSpec = {
      ...banAction,
      confirm: true,
      confirmTitle: { 'zh-CN': '封禁确认' },
      confirmDescription: { 'zh-CN': '封禁后玩家无法登录' },
    };
    const { onExecute } = await loadList({
      spec: spec({ listView: { columns, rowActions: [confirmAction] } }),
      bindings: [listBinding, binding('b-ban', 'action')],
    });
    onExecute.mockResolvedValueOnce(ok({}));
    await clickRowAction(/封\s*禁/);
    await waitFor(() => expect(screen.getAllByText('封禁确认').length).toBeGreaterThan(0));
    expect(screen.getAllByText('封禁后玩家无法登录').length).toBeGreaterThan(0);
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() => expect(onExecute).toHaveBeenCalledWith('b-ban', { row: rows[0] }));
    expect(screen.getByText('操作成功')).toBeInTheDocument();
  });

  it('binding.execution.requireConfirm 同样走确认框，onOk 异常 toast', async () => {
    const requireConfirmBinding = {
      ...binding('b-ban', 'action'),
      execution: { mode: 'sync' as const, requireConfirm: true },
    };
    const { onExecute } = await loadList({ bindings: [listBinding, requireConfirmBinding] });
    onExecute.mockRejectedValueOnce(new Error('deny'));
    await clickRowAction(/封\s*禁/);
    await waitFor(() => expect(screen.getAllByText('确认操作').length).toBeGreaterThan(0));
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() => expect(screen.getByText('操作失败')).toBeInTheDocument());
  });

  it('带表单的行操作：弹窗收集附加字段 + row 注入', async () => {
    const formAction: ActionSpec = {
      ...banAction,
      form: { jsonSchema: { type: 'object' } },
    };
    const { onExecute } = await loadList({
      spec: spec({ listView: { columns, rowActions: [formAction] } }),
      bindings: [listBinding, binding('b-ban', 'action')],
    });
    onExecute.mockResolvedValueOnce(ok({}));
    await clickRowAction(/封\s*禁/);
    // D1: the row-action form uses a DrawerForm shell + the same RJSF SchemaForm to collect dynamic parameters
    await waitFor(() => expect(screen.getByTestId('drawer-form')).toBeInTheDocument());
    // ActionFormModal title comes from action.title (the in-row button text is the same word, appears in many places)
    expect(screen.getAllByText('封禁').length).toBeGreaterThan(1);
    formMockState.values = { days: 3 };
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() =>
      expect(onExecute).toHaveBeenCalledWith('b-ban', { form: { days: 3 }, row: rows[0] }),
    );
    expect(screen.getByText('操作成功')).toBeInTheDocument();
  });

  it('带表单行操作：validate 失败不提交', async () => {
    formMockState.validate = false;
    const formAction: ActionSpec = {
      ...banAction,
      form: { jsonSchema: { type: 'object' } },
    };
    const { onExecute } = await loadList({
      spec: spec({ listView: { columns, rowActions: [formAction] } }),
      bindings: [listBinding, binding('b-ban', 'action')],
    });
    await clickRowAction(/封\s*禁/);
    await waitFor(() => expect(screen.getByTestId('drawer-form')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    expect(onExecute).toHaveBeenCalledTimes(1); // List only
    formMockState.validate = true;
  });
});

describe('删除', () => {
  const deleteSpec = spec({
    deleteAction: {
      title: { 'zh-CN': '删除玩家' },
      description: { 'zh-CN': '删除后不可恢复' },
      confirmText: { 'zh-CN': '确认删除' },
      cancelText: { 'zh-CN': '再想想' },
      bindingId: 'b-del',
    },
  });
  const withDelete = [listBinding, binding('b-del', 'action')];

  it('成功：row 上下文 + reload', async () => {
    const { onExecute } = await loadList({ spec: deleteSpec, bindings: withDelete });
    onExecute.mockResolvedValueOnce(ok({}));
    await waitFor(() =>
      expect(screen.getAllByRole('button', { name: /删\s*除/ }).length).toBeGreaterThan(0),
    );
    fireEvent.click(screen.getAllByRole('button', { name: /删\s*除/ })[0]);
    // Popconfirm copy
    await waitFor(() => expect(screen.getByText('删除玩家')).toBeInTheDocument());
    expect(screen.getByText('删除后不可恢复')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /确认删除/ }));
    await waitFor(() => expect(screen.getByText('删除成功')).toBeInTheDocument());
    expect(onExecute).toHaveBeenCalledWith('b-del', { row: rows[0] });
    await waitFor(() =>
      expect(onExecute.mock.calls.filter(([id]) => id === 'b-list')).toHaveLength(2),
    );
  });

  it('失败：toast「删除失败」', async () => {
    const { onExecute } = await loadList({ spec: deleteSpec, bindings: withDelete });
    onExecute.mockRejectedValueOnce(new Error('fk'));
    await waitFor(() =>
      expect(screen.getAllByRole('button', { name: /删\s*除/ }).length).toBeGreaterThan(0),
    );
    fireEvent.click(screen.getAllByRole('button', { name: /删\s*除/ })[0]);
    await waitFor(() => expect(screen.getByText('删除玩家')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: /确认删除/ }));
    await waitFor(() => expect(screen.getByText('删除失败')).toBeInTheDocument());
  });

  // Note: handleDelete's preview interception is unreachable in the UI - the delete button is inline in the row,
  // under preview mode the list is always empty.
});

describe('工具栏与批量', () => {
  const toolbarAction: ActionSpec = {
    key: 'sync',
    title: { 'zh-CN': '同步' },
    type: 'primary',
    bindingId: 'b-sync',
  };
  const batchAction: ActionSpec = {
    key: 'batch-del',
    title: { 'zh-CN': '批量删除' },
    type: 'danger',
    bindingId: 'b-batch',
  };
  const listSpec = spec({
    listView: {
      columns,
      toolbarActions: [toolbarAction],
      batchActions: [batchAction],
      pagination: { enabled: true },
    },
  });
  const bindings = () => [listBinding, binding('b-sync', 'action'), binding('b-batch', 'action')];

  it('工具栏直接执行成功；selection 上下文批量执行', async () => {
    const { onExecute } = await loadList({ spec: listSpec, bindings: bindings() });
    onExecute.mockResolvedValueOnce(ok({}));

    await waitFor(() =>
      expect(screen.getAllByRole('button', { name: /同\s*步/ }).length).toBeGreaterThan(0),
    );
    fireEvent.click(screen.getAllByRole('button', { name: /同\s*步/ })[0]);
    await waitFor(() => expect(onExecute).toHaveBeenCalledWith('b-sync', {}));
    expect(screen.getByText('操作成功')).toBeInTheDocument();

    // Check two rows -> the batch button carries selection
    fireEvent.click(screen.getByTestId('row-check-0'));
    fireEvent.click(screen.getByTestId('row-check-1'));
    await waitFor(() => expect(screen.getByText('已选择 2 项')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: /批量删除/ }));
    await waitFor(() => expect(onExecute).toHaveBeenCalledWith('b-batch', { selection: rows }));
  });

  it('工具栏 confirm 流 + onOk 失败', async () => {
    const confirmToolbar: ActionSpec = { ...toolbarAction, confirm: true };
    const { onExecute } = await loadList({
      spec: spec({ listView: { columns, toolbarActions: [confirmToolbar] } }),
      bindings: bindings(),
    });
    onExecute.mockRejectedValueOnce(new Error('bad'));
    await waitFor(() =>
      expect(screen.getAllByRole('button', { name: /同\s*步/ }).length).toBeGreaterThan(0),
    );
    fireEvent.click(screen.getAllByRole('button', { name: /同\s*步/ })[0]);
    await waitFor(() => expect(screen.getAllByText('确认操作').length).toBeGreaterThan(0));
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() => expect(screen.getByText('操作失败')).toBeInTheDocument());
  });

  // Note: executeListAction's preview interception is unreachable in the UI - the toolbar/batch buttons are
  // disabled={preview}; React does not dispatch onClick on a disabled button.

  it('批量 confirm 流', async () => {
    const confirmBatch: ActionSpec = { ...batchAction, confirm: true };
    const { onExecute } = await loadList({
      spec: spec({ listView: { columns, batchActions: [confirmBatch] } }),
      bindings: bindings(),
    });
    onExecute.mockResolvedValueOnce(ok({}));
    await waitFor(() => expect(screen.getByText('Alice')).toBeInTheDocument());
    fireEvent.click(screen.getByTestId('row-check-0'));
    await waitFor(() => expect(screen.getByText('已选择 1 项')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: /批量删除/ }));
    await waitFor(() => expect(screen.getAllByText('确认操作').length).toBeGreaterThan(0));
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() =>
      expect(onExecute).toHaveBeenCalledWith('b-batch', { selection: [rows[0]] }),
    );
  });

  it('REVIEW-004：带表单批量动作确认文案可达（confirmTitle/Description/目标/总量），取消不执行', async () => {
    const formBatch: ActionSpec = {
      key: 'batch-recharge',
      title: { 'zh-CN': '批量充值' },
      type: 'danger',
      bindingId: 'b-batch',
      confirm: true,
      confirmTitle: { 'zh-CN': '批量充值确认' },
      confirmDescription: { 'zh-CN': '将按所选玩家逐个充值' },
      form: {
        jsonSchema: {
          type: 'object',
          properties: { coins: { type: 'number' }, reason: { type: 'string' } },
        },
        fields: [
          {
            key: 'coins',
            label: { 'zh-CN': '每人数量' },
            role: 'amount',
            unit: { 'zh-CN': '金币', 'en-US': 'coins' },
            perTarget: true,
          },
          { key: 'reason', label: { 'zh-CN': '原因' } },
        ],
      },
    };
    const { onExecute } = await loadList({
      spec: spec({
        listView: {
          columns,
          batchActions: [formBatch],
          pagination: { enabled: true },
        },
      }),
      bindings: bindings(),
    });
    onExecute.mockResolvedValueOnce(ok({}));
    await waitFor(() => expect(screen.getByText('Alice')).toBeInTheDocument());
    fireEvent.click(screen.getByTestId('row-check-0'));
    fireEvent.click(screen.getByTestId('row-check-1'));
    await waitFor(() => expect(screen.getByText('已选择 2 项')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: /批量充值/ }));
    // The form dialog appears first, then submission enters the merged confirm
    await waitFor(() => expect(screen.getByTestId('drawer-form')).toBeInTheDocument());
    formMockState.values = { coins: 100, reason: '补偿' };
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    // Single merged confirm (review finding: avoid double confirm dialogs) - the total and the action-level text/target share one frame.
    await waitFor(() => expect(screen.getAllByText('批量充值确认').length).toBeGreaterThan(0));
    expect(screen.getAllByText('将按所选玩家逐个充值').length).toBeGreaterThan(0);
    expect(screen.getAllByText('目标数量').length).toBeGreaterThan(0);
    expect(screen.getAllByText('总量').length).toBeGreaterThan(0);
    expect(screen.getAllByText('200 金币').length).toBeGreaterThan(0);
    expect(screen.queryByText('核对跨目标总量')).not.toBeInTheDocument();
    // Cancel: the executor is not called
    const confirmBox = document.querySelector('.ant-modal-confirm') as HTMLElement;
    fireEvent.click(within(confirmBox).getByRole('button', { name: 'Cancel' }));
    await waitFor(() =>
      expect(onExecute.mock.calls.filter(([id]) => id === 'b-batch')).toHaveLength(0),
    );
  });

  it('REVIEW-004 正向：confirm=true 表单批量确认后提交完整 selection 与表单值', async () => {
    const formBatch: ActionSpec = {
      key: 'batch-recharge',
      title: { 'zh-CN': '批量充值' },
      type: 'danger',
      bindingId: 'b-batch',
      confirm: true,
      confirmTitle: { 'zh-CN': '批量充值确认' },
      confirmDescription: { 'zh-CN': '将按所选玩家逐个充值' },
      form: {
        jsonSchema: {
          type: 'object',
          properties: { coins: { type: 'number' } },
        },
        fields: [
          {
            key: 'coins',
            label: { 'zh-CN': '每人数量' },
            role: 'amount',
            unit: { 'zh-CN': '金币', 'en-US': 'coins' },
            perTarget: true,
          },
        ],
      },
    };
    const { onExecute } = await loadList({
      spec: spec({
        listView: { columns, batchActions: [formBatch], pagination: { enabled: true } },
      }),
      bindings: bindings(),
    });
    onExecute.mockResolvedValueOnce(ok({}));
    await waitFor(() => expect(screen.getByText('Alice')).toBeInTheDocument());
    fireEvent.click(screen.getByTestId('row-check-0'));
    fireEvent.click(screen.getByTestId('row-check-1'));
    await waitFor(() => expect(screen.getByText('已选择 2 项')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: /批量充值/ }));
    await waitFor(() => expect(screen.getByTestId('drawer-form')).toBeInTheDocument());
    formMockState.values = { coins: '100' };
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    // Single merged confirm (review finding: avoid double confirm dialogs) - the total and the action-level text/target share one frame.
    await waitFor(() => expect(screen.getAllByText('批量充值确认').length).toBeGreaterThan(0));
    expect(screen.getAllByText('将按所选玩家逐个充值').length).toBeGreaterThan(0);
    expect(screen.queryByText('核对跨目标总量')).not.toBeInTheDocument();
    const confirmBox = document.querySelector('.ant-modal-confirm') as HTMLElement;
    expect(within(confirmBox).getByText('200 金币')).toBeInTheDocument();
    fireEvent.click(within(confirmBox).getByRole('button', { name: 'OK' }));
    await waitFor(() =>
      expect(onExecute).toHaveBeenCalledWith('b-batch', {
        form: { coins: '100' },
        selection: rows.slice(0, 2),
      }),
    );
  });

  it('REVIEW-002：批量金额为空串/全空白不确认不提交，合法数字仍按语义执行', async () => {
    const formBatch: ActionSpec = {
      key: 'batch-recharge',
      title: { 'zh-CN': '批量充值' },
      type: 'danger',
      bindingId: 'b-batch',
      form: {
        jsonSchema: {
          type: 'object',
          properties: { coins: { type: 'number' } },
        },
        fields: [
          {
            key: 'coins',
            label: { 'zh-CN': '每人数量' },
            role: 'amount',
            unit: { 'zh-CN': '金币', 'en-US': 'coins' },
            perTarget: true,
          },
        ],
      },
    };
    const { onExecute } = await loadList({
      spec: spec({
        listView: { columns, batchActions: [formBatch], pagination: { enabled: true } },
      }),
      bindings: bindings(),
    });
    onExecute.mockResolvedValueOnce(ok({}));
    await waitFor(() => expect(screen.getByText('Alice')).toBeInTheDocument());
    fireEvent.click(screen.getByTestId('row-check-0'));
    await waitFor(() => expect(screen.getByText('已选择 1 项')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: /批量充值/ }));
    await waitFor(() => expect(screen.getByTestId('drawer-form')).toBeInTheDocument());

    // Empty string: the confirm is blocked, no confirm dialog appears, the executor is not called
    formMockState.values = { coins: '' };
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() =>
      expect(onExecute.mock.calls.filter(([id]) => id === 'b-batch')).toHaveLength(0),
    );
    expect(screen.queryByText('核对跨目标总量')).not.toBeInTheDocument();

    // All blank: also blocked
    formMockState.values = { coins: '   ' };
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() =>
      expect(onExecute.mock.calls.filter(([id]) => id === 'b-batch')).toHaveLength(0),
    );

    // A legal number: a single merged-confirm dialog appears, and OK submits semantically
    formMockState.values = { coins: '10' };
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() => expect(screen.getAllByText('核对跨目标总量').length).toBeGreaterThan(0));
    const confirmBox2 = document.querySelector('.ant-modal-confirm') as HTMLElement;
    expect(within(confirmBox2).getAllByText('10 金币').length).toBeGreaterThan(0);
    fireEvent.click(within(confirmBox2).getByRole('button', { name: 'OK' }));
    await waitFor(() =>
      expect(onExecute).toHaveBeenCalledWith('b-batch', {
        form: { coins: '10' },
        selection: [rows[0]],
      }),
    );
  });

  it('未配置批量动作时无选择列', async () => {
    await loadList();
    expect(screen.queryByTestId('row-check-0')).not.toBeInTheDocument();
    expect(screen.queryByTestId('selection-bar')).not.toBeInTheDocument();
  });
});

describe('详情抽屉', () => {
  const detailSpec = spec({
    detailView: {
      fields: [
        { key: 'id', title: { 'zh-CN': 'ID' }, dataType: 'string' },
        { key: 'name', title: { 'zh-CN': '名称' }, dataType: 'string' },
        { key: 'secret', title: { 'zh-CN': '保密' }, dataType: 'string', visible: false },
      ],
      layout: 'horizontal',
    },
  });
  const withDetail = [listBinding, detailBinding];

  const openDetail = async (options: RenderOptions = {}) => {
    const rendered = renderResource({
      spec: detailSpec,
      bindings: withDetail,
      executeImpl: async (id: string) =>
        id === 'b-list'
          ? ok({ data: rows, total: 2 })
          : ok({ detail: { id: 'p1', name: 'Alice-remote' } }),
      ...options,
    });
    await waitFor(() => expect(screen.getByText('Alice')).toBeInTheDocument());
    await waitFor(() =>
      expect(screen.getAllByRole('button', { name: /查\s*看/ }).length).toBeGreaterThan(0),
    );
    fireEvent.click(screen.getAllByRole('button', { name: /查\s*看/ })[0]);
    await waitFor(() => expect(screen.getByText('详情')).toBeInTheDocument());
    return rendered;
  };

  it('成功：detail selector 数据覆盖行数据；visible 字段过滤；横排两列', async () => {
    const { onExecute } = await openDetail();
    await waitFor(() => expect(screen.getByText('Alice-remote')).toBeInTheDocument());
    // The drawer's fields come from the remote detail, not the row data (the inline Alice is still in the table; only the drawer is verified)
    const items = screen.getAllByTestId('prodescriptions-item');
    expect(items.length).toBe(2); // secret visible:false is filtered out
    expect(items[1].textContent).toContain('Alice-remote');
    expect(screen.queryByText('保密')).not.toBeInTheDocument();

    // Drawer close: the animation stalls in jsdom leaving DOM residue; the hard assertion is "reopening runs the full request chain again"
    fireEvent.click(screen.getByRole('button', { name: 'Close' }));
    fireEvent.click(screen.getAllByRole('button', { name: /查\s*看/ })[0]);
    await waitFor(() =>
      expect(onExecute.mock.calls.filter(([id]) => id === 'b-detail')).toHaveLength(2),
    );
  });

  it('预览模式：不请求详情，直显行数据', async () => {
    renderResource({ spec: detailSpec, bindings: withDetail, preview: true });
    // Under preview the list is empty, no rows; onExecute was never called, the detail button does not exist
    await waitFor(() => expect(screen.getByTestId('rows-loaded')).toBeInTheDocument());
    expect(screen.queryByRole('button', { name: /查\s*看/ })).not.toBeInTheDocument();
  });

  it('无 detail 绑定：直显行数据', async () => {
    await openDetail({ bindings: [listBinding] });
    // One table row + one direct drawer render each
    expect(screen.getAllByText('Alice').length).toBeGreaterThanOrEqual(2);
  });

  it('缺 detail selector：错误提示', async () => {
    const noSelector = binding('b-detail', 'detail', [
      { stateKey: 'other', source: '/detail', shape: 'object' },
    ]);
    renderResource({
      spec: detailSpec,
      bindings: [listBinding, noSelector],
      executeImpl: async (id: string) =>
        id === 'b-list' ? ok({ data: rows, total: 2 }) : ok({ detail: {} }),
    });
    await waitFor(() => expect(screen.getByText('Alice')).toBeInTheDocument());
    await waitFor(() =>
      expect(screen.getAllByRole('button', { name: /查\s*看/ }).length).toBeGreaterThan(0),
    );
    fireEvent.click(screen.getAllByRole('button', { name: /查\s*看/ })[0]);
    await waitFor(() =>
      expect(screen.getByText(/详情绑定缺少 pageState.detail 输出 selector/)).toBeInTheDocument(),
    );
  });

  it('未命中 detail selector：错误提示', async () => {
    renderResource({
      spec: detailSpec,
      bindings: withDetail,
      executeImpl: async (id: string) =>
        id === 'b-list' ? ok({ data: rows, total: 2 }) : ok({ empty: true }),
    });
    await waitFor(() => expect(screen.getByText('Alice')).toBeInTheDocument());
    await waitFor(() =>
      expect(screen.getAllByRole('button', { name: /查\s*看/ }).length).toBeGreaterThan(0),
    );
    fireEvent.click(screen.getAllByRole('button', { name: /查\s*看/ })[0]);
    await waitFor(() =>
      expect(screen.getByText(/详情结果未命中 detail selector/)).toBeInTheDocument(),
    );
  });

  it('detail 非对象：错误提示', async () => {
    renderResource({
      spec: detailSpec,
      bindings: withDetail,
      executeImpl: async (id: string) =>
        id === 'b-list' ? ok({ data: rows, total: 2 }) : ok({ detail: [1, 2] }),
    });
    await waitFor(() => expect(screen.getByText('Alice')).toBeInTheDocument());
    await waitFor(() =>
      expect(screen.getAllByRole('button', { name: /查\s*看/ }).length).toBeGreaterThan(0),
    );
    fireEvent.click(screen.getAllByRole('button', { name: /查\s*看/ })[0]);
    await waitFor(() =>
      expect(screen.getByText(/详情 detail selector 的结果不是对象/)).toBeInTheDocument(),
    );
  });

  it('详情请求异常：错误提示', async () => {
    renderResource({
      spec: detailSpec,
      bindings: withDetail,
      executeImpl: async (id: string) => {
        if (id === 'b-list') return ok({ data: rows, total: 2 });
        throw new Error('detail-down');
      },
    });
    await waitFor(() => expect(screen.getByText('Alice')).toBeInTheDocument());
    await waitFor(() =>
      expect(screen.getAllByRole('button', { name: /查\s*看/ }).length).toBeGreaterThan(0),
    );
    fireEvent.click(screen.getAllByRole('button', { name: /查\s*看/ })[0]);
    await waitFor(() => expect(screen.getByText(/加载详情失败/)).toBeInTheDocument());
  });
});

describe('渲染细节', () => {
  it('rowKey 兜底：identity 缺失时用数据串，其次 id/key 字段', async () => {
    renderResource({
      spec: spec({
        listView: { columns: [{ key: 'name', title: { 'zh-CN': '名称' }, dataType: 'string' }] },
      }),
      executeImpl: async () => ok({ data: [{ name: 'a' }, { name: 'b' }], total: 2 }),
    });
    await waitFor(() => expect(screen.getByText('a')).toBeInTheDocument());
    expect(screen.getByText('b')).toBeInTheDocument();
    // The two rows' keys are the JSON.stringify results; non-conflicting means render succeeded
  });

  it('标题三态：title prop / 首列标题 / 兜底「资源列表」', () => {
    const { rerender } = renderResource({ title: '玩家管理' });
    expect(screen.getByTestId('protable-title').textContent).toContain('玩家管理');

    rerender(
      <App>
        <ResourcePageRenderer
          spec={spec()}
          bindings={[listBinding]}
          onExecute={jest.fn() as never}
        />
      </App>,
    );
    expect(screen.getByTestId('protable-title').textContent).toContain('ID');

    rerender(
      <App>
        <ResourcePageRenderer
          spec={{ listView: { columns: [] } }}
          bindings={[listBinding]}
          onExecute={jest.fn() as never}
        />
      </App>,
    );
    expect(screen.getByTestId('protable-title').textContent).toContain('资源列表');
  });

  it('无 detailView/rowActions/delete 时不渲染操作列', async () => {
    await loadList({
      spec: { listView: { columns } },
    });
    const call = (ProTable as unknown as jest.Mock).mock.calls[
      (ProTable as unknown as jest.Mock).mock.calls.length - 1
    ][0] as { columns: unknown[] };
    expect(call.columns).toHaveLength(columns.length);
  });

  it('pagination 未启用时不传分页配置', async () => {
    await loadList({ spec: spec({ listView: { columns, pagination: { enabled: false } } }) });
    expect(screen.queryByTestId('pagination-bar')).not.toBeInTheDocument();
  });
});

describe('executor_unbound 结构化空态', () => {
  // umi request throws ResponseError on 409 (.data is the response body); locally an Error with data simulates the same
  // shape of an isomorphic error object (extractApiErrorCode reads the code from err.data.error)
  const unboundErr = () =>
    Object.assign(new Error('executor unbound'), { data: { error: 'executor_unbound' } });

  it('列表：ExecutorUnboundAlert 替代通用错误 + 去绑定入口', async () => {
    renderResource({
      executeImpl: async () => {
        throw unboundErr();
      },
    });
    await waitFor(() => expect(screen.getByText('未绑定执行器')).toBeInTheDocument());
    expect(screen.getByText('fn-b-list')).toBeInTheDocument();
    // T8: structured empty state replaces the generic error Alert
    expect(screen.queryByText(/获取资源列表失败/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /去\s*绑\s*定/ }));
    expect(historyPush).toHaveBeenCalledWith('/functions/openapi-sources');
  });

  it('详情：抽屉内渲染 ExecutorUnboundAlert', async () => {
    renderResource({
      spec: spec({
        detailView: {
          fields: [{ key: 'id', title: { 'zh-CN': 'ID' }, dataType: 'string' }],
          layout: 'horizontal',
        },
      }),
      bindings: [listBinding, detailBinding],
      executeImpl: async (id: string) => {
        if (id === 'b-list') return ok({ data: rows, total: 2 });
        throw unboundErr();
      },
    });
    await waitFor(() => expect(screen.getByText('Alice')).toBeInTheDocument());
    fireEvent.click(screen.getAllByRole('button', { name: /查\s*看/ })[0]);
    await waitFor(() => expect(screen.getByText('未绑定执行器')).toBeInTheDocument());
  });
});

describe('preview 拦截', () => {
  beforeEach(() => {
    formMockState.validate = true;
    formMockState.values = {};
  });

  /** Override the current render (the dialog's visibility is component-internal state, persisted across rerenders) */
  const rerenderAs = (
    rerender: (ui: React.ReactElement) => void,
    props: { spec: ResourcePageSpec; bindings: PageFunctionBinding[]; onExecute: ExecuteMock },
    preview = true,
  ) => {
    rerender(
      <App>
        <ResourcePageRenderer
          spec={props.spec}
          bindings={props.bindings}
          onExecute={props.onExecute as never}
          preview={preview}
        />
      </App>,
    );
  };

  it('创建：弹窗打开后热切换预览，提交被拦截', async () => {
    const createSpec = spec({ createForm: { jsonSchema: { type: 'object' } } });
    const withCreate = [listBinding, binding('create', 'action')];
    const { onExecute, rerender } = renderResource({
      spec: createSpec,
      bindings: withCreate,
      executeImpl: defaultImpl,
    });
    await waitFor(() => expect(screen.getByText('Alice')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: /新\s*建/ }));
    await waitFor(() => expect(screen.getByTestId('schema-form-stub')).toBeInTheDocument());

    rerenderAs(rerender, { spec: createSpec, bindings: withCreate, onExecute });
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() => expect(screen.getByText('预览模式不执行创建操作')).toBeInTheDocument());
    expect(onExecute.mock.calls.filter(([id]) => id === 'create')).toHaveLength(0);
  });

  it('编辑：弹窗打开后热切换预览，提交被拦截', async () => {
    const editSpec = spec({
      updateForm: { jsonSchema: { type: 'object' } },
      listView: {
        columns,
        rowActions: [{ key: 'edit', title: { 'zh-CN': '编辑' }, bindingId: 'update' }],
      },
    });
    const withEdit = [listBinding, binding('update', 'action')];
    const impl = async (id: string) => (id === 'b-list' ? ok({ data: rows, total: 2 }) : ok({}));
    const { onExecute, rerender } = renderResource({
      spec: editSpec,
      bindings: withEdit,
      executeImpl: impl,
    });
    await waitFor(() =>
      expect(screen.getAllByRole('button', { name: /编\s*辑/ }).length).toBeGreaterThan(0),
    );
    fireEvent.click(screen.getAllByRole('button', { name: /编\s*辑/ })[0]);
    await waitFor(() => expect(screen.getByTestId('schema-form-stub')).toBeInTheDocument());

    rerenderAs(rerender, { spec: editSpec, bindings: withEdit, onExecute });
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() => expect(screen.getByText('预览模式不执行编辑操作')).toBeInTheDocument());
    expect(onExecute.mock.calls.filter(([id]) => id === 'update')).toHaveLength(0);
  });

  it('带表单行操作：弹窗打开后热切换预览，提交被拦截', async () => {
    const formAction: ActionSpec = { ...banAction, form: { jsonSchema: { type: 'object' } } };
    const actionSpec = spec({ listView: { columns, rowActions: [formAction] } });
    const withBan = [listBinding, binding('b-ban', 'action')];
    const { onExecute, rerender } = await loadList({ spec: actionSpec, bindings: withBan });
    await clickRowAction(/封\s*禁/);
    await waitFor(() => expect(screen.getByTestId('drawer-form')).toBeInTheDocument());

    rerenderAs(rerender, { spec: actionSpec, bindings: withBan, onExecute });
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() => expect(screen.getByText('预览模式不执行资源动作')).toBeInTheDocument());
    expect(onExecute.mock.calls.filter(([id]) => id === 'b-ban')).toHaveLength(0);
  });

  it('删除：热切换预览后打开气泡，确认被拦截', async () => {
    const delSpec = spec({
      deleteAction: { title: { 'zh-CN': '删除玩家' }, bindingId: 'b-del' },
    });
    const withDel = [listBinding, binding('b-del', 'action')];
    const { onExecute, rerender } = await loadList({ spec: delSpec, bindings: withDel });
    rerenderAs(rerender, { spec: delSpec, bindings: withDel, onExecute });
    // Fully synchronous: the bubble mounts inside fireEvent's act flush; any await would let the
    // preview-reload clear-rows microtask run first (rows unmount -> the bubble leaves, clicking an empty spot)
    fireEvent.click(screen.getAllByRole('button', { name: /删\s*除/ })[0]);
    fireEvent.click(screen.getByRole('button', { name: /确\s*认/ })); // Default okText
    await waitFor(() => expect(screen.getByText('预览模式不执行删除操作')).toBeInTheDocument());
    expect(onExecute.mock.calls.filter(([id]) => id === 'b-del')).toHaveLength(0);
  });

  it('行操作：行就绪后热切换预览，同步点击直接被拦截', async () => {
    const withBan = [listBinding, binding('b-ban', 'action')];
    const { onExecute, rerender } = await loadList({ bindings: withBan });
    rerenderAs(rerender, { spec: spec(), bindings: withBan, onExecute });
    // Under preview, reload clears row data in a microtask; a synchronous click still reaches the row button,
    // by then the handler has been rebuilt with preview=true -> intercepted
    fireEvent.click(screen.getAllByRole('button', { name: /封\s*禁/ })[0]);
    await waitFor(() => expect(screen.getByText('预览模式不执行资源动作')).toBeInTheDocument());
    expect(onExecute.mock.calls.filter(([id]) => id === 'b-ban')).toHaveLength(0);
  });

  // Note: the toolbar/batch buttons' preview interception is unreachable at the event layer - buttons always render with
  // disabled={preview}; jsdom does not even dispatchEvent for a disabled button;
  // unlike handleDelete/handleRowAction/executeListAction's missingBinding branch (render-time hasBinding filter fallback),
  // this is defensive dead code.
});

describe('bindings 热更（提案应用后绑定集变化）', () => {
  beforeEach(() => {
    formMockState.validate = true;
    formMockState.values = {};
  });

  /** Override bindings (the dialog's open visibility state is unaffected; only discovery shows the binding gone) */
  const rerenderBindings = (
    rerender: (ui: React.ReactElement) => void,
    props: { spec: ResourcePageSpec; onExecute: ExecuteMock },
  ) => {
    rerender(
      <App>
        <ResourcePageRenderer
          spec={props.spec}
          bindings={[listBinding]}
          onExecute={props.onExecute as never}
        />
      </App>,
    );
  };

  it('创建弹窗打开后 create 绑定消失：提示未配置', async () => {
    const createSpec = spec({ createForm: { jsonSchema: { type: 'object' } } });
    const { onExecute, rerender } = renderResource({
      spec: createSpec,
      bindings: [listBinding, binding('create', 'action')],
      executeImpl: defaultImpl,
    });
    await waitFor(() => expect(screen.getByText('Alice')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: /新\s*建/ }));
    await waitFor(() => expect(screen.getByTestId('schema-form-stub')).toBeInTheDocument());

    rerenderBindings(rerender, { spec: createSpec, onExecute });
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() => expect(screen.getByText('未配置创建操作')).toBeInTheDocument());
    expect(onExecute.mock.calls.filter(([id]) => id === 'create')).toHaveLength(0);
  });

  it('编辑弹窗打开后 update 绑定消失：提示未配置', async () => {
    const editSpec = spec({
      updateForm: { jsonSchema: { type: 'object' } },
      listView: {
        columns,
        rowActions: [{ key: 'edit', title: { 'zh-CN': '编辑' }, bindingId: 'update' }],
      },
    });
    const impl = async (id: string) => (id === 'b-list' ? ok({ data: rows, total: 2 }) : ok({}));
    const { onExecute, rerender } = renderResource({
      spec: editSpec,
      bindings: [listBinding, binding('update', 'action')],
      executeImpl: impl,
    });
    await waitFor(() =>
      expect(screen.getAllByRole('button', { name: /编\s*辑/ }).length).toBeGreaterThan(0),
    );
    fireEvent.click(screen.getAllByRole('button', { name: /编\s*辑/ })[0]);
    await waitFor(() => expect(screen.getByTestId('schema-form-stub')).toBeInTheDocument());

    rerenderBindings(rerender, { spec: editSpec, onExecute });
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() => expect(screen.getByText('未配置编辑操作')).toBeInTheDocument());
    expect(onExecute.mock.calls.filter(([id]) => id === 'update')).toHaveLength(0);
  });

  it('表单行操作弹窗打开后绑定消失：提示未配置操作绑定', async () => {
    const formAction: ActionSpec = { ...banAction, form: { jsonSchema: { type: 'object' } } };
    const actionSpec = spec({ listView: { columns, rowActions: [formAction] } });
    const { onExecute, rerender } = await loadList({
      spec: actionSpec,
      bindings: [listBinding, binding('b-ban', 'action')],
    });
    await clickRowAction(/封\s*禁/);
    await waitFor(() => expect(screen.getByTestId('drawer-form')).toBeInTheDocument());

    rerenderBindings(rerender, { spec: actionSpec, onExecute });
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() => expect(screen.getByText('未配置操作绑定')).toBeInTheDocument());
    expect(onExecute.mock.calls.filter(([id]) => id === 'b-ban')).toHaveLength(0);
  });
});

describe('带表单行操作执行失败', () => {
  it('执行拒绝：toast「操作失败」', async () => {
    formMockState.validate = true;
    formMockState.values = { days: 3 };
    const formAction: ActionSpec = { ...banAction, form: { jsonSchema: { type: 'object' } } };
    const { onExecute } = await loadList({
      spec: spec({ listView: { columns, rowActions: [formAction] } }),
      bindings: [listBinding, binding('b-ban', 'action')],
    });
    onExecute.mockRejectedValueOnce(new Error('deny'));
    await clickRowAction(/封\s*禁/);
    await waitFor(() => expect(screen.getByTestId('drawer-form')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    await waitFor(() => expect(screen.getByText('操作失败')).toBeInTheDocument());
    // The dialog stays open after failure (not silently closed)
    expect(screen.getByTestId('drawer-form')).toBeInTheDocument();
  });
});

describe('列渲染缺省值与行键（分支补齐）', () => {
  it('enum+tag：无色枚举项回落 default Tag；行缺字段渲染「-」；copy 列缺值同样「-」（L159/L164/L169）', async () => {
    const enumColumns: ColumnSpec[] = [
      {
        key: 'state',
        title: { 'zh-CN': '状态' },
        dataType: 'enum',
        render: 'tag',
        enum: [
          { value: 'active', label: { 'zh-CN': '活跃' }, color: 'green' },
          // No color: opt.color || 'default' right-hand side
          { value: 'pending', label: { 'zh-CN': '待定' } },
        ],
      },
      { key: 'id', title: { 'zh-CN': 'ID' }, dataType: 'string', render: 'copy' },
    ];
    await loadList(
      { spec: spec({ listView: { columns: enumColumns } }) },
      { data: [{ id: 'p1', state: 'pending' }, { name: 'no-state' }], total: 2 },
    );
    // Colorless enum item -> default-color Tag "Pending"
    expect(screen.getByText('待定')).toBeInTheDocument();
    expect(screen.getByText('p1')).toBeInTheDocument();
    // Row missing state (misses enum -> ?? '-') and missing id (copy -> ?? '-'): two fallbacks
    expect(screen.getAllByText('-').length).toBeGreaterThanOrEqual(2);
  });

  it('identityKey 缺省时以 fixed=left 列为行键（L231 命中侧）', async () => {
    await loadList(
      {
        spec: spec({
          listView: {
            columns: [
              { key: 'uid', title: { 'zh-CN': 'UID' }, dataType: 'string', fixed: 'left' },
              { key: 'name', title: { 'zh-CN': '名称' }, dataType: 'string' },
            ],
          },
        }),
      },
      {
        data: [
          { uid: 'f-1', name: '甲' },
          { uid: 'f-2', name: '乙' },
        ],
        total: 2,
      },
    );
    expect(screen.getByText('f-1')).toBeInTheDocument();
    expect(screen.getByText('f-2')).toBeInTheDocument();
  });

  it('spec 无 listView：columns 兜底空数组，标题回落「资源列表」（L774 假值侧）', async () => {
    renderResource({ spec: {}, preview: true });
    await waitFor(() => expect(screen.getByTestId('protable-title')).toBeInTheDocument());
    expect(screen.getByTestId('protable-title').textContent).toContain('资源列表');
    expect(document.querySelectorAll('td')).toHaveLength(0);
  });
});

describe('操作列与按钮形态（分支补齐）', () => {
  it('detailView + 行操作并存：操作列宽 160；type=primary 行操作渲染主按钮（L786/L802）', async () => {
    const boostAction: ActionSpec = {
      key: 'boost',
      title: { 'zh-CN': '充值' },
      type: 'primary',
      bindingId: 'b-boost',
    };
    await loadList({
      spec: spec({
        detailView: { fields: [{ key: 'id', title: { 'zh-CN': 'ID' }, dataType: 'string' }] },
        listView: { columns, rowActions: [boostAction] },
      }),
      bindings: [listBinding, binding('b-boost', 'action')],
    });
    // Action column width = 160 (detailView and rowActions coexisting branch)
    const call = (ProTable as unknown as jest.Mock).mock.calls[
      (ProTable as unknown as jest.Mock).mock.calls.length - 1
    ][0] as { columns: Array<{ key?: string; width?: number }> };
    const actionColumn = call.columns[call.columns.length - 1];
    expect(actionColumn.key).toBe('action');
    expect(actionColumn.width).toBe(160);
    // Row-action button type=primary -> primary button style (one per row, asserted per row)
    const boostButtons = screen.getAllByRole('button', { name: /充\s*值/ });
    boostButtons.forEach((btn) => expect(btn.className).toContain('ant-btn-primary'));
  });

  it('工具栏动作未声明 type：回落 default 按钮（L937 假值侧）', async () => {
    const plainToolbar: ActionSpec = {
      key: 'export',
      title: { 'zh-CN': '导出' },
      bindingId: 'b-exp',
    };
    await loadList({
      spec: spec({ listView: { columns, toolbarActions: [plainToolbar] } }),
      bindings: [listBinding, binding('b-exp', 'action')],
    });
    const exportButton = screen.getByRole('button', { name: /导\s*出/ });
    expect(exportButton.className).not.toContain('ant-btn-primary');
    expect(exportButton.className).toContain('ant-btn-default');
  });

  it('批量动作 type=primary：选择条内渲染主按钮（L987 真值侧）', async () => {
    const primaryBatch: ActionSpec = {
      key: 'batch-boost',
      title: { 'zh-CN': '批量加速' },
      type: 'primary',
      bindingId: 'b-bb',
    };
    await loadList({
      spec: spec({ listView: { columns, batchActions: [primaryBatch] } }),
      bindings: [listBinding, binding('b-bb', 'action')],
    });
    fireEvent.click(screen.getByTestId('row-check-0'));
    await waitFor(() => expect(screen.getByTestId('selection-bar')).toBeInTheDocument());
    const batchButton = screen.getByRole('button', { name: /批量加速/ });
    expect(batchButton.className).toContain('ant-btn-primary');
  });

  it('分页声明 pageSizes：走自定义档位而非默认档位（L1012 真值侧）', async () => {
    await loadList({
      spec: spec({
        listView: { columns, pagination: { enabled: true, defaultSize: 10, pageSizes: [10, 50] } },
      }),
    });
    expect(screen.getByTestId('pagination-bar')).toBeInTheDocument();
    expect(screen.getByText('共 2 条')).toBeInTheDocument();
  });
});

describe('弹窗校验失败与取消（分支补齐）', () => {
  beforeEach(() => {
    formMockState.validate = true;
    formMockState.values = {};
  });

  const openCreate = async () => {
    const createSpec = spec({ createForm: { jsonSchema: { type: 'object' } } });
    const rendered = renderResource({
      spec: createSpec,
      bindings: [listBinding, binding('create', 'action')],
      executeImpl: defaultImpl,
    });
    await waitFor(() => expect(screen.getByText('Alice')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: /新\s*建/ }));
    await waitFor(() => expect(screen.getByTestId('schema-form-stub')).toBeInTheDocument());
    return rendered;
  };

  const openEdit = async () => {
    const editSpec = spec({
      updateForm: { jsonSchema: { type: 'object' } },
      listView: {
        columns,
        rowActions: [{ key: 'edit', title: { 'zh-CN': '编辑' }, bindingId: 'update' }],
      },
    });
    const rendered = renderResource({
      spec: editSpec,
      bindings: [listBinding, binding('update', 'action')],
      executeImpl: async (id: string) => (id === 'b-list' ? ok({ data: rows, total: 2 }) : ok({})),
    });
    await waitFor(() =>
      expect(screen.getAllByRole('button', { name: /编\s*辑/ }).length).toBeGreaterThan(0),
    );
    fireEvent.click(screen.getAllByRole('button', { name: /编\s*辑/ })[0]);
    await waitFor(() => expect(screen.getByTestId('schema-form-stub')).toBeInTheDocument());
    return rendered;
  };

  it('创建弹窗 validate 失败：OK 不提交（L472 真值侧）', async () => {
    formMockState.validate = false;
    const { onExecute } = await openCreate();
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    expect(onExecute.mock.calls.filter(([id]) => id === 'create')).toHaveLength(0);
    // Dialog stays open
    expect(screen.getByTestId('schema-form-stub')).toBeInTheDocument();
    formMockState.validate = true;
  });

  it('编辑弹窗 validate 失败：OK 不提交（L482 真值侧）', async () => {
    formMockState.validate = false;
    const { onExecute } = await openEdit();
    fireEvent.click(screen.getByRole('button', { name: 'OK' }));
    expect(onExecute.mock.calls.filter(([id]) => id === 'update')).toHaveLength(0);
    expect(screen.getByTestId('schema-form-stub')).toBeInTheDocument();
    formMockState.validate = true;
  });

  it('创建弹窗点击 Cancel：onCancel 关闭且不提交（FN onCancel 1/3）', async () => {
    const { onExecute } = await openCreate();
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByTestId('schema-form-stub')).not.toBeInTheDocument());
    expect(onExecute.mock.calls.filter(([id]) => id === 'create')).toHaveLength(0);
  });

  it('编辑弹窗点击 Cancel：onCancel 关闭且不提交（FN onCancel 2/3）', async () => {
    const { onExecute } = await openEdit();
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByTestId('schema-form-stub')).not.toBeInTheDocument());
    expect(onExecute.mock.calls.filter(([id]) => id === 'update')).toHaveLength(0);
  });

  it('带表单行操作弹窗点击 Cancel：onCancel 关闭且不执行（FN onCancel 3/3）', async () => {
    const formAction: ActionSpec = { ...banAction, form: { jsonSchema: { type: 'object' } } };
    const { onExecute } = await loadList({
      spec: spec({ listView: { columns, rowActions: [formAction] } }),
      bindings: [listBinding, binding('b-ban', 'action')],
    });
    await clickRowAction(/封\s*禁/);
    await waitFor(() => expect(screen.getByTestId('drawer-form')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByTestId('drawer-form')).not.toBeInTheDocument());
    expect(onExecute.mock.calls.filter(([id]) => id === 'b-ban')).toHaveLength(0);
  });
});

// ---------------------------------------------------------------------------
// Judged as an unreachable defensive branch (coverage abandoned):
// - submitActionForm's !actionFormState (L422): the only caller ActionFormModal
// mounts only when actionFormState?.action.form is truthy;
// - handleDelete / handleRowAction / executeListAction's !binding branch
// (L495-503 / L543-551 / L639-656): the trigger buttons all come from the render-time hasBinding
// filter, and buttons are unmounted together with the column render on a binding hot-update, so the event layer cannot reach them.
// ---------------------------------------------------------------------------
