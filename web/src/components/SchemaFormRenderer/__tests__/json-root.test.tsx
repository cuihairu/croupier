/**
 * SUI-026 acceptance: serializable-executable requests (root arrays/
 * scalars, the SUI-011 degraded shape) get a JSON editing entry
 * inside the SchemaFormRenderer shared by generated pages/composite
 * pages -- the same handle contract (validate/getSubmitValues/submit),
 * the same AJV validator, the payload submitted as-is (no object
 * shell, the SUI-017 round-trip semantics), and a display of the
 * concrete reason (the root type) why the structured form cannot
 * render plus the actually usable entry.
 */
import React, { createRef } from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import SchemaFormRenderer, { type SchemaFormRendererHandle } from '@/components/SchemaFormRenderer';
import type { FormPresentationSpec, JSONSchema } from '@/types/dashboard';

const arraySpec: FormPresentationSpec = {
  jsonSchema: {
    type: 'array',
    items: { type: 'string' },
  } as unknown as JSONSchema,
  layout: 'vertical',
};

const scalarSpec: FormPresentationSpec = {
  jsonSchema: { type: 'integer' } as unknown as JSONSchema,
  layout: 'vertical',
};

const objectSpec: FormPresentationSpec = {
  jsonSchema: {
    type: 'object',
    properties: { name: { type: 'string' } },
  } as unknown as JSONSchema,
  layout: 'vertical',
};

function jsonEditor(): HTMLTextAreaElement {
  const editor = document.querySelector('[data-testid="json-root-editor"]');
  expect(editor).not.toBeNull();
  return editor as HTMLTextAreaElement;
}

describe('SchemaFormRenderer JSON root editing (SUI-026)', () => {
  test('root array renders JSON editor with concrete reason and no object form', () => {
    render(<SchemaFormRenderer spec={arraySpec} hideSubmit />);
    const editor = jsonEditor();
    // the SUI-017 seed: a root array -> []
    expect(editor.value).toBe('[]');
    // the concrete reason (the root type) + the actually usable entry note
    expect(screen.getByTestId('json-root-reason').textContent).toContain('array');
    // no object-form controls render (no rjsf inputs)
    expect(document.querySelector('input[type="text"]')).toBeNull();
  });

  test('submit sends the array verbatim (no object shell)', async () => {
    const onFinish = jest.fn();
    const ref = createRef<SchemaFormRendererHandle>();
    render(<SchemaFormRenderer spec={arraySpec} onFinish={onFinish} ref={ref} />);
    fireEvent.change(jsonEditor(), { target: { value: '["a","b"]' } });
    ref.current?.submit();
    await waitFor(() => expect(onFinish).toHaveBeenCalledTimes(1));
    expect(onFinish).toHaveBeenCalledWith(['a', 'b']);
  });

  test('invalid JSON blocks submit with a parse error', async () => {
    const onFinish = jest.fn();
    const ref = createRef<SchemaFormRendererHandle>();
    render(<SchemaFormRenderer spec={arraySpec} onFinish={onFinish} ref={ref} />);
    fireEvent.change(jsonEditor(), { target: { value: '["a",,' } });
    expect(ref.current?.validate()).toBe(false);
    ref.current?.submit();
    expect(onFinish).not.toHaveBeenCalled();
    // the parse-error display
    expect(await screen.findByText(/JSON 解析失败|Invalid JSON/)).toBeInTheDocument();
  });

  test('schema violation surfaces AJV errors through the same validator', async () => {
    const onFinish = jest.fn();
    const ref = createRef<SchemaFormRendererHandle>();
    render(<SchemaFormRenderer spec={arraySpec} onFinish={onFinish} ref={ref} />);
    // items type: string; a numeric element violates it
    fireEvent.change(jsonEditor(), { target: { value: '[1,2]' } });
    expect(ref.current?.validate()).toBe(false);
    ref.current?.submit();
    expect(onFinish).not.toHaveBeenCalled();
    expect(await screen.findByText(/不符合 schema|does not match the schema/)).toBeInTheDocument();
  });

  test('root scalar submits the typed value verbatim', async () => {
    const onFinish = jest.fn();
    const ref = createRef<SchemaFormRendererHandle>();
    render(<SchemaFormRenderer spec={scalarSpec} onFinish={onFinish} ref={ref} />);
    // the SUI-017 seed: a root scalar integer -> 0
    expect(jsonEditor().value).toBe('0');
    fireEvent.change(jsonEditor(), { target: { value: '5' } });
    ref.current?.submit();
    await waitFor(() => expect(onFinish).toHaveBeenCalledTimes(1));
    expect(onFinish).toHaveBeenCalledWith(5);
  });

  test('imperative getSubmitValues returns the parsed root value', () => {
    const ref = createRef<SchemaFormRendererHandle>();
    render(<SchemaFormRenderer spec={arraySpec} hideSubmit ref={ref} />);
    fireEvent.change(jsonEditor(), { target: { value: '["x"]' } });
    expect(ref.current?.getSubmitValues()).toEqual(['x']);
  });

  test('initialValues seed the editor and survive submit', async () => {
    const onFinish = jest.fn();
    const ref = createRef<SchemaFormRendererHandle>();
    render(
      <SchemaFormRenderer
        spec={arraySpec}
        initialValues={['seeded'] as unknown as Record<string, never>}
        onFinish={onFinish}
        ref={ref}
      />,
    );
    // the seed is pretty-formatted (JSON.stringify(_, null, 2)); assert by the parsed value
    expect(JSON.parse(jsonEditor().value)).toEqual(['seeded']);
    ref.current?.submit();
    await waitFor(() => expect(onFinish).toHaveBeenCalledTimes(1));
    expect(onFinish).toHaveBeenCalledWith(['seeded']);
  });

  test('object-root schemas keep the structured form (no JSON editor)', () => {
    render(<SchemaFormRenderer spec={objectSpec} hideSubmit />);
    expect(document.querySelector('[data-testid="json-root-editor"]')).toBeNull();
    // the object form renders as usual
    expect(document.querySelector('#root_name')).not.toBeNull();
  });
});
