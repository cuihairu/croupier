/** config-center browser page unit test (coverage sweep: Dev/ConfigExplorer/index.tsx 599 lines at 0% → close-out, first of the ConfigExplorer cluster; the SourceManageModal body is in SourceManageModal.test.tsx, where this page is a stub replacement).
 * Locked contract:
 * - the mount chain: listGamesMeta → global scope sync (gameId/env following) → loadSources(game, env) (a missing game/environment → setSources([]) short-circuit) → the default sourceId takes items[0] → reloadTree(sourceId, '');
 * - the toolbar's three dropdowns: game (a displayName label), environment (derived from the current game's envs), data source (a type icon + a writable/read-only Tag); the currentSource type meta text (a Git repository · read-only browse of a branch directory); switching game/environment refetches sources, switching source refetches the tree;
 * - the file-open matrix: three segments of path/format Tag/humanSize (B/KB/MB) + langOf's full switch arms (json/yaml/xml/ini/lua/python/yml→yaml/py→python/else plaintext); a read-only file has no emergency button + the editor readOnly, a writable file has the emergency entry;
 * - the directory tree lazy-loads: expand → listConfigTree(sourceId, dir) → recursively attaches child nodes;
 * - the xlsx preview: base64 → atob → XLSX.read → sheet_to_json → the table's "column N" headers and cell values (a real xlsx library builds the fixture: full sheet/empty sheet/jagged holes + short rows);
 * - the emergency write-back: edit text → Popconfirm → the Modal notification copy (source name/type/path) → cancel closes the flow (not reaching the service, the edited value stays reopenable) → an empty reason intercepts the warning → writeConfigFile(sourceId, path, content, reason) → "written back" + the dialog closes + the file reopens; two failure wings (Error.message / a non-Error "write-back failed" fallback) → the dialog stays;
 * - failure wings: listConfigSources/listConfigTree/readConfigFile each silently catch copy; empty sources → the tree area Empty; canDevManage false → the management button disabled + the emergency button hidden; the management dialog's mount/OnChanged refetch/OnClose unmount (a stub replacement).
 * mock conventions: the four services/api/configExplorer functions + services/api/games + @/hooks/useScopeReload (useScope returns a controllable scope) + @umijs/max locally mocked (defaultMessage is the text) jest.mock; the CodeEditor stub is a controlled textarea (a real Monaco is unusable in jsdom); the SourceManageModal stub replacement; xlsx/antd/pro-components use real implementations.
 * Measurement pitfalls (antd6 carried over): the toolbar Select mouseDown lands on the .ant-select root + click the visible option content, leave a >=60ms gap on two consecutive opens (an rc-select microtask race); Tree expansion clicks the .ant-tree-switcher, selecting a file clicks the title text; the Modal okText is two-CJK-char zh with a space inserted (the "write back" form), and the danger primary button anchors .ant-modal-footer .ant-btn-dangerous; the Popconfirm confirm button name=/confirm/.
 * Registered unreachable (defensive branches, no fake cases, no branches deleted): - loadSources' `!g || !e` short-circuit body (L172-175): its sole caller's mount effect `if (game && env)` pre-checks emptiness, so the two args are always truthy (the scope empty state short-circuits at the effect, and loadSources is not called); - the three `!sourceId` guards in loadDir/openFile/doSave: the tree/file/emergency buttons render or are called only when sources are non-empty (sourceId has already settled to items[0].id); doSave's `!file` likewise — the emergency button renders only in the file state; - onSelect's `Array.isArray(keys) ? keys[0] : keys` non-array arm: antd Tree's single-select mode always passes a Key[]; - xlsx dataRows `(r || [])` right wing: sheet_to_json(header:1) always produces an array; - xlsx `String(c ?? '')` right wing: jagged holes are skipped by Array.map (the callback is not reached), and sheet_to_json does not produce an explicit null, so c always has a value. */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import * as XLSX from 'xlsx';
import ConfigExplorerPage from '../index';
import type { ConfigExplorerFile, ConfigSourceBinding } from '@/services/api/configExplorer';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/configExplorer', () => ({
  listConfigSources: jest.fn(),
  listConfigTree: jest.fn(),
  readConfigFile: jest.fn(),
  writeConfigFile: jest.fn(),
  upsertConfigSource: jest.fn(),
  deleteConfigSource: jest.fn(),
}));

jest.mock('@/services/api/games', () => ({
  listGamesMeta: jest.fn(),
}));

// scope controllable: default demo/prod; each case changes mockScope then renders
const mockScope = { gameId: 'demo', env: 'prod' };
jest.mock('@/hooks/useScopeReload', () => ({
  useScope: () => ({ scope: mockScope, scopeKey: `${mockScope.gameId}:${mockScope.env}` }),
}));

jest.mock('@/components/MonacoDynamic', () => ({
  CodeEditor: ({
    value,
    onChange,
    language,
    readOnly,
  }: {
    value: string;
    onChange?: (v: string) => void;
    language?: string;
    readOnly?: boolean;
  }) => (
    <textarea
      data-testid="code-editor"
      data-language={language}
      data-readonly={String(!!readOnly)}
      value={value}
      onChange={(e) => onChange?.(e.target.value)}
    />
  ),
}));

jest.mock('../SourceManageModal', () => ({
  __esModule: true,
  default: ({
    gameId,
    env,
    onClose,
    onChanged,
  }: {
    gameId: string;
    env: string;
    onClose: () => void;
    onChanged: () => void;
  }) => (
    <div data-testid="source-manage-stub">
      <span>
        {gameId}/{env}
      </span>
      <button onClick={onChanged}>stub-changed</button>
      <button onClick={onClose}>stub-close</button>
    </div>
  ),
}));

const mockIntl = {
  formatMessage: (opts: { defaultMessage?: string }, values?: Record<string, string | number>) => {
    let msg = opts.defaultMessage ?? '';
    if (values) {
      for (const [k, v] of Object.entries(values)) {
        msg = msg.split(`{${k}}`).join(String(v));
      }
    }
    return msg;
  },
};
let mockCanDevManage = true;

jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => mockIntl,
  useAccess: () => ({ canDevManage: mockCanDevManage }),
}));

import {
  listConfigSources,
  listConfigTree,
  readConfigFile,
  writeConfigFile,
} from '@/services/api/configExplorer';
import { listGamesMeta } from '@/services/api/games';

const mSources = listConfigSources as jest.MockedFunction<typeof listConfigSources>;
const mTree = listConfigTree as jest.MockedFunction<typeof listConfigTree>;
const mRead = readConfigFile as jest.MockedFunction<typeof readConfigFile>;
const mWrite = writeConfigFile as jest.MockedFunction<typeof writeConfigFile>;
const mGames = listGamesMeta as jest.MockedFunction<typeof listGamesMeta>;

const s1: ConfigSourceBinding = {
  id: 1,
  gameId: 'demo',
  env: 'prod',
  name: 'git-main',
  type: 'git',
  config: '{}',
  writable: true,
  createdAt: '2026-09-01T00:00:00Z',
  updatedAt: '2026-09-01T00:00:00Z',
};
const s2: ConfigSourceBinding = {
  id: 2,
  gameId: 'demo',
  env: 'prod',
  name: 'redis-bus',
  type: 'redis',
  config: '{}',
  writable: false,
  createdAt: '2026-09-01T00:00:00Z',
  updatedAt: '2026-09-01T00:00:00Z',
};

const rootEntries = [
  { name: 'conf', path: 'conf', dir: true, size: 0 },
  { name: 'app.json', path: 'app.json', dir: false, size: 512 },
  { name: 'big.yml', path: 'big.yml', dir: false, size: 2048 },
  { name: 'huge.py', path: 'huge.py', dir: false, size: 3 * 1024 * 1024 },
  { name: 'plain.txt', path: 'plain.txt', dir: false, size: 100 },
  { name: 'map.xml', path: 'map.xml', dir: false, size: 40 },
  { name: 'cfg.ini', path: 'cfg.ini', dir: false, size: 30 },
  { name: 'doc.yaml', path: 'doc.yaml', dir: false, size: 20 },
  { name: 'script.python', path: 'script.python', dir: false, size: 15 },
  { name: 'data.xlsx', path: 'data.xlsx', dir: false, size: 600 },
  { name: 'empty.xlsx', path: 'empty.xlsx', dir: false, size: 60 },
  { name: 'ragged.xlsx', path: 'ragged.xlsx', dir: false, size: 61 },
];
const childEntries = [
  { name: 'sub', path: 'conf/sub', dir: true, size: 0 },
  { name: 'inner.lua', path: 'conf/inner.lua', dir: false, size: 10 },
];
const grandEntries = [{ name: 'deep.json', path: 'conf/sub/deep.json', dir: false, size: 8 }];

// a real xlsx library builds a base64 fixture: a full table (column headers h1/h2 + data rows), an empty sheet,
// a jagged row (the second row missing a column → undefined → '' fallback arm)
const buildXlsxBase64 = (rows: unknown[][]) => {
  const wb = XLSX.utils.book_new();
  XLSX.utils.book_append_sheet(wb, XLSX.utils.aoa_to_sheet(rows), 'Sheet1');
  return XLSX.write(wb, { type: 'base64', bookType: 'xlsx' }) as string;
};
const xlsxFixture = buildXlsxBase64([
  ['h1', 'h2'],
  ['v1', 'v2'],
]);
const emptyXlsxFixture = buildXlsxBase64([]);
// a hole in row 2 (sheet_to_json is sparse → c undefined → String(c ?? '') right wing) +
// a short row 3 (r[i] undefined → r[i] ?? '' right wing)
const raggedXlsxFixture = buildXlsxBase64([['h1', 'h2', 'h3'], ['v1', null, 'v3'], ['x']]);

const FILE_MAP: Record<string, ConfigExplorerFile> = {
  'app.json': { path: 'app.json', format: 'json', text: '{"k":1}', size: 512, writable: true },
  'big.yml': { path: 'big.yml', format: 'yml', text: 'a: 1', size: 2048, writable: false },
  'huge.py': { path: 'huge.py', format: 'py', text: 'x=1', size: 3 * 1024 * 1024, writable: false },
  'plain.txt': { path: 'plain.txt', format: 'txt', text: 'hello', size: 100, writable: false },
  'map.xml': { path: 'map.xml', format: 'xml', text: '<x/>', size: 40, writable: false },
  'cfg.ini': { path: 'cfg.ini', format: 'ini', text: 'k=1', size: 30, writable: false },
  'doc.yaml': { path: 'doc.yaml', format: 'yaml', text: 'b: 2', size: 20, writable: false },
  'script.python': {
    path: 'script.python',
    format: 'python',
    text: 'y=2',
    size: 15,
    writable: false,
  },
  'data.xlsx': {
    path: 'data.xlsx',
    format: 'xlsx',
    base64: xlsxFixture,
    size: 600,
    writable: false,
  },
  'empty.xlsx': {
    path: 'empty.xlsx',
    format: 'xlsx',
    base64: emptyXlsxFixture,
    size: 60,
    writable: false,
  },
  'ragged.xlsx': {
    path: 'ragged.xlsx',
    format: 'xlsx',
    base64: raggedXlsxFixture,
    size: 61,
    writable: false,
  },
  'conf/inner.lua': {
    path: 'conf/inner.lua',
    format: 'lua',
    text: 'local x=1',
    size: 10,
    writable: false,
  },
  'conf/sub/deep.json': {
    path: 'conf/sub/deep.json',
    format: 'json',
    text: '{"d":1}',
    size: 8,
    writable: false,
  },
};

beforeEach(() => {
  mockScope.gameId = 'demo';
  mockScope.env = 'prod';
  mockCanDevManage = true;
  jest.clearAllMocks();
  mGames.mockResolvedValue({
    games: [
      { name: 'demo', displayName: 'Demo Game', envs: ['prod', 'dev'] },
      { name: 'solo', displayName: 'Solo Game', envs: ['prod'] },
      // coverage wing: a displayName default → label falls back to name; double default → the label/value double '' arm
      { name: 'bare', envs: ['prod'] },
      { envs: ['prod'] },
    ],
  });
  mSources.mockResolvedValue({ items: [s1, s2] });
  mTree.mockImplementation(async (sourceId: number, dir: string) => ({
    items: dir === '' ? rootEntries : dir === 'conf' ? childEntries : grandEntries,
  }));
  mRead.mockImplementation(async (_sourceId: number, path: string) => FILE_MAP[path]);
  mWrite.mockResolvedValue(undefined);
});

function renderPage() {
  return render(
    <App>
      <ConfigExplorerPage />
    </App>,
  );
}

/** wait for the mount chain to settle: sources' first fetch + the tree's first fetch */
async function waitLoad() {
  await waitFor(() => expect(mSources).toHaveBeenCalledWith({ gameId: 'demo', env: 'prod' }));
  await waitFor(() => expect(mTree).toHaveBeenCalledWith(1, ''));
  expect(await screen.findByText('app.json')).toBeInTheDocument();
}

/** open a tree file (click the title text) */
async function openTreeFile(name: string) {
  fireEvent.click(screen.getByText(name));
  await waitFor(() => expect(mRead).toHaveBeenCalled());
  await waitFor(() => expect(screen.getByTestId('code-editor')).toBeInTheDocument());
}

/** the toolbar's idx-th Select selects an option (antd6: mouseDown on the root + click the visible option content; leave a >=60ms gap on two consecutive dropdown opens to avoid an rc-select microtask race) */
async function pickToolbarSelect(idx: number, matcher: (t: string) => boolean) {
  await new Promise((r) => setTimeout(r, 60));
  const selects = document.querySelectorAll('.ant-select');
  fireEvent.mouseDown(selects[idx] as HTMLElement);
  const dropdown = await waitFor(() => {
    const visible = Array.from(document.querySelectorAll('.ant-select-dropdown')).find(
      (d) => !d.className.includes('ant-select-dropdown-hidden'),
    ) as HTMLElement;
    expect(visible).not.toBeUndefined();
    return visible;
  });
  const option = Array.from(dropdown.querySelectorAll('.ant-select-item-option-content')).find(
    (o) => matcher(o.textContent ?? ''),
  ) as HTMLElement;
  expect(option).not.toBeUndefined();
  fireEvent.click(option);
}

describe('配置浏览器 初始渲染', () => {
  it('挂载链 + 三下拉 + 源 meta + 根节点 + 空文件提示', async () => {
    renderPage();
    await waitLoad();

    // the three dropdowns' selected states
    const selects = document.querySelectorAll('.ant-select');
    expect((selects[0] as HTMLElement).querySelector('.ant-select-content')?.textContent).toContain(
      'Demo Game',
    );
    expect((selects[1] as HTMLElement).querySelector('.ant-select-content')?.textContent).toBe(
      'prod',
    );
    expect((selects[2] as HTMLElement).querySelector('.ant-select-content')?.textContent).toContain(
      'git-main',
    );

    // currentSource meta: a Git repository · read-only browse of a branch directory
    expect(screen.getByText('Git 仓库 · 只读浏览分支目录')).toBeInTheDocument();

    // the tree root node: directory + file
    expect(screen.getByText('conf')).toBeInTheDocument();

    // the file area's empty hint
    expect(screen.getByText('选择左侧文件查看在线配置')).toBeInTheDocument();

    // the tool buttons + the refetch reloads the tree
    expect(screen.getByRole('button', { name: /管理数据源/ })).toBeEnabled();
    fireEvent.click(screen.getByRole('button', { name: /刷新/ }));
    await waitFor(() => expect(mTree).toHaveBeenCalledTimes(2));
    expect(mTree).toHaveBeenLastCalledWith(1, '');
  });

  it('全局 scope 缺省（gameId/env 空）：不拉源 → 空源 Empty', async () => {
    mockScope.gameId = '';
    mockScope.env = '';
    renderPage();
    await waitFor(() => expect(mGames).toHaveBeenCalledTimes(1));
    // env empty → loadSources short-circuits to setSources([]): the source area Empty, the tree does not render
    await waitFor(() => expect(mSources).not.toHaveBeenCalled());
    expect(screen.getByText('暂无数据源，请先管理数据源添加')).toBeInTheDocument();
    expect(screen.queryByText('conf')).not.toBeInTheDocument();
  });

  it('全局 scope 指向他游戏：首拉按 scope，games 回填后回切首游戏', async () => {
    mockScope.gameId = 'solo';
    renderPage();
    await waitFor(() => expect(mSources).toHaveBeenCalledTimes(2));
    expect(mSources.mock.calls[0][0]).toEqual({ gameId: 'solo', env: 'prod' });
    expect(mSources).toHaveBeenLastCalledWith({ gameId: 'demo', env: 'prod' });
  });
});

describe('配置浏览器 文件打开矩阵', () => {
  it('可写 json：路径/格式 Tag/humanSize B 段/应急按钮/编辑器值与语言', async () => {
    renderPage();
    await waitLoad();
    await openTreeFile('app.json');

    // a tree node + a file-header double instance
    expect(screen.getAllByText('app.json')).toHaveLength(2);
    expect(screen.getByText('json').closest('.ant-tag')).toBeInTheDocument();
    expect(screen.getByText('512 B')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /应急编辑/ })).toBeInTheDocument();
    const editor = screen.getByTestId('code-editor');
    expect(editor).toHaveValue('{"k":1}');
    expect(editor).toHaveAttribute('data-language', 'json');
    expect(editor).toHaveAttribute('data-readonly', 'false');
  });

  it('humanSize 三段位 + langOf 全 switch 臂 + 只读无应急按钮', async () => {
    renderPage();
    await waitLoad();

    // 2.0 KB / yml→yaml / read-only
    await openTreeFile('big.yml');
    expect(screen.getByText('2.0 KB')).toBeInTheDocument();
    expect(screen.getByTestId('code-editor')).toHaveAttribute('data-language', 'yaml');
    expect(screen.queryByRole('button', { name: /应急编辑/ })).not.toBeInTheDocument();
    expect(screen.getByTestId('code-editor')).toHaveAttribute('data-readonly', 'true');

    // 3.0 MB / py→python
    await openTreeFile('huge.py');
    expect(screen.getByText('3.0 MB')).toBeInTheDocument();
    expect(screen.getByTestId('code-editor')).toHaveAttribute('data-language', 'python');

    // txt → the default plaintext
    await openTreeFile('plain.txt');
    expect(screen.getByText('100 B')).toBeInTheDocument();
    expect(screen.getByTestId('code-editor')).toHaveAttribute('data-language', 'plaintext');

    // xml / ini / the original value of yaml / the original value of python
    await openTreeFile('map.xml');
    expect(screen.getByTestId('code-editor')).toHaveAttribute('data-language', 'xml');
    await openTreeFile('cfg.ini');
    expect(screen.getByTestId('code-editor')).toHaveAttribute('data-language', 'ini');
    await openTreeFile('doc.yaml');
    expect(screen.getByTestId('code-editor')).toHaveAttribute('data-language', 'yaml');
    await openTreeFile('script.python');
    expect(screen.getByTestId('code-editor')).toHaveAttribute('data-language', 'python');
  });

  it('目录懒加载：expand conf → 子节点 inner.lua（lua 臂）', async () => {
    renderPage();
    await waitLoad();

    const switcher = screen
      .getByText('conf')
      .closest('.ant-tree-treenode')
      ?.querySelector('.ant-tree-switcher') as HTMLElement;
    fireEvent.click(switcher);
    await waitFor(() => expect(mTree).toHaveBeenCalledWith(1, 'conf'));
    await openTreeFile('inner.lua');
    expect(screen.getByTestId('code-editor')).toHaveAttribute('data-language', 'lua');
    expect(screen.getByText('10 B')).toBeInTheDocument();

    // nested directories: expand conf/sub → the grandchild node becomes visible (updateChildren' recursive arm)
    const subSwitcher = screen
      .getByText('sub')
      .closest('.ant-tree-treenode')
      ?.querySelector('.ant-tree-switcher') as HTMLElement;
    fireEvent.click(subSwitcher);
    await waitFor(() => expect(mTree).toHaveBeenCalledWith(1, 'conf/sub'));
    await openTreeFile('deep.json');
    expect(screen.getByTestId('code-editor')).toHaveAttribute('data-language', 'json');
  });

  it('xlsx 预览：列 1/列 2 表头 + 单元格值，无编辑器', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getByText('data.xlsx'));
    expect(await screen.findAllByText('列 1')).not.toHaveLength(0);
    expect(screen.getAllByText('列 2')).not.toHaveLength(0);
    expect(screen.getByText('h1')).toBeInTheDocument();
    expect(screen.getByText('v2')).toBeInTheDocument();
    expect(screen.queryByTestId('code-editor')).not.toBeInTheDocument();

    // an empty sheet: rows [] → the (rows[0] || []) right wing → a no-header empty table
    fireEvent.click(screen.getByText('empty.xlsx'));
    await waitFor(() => expect(mRead).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(screen.queryByText('列 1')).not.toBeInTheDocument());
    expect(screen.queryByText('h1')).not.toBeInTheDocument();

    // a jagged row: the hole in row 2 renders '', the short row 3 fills ''
    fireEvent.click(screen.getByText('ragged.xlsx'));
    await waitFor(() => expect(mRead).toHaveBeenCalledTimes(3));
    expect(await screen.findAllByText('列 3')).not.toHaveLength(0);
    expect(screen.getByText('v3')).toBeInTheDocument();
    expect(screen.getByText('x')).toBeInTheDocument();
    expect(screen.queryByText('v2')).not.toBeInTheDocument();
  });
});

describe('配置浏览器 应急写回', () => {
  it('主链：编辑 → Popconfirm → 取消可重开 → reason 必填拦截 → 写回载荷 → 已写回', async () => {
    renderPage();
    await waitLoad();
    await openTreeFile('app.json');

    fireEvent.change(screen.getByTestId('code-editor'), { target: { value: '{"k":2}' } });
    fireEvent.click(screen.getByRole('button', { name: /应急编辑/ }));
    expect(await screen.findByText('应急编辑并写回？')).toBeInTheDocument();
    let popover = Array.from(document.querySelectorAll('.ant-popover')).find(
      (p) => !p.className.includes('ant-popover-hidden'),
    ) as HTMLElement;
    fireEvent.click(within(popover).getByRole('button', { name: /确/ }));

    // the write-back dialog: title + notification copy (source name/type/path)
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('应急写回'),
    );
    let modal = document.querySelector('.ant-modal') as HTMLElement;
    expect(within(modal).getByText('git-main')).toBeInTheDocument();
    expect(within(modal).getByText('app.json')).toBeInTheDocument();

    // cancel: the dialog closes, not reaching the service; the edited value stays reopenable
    fireEvent.click(within(modal).getByRole('button', { name: /取/ }));
    await waitFor(() =>
      expect(
        screen.queryByPlaceholderText('应急原因（必填，如：线上活动奖励配置错误紧急修正）'),
      ).not.toBeInTheDocument(),
    );
    expect(mWrite).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: /应急编辑/ }));
    expect(await screen.findByText('应急编辑并写回？')).toBeInTheDocument();
    popover = Array.from(document.querySelectorAll('.ant-popover')).find(
      (p) => !p.className.includes('ant-popover-hidden'),
    ) as HTMLElement;
    fireEvent.click(within(popover).getByRole('button', { name: /确/ }));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('应急写回'),
    );
    modal = document.querySelector('.ant-modal') as HTMLElement;

    // an empty reason: a warning intercepts, not reaching the service
    const ok = modal.querySelector('.ant-modal-footer .ant-btn-dangerous') as HTMLElement;
    fireEvent.click(ok);
    expect(await screen.findByText('应急原因必填（将记入审计）')).toBeInTheDocument();
    expect(mWrite).not.toHaveBeenCalled();

    // filled reason → write-back succeeds + the dialog closes + the file reopens
    fireEvent.change(
      screen.getByPlaceholderText('应急原因（必填，如：线上活动奖励配置错误紧急修正）'),
      { target: { value: '  线上紧急修正  ' } },
    );
    fireEvent.click(ok);
    await waitFor(() => expect(mWrite).toHaveBeenCalledTimes(1));
    expect(mWrite).toHaveBeenCalledWith({
      sourceId: 1,
      path: 'app.json',
      content: '{"k":2}',
      reason: '线上紧急修正',
    });
    expect(await screen.findByText('已写回')).toBeInTheDocument();
    await waitFor(() =>
      expect(
        screen.queryByPlaceholderText('应急原因（必填，如：线上活动奖励配置错误紧急修正）'),
      ).not.toBeInTheDocument(),
    );
    await waitFor(() => expect(mRead).toHaveBeenCalledTimes(2)); // the reopen refreshes
  });

  it('失败两翼：Error.message 透传 / 非 Error 兜底「写回失败」，弹窗保持', async () => {
    renderPage();
    await waitLoad();
    await openTreeFile('app.json');

    fireEvent.click(screen.getByRole('button', { name: /应急编辑/ }));
    expect(await screen.findByText('应急编辑并写回？')).toBeInTheDocument();
    const popover = Array.from(document.querySelectorAll('.ant-popover')).find(
      (p) => !p.className.includes('ant-popover-hidden'),
    ) as HTMLElement;
    fireEvent.click(within(popover).getByRole('button', { name: /确/ }));
    await waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('应急写回'),
    );
    fireEvent.change(
      screen.getByPlaceholderText('应急原因（必填，如：线上活动奖励配置错误紧急修正）'),
      { target: { value: 'r1' } },
    );

    mWrite.mockRejectedValueOnce(new Error('write-x'));
    const modal = document.querySelector('.ant-modal') as HTMLElement;
    fireEvent.click(modal.querySelector('.ant-modal-footer .ant-btn-dangerous') as HTMLElement);
    expect(await screen.findByText('write-x')).toBeInTheDocument();
    expect(
      screen.getByPlaceholderText('应急原因（必填，如：线上活动奖励配置错误紧急修正）'),
    ).toBeInTheDocument();

    mWrite.mockRejectedValueOnce('plain' as never);
    fireEvent.click(modal.querySelector('.ant-modal-footer .ant-btn-dangerous') as HTMLElement);
    expect(await screen.findByText('写回失败')).toBeInTheDocument();
    expect(
      screen.getByPlaceholderText('应急原因（必填，如：线上活动奖励配置错误紧急修正）'),
    ).toBeInTheDocument();
  });
});

describe('配置浏览器 失败翼与切换', () => {
  it('sources/tree/read 三失败静默文案', async () => {
    // source failure: sources stays empty → the source area Empty
    mSources.mockRejectedValueOnce(new Error('src-down'));
    const r1 = renderPage();
    expect(await screen.findByText('加载数据源失败')).toBeInTheDocument();
    r1.unmount();

    // tree failure: mounting reloadTree is immediately rejected
    mTree.mockRejectedValueOnce(new Error('tree-down'));
    const r2 = renderPage();
    expect(await screen.findByText('加载目录失败')).toBeInTheDocument();
    r2.unmount();

    // file failure
    mRead.mockRejectedValueOnce(new Error('file-down'));
    renderPage();
    await waitFor(() => expect(mTree).toHaveBeenCalled());
    fireEvent.click(screen.getByText('app.json'));
    expect(await screen.findByText('读取文件失败')).toBeInTheDocument();
  });

  it('空源列表 → 树区 Empty；切游戏/环境重拉源、切源重拉树', async () => {
    renderPage();
    await waitLoad();

    // switch data source → the tree refetches by the new sourceId
    await pickToolbarSelect(2, (t) => t.includes('redis-bus'));
    await waitFor(() => expect(mTree).toHaveBeenLastCalledWith(2, ''));

    // switch environment → sources refetch (demo/dev)
    await pickToolbarSelect(1, (t) => t === 'dev');
    await waitFor(() => expect(mSources).toHaveBeenLastCalledWith({ gameId: 'demo', env: 'dev' }));

    // switch game → sources refetch (the env state stays dev — the page does not reset the environment)
    await pickToolbarSelect(0, (t) => t.includes('Solo Game'));
    await waitFor(() => expect(mSources).toHaveBeenLastCalledWith({ gameId: 'solo', env: 'dev' }));

    // empty source: a solo pulls empty in prod
    mSources.mockResolvedValue({ items: [] });
    await pickToolbarSelect(1, (t) => t === 'prod');
    await waitFor(() =>
      expect(screen.getByText('暂无数据源，请先管理数据源添加')).toBeInTheDocument(),
    );
  });

  it('canDevManage false：管理禁用 + 应急按钮隐藏（可写文件也不显示）', async () => {
    mockCanDevManage = false;
    renderPage();
    await waitLoad();

    expect(screen.getByRole('button', { name: /管理数据源/ })).toBeDisabled();
    await openTreeFile('app.json');
    expect(screen.queryByRole('button', { name: /应急编辑/ })).not.toBeInTheDocument();
    expect(screen.getByTestId('code-editor')).toHaveAttribute('data-readonly', 'true');
  });

  it('管理数据源弹窗：挂载（scope 透传）/OnChanged 重拉/OnClose 卸载', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: /管理数据源/ }));
    const stub = await screen.findByTestId('source-manage-stub');
    expect(stub.textContent).toContain('demo/prod');

    fireEvent.click(within(stub).getByText('stub-changed'));
    await waitFor(() => expect(mSources).toHaveBeenCalledTimes(2));

    fireEvent.click(within(stub).getByText('stub-close'));
    await waitFor(() => expect(screen.queryByTestId('source-manage-stub')).not.toBeInTheDocument());
  });
});
