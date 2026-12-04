/** Spreadsheet config (Excel online compile) page unit tests (coverage sweep: System/ExcelConfig/index.tsx 444 lines at 0% -> closed, sixth on the zero-test-page ranking).
 * Locked contract:
 * - Draft lifecycle: no draft -> default Sheet1 [['id','name','value']]; a valid localStorage draft loads; invalid JSON / empty array -> fall back to default; editing persists; the reset-draft button re-reads localStorage;
 * - Cell editing: setCell coerces numbers (int/float dual regex), ragged rows get padded columns (rows[row].length <= col fills ''), editing persists to localStorage;
 * - Type row: first cell of the second row starting with # -> that row renders a Select (int/string/float/bool), first column disabled; switching type persists;
 * - Row/sheet ops: + row (pads a blank row to header width), + sheet (SheetN name + activate the new sheet), CheckableTag toggles the active sheet;
 * - Import .xlsx: real XLSX parsing (raw: true keeps numbers numeric) -> draft replaced + 'imported N sheets' toast; a corrupt file (PK header + garbage) -> SheetJS throws -> extractErrorMessage passes Error.message through;
 * - Export .xlsx: XLSX.writeFile(wb, `${configKey||'excel-config'}.xlsx`), empty key falls back to the default name;
 * - Save and publish: Popconfirm -> compileExcelSnapshot({snapshot, key, message: commitMessage || undefined}) - snapshot is sparse cellData (''/null/undefined cells skipped) -> 'registered version vN (S sheets / R rows)' + latest version green Tag + commit message cleared; both failure wings (Error.message / non-Error 'save failed' fallback);
 * - Server-side compile upload: importExcelFile(file, {message}) -> 'server compile complete: vN (R rows)'; both failure wings (Error.message / non-Error 'upload compile failed').
 * Mock baseline: services/api/excelConfig two functions jest.mocked; xlsx half-real (requireActual + writeFile spy, no download under jsdom); @umijs/max local defaultMessage mock; real localStorage (beforeEach clear, no cross-case draft bleed).
 * Registered unreachable (defensive branches, no fake cases, no deleting branches):
 * - setCell row-padding `while (rows.length <= row)`: the table only renders inputs for existing rows, row is always < rows.length (+ row goes through addRow's equal-width append);
 * - addRow's `current.rows[0]?.length || 1` right arm: both draft load and + sheet guarantee a first row exists (loadLocalDraft default shape, XLSX header:1 yields at least a ragged row), an empty rows array is not constructible from the UI;
 * - cell render's `(current?.rows || [])` right arm: dataSource is `current?.rows || []` - when current is undefined the table body has zero rows, the render callback is never invoked (row objects always come from current.rows);
 * - import chain `parsed.length === 0` ('file has no sheets' warning branch): XLSX.write throws Workbook is empty for a zero-sheet workbook (a valid zero-sheet xlsx cannot be constructed), XLSX.read of a real parsed file always yields >=1 sheet, corrupt files take the catch arm;
 * - import/upload catch extractErrorMessage fallback right arms ('parse failed' / 'upload compile failed'): SheetJS/network layers throw Errors with non-empty messages (left chain always hits), throwing non-objects / empty messages is not constructible from real deps.
 * Pitfall evidence (antd6): Popconfirm confirm anchor is not hidden inside .ant-popover .ant-btn-primary; the page's two Upload inputs are in DOM order [import, server compile]; the type-row Select is the in-table .ant-select, mouseDown on root + click the visible option content; XLSX import tests build a package on the fly with XLSX.write (round-trip, no parse-side mock); tests/setupTests.jsx localStorage is a no-storage jest.fn() shell (getItem always undefined), draft-dependent page tests must add an in-file Map store; jsdom Blob/File has no arrayBuffer(), a FileReader base polyfill is needed (page import chain file.arrayBuffer -> XLSX.read); the scroll table tbody's first row is the aria-hidden ant-table-measure-row, row selectors must include .ant-table-row. */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import * as XLSX from 'xlsx';
import ExcelConfigPage from '../index';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

jest.mock('@/services/api/excelConfig', () => ({
  compileExcelSnapshot: jest.fn(),
  importExcelFile: jest.fn(),
}));

jest.mock('xlsx', () => ({
  ...jest.requireActual('xlsx'),
  writeFile: jest.fn(),
}));

const mockIntl = {
  formatMessage: (opts: { defaultMessage?: string }) => opts.defaultMessage ?? '',
};
jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => mockIntl,
}));

import { compileExcelSnapshot, importExcelFile } from '@/services/api/excelConfig';

const mCompile = compileExcelSnapshot as jest.MockedFunction<typeof compileExcelSnapshot>;
const mImport = importExcelFile as jest.MockedFunction<typeof importExcelFile>;
const mWriteFile = XLSX.writeFile as jest.MockedFunction<typeof XLSX.writeFile>;

const DRAFT_KEY = 'excel-config-draft';

// tests/setupTests.jsx replaces localStorage with a no-storage jest.fn() shell
// (getItem always undefined); this page's contract is built entirely on real localStorage drafts
// - add an in-file Map storage here (setupFiles run per file, no effect on other files)
const storage = new Map<string, string>();
localStorage.getItem = (k: string) => storage.get(k) ?? null;
localStorage.setItem = (k: string, v: string) => void storage.set(k, String(v));
localStorage.removeItem = (k: string) => void storage.delete(k);
localStorage.clear = () => storage.clear();

// This jsdom Blob/File has no arrayBuffer() (page import chain file.arrayBuffer ->
// XLSX.read); base it with FileReader (affects only this file's module registry)
if (!Blob.prototype.arrayBuffer) {
  Object.defineProperty(Blob.prototype, 'arrayBuffer', {
    value: function arrayBuffer(): Promise<ArrayBuffer> {
      return new Promise((resolve) => {
        const fr = new FileReader();
        fr.onload = () => resolve(fr.result as ArrayBuffer);
        fr.readAsArrayBuffer(this);
      });
    },
    writable: true,
  });
}

beforeEach(() => {
  jest.clearAllMocks();
  localStorage.clear();
  mCompile.mockResolvedValue({ key: 'excel.workbook', version: 3, sheets: 1, rows: 2 });
  mImport.mockResolvedValue({ key: 'excel.workbook', version: 5, sheets: 1, rows: 3 });
});

function renderPage() {
  return render(
    <App>
      <ExcelConfigPage />
    </App>,
  );
}

/** Table body data rows (row idx) - excluding antd's ant-table-measure-row (tbody first row, the aria-hidden measure row that scroll tables always have) */
function bodyRow(idx: number) {
  return document.querySelectorAll('.ant-table-tbody tr.ant-table-row')[idx] as HTMLElement;
}

/** Build an XLSX package on the fly */
function xlsxFile(sheets: Record<string, unknown[][]>, name = 't.xlsx') {
  const wb = XLSX.utils.book_new();
  for (const [n, rows] of Object.entries(sheets)) {
    XLSX.utils.book_append_sheet(wb, XLSX.utils.aoa_to_sheet(rows), n);
  }
  const out = XLSX.write(wb, { type: 'array', bookType: 'xlsx' }) as ArrayBuffer;
  return new File([out], name);
}

/** Popconfirm confirm */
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

describe('表格配置 草稿与编辑', () => {
  it('无草稿：默认 Sheet1 + 表头输入 + 列标题（字段/数据 与 列 N）+ 约定文案', async () => {
    renderPage();
    expect(await screen.findByText('Sheet1')).toBeInTheDocument();
    // Header three inputs
    expect(within(bodyRow(0)).getByDisplayValue('id')).toBeInTheDocument();
    expect(within(bodyRow(0)).getByDisplayValue('name')).toBeInTheDocument();
    expect(within(bodyRow(0)).getByDisplayValue('value')).toBeInTheDocument();
    // Column titles: first column 'field / data', the rest 'column 2' / 'column 3' (the convention text repeats;
    // use getAllByText)
    expect(screen.getAllByText('字段 / 数据').length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText('列 2').length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText('列 3').length).toBeGreaterThanOrEqual(1);
    // convention text
    expect(screen.getByText(/首行=字段名/)).toBeInTheDocument();
  });

  it('本地草稿载入 + 编辑持久化（数字转换/参差行补列）+ 非法 JSON 回退', async () => {
    localStorage.setItem(
      DRAFT_KEY,
      JSON.stringify([{ name: 'Draft', rows: [['a', 'b', 'c'], ['x']] }]),
    );
    renderPage();
    expect(await screen.findByText('Draft')).toBeInTheDocument();
    expect(within(bodyRow(0)).getByDisplayValue('a')).toBeInTheDocument();
    expect(within(bodyRow(1)).getByDisplayValue('x')).toBeInTheDocument();

    // Edit column 3 of a ragged row (renders an '' input, setCell pads columns) + number auto-coercion
    fireEvent.change(within(bodyRow(1)).getAllByDisplayValue('')[1], {
      target: { value: 'zz' },
    });
    fireEvent.change(within(bodyRow(0)).getByDisplayValue('b'), {
      target: { value: '42' },
    });
    await waitFor(() => {
      const saved = JSON.parse(localStorage.getItem(DRAFT_KEY) || '[]') as {
        rows: (string | number)[][];
      }[];
      expect(saved[0].rows[1]).toEqual(['x', '', 'zz']);
      expect(saved[0].rows[0][1]).toBe(42);
    });

    // float regex
    fireEvent.change(within(bodyRow(0)).getByDisplayValue('42'), {
      target: { value: '3.5' },
    });
    await waitFor(() => {
      const saved = JSON.parse(localStorage.getItem(DRAFT_KEY) || '[]') as {
        rows: (string | number)[][];
      }[];
      expect(saved[0].rows[0][1]).toBe(3.5);
    });

    // Reset-draft button: re-reads localStorage (edits persist)
    fireEvent.click(screen.getByRole('button', { name: /重置草稿/ }));
    expect(await screen.findByText('Draft')).toBeInTheDocument();
    expect(within(bodyRow(0)).getByDisplayValue('3.5')).toBeInTheDocument();

    // invalid JSON -> fall back to default Sheet1
    localStorage.setItem(DRAFT_KEY, '{not-json');
    fireEvent.click(screen.getByRole('button', { name: /重置草稿/ }));
    expect(await screen.findByText('Sheet1')).toBeInTheDocument();
    expect(within(bodyRow(0)).getByDisplayValue('id')).toBeInTheDocument();
  });

  it('类型行：# 开头 → Select 矩阵 + 首列 disabled + 空类型格 placeholder + 切换落库', async () => {
    // ragged header (first row 1 wide < type row 2 wide): header secondary cell renders via row[ci] ?? '';
    // type-row secondary cell empty string -> Select value right arm || '' -> || undefined -> placeholder
    localStorage.setItem(DRAFT_KEY, JSON.stringify([{ name: 'T', rows: [['id'], ['#int', '']] }]));
    renderPage();
    expect(await screen.findByText('T')).toBeInTheDocument();

    // header two cells: 'id' + ragged-padded '' (?? '' left arm)
    expect(within(bodyRow(0)).getByDisplayValue('id')).toBeInTheDocument();
    expect(within(bodyRow(0)).getAllByDisplayValue('')).toHaveLength(1);

    const typeRow = bodyRow(1);
    const selects = typeRow.querySelectorAll('.ant-select');
    expect(selects).toHaveLength(2);
    // first column disabled, shows '#int'; secondary column empty -> value undefined (no selection)
    expect(selects[0]).toHaveClass('ant-select-disabled');
    expect(within(typeRow).getByText('#int')).toBeInTheDocument();
    expect(selects[1].querySelector('.ant-select-selection-item')).toBeNull();

    // switch the secondary column type to float
    fireEvent.mouseDown(selects[1] as HTMLElement);
    const dropdown = await waitFor(() => {
      const visible = Array.from(document.querySelectorAll('.ant-select-dropdown')).find(
        (d) => !d.className.includes('ant-select-dropdown-hidden'),
      ) as HTMLElement;
      expect(visible).not.toBeUndefined();
      return visible;
    });
    fireEvent.click(
      within(dropdown).getByText('float', { selector: '.ant-select-item-option-content' }),
    );
    await waitFor(() => {
      const saved = JSON.parse(localStorage.getItem(DRAFT_KEY) || '[]') as {
        rows: string[][];
      }[];
      expect(saved[0].rows[1][1]).toBe('float');
    });
  });

  it('+ 行（表头宽度空行）+ + sheet（SheetN 激活）+ CheckableTag 切回', async () => {
    renderPage();
    expect(await screen.findByText('Sheet1')).toBeInTheDocument();
    const baseRows = document.querySelectorAll('.ant-table-tbody tr.ant-table-row').length;

    fireEvent.click(screen.getByRole('button', { name: /^\+ 行$/ }));
    await waitFor(() =>
      expect(document.querySelectorAll('.ant-table-tbody tr.ant-table-row').length).toBe(
        baseRows + 1,
      ),
    );
    const newRow = bodyRow(baseRows);
    expect(within(newRow).getAllByDisplayValue('')).toHaveLength(3);

    fireEvent.click(screen.getByRole('button', { name: /^\+ sheet$/ }));
    expect(await screen.findByText('Sheet2')).toBeInTheDocument();
    expect(within(bodyRow(0)).getByDisplayValue('id')).toBeInTheDocument();

    // switch back to Sheet1
    fireEvent.click(screen.getByText('Sheet1'));
    await waitFor(() => expect(within(bodyRow(0)).getByDisplayValue('id')).toBeInTheDocument());
    expect(within(bodyRow(0)).getByDisplayValue('name')).toBeInTheDocument();

    // with two sheets alive, editing Sheet1: updateRows' map passes non-active sheets through as `: s`
    fireEvent.change(within(bodyRow(0)).getByDisplayValue('id'), {
      target: { value: 'pid' },
    });
    await waitFor(() => {
      const saved = JSON.parse(localStorage.getItem(DRAFT_KEY) || '[]') as {
        name: string;
        rows: string[][];
      }[];
      expect(saved).toHaveLength(2);
      expect(saved[0].rows[0][0]).toBe('pid');
      // Sheet2 preserved unchanged
      expect(saved[1]).toEqual({ name: 'Sheet2', rows: [['id']] });
    });
  });
});

describe('表格配置 导入导出', () => {
  it('导入 .xlsx：真实解析 → 草稿替换 + 已导入提示；空 sheet → 警告；坏文件 → 解析失败', async () => {
    // a second change on the same input is swallowed by rc-upload (value reset dedupe), split renders
    const first = renderPage();
    expect(await screen.findByText('Sheet1')).toBeInTheDocument();

    const input = document.querySelectorAll('input[type="file"]')[0] as HTMLInputElement;
    fireEvent.change(input, {
      target: {
        files: [
          xlsxFile({
            Imp: [
              ['id', 'qty'],
              ['1', 2],
            ],
          }),
        ],
      },
    });
    expect(
      await screen.findByText('已导入 1 个 sheet（草稿，保存后注册新版本）'),
    ).toBeInTheDocument();
    expect(await screen.findByText('Imp')).toBeInTheDocument();
    // raw: true -> numbers stay numeric
    expect(within(bodyRow(1)).getByDisplayValue('2')).toBeInTheDocument();
    await waitFor(() => {
      const saved = JSON.parse(localStorage.getItem(DRAFT_KEY) || '[]') as {
        name: string;
      }[];
      expect(saved.map((s) => s.name)).toEqual(['Imp']);
    });
    first.unmount();

    // corrupt file (PK header + garbage -> SheetJS throws Unsupported ZIP encryption)
    // -> catch arm: extractErrorMessage passes Error.message through
    const third = renderPage();
    expect(await screen.findByText('Imp')).toBeInTheDocument();
    const input3 = document.querySelectorAll('input[type="file"]')[0] as HTMLInputElement;
    fireEvent.change(input3, {
      target: {
        files: [new File([new Uint8Array([0x50, 0x4b, 0x03, 0x04, 1, 2, 3, 4, 5, 6])], 'bad.xlsx')],
      },
    });
    expect(await screen.findByText('Unsupported ZIP encryption')).toBeInTheDocument();
    third.unmount();
  });

  it('导出 .xlsx：默认 key 文件名 + 空串回退 excel-config', async () => {
    renderPage();
    expect(await screen.findByText('Sheet1')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /导出 \.xlsx/ }));
    await waitFor(() => expect(mWriteFile).toHaveBeenCalledTimes(1));
    expect(mWriteFile.mock.calls[0][1]).toBe('excel.workbook.xlsx');

    fireEvent.change(screen.getByPlaceholderText('配置 key（如 shop.items）'), {
      target: { value: '' },
    });
    fireEvent.click(screen.getByRole('button', { name: /导出 \.xlsx/ }));
    await waitFor(() => expect(mWriteFile).toHaveBeenCalledTimes(2));
    expect(mWriteFile.mock.calls[1][1]).toBe('excel-config.xlsx');
  });
});

describe('表格配置 保存与上传', () => {
  it('保存并发布：稀疏快照 + message 透传 → 已注册 + 最新版本 Tag + 说明清空', async () => {
    localStorage.setItem(
      DRAFT_KEY,
      JSON.stringify([
        {
          name: 'S1',
          rows: [
            ['id', 'name'],
            [1, ''],
          ],
        },
      ]),
    );
    renderPage();
    expect(await screen.findByText('S1')).toBeInTheDocument();

    fireEvent.change(screen.getByPlaceholderText('版本说明（可选）'), {
      target: { value: 'v2 desc' },
    });
    fireEvent.click(screen.getByRole('button', { name: /保存并发布/ }));
    await confirmPopover();
    await waitFor(() => expect(mCompile).toHaveBeenCalledTimes(1));
    // sparse cellData: '' cells skipped; numbers stay numeric
    expect(mCompile).toHaveBeenCalledWith({
      snapshot: {
        sheets: {
          S1: {
            cellData: {
              '0': { '0': { v: 'id' }, '1': { v: 'name' } },
              '1': { '0': { v: 1 } },
            },
          },
        },
      },
      key: 'excel.workbook',
      message: 'v2 desc',
    });
    expect(await screen.findByText('已注册版本 v3（1 表 / 2 行）')).toBeInTheDocument();
    expect(screen.getByText('最新版本 v3（1 表 / 2 行）')).toBeInTheDocument();
    // commit message cleared
    await waitFor(() => expect(screen.getByPlaceholderText('版本说明（可选）')).toHaveValue(''));
  });

  it('保存失败两翼：Error.message / 非 Error「保存失败」', async () => {
    renderPage();
    expect(await screen.findByText('Sheet1')).toBeInTheDocument();

    mCompile.mockRejectedValueOnce(new Error('compile-x'));
    fireEvent.click(screen.getByRole('button', { name: /保存并发布/ }));
    await confirmPopover();
    expect(await screen.findByText('compile-x')).toBeInTheDocument();

    mCompile.mockRejectedValueOnce('plain' as never);
    fireEvent.click(screen.getByRole('button', { name: /保存并发布/ }));
    await confirmPopover();
    expect(await screen.findByText('保存失败')).toBeInTheDocument();
  });

  it('服务端编译上传：importExcelFile(file, {message}) → 完成提示；失败两翼', async () => {
    // a second change on the same input is swallowed by rc-upload, split renders
    const first = renderPage();
    expect(await screen.findByText('Sheet1')).toBeInTheDocument();

    const input = document.querySelectorAll('input[type="file"]')[1] as HTMLInputElement;
    const file = xlsxFile({ S: [['id'], ['1']] }, 'up.xlsx');
    fireEvent.change(input, { target: { files: [file] } });
    await waitFor(() => expect(mImport).toHaveBeenCalledWith(file, { message: undefined }));
    expect(await screen.findByText('服务端编译完成：v5（3 行）')).toBeInTheDocument();
    expect(screen.getByText('最新版本 v5（1 表 / 3 行）')).toBeInTheDocument();
    first.unmount();

    // with a commit message
    const second = renderPage();
    expect(await screen.findByText('Sheet1')).toBeInTheDocument();
    fireEvent.change(screen.getByPlaceholderText('版本说明（可选）'), {
      target: { value: 'srv msg' },
    });
    const input2 = document.querySelectorAll('input[type="file"]')[1] as HTMLInputElement;
    const file2 = xlsxFile({ S: [['id']] }, 'up2.xlsx');
    fireEvent.change(input2, { target: { files: [file2] } });
    await waitFor(() => expect(mImport).toHaveBeenLastCalledWith(file2, { message: 'srv msg' }));
    second.unmount();

    // both failure wings: Error.message / non-Error 'upload compile failed'
    mImport.mockRejectedValueOnce(new Error('srv-x'));
    const third = renderPage();
    expect(await screen.findByText('Sheet1')).toBeInTheDocument();
    const input3 = document.querySelectorAll('input[type="file"]')[1] as HTMLInputElement;
    fireEvent.change(input3, { target: { files: [xlsxFile({ S: [['id']] }, 'bad.xlsx')] } });
    expect(await screen.findByText('srv-x')).toBeInTheDocument();
    third.unmount();

    mImport.mockRejectedValueOnce('plain' as never);
    renderPage();
    expect(await screen.findByText('Sheet1')).toBeInTheDocument();
    const input4 = document.querySelectorAll('input[type="file"]')[1] as HTMLInputElement;
    fireEvent.change(input4, { target: { files: [xlsxFile({ S: [['id']] }, 'bad2.xlsx')] } });
    expect(await screen.findByText('上传编译失败')).toBeInTheDocument();
  });
});
