/**
 * The F7 acceptance test: FormGroupSpec grouped rendering (a custom
 * root-level ObjectFieldTemplate)
 */
import * as umiMax from '@umijs/max';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { deriveRuntimeSchema } from '@/components/SchemaFormRenderer';
import SchemaFormRenderer from '@/components/SchemaFormRenderer';
import type { FormPresentationSpec, JSONSchema } from '@/types/dashboard';

const umiMock = umiMax as unknown as { getLocale?: () => string };
const schemaOf = (value: Record<string, unknown>): JSONSchema => value as unknown as JSONSchema;

describe('F7: formContext 分组元数据', () => {
  test('deriveRuntimeSchema 注入 __groups/__fieldGroups/__fieldWidths', () => {
    const spec: FormPresentationSpec = {
      jsonSchema: schemaOf({
        type: 'object',
        properties: { a: { type: 'string' }, b: { type: 'integer' } },
      }),
      groups: [{ key: 'g1', title: { 'zh-CN': '组一' }, fields: ['a'] }],
      fields: [{ key: 'b', width: 6 }],
    };
    const { formContext } = deriveRuntimeSchema(spec, {});
    expect(formContext.__groups).toEqual([
      { key: 'g1', title: { 'zh-CN': '组一' }, fields: ['a'] },
    ]);
    expect(formContext.__fieldGroups).toEqual({ a: 'g1' });
    expect(formContext.__fieldWidths).toEqual({ b: 6 });
  });

  test('无 groups 时不注入分组元数据', () => {
    const spec: FormPresentationSpec = {
      jsonSchema: schemaOf({ type: 'object', properties: { a: { type: 'string' } } }),
    };
    const { formContext } = deriveRuntimeSchema(spec, {});
    expect(formContext.__groups).toBeUndefined();
    expect(formContext.__fieldWidths).toBeUndefined();
  });
});

describe('F7: 分组渲染', () => {
  test('分组渲染为 Card（本地化标题），字段归属正确', () => {
    const spec: FormPresentationSpec = {
      jsonSchema: schemaOf({
        type: 'object',
        properties: {
          title: { type: 'string', title: '标题' },
          level: { type: 'integer', title: '等级' },
          solo: { type: 'string', title: '独立字段' },
        },
      }),
      groups: [{ key: 'basic', title: { 'zh-CN': '基本信息' }, fields: ['title', 'level'] }],
    };
    const { container } = render(<SchemaFormRenderer spec={spec} onFinish={jest.fn()} />);
    const card = container.querySelector('[data-testid="group-basic"]');
    expect(card).toBeTruthy();
    expect(screen.getByText('基本信息')).toBeTruthy();
    // SUI-024: group titles follow the current language
    const specEn: FormPresentationSpec = {
      jsonSchema: spec.jsonSchema,
      groups: [
        {
          key: 'basic',
          title: { 'zh-CN': '基本信息', 'en-US': 'Basic info' },
          fields: ['title', 'level'],
        },
      ],
    };
    umiMock.getLocale = (): string => 'en-US';
    const en = render(<SchemaFormRenderer spec={specEn} onFinish={jest.fn()} />);
    expect(en.getByText('Basic info')).toBeTruthy();
    en.unmount();
    delete umiMock.getLocale;
    // title/level inside the card, solo outside it
    expect(within(card as HTMLElement).getByLabelText('标题')).toBeTruthy();
    expect(within(card as HTMLElement).getByLabelText('等级')).toBeTruthy();
    expect(within(card as HTMLElement).queryByLabelText('独立字段')).toBeNull();
    expect(screen.getByLabelText('独立字段')).toBeTruthy();
  });

  test('collapsible 分组用 Collapse 可展开', () => {
    const spec: FormPresentationSpec = {
      jsonSchema: schemaOf({
        type: 'object',
        properties: { adv: { type: 'string', title: '高级项' } },
      }),
      groups: [
        {
          key: 'advanced',
          title: { 'zh-CN': '高级选项' },
          fields: ['adv'],
          collapsible: true,
          collapsed: true,
        },
      ],
    };
    const { container } = render(<SchemaFormRenderer spec={spec} onFinish={jest.fn()} />);
    const collapse = container.querySelector('[data-testid="group-advanced"]') as HTMLElement;
    expect(collapse).toBeTruthy();
    const item = collapse.querySelector('.ant-collapse-item') as HTMLElement;
    // collapsed by default
    expect(item.className).not.toContain('ant-collapse-item-active');
    // expanded by clicking the header
    fireEvent.click(collapse.querySelector('.ant-collapse-header') as Element);
    expect(item.className).toContain('ant-collapse-item-active');
  });

  test('width 生效为 Col 栅格宽度（SUI-028：协议 12 栏 ×2 → antd 24 栏）', () => {
    const spec: FormPresentationSpec = {
      jsonSchema: schemaOf({
        type: 'object',
        properties: { half: { type: 'string', title: '半宽' } },
      }),
      fields: [{ key: 'half', width: 6 }],
    };
    const { container } = render(<SchemaFormRenderer spec={spec} onFinish={jest.fn()} />);
    const col = container.querySelector('.ant-col-12');
    expect(col).toBeTruthy();
    expect(col?.querySelector('input#root_half')).toBeTruthy();
    // a full row on narrow screens, half a row on medium, the full span on wide
    expect(col?.className).toContain('ant-col-xs-24');
    expect(col?.className).toContain('ant-col-md-12');
    expect(col?.className).toContain('ant-col-lg-12');
  });

  test('无分组时不产生 Card，行为与默认一致', () => {
    const spec: FormPresentationSpec = {
      jsonSchema: schemaOf({
        type: 'object',
        properties: { plain: { type: 'string', title: '普通' } },
      }),
    };
    const { container } = render(<SchemaFormRenderer spec={spec} onFinish={jest.fn()} />);
    expect(container.querySelector('.ant-card')).toBeNull();
    expect(screen.getByLabelText('普通')).toBeTruthy();
  });

  test('layout grid：字段缺省宽度走 formContext.colSpan=12（半行）', () => {
    const spec: FormPresentationSpec = {
      jsonSchema: schemaOf({
        type: 'object',
        properties: { a: { type: 'string', title: '甲' }, b: { type: 'string', title: '乙' } },
      }),
      layout: 'grid',
      groups: [{ key: 'g', title: { 'zh-CN': '网格组' }, fields: ['a', 'b'] }],
    };
    const { container } = render(<SchemaFormRenderer spec={spec} onFinish={jest.fn()} />);
    const card = container.querySelector('[data-testid="group-g"]') as HTMLElement;
    expect(card).toBeTruthy();
    // no per-field width -> colSpan 12 wins over defaultSpan (not 24)
    expect(card.querySelectorAll('.ant-col-12')).toHaveLength(2);
  });

  test('空分组（fields 为空）被过滤：不渲染该分组容器', () => {
    const spec: FormPresentationSpec = {
      jsonSchema: schemaOf({
        type: 'object',
        properties: { a: { type: 'string', title: '甲' } },
      }),
      groups: [
        { key: 'g-real', title: { 'zh-CN': '实组' }, fields: ['a'] },
        { key: 'g-empty', title: { 'zh-CN': '空组' }, fields: [] },
      ],
    };
    const { container } = render(<SchemaFormRenderer spec={spec} onFinish={jest.fn()} />);
    expect(container.querySelector('[data-testid="group-g-real"]')).toBeTruthy();
    expect(container.querySelector('[data-testid="group-g-empty"]')).toBeNull();
  });

  test('collapsible 分组未指定 collapsed：默认展开', () => {
    const spec: FormPresentationSpec = {
      jsonSchema: schemaOf({
        type: 'object',
        properties: { opt: { type: 'string', title: '可选项' } },
      }),
      groups: [
        { key: 'open', title: { 'zh-CN': '默认展开组' }, fields: ['opt'], collapsible: true },
      ],
    };
    const { container } = render(<SchemaFormRenderer spec={spec} onFinish={jest.fn()} />);
    const collapse = container.querySelector('[data-testid="group-open"]') as HTMLElement;
    expect(collapse).toBeTruthy();
    const item = collapse.querySelector('.ant-collapse-item') as HTMLElement;
    // defaultActiveKey=[key] -> the expanded state by default
    expect(item.className).toContain('ant-collapse-item-active');
  });
});
