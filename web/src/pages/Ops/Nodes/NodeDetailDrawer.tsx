import React, { useCallback, useEffect, useState } from 'react';
import {
  Button,
  Card,
  Descriptions,
  Divider,
  Drawer,
  Progress,
  Space,
  Spin,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import { Line } from '@ant-design/charts';
import { FormattedMessage, useIntl } from '@umijs/max';
import {
  getAgentMetricsHistory,
  fetchAgentSystemInfo,
  searchAgentLogs,
  type MetricsHistoryEntry,
  type AgentLogEntry,
  type AgentSystemInfo,
} from '@/services/api/ops';
import { formatBytes } from '@/utils/format';
import type { NodeRow } from './shared';

const { Text } = Typography;

function levelColor(level: string): string {
  switch (level.toLowerCase()) {
    case 'fatal':
    case 'error':
      return 'red';
    case 'warn':
      return 'orange';
    case 'debug':
      return 'blue';
    default:
      return 'green';
  }
}

/** Node detail drawer: basic info + current system metrics + historical metric trends (time-window switch).
 * The metrics-history fetch loop is encapsulated inside the drawer; drain/undrain/restart actions are
 * raised to the page via callbacks. */
export default function NodeDetailDrawer({
  node,
  onClose,
  onDrain,
  onUndrain,
  onRestart,
}: {
  node: NodeRow | null;
  onClose: () => void;
  onDrain: (agentId: string) => void;
  onUndrain: (agentId: string) => void;
  onRestart: (agentId: string) => void;
}) {
  const intl = useIntl();
  const [metricsHistory, setMetricsHistory] = useState<MetricsHistoryEntry[]>([]);
  const [metricsLoading, setMetricsLoading] = useState(false);
  const [metricsMinutes, setMetricsMinutes] = useState(5);
  // §10.5 agent's own binary fingerprint anchor: the server-side four-level degradation chain
  // (cache -> live RPC -> registration label -> last known DB value), so the last self-reported
  // registration value stays readable even after disconnection and session expiry.
  const [systemInfo, setSystemInfo] = useState<AgentSystemInfo | null>(null);
  const [agentLogs, setAgentLogs] = useState<AgentLogEntry[]>([]);
  const [logsLoading, setLogsLoading] = useState(false);

  // Load metrics history when detail node changes
  const loadMetricsHistory = useCallback(
    async (agentId: string, since?: string, limit?: number) => {
      if (!agentId) return;
      setMetricsLoading(true);
      try {
        const entries = await getAgentMetricsHistory(agentId, {
          since: since || new Date(Date.now() - metricsMinutes * 60 * 1000).toISOString(),
          // The default fetch limit scales with the time window (short window 50, long window 200)
          // to keep long windows from being truncated at 50 entries.
          limit: limit || (metricsMinutes === 5 ? 50 : metricsMinutes === 60 ? 120 : 200),
        });
        setMetricsHistory(entries || []);
      } catch (error) {
        console.error('Failed to load metrics history:', error);
        setMetricsHistory([]);
      } finally {
        setMetricsLoading(false);
      }
    },
    [metricsMinutes],
  );

  // Load metrics when detail node changes
  useEffect(() => {
    if (node?.agentId) {
      loadMetricsHistory(node.agentId);
    } else {
      setMetricsHistory([]);
    }
  }, [node?.agentId, loadMetricsHistory]);

  // OPS-005: application logs (retrieved after tail reporting). Render the latest 100 entries.
  useEffect(() => {
    if (!node?.agentId) {
      setAgentLogs([]);
      return undefined;
    }
    let cancelled = false;
    setLogsLoading(true);
    (async () => {
      try {
        const logs = await searchAgentLogs(node.agentId as string, { limit: 100 });
        if (!cancelled) setAgentLogs(logs || []);
      } catch (error) {
        console.error('Failed to load agent logs:', error);
        if (!cancelled) setAgentLogs([]);
      } finally {
        if (!cancelled) setLogsLoading(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [node?.agentId]);

  // Fetch the agent system info (including the §10.5 binary fingerprint). On failure render an
  // empty state — the troubleshooting panel should not fail wholesale over one unreadable field;
  // clear it when the agent switches away to avoid cross-node display.
  useEffect(() => {
    let cancelled = false;
    setSystemInfo(null);
    if (!node?.agentId) {
      return undefined;
    }
    (async () => {
      const info = await fetchAgentSystemInfo(node.agentId as string);
      if (!cancelled) setSystemInfo(info);
    })();
    return () => {
      cancelled = true;
    };
  }, [node?.agentId]);

  return (
    <Drawer
      title={intl.formatMessage(
        {
          id: 'pages.opsNodes.detail.title',
          defaultMessage: `节点详情 - ${node?.agentId || ''}`,
        },
        { id: node?.agentId || '' },
      )}
      open={!!node}
      onClose={onClose}
      size={600}
    >
      {node && (
        <Space orientation="vertical" size={24} style={{ width: '100%' }}>
          {/* Basic info */}
          <Descriptions
            title={intl.formatMessage({
              id: 'pages.opsNodes.detail.basic.title',
              defaultMessage: '基本信息',
            })}
            bordered
            column={2}
            size="small"
          >
            <Descriptions.Item
              label={intl.formatMessage({
                id: 'pages.opsNodes.detail.basic.agentId',
                defaultMessage: '节点 ID',
              })}
            >
              {node.agentId}
            </Descriptions.Item>
            <Descriptions.Item
              label={intl.formatMessage({
                id: 'pages.opsNodes.detail.basic.type',
                defaultMessage: '类型',
              })}
            >
              {node.type || 'agent'}
            </Descriptions.Item>
            <Descriptions.Item
              label={intl.formatMessage({
                id: 'pages.opsNodes.detail.basic.game',
                defaultMessage: '游戏',
              })}
            >
              {node.gameId || '-'}
            </Descriptions.Item>
            <Descriptions.Item
              label={intl.formatMessage({
                id: 'pages.opsNodes.detail.basic.env',
                defaultMessage: '环境',
              })}
            >
              {node.env || '-'}
            </Descriptions.Item>
            <Descriptions.Item label="IP">{node.ip || '-'}</Descriptions.Item>
            <Descriptions.Item
              label={intl.formatMessage({
                id: 'pages.opsNodes.detail.basic.rpcAddr',
                defaultMessage: 'RPC 地址',
              })}
            >
              {node.addr || '-'}
            </Descriptions.Item>
            <Descriptions.Item
              label={intl.formatMessage({
                id: 'pages.opsNodes.detail.basic.health',
                defaultMessage: '健康状态',
              })}
            >
              {node.healthy ? (
                <Tag color="green">
                  <FormattedMessage
                    id="pages.opsNodes.detail.healthTag.healthy"
                    defaultMessage="健康"
                  />
                </Tag>
              ) : (
                <Tag color="red">
                  <FormattedMessage
                    id="pages.opsNodes.detail.healthTag.unhealthy"
                    defaultMessage="异常"
                  />
                </Tag>
              )}
            </Descriptions.Item>
            <Descriptions.Item
              label={intl.formatMessage({
                id: 'pages.opsNodes.detail.basic.opsStatus',
                defaultMessage: '运维状态',
              })}
            >
              {(() => {
                const statusMap: Record<string, { color: string; text: string }> = {
                  active: {
                    color: 'green',
                    text: intl.formatMessage({
                      id: 'pages.opsNodes.detail.nodeStatus.online',
                      defaultMessage: '在线',
                    }),
                  },
                  online: {
                    color: 'green',
                    text: intl.formatMessage({
                      id: 'pages.opsNodes.detail.nodeStatus.online',
                      defaultMessage: '在线',
                    }),
                  },
                  drained: {
                    color: 'orange',
                    text: intl.formatMessage({
                      id: 'pages.opsNodes.detail.nodeStatus.drained',
                      defaultMessage: '已下线',
                    }),
                  },
                  stale: {
                    color: 'red',
                    text: intl.formatMessage({
                      id: 'pages.opsNodes.detail.nodeStatus.offline',
                      defaultMessage: '离线',
                    }),
                  },
                  offline: {
                    color: 'red',
                    text: intl.formatMessage({
                      id: 'pages.opsNodes.detail.nodeStatus.offline',
                      defaultMessage: '离线',
                    }),
                  },
                };
                const s = statusMap[node.nodeStatus || ''] || {
                  color: 'default',
                  text: intl.formatMessage({
                    id: 'pages.opsNodes.detail.nodeStatus.unknown',
                    defaultMessage: '未知',
                  }),
                };
                return <Tag color={s.color}>{s.text}</Tag>;
              })()}
            </Descriptions.Item>
            <Descriptions.Item label="TTL">
              {intl.formatMessage(
                {
                  id: 'pages.opsNodes.detail.ttlSeconds',
                  defaultMessage: `${node.expiresInSec}秒`,
                },
                { sec: node.expiresInSec },
              )}
            </Descriptions.Item>
            <Descriptions.Item
              label={intl.formatMessage({
                id: 'pages.opsNodes.detail.basic.lastHeartbeat',
                defaultMessage: '最后心跳',
              })}
            >
              {node.lastSeen || '-'}
            </Descriptions.Item>
            <Descriptions.Item
              label={intl.formatMessage({
                id: 'pages.opsNodes.detail.basic.agentVersion',
                defaultMessage: 'Agent 版本',
              })}
            >
              {systemInfo?.agentVersion || node.version || '-'}
            </Descriptions.Item>
            <Descriptions.Item
              label={intl.formatMessage({
                id: 'pages.opsNodes.detail.basic.agentBinarySha',
                defaultMessage: 'Agent 二进制指纹',
              })}
            >
              {systemInfo?.agentBinarySha256 ? (
                // Truncated display but the full value stays copyable: disconnection troubleshooting
                // needs the full string to compare against execlog
                <Typography.Text
                  copyable={{ text: systemInfo.agentBinarySha256 }}
                  style={{ fontFamily: 'monospace', fontSize: 12 }}
                >
                  {systemInfo.agentBinarySha256.slice(0, 12)}
                </Typography.Text>
              ) : (
                <Tooltip
                  title={intl.formatMessage({
                    id: 'pages.opsNodes.detail.basic.agentBinaryShaEmpty',
                    defaultMessage: '该 agent 未上报二进制指纹（旧版本 agent 或二进制不可读）',
                  })}
                >
                  <span>-</span>
                </Tooltip>
              )}
            </Descriptions.Item>
          </Descriptions>

          <Divider />

          {/* System metrics */}
          <div>
            <Text strong style={{ fontSize: 16, marginBottom: 16, display: 'block' }}>
              <FormattedMessage
                id="pages.opsNodes.detail.metrics.title"
                defaultMessage="系统指标"
              />
            </Text>
            {node.cpu || node.memory ? (
              <Space orientation="vertical" size={16} style={{ width: '100%' }}>
                {/* CPU */}
                {node.cpu && (
                  <Card title="CPU" size="small">
                    <Space orientation="vertical" size={8} style={{ width: '100%' }}>
                      <div style={{ display: 'flex', justifyContent: 'space-between' }}>
                        <Text>
                          <FormattedMessage
                            id="pages.opsNodes.detail.metrics.usage"
                            defaultMessage="使用率"
                          />
                        </Text>
                        <Text strong>{node.cpu.usagePercent.toFixed(2)}%</Text>
                      </div>
                      <Progress
                        percent={Math.round(node.cpu.usagePercent * 100) / 100}
                        size="small"
                      />
                      <Descriptions column={2} size="small">
                        <Descriptions.Item
                          label={intl.formatMessage({
                            id: 'pages.opsNodes.detail.metrics.cores',
                            defaultMessage: '核心数',
                          })}
                        >
                          {node.cpu.cores}
                        </Descriptions.Item>
                        <Descriptions.Item
                          label={intl.formatMessage({
                            id: 'pages.opsNodes.detail.metrics.load',
                            defaultMessage: '负载 (1m/5m/15m)',
                          })}
                        >
                          {node.cpu.load1m?.toFixed(2)} / {node.cpu.load5m?.toFixed(2)} /{' '}
                          {node.cpu.load15m?.toFixed(2)}
                        </Descriptions.Item>
                      </Descriptions>
                    </Space>
                  </Card>
                )}

                {/* Memory */}
                {node.memory && (
                  <Card
                    title={intl.formatMessage({
                      id: 'pages.opsNodes.detail.metrics.memoryTitle',
                      defaultMessage: '内存',
                    })}
                    size="small"
                  >
                    <Space orientation="vertical" size={8} style={{ width: '100%' }}>
                      <div style={{ display: 'flex', justifyContent: 'space-between' }}>
                        <Text>
                          <FormattedMessage
                            id="pages.opsNodes.detail.metrics.usage"
                            defaultMessage="使用率"
                          />
                        </Text>
                        <Text strong>{node.memory.usagePercent.toFixed(2)}%</Text>
                      </div>
                      <Progress
                        percent={Math.round(node.memory.usagePercent * 100) / 100}
                        size="small"
                      />
                      <Descriptions column={2} size="small">
                        <Descriptions.Item
                          label={intl.formatMessage({
                            id: 'pages.opsNodes.detail.metrics.total',
                            defaultMessage: '总量',
                          })}
                        >
                          {formatBytes(node.memory.totalBytes)}
                        </Descriptions.Item>
                        <Descriptions.Item
                          label={intl.formatMessage({
                            id: 'pages.opsNodes.detail.metrics.used',
                            defaultMessage: '已用',
                          })}
                        >
                          {formatBytes(node.memory.usedBytes)}
                        </Descriptions.Item>
                        <Descriptions.Item
                          label={intl.formatMessage({
                            id: 'pages.opsNodes.detail.metrics.available',
                            defaultMessage: '可用',
                          })}
                        >
                          {formatBytes(node.memory.availableBytes)}
                        </Descriptions.Item>
                        <Descriptions.Item
                          label={intl.formatMessage({
                            id: 'pages.opsNodes.detail.metrics.swap',
                            defaultMessage: 'Swap 已用/总量',
                          })}
                        >
                          {formatBytes(node.memory.swapUsed)} / {formatBytes(node.memory.swapTotal)}
                        </Descriptions.Item>
                      </Descriptions>
                    </Space>
                  </Card>
                )}

                {/* Disk */}
                {node.disks && node.disks.length > 0 && (
                  <Card
                    title={intl.formatMessage({
                      id: 'pages.opsNodes.detail.metrics.diskTitle',
                      defaultMessage: '磁盘',
                    })}
                    size="small"
                  >
                    <Space orientation="vertical" size={12} style={{ width: '100%' }}>
                      {node.disks.map((disk, idx) => (
                        <div key={idx}>
                          <div
                            style={{
                              display: 'flex',
                              justifyContent: 'space-between',
                              marginBottom: 4,
                            }}
                          >
                            <Text>{disk.mountPoint}</Text>
                            <Text strong>{disk.usagePercent.toFixed(2)}%</Text>
                          </div>
                          <Progress
                            percent={Math.round(disk.usagePercent * 100) / 100}
                            size="small"
                          />
                          <Descriptions column={2} size="small" style={{ marginTop: 4 }}>
                            <Descriptions.Item
                              label={intl.formatMessage({
                                id: 'pages.opsNodes.detail.metrics.device',
                                defaultMessage: '设备',
                              })}
                            >
                              {disk.device || '-'}
                            </Descriptions.Item>
                            <Descriptions.Item
                              label={intl.formatMessage({
                                id: 'pages.opsNodes.detail.metrics.fsType',
                                defaultMessage: '文件系统',
                              })}
                            >
                              {disk.fsType || '-'}
                            </Descriptions.Item>
                            <Descriptions.Item
                              label={intl.formatMessage({
                                id: 'pages.opsNodes.detail.metrics.used',
                                defaultMessage: '已用',
                              })}
                            >
                              {formatBytes(disk.usedBytes)}
                            </Descriptions.Item>
                            <Descriptions.Item
                              label={intl.formatMessage({
                                id: 'pages.opsNodes.detail.metrics.available',
                                defaultMessage: '可用',
                              })}
                            >
                              {formatBytes(disk.availableBytes)}
                            </Descriptions.Item>
                            <Descriptions.Item
                              label={intl.formatMessage({
                                id: 'pages.opsNodes.detail.metrics.total',
                                defaultMessage: '总量',
                              })}
                            >
                              {formatBytes(disk.totalBytes)}
                            </Descriptions.Item>
                          </Descriptions>
                        </div>
                      ))}
                    </Space>
                  </Card>
                )}
              </Space>
            ) : (
              <Text type="secondary">
                <FormattedMessage
                  id="pages.opsNodes.detail.metrics.empty"
                  defaultMessage="暂无系统指标数据"
                />
              </Text>
            )}
          </div>

          <Divider />

          {/* Application logs (OPS-005): retrieved from agent tail reporting persisted to the DB, newest first */}
          <div>
            <Text strong style={{ fontSize: 16, display: 'block', marginBottom: 12 }}>
              <FormattedMessage id="pages.opsNodes.detail.logs.title" defaultMessage="应用日志" />
            </Text>
            {logsLoading ? (
              <div style={{ textAlign: 'center', padding: '12px 0' }}>
                <Spin size="small" />
              </div>
            ) : agentLogs.length > 0 ? (
              <Table
                size="small"
                rowKey={(r) => `${r.file}:${r.seq}`}
                pagination={{ pageSize: 10, showSizeChanger: false }}
                dataSource={agentLogs}
                columns={[
                  {
                    title: intl.formatMessage({
                      id: 'pages.opsNodes.detail.logs.time',
                      defaultMessage: '时间',
                    }),
                    dataIndex: 'receivedAt',
                    width: 170,
                    render: (v: string) => new Date(v).toLocaleString(),
                  },
                  {
                    title: intl.formatMessage({
                      id: 'pages.opsNodes.detail.logs.level',
                      defaultMessage: '级别',
                    }),
                    dataIndex: 'level',
                    width: 90,
                    render: (v: string) =>
                      v ? (
                        <Tag color={levelColor(v)}>{v.toUpperCase()}</Tag>
                      ) : (
                        <Text type="secondary">-</Text>
                      ),
                  },
                  {
                    title: intl.formatMessage({
                      id: 'pages.opsNodes.detail.logs.file',
                      defaultMessage: '文件',
                    }),
                    dataIndex: 'file',
                    width: 220,
                    ellipsis: true,
                  },
                  {
                    title: intl.formatMessage({
                      id: 'pages.opsNodes.detail.logs.message',
                      defaultMessage: '内容',
                    }),
                    dataIndex: 'message',
                    ellipsis: true,
                  },
                ]}
              />
            ) : (
              <Text type="secondary">
                <FormattedMessage
                  id="pages.opsNodes.detail.logs.empty"
                  defaultMessage="暂无应用日志（需配置 logFiles 并开启采集）"
                />
              </Text>
            )}
          </div>

          {/* Historical metric trend charts */}
          <div>
            <div
              style={{
                display: 'flex',
                justifyContent: 'space-between',
                alignItems: 'center',
                marginBottom: 16,
              }}
            >
              <Text strong style={{ fontSize: 16 }}>
                <FormattedMessage
                  id="pages.opsNodes.detail.trend.title"
                  defaultMessage="指标趋势"
                />
              </Text>
              <Space>
                {[
                  {
                    label: intl.formatMessage({
                      id: 'pages.opsNodes.detail.trend.range.fiveMinutes',
                      defaultMessage: '5分钟',
                    }),
                    value: 5,
                  },
                  {
                    label: intl.formatMessage({
                      id: 'pages.opsNodes.detail.trend.range.oneHour',
                      defaultMessage: '1小时',
                    }),
                    value: 60,
                  },
                  {
                    label: intl.formatMessage({
                      id: 'pages.opsNodes.detail.trend.range.sixHours',
                      defaultMessage: '6小时',
                    }),
                    value: 360,
                  },
                  {
                    label: intl.formatMessage({
                      id: 'pages.opsNodes.detail.trend.range.oneDay',
                      defaultMessage: '24小时',
                    }),
                    value: 1440,
                  },
                  {
                    label: intl.formatMessage({
                      id: 'pages.opsNodes.detail.trend.range.threeDays',
                      defaultMessage: '3天',
                    }),
                    value: 4320,
                  },
                  {
                    label: intl.formatMessage({
                      id: 'pages.opsNodes.detail.trend.range.sevenDays',
                      defaultMessage: '7天',
                    }),
                    value: 10080,
                  },
                ].map((range) => (
                  <Button
                    key={range.value}
                    size="small"
                    type={metricsMinutes === range.value ? 'primary' : 'default'}
                    // Only update the window state: metricsMinutes drives the loadMetricsHistory
                    // rebuild, and the useEffect auto-reloads with the new window's since/limit
                    // (avoiding a double request, since the old manual load's limit would be
                    // overwritten back to the default by the effect replay).
                    onClick={() => setMetricsMinutes(range.value)}
                  >
                    {range.label}
                  </Button>
                ))}
              </Space>
            </div>
            {metricsLoading ? (
              <div style={{ textAlign: 'center', padding: '20px 0' }}>
                <Spin size="small" />
              </div>
            ) : metricsHistory.length > 0 ? (
              <Space orientation="vertical" size={16} style={{ width: '100%' }}>
                {/* CPU trend chart */}
                <Card
                  title={intl.formatMessage({
                    id: 'pages.opsNodes.detail.trend.cpu',
                    defaultMessage: 'CPU 使用率趋势',
                  })}
                  size="small"
                >
                  <Line
                    data={metricsHistory.map((entry) => ({
                      time: new Date(entry.timestamp).toLocaleTimeString(),
                      value: Math.round((entry.cpu?.usagePercent ?? 0) * 100) / 100,
                    }))}
                    xField="time"
                    yField="value"
                    smooth
                    point={false}
                    height={200}
                    yAxis={{
                      min: 0,
                      max: 100,
                      label: { formatter: (v: number) => `${v}%` },
                    }}
                  />
                </Card>

                {/* Memory trend chart */}
                <Card
                  title={intl.formatMessage({
                    id: 'pages.opsNodes.detail.trend.memory',
                    defaultMessage: '内存使用率趋势',
                  })}
                  size="small"
                >
                  <Line
                    data={metricsHistory.map((entry) => ({
                      time: new Date(entry.timestamp).toLocaleTimeString(),
                      value: Math.round((entry.memory?.usagePercent ?? 0) * 100) / 100,
                    }))}
                    xField="time"
                    yField="value"
                    smooth
                    point={false}
                    height={200}
                    yAxis={{
                      min: 0,
                      max: 100,
                      label: { formatter: (v: number) => `${v}%` },
                    }}
                  />
                </Card>

                {/* Disk trend chart */}
                {metricsHistory[0]?.disks && metricsHistory[0].disks.length > 0 && (
                  <Card
                    title={intl.formatMessage({
                      id: 'pages.opsNodes.detail.trend.disk',
                      defaultMessage: '磁盘使用率趋势',
                    })}
                    size="small"
                  >
                    <Line
                      data={metricsHistory.flatMap((entry) =>
                        (entry.disks || []).map(
                          (disk: NonNullable<MetricsHistoryEntry['disks']>[number]) => ({
                            time: new Date(entry.timestamp).toLocaleTimeString(),
                            value: Math.round((disk.usagePercent ?? 0) * 100) / 100,
                            series: disk.mountPoint,
                          }),
                        ),
                      )}
                      xField="time"
                      yField="value"
                      seriesField="series"
                      smooth
                      point={false}
                      height={200}
                      yAxis={{
                        min: 0,
                        max: 100,
                        label: { formatter: (v: number) => `${v}%` },
                      }}
                    />
                  </Card>
                )}

                {/* Network TX/RX rate trend (OPS-010): per-interface TX/RX bytes per second */}
                {metricsHistory.some((e) => (e.networks || []).length > 0) && (
                  <Card
                    title={intl.formatMessage({
                      id: 'pages.opsNodes.detail.trend.network',
                      defaultMessage: '网络收发速率趋势',
                    })}
                    size="small"
                  >
                    <Line
                      data={metricsHistory.flatMap((entry) => {
                        const t = new Date(entry.timestamp).toLocaleTimeString();
                        return (entry.networks || []).flatMap((n) => [
                          { time: t, value: n.bytesSentRate, series: `${n.interface} TX` },
                          { time: t, value: n.bytesRecvRate, series: `${n.interface} RX` },
                        ]);
                      })}
                      xField="time"
                      yField="value"
                      seriesField="series"
                      smooth
                      point={false}
                      height={200}
                      yAxis={{
                        min: 0,
                        label: { formatter: (v: number) => `${formatBytes(v)}/s` },
                      }}
                    />
                  </Card>
                )}

                {/* Process list (OPS-010): top-N processes from the latest report (name/pid/memory/listening ports) */}
                {metricsHistory[0]?.processes && metricsHistory[0].processes.length > 0 && (
                  <Card
                    title={intl.formatMessage({
                      id: 'pages.opsNodes.detail.trend.processes',
                      defaultMessage: '进程清单',
                    })}
                    size="small"
                  >
                    <Table
                      size="small"
                      rowKey="pid"
                      pagination={false}
                      dataSource={metricsHistory[0].processes}
                      columns={[
                        {
                          title: intl.formatMessage({
                            id: 'pages.opsNodes.detail.process.pid',
                            defaultMessage: 'PID',
                          }),
                          dataIndex: 'pid',
                          width: 80,
                        },
                        {
                          title: intl.formatMessage({
                            id: 'pages.opsNodes.detail.process.name',
                            defaultMessage: '名称',
                          }),
                          dataIndex: 'name',
                        },
                        {
                          title: intl.formatMessage({
                            id: 'pages.opsNodes.detail.process.memory',
                            defaultMessage: '内存',
                          }),
                          dataIndex: 'memoryBytes',
                          width: 110,
                          render: (v: number) => formatBytes(v),
                        },
                        {
                          title: intl.formatMessage({
                            id: 'pages.opsNodes.detail.process.cpu',
                            defaultMessage: 'CPU%',
                          }),
                          dataIndex: 'cpuPercent',
                          width: 90,
                          render: (v?: number) =>
                            v === undefined || v === null ? '-' : `${v.toFixed(1)}%`,
                        },
                        {
                          title: intl.formatMessage({
                            id: 'pages.opsNodes.detail.process.ports',
                            defaultMessage: '监听端口',
                          }),
                          dataIndex: 'listeningPorts',
                          render: (ports?: number[]) =>
                            ports && ports.length > 0 ? (
                              <Space size={4} wrap>
                                {ports.map((p) => (
                                  <Tag key={p} color="blue">
                                    {p}
                                  </Tag>
                                ))}
                              </Space>
                            ) : (
                              <Text type="secondary">-</Text>
                            ),
                        },
                      ]}
                    />
                  </Card>
                )}

                {/* Port list (OPS-010): all-node listening ports from the latest report */}
                {metricsHistory[0]?.ports && metricsHistory[0].ports.length > 0 && (
                  <Card
                    title={intl.formatMessage({
                      id: 'pages.opsNodes.detail.trend.ports',
                      defaultMessage: '端口列表',
                    })}
                    size="small"
                  >
                    <Table
                      size="small"
                      rowKey={(r) => `${r.protocol}:${r.port}`}
                      pagination={false}
                      dataSource={metricsHistory[0].ports}
                      columns={[
                        {
                          title: intl.formatMessage({
                            id: 'pages.opsNodes.detail.port.number',
                            defaultMessage: '端口',
                          }),
                          dataIndex: 'port',
                          width: 100,
                        },
                        {
                          title: intl.formatMessage({
                            id: 'pages.opsNodes.detail.port.protocol',
                            defaultMessage: '协议',
                          }),
                          dataIndex: 'protocol',
                          width: 90,
                        },
                        {
                          title: intl.formatMessage({
                            id: 'pages.opsNodes.detail.port.pid',
                            defaultMessage: 'PID',
                          }),
                          dataIndex: 'pid',
                          width: 80,
                        },
                        {
                          title: intl.formatMessage({
                            id: 'pages.opsNodes.detail.port.process',
                            defaultMessage: '进程',
                          }),
                          dataIndex: 'processName',
                        },
                        {
                          title: intl.formatMessage({
                            id: 'pages.opsNodes.detail.port.state',
                            defaultMessage: '状态',
                          }),
                          dataIndex: 'state',
                          width: 100,
                        },
                      ]}
                    />
                  </Card>
                )}
              </Space>
            ) : (
              <Text type="secondary">
                <FormattedMessage
                  id="pages.opsNodes.detail.trend.empty"
                  defaultMessage="暂无历史数据"
                />
              </Text>
            )}
          </div>

          <Divider />

          {/* Actions */}
          <Space>
            <Button onClick={() => onDrain(node.agentId)} danger>
              <FormattedMessage id="pages.opsNodes.detail.action.drain" defaultMessage="下线节点" />
            </Button>
            <Button onClick={() => onUndrain(node.agentId)}>
              <FormattedMessage
                id="pages.opsNodes.detail.action.undrain"
                defaultMessage="恢复节点"
              />
            </Button>
            <Button onClick={() => onRestart(node.agentId)}>
              <FormattedMessage
                id="pages.opsNodes.detail.action.restart"
                defaultMessage="重启节点"
              />
            </Button>
          </Space>
        </Space>
      )}
    </Drawer>
  );
}
