/**
 * SUI-035 acceptance: the render side resolves the effective default of named
 * presentation variants.
 * SUI-036 acceptance: in-session style switching on a published form.
 *
 * Resolution chain: explicit selection (the SUI-036 switcher) -> defaultVariant
 * -> the base presentation -> deriveDefaultPresentationSpec deriving the
 * vertical layout (SUI-025). Real RJSF + real SchemaFormRenderer asserts:
 * - a form declaring defaultVariant renders with the variant overrides (the
 *   grid layout injected into formContext, per-field column widths / controls
 *   merged in) while the submitted payload is unchanged (call identity);
 * - a missing/unresolvable defaultVariant (a stale key) falls back to the base
 *   presentation rendered as-is;
 * - legacy pages without variant config (zero variants/defaultVariant) merge
 *   identically, seamlessly joining the SUI-025 fallback chain (fields-less
 *   still derives the standard vertical);
 * - variant merging does not touch jsonSchema: required-validation behavior is
 *   identical under base/variant;
 * - the switcher appears only with multiple styles; switching changes the
 *   visible layout, preserves inputs and error states, both styles produce the
 *   same request, and confirmation entries do not vary by style.
 */
import React, { createRef } from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import SchemaFormRenderer, { type SchemaFormRendererHandle } from '@/components/SchemaFormRenderer';
import { describeConfirmEntries } from '@/components/PageRenderer/confirmContent';
import type { FormPresentationSpec } from '@/types/dashboard';

const schema = {
  type: 'object',
  properties: {
    playerId: { type: 'string' },
    reason: { type: 'string' },
  },
  required: ['playerId'],
} as unknown as FormPresentationSpec['jsonSchema'];

/** Base vertical + compact grid variant (the SUI-031 typical pair). */
const withVariants = (defaultVariant?: string): FormPresentationSpec => ({
  jsonSchema: schema,
  layout: 'vertical',
  fields: [
    { key: 'playerId', widget: 'Input', label: { 'zh-CN': '玩家' }, width: 12 },
    { key: 'reason', widget: 'TextArea' },
  ],
  variants: [
    { key: 'standard', title: { 'zh-CN': '标准', 'en-US': 'Standard' }, fields: [] },
    {
      key: 'compact',
      title: { 'zh-CN': '紧凑', 'en-US': 'Compact' },
      layout: 'grid',
      fields: [
        { key: 'playerId', width: 6 },
        { key: 'reason', widget: 'Input', width: 6 },
      ],
    },
  ],
  defaultVariant,
});

const fieldLabel = (text: string): HTMLElement | null =>
  screen.queryByText(text)?.closest('.ant-form-item') ?? null;

/** Click the style item on the switcher matching the key (Segmented's title
 * attribute is always the variant key, independent of the UI language) */
const clickStyle = (key: string): void => {
  const labelDiv = document.querySelector(`.ant-segmented-item-label[title="${key}"]`);
  expect(labelDiv).not.toBeNull();
  fireEvent.click((labelDiv as HTMLElement).closest('label') as HTMLElement);
};

describe('SchemaFormRenderer variant default resolution (SUI-035)', () => {
  test('defaultVariant=compact：grid 布局注入、逐字段覆盖合并渲染，提交 payload 与基础恒等', async () => {
    const onFinish = jest.fn();
    const ref = createRef<SchemaFormRendererHandle>();
    render(<SchemaFormRenderer spec={withVariants('compact')} onFinish={onFinish} ref={ref} />);

    // layout override: grid -> GroupedObjectFieldTemplate takes the grid template (Row/Col)
    expect(document.querySelector('.ant-row')).not.toBeNull();
    // per-field control override: reason switches from the TextArea variant to Input (no textarea element)
    expect(document.querySelector('textarea')).toBeNull();
    // column widths override into formContext (the 12-column protocol width=6 -> antd's 24-column span=12)
    const playerCol = fieldLabel('玩家')?.closest('.ant-col');
    expect(playerCol?.className).toContain('ant-col-12');

    // call identity: the same input produces the payload identical to the base
    const input = document.querySelector('input#root_playerId') as HTMLInputElement;
    fireEvent.change(input, { target: { value: 'p-1' } });
    ref.current?.submit();
    await waitFor(() => expect(onFinish).toHaveBeenCalledTimes(1));
    expect(onFinish).toHaveBeenCalledWith({ playerId: 'p-1' });
  }, 15000);

  test('defaultVariant 解析不到（陈旧 key）：回落基础呈现原样渲染', async () => {
    const onFinish = jest.fn();
    const ref = createRef<SchemaFormRendererHandle>();
    render(<SchemaFormRenderer spec={withVariants('ghost')} onFinish={onFinish} ref={ref} />);

    // base render: reason is still a TextArea, the layout has no grid injection
    expect(document.querySelector('textarea')).not.toBeNull();
    fireEvent.change(document.querySelector('textarea') as HTMLTextAreaElement, {
      target: { value: 'spam' },
    });
    const input = document.querySelector('input#root_playerId') as HTMLInputElement;
    fireEvent.change(input, { target: { value: 'p-2' } });
    ref.current?.submit();
    await waitFor(() => expect(onFinish).toHaveBeenCalledTimes(1));
    expect(onFinish).toHaveBeenCalledWith({ playerId: 'p-2', reason: 'spam' });
  }, 15000);

  test('未声明 defaultVariant：基础呈现即生效（变体配置存在也不参与）', () => {
    render(<SchemaFormRenderer spec={withVariants()} onFinish={jest.fn()} />);
    // base reason=TextArea (not the variant's Input)
    expect(document.querySelector('textarea')).not.toBeNull();
  });

  test('旧页面零变体配置：合并恒等，与 SUI-025 兜底链衔接', () => {
    const legacy: FormPresentationSpec = {
      jsonSchema: schema,
      layout: 'vertical',
      fields: [{ key: 'playerId', widget: 'Input' }],
    };
    const { rerender } = render(<SchemaFormRenderer spec={legacy} onFinish={jest.fn()} />);
    // the fields-less legacy form: the fallback derivation still works (both fields are editable)
    rerender(
      <SchemaFormRenderer spec={{ jsonSchema: schema, layout: 'vertical' }} onFinish={jest.fn()} />,
    );
    expect(document.querySelector('input#root_playerId')).not.toBeNull();
    expect(document.querySelector('input#root_reason')).not.toBeNull();
  });

  test('defaultVariant 无变体声明即发布层校验错误；渲染端容错为恒等（防御边界）', () => {
    // SUI-033 publish validation already blocks form_variant_default_unknown; the render side, for shapes that slip through
    // (a stale snapshot cache), does not crash and renders the base as-is
    const orphan: FormPresentationSpec = {
      jsonSchema: schema,
      layout: 'vertical',
      fields: [{ key: 'playerId', widget: 'Input' }],
      defaultVariant: 'compact',
    };
    render(<SchemaFormRenderer spec={orphan} onFinish={jest.fn()} />);
    expect(document.querySelector('input#root_playerId')).not.toBeNull();
  });
});

describe('SchemaFormRenderer published-form style switch (SUI-036)', () => {
  const value = withVariants('standard');

  test('切换器只在多风格表单出现；标准与紧凑可见布局不同', () => {
    // a single style shows no switcher
    const single: FormPresentationSpec = { ...value, variants: [(value.variants || [])[0]] };
    const { unmount } = render(<SchemaFormRenderer spec={single} onFinish={jest.fn()} />);
    expect(screen.queryByTestId('variant-switch')).not.toBeInTheDocument();
    unmount();
    // two styles show the switcher, defaulting to the published default standard (the textarea visible)
    render(<SchemaFormRenderer spec={value} onFinish={jest.fn()} />);
    expect(screen.getByTestId('variant-switch')).toBeInTheDocument();
    expect(document.querySelector('textarea')).not.toBeNull();
    // switching to compact: visible layout differences -- grid Row/Col, reason becomes Input (no textarea)
    clickStyle('compact');
    expect(document.querySelector('.ant-row')).not.toBeNull();
    expect(document.querySelector('textarea')).toBeNull();
  }, 15000);

  test('切换保留输入值', () => {
    render(<SchemaFormRenderer spec={value} onFinish={jest.fn()} />);
    const input = document.querySelector('input#root_playerId') as HTMLInputElement;
    fireEvent.change(input, { target: { value: 'p-42' } });
    clickStyle('compact');
    const after = document.querySelector('input#root_playerId') as HTMLInputElement;
    expect(after.value).toBe('p-42');
  }, 15000);

  test('切换保留错误状态（required 校验提示跨风格不丢）', async () => {
    const ref = createRef<SchemaFormRendererHandle>();
    render(<SchemaFormRenderer spec={value} onFinish={jest.fn()} ref={ref} />);
    // an empty submit triggers the required error (liveValidate=false; validation only on submit)
    ref.current?.submit();
    await screen.findByText(/请输入|required|必填/i, {
      selector: '.ant-form-item-explain-error *',
    });
    expect(document.querySelector('.ant-form-item-explain-error')).not.toBeNull();
    // the error message survives the style switch
    clickStyle('compact');
    expect(document.querySelector('.ant-form-item-explain-error')).not.toBeNull();
  }, 15000);

  test('两种风格生成相同请求', async () => {
    const onFinish = jest.fn().mockResolvedValue(undefined);
    const ref = createRef<SchemaFormRendererHandle>();
    render(<SchemaFormRenderer spec={value} onFinish={onFinish} ref={ref} />);
    const fill = (): void => {
      fireEvent.change(document.querySelector('input#root_playerId') as HTMLInputElement, {
        target: { value: 'p-1' },
      });
      const reason = document.querySelector('textarea')
        ? (document.querySelector('textarea') as HTMLTextAreaElement)
        : (document.querySelector('input#root_reason') as HTMLInputElement);
      fireEvent.change(reason, { target: { value: 'spam' } });
    };
    fill();
    ref.current?.submit();
    await waitFor(() => expect(onFinish).toHaveBeenCalledTimes(1));
    clickStyle('compact');
    fill();
    ref.current?.submit();
    await waitFor(() => expect(onFinish).toHaveBeenCalledTimes(2));
    expect(onFinish.mock.calls[0][0]).toEqual({ playerId: 'p-1', reason: 'spam' });
    expect(onFinish.mock.calls[1][0]).toEqual(onFinish.mock.calls[0][0]);
  }, 15000);

  test('确认条目不随风格变化（确认与审批行为一致的结构面）', () => {
    const merged = withVariants('compact');
    const base: FormPresentationSpec = {
      ...value,
      variants: undefined,
      defaultVariant: undefined,
    };
    const params = { playerId: 'p-1', reason: 'spam' };
    expect(describeConfirmEntries(merged, params)).toEqual(describeConfirmEntries(base, params));
  });
});
