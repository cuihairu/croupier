/**
 * F4: the Upload family (shared by Upload/ImageUpload/FileUpload) and the KeyValue custom RJSF extension.
 *
 * Value semantics: the Upload family's value is a URL string (schema.type=string, single) or an array of URL strings
 * (schema.type=array); once an upload finishes (status=done) it takes file.url ?? response?.url;
 * entries without an action or with a failure (error status) never enter the value.
 * KeyValue's value is an object -- the object type goes through rjsf's ObjectField (ui:widget ignored),
 * so it registers as a custom field (ui:field: 'keyValue'); see applyFieldPresentation.
 */

import { useEffect, useRef, useState } from 'react';
import { Button, Input, Space, Upload as AntdUpload } from 'antd';
import { FormattedMessage, useIntl } from '@umijs/max';
import type { UploadFile } from 'antd';
import type { FieldProps, GenericObjectType, UiSchema, WidgetProps } from '@rjsf/utils';
import { getUiOptions } from '@rjsf/utils';
import { primarySchemaType } from '@/utils/schemaDialect';

type WidgetPropsAlias = WidgetProps;

type JSONValue = string | number | boolean | null | JSONValue[] | { [key: string]: JSONValue };

function isObject(value: unknown): value is Record<string, JSONValue> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function toValueArray(value: unknown): string[] {
  if (Array.isArray(value)) return value.map(String).filter(Boolean);
  if (typeof value === 'string' && value) return [value];
  return [];
}

function urlToName(url: string): string {
  const path = url.split(/[?#]/)[0];
  const last = path.slice(path.lastIndexOf('/') + 1);
  return decodeURIComponent(last) || url;
}

/** antd Upload fileList -> the component value; collects only files that are done and yield a URL. */
export function uploadValueFromFileList(
  fileList: UploadFile[],
  multiple: boolean,
): string | string[] | undefined {
  const urls: string[] = [];
  for (const item of fileList) {
    if (item.status !== 'done') continue;
    const response = item.response as { url?: unknown } | string | undefined;
    const url =
      (typeof item.url === 'string' && item.url) ||
      (response && typeof response === 'object' && typeof response.url === 'string'
        ? response.url
        : undefined) ||
      (typeof response === 'string' ? response : undefined);
    if (url) urls.push(url);
  }
  if (!multiple) return urls[0] ?? '';
  return urls;
}

function valueToFileList(value: unknown, _multiple: boolean): UploadFile[] {
  return toValueArray(value).map((url, index) => ({
    uid: `${index}-${url}`,
    name: urlToName(url),
    url,
    status: 'done' as const,
  }));
}

/** Upload: the value is a URL (string or string[]); the upload endpoint etc. are configured via widgetProps.action. */
export function UploadWidget({
  disabled,
  id,
  onChange,
  options,
  placeholder,
  readonly,
  value,
  schema,
}: WidgetPropsAlias) {
  const intl = useIntl();
  const props = (options ?? {}) as GenericObjectType;
  // SUI-009: for array types (nullable/unions), multi-value is decided by the primary type.
  const multiple = props.multiple === true || primarySchemaType(schema) === 'array';
  const action = typeof props.action === 'string' ? props.action : undefined;
  const listType = typeof props.listType === 'string' ? props.listType : 'text';
  const maxCount = typeof props.maxCount === 'number' ? props.maxCount : undefined;
  const accept = typeof props.accept === 'string' ? props.accept : undefined;

  const handleChange = (info: { fileList: UploadFile[] }) => {
    const next = uploadValueFromFileList(info.fileList, multiple);
    if (next !== undefined) onChange(next);
  };

  return (
    <AntdUpload
      id={id}
      action={action}
      accept={accept}
      maxCount={maxCount}
      multiple={multiple}
      listType={listType === 'picture' || listType === 'picture-card' ? listType : 'text'}
      fileList={valueToFileList(value, multiple)}
      disabled={disabled || readonly}
      onChange={handleChange}
      data-testid={id}
    >
      <Button disabled={disabled || readonly} type="default">
        {placeholder ||
          intl.formatMessage({
            id: 'component.schemaFormRenderer.uploadButtonFallback',
            defaultMessage: '上传',
          })}
      </Button>
    </AntdUpload>
  );
}

interface KeyValueRow {
  key: string;
  value: string;
}

function rowsFromValue(value: unknown): KeyValueRow[] {
  if (!isObject(value)) return [];
  return Object.entries(value).map(([key, v]) => ({
    key,
    value: typeof v === 'string' ? v : JSON.stringify(v),
  }));
}

/** KeyValue: the key-value editor field; the value is an object (input as strings; the game side parses as needed). */
export function KeyValueField({
  disabled,
  fieldPathId,
  idSchema,
  onChange,
  readonly,
  schema,
  uiSchema,
  formData,
}: FieldProps) {
  const intl = useIntl();
  const id = idSchema?.$id ?? 'keyValue';
  const uiOptions = getUiOptions(uiSchema as UiSchema) as GenericObjectType;
  const placeholder = typeof uiOptions.placeholder === 'string' ? uiOptions.placeholder : '';
  const value = formData;
  const [rows, setRows] = useState<KeyValueRow[]>(() => rowsFromValue(value));
  const committedRef = useRef(JSON.stringify(isObject(value) ? value : {}));

  useEffect(() => {
    const external = JSON.stringify(isObject(value) ? value : {});
    if (external !== committedRef.current) {
      committedRef.current = external;
      setRows(rowsFromValue(value));
    }
  }, [value]);

  const commit = (nextRows: KeyValueRow[]) => {
    const obj: Record<string, JSONValue> = {};
    for (const row of nextRows) {
      const key = row.key.trim();
      if (key) obj[key] = row.value;
    }
    committedRef.current = JSON.stringify(obj);
    setRows(nextRows);
    onChange(obj, fieldPathId?.path ?? []);
  };

  const updateRow = (index: number, patch: Partial<KeyValueRow>) => {
    commit(rows.map((row, i) => (i === index ? { ...row, ...patch } : row)));
  };

  void schema;

  return (
    <Space orientation="vertical" style={{ width: '100%' }} data-testid={id}>
      {rows.map((row, index) => (
        <Space.Compact key={index} style={{ width: '100%' }} data-testid={`${id}-row-${index}`}>
          <Input
            style={{ width: '40%' }}
            placeholder={intl.formatMessage({
              id: 'component.schemaFormRenderer.keyValue.keyPlaceholder',
              defaultMessage: '键',
            })}
            value={row.key}
            disabled={disabled || readonly}
            onChange={(e) => updateRow(index, { key: e.target.value })}
          />
          <Input
            style={{ width: '60%' }}
            placeholder={
              placeholder ||
              intl.formatMessage({
                id: 'component.schemaFormRenderer.keyValue.valuePlaceholder',
                defaultMessage: '值',
              })
            }
            value={row.value}
            disabled={disabled || readonly}
            onChange={(e) => updateRow(index, { value: e.target.value })}
          />
          <Button
            disabled={disabled || readonly}
            onClick={() => commit(rows.filter((_, i) => i !== index))}
          >
            <FormattedMessage
              id="component.schemaFormRenderer.keyValue.deleteRow"
              defaultMessage="删除"
            />
          </Button>
        </Space.Compact>
      ))}
      <Button
        disabled={disabled || readonly}
        onClick={() => commit([...rows, { key: '', value: '' }])}
        data-testid={`${id}-add`}
      >
        <FormattedMessage id="component.schemaFormRenderer.keyValue.addRow" defaultMessage="添加" />
      </Button>
    </Space>
  );
}

/** The Upload widget registration set (ui:widget: 'upload'). */
export const uploadWidgets = {
  upload: UploadWidget,
} as const;

/** The KeyValue custom field registration set (ui:field: 'keyValue'). */
export const uploadFields = {
  keyValue: KeyValueField,
} as const;
