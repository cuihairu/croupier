/**
 * SUI-028 acceptance: the protocol's 12-column width and its antd
 * 24-column conversion are explicit; wide screens get multiple
 * columns, narrow screens stay readable and operable; groups and
 * long fields keep their shape under the responsive grid.
 *
 * The real render chain: SchemaFormRenderer + the custom
 * ObjectFieldTemplate; assert width x2 landing, xs/md/lg breakpoint
 * spans, legacy width=0/out-of-range treated as unset, and group
 * containers/long-text fields staying readable (a full row) on
 * both narrow and wide screens.
 */
import React from 'react';
import { render, screen } from '@testing-library/react';
import SchemaFormRenderer from '@/components/SchemaFormRenderer';
import { responsiveSpanFor } from '@/components/SchemaFormRenderer/templates';
import type { FormPresentationSpec, JSONSchema } from '@/types/dashboard';

function schemaOf(properties: Record<string, unknown>): JSONSchema {
  return { type: 'object', properties } as unknown as JSONSchema;
}

/** rjsf antd's FieldTemplate carries its own Form.Item > Col layer,
 * with the template's grid Col outside it; locate template columns
 * with `.ant-row > .ant-col` (the inner Form.Item's Col is a fixed
 * `ant-col-24` wrapper column). */
function colOf(container: HTMLElement, name: string): HTMLElement {
  const input = screen.getByLabelText(name);
  const cols = Array.from(container.querySelectorAll<HTMLElement>('.ant-col'));
  const col = cols.find(
    (candidate) =>
      candidate.querySelector(`#${CSS.escape(input.id)}`) !== null &&
      !candidate.classList.contains('ant-form-item-control'),
  );
  expect(col).not.toBeNull();
  return col as HTMLElement;
}

describe('SchemaFormRenderer responsive width (SUI-028)', () => {
  test('12-column protocol width maps to 24-column antd span and breakpoints', () => {
    const spec: FormPresentationSpec = {
      jsonSchema: schemaOf({
        quarter: { type: 'string', title: '四分之一' },
        third: { type: 'string', title: '三分之一' },
      }),
      fields: [
        { key: 'quarter', width: 3 },
        { key: 'third', width: 4 },
      ],
    };
    const { container } = render(<SchemaFormRenderer spec={spec} hideSubmit />);
    const quarter = colOf(container, '四分之一');
    const third = colOf(container, '三分之一');
    // protocol 12 columns x2: 3 -> 6 columns (1/4 row), 4 -> 8 columns (1/3 row)
    expect(quarter.className).toContain('ant-col-6');
    expect(third.className).toContain('ant-col-8');
    // xs narrow screen takes a full row; md starts at half; lg the full span (multiple columns on wide screens)
    for (const col of [quarter, third]) {
      expect(col.className).toContain('ant-col-xs-24');
      expect(col.className).toContain('ant-col-md-12');
    }
    expect(quarter.className).toContain('ant-col-lg-6');
    expect(third.className).toContain('ant-col-lg-8');
  });

  test('breakpoint helper: full-width fields stay full at every size', () => {
    expect(responsiveSpanFor(24)).toEqual({ xs: 24, md: 24, lg: 24 });
    expect(responsiveSpanFor(12)).toEqual({ xs: 24, md: 12, lg: 12 });
    expect(responsiveSpanFor(8)).toEqual({ xs: 24, md: 12, lg: 8 });
    // when the span is short of a full row, medium screens grow it to at least half a row, avoiding an unoperable narrow column
    expect(responsiveSpanFor(2)).toEqual({ xs: 24, md: 12, lg: 2 });
  });

  test('width 0 (unset) and out-of-range legacy values fall back to type defaults', () => {
    const spec: FormPresentationSpec = {
      jsonSchema: schemaOf({
        a: { type: 'string', title: '甲' },
        b: { type: 'string', title: '乙' },
      }),
      // 0 = unset; 13 = out-of-range legacy config (the validator rejects it too) -- both treated as unset
      fields: [
        { key: 'a', width: 0 },
        { key: 'b', width: 13 },
      ],
    };
    const { container } = render(<SchemaFormRenderer spec={spec} hideSubmit />);
    // two fields share one row -> the type's default half row (24/2=12)
    expect(colOf(container, '甲').className).toContain('ant-col-12');
    expect(colOf(container, '乙').className).toContain('ant-col-12');
  });

  test('grouped long text field stays full-width and readable at every breakpoint', () => {
    const spec: FormPresentationSpec = {
      jsonSchema: schemaOf({
        title: { type: 'string', title: '标题' },
        body: { type: 'string', title: '正文' },
      }),
      fields: [
        { key: 'title', width: 6 },
        { key: 'body', widget: 'TextArea' },
      ],
      groups: [{ key: 'g', title: { 'zh-CN': '内容' }, fields: ['title', 'body'] }],
    };
    const { container } = render(<SchemaFormRenderer spec={spec} hideSubmit />);
    const group = container.querySelector('[data-testid="group-g"]');
    expect(group).not.toBeNull();
    const title = colOf(container, '标题');
    const body = colOf(container, '正文');
    expect(title.className).toContain('ant-col-12');
    // the long-text field takes a full row and keeps it on narrow screens
    expect(body.className).toContain('ant-col-24');
    expect(body.className).toContain('ant-col-xs-24');
    expect(body.className).toContain('ant-col-lg-24');
  });
});
