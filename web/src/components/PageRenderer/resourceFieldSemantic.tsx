/**
 * Field semantic rendering (D1, shared by list/detail).
 *
 * List columns and detail items share one set of business semantic rendering: enum+render:'tag' ->
 * a colored localized Tag, boolean -> a yes/no Tag, datetime/date -> formatted with a timezone
 * label, number+unit -> a unit suffix, render:'copy' -> copyable text. The detail drawer matches
 * a list column by key and reuses its semantic metadata (enum/unit/datetime/render), so the two
 * descriptions cannot drift apart.
 *
 * Unknown and invalid values are labeled explicitly (GUX-005/006): an undeclared enum value is
 * not disguised as plain text, and an invalid time does not output "Invalid Date" glued to a
 * timezone; enum copy and units follow the current UI locale (GUX-007) instead of a fixed zh-CN.
 *
 * With no match, undefined is returned and callers fall to their own default rendering
 * (ProTable valueEnum / renderJSONValueSummary).
 *
 * @module components/PageRenderer/resourceFieldSemantic
 */

import React from 'react';
import { Tag, Typography } from 'antd';
import { getIntl } from '@umijs/max';
import { localizedText } from '@/utils/localizedText';
import { formatDateTime } from '@/utils/format';
import type { EnumOption, LocalizedText } from '@/types/dashboard';

/** The minimal field description semantic rendering needs (list columns and detail items are isomorphic) */
export interface FieldSemanticInput {
  key?: string;
  dataType?: string;
  enum?: EnumOption[];
  render?: string;
  unit?: LocalizedText;
}

/**
 * Renders a value by field semantics. Exported pure functions cannot useIntl: getIntl is
 * evaluated at the call site.
 * @param field the field description (enum/render/unit/dataType)
 * @param value the field value
 * @returns the semantic render node; undefined when there is no match (default rendering applies)
 */
export function renderFieldSemantic(
  field: FieldSemanticInput,
  value: unknown,
): React.ReactNode | undefined {
  if (value === undefined || value === null || value === '') {
    return '-';
  }

  const intl = getIntl();
  // umi deploys only the zh-CN / en-US copies; other locales fall back to the zh default.
  const locale = intl.locale === 'en-US' ? 'en-US' : 'zh-CN';
  const stringValue = String(value);
  const unitText = field.unit ? localizedText(field.unit, locale, '') : '';

  if (field.enum?.length) {
    const opt = field.enum.find((e) => e.value === stringValue);
    if (opt) {
      const label = localizedText(opt.label, locale, stringValue);
      if (field.render !== 'tag') {
        return <Typography.Text>{label}</Typography.Text>;
      }
      return <Tag color={opt.color || 'default'}>{label}</Tag>;
    }
    // GUX-005: values outside the enum set are labeled unknown explicitly -- the copy keeps the raw value for troubleshooting,
    // and does not rely on color alone (both the Tag and text renderings carry the full "unknown" wording).
    const label = intl.formatMessage(
      {
        id: 'component.pageRenderer.fieldSemantic.unknownEnumValue',
        defaultMessage: '未知（{value}）',
      },
      { value: stringValue },
    );
    return field.render === 'tag' ? (
      <Tag color="default">{label}</Tag>
    ) : (
      <Typography.Text type="warning">{label}</Typography.Text>
    );
  }

  if (field.render === 'copy') {
    return <Typography.Text copyable>{stringValue}</Typography.Text>;
  }

  if (field.dataType === 'boolean') {
    return value ? (
      <Tag color="success">
        {intl.formatMessage({
          id: 'component.pageRenderer.resultView.booleanTrue',
          defaultMessage: '是',
        })}
      </Tag>
    ) : (
      <Tag color="default">
        {intl.formatMessage({
          id: 'component.pageRenderer.resultView.booleanFalse',
          defaultMessage: '否',
        })}
      </Tag>
    );
  }

  if (field.dataType === 'datetime' || field.dataType === 'date') {
    // GUX-006: invalid values are labeled explicitly (new Date does not throw, and a NaN time leaks as
    // an "Invalid Date (UTC±xx)" concatenation); empty values are already unified to '-' at the entry.
    if (Number.isNaN(new Date(stringValue).getTime())) {
      const label = intl.formatMessage(
        {
          id: 'component.pageRenderer.fieldSemantic.invalidDateTime',
          defaultMessage: '无效时间（{value}）',
        },
        { value: stringValue },
      );
      return <Typography.Text type="warning">{label}</Typography.Text>;
    }
    return formatDateTime(stringValue, true);
  }

  if (field.dataType === 'number' && unitText) {
    // GUX-007: asset/quantity units follow the current UI locale; the unit is display semantics declared by
    // the declaring side (no conversion); numbers without a declared unit take the default rendering with no unit appended.
    return `${stringValue} ${unitText}`;
  }

  return undefined;
}

/** Merges list-column and detail-item semantics: an explicit detail-item declaration wins, otherwise it falls back to the list column */
export function mergeFieldSemantic(
  col: FieldSemanticInput | undefined,
  field: FieldSemanticInput,
): FieldSemanticInput {
  if (!col) return field;
  return {
    key: field.key,
    dataType: field.dataType ?? col.dataType,
    enum: field.enum ?? col.enum,
    render: field.render ?? col.render,
    unit: field.unit ?? col.unit,
  };
}
