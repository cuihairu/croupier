import {
  Button,
  Card,
  Col,
  Form,
  Input,
  InputNumber,
  Row,
  Select,
  Space,
  Tag,
  Typography,
} from 'antd';
import { DeleteOutlined, EyeOutlined } from '@ant-design/icons';
import { FormattedMessage, useIntl } from '@umijs/max';
import { useState } from 'react';
import type {
  FormPresentationSpec,
  FormVariantFieldSpec,
  FormVariantSpec,
  FormWidget,
} from '@/types/dashboard';
import { resolveVariantPresentation } from '@/utils/formVariants';
import LocalizedTextEditor from '@/components/LocalizedTextEditor';
import SchemaFormRenderer from '@/components/SchemaFormRenderer';
import { formWidgetChoices } from './FormPresentationEditor';

const { Text } = Typography;

export interface FormVariantsEditorProps {
  value: FormPresentationSpec;
  onChange: (value: FormPresentationSpec) => void;
  readonly?: boolean;
}

/** SUI-034: named display style management. Add/rename/delete/set-default + per-style previews.
 *  Styles cover only pure display attributes (layout, column widths, widgets, copy); bindings and the selector are
 *  not configured in the style -- "take playerId from the selected row" is a binding op and goes through bindings.selectors. */
export default function FormVariantsEditor({
  value,
  onChange,
  readonly = false,
}: FormVariantsEditorProps) {
  const intl = useIntl();
  const [previewKey, setPreviewKey] = useState<string>('');
  const variants = value.variants || [];
  const baseFields = value.fields || [];
  const widgetOptions = formWidgetChoices(intl);

  const setVariants = (next: FormVariantSpec[]) => onChange({ ...value, variants: next });
  const updateVariant = (index: number, updates: Partial<FormVariantSpec>) =>
    setVariants(variants.map((item, i) => (i === index ? { ...item, ...updates } : item)));

  /** A new style key is unique within the current form (SUI-033 form_variant_key_conflict precondition). */
  const nextVariantKey = (): string => {
    const used = new Set(variants.map((item) => item.key));
    let index = variants.length + 1;
    let candidate = `variant-${index}`;
    while (used.has(candidate)) {
      index += 1;
      candidate = `variant-${index}`;
    }
    return candidate;
  };

  const addVariant = () => setVariants([...variants, { key: nextVariantKey(), fields: [] }]);

  const removeVariant = (index: number) => {
    const removed = variants[index];
    const next = variants.filter((_, i) => i !== index);
    const nextDefault = value.defaultVariant === removed?.key ? '' : value.defaultVariant;
    onChange({ ...value, variants: next, defaultVariant: nextDefault || undefined });
  };

  /** Renaming syncs defaultVariant -- the default entry always resolves to a declared key (SUI-033). */
  const renameVariant = (index: number, key: string) => {
    const previous = variants[index]?.key;
    const wasDefault = previous !== undefined && value.defaultVariant === previous;
    onChange({
      ...value,
      variants: variants.map((item, i) => (i === index ? { ...item, key } : item)),
      defaultVariant: wasDefault ? key || undefined : value.defaultVariant,
    });
  };

  const toggleDefault = (index: number) => {
    const key = variants[index]?.key ?? '';
    const next = value.defaultVariant === key ? '' : key;
    onChange({ ...value, defaultVariant: next || undefined });
  };

  /** Per-field display overrides: width/widget. Clearing = inherit the base (explicitly delete the key, no
   *  undefined-valued property left -- a merge spread would overwrite the base value with undefined); an entry
   *  that loses every override property is removed entirely (a key-only empty entry is protocol-legal but pointless).
   *  Variants imported from the API may carry other display overrides such as label; keep them, do not drop. */
  const updateVariantField = (
    variantIndex: number,
    fieldKey: string,
    updates: Partial<FormVariantFieldSpec>,
  ) => {
    const variant = variants[variantIndex];
    if (!variant) return;
    const fields = [...(variant.fields || [])];
    const at = fields.findIndex((item) => item.key === fieldKey);
    const patch = (target: FormVariantFieldSpec): FormVariantFieldSpec => {
      const next: Record<string, unknown> = { ...target };
      for (const [prop, val] of Object.entries(updates)) {
        if (val === undefined) delete next[prop];
        else next[prop] = val;
      }
      return next as unknown as FormVariantFieldSpec;
    };
    if (at < 0) {
      fields.push(patch({ key: fieldKey }));
    } else {
      fields[at] = patch(fields[at]);
    }
    updateVariant(variantIndex, {
      fields: fields.filter((item) => Object.keys(item).some((prop) => prop !== 'key')),
    });
  };

  const clearVariantFieldOverride = (variantIndex: number, fieldKey: string) => {
    const variant = variants[variantIndex];
    if (!variant) return;
    updateVariant(variantIndex, {
      fields: (variant.fields || []).filter((item) => item.key !== fieldKey),
    });
  };

  const variantField = (
    variant: FormVariantSpec,
    fieldKey: string,
  ): FormVariantFieldSpec | undefined =>
    (variant.fields || []).find((item) => item.key === fieldKey);

  return (
    <Card
      size="small"
      title={
        <FormattedMessage
          id="component.pageEditor.formPresentation.variants.title"
          defaultMessage="命名展示风格"
        />
      }
      extra={
        !readonly && (
          <Button size="small" type="link" data-testid="variant-add" onClick={addVariant}>
            <FormattedMessage
              id="component.pageEditor.formPresentation.variants.add"
              defaultMessage="新增风格"
            />
          </Button>
        )
      }
    >
      <Space orientation="vertical" size={8} style={{ width: '100%' }}>
        <Text type="secondary">
          <FormattedMessage
            id="component.pageEditor.formPresentation.variants.hint"
            defaultMessage="风格只调整展示（布局、列宽、控件、文案）；取数与提交结构由绑定决定（如从选中行取 playerId 在绑定 selector 里配置），任何风格都不改变调用。"
          />
        </Text>
        {variants.length === 0 ? (
          <Text type="secondary">
            <FormattedMessage
              id="component.pageEditor.formPresentation.variants.empty"
              defaultMessage="未配置风格；表单按基础呈现渲染"
            />
          </Text>
        ) : (
          variants.map((variant, index) => {
            const isDefault = value.defaultVariant === variant.key;
            const merged = resolveVariantPresentation(value, variant.key);
            return (
              <Card
                size="small"
                key={variant.key || index}
                style={{ marginBottom: 8 }}
                title={
                  <Space size={8} wrap>
                    <Text code data-testid={`variant-key-${index}`}>
                      {variant.key}
                    </Text>
                    {isDefault && (
                      <Tag color="blue" data-testid={`variant-default-tag-${index}`}>
                        <FormattedMessage
                          id="component.pageEditor.formPresentation.variants.defaultTag"
                          defaultMessage="默认"
                        />
                      </Tag>
                    )}
                  </Space>
                }
                extra={
                  <Space size={4}>
                    {!readonly && (
                      <>
                        <Button
                          size="small"
                          type="link"
                          data-testid={`variant-set-default-${index}`}
                          onClick={() => toggleDefault(index)}
                        >
                          {isDefault ? (
                            <FormattedMessage
                              id="component.pageEditor.formPresentation.variants.unsetDefault"
                              defaultMessage="取消默认"
                            />
                          ) : (
                            <FormattedMessage
                              id="component.pageEditor.formPresentation.variants.setDefault"
                              defaultMessage="设为默认"
                            />
                          )}
                        </Button>
                        <Button
                          size="small"
                          type="text"
                          danger
                          icon={<DeleteOutlined />}
                          data-testid={`variant-delete-${index}`}
                          onClick={() => removeVariant(index)}
                        />
                      </>
                    )}
                    <Button
                      size="small"
                      type="text"
                      icon={<EyeOutlined />}
                      data-testid={`variant-preview-${index}`}
                      onClick={() => setPreviewKey(previewKey === variant.key ? '' : variant.key)}
                    />
                  </Space>
                }
              >
                <Form layout="vertical" disabled={readonly} style={{ marginBottom: 0 }}>
                  <Row gutter={12}>
                    <Col span={12}>
                      <Form.Item
                        label={intl.formatMessage({
                          id: 'component.pageEditor.formPresentation.variants.key',
                          defaultMessage: '风格标识',
                        })}
                        style={{ marginBottom: 0 }}
                      >
                        <Input
                          size="small"
                          value={variant.key}
                          data-testid={`variant-key-input-${index}`}
                          onChange={(event) => renameVariant(index, event.target.value)}
                        />
                      </Form.Item>
                    </Col>
                    <Col span={12}>
                      <Form.Item
                        label={intl.formatMessage({
                          id: 'component.pageEditor.formPresentation.variants.titleLabel',
                          defaultMessage: '风格名称（多语言）',
                        })}
                        style={{ marginBottom: 0 }}
                      >
                        <LocalizedTextEditor
                          value={variant.title}
                          size="small"
                          placeholder={intl.formatMessage({
                            id: 'component.pageEditor.formPresentation.variants.titlePlaceholder',
                            defaultMessage: '风格名称',
                          })}
                          onChange={(title) => updateVariant(index, { title })}
                        />
                      </Form.Item>
                    </Col>
                  </Row>
                  <Form.Item
                    label={intl.formatMessage({
                      id: 'component.pageEditor.formPresentation.variants.layout',
                      defaultMessage: '布局（未选继承基础）',
                    })}
                    style={{ marginBottom: 0 }}
                  >
                    <Select
                      size="small"
                      allowClear
                      data-testid={`variant-layout-${index}`}
                      value={variant.layout}
                      style={{ maxWidth: 200 }}
                      placeholder={intl.formatMessage({
                        id: 'component.pageEditor.formPresentation.variants.layoutPlaceholder',
                        defaultMessage: '继承基础',
                      })}
                      options={[
                        {
                          value: 'vertical',
                          label: intl.formatMessage({
                            id: 'component.pageEditor.formPresentation.layoutOption.vertical',
                            defaultMessage: '纵向',
                          }),
                        },
                        {
                          value: 'horizontal',
                          label: intl.formatMessage({
                            id: 'component.pageEditor.formPresentation.layoutOption.horizontal',
                            defaultMessage: '横向',
                          }),
                        },
                        {
                          value: 'inline',
                          label: intl.formatMessage({
                            id: 'component.pageEditor.formPresentation.layoutOption.inline',
                            defaultMessage: '行内',
                          }),
                        },
                        {
                          value: 'grid',
                          label: intl.formatMessage({
                            id: 'component.pageEditor.formPresentation.layoutOption.grid',
                            defaultMessage: '网格',
                          }),
                        },
                      ]}
                      onChange={(layout) => updateVariant(index, { layout: layout || undefined })}
                    />
                  </Form.Item>
                  {baseFields.length > 0 && (
                    <Form.Item
                      label={intl.formatMessage({
                        id: 'component.pageEditor.formPresentation.variants.fields',
                        defaultMessage: '字段展示覆盖（列宽 1-12；清空 = 继承基础）',
                      })}
                      style={{ marginBottom: 0 }}
                    >
                      <Space orientation="vertical" size={4} style={{ width: '100%' }}>
                        {baseFields.map((field) => {
                          const override = variantField(variant, field.key);
                          return (
                            <Space key={field.key} size={8} wrap>
                              <Text code style={{ minWidth: 80 }}>
                                {field.key}
                              </Text>
                              <InputNumber
                                size="small"
                                min={1}
                                max={12}
                                data-testid={`variant-field-width-${index}-${field.key}`}
                                placeholder={intl.formatMessage({
                                  id: 'component.pageEditor.formPresentation.variants.widthPlaceholder',
                                  defaultMessage: '列宽',
                                })}
                                value={override?.width}
                                style={{ width: 90 }}
                                onChange={(width) =>
                                  updateVariantField(index, field.key, {
                                    width: typeof width === 'number' ? width : undefined,
                                  })
                                }
                              />
                              <Select
                                size="small"
                                allowClear
                                data-testid={`variant-field-widget-${index}-${field.key}`}
                                placeholder={intl.formatMessage({
                                  id: 'component.pageEditor.formPresentation.variants.widgetPlaceholder',
                                  defaultMessage: '控件',
                                })}
                                value={override?.widget}
                                style={{ width: 110 }}
                                options={widgetOptions}
                                onChange={(widget) =>
                                  updateVariantField(index, field.key, {
                                    widget: (widget as FormWidget | undefined) || undefined,
                                  })
                                }
                              />
                              {override && (
                                <Button
                                  size="small"
                                  type="link"
                                  data-testid={`variant-field-clear-${index}-${field.key}`}
                                  onClick={() => clearVariantFieldOverride(index, field.key)}
                                >
                                  <FormattedMessage
                                    id="component.pageEditor.formPresentation.variants.clearOverride"
                                    defaultMessage="还原"
                                  />
                                </Button>
                              )}
                            </Space>
                          );
                        })}
                      </Space>
                    </Form.Item>
                  )}
                </Form>
                {previewKey === variant.key && (
                  <div data-testid={`variant-preview-pane-${index}`} style={{ marginTop: 12 }}>
                    {/* The preview explicitly selects this style: strip variants/defaultVariant so the
                        renderer's parse chain (SUI-035) does not re-parse over the already-merged rendering. */}
                    <SchemaFormRenderer
                      spec={{ ...merged, variants: undefined, defaultVariant: undefined }}
                      disabled
                      hideSubmit
                    />
                  </div>
                )}
              </Card>
            );
          })
        )}
      </Space>
    </Card>
  );
}
