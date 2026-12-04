/**
 * Function-registration warnings page unit test (coverage gap round:
 * Functions/Warnings/index.tsx 328 lines at 0% -> closeout).
 *
 * Locked contracts:
 * - Mount: URL param parsing (function_id/agent_id/code/limit) -> form prefill
 *   + loadData({functionId,agentId,code,limit}); the param-less state has the
 *   four keys undefined/100; a non-numeric limit (Number('abc')=NaN) falls
 *   back to 100 via `NaN || 100`;
 * - Query: syncUrl writes only truthy keys (clearing an empty Input -> the key
 *   stays out of the URL) -> history.replace `${pathname}?${query}`; an
 *   all-empty form -> the bare pathname (no '?'); then loadData;
 * - Refresh: only loadData(form.getFieldsValue()), URL untouched;
 * - Mark all read: markAllFunctionWarningsRead -> the "all marked read" toast
 *   + a re-fetch with the current form conditions;
 * - Clear: Popconfirm confirm -> deleteAllFunctionWarnings -> the "cleared"
 *   toast + a re-fetch;
 * - Inline mark-read: only unread rows render the button ->
 *   markFunctionWarningRead(key) -> a local setRows flip (no list re-fetch);
 *   read rows have no button;
 * - Inline delete: Popconfirm confirm -> deleteFunctionWarning(key) -> local
 *   row filtering (no list re-fetch);
 * - Column rendering: functionId/version/agentId empty-string '-' fallback,
 *   code orange Tag + empty-string '-', count verbatim, lastSeen
 *   formatDateTime('')='-' fallback, the message column;
 * - Scope linkage (the #34 family): a scopeKey change -> a re-fetch with the
 *   current form conditions (URL params consumed only on mount);
 * - Mount-failure arm: listFunctionWarnings reject -> the effect's
 *   .catch(() => setRows([])) yields an empty table without a blank page.
 *
 * Mock scope: services/api/functions five-function jest.mock; useScopeReload
 * returns a mutable mockScopeKey (rerender drives the linkage); @umijs/max
 * local defaultMessage mock (useLocation reads mockSearch, history.replace
 * captured for assertions); pro-components swaps only the PageContainer stub.
 *
 * Verified pitfalls (new antd6/RTL entries, two):
 * - RTL's within() returns a query API, not a DOM element -- a
 *   `within(pop).querySelector` is a direct TypeError; querySelector must run
 *   on the HTMLElement itself (the Popconfirm confirm-button anchor
 *   `pop.querySelector('.ant-btn-primary')`);
 * - row conditional rendering counts by field presence: a sparse row without a
 *   read field takes the `!record.read` true arm and renders "mark read" too
 *   -- button counts must be derived row by row from the fixtures, not by
 *   counting only explicitly-set rows.
 *
 * Status-quo locks / boundaries (honest list, no fabricated cases, no defense
 * branches deleted):
 * 1. loadData's `Array.isArray(res?.items)` right arm (line 66) -- the service
 *    normalization layer always returns
 *    `{items: FunctionRegistrationWarning[]}` (missing -> []); resolving {} /
 *    undefined would violate the return type and count as fabrication;
 *    registered. The lastSeen column's `formatDateTime(text ?? '')` ?? right
 *    arm (line 307) -- the column param is typed string; null/undefined would
 *    violate the type contract; the empty-string left arm is genuinely covered
 *    via the w3 sparse row.
 * 2. loadData is try/finally without catch -- the query/refresh/mark-all/
 *    clear/inline-action awaits rejecting become unhandled rejections (the
 *    existing convention across sibling pages); the only catch arm (the mount
 *    effect) is genuinely reached with a reject case; no fabricated reject
 *    scenarios elsewhere.
 * 3. markAll/deleteAll/markOne/deleteOne action rejections likewise (no
 *    catch), registered.
 * 4. The inline actions' setRows updater (prev.map/filter) arrow arms are
 *    locked via row rendering.
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import FunctionWarningsPage from '../index';
import {
  deleteAllFunctionWarnings,
  deleteFunctionWarning,
  listFunctionWarningFilterOptions,
  listFunctionWarnings,
  markAllFunctionWarningsRead,
  markFunctionWarningRead,
} from '@/services/api/functions';
import { formatDateTime } from '@/utils/format';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/functions', () => ({
  deleteAllFunctionWarnings: jest.fn(),
  deleteFunctionWarning: jest.fn(),
  listFunctionWarningFilterOptions: jest.fn(),
  listFunctionWarnings: jest.fn(),
  markAllFunctionWarningsRead: jest.fn(),
  markFunctionWarningRead: jest.fn(),
}));

// mutable scopeKey: rerender drives the #34-family linkage re-fetch.
// ServerOptionsSelect calls useScopeReload internally; the mock module must carry it.
const mockScope = { scope: { gameId: '', env: '' }, scopeKey: '::' };
jest.mock('@/hooks/useScopeReload', () => ({
  useScope: () => mockScope,
  useScopeReload: () => jest.fn(),
}));

const mockReplace = jest.fn();
let mockSearch = '';
jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => ({ formatMessage: (o: { defaultMessage?: string }) => o.defaultMessage ?? '' }),
  useLocation: () => ({ search: mockSearch, pathname: '/functions/warnings' }),
  history: { replace: (...args: unknown[]) => mockReplace(...args) },
}));

jest.mock('@ant-design/pro-components', () => ({
  PageContainer: ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
}));

const mList = listFunctionWarnings as jest.MockedFunction<typeof listFunctionWarnings>;
const mFilterOptions = listFunctionWarningFilterOptions as jest.MockedFunction<
  typeof listFunctionWarningFilterOptions
>;
const mMarkAll = markAllFunctionWarningsRead as jest.MockedFunction<
  typeof markAllFunctionWarningsRead
>;
const mMarkOne = markFunctionWarningRead as jest.MockedFunction<typeof markFunctionWarningRead>;
const mDelAll = deleteAllFunctionWarnings as jest.MockedFunction<typeof deleteAllFunctionWarnings>;
const mDelOne = deleteFunctionWarning as jest.MockedFunction<typeof deleteFunctionWarning>;

// three rows: full-field unread / read (no mark-read button) / sparse row (the whole empty-string fallback family)
const ROWS = [
  {
    key: 'w1',
    gameId: 'demo',
    env: 'prod',
    agentId: 'agent-1',
    functionId: 'examples.player.create',
    version: '1.2.0',
    code: 'invalid_version',
    message: 'version is not semver',
    count: 3,
    firstSeen: '2026-09-01T00:00:00Z',
    lastSeen: '2026-09-02T10:00:00Z',
  },
  {
    key: 'w2',
    gameId: '',
    env: '',
    agentId: 'agent-2',
    functionId: 'dup.fn',
    version: '2.0.0',
    code: 'duplicate_function',
    message: 'duplicate registered',
    count: 1,
    firstSeen: '',
    lastSeen: '2026-09-03T10:00:00Z',
    read: true,
  },
  {
    key: 'w3',
    gameId: '',
    env: '',
    agentId: '',
    functionId: '',
    version: '',
    code: '',
    message: 'sparse row',
    count: 0,
    firstSeen: '',
    lastSeen: '',
  },
];

function renderPage() {
  return render(
    <App>
      <FunctionWarningsPage />
    </App>,
  );
}

// #34: function ID/Agent ID switched from Input to ServerOptionsSelect (the antd6 Select) --
// the placeholder text collides with table cells (no getByText); locate via .ant-select-placeholder.
function selectPlaceholder(text: string): HTMLElement {
  const hit = Array.from(document.querySelectorAll<HTMLElement>('.ant-select-placeholder')).find(
    (el) => el.textContent === text,
  );
  expect(hit).toBeTruthy();
  return hit as HTMLElement;
}

/** Open the filter dropdown with the given placeholder and click the option whose display text matches (the count suffix keeps it clear of table text). */
async function chooseFilterOption(placeholder: string, optionText: string): Promise<void> {
  fireEvent.mouseDown(selectPlaceholder(placeholder));
  const dropdownOptions = () =>
    Array.from(
      document.querySelectorAll('.ant-select-dropdown .ant-select-item-option'),
    ) as HTMLElement[];
  await waitFor(() => {
    expect(dropdownOptions().some((el) => el.textContent === optionText)).toBe(true);
  });
  fireEvent.click(dropdownOptions().find((el) => el.textContent === optionText) as Element);
}

beforeEach(() => {
  jest.clearAllMocks();
  mockSearch = '';
  mockScope.scopeKey = '::';
  mList.mockResolvedValue({ items: ROWS });
  mFilterOptions.mockResolvedValue({
    functions: [
      { value: 'examples.player.create', count: 1 },
      { value: 'dup.fn', count: 1 },
    ],
    agents: [
      { value: 'agent-1', count: 1 },
      { value: 'agent-2', count: 1 },
    ],
  });
  mMarkAll.mockResolvedValue(undefined);
  mMarkOne.mockResolvedValue(undefined);
  mDelAll.mockResolvedValue(undefined);
  mDelOne.mockResolvedValue(undefined);
});

describe('函数注册告警 挂载与列表', () => {
  it('无参挂载：默认载荷四键缺省 + 列渲染矩阵 + 已读行无标为已读按钮', async () => {
    renderPage();
    await waitFor(() =>
      expect(mList).toHaveBeenCalledWith({
        functionId: undefined,
        agentId: undefined,
        code: undefined,
        limit: 100,
      }),
    );

    const table = document.querySelector('.ant-table') as HTMLElement;
    expect(within(table).getByText('examples.player.create')).toBeInTheDocument();
    expect(within(table).getByText('invalid_version').closest('.ant-tag')).toHaveClass(
      'ant-tag-orange',
    );
    expect(within(table).getByText('1.2.0')).toBeInTheDocument();
    expect(within(table).getByText('3')).toBeInTheDocument();
    expect(
      within(table).getAllByText(formatDateTime('2026-09-02T10:00:00Z')).length,
    ).toBeGreaterThan(0);
    expect(within(table).getByText('agent-1')).toBeInTheDocument();
    expect(within(table).getByText('version is not semver')).toBeInTheDocument();

    // the sparse row's empty-string fallbacks: functionId/version/agentId '-', code Tag '-', lastSeen '-'
    // ('-' cells unrelated to ProTable may match extra; assert the sparse row by count)
    expect(within(table).getAllByText('-').length).toBeGreaterThanOrEqual(5);

    // unread rows (w1 + the sparse w3) have "mark read"; the read row (w2) does not -- exactly 2
    expect(within(table).getAllByRole('button', { name: /标为已读/ })).toHaveLength(2);
    // every row has a delete button
    expect(within(table).getAllByRole('button', { name: /删\s*除/ })).toHaveLength(3);
  });

  it('深链挂载：四参解析预填表单 + 载荷透传；limit 非数字回落 100', async () => {
    mockSearch =
      '?function_id=examples.player.create&agent_id=agent-1&code=invalid_version&limit=50';
    renderPage();
    await waitFor(() =>
      expect(mList).toHaveBeenCalledWith({
        functionId: 'examples.player.create',
        agentId: 'agent-1',
        code: 'invalid_version',
        limit: 50,
      }),
    );
    // the Select has no input placeholder attribute; assert the prefilled value via the selector's display text
    // (after options load ServerOptionsSelect renders as the "value (count)" form)
    const selectTexts = Array.from(document.querySelectorAll('.ant-select')).map(
      (el) => el.textContent,
    );
    expect(selectTexts).toContain('examples.player.create (1)');
    expect(selectTexts).toContain('agent-1 (1)');
    expect((screen.getByPlaceholderText('invalid_version') as HTMLInputElement).value).toBe(
      'invalid_version',
    );
    expect((screen.getByRole('spinbutton') as HTMLInputElement).value).toBe('50');
  });

  it('limit 非数字深链：Number(NaN) || 100 回落', async () => {
    mockSearch = '?limit=abc';
    renderPage();
    await waitFor(() =>
      expect(mList).toHaveBeenLastCalledWith({
        functionId: undefined,
        agentId: undefined,
        code: undefined,
        limit: 100,
      }),
    );
  });

  it('挂载失败翼：reject → .catch 兜底空表，不白屏', async () => {
    mList.mockRejectedValueOnce(new Error('down'));
    renderPage();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(1));
    const table = document.querySelector('.ant-table') as HTMLElement;
    await waitFor(() =>
      expect(within(table).queryByText('examples.player.create')).not.toBeInTheDocument(),
    );
    expect(screen.getByText('规则说明')).toBeInTheDocument();
  });
});

describe('函数注册告警 查询与 URL 同步', () => {
  it('查询主链：四键全填 → replace 带全参 URL + loadData 透传', async () => {
    renderPage();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(1));

    await chooseFilterOption('examples.player.create', 'examples.player.create (1)');
    await chooseFilterOption('agent-1', 'agent-1 (1)');
    fireEvent.change(screen.getByPlaceholderText('invalid_version'), {
      target: { value: 'duplicate_function' },
    });
    fireEvent.change(screen.getByRole('spinbutton'), { target: { value: '20' } });
    fireEvent.click(screen.getByRole('button', { name: /查\s*询/ }));

    await waitFor(() =>
      expect(mockReplace).toHaveBeenCalledWith(
        '/functions/warnings?function_id=examples.player.create&agent_id=agent-1&code=duplicate_function&limit=20',
      ),
    );
    await waitFor(() =>
      expect(mList).toHaveBeenLastCalledWith({
        functionId: 'examples.player.create',
        agentId: 'agent-1',
        code: 'duplicate_function',
        limit: 20,
      }),
    );
  });

  it('空值键不进 URL：清除输入 → 全空表单 replace 裸 pathname（无 ?）', async () => {
    mockSearch = '?function_id=stale.fn&limit=7';
    renderPage();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(1));

    // clear the prefilled function filter (the antd6 clear handle span.ant-select-clear, visible after hover) + clear limit
    const fnSelect = Array.from(document.querySelectorAll('.ant-select')).find(
      (el) => el.textContent === 'stale.fn',
    );
    expect(fnSelect).toBeTruthy();
    fireEvent.mouseEnter(fnSelect as Element);
    const clearBtn = await waitFor(() => {
      const el = (fnSelect as Element).querySelector('.ant-select-clear');
      expect(el).toBeTruthy();
      return el as Element;
    });
    fireEvent.click(clearBtn);
    fireEvent.change(screen.getByRole('spinbutton'), { target: { value: '' } });
    fireEvent.click(screen.getByRole('button', { name: /查\s*询/ }));

    await waitFor(() => expect(mockReplace).toHaveBeenCalledWith('/functions/warnings'));
    // empty strings/undefined all fall through ||: undefined / 100
    await waitFor(() =>
      expect(mList).toHaveBeenLastCalledWith({
        functionId: undefined,
        agentId: undefined,
        code: undefined,
        limit: 100,
      }),
    );
  });

  it('刷新：仅重拉不动 URL', async () => {
    renderPage();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: /刷\s*新/ }));
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
    expect(mockReplace).not.toHaveBeenCalled();
  });
});

describe('函数注册告警 行内与批量动作', () => {
  it('行内标为已读：markOne(key) + 本地翻转不重拉；已读按钮随之消失', async () => {
    renderPage();
    const table = document.querySelector('.ant-table') as HTMLElement;
    const row = (await within(table).findByText('examples.player.create')).closest(
      'tr',
    ) as HTMLElement;
    const btn = within(row).getByRole('button', { name: /标为已读/ });

    fireEvent.click(btn);
    await waitFor(() => expect(mMarkOne).toHaveBeenCalledWith('w1'));
    // local flip: the w1 row's button disappears (the sparse w3 stays unread, button kept); the list is not re-fetched
    await waitFor(() =>
      expect(within(row).queryByRole('button', { name: /标为已读/ })).not.toBeInTheDocument(),
    );
    expect(mList).toHaveBeenCalledTimes(1);
    expect(within(table).getByText('examples.player.create')).toBeInTheDocument();
    expect(within(table).getAllByRole('button', { name: /标为已读/ })).toHaveLength(1);
  });

  it('行内删除：Popconfirm 确认 → deleteOne(key) + 本地行消失不重拉', async () => {
    renderPage();
    const table = document.querySelector('.ant-table') as HTMLElement;
    const row = (await within(table).findByText('dup.fn')).closest('tr') as HTMLElement;

    fireEvent.click(within(row).getByRole('button', { name: /删\s*除/ }));
    const confirm = await waitFor(() => {
      const pop = Array.from(document.querySelectorAll('.ant-popover')).find(
        (p) => !p.className.includes('ant-popover-hidden'),
      ) as HTMLElement;
      expect(pop).not.toBeUndefined();
      return pop.querySelector('.ant-btn-primary') as HTMLElement;
    });
    fireEvent.click(confirm);

    await waitFor(() => expect(mDelOne).toHaveBeenCalledWith('w2'));
    await waitFor(() => expect(within(table).queryByText('dup.fn')).not.toBeInTheDocument());
    expect(mList).toHaveBeenCalledTimes(1);
  });

  it('全部已读：markAll → toast 已全部标为已读 + 以当前表单条件重拉', async () => {
    renderPage();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(1));
    // preset a filter value and assert the re-fetch reuses the form conditions
    fireEvent.change(screen.getByPlaceholderText('invalid_version'), {
      target: { value: 'invalid_version' },
    });

    fireEvent.click(screen.getByRole('button', { name: /全部已读/ }));
    await waitFor(() => expect(mMarkAll).toHaveBeenCalledTimes(1));
    expect(await screen.findByText('已全部标为已读')).toBeInTheDocument();
    await waitFor(() =>
      expect(mList).toHaveBeenLastCalledWith({
        functionId: undefined,
        agentId: undefined,
        code: 'invalid_version',
        limit: 100,
      }),
    );
  });

  it('清空：Popconfirm 确认 → deleteAll → toast 已清空 + 重拉', async () => {
    renderPage();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole('button', { name: /清\s*空/ }));
    const confirm = await waitFor(() => {
      const pop = Array.from(document.querySelectorAll('.ant-popover')).find(
        (p) => !p.className.includes('ant-popover-hidden'),
      ) as HTMLElement;
      expect(pop).not.toBeUndefined();
      return pop.querySelector('.ant-btn-primary') as HTMLElement;
    });
    fireEvent.click(confirm);

    await waitFor(() => expect(mDelAll).toHaveBeenCalledTimes(1));
    expect(await screen.findByText('已清空')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
  });
});

describe('函数注册告警 scope 联动（#34 族）', () => {
  it('scopeKey 变化 → 以当前表单条件重拉（URL 参数不重复消费）', async () => {
    mockSearch = '?code=invalid_version';
    const { rerender } = renderPage();
    await waitFor(() =>
      expect(mList).toHaveBeenLastCalledWith({
        functionId: undefined,
        agentId: undefined,
        code: 'invalid_version',
        limit: 100,
      }),
    );

    mockScope.scopeKey = 'demo:prod';
    rerender(
      <App>
        <FunctionWarningsPage />
      </App>,
    );
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
    expect(mList).toHaveBeenLastCalledWith({
      functionId: undefined,
      agentId: undefined,
      code: 'invalid_version',
      limit: 100,
    });
  });
});
