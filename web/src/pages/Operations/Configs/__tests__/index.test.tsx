/** Config management page unit test (coverage-gap round: Operations/Configs five files, 800 lines at 0% -> closed; top of the whole-repo zero-test directory ranking).
 * Locked contract:
 * - List chain: first fetch with empty payload {}, six-column render (ID/Format Tag/Game/Env/Latest/edit), load-failure toast "failed to load" + empty table, response-absent ({} / undefined) right wings.
 * - Filter chain: search input refetches on every keystroke (trim into idLike), format/game/env three dropdowns (game/env options derived from rows' distinct values via filter(Boolean)), Enter and the "Query" button both re-fetch by the current closure params, "Reset" clears four states then back to empty payload.
 * - Global scope linkage: setScope({gameId,env}) -> both values sync into the payload (store merge semantics + the page only syncs truthy — clearing a scope key does not refetch; asserted honestly as current behavior).
 * - Edit dialog: openItem fallback chain (fmt -> r.format -> 'json', content/version/gameId/env each ?. wing + r nullish five wings), title `${id} (${fmt}) v${version||''}`, getConfig-failure toast, csv preview (\r\n normalization + empty-line filtering + comma-splitting), editor controlled (value/language/onChange), in-dialog format switch (langOf matrix + csv preview teardown).
 * - Validation three-state: valid=true "validation passed", errors join('\n') surfaced, no errors "validation failed".
 * - Save version: payload (gameId/env cur-empty fallback to the toolbar state, baseVersion version||0, message has no required interception — placeholder marks "required" but doSave does not validate; current behavior locked), success toast `saved version N` + dialog closes (destroyOnHidden) + reload + saveMsg cleared, failure toast keeps dialog, r?.version undefined wing.
 * - Version history dialog: listVersions row render (createdAt formatDateTime / '' double wing), response-absent right wing; view (getVersion backfills content/format, version untouched — baseVersion semantics, verOpen closes, value/format empty-string right wing).
 * - Version diff: MonacoDiff on left/right, DiffView real algorithm (same/add-batch / del-batch / add-tail / del-tail / single-replace matrix, del red #fff1f0 / add green #f6ffed, opposite side empty div placeholders), left '' double right wing (cur.content || '' and (left || '')).
 * - Rollback: confirm title/body (interpolated version number in the template string), onOk payload (format fallback cur.format, content String(value||''), message `rollback to v${ver}`, getVersion undefined double right wing), success "rolled back" + verOpen closes + reload, failure "rollback failed" + version dialog stays.
 * Mock conventions: the six services/api/configs functions jest.mock'd; @umijs/max locally mocked (including getIntl — schema.tsx resolves it at module top level); pro-components PageContainer / MonacoDynamic double-editor stubs swapped (CodeEditor -> textarea exposing value/language/onChange, DiffEditor -> div exposing left/right); stores/scope uses the real singleton + setScope drives (OperationLogs batch precedent); real formatDateTime.
 * Boundaries (honest): 1. the six `if (!cur) return` guards (validate/doSave/openVersions/viewVersion / diffWithVersion/rollbackTo) are UI-unreachable — the action buttons only render inside the `{cur && ...}` branch, so when cur is nullish the buttons do not exist; no fake cases. 2. the outer async of validate/openVersions/viewVersion/diffWithVersion/rollbackTo has no try/catch — an API reject produces an unhandled rejection (a component current-state defect, same conclusion as the Store openDetail review); no fake reject scenarios; the catch-having load/openItem/doSave/rollback-onOk failure wings are all really covered. 3. the false wing of the edit-dialog title ternary `cur ? ... : ''` is unreachable — Modal carries destroyOnHidden and does not render a title when closed, so cur non-empty and the dialog being open are always co-present; the same for the diff dialog `langOf(cur?.format || '')` cur-nullish wing (the diff dialog is only reachable via the cur-state buttons). 4. hasMonaco() is hardcoded to return false — the true wing is constructively unreachable (a diff.tsx constant), so the MonacoDiff stub and DiffView always render together; assert accordingly. */
import React from 'react';
import { act, configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import OperationsConfigsPage from '../index';
import { setScope } from '@/stores/scope';
import type { ConfigDetail, ConfigItem, ConfigVersion } from '@/services/api/configs';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/configs', () => ({
  listConfigs: jest.fn(),
  getConfig: jest.fn(),
  saveConfig: jest.fn(),
  validateConfig: jest.fn(),
  listVersions: jest.fn(),
  getVersion: jest.fn(),
}));

// the factory is self-contained: schema.tsx calls getIntl() at module top level (executes at import time), so the
// const variable is still in the TDZ at this point — the intl object must be constructed inside the factory body
jest.mock('@umijs/max', () => {
  const intl = {
    formatMessage: (
      opts: { defaultMessage?: string },
      values?: Record<string, string | number>,
    ) => {
      let msg = opts.defaultMessage ?? '';
      if (values) {
        for (const [k, v] of Object.entries(values)) msg = msg.split(`{${k}}`).join(String(v));
      }
      return msg;
    },
  };
  return {
    FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
      <>{defaultMessage ?? ''}</>
    ),
    useIntl: () => intl,
    getIntl: () => intl,
  };
});

jest.mock('@ant-design/pro-components', () => ({
  PageContainer: ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
}));

jest.mock('@/components/MonacoDynamic', () => ({
  CodeEditor: ({
    value,
    language,
    onChange,
  }: {
    value?: string;
    language?: string;
    onChange?: (v: string) => void;
  }) => (
    <textarea
      data-testid="code-editor"
      data-language={language ?? ''}
      value={value ?? ''}
      onChange={(e) => onChange?.(e.target.value)}
    />
  ),
  DiffEditor: ({ left, right }: { left?: string; right?: string }) => (
    <div data-testid="monaco-diff" data-left={left ?? ''} data-right={right ?? ''} />
  ),
}));

import {
  getConfig,
  getVersion,
  listConfigs,
  listVersions,
  saveConfig,
  validateConfig,
} from '@/services/api/configs';

const mList = listConfigs as jest.MockedFunction<typeof listConfigs>;
const mGetConfig = getConfig as jest.MockedFunction<typeof getConfig>;
const mSave = saveConfig as jest.MockedFunction<typeof saveConfig>;
const mValidate = validateConfig as jest.MockedFunction<typeof validateConfig>;
const mVersions = listVersions as jest.MockedFunction<typeof listVersions>;
const mGetVersion = getVersion as jest.MockedFunction<typeof getVersion>;

const mkRow = (
  id: string,
  format: string,
  gameId = 'demo',
  env = 'prod',
  latestVersion = 1,
): ConfigItem => ({
  id,
  format,
  gameId,
  env,
  latestVersion,
  updatedAt: '2026-09-01T00:00:00Z',
  lastMessage: 'init',
  lastModifiedBy: 'admin',
});

// eight lines: the csv main row + lua (gameId/env empty takes the filter(Boolean) right wing) + the empty-format row
// (+ openItem fallback chain) + yml/py/xml/ini/toml (the langOf matrix, toml falls to the default plaintext)
const ROWS: ConfigItem[] = [
  mkRow('cfg/shop', 'csv', 'demo', 'prod', 3),
  mkRow('cfg/edge', 'lua', '', '', 7),
  mkRow('cfg/blank', '', 'demo', 'prod', 0),
  mkRow('cfg/yml', 'yml'),
  mkRow('cfg/py', 'py'),
  mkRow('cfg/xml', 'xml'),
  mkRow('cfg/ini', 'ini'),
  mkRow('cfg/toml', 'toml'),
];

const DETAIL: ConfigDetail = {
  id: 'cfg/shop',
  format: 'csv',
  content: 'h1,h2\r\n\r\n1,2',
  version: 3,
  gameId: 'demo',
  env: 'prod',
};

const mkVer = (v: number, over: Partial<ConfigVersion> = {}): ConfigVersion => ({
  key: 'cfg/shop',
  version: v,
  createdBy: 'ops',
  createdAt: `2026-09-0${v}T00:00:00Z`,
  gameId: 'demo',
  env: 'prod',
  format: 'csv',
  message: `m${v}`,
  value: '',
  ...over,
});

const V2 = mkVer(2);
const V3 = mkVer(3);

const fmtDate = (s: string) =>
  new Date(s).toLocaleString('zh-CN', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  });

function renderPage() {
  return render(
    <App>
      <OperationsConfigsPage />
    </App>,
  );
}

async function waitRows() {
  expect(await screen.findByText('cfg/shop')).toBeInTheDocument();
  await waitFor(() => expect(mList).toHaveBeenCalledTimes(1));
}

function sleep(ms: number) {
  return new Promise((r) => setTimeout(r, ms));
}

/** the toolbar's index-th dropdown (Card-extra DOM order: game/env/format) */
function toolbarSelect(index: number) {
  const extra = document.querySelector('.ant-card-extra') as HTMLElement;
  expect(extra).not.toBeNull();
  return extra.querySelectorAll('.ant-select')[index] as HTMLElement;
}

/** open the dropdown and click the visible option (rc-select's close animation is ~300ms; allow a time gap when reopening) */
async function pickOption(selectRoot: HTMLElement, label: string) {
  await sleep(60);
  fireEvent.mouseDown(selectRoot);
  const item = await waitFor(() => {
    const els = Array.from(
      document.querySelectorAll(
        '.ant-select-dropdown:not(.ant-dropdown-hidden) .ant-select-item-option-content',
      ),
    ).filter((el) => el.textContent === label);
    expect(els.length).toBeGreaterThan(0);
    return els[els.length - 1] as HTMLElement;
  });
  fireEvent.click(item);
}

/** open a row's edit dialog and wait for the editor to mount */
async function openEditAndWait(id: string) {
  const row = screen.getByText(id).closest('tr') as HTMLElement;
  fireEvent.click(within(row).getByRole('button', { name: /编\s*辑/ }));
  await waitFor(() => expect(screen.getByTestId('code-editor')).toBeInTheDocument());
  return screen.getByTestId('code-editor') as HTMLTextAreaElement;
}

/** close the last dialog (the later-opened one is last in DOM order) and wait for its title to unmount (destroyOnHidden). Anchoring to .ant-modal-title — it collides with the same-named button inside the edit dialog, so a full-text queryByText never disappears */
async function closeLastModal(title: string) {
  const closes = document.querySelectorAll('.ant-modal-close');
  fireEvent.click(closes[closes.length - 1] as HTMLElement);
  await waitFor(() =>
    expect(
      Array.from(document.querySelectorAll('.ant-modal-title')).some(
        (t) => t.textContent === title,
      ),
    ).toBe(false),
  );
}

/** inside the version dialog, locate the row by version number (the View button exists only in the version dialog) */
function versionRow(v: number) {
  const rows = screen
    .getAllByRole('button', { name: /查\s*看/ })
    .map((b) => b.closest('tr') as HTMLElement);
  const row = rows.find((tr) => within(tr).queryByText(String(v)) !== null);
  expect(row).toBeTruthy();
  return row as HTMLElement;
}

/** diff dialog snapshot: two pre panels + per-line text + the background-color of a specified line's text (read the DOM when called) */
function diffPanes() {
  const modal = (screen.getByText('版本对比') as HTMLElement).closest('.ant-modal') as HTMLElement;
  const pres = Array.from(modal.querySelectorAll('pre'));
  expect(pres.length).toBe(2);
  const lines = (pane: Element) => Array.from(pane.children).map((d) => d.textContent ?? '');
  const bgOf = (pane: Element, text: string) =>
    Array.from(pane.children)
      .filter((d) => (d.textContent ?? '') === text)
      .map((d) => (d as HTMLElement).style.background);
  return {
    left: pres[0],
    right: pres[1],
    leftLines: () => lines(pres[0]),
    rightLines: () => lines(pres[1]),
    bgOf,
  };
}

beforeEach(() => {
  jest.clearAllMocks();
  mList.mockResolvedValue({ items: ROWS });
  mGetConfig.mockResolvedValue(DETAIL);
  mSave.mockResolvedValue({ version: 4 });
  mValidate.mockResolvedValue({ valid: true, errors: [] });
  mVersions.mockResolvedValue({ key: 'cfg/shop', total: 2, versions: [V2, V3] });
  mGetVersion.mockResolvedValue(V2);
});

// the scope store is a module-level singleton that survives across cases — under merge semantics it must be explicitly reset to undefined
// (emit:false to avoid triggering the mounted component's listener)
afterEach(() => {
  setScope({ gameId: undefined, env: undefined }, { emit: false, persist: false });
});

describe('配置管理 列表与筛选', () => {
  it('首拉空载荷 + 六列渲染矩阵（Format Tag / game-env 空行 / 8 行编辑按钮）', async () => {
    renderPage();
    await waitRows();

    expect(mList).toHaveBeenCalledWith({});
    expect(screen.getByText('配置管理')).toBeInTheDocument();

    const shopRow = screen.getByText('cfg/shop').closest('tr') as HTMLElement;
    expect(within(shopRow).getByText('csv')).toBeInTheDocument();
    expect(within(shopRow).getByText('demo')).toBeInTheDocument();
    expect(within(shopRow).getByText('prod')).toBeInTheDocument();
    expect(within(shopRow).getByText('3')).toBeInTheDocument();

    // the game/env empty row: the filter(Boolean) right wing (not included in dropdown options)
    const edgeRow = screen.getByText('cfg/edge').closest('tr') as HTMLElement;
    expect(within(edgeRow).getByText('lua')).toBeInTheDocument();

    expect(screen.getAllByRole('button', { name: /编\s*辑/ })).toHaveLength(8);
  });

  it('筛选链：搜索实时 trim 重拉、格式/游戏/环境下拉、Enter/查询重复拉取、重置回空载荷', async () => {
    renderPage();
    await waitRows();

    // search: refetches on every keystroke (load depends on q), surrounding whitespace is trimmed
    fireEvent.change(screen.getByPlaceholderText('按 id 搜索'), { target: { value: '  shop  ' } });
    await waitFor(() => expect(mList).toHaveBeenLastCalledWith({ idLike: 'shop' }));

    // the format dropdown (fixed options) + the game dropdown (derived from rows) + the env dropdown
    await pickOption(toolbarSelect(2), 'csv');
    await waitFor(() => expect(mList).toHaveBeenLastCalledWith({ idLike: 'shop', format: 'csv' }));
    await pickOption(toolbarSelect(0), 'demo');
    await waitFor(() =>
      expect(mList).toHaveBeenLastCalledWith({ idLike: 'shop', format: 'csv', gameId: 'demo' }),
    );
    await pickOption(toolbarSelect(1), 'prod');
    await waitFor(() =>
      expect(mList).toHaveBeenLastCalledWith({
        idLike: 'shop',
        format: 'csv',
        gameId: 'demo',
        env: 'prod',
      }),
    );

    // Enter and the Query button: refetch once with the current closure params
    let before = mList.mock.calls.length;
    fireEvent.keyDown(screen.getByPlaceholderText('按 id 搜索'), { key: 'Enter' });
    await waitFor(() => expect(mList.mock.calls.length).toBeGreaterThan(before));
    before = mList.mock.calls.length;
    fireEvent.click(screen.getByRole('button', { name: /查\s*询/ }));
    await waitFor(() => expect(mList.mock.calls.length).toBeGreaterThan(before));

    // Reset: clears four states then back to empty payload (the old closure's load fires first, the new empty payload's load is the fallback — anchor the last one)
    fireEvent.click(screen.getByRole('button', { name: /重\s*置/ }));
    await waitFor(() => expect(mList).toHaveBeenLastCalledWith({}));
    expect((screen.getByPlaceholderText('按 id 搜索') as HTMLInputElement).value).toBe('');
  });

  it('全局 scope 联动：setScope 双值同步进载荷（merge 语义只增不减）', async () => {
    renderPage();
    await waitRows();

    act(() => setScope({ gameId: 'demo', env: 'prod' }));
    await waitFor(() => expect(mList).toHaveBeenLastCalledWith({ gameId: 'demo', env: 'prod' }));

    // switch game: env persists (store merge), the page only syncs truthy values
    act(() => setScope({ gameId: 'gameX' }));
    await waitFor(() => expect(mList).toHaveBeenLastCalledWith({ gameId: 'gameX', env: 'prod' }));
  });

  it('load 失败 toast + 响应缺省双右翼（{} / undefined）', async () => {
    mList.mockRejectedValueOnce(new Error('list down'));
    const { unmount } = renderPage();
    expect(await screen.findByText('加载失败')).toBeInTheDocument();
    expect(screen.queryByText('cfg/shop')).not.toBeInTheDocument();
    unmount();
    // clearAllMocks does not clear the Once queue nor the counts: reset before the second render, assertions anchor only the second tree
    mList.mockClear();

    mList.mockResolvedValueOnce({} as never);
    renderPage();
    expect(await screen.findByText('配置管理')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(1));
    expect(screen.queryByText('cfg/shop')).not.toBeInTheDocument();
  });
});

describe('配置管理 编辑弹窗', () => {
  it('打开链：标题、csv 预览（\\r\\n 归一 + 空行过滤）、编辑器 value/language', async () => {
    renderPage();
    await waitRows();
    const editor = await openEditAndWait('cfg/shop');

    expect(screen.getByText('cfg/shop (csv) v3')).toBeInTheDocument();
    // csv preview: 'h1,h2\r\n\r\n1,2' -> a 2x2 cell grid (the outer list has same-text numeric cells, scope to the dialog)
    const modal = (screen.getByText('cfg/shop (csv) v3') as HTMLElement).closest(
      '.ant-modal',
    ) as HTMLElement;
    expect(within(modal).getByText('h1')).toBeInTheDocument();
    expect(within(modal).getByText('h2')).toBeInTheDocument();
    expect(within(modal).getByText('1')).toBeInTheDocument();
    expect(within(modal).getByText('2')).toBeInTheDocument();
    // jsdom's textarea value read normalizes \r\n to \n (the state side is still the original CRLF, see the save-payload assertion)
    expect(editor.value).toBe('h1,h2\n\n1,2');
    expect(editor.getAttribute('data-language')).toBe('plaintext');
  });

  it('openItem 兜底链：fmt 空 → r.format → json、version 0/undefined 尾翼、r nullish 五翼', async () => {
    renderPage();
    await waitRows();

    // fmt '' + r.format 'yaml' -> yaml; version undefined -> the title's trailing 'v'
    mGetConfig.mockResolvedValueOnce({
      id: 'cfg/blank',
      format: 'yaml',
      content: 'x: 1',
      version: undefined as unknown as number,
      gameId: '',
      env: '',
    });
    let editor = await openEditAndWait('cfg/blank');
    expect(screen.getByText('cfg/blank (yaml) v')).toBeInTheDocument();
    expect(editor.value).toBe('x: 1');
    expect(editor.getAttribute('data-language')).toBe('yaml');
    await closeLastModal('cfg/blank (yaml) v');

    // fmt '' + r.format '' -> 'json'; version 0 (falsy) -> the title's trailing is likewise 'v'
    mGetConfig.mockResolvedValueOnce({ ...DETAIL, format: '', content: '', version: 0 });
    editor = await openEditAndWait('cfg/blank');
    expect(screen.getByText('cfg/blank (json) v')).toBeInTheDocument();
    expect(editor.value).toBe('');
    expect(editor.getAttribute('data-language')).toBe('json');
    await closeLastModal('cfg/blank (json) v');

    // getConfig fails -> toast, the dialog does not open
    mGetConfig.mockRejectedValueOnce(new Error('get down'));
    const row = screen.getByText('cfg/blank').closest('tr') as HTMLElement;
    fireEvent.click(within(row).getByRole('button', { name: /编\s*辑/ }));
    expect(await screen.findByText('获取配置失败')).toBeInTheDocument();
    expect(screen.queryByTestId('code-editor')).not.toBeInTheDocument();

    // r nullish: all five ?. take the right wing -> format 'json', content ''
    mGetConfig.mockResolvedValueOnce(undefined as never);
    editor = await openEditAndWait('cfg/blank');
    expect(screen.getByText('cfg/blank (json) v')).toBeInTheDocument();
    expect(editor.value).toBe('');
  });

  it('编辑器受控 + 弹窗格式切换：language 切 json、csv 预览卸载', async () => {
    renderPage();
    await waitRows();
    const editor = await openEditAndWait('cfg/shop');

    fireEvent.change(editor, { target: { value: 'a1,b1' } });
    expect(editor.value).toBe('a1,b1');

    const modal = (screen.getByText('cfg/shop (csv) v3') as HTMLElement).closest(
      '.ant-modal',
    ) as HTMLElement;
    await pickOption(modal.querySelector('.ant-select') as HTMLElement, 'json');
    expect(editor.getAttribute('data-language')).toBe('json');
    expect(within(modal).queryByText('h1')).not.toBeInTheDocument();
    expect(editor.value).toBe('a1,b1');
  });

  it('langOf 矩阵：yml/py/xml/ini/lua/toml 行经真实页面渲染', async () => {
    renderPage();
    await waitRows();

    // the row's fmt takes priority over detail.format; the title's version takes detail.version=3
    const expectLang = async (id: string, fmt: string, lang: string) => {
      const editor = await openEditAndWait(id);
      expect(editor.getAttribute('data-language')).toBe(lang);
      await closeLastModal(`${id} (${fmt}) v3`);
    };
    await expectLang('cfg/yml', 'yml', 'yaml');
    await expectLang('cfg/py', 'py', 'python');
    await expectLang('cfg/xml', 'xml', 'xml');
    await expectLang('cfg/ini', 'ini', 'ini');
    await expectLang('cfg/edge', 'lua', 'lua');
    await expectLang('cfg/toml', 'toml', 'plaintext');
  });

  it('校验三态：通过 / errors join 透出 / 无 errors 兜底', async () => {
    renderPage();
    await waitRows();
    await openEditAndWait('cfg/shop');

    fireEvent.click(screen.getByRole('button', { name: /校\s*验/ }));
    await waitFor(() =>
      expect(mValidate).toHaveBeenCalledWith('cfg/shop', {
        format: 'csv',
        content: 'h1,h2\r\n\r\n1,2',
      }),
    );
    expect(await screen.findByText('校验通过')).toBeInTheDocument();

    mValidate.mockResolvedValueOnce({ valid: false, errors: ['bad json', 'missing key'] });
    fireEvent.click(screen.getByRole('button', { name: /校\s*验/ }));
    // the toast text is joined with \n, getByText normalizes collapsed whitespace then matches the single-space form
    expect(await screen.findByText('bad json missing key')).toBeInTheDocument();

    mValidate.mockResolvedValueOnce({ valid: false, errors: [] });
    fireEvent.click(screen.getByRole('button', { name: /校\s*验/ }));
    expect(await screen.findByText('校验失败')).toBeInTheDocument();
  });
});

describe('配置管理 保存版本', () => {
  it('成功链：载荷 + toast + 弹窗关 + reload + saveMsg 清空', async () => {
    renderPage();
    await waitRows();
    await openEditAndWait('cfg/shop');

    fireEvent.click(screen.getByRole('button', { name: /保存新版本/ }));
    expect(await screen.findByText('保存版本')).toBeInTheDocument();
    fireEvent.change(screen.getByPlaceholderText('本次修改原因（必填）'), {
      target: { value: 'fix shop' },
    });
    fireEvent.click(document.querySelector('.ant-modal-footer .ant-btn-primary') as HTMLElement);

    await waitFor(() =>
      expect(mSave).toHaveBeenCalledWith('cfg/shop', {
        gameId: 'demo',
        env: 'prod',
        format: 'csv',
        content: 'h1,h2\r\n\r\n1,2',
        message: 'fix shop',
        baseVersion: 3,
      }),
    );
    expect(await screen.findByText('已保存版本 4')).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByText('保存版本')).not.toBeInTheDocument());
    await waitFor(() => expect(mList.mock.calls.length).toBeGreaterThan(1));

    // saveMsg already cleared: the reopened save dialog's input is empty
    fireEvent.click(screen.getByRole('button', { name: /保存新版本/ }));
    expect(await screen.findByText('保存版本')).toBeInTheDocument();
    expect((screen.getByPlaceholderText('本次修改原因（必填）') as HTMLInputElement).value).toBe(
      '',
    );
    // onCancel's close wing (X triggers setSaveOpen(false), destroyOnHidden unmounts)
    await closeLastModal('保存版本');
  });

  it('回退翼与失败翼：gameId/env 回退 toolbar、baseVersion 0、message 无校验、失败保持', async () => {
    renderPage();
    await waitRows();

    // the toolbar's game select (falls back when cur.gameId is '')
    await pickOption(toolbarSelect(0), 'demo');
    await waitFor(() => expect(mList).toHaveBeenLastCalledWith({ gameId: 'demo' }));

    mGetConfig.mockResolvedValueOnce({
      ...DETAIL,
      format: 'lua',
      content: '-- z',
      version: 0,
      gameId: '',
      env: '',
    });
    await openEditAndWait('cfg/edge');
    fireEvent.click(screen.getByRole('button', { name: /保存新版本/ }));
    expect(await screen.findByText('保存版本')).toBeInTheDocument();
    // the placeholder marks "required" but doSave has no validation — the current empty-string behavior
    fireEvent.click(document.querySelector('.ant-modal-footer .ant-btn-primary') as HTMLElement);

    await waitFor(() =>
      expect(mSave).toHaveBeenCalledWith('cfg/edge', {
        gameId: 'demo',
        env: '',
        format: 'lua',
        content: '-- z',
        message: '',
        baseVersion: 0,
      }),
    );
    expect(await screen.findByText('已保存版本 4')).toBeInTheDocument();

    // the failure wing: toast + the dialog stays
    mSave.mockRejectedValueOnce(new Error('save down'));
    fireEvent.click(screen.getByRole('button', { name: /保存新版本/ }));
    expect(await screen.findByText('保存版本')).toBeInTheDocument();
    fireEvent.click(document.querySelector('.ant-modal-footer .ant-btn-primary') as HTMLElement);
    expect(await screen.findByText('保存失败')).toBeInTheDocument();
    expect(screen.getByText('保存版本')).toBeInTheDocument();

    // r?.version undefined wing: the toast surfaces 'saved version undefined' (current behavior)
    mSave.mockResolvedValueOnce({} as never);
    fireEvent.click(document.querySelector('.ant-modal-footer .ant-btn-primary') as HTMLElement);
    expect(await screen.findByText('已保存版本 undefined')).toBeInTheDocument();
  });
});

describe('配置管理 历史版本与对比', () => {
  it('历史版本列表：行渲染（createdAt 双翼）、响应缺省右翼', async () => {
    renderPage();
    await waitRows();
    await openEditAndWait('cfg/shop');

    fireEvent.click(screen.getByRole('button', { name: /历史版本/ }));
    await waitFor(() => expect(mVersions).toHaveBeenCalledWith('cfg/shop'));
    expect(await screen.findByText('m2')).toBeInTheDocument();

    const row2 = versionRow(2);
    expect(within(row2).getByText('ops')).toBeInTheDocument();
    expect(within(row2).getByText(fmtDate('2026-09-02T00:00:00Z'))).toBeInTheDocument();
    const row3 = versionRow(3);
    expect(within(row3).getByText('m3')).toBeInTheDocument();

    // response-absent right wing: {} -> empty table
    mVersions.mockResolvedValueOnce({} as never);
    await closeLastModal('历史版本');
    fireEvent.click(screen.getByRole('button', { name: /历史版本/ }));
    await waitFor(() => expect(mVersions).toHaveBeenCalledTimes(2));
    // the title hits in multiple places (same-named button in the edit dialog), anchor .ant-modal-title
    await waitFor(() =>
      expect(
        Array.from(document.querySelectorAll('.ant-modal-title')).some(
          (t) => t.textContent === '历史版本',
        ),
      ).toBe(true),
    );
    expect(screen.queryByRole('button', { name: /查\s*看/ })).not.toBeInTheDocument();

    // createdAt empty-string wing: the cell ''
    mVersions.mockResolvedValueOnce({
      key: 'cfg/shop',
      total: 1,
      versions: [mkVer(2, { createdAt: '' })],
    });
    await closeLastModal('历史版本');
    fireEvent.click(screen.getByRole('button', { name: /历史版本/ }));
    expect(await screen.findByText('m2')).toBeInTheDocument();
    expect(
      within(versionRow(2)).queryByText(fmtDate('2026-09-02T00:00:00Z')),
    ).not.toBeInTheDocument();
  });

  it('查看版本：content/format 回填、version 不动（baseVersion 语义）、verOpen 关闭、空串右翼', async () => {
    renderPage();
    await waitRows();
    await openEditAndWait('cfg/shop');

    fireEvent.click(screen.getByRole('button', { name: /历史版本/ }));
    expect(await screen.findByText('m2')).toBeInTheDocument();

    mGetVersion.mockResolvedValueOnce(mkVer(2, { value: 'old-v2', format: 'json' }));
    fireEvent.click(within(versionRow(2)).getByRole('button', { name: /查\s*看/ }));
    await waitFor(() => expect(mGetVersion).toHaveBeenCalledWith('cfg/shop', 2));
    const editor = screen.getByTestId('code-editor') as HTMLTextAreaElement;
    await waitFor(() => expect(editor.value).toBe('old-v2'));
    expect(editor.getAttribute('data-language')).toBe('json');
    // version stays 3 (the saved baseVersion semantics, does not drift with preview)
    expect(screen.getByText('cfg/shop (json) v3')).toBeInTheDocument();
    await waitFor(() =>
      expect(screen.queryByRole('button', { name: /查\s*看/ })).not.toBeInTheDocument(),
    );

    // value/format empty-string right wing: content '', format stays
    fireEvent.click(screen.getByRole('button', { name: /历史版本/ }));
    expect(await screen.findByText('m3')).toBeInTheDocument();
    mGetVersion.mockResolvedValueOnce(mkVer(3, { value: '', format: '' }));
    fireEvent.click(within(versionRow(3)).getByRole('button', { name: /查\s*看/ }));
    await waitFor(() => expect(editor.value).toBe(''));
    expect(screen.getByText('cfg/shop (json) v3')).toBeInTheDocument();
  });

  it('版本对比 add 族：桩 left/right + DiffView 加行绿底/对侧空占位/尾差/left 空双右翼', async () => {
    renderPage();
    await waitRows();
    const editor = await openEditAndWait('cfg/shop');

    // first clear the content: covers both the cur.content||'' and the DiffView (left||'') right wings
    fireEvent.change(editor, { target: { value: '' } });
    mGetVersion.mockImplementation(async (_id: string, ver: number) =>
      mkVer(ver, { value: ver === 2 ? '' : 'a\nx\ny\nb\nc' }),
    );
    fireEvent.click(screen.getByRole('button', { name: /历史版本/ }));
    expect(await screen.findByText('m2')).toBeInTheDocument();
    fireEvent.click(within(versionRow(2)).getByRole('button', { name: 'Diff' }));
    expect(await screen.findByText('版本对比')).toBeInTheDocument();
    let stub = screen.getByTestId('monaco-diff');
    expect(stub.getAttribute('data-left')).toBe('');
    expect(stub.getAttribute('data-right')).toBe('');
    await closeLastModal('版本对比');

    // add-batch: a b c -> a x y b c (x/y green background, the left panel's empty div placeholders sit at the corresponding positions)
    fireEvent.change(editor, { target: { value: 'a\nb\nc' } });
    fireEvent.click(within(versionRow(3)).getByRole('button', { name: 'Diff' }));
    expect(await screen.findByText('版本对比')).toBeInTheDocument();
    stub = screen.getByTestId('monaco-diff');
    expect(stub.getAttribute('data-left')).toBe('a\nb\nc');
    expect(stub.getAttribute('data-right')).toBe('a\nx\ny\nb\nc');
    let panes = diffPanes();
    expect(panes.leftLines()).toEqual(['a', '', '', 'b', 'c']);
    expect(panes.rightLines()).toEqual(['a', 'x', 'y', 'b', 'c']);
    expect(panes.bgOf(panes.right, 'x')).toContain('rgb(246, 255, 237)');
    expect(panes.bgOf(panes.right, 'y')).toContain('rgb(246, 255, 237)');
    await closeLastModal('版本对比');

    // add-tail: append z at the end
    mGetVersion.mockResolvedValueOnce(mkVer(3, { value: 'a\nb\nc\nz' }));
    fireEvent.click(within(versionRow(3)).getByRole('button', { name: 'Diff' }));
    expect(await screen.findByText('版本对比')).toBeInTheDocument();
    panes = diffPanes();
    expect(panes.leftLines()).toEqual(['a', 'b', 'c', '']);
    expect(panes.rightLines()).toEqual(['a', 'b', 'c', 'z']);
    expect(panes.bgOf(panes.right, 'z')).toContain('rgb(246, 255, 237)');
  });

  it('版本对比 del 族：删行红底、批量删 + 尾删 + 单点替换（del/add 同步）', async () => {
    renderPage();
    await waitRows();
    const editor = await openEditAndWait('cfg/shop');
    fireEvent.change(editor, { target: { value: 'a\np\nq\nb\nz' } });

    mGetVersion.mockImplementation(async (_id: string, ver: number) =>
      mkVer(ver, { value: ver === 2 ? 'a\nb' : 'a\nx\nc\nb\nz' }),
    );
    fireEvent.click(screen.getByRole('button', { name: /历史版本/ }));
    expect(await screen.findByText('m2')).toBeInTheDocument();

    // del-batch (p,q red) + del-tail (z red): the right side's empty div placeholders
    fireEvent.click(within(versionRow(2)).getByRole('button', { name: 'Diff' }));
    expect(await screen.findByText('版本对比')).toBeInTheDocument();
    let panes = diffPanes();
    expect(panes.leftLines()).toEqual(['a', 'p', 'q', 'b', 'z']);
    expect(panes.rightLines()).toEqual(['a', '', '', 'b', '']);
    expect(panes.bgOf(panes.left, 'p')).toContain('rgb(255, 241, 240)');
    expect(panes.bgOf(panes.left, 'q')).toContain('rgb(255, 241, 240)');
    expect(panes.bgOf(panes.left, 'z')).toContain('rgb(255, 241, 240)');
    await closeLastModal('版本对比');

    // single-point replace: p->x, q->c (two red/green lines each, the two sides' empty placeholders interleaved)
    fireEvent.click(within(versionRow(3)).getByRole('button', { name: 'Diff' }));
    expect(await screen.findByText('版本对比')).toBeInTheDocument();
    panes = diffPanes();
    expect(panes.leftLines()).toEqual(['a', 'p', '', 'q', '', 'b', 'z']);
    expect(panes.rightLines()).toEqual(['a', '', 'x', '', 'c', 'b', 'z']);
    expect(panes.bgOf(panes.left, 'p')).toContain('rgb(255, 241, 240)');
    expect(panes.bgOf(panes.right, 'x')).toContain('rgb(246, 255, 237)');
    expect(panes.bgOf(panes.right, 'c')).toContain('rgb(246, 255, 237)');
  });

  it('回滚：confirm 文案 + onOk 载荷 + 成功链；getVersion undefined 双右翼；失败翼弹窗保持', async () => {
    renderPage();
    await waitRows();
    await openEditAndWait('cfg/shop');

    fireEvent.click(screen.getByRole('button', { name: /历史版本/ }));
    expect(await screen.findByText('m2')).toBeInTheDocument();

    mGetVersion.mockResolvedValueOnce(mkVer(2, { value: 'rb-content', format: 'json' }));
    fireEvent.click(within(versionRow(2)).getByRole('button', { name: /回\s*滚/ }));
    const confirm1 = await waitFor(() => {
      const el = Array.from(document.querySelectorAll('.ant-modal-confirm')).find((m) =>
        m.textContent?.includes('确认回滚到版本 2'),
      );
      expect(el).toBeTruthy();
      return el as HTMLElement;
    });
    expect(
      within(confirm1).getByText('确认回滚到版本 2 吗？此操作将创建一个新版本。'),
    ).toBeInTheDocument();
    fireEvent.click(
      confirm1.querySelector('.ant-modal-confirm-btns .ant-btn-primary') as HTMLElement,
    );

    await waitFor(() =>
      expect(mSave).toHaveBeenCalledWith('cfg/shop', {
        gameId: 'demo',
        env: 'prod',
        format: 'json',
        content: 'rb-content',
        message: 'rollback to v2',
        baseVersion: 3,
      }),
    );
    expect(await screen.findByText('已回滚')).toBeInTheDocument();
    await waitFor(() =>
      expect(screen.queryByRole('button', { name: /查\s*看/ })).not.toBeInTheDocument(),
    );
    await waitFor(() => expect(mList.mock.calls.length).toBeGreaterThan(1));

    // getVersion undefined: format falls back to cur.format, content ''
    fireEvent.click(screen.getByRole('button', { name: /历史版本/ }));
    expect(await screen.findByText('m3')).toBeInTheDocument();
    mGetVersion.mockResolvedValueOnce(undefined as never);
    fireEvent.click(within(versionRow(3)).getByRole('button', { name: /回\s*滚/ }));
    const confirm2 = await waitFor(() => {
      const el = Array.from(document.querySelectorAll('.ant-modal-confirm')).find((m) =>
        m.textContent?.includes('确认回滚到版本 3'),
      );
      expect(el).toBeTruthy();
      return el as HTMLElement;
    });
    fireEvent.click(
      confirm2.querySelector('.ant-modal-confirm-btns .ant-btn-primary') as HTMLElement,
    );
    await waitFor(() =>
      expect(mSave).toHaveBeenLastCalledWith('cfg/shop', {
        gameId: 'demo',
        env: 'prod',
        format: 'csv',
        content: '',
        message: 'rollback to v3',
        baseVersion: 3,
      }),
    );

    // the failure wing: toast + the version dialog stays (the last success already closed the version dialog, must reopen)
    mSave.mockRejectedValueOnce(new Error('rb down'));
    mGetVersion.mockResolvedValueOnce(mkVer(2, { value: 'x' }));
    fireEvent.click(screen.getByRole('button', { name: /历史版本/ }));
    expect(await screen.findByText('m3')).toBeInTheDocument();
    fireEvent.click(within(versionRow(2)).getByRole('button', { name: /回\s*滚/ }));
    const confirm3 = await waitFor(() => {
      const el = Array.from(document.querySelectorAll('.ant-modal-confirm')).find((m) =>
        m.textContent?.includes('确认回滚到版本 2'),
      );
      expect(el).toBeTruthy();
      return el as HTMLElement;
    });
    fireEvent.click(
      confirm3.querySelector('.ant-modal-confirm-btns .ant-btn-primary') as HTMLElement,
    );
    expect(await screen.findByText('回滚失败')).toBeInTheDocument();
    expect(screen.getAllByRole('button', { name: /查\s*看/ }).length).toBeGreaterThan(0);
  });

  it('回滚载荷回退翼：cur.gameId/env/version 空 → toolbar 态与 0（回滚侧三处 || 右翼）', async () => {
    renderPage();
    await waitRows();

    mGetConfig.mockResolvedValueOnce({
      ...DETAIL,
      format: 'lua',
      content: '-- z',
      version: 0,
      gameId: '',
      env: '',
    });
    await openEditAndWait('cfg/edge');
    fireEvent.click(screen.getByRole('button', { name: /历史版本/ }));
    expect(await screen.findByText('m2')).toBeInTheDocument();

    mGetVersion.mockResolvedValueOnce(mkVer(2, { value: 'x', format: 'json' }));
    fireEvent.click(within(versionRow(2)).getByRole('button', { name: /回\s*滚/ }));
    const confirm = await waitFor(() => {
      const el = Array.from(document.querySelectorAll('.ant-modal-confirm')).find((m) =>
        m.textContent?.includes('确认回滚到版本 2'),
      );
      expect(el).toBeTruthy();
      return el as HTMLElement;
    });
    fireEvent.click(
      confirm.querySelector('.ant-modal-confirm-btns .ant-btn-primary') as HTMLElement,
    );

    // the toolbar has no game selected (''): gameId/env both fall back to '', baseVersion falls back to 0
    await waitFor(() =>
      expect(mSave).toHaveBeenLastCalledWith('cfg/edge', {
        gameId: '',
        env: '',
        format: 'json',
        content: 'x',
        message: 'rollback to v2',
        baseVersion: 0,
      }),
    );
  });
});
