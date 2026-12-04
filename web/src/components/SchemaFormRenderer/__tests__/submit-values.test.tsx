/**
 * The SUI-014 acceptance test: the unified form's submit-values
 * interface
 *
 * - projectSubmitValues is the only submit projection (hidden keys
 *   dropped per their current value, the other keys kept as-is)
 * - native submit (onFinish) and the imperative getSubmitValues()
 *   produce identical output (the same value-taking logic)
 * - edited values from before/after hiding are recoverable (the
 *   values stay in the form state; getValues includes hidden
 *   fields)
 * - deriveRuntimeSchema.hiddenKeys is identical to
 *   computeHiddenKeys (rendering and projection do not drift)
 *
 * SUI-030: the hide-toggle assertions wait for the real UI backfill
 * (onFinish arriving / the field value restored) before reading
 * values, removing the race between the click and the derived
 * schema recomputation; the jest budget relaxed to 20s (5s once
 * misfired under load).
 */
jest.setTimeout(20000);

import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import {
  computeHiddenKeys,
  deriveRuntimeSchema,
  projectSubmitValues,
} from '@/components/SchemaFormRenderer';
import SchemaFormRenderer, { type SchemaFormRendererHandle } from '@/components/SchemaFormRenderer';
import type { FormPresentationSpec, JSONSchema } from '@/types/dashboard';

const schemaOf = (value: Record<string, unknown>): JSONSchema => value as unknown as JSONSchema;

function makeSpec(required: string[] = ['mode']): FormPresentationSpec {
  return {
    jsonSchema: schemaOf({
      type: 'object',
      required,
      properties: {
        mode: { type: 'string', enum: ['single', 'batch'], title: '模式' },
        targetPlayer: { type: 'string', title: '目标玩家' },
        remark: { type: 'string', title: '备注' },
      },
    }),
    fields: [
      { key: 'mode', widget: 'Radio' },
      {
        key: 'targetPlayer',
        visibleWhen: { kind: 'equals', path: '/mode', value: 'single' },
      },
      { key: 'remark' },
    ],
  };
}

describe('SUI-014: projectSubmitValues 统一投影（纯函数）', () => {
  test('visibleWhen 不满足的字段被剔除，可见字段原样保留', () => {
    const spec = makeSpec();
    const values = { mode: 'batch', targetPlayer: 'p1', remark: 'r' };
    expect(projectSubmitValues(values, spec)).toEqual({ mode: 'batch', remark: 'r' });
  });

  test('条件满足时全量保留；无隐藏即原值透传', () => {
    const spec = makeSpec();
    const values = { mode: 'single', targetPlayer: 'p1', remark: 'r' };
    expect(projectSubmitValues(values, spec)).toEqual(values);
    expect(projectSubmitValues(values, spec)).toBe(values);
  });

  test('visible:false 静态隐藏同样剔除（显式给出值也不出网）', () => {
    const spec: FormPresentationSpec = {
      jsonSchema: schemaOf({
        type: 'object',
        properties: { a: { type: 'string' }, internal: { type: 'string' } },
      }),
      fields: [{ key: 'a' }, { key: 'internal', visible: false }],
    };
    expect(projectSubmitValues({ a: 'x', internal: 'secret' }, spec)).toEqual({ a: 'x' });
  });

  test('spec 无 fields 时投影为透传（资源模板裸 jsonSchema）', () => {
    const spec: FormPresentationSpec = {
      jsonSchema: schemaOf({ type: 'object', properties: { a: { type: 'string' } } }),
    };
    const values = { a: 'x', extra: 1 };
    expect(projectSubmitValues(values, spec)).toEqual(values);
  });

  test('computeHiddenKeys 与 deriveRuntimeSchema.hiddenKeys 恒等（渲染/投影同源）', () => {
    const spec = makeSpec(['mode', 'targetPlayer']);
    for (const values of [
      { mode: 'single', remark: 'r' },
      { mode: 'batch', remark: 'r', targetPlayer: 'p1' },
      {},
    ]) {
      expect(deriveRuntimeSchema(spec, values).hiddenKeys).toEqual(computeHiddenKeys(spec, values));
    }
  });
});

describe('SUI-014: 原生提交与 getSubmitValues 同一取值逻辑', () => {
  test('隐藏时两者一致剔除；恢复后两者一致带回编辑值', async () => {
    const onFinish = jest.fn();
    const ref = React.createRef<SchemaFormRendererHandle>();
    render(
      <SchemaFormRenderer
        ref={ref}
        spec={makeSpec()}
        initialValues={{ mode: 'single', targetPlayer: 'p1', remark: 'note' }}
        onFinish={onFinish}
      />,
    );

    // editing the value before hiding: the imperative read takes the live value
    fireEvent.change(screen.getByLabelText('目标玩家'), { target: { value: 'p2' } });
    expect(ref.current?.getSubmitValues()).toEqual({
      mode: 'single',
      targetPlayer: 'p2',
      remark: 'note',
    });

    // switch to batch -> wait for the field to leave the DOM (the derived schema recomputation landing) before submitting
    fireEvent.click(screen.getByRole('radio', { name: 'batch' }));
    await waitFor(() => {
      expect(screen.queryByLabelText('目标玩家')).toBeNull();
    });
    // native submit and getSubmitValues produce identical output (neither includes hidden fields)
    fireEvent.click(screen.getByRole('button', { name: /提\s*交/ }));
    await waitFor(() => expect(onFinish).toHaveBeenCalled());
    expect(onFinish.mock.calls[0][0]).toEqual({ mode: 'batch', remark: 'note' });
    expect(ref.current?.getSubmitValues()).toEqual(onFinish.mock.calls[0][0]);

    // the hidden field's edited value still stays in the form state (getValues includes hidden fields) for recovery
    expect(ref.current?.getValues()).toEqual({
      mode: 'batch',
      targetPlayer: 'p2',
      remark: 'note',
    });

    // switch back to single -> assert the imperative read only after the edited value is really backfilled into the DOM
    fireEvent.click(screen.getByRole('radio', { name: 'single' }));
    await waitFor(() => {
      const restored = screen.getByLabelText('目标玩家') as HTMLInputElement;
      expect(restored.value).toBe('p2');
    });
    expect(ref.current?.getSubmitValues()).toEqual({
      mode: 'single',
      targetPlayer: 'p2',
      remark: 'note',
    });
  });

  test('隐藏的必填字段不阻断命令式取值（校验照常豁免）', async () => {
    const ref = React.createRef<SchemaFormRendererHandle>();
    render(
      <SchemaFormRenderer
        ref={ref}
        spec={makeSpec(['mode', 'targetPlayer'])}
        initialValues={{ mode: 'batch' }}
      />,
    );
    expect(ref.current?.validate()).toBe(true);
    expect(ref.current?.getSubmitValues()).toEqual({ mode: 'batch' });
  });
});
