import React, { useCallback, useEffect, useState } from 'react';
import { Alert, Button, Card, Col, Row, Space, Tag, Tooltip } from 'antd';
import { PageContainer } from '@ant-design/pro-components';
import { Line, Column } from '@ant-design/charts';
import { useIntl } from '@umijs/max';
import {
  fetchWarehouseDAU,
  fetchWarehouseOnline,
  fetchWarehouseRevenue,
} from '@/services/api/analytics';
import type { CoreMetricSourceMeta } from '@/services/api/analytics';
import { freshnessLabel, metricStateKind, metricStateTone } from '../metricState';

type WarehouseStatus = 'loading' | 'ready' | 'disabled' | 'error';

type DAUSeries = Array<{ date: string; value: number; type: string }>;
type OnlineSeries = Array<{ minute: string; value: number }>;
// DATA-004: one bar series per currency; amounts of different currencies are
// plotted side by side, never stacked into one total.
type RevenueSeries = Array<{ date: string; value: number; type: string }>;

export default function AnalyticsWarehousePage() {
  const intl = useIntl();
  const [status, setStatus] = useState<WarehouseStatus>('loading');
  const [dau, setDau] = useState<DAUSeries>([]);
  const [online, setOnline] = useState<OnlineSeries>([]);
  const [revenue, setRevenue] = useState<RevenueSeries>([]);
  // DATA-007: each warehouse metric reports its own source meta (authoritative
  // table, business timezone, approximation, state and freshness). Keeping them
  // per metric lets each chart disclose why it has no data instead of drawing
  // an empty axis that reads like "everything is zero".
  const [metas, setMetas] = useState<{
    dau?: CoreMetricSourceMeta;
    online?: CoreMetricSourceMeta;
    revenue?: CoreMetricSourceMeta;
  }>({});

  const load = useCallback(async () => {
    setStatus('loading');
    try {
      const [d, o, r] = await Promise.all([
        fetchWarehouseDAU({ days: 14 }),
        fetchWarehouseOnline({ minutes: 60 }),
        fetchWarehouseRevenue({ days: 14 }),
      ]);
      setDau(
        (d?.points || []).flatMap((p) => [
          { date: p.date, value: Number(p.dau || 0), type: 'DAU' },
          {
            date: p.date,
            value: Number(p.newUsers || 0),
            type: intl.formatMessage({
              id: 'pages.analytics.warehouse.series.newUsers',
              defaultMessage: '新增',
            }),
          },
        ]),
      );
      setOnline(
        (o?.points || []).map((p) => ({
          minute: p.minute ? p.minute.slice(11, 16) : '',
          value: Number(p.online || 0),
        })),
      );
      setRevenue(
        // DATA-004: daily_revenue rows are per (date, currency); label each
        // point with its currency so the chart splits them into separate
        // series instead of drawing one combined total.
        (r?.points || []).map((p) => ({
          date: p.date,
          value: Number(p.revenueCents || 0),
          type: p.currency || '-',
        })),
      );
      setMetas({ dau: d?.meta, online: o?.meta, revenue: r?.meta });
      setStatus('ready');
    } catch (err) {
      const resp = (err as { response?: { status?: number } })?.response;
      if (resp?.status === 503) {
        setStatus('disabled');
      } else {
        setStatus('error');
      }
    }
  }, [intl]);

  useEffect(() => {
    load();
  }, [load]);

  if (status === 'disabled') {
    return (
      <PageContainer>
        <Alert
          type="info"
          showIcon
          title={intl.formatMessage({ id: 'pages.analytics.warehouse.disabled.title' })}
          description={intl.formatMessage({
            id: 'pages.analytics.warehouse.disabled.description',
          })}
        />
      </PageContainer>
    );
  }

  if (status === 'error') {
    return (
      <PageContainer>
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({ id: 'pages.analytics.warehouse.error.title' })}
          action={
            <Button type="link" onClick={load}>
              {intl.formatMessage({ id: 'pages.analytics.warehouse.retry' })}
            </Button>
          }
        />
      </PageContainer>
    );
  }

  // metaTag renders one metric's state/timezone/freshness so a chart's gaps are
  // explained rather than left to look like zeros.
  const metaTag = (meta?: CoreMetricSourceMeta) => {
    if (!meta) return null;
    const kind = metricStateKind(meta.state);
    const tone = metricStateTone(kind);
    const label = intl.formatMessage({
      id: `pages.analytics.warehouse.state.${kind}`,
      defaultMessage:
        kind === 'ok'
          ? '已就绪'
          : kind === 'no_data'
            ? '窗口内无数据'
            : kind === 'unavailable'
              ? '查询失败'
              : kind === 'disabled'
                ? '未启用'
                : '未知',
    });
    const fresh = freshnessLabel(meta.freshness);
    return (
      <Tooltip
        title={[
          meta.authoritativeTable ? `table: ${meta.authoritativeTable}` : '',
          meta.approximation ? `approximation: ${meta.approximation}` : '',
          meta.note || '',
        ]
          .filter(Boolean)
          .join(' · ')}
      >
        <Space size={4} wrap>
          <Tag color={tone}>{label}</Tag>
          {meta.timezone ? <Tag>{meta.timezone}</Tag> : null}
          {fresh ? (
            <Tag>
              {intl.formatMessage({
                id: 'pages.analytics.warehouse.freshness',
                defaultMessage: '数据截至',
              })}
              : {fresh}
            </Tag>
          ) : null}
        </Space>
      </Tooltip>
    );
  };

  const emptyNotice = (meta?: CoreMetricSourceMeta) =>
    meta && metricStateKind(meta.state) !== 'ok' ? (
      <Alert
        type={metricStateTone(metricStateKind(meta.state)) === 'error' ? 'error' : 'warning'}
        showIcon
        title={intl.formatMessage({
          id: 'pages.analytics.warehouse.noData',
          defaultMessage: '该指标当前无可用数据（不是 0）',
        })}
        description={meta.note || undefined}
      />
    ) : null;

  return (
    <PageContainer>
      <Space orientation="vertical" size={16} style={{ width: '100%' }}>
        <Card
          title={intl.formatMessage({ id: 'pages.analytics.warehouse.title' })}
          loading={status === 'loading'}
        >
          <Row gutter={[16, 16]}>
            <Col span={12}>
              <Card
                size="small"
                title={intl.formatMessage({
                  id: 'pages.analytics.warehouse.chart.dau',
                  defaultMessage: 'DAU / 新增用户（近 14 天）',
                })}
                extra={metaTag(metas.dau)}
              >
                {emptyNotice(metas.dau)}
                <Line
                  data={dau}
                  xField="date"
                  yField="value"
                  seriesField="type"
                  height={260}
                  smooth
                  point={false}
                />
              </Card>
            </Col>
            <Col span={12}>
              <Card
                size="small"
                title={intl.formatMessage({
                  id: 'pages.analytics.warehouse.chart.online',
                  defaultMessage: '分钟在线（近 60 分钟）',
                })}
                extra={metaTag(metas.online)}
              >
                {emptyNotice(metas.online)}
                <Line
                  data={online}
                  xField="minute"
                  yField="value"
                  height={260}
                  smooth
                  point={false}
                />
              </Card>
            </Col>
          </Row>
          <Row gutter={[16, 16]} style={{ marginTop: 16 }}>
            <Col span={24}>
              <Card
                size="small"
                title={intl.formatMessage({
                  id: 'pages.analytics.warehouse.chart.revenue',
                  defaultMessage: '日收入（近 14 天，单位：分）',
                })}
                extra={metaTag(metas.revenue)}
              >
                {emptyNotice(metas.revenue)}
                <Column
                  data={revenue}
                  xField="date"
                  yField="value"
                  seriesField="type"
                  group
                  height={260}
                />
              </Card>
            </Col>
          </Row>
        </Card>
      </Space>
    </PageContainer>
  );
}
