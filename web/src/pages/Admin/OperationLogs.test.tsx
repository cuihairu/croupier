import React from 'react';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import type { Dayjs } from 'dayjs';
import type { JSONValue } from '@/types/dashboard';
import OperationLogsPage from './OperationLogs';
import { listAudit } from '@/services/api';
import type { AuditEvent } from '@/services/api';
import { setScope } from '@/stores/scope';
import { exportToCSV } from '@/utils/export';

jest.mock('@/services/api', () => ({
  listAudit: jest.fn(),
  // the measured property "uniqueness" also wipes out the tested nature.
  // the heavy DOM suite hits the default 5s case budget under coverage-instrumentation load
  auditRowKey: jest.requireActual('@/services/api/audit').auditRowKey,
}));
jest.mock('@/utils/export', () => ({ exportToCSV: jest.fn() }));
jest.mock('@/utils/format', () => ({ formatDateTime: (t: string) => `T:${t}` }));

// (always green when isolated), relaxed the same way as the Ops/Jobs heavy suites
// the RangePicker's jsdom showTime panel interaction is extremely unreliable, so it is replaced with a controlled stub
jest.setTimeout(20000);

// the ProTable stub:
jest.mock('antd', () => {
  const actual = jest.requireActual('antd');
  type RangeChange = (dates: [Dayjs | null, Dayjs | null] | null) => void;
  const asDay = (iso: string) => ({ toISOString: () => iso }) as unknown as Dayjs;
  const RangePickerStub = (props: { value?: unknown; onChange?: RangeChange }) => (
    <div data-testid="range-stub">
      <button
        data-testid="range-full"
        onClick={() =>
          props.onChange?.([asDay('2024-06-01T08:00:00.000Z'), asDay('2024-06-02T09:30:00.000Z')])
        }
      />
      <button
        data-testid="range-start-only"
        onClick={() => props.onChange?.([asDay('2024-06-01T08:00:00.000Z'), null])}
      />
    </div>
  );
  return { ...actual, DatePicker: { RangePicker: RangePickerStub } };
});

// - on mount, like real ProTable, fires one request with {current,pageSize,...params};
// - exposes fire-empty / fire-params buttons that call request directly with the controlled params (covering the params-default branch);
// - renders columns using the data returned by the last request (the execution-column render callback);
// - exposes ref-full / ref-partial / ref-clear controls over the shape of actionRef.current,
// and renders the recorded setPageInfo/reload calls as ref-calls text for assertions.
// simulate the real ProTable's first request only on mount
jest.mock('@ant-design/pro-components', () => {
  const actual = jest.requireActual('antd') && jest.requireActual('@ant-design/pro-components');
  const React = require('react') as typeof import('react');

  type StubColumn = {
    title?: React.ReactNode;
    dataIndex?: string | string[];
    render?: (value: unknown, record: unknown, index: number) => React.ReactNode;
  };
  type StubRequestResult = { data?: unknown[]; total?: number; success?: boolean };
  type StubAction = {
    setPageInfo?: (info: Record<string, unknown>) => void;
    reload?: () => void;
  };
  type StubProps = {
    actionRef?: { current?: StubAction | undefined };
    rowKey?: (r: unknown) => string;
    columns?: StubColumn[];
    params?: Record<string, unknown>;
    request?: (args: Record<string, unknown>) => Promise<StubRequestResult>;
  };

  const cellValue = (row: unknown, dataIndex?: string | string[]): unknown => {
    if (!dataIndex) return row;
    const path = Array.isArray(dataIndex) ? dataIndex : [dataIndex];
    let cur: unknown = row;
    for (const seg of path) {
      if (cur && typeof cur === 'object' && seg in (cur as Record<string, unknown>)) {
        cur = (cur as Record<string, unknown>)[seg];
      } else {
        return undefined;
      }
    }
    return cur;
  };

  const ProTableStub: React.FC<StubProps> = (props) => {
    const [rows, setRows] = React.useState<unknown[]>([]);
    const [refCalls, setRefCalls] = React.useState<string[]>([]);

    const fire = (args: Record<string, unknown>) => {
      void props.request?.(args).then((res: StubRequestResult) => {
        setRows(res?.data || []);
      });
    };

    React.useEffect(() => {
      fire({ current: 1, pageSize: 20, ...(props.params || {}) });
      // rowKey may be a function or a field-name string (antd supports both).
      // eslint-disable-next-line react-hooks/exhaustive-deps
    }, []);

    const assignRef = (mode: 'full' | 'partial' | 'clear') => {
      if (!props.actionRef) return;
      if (mode === 'full') {
        props.actionRef.current = {
          setPageInfo: (info: Record<string, unknown>) =>
            setRefCalls((c) => [...c, `setPageInfo:${JSON.stringify(info)}`]),
          reload: () => setRefCalls((c) => [...c, 'reload']),
        };
      } else if (mode === 'partial') {
        props.actionRef.current = {
          reload: () => setRefCalls((c) => [...c, 'reload']),
        };
      } else {
        props.actionRef.current = undefined;
      }
    };

    return (
      <div data-testid="protable-stub">
        <button data-testid="fire-empty" onClick={() => fire({})}>
          fire-empty
        </button>
        <button
          data-testid="fire-params"
          onClick={() => fire({ current: 2, pageSize: 50, ...(props.params || {}) })}
        >
          fire-params
        </button>
        <button data-testid="ref-full" onClick={() => assignRef('full')}>
          ref-full
        </button>
        <button data-testid="ref-partial" onClick={() => assignRef('partial')}>
          ref-partial
        </button>
        <button data-testid="ref-clear" onClick={() => assignRef('clear')}>
          ref-clear
        </button>
        <div data-testid="ref-calls">{refCalls.join('|')}</div>
        {rows.map((row, i: number) => (
          <div
            data-testid="stub-row"
            data-row-key={
              // this page uses the string `__rowKey` — the row key is settled inside request
              // and does not take the rowKey callback's index fallback (antd 6 has deprecated that parameter,
              // see BUG-011 in docs/BUGS.md).
              // meta entirely absent: covers meta?. and the || '' fallback
              typeof props.rowKey === 'function'
                ? props.rowKey(row)
                : props.rowKey
                  ? (row as Record<string, unknown>)[props.rowKey]
                  : String(i)
            }
            key={
              typeof props.rowKey === 'function'
                ? props.rowKey(row)
                : props.rowKey
                  ? String((row as Record<string, unknown>)[props.rowKey] ?? i)
                  : String(i)
            }
          >
            {(props.columns || []).map((col: StubColumn, ci: number) => (
              <span data-testid="stub-cell" key={ci}>
                {col.render
                  ? col.render(cellValue(row, col.dataIndex), row, i)
                  : String(cellValue(row, col.dataIndex) ?? '')}
              </span>
            ))}
          </div>
        ))}
      </div>
    );
  };

  return { ...actual, ProTable: ProTableStub };
});

const mockedListAudit = listAudit as jest.Mock;
const mockedExport = exportToCSV as jest.Mock;

const DEFAULT_KINDS = [
  'invoke',
  'start_job',
  'cancel_job',
  'assignments.update',
  'user_create',
  'user_update',
  'user_delete',
  'user_set_password',
  'user_set_games',
  'message_send',
  'message_broadcast',
  'approval_approve',
  'approval_reject',
  'support.ticketCreate',
  'support.ticketUpdate',
  'support.ticketDelete',
  'support.ticketComment',
  'support.ticketTransition',
];

const mkRow = (i: number, over: Partial<AuditEvent>): AuditEvent => ({
  id: `audit_${i}_y`,
  time: '2024-06-01T10:00:00Z',
  kind: 'invoke',
  actor: `admin-${i}`,
  target: `fn-${i}`,
  meta: {},
  hash: `h-${i}`,
  prev: '',
  ...over,
});

const opRows: AuditEvent[] = [
  mkRow(0, {
    kind: 'invoke',
    meta: {
      ip: '10.0.0.1',
      ipRegion: '本地',
      gameId: 'game-1',
      env: 'prod',
      traceId: 'tr-1',
    },
  }),
  mkRow(1, { kind: 'start_job', meta: { ip: '10.0.0.2', ipRegion: '局域网' } }),
  mkRow(2, { kind: 'cancel_job', meta: { ip: '10.0.0.3', ipRegion: '中国 北京' } }),
  mkRow(3, { kind: 'message_send', meta: { ip: '10.0.0.4', ipRegion: '' } }),
  // time absent: covers row.time ?? ''
  mkRow(4, { meta: undefined as unknown as Record<string, JSONValue> }),
  // the filter area's kind label: the table body renders plain text, so anchor via the ant-tag class to the filter area
  mkRow(5, { time: undefined as unknown as string }),
];

/** the product of the column render callback */
const kindTag = (name: string): HTMLElement => {
  const els = screen.getAllByText(name).filter((el) => el.classList.contains('ant-tag'));
  expect(els.length).toBeGreaterThanOrEqual(1);
  return els[0];
};

describe('OperationLogsPage 操作日志', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    window.history.replaceState(null, '', '/');
    mockedListAudit.mockResolvedValue({
      events: opRows,
      total: opRows.length,
      page: 1,
      pageSize: 20,
    });
  });

  afterEach(() => {
    window.history.replaceState(null, '', '/');
  });

  it('初始挂载：默认类型全集、无筛选、无时间范围', async () => {
    const { container } = render(<OperationLogsPage />);
    await waitFor(() => expect(mockedListAudit).toHaveBeenCalledTimes(1));
    expect(mockedListAudit).toHaveBeenCalledWith({
      page: 1,
      size: 20,
      kinds: DEFAULT_KINDS.join(','),
    });
    await waitFor(() =>
      expect(container.querySelectorAll('[data-testid="stub-row"]')).toHaveLength(opRows.length),
    );
    // remove one
    expect(screen.getAllByText('本地').length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText('局域网').length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText('中国 北京').length).toBeGreaterThanOrEqual(1);
    const stub = container.querySelector('[data-testid="protable-stub"]') as HTMLElement;
    expect(within(stub).getAllByText('-').length).toBeGreaterThanOrEqual(2);
    expect(screen.getByText('T:')).toBeTruthy();
  });

  it('URL actor 预填进入请求参数', async () => {
    window.history.replaceState(null, '', '/admin/operation-logs?actor=bob');
    render(<OperationLogsPage />);
    await waitFor(() => expect(mockedListAudit).toHaveBeenCalledTimes(1));
    expect(mockedListAudit).toHaveBeenCalledWith({
      page: 1,
      size: 20,
      actor: 'bob',
      kinds: DEFAULT_KINDS.join(','),
    });
    expect((screen.getByPlaceholderText('操作者') as HTMLInputElement).value).toBe('bob');
  });

  it('URL kind 预填聚焦单事件类型（Approvals 审计跳转入口）', async () => {
    window.history.replaceState(null, '', '/admin/operation-logs?kind=approval_approve');
    render(<OperationLogsPage />);
    await waitFor(() => expect(mockedListAudit).toHaveBeenCalledTimes(1));
    expect(mockedListAudit).toHaveBeenCalledWith({
      page: 1,
      size: 20,
      kinds: 'approval_approve',
    });
  });

  it('筛选输入（actor/ip/gameId/env）+ 分页参数透传', async () => {
    render(<OperationLogsPage />);
    await waitFor(() => expect(mockedListAudit).toHaveBeenCalledTimes(1));

    fireEvent.change(screen.getByPlaceholderText('操作者'), { target: { value: 'alice' } });
    fireEvent.change(screen.getByPlaceholderText('IP'), { target: { value: '10.1.1.1' } });
    fireEvent.change(screen.getByPlaceholderText('游戏'), { target: { value: 'game-x' } });
    fireEvent.change(screen.getByPlaceholderText('环境'), { target: { value: 'prod' } });

    fireEvent.click(screen.getByTestId('fire-params'));
    await waitFor(() => expect(mockedListAudit).toHaveBeenCalledTimes(2));
    expect(mockedListAudit).toHaveBeenLastCalledWith({
      page: 2,
      size: 50,
      actor: 'alice',
      ip: '10.1.1.1',
      gameId: 'game-x',
      env: 'prod',
      kinds: DEFAULT_KINDS.join(','),
    });
  });

  it('request 入参缺省：current/pageSize/kinds/timeRange 回落默认', async () => {
    render(<OperationLogsPage />);
    await waitFor(() => expect(mockedListAudit).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByTestId('fire-empty'));
    await waitFor(() => expect(mockedListAudit).toHaveBeenCalledTimes(2));
    expect(mockedListAudit).toHaveBeenLastCalledWith({
      page: 1,
      size: 20,
      kinds: DEFAULT_KINDS.join(','),
    });
  });

  it('时间范围：起止完整 / 仅有起始', async () => {
    render(<OperationLogsPage />);
    await waitFor(() => expect(mockedListAudit).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByTestId('range-full'));
    fireEvent.click(screen.getByTestId('fire-params'));
    await waitFor(() => expect(mockedListAudit).toHaveBeenCalledTimes(2));
    expect(mockedListAudit).toHaveBeenLastCalledWith(
      expect.objectContaining({
        start: '2024-06-01T08:00:00.000Z',
        end: '2024-06-02T09:30:00.000Z',
      }),
    );

    fireEvent.click(screen.getByTestId('range-start-only'));
    fireEvent.click(screen.getByTestId('fire-params'));
    await waitFor(() => expect(mockedListAudit).toHaveBeenCalledTimes(3));
    expect(mockedListAudit).toHaveBeenLastCalledWith(
      expect.objectContaining({ start: '2024-06-01T08:00:00.000Z' }),
    );
    expect(mockedListAudit.mock.calls[2][0]).not.toHaveProperty('end');
  });

  it('kind 标签点选：移除/加回/全部清空回落默认全集', async () => {
    render(<OperationLogsPage />);
    await waitFor(() => expect(mockedListAudit).toHaveBeenCalledTimes(1));

    // kinds changes only enter params, they do not auto-trigger
    fireEvent.click(kindTag('invoke'));
    expect(mockedListAudit).toHaveBeenCalledTimes(1); // add one back (appended at the end, order differs from the original)
    fireEvent.click(screen.getByTestId('fire-params'));
    await waitFor(() => expect(mockedListAudit).toHaveBeenCalledTimes(2));
    expect(mockedListAudit).toHaveBeenLastCalledWith(
      expect.objectContaining({ kinds: DEFAULT_KINDS.slice(1).join(',') }),
    );

    // clear all -> fall back to defaultKinds (the length===0 branch)
    fireEvent.click(kindTag('invoke'));
    fireEvent.click(screen.getByTestId('fire-params'));
    await waitFor(() => expect(mockedListAudit).toHaveBeenCalledTimes(3));
    expect(mockedListAudit).toHaveBeenLastCalledWith(
      expect.objectContaining({ kinds: [...DEFAULT_KINDS.slice(1), 'invoke'].join(',') }),
    );

    // actionRef.current complete: both setPageInfo and reload are called
    for (const k of DEFAULT_KINDS) {
      fireEvent.click(kindTag(k));
    }
    fireEvent.click(screen.getByTestId('fire-params'));
    await waitFor(() => expect(mockedListAudit).toHaveBeenCalledTimes(4));
    expect(mockedListAudit).toHaveBeenLastCalledWith(
      expect.objectContaining({ kinds: DEFAULT_KINDS.join(',') }),
    );
  });

  it('listAudit 失败：静默返回空数据（success:false）', async () => {
    mockedListAudit.mockRejectedValue(new Error('boom'));
    const { container } = render(<OperationLogsPage />);
    await waitFor(() => expect(mockedListAudit).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByTestId('fire-params'));
    await waitFor(() => expect(mockedListAudit).toHaveBeenCalledTimes(2));
    await waitFor(() =>
      expect(container.querySelectorAll('[data-testid="stub-row"]')).toHaveLength(0),
    );
  });

  it('events/total 缺省：events→[]、total→0', async () => {
    mockedListAudit.mockResolvedValue({
      events: undefined as unknown as AuditEvent[],
      total: undefined as unknown as number,
      page: 1,
      pageSize: 20,
    });
    const { container } = render(<OperationLogsPage />);
    await waitFor(() => expect(mockedListAudit).toHaveBeenCalledTimes(1));
    await waitFor(() =>
      expect(container.querySelectorAll('[data-testid="stub-row"]')).toHaveLength(0),
    );
  });

  it('查询按钮：actionRef 完整形态（setPageInfo+reload）与残缺/空形态', async () => {
    const { container } = render(<OperationLogsPage />);
    await waitFor(() => expect(mockedListAudit).toHaveBeenCalledTimes(1));
    const refCalls = () =>
      (container.querySelector('[data-testid="ref-calls"]') as HTMLElement).textContent || '';

    // actionRef.current incomplete (no setPageInfo): the optional chain short-circuits, only reload
    fireEvent.click(screen.getByTestId('ref-full'));
    fireEvent.click(screen.getByRole('button', { name: /查\s*询/ }));
    await waitFor(() => expect(refCalls()).toBe('setPageInfo:{"current":1}|reload'));

    // actionRef.current empty: whole short-circuit, no new calls
    fireEvent.click(screen.getByTestId('ref-partial'));
    fireEvent.click(screen.getByRole('button', { name: /查\s*询/ }));
    await waitFor(() => expect(refCalls()).toBe('setPageInfo:{"current":1}|reload|reload'));

    // export maps over the full rows (new Date(e.time).toISOString()), dropping rows with no time
    fireEvent.click(screen.getByTestId('ref-clear'));
    fireEvent.click(screen.getByRole('button', { name: /查\s*询/ }));
    await waitFor(() => expect(refCalls()).toBe('setPageInfo:{"current":1}|reload|reload'));
  });

  it('导出 CSV：表头 + 最近一次成功请求的行映射', async () => {
    // #16: the filter has three rows — the input row (fills the 24-grid) / the action-button row / the type-Tag row.
    const exportRows = opRows.filter((r) => r.time);
    mockedListAudit.mockResolvedValue({
      events: exportRows,
      total: exportRows.length,
      page: 1,
      pageSize: 20,
    });
    render(<OperationLogsPage />);
    await waitFor(() => expect(screen.getAllByText('本地').length).toBeGreaterThanOrEqual(1));
    fireEvent.click(screen.getByRole('button', { name: '导出 CSV' }));
    expect(mockedExport).toHaveBeenCalledTimes(1);
    expect(mockedExport).toHaveBeenCalledWith('operation_logs.csv', [
      ['time', 'kind', 'actor', 'target', 'ip', 'region', 'game_id', 'env', 'trace_id'],
      [
        '2024-06-01T10:00:00.000Z',
        'invoke',
        'admin-0',
        'fn-0',
        '10.0.0.1',
        '本地',
        'game-1',
        'prod',
        'tr-1',
      ],
      [
        '2024-06-01T10:00:00.000Z',
        'start_job',
        'admin-1',
        'fn-1',
        '10.0.0.2',
        '局域网',
        '',
        '',
        '',
      ],
      [
        '2024-06-01T10:00:00.000Z',
        'cancel_job',
        'admin-2',
        'fn-2',
        '10.0.0.3',
        '中国 北京',
        '',
        '',
        '',
      ],
      ['2024-06-01T10:00:00.000Z', 'message_send', 'admin-3', 'fn-3', '10.0.0.4', '', '', '', ''],
      ['2024-06-01T10:00:00.000Z', 'invoke', 'admin-4', 'fn-4', '', '', '', '', ''],
    ]);
  });

  it('导出 CSV：请求失败/未成功前仅表头（rows 空数组兜底）', async () => {
    mockedListAudit.mockRejectedValue(new Error('boom'));
    render(<OperationLogsPage />);
    await waitFor(() => expect(mockedListAudit).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByRole('button', { name: '导出 CSV' }));
    expect(mockedExport).toHaveBeenCalledWith('operation_logs.csv', [
      ['time', 'kind', 'actor', 'target', 'ip', 'region', 'game_id', 'env', 'trace_id'],
    ]);
  });

  // the old assertion was a two-row structure of "input + button in the same row", with the button squeezed at the tail of the input row.
  // row 1: operator / IP / game / environment / time (input controls only)
  it('过滤控件分三行：输入 / 按钮 / 类型', async () => {
    const { container } = render(<OperationLogsPage />);
    await waitFor(() => expect(mockedListAudit).toHaveBeenCalledTimes(1));

    const filterRoot = container.querySelector('[data-testid="operation-log-filters"]');
    expect(filterRoot).toBeTruthy();
    const rows = filterRoot!.querySelectorAll(':scope > .ant-row');
    expect(rows.length).toBe(3);

    // the inline row contains no action buttons (the RangePicker test stub is itself a button; excluding by role would misreport)
    expect(rows[0].querySelector('input[placeholder="操作者"]')).toBeTruthy();
    expect(rows[0].querySelector('input[placeholder="IP"]')).toBeTruthy();
    expect(rows[0].querySelector('input[placeholder="游戏"]')).toBeTruthy();
    expect(rows[0].querySelector('input[placeholder="环境"]')).toBeTruthy();
    expect(rows[0].querySelector('[data-testid="range-stub"]')).toBeTruthy();
    // row 2: query / export buttons, no input box
    expect(within(rows[0] as HTMLElement).queryByRole('button', { name: /查\s*询/ })).toBeNull();
    expect(within(rows[0] as HTMLElement).queryByRole('button', { name: '导出 CSV' })).toBeNull();

    // row 3: the type-Tag group (with the "type:" label), no input box
    expect(within(rows[1] as HTMLElement).getByRole('button', { name: /查\s*询/ })).toBeTruthy();
    expect(within(rows[1] as HTMLElement).getByRole('button', { name: '导出 CSV' })).toBeTruthy();
    expect(rows[1].querySelector('input[placeholder="操作者"]')).toBeNull();

    // #43: the game/environment filter links to the global scope — after the top bar switches game/environment, this page's
    expect(rows[2].textContent).toContain('类型');
    expect(rows[2].querySelector('input[placeholder="操作者"]')).toBeNull();
    expect(rows[2].querySelectorAll('.ant-tag').length).toBeGreaterThanOrEqual(3);
  });
});

// self-owned filter and the list must follow (the same-family operation-logs-page form of the "selected but not refreshed" #32/#35/#38 problems).
// store is a module-level singleton: explicitly clear it (under merge semantics an empty object does not clear old values)
describe('OperationLogsPage 全局 scope 联动', () => {
  // the user first hand-types an override
  const resetScope = () => setScope({ gameId: undefined, env: undefined });

  beforeEach(() => {
    jest.clearAllMocks();
    window.history.replaceState(null, '', '/');
    resetScope();
    mockedListAudit.mockResolvedValue({
      events: opRows,
      total: opRows.length,
      page: 1,
      pageSize: 20,
    });
  });

  afterEach(resetScope);

  it('挂载时全局 scope 预填游戏/环境过滤并进入首拉参数', async () => {
    setScope({ gameId: 'game-a', env: 'prod' });
    render(<OperationLogsPage />);
    await waitFor(() => expect(mockedListAudit).toHaveBeenCalledTimes(1));
    expect(mockedListAudit).toHaveBeenCalledWith({
      page: 1,
      size: 20,
      gameId: 'game-a',
      env: 'prod',
      kinds: DEFAULT_KINDS.join(','),
    });
    expect((screen.getByPlaceholderText('游戏') as HTMLInputElement).value).toBe('game-a');
    expect((screen.getByPlaceholderText('环境') as HTMLInputElement).value).toBe('prod');
  });

  it('切全局 scope：同步覆盖手输过滤值，重查带新 scope', async () => {
    render(<OperationLogsPage />);
    await waitFor(() => expect(mockedListAudit).toHaveBeenCalledTimes(1));

    // the top bar switches game/environment -> setScope broadcasts
    fireEvent.change(screen.getByPlaceholderText('游戏'), { target: { value: 'manual' } });
    expect((screen.getByPlaceholderText('游戏') as HTMLInputElement).value).toBe('manual');

    // the top bar switches game/environment -> setScope broadcasts
    act(() => {
      setScope({ gameId: 'game-b', env: 'staging' });
    });
    expect((screen.getByPlaceholderText('游戏') as HTMLInputElement).value).toBe('game-b');
    expect((screen.getByPlaceholderText('环境') as HTMLInputElement).value).toBe('staging');

    fireEvent.click(screen.getByTestId('fire-params'));
    await waitFor(() => expect(mockedListAudit).toHaveBeenCalledTimes(2));
    expect(mockedListAudit).toHaveBeenLastCalledWith(
      expect.objectContaining({ gameId: 'game-b', env: 'staging' }),
    );
  });

  it('scope 清空（切回全部）：输入清空，重查不带 gameId/env', async () => {
    setScope({ gameId: 'game-a', env: 'prod' });
    render(<OperationLogsPage />);
    await waitFor(() => expect(mockedListAudit).toHaveBeenCalledTimes(1));

    act(() => {
      setScope({ gameId: undefined, env: undefined });
    });
    expect((screen.getByPlaceholderText('游戏') as HTMLInputElement).value).toBe('');
    expect((screen.getByPlaceholderText('环境') as HTMLInputElement).value).toBe('');

    fireEvent.click(screen.getByTestId('fire-params'));
    await waitFor(() => expect(mockedListAudit).toHaveBeenCalledTimes(2));
    const call = mockedListAudit.mock.calls[1][0] as Record<string, unknown>;
    expect(call).not.toHaveProperty('gameId');
    expect(call).not.toHaveProperty('env');
  });
});
