import React, { useEffect, useMemo, useState } from 'react';
import {
  Card,
  Table,
  Button,
  Form,
  Input,
  Switch,
  Select,
  Tag,
  Space,
  Popconfirm,
  Tooltip,
} from 'antd';
import { FormattedMessage, useIntl } from '@umijs/max';
import { ModalForm, PageContainer } from '@ant-design/pro-components';
import type { ColumnsType } from 'antd/es/table';
import { getMessage } from '@/utils/antdApp';
import { extractErrorMessage } from '@/utils/errors';
import { safeRelativeHref } from '@/utils/safeUrl';
import {
  ADMIN_STATUS_ACTIVE,
  ADMIN_STATUS_DISABLED,
  createAdmin,
  deleteAdmin,
  getAdminGames,
  listAdmins,
  listRoles,
  resetAdminPassword,
  updateAdmin,
  updateAdminGames,
  type AdminRecord,
} from '@/services/api/permissions';
import { listGamesMeta, type Game as GameMeta } from '@/services/api/games';
import { listGameEnvs } from '@/services/api/envs';
import { buildRoleOptions, roleOptionFilter } from './roleOptions';

/** User edit form values (username/password/password-policy fields exist only for create and are not rendered when editing) */
type UserFormValues = {
  username?: string;
  nickname?: string;
  email?: string;
  phone?: string;
  password?: string;
  active?: boolean;
  roles?: string[];
  /** Must change password at first login after creation (OPEN-ISSUES #20, create-only) */
  mustChangePassword?: boolean;
  /** Password validity in days; 0 = never expires (OPEN-ISSUES #20, create-only) */
  passwordExpiresDays?: number;
};

/** Candidate day counts for password validity (OPEN-ISSUES #20) */
const PASSWORD_EXPIRES_DAY_OPTIONS = [0, 30, 60, 90, 180, 365];

/** Set-password form values */
type PwdFormValues = { password: string };

/** Game-assignment form values (submission reads the selectedGid/envSel controlled state; form values do not participate in submission) */
type ScopeFormValues = { gameId?: number; envs?: string[] };

export default function UsersV2() {
  const intl = useIntl();
  const [users, setUsers] = useState<AdminRecord[]>([]);
  const [userTotal, setUserTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(10);
  const [roles, setRoles] = useState<{ id: number; name: string; description?: string }[]>([]);
  const [loading, setLoading] = useState(false);
  const [modalOpen, setModalOpen] = useState(false);
  const [pwdOpen, setPwdOpen] = useState(false);
  const [scopeOpen, setScopeOpen] = useState(false);
  const [editing, setEditing] = useState<AdminRecord | null>(null);
  const [games, setGames] = useState<GameMeta[]>([]);
  const [selectedGid, setSelectedGid] = useState<number | undefined>(undefined);
  const [envOptions, setEnvOptions] = useState<string[]>([]);
  const [envSel, setEnvSel] = useState<string[]>([]);

  const roleOptions = useMemo(() => buildRoleOptions(roles), [roles]);

  const refresh = async (nextPage = page, nextSize = pageSize) => {
    setLoading(true);
    try {
      const [u, r, g] = await Promise.all([
        listAdmins({ page: nextPage, pageSize: nextSize }),
        listRoles({ pageSize: 200 }),
        listGamesMeta(),
      ]);
      setUsers(u.items || []);
      setUserTotal(u.total ?? (u.items || []).length);
      setRoles(
        (r.items || []).map((x) => ({ id: x.id, name: x.name, description: x.description })),
      );
      setGames(g.games || []);
    } finally {
      setLoading(false);
    }
  };
  useEffect(() => {
    refresh(1, pageSize);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const openAdd = () => {
    setEditing(null);
    setModalOpen(true);
  };
  const openEdit = (rec: AdminRecord) => {
    setEditing(rec);
    setModalOpen(true);
  };
  const openPwd = (rec: AdminRecord) => {
    setEditing(rec);
    setPwdOpen(true);
  };
  const openScope = async (rec: AdminRecord) => {
    setEditing(rec);
    setScopeOpen(true);
    try {
      // choose initial game: user's first assigned, else first game
      const cur = await getAdminGames(rec.id);
      const userGameIds = (cur.games || []).map((game) => game.gameId);
      const fallbackId = games[0]?.id;
      const matchedGame = games.find((game) => userGameIds.includes(String(game.id)));
      const initId = matchedGame?.id ?? fallbackId;
      if (typeof initId === 'number') {
        setSelectedGid(initId);
        // load env options and current env scope
        try {
          const r = await listGameEnvs(initId);
          const opts = (r.envs || []).map((e) => e.env).filter(Boolean);
          setEnvOptions(opts);
        } catch {
          setEnvOptions([]);
        }
        try {
          const assignedGame = (cur.games || []).find((game) => game.gameId === String(initId));
          setEnvSel(assignedGame?.envs || []);
        } catch {
          setEnvSel([]);
        }
      } else {
        setSelectedGid(undefined);
        setEnvOptions([]);
        setEnvSel([]);
      }
    } catch {}
  };

  const submitUser = async (v: UserFormValues) => {
    try {
      if (editing) {
        await updateAdmin(editing.id, {
          nickname: v.nickname,
          email: v.email,
          phone: v.phone,
          status: v.active ? ADMIN_STATUS_ACTIVE : ADMIN_STATUS_DISABLED,
          roles: v.roles,
        });
        getMessage()?.success(
          intl.formatMessage({
            id: 'pages.permissionsUsers.toast.updated',
            defaultMessage: '已更新',
          }),
        );
      } else {
        // username/password are required fields that exist only for create; the required rules guarantee they exist at runtime
        const resp = await createAdmin({
          username: v.username ?? '',
          nickname: v.nickname,
          email: v.email,
          phone: v.phone,
          password: v.password ?? '',
          roles: v.roles ?? [],
          // Password policy is a create-only field (OPEN-ISSUES #20)
          mustChangePassword: Boolean(v.mustChangePassword),
          passwordExpiresDays: v.passwordExpiresDays ?? 0,
        });
        getMessage()?.success(
          intl.formatMessage(
            {
              id: 'pages.permissionsUsers.toast.created',
              defaultMessage: `已创建 #${resp.id}`,
            },
            { id: resp.id },
          ),
        );
      }
      refresh();
      return true;
    } catch {
      // The original implementation swallowed errors with catch{} (the global interceptor already toasts); the modal stays open on failure
      return false;
    }
  };
  const submitPwd = async (v: PwdFormValues) => {
    if (!editing) return false;
    try {
      await resetAdminPassword(editing.id, v.password);
      getMessage()?.success(
        intl.formatMessage({
          id: 'pages.permissionsUsers.toast.passwordSet',
          defaultMessage: '密码已设置',
        }),
      );
      return true;
    } catch {
      // The original implementation had no local error toast (the global interceptor already toasts); the modal stays open on failure
      return false;
    }
  };

  const submitScope = async () => {
    if (!editing) return false;
    const gid = selectedGid;
    if (!gid) {
      getMessage()?.warning(
        intl.formatMessage({
          id: 'pages.permissionsUsers.scope.gameRequired',
          defaultMessage: '请选择游戏',
        }),
      );
      return false;
    }
    try {
      // merge selected game into user's game list
      const cur = await getAdminGames(editing.id);
      const current = cur.games || [];
      const gameName = games.find((game) => game.id === gid)?.displayName || String(gid);
      const next = current.filter((game) => game.gameId !== String(gid));
      next.push({ gameId: String(gid), gameName, envs: envSel || [] });
      await updateAdminGames(editing.id, next);
      getMessage()?.success(
        intl.formatMessage({ id: 'pages.permissionsUsers.toast.saved', defaultMessage: '已保存' }),
      );
      return true;
    } catch {
      // The original implementation had no local error toast (the global interceptor already toasts); the modal stays open on failure
      return false;
    }
  };

  const remove = async (rec: AdminRecord) => {
    try {
      await deleteAdmin(rec.id);
      getMessage()?.success(
        intl.formatMessage({
          id: 'pages.permissionsUsers.toast.deleted',
          defaultMessage: '已删除',
        }),
      );
      refresh();
    } catch (err) {
      // AUD-029: a delete failure must not show "deleted". The original implementation awaited without try/catch,
      // and the exception was swallowed by Popconfirm's onConfirm Promise — on failure it neither refreshed nor
      // notified the user, giving no feedback.
      getMessage()?.error(
        extractErrorMessage(
          err,
          intl.formatMessage({
            id: 'pages.permissionsUsers.toast.deleteFailed',
            defaultMessage: '删除失败',
          }),
        ),
      );
    }
  };

  // Disable/re-enable: status is persisted explicitly by the backend; disabling also revokes issued tokens
  // (Admin Update → BumpTokenVersion), so the account can log in again after being re-enabled (BUG-028).
  const toggleStatus = async (rec: AdminRecord) => {
    await updateAdmin(rec.id, {
      status: rec.status === ADMIN_STATUS_ACTIVE ? ADMIN_STATUS_DISABLED : ADMIN_STATUS_ACTIVE,
    });
    getMessage()?.success(
      intl.formatMessage({
        id: 'pages.permissionsUsers.toast.statusUpdated',
        defaultMessage: '状态已更新',
      }),
    );
    refresh();
  };

  const columns: ColumnsType<AdminRecord> = [
    {
      title: intl.formatMessage({
        id: 'pages.permissionsUsers.column.username',
        defaultMessage: '用户名',
      }),
      dataIndex: 'username',
      key: 'username',
      render: (value: string, rec: AdminRecord) => (
        <Space>
          {value}
          {rec.bootstrap && (
            <Tooltip
              title={intl.formatMessage({
                id: 'pages.permissionsUsers.tag.bootstrapTip',
                defaultMessage: '引导账号：不可删除，可禁用',
              })}
            >
              <Tag color="purple">
                {intl.formatMessage({
                  id: 'pages.permissionsUsers.tag.bootstrap',
                  defaultMessage: '引导',
                })}
              </Tag>
            </Tooltip>
          )}
        </Space>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.permissionsUsers.column.displayName',
        defaultMessage: '显示名',
      }),
      dataIndex: 'nickname',
      key: 'nickname',
    },
    {
      title: intl.formatMessage({
        id: 'pages.permissionsUsers.column.email',
        defaultMessage: '邮箱',
      }),
      dataIndex: 'email',
      key: 'email',
    },
    {
      title: intl.formatMessage({
        id: 'pages.permissionsUsers.column.phone',
        defaultMessage: '手机',
      }),
      dataIndex: 'phone',
      key: 'phone',
    },
    {
      title: intl.formatMessage({
        id: 'pages.permissionsUsers.column.active',
        defaultMessage: '启用',
      }),
      dataIndex: 'status',
      key: 'active',
      render: (v: number) =>
        v === ADMIN_STATUS_ACTIVE
          ? intl.formatMessage({ id: 'pages.permissionsUsers.active.yes', defaultMessage: '是' })
          : intl.formatMessage({ id: 'pages.permissionsUsers.active.no', defaultMessage: '否' }),
    },
    {
      title: intl.formatMessage({
        id: 'pages.permissionsUsers.column.roles',
        defaultMessage: '角色',
      }),
      dataIndex: 'roles',
      key: 'roles',
      render: (arr?: string[]) => (arr || []).map((r) => <Tag key={r}>{r}</Tag>),
    },
    {
      title: intl.formatMessage({
        id: 'pages.permissionsUsers.column.actions',
        defaultMessage: '操作',
      }),
      key: 'ops',
      render: (_value, rec) => (
        <Space>
          <Button size="small" onClick={() => openEdit(rec)}>
            <FormattedMessage id="pages.permissionsUsers.action.edit" defaultMessage="编辑" />
          </Button>
          <Button size="small" onClick={() => openPwd(rec)}>
            <FormattedMessage
              id="pages.permissionsUsers.action.setPassword"
              defaultMessage="设置密码"
            />
          </Button>
          <Button size="small" onClick={() => openScope(rec)}>
            <FormattedMessage
              id="pages.permissionsUsers.action.gameScope"
              defaultMessage="游戏分配"
            />
          </Button>
          <Popconfirm
            title={intl.formatMessage({
              id:
                rec.status === ADMIN_STATUS_ACTIVE
                  ? 'pages.permissionsUsers.disable.confirm'
                  : 'pages.permissionsUsers.enable.confirm',
              defaultMessage:
                rec.status === ADMIN_STATUS_ACTIVE
                  ? '禁用后该账号将无法登录，已签发的登录凭证立即失效，之后可随时解封。确认禁用？'
                  : '确认解封该账号？解封后可重新登录。',
            })}
            onConfirm={() => toggleStatus(rec)}
          >
            <Button size="small" danger={rec.status === ADMIN_STATUS_ACTIVE}>
              <FormattedMessage
                id={
                  rec.status === ADMIN_STATUS_ACTIVE
                    ? 'pages.permissionsUsers.action.disable'
                    : 'pages.permissionsUsers.action.enable'
                }
                defaultMessage={rec.status === ADMIN_STATUS_ACTIVE ? '禁用' : '解封'}
              />
            </Button>
          </Popconfirm>
          {!rec.bootstrap && (
            <Popconfirm
              title={intl.formatMessage({
                id: 'pages.permissionsUsers.delete.confirm',
                defaultMessage: '确定删除该用户？',
              })}
              onConfirm={() => remove(rec)}
            >
              <Button size="small" danger>
                <FormattedMessage id="pages.permissionsUsers.action.delete" defaultMessage="删除" />
              </Button>
            </Popconfirm>
          )}
          <Button
            size="small"
            onClick={() => {
              // AUD-033: window.open goes through the guard — same-origin relative paths are validated by safeRelativeHref
              // (username is already encodeURIComponent'd and the prefix is the compile-time constant /admin/**);
              // malformed forms (protocol-relative //, backslashes) do not open the window.
              const href = safeRelativeHref(
                `/admin/operation-logs?actor=${encodeURIComponent(rec.username)}`,
              );
              if (href) window.open(href, '_blank');
            }}
          >
            <FormattedMessage
              id="pages.permissionsUsers.action.operationLogs"
              defaultMessage="操作日志"
            />
          </Button>
          <Button
            size="small"
            onClick={() => {
              // AUD-033: same as above; the login log is a same-origin relative path.
              const href = safeRelativeHref(
                `/admin/login-logs?actor=${encodeURIComponent(rec.username)}`,
              );
              if (href) window.open(href, '_blank');
            }}
          >
            <FormattedMessage
              id="pages.permissionsUsers.action.loginLogs"
              defaultMessage="登录日志"
            />
          </Button>
        </Space>
      ),
    },
  ];

  const submitText = intl.formatMessage({
    id: 'pages.permissionsUsers.modal.submit',
    defaultMessage: '确定',
  });

  // OPEN-ISSUES #20: on the create form the roles field moves to the second slot (after username), while the
  // edit form keeps it at the end. The same element renders into one of two places depending on editing,
  // avoiding re-defining the whole Select block.
  const rolesField = (
    <Form.Item
      label={intl.formatMessage({
        id: 'pages.permissionsUsers.form.label.roles',
        defaultMessage: '角色',
      })}
      name="roles"
    >
      <Select
        mode="multiple"
        showSearch
        options={roleOptions}
        filterOption={roleOptionFilter}
        optionRender={(option) => {
          // OPEN-ISSUES #19: dropdown rows carry a short description line (a description sub-line); the tag still shows the role name
          const o = option.data as { label?: string; description?: string };
          return (
            <div style={{ lineHeight: 1.4 }}>
              <div>{o.label}</div>
              {o.description ? (
                <div
                  style={{
                    color: 'rgba(0,0,0,0.55)',
                    fontSize: 12,
                    whiteSpace: 'normal',
                  }}
                >
                  {o.description}
                </div>
              ) : null}
            </div>
          );
        }}
        placeholder={intl.formatMessage({
          id: 'pages.permissionsUsers.placeholder.roles',
          defaultMessage: '选择角色',
        })}
      />
    </Form.Item>
  );

  return (
    <PageContainer>
      <Card
        title={intl.formatMessage({
          id: 'pages.permissionsUsers.title',
          defaultMessage: '用户管理',
        })}
        extra={
          <Button type="primary" onClick={openAdd}>
            <FormattedMessage id="pages.permissionsUsers.button.create" defaultMessage="新增用户" />
          </Button>
        }
      >
        <Table
          rowKey="id"
          columns={columns}
          dataSource={users}
          loading={loading}
          pagination={{
            current: page,
            pageSize,
            total: userTotal,
            showSizeChanger: true,
            pageSizeOptions: [10, 20, 50],
            showTotal: (t) =>
              intl.formatMessage(
                { id: 'pages.permissionsUsers.pagination.total', defaultMessage: `共 ${t} 条` },
                { total: t },
              ),
            onChange: (nextPage, nextSize) => {
              setPage(nextPage);
              setPageSize(nextSize);
              refresh(nextPage, nextSize);
            },
          }}
        />
      </Card>

      {/* destroyOnHidden unmounts the form each time the modal closes; reopening remounts it with the
          latest initialValues (the original useEffect setFieldsValue/resetFields prefill is removed along with it) */}
      <ModalForm<UserFormValues>
        title={
          editing
            ? intl.formatMessage({
                id: 'pages.permissionsUsers.modal.editTitle',
                defaultMessage: '编辑用户',
              })
            : intl.formatMessage({
                id: 'pages.permissionsUsers.modal.createTitle',
                defaultMessage: '新增用户',
              })
        }
        open={modalOpen}
        onOpenChange={setModalOpen}
        modalProps={{ destroyOnHidden: true }}
        width={520}
        submitter={{ searchConfig: { submitText } }}
        initialValues={
          editing
            ? {
                username: editing.username,
                nickname: editing.nickname,
                email: editing.email,
                phone: editing.phone,
                active: editing.status === ADMIN_STATUS_ACTIVE,
                roles: editing.roles || [],
              }
            : { active: true, mustChangePassword: false, passwordExpiresDays: 0 }
        }
        onFinish={submitUser}
      >
        {!editing && (
          <Form.Item
            label={intl.formatMessage({
              id: 'pages.permissionsUsers.form.label.username',
              defaultMessage: '用户名',
            })}
            name="username"
            rules={[
              {
                required: true,
                message: intl.formatMessage({
                  id: 'pages.permissionsUsers.form.usernameRequired',
                  defaultMessage: '请输入用户名',
                }),
              },
            ]}
          >
            <Input />
          </Form.Item>
        )}
        {/* Create: roles is the second slot; edit: roles stays at the end (see rolesField near the end) */}
        {!editing && rolesField}
        <Form.Item
          label={intl.formatMessage({
            id: 'pages.permissionsUsers.form.label.displayName',
            defaultMessage: '显示名',
          })}
          name="nickname"
        >
          <Input />
        </Form.Item>
        <Form.Item
          label={intl.formatMessage({
            id: 'pages.permissionsUsers.form.label.email',
            defaultMessage: '邮箱',
          })}
          name="email"
          rules={[
            {
              type: 'email',
              message: intl.formatMessage({
                id: 'pages.permissionsUsers.form.emailInvalid',
                defaultMessage: '邮箱格式不正确',
              }),
            },
          ]}
        >
          <Input />
        </Form.Item>
        <Form.Item
          label={intl.formatMessage({
            id: 'pages.permissionsUsers.form.label.phone',
            defaultMessage: '手机号',
          })}
          name="phone"
        >
          <Input />
        </Form.Item>
        {!editing && (
          <Form.Item
            label={intl.formatMessage({
              id: 'pages.permissionsUsers.form.initialPassword',
              defaultMessage: '初始密码',
            })}
            name="password"
          >
            <Input.Password />
          </Form.Item>
        )}
        {/* Password policy (create-only, OPEN-ISSUES #20): not exposed when editing a user — password changes
            go through "Set password" and there is no entry yet for adjusting validity, avoiding accidentally
            clearing policy flags during edit */}
        {!editing && (
          <Form.Item
            label={intl.formatMessage({
              id: 'pages.permissionsUsers.form.mustChangePassword',
              defaultMessage: '登录后必须修改密码',
            })}
            name="mustChangePassword"
            valuePropName="checked"
          >
            <Switch />
          </Form.Item>
        )}
        {!editing && (
          <Form.Item
            label={intl.formatMessage({
              id: 'pages.permissionsUsers.form.passwordExpires',
              defaultMessage: '密码有效期',
            })}
            name="passwordExpiresDays"
          >
            <Select
              options={PASSWORD_EXPIRES_DAY_OPTIONS.map((days) => ({
                value: days,
                label:
                  days === 0
                    ? intl.formatMessage({
                        id: 'pages.permissionsUsers.form.passwordExpires.never',
                        defaultMessage: '长期有效',
                      })
                    : intl.formatMessage(
                        {
                          id: 'pages.permissionsUsers.form.passwordExpires.days',
                          defaultMessage: '{days} 天',
                        },
                        { days: String(days) },
                      ),
              }))}
            />
          </Form.Item>
        )}
        <Form.Item
          label={intl.formatMessage({
            id: 'pages.permissionsUsers.form.label.active',
            defaultMessage: '启用',
          })}
          name="active"
          valuePropName="checked"
        >
          <Switch />
        </Form.Item>
        {editing && rolesField}
      </ModalForm>

      <ModalForm<PwdFormValues>
        title={intl.formatMessage(
          {
            id: 'pages.permissionsUsers.modal.setPasswordTitle',
            defaultMessage: `设置密码：${editing?.username || ''}`,
          },
          { name: editing?.username || '' },
        )}
        open={pwdOpen}
        onOpenChange={setPwdOpen}
        modalProps={{ destroyOnHidden: true }}
        width={520}
        submitter={{ searchConfig: { submitText } }}
        onFinish={submitPwd}
      >
        <Form.Item
          label={intl.formatMessage({
            id: 'pages.permissionsUsers.form.newPassword',
            defaultMessage: '新密码',
          })}
          name="password"
          rules={[
            {
              required: true,
              message: intl.formatMessage({
                id: 'pages.permissionsUsers.form.passwordRequired',
                defaultMessage: '请输入密码',
              }),
            },
            {
              min: 6,
              message: intl.formatMessage({
                id: 'pages.permissionsUsers.form.passwordMinLength',
                defaultMessage: '至少 6 位',
              }),
            },
          ]}
        >
          <Input.Password />
        </Form.Item>
      </ModalForm>

      {/* Game-assignment modal: the gameId/envs display is driven by the selectedGid/envSel controlled state
          (submission reads state, not form values); the Form.Item subtree is kept as-is with only the shell replaced */}
      <ModalForm<ScopeFormValues>
        title={intl.formatMessage(
          {
            id: 'pages.permissionsUsers.scope.title',
            defaultMessage: `游戏分配：${editing?.username || ''}`,
          },
          { name: editing?.username || '' },
        )}
        open={scopeOpen}
        onOpenChange={setScopeOpen}
        modalProps={{ destroyOnHidden: true }}
        width={520}
        submitter={{ searchConfig: { submitText } }}
        onFinish={async () => submitScope()}
      >
        <Form.Item
          label={intl.formatMessage({
            id: 'pages.permissionsUsers.form.label.selectGame',
            defaultMessage: '选择游戏',
          })}
          name="gameId"
        >
          <Select
            placeholder={intl.formatMessage({
              id: 'pages.permissionsUsers.placeholder.game',
              defaultMessage: '选择一个游戏',
            })}
            options={(games || [])
              .filter((g) => typeof g.id === 'number')
              .map((g) => ({
                label: g.displayName || g.aliasName || g.name,
                value: g.id,
              }))}
            value={selectedGid}
            onChange={async (gid: number) => {
              setSelectedGid(gid);
              try {
                const r = await listGameEnvs(gid);
                const opts = (r.envs || []).map((e) => e.env).filter(Boolean);
                setEnvOptions(opts);
              } catch {
                setEnvOptions([]);
              }
              if (editing) {
                try {
                  const current = await getAdminGames(editing.id);
                  const assignedGame = (current.games || []).find(
                    (game) => game.gameId === String(gid),
                  );
                  setEnvSel(assignedGame?.envs || []);
                } catch {
                  setEnvSel([]);
                }
              }
            }}
          />
        </Form.Item>
        <Form.Item
          label={intl.formatMessage({
            id: 'pages.permissionsUsers.form.envScopeLabel',
            defaultMessage: '环境范围（留空=不限制）',
          })}
          name="envs"
        >
          <Select
            mode="multiple"
            placeholder={intl.formatMessage({
              id: 'pages.permissionsUsers.placeholder.envs',
              defaultMessage: '选择允许访问的环境',
            })}
            value={envSel}
            onChange={(arr: string[]) => setEnvSel(arr || [])}
            options={(envOptions.length ? envOptions : ['prod', 'stage', 'test', 'dev']).map(
              (e) => ({ label: e, value: e }),
            )}
            style={{ minWidth: 320 }}
          />
        </Form.Item>
      </ModalForm>
    </PageContainer>
  );
}
