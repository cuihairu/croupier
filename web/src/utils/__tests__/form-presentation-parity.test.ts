/**
 * The SUI-025 shared expected result: reading the same
 * fixture as internal/dashboard/generator/
 * form_derivation_parity_test.go (testdata/
 * form_presentation_parity.json), asserting the web
 * debug page and the Go generator derive the default
 * form identically (top-level field order, controls,
 * groups, layout hints).
 */
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { derivePresentationSpec } from '@/utils/schemaHints';
import type { JSONSchema } from '@/types/dashboard';

interface ParityCase {
  name: string;
  schema: Record<string, unknown>;
  expected: {
    layout?: string;
    fields?: Array<Record<string, unknown>>;
    groups?: Array<Record<string, unknown>>;
  };
}

interface ParityFixture {
  cases: ParityCase[];
}

const fixturePath = resolve(__dirname, '../../../../testdata/form_presentation_parity.json');
const fixture = JSON.parse(readFileSync(fixturePath, 'utf8')) as ParityFixture;

describe('form presentation parity fixture (SUI-025)', () => {
  test('fixture contains parity cases', () => {
    expect(fixture.cases.length).toBeGreaterThan(0);
  });

  for (const parityCase of fixture.cases) {
    test(`case ${parityCase.name}`, () => {
      const spec = derivePresentationSpec(parityCase.schema as JSONSchema);
      expect({
        layout: spec.layout,
        fields: spec.fields,
        groups: spec.groups,
      }).toEqual(parityCase.expected);
    });
  }
});
