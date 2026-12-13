import React, { useEffect, useState, useCallback } from 'react';
import { Card, Space, DatePicker, Select, Button, Table, Typography, Tooltip } from 'antd';
import type { Dayjs } from 'dayjs';
import { PageContainer } from '@ant-design/pro-components';
import { FormattedMessage, useIntl } from '@umijs/max';
import { exportToXLSX } from '@/utils/export';
import { fetchAnalyticsRetention } from '@/services/api/analytics';
import type { AnalyticsRetentionResponse } from '@/services/api/analytics';
import { buildRetentionTable, formatRetentionRate, retentionCellKind } from '../retentionModel';
import type { RetentionCellKind, RetentionRow } from '../retentionModel';
import AnalyticsContextBar from '../queryContext';

type ExportCell = string | number | null;

export default function AnalyticsRetentionPage() {
  const intl = useIntl();
  const [loading, setLoading] = useState(false);
  const [range, setRange] = useState<[Dayjs | null, Dayjs | null] | null>(null);
  const [cohort, setCohort] = useState<'signup' | 'first_active'>('signup');
  const [data, setData] = useState<AnalyticsRetentionResponse>({ cohorts: [] });

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const params: Record<string, string> = { cohort };
      if (range && range[0]) params.start = range[0].toISOString();
      if (range && range[1]) params.end = range[1].toISOString();
      const r = await fetchAnalyticsRetention(params);
      setData(r || { cohorts: [] });
    } finally {
      setLoading(false);
    }
  }, [cohort, range]);
  useEffect(() => {
    load();
  }, [load]);

  // DATA-007: rows are built from the per-window states (DATA-005), so an
  // immature/unavailable window renders an explicit label and a computed zero
  // renders 0.00% — the two are never the same cell.
  const table = buildRetentionTable(data?.cohorts);
  const windows = table.windows.length > 0 ? table.windows : [1, 7, 30];
  const timezone = table.rows.find((r) => r.timezone)?.timezone || '';
  const computedAt = table.rows.find((r) => r.computedAt)?.computedAt || '';

  const cellText = (kind: RetentionCellKind): string => {
    switch (kind) {
      case 'immature':
        return intl.formatMessage({
          id: 'pages.analyticsRetention.cell.immature',
          defaultMessage: '未成熟',
        });
      case 'unavailable':
        return intl.formatMessage({
          id: 'pages.analyticsRetention.cell.unavailable',
          defaultMessage: '不可用',
        });
      default:
        return '-';
    }
  };

  const renderCell = (row: RetentionRow, window: number) => {
    const cell = row.cells[window];
    const kind = retentionCellKind(cell);
    if (kind === 'computed') {
      return formatRetentionRate(cell.rate);
    }
    const label = cellText(kind);
    const tooltip =
      cell?.reason ||
      (kind === 'immature'
        ? intl.formatMessage({
            id: 'pages.analyticsRetention.tooltip.immature',
            defaultMessage: '窗口尚未成熟（cohort + 窗口 + T+3 未到），不是 0%',
          })
        : kind === 'unavailable'
          ? intl.formatMessage({
              id: 'pages.analyticsRetention.tooltip.unavailable',
              defaultMessage: '窗口已成熟但数据源不覆盖该观察日，不是 0%',
            })
          : undefined);
    return tooltip ? (
      <Tooltip title={tooltip}>
        <Typography.Text type="secondary">{label}</Typography.Text>
      </Tooltip>
    ) : (
      <Typography.Text type="secondary">{label}</Typography.Text>
    );
  };

  return (
    <PageContainer>
      <Card
        title={intl.formatMessage({
          id: 'pages.analyticsRetention.title',
          defaultMessage: '留存分析',
        })}
        extra={
          <Space wrap>
            <Select
              value={cohort}
              onChange={(val) => setCohort(val)}
              options={[
                {
                  label: intl.formatMessage({
                    id: 'pages.analyticsRetention.cohort.option.signup',
                    defaultMessage: '按注册',
                  }),
                  value: 'signup',
                },
                {
                  label: intl.formatMessage({
                    id: 'pages.analyticsRetention.cohort.option.firstActive',
                    defaultMessage: '按首次活跃',
                  }),
                  value: 'first_active',
                },
              ]}
            />
            <DatePicker.RangePicker
              value={range}
              onChange={(dates) => setRange(dates as [Dayjs | null, Dayjs | null])}
            />
            <Button type="primary" onClick={load}>
              <FormattedMessage id="pages.analyticsRetention.button.query" defaultMessage="查询" />
            </Button>
            <Button
              onClick={async () => {
                const rows: ExportCell[][] = [
                  ['cohort', 'users', ...windows.map((w) => `d${w}`)],
                  ...table.rows.map((r) => [
                    r.cohort,
                    r.users,
                    ...windows.map((w) => {
                      const cell = r.cells[w];
                      return retentionCellKind(cell) === 'computed' ? cell.rate : null;
                    }),
                  ]),
                ];
                await exportToXLSX('retention.csv', [{ sheet: 'retention', rows }]);
              }}
            >
              <FormattedMessage
                id="pages.analyticsRetention.button.exportCsv"
                defaultMessage="导出 CSV"
              />
            </Button>
          </Space>
        }
      >
        <Space orientation="vertical" size={8} style={{ width: '100%' }}>
          {/* DATA-007: the disclosure strip is the shared context bar, so the
              timezone / recompute stamp / legacy flag read exactly like every
              other analytics page. */}
          <AnalyticsContextBar
            ctx={{
              from: range && range[0] ? range[0].toISOString() : undefined,
              to: range && range[1] ? range[1].toISOString() : undefined,
              timezone: timezone || undefined,
              unit: '%',
              computedAt: computedAt || undefined,
              legacy: table.legacy,
            }}
          />
          <Table
            loading={loading}
            dataSource={table.rows}
            pagination={{ pageSize: 10 }}
            columns={[
              { title: 'Cohort', dataIndex: 'cohort', key: 'cohort' },
              {
                title: intl.formatMessage({
                  id: 'pages.analyticsRetention.column.users',
                  defaultMessage: '用户数',
                }),
                dataIndex: 'users',
                key: 'users',
                render: (v: number) => (v == null ? 0 : v.toLocaleString()),
              },
              ...windows.map((window) => ({
                title: `D${window}`,
                key: `d${window}`,
                render: (_: unknown, row: RetentionRow) => renderCell(row, window),
                sorter: (a: RetentionRow, b: RetentionRow) =>
                  (a.cells[window]?.rate ?? -1) - (b.cells[window]?.rate ?? -1),
              })),
            ]}
          />
        </Space>
      </Card>
    </PageContainer>
  );
}
