/** ReportPageRenderer coverage.
 * Coverage paths: query (preview intercept / success / dataset-mapping miss / Error and non-Error exceptions), semantic and binding preconditions (missing dimensions/metrics, missing binding, missing dataset output selector), chart rendering (line/bar/area/pie/unknown-type fallback, with/without seriesField, title fallback, the table-tab switch), table columns (dimension valueType three states, metric render four branches), export (local CSV with object/null cells, onExport success and exception), empty state, clear, the exportable switch, title passthrough. */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import { Area, Column, Line, Pie } from '@ant-design/charts';
import { ProTable } from '@ant-design/pro-components';
import { exportToCSV } from '@/utils/export';
import ReportPageRenderer from '../ReportPageRenderer';
import type { PageExecutionResult, PageFunctionBinding, ReportPageSpec } from '@/types/dashboard';

// SchemaFormRenderer stub: rendering the submit button fires onFinish directly
jest.mock('@/components/SchemaFormRenderer', () => ({
  __esModule: true,
  default: jest.fn(({ onFinish }: { onFinish: (v: Record<string, unknown>) => void }) => (
    <button type="button" data-testid="form-submit" onClick={() => onFinish({ range: '7d' })}>
      form-submit
    </button>
  )),
}));

// chart-component stub: data-testid marks the type, seriesField passes through via a data attribute
jest.mock('@ant-design/charts', () => {
  const stub = (name: string) =>
    jest.fn((props: Record<string, unknown>) => (
      <div
        data-testid={`chart-${name}`}
        data-series={props.seriesField === undefined ? '' : String(props.seriesField)}
      />
    ));
  return { Line: stub('line'), Column: stub('column'), Area: stub('area'), Pie: stub('pie') };
});

// ProTable stub: renders each column's render output and the pagination total text; columns captured via mock.calls
// rowKey invoked per row (including one default-index call, covering its '0' fallback branch)
jest.mock('@ant-design/pro-components', () => ({
  ProTable: jest.fn(
    ({
      columns,
      dataSource,
      pagination,
      rowKey,
    }: {
      columns: Array<{
        key?: string;
        dataIndex?: string;
        valueType?: string;
        render?: (dom: unknown, record: Record<string, unknown>) => React.ReactNode;
      }>;
      dataSource: Array<Record<string, unknown>>;
      pagination?: { showTotal?: (total: number) => React.ReactNode };
      rowKey?: (record: Record<string, unknown>, index?: number) => string;
    }) => (
      <table data-fallback-key={rowKey ? rowKey(dataSource[0] ?? {}, undefined) : ''}>
        <tbody>
          {dataSource.map((row, index) => (
            <tr key={rowKey ? rowKey(row, index) : String(index)}>
              {columns.map((column) => (
                <td key={column.key ?? ''} data-key={column.key ?? ''}>
                  {column.render
                    ? column.render(null, row)
                    : String(row[column.dataIndex ?? ''] ?? '')}
                </td>
              ))}
            </tr>
          ))}
          <tr>
            <td colSpan={columns.length}>{pagination?.showTotal?.(dataSource.length)}</td>
          </tr>
        </tbody>
      </table>
    ),
  ),
}));

jest.mock('@/utils/export', () => ({
  __esModule: true,
  exportToCSV: jest.fn(),
}));

type ExecuteMock = jest.Mock<Promise<PageExecutionResult>, [string, unknown]>;

const ok = (data?: unknown): PageExecutionResult => ({ kind: 'invoke', requestId: 'r1', data });

const reportBinding: PageFunctionBinding = {
  id: 'b-report',
  functionId: 'fn-report',
  usage: 'report',
  execution: { mode: 'sync' },
  selectors: {
    input: { assignments: [] },
    output: [{ stateKey: 'dataset', source: '/items', shape: 'dataset' }],
  },
};

const spec = (overrides: Partial<ReportPageSpec> = {}): ReportPageSpec => ({
  queryForm: { jsonSchema: { type: 'object' } },
  dataset: {
    dimensions: [
      { key: 'date', title: { 'zh-CN': '日期' }, dataType: 'date' },
      { key: 'channel', title: { 'zh-CN': '渠道' }, dataType: 'string' },
      { key: 'seq', title: { 'zh-CN': '序号' }, dataType: 'number' },
    ],
    metrics: [
      { key: 'pay', title: { 'zh-CN': '充值' }, dataType: 'number', format: 'currency' },
      { key: 'ratio', title: { 'zh-CN': '占比' }, dataType: 'number', format: 'percent' },
      { key: 'count', title: { 'zh-CN': '次数' }, dataType: 'number' },
      { key: 'meta', title: { 'zh-CN': '附加' }, dataType: 'number' },
    ],
  },
  ...overrides,
});

// two data rows cover the metric render four branches: currency/percent/plain toLocaleString/
// undefined/null fallback '-', plus CSV's object/null cells
const rows = [
  {
    date: '2026-01-01',
    channel: 'ios',
    seq: 1,
    pay: 1234.5,
    ratio: 0.1234,
    count: 1000,
    meta: { deep: 1 },
  },
  { date: '2026-01-02', channel: 'and', seq: 2, pay: 500, ratio: null, count: 2 },
];

const charts = [
  {
    type: 'line' as const,
    title: { 'zh-CN': '趋势' },
    xField: 'date',
    yField: 'pay',
    seriesField: 'channel',
  },
  { type: 'bar' as const, title: { 'en-US': 'Bar' }, xField: 'date', yField: 'count' },
  { type: 'area' as const, title: { 'zh-CN': '面积' } },
  { type: 'pie' as const, title: { 'zh-CN': '占比分布' }, xField: 'channel', yField: 'pay' },
  { type: 'scatter' as const, title: { 'zh-CN': '散点' }, xField: 'seq', yField: 'count' },
];

interface RenderOptions {
  spec?: ReportPageSpec;
  bindings?: PageFunctionBinding[];
  preview?: boolean;
  onExport?: (format: 'csv' | 'excel') => Promise<void>;
  title?: string;
}

function renderReport(options: RenderOptions = {}) {
  const onExecute = jest.fn() as ExecuteMock;
  const utils = render(
    <App>
      <ReportPageRenderer
        spec={options.spec ?? spec()}
        bindings={options.bindings ?? [reportBinding]}
        onExecute={onExecute as never}
        preview={options.preview}
        onExport={options.onExport}
        title={options.title}
      />
    </App>,
  );
  return { onExecute, ...utils };
}

const submit = () => fireEvent.click(screen.getByTestId('form-submit'));

// the standard chain for querying data successfully
const queryRows = async (options: RenderOptions = {}) => {
  const rendered = renderReport({ spec: spec({ charts, exportable: true }), ...options });
  rendered.onExecute.mockResolvedValueOnce(ok({ items: rows }));
  submit();
  await waitFor(() => expect(screen.getByText('数据展示')).toBeInTheDocument());
  return rendered;
};

describe('查询', () => {
  it('预览模式拦截查询', async () => {
    renderReport({ preview: true });
    submit();
    await waitFor(() => expect(screen.getByText('预览模式不执行报表查询')).toBeInTheDocument());
  });

  it('查询成功：结果落 dataset 并渲染数据展示', async () => {
    const { onExecute } = renderReport();
    onExecute.mockResolvedValueOnce(ok({ items: rows }));
    submit();
    await waitFor(() => expect(screen.getByText('查询成功')).toBeInTheDocument());
    expect(screen.getByText('数据展示')).toBeInTheDocument();
    expect(onExecute).toHaveBeenCalledWith('b-report', { form: { range: '7d' } });
  });

  it('结果未命中 dataset 映射时报错并保持空态', async () => {
    const { onExecute } = renderReport();
    onExecute.mockResolvedValueOnce(ok({ other: 1 }));
    submit();
    await waitFor(() =>
      expect(screen.getByText('报表查询结果未命中 dataset 映射')).toBeInTheDocument(),
    );
    expect(screen.getByText('请先查询数据')).toBeInTheDocument();
  });

  it('查询异常：Error 取 message', async () => {
    const { onExecute } = renderReport();
    onExecute.mockRejectedValueOnce(new Error('boom'));
    submit();
    await waitFor(() => expect(screen.getByText('查询失败: boom')).toBeInTheDocument());
  });

  it('查询异常：非 Error 兜底「未知错误」', async () => {
    const { onExecute } = renderReport();
    onExecute.mockRejectedValueOnce('plain');
    submit();
    await waitFor(() => expect(screen.getByText('查询失败: 未知错误')).toBeInTheDocument());
  });
});

describe('语义与绑定前置校验', () => {
  it('dimensions 或 metrics 为空渲染「报表语义未完成」', () => {
    renderReport({ spec: spec({ dataset: { dimensions: [], metrics: [] } }) });
    expect(screen.getByText('报表语义未完成')).toBeInTheDocument();
  });

  it('缺报表绑定时渲染「报表绑定未完成」', () => {
    renderReport({ bindings: [] });
    expect(screen.getByText('报表绑定未完成')).toBeInTheDocument();
  });

  it('绑定缺 dataset 输出选择器时渲染「报表绑定未完成」', () => {
    const noSelector: PageFunctionBinding = { ...reportBinding, selectors: undefined };
    renderReport({ bindings: [noSelector] });
    expect(screen.getByText('报表绑定未完成')).toBeInTheDocument();
  });
});

describe('图表与表格', () => {
  it('五类图表渲染：line/bar/area/pie + 未知类型兜底 Line；seriesField 有无', async () => {
    await queryRows();
    // charts tab is active by default when charts exist
    expect((Line as unknown as jest.Mock).mock.calls.length).toBeGreaterThanOrEqual(2); // line + scatter fallback
    expect((Column as unknown as jest.Mock).mock.calls.length).toBeGreaterThanOrEqual(1);
    expect((Area as unknown as jest.Mock).mock.calls.length).toBeGreaterThanOrEqual(1);
    expect((Pie as unknown as jest.Mock).mock.calls.length).toBeGreaterThanOrEqual(1);

    // title fallback: a bar chart's title without zh-CN -> takes the en-US value (the fallback applies only when no locale exists at all)
    expect(screen.getByText('Bar')).toBeInTheDocument();
  });

  it('seriesField 配置时图表收到 series，未配置时为 undefined', async () => {
    await queryRows();
    const line = screen.getAllByTestId('chart-line')[0];
    expect(line).toHaveAttribute('data-series', 'series');
    const column = screen.getByTestId('chart-column');
    expect(column).toHaveAttribute('data-series', '');
  });

  it('表格列：维度 valueType 三态 + 指标 render 四分支', async () => {
    await queryRows({ spec: spec({}) });
    // the table tab is active by default when there are no charts
    const call = (ProTable as unknown as jest.Mock).mock.calls[
      (ProTable as unknown as jest.Mock).mock.calls.length - 1
    ][0] as { columns: Array<{ key?: string; valueType?: string }> };
    const byKey = Object.fromEntries(call.columns.map((c) => [c.key, c]));
    expect(byKey.date.valueType).toBe('date');
    expect(byKey.channel.valueType).toBe('text');
    expect(byKey.seq.valueType).toBe('digit');

    // metric rendering: currency / percent / toLocaleString / undefined-null -> '-'
    expect(screen.getByText('¥1,234.5')).toBeInTheDocument();
    expect(screen.getByText('12.34%')).toBeInTheDocument();
    expect(screen.getByText('1,000')).toBeInTheDocument();
    expect(screen.getAllByText('-').length).toBeGreaterThanOrEqual(2); // row2 ratio null + row2 meta undefined
    // pagination total text
    expect(screen.getByText('共 2 条')).toBeInTheDocument();
  });

  it('切换图表/表格 tab', async () => {
    await queryRows({ spec: spec({ charts }) });
    expect(screen.getAllByTestId('chart-line').length).toBeGreaterThan(0);
    fireEvent.click(screen.getByText('表格'));
    await waitFor(() => expect(screen.getByText('¥1,234.5')).toBeInTheDocument());
    fireEvent.click(screen.getByText('图表'));
    await waitFor(() => expect(screen.getAllByTestId('chart-line').length).toBeGreaterThan(0));
  });
});

describe('导出', () => {
  it('无 onExport：本地 CSV 含 object/null 单元格转换', async () => {
    await queryRows();
    fireEvent.click(screen.getByRole('button', { name: /导出 CSV/ }));
    await waitFor(() => expect(screen.getByText('导出成功')).toBeInTheDocument());
    const [fileName, csvRows] = (exportToCSV as jest.Mock).mock.calls[
      (exportToCSV as jest.Mock).mock.calls.length - 1
    ];
    expect(fileName).toBe('report.csv');
    expect(csvRows[0]).toEqual(['日期', '渠道', '序号', '充值', '占比', '次数', '附加']);
    expect(csvRows[1]).toEqual(['2026-01-01', 'ios', 1, 1234.5, 0.1234, 1000, '{"deep":1}']);
    expect(csvRows[2]).toEqual(['2026-01-02', 'and', 2, 500, '', 2, '']);
  });

  it('有 onExport：Excel 按钮走回调', async () => {
    const onExport = jest.fn<() => Promise<void>>().mockResolvedValue(undefined);
    await queryRows({ onExport });
    fireEvent.click(screen.getByRole('button', { name: /导出 Excel/ }));
    await waitFor(() => expect(onExport).toHaveBeenCalledWith('excel'));
    expect(screen.getByText('导出成功')).toBeInTheDocument();
  });

  it('有 onExport 且异常：展示导出失败', async () => {
    const onExport = jest.fn<() => Promise<void>>().mockRejectedValue(new Error('io'));
    await queryRows({ onExport });
    fireEvent.click(screen.getByRole('button', { name: /导出 CSV/ }));
    await waitFor(() => expect(screen.getByText('导出失败: io')).toBeInTheDocument());
  });
});

describe('渲染细节', () => {
  it('初始空状态与「清空结果」按钮', async () => {
    renderReport();
    expect(screen.getByText('请先查询数据')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /清空结果/ }));
    expect(screen.getByText('请先查询数据')).toBeInTheDocument();
  });

  it('查询后点「清空」回到空状态', async () => {
    const { onExecute } = renderReport({ spec: spec({ exportable: true }) });
    onExecute.mockResolvedValueOnce(ok({ items: rows }));
    submit();
    await waitFor(() => expect(screen.getByText('数据展示')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: /reload 清空/ }));
    await waitFor(() => expect(screen.getByText('请先查询数据')).toBeInTheDocument());
    expect(screen.queryByText('数据展示')).not.toBeInTheDocument();
  });

  it('exportable 未配置时不渲染导出按钮', async () => {
    const { onExecute } = renderReport();
    onExecute.mockResolvedValueOnce(ok({ items: rows }));
    submit();
    await waitFor(() => expect(screen.getByText('数据展示')).toBeInTheDocument());
    expect(screen.queryByRole('button', { name: /导出/ })).not.toBeInTheDocument();
  });

  it('默认标题「报表查询」，自定义标题透传', () => {
    const { rerender } = renderReport();
    expect(screen.getByText('报表查询')).toBeInTheDocument();
    rerender(
      <App>
        <ReportPageRenderer
          spec={spec()}
          bindings={[reportBinding]}
          onExecute={jest.fn() as never}
          title="营收日报"
        />
      </App>,
    );
    expect(screen.getByText('营收日报')).toBeInTheDocument();
  });
});

describe('防御分支补充', () => {
  it('维度齐备但指标为空：同样判定语义未完成', () => {
    renderReport({
      spec: spec({ dataset: { dimensions: spec().dataset.dimensions, metrics: [] } }),
    });
    expect(screen.getByText('报表语义未完成')).toBeInTheDocument();
  });

  it('绑定 output 选择器存在但未映射 dataset：渲染「报表绑定未完成」', () => {
    const wrongSelector: PageFunctionBinding = {
      ...reportBinding,
      selectors: {
        input: { assignments: [] },
        output: [{ stateKey: 'dataset', source: '/items', shape: 'collection' }],
      },
    };
    renderReport({ bindings: [wrongSelector] });
    expect(screen.getByText('报表绑定未完成')).toBeInTheDocument();
  });

  it('绑定 selectors 无 output：渲染「报表绑定未完成」', () => {
    const noOutput: PageFunctionBinding = {
      ...reportBinding,
      selectors: { input: { assignments: [] }, output: undefined },
    };
    renderReport({ bindings: [noOutput] });
    expect(screen.getByText('报表绑定未完成')).toBeInTheDocument();
  });

  it('charts 为空数组：默认表格 tab，无图表 tab', async () => {
    const { onExecute } = renderReport({ spec: spec({ charts: [] }) });
    onExecute.mockResolvedValueOnce(ok({ items: rows }));
    submit();
    await waitFor(() => expect(screen.getByText('数据展示')).toBeInTheDocument());
    expect(screen.queryByRole('tab', { name: /图表/ })).not.toBeInTheDocument();
    expect(screen.getByText('¥1,234.5')).toBeInTheDocument();
  });

  it('查询出数据后切换到预览模式：导出被拦截', async () => {
    const rendered = renderReport({ spec: spec({ exportable: true }) });
    rendered.onExecute.mockResolvedValueOnce(ok({ items: rows }));
    submit();
    await waitFor(() => expect(screen.getByText('数据展示')).toBeInTheDocument());
    // component state preserved (data still present), only preview flips - the preview-export guard works
    rendered.rerender(
      <App>
        <ReportPageRenderer
          spec={spec({ exportable: true })}
          bindings={[reportBinding]}
          onExecute={rendered.onExecute as never}
          preview
        />
      </App>,
    );
    fireEvent.click(screen.getByRole('button', { name: /导出 CSV/ }));
    await waitFor(() => expect(screen.getByText('预览模式不导出数据')).toBeInTheDocument());
  });
});

describe('图表分发与单元格类型兜底（分支补齐）', () => {
  it('五类型分发：line/bar/area/pie 各自组件 + 未知类型兜底 Line；xField/yField/seriesField 全缺省时 0/空串兜底', async () => {
    const { onExecute } = renderReport({ spec: spec({ charts }) });
    onExecute.mockResolvedValueOnce(ok({ items: rows }));
    submit();
    await waitFor(() => expect(screen.getAllByTestId('chart-area').length).toBeGreaterThan(0));

    // an area chart without xField/yField/seriesField: chartData falls back per row to {x:'', y:0, series:''}
    const areaCalls = (Area as unknown as jest.Mock).mock.calls;
    const areaData = (
      areaCalls[areaCalls.length - 1][0] as {
        data: Array<{ x: string; y: number; series: string }>;
      }
    ).data;
    expect(areaData).toEqual([
      { x: '', y: 0, series: '' },
      { x: '', y: 0, series: '' },
    ]);

    // the last Line call = unknown type (scatter) fallback: x takes the declared seq field (number to string)
    const lineCalls = (Line as unknown as jest.Mock).mock.calls;
    const scatterData = (
      lineCalls[lineCalls.length - 1][0] as {
        data: Array<{ x: string; y: number }>;
      }
    ).data;
    expect(scatterData.map((item) => item.x)).toEqual(['1', '2']);

    // the bar / pie branch components are really mounted
    expect(screen.getAllByTestId('chart-column').length).toBeGreaterThan(0);
    expect(screen.getAllByTestId('chart-pie').length).toBeGreaterThan(0);
  });

  it('CSV 单元格：布尔值原样输出、空串保持空串（toCell 非 object 直返分支）', async () => {
    const boolRows = [
      {
        date: '2026-02-01',
        channel: 'ios',
        seq: 1,
        pay: 10,
        ratio: 0.5,
        count: 1,
        meta: true,
      },
      { date: '2026-02-02', channel: '', seq: 2, pay: 20, ratio: 0.25, count: 2, meta: '' },
    ];
    const { onExecute } = renderReport({ spec: spec({ exportable: true }) });
    onExecute.mockResolvedValueOnce(ok({ items: boolRows }));
    submit();
    await waitFor(() => expect(screen.getByText('数据展示')).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: /导出 CSV/ }));
    await waitFor(() => expect(screen.getByText('导出成功')).toBeInTheDocument());
    const [, csvRows] = (exportToCSV as jest.Mock).mock.calls[
      (exportToCSV as jest.Mock).mock.calls.length - 1
    ] as [string, Array<Array<string | number | boolean | null>>];
    // column order: date/channel/serial/recharge/share/count/extra
    expect(csvRows[1][6]).toBe(true); // booleans pass through as-is (non-object -> direct return)
    expect(csvRows[2][1]).toBe(''); // empty string is not null/undefined -> returns the empty string as-is
  });
});

// ---------------------------------------------------------------------------
// judged as unreachable defensive branches (coverage abandoned):
// - ChartRenderer's empty-data branch (L132 falsy side / L134-142 'no data yet'):
// ChartRenderer only mounts inside the 'data display' card when data.length > 0, prop and
// guard read the same state, no render window can enter a chart with empty data;
// - handleQuery's !mainBinding (L184-192): with no binding the component early-returns at the render layer to the
// 'report binding incomplete' Result, the query form (including the submit button) does not mount;
// - handleExport's 'only CSV export is supported' (L264-271) and 'no data available for export'
// (L273-281): the export-Excel button only renders when onExport exists, the export button only renders
// inside cards with data.length > 0, both guards' inputs and button mounting share the same source,
// the buttons unmount together with the conditions on a hot-update rerender.
// ---------------------------------------------------------------------------
