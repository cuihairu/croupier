import React from 'react';
import type { ProColumns } from '@ant-design/pro-components';
import { Badge, Button, Space, Tag, Tooltip, Typography } from 'antd';
import { BugOutlined, ClusterOutlined, EyeOutlined, HistoryOutlined } from '@ant-design/icons';
import { getIntl } from '@umijs/max';
import type { FunctionInstance } from '@/services/api';

const { Text } = Typography;

// display copy is evaluated via getIntl (a SelectLang switch refreshes the whole page and re-evaluates; precedent
// services/api/bugs.ts; the caller index.tsx is fixed by the task's constraints, so intl parameter injection is not possible)
const intl = getIntl();

type BuildInstanceColumnsOptions = {
  onDetail: (record: FunctionInstance) => void;
  onLogs: (record: FunctionInstance) => void;
  onDebug: (record: FunctionInstance) => void;
};

// the list keeps only the key columns needed to identify an instance; Agent ID / Service ID / address /
// last-heartbeat and other long fields plus full metadata live in the "details" Drawer, avoiding horizontal overflow.
export function buildInstanceColumns({
  onDetail,
  onLogs,
  onDebug,
}: BuildInstanceColumnsOptions): ProColumns<FunctionInstance>[] {
  return [
    {
      title: intl.formatMessage({
        id: 'pages.functionsInstances.column.functionId',
        defaultMessage: '函数ID',
      }),
      dataIndex: 'functionId',
      width: 260,
      ellipsis: true,
      render: (_, record) => (
        <Space>
          <ClusterOutlined />
          <Text code copyable>
            {record.functionId}
          </Text>
        </Space>
      ),
    },
    {
      // SDK name + SDK version share a row: the SDK version is key information for troubleshooting protocol compatibility,
      // no longer hidden only in a tooltip (wording matches the "SDK version" of /functions/sdk-distribution).
      title: 'SDK',
      dataIndex: 'sdkName',
      width: 200,
      ellipsis: true,
      render: (_, record) =>
        record.sdkName || record.sdkLang ? (
          <Space size={4}>
            <Tag color="geekblue">{record.sdkName || record.sdkLang}</Tag>
            {record.sdkVersion ? (
              <Text type="secondary">{record.sdkVersion}</Text>
            ) : (
              <Text type="secondary">-</Text>
            )}
          </Space>
        ) : (
          <Text type="secondary">-</Text>
        ),
    },
    {
      // contract version: the version the game service reports at SDK RegisterWithAgent(serviceID, serviceVersion)
      // and is persisted with the function descriptor (row granularity = one function, i.e. that function's contract version);
      // the server normalizes non-semver self-reported values to 1.0.0 (the provider_version_invalid alert).
      title: intl.formatMessage({
        id: 'pages.functionsInstances.column.contractVersion',
        defaultMessage: '契约版本',
      }),
      dataIndex: 'version',
      width: 100,
      render: (_, record) => <Tag color="blue">{record.version || '-'}</Tag>,
    },
    {
      // agent version: the version reported by the agent process itself (RegisterRequest.Version).
      title: intl.formatMessage({
        id: 'pages.functionsInstances.column.agentVersion',
        defaultMessage: 'Agent 版本',
      }),
      dataIndex: 'agentVersion',
      width: 110,
      render: (_, record) => <Tag color="cyan">{record.agentVersion || '-'}</Tag>,
    },
    {
      title: intl.formatMessage({
        id: 'pages.functionsInstances.column.env',
        defaultMessage: '环境',
      }),
      dataIndex: 'env',
      width: 150,
      ellipsis: true,
      render: (_, record) => (
        <Space>
          <Tag color="purple">{record.gameId || '-'}</Tag>
          <Tag>{record.env || '-'}</Tag>
        </Space>
      ),
    },
    {
      // cross-instance aggregation annotation: remote entries show the owning peer instance, local direct connections show "this instance"
      // (all local when a single-instance deployment has cluster=nil). Semantics match the /ops/nodes ownership column.
      title: intl.formatMessage({
        id: 'pages.functionsInstances.column.ownerInstance',
        defaultMessage: '归属实例',
      }),
      dataIndex: 'ownerInstance',
      width: 120,
      ellipsis: true,
      render: (_, record) => (
        <Tooltip
          title={intl.formatMessage(
            {
              id: 'pages.functionsInstances.column.ownerHint',
              defaultMessage:
                '维护该会话的 croupier-server 实例（多实例 HA 部署下的分片归属；单实例部署恒为「本实例」）',
            },
            {},
          )}
        >
          {record.ownerInstance ? (
            <Tag color="geekblue">{record.ownerInstance}</Tag>
          ) : (
            <span style={{ color: '#999' }}>
              {intl.formatMessage({
                id: 'pages.functionsInstances.column.ownerSelf',
                defaultMessage: '本实例',
              })}
            </span>
          )}
        </Tooltip>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.functionsInstances.column.status',
        defaultMessage: '状态',
      }),
      dataIndex: 'status',
      width: 100,
      filters: [
        {
          text: intl.formatMessage({
            id: 'pages.functionsInstances.status.running',
            defaultMessage: '运行中',
          }),
          value: 'running',
        },
        {
          text: intl.formatMessage({
            id: 'pages.functionsInstances.status.stopped',
            defaultMessage: '停止',
          }),
          value: 'stopped',
        },
        {
          text: intl.formatMessage({
            id: 'pages.functionsInstances.status.error',
            defaultMessage: '错误',
          }),
          value: 'error',
        },
      ],
      onFilter: (value, record) => record.status === value,
      render: (_, record) => (
        <Badge
          status={
            record.healthy || record.status === 'running'
              ? 'success'
              : record.status === 'error'
                ? 'error'
                : 'default'
          }
          text={
            record.healthy || record.status === 'running'
              ? intl.formatMessage({
                  id: 'pages.functionsInstances.status.running',
                  defaultMessage: '运行中',
                })
              : record.status === 'error'
                ? intl.formatMessage({
                    id: 'pages.functionsInstances.status.error',
                    defaultMessage: '错误',
                  })
                : intl.formatMessage({
                    id: 'pages.functionsInstances.status.stopped',
                    defaultMessage: '停止',
                  })
          }
        />
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.functionsInstances.column.actions',
        defaultMessage: '操作',
      }),
      width: 120,
      fixed: 'right',
      render: (_, record) => (
        <Space>
          <Tooltip
            title={intl.formatMessage({
              id: 'pages.functionsInstances.column.rowAction.detail',
              defaultMessage: '查看详情',
            })}
          >
            <Button
              type="link"
              size="small"
              icon={<EyeOutlined />}
              onClick={() => onDetail(record)}
            />
          </Tooltip>
          <Tooltip
            title={intl.formatMessage({
              id: 'pages.functionsInstances.column.rowAction.logs',
              defaultMessage: '查看日志',
            })}
          >
            <Button
              type="link"
              size="small"
              icon={<HistoryOutlined />}
              onClick={() => onLogs(record)}
            />
          </Tooltip>
          <Tooltip
            title={intl.formatMessage({
              id: 'pages.functionsInstances.column.rowAction.debug',
              defaultMessage: '调试',
            })}
          >
            <Button
              type="link"
              size="small"
              icon={<BugOutlined />}
              onClick={() => onDebug(record)}
            />
          </Tooltip>
        </Space>
      ),
    },
  ];
}
