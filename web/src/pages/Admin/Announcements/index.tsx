import React, { useCallback, useEffect, useRef, useState } from 'react';
import {
  App,
  Button,
  Card,
  DatePicker,
  Form,
  Input,
  Modal,
  Popconfirm,
  Select,
  Space,
  Switch,
  Table,
  Tag,
  Typography,
} from 'antd';
import type { Dayjs } from 'dayjs';
import { PageContainer } from '@ant-design/pro-components';
import { PlusOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import {
  createAnnouncement,
  deleteAnnouncement,
  listAnnouncements,
  updateAnnouncement,
  type AdminAnnouncement,
} from '@/services/api/announcements';
import { listGamesMeta } from '@/services/api/games';
import { useScope } from '@/hooks/useScopeReload';
import { extractErrorMessage } from '@/utils/errors';
import { formatDateTime } from '@/utils/format';

const { Text } = Typography;

type FormValues = {
  title: string;
  contentMd: string;
  audience: 'all' | 'role';
  role?: string;
  popup: boolean;
  active: boolean;
  range?: [Dayjs, Dayjs];
  gameIds?: string[];
};

/**
 * System announcement (broadcast) management page - admin-only.
 *
 * The "send message / broadcast" entry used to sit at the top of the **personal center's**
 * notification page (a primary button on `NotificationsTab` + `BroadcastModal`), but the
 * personal center is a page every user has, which is semantically wrong (docs/BUGS.md
 * BUG-021). The backend `/api/v1/admin/announcements` endpoints have existed all along with
 * **no frontend entry at all**, so announcements were effectively unusable; this page is
 * where that surface finally lands.
 *
 * Permission: route `access: 'canAdmin'`, consistent with the backend admin route group's
 * authorization model.
 */
export default function AnnouncementsPage() {
  const intl = useIntl();
  const { message } = App.useApp();
  // The intl mock in test environments returns a new reference every render; if t depended on
  // it, load would change every render too, so useEffect([load]) would fire over and over ->
  // infinite refetch. Forwarding through a ref keeps t's reference stable.
  const intlRef = useRef(intl);
  intlRef.current = intl;
  const t = useCallback(
    (id: string, fallback: string) =>
      intlRef.current.formatMessage({ id, defaultMessage: fallback }),
    [],
  );

  const [rows, setRows] = useState<AdminAnnouncement[]>([]);
  const [loading, setLoading] = useState(false);
  const [editing, setEditing] = useState<AdminAnnouncement | null>(null);
  const [open, setOpen] = useState(false);
  const [saving, setSaving] = useState(false);
  const [form] = Form.useForm<FormValues>();
  // #45: applicable-game filter - initial value comes from the top bar's global scope game and
  // is overwritten in sync after a game switch (same semantics as #43); "all" shows every
  // announcement. The multi-select's options come from the games list.
  const { scope, scopeKey } = useScope();
  const [gameFilter, setGameFilter] = useState<string>(() => scope.gameId || '');
  const [gameOptions, setGameOptions] = useState<{ value: string; label: string }[]>([]);

  useEffect(() => {
    setGameFilter(scope.gameId || '');
    // scopeKey is the linkage signal (derived from gameId:env); it changes along with the scope fields
  }, [scopeKey, scope.gameId, scope.env]);

  useEffect(() => {
    let cancelled = false;
    listGamesMeta()
      .then((r) => {
        if (cancelled) return;
        setGameOptions(
          r.games
            .filter((g): g is typeof g & { name: string } => Boolean(g.name))
            .map((g) => ({ value: g.name, label: g.aliasName || g.name })),
        );
      })
      .catch(() => {
        // A failed games-list load must not block announcement management (the dropdown keeps only the manually typed, already-bound values)
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const r = await listAnnouncements(gameFilter ? { gameId: gameFilter } : undefined);
      setRows(r.items);
    } catch (error) {
      message.error(
        extractErrorMessage(error, t('pages.announcements.error.load', '加载公告失败')),
      );
    } finally {
      setLoading(false);
    }
  }, [message, t, gameFilter]);

  useEffect(() => {
    void load();
  }, [load]);

  const openCreate = () => {
    setEditing(null);
    form.resetFields();
    form.setFieldsValue({ audience: 'all', popup: false, active: true });
    setOpen(true);
  };

  const openEdit = (row: AdminAnnouncement) => {
    setEditing(row);
    form.resetFields();
    form.setFieldsValue({
      title: row.title,
      contentMd: row.contentMd,
      audience: row.audience === 'role' ? 'role' : 'all',
      role: row.role,
      popup: row.popup,
      active: row.active,
      gameIds: row.gameIds ?? [],
    });
    setOpen(true);
  };

  const submit = async () => {
    // validateFields rejects on failure; not catching it would be an unhandled rejection
    // (antd renders the field errors itself, so this only needs to return quietly).
    let values: FormValues;
    try {
      values = await form.validateFields();
    } catch {
      return;
    }
    const draft = {
      title: values.title,
      contentMd: values.contentMd,
      audience: values.audience,
      // Clear role when audience=all, otherwise the backend may keep the previous role filter
      role: values.audience === 'role' ? values.role : undefined,
      popup: values.popup,
      active: values.active,
      startAt: values.range?.[0]?.toISOString(),
      endAt: values.range?.[1]?.toISOString(),
      // #45: always send explicitly (empty array = clear bindings -> visible to the whole
      // server); clearing the selection while editing is the only way to persist "whole server"
      // instead of keeping the old bindings
      gameIds: values.gameIds ?? [],
    };
    setSaving(true);
    try {
      if (editing) {
        await updateAnnouncement(editing.id, draft);
        message.success(t('pages.announcements.update.success', '公告已更新'));
      } else {
        await createAnnouncement(draft);
        message.success(t('pages.announcements.create.success', '公告已发布'));
      }
      setOpen(false);
      await load();
    } catch (error) {
      message.error(
        extractErrorMessage(error, t('pages.announcements.error.save', '保存公告失败')),
      );
    } finally {
      setSaving(false);
    }
  };

  const remove = async (row: AdminAnnouncement) => {
    try {
      await deleteAnnouncement(row.id);
      message.success(t('pages.announcements.delete.success', '公告已删除'));
      await load();
    } catch (error) {
      message.error(
        extractErrorMessage(error, t('pages.announcements.error.delete', '删除公告失败')),
      );
    }
  };

  return (
    <PageContainer
      title={t('pages.announcements.title', '系统公告 / 广播')}
      subTitle={t(
        'pages.announcements.subtitle',
        '面向全体用户或指定角色的公告。公告走用户侧 /announcements/active，弹窗型公告在用户登录后提示确认。',
      )}
      extra={[
        <Button
          key="create"
          type="primary"
          icon={<PlusOutlined />}
          onClick={openCreate}
          data-testid="announcement-create"
        >
          {t('pages.announcements.create', '发布公告')}
        </Button>,
      ]}
    >
      <Card
        extra={
          <Space size={8}>
            <Text type="secondary" style={{ fontSize: 12 }}>
              {t('pages.announcements.filter.game', '按游戏过滤')}
            </Text>
            <Select
              allowClear
              style={{ width: 200 }}
              data-testid="announcement-game-filter"
              placeholder={t('pages.announcements.filter.all', '全部游戏')}
              value={gameFilter || undefined}
              onChange={(v: unknown) => setGameFilter(typeof v === 'string' ? v : '')}
              options={gameOptions}
            />
          </Space>
        }
      >
        <Table<AdminAnnouncement>
          rowKey="id"
          loading={loading}
          dataSource={rows}
          pagination={{ pageSize: 20, hideOnSinglePage: true }}
          locale={{
            emptyText: t('pages.announcements.empty', '还没有公告'),
          }}
          columns={[
            {
              title: t('pages.announcements.column.title', '标题'),
              dataIndex: 'title',
              render: (v: string, row) => (
                // #15: subtitle (content preview) on its own line with single-line ellipsis
                // (hover for the full text), breathing room from the title - previously size=0
                // gave zero spacing and an 80-character full wrap crammed all the inline text together.
                <Space orientation="vertical" size={4}>
                  <Text strong>{v}</Text>
                  <Text
                    type="secondary"
                    style={{ fontSize: 12, maxWidth: 480 }}
                    ellipsis={{ tooltip: row.contentMd || v }}
                  >
                    {row.contentMd}
                  </Text>
                </Space>
              ),
            },
            {
              title: t('pages.announcements.column.audience', '受众'),
              dataIndex: 'audience',
              width: 160,
              render: (v: string, row) =>
                v === 'role' ? (
                  <Tag color="purple">
                    {t('pages.announcements.audience.role', '角色')}：{row.role || '-'}
                  </Tag>
                ) : (
                  <Tag color="blue">{t('pages.announcements.audience.all', '全体用户')}</Tag>
                ),
            },
            {
              // #45: bound games; unbound = visible to the whole server
              title: t('pages.announcements.column.games', '适用游戏'),
              dataIndex: 'gameIds',
              width: 180,
              render: (v?: string[]) =>
                v && v.length ? (
                  <Space wrap size={4}>
                    {v.map((g) => (
                      <Tag key={g} color="geekblue">
                        {g}
                      </Tag>
                    ))}
                  </Space>
                ) : (
                  <Tag color="green">{t('pages.announcements.games.all', '全服可见')}</Tag>
                ),
            },
            {
              title: t('pages.announcements.column.flags', '标记'),
              width: 200,
              render: (_, row) => (
                <Space wrap size={4}>
                  <Tag color={row.active ? 'success' : 'default'}>
                    {row.active
                      ? t('pages.announcements.flag.active', '生效中')
                      : t('pages.announcements.flag.inactive', '已停用')}
                  </Tag>
                  {row.popup && (
                    <Tag color="orange">{t('pages.announcements.flag.popup', '弹窗提示')}</Tag>
                  )}
                </Space>
              ),
            },
            {
              title: t('pages.announcements.column.updatedAt', '更新时间'),
              dataIndex: 'updatedAt',
              width: 180,
              render: (v?: string) => (v ? formatDateTime(v) : '-'),
            },
            {
              title: t('pages.announcements.column.actions', '操作'),
              width: 160,
              render: (_, row) => (
                <Space>
                  <Button
                    type="link"
                    size="small"
                    onClick={() => openEdit(row)}
                    data-testid={`announcement-edit-${row.id}`}
                  >
                    {t('pages.announcements.action.edit', '编辑')}
                  </Button>
                  <Popconfirm
                    title={t('pages.announcements.delete.confirm', '确认删除该公告？')}
                    okText={t('pages.announcements.delete.ok', '确认')}
                    cancelText={t('pages.announcements.delete.cancel', '取消')}
                    okButtonProps={
                      { 'data-testid': `announcement-delete-confirm-${row.id}` } as never
                    }
                    onConfirm={() => void remove(row)}
                  >
                    <Button
                      type="link"
                      size="small"
                      danger
                      data-testid={`announcement-delete-${row.id}`}
                    >
                      {t('pages.announcements.action.delete', '删除')}
                    </Button>
                  </Popconfirm>
                </Space>
              ),
            },
          ]}
        />
      </Card>

      <Modal
        open={open}
        title={
          editing
            ? t('pages.announcements.modal.edit', '编辑公告')
            : t('pages.announcements.modal.create', '发布公告')
        }
        onCancel={() => setOpen(false)}
        onOk={() => void submit()}
        confirmLoading={saving}
        okText={t('pages.announcements.modal.ok', '保存')}
        cancelText={t('pages.announcements.modal.cancel', '取消')}
        // Locate by testid rather than button text: antd 6 may split button text into child nodes
        okButtonProps={{ 'data-testid': 'announcement-save' } as never}
        cancelButtonProps={{ 'data-testid': 'announcement-cancel' } as never}
        destroyOnHidden
        width={640}
      >
        <Form form={form} layout="vertical" preserve={false}>
          <Form.Item
            name="title"
            label={t('pages.announcements.field.title', '标题')}
            rules={[
              {
                required: true,
                message: t('pages.announcements.field.title.required', '请填写标题'),
              },
            ]}
          >
            <Input
              placeholder={t('pages.announcements.field.title.placeholder', '一句话说清公告主题')}
              data-testid="announcement-title"
            />
          </Form.Item>
          <Form.Item
            name="contentMd"
            label={t('pages.announcements.field.content', '正文（Markdown）')}
            extra={t(
              'pages.announcements.field.content.syntaxHint',
              '支持子集：#/##/### 标题、- 列表、1. 有序、**粗体**、*斜体*、`代码`、[链接](https://…)；其余写法按原文展示',
            )}
            rules={[
              {
                required: true,
                message: t('pages.announcements.field.content.required', '请填写正文'),
              },
            ]}
          >
            <Input.TextArea rows={6} data-testid="announcement-content" />
          </Form.Item>
          <Space size="large" wrap align="start">
            <Form.Item
              name="audience"
              label={t('pages.announcements.field.audience', '受众')}
              rules={[{ required: true }]}
            >
              <Select
                style={{ width: 160 }}
                data-testid="announcement-audience"
                options={[
                  { value: 'all', label: t('pages.announcements.audience.all', '全体用户') },
                  { value: 'role', label: t('pages.announcements.audience.role', '指定角色') },
                ]}
              />
            </Form.Item>
            {/* Hidden when audience=all: leaving it visible would make admins think role still applies */}
            <Form.Item noStyle shouldUpdate={(prev, next) => prev.audience !== next.audience}>
              {({ getFieldValue }) =>
                getFieldValue('audience') === 'role' ? (
                  <Form.Item
                    name="role"
                    label={t('pages.announcements.field.role', '角色名')}
                    rules={[
                      {
                        required: true,
                        message: t('pages.announcements.field.role.required', '请填写角色名'),
                      },
                    ]}
                  >
                    <Input
                      style={{ width: 160 }}
                      placeholder="admin"
                      data-testid="announcement-role"
                    />
                  </Form.Item>
                ) : null
              }
            </Form.Item>
            <Form.Item
              name="popup"
              label={t('pages.announcements.field.popup', '登录后弹窗提示')}
              valuePropName="checked"
            >
              <Switch data-testid="announcement-popup" />
            </Form.Item>
            <Form.Item
              name="active"
              label={t('pages.announcements.field.active', '立即生效')}
              valuePropName="checked"
            >
              <Switch data-testid="announcement-active" />
            </Form.Item>
          </Space>
          <Form.Item
            name="range"
            label={t('pages.announcements.field.range', '生效时间区间（可选）')}
          >
            <DatePicker.RangePicker showTime />
          </Form.Item>
          {/* #45: bound-games multi-select - no selection = visible to the whole server; sent
              explicitly while editing (clearing = whole server), options come from the games
              list (same source as the top bar scope's gameId) */}
          <Form.Item
            name="gameIds"
            label={t('pages.announcements.field.gameIds', '适用游戏（可多选，不选=全服可见）')}
          >
            <Select
              mode="multiple"
              allowClear
              placeholder={t('pages.announcements.field.gameIds.placeholder', '不选=全服可见')}
              data-testid="announcement-game-ids"
              options={gameOptions}
            />
          </Form.Item>
        </Form>
      </Modal>
    </PageContainer>
  );
}
