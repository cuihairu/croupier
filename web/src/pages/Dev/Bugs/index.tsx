import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  App,
  Button,
  Card,
  Col,
  Empty,
  Form,
  Input,
  InputNumber,
  Modal,
  Popconfirm,
  Row,
  Select,
  Space,
  Spin,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import {
  ModalForm,
  PageContainer,
  ProTable,
  type ActionType,
  type ProColumns,
} from '@ant-design/pro-components';
import {
  ApiOutlined,
  BugOutlined,
  GithubOutlined,
  LinkOutlined,
  MonitorOutlined,
  PlusOutlined,
  ReloadOutlined,
  ReadOutlined,
} from '@ant-design/icons';
import { FormattedMessage, history, useAccess, useIntl, useLocation } from '@umijs/max';
import {
  BUG_STATUS_FLOW,
  BUG_STATUS_TERMINALS,
  bugLinkKindOptions,
  bugPlatformOptions,
  bugPriorityLabels,
  bugReproducibilityLabels,
  bugSeverityColors,
  bugSeverityLabels,
  bugStatusColors,
  bugStatusLabels,
  createBug,
  deleteBug,
  deriveBugLinkTitle,
  getBug,
  linkBugTicket,
  listBugTickets,
  listBugs,
  unlinkBugTicket,
  updateBug,
  type BugItem,
  type BugLink,
  type BugLinkedTicket,
} from '@/services/api/bugs';
import { listAdmins, type AdminRecord } from '@/services/api/permissions';
import { extractErrorMessage } from '@/utils/errors';
import { safeExternalHref } from '@/utils/safeUrl';

const { Paragraph, Text } = Typography;

type LinkFormValue = { url: string; kind: BugLink['kind'] };

/** Bug form values: title is guaranteed non-empty by a required rule; links are assembled from the link-editor state outside the modal */
type BugFormValues = {
  title: string;
  content?: string;
  status?: string;
  severity?: string;
  priority?: string;
  assignee?: string;
  platform?: string;
  steps?: string;
  reproducibility?: string;
  affectsVersion?: string;
  fixVersion?: string;
};

function linkIcon(kind: string): React.ReactNode {
  switch (kind) {
    case 'github_issue':
    case 'github_pr':
      return <GithubOutlined />;
    case 'jira':
      return <ApiOutlined />;
    case 'wiki':
      return <ReadOutlined />;
    case 'monitor':
      return <MonitorOutlined />;
    default:
      return <LinkOutlined />;
  }
}

// status text/colors for related tickets (#25): reuse the existing intl ids from the /support/tickets detail page;
// the bug side is read-only display and needs no separate entries.
const linkedTicketStatusText: Record<string, { id: string; defaultMessage: string }> = {
  open: { id: 'pages.ticketsDetail.status.open', defaultMessage: '打开' },
  in_progress: { id: 'pages.ticketsDetail.status.inProgress', defaultMessage: '处理中' },
  resolved: { id: 'pages.ticketsDetail.status.resolved', defaultMessage: '已解决' },
  closed: { id: 'pages.ticketsDetail.status.closed', defaultMessage: '已关闭' },
};
const linkedTicketStatusColors: Record<string, string> = {
  open: 'gold',
  in_progress: 'blue',
  resolved: 'green',
  closed: 'default',
};

export default function DevBugsPage() {
  const { message } = App.useApp();
  const intl = useIntl();
  const access = useAccess();
  const canManage = Boolean(access.canDevManage);

  const [q, setQ] = useState('');
  const [status, setStatus] = useState('');
  const [severity, setSeverity] = useState('');
  const [priority, setPriority] = useState('');
  const [assignee, setAssignee] = useState('');
  const [fixVersion, setFixVersion] = useState('');
  const [users, setUsers] = useState<AdminRecord[]>([]);

  const [detail, setDetail] = useState<BugItem | null>(null);
  const [editing, setEditing] = useState<BugItem | null>(null);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [linkDraft, setLinkDraft] = useState<LinkFormValue>({ url: '', kind: 'github_issue' });
  const [pendingLinks, setPendingLinks] = useState<BugLink[]>([]);
  const [currentLinks, setCurrentLinks] = useState<BugLink[]>([]);
  // #25 related tickets (many-to-many): shown inside the detail modal with add/remove, tickets are clickable to navigate
  const [detailTickets, setDetailTickets] = useState<BugLinkedTicket[]>([]);
  const [detailTicketsLoading, setDetailTicketsLoading] = useState(false);
  const [ticketDraft, setTicketDraft] = useState<number | null>(null);
  const [ticketLinking, setTicketLinking] = useState(false);
  const location = useLocation();
  const actionRef = useRef<ActionType | undefined>(undefined);
  // the refresh button's loading is now driven by the table's loading state
  const [tableLoading, setTableLoading] = useState(false);

  const reload = () => actionRef.current?.reload();

  useEffect(() => {
    (async () => {
      try {
        const res = await listAdmins({ page: 1, pageSize: 200 });
        setUsers(res.items || []);
      } catch {
        /* assignee list is best-effort */
      }
    })();
  }, []);

  const adminOptions = useMemo(
    () => users.map((u) => ({ label: u.username, value: u.username })),
    [users],
  );

  // destroyOnHidden unmounts the form each time the modal closes; on reopen it remounts with the latest initialValues,
  // so switching between create/edit leaves no prefill from the previous one
  const openCreate = () => {
    setEditing(null);
    setPendingLinks([]);
    setDrawerOpen(true);
  };

  const openEdit = (bug: BugItem) => {
    setEditing(bug);
    setPendingLinks(bug.links || []);
    setDrawerOpen(true);
  };

  const addLink = () => {
    const url = safeExternalHref(linkDraft.url);
    if (!url) {
      message.error(
        intl.formatMessage({
          id: 'pages.devBugs.form.invalidLink',
          defaultMessage: '链接必须是 http/https 绝对地址',
        }),
      );
      return;
    }
    setPendingLinks((prev) => [
      ...prev,
      { url, kind: linkDraft.kind, title: deriveBugLinkTitle(url, linkDraft.kind) },
    ]);
    setLinkDraft({ url: '', kind: 'github_issue' });
  };

  const onFinish = async (v: BugFormValues) => {
    try {
      if (editing) {
        await updateBug(editing.id, { ...v, links: pendingLinks });
        message.success(
          intl.formatMessage({ id: 'pages.devBugs.success.updated', defaultMessage: '缺陷已更新' }),
        );
      } else {
        await createBug({ ...v, links: pendingLinks, source: 'internal' });
        message.success(
          intl.formatMessage({
            id: 'pages.devBugs.success.submitted',
            defaultMessage: '缺陷已提交',
          }),
        );
      }
      reload();
      return true;
    } catch (error) {
      message.error(
        extractErrorMessage(
          error,
          editing
            ? intl.formatMessage({
                id: 'pages.devBugs.error.updateFailed',
                defaultMessage: '更新失败',
              })
            : intl.formatMessage({
                id: 'pages.devBugs.error.submitFailed',
                defaultMessage: '提交失败',
              }),
        ),
      );
      return false;
    }
  };

  const removeBug = async (bug: BugItem) => {
    try {
      await deleteBug(bug.id);
      message.success(
        intl.formatMessage({ id: 'pages.devBugs.success.deleted', defaultMessage: '已删除' }),
      );
      reload();
    } catch (error) {
      message.error(
        extractErrorMessage(
          error,
          intl.formatMessage({
            id: 'pages.devBugs.error.deleteFailed',
            defaultMessage: '删除失败',
          }),
        ),
      );
    }
  };

  const openDetail = async (bug: BugItem) => {
    setDetail(bug);
    setCurrentLinks(bug.links || []);
    setDetailTickets([]);
    setTicketDraft(null);
    setDetailTicketsLoading(true);
    try {
      setDetailTickets(await listBugTickets(bug.id));
    } catch {
      // a failed load of the related-ticket list does not block the detail display (reopen to retry)
    } finally {
      setDetailTicketsLoading(false);
    }
  };

  const addDetailTicket = async () => {
    if (!detail || !ticketDraft) return;
    setTicketLinking(true);
    try {
      await linkBugTicket(detail.id, ticketDraft);
      message.success(
        intl.formatMessage(
          { id: 'pages.devBugs.detail.ticketLinked', defaultMessage: '已关联工单 #{ticketId}' },
          { ticketId: ticketDraft },
        ),
      );
      setTicketDraft(null);
      setDetailTickets(await listBugTickets(detail.id));
    } catch (error) {
      message.error(
        extractErrorMessage(
          error,
          intl.formatMessage({
            id: 'pages.devBugs.detail.ticketLinkFailed',
            defaultMessage: '关联失败',
          }),
        ),
      );
    } finally {
      setTicketLinking(false);
    }
  };

  const removeDetailTicket = async (ticketId: number) => {
    if (!detail) return;
    try {
      await unlinkBugTicket(detail.id, ticketId);
      setDetailTickets((prev) => prev.filter((t) => t.id !== ticketId));
      message.success(
        intl.formatMessage({
          id: 'pages.devBugs.detail.ticketUnlinked',
          defaultMessage: '已解除关联',
        }),
      );
    } catch (error) {
      message.error(
        extractErrorMessage(
          error,
          intl.formatMessage({
            id: 'pages.devBugs.detail.ticketUnlinkFailed',
            defaultMessage: '解除失败',
          }),
        ),
      );
    }
  };

  // #25: the landing point of the ticket detail page's "clickable navigation" -- /dev/bugs?bugId=N opens the corresponding bug detail directly
  useEffect(() => {
    const query = (location as { query?: Record<string, string | undefined> }).query;
    const raw = query?.bugId;
    if (!raw) return;
    const bugId = Number(raw);
    if (!Number.isFinite(bugId) || bugId <= 0) return;
    getBug(bugId)
      .then((bug) => openDetail(bug))
      .catch(() => undefined);
    // locate once from the query at mount time only; openDetail is a stable reference to the setState in the closure
  }, [location]);

  const columns: ProColumns<BugItem>[] = [
    {
      title: intl.formatMessage({ id: 'pages.devBugs.field.title', defaultMessage: '标题' }),
      dataIndex: 'title',
      render: (_: unknown, bug: BugItem) => (
        <Space>
          <Button type="link" onClick={() => openDetail(bug)}>
            {bug.title}
          </Button>
          {(bug.links || []).slice(0, 3).map((l) => {
            const href = safeExternalHref(l.url);
            return (
              <Tooltip key={l.url} title={l.title || l.url}>
                {href ? (
                  <a href={href} target="_blank" rel="noreferrer">
                    {linkIcon(l.kind)}
                  </a>
                ) : (
                  linkIcon(l.kind)
                )}
              </Tooltip>
            );
          })}
          {(bug.links || []).length > 3 ? (
            <Tooltip
              title={intl.formatMessage(
                { id: 'pages.devBugs.tooltip.linkCount', defaultMessage: '共 {count} 条链接' },
                { count: bug.links?.length },
              )}
            >
              <Text type="secondary">+{bug.links!.length - 3}</Text>
            </Tooltip>
          ) : null}
        </Space>
      ),
    },
    {
      title: intl.formatMessage({ id: 'pages.devBugs.field.status', defaultMessage: '状态' }),
      dataIndex: 'status',
      width: 110,
      render: (_, bug) => (
        <Tag color={bugStatusColors[bug.status] || 'default'}>
          {bugStatusLabels[bug.status] || bug.status}
        </Tag>
      ),
    },
    {
      title: intl.formatMessage({ id: 'pages.devBugs.field.severity', defaultMessage: '严重度' }),
      dataIndex: 'severity',
      width: 90,
      render: (_, bug) =>
        bug.severity ? (
          <Tag color={bugSeverityColors[bug.severity] || 'default'}>
            {bugSeverityLabels[bug.severity] || bug.severity}
          </Tag>
        ) : (
          '-'
        ),
    },
    {
      title: intl.formatMessage({ id: 'pages.devBugs.field.priority', defaultMessage: '优先级' }),
      dataIndex: 'priority',
      width: 80,
      render: (_, bug) => (bug.priority ? bugPriorityLabels[bug.priority] || bug.priority : '-'),
    },
    {
      title: intl.formatMessage({ id: 'pages.devBugs.field.assignee', defaultMessage: '负责人' }),
      dataIndex: 'assignee',
      width: 100,
      render: (_, bug) => bug.assignee || '-',
    },
    {
      title: intl.formatMessage({ id: 'pages.devBugs.field.platform', defaultMessage: '平台' }),
      dataIndex: 'platform',
      width: 90,
      render: (_, bug) => (bug.platform ? bug.platform.toUpperCase() : '-'),
    },
    {
      title: intl.formatMessage({
        id: 'pages.devBugs.field.affectsVersion',
        defaultMessage: '影响版本',
      }),
      dataIndex: 'affectsVersion',
      width: 110,
      render: (_, bug) => bug.affectsVersion || '-',
    },
    {
      title: intl.formatMessage({
        id: 'pages.devBugs.field.fixVersion',
        defaultMessage: '修复版本',
      }),
      dataIndex: 'fixVersion',
      width: 110,
      render: (_, bug) => bug.fixVersion || '-',
    },
    {
      title: intl.formatMessage({ id: 'pages.devBugs.column.source', defaultMessage: '来源' }),
      dataIndex: 'source',
      width: 90,
      render: (_, bug) =>
        bug.source === 'ticket' ? (
          <Tag color="geekblue">
            <FormattedMessage id="pages.devBugs.source.ticket" defaultMessage="工单" />
          </Tag>
        ) : bug.source === 'player' ? (
          <Tag color="blue">
            <FormattedMessage id="pages.devBugs.source.player" defaultMessage="玩家" />
          </Tag>
        ) : (
          <Tag>
            <FormattedMessage id="pages.devBugs.source.internal" defaultMessage="内部" />
          </Tag>
        ),
    },
    {
      title: intl.formatMessage({ id: 'pages.devBugs.column.actions', defaultMessage: '操作' }),
      width: 150,
      render: (_: unknown, bug: BugItem) => (
        <Space>
          {canManage ? (
            <>
              <Button type="link" size="small" onClick={() => openEdit(bug)}>
                <FormattedMessage id="pages.devBugs.action.edit" defaultMessage="编辑" />
              </Button>
              <Popconfirm
                title={intl.formatMessage(
                  { id: 'pages.devBugs.confirm.delete', defaultMessage: '删除缺陷「{title}」？' },
                  { title: bug.title },
                )}
                onConfirm={() => removeBug(bug)}
              >
                <Button type="link" size="small" danger>
                  <FormattedMessage id="pages.devBugs.action.delete" defaultMessage="删除" />
                </Button>
              </Popconfirm>
            </>
          ) : (
            <Button type="link" size="small" onClick={() => openDetail(bug)}>
              <FormattedMessage id="pages.devBugs.action.detail" defaultMessage="详情" />
            </Button>
          )}
        </Space>
      ),
    },
  ];

  return (
    <PageContainer>
      <Card
        title={
          <Space>
            <BugOutlined />
            <FormattedMessage id="pages.devBugs.card.title" defaultMessage="缺陷追踪" />
          </Space>
        }
        extra={
          <Space wrap>
            <Input.Search
              placeholder={intl.formatMessage({
                id: 'pages.devBugs.filter.keyword',
                defaultMessage: '标题/描述关键词',
              })}
              value={q}
              onChange={(e) => setQ(e.target.value)}
              onSearch={() => {
                // filter changes return to page 1: the double trigger of params change and setPageInfo is merged by
                // ProTable's internal debounce + abort, so out-of-order data cannot appear
                actionRef.current?.setPageInfo?.({ current: 1 });
              }}
              style={{ width: 200 }}
              allowClear
            />
            <Select
              placeholder={intl.formatMessage({
                id: 'pages.devBugs.field.status',
                defaultMessage: '状态',
              })}
              value={status || undefined}
              onChange={(v) => {
                setStatus(v || '');
                actionRef.current?.setPageInfo?.({ current: 1 });
              }}
              allowClear
              style={{ width: 120 }}
              options={[...BUG_STATUS_FLOW, ...BUG_STATUS_TERMINALS].map((s) => ({
                label: bugStatusLabels[s],
                value: s,
              }))}
            />
            <Select
              placeholder={intl.formatMessage({
                id: 'pages.devBugs.field.severity',
                defaultMessage: '严重度',
              })}
              value={severity || undefined}
              onChange={(v) => {
                setSeverity(v || '');
                actionRef.current?.setPageInfo?.({ current: 1 });
              }}
              allowClear
              style={{ width: 110 }}
              options={Object.entries(bugSeverityLabels).map(([value, label]) => ({
                label,
                value,
              }))}
            />
            <Select
              placeholder={intl.formatMessage({
                id: 'pages.devBugs.field.priority',
                defaultMessage: '优先级',
              })}
              value={priority || undefined}
              onChange={(v) => {
                setPriority(v || '');
                actionRef.current?.setPageInfo?.({ current: 1 });
              }}
              allowClear
              style={{ width: 100 }}
              options={Object.entries(bugPriorityLabels).map(([value, label]) => ({
                label,
                value,
              }))}
            />
            <Select
              placeholder={intl.formatMessage({
                id: 'pages.devBugs.field.assignee',
                defaultMessage: '负责人',
              })}
              value={assignee || undefined}
              onChange={(v) => {
                setAssignee(v || '');
                actionRef.current?.setPageInfo?.({ current: 1 });
              }}
              allowClear
              showSearch
              style={{ width: 130 }}
              options={adminOptions}
            />
            <Input
              placeholder={intl.formatMessage({
                id: 'pages.devBugs.field.fixVersion',
                defaultMessage: '修复版本',
              })}
              value={fixVersion}
              onChange={(e) => {
                setFixVersion(e.target.value);
                actionRef.current?.setPageInfo?.({ current: 1 });
              }}
              style={{ width: 120 }}
              allowClear
            />
            <Button icon={<ReloadOutlined />} onClick={reload} loading={tableLoading}>
              <FormattedMessage id="pages.devBugs.action.refresh" defaultMessage="刷新" />
            </Button>
            {canManage ? (
              <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>
                <FormattedMessage id="pages.devBugs.action.create" defaultMessage="提交缺陷" />
              </Button>
            ) : null}
          </Space>
        }
      >
        <ProTable<BugItem>
          actionRef={actionRef}
          rowKey="id"
          columns={columns}
          search={false}
          options={false}
          toolBarRender={false}
          params={{ q, status, severity, priority, assignee, fixVersion }}
          request={async ({
            current = 1,
            pageSize = 20,
            q: keyword,
            status: statusFilter,
            severity: severityFilter,
            priority: priorityFilter,
            assignee: assigneeFilter,
            fixVersion: fixVersionFilter,
          }) => {
            try {
              const res = await listBugs({
                q: keyword ?? '',
                status: statusFilter ?? '',
                severity: severityFilter ?? '',
                priority: priorityFilter ?? '',
                assignee: assigneeFilter ?? '',
                fixVersion: fixVersionFilter ?? '',
                page: current,
                pageSize,
              });
              return { data: res.items || [], total: res.total || 0, success: true };
            } catch (error) {
              message.error(
                extractErrorMessage(
                  error,
                  intl.formatMessage({
                    id: 'pages.devBugs.error.loadFailed',
                    defaultMessage: '加载缺陷列表失败',
                  }),
                ),
              );
              return { data: [], total: 0, success: false };
            }
          }}
          onLoadingChange={(l) => setTableLoading(l === true)}
          pagination={{ pageSize: 20, showSizeChanger: true }}
        />
      </Card>

      <ModalForm<BugFormValues>
        title={
          editing
            ? intl.formatMessage(
                { id: 'pages.devBugs.modal.editTitle', defaultMessage: '编辑缺陷 #{id}' },
                { id: editing.id },
              )
            : intl.formatMessage({
                id: 'pages.devBugs.action.create',
                defaultMessage: '提交缺陷',
              })
        }
        width={720}
        open={drawerOpen}
        onOpenChange={setDrawerOpen}
        modalProps={{ destroyOnHidden: true }}
        layout="vertical"
        submitter={{
          searchConfig: {
            submitText: intl.formatMessage({
              id: 'pages.devBugs.form.submit',
              defaultMessage: '保存',
            }),
          },
        }}
        // the status default of triage used to sit on Form.Item initialValue; it is consolidated here into one
        // prefill source, avoiding initial-value priority ambiguity against the edited record's status
        initialValues={editing ?? { status: 'triage' }}
        onFinish={onFinish}
      >
        <Row gutter={12}>
          <Col span={12}>
            <Form.Item
              name="title"
              label={intl.formatMessage({
                id: 'pages.devBugs.field.title',
                defaultMessage: '标题',
              })}
              rules={[
                {
                  required: true,
                  message: intl.formatMessage({
                    id: 'pages.devBugs.form.titleRequired',
                    defaultMessage: '请输入标题',
                  }),
                },
              ]}
            >
              <Input
                placeholder={intl.formatMessage({
                  id: 'pages.devBugs.form.titlePlaceholder',
                  defaultMessage: '一句话描述缺陷',
                })}
              />
            </Form.Item>
          </Col>
          <Col span={6}>
            <Form.Item
              name="severity"
              label={intl.formatMessage({
                id: 'pages.devBugs.field.severity',
                defaultMessage: '严重度',
              })}
            >
              <Select
                allowClear
                placeholder={intl.formatMessage({
                  id: 'pages.devBugs.field.severity',
                  defaultMessage: '严重度',
                })}
                options={Object.entries(bugSeverityLabels).map(([value, label]) => ({
                  label,
                  value,
                }))}
              />
            </Form.Item>
          </Col>
          <Col span={6}>
            <Form.Item
              name="priority"
              label={intl.formatMessage({
                id: 'pages.devBugs.field.priority',
                defaultMessage: '优先级',
              })}
            >
              <Select
                allowClear
                placeholder={intl.formatMessage({
                  id: 'pages.devBugs.field.priority',
                  defaultMessage: '优先级',
                })}
                options={Object.entries(bugPriorityLabels).map(([value, label]) => ({
                  label,
                  value,
                }))}
              />
            </Form.Item>
          </Col>
        </Row>
        <Form.Item
          name="content"
          label={intl.formatMessage({
            id: 'pages.devBugs.form.content',
            defaultMessage: '详细描述',
          })}
        >
          <Input.TextArea
            rows={3}
            placeholder={intl.formatMessage({
              id: 'pages.devBugs.form.contentPlaceholder',
              defaultMessage: '现象、期望行为、实际行为',
            })}
          />
        </Form.Item>
        <Form.Item
          name="steps"
          label={intl.formatMessage({
            id: 'pages.devBugs.field.steps',
            defaultMessage: '复现步骤',
          })}
        >
          <Input.TextArea
            rows={3}
            placeholder="1. ...&#10;2. ...&#10;3. ..."
          />
        </Form.Item>
        <Row gutter={12}>
          <Col span={8}>
            <Form.Item
              name="reproducibility"
              label={intl.formatMessage({
                id: 'pages.devBugs.field.reproducibility',
                defaultMessage: '复现率',
              })}
            >
              <Select
                allowClear
                placeholder={intl.formatMessage({
                  id: 'pages.devBugs.field.reproducibility',
                  defaultMessage: '复现率',
                })}
                options={Object.entries(bugReproducibilityLabels).map(([value, label]) => ({
                  label,
                  value,
                }))}
              />
            </Form.Item>
          </Col>
          <Col span={8}>
            <Form.Item
              name="affectsVersion"
              label={intl.formatMessage({
                id: 'pages.devBugs.field.affectsVersion',
                defaultMessage: '影响版本',
              })}
            >
              <Input
                placeholder={intl.formatMessage({
                  id: 'pages.devBugs.form.affectsVersionPlaceholder',
                  defaultMessage: '如 1.4.2',
                })}
              />
            </Form.Item>
          </Col>
          <Col span={8}>
            <Form.Item
              name="fixVersion"
              label={intl.formatMessage({
                id: 'pages.devBugs.field.fixVersion',
                defaultMessage: '修复版本',
              })}
            >
              <Input
                placeholder={intl.formatMessage({
                  id: 'pages.devBugs.form.fixVersionPlaceholder',
                  defaultMessage: '如 1.4.3',
                })}
              />
            </Form.Item>
          </Col>
        </Row>
        <Row gutter={12}>
          <Col span={8}>
            <Form.Item
              name="platform"
              label={intl.formatMessage({
                id: 'pages.devBugs.field.platform',
                defaultMessage: '平台',
              })}
            >
              <Select
                allowClear
                placeholder={intl.formatMessage({
                  id: 'pages.devBugs.field.platform',
                  defaultMessage: '平台',
                })}
                options={bugPlatformOptions}
              />
            </Form.Item>
          </Col>
          <Col span={8}>
            <Form.Item
              name="assignee"
              label={intl.formatMessage({
                id: 'pages.devBugs.field.assignee',
                defaultMessage: '负责人',
              })}
            >
              <Select
                allowClear
                showSearch
                placeholder={intl.formatMessage({
                  id: 'pages.devBugs.field.assignee',
                  defaultMessage: '负责人',
                })}
                options={adminOptions}
              />
            </Form.Item>
          </Col>
          <Col span={8}>
            <Form.Item
              name="status"
              label={intl.formatMessage({
                id: 'pages.devBugs.field.status',
                defaultMessage: '状态',
              })}
            >
              <Select
                placeholder={intl.formatMessage({
                  id: 'pages.devBugs.field.status',
                  defaultMessage: '状态',
                })}
                options={[...BUG_STATUS_FLOW, ...BUG_STATUS_TERMINALS].map((s) => ({
                  label: bugStatusLabels[s],
                  value: s,
                }))}
              />
            </Form.Item>
          </Col>
        </Row>
        <Form.Item
          label={intl.formatMessage({
            id: 'pages.devBugs.form.linksLabel',
            defaultMessage: '外部链接（GitHub Issue/PR、Wiki、监控面板…）',
          })}
          required={false}
        >
          <Space.Compact style={{ width: '100%', marginBottom: 8 }}>
            <Select
              value={linkDraft.kind}
              onChange={(kind) => setLinkDraft((prev) => ({ ...prev, kind }))}
              style={{ width: 160 }}
              options={bugLinkKindOptions}
            />
            <Input
              placeholder="https://github.com/owner/repo/issues/1"
              value={linkDraft.url}
              onChange={(e) => setLinkDraft((prev) => ({ ...prev, url: e.target.value }))}
              onPressEnter={addLink}
            />
            <Button onClick={addLink}>
              <FormattedMessage id="pages.devBugs.form.addLink" defaultMessage="添加" />
            </Button>
          </Space.Compact>
          {pendingLinks.length > 0 ? (
            <Space wrap>
              {pendingLinks.map((l, i) => (
                <Tag
                  key={`${l.url}-${i}`}
                  closable
                  onClose={() => setPendingLinks((prev) => prev.filter((_, idx) => idx !== i))}
                  icon={linkIcon(l.kind)}
                >
                  {l.title || l.url}
                </Tag>
              ))}
            </Space>
          ) : (
            <Text type="secondary">
              <FormattedMessage
                id="pages.devBugs.form.linksEmptyHint"
                defaultMessage="暂无链接；GitHub 链接会自动生成「owner/repo#编号」标题"
              />
            </Text>
          )}
        </Form.Item>
      </ModalForm>

      <Modal
        title={detail ? `#${detail.id} ${detail.title}` : ''}
        open={Boolean(detail)}
        onCancel={() => setDetail(null)}
        footer={null}
        width={720}
      >
        {detail ? (
          <Space orientation="vertical" size={12} style={{ width: '100%' }}>
            <Space wrap>
              <Tag color={bugStatusColors[detail.status]}>{bugStatusLabels[detail.status]}</Tag>
              {detail.severity ? (
                <Tag color={bugSeverityColors[detail.severity]}>
                  {bugSeverityLabels[detail.severity]}
                </Tag>
              ) : null}
              {detail.priority ? (
                <Tag>{bugPriorityLabels[detail.priority] || detail.priority}</Tag>
              ) : null}
              {detail.platform ? <Tag>{detail.platform.toUpperCase()}</Tag> : null}
              {detail.affectsVersion ? (
                <Tag color="red">
                  <FormattedMessage
                    id="pages.devBugs.detail.affectsTag"
                    defaultMessage="影响 {version}"
                    values={{ version: detail.affectsVersion }}
                  />
                </Tag>
              ) : null}
              {detail.fixVersion ? (
                <Tag color="green">
                  <FormattedMessage
                    id="pages.devBugs.detail.fixTag"
                    defaultMessage="修复于 {version}"
                    values={{ version: detail.fixVersion }}
                  />
                </Tag>
              ) : null}
              {detail.reproducibility
                ? intl.formatMessage(
                    {
                      id: 'pages.devBugs.detail.reproducibilityPair',
                      defaultMessage: '{label}（{value}）',
                    },
                    {
                      label: bugReproducibilityLabels[detail.reproducibility],
                      value: detail.reproducibility,
                    },
                  )
                : null}
            </Space>
            {detail.content ? <Paragraph>{detail.content}</Paragraph> : null}
            {detail.steps ? (
              <>
                <Text strong>
                  <FormattedMessage id="pages.devBugs.field.steps" defaultMessage="复现步骤" />
                </Text>
                <Paragraph style={{ whiteSpace: 'pre-wrap' }}>{detail.steps}</Paragraph>
              </>
            ) : null}
            <Text type="secondary">
              {intl.formatMessage(
                {
                  id: 'pages.devBugs.detail.meta',
                  defaultMessage: '负责人 {assignee} · 创建 {createdAt} · 更新 {updatedAt}',
                },
                {
                  assignee: detail.assignee || '-',
                  createdAt: detail.createdAt,
                  updatedAt: detail.updatedAt,
                },
              )}
              {detail.playerId
                ? intl.formatMessage(
                    { id: 'pages.devBugs.detail.player', defaultMessage: ' · 玩家 {playerId}' },
                    { playerId: detail.playerId },
                  )
                : ''}
              {detail.serverId
                ? intl.formatMessage(
                    { id: 'pages.devBugs.detail.server', defaultMessage: ' · 区服 {serverId}' },
                    { serverId: detail.serverId },
                  )
                : ''}
              {detail.device
                ? intl.formatMessage(
                    { id: 'pages.devBugs.detail.device', defaultMessage: ' · {device} ({os})' },
                    { device: detail.device, os: detail.os || '-' },
                  )
                : ''}
            </Text>
            {currentLinks.length > 0 ? (
              <>
                <Text strong>
                  <FormattedMessage id="pages.devBugs.detail.links" defaultMessage="外部链接" />
                </Text>
                <Space wrap>
                  {currentLinks.map((l) => {
                    const href = safeExternalHref(l.url);
                    return (
                      <Button
                        key={l.url}
                        size="small"
                        icon={linkIcon(l.kind)}
                        href={href || undefined}
                        target="_blank"
                        rel="noreferrer"
                      >
                        {l.title || l.url}
                      </Button>
                    );
                  })}
                </Space>
              </>
            ) : null}
            <Text strong>
              <FormattedMessage id="pages.devBugs.detail.linkedTickets" defaultMessage="关联工单" />
            </Text>
            {detailTicketsLoading ? (
              <Spin size="small" />
            ) : detailTickets.length === 0 ? (
              <Text type="secondary">
                <FormattedMessage
                  id="pages.devBugs.detail.noLinkedTickets"
                  defaultMessage="暂无关联工单"
                />
              </Text>
            ) : (
              <Space orientation="vertical" size={4} style={{ width: '100%' }}>
                {detailTickets.map((t) => (
                  <Space key={t.id} wrap style={{ width: '100%' }}>
                    <a
                      href={`/support/tickets/${t.id}`}
                      onClick={(e) => {
                        e.preventDefault();
                        history.push(`/support/tickets/${t.id}`);
                      }}
                    >
                      #{t.id} {t.title}
                    </a>
                    <Tag color={linkedTicketStatusColors[t.status] || 'default'}>
                      {linkedTicketStatusText[t.status]
                        ? intl.formatMessage(linkedTicketStatusText[t.status])
                        : t.status}
                    </Tag>
                    {t.priority ? <Tag>{bugPriorityLabels[t.priority] || t.priority}</Tag> : null}
                    {t.gameId ? (
                      <Tag>
                        {t.gameId}/{t.env}
                      </Tag>
                    ) : null}
                    {canManage ? (
                      <Popconfirm
                        title={intl.formatMessage(
                          {
                            id: 'pages.devBugs.detail.ticketUnlinkConfirm',
                            defaultMessage: '解除与工单 #{ticketId} 的关联？',
                          },
                          { ticketId: t.id },
                        )}
                        onConfirm={() => removeDetailTicket(t.id)}
                      >
                        <Button type="link" size="small" danger>
                          <FormattedMessage
                            id="pages.devBugs.detail.ticketUnlink"
                            defaultMessage="解除关联"
                          />
                        </Button>
                      </Popconfirm>
                    ) : null}
                  </Space>
                ))}
              </Space>
            )}
            {canManage ? (
              <Space wrap>
                <InputNumber
                  min={1}
                  precision={0}
                  value={ticketDraft}
                  onChange={(v) => setTicketDraft(typeof v === 'number' ? v : null)}
                  placeholder={intl.formatMessage({
                    id: 'pages.devBugs.detail.ticketIdPlaceholder',
                    defaultMessage: '工单 ID',
                  })}
                  style={{ width: 140 }}
                />
                <Button
                  size="small"
                  icon={<PlusOutlined />}
                  disabled={!ticketDraft}
                  loading={ticketLinking}
                  onClick={addDetailTicket}
                >
                  <FormattedMessage
                    id="pages.devBugs.detail.ticketLink"
                    defaultMessage="添加关联"
                  />
                </Button>
              </Space>
            ) : null}
          </Space>
        ) : (
          <Empty />
        )}
      </Modal>
    </PageContainer>
  );
}
