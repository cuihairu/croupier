/**
 * SUI-025 acceptance: no config = the standard vertical
 * form (the rendering-side fallback).
 *
 * When the spec carries no fields (the publish-page Go
 * generator emits no fields for a hints-less schema; the
 * debug page's derivePresentationSpec behaves the same),
 * the render side synthesizes the standard fields from
 * jsonSchema as a fallback (including the type-defaulted
 * controls), through the same rendering pipeline as a
 * configured publish page. A real RJSF engine + a real
 * SchemaFormRenderer; asserts the textarea/checkbox
 * control mounting and the submit projection.
 */
import React, { createRef } from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import SchemaFormRenderer, { type SchemaFormRendererHandle } from '@/components/SchemaFormRenderer';
import type { FormPresentationSpec, JSONSchema } from '@/types/dashboard';

const fallbackSpec: FormPresentationSpec = {
  jsonSchema: {
    type: 'object',
    properties: {
      note: { type: 'string', maxLength: 300 },
      flag: { type: 'boolean' },
    },
  } as unknown as JSONSchema,
  layout: 'vertical',
};

describe('SchemaFormRenderer no-config standard vertical form (SUI-025)', () => {
  test('fields-less spec synthesizes type-default widgets (TextArea/Switch) and submits', async () => {
    const onFinish = jest.fn();
    const ref = createRef<SchemaFormRendererHandle>();
    render(<SchemaFormRenderer spec={fallbackSpec} onFinish={onFinish} ref={ref} />);

    // type-defaulted control mounting: maxLength>120 -> TextArea (a textarea element), boolean ->
    // Switch (ui:widget checkbox -> a checkbox element)
    const noteArea = document.querySelector('textarea');
    expect(noteArea).not.toBeNull();
    const checkbox = document.querySelector('input[type="checkbox"]');
    expect(checkbox).not.toBeNull();

    // the label fallback chain (F5): a derived field with no label -> a schema with no title -> a humanized key
    expect(screen.getByText('Note')).toBeInTheDocument();
    expect(screen.getByText('Flag')).toBeInTheDocument();

    fireEvent.change(noteArea as HTMLTextAreaElement, { target: { value: 'hello' } });
    fireEvent.click(checkbox as HTMLInputElement);
    ref.current?.submit();
    await waitFor(() => expect(onFinish).toHaveBeenCalledTimes(1));
    expect(onFinish).toHaveBeenCalledWith({ note: 'hello', flag: true });
  }, 15000);
});
