import React, { useEffect, useState, useCallback } from 'react';
import { Card, Space, DatePicker, Select, Button, Table } from 'antd';
import type { Dayjs } from 'dayjs';
import { PageContainer } from '@ant-design/pro-components';
import { FormattedMessage, useIntl } from '@umijs/max';
import { exportToXLSX } from '@/utils/export';
import { fetchAnalyticsRetention } from '@/services/api/analytics';

type RetentionRow = {
  key: number;
  cohort: string;
  users: number;
  d1: number | null;
  d3: number | null;
  d7: number | null;
  d14: number | null;
  d30: number | null;
};

type ExportCell = string | number | null;

type CohortData = {
  cohort: string;
  users: number;
  retention: number[];
};

type RetentionResponse = {
  cohorts: CohortData[];
};

export default function AnalyticsRetentionPage() {
  const intl = useIntl();
  const [loading, setLoading] = useState(false);
  const [range, setRange] = useState<[Dayjs | null, Dayjs | null] | null>(null);
  const [cohort, setCohort] = useState<'signup' | 'first_active'>('signup');
  const [data, setData] = useState<RetentionResponse>({ cohorts: [] });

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

  // Process the data structure returned by the backend
  const rowsData: RetentionRow[] = (data?.cohorts || []).map((c, idx) => {
    // retention array format: [Day1, Day3, Day7, Day14, Day30]
    const retention = c.retention || [];
    return {
      key: idx,
      cohort: c.cohort,
      users: c.users,
      d1: retention[0] || null,
      d3: retention[1] || null,
      d7: retention[2] || null,
      d14: retention[3] || null,
      d30: retention[4] || null,
    };
  });

  return (
    <PageContainer>
      <Card
        title={intl.formatMessage({
          id: 'pages.analyticsRetention.title',
          defaultMessage: '留存分析',
        })}
        extra={
          <Space>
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
                  ['cohort', 'users', 'd1', 'd3', 'd7', 'd14', 'd30'],
                  ...rowsData.map((r) => [r.cohort, r.users, r.d1, r.d3, r.d7, r.d14, r.d30]),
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
        <Table
          loading={loading}
          dataSource={rowsData}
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
              render: (v: number) => v?.toLocaleString() || 0,
            },
            {
              title: 'D1',
              dataIndex: 'd1',
              key: 'd1',
              render: (v: number) => (v != null ? `${(v * 100).toFixed(2)}%` : '-'),
              sorter: (a: RetentionRow, b: RetentionRow) => (a.d1 || 0) - (b.d1 || 0),
            },
            {
              title: 'D3',
              dataIndex: 'd3',
              key: 'd3',
              render: (v: number) => (v != null ? `${(v * 100).toFixed(2)}%` : '-'),
              sorter: (a: RetentionRow, b: RetentionRow) => (a.d3 || 0) - (b.d3 || 0),
            },
            {
              title: 'D7',
              dataIndex: 'd7',
              key: 'd7',
              render: (v: number) => (v != null ? `${(v * 100).toFixed(2)}%` : '-'),
              sorter: (a: RetentionRow, b: RetentionRow) => (a.d7 || 0) - (b.d7 || 0),
            },
            {
              title: 'D14',
              dataIndex: 'd14',
              key: 'd14',
              render: (v: number) => (v != null ? `${(v * 100).toFixed(2)}%` : '-'),
              sorter: (a: RetentionRow, b: RetentionRow) => (a.d14 || 0) - (b.d14 || 0),
            },
            {
              title: 'D30',
              dataIndex: 'd30',
              key: 'd30',
              render: (v: number) => (v != null ? `${(v * 100).toFixed(2)}%` : '-'),
              sorter: (a: RetentionRow, b: RetentionRow) => (a.d30 || 0) - (b.d30 || 0),
            },
          ]}
        />
      </Card>
    </PageContainer>
  );
}
