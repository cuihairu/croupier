import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Alert, Button, Space, Table, Tag } from 'antd';
import { history } from '@umijs/max';
import { getFunctionInstances, type FunctionInstance } from '@/services/api/functions-enhanced';
import { useScope } from '@/hooks/useScopeReload';
import { StandardFilterBar, StandardListSection } from '@/components';

/** The function registration section (the sidecar page's responsibility face): the function instances actually
 * registered by sidecar instances in the current scope (agentId/serviceId/sdkName/sdkVersion), each row offering
 * jumps to the existing function catalog and invoke pages.
 *
 * Honest boundary (design section 4.1): runtime management actions for external-function adapter plugins are not
 * wired yet, so this section offers no start/stop/update-style write actions; the source column can only badge an
 * SDK identity -- functions declared by a plugin present the same SDK fields as their host process, and when they
 * cannot be told apart it is explicitly marked "not reported" instead of guessed. */
function SidecarFunctions() {
  const [rows, setRows] = useState<FunctionInstance[]>([]);
  const [loading, setLoading] = useState(false);
  const requestId = useRef(0);
  const { scope } = useScope();

  // A scope change -> new load reference -> the effect below re-fetches; requestId rejects late responses from the old scope
  // (design section 5.2: page B never shows page A's data).
  const load = useCallback(() => {
    const currentRequestId = ++requestId.current;
    setRows([]);
    if (!scope.gameId || !scope.env) {
      setLoading(false);
      return;
    }
    setLoading(true);
    getFunctionInstances({ gameId: scope.gameId, env: scope.env })
      .then((result) => {
        if (currentRequestId === requestId.current) setRows(result.instances || []);
      })
      .finally(() => {
        if (currentRequestId === requestId.current) setLoading(false);
      });
  }, [scope.gameId, scope.env]);

  useEffect(() => {
    load();
  }, [load]);

  const sdkSource = (row: FunctionInstance): { label: string; missing: boolean } => {
    const lang = row.sdkLang || '';
    const version = row.sdkVersion || '';
    const identity = [lang, version].filter(Boolean).join(' ');
    if (identity) return { label: identity, missing: false };
    if (row.sdkName) return { label: row.sdkName, missing: false };
    return { label: '未上报', missing: true };
  };

  if (!scope.gameId || !scope.env) {
    return (
      <StandardListSection title="函数注册">
        <Alert type="info" showIcon title="请先选择游戏与环境。" />
      </StandardListSection>
    );
  }

  return (
    <StandardListSection
      title="函数注册"
      resultText={`当前结果 ${rows.length} 个函数实例`}
      extra={
        <Button type="link" onClick={() => history.push('/functions')}>
          打开函数目录
        </Button>
      }
    >
      <StandardFilterBar
        resultText={`函数 scope · gameId=${scope.gameId} env=${scope.env}`}
        controls={
          <Space wrap>
            <Button onClick={load}>刷新</Button>
          </Space>
        }
      />
      <Table<FunctionInstance>
        rowKey={(row) => `${row.agentId}:${row.serviceId}:${row.functionId}`}
        loading={loading}
        dataSource={rows}
        size="small"
        tableLayout="fixed"
        pagination={{ pageSize: 20 }}
        locale={{ emptyText: '当前游戏环境的 sidecar 尚未注册函数实例。' }}
        columns={[
          {
            title: '函数 ID',
            dataIndex: 'functionId',
            width: 180,
            ellipsis: true,
            render: (v: string) => v || '-',
          },
          {
            title: 'Agent',
            dataIndex: 'agentId',
            width: 150,
            ellipsis: true,
            render: (_, row) => row.agentName || row.agentId || '-',
          },
          {
            title: '服务',
            dataIndex: 'serviceId',
            width: 130,
            ellipsis: true,
            render: (v: string) => v || '-',
          },
          {
            title: '提供程序',
            dataIndex: 'providerId',
            width: 120,
            ellipsis: true,
            render: (v?: string) => v || '-',
          },
          {
            title: 'SDK 来源',
            key: 'sdkSource',
            width: 130,
            render: (_, row) => {
              const { label, missing } = sdkSource(row);
              return missing ? <Tag color="default">{label}</Tag> : <Tag>{label}</Tag>;
            },
          },
          {
            title: '实例版本',
            dataIndex: 'version',
            width: 100,
            render: (v: string) => v || '-',
          },
          {
            title: '状态',
            dataIndex: 'status',
            width: 90,
            render: (v: string) => (
              <Tag color={v === 'running' ? 'green' : v === 'error' ? 'red' : 'default'}>
                {v || 'unknown'}
              </Tag>
            ),
          },
          {
            title: '最近上报',
            dataIndex: 'lastSeen',
            width: 150,
            render: (_, row) => row.lastSeen || row.lastHeartbeat || '-',
          },
          {
            title: '归属',
            key: 'scope',
            width: 170,
            ellipsis: true,
            render: (_, row) => `gameId=${row.gameId || '-'} env=${row.env || '-'}`,
          },
          {
            title: '操作',
            key: 'actions',
            width: 90,
            render: (_, row) =>
              row.functionId ? (
                <Button
                  type="link"
                  size="small"
                  onClick={() =>
                    history.push(`/functions/invoke?fid=${encodeURIComponent(row.functionId)}`)
                  }
                >
                  调用
                </Button>
              ) : null,
          },
        ]}
      />
    </StandardListSection>
  );
}

export default SidecarFunctions;
