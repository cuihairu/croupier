/** T9 in-editor binding drawer coverage:
 * 1. unboundFunctionIdForOperation aligns character for character with the
 *    server's deterministic mapping (drift lock:
 *    internal/function/openapi.DeriveFunctionID +
 *    internal/api/openapi.unboundFunctionID);
 * 2. decideBindOutcome: a same-name refresh (the contract flipped in place) /
 *    a different-name swap (switching the component reference);
 * 3. opening the drawer: a single provenance hit -> source/operation prefill
 *    (with method/path tags); function candidates = bound descriptors +
 *    runtime-provider-only (unbound materials and duplicates excluded);
 * 4. saving the binding: bindOpenAPISourceProvider args (bindingId defaults to
 *    operationId) -> the onBound callback -> onClose;
 * 5. saving with no function selected -> blocked with a warning (no request);
 * 6. provenance failure: warning + saving possible after manually picking
 *    source/operation. */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import BindingDrawer, { decideBindOutcome } from '../BindingDrawer';
import { unboundFunctionIdForOperation } from '../unboundTrace';
import {
  bindOpenAPISourceProvider,
  getOpenAPISource,
  listOpenAPISources,
  listRuntimeSources,
  type OpenAPISourceOperation,
  type OpenAPISourceSummary,
  type RuntimeProviderItem,
} from '@/services/api/openapi';
import type { FunctionDescriptor } from '@/services/api/functions';

jest.mock('@/services/api/openapi', () => ({
  __esModule: true,
  bindOpenAPISourceProvider: jest.fn(),
  getOpenAPISource: jest.fn(),
  listOpenAPISources: jest.fn(),
  listRuntimeSources: jest.fn(),
}));

const mockedBind = bindOpenAPISourceProvider as unknown as jest.Mock;
const mockedGetSource = getOpenAPISource as unknown as jest.Mock;
const mockedListSources = listOpenAPISources as unknown as jest.Mock;
const mockedListRuntime = listRuntimeSources as unknown as jest.Mock;

const op = (extra: Partial<OpenAPISourceOperation>): OpenAPISourceOperation => ({
  operationId: 'listPlayers',
  method: 'get',
  path: '/players',
  approval: { required: false },
  bound: false,
  ...extra,
});
const summary = (sourceId: string, name: string): OpenAPISourceSummary =>
  ({
    sourceId,
    name,
    revision: 1,
    format: 'json',
    openapiVersion: '3.0.3',
    contentHash: 'h',
    operationCount: 1,
    diagnosticCount: 0,
    createdAt: '2026-09-15T00:00:00Z',
    updatedAt: '2026-09-15T00:00:00Z',
  }) as OpenAPISourceSummary;
const runtimeProvider = (): RuntimeProviderItem => ({
  providerId: 'provider:ops',
  name: 'ops',
  agentId: 'agent-1',
  gameId: 'demo',
  env: 'dev',
  functionCount: 1,
  functions: ['runtime.only'],
  lastSeenUnix: 0,
});

const allFns: FunctionDescriptor[] = [
  { id: 'players.list', executionState: 'bound' },
  { id: 'listplayers', executionState: 'unbound' },
];

function renderDrawer(props?: { functionId?: string; fns?: FunctionDescriptor[] }) {
  const onClose = jest.fn();
  const onBound = jest.fn();
  render(
    <App>
      <BindingDrawer
        open
        functionId={props?.functionId ?? 'listplayers'}
        allFns={props?.fns ?? allFns}
        onClose={onClose}
        onBound={onBound}
      />
    </App>,
  );
  return { onClose, onBound };
}

/** Open the n-th Select and click the option text. An option's label renders
 *  two elements in the dropdown (an empty className + option-content); after
 *  getAllByText walks up to .ant-select-item-option, both point at the same
 *  node. No dropdown-container scoping -- during consecutive operations the
 *  previous dropdown's exit animation leaves it visible in the DOM and
 *  container targeting picks the wrong one. */
function pickOption(comboboxIndex: number, optionText: string | RegExp): void {
  fireEvent.mouseDown(screen.getAllByRole('combobox')[comboboxIndex]);
  const option = screen
    .getAllByText(optionText)
    .map((el) => el.closest('.ant-select-item-option'))
    .find((el): el is HTMLElement => el !== null);
  if (!option) throw new Error(`option not found: ${String(optionText)}`);
  fireEvent.click(option);
}

/** Assert option text exists in the dropdown (scoped inside .ant-select-item-option). */
const hasOption = (optionText: string | RegExp) =>
  screen.getAllByText(optionText).some((el) => el.closest('.ant-select-item-option') !== null);

beforeEach(() => {
  jest.clearAllMocks();
  mockedGetSource.mockResolvedValue({
    source: { operations: [op({})] },
  });
  mockedListSources.mockResolvedValue({ items: [summary('src-1', '玩家服务')] });
  mockedListRuntime.mockResolvedValue({ items: [runtimeProvider()], total: 1 });
  mockedBind.mockResolvedValue({ binding: { bindingId: 'listPlayers' } });
});

describe('unboundFunctionIdForOperation（服务端映射锁定）', () => {
  it('operationId 优先：camelCase 折叠、非法字符替换、首尾修剪、fn- 前缀', () => {
    expect(unboundFunctionIdForOperation('listPlayers', '/x')).toBe('listplayers');
    expect(unboundFunctionIdForOperation('Player.List_9', undefined)).toBe('player.list_9');
    expect(unboundFunctionIdForOperation('list Players', undefined)).toBe('list-players');
    expect(unboundFunctionIdForOperation('-9lives', undefined)).toBe('9lives');
    expect(unboundFunctionIdForOperation('_list', undefined)).toBe('list');
    expect(unboundFunctionIdForOperation('.list', undefined)).toBe('list');
    expect(unboundFunctionIdForOperation('.-List', undefined)).toBe('list');
    // all-illegal characters -> an empty string (the server skips building the contract)
    expect(unboundFunctionIdForOperation('玩家查询', undefined)).toBe('');
  });

  it('无 operationId：path 段点接 + 归一；兜底 unknown.function', () => {
    expect(unboundFunctionIdForOperation(undefined, '/api/players/{id}')).toBe('api.players.-id');
    expect(unboundFunctionIdForOperation(undefined, '/api/players/{id}/')).toBe('api.players.-id');
    expect(unboundFunctionIdForOperation(undefined, '/Players/')).toBe('players');
    expect(unboundFunctionIdForOperation(' ', '/x')).toBe('x');
    expect(unboundFunctionIdForOperation(undefined, undefined)).toBe('unknown.function');
    expect(unboundFunctionIdForOperation(undefined, '')).toBe('unknown.function');
    // path is only "/": Go Split yields [""] -> an empty join -> normalized empty
    expect(unboundFunctionIdForOperation(undefined, '/')).toBe('');
  });
});

describe('decideBindOutcome（同名翻转 / 不同名切换）', () => {
  it('同名 → refresh；不同名/缺省 → swap', () => {
    expect(decideBindOutcome('listplayers', 'listplayers')).toBe('refresh');
    expect(decideBindOutcome('listplayers', 'players.list')).toBe('swap');
    expect(decideBindOutcome(undefined, 'players.list')).toBe('swap');
  });
});

describe('抽屉打开（溯源命中）', () => {
  it('预填来源操作（GET /players 标签）；函数候选排除 unbound 物料、含运行时独有', async () => {
    renderDrawer();
    expect(await screen.findByText('绑定运行时执行器')).toBeInTheDocument();
    expect(await screen.findByText('listplayers')).toBeInTheDocument(); // the title code
    // operation prefill: the source-match marker + the method/path tags
    await waitFor(() => expect(screen.getByText(/listPlayers（来源匹配）/)).toBeInTheDocument());
    expect(screen.getByText('GET /players')).toBeInTheDocument();
    // candidates: bound descriptors + runtime-only; the unbound material (listplayers) is not among them
    // (the title code also has listplayers; assert scoped inside the option node)
    fireEvent.mouseDown(screen.getAllByRole('combobox')[2]);
    expect(hasOption('players.list')).toBe(true);
    expect(hasOption(/runtime\.only/)).toBe(true);
    expect(hasOption(/agent-1/)).toBe(true);
    expect(
      screen.getAllByText(/^listplayers$/).every((el) => !el.closest('.ant-select-item-option')),
    ).toBe(true);
  });

  it('多来源时允许改选来源：切换后操作清空、选项跟随新来源', async () => {
    mockedListSources.mockResolvedValue({
      items: [summary('src-a', '服务A'), summary('src-b', '服务B')],
    });
    // src-a hits (listPlayers -> listplayers); src-b does not
    mockedGetSource.mockImplementation((sourceId: string) =>
      Promise.resolve({
        source: {
          operations:
            sourceId === 'src-a' ? [op({})] : [op({ operationId: 'otherOp', path: '/other' })],
        },
      }),
    );
    renderDrawer({ functionId: 'listplayers' });
    await waitFor(() => expect(screen.getByText(/listPlayers（来源匹配）/)).toBeInTheDocument());
    // re-picking src-b -> the operation clears; the option shows otherOp
    pickOption(0, /服务B/);
    fireEvent.mouseDown(screen.getAllByRole('combobox')[1]);
    await waitFor(() => expect(hasOption('otherOp')).toBe(true));
  });
});

describe('绑定保存', () => {
  it('选函数保存 → bindOpenAPISourceProvider 参数 + onBound + onClose', async () => {
    const { onClose, onBound } = renderDrawer();
    await waitFor(() => expect(screen.getByText(/listPlayers（来源匹配）/)).toBeInTheDocument());
    pickOption(2, 'players.list');
    fireEvent.click(screen.getByRole('button', { name: '保存绑定' }));
    await waitFor(() =>
      expect(mockedBind).toHaveBeenCalledWith('src-1', {
        operationId: 'listPlayers',
        functionId: 'players.list',
        providerId: undefined,
        bindingId: 'listPlayers',
      }),
    );
    await waitFor(() => expect(onBound).toHaveBeenCalledWith('players.list'));
    await waitFor(() => expect(onClose).toHaveBeenCalled());
  });

  it('未选函数 → 警告拦截，不发请求', async () => {
    const { onClose } = renderDrawer();
    await waitFor(() => expect(screen.getByText(/listPlayers（来源匹配）/)).toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: '保存绑定' }));
    expect(await screen.findByText('请选择来源操作与运行时函数')).toBeInTheDocument();
    expect(mockedBind).not.toHaveBeenCalled();
    expect(onClose).not.toHaveBeenCalled();
  });

  it('providerId 输入含前后空白：提交按 trim 后传参', async () => {
    renderDrawer();
    await waitFor(() => expect(screen.getByText(/listPlayers（来源匹配）/)).toBeInTheDocument());
    pickOption(2, 'players.list');
    fireEvent.change(screen.getByPlaceholderText('provider:xxx'), {
      target: { value: ' ops-1 ' },
    });
    fireEvent.click(screen.getByRole('button', { name: '保存绑定' }));
    await waitFor(() =>
      expect(mockedBind).toHaveBeenCalledWith('src-1', {
        operationId: 'listPlayers',
        functionId: 'players.list',
        providerId: 'ops-1',
        bindingId: 'listPlayers',
      }),
    );
  });

  it('providerId 纯空白输入：按未填写提交（undefined）', async () => {
    renderDrawer();
    await waitFor(() => expect(screen.getByText(/listPlayers（来源匹配）/)).toBeInTheDocument());
    pickOption(2, 'players.list');
    fireEvent.change(screen.getByPlaceholderText('provider:xxx'), {
      target: { value: '   ' },
    });
    fireEvent.click(screen.getByRole('button', { name: '保存绑定' }));
    await waitFor(() =>
      expect(mockedBind).toHaveBeenCalledWith(
        'src-1',
        expect.objectContaining({ providerId: undefined }),
      ),
    );
  });

  it('保存失败 → 错误 toast（服务端 message），不回调/不关闭', async () => {
    mockedBind.mockRejectedValue(
      Object.assign(new Error('Request failed with status 400'), {
        data: {
          error: 'bad_request',
          message: 'functionId is not registered in current game/env runtime',
        },
      }),
    );
    const { onClose, onBound } = renderDrawer();
    await waitFor(() => expect(screen.getByText(/listPlayers（来源匹配）/)).toBeInTheDocument());
    pickOption(2, 'players.list');
    fireEvent.click(screen.getByRole('button', { name: '保存绑定' }));
    expect(
      await screen.findByText(/functionId is not registered in current game\/env runtime/),
    ).toBeInTheDocument();
    expect(onBound).not.toHaveBeenCalled();
    expect(onClose).not.toHaveBeenCalled();
  });
});

describe('溯源失败（手动兜底）', () => {
  it('无命中 → warning + 手动选择来源/操作后可保存', async () => {
    renderDrawer({ functionId: 'ghost.fn' });
    expect(
      await screen.findByText('未在 OpenAPI Sources 中找到该函数的来源操作'),
    ).toBeInTheDocument();
    // pick source and operation manually (no hit -> no "source match" marker; the label is the operationId)
    pickOption(0, /玩家服务/);
    pickOption(1, 'listPlayers');
    pickOption(2, 'players.list');
    fireEvent.click(screen.getByRole('button', { name: '保存绑定' }));
    await waitFor(() =>
      expect(mockedBind).toHaveBeenCalledWith('src-1', {
        operationId: 'listPlayers',
        functionId: 'players.list',
        providerId: undefined,
        bindingId: 'listPlayers',
      }),
    );
  });
});

describe('错误 toast 兜底与绑定状态展示', () => {
  it('保存失败仅有 Error.message（无 body）→ toast 展示该 message', async () => {
    mockedBind.mockRejectedValueOnce(new Error('agent offline'));
    const { onClose } = renderDrawer();
    await waitFor(() => expect(screen.getByText(/listPlayers（来源匹配）/)).toBeInTheDocument());
    pickOption(2, 'players.list');
    fireEvent.click(screen.getByRole('button', { name: '保存绑定' }));
    expect(await screen.findByText('agent offline')).toBeInTheDocument();
    expect(onClose).not.toHaveBeenCalled();
  });

  it('保存失败为非对象拒绝 → toast 回退默认文案', async () => {
    mockedBind.mockRejectedValueOnce('boom');
    renderDrawer();
    await waitFor(() => expect(screen.getByText(/listPlayers（来源匹配）/)).toBeInTheDocument());
    pickOption(2, 'players.list');
    fireEvent.click(screen.getByRole('button', { name: '保存绑定' }));
    expect(await screen.findByText('保存 binding 失败')).toBeInTheDocument();
  });

  it('operation 已绑定 → 绿色 Tag 标注运行时函数', async () => {
    mockedGetSource.mockResolvedValue({
      source: { operations: [op({ bound: true, functionId: 'players.list' })] },
    });
    renderDrawer();
    expect(await screen.findByText('已绑定 → players.list')).toBeInTheDocument();
  });

  it('来源详情拉取失败 → 该来源按空操作集降级（不中断抽屉）', async () => {
    mockedGetSource.mockRejectedValue(new Error('source detail 500'));
    renderDrawer({ functionId: 'ghost.fn' });
    // all detail fetches fail -> no hit takes the warning fallback path; the drawer still allows a manual source pick
    expect(
      await screen.findByText('未在 OpenAPI Sources 中找到该函数的来源操作'),
    ).toBeInTheDocument();
    pickOption(0, /玩家服务/);
    // the src-1 detail fails -> the operation dropdown is empty (no listPlayers option)
    fireEvent.mouseDown(screen.getAllByRole('combobox')[1]);
    await waitFor(() => expect(screen.queryByText('先选择来源 Source')).toBeNull());
  });

  it('scope 无任何运行时函数候选 → Select 提示暂无候选', async () => {
    mockedListRuntime.mockResolvedValue({ items: [], total: 0 });
    renderDrawer({ fns: [] });
    expect(await screen.findByText(/当前 scope 暂无已注册运行时函数/)).toBeInTheDocument();
  });
});

describe('溯源请求容错（各响应形态降级兜底）', () => {
  it('listRuntimeSources 失败：运行时候选降级为空（catch 兜底，不中断抽屉）', async () => {
    mockedListRuntime.mockRejectedValue(new Error('runtime down'));
    renderDrawer({ fns: [] });
    // the catch fallback items=[] with allFns empty -> the no-candidates notice; the drawer body still renders
    expect(await screen.findByText(/当前 scope 暂无已注册运行时函数/)).toBeInTheDocument();
    expect(screen.getByText('绑定运行时执行器')).toBeInTheDocument();
  });

  it('listRuntimeSources 响应缺 items 字段：按空表兜底', async () => {
    mockedListRuntime.mockResolvedValue({});
    renderDrawer({ fns: [] });
    expect(await screen.findByText(/当前 scope 暂无已注册运行时函数/)).toBeInTheDocument();
  });

  it('listOpenAPISources 响应缺 items 字段：来源表空且不触发「未找到」警示', async () => {
    mockedListSources.mockResolvedValue({});
    renderDrawer();
    // after provenance ends (the Spin yields to the form area): sources empty -> the warning branch's sources.length>0 condition unmet
    await waitFor(() => expect(screen.getByText('选择 OpenAPI Source')).toBeInTheDocument());
    expect(
      screen.queryByText('未在 OpenAPI Sources 中找到该函数的来源操作'),
    ).not.toBeInTheDocument();
  });

  it('来源详情返回空 source 对象：操作下拉兜底空表（无可选操作）', async () => {
    mockedGetSource.mockResolvedValue({ source: {} });
    renderDrawer({ functionId: 'ghost.fn' });
    expect(
      await screen.findByText('未在 OpenAPI Sources 中找到该函数的来源操作'),
    ).toBeInTheDocument();
    pickOption(0, /玩家服务/);
    // a source already selected -> notFoundContent yields to the default empty state; no listPlayers option
    fireEvent.mouseDown(screen.getAllByRole('combobox')[1]);
    await waitFor(() => expect(screen.queryByText('先选择来源 Source')).toBeNull());
    expect(screen.queryByText('listPlayers')).toBeNull();
  });
});
