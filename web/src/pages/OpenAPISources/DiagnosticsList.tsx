import React from 'react';
import { Alert, Space, Tag, Typography } from 'antd';
import type { Diagnostic } from '@/types/dashboard';
import { diagnosticAlertType, diagnosticColor } from './shared';

const { Text } = Typography;

/** Diagnostics list (detail drawer form): severity Tag + code + field, description as the info line. */
export default function DiagnosticsList({ items }: { items: Diagnostic[] }) {
  return (
    <Space orientation="vertical" size={8} style={{ width: '100%' }}>
      {items.map((item) => (
        <Alert
          key={`${item.code}:${item.field || ''}:${item.message}`}
          type={diagnosticAlertType(item.severity)}
          showIcon
          title={
            <Space>
              <Tag color={diagnosticColor(item.severity)}>{item.severity}</Tag>
              <Text code>{item.code}</Text>
              {item.field ? <Text>{item.field}</Text> : null}
            </Space>
          }
          description={item.message}
        />
      ))}
    </Space>
  );
}
