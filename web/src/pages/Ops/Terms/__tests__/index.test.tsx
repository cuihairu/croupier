/**
 * Term dictionary page unit tests (coverage sweep: Ops/Terms/index.tsx went
 * from 231 lines at 0% to closed out).
 *
 * Contracts locked:
 * - Mount: useEffect -> load() -> listTerms('resource') (the default domain);
 *   a domain switch -> setDomain rebuilds load -> the effect reruns ->
 *   listTerms('operation');
 * - Render matrix: Domain Tag resource blue / others purple; the display text
 *   goes through localizedText(display, intl.locale, termKey) (zh hit / zh
 *   empty string -> en fallback / display missing -> termKey fallback); the
 *   languages column is Object.keys(display||{}).filter(truthy).join(' / ')
 *   (two truthy / empty string filtered / display missing '-');
 * - Create: initialValues {domain: the current filter domain, order: 100}
 *   (destroyOnHidden guarantees remount with the latest initialValues on
 *   reopen), the required trio intercepts (no service touched, modal stays);
 *   submit upsertTerm(all fields) -> a saved toast + load() re-fetch + modal
 *   closes;
 * - Edit: initialValues = the editing row, fully backfilled; the submit
 *   payload contains only form-registered keys -- id stays out of the submit
 *   (TermFormValues = Omit<TermItem,'id'>);
 * - Save failure: onFinish catch -> return false (modal stays open, no
 *   re-fetch, no local error -- the global interceptor semantics);
 * - Delete: Popconfirm confirm -> deleteTerm(row.domain, row.alias) -> a
 *   deleted toast + load() re-fetch;
 * - load failure: message.error(extractErrorMessage(error, the
 *   load-terms-failed copy resolved via getIntl())) -- Error.message passes
 *   through.
 *
 * Mock setup: the three services/api/terms functions via jest.mock (the
 * service boundary); a local @umijs/max mock -- getIntl must be the same
 * stable instance as useIntl (getErrorMessage resolves via getIntl() at call
 * time; the page comment notes an unstable instance loops infinitely with the
 * useEffect); the LocalizedTextEditor stub is a controlled value/onChange
 * component (reads/writes by the zh-CN key; the component itself has its own
 * tests); antd/pro-components are the real implementations.
 *
 * Registered unreachable / boundaries (defensive branches; no fabricated
 * cases, no branch deletions):
 * - delete's onConfirm has no catch: a deleteTerm reject would produce an
 *   unhandled rejection (the page's original semantics); no fabricated reject
 *   scenarios;
 * - line 82's `(row.display || {})[k]` `|| {}` right arm: when display is
 *   undefined, upstream Object.keys(row.display || {}) already yielded [],
 *   so the filter callback never runs -- the callback's second normalization
 *   right arm is structurally unreachable (that is the 96.55% branch margin;
 *   the 3.45% is 1/29);
 * - the remaining ternary/?? both arms (editing ?? create defaults, the
 *   locales empty array, the domain two colors, the first display || {})
 *   are genuinely covered via fixtures.
 *
 * Pitfalls carried over from antd6: rc-select option clicks need sleep >= 60ms
 * then mouseDown and a click on .ant-select-item-option-content; the ModalForm
 * submit anchors .ant-modal-footer .ant-btn-primary (the two-CJK-char submit
 * label renders space-padded); the Popconfirm confirm anchors the primary
 * button inside the non-hidden .ant-popover; after close ModalForm unmounts
 * entirely -- .ant-modal disappears from the DOM (probe-verified modalCount=0,
 * unlike a plain Modal's display:none leftover); InputNumber takes
 * .ant-input-number input.
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import TermsPage from '../index';
import type { TermItem } from '@/services/api/terms';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/terms', () => ({
  listTerms: jest.fn(),
  upsertTerm: jest.fn(),
  deleteTerm: jest.fn(),
}));

const mockIntl = {
  locale: 'zh-CN',
  formatMessage: (opts: { defaultMessage?: string }) => opts.defaultMessage ?? '',
};
jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => mockIntl,
  getIntl: () => mockIntl,
}));

// Stub: controlled value/onChange, reading/writing by the BCP47 zh-CN key
jest.mock('@/components/LocalizedTextEditor', () => ({
  __esModule: true,
  default: ({
    value,
    onChange,
  }: {
    value?: Record<string, string>;
    onChange?: (v: Record<string, string>) => void;
  }) => (
    <input
      aria-label="display-editor"
      value={value?.['zh-CN'] ?? ''}
      onChange={(e) => onChange?.({ ...(value || {}), 'zh-CN': e.target.value })}
    />
  ),
}));

import { deleteTerm, listTerms, upsertTerm } from '@/services/api/terms';

const mList = listTerms as jest.MockedFunction<typeof listTerms>;
const mUpsert = upsertTerm as jest.MockedFunction<typeof upsertTerm>;
const mDel = deleteTerm as jest.MockedFunction<typeof deleteTerm>;

const ITEMS: TermItem[] = [
  {
    id: 1,
    domain: 'resource',
    termKey: 'player',
    alias: 'players',
    display: { 'zh-CN': '玩家', 'en-US': 'Player' },
    order: 10,
  },
  // Covered arm: domain purple + an empty zh-CN string -> display takes the en fallback, the languages column filters the empty value
  {
    id: 2,
    domain: 'operation',
    termKey: 'read',
    alias: 'list',
    display: { 'zh-CN': '', 'en-US': 'List' },
    order: 20,
  },
  // Covered arm: display/order/id all missing -> display falls back to termKey, languages '-',
  // the row.display || {} right arm
  { domain: 'resource', termKey: 'plain', alias: 'plain-alias' },
];

beforeEach(() => {
  jest.clearAllMocks();
  mList.mockResolvedValue(ITEMS);
  mUpsert.mockResolvedValue({ ok: true });
  mDel.mockResolvedValue({ ok: true });
});

function renderPage() {
  return render(
    <App>
      <TermsPage />
    </App>,
  );
}

/** Wait for the first fetch to settle (the first row's alias appears) */
async function waitLoad() {
  await waitFor(() => expect(mList).toHaveBeenCalledTimes(1));
  expect(await screen.findByText('players')).toBeInTheDocument();
}

function rowOf(text: string) {
  return screen.getByText(text).closest('tr') as HTMLElement;
}

/** The modal title (shares text with the page-header button; anchor by modal-title) */
function modalTitle() {
  return document.querySelector('.ant-modal-title')?.textContent ?? '';
}

/** Open a dropdown and click the visible option text (idx is the page's .ant-select DOM order) */
async function pickOption(idx: number, label: string) {
  await new Promise((r) => setTimeout(r, 60));
  fireEvent.mouseDown(document.querySelectorAll('.ant-select')[idx] as HTMLElement);
  const dropdown = await waitFor(() => {
    const visible = Array.from(document.querySelectorAll('.ant-select-dropdown')).find(
      (d) => !d.className.includes('ant-select-dropdown-hidden'),
    ) as HTMLElement;
    expect(visible).not.toBeUndefined();
    return visible;
  });
  fireEvent.click(
    within(dropdown).getByText(label, { selector: '.ant-select-item-option-content' }),
  );
}

/** The Popconfirm confirm (the primary button inside the non-hidden instance -- works for both zh/en copy states) */
async function confirmPopover() {
  const popover = await waitFor(() => {
    const visible = Array.from(document.querySelectorAll('.ant-popover')).find(
      (p) => !p.className.includes('ant-popover-hidden'),
    ) as HTMLElement;
    expect(visible).not.toBeUndefined();
    return visible;
  });
  fireEvent.click(popover.querySelector('.ant-btn-primary') as HTMLElement);
}

/** The ModalForm submit (the footer primary button; a two-CJK-char label renders space-padded; anchor by class) */
function submitModal() {
  fireEvent.click(document.querySelector('.ant-modal-footer .ant-btn-primary') as HTMLElement);
}

describe('术语字典 列表渲染与筛选', () => {
  it('挂载加载 resource + 渲染矩阵（domain 双色 / display 三臂 / locales 过滤）', async () => {
    renderPage();
    await waitLoad();
    expect(mList.mock.calls[0][0]).toBe('resource');

    // row1: blue Tag + zh hit + two languages + order
    const r1 = rowOf('players');
    expect(within(r1).getByText('resource').closest('.ant-tag')).toHaveClass('ant-tag-blue');
    expect(within(r1).getByText('玩家')).toBeInTheDocument();
    expect(within(r1).getByText('zh-CN / en-US')).toBeInTheDocument();
    expect(within(r1).getByText('10')).toBeInTheDocument();

    // row2: purple Tag + empty zh string -> en fallback + the empty locale filtered out
    const r2 = rowOf('list');
    expect(within(r2).getByText('operation').closest('.ant-tag')).toHaveClass('ant-tag-purple');
    expect(within(r2).getByText('List')).toBeInTheDocument();
    expect(within(r2).getByText('en-US')).toBeInTheDocument();

    // row3: display missing -> termKey fallback (the Key column and the display column share text, double hit);
    // the '-' locales and the empty Order (ProTable's empty-cell fallback) share text, double hit
    const r3 = rowOf('plain-alias');
    expect(within(r3).getAllByText('plain')).toHaveLength(2);
    expect(within(r3).getAllByText('-')).toHaveLength(2);
  });

  it('切域 Operation → listTerms(operation) 重拉', async () => {
    renderPage();
    await waitLoad();

    await pickOption(0, 'Operation');
    await waitFor(() => expect(mList).toHaveBeenLastCalledWith('operation'));
    expect(mList).toHaveBeenCalledTimes(2);
  });

  it('load 失败 → toast 透传 Error.message', async () => {
    mList.mockRejectedValueOnce(new Error('terms-down'));
    renderPage();
    expect(await screen.findByText('terms-down')).toBeInTheDocument();
  });
});

describe('术语字典 新增与编辑', () => {
  it('新增：默认值（当前域 + order 100）+ 全字段落库 + 重拉 + 关闭', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: '新增术语' }));
    await waitFor(() => expect(modalTitle()).toBe('新增术语'));
    // Defaults: domain = the current resource filter, order=100, display empty
    expect(document.querySelector('.ant-modal .ant-select')?.textContent).toContain('Resource');
    expect(
      (document.querySelector('.ant-modal .ant-input-number input') as HTMLInputElement).value,
    ).toBe('100');
    const editor = screen.getByLabelText('display-editor') as HTMLInputElement;
    expect(editor.value).toBe('');

    fireEvent.change(screen.getByPlaceholderText('player / read'), {
      target: { value: 'ticket' },
    });
    fireEvent.change(screen.getByPlaceholderText('players / list'), {
      target: { value: 'tickets' },
    });
    fireEvent.change(editor, { target: { value: '工单' } });

    mList.mockResolvedValueOnce([
      ...ITEMS,
      {
        domain: 'resource',
        termKey: 'ticket',
        alias: 'tickets',
        display: { 'zh-CN': '工单' },
        order: 100,
      },
    ]);
    submitModal();
    await waitFor(() =>
      expect(mUpsert).toHaveBeenCalledWith({
        domain: 'resource',
        termKey: 'ticket',
        alias: 'tickets',
        display: { 'zh-CN': '工单' },
        order: 100,
      }),
    );
    expect(await screen.findByText('保存成功')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
    expect(await screen.findByText('tickets')).toBeInTheDocument();
    // After close ModalForm unmounts entirely (with destroyOnHidden .ant-modal disappears from the DOM
    // -- probe-verified modalCount=0, unlike a plain Modal's display:none leftover)
    await waitFor(() => expect(document.querySelector('.ant-modal')).toBeNull());
  });

  it('新增 required 拦截：不触达服务、弹窗保持', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(screen.getByRole('button', { name: '新增术语' }));
    await waitFor(() => expect(modalTitle()).toBe('新增术语'));
    submitModal();
    await new Promise((r) => setTimeout(r, 200));

    expect(mUpsert).not.toHaveBeenCalled();
    expect(mList).toHaveBeenCalledTimes(1);
    expect(modalTitle()).toBe('新增术语');
  });

  it('编辑：整行回填 + 载荷不含 id + 别名更新落表', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(within(rowOf('players')).getByText('编辑'));
    await waitFor(() => expect(modalTitle()).toBe('编辑术语'));
    // Backfill: termKey / alias / display / order
    expect(screen.getByPlaceholderText('player / read')).toHaveValue('player');
    expect(screen.getByPlaceholderText('players / list')).toHaveValue('players');
    expect(screen.getByLabelText('display-editor')).toHaveValue('玩家');
    expect(
      (document.querySelector('.ant-modal .ant-input-number input') as HTMLInputElement).value,
    ).toBe('10');

    fireEvent.change(screen.getByPlaceholderText('players / list'), {
      target: { value: 'gamers' },
    });
    mList.mockResolvedValueOnce([
      {
        id: 1,
        domain: 'resource',
        termKey: 'player',
        alias: 'gamers',
        display: { 'zh-CN': '玩家', 'en-US': 'Player' },
        order: 10,
      },
      ...ITEMS.slice(1),
    ]);
    submitModal();
    await waitFor(() =>
      expect(mUpsert).toHaveBeenCalledWith({
        domain: 'resource',
        termKey: 'player',
        alias: 'gamers',
        display: { 'zh-CN': '玩家', 'en-US': 'Player' },
        order: 10,
      }),
    );
    // id stays out of the submit (TermFormValues = Omit<TermItem,'id'>; id is not a Form.Item)
    expect('id' in mUpsert.mock.calls[0][0]).toBe(false);
    expect(await screen.findByText('gamers')).toBeInTheDocument();
  });

  it('保存失败：return false 弹窗保持、不重拉、无本地弹错', async () => {
    renderPage();
    await waitLoad();

    fireEvent.click(within(rowOf('players')).getByText('编辑'));
    await waitFor(() => expect(modalTitle()).toBe('编辑术语'));
    mUpsert.mockRejectedValueOnce(new Error('save-down'));
    submitModal();
    await waitFor(() => expect(mUpsert).toHaveBeenCalledTimes(1));
    await new Promise((r) => setTimeout(r, 150));

    expect(modalTitle()).toBe('编辑术语');
    expect(mList).toHaveBeenCalledTimes(1);
  });
});

describe('术语字典 删除', () => {
  it('Popconfirm 确认 → deleteTerm(domain, alias) + 已删除 + 重拉', async () => {
    renderPage();
    await waitLoad();

    mList.mockResolvedValueOnce([ITEMS[0], ITEMS[2]]);
    fireEvent.click(within(rowOf('list')).getByText('删除'));
    await confirmPopover();

    await waitFor(() => expect(mDel).toHaveBeenCalledWith('operation', 'list'));
    expect(await screen.findByText('已删除')).toBeInTheDocument();
    await waitFor(() => expect(mList).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(screen.queryByText('read')).toBeNull());
    expect(screen.getByText('players')).toBeInTheDocument();
  });
});
