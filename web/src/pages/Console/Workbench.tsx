/**
 * Console/Workbench - the operations workbench panel (GUX-003)
 *
 * Aggregates four kinds of work panels by existing permissions (the GUX-002 design: the workspace home shows this
 * role's to-dos / anomalies / recent handling / frequent entries):
 * - To-dos: approval to-dos (audit:read) + unread messages (login is enough);
 * - Anomalies: contract-invalid pages (from the already-loaded publish page list, no extra requests) + ops alerts (ops:read);
 * - Recent handling: my execution records (execution-logs `mine=true`, no audit permission needed);
 * - Frequent entries: fixed entries filtered by permission (the template page and approvals/menu management).
 *
 * Panel semantics: one panel failing shows a locatable error in that panel only, with a retry, and never drags down
 * the whole page; out-of-permission panels do not render at all (rather than showing a no-permission notice); missing
 * data renders a real empty state. On scope switch, scoped requests (approvals) refetch via the useScope dependency.
 */

import { useCallback, useEffect, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { FormattedMessage, history, useAccess } from '@umijs/max';
import { Alert, Button, Card, Col, Empty, Row, Skeleton, Space, Tag, Typography } from 'antd';
import { extractErrorMessage } from '@/utils/errors';
import {
  AuditOutlined,
  BellOutlined,
  ClockCircleOutlined,
  MenuOutlined,
  RightOutlined,
  WarningOutlined,
} from '@ant-design/icons';
import { listApprovals, type ApprovalRow } from '@/services/api/approvals';
import { unreadCount } from '@/services/api/messages';
import { listAlerts, type Alert as OpsAlert } from '@/services/api/alerts';
import { listExecutionLogs, type ExecutionLogItem } from '@/services/api/executionLogs';
import { useScope, useScopeFreshGuard } from '@/hooks/useScopeReload';
import type { PublishedPageSpec } from '@/types/dashboard';
import { formatDateTime } from '@/utils/format';

type ConsoleWorkbenchAccess = {
  canConsoleRead?: boolean;
  canAuditRead?: boolean;
  canOpsRead?: boolean;
  canPageRead?: boolean;
};

type PanelState<T> = { loading: boolean; error: string; data: T | null };

/** Panel data loading: enabled=false sends no request; a scopeKey change refetches (scoped data follows the top-bar
 * game/environment switch); tick lets the retry button rerun the same loader. Before a response lands it passes
 * useScopeFreshGuard to check the scope generation -- a stale request arriving late after a scope switch never overwrites newer data. */
function usePanel<T>(
  enabled: boolean,
  load: () => Promise<T>,
  scopeKey: string,
): PanelState<T> & { reload: () => void } {
  const [state, setState] = useState<PanelState<T>>({ loading: enabled, error: '', data: null });
  const [tick, setTick] = useState(0);
  const loadRef = useRef(load);
  loadRef.current = load;
  const fresh = useScopeFreshGuard();
  useEffect(() => {
    if (!enabled) return;
    let mounted = true;
    fresh.begin();
    setState({ loading: true, error: '', data: null });
    loadRef
      .current()
      .then((data) => {
        if (mounted && !fresh.isStale()) setState({ loading: false, error: '', data });
      })
      .catch((err: unknown) => {
        if (mounted && !fresh.isStale())
          setState({
            loading: false,
            // AUD-030: never surface raw exception messages (this component has no intl; use the generic fallback copy directly).
            error: extractErrorMessage(err, '请求失败'),
            data: null,
          });
      });
    return () => {
      mounted = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [enabled, scopeKey, tick]);
  const reload = useCallback(() => setTick((value) => value + 1), []);
  return { ...state, reload };
}

function PanelError({ message, onRetry }: { message: string; onRetry: () => void }) {
  return (
    <Alert
      type="warning"
      showIcon
      title={message}
      action={
        <Button size="small" onClick={onRetry}>
          <FormattedMessage id="pages.console.workbench.retry" defaultMessage="重试" />
        </Button>
      }
    />
  );
}

function PanelEmpty({ id, defaultMessage }: { id: string; defaultMessage: string }) {
  return (
    <Empty image={Empty.PRESENTED_IMAGE_SIMPLE}>
      <Typography.Text type="secondary">
        <FormattedMessage id={id} defaultMessage={defaultMessage} />
      </Typography.Text>
    </Empty>
  );
}

function entryButton(labelId: string, defaultMessage: string, path: string, icon?: ReactNode) {
  return (
    <Button key={path} icon={icon} onClick={() => history.push(path)}>
      <FormattedMessage id={labelId} defaultMessage={defaultMessage} />
    </Button>
  );
}

/** The to-do card: approval to-dos + unread messages. */
function TodoCard({ access, scopeKey }: { access: ConsoleWorkbenchAccess; scopeKey: string }) {
  const approvals = usePanel(
    Boolean(access.canAuditRead),
    () => listApprovals({ page: 1, pageSize: 5, status: 'pending' }),
    scopeKey,
  );
  const messages = usePanel(true, () => unreadCount(), scopeKey);
  const approvalRows = approvals.data?.approvals ?? [];

  return (
    <Card
      title={
        <Space size={8}>
          <BellOutlined />
          <FormattedMessage id="pages.console.workbench.todo.title" defaultMessage="待办" />
        </Space>
      }
      size="small"
    >
      <Space orientation="vertical" size={12} style={{ width: '100%' }}>
        {access.canAuditRead ? (
          <div data-testid="workbench-approvals">
            <Typography.Text strong>
              <FormattedMessage
                id="pages.console.workbench.todo.approvals"
                defaultMessage="待审批"
              />
              {approvals.data ? (
                <Tag
                  color={approvalRows.length > 0 ? 'orange' : 'default'}
                  style={{ marginLeft: 8 }}
                >
                  {approvals.data.total ?? approvalRows.length}
                </Tag>
              ) : null}
            </Typography.Text>
            {approvals.loading ? (
              <Skeleton active paragraph={false} />
            ) : approvals.error ? (
              <PanelError message={approvals.error} onRetry={approvals.reload} />
            ) : approvalRows.length === 0 ? (
              <PanelEmpty
                id="pages.console.workbench.todo.approvalsEmpty"
                defaultMessage="暂无待审批"
              />
            ) : (
              <Space orientation="vertical" size={4} style={{ width: '100%' }}>
                {approvalRows.map((row: ApprovalRow) => (
                  <Button
                    key={row.id}
                    type="link"
                    size="small"
                    style={{ padding: 0, justifyContent: 'flex-start' }}
                    onClick={() => history.push('/approvals')}
                  >
                    <Typography.Text code style={{ fontSize: 12 }}>
                      {row.functionId}
                    </Typography.Text>
                    <Typography.Text type="secondary" style={{ fontSize: 12, marginLeft: 8 }}>
                      {row.actor} · {formatDateTime(row.createdAt)}
                    </Typography.Text>
                  </Button>
                ))}
                <Button
                  type="link"
                  size="small"
                  style={{ padding: 0 }}
                  onClick={() => history.push('/approvals')}
                >
                  <FormattedMessage
                    id="pages.console.workbench.todo.goApprovals"
                    defaultMessage="去审批中心"
                  />
                  <RightOutlined style={{ fontSize: 10, marginLeft: 4 }} />
                </Button>
              </Space>
            )}
          </div>
        ) : null}
        <div data-testid="workbench-messages">
          <Button
            type="link"
            size="small"
            style={{ padding: 0 }}
            onClick={() => history.push('/admin/account/messages')}
          >
            <FormattedMessage
              id="pages.console.workbench.todo.unread"
              defaultMessage="未读消息 {count} 条"
              values={{ count: messages.data?.count ?? 0 }}
            />
          </Button>
          {messages.error ? (
            <PanelError message={messages.error} onRetry={messages.reload} />
          ) : null}
        </div>
        {!access.canAuditRead &&
        !messages.loading &&
        !messages.error &&
        (messages.data?.count ?? 0) === 0 ? (
          <PanelEmpty id="pages.console.workbench.todo.empty" defaultMessage="暂无待办" />
        ) : null}
      </Space>
    </Card>
  );
}

/** The anomaly card: contract-invalid pages (from the publish page list) + ops alerts (ops:read). */
function AnomalyCard({
  access,
  scopeKey,
  pages,
}: {
  access: ConsoleWorkbenchAccess;
  scopeKey: string;
  pages: PublishedPageSpec[];
}) {
  const stalePages = pages.filter((page) => (page.bindingFreshness?.length || 0) > 0);
  const alerts = usePanel(
    Boolean(access.canOpsRead),
    () => listAlerts({ page: 1, pageSize: 5 }),
    scopeKey,
  );
  const alertRows = alerts.data?.items ?? [];
  const hasAnomaly = stalePages.length > 0 || alertRows.length > 0;

  return (
    <Card
      title={
        <Space size={8}>
          <WarningOutlined />
          <FormattedMessage id="pages.console.workbench.anomaly.title" defaultMessage="异常" />
        </Space>
      }
      size="small"
    >
      <Space orientation="vertical" size={12} style={{ width: '100%' }}>
        <div data-testid="workbench-stale">
          <Button
            type="link"
            size="small"
            style={{ padding: 0 }}
            onClick={() => history.push('/console/home')}
          >
            {stalePages.length > 0 ? (
              <>
                <FormattedMessage
                  id="pages.console.workbench.anomaly.stale"
                  defaultMessage="契约失效页面 {count} 个"
                  values={{ count: stalePages.length }}
                />
                <RightOutlined style={{ fontSize: 10, marginLeft: 4 }} />
              </>
            ) : (
              <FormattedMessage
                id="pages.console.workbench.anomaly.staleClear"
                defaultMessage="契约全部有效"
              />
            )}
          </Button>
          {stalePages.length > 0 ? (
            <Typography.Text type="secondary" style={{ display: 'block', fontSize: 12 }}>
              {stalePages
                .slice(0, 5)
                .map((page) => page.pageKey)
                .join('、')}
            </Typography.Text>
          ) : null}
        </div>
        {access.canOpsRead ? (
          <div data-testid="workbench-alerts">
            <Typography.Text strong>
              <FormattedMessage
                id="pages.console.workbench.anomaly.alerts"
                defaultMessage="运维告警"
              />
              {alerts.data ? (
                <Tag color={alertRows.length > 0 ? 'red' : 'default'} style={{ marginLeft: 8 }}>
                  {alerts.data.total ?? alertRows.length}
                </Tag>
              ) : null}
            </Typography.Text>
            {alerts.loading ? (
              <Skeleton active paragraph={false} />
            ) : alerts.error ? (
              <PanelError message={alerts.error} onRetry={alerts.reload} />
            ) : alertRows.length === 0 ? (
              <PanelEmpty
                id="pages.console.workbench.anomaly.alertsEmpty"
                defaultMessage="暂无告警"
              />
            ) : (
              <Space orientation="vertical" size={4} style={{ width: '100%' }}>
                {alertRows.map((row: OpsAlert) => (
                  <Button
                    key={row.id}
                    type="link"
                    size="small"
                    style={{ padding: 0, justifyContent: 'flex-start' }}
                    onClick={() => history.push('/risk/alerts')}
                  >
                    <Tag
                      color={row.level === 'critical' || row.level === 'high' ? 'red' : 'orange'}
                    >
                      {row.level}
                    </Tag>
                    <Typography.Text style={{ fontSize: 12 }} ellipsis>
                      {row.message}
                    </Typography.Text>
                  </Button>
                ))}
                <Button
                  type="link"
                  size="small"
                  style={{ padding: 0 }}
                  onClick={() => history.push('/risk/alerts')}
                >
                  <FormattedMessage
                    id="pages.console.workbench.anomaly.goAlerts"
                    defaultMessage="去告警中心"
                  />
                  <RightOutlined style={{ fontSize: 10, marginLeft: 4 }} />
                </Button>
              </Space>
            )}
          </div>
        ) : null}
        {!access.canOpsRead && !hasAnomaly ? (
          <PanelEmpty id="pages.console.workbench.anomaly.empty" defaultMessage="暂无异常" />
        ) : null}
      </Space>
    </Card>
  );
}

/** The recent-handling card: my execution records (mine=true, no audit permission needed; the entry link appears only with audit permission). */
function RecentCard({ access, scopeKey }: { access: ConsoleWorkbenchAccess; scopeKey: string }) {
  const logs = usePanel(
    true,
    () => listExecutionLogs({ page: 1, pageSize: 5, mine: true }),
    scopeKey,
  );
  const rows = logs.data?.items ?? [];

  return (
    <Card
      title={
        <Space size={8}>
          <ClockCircleOutlined />
          <FormattedMessage id="pages.console.workbench.recent.title" defaultMessage="最近处理" />
        </Space>
      }
      size="small"
      extra={
        access.canAuditRead ? (
          <Button
            type="link"
            size="small"
            style={{ padding: 0 }}
            onClick={() => history.push('/functions/execution-logs')}
          >
            <FormattedMessage
              id="pages.console.workbench.recent.goLogs"
              defaultMessage="执行记录"
            />
            <RightOutlined style={{ fontSize: 10, marginLeft: 4 }} />
          </Button>
        ) : undefined
      }
    >
      {logs.loading ? (
        <Skeleton active paragraph={false} />
      ) : logs.error ? (
        <PanelError message={logs.error} onRetry={logs.reload} />
      ) : rows.length === 0 ? (
        <PanelEmpty id="pages.console.workbench.recent.empty" defaultMessage="暂无执行记录" />
      ) : (
        <Space
          orientation="vertical"
          size={4}
          style={{ width: '100%' }}
          data-testid="workbench-recent-rows"
        >
          {rows.map((row: ExecutionLogItem) => (
            <div key={row.id}>
              <Space size={8} wrap>
                <Typography.Text code style={{ fontSize: 12 }}>
                  {row.functionId}
                </Typography.Text>
                <Tag
                  color={
                    row.status === 'success' ? 'green' : row.status === 'failed' ? 'red' : 'default'
                  }
                >
                  {row.status}
                </Tag>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {formatDateTime(row.createdAt)}
                </Typography.Text>
              </Space>
            </div>
          ))}
        </Space>
      )}
    </Card>
  );
}

/** The operations workbench home: to-dos / anomalies / recent handling + frequent entries. */
export default function ConsoleWorkbench({ pages }: { pages: PublishedPageSpec[] }) {
  const access = useAccess() as ConsoleWorkbenchAccess;
  const { scopeKey } = useScope();
  const entries = [
    ...(access.canAuditRead
      ? [
          entryButton(
            'pages.console.workbench.entry.approvals',
            '审批中心',
            '/approvals',
            // Icons are decorative: aria-hidden keeps icon names (audit/menu) out of the button's accessible name
            <AuditOutlined aria-hidden="true" key="icon" />,
          ),
        ]
      : []),
    entryButton(
      'pages.console.workbench.entry.playerManage',
      '玩家管理模板',
      '/console/templates/player-manage',
    ),
    entryButton(
      'pages.console.workbench.entry.mailCompensation',
      '邮件与补偿模板',
      '/console/templates/mail-compensation',
    ),
    entryButton(
      'pages.console.workbench.entry.orderReview',
      '订单审核模板',
      '/console/templates/order-review',
    ),
    entryButton(
      'pages.console.workbench.entry.banManagement',
      '封禁管理模板',
      '/console/templates/ban-management',
    ),
    entryButton(
      'pages.console.workbench.entry.activityConfig',
      '活动配置模板',
      '/console/templates/activity-config',
    ),
    ...(access.canPageRead
      ? [
          entryButton(
            'pages.console.workbench.entry.menu',
            '菜单管理',
            '/functions/menus',
            <MenuOutlined aria-hidden="true" key="icon" />,
          ),
        ]
      : []),
  ];

  return (
    <Space orientation="vertical" size={16} style={{ width: '100%' }}>
      <Row gutter={[16, 16]}>
        <Col xs={24} lg={8}>
          <TodoCard access={access} scopeKey={scopeKey} />
        </Col>
        <Col xs={24} lg={8}>
          <AnomalyCard access={access} scopeKey={scopeKey} pages={pages} />
        </Col>
        <Col xs={24} lg={8}>
          <RecentCard access={access} scopeKey={scopeKey} />
        </Col>
      </Row>
      <Card
        title={
          <FormattedMessage id="pages.console.workbench.entries.title" defaultMessage="常用入口" />
        }
        size="small"
      >
        <Space wrap size={[8, 8]} data-testid="workbench-entries">
          {entries}
        </Space>
      </Card>
    </Space>
  );
}
