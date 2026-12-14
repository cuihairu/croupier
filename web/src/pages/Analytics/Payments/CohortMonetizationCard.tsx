import React, { useCallback, useEffect, useState } from 'react';
import { Alert, Button, Card, Space, Table, Tag, Tooltip } from 'antd';
import type { Dayjs } from 'dayjs';
import { FormattedMessage, useIntl } from '@umijs/max';
import { exportToXLSX } from '@/utils/export';
import { fetchFirstPurchaseCohorts, fetchLTVCohorts } from '@/services/api/analytics';
import type {
  CohortRevenueMeta,
  CohortWindowState,
  FirstPurchaseCohortRow,
  LTVCohortRow,
} from '@/services/api/analytics';

// DATA-035 / DATA-036: registration-cohort monetization card.
//
// Both tables read the same fixed definition: cohort = first-active business
// day in the scope's business timezone, window = N business days starting on
// that day, maturity = window end + T+3. A window that is still immature or
// outside the feed's coverage renders an explicit label — never 0% / 0.00.
export default function CohortMonetizationCard({
  range,
}: {
  range?: [Dayjs | null, Dayjs | null] | null;
}) {
  const intl = useIntl();
  const [loading, setLoading] = useState(false);
  const [disabled, setDisabled] = useState(false);
  const [firstRows, setFirstRows] = useState<FirstPurchaseCohortRow[]>([]);
  const [ltvRows, setLtvRows] = useState<LTVCohortRow[]>([]);
  const [meta, setMeta] = useState<CohortRevenueMeta | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setDisabled(false);
    try {
      const params: Record<string, string | number> = {
        days: 60,
        windows: '1,7,30',
      };
      if (range && range[0]) params.startDate = range[0].toISOString();
      if (range && range[1]) params.endDate = range[1].toISOString();
      const [fp, ltv] = await Promise.all([
        fetchFirstPurchaseCohorts(params),
        fetchLTVCohorts(params),
      ]);
      setFirstRows(fp?.cohorts || []);
      setLtvRows(ltv?.cohorts || []);
      setMeta(fp?.meta || ltv?.meta || null);
    } catch (err) {
      if ((err as { response?: { status?: number } })?.response?.status === 503) {
        setDisabled(true);
      }
      setFirstRows([]);
      setLtvRows([]);
      setMeta(null);
    } finally {
      setLoading(false);
    }
  }, [range]);

  useEffect(() => {
    void load();
  }, [load]);

  const stateTag = (state: CohortWindowState) => {
    const label =
      state === 'computed'
        ? intl.formatMessage({ id: 'pages.analytics.metricState.ok', defaultMessage: '已就绪' })
        : state === 'immature'
          ? intl.formatMessage({
              id: 'pages.analyticsPayments.cohort.state.immature',
              defaultMessage: '未成熟',
            })
          : state === 'unavailable'
            ? intl.formatMessage({
                id: 'pages.analyticsPayments.cohort.state.unavailable',
                defaultMessage: '不可用',
              })
            : intl.formatMessage({
                id: 'pages.analytics.metricState.no_data',
                defaultMessage: '窗口内无数据',
              });
    const color =
      state === 'computed'
        ? 'success'
        : state === 'unavailable'
          ? 'error'
          : state === 'immature'
            ? 'warning'
            : 'default';
    return <Tag color={color}>{label}</Tag>;
  };

  const rateText = (rate?: number | null) => (rate == null ? '-' : `${(rate * 100).toFixed(2)}%`);

  return (
    <Card
      size="small"
      title={intl.formatMessage({
        id: 'pages.analyticsPayments.cohort.title',
        defaultMessage: '注册 Cohort 商业化（首充转化 / 实际 LTV）',
      })}
      style={{ marginTop: 16 }}
      extra={
        <Space wrap>
          {meta?.timezone ? <Tag>业务时区: {meta.timezone}</Tag> : null}
          {meta?.coveredThrough ? <Tag>数据覆盖至: {meta.coveredThrough}</Tag> : null}
          {meta?.sampled ? <Tag color="warning">已截断采样</Tag> : null}
          <Button size="small" onClick={() => void load()} loading={loading}>
            <FormattedMessage id="pages.analyticsPayments.button.query" defaultMessage="查询" />
          </Button>
          <Button
            size="small"
            onClick={async () => {
              const fpRows: Array<Array<string | number>> = [
                [
                  'cohort_day',
                  'window_days',
                  'state',
                  'users',
                  'converted_users',
                  'rate',
                  'refunded_after_first',
                ],
                ...firstRows.map((r) => [
                  r.cohortDay,
                  r.windowDays,
                  r.state,
                  r.users,
                  r.convertedUsers,
                  r.rate == null ? '' : r.rate,
                  r.refundedAfterFirstPurchase,
                ]),
              ];
              const ltvOut: Array<Array<string | number>> = [
                [
                  'cohort_day',
                  'window_days',
                  'currency',
                  'state',
                  'users',
                  'payers',
                  'gross_cents',
                  'refunds_cents',
                  'net_cents',
                  'net_ltv_cents',
                ],
                ...ltvRows.map((r) => [
                  r.cohortDay,
                  r.windowDays,
                  r.currency,
                  r.state,
                  r.users,
                  r.payers,
                  r.grossCents,
                  r.refundsCents,
                  r.netCents,
                  r.netLtvCents == null ? '' : r.netLtvCents,
                ]),
              ];
              await exportToXLSX('cohort_monetization.csv', [
                { sheet: 'first_purchase', rows: fpRows },
                { sheet: 'ltv', rows: ltvOut },
              ]);
            }}
          >
            <FormattedMessage
              id="pages.analyticsPayments.cohort.button.exportCsv"
              defaultMessage="导出 Cohort CSV"
            />
          </Button>
        </Space>
      }
    >
      {disabled ? (
        <Alert
          type="info"
          showIcon
          title={intl.formatMessage({
            id: 'pages.analytics.warehouse.disabled.title',
            defaultMessage: '分析仓库未启用',
          })}
          description={intl.formatMessage({
            id: 'pages.analyticsPayments.cohort.disabled',
            defaultMessage:
              '首充转化与实际 LTV 依赖 ClickHouse 事件与支付明细管道（CLICKHOUSE_DSN）。',
          })}
        />
      ) : (
        <Space orientation="vertical" size={12} style={{ width: '100%' }}>
          {meta?.note ? (
            <span style={{ color: 'rgba(128,128,128,0.9)', fontSize: 12 }}>{meta.note}</span>
          ) : null}
          <Table<FirstPurchaseCohortRow>
            size="small"
            loading={loading}
            rowKey={(r) => `${r.cohortDay}-${r.windowDays}`}
            dataSource={firstRows}
            pagination={{ pageSize: 10 }}
            columns={[
              {
                title: intl.formatMessage({
                  id: 'pages.analyticsPayments.cohort.column.cohortDay',
                  defaultMessage: '注册业务日',
                }),
                dataIndex: 'cohortDay',
              },
              {
                title: intl.formatMessage({
                  id: 'pages.analyticsPayments.cohort.column.window',
                  defaultMessage: '观察窗',
                }),
                dataIndex: 'windowDays',
                render: (v: number) => `${v} 天`,
              },
              {
                title: intl.formatMessage({
                  id: 'pages.analyticsPayments.cohort.column.state',
                  defaultMessage: '状态',
                }),
                dataIndex: 'state',
                render: stateTag,
              },
              {
                title: intl.formatMessage({
                  id: 'pages.analyticsPayments.cohort.column.users',
                  defaultMessage: 'Cohort 人数',
                }),
                dataIndex: 'users',
              },
              {
                title: intl.formatMessage({
                  id: 'pages.analyticsPayments.cohort.column.converted',
                  defaultMessage: '首充人数',
                }),
                dataIndex: 'convertedUsers',
              },
              {
                title: intl.formatMessage({
                  id: 'pages.analyticsPayments.cohort.column.rate',
                  defaultMessage: '首充转化率',
                }),
                dataIndex: 'rate',
                render: (v: number | null, row) =>
                  row.state === 'computed' ? (
                    <Tooltip title={`${row.convertedUsers}/${row.users}`}>{rateText(v)}</Tooltip>
                  ) : (
                    '-'
                  ),
              },
              {
                title: intl.formatMessage({
                  id: 'pages.analyticsPayments.cohort.column.refundedFirst',
                  defaultMessage: '首单已退款',
                }),
                dataIndex: 'refundedAfterFirstPurchase',
              },
            ]}
          />
          <Table<LTVCohortRow>
            size="small"
            loading={loading}
            rowKey={(r) => `${r.cohortDay}-${r.windowDays}-${r.currency}`}
            dataSource={ltvRows}
            pagination={{ pageSize: 10 }}
            columns={[
              {
                title: intl.formatMessage({
                  id: 'pages.analyticsPayments.cohort.column.cohortDay',
                  defaultMessage: '注册业务日',
                }),
                dataIndex: 'cohortDay',
              },
              {
                title: intl.formatMessage({
                  id: 'pages.analyticsPayments.cohort.column.window',
                  defaultMessage: '观察窗',
                }),
                dataIndex: 'windowDays',
                render: (v: number) => `${v} 天`,
              },
              {
                title: intl.formatMessage({
                  id: 'pages.analyticsPayments.cohort.column.currency',
                  defaultMessage: '收入币种',
                }),
                dataIndex: 'currency',
              },
              {
                title: intl.formatMessage({
                  id: 'pages.analyticsPayments.cohort.column.state',
                  defaultMessage: '状态',
                }),
                dataIndex: 'state',
                render: stateTag,
              },
              {
                title: intl.formatMessage({
                  id: 'pages.analyticsPayments.cohort.column.payers',
                  defaultMessage: '付费人数 / 分母',
                }),
                dataIndex: 'payers',
                render: (v: number, row) => `${v} / ${row.users}`,
              },
              {
                title: intl.formatMessage({
                  id: 'pages.analyticsPayments.cohort.column.net',
                  defaultMessage: '净收入（分）',
                }),
                dataIndex: 'netCents',
                render: (v: number, row) =>
                  row.state === 'computed' ? `${v} (${row.grossCents} - ${row.refundsCents})` : '-',
              },
              {
                title: intl.formatMessage({
                  id: 'pages.analyticsPayments.cohort.column.netLtv',
                  defaultMessage: '实际净 LTV（分）',
                }),
                dataIndex: 'netLtvCents',
                render: (v: number | null, row) =>
                  row.state === 'computed' && v != null ? v.toFixed(2) : '-',
              },
            ]}
          />
        </Space>
      )}
    </Card>
  );
}
