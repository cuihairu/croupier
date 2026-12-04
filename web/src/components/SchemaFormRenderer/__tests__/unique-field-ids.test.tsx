/**
 * SUI-027 acceptance: when two forms with the same schema mount on
 * one page, labels/errors/descriptions associate with their own
 * instance; the association stays stable when the same instance
 * re-renders.
 *
 * Real RJSF engine: asserts the two instances' control id prefixes
 * differ (the first instance keeps the default `root`, concurrent
 * instances take `root-2`...), the label's htmlFor points at this
 * instance's control, and after unmount returns the prefix, a
 * serial render goes back to the default prefix (existing
 * `#root_*` selectors unaffected).
 */
import React from 'react';
import { render, screen, act } from '@testing-library/react';
import SchemaFormRenderer from '@/components/SchemaFormRenderer';
import type { FormPresentationSpec, JSONSchema } from '@/types/dashboard';

const spec: FormPresentationSpec = {
  jsonSchema: {
    type: 'object',
    properties: { name: { type: 'string', title: '名称' } },
  } as unknown as JSONSchema,
  layout: 'vertical',
};

function nameInputOf(scope: ParentNode): HTMLInputElement {
  const input = scope.querySelector('input[type="text"]');
  expect(input).not.toBeNull();
  return input as HTMLInputElement;
}

describe('SchemaFormRenderer unique field ids across instances (SUI-027)', () => {
  test('two same-schema forms get distinct prefixes; labels bind to their own input', () => {
    const { unmount } = render(
      <div>
        <section data-testid="first">
          <SchemaFormRenderer spec={spec} hideSubmit />
        </section>
        <section data-testid="second">
          <SchemaFormRenderer spec={spec} hideSubmit />
        </section>
      </div>,
    );

    const first = nameInputOf(screen.getByTestId('first'));
    const second = nameInputOf(screen.getByTestId('second'));
    // ids differ and cover both prefix shapes
    expect(first.id).not.toBe(second.id);
    expect([first.id, second.id]).toEqual(
      expect.arrayContaining([expect.stringMatching(/^root_/), expect.stringMatching(/^root-2_/)]),
    );

    // the label's htmlFor associates this instance's control (the first instance's label does not point at the second instance's input)
    const firstLabel = screen.getByTestId('first').querySelector('label');
    expect(firstLabel?.getAttribute('for')).toBe(first.id);
    const secondLabel = screen.getByTestId('second').querySelector('label');
    expect(secondLabel?.getAttribute('for')).toBe(second.id);

    unmount();
  });

  test('rerender keeps the instance id stable; unmount releases the prefix for reuse', () => {
    const harness = render(<SchemaFormRenderer spec={spec} hideSubmit />);
    const before = nameInputOf(harness.container).id;
    // same-instance re-render: the prefix and control ids stay stable
    harness.rerender(<SchemaFormRenderer spec={spec} hideSubmit />);
    expect(nameInputOf(harness.container).id).toBe(before);
    expect(before).toMatch(/^root_/);
    harness.unmount();

    // after unmount returns it, a new instance claims the default `root` again (serial renders do not drift)
    const next = render(<SchemaFormRenderer spec={spec} hideSubmit />);
    expect(nameInputOf(next.container).id).toMatch(/^root_/);
    next.unmount();
  });

  test('input id and label survive a spec-value rerender without id churn', () => {
    const harness = render(
      <div data-testid="host">
        <SchemaFormRenderer spec={spec} initialValues={{ name: 'a' }} hideSubmit />
      </div>,
    );
    const inputBefore = nameInputOf(screen.getByTestId('host'));
    const labelBefore = screen.getByTestId('host').querySelector('label');
    act(() => {
      harness.rerender(
        <div data-testid="host">
          <SchemaFormRenderer spec={spec} initialValues={{ name: 'b' }} hideSubmit />
        </div>,
      );
    });
    const inputAfter = nameInputOf(screen.getByTestId('host'));
    const labelAfter = screen.getByTestId('host').querySelector('label');
    expect(inputAfter.id).toBe(inputBefore.id);
    expect(labelAfter?.getAttribute('for')).toBe(labelBefore?.getAttribute('for'));
    // initial-value changes still seed back as before (a stable association does not sacrifice existing behavior)
    expect(inputAfter.value).toBe('b');
    harness.unmount();
  });
});
