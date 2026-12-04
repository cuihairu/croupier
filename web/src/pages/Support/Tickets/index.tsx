import React, { useEffect, useRef, useState } from 'react';
import { App, Card, Space, Button, Input, Select, Tag, Form, Dropdown } from 'antd';
import {
  ModalForm,
  PageContainer,
  ProTable,
  type ActionType,
  type ProColumns,
} from '@ant-design/pro-components';
import type { MenuProps } from 'antd';
import { listAdmins, type AdminRecord } from '@/services/api/permissions';
import { FormattedMessage, history, useIntl } from '@umijs/max';
import {
  listTickets,
  listTicketFilterOptions,
  createTicket,
  updateTicket,
  deleteTicket,
  transitionTicket,
  type TicketPayload,
} from '@/services/api/support';
import { useAccess } from '@umijs/max';
import { extractErrorMessage } from '@/utils/errors';
import { formatDateTime } from '@/utils/format';
import ServerOptionsSelect from '@/components/ServerOptionsSelect';
import { useScope } from '@/hooks/useScopeReload';

type TicketPriority = 'urgent' | 'high' | 'normal' | 'low';
type TicketStatus = 'open' | 'in_progress' | 'resolved' | 'closed';

type SupportTicket = {
  id: number;
  title: string;
  content?: string;
  category?: string;
  priority?: TicketPriority | string;
  status?: TicketStatus | string;
  assignee?: string;
  tags?: string[];
  playerId?: string;
  contact?: string;
  gameId?: string;
  env?: string;
  source?: string;
  updatedAt?: string;
};

type SupportAccess = {
  canSupportManage?: boolean;
};

type IntlMessage = { id: string; defaultMessage: string };

const ticketStatuses: TicketStatus[] = ['open', 'in_progress', 'resolved', 'closed'];

const priorityColors: Record<TicketPriority, string> = {
  urgent: 'red',
  high: 'volcano',
  normal: 'blue',
  low: 'default',
};

const priorityLabels: Record<TicketPriority, IntlMessage> = {
  urgent: { id: 'pages.tickets.priority.urgent', defaultMessage: '紧急' },
  high: { id: 'pages.tickets.priority.high', defaultMessage: '高' },
  normal: { id: 'pages.tickets.priority.normal', defaultMessage: '普通' },
  low: { id: 'pages.tickets.priority.low', defaultMessage: '低' },
};

const statusColors: Record<TicketStatus, string> = {
  open: 'gold',
  in_progress: 'blue',
  resolved: 'green',
  closed: 'default',
};

const statusLabels: Record<TicketStatus, IntlMessage> = {
  open: { id: 'pages.tickets.status.open', defaultMessage: '打开' },
  in_progress: { id: 'pages.tickets.status.inProgress', defaultMessage: '处理中' },
  resolved: { id: 'pages.tickets.status.resolved', defaultMessage: '已解决' },
  closed: { id: 'pages.tickets.status.closed', defaultMessage: '已关闭' },
};

function isTicketPriority(value: string): value is TicketPriority {
  return value in priorityLabels;
}

function isTicketStatus(value: string): value is TicketStatus {
  return value in statusLabels;
}

export default function SupportTicketsPage() {
  const { message, modal } = App.useApp();
  const intl = useIntl();
  const actionRef = useRef<ActionType | undefined>(undefined);
  const [q, setQ] = useState('');
  const [status, setStatus] = useState<string>('');
  const [priority, setPriority] = useState<string>('');
  const [category, setCategory] = useState<string>('');
  const [assignee, setAssignee] = useState<string>('');
  const [open, setOpen] = useState(false);
  const [editing, setEditing] = useState<SupportTicket | null>(null);
  const access = (useAccess?.() || {}) as SupportAccess;
  const [users, setUsers] = useState<AdminRecord[]>([]);
  // #21: the game/env filters were removed -- list ownership is decided by the top-bar scope (X-Game-ID/X-Env);
  // scopeKey subscribes to the global selector; switching games triggers ProTable to resend the request (same family as #38)
  const { scopeKey } = useScope();
  const [optionEpoch, setOptionEpoch] = useState(0);

  useEffect(() => {
    (async () => {
      try {
        const res = await listAdmins({ page: 1, pageSize: 200 });
        setUsers(res.items || []);
      } catch {}
    })();
  }, []);

  // filter-options shares a single request: the category/assignee dropdowns share one aggregated result,
  // and on epoch changes (after a write) the two dropdowns' separate refetches still coalesce into one request
  const filterReqRef = useRef<ReturnType<typeof listTicketFilterOptions> | null>(null);
  const fetchFilterOptions = () => {
    filterReqRef.current ??= listTicketFilterOptions().finally(() => {
      filterReqRef.current = null;
    });
    return filterReqRef.current;
  };

  // refresh both the table and the option counts after a data change
  const reloadTable = () => {
    actionRef.current?.reload();
    setOptionEpoch((e) => e + 1);
  };

  const priTag = (v?: string) => {
    if (!v) return '-';
    const known = isTicketPriority(v);
    return (
      <Tag color={known ? priorityColors[v] : 'default'}>
        {known ? intl.formatMessage(priorityLabels[v]) : v}
      </Tag>
    );
  };
  const stTag = (v?: string) => {
    if (!v) return '-';
    const known = isTicketStatus(v);
    return (
      <Tag color={known ? statusColors[v] : 'default'}>
        {known ? intl.formatMessage(statusLabels[v]) : v}
      </Tag>
    );
  };

  // destroyOnHidden unmounts the form each time the modal closes; on reopen it remounts with the latest initialValues,
  // so switching between create/edit never carries over the previous prefilled values
  const openAdd = () => {
    setEditing(null);
    setOpen(true);
  };
  const openEdit = (rec: SupportTicket) => {
    setEditing(rec);
    setOpen(true);
  };
  const onFinish = async (v: TicketPayload) => {
    // the original implementation shows no local error toast (the global request interceptor already toasts); on failure the modal stays open
    try {
      if (editing) {
        await updateTicket(editing.id, v);
      } else {
        await createTicket(v);
      }
      reloadTable();
      return true;
    } catch {
      return false;
    }
  };
  const onDelete = (rec: SupportTicket) => {
    modal.confirm({
      title: intl.formatMessage({
        id: 'pages.tickets.deleteConfirm.title',
        defaultMessage: '删除工单',
      }),
      content: intl.formatMessage(
        { id: 'pages.tickets.deleteConfirm.content', defaultMessage: '确定删除工单“{title}”？' },
        { title: rec.title },
      ),
      onOk: async () => {
        await deleteTicket(rec.id);
        reloadTable();
      },
    });
  };

  const transition = async (rec: SupportTicket, status: TicketStatus) => {
    await transitionTicket(rec.id, { status });
    reloadTable();
  };

  const transitionMenu = (rec: SupportTicket): MenuProps['items'] =>
    ticketStatuses
      .filter((s) => s !== rec.status)
      .map((s) => ({
        key: s,
        label: intl.formatMessage(statusLabels[s]),
      }));

  const columns: ProColumns<SupportTicket>[] = [
    {
      title: intl.formatMessage({ id: 'pages.tickets.field.title', defaultMessage: '标题' }),
      dataIndex: 'title',
    },
    {
      title: intl.formatMessage({ id: 'pages.tickets.field.category', defaultMessage: '分类' }),
      dataIndex: 'category',
    },
    {
      title: intl.formatMessage({ id: 'pages.tickets.field.priority', defaultMessage: '优先级' }),
      dataIndex: 'priority',
      render: (_, row) => priTag(row.priority),
    },
    {
      title: intl.formatMessage({ id: 'pages.tickets.field.status', defaultMessage: '状态' }),
      dataIndex: 'status',
      render: (_, row) => stTag(row.status),
    },
    {
      title: intl.formatMessage({ id: 'pages.tickets.field.assignee', defaultMessage: '处理人' }),
      dataIndex: 'assignee',
    },
    {
      title: intl.formatMessage({ id: 'pages.tickets.field.gameEnv', defaultMessage: '游戏/环境' }),
      render: (_, r: SupportTicket) => `${r.gameId || ''}/${r.env || ''}`,
    },
    {
      title: intl.formatMessage({
        id: 'pages.tickets.field.updatedAt',
        defaultMessage: '更新时间',
      }),
      dataIndex: 'updatedAt',
      render: (_, row) => formatDateTime(row.updatedAt ?? ''),
    },
    {
      title: intl.formatMessage({ id: 'pages.tickets.field.actions', defaultMessage: '操作' }),
      render: (_, r: SupportTicket) => (
        <Space>
          <Button size="small" onClick={() => history.push(`/support/tickets/${r.id}`)}>
            <FormattedMessage id="pages.tickets.action.viewDetail" defaultMessage="查看详情" />
          </Button>
          {access.canSupportManage && (
            <Button size="small" onClick={() => openEdit(r)}>
              <FormattedMessage id="pages.tickets.action.edit" defaultMessage="编辑" />
            </Button>
          )}
          {access.canSupportManage && (
            <Button size="small" danger onClick={() => onDelete(r)}>
              <FormattedMessage id="pages.tickets.action.delete" defaultMessage="删除" />
            </Button>
          )}
          {access.canSupportManage && (
            <Dropdown
              menu={{
                items: transitionMenu(r),
                onClick: ({ key }) => {
                  const nextStatus = String(key);
                  if (isTicketStatus(nextStatus)) {
                    transition(r, nextStatus);
                  }
                },
              }}
              trigger={['click']}
            >
              <Button size="small">
                <FormattedMessage id="pages.tickets.action.transitionTo" defaultMessage="流转为" />
              </Button>
            </Dropdown>
          )}
        </Space>
      ),
    },
  ];

  return (
    <PageContainer>
      <Card
        title={intl.formatMessage({ id: 'pages.tickets.card.title', defaultMessage: '工单系统' })}
        extra={
          <Space>
            <Input
              placeholder={intl.formatMessage({
                id: 'pages.tickets.search.keyword',
                defaultMessage: '关键词',
              })}
              value={q}
              onChange={(e) => setQ(e.target.value)}
              style={{ width: 180 }}
            />
            <Select
              placeholder={intl.formatMessage({
                id: 'pages.tickets.field.status',
                defaultMessage: '状态',
              })}
              value={status}
              onChange={(v) => {
                setStatus(v);
                // filter changes go back to page 1: the double trigger from the params change and setPageInfo is coalesced by
                // ProTable's internal debounce + abort, so out-of-order data never appears
                actionRef.current?.setPageInfo?.({ current: 1 });
              }}
              allowClear
              style={{ width: 140 }}
              options={[
                { label: intl.formatMessage(statusLabels.open), value: 'open' },
                { label: intl.formatMessage(statusLabels.in_progress), value: 'in_progress' },
                { label: intl.formatMessage(statusLabels.resolved), value: 'resolved' },
                { label: intl.formatMessage(statusLabels.closed), value: 'closed' },
              ]}
            />
            <Select
              placeholder={intl.formatMessage({
                id: 'pages.tickets.field.priority',
                defaultMessage: '优先级',
              })}
              value={priority}
              onChange={(v) => {
                setPriority(v);
                actionRef.current?.setPageInfo?.({ current: 1 });
              }}
              allowClear
              style={{ width: 140 }}
              options={[
                { label: intl.formatMessage(priorityLabels.low), value: 'low' },
                { label: intl.formatMessage(priorityLabels.normal), value: 'normal' },
                { label: intl.formatMessage(priorityLabels.high), value: 'high' },
                { label: intl.formatMessage(priorityLabels.urgent), value: 'urgent' },
              ]}
            />
            <ServerOptionsSelect
              placeholder={intl.formatMessage({
                id: 'pages.tickets.field.category',
                defaultMessage: '分类',
              })}
              value={category}
              onChange={(v) => {
                setCategory(v ?? '');
                actionRef.current?.setPageInfo?.({ current: 1 });
              }}
              fetchOptions={async () =>
                (await fetchFilterOptions()).categories.map((o) => ({
                  value: o.name,
                  label: o.name,
                  count: o.count,
                }))
              }
              epoch={optionEpoch}
              style={{ width: 140 }}
            />
            <ServerOptionsSelect
              placeholder={intl.formatMessage({
                id: 'pages.tickets.field.assignee',
                defaultMessage: '处理人',
              })}
              value={assignee}
              onChange={(v) => {
                setAssignee(v ?? '');
                actionRef.current?.setPageInfo?.({ current: 1 });
              }}
              fetchOptions={async () =>
                (await fetchFilterOptions()).assignees.map((o) => ({
                  value: o.name,
                  label: o.name,
                  count: o.count,
                }))
              }
              epoch={optionEpoch}
              style={{ width: 140 }}
            />
            <Button
              type="primary"
              onClick={() => {
                // go back to page 1 and re-query: when already on page 1 setPageInfo does not fire a request,
                // so reload backstops it; off page 1 the double trigger coalesces through debounce + abort
                actionRef.current?.setPageInfo?.({ current: 1 });
                actionRef.current?.reload();
              }}
            >
              <FormattedMessage id="pages.tickets.search.submit" defaultMessage="查询" />
            </Button>
            {access.canSupportManage && (
              <Button onClick={openAdd}>
                <FormattedMessage id="pages.tickets.action.create" defaultMessage="新建工单" />
              </Button>
            )}
          </Space>
        }
      >
        <ProTable<SupportTicket>
          actionRef={actionRef}
          rowKey="id"
          columns={columns}
          search={false}
          options={false}
          toolBarRender={false}
          params={{ q, status, priority, category, assignee, scopeKey }}
          request={async ({
            current = 1,
            pageSize = 20,
            q: qFilter,
            status: statusFilter,
            priority: priorityFilter,
            category: categoryFilter,
            assignee: assigneeFilter,
          }) => {
            try {
              const res = await listTickets({
                q: qFilter ?? '',
                status: statusFilter ?? '',
                priority: priorityFilter ?? '',
                category: categoryFilter ?? '',
                assignee: assigneeFilter ?? '',
                page: current,
                size: pageSize,
              });
              return { data: res.tickets || [], total: res.total || 0, success: true };
            } catch (error) {
              message.error(
                extractErrorMessage(
                  error,
                  intl.formatMessage({
                    id: 'pages.tickets.loadFailed',
                    defaultMessage: '加载工单失败',
                  }),
                ),
              );
              return { data: [], total: 0, success: false };
            }
          }}
          pagination={{ pageSize: 20, showSizeChanger: true }}
        />

        <ModalForm<TicketPayload>
          title={
            editing
              ? intl.formatMessage({
                  id: 'pages.tickets.modal.editTitle',
                  defaultMessage: '编辑工单',
                })
              : intl.formatMessage({
                  id: 'pages.tickets.modal.createTitle',
                  defaultMessage: '新建工单',
                })
          }
          open={open}
          onOpenChange={setOpen}
          modalProps={{ destroyOnHidden: true }}
          width={520}
          layout="vertical"
          submitter={{
            searchConfig: {
              submitText: intl.formatMessage({
                id: 'pages.tickets.modal.submit',
                defaultMessage: '确定',
              }),
            },
          }}
          initialValues={editing ?? { priority: 'normal', status: 'open' }}
          onFinish={onFinish}
        >
          <Form.Item
            label={intl.formatMessage({ id: 'pages.tickets.field.title', defaultMessage: '标题' })}
            name="title"
            rules={[
              {
                required: true,
                message: intl.formatMessage({
                  id: 'pages.tickets.form.titleRequired',
                  defaultMessage: '请输入标题',
                }),
              },
            ]}
          >
            <Input />
          </Form.Item>
          <Form.Item
            label={intl.formatMessage({
              id: 'pages.tickets.field.content',
              defaultMessage: '内容',
            })}
            name="content"
          >
            <Input.TextArea rows={4} />
          </Form.Item>
          <Form.Item
            label={intl.formatMessage({
              id: 'pages.tickets.field.category',
              defaultMessage: '分类',
            })}
            name="category"
          >
            <Input />
          </Form.Item>
          <Form.Item
            label={intl.formatMessage({
              id: 'pages.tickets.field.priority',
              defaultMessage: '优先级',
            })}
            name="priority"
          >
            <Select
              options={[
                { label: intl.formatMessage(priorityLabels.low), value: 'low' },
                { label: intl.formatMessage(priorityLabels.normal), value: 'normal' },
                { label: intl.formatMessage(priorityLabels.high), value: 'high' },
                { label: intl.formatMessage(priorityLabels.urgent), value: 'urgent' },
              ]}
            />
          </Form.Item>
          <Form.Item
            label={intl.formatMessage({ id: 'pages.tickets.field.status', defaultMessage: '状态' })}
            name="status"
          >
            <Select
              options={[
                { label: intl.formatMessage(statusLabels.open), value: 'open' },
                { label: intl.formatMessage(statusLabels.in_progress), value: 'in_progress' },
                { label: intl.formatMessage(statusLabels.resolved), value: 'resolved' },
                { label: intl.formatMessage(statusLabels.closed), value: 'closed' },
              ]}
            />
          </Form.Item>
          <Form.Item
            label={intl.formatMessage({
              id: 'pages.tickets.field.assignee',
              defaultMessage: '处理人',
            })}
            name="assignee"
          >
            <Select
              allowClear
              showSearch
              options={users.map((u) => ({ label: u.username, value: u.username }))}
            />
          </Form.Item>
          <Form.Item
            label={intl.formatMessage({ id: 'pages.tickets.field.tags', defaultMessage: '标签' })}
            name="tags"
          >
            <Input placeholder="," />
          </Form.Item>
          <Form.Item
            label={intl.formatMessage({
              id: 'pages.tickets.field.playerId',
              defaultMessage: '玩家ID',
            })}
            name="playerId"
          >
            <Input />
          </Form.Item>
          <Form.Item
            label={intl.formatMessage({
              id: 'pages.tickets.field.contact',
              defaultMessage: '联系方式',
            })}
            name="contact"
          >
            <Input />
          </Form.Item>
          {/* #21: game/env are no longer filled in the form -- ticket ownership follows the top-bar scope, stamped server-side on persistence */}
          <Form.Item
            label={intl.formatMessage({ id: 'pages.tickets.field.source', defaultMessage: '来源' })}
            name="source"
          >
            <Input />
          </Form.Item>
        </ModalForm>
      </Card>
    </PageContainer>
  );
}
