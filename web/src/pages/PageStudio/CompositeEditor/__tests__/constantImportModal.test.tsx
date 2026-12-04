/**
 * ConstantImportModal (the import-constants wizard):
 * JSON import (object mapping / array form / empty-result notice / parse-
 * failure Alert),
 * Excel import (real XLSX byte streams, long-table aggregation),
 * save (empty-field notice, per-constant POST component-templates, the
 * success callback and reset, failure Alert),
 * cancel (reset + onCancel).
 *
 * Supplementary coverage (v8 branch/function gaps):
 * - the Excel parse-failure catch (PNG magic bytes deterministically make
 *   XLSX.read throw)
 * - JSON parsing throwing a non-Error value -> the "JSON parse failed"
 *   fallback (the jsonToFields mock throws a string once)
 * - empty-name constants: save's f.title || f.key dual fallback branches (the
 *   name and tree-title fallbacks)
 * - save rejecting a non-Error value -> the "save failed" fallback
 * - the Modal's top-right X (onCancel: reset + the onCancel callback)
 * - ConstantFieldsEditor onChange -> schemaToFields writing fields back (the
 *   count linkage)
 */
import React from 'react';
import { fireEvent, render, screen, waitFor, configure } from '@testing-library/react';
import * as XLSX from 'xlsx';
import { request } from '@umijs/max';
import ConstantImportModal from '../ConstantImportModal';
import { jsonToFields } from '../constants';

configure({ asyncUtilTimeout: 5000 });
jest.setTimeout(20000);

// @umijs/max uses setupTests' global mock (request is a jest.fn)
const requestMock = request as unknown as jest.Mock;

// jsonToFields is wrapped in a jest.fn (passing the real implementation through by default) so the "throw a non-Error" case
// can mockImplementationOnce once; the other cases keep the same behavior
jest.mock('../constants', () => {
  const actual = jest.requireActual('../constants');
  return { ...actual, jsonToFields: jest.fn(actual.jsonToFields) };
});

jest.mock('../ConstantFieldsEditor', () => ({
  __esModule: true,
  default: (props: { value?: string; onChange?: (v: string) => void }) => {
    // simulating the editor's submit: clicking the button writes back a single-field schema (driving the onChange -> schemaToFields chain)
    const singleFieldSchema = JSON.stringify({
      type: 'object',
      properties: { 阵营: { type: 'string', title: '阵营', enum: ['联盟', '部落'] } },
    });
    return (
      <div data-testid="constant-fields-editor">
        <button
          type="button"
          data-testid="cfe-change"
          onClick={() => props.onChange?.(singleFieldSchema)}
        >
          模拟编辑器回写
        </button>
      </div>
    );
  },
}));

function renderModal(onSaved = jest.fn()) {
  const onCancel = jest.fn();
  const utils = render(<ConstantImportModal open onCancel={onCancel} onSaved={onSaved} />);
  return { onSaved, onCancel, ...utils };
}

/** Trigger beforeUpload via the input[type=file] rendered by antd Upload */
function uploadFile(file: File) {
  const input = document.querySelector('input[type=file]') as HTMLInputElement;
  fireEvent.change(input, { target: { files: [file] } });
}

function jsonFile(content: string): File {
  return new File([content], 'consts.json', { type: 'application/json' });
}

/** Generate a real .xlsx byte stream with XLSX (the sheet name fixed to Sheet1) */
function xlsxFile(rows: string[][]): File {
  const ws = XLSX.utils.aoa_to_sheet(rows);
  const wb = XLSX.utils.book_new();
  XLSX.utils.book_append_sheet(wb, ws, 'Sheet1');
  const buf = XLSX.write(wb, { type: 'array', bookType: 'xlsx' }) as ArrayBuffer;
  return new File([buf], 'consts.xlsx', {
    type: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
  });
}

beforeEach(() => {
  jest.clearAllMocks();
  requestMock.mockReset();
});

describe('JSON 导入', () => {
  it('对象映射形态导入成功并进入预览', async () => {
    renderModal();
    uploadFile(jsonFile('{"阵营":["联盟","部落"]}'));

    await waitFor(() => expect(screen.getByText(/常量预览（1 个/)).toBeInTheDocument());
    expect(requestMock).not.toHaveBeenCalled();
  });

  it('数组形态导入成功', async () => {
    renderModal();
    uploadFile(jsonFile('[{"name":"稀有度","options":["传说","史诗"]}]'));

    await waitFor(() => expect(screen.getByText(/常量预览（1 个/)).toBeInTheDocument());
  });

  it('空结果（无可识别常量）提示 JSON 格式要求', async () => {
    renderModal();
    uploadFile(jsonFile('{"不相关": 42}'));

    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('JSON 需为'));
    expect(screen.queryByText(/常量预览/)).not.toBeInTheDocument();
  });

  it('非法 JSON 弹解析错误 Alert', async () => {
    renderModal();
    uploadFile(jsonFile('{oops'));

    await waitFor(() => screen.getByRole('alert'));
    expect(screen.getByRole('alert')).toHaveTextContent(/Unexpected|JSON/i);
  });
});

describe('Excel 导入', () => {
  it('长表：同名称多行聚合为一个常量', async () => {
    renderModal();
    // rowsToFields does not recognize a header row; it takes the data rows directly (name|value|label)
    uploadFile(
      xlsxFile([
        ['阵营', 'alliance', '联盟'],
        ['阵营', 'horde', '部落'],
      ]),
    );

    await waitFor(() => expect(screen.getByText(/常量预览（1 个/)).toBeInTheDocument());
  });

  it('宽表：逐行一个常量', async () => {
    renderModal();
    fireEvent.click(screen.getByText('宽表：名称|选项…'));
    uploadFile(
      xlsxFile([
        ['服务器', 'S1', 'S2'],
        ['渠道', 'ios'],
      ]),
    );

    await waitFor(() => expect(screen.getByText(/常量预览（2 个/)).toBeInTheDocument());
  });
});

describe('保存', () => {
  it('未导入常量时提示先导入', async () => {
    renderModal();
    fireEvent.click(screen.getByRole('button', { name: /全部保存（0 个组件）/ }));

    await waitFor(() =>
      expect(screen.getByText('请先导入常量（Excel/JSON）或添加字段')).toBeInTheDocument(),
    );
    expect(requestMock).not.toHaveBeenCalled();
  });

  it('每个常量独立 POST 保存，成功后回调并重置', async () => {
    const onSaved = jest.fn();
    renderModal(onSaved);
    uploadFile(jsonFile('{"阵营":["联盟","部落"],"稀有度":["传说"]}'));

    const saveButton = await screen.findByRole('button', {
      name: /全部保存（2 个组件）/,
    });
    expect(saveButton).toBeInTheDocument();
    fireEvent.click(saveButton);

    await waitFor(() => expect(onSaved).toHaveBeenCalledWith('2 个常量组件'));
    expect(requestMock).toHaveBeenCalledTimes(2);
    const firstBody = requestMock.mock.calls[0][1].data as {
      key: string;
      category: string;
      tree: unknown[];
    };
    expect(firstBody.key).toMatch(/^consts--/);
    expect(firstBody.category).toBe('常量');
    expect(Array.isArray(firstBody.tree)).toBe(true);
    // reset after success: back to 0 components
    expect(await screen.findByRole('button', { name: /全部保存（0 个组件）/ })).toBeInTheDocument();
  });

  it('保存失败展示错误 Alert', async () => {
    requestMock.mockRejectedValue(new Error('quota exceeded'));
    renderModal();
    uploadFile(jsonFile('{"阵营":["联盟"]}'));

    fireEvent.click(await screen.findByRole('button', { name: /全部保存（1 个组件）/ }));

    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('quota exceeded'));
  });
});

describe('取消', () => {
  it('底部取消按钮重置并回调 onCancel', async () => {
    const { onCancel } = renderModal();
    uploadFile(jsonFile('{"阵营":["联盟"]}'));
    await waitFor(() => expect(screen.getByText(/常量预览（1 个/)).toBeInTheDocument());

    fireEvent.click(screen.getByRole('button', { name: /取\s*消/ }));
    expect(onCancel).toHaveBeenCalled();
  });
});

// ==================== coverage-gap supplement (v8 branch/function) ====================

describe('Excel 解析失败（beforeUpload catch）', () => {
  it('损坏的 xlsx 字节流 → Alert 展示 XLSX 抛出的错误信息', async () => {
    renderModal();
    // garbage text gets downgraded by sheetjs to a PRN plain-text parse instead of throwing;
    // PNG magic bytes take the firstbyte dispatch and deterministically throw Error('PNG Image File is not a spreadsheet')
    const pngBytes = new File(
      [new Uint8Array([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a])],
      'broken.xlsx',
      { type: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet' },
    );
    uploadFile(pngBytes);

    await waitFor(() =>
      expect(screen.getByRole('alert')).toHaveTextContent('PNG Image File is not a spreadsheet'),
    );
    expect(screen.queryByText(/常量预览/)).not.toBeInTheDocument();
  });
});

describe('JSON 解析抛非 Error 值（防御兜底）', () => {
  it('jsonToFields 抛出原始字符串 → 提示「JSON 解析失败」', async () => {
    // throwing a non-Error value once: hits e instanceof Error's false branch (the intl fallback copy)
    (jsonToFields as unknown as jest.Mock).mockImplementationOnce(() => {
      throw '原始字符串异常';
    });
    renderModal();
    uploadFile(jsonFile('{"阵营":["联盟"]}'));

    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('JSON 解析失败'));
  });
});

describe('空名常量兜底（f.title || f.key）', () => {
  it('空字符串常量名：保存的模板 name 与 tree 标题回退空值', async () => {
    const onSaved = jest.fn();
    renderModal(onSaved);
    // an empty-string object key: jsonToFields filters by options only, producing fields with both title and key empty
    uploadFile(jsonFile('{"": ["联盟"]}'));

    fireEvent.click(await screen.findByRole('button', { name: /全部保存（1 个组件）/ }));
    await waitFor(() => expect(onSaved).toHaveBeenCalledWith('1 个常量组件'));

    const body = requestMock.mock.calls[0][1].data as {
      key: string;
      name: { 'zh-CN': string; 'en-US': string };
      tree: Array<{ props: { title?: string } }>;
    };
    expect(body.key).toMatch(/^consts--/);
    // f.title || f.key both branches (zh-CN/en-US) + the staticFormNodeFromFields title fallback
    expect(body.name).toEqual({ 'zh-CN': '', 'en-US': '' });
    expect(body.tree[0]?.props.title).toBe('');
  });
});

describe('保存失败（reject 非 Error 值）', () => {
  it('request reject 字符串 → 提示「保存失败」兜底', async () => {
    requestMock.mockRejectedValue('配额超限');
    renderModal();
    uploadFile(jsonFile('{"阵营":["联盟"]}'));

    fireEvent.click(await screen.findByRole('button', { name: /全部保存（1 个组件）/ }));

    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('保存失败'));
  });
});

describe('右上角 X 关闭（Modal onCancel）', () => {
  it('X 按钮：重置字段并回调 onCancel', async () => {
    const { onCancel } = renderModal();
    uploadFile(jsonFile('{"阵营":["联盟"]}'));
    await waitFor(() => expect(screen.getByText(/常量预览（1 个/)).toBeInTheDocument());

    const closeIcon = document.querySelector('.ant-modal-close') as HTMLElement | null;
    expect(closeIcon).not.toBeNull();
    fireEvent.click(closeIcon as HTMLElement);
    expect(onCancel).toHaveBeenCalledTimes(1);
    // the reset took effect: the save count zeroes out
    await waitFor(() =>
      expect(screen.getByRole('button', { name: /全部保存（0 个组件）/ })).toBeInTheDocument(),
    );
  });
});

describe('常量预览编辑器回写（ConstantFieldsEditor onChange）', () => {
  it('编辑器回写单字段 schema → fields 经 schemaToFields 收敛（计数联动）', async () => {
    renderModal();
    uploadFile(jsonFile('[{"name":"甲","options":["a"]},{"name":"乙","options":["b"]}]'));
    expect(await screen.findByRole('button', { name: /全部保存（2 个组件）/ })).toBeInTheDocument();

    // the mock editor's write-back button -> onChange(schema) -> setFields(schemaToFields(schema))
    fireEvent.click(screen.getByTestId('cfe-change'));
    await waitFor(() =>
      expect(screen.getByRole('button', { name: /全部保存（1 个组件）/ })).toBeInTheDocument(),
    );
  });
});
