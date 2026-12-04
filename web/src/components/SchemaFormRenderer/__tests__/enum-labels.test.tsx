/**
 * SUI-023 acceptance: an enum's visible label is associated by
 * value, and label changes do not alter the submitted enum value.
 *
 * Real RJSF engine + real antd Select (under jsdom the dropdown
 * renders through a portal; fireEvent.mouseDown opens it,
 * textContent matching clicks an option); the submit path and
 * schema.enum stay real end to end: picking the "label" asserts
 * onFinish received the "original enum value".
 */
import React from 'react';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import SchemaFormRenderer from '@/components/SchemaFormRenderer';
import type { FormPresentationSpec, JSONSchema } from '@/types/dashboard';

function specWith(
  properties: Record<string, unknown>,
  fields?: Record<string, unknown>[],
): FormPresentationSpec {
  return {
    jsonSchema: { type: 'object', properties } as unknown as JSONSchema,
    fields: fields as FormPresentationSpec['fields'],
  };
}

async function openOptions(): Promise<Element[]> {
  const combobox = screen.getByRole('combobox');
  fireEvent.mouseDown(combobox);
  await waitFor(() => {
    expect(
      document.querySelectorAll('.ant-select-dropdown .ant-select-item-option').length,
    ).toBeGreaterThan(0);
  });
  // the rjsf antd Select renders an empty placeholder option first (the unselected state); real enum options carry text
  return Array.from(
    document.querySelectorAll('.ant-select-dropdown .ant-select-item-option'),
  ).filter((el) => (el.textContent ?? '').length > 0);
}

async function clickOptionByText(text: string): Promise<void> {
  const options = await openOptions();
  const target = options.find((el) => el.textContent === text);
  expect(target).toBeDefined();
  await act(async () => {
    fireEvent.click(target as Element);
  });
}

function submitForm(): void {
  fireEvent.click(screen.getByRole('button', { name: /提\s*交|submit/i }));
}

describe('SUI-023: 标签变化不改变提交的枚举值（真实 RJSF 提交路径）', () => {
  it('x-enum-options 数值枚举：点选标签提交原始数值', async () => {
    // the portal dropdown + waitFor can exceed jest's default 5s on loaded machines; relaxed explicitly

    const onFinish = jest.fn();
    const spec = specWith({
      level: {
        type: 'integer',
        title: '等级',
        enum: [0, 1, 2],
        'x-enum-options': [
          { value: 2, label: { 'zh-CN': '高级' } },
          { value: 0, label: { 'zh-CN': '普通' } },
        ],
      },
    });
    render(<SchemaFormRenderer spec={spec} onFinish={onFinish} />);

    // the dropdown shows the label (value 1 lacking a label -> the raw value string) and associates by value, not index
    const labels = (await openOptions()).map((el) => el.textContent);
    expect(labels).toEqual(['普通', '1', '高级']);

    await clickOptionByText('高级');
    submitForm();
    await waitFor(() => expect(onFinish).toHaveBeenCalled());
    // what is submitted is the raw enum value 2, not the label "advanced"
    expect(onFinish.mock.calls[0][0]).toEqual({ level: 2 });
  }, 15000);

  it('fields.enumOptions 声明顺序与 enum 无关：点选标签提交原始字符串值', async () => {
    const onFinish = jest.fn();
    const spec = specWith(
      { mode: { type: 'string', title: '类型', enum: ['mail', 'broadcast'] } },
      [
        {
          key: 'mode',
          enumOptions: [
            { value: 'broadcast', label: { 'zh-CN': '全服广播' } },
            { value: 'mail', label: { 'zh-CN': '邮件' } },
          ],
        },
      ],
    );
    render(<SchemaFormRenderer spec={spec} onFinish={onFinish} />);

    // after enumOptions are reordered the dropdown still associates labels by the schema.enum order
    const labels = (await openOptions()).map((el) => el.textContent);
    expect(labels).toEqual(['邮件', '全服广播']);

    await clickOptionByText('全服广播');
    submitForm();
    await waitFor(() => expect(onFinish).toHaveBeenCalled());
    expect(onFinish.mock.calls[0][0]).toEqual({ mode: 'broadcast' });
  }, 15000);
});
