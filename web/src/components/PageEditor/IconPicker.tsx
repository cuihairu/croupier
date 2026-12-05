/**
 * IconPicker - the menu icon picker
 *
 * The options come from MENU_ICON_NAMES in utils/menuIcon.tsx (the same source as the runtime menu icon
 * resolver, so a picked icon always renders); the stored value is the icon name string (the PageSpec.Icon contract),
 * with search by name and clearing supported.
 */
import React, { useMemo } from 'react';
import { Select } from 'antd';
import { MENU_ICON_NAMES, resolveMenuIcon } from '@/utils/menuIcon';

export interface IconPickerProps {
  value?: string;
  onChange?: (value: string | undefined) => void;
  placeholder?: string;
  allowClear?: boolean;
  style?: React.CSSProperties;
}

export default function IconPicker({
  value,
  onChange,
  placeholder,
  allowClear = true,
  style,
}: IconPickerProps) {
  const options = useMemo(
    () =>
      MENU_ICON_NAMES.map((name) => ({
        value: name,
        label: (
          <span style={{ display: 'inline-flex', alignItems: 'center', gap: 8 }}>
            {resolveMenuIcon(name)}
            <span>{name}</span>
          </span>
        ),
      })),
    [],
  );

  return (
    <Select
      value={value || undefined}
      onChange={(v) => onChange?.(v)}
      onClear={() => onChange?.(undefined)}
      options={options}
      showSearch
      optionFilterProp="value"
      allowClear={allowClear}
      placeholder={placeholder}
      style={{ width: '100%', ...style }}
    />
  );
}
