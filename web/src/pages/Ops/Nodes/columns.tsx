import React from 'react';
import type { ColumnsType } from 'antd/es/table';
import { Button, Space, Tag } from 'antd';
import { FormattedMessage } from '@umijs/max';
import type { NodeRow } from './shared';

/** The module-level copy helper takes a minimal intl structure (@umijs/max does not export the IntlShape type) */
type IntlFormatter = {
  formatMessage: (
    descriptor: { id: string; defaultMessage: string },
    values?: Record<string, string | number>,
  ) => string;
};

type BuildNodeColumnsOptions = {
  intl: IntlFormatter;
  onDetail: (record: NodeRow) => void;
  onDrain: (agentId: string) => void;
  onRestart: (agentId: string) => void;
  onCron: (record: NodeRow) => void;
  onSupervisor: (record: NodeRow) => void;
};

// the main table columns - key information only
export function buildNodeColumns({
  intl,
  onDetail,
  onDrain,
  onRestart,
  onCron,
  onSupervisor,
}: BuildNodeColumnsOptions): ColumnsType<NodeRow> {
  return [
    {
      title: intl.formatMessage({ id: 'pages.opsNodes.column.agentId', defaultMessage: '节点 ID' }),
      dataIndex: 'agentId',
      width: 200,
      ellipsis: true,
    },
    {
      title: intl.formatMessage({ id: 'pages.opsNodes.column.game', defaultMessage: '游戏' }),
      dataIndex: 'gameId',
      width: 100,
    },
    {
      title: intl.formatMessage({ id: 'pages.opsNodes.column.env', defaultMessage: '环境' }),
      dataIndex: 'env',
      width: 80,
    },
    {
      // the connection source IP is the TCP peer as seen by the server: when agents come in through an LB they all show
      // the LB address (identical addresses are normal); tell agents apart with the "self-reported IP" and "hostname" columns.
      title: intl.formatMessage({ id: 'pages.opsNodes.column.ip', defaultMessage: '连接来源 IP' }),
      dataIndex: 'ip',
      width: 140,
      ellipsis: true,
    },
    {
      title: intl.formatMessage({
        id: 'pages.opsNodes.column.reportedIp',
        defaultMessage: '自报 IP',
      }),
      dataIndex: 'reportedIp',
      width: 130,
      ellipsis: true,
      render: (v: string) => (v ? <Tag color="cyan">{v}</Tag> : '-'),
    },
    {
      title: intl.formatMessage({ id: 'pages.opsNodes.column.hostname', defaultMessage: '主机名' }),
      dataIndex: 'hostname',
      width: 150,
      ellipsis: true,
      render: (v: string) => v || '-',
    },
    {
      // capture-agent degraded marking (registration labels captureLineage=degraded, profile §8.3):
      // lineage gate enabled but the source has no session account -- the alert chain does not false-positive, but attribution granularity is limited.
      title: intl.formatMessage({ id: 'pages.opsNodes.column.capture', defaultMessage: '捕获' }),
      dataIndex: ['labels', 'captureLineage'],
      width: 100,
      render: (v: unknown) =>
        v === 'degraded' ? (
          <Tag
            color="gold"
            title={intl.formatMessage({
              id: 'pages.opsNodes.capture.degradedTip',
              defaultMessage: '血缘闸降级：源无会话账号，命中不做账号归因',
            })}
          >
            {intl.formatMessage({
              id: 'pages.opsNodes.capture.degraded',
              defaultMessage: '血缘降级',
            })}
          </Tag>
        ) : (
          <span style={{ color: '#999' }}>-</span>
        ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.opsNodes.column.ownerInstance',
        defaultMessage: '归属实例',
      }),
      dataIndex: ['labels', 'ownerInstance'],
      width: 130,
      ellipsis: true,
      render: (v: unknown) =>
        typeof v === 'string' && v ? (
          <Tag color="geekblue">{v}</Tag>
        ) : (
          <span style={{ color: '#999' }}>
            <FormattedMessage id="pages.opsNodes.column.ownerSelf" defaultMessage="本实例" />
          </span>
        ),
    },
    {
      // three-way reconciliation (agent view): the agent self-reports "the instances I am connected to" (brought back by the registration response,
      // refreshed by heartbeats). A mismatch with the ownership column = a routing-drift / half-open-connection signal.
      title: intl.formatMessage({
        id: 'pages.opsNodes.column.reportedOwner',
        defaultMessage: 'agent 自报',
      }),
      dataIndex: ['labels', 'reportedOwner'],
      width: 150,
      ellipsis: true,
      render: (v: unknown, record) => {
        const reported = typeof v === 'string' && v ? v : '';
        if (!reported) return <span style={{ color: '#999' }}>—</span>;
        const claimed = record.labels?.ownerInstance || '';
        if (claimed && reported !== claimed) {
          return (
            <Tag
              color="red"
              title={intl.formatMessage(
                {
                  id: 'pages.opsNodes.column.reportedMismatch',
                  defaultMessage: `agent 自报 ${reported}，归属表 ${claimed}——疑似漂移/半开`,
                },
                { reported, claimed },
              )}
            >
              {reported} ≠ {claimed}
            </Tag>
          );
        }
        return <Tag color="green">{reported}</Tag>;
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.opsNodes.column.health',
        defaultMessage: '健康状态',
      }),
      dataIndex: 'healthy',
      width: 90,
      render: (v, record) =>
        record.nodeStatus === 'stale' || record.nodeStatus === 'offline' ? (
          <Tag color="red">
            <FormattedMessage id="pages.opsNodes.column.statusOffline" defaultMessage="离线" />
          </Tag>
        ) : v ? (
          <Tag color="green">
            <FormattedMessage id="pages.opsNodes.column.statusHealthy" defaultMessage="健康" />
          </Tag>
        ) : (
          <Tag color="default">
            <FormattedMessage id="pages.opsNodes.column.statusUnhealthy" defaultMessage="异常" />
          </Tag>
        ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.opsNodes.column.opsStatus',
        defaultMessage: '运维状态',
      }),
      dataIndex: 'nodeStatus',
      width: 100,
      render: (v: string, record: NodeRow) => {
        const statusMap: Record<string, { color: string; text: string }> = {
          active: {
            color: 'green',
            text: intl.formatMessage({
              id: 'pages.opsNodes.column.nodeStatus.online',
              defaultMessage: '在线',
            }),
          },
          online: {
            color: 'green',
            text: intl.formatMessage({
              id: 'pages.opsNodes.column.nodeStatus.online',
              defaultMessage: '在线',
            }),
          },
          drained: {
            color: 'orange',
            text: intl.formatMessage({
              id: 'pages.opsNodes.column.nodeStatus.drained',
              defaultMessage: '已下线',
            }),
          },
          stale: {
            color: 'red',
            text: intl.formatMessage({
              id: 'pages.opsNodes.column.nodeStatus.offline',
              defaultMessage: '离线',
            }),
          },
          offline: {
            color: 'red',
            text: intl.formatMessage({
              id: 'pages.opsNodes.column.nodeStatus.offline',
              defaultMessage: '离线',
            }),
          },
          restarting: {
            color: 'blue',
            text: intl.formatMessage({
              id: 'pages.opsNodes.column.nodeStatus.restarting',
              defaultMessage: '重启中',
            }),
          },
        };
        const s = statusMap[v] || {
          color: 'default',
          text:
            v ||
            intl.formatMessage({
              id: 'pages.opsNodes.column.nodeStatus.unknown',
              defaultMessage: '未知',
            }),
        };
        // active/online are equivalent for ops semantics (both healthily online); the difference is only connection ownership
        // instance -- active = directly connected to this instance, online = held by a cluster peer (reachable via HA forwarding),
        // ownership details live in the title tooltip rather than the status copy.
        const owner = record.labels?.ownerInstance;
        if (v === 'online' && owner) {
          return (
            <Tag
              color={s.color}
              title={intl.formatMessage(
                {
                  id: 'pages.opsNodes.column.ownerClusterHeld',
                  defaultMessage: `连接由集群实例 ${owner} 持有`,
                },
                { owner },
              )}
            >
              {s.text}
            </Tag>
          );
        }
        return <Tag color={s.color}>{s.text}</Tag>;
      },
    },
    {
      // Supervisor supervision aggregate light: ok = everything RUNNING; warn = a non-RUNNING/over-limit marker exists;
      // error = a FAILED/BROKEN exists. running/total are the running/configured counts; clicking opens the process details.
      title: intl.formatMessage({ id: 'pages.opsNodes.column.supervisor', defaultMessage: '监管' }),
      dataIndex: 'supervisor',
      width: 110,
      render: (_, record) => {
        const s = record.supervisor;
        if (!s) return <span style={{ color: '#999' }}>-</span>;
        const colorMap: Record<string, string> = { ok: 'green', warn: 'gold', error: 'red' };
        const labelMap: Record<string, string> = {
          ok: intl.formatMessage({
            id: 'pages.opsNodes.supervisor.statusOk',
            defaultMessage: '正常',
          }),
          warn: intl.formatMessage({
            id: 'pages.opsNodes.supervisor.statusWarn',
            defaultMessage: '注意',
          }),
          error: intl.formatMessage({
            id: 'pages.opsNodes.supervisor.statusError',
            defaultMessage: '异常',
          }),
        };
        return (
          <Button
            type="link"
            size="small"
            style={{ padding: 0 }}
            onClick={() => onSupervisor(record)}
          >
            <Tag color={colorMap[s.status] || 'default'}>
              {labelMap[s.status] || s.status} {s.running}/{s.total}
            </Tag>
          </Button>
        );
      },
    },
    {
      title: intl.formatMessage({ id: 'pages.opsNodes.column.actions', defaultMessage: '操作' }),
      width: 220,
      fixed: 'right',
      render: (_, r) => (
        <Space>
          <Button size="small" onClick={() => onDetail(r)}>
            <FormattedMessage id="pages.opsNodes.column.buttonDetail" defaultMessage="详情" />
          </Button>
          <Button size="small" onClick={() => onDrain(r.agentId)}>
            <FormattedMessage id="pages.opsNodes.column.buttonDrain" defaultMessage="下线" />
          </Button>
          <Button size="small" onClick={() => onRestart(r.agentId)}>
            <FormattedMessage id="pages.opsNodes.column.buttonRestart" defaultMessage="重启" />
          </Button>
          <Button size="small" onClick={() => onCron(r)}>
            <FormattedMessage id="pages.opsNodes.column.buttonCron" defaultMessage="定时任务" />
          </Button>
        </Space>
      ),
    },
  ];
}
