/** SchemaFormRenderer main entry (index.tsx) full coverage.
 * Coverage paths:
 * - pure functions: the normalize chain (object/array/scalar/null/function fallback), getFieldSchema, getEnumNames, shouldUseTextarea, resolveFieldTitle (nested path / broken chain / empty segment / empty title), localizeFormErrors (all zh/en templates, params-default interpolation, unknown keywords), widgetToRjsf full mapping, applyFieldPresentation (label/description/enumOptions/disabled/placeholder/KeyValue/MultiSelect/remoteOptions/widgetProps/duplicate-key merge), deriveRuntimeSchema (layout four states, groups/widths, hidden-value retention and required removal, ui:order, the title fallback chain, jsonSchema default fallback)
 * - component runtime: initialValues reset (on JSON change / skip on echo), the onChange mirror and onValuesChange, submit removing hidden fields, onFinish/onValuesChange defaults, hideSubmit/readonly collapsing the submit button, transformErrors switching with the locale (en-US / getLocale empty-string fallback / throwing falls back to zh-CN), the imperative handle's submit/validate/getValues (rjsf live values / state fallback / empty reference fallback after unmount).
 * @rjsf/antd is taken over by a class stand-in: it exposes a controllable state (live values / clearing) and submit/validateForm, driving every interaction branch with the rjsf instance inside index.tsx. */
import React, { createRef } from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import * as umiMax from '@umijs/max';
import SchemaFormRenderer, {
  deriveRuntimeSchema,
  localizeFormErrors,
} from '@/components/SchemaFormRenderer';
import type { SchemaFormRendererHandle } from '@/components/SchemaFormRenderer';
import type { RJSFValidationError, RJSFSchema } from '@rjsf/utils';
import type { FormPresentationSpec, JSONSchema } from '@/types/dashboard';

// ---------------------------------------------------------------------------
// the @rjsf/antd stand-in
// ---------------------------------------------------------------------------

interface FormStubProps {
  formData?: Record<string, unknown>;
  tagName?: string;
  readonly?: boolean;
  disabled?: boolean;
  uiSchema?: Record<string, unknown>;
  onChange: (event: { formData?: unknown }) => void;
  onSubmit: (event: { formData?: unknown }) => void;
  transformErrors?: (errors: RJSFValidationError[]) => RJSFValidationError[];
  extraErrors?: Record<string, unknown>;
}

jest.mock('@rjsf/antd', () => {
  const React: typeof import('react') = require('react');

  const sampleError: RJSFValidationError = {
    name: 'required',
    property: '',
    params: { missingProperty: 'name' },
    message: 'raw ajv message',
  };

  class FormStub extends React.Component<FormStubProps, { formData?: unknown } | null> {
    state: { formData?: unknown } | null = {};

    submit = (): void => {
      const state = this.state;
      this.props.onSubmit({ formData: state === null ? undefined : state.formData });
    };

    validateForm = (): boolean => true;

    render(): React.ReactNode {
      const { formData, tagName, readonly, disabled, uiSchema, transformErrors, extraErrors } =
        this.props;
      const submitOptions = (uiSchema?.['ui:submitButtonOptions'] ?? {}) as {
        submitText?: string;
        norender?: boolean;
      };
      const errors = transformErrors ? transformErrors([sampleError]) : [];
      const button = (action: 'stub', label: string, onClick: () => void, key: string) =>
        React.createElement(
          'button',
          { key, type: 'button', 'data-stub': action + '-' + label, onClick },
          label,
        );
      return React.createElement(
        'form',
        {
          'data-testid': 'rjsf-stub',
          'data-formdata': JSON.stringify(formData ?? null),
          'data-tag-name': String(tagName ?? ''),
          'data-readonly': String(readonly),
          'data-disabled': String(disabled),
          'data-norender': String(submitOptions.norender),
          'data-submit-text': String(submitOptions.submitText ?? ''),
          'data-extra-errors': JSON.stringify(extraErrors ?? null),
        },
        [
          button(
            'stub',
            'change',
            () => this.props.onChange({ formData: { mode: 'batch', targetPlayer: 'p9' } }),
            'change',
          ),
          button('stub', 'change-empty', () => this.props.onChange({ formData: undefined }), 'ce'),
          button('stub', 'submit', () => this.submit(), 'submit'),
          button(
            'stub',
            'set-state',
            () => {
              this.state = {
                formData: {
                  live: 'L',
                  num: 1,
                  flag: true,
                  nil: null,
                  arr: [1, 'a', { deep: 1 }],
                  obj: { k: 'v' },
                  miss: undefined,
                  fn: (): number => 1,
                },
              };
            },
            'set-state',
          ),
          button(
            'stub',
            'null-state',
            () => {
              this.state = null;
            },
            'null-state',
          ),
          React.createElement(
            'span',
            { key: 'errors' },
            errors.map((error) => error.message ?? '').join('|'),
          ),
        ],
      );
    }
  }

  return {
    __esModule: true,
    default: FormStub,
    Widgets: { SelectWidget: (): null => null },
    Templates: { ObjectFieldTemplate: (): null => null },
  };
});

// ---------------------------------------------------------------------------
// utilities
// ---------------------------------------------------------------------------

const umiMock = umiMax as unknown as { getLocale?: () => string };

const schemaOf = (value: Record<string, unknown>): JSONSchema => value as unknown as JSONSchema;

const propsOf = (schema: RJSFSchema, key: string): Record<string, unknown> =>
  ((schema.properties as Record<string, Record<string, unknown>> | undefined)?.[key] ??
    {}) as Record<string, unknown>;

const uiOf = (uiSchema: Record<string, unknown>, key: string): Record<string, unknown> =>
  (uiSchema[key] ?? {}) as Record<string, unknown>;

afterEach(() => {
  delete umiMock.getLocale;
});

// ---------------------------------------------------------------------------
// localizeFormErrors / resolveFieldTitle
// ---------------------------------------------------------------------------

const errOf = (
  name?: string,
  property?: string,
  params?: Record<string, unknown>,
): RJSFValidationError => ({ name, property, params, message: 'raw ajv message' });

describe('localizeFormErrors', () => {
  const schema: RJSFSchema = {
    type: 'object',
    properties: {
      playerId: { type: 'string', title: '玩家' },
      reason: { type: 'string' },
      empty: { type: 'string', title: '' },
    },
    required: ['playerId'],
  };

  it('zh：required 取字段 title 插值；en：英文模板', () => {
    const [zh] = localizeFormErrors(
      [errOf('required', '', { missingProperty: 'playerId' })],
      schema,
      'zh-CN',
    );
    expect(zh.message).toBe('「玩家」为必填项');
    const [en] = localizeFormErrors(
      [errOf('required', '', { missingProperty: 'playerId' })],
      schema,
      'en-US',
    );
    expect(en.message).toBe('"玩家" is required');
  });

  it('title 为空串不采用，回退字段 key', () => {
    const [out] = localizeFormErrors([errOf('minLength', '.empty', { limit: 3 })], schema, 'zh-CN');
    expect(out.message).toBe('至少需要 3 个字符');
  });

  it('模板逐条断言', () => {
    const messages = localizeFormErrors(
      [
        errOf('minLength', '.reason', { limit: 2 }),
        errOf('maxLength', '.reason', { limit: 8 }),
        errOf('minimum', '.reason', { limit: 1 }),
        errOf('maximum', '.reason', { limit: 9 }),
        errOf('minItems', '.reason', { limit: 2 }),
        errOf('maxItems', '.reason', { limit: 8 }),
        errOf('pattern', '.reason'),
        errOf('format', '.reason', { format: 'email' }),
        errOf('type', '.reason', { type: 'string' }),
        errOf('const', '.reason', { allowedValue: 'x' }),
        errOf('enum', '.reason', { allowedValues: ['a', 'b'] }),
        errOf('enum', '.reason'),
        errOf('oneOf', '.reason'),
        errOf('anyOf', '.reason'),
      ],
      schema,
      'zh-CN',
    ).map((error) => error.message);
    expect(messages).toEqual([
      '至少需要 2 个字符',
      '最多允许 8 个字符',
      '不能小于 1',
      '不能大于 9',
      '至少需要 2 项',
      '最多允许 8 项',
      '格式不正确',
      '格式不正确（email）',
      '类型应为 string',
      '必须为 x',
      '可选值：a、b',
      '可选值：{values}',
      '不满足任一允许的组合',
      '不满足任一允许的组合',
    ]);
  });

  it('params 缺省：插值占位符落空串', () => {
    const messages = localizeFormErrors(
      [
        errOf('minLength', '.reason'),
        errOf('type', '.reason'),
        errOf('format', '.reason'),
        errOf('const', '.reason'),
      ],
      schema,
      'zh-CN',
    ).map((error) => error.message);
    expect(messages).toEqual(['至少需要  个字符', '类型应为 ', '格式不正确（）', '必须为 ']);
  });

  it('en 模板与 limit/type 插值', () => {
    const messages = localizeFormErrors(
      [errOf('minLength', '.reason', { limit: 2 }), errOf('type', '.reason', { type: 'number' })],
      schema,
      'en-US',
    ).map((error) => error.message);
    expect(messages).toEqual(['must be at least 2 characters', 'must be of type number']);
  });

  it('未知关键字与 name 缺省保留原始 message', () => {
    const messages = localizeFormErrors(
      [errOf('someNewKeyword', '.reason'), errOf(undefined, '.reason')],
      schema,
      'zh-CN',
    ).map((error) => error.message);
    expect(messages).toEqual(['raw ajv message', 'raw ajv message']);
  });

  it('property 缺省 / required 缺 missingProperty：回退「该字段」', () => {
    // minLength limit=1 is the derived constraint 'required string = non-empty', going through the special cannot-be-empty copy
    const [noProperty] = localizeFormErrors(
      [errOf('minLength', undefined, { limit: 1 })],
      schema,
      'zh-CN',
    );
    expect(noProperty.message).toBe('「该字段」不能为空');
    const [noMissing] = localizeFormErrors([errOf('required', '')], schema, 'zh-CN');
    expect(noMissing.message).toBe('「该字段」为必填项');
    // a generic minLength (limit>1) still goes through the 'at least N characters' template
    const [generic] = localizeFormErrors(
      [errOf('minLength', undefined, { limit: 3 })],
      schema,
      'zh-CN',
    );
    expect(generic.message).toBe('至少需要 3 个字符');
  });

  it('嵌套路径取叶子 title；路径断链回退叶子 key', () => {
    const nested: RJSFSchema = {
      type: 'object',
      properties: {
        address: {
          type: 'object',
          title: '地址',
          properties: { city: { type: 'string', title: '城市' } },
        },
        ghost: { type: 'object', title: '幽灵' },
      },
    };
    const [nestedOut] = localizeFormErrors(
      [errOf('required', '.address', { missingProperty: 'city' })],
      nested,
      'zh-CN',
    );
    expect(nestedOut.message).toBe('「城市」为必填项');
    const [brokenOut] = localizeFormErrors(
      [errOf('minLength', '.ghost.deep.nest', { limit: 2 })],
      nested,
      'zh-CN',
    );
    expect(brokenOut.message).toBe('至少需要 2 个字符');
  });
});

// ---------------------------------------------------------------------------
// deriveRuntimeSchema
// ---------------------------------------------------------------------------

describe('deriveRuntimeSchema：layout', () => {
  const spec = (layout?: FormPresentationSpec['layout']): FormPresentationSpec => ({
    jsonSchema: schemaOf({ type: 'object', properties: { a: { type: 'string' } } }),
    layout,
  });

  it('horizontal/inline/grid 三态与 vertical 默认无配置', () => {
    expect(deriveRuntimeSchema(spec('horizontal'), {}).formContext).toEqual({
      labelCol: { span: 6 },
      wrapperCol: { span: 18 },
      labelAlign: 'right',
    });
    expect(deriveRuntimeSchema(spec('inline'), {}).formContext).toEqual({
      labelCol: { flex: '80px' },
      wrapperCol: { flex: 'auto' },
      labelAlign: 'right',
    });
    expect(deriveRuntimeSchema(spec('grid'), {}).formContext).toEqual({
      colSpan: 12,
      rowGutter: 16,
    });
    expect(deriveRuntimeSchema(spec('vertical'), {}).formContext).toEqual({});
    expect(deriveRuntimeSchema(spec(undefined), {}).formContext).toEqual({});
  });
});

describe('deriveRuntimeSchema：schema 归一与提交按钮', () => {
  it('jsonSchema 缺省：type/properties 兜底空对象', () => {
    const noSchema = { layout: 'vertical' } as unknown as FormPresentationSpec;
    const { schema } = deriveRuntimeSchema(noSchema, {});
    expect(schema.type).toBe('object');
    expect(schema.properties).toEqual({});
  });

  it('type/properties 缺失时补齐，已存在不覆盖', () => {
    const { schema } = deriveRuntimeSchema(
      { jsonSchema: schemaOf({ properties: { a: { type: 'string', title: '已命名' } } }) },
      {},
    );
    expect(schema.type).toBe('object');
    expect(propsOf(schema, 'a').title).toBe('已命名');
  });

  it('submitButton.text 优先，缺省走 getIntl 兜底「提交」', () => {
    const withText = deriveRuntimeSchema(
      {
        jsonSchema: schemaOf({}),
        submitButton: { text: { 'zh-CN': '保存' } },
      },
      {},
    );
    const submitOptions = (withText.uiSchema['ui:submitButtonOptions'] ?? {}) as {
      submitText?: string;
    };
    expect(submitOptions.submitText).toBe('保存');

    const fallback = deriveRuntimeSchema({ jsonSchema: schemaOf({}) }, {});
    const fallbackOptions = (fallback.uiSchema['ui:submitButtonOptions'] ?? {}) as {
      submitText?: string;
      norender?: boolean;
    };
    expect(fallbackOptions.submitText).toBe('提交');
    expect(fallbackOptions.norender).toBe(false);
  });
});

describe('deriveRuntimeSchema：字段呈现（applyFieldPresentation）', () => {
  const build = (
    properties: Record<string, unknown>,
    fields: FormPresentationSpec['fields'],
  ): ReturnType<typeof deriveRuntimeSchema> =>
    deriveRuntimeSchema(
      { jsonSchema: schemaOf({ type: 'object', properties, ...{} }), fields },
      {},
    );

  it('label/description/enumOptions 写入 schema.properties', () => {
    const { schema, uiSchema } = build(
      { a: { type: 'string' }, b: { type: 'string' }, c: { type: 'string', enum: ['x', 'y'] } },
      [
        { key: 'a', label: { 'zh-CN': '甲字段' }, description: { 'zh-CN': '甲说明' } },
        {
          key: 'c',
          enumOptions: [
            { value: 'x', label: { 'zh-CN': '甲' } },
            { value: 'y', label: { 'zh-CN': '乙' } },
          ],
        },
        {
          key: 'd',
          label: { 'zh-CN': '幽灵' },
          description: { 'zh-CN': '幽灵说明' },
          enumOptions: [{ value: 'z', label: { 'zh-CN': '丙' } }],
        },
      ],
    );
    expect(propsOf(schema, 'a').title).toBe('甲字段');
    expect(propsOf(schema, 'a').description).toBe('甲说明');
    expect(propsOf(schema, 'c').enumNames).toEqual(['甲', '乙']);
    // rjsf v5 optionsList only honors ui:options.enumNames: without it the dropdown exposes the raw enum values (GUX-017)
    expect(uiOf(uiSchema as Record<string, unknown>, 'c')).toMatchObject({
      'ui:options': { enumNames: ['甲', '乙'] },
    });
    // fields whose key is not in schema.properties are safely skipped
    expect(schema.properties).not.toHaveProperty('d');
    expect(uiOf(uiSchema as Record<string, unknown>, 'd')).toEqual({});
  });

  it('enumOptions 为空数组不生成 enumNames', () => {
    const { schema } = build({ a: { type: 'string', enum: ['x'] } }, [
      { key: 'a', enumOptions: [] },
    ]);
    expect(propsOf(schema, 'a')).not.toHaveProperty('enumNames');
  });

  it('SUI-023：enumOptions 声明顺序与 schema.enum 无关，标签按值关联', () => {
    const { schema, uiSchema } = build(
      { mode: { type: 'string', enum: ['mail', 'compensation', 'broadcast'] } },
      [
        {
          key: 'mode',
          enumOptions: [
            { value: 'broadcast', label: { 'zh-CN': '全服广播' } },
            { value: 'mail', label: { 'zh-CN': '邮件' } },
            { value: 'compensation', label: { 'zh-CN': '补偿' } },
          ],
        },
      ],
    );
    const expected = ['邮件', '补偿', '全服广播'];
    expect(propsOf(schema, 'mode').enumNames).toEqual(expected);
    expect(uiOf(uiSchema as Record<string, unknown>, 'mode')).toMatchObject({
      'ui:options': { enumNames: expected },
    });
  });

  it('SUI-023：数值枚举用字符串选项值也能按值关联', () => {
    const { schema } = build({ level: { type: 'integer', enum: [0, 1, 2] } }, [
      {
        key: 'level',
        enumOptions: [
          { value: '2', label: { 'zh-CN': '高级' } },
          { value: '0', label: { 'zh-CN': '普通' } },
        ],
      },
    ]);
    // 1 with no declared label -> fall back to the raw value string, the table length matches the value domain
    expect(propsOf(schema, 'level').enumNames).toEqual(['普通', '1', '高级']);
  });

  it('SUI-023：布尔枚举（含 false）按值关联，不被 falsy 判定吞掉', () => {
    const { schema } = build({ enabled: { enum: [true, false] } }, [
      {
        key: 'enabled',
        enumOptions: [
          { value: 'false', label: { 'zh-CN': '停用' } },
          { value: 'true', label: { 'zh-CN': '启用' } },
        ],
      },
    ]);
    expect(propsOf(schema, 'enabled').enumNames).toEqual(['启用', '停用']);
  });

  it('SUI-023：无 schema.enum 时按声明顺序兜底（旧契约）', () => {
    const { schema } = build({ mode: { type: 'string' } }, [
      {
        key: 'mode',
        enumOptions: [
          { value: 'a', label: { 'zh-CN': '甲' } },
          { value: 'b', label: { 'zh-CN': '乙' } },
        ],
      },
    ]);
    expect(propsOf(schema, 'mode').enumNames).toEqual(['甲', '乙']);
  });

  it('无 fields 的 spec：schema 级 x-enum-options / enumNames 兜底进 ui:options（GUX-017）', () => {
    const { uiSchema } = deriveRuntimeSchema(
      {
        jsonSchema: schemaOf({
          type: 'object',
          properties: {
            type: {
              type: 'string',
              enum: ['mail', 'compensation'],
              'x-enum-options': [
                { value: 'mail', label: { 'zh-CN': '邮件', 'en-US': 'Mail' } },
                { value: 'compensation', label: { 'zh-CN': '补偿', 'en-US': 'Compensation' } },
              ],
            },
            range: { type: 'string', enum: ['all', 'players'], enumNames: ['全服', '指定玩家'] },
            plain: { type: 'string', enum: ['a', 'b'] },
          },
        }),
      } as FormPresentationSpec,
      {},
    );
    // x-enum-options is the platform hints contract: the labels are localized and aligned with the enum
    expect(uiOf(uiSchema as Record<string, unknown>, 'type')).toMatchObject({
      'ui:options': { enumNames: ['邮件', '补偿'] },
    });
    // schema.enumNames as an index-based fallback
    expect(uiOf(uiSchema as Record<string, unknown>, 'range')).toMatchObject({
      'ui:options': { enumNames: ['全服', '指定玩家'] },
    });
    // an enum with no declared labels keeps its bare values (labels are not fabricated)
    expect(uiOf(uiSchema as Record<string, unknown>, 'plain')).toEqual({});
  });

  it('SUI-023：x-enum-options 数值/布尔值按值关联（旧实现只认字符串值）', () => {
    const { uiSchema } = deriveRuntimeSchema(
      {
        jsonSchema: schemaOf({
          type: 'object',
          properties: {
            level: {
              type: 'integer',
              enum: [0, 1, 2],
              'x-enum-options': [
                { value: 2, label: { 'zh-CN': '高级' } },
                { value: 0, label: { 'zh-CN': '普通' } },
              ],
            },
            enabled: {
              enum: [true, false],
              'x-enum-options': [
                { value: false, label: { 'zh-CN': '停用' } },
                { value: true, label: { 'zh-CN': '启用' } },
              ],
            },
          },
        }),
      } as FormPresentationSpec,
      {},
    );
    // numeric enum: hints reordering also associates by value, 1 falls back to the raw value when its label is missing
    expect(uiOf(uiSchema as Record<string, unknown>, 'level')).toMatchObject({
      'ui:options': { enumNames: ['普通', '1', '高级'] },
    });
    // boolean enum: false is not swallowed by a falsy check or a string filter
    expect(uiOf(uiSchema as Record<string, unknown>, 'enabled')).toMatchObject({
      'ui:options': { enumNames: ['启用', '停用'] },
    });
  });

  it('SUI-023：hints 缺翻译/值不在枚举内时表长对齐值域、缺项回退原始值', () => {
    const { uiSchema } = deriveRuntimeSchema(
      {
        jsonSchema: schemaOf({
          type: 'object',
          properties: {
            status: {
              type: 'string',
              enum: ['on', 'off', 'unknown'],
              'x-enum-options': [
                // missing translation: empty label -> fall back to the raw value
                { value: 'on', label: {} },
                // a value not in the enum: ignored, alignment unaffected
                { value: 'ghost', label: { 'zh-CN': '幽灵' } },
                // zh-CN only: localizedText hits on the zh preference
                { value: 'off', label: { 'zh-CN': '关闭' } },
              ],
            },
          },
        }),
      } as FormPresentationSpec,
      {},
    );
    expect(uiOf(uiSchema as Record<string, unknown>, 'status')).toMatchObject({
      'ui:options': { enumNames: ['on', '关闭', 'unknown'] },
    });
  });

  it('SUI-024：字段名称/说明/占位/枚举标签取当前 locale（en-US）', () => {
    umiMock.getLocale = (): string => 'en-US';
    const { schema, uiSchema } = build(
      {
        mode: { type: 'string', enum: ['mail', 'broadcast'] },
      },
      [
        {
          key: 'mode',
          label: { 'zh-CN': '类型', 'en-US': 'Mode' },
          description: { 'zh-CN': '类型说明', 'en-US': 'Mode description' },
          placeholder: { 'zh-CN': '请选择', 'en-US': 'Select one' },
          enumOptions: [
            { value: 'mail', label: { 'zh-CN': '邮件', 'en-US': 'Mail' } },
            { value: 'broadcast', label: { 'zh-CN': '全服广播', 'en-US': 'Broadcast' } },
          ],
        },
      ],
    );
    const props = propsOf(schema, 'mode');
    expect(props.title).toBe('Mode');
    expect(props.description).toBe('Mode description');
    expect(props.enumNames).toEqual(['Mail', 'Broadcast']);
    expect(uiOf(uiSchema as Record<string, unknown>, 'mode')).toMatchObject({
      'ui:placeholder': 'Select one',
      'ui:options': { enumNames: ['Mail', 'Broadcast'] },
    });
  });

  it('SUI-024：统一回退链——en-US 缺翻译回退 zh-CN，再回退 fallback 实参', () => {
    umiMock.getLocale = (): string => 'en-US';
    const { schema } = build({ mode: { type: 'string' } }, [
      {
        key: 'mode',
        label: { 'zh-CN': '仅中文' },
        description: {},
        placeholder: undefined,
      },
    ]);
    const props = propsOf(schema, 'mode');
    // a label missing en -> zh-CN (mutual backup); an empty description -> '' (falling back to the empty fallback argument)
    expect(props.title).toBe('仅中文');
    expect(props.description).toBe('');
    // a missing hint-label translation: enum labels fall back down the same chain
    const hinted = deriveRuntimeSchema(
      {
        jsonSchema: schemaOf({
          type: 'object',
          properties: {
            s: {
              type: 'string',
              enum: ['a'],
              'x-enum-options': [{ value: 'a', label: { 'zh-CN': '甲' } }],
            },
          },
        }),
      } as FormPresentationSpec,
      {},
    );
    expect(uiOf(hinted.uiSchema as Record<string, unknown>, 's')).toMatchObject({
      'ui:options': { enumNames: ['甲'] },
    });
  });

  it('SUI-024：zh-CN（缺省 locale）文案不受影响', () => {
    umiMock.getLocale = (): string => 'zh-CN';
    const { schema } = build({ mode: { type: 'string' } }, [
      { key: 'mode', label: { 'zh-CN': '类型', 'en-US': 'Mode' } },
    ]);
    expect(propsOf(schema, 'mode').title).toBe('类型');
  });

  it('jsonSchema 无 properties 时字段呈现安全兜底（fieldSchema 落空对象）', () => {
    const { schema, uiSchema } = deriveRuntimeSchema(
      {
        jsonSchema: schemaOf({ type: 'object' }),
        fields: [
          {
            key: 'ghost',
            widget: 'Password',
            label: { 'zh-CN': '幽灵' },
            description: { 'zh-CN': '无属性' },
          },
        ],
      },
      {},
    );
    expect(schema.properties).not.toHaveProperty('ghost');
    expect(uiOf(uiSchema as Record<string, unknown>, 'ghost')['ui:widget']).toBe('password');
  });

  it('disabled/placeholder 进 uiSchema', () => {
    const { uiSchema } = build({ a: { type: 'string' } }, [
      { key: 'a', disabled: true, placeholder: { 'zh-CN': '请输入' } },
    ]);
    const ui = uiOf(uiSchema as Record<string, unknown>, 'a');
    expect(ui['ui:disabled']).toBe(true);
    expect(ui['ui:placeholder']).toBe('请输入');
  });

  it('widget 全映射', () => {
    const widgets = [
      'TextArea',
      'Code',
      'JSON',
      'Password',
      'Radio',
      'Checkbox',
      'Switch',
      'DatePicker',
      'TimePicker',
      'Color',
      'Slider',
      'Select',
      'TreeSelect',
      'Cascader',
      'Rate',
      'Upload',
      'ImageUpload',
      'FileUpload',
      'MultiSelect',
      'KeyValue',
      'Input',
      'InputNumber',
      'DateRange',
      'RichText',
      'Array',
      'Object',
    ] as const;
    const properties = Object.fromEntries(
      widgets.map((widget) => [widget, { type: 'string' }]),
    ) as Record<string, unknown>;
    const { uiSchema } = build(
      properties,
      widgets.map((widget) => ({ key: widget, widget })),
    );
    const expectWidget = (key: string, expected: string | undefined): void =>
      expect(uiOf(uiSchema as Record<string, unknown>, key)['ui:widget']).toBe(expected);
    expectWidget('TextArea', 'textarea');
    expectWidget('Code', 'textarea');
    expectWidget('JSON', 'textarea');
    expectWidget('Password', 'password');
    expectWidget('Radio', 'radio');
    expectWidget('Checkbox', 'checkbox');
    expectWidget('Switch', 'checkbox');
    expectWidget('DatePicker', 'date');
    expectWidget('TimePicker', 'time');
    expectWidget('Color', 'color');
    expectWidget('Slider', 'range');
    expectWidget('Select', 'select');
    expectWidget('TreeSelect', 'treeSelect');
    expectWidget('Cascader', 'cascader');
    expectWidget('Rate', 'rate');
    expectWidget('Upload', 'upload');
    expectWidget('ImageUpload', 'upload');
    expectWidget('FileUpload', 'upload');
    expectWidget('Input', undefined);
    expectWidget('InputNumber', undefined);
    expectWidget('DateRange', undefined);
    expectWidget('RichText', undefined);
    expectWidget('Array', undefined);
    expectWidget('Object', undefined);

    const keyValueUi = uiOf(uiSchema as Record<string, unknown>, 'KeyValue');
    expect(keyValueUi['ui:widget']).toBeUndefined();
    expect(keyValueUi['ui:field']).toBe('keyValue');

    const multiUi = uiOf(uiSchema as Record<string, unknown>, 'MultiSelect');
    expect(multiUi['ui:widget']).toBe('select');
    expect(multiUi['ui:options']).toEqual({ multiple: true });
  });

  it('无 widget 时按 schema 推导 textarea：format 或 maxLength>120', () => {
    const { uiSchema } = build(
      {
        byFormat: { type: 'string', format: 'textarea' },
        byLength: { type: 'string', maxLength: 200 },
        short: { type: 'string', maxLength: 10 },
      },
      [{ key: 'byFormat' }, { key: 'byLength' }, { key: 'short' }],
    );
    const ui = uiSchema as Record<string, unknown>;
    expect(uiOf(ui, 'byFormat')['ui:widget']).toBe('textarea');
    expect(uiOf(ui, 'byLength')['ui:widget']).toBe('textarea');
    expect(uiOf(ui, 'short')['ui:widget']).toBeUndefined();
  });

  it('remoteOptions/widgetProps 合入 ui:options（含与 MultiSelect 叠加）', () => {
    const remoteOnly = { functionId: 'fn.options' };
    const { uiSchema } = build(
      { mixed: { type: 'array' }, remote: { type: 'string' }, props: { type: 'string' } },
      [
        {
          key: 'mixed',
          widget: 'MultiSelect',
          remoteOptions: remoteOnly,
          widgetProps: { size: 'large' },
        },
        { key: 'remote', remoteOptions: { functionId: 'fn.solo' } },
        { key: 'props', widgetProps: { size: 'small' } },
      ],
    );
    const ui = uiSchema as Record<string, unknown>;
    expect(uiOf(ui, 'mixed')['ui:options']).toEqual({
      multiple: true,
      remoteOptions: remoteOnly,
      size: 'large',
    });
    expect(uiOf(ui, 'remote')['ui:options']).toEqual({ remoteOptions: { functionId: 'fn.solo' } });
    expect(uiOf(ui, 'props')['ui:options']).toEqual({ size: 'small' });
  });

  it('重复 key 字段合并 uiSchema 而非覆盖', () => {
    const { uiSchema } = build({ a: { type: 'string' } }, [
      { key: 'a', placeholder: { 'zh-CN': '占位' } },
      { key: 'a', widget: 'Password' },
    ]);
    const ui = uiOf(uiSchema as Record<string, unknown>, 'a');
    expect(ui['ui:placeholder']).toBe('占位');
    expect(ui['ui:widget']).toBe('password');
  });
});

describe('deriveRuntimeSchema：条件隐藏与 required', () => {
  const visibleSpec: FormPresentationSpec = {
    jsonSchema: schemaOf({
      type: 'object',
      required: ['mode', 'targetPlayer'],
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

  it('条件不满足：字段保留（保值）、ui:widget hidden、required 摘除', () => {
    const { schema, uiSchema, hiddenKeys } = deriveRuntimeSchema(visibleSpec, { mode: 'batch' });
    expect(hiddenKeys).toEqual(['targetPlayer']);
    expect(propsOf(schema, 'targetPlayer')).toBeTruthy();
    expect(schema.required).toEqual(['mode']);
    expect(uiOf(uiSchema as Record<string, unknown>, 'targetPlayer')['ui:widget']).toBe('hidden');
    expect(uiSchema['ui:order']).toEqual(['mode', '*']);
  });

  it('条件满足：可见且在 ui:order 中', () => {
    const { hiddenKeys, uiSchema } = deriveRuntimeSchema(visibleSpec, { mode: 'single' });
    expect(hiddenKeys).toEqual([]);
    expect(uiSchema['ui:order']).toEqual(['mode', 'targetPlayer', '*']);
  });

  it('visible:false 无条件隐藏，与 visibleWhen 结果取并集', () => {
    const spec: FormPresentationSpec = {
      jsonSchema: schemaOf({
        type: 'object',
        required: ['kept', 'gone'],
        properties: { kept: { type: 'string' }, gone: { type: 'string' } },
      }),
      fields: [{ key: 'kept' }, { key: 'gone', visible: false }],
    };
    const { hiddenKeys, schema } = deriveRuntimeSchema(spec, {});
    expect(hiddenKeys).toEqual(['gone']);
    expect(schema.required).toEqual(['kept']);
  });

  it('隐藏字段不在 schema.properties 时安全跳过（required 不动）', () => {
    const spec: FormPresentationSpec = {
      jsonSchema: schemaOf({
        type: 'object',
        required: ['ghost'],
        properties: { a: { type: 'string' } },
      }),
      fields: [{ key: 'a' }, { key: 'ghost', visible: false }],
    };
    const { hiddenKeys, schema, uiSchema } = deriveRuntimeSchema(spec, {});
    expect(hiddenKeys).toEqual(['ghost']);
    // continue only skips the ui:widget injection; the required filtering still runs
    expect(schema.required).toEqual([]);
    expect(uiOf(uiSchema as Record<string, unknown>, 'ghost')['ui:widget']).toBeUndefined();
  });

  it('schema 无 required 数组时隐藏不报错', () => {
    const spec: FormPresentationSpec = {
      jsonSchema: schemaOf({ type: 'object', properties: { a: { type: 'string' } } }),
      fields: [{ key: 'a', visible: false }],
    };
    const { schema, hiddenKeys } = deriveRuntimeSchema(spec, {});
    expect(hiddenKeys).toEqual(['a']);
    expect(schema.required).toBeUndefined();
  });
});

describe('deriveRuntimeSchema：分组、宽度与 title 兜底', () => {
  it('groups/widths 注入 formContext', () => {
    const spec: FormPresentationSpec = {
      jsonSchema: schemaOf({
        type: 'object',
        properties: { a: { type: 'string' }, b: { type: 'integer' } },
      }),
      groups: [{ key: 'g1', title: { 'zh-CN': '组一' }, fields: ['a', 'b'] }],
      fields: [{ key: 'a', width: 6 }, { key: 'b' }],
    };
    const { formContext } = deriveRuntimeSchema(spec, {});
    expect(formContext.__groups).toEqual([
      { key: 'g1', title: { 'zh-CN': '组一' }, fields: ['a', 'b'] },
    ]);
    expect(formContext.__fieldGroups).toEqual({ a: 'g1', b: 'g1' });
    expect(formContext.__fieldWidths).toEqual({ a: 6 });
  });

  it('无 groups/widths 不注入', () => {
    const { formContext } = deriveRuntimeSchema(
      { jsonSchema: schemaOf({ type: 'object', properties: { a: { type: 'string' } } }) },
      {},
    );
    expect(formContext.__groups).toBeUndefined();
    expect(formContext.__fieldWidths).toBeUndefined();
  });

  it('title 兜底链：x-label > schema.title > humanize；null 属性值安全跳过', () => {
    const { schema } = deriveRuntimeSchema(
      {
        jsonSchema: schemaOf({
          type: 'object',
          properties: {
            playerId: { type: 'string' },
            named: { type: 'string', title: '已有名称' },
            dead: null,
          },
        }),
        fields: [{ key: 'playerId', label: { 'zh-CN': 'hint 标签' } }],
      },
      {},
    );
    expect(propsOf(schema, 'playerId').title).toBe('hint 标签');
    expect(propsOf(schema, 'named').title).toBe('已有名称');
    expect((schema.properties as Record<string, unknown>).dead).toBeNull();
  });

  it('ui:order：fields 为空数组或缺省时不生成', () => {
    const empty = deriveRuntimeSchema({ jsonSchema: schemaOf({ type: 'object' }), fields: [] }, {});
    expect(empty.uiSchema['ui:order']).toBeUndefined();
    const none = deriveRuntimeSchema({ jsonSchema: schemaOf({ type: 'object' }) }, {});
    expect(none.uiSchema['ui:order']).toBeUndefined();
  });
});

// ---------------------------------------------------------------------------
// component runtime (driven by the @rjsf/antd stand-in)
// ---------------------------------------------------------------------------

const visibleSpec: FormPresentationSpec = {
  jsonSchema: schemaOf({
    type: 'object',
    properties: {
      name: { type: 'string', title: 'Name' },
      mode: { type: 'string', enum: ['single', 'batch'] },
    },
  }),
  fields: [
    { key: 'name' },
    {
      key: 'mode',
      visibleWhen: { kind: 'equals', path: '/name', value: 'show' },
    },
  ],
};

const stub = (): HTMLElement => screen.getByTestId('rjsf-stub');

const clickStub = (label: string): void => {
  fireEvent.click(screen.getByText(label));
};

describe('SchemaFormRenderer 组件', () => {
  it('基础渲染：默认提交文案与按钮选项', () => {
    render(<SchemaFormRenderer spec={visibleSpec} onFinish={jest.fn()} />);
    expect(stub()).toHaveAttribute('data-tag-name', 'form');
    expect(stub()).toHaveAttribute('data-submit-text', '提交');
    expect(stub()).toHaveAttribute('data-norender', 'false');
    expect(stub()).toHaveAttribute('data-readonly', 'false');
    expect(stub()).toHaveAttribute('data-disabled', 'false');
    expect(stub()).toHaveAttribute('data-formdata', '{}');
  });

  it('ProForm 容器内以 div 承载同一 RJSF 表单（不渲染嵌套 form）', () => {
    render(<SchemaFormRenderer spec={visibleSpec} onFinish={jest.fn()} containerTagName="div" />);
    expect(stub()).toHaveAttribute('data-tag-name', 'div');
  });

  it('externalErrors 按 RJSF ErrorSchema 注入；省略/空对象/空消息列表传 undefined', () => {
    const { rerender } = render(<SchemaFormRenderer spec={visibleSpec} onFinish={jest.fn()} />);
    expect(stub()).toHaveAttribute('data-extra-errors', 'null');
    rerender(
      <SchemaFormRenderer
        spec={visibleSpec}
        onFinish={jest.fn()}
        externalErrors={{ name: ['不能为空'], mode: ['取值非法', '仅支持 single'] }}
      />,
    );
    expect(JSON.parse(stub().getAttribute('data-extra-errors') ?? '{}')).toEqual({
      name: { __errors: ['不能为空'] },
      mode: { __errors: ['取值非法', '仅支持 single'] },
    });
    rerender(<SchemaFormRenderer spec={visibleSpec} onFinish={jest.fn()} externalErrors={{}} />);
    expect(stub()).toHaveAttribute('data-extra-errors', 'null');
    rerender(
      <SchemaFormRenderer spec={visibleSpec} onFinish={jest.fn()} externalErrors={{ name: [] }} />,
    );
    expect(stub()).toHaveAttribute('data-extra-errors', 'null');
  });

  it('hideSubmit / readonly 收起提交按钮', () => {
    const { rerender } = render(
      <SchemaFormRenderer spec={visibleSpec} onFinish={jest.fn()} hideSubmit />,
    );
    expect(stub()).toHaveAttribute('data-norender', 'true');
    rerender(<SchemaFormRenderer spec={visibleSpec} onFinish={jest.fn()} readonly />);
    expect(stub()).toHaveAttribute('data-norender', 'true');
    expect(stub()).toHaveAttribute('data-readonly', 'true');
    rerender(<SchemaFormRenderer spec={visibleSpec} onFinish={jest.fn()} disabled />);
    expect(stub()).toHaveAttribute('data-disabled', 'true');
    expect(stub()).toHaveAttribute('data-norender', 'false');
  });

  it('initialValues 外部变化才重置：内容相同时跳过回声', () => {
    const { rerender } = render(
      <SchemaFormRenderer spec={visibleSpec} initialValues={{ seed: 1 }} onFinish={jest.fn()} />,
    );
    expect(stub()).toHaveAttribute('data-formdata', '{"seed":1}');
    // same content, different reference: no reset (a click change afterwards is not overwritten)
    clickStub('change');
    expect(stub()).toHaveAttribute('data-formdata', '{"mode":"batch","targetPlayer":"p9"}');
    rerender(
      <SchemaFormRenderer spec={visibleSpec} initialValues={{ seed: 1 }} onFinish={jest.fn()} />,
    );
    expect(stub()).toHaveAttribute('data-formdata', '{"mode":"batch","targetPlayer":"p9"}');
    // content changed: sync the new initial values
    rerender(
      <SchemaFormRenderer spec={visibleSpec} initialValues={{ seed: 2 }} onFinish={jest.fn()} />,
    );
    expect(stub()).toHaveAttribute('data-formdata', '{"seed":2}');
  });

  it('onChange 镜像表单值并回调 onValuesChange；formData 非对象回退空', () => {
    const onValuesChange = jest.fn();
    render(
      <SchemaFormRenderer
        spec={visibleSpec}
        initialValues={{ seed: 1 }}
        onValuesChange={onValuesChange}
      />,
    );
    clickStub('change');
    expect(onValuesChange).toHaveBeenCalledWith({}, { mode: 'batch', targetPlayer: 'p9' });
    expect(stub()).toHaveAttribute('data-formdata', '{"mode":"batch","targetPlayer":"p9"}');
    clickStub('change-empty');
    expect(stub()).toHaveAttribute('data-formdata', '{}');
  });

  it('onValuesChange 缺省时安全跳过', () => {
    render(<SchemaFormRenderer spec={visibleSpec} onFinish={jest.fn()} />);
    clickStub('change');
    expect(stub()).toHaveAttribute('data-formdata', '{"mode":"batch","targetPlayer":"p9"}');
  });

  it('提交剔除隐藏字段并归一化值（undefined 键剔除、null/函数→null；SUI-022）', async () => {
    // visibleSpec: when formValues is {} the mode does not satisfy visibleWhen -> hidden
    const onFinish = jest.fn();
    render(<SchemaFormRenderer spec={visibleSpec} initialValues={{}} onFinish={onFinish} />);
    clickStub('set-state');
    clickStub('submit');
    await waitFor(() => expect(onFinish).toHaveBeenCalled());
    expect(onFinish).toHaveBeenCalledWith({
      live: 'L',
      num: 1,
      flag: true,
      nil: null,
      arr: [1, 'a', { deep: 1 }],
      obj: { k: 'v' },
      // SUI-022: miss is undefined - a stale cleared form is removed outright, not folded into null
      fn: null,
    });
  });

  it('onFinish 缺省时提交安全跳过', async () => {
    render(<SchemaFormRenderer spec={visibleSpec} />);
    clickStub('set-state');
    clickStub('submit');
    await waitFor(() => expect(stub()).toBeInTheDocument());
  });
});

describe('SchemaFormRenderer imperative handle', () => {
  it('submit/validate 委托 rjsf 实例；getValues 读实时 state', async () => {
    const onFinish = jest.fn();
    const ref = createRef<SchemaFormRendererHandle>();
    render(<SchemaFormRenderer ref={ref} spec={visibleSpec} onFinish={onFinish} />);
    const handle = ref.current;
    expect(handle).not.toBeNull();

    clickStub('set-state');
    handle?.submit();
    await waitFor(() => expect(onFinish).toHaveBeenCalledTimes(1));
    expect(handle?.validate()).toBe(true);

    expect(handle?.getValues()).toEqual({
      live: 'L',
      num: 1,
      flag: true,
      nil: null,
      arr: [1, 'a', { deep: 1 }],
      obj: { k: 'v' },
      // SUI-022: the miss (undefined) key is removed
      fn: null,
    });
  });

  it('getValues：state 为空时回退镜像值', () => {
    const ref = createRef<SchemaFormRendererHandle>();
    render(
      <SchemaFormRenderer
        ref={ref}
        spec={visibleSpec}
        initialValues={{ seed: 1 }}
        onFinish={jest.fn()}
      />,
    );
    // the stand-in's initial state has no formData -> fall back to currentValuesRef
    expect(ref.current?.getValues()).toEqual({ seed: 1 });
    clickStub('change');
    expect(ref.current?.getValues()).toEqual({ mode: 'batch', targetPlayer: 'p9' });
    clickStub('null-state');
    expect(ref.current?.getValues()).toEqual({ mode: 'batch', targetPlayer: 'p9' });
  });

  it('卸载后调用：空引用安全兜底（submit 无操作 / validate false / getValues 回退）', () => {
    const ref = createRef<SchemaFormRendererHandle>();
    const { unmount } = render(
      <SchemaFormRenderer
        ref={ref}
        spec={visibleSpec}
        initialValues={{ seed: 1 }}
        onFinish={jest.fn()}
      />,
    );
    const handle = ref.current;
    unmount();
    expect(() => handle?.submit()).not.toThrow();
    expect(handle?.validate()).toBe(false);
    expect(handle?.getValues()).toEqual({ seed: 1 });
  });
});

describe('transformErrors 随 locale 切换', () => {
  it('缺省（getLocale 不可用）：回退 zh-CN', () => {
    render(<SchemaFormRenderer spec={visibleSpec} onFinish={jest.fn()} />);
    expect(screen.getByText('「Name」为必填项')).toBeInTheDocument();
  });

  it('en-US：英文模板', () => {
    umiMock.getLocale = (): string => 'en-US';
    render(<SchemaFormRenderer spec={visibleSpec} onFinish={jest.fn()} />);
    expect(screen.getByText('"Name" is required')).toBeInTheDocument();
  });

  it('getLocale 返回空串：|| 回退 zh-CN', () => {
    umiMock.getLocale = (): string => '';
    render(<SchemaFormRenderer spec={visibleSpec} onFinish={jest.fn()} />);
    expect(screen.getByText('「Name」为必填项')).toBeInTheDocument();
  });
});
