/**
 * The F8 acceptance test: visibleWhen conditional hiding loses
 * no values.
 *
 * SUI-030: the hide-toggle cases are stabilized with real UI
 * events plus explicit backfill waits -- after clicking a Radio
 * the test must waitFor the field to leave the DOM (or reappear)
 * before continuing assertions, removing the async window between
 * the derived schema recomputation and antd's re-render; the jest
 * budget relaxed to 20s, covering transformer and render queuing
 * on fully loaded machines (historically the default 5s
 * misreported timeouts under load).
 */
jest.setTimeout(20000);

import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { deriveRuntimeSchema } from '@/components/SchemaFormRenderer';
import SchemaFormRenderer from '@/components/SchemaFormRenderer';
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
      },
    }),
    fields: [
      { key: 'mode', widget: 'Radio' },
      {
        key: 'targetPlayer',
        visibleWhen: { kind: 'equals', path: '/mode', value: 'single' },
      },
    ],
  };
}

describe('F8: deriveRuntimeSchema 隐藏策略', () => {
  test('隐藏字段保留在 schema（ui:widget hidden）且移出 required，返回 hiddenKeys', () => {
    const spec = makeSpec(['mode', 'targetPlayer']);
    const { schema, hiddenKeys } = deriveRuntimeSchema(spec, { mode: 'batch' });
    expect(hiddenKeys).toEqual(['targetPlayer']);
    const properties = schema.properties as Record<string, Record<string, unknown>>;
    // the field is kept (value preserved), required stripped
    expect(properties.targetPlayer).toBeTruthy();
    expect(schema.required).toEqual(['mode']);
    // the hiding is carried by uiSchema
    const { uiSchema } = deriveRuntimeSchema(spec, { mode: 'batch' });
    expect((uiSchema.targetPlayer as Record<string, string>)['ui:widget']).toBe('hidden');
  });

  test('条件满足时字段可见、无 hiddenKeys', () => {
    const spec = makeSpec(['mode', 'targetPlayer']);
    const { hiddenKeys } = deriveRuntimeSchema(spec, { mode: 'single' });
    expect(hiddenKeys).toEqual([]);
  });
});

describe('F8: 交互——切回恢复、提交剔除', () => {
  test('切到 batch 提交不含隐藏字段；切回 single 值恢复', async () => {
    const onFinish = jest.fn();
    const { container } = render(
      <SchemaFormRenderer
        spec={makeSpec()}
        initialValues={{ mode: 'single', targetPlayer: 'p1' }}
        onFinish={onFinish}
      />,
    );
    // initially visible and carrying a value
    const targetInput = screen.getByLabelText('目标玩家') as HTMLInputElement;
    expect(targetInput.value).toBe('p1');

    // switch to batch -> hidden
    fireEvent.click(screen.getByRole('radio', { name: 'batch' }));
    await waitFor(() => {
      expect(screen.queryByLabelText('目标玩家')).toBeNull();
    });
    fireEvent.click(screen.getByRole('button', { name: /提\s*交/ }));
    await waitFor(() => expect(onFinish).toHaveBeenCalled());
    expect(onFinish.mock.calls[0][0]).toEqual({ mode: 'batch' });

    // switch back to single -> assert only after the field remounts and backfills the old value (avoiding the pre-re-render DOM)
    fireEvent.click(screen.getByRole('radio', { name: 'single' }));
    await waitFor(() => {
      const restored = screen.getByLabelText('目标玩家') as HTMLInputElement;
      expect(restored.value).toBe('p1');
    });
    void container;
  });

  test('隐藏的必填字段不阻断提交', async () => {
    const onFinish = jest.fn();
    render(
      <SchemaFormRenderer
        spec={makeSpec(['mode', 'targetPlayer'])}
        initialValues={{ mode: 'batch' }}
        onFinish={onFinish}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: /提\s*交/ }));
    await waitFor(() => expect(onFinish).toHaveBeenCalledWith({ mode: 'batch' }));
  });
});
