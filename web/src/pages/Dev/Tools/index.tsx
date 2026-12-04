import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  App,
  Button,
  Card,
  Col,
  Empty,
  Form,
  Input,
  Popconfirm,
  Row,
  Select,
  Space,
  Switch,
  Tag,
  Typography,
} from 'antd';
import { ModalForm, PageContainer } from '@ant-design/pro-components';
import {
  AppstoreOutlined,
  BookOutlined,
  CloudServerOutlined,
  DatabaseOutlined,
  DeploymentUnitOutlined,
  ExportOutlined,
  GithubOutlined,
  PlusOutlined,
  ReloadOutlined,
  SettingOutlined,
  ToolOutlined,
} from '@ant-design/icons';
import { FormattedMessage, useAccess, useIntl } from '@umijs/max';
import {
  createTool,
  deleteTool,
  listTools,
  toolCategoryLabels,
  toolCategoryOrder,
  updateTool,
  type ToolCategory,
  type ToolItem,
} from '@/services/api/tools';
import { extractErrorMessage } from '@/utils/errors';
import { safeExternalHref } from '@/utils/safeUrl';
import { getScope, type Scope } from '@/stores/scope';

const { Paragraph, Text } = Typography;

/** Tool form values: scopeMode is a field reserved for the frontend scope selector, submitted as-is with the form (ignored by the backend) */
type ToolFormValues = {
  name: string;
  url: string;
  description?: string;
  category?: string;
  scopeMode?: string;
  gameId?: string;
  env?: string;
  sort?: number;
  enabled?: boolean;
};

/** Scope-switch linkage: takes the ModalForm-hosted form instance via useFormInstance and backfills/clears gameId/env on switch.
 * The value/onChange injected by Form.Item must pass through (spread via rest + call rest.onChange first to dispatch the scopeMode
 * store write) -- a custom wrapper component that does not pass them through leaves the inner Select uncontrolled, and scopeMode
 * never enters the store (the form always submits as global, so scoped tools cannot be created). */
function ScopeModeSelect({
  scope,
  ...rest
}: { scope: Scope } & React.ComponentProps<typeof Select>) {
  const form = Form.useFormInstance<ToolFormValues>();
  const intl = useIntl();
  return (
    <Select
      {...rest}
      options={[
        {
          label: intl.formatMessage({
            id: 'pages.devTools.scope.global',
            defaultMessage: '全局（所有游戏可见）',
          }),
          value: 'global',
        },
        {
          label: intl.formatMessage(
            {
              id: 'pages.devTools.scope.currentEnv',
              defaultMessage: `当前游戏环境（${scope.gameId || '-'}/${scope.env || '-'})`,
            },
            { gameId: scope.gameId || '-', env: scope.env || '-' },
          ),
          value: 'scoped',
        },
      ]}
      onChange={(mode, option) => {
        rest.onChange?.(mode, option);
        if (mode === 'global') {
          form.setFieldsValue({ gameId: '', env: '' });
        } else {
          form.setFieldsValue({ gameId: scope.gameId, env: scope.env });
        }
      }}
    />
  );
}

/** The gameId/env inputs show only when the scope is "current game environment" (linked rendering off the form's current value) */
function ScopedEnvFields() {
  const form = Form.useFormInstance<ToolFormValues>();
  return form.getFieldValue('scopeMode') === 'scoped' ? (
    <Space>
      <Form.Item name="gameId" label="gameId" style={{ marginBottom: 12 }}>
        <Input style={{ width: 160 }} />
      </Form.Item>
      <Form.Item name="env" label="env" style={{ marginBottom: 12 }}>
        <Input style={{ width: 120 }} />
      </Form.Item>
    </Space>
  ) : null;
}

function categoryIcon(category: string): React.ReactNode {
  switch (category) {
    case 'ci':
      return <DeploymentUnitOutlined />;
    case 'repo':
      return <GithubOutlined />;
    case 'monitor':
      return <CloudServerOutlined />;
    case 'docs':
      return <BookOutlined />;
    case 'artifact':
      return <DatabaseOutlined />;
    default:
      return <AppstoreOutlined />;
  }
}

export default function DevToolsPage() {
  const { message } = App.useApp();
  const access = useAccess();
  const intl = useIntl();
  // Under the test mock useIntl returns a fresh reference on every render; putting it straight into useCallback deps
  // rebuilds the request effect infinitely; forwarding through a ref stabilizes the callback deps while still reading the latest instance at call time
  const intlRef = useRef(intl);
  intlRef.current = intl;
  const canManage = Boolean(access.canDevManage);

  const [tools, setTools] = useState<ToolItem[]>([]);
  const [loading, setLoading] = useState(false);
  const [modalOpen, setModalOpen] = useState(false);
  const [editing, setEditing] = useState<ToolItem | null>(null);

  const scope = getScope();

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await listTools({
        gameId: scope?.gameId || undefined,
        env: scope?.env || undefined,
      });
      setTools(res.items || []);
    } catch (error) {
      message.error(
        extractErrorMessage(
          error,
          intlRef.current.formatMessage({
            id: 'pages.devTools.error.loadFailed',
            defaultMessage: '加载工具列表失败',
          }),
        ),
      );
    } finally {
      setLoading(false);
    }
  }, [message, scope?.gameId, scope?.env]);

  useEffect(() => {
    load();
  }, [load]);

  const grouped = useMemo(() => {
    const map = new Map<string, ToolItem[]>();
    for (const t of tools) {
      const list = map.get(t.category) || [];
      list.push(t);
      map.set(t.category, list);
    }
    return toolCategoryOrder
      .filter((c) => (map.get(c) || []).length > 0)
      .map((c) => ({ category: c as ToolCategory, items: map.get(c)! }));
  }, [tools]);

  // destroyOnHidden unmounts the form each time the modal closes, so on reopen it remounts with the newest initialValues
  // and create/edit switching never keeps the previous prefill values
  const openCreate = () => {
    setEditing(null);
    setModalOpen(true);
  };

  const openEdit = (tool: ToolItem) => {
    setEditing(tool);
    setModalOpen(true);
  };

  const onFinish = async (v: ToolFormValues) => {
    try {
      if (editing) {
        await updateTool(editing.id, v);
        message.success(
          intl.formatMessage({
            id: 'pages.devTools.success.updated',
            defaultMessage: '工具已更新',
          }),
        );
      } else {
        await createTool(v);
        message.success(
          intl.formatMessage({
            id: 'pages.devTools.success.registered',
            defaultMessage: '工具已登记',
          }),
        );
      }
      load();
      return true;
    } catch (error) {
      message.error(
        extractErrorMessage(
          error,
          intl.formatMessage({
            id: 'pages.devTools.error.saveFailed',
            defaultMessage: '保存失败',
          }),
        ),
      );
      return false;
    }
  };

  const toggleEnabled = async (tool: ToolItem, enabled: boolean) => {
    try {
      await updateTool(tool.id, { enabled });
      load();
    } catch (error) {
      message.error(
        extractErrorMessage(
          error,
          intl.formatMessage({
            id: 'pages.devTools.error.operationFailed',
            defaultMessage: '操作失败',
          }),
        ),
      );
    }
  };

  const remove = async (tool: ToolItem) => {
    try {
      await deleteTool(tool.id);
      message.success(
        intl.formatMessage({
          id: 'pages.devTools.success.deleted',
          defaultMessage: '已删除',
        }),
      );
      load();
    } catch (error) {
      message.error(
        extractErrorMessage(
          error,
          intl.formatMessage({
            id: 'pages.devTools.error.deleteFailed',
            defaultMessage: '删除失败',
          }),
        ),
      );
    }
  };

  return (
    <PageContainer
      subTitle={intl.formatMessage({
        id: 'pages.devTools.page.subTitle',
        defaultMessage:
          '开发者工具目录：登记、发现和调用注册辅助与联调工具；运营页面在 Page Studio 编排',
      })}
    >
      <Card
        title={
          <Space>
            <ToolOutlined />
            <FormattedMessage id="pages.devTools.card.title" defaultMessage="工具箱" />
          </Space>
        }
        extra={
          <Space>
            <Button icon={<ReloadOutlined />} onClick={load} loading={loading}>
              <FormattedMessage id="pages.devTools.action.refresh" defaultMessage="刷新" />
            </Button>
            {canManage ? (
              <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>
                <FormattedMessage id="pages.devTools.action.register" defaultMessage="登记工具" />
              </Button>
            ) : null}
          </Space>
        }
      >
        {tools.length === 0 && !loading ? (
          <Empty
            description={
              <FormattedMessage
                id="pages.devTools.empty.noTools"
                defaultMessage="暂无工具。让管理员登记 Jenkins / GitLab / Grafana 等内部工具链接，即可在此集中访问。"
              />
            }
          />
        ) : (
          <Space orientation="vertical" size={16} style={{ width: '100%' }}>
            {grouped.map(({ category, items }) => (
              <div key={category}>
                <Space style={{ marginBottom: 8 }}>
                  {categoryIcon(category)}
                  <Text strong>{toolCategoryLabels[category]}</Text>
                  <Tag>{items.length}</Tag>
                </Space>
                <Row gutter={[12, 12]}>
                  {items.map((tool) => {
                    const safeUrl = safeExternalHref(tool.url);
                    return (
                      <Col xs={24} sm={12} md={8} lg={6} key={tool.id}>
                        <Card
                          size="small"
                          hoverable
                          actions={
                            canManage
                              ? [
                                  <ExportOutlined
                                    key="open"
                                    onClick={() => {
                                      if (safeUrl) window.open(safeUrl, '_blank', 'noreferrer');
                                    }}
                                  />,
                                  <SettingOutlined key="edit" onClick={() => openEdit(tool)} />,
                                  <Popconfirm
                                    key="del"
                                    title={intl.formatMessage(
                                      {
                                        id: 'pages.devTools.confirm.delete',
                                        defaultMessage: `删除工具「${tool.name}」？`,
                                      },
                                      { name: tool.name },
                                    )}
                                    onConfirm={() => remove(tool)}
                                  >
                                    <Button type="text" size="small" danger>
                                      <FormattedMessage
                                        id="pages.devTools.action.delete"
                                        defaultMessage="删除"
                                      />
                                    </Button>
                                  </Popconfirm>,
                                ]
                              : undefined
                          }
                        >
                          <Card.Meta
                            avatar={categoryIcon(tool.category)}
                            title={
                              safeUrl ? (
                                <a href={safeUrl} target="_blank" rel="noreferrer">
                                  {tool.name} <ExportOutlined />
                                </a>
                              ) : (
                                <span>
                                  {tool.name} <ExportOutlined />
                                </span>
                              )
                            }
                            description={
                              <Space orientation="vertical" size={4}>
                                {tool.description ? (
                                  <Paragraph ellipsis={{ rows: 2 }} style={{ marginBottom: 0 }}>
                                    {tool.description}
                                  </Paragraph>
                                ) : null}
                                <Space size={4} wrap>
                                  {tool.gameId ? (
                                    <Tag color="blue">
                                      {tool.gameId}/{tool.env}
                                    </Tag>
                                  ) : (
                                    <Tag>
                                      <FormattedMessage
                                        id="pages.devTools.scope.globalTag"
                                        defaultMessage="全局"
                                      />
                                    </Tag>
                                  )}
                                  {canManage ? (
                                    <Switch
                                      size="small"
                                      checked={tool.enabled}
                                      onChange={(v) => toggleEnabled(tool, v)}
                                    />
                                  ) : null}
                                </Space>
                              </Space>
                            }
                          />
                        </Card>
                      </Col>
                    );
                  })}
                </Row>
              </div>
            ))}
          </Space>
        )}
      </Card>

      <ModalForm<ToolFormValues>
        title={
          editing
            ? intl.formatMessage(
                {
                  id: 'pages.devTools.form.editTitle',
                  defaultMessage: `编辑工具：${editing.name}`,
                },
                { name: editing.name },
              )
            : intl.formatMessage({
                id: 'pages.devTools.form.registerTitle',
                defaultMessage: '登记内部工具',
              })
        }
        open={modalOpen}
        onOpenChange={setModalOpen}
        modalProps={{ destroyOnHidden: true }}
        width={520}
        layout="vertical"
        submitter={{
          searchConfig: {
            submitText: intl.formatMessage({
              id: 'pages.devTools.form.submit',
              defaultMessage: '保存',
            }),
          },
        }}
        // scopeMode used to hang off Form.Item initialValue (evaluated against the editing state at mount time);
        // it converged here to be decided once per create/edit; gameId/env are backfilled by the ScopeModeSelect linkage
        initialValues={
          editing
            ? { ...editing, scopeMode: editing.gameId ? 'scoped' : 'global' }
            : { category: 'ci', sort: 0, scopeMode: 'global' }
        }
        onFinish={onFinish}
      >
        <Form.Item
          name="name"
          label={intl.formatMessage({
            id: 'pages.devTools.field.name',
            defaultMessage: '名称',
          })}
          rules={[
            {
              required: true,
              message: intl.formatMessage({
                id: 'pages.devTools.field.nameRequired',
                defaultMessage: '请输入名称',
              }),
            },
          ]}
        >
          <Input
            placeholder={intl.formatMessage({
              id: 'pages.devTools.field.namePlaceholder',
              defaultMessage: '如 Jenkins / GitLab / Grafana',
            })}
          />
        </Form.Item>
        <Form.Item
          name="url"
          label={intl.formatMessage({
            id: 'pages.devTools.field.address',
            defaultMessage: '地址',
          })}
          rules={[
            {
              required: true,
              message: intl.formatMessage({
                id: 'pages.devTools.field.addressRequired',
                defaultMessage: '请输入地址',
              }),
            },
            {
              pattern: /^https?:\/\//,
              message: intl.formatMessage({
                id: 'pages.devTools.field.addressPattern',
                defaultMessage: '必须以 http:// 或 https:// 开头',
              }),
            },
          ]}
        >
          <Input placeholder="https://ci.example.com" />
        </Form.Item>
        <Form.Item
          name="category"
          label={intl.formatMessage({
            id: 'pages.devTools.field.category',
            defaultMessage: '分类',
          })}
        >
          <Select
            options={toolCategoryOrder.map((c) => ({ label: toolCategoryLabels[c], value: c }))}
          />
        </Form.Item>
        <Form.Item
          name="description"
          label={intl.formatMessage({
            id: 'pages.devTools.field.description',
            defaultMessage: '描述',
          })}
        >
          <Input
            placeholder={intl.formatMessage({
              id: 'pages.devTools.field.descriptionPlaceholder',
              defaultMessage: '可选',
            })}
          />
        </Form.Item>
        <Form.Item
          name="scopeMode"
          label={intl.formatMessage({
            id: 'pages.devTools.field.scope',
            defaultMessage: '作用域',
          })}
        >
          <ScopeModeSelect scope={scope} />
        </Form.Item>
        <Form.Item noStyle shouldUpdate>
          {() => <ScopedEnvFields />}
        </Form.Item>
        {editing ? (
          <Form.Item
            name="enabled"
            label={intl.formatMessage({
              id: 'pages.devTools.field.enabled',
              defaultMessage: '启用',
            })}
            valuePropName="checked"
          >
            <Switch />
          </Form.Item>
        ) : null}
      </ModalForm>
    </PageContainer>
  );
}
