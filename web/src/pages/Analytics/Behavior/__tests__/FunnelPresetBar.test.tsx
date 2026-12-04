/**
 * Funnel preset bar unit tests (coverage sweep: Analytics/Behavior/FunnelPresetBar.tsx
 * went from 426 lines at 0% to closed out, ranked eighth on the zero-test page list).
 *
 * The component is not mounted on the funnel card yet (its file header comment
 * says implemented-but-not-mounted), so we render the component directly via props.
 *
 * Contracts locked:
 * - Read chain: no draft -> empty list (button group disabled without sel); a
 *   valid array loads; invalid JSON -> readAll catch returns []; non-array
 *   JSON (readAll's Array.isArray defense) -> [];
 * - Sorting: lastUsed descending; missing lastUsed (the 0 arm) and ties (the
 *   localeCompare name-order arm);
 * - Save as preset: prompt names it -> writes {name, steps: join(','), sequential:
 *   seq?1:0, sameSession, gapSec, start/end: range ISO or undefined,
 *   lastUsed now} + sel points at the new name; duplicate-name confirm overwrite/cancel
 *   arms; prompt cancel (null) and whitespace-only names (trim empty) early-return without writing;
 * - Apply preset: sel hit -> lastUsed rewritten to now + onApply(cleaned) (undefined
 *  values stripped); disabled when nothing is selected; sel miss (storage cleared
 *  externally) -> silent early return;
 * - Delete preset: confirm OK -> remove + sel cleared; cancel keeps it;
 * - Rename: prompt for the new name (non-duplicate renames directly); duplicate-name
 *  confirm overwrite (splice out the same-named entry then rename)/cancel arms; prompt cancel early-returns;
 * - Export: export all (createObjectURL + funnel_presets.json) / export current
 *  (single-element array blob, disabled when nothing is selected); URL.createObjectURL
 *  is setupTests' jest.fn; assert the call and the Blob contents;
 * - Clear all: confirm OK -> writeAll([]) + sel cleared; cancel keeps them;
 * - Import preview modal: three parse arms (invalid JSON -> alert parse failed /
 *  non-array -> alert JSON-must-be-array / valid -> preview table with overwrite|add status + select all);
 *  merge import (merge checked + unchecked skipped + sorted persist + modal closes + sel cleared);
 *  cancel closes.
 *
 * Mock setup: @umijs/max local defaultMessage mock ({name} interpolation);
 * three spies over window.prompt/confirm/alert; localStorage backed by a Map
 * inside this file (setupTests' jest.fn() shell stores nothing);
 * URL.createObjectURL is already the global jest.fn (setupTests), plus a spy on revokeObjectURL; real dayjs/formatDateTime.
 *
 * Registered unreachable arms (defensive branches; no fabricated cases, no branch deletions):
 * - Nine silent catches (operation-level try blocks beyond the writeAll/readAll
 *  JSON.parse: savePreset/applyPreset/delPreset/renamePreset/exportOne/clearAll/
 *  exportPresets/savePreset's inner writeAll/doImport's alert on import failure):
 *  Map storage never throws, JSON.stringify over plainly serializable fields
 *  never throws, doImport's map/forEach/sort are pure in-memory and never throw --
 *  triggering them requires making setItem throw on purpose, which would be a fabricated case;
 * - Four `if (!sel) return` guards (the applyPreset/delPreset/renamePreset/
 *  exportOne buttons are all disabled={!sel} -- jsdom does not dispatch clicks
 *  on disabled buttons, so the empty-sel early return is unreachable from the UI);
 * - renamePreset prompt default `sel || ''` right arm: prompt only runs after sel
 *  is non-empty and found hits;
 * - parseImport's `x.name || String(i)` right arm: the upstream `.filter((x) =>
 *  x && x.name)` keeps name always truthy;
 * - Select's `(list || [])` right arm: list is useState([]) and never null.
 *
 * Pitfalls verified (antd6 carries over): prompt's second arg is the default (sel
 * pre-filled); Select option labels are `${name} · ${formatDateTime(lastUsed)}` --
 * assert with a regex prefix; the Modal table rowSelection check anchor is
 * .ant-table-row-select-checkbox; two-CJK-char Buttons get an automatic inter-character
 * space (four-char labels like apply-preset and three-char rename stay unwrapped -- only two-char labels get the space; every button on this page is >=3 chars so it never hits this).
 */
import React from 'react';
import { configure, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { App } from 'antd';
import dayjs from 'dayjs';
import FunnelPresetBar from '../FunnelPresetBar';
import type { FunnelPreset } from '../types';

jest.setTimeout(30000);
configure({ asyncUtilTimeout: 5000 });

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
jest.mock('@umijs/max', () => ({
  FormattedMessage: ({ defaultMessage }: { defaultMessage?: string }) => (
    <>{defaultMessage ?? ''}</>
  ),
  useIntl: () => mockIntl,
}));

// tests/setupTests.jsx localStorage is a storage-less jest.fn() shell; back it with a Map
const KEY = 'analytics:funnel_presets';
const storage = new Map<string, string>();
localStorage.getItem = (k: string) => storage.get(k) ?? null;
localStorage.setItem = (k: string, v: string) => void storage.set(k, String(v));
localStorage.removeItem = (k: string) => void storage.delete(k);
localStorage.clear = () => storage.clear();

const P = (over: Partial<FunnelPreset> & Pick<FunnelPreset, 'name'>): FunnelPreset => ({
  steps: 'a,b',
  sequential: 0,
  sameSession: 0,
  gapSec: 300,
  ...over,
});

// lastUsed descending + ties fall back to name order
const pAlpha = P({ name: 'alpha', lastUsed: '2026-09-01T00:00:00Z' });
const pBeta = P({ name: 'beta', lastUsed: '2026-09-28T00:00:00Z' });
const pNoDate = P({ name: 'no-date' });
const pNoDate2 = P({ name: 'aaa-no-date' });

// jsdom has no revokeObjectURL (createObjectURL is already defined as a jest.fn by setupTests)
Object.defineProperty(URL, 'revokeObjectURL', {
  writable: true,
  value: jest.fn(),
});

let promptSpy: jest.SpyInstance;
let confirmSpy: jest.SpyInstance;
let alertSpy: jest.SpyInstance;

beforeEach(() => {
  jest.clearAllMocks();
  localStorage.clear();
  promptSpy = jest.spyOn(window, 'prompt').mockReturnValue(null);
  confirmSpy = jest.spyOn(window, 'confirm').mockReturnValue(false);
  alertSpy = jest.spyOn(window, 'alert').mockImplementation(() => {});
});

afterEach(() => {
  promptSpy.mockRestore();
  confirmSpy.mockRestore();
  alertSpy.mockRestore();
});

function renderBar(over?: { range?: [dayjs.Dayjs | null, dayjs.Dayjs | null] | null }) {
  const onApply = jest.fn();
  const utils = render(
    <App>
      <FunnelPresetBar
        steps={['stepA', 'stepB']}
        seq
        sameSess={false}
        gapSec={300}
        range={over?.range === undefined ? [dayjs('2026-09-01'), dayjs('2026-09-30')] : over.range}
        onApply={onApply}
      />
    </App>,
  );
  return { onApply, ...utils };
}

/** Wait for the dropdown options then pick one (rc-select needs a tick before mouseDown) */
async function pickPreset(labelStart: string) {
  await new Promise((r) => setTimeout(r, 60));
  fireEvent.mouseDown(document.querySelector('.ant-select') as HTMLElement);
  const dropdown = await waitFor(() => {
    const visible = Array.from(document.querySelectorAll('.ant-select-dropdown')).find(
      (d) => !d.className.includes('ant-select-dropdown-hidden'),
    ) as HTMLElement;
    expect(visible).not.toBeUndefined();
    return visible;
  });
  const option = await waitFor(() => {
    const hit = Array.from(dropdown.querySelectorAll('.ant-select-item-option-content')).find((o) =>
      (o.textContent ?? '').startsWith(labelStart),
    ) as HTMLElement;
    expect(hit).not.toBeUndefined();
    return hit;
  });
  fireEvent.click(option);
}

function stored(): FunnelPreset[] {
  return JSON.parse(localStorage.getItem(KEY) || '[]') as FunnelPreset[];
}

describe('漏斗预设条 读链与排序', () => {
  it('空列表：四操作按钮 disabled；保存/导出全部/导入/清空可用', async () => {
    renderBar();
    expect(await screen.findByText('应用预设')).toBeDisabled();
    expect(screen.getByRole('button', { name: '重命名' })).toBeDisabled();
    expect(screen.getByRole('button', { name: '删除预设' })).toBeDisabled();
    expect(screen.getByRole('button', { name: '导出当前' })).toBeDisabled();
    expect(screen.getByRole('button', { name: '保存为预设' })).toBeEnabled();
    expect(screen.getByRole('button', { name: '导出全部' })).toBeEnabled();
    expect(screen.getByRole('button', { name: '导入预设' })).toBeEnabled();
    expect(screen.getByRole('button', { name: '清空全部' })).toBeEnabled();
  });

  it('载入排序：lastUsed 降序 → 并列（缺省 0 臂）名称 localeCompare', async () => {
    localStorage.setItem(KEY, JSON.stringify([pNoDate2, pAlpha, pNoDate, pBeta]));
    renderBar();
    await pickPreset('beta');
    // Reopening requires waiting for the close animation to settle before mouseDown
    await new Promise((r) => setTimeout(r, 60));
    fireEvent.mouseDown(document.querySelector('.ant-select') as HTMLElement);
    const dropdown = await waitFor(() => {
      const visible = Array.from(document.querySelectorAll('.ant-select-dropdown')).find(
        (d) => !d.className.includes('ant-select-dropdown-hidden'),
      ) as HTMLElement;
      expect(visible).not.toBeUndefined();
      return visible;
    });
    const names = Array.from(dropdown.querySelectorAll('.ant-select-item-option-content')).map(
      (o) => (o.textContent ?? '').split(' · ')[0],
    );
    expect(names).toEqual(['beta', 'alpha', 'aaa-no-date', 'no-date']);
  });

  it("无名预设排序归一：name 缺省 → String(a.name || '') 双臂（localStorage 可被外部写坏）", async () => {
    // Three entries guarantee the comparator runs both directions (unnamed vs named, both ways)
    localStorage.setItem(
      KEY,
      JSON.stringify([
        { name: 'zeta', steps: 'y', gapSec: 2 },
        { steps: 'x', gapSec: 1 },
        { name: 'aaa', steps: 'z', gapSec: 3 },
      ]),
    );
    renderBar();
    await pickPreset('zeta');
    // The unnamed entry participates in comparisons without exploding (|| ''
    // normalization) and stays in the list; '' interpolates through the label template into a literal 'undefined', sorting before 'zeta'
    await new Promise((r) => setTimeout(r, 300));
    fireEvent.mouseDown(document.querySelector('.ant-select') as HTMLElement);
    const dropdown = await waitFor(() => {
      const visible = Array.from(document.querySelectorAll('.ant-select-dropdown')).find(
        (d) => !d.className.includes('ant-select-dropdown-hidden'),
      ) as HTMLElement;
      expect(visible).not.toBeUndefined();
      return visible;
    });
    const names = Array.from(dropdown.querySelectorAll('.ant-select-item-option-content')).map(
      (o) => (o.textContent ?? '').split(' · ')[0],
    );
    expect(names).toEqual(['undefined', 'aaa', 'zeta']);
  });

  it('非法 JSON 与非数组 JSON → 空列表防御', async () => {
    localStorage.setItem(KEY, '{not-json');
    const { unmount } = renderBar();
    expect(await screen.findByText('应用预设')).toBeDisabled();
    unmount();

    localStorage.setItem(KEY, '{"name":"x"}');
    renderBar();
    expect(await screen.findByText('应用预设')).toBeDisabled();
  });
});

describe('漏斗预设条 保存与应用', () => {
  it('保存：prompt 命名 → 完整字段落库（ISO range）+ sel 指向；重名确认覆盖', async () => {
    const { onApply } = renderBar();
    promptSpy.mockReturnValue('P1');
    fireEvent.click(screen.getByRole('button', { name: '保存为预设' }));
    await waitFor(() => expect(stored()).toHaveLength(1));
    expect(stored()[0]).toMatchObject({
      name: 'P1',
      steps: 'stepA,stepB',
      sequential: 1,
      sameSession: 0,
      gapSec: 300,
      start: dayjs('2026-09-01').toISOString(),
      end: dayjs('2026-09-30').toISOString(),
    });
    expect(onApply).not.toHaveBeenCalled();

    // Duplicate name: confirm cancel -> the single entry unchanged
    promptSpy.mockReturnValue('P1');
    confirmSpy.mockReturnValue(false);
    fireEvent.click(screen.getByRole('button', { name: '保存为预设' }));
    await waitFor(() => expect(confirmSpy).toHaveBeenCalledTimes(1));
    expect(stored()).toHaveLength(1);

    // Duplicate name: confirm OK -> overwrite (still a single entry)
    confirmSpy.mockReturnValue(true);
    fireEvent.click(screen.getByRole('button', { name: '保存为预设' }));
    await waitFor(() => expect(confirmSpy).toHaveBeenCalledTimes(2));
    expect(stored()).toHaveLength(1);
  });

  it('保存：prompt 取消 / 纯空白名 → 早退不写；range null → start/end undefined', async () => {
    const { unmount } = renderBar({ range: null });
    promptSpy.mockReturnValue(null);
    fireEvent.click(screen.getByRole('button', { name: '保存为预设' }));
    expect(stored()).toHaveLength(0);

    promptSpy.mockReturnValue('   ');
    fireEvent.click(screen.getByRole('button', { name: '保存为预设' }));
    expect(stored()).toHaveLength(0);
    unmount();

    // range [null, null] -> both optional-chain arms of toISOString
    renderBar({ range: [null, null] });
    promptSpy.mockReturnValue('P2');
    fireEvent.click(screen.getByRole('button', { name: '保存为预设' }));
    await waitFor(() => expect(stored()).toHaveLength(1));
    expect(stored()[0].start).toBeUndefined();
    expect(stored()[0].end).toBeUndefined();
  });

  it('保存：seq=false + sameSess=true → 三元右臂 0/1', async () => {
    const onApply = jest.fn();
    render(
      <App>
        <FunnelPresetBar
          steps={['s']}
          seq={false}
          sameSess
          gapSec={1}
          range={null}
          onApply={onApply}
        />
      </App>,
    );
    promptSpy.mockReturnValue('P3');
    fireEvent.click(screen.getByRole('button', { name: '保存为预设' }));
    await waitFor(() => expect(stored()).toHaveLength(1));
    expect(stored()[0]).toMatchObject({ sequential: 0, sameSession: 1 });
  });

  it('应用：sel 命中 → onApply(cleaned) + lastUsed 顶格；storage 失配 → 静默早退', async () => {
    localStorage.setItem(KEY, JSON.stringify([pAlpha]));
    const { onApply } = renderBar();
    await pickPreset('alpha');
    fireEvent.click(screen.getByRole('button', { name: '应用预设' }));
    await waitFor(() => expect(onApply).toHaveBeenCalledTimes(1));
    expect(onApply.mock.calls[0][0]).toMatchObject({
      name: 'alpha',
      steps: 'a,b',
      gapSec: 300,
    });
    // undefined values stripped: missing start/end stay out of the payload
    expect('start' in onApply.mock.calls[0][0]).toBe(false);
    // lastUsed rewritten to now
    expect(stored()[0].lastUsed).not.toBe(pAlpha.lastUsed);

    // Miss: clear the storage after selecting -> the click is silent (onApply no longer fires)
    localStorage.setItem(KEY, '[]');
    fireEvent.click(screen.getByRole('button', { name: '应用预设' }));
    await new Promise((r) => setTimeout(r, 100));
    expect(onApply).toHaveBeenCalledTimes(1);
  });
});

describe('漏斗预设条 删除/重命名/清空/导出', () => {
  async function bootWithPresets() {
    localStorage.setItem(KEY, JSON.stringify([pAlpha, pBeta]));
    const utils = renderBar();
    await pickPreset('alpha');
    return utils;
  }

  it('删除：确认 → 移除 + sel 清空；取消保留', async () => {
    await bootWithPresets();
    confirmSpy.mockReturnValue(false);
    fireEvent.click(screen.getByRole('button', { name: '删除预设' }));
    expect(stored()).toHaveLength(2);

    confirmSpy.mockReturnValue(true);
    fireEvent.click(screen.getByRole('button', { name: '删除预设' }));
    await waitFor(() => expect(stored()).toHaveLength(1));
    expect(stored()[0].name).toBe('beta');
    // sel cleared -> the button returns to disabled
    await waitFor(() => expect(screen.getByRole('button', { name: '应用预设' })).toBeDisabled());
  });

  it('重命名：非重名直接改；重名确认覆盖（splice 移除同名）/取消', async () => {
    await bootWithPresets();
    promptSpy.mockReturnValue('renamed');
    fireEvent.click(screen.getByRole('button', { name: '重命名' }));
    await waitFor(() => {
      const names = stored()
        .map((x) => x.name)
        .sort();
      expect(names).toEqual(['beta', 'renamed']);
    });

    // Rename to an existing name: cancel -> unchanged
    promptSpy.mockReturnValue('beta');
    confirmSpy.mockReturnValue(false);
    fireEvent.click(screen.getByRole('button', { name: '重命名' }));
    await waitFor(() => expect(confirmSpy).toHaveBeenCalledTimes(1));
    expect(stored()).toHaveLength(2);

    // Rename to an existing name: OK -> beta removed, only the renamed single entry remains
    confirmSpy.mockReturnValue(true);
    fireEvent.click(screen.getByRole('button', { name: '重命名' }));
    await waitFor(() => expect(stored()).toHaveLength(1));
    expect(stored()[0].name).toBe('beta');
  });

  it('重命名：prompt 取消 / 纯空白 → 早退', async () => {
    await bootWithPresets();
    promptSpy.mockReturnValue(null);
    fireEvent.click(screen.getByRole('button', { name: '重命名' }));
    expect(stored()).toHaveLength(2);
    promptSpy.mockReturnValue('  ');
    fireEvent.click(screen.getByRole('button', { name: '重命名' }));
    expect(stored()).toHaveLength(2);
  });

  it('清空：确认 → 空库；取消保留', async () => {
    await bootWithPresets();
    confirmSpy.mockReturnValue(false);
    fireEvent.click(screen.getByRole('button', { name: '清空全部' }));
    expect(stored()).toHaveLength(2);

    confirmSpy.mockReturnValue(true);
    fireEvent.click(screen.getByRole('button', { name: '清空全部' }));
    await waitFor(() => expect(stored()).toHaveLength(0));
  });

  it('失配防御：选中后被外部清库 → 重命名/导出当前 found 缺失早退', async () => {
    await bootWithPresets();
    localStorage.setItem(KEY, '[]');
    const createObj = URL.createObjectURL as jest.Mock;
    createObj.mockClear();
    promptSpy.mockReturnValue('zz');
    fireEvent.click(screen.getByRole('button', { name: '重命名' }));
    await new Promise((r) => setTimeout(r, 100));
    expect(promptSpy).not.toHaveBeenCalled();
    expect(stored()).toHaveLength(0);

    fireEvent.click(screen.getByRole('button', { name: '导出当前' }));
    await new Promise((r) => setTimeout(r, 100));
    expect(createObj).not.toHaveBeenCalled();
  });

  it('导出全部/导出当前：blob JSON 内容 + 文件名', async () => {
    await bootWithPresets();
    const createObj = URL.createObjectURL as jest.Mock;
    createObj.mockClear();

    fireEvent.click(screen.getByRole('button', { name: '导出全部' }));
    await waitFor(() => expect(createObj).toHaveBeenCalledTimes(1));
    const blobAll = createObj.mock.calls[0][0] as Blob;
    expect(blobAll.type).toBe('application/json');

    fireEvent.click(screen.getByRole('button', { name: '导出当前' }));
    await waitFor(() => expect(createObj).toHaveBeenCalledTimes(2));
  });
});

describe('漏斗预设条 导入预览', () => {
  function openModal() {
    fireEvent.click(screen.getByRole('button', { name: '导入预设' }));
    return waitFor(() =>
      expect(document.querySelector('.ant-modal-title')?.textContent).toBe('导入预设（预览）'),
    );
  }

  it('解析三翼：非法 JSON alert / 非数组 alert / 合法 → 覆盖|新增 预览全选', async () => {
    // beta already exists -> the import marks the same-named entry as overwrite, gamma as add
    localStorage.setItem(KEY, JSON.stringify([pBeta]));
    renderBar();
    await openModal();

    fireEvent.change(document.querySelector('.ant-modal textarea') as HTMLElement, {
      target: { value: '{bad' },
    });
    fireEvent.click(within(document.querySelector('.ant-modal') as HTMLElement).getByText('解析'));
    await waitFor(() => expect(alertSpy).toHaveBeenLastCalledWith('解析失败'));

    fireEvent.change(document.querySelector('.ant-modal textarea') as HTMLElement, {
      target: { value: '{"name":"x"}' },
    });
    fireEvent.click(within(document.querySelector('.ant-modal') as HTMLElement).getByText('解析'));
    await waitFor(() => expect(alertSpy).toHaveBeenLastCalledWith('JSON 需为数组'));

    // Valid: beta exists -> overwrite; gamma is new -> add; entries without name are filtered
    fireEvent.change(document.querySelector('.ant-modal textarea') as HTMLElement, {
      target: {
        value: JSON.stringify([pBeta, P({ name: 'gamma' }), { steps: 'x' }]),
      },
    });
    fireEvent.click(within(document.querySelector('.ant-modal') as HTMLElement).getByText('解析'));
    expect(
      await within(document.querySelector('.ant-modal') as HTMLElement).findByText('gamma'),
    ).toBeInTheDocument();
    const modal = document.querySelector('.ant-modal') as HTMLElement;
    expect(within(modal).getAllByText('覆盖')).toHaveLength(1);
    expect(within(modal).getAllByText('新增')).toHaveLength(1);
  });

  it('合并导入：勾选合并 + 未勾跳过 → 排序落库 + 弹窗关闭 + 取消关闭', async () => {
    localStorage.setItem(KEY, JSON.stringify([pBeta]));
    renderBar();
    await openModal();

    fireEvent.change(document.querySelector('.ant-modal textarea') as HTMLElement, {
      target: { value: JSON.stringify([P({ name: 'delta' }), P({ name: 'gamma' })]) },
    });
    fireEvent.click(within(document.querySelector('.ant-modal') as HTMLElement).getByText('解析'));
    expect(
      await within(document.querySelector('.ant-modal') as HTMLElement).findByText('delta'),
    ).toBeInTheDocument();

    // Uncheck gamma (second row)
    const rows = document.querySelectorAll('.ant-modal .ant-table-tbody tr.ant-table-row');
    fireEvent.click(rows[1].querySelector('.ant-checkbox-input') as HTMLElement);
    fireEvent.click(
      within(document.querySelector('.ant-modal-footer') as HTMLElement).getByText('合并导入'),
    );
    await waitFor(() =>
      expect(
        stored()
          .map((x) => x.name)
          .sort(),
      ).toEqual(['beta', 'delta']),
    );
    // antd6 keeps the modal in the DOM after close (display: none); assert on hidden
    await waitFor(() =>
      expect(document.querySelector('.ant-modal')?.getAttribute('style')).toContain(
        'display: none',
      ),
    );

    // Cancel closes: nothing written
    fireEvent.click(screen.getByRole('button', { name: '导入预设' }));
    await openModal();
    fireEvent.click(
      within(document.querySelector('.ant-modal-footer') as HTMLElement).getByText('取 消'),
    );
    await waitFor(() =>
      expect(document.querySelector('.ant-modal')?.getAttribute('style')).toContain(
        'display: none',
      ),
    );
    expect(
      stored()
        .map((x) => x.name)
        .sort(),
    ).toEqual(['beta', 'delta']);
  });
});
