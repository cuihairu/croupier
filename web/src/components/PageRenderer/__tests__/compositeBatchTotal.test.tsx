/** D2: the cross-target total: for an x-field-per-target
 * field, the batch confirm (target count >1) appends the
 * "total = per-target value times target count" entry.
 *
 * Pure function: describeConfirmEntries multiplies the
 * total only for fields declared per-target whose value
 * is a finite number and whose target count is >1; the
 * unit and semantic emphasis reuse the field's own
 * declaration (no semantic guessing). Closed loop: the
 * table block's multi-select + a dangerous toolbar
 * action opens the dialog, and the confirm box lists
 * both the per-target values and the total.
 */
import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App } from 'antd';
import { CompositeRenderer } from '../CompositeRenderer';
import { describeConfirmEntries } from '../confirmContent';
import type { CompositeSection, FormPresentationSpec } from '@/types/dashboard';

jest.mock('@/services/api/functions', () => ({ invokeFunction: jest.fn() }));
jest.mock('@/components/SchemaFormRenderer', () => {
  const SchemaFormMock = ({
    initialValues,
    onFinish,
    onValuesChange,
  }: {
    initialValues?: Record<string, unknown>;
    onFinish?: (values: Record<string, unknown>) => void;
    onValuesChange?: (changed: unknown, values: Record<string, unknown>) => void;
  }) => {
    const [values, setValues] = React.useState<Record<string, unknown>>(initialValues ?? {});
    return (
      <div>
        <input
          data-testid="fld-coins"
          value={String(values.coins ?? '')}
          onChange={(e) => {
            const next = { ...values, coins: e.target.value };
            setValues(next);
            onValuesChange?.(null, next);
          }}
        />
        <button type="button" data-testid="form-submit" onClick={() => onFinish?.(values)}>
          form-submit
        </button>
      </div>
    );
  };
  return { __esModule: true, default: SchemaFormMock };
});

jest.setTimeout(20000);

const CONFIRM = '.ant-modal-title';
const COIN_FORM: FormPresentationSpec = {
  jsonSchema: {
    type: 'object',
    properties: { coins: { type: 'number' }, reason: { type: 'string' } },
  },
  fields: [
    {
      key: 'coins',
      label: { 'zh-CN': '每人数量' },
      role: 'amount',
      unit: { 'zh-CN': '金币', 'en-US': 'coins' },
      perTarget: true,
    },
    { key: 'reason', label: { 'zh-CN': '原因' } },
  ],
};

const ROWS = Array.from({ length: 4 }, (_, i) => ({
  uid: `u${String(i + 1).padStart(2, '0')}`,
  name: `r${String(i + 1).padStart(2, '0')}`,
}));

const section = (): CompositeSection[] => [
  {
    key: 'list',
    bindingId: 'b-list',
    view: 'table',
    autoRun: true,
    title: { 'zh-CN': '玩家列表' },
    toolbar: {
      actions: [
        {
          label: { 'zh-CN': '批量补偿' },
          targetSection: 'coinForm',
          danger: true,
          params: { coins: '100' },
        },
      ],
    },
    table: {
      columns: [
        { key: 'uid', title: { 'zh-CN': 'UID' }, dataType: 'string' },
        { key: 'name', title: { 'zh-CN': '昵称' }, dataType: 'string' },
      ],
      selection: { multiple: true, identityKey: 'uid' },
    },
  },
  {
    key: 'coinForm',
    bindingId: 'b-coin',
    view: 'form',
    display: 'dialog',
    title: { 'zh-CN': '批量补偿' },
    form: COIN_FORM,
  },
];

const makeExec = () =>
  jest.fn(async (bindingId: string) =>
    bindingId === 'b-list' ? { data: { items: ROWS } } : { data: { ok: true } },
  );

const rowCheckbox = (name: string): HTMLInputElement => {
  const cell = screen.getByText(name).closest('tr');
  return cell!.querySelector('input[type="checkbox"]') as HTMLInputElement;
};

describe('D2 跨目标总量（纯函数）', () => {
  it('per-target + 目标数 >1：追加总量条目（值×计数，单位与语义保留）', () => {
    const entries = describeConfirmEntries(
      COIN_FORM,
      { coins: 100, reason: '补偿' },
      {
        targetCount: 3,
      },
    );
    const coins = entries.find((e) => e.key === 'coins')!;
    expect(coins.value).toBe('100');
    expect(coins.unit?.['zh-CN']).toBe('金币');
    const total = entries.find((e) => e.key === 'coins__batchTotal')!;
    expect(total).toBeDefined();
    expect(total.value).toBe('300');
    expect(total.title).toBe('每人数量总量');
    expect(total.role).toBe('amount');
    expect(total.unit?.['zh-CN']).toBe('金币');
  });

  it('目标数 =1 或未传：不追加总量', () => {
    expect(describeConfirmEntries(COIN_FORM, { coins: 100 }, { targetCount: 1 })).toHaveLength(1);
    expect(describeConfirmEntries(COIN_FORM, { coins: 100 })).toHaveLength(1);
  });

  it('未声明 per-target：即使批量也不乘总量', () => {
    const plain: FormPresentationSpec = {
      ...COIN_FORM,
      fields: [
        { key: 'coins', label: { 'zh-CN': '数量' }, role: 'amount', unit: { 'zh-CN': '个' } },
      ],
    };
    expect(describeConfirmEntries(plain, { coins: 100 }, { targetCount: 3 })).toHaveLength(1);
  });

  it('非数字值（空/文本）：不追加总量', () => {
    expect(describeConfirmEntries(COIN_FORM, { coins: '' }, { targetCount: 3 })).toHaveLength(1);
    expect(describeConfirmEntries(COIN_FORM, { coins: 'abc' }, { targetCount: 3 })).toHaveLength(1);
  });

  it('非整数每目标值：不显示失真总量（fail-closed，REVIEW-005 安全整数）', () => {
    const entries = describeConfirmEntries(COIN_FORM, { coins: 0.1 }, { targetCount: 3 });
    expect(entries.find((e) => e.key === 'coins__batchTotal')).toBeUndefined();
  });

  it('安全整数/乘积溢出：非安全整数或失真总量不显示（REVIEW-005）', () => {
    expect(
      describeConfirmEntries(COIN_FORM, { coins: Number.MAX_SAFE_INTEGER }, { targetCount: 2 }),
    ).toHaveLength(1);
    expect(
      describeConfirmEntries(COIN_FORM, { coins: Number.MAX_SAFE_INTEGER + 1 }, { targetCount: 1 }),
    ).toHaveLength(1);
    expect(
      describeConfirmEntries(COIN_FORM, { coins: 1e9 }, { targetCount: Number.MAX_SAFE_INTEGER }),
    ).toHaveLength(1);
    expect(describeConfirmEntries(COIN_FORM, { coins: Infinity }, { targetCount: 2 })).toHaveLength(
      1,
    );
    const ok = describeConfirmEntries(COIN_FORM, { coins: 100 }, { targetCount: 3 });
    expect(ok.find((e) => e.key === 'coins__batchTotal')?.value).toBe('300');
  });

  it('多 per-target 字段：总量紧跟各自字段，不统一追加尾部', () => {
    const multi: FormPresentationSpec = {
      jsonSchema: { type: 'object', properties: { a: { type: 'number' }, b: { type: 'number' } } },
      fields: [
        { key: 'a', label: { 'zh-CN': 'A' }, perTarget: true },
        { key: 'b', label: { 'zh-CN': 'B' }, perTarget: true },
      ],
    };
    const entries = describeConfirmEntries(multi, { a: 2, b: 3 }, { targetCount: 2 });
    expect(entries.map((e) => e.key)).toEqual(['a', 'a__batchTotal', 'b', 'b__batchTotal']);
    expect(entries.find((e) => e.key === 'a__batchTotal')!.value).toBe('4');
    expect(entries.find((e) => e.key === 'b__batchTotal')!.value).toBe('6');
  });
});

describe('D2 跨目标总量（批量确认闭环）', () => {
  it('多选后危险工具栏动作：确认框列出每目标值与总量', async () => {
    const exec = makeExec();
    render(
      <App>
        <CompositeRenderer sections={section()} bindings={[]} onExecute={exec as never} />
      </App>,
    );
    await screen.findByText('r01');

    fireEvent.click(rowCheckbox('r01'));
    fireEvent.click(rowCheckbox('r02'));
    await waitFor(() => expect(screen.getByTestId('selection-count')).toBeInTheDocument());

    fireEvent.click(screen.getByRole('button', { name: /批量补偿/ }));
    await screen.findByText('确认执行「批量补偿」', { selector: CONFIRM });

    const confirmBox = screen.getByRole('dialog');
    expect(confirmBox).toHaveTextContent('每人数量');
    expect(confirmBox).toHaveTextContent('100 金币');
    expect(confirmBox).toHaveTextContent('每人数量总量');
    expect(confirmBox).toHaveTextContent('200 金币');
  });
});
