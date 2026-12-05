/**
 * Example users management page
 * Shows how to add a new permission-managed feature
 *
 * Configure these files:
 * 1. config/routes.ts - add the route
 * 2. src/access.ts - add the access check
 * 3. src/locales/en-US/menu.ts - add the English menu entry
 * 4. src/locales/zh-CN/menu.ts - add the Chinese menu entry
 * 5. src/services/croupier/index.ts - add the API call
 */

import React, { useEffect, useMemo, useState } from 'react';
import {
  Card,
  Table,
  Space,
  Button,
  Modal,
  Form,
  Input,
  Select,
  Tag,
  message,
  Popconfirm,
  Drawer,
  Switch,
} from 'antd';
import { useModel } from '@umijs/max';
import { request } from '@umijs/max';
import type { ColumnType } from 'antd/es/table';

// Type definitions
interface User {
  id: string;
  username: string;
  email?: string;
  roles: string[];
  enabled: boolean;
  created_at: string;
  updated_at: string;
}

export default function UsersPage() {
  const [data, setData] = useState<User[]>([]);
  const [loading, setLoading] = useState(false);
  const [form] = Form.useForm();

  // Access check
  const { initialState } = useModel('@@initialState');
  const roles = useMemo(() => {
    // Structural view of the umi initial state, mirroring src/access.ts.
    const state = initialState as { currentUser?: { access?: string } } | undefined;
    const acc = state?.currentUser?.access;
    return (acc ? acc.split(',') : []).filter(Boolean);
  }, [initialState]);

  const canRead = roles.includes('*') || roles.includes('users:read');
  const canWrite = roles.includes('*') || roles.includes('users:write');

  // API call
  const fetchUsers = async () => {
    setLoading(true);
    try {
      const response = await request<{ users: User[] }>('/api/users');
      setData(response.users || []);
    } catch (e) {
      message.error(e instanceof Error ? e.message : 'Failed');
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    if (canRead) fetchUsers();
  }, [canRead]);

  // Access check
  if (!canRead) {
    return (
      <Card title="Users">
        <span>No permission</span>
      </Card>
    );
  }

  return (
    <Card
      title="Users"
      extra={
        <Button type="primary" disabled={!canWrite}>
          Add
        </Button>
      }
    >
      <Table
        rowKey="id"
        loading={loading}
        columns={[
          { title: 'Username', dataIndex: 'username' },
          { title: 'Email', dataIndex: 'email' },
          {
            title: 'Roles',
            dataIndex: 'roles',
            render: (roles: string[]) => (
              <Space size={4}>
                {(roles || []).map((r) => (
                  <Tag key={r} color="blue">
                    {r}
                  </Tag>
                ))}
              </Space>
            ),
          },
        ]}
        dataSource={data}
      />
    </Card>
  );
}
