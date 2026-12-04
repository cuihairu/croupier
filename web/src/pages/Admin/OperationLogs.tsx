import React, { useEffect, useMemo, useRef, useState } from 'react';
import { Card, Space, Input, Button, DatePicker, Tag, Row, Col, Typography } from 'antd';
import type { Dayjs } from 'dayjs';
import {
  PageContainer,
  ProTable,
  type ActionType,
  type ProColumns,
} from '@ant-design/pro-components';
import { FormattedMessage, useIntl } from '@umijs/max';
import { auditRowKey, listAudit, type AuditEvent } from '@/services/api';
import { useScope } from '@/hooks/useScopeReload';
import { exportToCSV } from '@/utils/export';
import { formatDateTime } from '@/utils/format';

/** Filter-area mini labels: visual grouping of controls, all via i18n (no hardcoded Chinese). */
function FilterLabel({ id, defaultMessage }: { id: string; defaultMessage: string }) {
  return (
    <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginBottom: 4 }}>
      <FormattedMessage id={id} defaultMessage={defaultMessage} />
    </Typography.Text>
  );
}

export default function OperationLogsPage() {
  const intl = useIntl();
  const actionRef = useRef<ActionType | undefined>(undefined);
  // Keeps the current page data solely for the "Export CSV" button, updated when request succeeds
  const [rows, setRows] = useState<AuditEvent[]>([]);
  const [actor, setActor] = useState<string>(
    () => new URLSearchParams(location.search).get('actor') || '',
  );
  const [ip, setIP] = useState<string>('');
  // Entries like the Approvals detail drawer pre-seed kind via URL (e.g. ?kind=approval_approve):
  // focus a single event type when params are present, otherwise return to the default full set
  const presetKind = useMemo(() => new URLSearchParams(location.search).get('kind') || '', []);
  // Default view shows common operation-type events, excluding logins
  const defaultKinds = useMemo(
    () => [
      'invoke',
      'start_job',
      'cancel_job',
      'assignments.update',
      'user_create',
      'user_update',
      'user_delete',
      'user_set_password',
      'user_set_games',
      'message_send',
      'message_broadcast',
      'approval_approve',
      'approval_reject',
      // support ops
      'support.ticketCreate',
      'support.ticketUpdate',
      'support.ticketDelete',
      'support.ticketComment',
      'support.ticketTransition',
    ],
    [],
  );
  const [kinds, setKinds] = useState<string[]>(() => (presetKind ? [presetKind] : defaultKinds));
  const [timeRange, setTimeRange] = useState<[Dayjs | null, Dayjs | null] | null>(null);
  // #43: game/env filter wired into the global scope - initial value from the current scope, then synced
  // after the top bar switches, overwriting local input (visible, manually editable, until the next
  // scope change).
  // gameId/env live in the ProTable params, so a params change automatically re-issues the request.
  const { scope, scopeKey } = useScope();
  const [gameId, setGameId] = useState<string>(() => scope.gameId || '');
  const [env, setEnv] = useState<string>(() => scope.env || '');
  useEffect(() => {
    setGameId(scope.gameId || '');
    setEnv(scope.env || '');
    // scopeKey is the linkage signal (derived from gameId:env), changes along with the scope fields
  }, [scopeKey, scope.gameId, scope.env]);

  const exportCSV = () => {
    const arr = (rows || []).map((e: AuditEvent) => [
      new Date(e.time).toISOString(),
      e.kind,
      e.actor,
      e.target,
      String(e.meta?.ip || ''),
      String(e.meta?.ipRegion || ''),
      String(e.meta?.gameId || ''),
      String(e.meta?.env || ''),
      String(e.meta?.traceId || ''),
    ]);
    arr.unshift(['time', 'kind', 'actor', 'target', 'ip', 'region', 'game_id', 'env', 'trace_id']);
    exportToCSV('operation_logs.csv', arr);
  };

  const kindTags = useMemo(() => {
    const list = defaultKinds;
    return (
      <Space size={4} wrap>
        {list.map((k) => (
          <Tag
            key={k}
            color={kinds.includes(k) ? 'blue' : 'default'}
            onClick={() =>
              setKinds((prev) => (prev.includes(k) ? prev.filter((x) => x !== k) : [...prev, k]))
            }
            style={{ cursor: 'pointer' }}
          >
            {k}
          </Tag>
        ))}
      </Space>
    );
  }, [kinds, defaultKinds]);

  const columns: ProColumns<AuditEvent>[] = [
    {
      title: intl.formatMessage({
        id: 'pages.adminLogs.operationLog.column.time',
        defaultMessage: '时间',
      }),
      dataIndex: 'time',
      render: (_, row) => formatDateTime(row.time ?? ''),
    },
    {
      title: intl.formatMessage({
        id: 'pages.adminLogs.operationLog.column.kind',
        defaultMessage: '类型',
      }),
      dataIndex: 'kind',
    },
    {
      title: intl.formatMessage({
        id: 'pages.adminLogs.operationLog.column.actor',
        defaultMessage: '操作者',
      }),
      dataIndex: 'actor',
    },
    {
      title: intl.formatMessage({
        id: 'pages.adminLogs.operationLog.column.target',
        defaultMessage: '目标',
      }),
      dataIndex: 'target',
    },
    { title: 'IP', dataIndex: ['meta', 'ip'] },
    {
      title: intl.formatMessage({
        id: 'pages.adminLogs.operationLog.column.region',
        defaultMessage: '属地',
      }),
      render: (_: unknown, r: AuditEvent) => {
        const v = String(r?.meta?.ipRegion || '');
        if (!v) return '-';
        if (v === '本地')
          return (
            <Tag color="blue">
              <FormattedMessage
                id="pages.adminLogs.operationLog.region.local"
                defaultMessage="本地"
              />
            </Tag>
          );
        if (v === '局域网')
          return (
            <Tag color="geekblue">
              <FormattedMessage
                id="pages.adminLogs.operationLog.region.lan"
                defaultMessage="局域网"
              />
            </Tag>
          );
        return v;
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.adminLogs.operationLog.column.game',
        defaultMessage: '游戏',
      }),
      // #18: the normalization layer (services/api/audit.ts normalizeAuditEvent) outputs
      // camelCase keys (meta.gameId/meta.traceId); earlier column reads of snake_case were always empty.
      // Platform-level events (e.g. logins) without game context show the platform default scope.
      render: (_: unknown, r: AuditEvent) => String(r?.meta?.gameId || 'default'),
    },
    {
      title: intl.formatMessage({
        id: 'pages.adminLogs.operationLog.column.env',
        defaultMessage: '环境',
      }),
      dataIndex: ['meta', 'env'],
    },
    {
      title: 'Trace',
      render: (_: unknown, r: AuditEvent) => {
        const traceId = String(r?.meta?.traceId || '');
        return traceId ? (
          <Typography.Text copyable style={{ fontSize: 12 }}>
            {traceId.slice(0, 8)}
          </Typography.Text>
        ) : (
          '-'
        );
      },
    },
  ];

  return (
    <PageContainer>
      <Card
        title={intl.formatMessage({
          id: 'pages.adminLogs.operationLog.title',
          defaultMessage: '操作日志',
        })}
      >
        {/* Filter area split into rows: inputs/time on one row -> action buttons on one row -> type
            Tags (narrow screens wrap Cols automatically).
            #16: previously the md column widths summed to 27>24, squeezing buttons to the row end and
            narrowing the input fields - split into independent two rows, the input row filling the
            24-column grid. */}
        <div data-testid="operation-log-filters">
          <Row gutter={[12, 12]} align="bottom" style={{ marginBottom: 12 }}>
            <Col xs={24} sm={12} md={5}>
              <FilterLabel id="pages.adminLogs.operationLog.filter.actor" defaultMessage="操作者" />
              <Input
                placeholder={intl.formatMessage({
                  id: 'pages.adminLogs.operationLog.search.actor',
                  defaultMessage: '操作者',
                })}
                value={actor}
                onChange={(e) => setActor(e.target.value)}
                style={{ width: '100%' }}
              />
            </Col>
            <Col xs={24} sm={12} md={4}>
              <FilterLabel id="pages.adminLogs.operationLog.filter.ip" defaultMessage="IP" />
              <Input
                placeholder="IP"
                value={ip}
                onChange={(e) => setIP(e.target.value)}
                style={{ width: '100%' }}
              />
            </Col>
            <Col xs={24} sm={12} md={5}>
              <FilterLabel id="pages.adminLogs.operationLog.filter.game" defaultMessage="游戏" />
              <Input
                placeholder={intl.formatMessage({
                  id: 'pages.adminLogs.operationLog.search.game',
                  defaultMessage: '游戏',
                })}
                value={gameId}
                onChange={(e) => setGameId(e.target.value)}
                style={{ width: '100%' }}
              />
            </Col>
            <Col xs={24} sm={12} md={4}>
              <FilterLabel id="pages.adminLogs.operationLog.filter.env" defaultMessage="环境" />
              <Input
                placeholder={intl.formatMessage({
                  id: 'pages.adminLogs.operationLog.search.env',
                  defaultMessage: '环境',
                })}
                value={env}
                onChange={(e) => setEnv(e.target.value)}
                style={{ width: '100%' }}
              />
            </Col>
            <Col xs={24} sm={24} md={6}>
              <FilterLabel id="pages.adminLogs.operationLog.filter.time" defaultMessage="时间" />
              <DatePicker.RangePicker
                showTime
                value={timeRange as [Dayjs, Dayjs]}
                onChange={(dates) => setTimeRange(dates as [Dayjs | null, Dayjs | null] | null)}
                style={{ width: '100%' }}
              />
            </Col>
          </Row>
          <Row gutter={[12, 12]} style={{ marginBottom: 16 }}>
            <Col xs={12} md={3}>
              <Button
                type="primary"
                block
                onClick={() => {
                  // Go back to page 1 and re-query: when already on page 1, setPageInfo doesn't trigger
                  // a request (covered by reload); off page 1 the double trigger is merged via debounce + abort
                  actionRef.current?.setPageInfo?.({ current: 1 });
                  actionRef.current?.reload();
                }}
              >
                <FormattedMessage
                  id="pages.adminLogs.operationLog.action.query"
                  defaultMessage="查询"
                />
              </Button>
            </Col>
            <Col xs={12} md={3}>
              <Button onClick={exportCSV} block>
                <FormattedMessage
                  id="pages.adminLogs.operationLog.action.exportCsv"
                  defaultMessage="导出 CSV"
                />
              </Button>
            </Col>
          </Row>
          <Row gutter={[8, 8]} style={{ marginBottom: 16 }}>
            <Col xs={24}>
              <Space size={4} wrap>
                <span>
                  <FormattedMessage
                    id="pages.adminLogs.operationLog.filter.kind"
                    defaultMessage="类型:"
                  />
                </span>
                {kindTags}
              </Space>
            </Col>
          </Row>
        </div>
        <ProTable<AuditEvent>
          actionRef={actionRef}
          rowKey="__rowKey"
          columns={columns}
          search={false}
          options={false}
          toolBarRender={false}
          params={{ actor, ip, kinds, timeRange, gameId, env }}
          request={async ({
            current = 1,
            pageSize = 20,
            actor: actorFilter,
            ip: ipFilter,
            kinds: kindsFilter,
            timeRange: timeRangeFilter,
            gameId: gameIdFilter,
            env: envFilter,
          }) => {
            const params: Record<string, string | number> = { page: current, size: pageSize };
            if (actorFilter) params.actor = actorFilter;
            if (ipFilter) params.ip = ipFilter;
            if (gameIdFilter) params.gameId = gameIdFilter;
            if (envFilter) params.env = envFilter;
            const want = kindsFilter && kindsFilter.length > 0 ? kindsFilter : defaultKinds;
            params.kinds = want.join(',');
            const range = timeRangeFilter as [Dayjs | null, Dayjs | null] | null | undefined;
            if (range && range[0]) params.start = range[0].toISOString();
            if (range && range[1]) params.end = range[1].toISOString();
            try {
              const r = await listAudit(params);
              // The row key lands here; not an index fallback in the rowKey callback - antd 6 deprecated
              // that parameter (docs/BUGS.md BUG-011).
              const withKeys = (r.events || []).map((e, i) => ({
                ...e,
                __rowKey: auditRowKey(e, i),
              }));
              setRows(withKeys);
              return { data: withKeys, total: r.total || 0, success: true };
            } catch {
              // The original implementation had no local error toast (it relied on the global request-interceptor toast); kept silent
              return { data: [], total: 0, success: false };
            }
          }}
          pagination={{ pageSize: 20, showSizeChanger: true }}
        />
      </Card>
    </PageContainer>
  );
}
