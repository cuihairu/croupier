import React from 'react';
import { Select, Typography } from 'antd';
import { useIntl } from '@umijs/max';

const { Text } = Typography;

type VersionFloorSelectProps = {
  /** The current floor value (empty string/undefined = not set) */
  value?: string;
  /** Candidate versions: only versions that have appeared historically are selectable (#26, aggregated from the server's contract version stream) */
  options: string[];
  submitting?: boolean;
  /** Allow clearing (inline edit = clearing the floor; pass false when the bulk modal clears via a separate button) */
  allowClear?: boolean;
  placeholder?: string;
  style?: React.CSSProperties;
  onChange: (next: string | undefined) => void;
};

// The version-floor dropdown (#26): floor editing is a dropdown rather than free input; options come from the server's function history
// version index -- hand-assembling nonexistent version numbers is eliminated. On a data-source anomaly (empty options) clearing
// is still possible, but options are never fabricated.
export default function VersionFloorSelect({
  value,
  options,
  submitting = false,
  allowClear = true,
  placeholder,
  style,
  onChange,
}: VersionFloorSelectProps) {
  const intl = useIntl();
  const resolvedPlaceholder =
    placeholder ??
    intl.formatMessage({
      id: 'pages.functionsDirectory.floorSelect.placeholder',
      defaultMessage: '未设置',
    });
  // The current floor may come from historical free input (absent from the server's history index) -- add it to the options to avoid
  // rc-select falling back to a bare value display (losing the ">= v" prefix) and being unable to re-select the current value.
  const items = value && !options.includes(value) ? [value, ...options] : options;
  return (
    <Select
      size="small"
      showSearch
      allowClear={allowClear}
      disabled={submitting}
      variant="borderless"
      value={value || undefined}
      placeholder={resolvedPlaceholder}
      style={{ minWidth: 110, ...style }}
      options={items.map((v) => ({ value: v, label: `≥ v${v}` }))}
      onChange={(next) => {
        onChange(typeof next === 'string' ? next : undefined);
      }}
      notFoundContent={
        <Text type="secondary">
          {intl.formatMessage({
            id: 'pages.functionsDirectory.floorSelect.empty',
            defaultMessage: '暂无历史版本',
          })}
        </Text>
      }
    />
  );
}
