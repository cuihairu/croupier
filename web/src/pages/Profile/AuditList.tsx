import SimpleList from '@/components/SimpleList';
import { Space, Tag, Typography } from 'antd';
import type { AuditEvent } from '@/services/api/audit';
import { formatDateTime } from '@/utils/format';

const { Text } = Typography;

/** Audit event list (display component shared by the activity and sessions tabs). */
export default function AuditList({ data, emptyText }: { data: AuditEvent[]; emptyText: string }) {
  return (
    <SimpleList
      dataSource={data}
      locale={{ emptyText }}
      renderItem={(item) => (
        <SimpleList.Item>
          <SimpleList.Item.Meta
            title={
              <Space>
                <Tag color="blue">{item.kind}</Tag>
                <Text>{item.target || '-'}</Text>
              </Space>
            }
            description={
              <Space orientation="vertical" size={0}>
                <Text type="secondary">{item.time ? formatDateTime(item.time) : '-'}</Text>
                {item.meta && (
                  <Text type="secondary">
                    {Object.entries(item.meta)
                      .slice(0, 2)
                      .map(([key, value]) => `${key}: ${value}`)
                      .join(' · ')}
                  </Text>
                )}
              </Space>
            }
          />
        </SimpleList.Item>
      )}
    />
  );
}
