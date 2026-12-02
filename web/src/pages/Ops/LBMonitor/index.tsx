import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { App, Card, Empty, Progress, Select, Space, Spin, Statistic, Typography } from 'antd';
import { PageContainer } from '@ant-design/pro-components';
import { useIntl } from '@umijs/max';
import { Line } from '@ant-design/charts';
import {
  fetchClusterInfo,
  listOpsNodes,
  type ClusterLbStatsInfo,
  type OpsNode,
} from '@/services/api/ops';
import { queryLbStats } from '@/services/api/lbStats';
import { extractErrorMessage } from '@/utils/errors';

const { Text, Paragraph } = Typography;

// Core LB monitoring metrics (ready-made PromQL, docs/operations/load-balancing.md "LB monitoring")
const QUERIES = {
  // The dimension label of haproxy's built-in metrics (:8404) is proxy (not backend)
  backendSessions: 'sum by (proxy) (haproxy_backend_current_sessions)',
  serverStatus: 'haproxy_server_status',
  errors: 'sum by (proxy) (rate(haproxy_backend_errors_total[5m]))',
} as const;

type SeriesPoint = { ts: number; time: string; value: number; backend: string };

function toSeries(
  rows: { metric: Record<string, string>; value: [number, string] }[],
  labelKey: string,
): SeriesPoint[] {
  return rows.map((r) => ({
    // Evaluation timestamp (seconds) returned by the Prometheus instant query — must not be
    // faked with "now", or the whole batch of points shares a single x value
    ts: (r.value?.[0] ?? Math.floor(Date.now() / 1000)) * 1000,
    time: new Date((r.value?.[0] ?? Math.floor(Date.now() / 1000)) * 1000).toLocaleTimeString(),
    value: Number(r.value[1]) || 0,
    // The fallback chain covers exporter label variants; only classify as unknown when all are missing
    backend:
      r.metric[labelKey] || r.metric.proxy || r.metric.backend || r.metric.instance || 'unknown',
  }));
}

// Session trend buffer window: an instant query returns only one sample each time, so rendering
// directly yields a single x value (points of multiple backends stacked vertically = one vertical
// line). Historical samples are appended per backend and kept for the last 10 minutes to form a
// real time-trend line.
const HISTORY_WINDOW_MS = 10 * 60 * 1000;

/**
 * Ownership ratio (0-100, for use with Progress).
 *
 * Semantics: agents in the ownership table / LB backends, clamped to 100%.
 * - With no agents (nodes empty) it is 0, not NaN (0/0);
 * - With no backends the denominator is 1 to avoid division by zero;
 * - With agents but no backends the clamp still applies, landing in 0-100 instead of Infinity/NaN.
 *
 * Exported separately so unit tests can pin the boundaries directly (docs/BUGS.md BUG-003).
 */
export function ownershipRatioPercent(nodes: OpsNode[], backends: string[]): number {
  if (nodes.length === 0) return 0;
  const ratio = Math.min(nodes.length / Math.max(backends.length, 1), 1);
  return Math.round(ratio * 100);
}

function appendHistory(history: SeriesPoint[], samples: SeriesPoint[]): SeriesPoint[] {
  const cutoff = Date.now() - HISTORY_WINDOW_MS;
  const seen = new Map<string, SeriesPoint>();
  for (const p of [...history, ...samples]) {
    if (p.ts < cutoff) continue;
    // Deduplicate samples of the same backend at the same instant (keep the newest on polling overlap)
    seen.set(`${p.backend}|${p.ts}`, p);
  }
  return Array.from(seen.values()).sort(
    (a, b) => a.ts - b.ts || a.backend.localeCompare(b.backend),
  );
}

export default function LBMonitor() {
  const { message } = App.useApp();
  const intl = useIntl();
  // Under test mocks useIntl returns a new reference on every render; putting it directly into
  // useCallback deps would rebuild the request effect endlessly. Forwarding through a ref keeps
  // the callback deps stable while still reading the latest instance at execution time
  const intlRef = useRef(intl);
  intlRef.current = intl;
  const [loading, setLoading] = useState(true);
  const [lbStats, setLbStats] = useState<ClusterLbStatsInfo | null>(null);
  // Set when Prometheus is not configured: polling stops entirely (zero background requests),
  // leaving only the empty-state note. The polling/visibility callbacks read the ref rather than
  // closure state — the effect registers only once on mount, closure state would forever be the
  // initial false, and after disabling the callbacks would still fire probes (a past defect)
  const [disabled, setDisabled] = useState(false);
  const disabledRef = useRef(false);
  const [nodes, setNodes] = useState<OpsNode[]>([]);
  const [sessionsData, setSessionsData] = useState<SeriesPoint[]>([]);
  const [unhealthy, setUnhealthy] = useState<string[]>([]);
  const [backend, setBackend] = useState<string>('all');

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const info = await fetchClusterInfo();
      setLbStats(info.lbStats ?? null);
      if (!info.lbStats?.enabled) {
        // Prometheus not configured: no further LB queries; the polling loop stops per the
        // disabledRef flag (keeping only this single toggle probe)
        setLoading(false);
        setDisabled(true);
        disabledRef.current = true;
        return;
      }
      const [sessions, status] = await Promise.all([
        queryLbStats({ query: QUERIES.backendSessions }),
        queryLbStats({ query: QUERIES.serverStatus }),
      ]);
      setSessionsData((prev) =>
        appendHistory(prev, toSeries(sessions.data?.result || [], 'proxy')),
      );
      // haproxy_server_status is a per-state metric family (one row per server x UP/DOWN/MAINT/
      // DRAIN/NOLB) — only the state="UP" row's value matters: 1 = healthy, anything else = unhealthy
      const down = (status.data?.result || [])
        .filter((r) => r.metric.state === 'UP' && Number(r.value[1]) !== 1)
        .map((r) => (r.metric.server || r.metric.instance || 'unknown').replace(/^.*\//, ''));
      setUnhealthy(down);
    } catch (error) {
      message.error(
        extractErrorMessage(
          error,
          intlRef.current.formatMessage({
            id: 'pages.opsLBMonitor.error.loadFailed',
            defaultMessage: '加载 LB 监控失败',
          }),
        ),
      );
    } finally {
      setLoading(false);
    }
  }, [message]);

  const loadNodes = useCallback(async () => {
    try {
      const r = await listOpsNodes();
      setNodes(r.nodes || []);
    } catch {
      /* A nodes-only failure does not interrupt the LB charts */
    }
  }, []);

  useEffect(() => {
    // Fetch immediately on first entry; the ownership count (nodes) does not change with LB status, fetch only once
    void load();
    void loadNodes();
    // LB status is weakly real-time: 30s polling suffices; skip the round when the tab is hidden (zero background requests)
    const t = setInterval(() => {
      if (!disabledRef.current && !document.hidden) {
        void load();
      }
    }, 30_000);
    const onVisible = () => {
      if (!disabledRef.current && !document.hidden) void load();
    };
    document.addEventListener('visibilitychange', onVisible);
    return () => {
      clearInterval(t);
      document.removeEventListener('visibilitychange', onVisible);
    };
  }, [load]);

  const filteredSeries = useMemo(
    () => (backend === 'all' ? sessionsData : sessionsData.filter((p) => p.backend === backend)),
    [backend, sessionsData],
  );

  const backends = useMemo(
    () => Array.from(new Set(sessionsData.map((p) => p.backend))),
    [sessionsData],
  );

  // The stat cards look only at the latest snapshot round, not double-counting buffered historical samples
  const latestSnapshot = useMemo(() => {
    if (!sessionsData.length) return [] as SeriesPoint[];
    const maxTs = Math.max(...sessionsData.map((p) => p.ts));
    return sessionsData.filter((p) => p.ts === maxTs);
  }, [sessionsData]);

  if (!loading && !lbStats?.enabled) {
    return (
      <PageContainer>
        <Card>
          <Empty
            description={intl.formatMessage({
              id: 'pages.opsLBMonitor.empty.noPrometheus',
              defaultMessage: '未配置 Prometheus（ops.lbPrometheusUrl），LB 监控不可用',
            })}
          />
        </Card>
      </PageContainer>
    );
  }

  return (
    <PageContainer
      extra={
        <Text type="secondary">
          {intl.formatMessage({
            id: 'pages.opsLBMonitor.header.pipeline',
            defaultMessage:
              'LB 监控（Prometheus 管道：haproxy exporter → prometheus → 平台代理） · 30s 自动刷新',
          })}
        </Text>
      }
    >
      <Spin spinning={loading}>
        <Space orientation="vertical" style={{ width: '100%' }} size={12}>
          <Card size="small">
            <Space size={32} wrap>
              <Statistic
                title={intl.formatMessage({
                  id: 'pages.opsLBMonitor.statistic.backendTotal',
                  defaultMessage: '后端总数',
                })}
                value={backends.length}
              />
              <Statistic
                title={intl.formatMessage({
                  id: 'pages.opsLBMonitor.statistic.unhealthyBackends',
                  defaultMessage: '不健康后端',
                })}
                value={unhealthy.length}
                styles={{ content: { color: unhealthy.length ? '#cf1322' : '#3f8600' } }}
              />
              <Statistic
                title={intl.formatMessage({
                  id: 'pages.opsLBMonitor.statistic.agentNodes',
                  defaultMessage: 'agent 节点（归属表）',
                })}
                value={nodes.length}
              />
              <Statistic
                title={intl.formatMessage({
                  id: 'pages.opsLBMonitor.statistic.totalSessions',
                  defaultMessage: 'LB 会话总数',
                })}
                value={latestSnapshot.reduce((s, p) => s + p.value, 0)}
              />
            </Space>
          </Card>

          {unhealthy.length > 0 && (
            <Card size="small" style={{ borderColor: '#ffa39e' }}>
              <Paragraph type="danger" style={{ margin: 0 }}>
                {intl.formatMessage(
                  {
                    id: 'pages.opsLBMonitor.alert.unhealthyBackends',
                    defaultMessage:
                      '不健康后端：{backends}——TCP 会话可能仍在（半开），注意与 /ops/nodes 的归属状态对账。',
                  },
                  { backends: unhealthy.join('、') },
                )}
              </Paragraph>
            </Card>
          )}

          <Card
            size="small"
            title={intl.formatMessage({
              id: 'pages.opsLBMonitor.card.sessionsByBackend',
              defaultMessage: '各后端会话分布（current_sessions）',
            })}
            extra={
              <Select
                size="small"
                style={{ width: 200 }}
                value={backend}
                onChange={setBackend}
                options={[
                  {
                    label: intl.formatMessage({
                      id: 'pages.opsLBMonitor.filter.allBackends',
                      defaultMessage: '全部后端',
                    }),
                    value: 'all',
                  },
                  ...backends.map((b) => ({ label: b, value: b })),
                ]}
              />
            }
          >
            {filteredSeries.length === 0 ? (
              <Empty
                description={intl.formatMessage({
                  id: 'pages.opsLBMonitor.empty.noSeriesData',
                  defaultMessage: '暂无数据（确认 prometheus 已抓取 haproxy /metrics）',
                })}
              />
            ) : (
              <Line
                height={280}
                data={filteredSeries}
                xField="time"
                yField="value"
                colorField="backend"
                xAxis={{ label: { autoRotate: true } }}
              />
            )}
          </Card>

          <Card
            size="small"
            title={intl.formatMessage({
              id: 'pages.opsLBMonitor.card.reconciliation',
              defaultMessage: '归属 vs LB 对账（僵尸探测）',
            })}
          >
            <Text type="secondary">
              {intl.formatMessage({
                id: 'pages.opsLBMonitor.card.reconciliationHint',
                defaultMessage:
                  '归属表 agent 数与 LB 会话数长期不一致（连接在、心跳停）= 半开连接信号， 结合 /ops/nodes 的「agent 自报」列定位。',
              })}
            </Text>
            <div style={{ marginTop: 12, textAlign: 'center' }}>
              {/* The ownership ratio is rendered with Progress(dashboard) instead of @ant-design/charts' Gauge.
                  Reason (docs/BUGS.md BUG-003, reproduced locally): @ant-design/plots 2.6.8's gauge
                  adaptor rewrites `data: percent` into `data: { value: percent }`
                  (measured adaptor output is always {"value":0.5}), while @antv/g2 5.4.8's Gauge mark
                  only accepts number or {target,total,percent,name,thresholds}
                  (see the @antv/g2 GaugeData type and the destructuring in getGaugeData/dataTransform).
                  `{value}` is not among them, so target/total/percent are all destructured to undefined,
                  and the y channel degenerates to undefined/NaN — the percentage is silently dropped,
                  the needle never moves, and the reading is blank.
                  Neither option needs the canvas dependency, so we switch directly to antd Progress. */}
              <Progress
                type="dashboard"
                percent={ownershipRatioPercent(nodes, backends)}
                size={160}
              />
              <div style={{ marginTop: 4 }}>
                {intl.formatMessage(
                  {
                    id: 'pages.opsLBMonitor.gauge.ownershipRatio',
                    defaultMessage: '归属 {nodes} / LB 后端 {backends}',
                  },
                  { nodes: nodes.length, backends: backends.length },
                )}
              </div>
            </div>
          </Card>
        </Space>
      </Spin>
    </PageContainer>
  );
}
