/**
 * Function permission config page unit tests (coverage gap round:
 * Permissions/index.tsx went from 222 lines at 0% to closed out; the then-top
 * of the zero-test cluster list).
 *
 * Contracts locked:
 * - Mount: fetchSummary -> getFunctionSummary() (no args) -> array row render
 *   (function id / displayName.zh / verbs Tag / scopes Tag / edit link);
 * - Column render fallback: a row missing the permissions field (the backend
 *   JSON omission shape) -> the `(r.permissions?.verbs || [])`/scopes right
 *   arms -> a space with no Tag;
 * - reload failure: reject Error -> e.message toast; reject non-Error (a
 *   string) -> the intl fallback (id echoed); finally settles loading with no
 *   blank screen;
 * - Edit: the inline edit entry -> getAdminFunctionPermissions(fid) ->
 *   permDraft lands in the form (verbs/scopes tags echoed + zh-copy dynamic
 *   inputs' initialValues echoed + only configured verbs get input boxes); a
 *   permissions-missing row -> empty form + no input boxes in the zh group
 *   (empty formI18nKeys && the permDraft.verbs || [] right arm);
 * - Save: values.verbs/scopes taken directly ->
 *   setAdminFunctionPermissions(fid,
 *   {verbs, scopes, defaults: draft.slice(), i18n_zh: only non-empty-string
 *   keys}) -> success toast + modal closes + re-fetch; i18n_zh only collects
 *   keys with a value that is a string (a verb whose initialValue '' stays out
 *   of the payload);
 * - Dynamic zh inputs: appending to the verbs tags -> onChange setFormI18nKeys
 *   -> the zh group immediately renders the new verb's input box (the
 *   formI18nKeys left arm) -> its value enters the payload;
 * - Save failure: reject Error / non-Error both arms -> error toast +
 *   return false keeps the modal;
 * - Cancel: onOpenChange(false) -> setEditing(null) closes.
 *
 * Mock setup: the three services/api/{functions-enhanced,admin} functions via
 * jest.mock; a local @umijs/max formatMessage mock -- this page's intl calls
 * carry NO defaultMessage (id-only), and the mock returns
 * `defaultMessage ?? id ?? ''` making titles/buttons/toasts deterministically
 * visible (the title's colon-fid suffix, the edit link and the success copy
 * asserted by id); pro-components spread requireActual (real ProTable/
 * ModalForm/ProFormSelect) + a PageContainer stub; a real antd App wrapper
 * (a real App.useApp().message instance; toast text asserted through the
 * portal).
 *
 * Incidental fix (regression-locked; landed in production code): editing used
 * to setEditing first and await fetchPermissions after -- ModalForm content
 * mounted at open-flip-true with the stale permDraft ({} the first time), and
 * antd initialValue does not replay on prop changes after mount:
 * (1) in edit mode the verbs/scopes tags always displayed empty (placeholder
 * forever); (2) because the tags onChange overwrites the whole store group,
 * after adding/removing a single tag values.verbs became the small manual set,
 * and submitting silently dropped the existing verbs/scopes/i18n (save losing
 * values); (3) the form store survived across open/close (no destroyOnHidden),
 * so a second edit reused the first open's stale values.
 * Fix = fetch permissions first and land state in the same batch as setEditing
 * + reset formI18nKeys on open + modalProps.destroyOnHidden; the two assertion
 * groups "edit echoes read/write tags" and "after appending exec, i18n_zh
 * still contains read" are the regression locks (pre-fix live evidence: tags
 * always empty, the zh inputs rendered only for manually-added keys).
 *
 * Status-quo locks / boundaries (honest list; no fabricated cases, no
 * defensive branch deletions):
 * 1. fetchSummary's `Array.isArray(res)` right arm -- the getFunctionSummary
 *    normalize layer always returns FunctionSummary[] (unifying
 *    FunctionSummaryListResponse | Raw[]); resolving a non-array violates the
 *    return type and counts as fabrication. Registered.
 * 2. The `perm || {}` right arm -- getAdminFunctionPermissions always returns
 *    `res?.permissions || {}`; null/undefined shapes violate the return type,
 *    registered; the {} shape is genuinely covered via the permissions-missing
 *    row (empty form state + the empty-form direct-submit chain).
 * 3. onFinish's three-segment `values.verbs || permDraft.verbs || []` chain --
 *    fully-configured rows take the left arm (form values directly); a
 *    permissions-missing row's empty-form direct submit takes the middle+tail
 *    arms (values.verbs undefined -> draft undefined -> []; scopes/defaults in
 *    the same family), all genuinely covered. The mixed state "values.verbs is
 *    a left value while draft has data" existed only in the pre-fix race (the
 *    modal mounted before the draft landed) and is unreachable after the fix.
 * 4. `(verbs || [])` (the forEach collection site) -- verbs is the chain result
 *    and always truthy; the right arm is registered as defensive.
 * 5. The verbs Select onChange's `(vals as string[]) || []` right arm -- antd
 *    tags-mode onChange always passes an array. Registered.
 * 6. reload/onFinish's `e instanceof Error` both arms are genuinely reached
 *    (Error / string rejects); the i18n collection's non-string arm of
 *    `typeof val === 'string'` -- ProFormText values are always
 *    string|undefined. Registered.
 * 7. The edit onClick has no catch -- a fetchPermissions reject becomes an
 *    unhandled rejection and the modal never opens (post-fix: fetch first,
 *    then open); the established stance across sibling pages, no fabricated
 *    reject scenarios.
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import PermissionsPage from '../index';
import { getAdminFunctionPermissions, setAdminFunctionPermissions } from '@/services/api/admin';
import { getFunctionSummary } from '@/services/api/functions-enhanced';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/functions-enhanced', () => ({
  getFunctionSummary: jest.fn(),
}));

jest.mock('@/services/api/admin', () => ({
  getAdminFunctionPermissions: jest.fn(),
  setAdminFunctionPermissions: jest.fn(),
}));

// This page's intl is all id-only (no defaultMessage) -- the mock returns the id so copy is visible
jest.mock('@umijs/max', () => {
  const fmt = (opts: { id?: string; defaultMessage?: string }, values?: Record<string, string>) => {
    let msg = opts.defaultMessage ?? opts.id ?? '';
    if (values) {
      for (const [k, v] of Object.entries(values)) msg = msg.split(`{${k}}`).join(v);
    }
    return msg;
  };
  const intl = { formatMessage: fmt, locale: 'zh-CN' };
  return {
    useIntl: () => intl,
    FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
      <>{defaultMessage ?? ''}</>
    ),
  };
});

jest.mock('@ant-design/pro-components', () => ({
  ...jest.requireActual('@ant-design/pro-components'),
  PageContainer: ({ children }: { children?: React.ReactNode }) => <div>{children}</div>,
}));

const mSummary = getFunctionSummary as jest.MockedFunction<typeof getFunctionSummary>;
const mGetPerms = getAdminFunctionPermissions as jest.MockedFunction<
  typeof getAdminFunctionPermissions
>;
const mSetPerms = setAdminFunctionPermissions as jest.MockedFunction<
  typeof setAdminFunctionPermissions
>;

// Row 1: fully configured (verbs/scopes/defaults/i18n_zh); row 2: missing the permissions field
// (column-render right arm + empty form); row 3: empty permissions object (the empty-array left arm)
const ROWS = [
  {
    id: 'fn.edit.full',
    displayName: { zh: '全量函数' },
    permissions: {
      verbs: ['read', 'write'],
      scopes: ['game', 'env'],
      defaults: [{ role: 'admin', verbs: ['read'] }],
      i18n_zh: { read: '读', write: '' },
    },
  },
  { id: 'fn.bare', displayName: { zh: '裸函数' } },
  { id: 'fn.empty', displayName: { zh: '空配置' }, permissions: {} },
];

function renderPage() {
  return render(<PermissionsPage />);
}

/** The ModalForm primary submit button (the primary button inside the footer) */
function footerOk() {
  const footer = document.querySelector('.ant-modal-footer') as HTMLElement;
  return within(footer).getByRole('button', { name: /确\s*认/ });
}

async function waitLoaded() {
  await waitFor(() => expect(mSummary).toHaveBeenCalledTimes(1));
  await waitFor(() => expect(screen.getByText('fn.edit.full')).toBeInTheDocument());
}

beforeEach(() => {
  jest.clearAllMocks();
  mSummary.mockResolvedValue(ROWS as never);
  mGetPerms.mockResolvedValue({} as never);
  mSetPerms.mockResolvedValue(undefined as never);
});

describe('函数权限配置 挂载与列表', () => {
  it('首拉无参 + 列渲染（id/名称/verbs/scopes Tag/编辑链接）', async () => {
    renderPage();
    await waitLoaded();

    expect(mSummary).toHaveBeenCalledWith();

    const table = document.querySelector('.ant-table') as HTMLElement;
    expect(within(table).getByText('fn.edit.full')).toBeInTheDocument();
    expect(within(table).getByText('全量函数')).toBeInTheDocument();
    // verbs/scopes Tags (column titles are id strings; the Tag text is the business value)
    expect(within(table).getAllByText('read').length).toBeGreaterThan(0);
    expect(within(table).getByText('write')).toBeInTheDocument();
    expect(within(table).getByText('game')).toBeInTheDocument();
    expect(within(table).getByText('env')).toBeInTheDocument();
    // The edit link renders per id string, x3 (intl id-only)
    expect(screen.getAllByText('pages.permissions.edit.button')).toHaveLength(3);
  });

  it('行缺 permissions / 空配置 → verbs/scopes 格无 Tag（|| 右翼）', async () => {
    renderPage();
    await waitLoaded();

    const table = document.querySelector('.ant-table') as HTMLElement;
    const bareRow = (await within(table).findByText('fn.bare')).closest('tr') as HTMLElement;
    expect(within(bareRow).queryByText('read')).not.toBeInTheDocument();
    expect(within(bareRow).queryByText('game')).not.toBeInTheDocument();
    const emptyRow = within(table).getByText('fn.empty').closest('tr') as HTMLElement;
    expect(within(emptyRow).queryByText('read')).not.toBeInTheDocument();
  });

  it('加载失败：reject Error → e.message toast；非 Error → intl id 兜底', async () => {
    mSummary.mockRejectedValueOnce(new Error('summary down'));
    renderPage();
    expect(await screen.findByText('summary down')).toBeInTheDocument();

    // Non-Error (string) wing: e instanceof Error false -> formatMessage(id)
    // (the first render never unmounted and its toast says 'summary down', so the id copy appears once, in the second render)
    mSummary.mockRejectedValueOnce('raw string' as never);
    renderPage();
    expect(await screen.findAllByText('pages.permissions.load.error')).toHaveLength(1);
  });
});

describe('函数权限配置 编辑弹窗', () => {
  it('行编辑：拉权限 + 标题内插 + tags/中文输入回显（仅配置过的 verb 有输入框）', async () => {
    mGetPerms.mockResolvedValueOnce(ROWS[0].permissions as never);
    renderPage();
    await waitLoaded();

    const table = document.querySelector('.ant-table') as HTMLElement;
    const row = within(table).getByText('fn.edit.full').closest('tr') as HTMLElement;
    fireEvent.click(within(row).getByText('pages.permissions.edit.button'));

    expect(mGetPerms).toHaveBeenCalledWith('fn.edit.full');
    await waitFor(() => {
      expect(document.querySelector('.ant-modal-title')).toHaveTextContent(
        'pages.permissions.configure：fn.edit.full',
      );
    });
    // verbs/scopes tags echoed (the two Select roots' textContent inside the modal)
    const selects = () =>
      Array.from(document.querySelectorAll('.ant-modal .ant-select')) as HTMLElement[];
    await waitFor(() => expect(selects()[0]?.textContent).toContain('read'));
    expect(selects()[0].textContent).toContain('write');
    expect(selects()[1].textContent).toContain('game');
    // zh input echo: read -> the zh label for read (write's '' echoes no non-empty value)
    expect(screen.getByDisplayValue('读')).toBeInTheDocument();
    // Only the read/write keys get input boxes (empty formI18nKeys -> the permDraft.verbs right branch)
    expect(screen.getAllByDisplayValue('读')).toHaveLength(1);
    const modal = document.querySelector('.ant-modal') as HTMLElement;
    expect(
      within(modal).getAllByPlaceholderText('pages.permissions.verb.chinese.placeholder').length,
    ).toBe(2);
  });

  it('缺 permissions 行 → 空表单 + 中文组无输入框（permDraft.verbs || [] 右翼）', async () => {
    mGetPerms.mockResolvedValueOnce({} as never);
    renderPage();
    await waitLoaded();

    const table = document.querySelector('.ant-table') as HTMLElement;
    const row = within(table).getByText('fn.bare').closest('tr') as HTMLElement;
    fireEvent.click(within(row).getByText('pages.permissions.edit.button'));

    await waitFor(() => {
      expect(document.querySelector('.ant-modal-title')).toHaveTextContent(
        'pages.permissions.configure：fn.bare',
      );
    });
    expect(
      document.querySelectorAll('.ant-modal .ant-select input, .ant-modal input').length,
    ).toBeGreaterThanOrEqual(2); // the verbs + scopes tag inputs
    // The zh group renders no ProFormText inputs (no placeholder-driven dynamic boxes)
    expect(
      document.querySelectorAll(
        '.ant-modal input[placeholder="pages.permissions.verb.chinese.placeholder"]',
      ).length,
    ).toBe(0);

    // Empty-form direct submit: values.verbs/scopes undefined -> the middle/tail
    // arms of `|| permDraft.* || []` land [] across the chain (defaults likewise via the (draft || []).slice() right arm) + i18n_zh as an empty object
    fireEvent.click(footerOk());
    await waitFor(() => expect(mSetPerms).toHaveBeenCalledTimes(1));
    expect(mSetPerms).toHaveBeenCalledWith('fn.bare', {
      verbs: [],
      scopes: [],
      defaults: [],
      i18n_zh: {},
    });
    expect(await screen.findByText('pages.permissions.save.success')).toBeInTheDocument();
  });

  it('保存主链：载荷（i18n_zh 只收非空串键）+ success toast + 关闭 + 重拉', async () => {
    mGetPerms.mockResolvedValueOnce(ROWS[0].permissions as never);
    renderPage();
    await waitLoaded();

    const table = document.querySelector('.ant-table') as HTMLElement;
    const row = within(table).getByText('fn.edit.full').closest('tr') as HTMLElement;
    fireEvent.click(within(row).getByText('pages.permissions.edit.button'));
    await waitFor(() => expect(mGetPerms).toHaveBeenCalledTimes(1));

    fireEvent.click(footerOk());

    await waitFor(() => expect(mSetPerms).toHaveBeenCalledTimes(1));
    expect(mSetPerms).toHaveBeenCalledWith('fn.edit.full', {
      verbs: ['read', 'write'],
      scopes: ['game', 'env'],
      defaults: [{ role: 'admin', verbs: ['read'] }],
      i18n_zh: { read: '读' }, // write's initialValue '' is falsy -> stays out of the payload
    });
    expect(await screen.findByText('pages.permissions.save.success')).toBeInTheDocument();
    await waitFor(() => expect(mSummary).toHaveBeenCalledTimes(2));
    // Close (ModalForm without destroyOnHidden -> either a display:none leftover or unmount)
    await waitFor(() => {
      const modal = document.querySelector('.ant-modal') as HTMLElement | null;
      if (modal) expect(modal.style.display).toBe('none');
    });
  });

  it('追加 verb → 动态中文输入渲染（formI18nKeys 左翼）→ 填值进 payload', async () => {
    mGetPerms.mockResolvedValueOnce(ROWS[0].permissions as never);
    renderPage();
    await waitLoaded();

    const table = document.querySelector('.ant-table') as HTMLElement;
    const row = within(table).getByText('fn.edit.full').closest('tr') as HTMLElement;
    fireEvent.click(within(row).getByText('pages.permissions.edit.button'));
    await waitFor(() => expect(screen.getByDisplayValue('读')).toBeInTheDocument());

    // Appending exec to the verbs tags: Enter submits the first token
    const verbsSelect = document.querySelectorAll('.ant-modal .ant-select')[0] as HTMLElement;
    const input = verbsSelect.querySelector('input') as HTMLInputElement;
    fireEvent.mouseDown(verbsSelect);
    fireEvent.change(input, { target: { value: 'exec' } });
    fireEvent.keyDown(input, { key: 'Enter', code: 'Enter', keyCode: 13 });
    await waitFor(() => expect(verbsSelect.textContent).toContain('exec'));

    // formI18nKeys -> [read, write, exec]; the zh group immediately renders a third input box
    const zhInputs = () =>
      Array.from(
        document.querySelectorAll(
          '.ant-modal input[placeholder="pages.permissions.verb.chinese.placeholder"]',
        ),
      ) as HTMLInputElement[];
    await waitFor(() => expect(zhInputs().length).toBe(3));
    fireEvent.change(zhInputs()[2], { target: { value: '执' } });

    fireEvent.click(footerOk());
    await waitFor(() =>
      expect(mSetPerms).toHaveBeenCalledWith(
        'fn.edit.full',
        expect.objectContaining({ i18n_zh: { read: '读', exec: '执' } }),
      ),
    );
  });

  it('保存失败：Error / 非 Error 双翼 → error toast + 弹窗保持', async () => {
    mGetPerms.mockResolvedValueOnce(ROWS[0].permissions as never);
    renderPage();
    await waitLoaded();

    const table = document.querySelector('.ant-table') as HTMLElement;
    const row = within(table).getByText('fn.edit.full').closest('tr') as HTMLElement;
    fireEvent.click(within(row).getByText('pages.permissions.edit.button'));
    await waitFor(() => expect(mGetPerms).toHaveBeenCalledTimes(1));

    mSetPerms.mockRejectedValueOnce(new Error('denied'));
    fireEvent.click(footerOk());
    expect(await screen.findByText('denied')).toBeInTheDocument();
    expect(document.querySelector('.ant-modal')).not.toBeNull();

    mSetPerms.mockRejectedValueOnce('raw fail' as never);
    fireEvent.click(footerOk());
    expect(await screen.findAllByText('pages.permissions.save.error')).toHaveLength(1);
    // return false -> the modal stays
    expect((document.querySelector('.ant-modal') as HTMLElement).style.display).not.toBe('none');
  });

  it('取消关闭：onOpenChange(false) → setEditing(null)', async () => {
    mGetPerms.mockResolvedValueOnce(ROWS[0].permissions as never);
    renderPage();
    await waitLoaded();

    const table = document.querySelector('.ant-table') as HTMLElement;
    const row = within(table).getByText('fn.edit.full').closest('tr') as HTMLElement;
    fireEvent.click(within(row).getByText('pages.permissions.edit.button'));
    await waitFor(() => expect(mGetPerms).toHaveBeenCalledTimes(1));

    const footer = document.querySelector('.ant-modal-footer') as HTMLElement;
    fireEvent.click(within(footer).getByRole('button', { name: /取\s*消/ }));
    await waitFor(() => {
      const modal = document.querySelector('.ant-modal') as HTMLElement | null;
      if (modal) expect(modal.style.display).toBe('none');
    });
    expect(mSetPerms).not.toHaveBeenCalled();
  });
});
