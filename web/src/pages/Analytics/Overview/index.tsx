import React, { useEffect, useState, useCallback } from 'react';
import { Button, Card, Space, Row, Col, Divider } from 'antd';
import { PageContainer, StatisticCard } from '@ant-design/pro-components';
import { FormattedMessage, useIntl } from '@umijs/max';
import { useThemeAccent } from '@/hooks/useThemePref';
import { exportToXLSX } from '@/utils/export';
import { fetchAnalyticsOverview } from '@/services/api/analytics';
import type {
  AnalyticsCurrencyAmount,
  AnalyticsPeakOnlineMeta,
  AnalyticsRetentionMetric,
  CoreMetricSourceMeta,
} from '@/services/api/analytics';
import { getScope } from '@/stores/scope';
import AnalyticsContextBar from '../queryContext';

interface OverviewData {
  dau?: number;
  wau?: number | null;
  mau?: number;
  newUsers?: number;
  registeredTotal?: number | null;
  peakOnline?: number;
  revenue?: number;
  d1?: number | null;
  d7?: number | null;
  d30?: number | null;
  // DATA-027: raw retention figures with ok/pending/no_source status, so the
  // page can label an immature or absent metric instead of showing a fake 0.
  retention?: {
    d1?: AnalyticsRetentionMetric | null;
    d7?: AnalyticsRetentionMetric | null;
    d30?: AnalyticsRetentionMetric | null;
  };
  peakOnlineMeta?: AnalyticsPeakOnlineMeta | null;
  payRate?: number | null;
  arpu?: number;
  arppu?: number;
  // DATA-004: revenue's currency dimension. "single" => a combined total is
  // valid; "mixed" => the backend withholds revenue/arpu/arppu and
  // revenueByCurrency is the only valid view; "none" => no revenue rows.
  currencyState?: string;
  currency?: string;
  revenueByCurrency?: AnalyticsCurrencyAmount[];
  // DATA-002/D9: per metric group source declaration ("activity" /
  // "newUsers" / "payments"). The page shows it instead of letting a
  // relational mirror look like a warehouse aggregate.
  sources?: Record<string, CoreMetricSourceMeta>;
  series?: {
    newUsers?: [string | number, number][];
    peakOnline?: [string | number, number][];
    revenue?: [string | number, number][];
    // Per-currency revenue time series, split so amounts of different
    // currencies are never drawn as one combined line.
    revenueSeriesByCurrency?: Array<{ currency: string; points: [string, number][] }>;
  };
}

export default function AnalyticsOverviewPage() {
  const intl = useIntl();
  const accent = useThemeAccent();
  const [loading, setLoading] = useState(false);
  const [data, setData] = useState<OverviewData>({});

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const r = await fetchAnalyticsOverview({});
      setData(r || {});
    } finally {
      setLoading(false);
    }
  }, []);
  useEffect(() => {
    load();
  }, [load]);

  const exportExcel = async () => {
    // Sheet 1: summary; Sheet 2: series (new_users/peak_online/revenue)
    const summary = [
      ['metric', 'value'],
      ['dau', data?.dau || 0],
      ['wau', data?.wau ?? ''],
      ['mau', data?.mau || 0],
      ['new_users', data?.newUsers || 0],
      ['registered_total', data?.registeredTotal ?? ''],
      ['retention_d1', data?.d1 ?? ''],
      ['retention_d7', data?.d7 ?? ''],
      ['retention_d30', data?.d30 ?? ''],
      ['pay_rate', data?.payRate ?? ''],
      ['arpu', revenueMixed ? '' : data?.arpu || 0],
      ['arppu', revenueMixed ? '' : data?.arppu || 0],
      ['revenue', revenueMixed ? '' : data?.revenue || 0],
      // One column per currency on a mixed window: the breakdown, never a
      // combined total.
      ...(data?.revenueByCurrency || []).map((row) => [
        `revenue_${row.currency || 'unknown'}`,
        row.revenue,
      ]),
    ];
    const ser = data?.series || {};
    const seriesRows = [['time', 'new_users', 'peak_online', 'revenue_cents']];
    const len = Math.max(
      ser?.newUsers?.length || 0,
      ser?.peakOnline?.length || 0,
      ser?.revenue?.length || 0,
    );
    for (let i = 0; i < len; i++) {
      const t =
        ser?.newUsers?.[i]?.[0] || ser?.peakOnline?.[i]?.[0] || ser?.revenue?.[i]?.[0] || '';
      const nu = ser?.newUsers?.[i]?.[1] ?? '';
      const po = ser?.peakOnline?.[i]?.[1] ?? '';
      const rv = ser?.revenue?.[i]?.[1] ?? '';
      seriesRows.push([String(t), String(nu), String(po), String(rv)]);
    }
    await exportToXLSX('overview.csv', [
      { sheet: 'summary', rows: summary },
      { sheet: 'series', rows: seriesRows },
    ]);
  };

  // A retention card renders its number only when the backend actually
  // computed it (status ok, real zero included); an immature window shows
  // Not yet mature, and an absent source keeps the '-' placeholder (DATA-027).
  const retentionView = (
    metric?: AnalyticsRetentionMetric | null,
  ): { value: number | string; suffix: string } => {
    if (metric && metric.status === 'ok' && metric.value != null) {
      return { value: metric.value, suffix: '%' };
    }
    if (metric && metric.status === 'pending') {
      return {
        value: intl.formatMessage({
          id: 'pages.analyticsOverview.retention.pending',
          defaultMessage: '待成熟',
        }),
        suffix: '',
      };
    }
    return { value: '-', suffix: '' };
  };
  const d1View = retentionView(data?.retention?.d1);
  const d7View = retentionView(data?.retention?.d7);
  const d30View = retentionView(data?.retention?.d30);

  // DATA-004: on a mixed-currency window the money figures are withheld
  // (revenue/arpu/arppu are 0) — render a placeholder plus the per-currency
  // breakdown instead of a false combined total.
  const revenueMixed = data?.currencyState === 'mixed';
  const currencyLabel = data?.currency || '';
  const revenueBreakdownText = (data?.revenueByCurrency || [])
    .map((row) => `${row.currency || '-'} ${row.revenue}`)
    .join(' · ');

  // DATA-028: disclose the peak series' sampling granularity and covered day
  // range next to the chart, so gaps are visible instead of reading as zeros.
  const formatGranularity = (seconds?: number): string => {
    if (!seconds || seconds <= 0) return '1m';
    if (seconds % 3600 === 0) return `${seconds / 3600}h`;
    if (seconds % 60 === 0) return `${seconds / 60}m`;
    return `${seconds}s`;
  };
  const peakMeta = data?.peakOnlineMeta;

  // DATA-007: one disclosure strip for the whole page. Every field comes from
  // the payload — the business timezone and the "where is this from" lines
  // belong to the backend (D9), not to the page's guesswork.
  const scope = getScope();
  const activitySource = data?.sources?.activity;
  const trendDates = (data?.series?.newUsers || [])
    // `point[0] || ''` would drop a legitimate 0 timestamp; only a missing
    // value is missing.
    .map((point) => (point[0] == null ? '' : String(point[0])))
    .filter(Boolean);
  const unitText = revenueMixed
    ? intl.formatMessage({
        id: 'pages.analyticsOverview.unit.mixed',
        defaultMessage: '人 · % · 金额（多币种）',
      })
    : intl.formatMessage(
        {
          id: 'pages.analyticsOverview.unit.single',
          defaultMessage: '人 · % · 金额（{currency}）',
        },
        { currency: currencyLabel || '未声明' },
      );
  const overviewNotes: string[] = [];
  if (revenueMixed) {
    overviewNotes.push(
      intl.formatMessage({
        id: 'pages.analyticsOverview.note.mixedCurrency',
        defaultMessage: '混合币种：不提供合并收入总额，收入按币种分列',
      }),
    );
  }
  if (peakMeta) {
    overviewNotes.push(
      intl.formatMessage(
        {
          id: 'pages.analyticsOverview.spark.peakOnlineCoverage',
          defaultMessage: '{timezone} · {granularity} 采样 · {covered}/{total} 天',
        },
        {
          timezone: peakMeta.timezone || 'UTC',
          granularity: formatGranularity(peakMeta.granularitySeconds),
          covered: peakMeta.coveredDays ?? 0,
          total: peakMeta.totalDays ?? 0,
        },
      ),
    );
  }

  const Spark: React.FC<{ data?: [string | number, number][] }> = ({ data }) => {
    const w = 300,
      h = 60,
      p = 4;
    const pts = (data || []).map((d) => [Number(d[0]), Number(d[1])]);
    if (pts.length === 0) return <div style={{ height: h }} />;
    const xs = pts.map((p) => p[0]);
    const ys = pts.map((p) => p[1]);
    const x0 = Math.min(...xs),
      x1 = Math.max(...xs),
      y0 = Math.min(...ys),
      y1 = Math.max(...ys);
    const sx = (x: number) => (x1 === x0 ? p : p + ((w - 2 * p) * (x - x0)) / (x1 - x0));
    const sy = (y: number) => (y1 === y0 ? h - p : h - (p + ((h - 2 * p) * (y - y0)) / (y1 - y0)));
    const d = pts.map((pt, i) => `${i ? 'L' : 'M'}${sx(pt[0])},${sy(pt[1])}`).join(' ');
    return (
      <svg width={w} height={h} style={{ display: 'block' }}>
        <path d={d} fill="none" stroke={accent} strokeWidth={2} />
      </svg>
    );
  };

  return (
    <PageContainer
      extra={[
        <Button key="export" onClick={() => void exportExcel()}>
          <FormattedMessage id="pages.analyticsOverview.button.export" defaultMessage="导出" />
        </Button>,
      ]}
    >
      <Card
        title={intl.formatMessage({
          id: 'pages.analyticsOverview.title',
          defaultMessage: '概览 KPI',
        })}
      >
        <Space orientation="vertical" size={16} style={{ width: '100%' }}>
          <AnalyticsContextBar
            ctx={{
              gameId: scope.gameId,
              env: scope.env,
              from: trendDates[0],
              to: trendDates[trendDates.length - 1],
              timezone: activitySource?.timezone || peakMeta?.timezone,
              unit: unitText,
              state: activitySource?.state,
              notes: overviewNotes,
            }}
            provenance={[activitySource, data?.sources?.newUsers, data?.sources?.payments]}
          />
          <Row gutter={[16, 16]}>
            <Col span={4}>
              <StatisticCard
                loading={loading}
                statistic={{ title: 'DAU', value: data?.dau || 0 }}
              />
            </Col>
            <Col span={4}>
              <StatisticCard
                loading={loading}
                statistic={{ title: 'WAU', value: data?.wau ?? '-' }}
              />
            </Col>
            <Col span={4}>
              <StatisticCard
                loading={loading}
                statistic={{ title: 'MAU', value: data?.mau || 0 }}
              />
            </Col>
            <Col span={4}>
              <StatisticCard
                loading={loading}
                statistic={{
                  title: intl.formatMessage({
                    id: 'pages.analyticsOverview.stat.newUsers',
                    defaultMessage: '新增',
                  }),
                  value: data?.newUsers || 0,
                }}
              />
            </Col>
            <Col span={4}>
              <StatisticCard
                loading={loading}
                statistic={{
                  title: intl.formatMessage({
                    id: 'pages.analyticsOverview.stat.registeredTotal',
                    defaultMessage: '注册用户总数',
                  }),
                  value: data?.registeredTotal ?? '-',
                }}
              />
            </Col>
            <Col span={4}>
              <StatisticCard
                loading={loading}
                statistic={{
                  title: intl.formatMessage({
                    id: 'pages.analyticsOverview.stat.revenue',
                    defaultMessage: '收入',
                  }),
                  // DATA-004: no combined number exists on a mixed window;
                  // the per-currency breakdown is shown instead.
                  value: revenueMixed ? '-' : data?.revenue || 0,
                  suffix: revenueMixed ? '' : currencyLabel,
                  description: revenueMixed ? revenueBreakdownText : undefined,
                }}
              />
            </Col>
          </Row>
          <Row gutter={[16, 16]}>
            <Col span={8}>
              <StatisticCard
                loading={loading}
                statistic={{
                  title: intl.formatMessage({
                    id: 'pages.analyticsOverview.stat.payRate',
                    defaultMessage: '付费率',
                  }),
                  suffix: '%',
                  value: data?.payRate ?? '-',
                }}
              />
            </Col>
            <Col span={8}>
              <StatisticCard
                loading={loading}
                statistic={{ title: 'ARPU', value: revenueMixed ? '-' : data?.arpu || 0 }}
              />
            </Col>
            <Col span={8}>
              <StatisticCard
                loading={loading}
                statistic={{ title: 'ARPPU', value: revenueMixed ? '-' : data?.arppu || 0 }}
              />
            </Col>
          </Row>
          <Divider />
          <Row gutter={[16, 16]}>
            <Col span={8}>
              <StatisticCard
                loading={loading}
                statistic={{
                  title: intl.formatMessage({
                    id: 'pages.analyticsOverview.stat.retentionD1',
                    defaultMessage: 'D1 留存',
                  }),
                  value: d1View.value,
                  suffix: d1View.suffix,
                }}
              />
            </Col>
            <Col span={8}>
              <StatisticCard
                loading={loading}
                statistic={{
                  title: intl.formatMessage({
                    id: 'pages.analyticsOverview.stat.retentionD7',
                    defaultMessage: 'D7 留存',
                  }),
                  value: d7View.value,
                  suffix: d7View.suffix,
                }}
              />
            </Col>
            <Col span={8}>
              <StatisticCard
                loading={loading}
                statistic={{
                  title: intl.formatMessage({
                    id: 'pages.analyticsOverview.stat.retentionD30',
                    defaultMessage: 'D30 留存',
                  }),
                  value: d30View.value,
                  suffix: d30View.suffix,
                }}
              />
            </Col>
          </Row>
          <Divider />
          <Row gutter={[16, 16]}>
            <Col span={8}>
              <Card
                size="small"
                title={intl.formatMessage({
                  id: 'pages.analyticsOverview.spark.dailyNewUsers',
                  defaultMessage: '每日新增（曲线）',
                })}
              >
                <Spark data={data?.series?.newUsers || []} />
              </Card>
            </Col>
            <Col span={8}>
              <Card
                size="small"
                title={intl.formatMessage({
                  id: 'pages.analyticsOverview.spark.dailyPeakOnline',
                  defaultMessage: '每日峰值在线（曲线）',
                })}
              >
                <Spark data={data?.series?.peakOnline || []} />
                {peakMeta ? (
                  <div style={{ color: 'rgba(128,128,128,0.9)', fontSize: 12, marginTop: 4 }}>
                    {intl.formatMessage(
                      {
                        id: 'pages.analyticsOverview.spark.peakOnlineCoverage',
                        defaultMessage: '{timezone} · {granularity} 采样 · {covered}/{total} 天',
                      },
                      {
                        timezone: peakMeta.timezone || 'UTC',
                        granularity: formatGranularity(peakMeta.granularitySeconds),
                        covered: peakMeta.coveredDays ?? 0,
                        total: peakMeta.totalDays ?? 0,
                      },
                    )}
                  </div>
                ) : null}
              </Card>
            </Col>
            <Col span={8}>
              <Card
                size="small"
                title={intl.formatMessage({
                  id: 'pages.analyticsOverview.spark.dailyRevenue',
                  defaultMessage: '每日收入（曲线）',
                })}
              >
                <Spark data={data?.series?.revenue || []} />
              </Card>
            </Col>
          </Row>
        </Space>
      </Card>
    </PageContainer>
  );
}
