import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Alert, Button, Card, Space, Table, Form, Input, App, Tag, Empty } from 'antd';
import { ModalForm, PageContainer } from '@ant-design/pro-components';
import { FormattedMessage, history, useAccess, useIntl } from '@umijs/max';
import type { ColumnsType } from 'antd/es/table';
import { listMyGames, type Game as GameMeta } from '@/services/api';
import {
  listGameEnvs,
  addGameEnv,
  updateGameEnv,
  deleteGameEnv,
  type GameEnv,
} from '@/services/api/envs';
import { getScope, subscribeScope } from '@/stores/scope';

// Game create/edit has moved off this page: see the standalone /system/games page (games:write permission).
export default function GamesEnvsPage() {
  const { message, modal } = App.useApp();
  const intl = useIntl();
  // useIntl's mock returns a new instance on every render; callbacks fetch copy via a ref, keeping intl out of loadEnvs's dependencies to avoid duplicate requests
  const intlRef = useRef(intl);
  intlRef.current = intl;
  const access = useAccess();
  const [games, setGames] = useState<GameMeta[]>([]);
  const [gamesLoaded, setGamesLoaded] = useState(false);
  const [scopeGameId, setScopeGameId] = useState<string | undefined>(
    () => getScope().gameId || undefined,
  );
  const [envs, setEnvs] = useState<GameEnv[]>([]);
  const [loading, setLoading] = useState(false);

  const [addOpen, setAddOpen] = useState(false);
  const [editOpen, setEditOpen] = useState(false);
  const [editing, setEditing] = useState<GameEnv | null>(null);

  // The game data source shares origin with the global selector: the /profile/games authorized view (admin sees all, others are
  // filtered by admin_game_env_scopes). The page no longer consumes the full /games list and offers no game switching
  // independent of the global selector -- the target game always equals scope.gameId (the business game_id),
  // and the backend environment endpoint does one more authorization check on that (game, env).
  const loadGames = useCallback(async () => {
    const resp = await listMyGames();
    setGames(resp.games || []);
    setGamesLoaded(true);
  }, []);

  const loadEnvs = useCallback(
    async (gid?: string) => {
      if (!gid) return;
      setLoading(true);
      try {
        const res = await listGameEnvs(gid);
        setEnvs(res.envs || []);
      } catch (e) {
        const errMsg =
          e instanceof Error
            ? e.message
            : intlRef.current.formatMessage({
                id: 'pages.gamesEnvs.error.operationFailed',
                defaultMessage: '操作失败',
              });
        message.error(errMsg || 'Load failed');
      } finally {
        setLoading(false);
      }
    },
    [message],
  );

  useEffect(() => {
    loadGames();
  }, [loadGames]);

  useEffect(() => {
    const off = subscribeScope((scope) => {
      setScopeGameId(scope.gameId || undefined);
    });
    const onStorage = () => {
      setScopeGameId(localStorage.getItem('game_id') || undefined);
    };
    window.addEventListener('storage', onStorage);
    return () => {
      off();
      window.removeEventListener('storage', onStorage);
    };
  }, []);

  // scope.gameId is the business game_id (=Name); the authorized view's name shares the same origin, so it addresses directly
  const current = useMemo(
    () => games.find((g) => Boolean(g.name) && g.name === scopeGameId),
    [games, scopeGameId],
  );
  const currentKey = current?.name;

  useEffect(() => {
    if (currentKey) loadEnvs(currentKey);
  }, [currentKey, loadEnvs]);

  const columns: ColumnsType<GameEnv> = useMemo(
    () => [
      {
        title: 'Env',
        dataIndex: 'env',
        width: 220,
        render: (v, rec) => <Tag color={rec.color || 'default'}>{v}</Tag>,
      },
      { title: 'Description', dataIndex: 'description', ellipsis: true },
      {
        title: 'Actions',
        key: 'actions',
        width: 180,
        render: (_, rec) => (
          <Space>
            <Button
              size="small"
              onClick={() => {
                setEditing(rec);
                setEditOpen(true);
              }}
            >
              Edit
            </Button>
            <Button
              size="small"
              danger
              onClick={async () => {
                modal.confirm({
                  title: 'Delete Env',
                  content: `Delete env "${rec.env}"?`,
                  onOk: async () => {
                    await deleteGameEnv(currentKey!, { env: rec.env });
                    message.success('Deleted');
                    loadEnvs(currentKey);
                  },
                });
              }}
            >
              Delete
            </Button>
          </Space>
        ),
      },
    ],
    [currentKey, loadEnvs, message, modal],
  );

  const onAdd = async (v: GameEnv) => {
    try {
      await addGameEnv(currentKey!, v.env, v.description, v.color);
      message.success('Added');
      loadEnvs(currentKey);
      return true;
    } catch {
      // The original implementation had no local error popup (the global interceptor already toasts); on failure the modal stays open
      return false;
    }
  };
  const onEdit = async (v: GameEnv) => {
    if (!editing) return false;
    try {
      await updateGameEnv(currentKey!, editing.env, v.env, v.description, v.color);
      message.success('Updated');
      loadEnvs(currentKey);
      return true;
    } catch {
      // The original implementation had no local error popup (the global interceptor already toasts); on failure the modal stays open
      return false;
    }
  };

  const emptyState = !scopeGameId ? (
    <Empty
      image={Empty.PRESENTED_IMAGE_SIMPLE}
      description={
        <FormattedMessage
          id="pages.gamesEnvs.empty.noScope"
          defaultMessage="尚未选择游戏：请使用顶部全局游戏选择器选定作用域。"
        />
      }
    />
  ) : gamesLoaded && !current ? (
    <Empty
      image={Empty.PRESENTED_IMAGE_SIMPLE}
      description={
        <FormattedMessage
          id="pages.gamesEnvs.empty.notAuthorized"
          defaultMessage="当前游戏不在你的授权范围内，请联系管理员授予该游戏的环境权限。"
        />
      }
    />
  ) : null;

  return (
    <PageContainer
      subTitle={intl.formatMessage({
        id: 'pages.gamesEnvs.page.subTitle',
        defaultMessage: '游戏与环境是所有能力的作用域；先选定作用域，再浏览函数、资源与页面',
      })}
    >
      <Alert
        type="info"
        showIcon
        style={{ marginBottom: 16 }}
        title={intl.formatMessage({
          id: 'pages.gamesEnvs.alert.scope.message',
          defaultMessage: '环境只是作用域，不产生页面',
        })}
        description={intl.formatMessage({
          id: 'pages.gamesEnvs.alert.scope.description',
          defaultMessage:
            '选定游戏/环境后，函数目录、资源目录与 Page Studio 中的数据都会按当前作用域过滤；要编排运营页面，仍需进入 Page Studio。',
        })}
        action={
          <Button type="primary" onClick={() => history.push('/functions/pages')}>
            <FormattedMessage
              id="pages.gamesEnvs.button.openPageStudio"
              defaultMessage="进入 Page Studio"
            />
          </Button>
        }
      />
      <Card
        title={intl.formatMessage({ id: 'pages.gamesEnvs.title', defaultMessage: '游戏环境' })}
        extra={
          <Space>
            {current && (
              <Tag color="blue" data-testid="current-game">
                {current.aliasName || current.name}
              </Tag>
            )}
            {access.canGamesManage && (
              <Button onClick={() => history.push('/system/games')}>
                <FormattedMessage
                  id="pages.gamesEnvs.action.manageGames"
                  defaultMessage="管理游戏"
                />
              </Button>
            )}
            <Button type="primary" onClick={() => setAddOpen(true)} disabled={!currentKey}>
              <FormattedMessage id="pages.gamesEnvs.action.add" defaultMessage="新增环境" />
            </Button>
          </Space>
        }
      >
        {emptyState ?? (
          <Table<GameEnv>
            rowKey={(r) => r.env}
            dataSource={envs}
            loading={loading}
            columns={columns}
            pagination={{ pageSize: 10 }}
          />
        )}
      </Card>

      <ModalForm<GameEnv>
        title={intl.formatMessage({
          id: 'pages.gamesEnvs.modal.addTitle',
          defaultMessage: '新增环境',
        })}
        open={addOpen}
        onOpenChange={setAddOpen}
        modalProps={{ destroyOnHidden: true }}
        width={520}
        submitter={{
          searchConfig: {
            submitText: intl.formatMessage({
              id: 'pages.gamesEnvs.modal.submit',
              defaultMessage: '确定',
            }),
          },
        }}
        layout="vertical"
        onFinish={onAdd}
      >
        <Form.Item
          name="env"
          label="Env"
          rules={[
            {
              required: true,
              message: intl.formatMessage({
                id: 'pages.gamesEnvs.form.envRequired',
                defaultMessage: '请输入环境名',
              }),
            },
          ]}
        >
          <Input placeholder="e.g. dev / test / stage / prod" />
        </Form.Item>
        <Form.Item
          name="description"
          label={intl.formatMessage({
            id: 'pages.gamesEnvs.form.description',
            defaultMessage: '描述',
          })}
        >
          <Input.TextArea
            rows={3}
            placeholder={intl.formatMessage({
              id: 'pages.gamesEnvs.form.descriptionPlaceholder',
              defaultMessage: '简单描述',
            })}
          />
        </Form.Item>
        <Form.Item
          name="color"
          label={intl.formatMessage({
            id: 'pages.gamesEnvs.form.color',
            defaultMessage: '颜色 (Tag)',
          })}
          tooltip={intl.formatMessage({
            id: 'pages.gamesEnvs.form.colorTooltip',
            defaultMessage: 'AntD Tag 颜色，如 #1677ff 或 green',
          })}
        >
          <Input placeholder="#1677ff / blue / green / gold" />
        </Form.Item>
      </ModalForm>

      <ModalForm<GameEnv>
        title={intl.formatMessage({
          id: 'pages.gamesEnvs.modal.editTitle',
          defaultMessage: '编辑环境',
        })}
        open={editOpen}
        onOpenChange={setEditOpen}
        modalProps={{ destroyOnHidden: true }}
        width={520}
        submitter={{
          searchConfig: {
            submitText: intl.formatMessage({
              id: 'pages.gamesEnvs.modal.submit',
              defaultMessage: '确定',
            }),
          },
        }}
        layout="vertical"
        // destroyOnHidden unmounts the form each time the modal closes; on reopen it remounts from the latest editing record,
        // replacing the old "mount then setFieldsValue backfill" useEffect prefill
        initialValues={editing ?? undefined}
        onFinish={onEdit}
      >
        <Form.Item
          name="env"
          label="Env"
          rules={[
            {
              required: true,
              message: intl.formatMessage({
                id: 'pages.gamesEnvs.form.envRequired',
                defaultMessage: '请输入环境名',
              }),
            },
          ]}
        >
          <Input />
        </Form.Item>
        <Form.Item
          name="description"
          label={intl.formatMessage({
            id: 'pages.gamesEnvs.form.description',
            defaultMessage: '描述',
          })}
        >
          <Input.TextArea rows={3} />
        </Form.Item>
        <Form.Item
          name="color"
          label={intl.formatMessage({
            id: 'pages.gamesEnvs.form.color',
            defaultMessage: '颜色 (Tag)',
          })}
        >
          <Input placeholder="#1677ff / blue / green / gold" />
        </Form.Item>
      </ModalForm>
    </PageContainer>
  );
}
