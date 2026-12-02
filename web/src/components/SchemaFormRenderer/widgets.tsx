/**
 * F3: custom RJSF widgets for the Select family (TreeSelect/Cascader/Rate).
 *
 * Data convention: tree/cascader options are passed through FormFieldSpec.widgetProps (x-widget-props) —
 * TreeSelect reads options.treeData and Cascader reads options.cascaderOptions,
 * avoiding a name collision between antd `options` and the rjsf options prop. Value semantics:
 * TreeSelect is string for single select / string[] for multiple (multiple or schema.type=array);
 * Cascader takes the last-level string as its value; Rate is a number.
 *
 * SUI-022: date / date-time / time widget overrides (DateWidget/DateTimeWidget/
 * TimeWidget) — the antd theme's built-in DateWidget serializes date-time into a UTC `Z`
 * string (dropping the explicit local offset) and passes null through on clear (which lingers in formData and
 * collides with AJV type:string); core's TimeWidget (the antd theme has no time widget) concatenates `${value}:00`,
 * which produces an invalid string for Dayjs. The override implementations are the three exports below plus @/utils/datetime.
 */

import { useState } from 'react';
import {
  Cascader,
  DatePicker,
  Rate,
  Select as AntdSelect,
  TimePicker,
  TreeSelect as AntdTreeSelect,
} from 'antd';
import { Widgets as AntdWidgets } from '@rjsf/antd';
import type { Dayjs } from 'dayjs';
import type { GenericObjectType, RJSFSchema, WidgetProps } from '@rjsf/utils';
import { ariaDescribedByIds } from '@rjsf/utils';
import { useRemoteOptions } from './useRemoteOptions';
import type { RemoteOptionsSpec } from '@/types/dashboard';
import { primarySchemaType } from '@/utils/schemaDialect';
import {
  parseDateTimeSeed,
  parseTimeSeed,
  serializeDateValue,
  serializeDateTimeValue,
  serializeTimeValue,
} from '@/utils/datetime';

type WidgetPropsAlias = WidgetProps;

type AntdTreeNode = NonNullable<React.ComponentProps<typeof AntdTreeSelect>['treeData']>[number];
type AntdCascaderOption = NonNullable<React.ComponentProps<typeof Cascader>['options']>[number];

function toValueArray(value: unknown): string[] {
  if (Array.isArray(value)) return value.map(String);
  if (typeof value === 'string' && value) return [value];
  return [];
}

function isMultiple(props: GenericObjectType, schema: RJSFSchema): boolean {
  if (typeof props.multiple === 'boolean') return props.multiple;
  // SUI-009: for type arrays (nullable/union), decide by the primary type; `["array","null"]` is still multi-value.
  return primarySchemaType(schema) === 'array';
}

function normalizeNode(raw: unknown, labelKey: string, valueKey: string) {
  const node = (raw ?? {}) as Record<string, unknown>;
  return {
    labelValue: String(node.label ?? node.title ?? node[valueKey] ?? ''),
    valueValue: String(node[valueKey] ?? ''),
    disabled: node.disabled === true,
    children: Array.isArray(node.children) ? node.children : undefined,
  };
}

function antdTreeData(raw: unknown, labelKey = 'label', valueKey = 'value'): AntdTreeNode[] {
  if (!Array.isArray(raw)) return [];
  return raw.map((item) => {
    const { labelValue, valueValue, disabled, children } = normalizeNode(item, labelKey, valueKey);
    const next: AntdTreeNode = { title: labelValue, value: valueValue };
    if (disabled) (next as AntdTreeNode & { disabled: boolean }).disabled = true;
    if (children?.length) next.children = antdTreeData(children, labelKey, valueKey);
    return next;
  });
}

function antdCascaderOptions(
  raw: unknown,
  labelKey = 'label',
  valueKey = 'value',
): AntdCascaderOption[] {
  if (!Array.isArray(raw)) return [];
  return raw.map((item) => {
    const { labelValue, valueValue, disabled, children } = normalizeNode(item, labelKey, valueKey);
    const next: AntdCascaderOption = { label: labelValue, value: valueValue };
    if (disabled) (next as AntdCascaderOption & { disabled: boolean }).disabled = true;
    if (children?.length) next.children = antdCascaderOptions(children, labelKey, valueKey);
    return next;
  });
}

/** TreeSelect: tree-shaped dropdown; single select is string / multiple is string[]. Supports remote option sources (F9). */
export function TreeSelectWidget(widgetProps: WidgetProps) {
  const remote = ((widgetProps.options ?? {}) as GenericObjectType).remoteOptions as
    RemoteOptionsSpec | undefined;
  if (remote?.functionId) return <RemoteTreeSelectBody {...widgetProps} remote={remote} />;
  return <TreeSelectBody {...widgetProps} />;
}

function TreeSelectBody({
  disabled,
  id,
  onBlur,
  onChange,
  onFocus,
  options,
  placeholder,
  readonly,
  value,
  schema,
}: WidgetPropsAlias) {
  const props = (options ?? {}) as GenericObjectType;
  const multiple = isMultiple(props, schema);
  const handleChange = (next: unknown) => {
    onChange(multiple ? toValueArray(next) : typeof next === 'string' ? next : '');
  };
  return (
    <AntdTreeSelect
      id={id}
      style={{ width: '100%' }}
      treeData={antdTreeData(props.treeData)}
      multiple={multiple}
      disabled={disabled || readonly}
      placeholder={placeholder}
      value={multiple ? toValueArray(value) : typeof value === 'string' ? value : undefined}
      showSearch
      treeNodeFilterProp="title"
      allowClear
      onChange={handleChange}
      onBlur={() => onBlur(id, value)}
      onFocus={() => onFocus(id, value)}
      data-testid={id}
    />
  );
}

function RemoteTreeSelectBody({
  disabled,
  id,
  onBlur,
  onChange,
  onFocus,
  options,
  placeholder,
  readonly,
  value,
  schema,
  remote,
}: WidgetPropsAlias & { remote: RemoteOptionsSpec }) {
  const [search, setSearch] = useState('');
  const { options: remoteOptions, loading } = useRemoteOptions(remote, search);
  const props = (options ?? {}) as GenericObjectType;
  const multiple = isMultiple(props, schema);
  // Remote options degrade to a flat tree (label/value has no hierarchy semantics)
  const treeData = remoteOptions.map((option) => ({ title: option.label, value: option.value }));
  return (
    <AntdTreeSelect
      id={id}
      style={{ width: '100%' }}
      treeData={treeData}
      multiple={multiple}
      loading={loading}
      disabled={disabled || readonly}
      placeholder={placeholder}
      value={multiple ? toValueArray(value) : typeof value === 'string' ? value : undefined}
      showSearch
      treeNodeFilterProp="title"
      filterTreeNode={remote.searchParam ? false : true}
      onSearch={remote.searchParam ? (text) => setSearch(text ?? '') : undefined}
      allowClear
      onChange={(next) => {
        onChange(multiple ? toValueArray(next) : typeof next === 'string' ? next : '');
      }}
      onBlur={() => onBlur(id, value)}
      onFocus={() => onFocus(id, value)}
      data-testid={id}
    />
  );
}

/** Cascader: cascading selection; the value is the last-level string. */
export function CascaderWidget({
  disabled,
  id,
  onBlur,
  onChange,
  onFocus,
  options,
  placeholder,
  readonly,
  value,
}: WidgetPropsAlias) {
  const props = (options ?? {}) as GenericObjectType;
  const path = toValueArray(value);
  return (
    <Cascader
      id={id}
      style={{ width: '100%' }}
      options={antdCascaderOptions(props.cascaderOptions)}
      disabled={disabled || readonly}
      placeholder={placeholder}
      value={path.length ? path : undefined}
      changeOnSelect={props.changeOnSelect === true}
      onChange={(next) => onChange(next?.length ? next[next.length - 1] : '')}
      onBlur={() => onBlur(id, value)}
      onFocus={() => onFocus(id, value)}
      data-testid={id}
    />
  );
}

/** Rate: star rating with a number value. */
export function RateWidget({
  disabled,
  id,
  onBlur,
  onChange,
  onFocus,
  options,
  readonly,
  value,
}: WidgetPropsAlias) {
  const props = (options ?? {}) as GenericObjectType;
  return (
    <Rate
      id={id}
      count={typeof props.count === 'number' ? props.count : 5}
      allowHalf={props.allowHalf === true}
      disabled={disabled || readonly}
      value={typeof value === 'number' ? value : 0}
      onChange={(next) => {
        onChange(next);
        onBlur(id, next);
      }}
      onFocus={() => onFocus(id, value)}
      data-testid={id}
    />
  );
}

// ---------------------------------------------------------------------------
// SUI-022: date / date-time / time widget overrides
//
// The registry keys match rjsf getWidget's widgetMap (DateWidget /
// DateTimeWidget / TimeWidget); a single registration covers both paths at once: the
// schema.format default path (format: date / date-time / time → the same-named registry key) and
// the x-widget path (widgetToRjsf: DatePicker→'date', TimePicker→'time').
//
// Data convention: date submits `YYYY-MM-DD` (a local calendar day, no time, no offset);
// date-time submits RFC3339 with an explicit local offset (`YYYY-MM-DDTHH:mm:ssZ` token,
// e.g. `2026-01-31T08:00:00+08:00` — no longer shifted to UTC `Z` as the built-in implementation does);
// time submits `HH:mm:ss` (no longer concatenating `:00` like core's TimeWidget).
// Clearing always produces undefined (rjsf v6 only accepts undefined for key removal; null lingers).
// Display seeds are normalized via @/utils/datetime: naive strings follow the local wall clock, offset strings follow the instant.
// ---------------------------------------------------------------------------

/** Shared body for the date/datetime pickers: showTime decides the serialization contract (SUI-022). */
type DayPickerWidgetProps = WidgetProps & { showTime?: boolean };

function DayPickerBody({
  disabled,
  id,
  onBlur,
  onChange,
  onFocus,
  placeholder,
  readonly,
  registry,
  value,
  showTime = false,
}: DayPickerWidgetProps) {
  const { readonlyAsDisabled = true } = registry.formContext ?? {};
  const handleChange = (next: Dayjs | null) =>
    onChange(
      next ? (showTime ? serializeDateTimeValue(next) : serializeDateValue(next)) : undefined,
    );
  return (
    <DatePicker
      disabled={disabled || (readonlyAsDisabled && readonly)}
      getPopupContainer={(node) => node.parentNode as HTMLElement}
      id={id}
      name={id}
      onBlur={!readonly ? () => onBlur(id, value) : undefined}
      onChange={!readonly ? handleChange : undefined}
      onFocus={!readonly ? () => onFocus(id, value) : undefined}
      placeholder={placeholder}
      showTime={showTime}
      style={{ width: '100%' }}
      value={parseDateTimeSeed(value)}
      aria-describedby={ariaDescribedByIds(id)}
    />
  );
}

/** DateWidget override: format:date / x-widget DatePicker → local `YYYY-MM-DD`; clearing → undefined (key removal). */
export function DateWidget(props: WidgetProps) {
  return <DayPickerBody {...props} />;
}

/** DateTimeWidget override: format:date-time → RFC3339 with an explicit local offset; clearing → undefined. */
export function DateTimeWidget(props: WidgetProps) {
  return <DayPickerBody {...props} showTime />;
}

/** TimeWidget override: the antd theme has no time widget (falling back to core's `${value}:00`
 *  concatenation, which produces an invalid string for Dayjs) — the antd TimePicker implementation:
 *  `HH:mm:ss`, clearing → undefined. */
export function TimeWidget({
  disabled,
  id,
  onBlur,
  onChange,
  onFocus,
  placeholder,
  readonly,
  value,
}: WidgetProps) {
  const handleChange = (next: Dayjs | null) => {
    onChange(next ? serializeTimeValue(next) : undefined);
  };
  return (
    <TimePicker
      id={id}
      style={{ width: '100%' }}
      disabled={disabled || readonly}
      placeholder={placeholder}
      allowClear
      value={parseTimeSeed(value)}
      onChange={!readonly ? handleChange : undefined}
      onBlur={() => onBlur(id, value)}
      onFocus={() => onFocus(id, value)}
    />
  );
}

/** The set of custom widgets registered by SchemaFormRenderer. */
export const customWidgets = {
  treeSelect: TreeSelectWidget,
  cascader: CascaderWidget,
  rate: RateWidget,
  // Override the theme's built-in select: use remote mode when remoteOptions exist, otherwise delegate to the built-in implementation
  select: RemoteSelectWidget,
  // SUI-022: date/date-time/time overrides (registry keys match the rjsf widgetMap,
  // a single registration covers both the format default path and the x-widget path)
  DateWidget,
  DateTimeWidget,
  TimeWidget,
} as const;

/** Remote-options dropdown (F9): when remoteOptions exist, call the function to fetch options; otherwise delegate to the antd built-in select. */
export function RemoteSelectWidget(widgetProps: WidgetProps) {
  const remote = ((widgetProps.options ?? {}) as GenericObjectType).remoteOptions as
    RemoteOptionsSpec | undefined;
  if (!remote?.functionId) {
    const Default = AntdWidgets.SelectWidget;
    return Default ? <Default {...widgetProps} /> : null;
  }
  return <RemoteSelectBody {...widgetProps} remote={remote} />;
}

function RemoteSelectBody({
  disabled,
  id,
  multiple,
  onBlur,
  onChange,
  onFocus,
  placeholder,
  readonly,
  value,
  remote,
}: WidgetProps & { remote: RemoteOptionsSpec }) {
  const [search, setSearch] = useState('');
  const { options, loading } = useRemoteOptions(remote, search);
  const single = !multiple;
  const normalized = single
    ? typeof value === 'string' || typeof value === 'number'
      ? String(value)
      : undefined
    : Array.isArray(value)
      ? value.map(String)
      : undefined;
  return (
    <AntdSelect
      id={id}
      style={{ width: '100%' }}
      mode={multiple ? 'multiple' : undefined}
      disabled={disabled || readonly}
      placeholder={placeholder}
      value={normalized}
      loading={loading}
      options={options}
      showSearch
      filterOption={remote.searchParam ? false : true}
      onSearch={remote.searchParam ? (text) => setSearch(text ?? '') : undefined}
      onChange={(next) => {
        if (multiple) {
          onChange(Array.isArray(next) ? next.map(String) : []);
        } else {
          onChange(typeof next === 'string' ? next : '');
        }
        onBlur(id, next);
      }}
      onFocus={() => onFocus(id, value)}
      allowClear
      data-testid={id}
    />
  );
}
