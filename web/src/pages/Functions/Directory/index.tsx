import React from 'react';
import { PageContainer, ProTable } from '@ant-design/pro-components';
import {
  Alert,
  Badge,
  Button,
  Card,
  Collapse,
  Descriptions,
  Drawer,
  Popconfirm,
  Space,
  Tag,
  Typography,
} from 'antd';
import { ApartmentOutlined, PlayCircleOutlined } from '@ant-design/icons';
import { FormattedMessage, history, useIntl } from '@umijs/max';
import { StandardListSection, SummaryOverview } from '@/components';
import type { SummaryRow } from './types';
import useDirectoryPage from './useDirectoryPage';
import BatchFloorModal from './BatchFloorModal';
import { localizedText } from '@/utils/localizedText';

const { Text } = Typography;

export default function DirectoryPage() {
  const intl = useIntl();
  const {
    loading,
    processedData,
    columns,
    headerActions,
    scope,
    detailVisible,
    setDetailVisible,
    selectedFunction,
    drawerActions,
    buildInvokePath,
    selectedRowKeys,
    setSelectedRowKeys,
    rowSelection,
    batchModalOpen,
    setBatchModalOpen,
    batchSubmitting,
    applyBatchFloor,
    versionIndex,
  } = useDirectoryPage();

  // #26: the bulk floor modal's options = the union of all historical versions in scope (including versions of
  // the checked functions); semver descending order is guaranteed by the server, so here we only dedupe and join.
  const batchVersionOptions = React.useMemo(() => {
    const seen = new Set<string>();
    Object.values(versionIndex).forEach((versions) => versions.forEach((v) => seen.add(v)));
    return Array.from(seen);
  }, [versionIndex]);

  const summary = React.useMemo(() => {
    // The sentinel fallback values go through intl: the group keys on lines 47/58 surface directly as topResourceLabel
    // (the {label} interpolation of tag.topResource); line 43 is used only for the distinct count
    const undeclaredLabel = intl.formatMessage({
      id: 'pages.functionsDirectory.desc.undeclared',
      defaultMessage: '未声明',
    });
    const total = processedData.length;
    const enabledCount = processedData.filter((item) => item.enabled).length;
    const disabledCount = total - enabledCount;
    const resourceCount = new Set(processedData.map((item) => item.resource || undeclaredLabel))
      .size;
    const operationCount = processedData.filter((item) => Boolean(item.operation)).length;
    const topResource = Object.entries(
      processedData.reduce<Record<string, number>>((acc, item) => {
        const key = item.resource || undeclaredLabel;
        acc[key] = (acc[key] || 0) + 1;
        return acc;
      }, {}),
    ).sort((a, b) => b[1] - a[1])[0];
    return {
      total,
      enabledCount,
      disabledCount,
      resourceCount,
      operationCount,
      topResourceLabel: topResource?.[0] || undeclaredLabel,
      topResourceCount: topResource?.[1] || 0,
    };
  }, [intl, processedData]);

  return (
    <PageContainer
      title={intl.formatMessage({
        id: 'pages.functionsDirectory.title',
        defaultMessage: '函数目录',
      })}
      subTitle={intl.formatMessage({
        id: 'pages.functionsDirectory.subTitle',
        defaultMessage: '函数目录只管理原子能力契约；页面、菜单和分类在 Page Studio 中确定',
      })}
      extra={headerActions}
    >
      <Space orientation="vertical" size={16} style={{ width: '100%' }}>
        {/* GUX-015: data labels are kept (live counts); directive content converges into the on-demand help below.
            The original hero gradient card + two guide cards + two standing Alerts ("repeated guidance") no longer occupy the first screen by default. */}
        <Space wrap size={[8, 8]}>
          <Tag color="blue">
            <FormattedMessage
              id="pages.functionsDirectory.tag.capabilityLayer"
              defaultMessage="能力供给层"
            />
          </Tag>
          <Tag color="green">
            {intl.formatMessage(
              {
                id: 'pages.functionsDirectory.tag.assemblableFunctions',
                defaultMessage: '可装配函数 {count}',
              },
              { count: summary.enabledCount },
            )}
          </Tag>
          <Tag>
            {intl.formatMessage(
              {
                id: 'pages.functionsDirectory.tag.declaredOperations',
                defaultMessage: '已声明操作 {count}',
              },
              { count: summary.operationCount },
            )}
          </Tag>
          {summary.topResourceCount > 0 ? (
            <Tag color="purple">
              {intl.formatMessage(
                {
                  id: 'pages.functionsDirectory.tag.topResource',
                  defaultMessage: '当前最大资源 {label} · {count}',
                },
                { label: summary.topResourceLabel, count: summary.topResourceCount },
              )}
            </Tag>
          ) : null}
        </Space>
        <SummaryOverview
          title={intl.formatMessage({
            id: 'pages.functionsDirectory.summary.title',
            defaultMessage: '函数概览',
          })}
          description={intl.formatMessage({
            id: 'pages.functionsDirectory.summary.description',
            defaultMessage:
              '这里是能力供给层。函数注册不负责页面显示，页面编排只在 PageSpec/Page Studio 中完成。',
          })}
          items={[
            {
              color: 'var(--brand-2)',
              text: intl.formatMessage(
                {
                  id: 'pages.functionsDirectory.summary.item.total',
                  defaultMessage: '总数 {count}',
                },
                { count: summary.total },
              ),
            },
            {
              color: '#52c41a',
              text: intl.formatMessage(
                {
                  id: 'pages.functionsDirectory.summary.item.enabled',
                  defaultMessage: '启用 {count}',
                },
                { count: summary.enabledCount },
              ),
            },
            {
              color: '#d9d9d9',
              text: intl.formatMessage(
                {
                  id: 'pages.functionsDirectory.summary.item.disabled',
                  defaultMessage: '禁用 {count}',
                },
                { count: summary.disabledCount },
              ),
            },
            {
              color: '#722ed1',
              text: intl.formatMessage(
                {
                  id: 'pages.functionsDirectory.summary.item.resources',
                  defaultMessage: '资源 {count}',
                },
                { count: summary.resourceCount },
              ),
            },
          ]}
        />

        {/* GUX-015: on-demand help (collapsed by default) -- layered responsibilities, suggested actions, checkpoints, and two
            common misconceptions are collected here. The original standing Alert "view resources" and the suggested action's main button shared a target;
            after convergence only the entry inside the suggested actions remains (repeated guidance was the review's original observation). */}
        <Collapse
          items={[
            {
              key: 'help',
              label: (
                <FormattedMessage
                  id="pages.functionsDirectory.help.header"
                  defaultMessage="使用说明与常见误解"
                />
              ),
              children: (
                <Space orientation="vertical" size={16} style={{ width: '100%' }}>
                  <Space orientation="vertical" size={4} style={{ width: '100%' }}>
                    <Typography.Text strong>
                      <FormattedMessage
                        id="pages.functionsDirectory.intro.title"
                        defaultMessage="先确认函数能力，再进入 Page Studio 编排页面"
                      />
                    </Typography.Text>
                    <Typography.Text type="secondary">
                      <FormattedMessage
                        id="pages.functionsDirectory.intro.description"
                        defaultMessage="函数目录负责 descriptor、入参表单、实例覆盖和调用校验，不决定菜单、页面分类、表格、分页或多函数组合。页面发布后的菜单只来自 PublishedPageSpec。"
                      />
                    </Typography.Text>
                  </Space>
                  <Space orientation="vertical" size={8} style={{ width: '100%' }}>
                    <Typography.Text strong>
                      <FormattedMessage
                        id="pages.functionsDirectory.suggestedAction.title"
                        defaultMessage="当前建议动作"
                      />
                    </Typography.Text>
                    <Typography.Text type="secondary">
                      <FormattedMessage
                        id="pages.functionsDirectory.suggestedAction.description"
                        defaultMessage="如果函数能力已经可用，下一步应到资源/页面候选中检查 PageSpec 生成质量，再进入 Page Studio 修改并发布。"
                      />
                    </Typography.Text>
                    <Space wrap size={[8, 8]}>
                      <Button
                        type="primary"
                        icon={<ApartmentOutlined />}
                        onClick={() => history.push('/functions/resource-catalog')}
                      >
                        <FormattedMessage
                          id="pages.functionsDirectory.button.viewResourceCandidates"
                          defaultMessage="查看资源/页面候选"
                        />
                      </Button>
                      <Button
                        onClick={() =>
                          history.push(
                            selectedFunction
                              ? buildInvokePath(selectedFunction.id)
                              : '/functions/invoke',
                          )
                        }
                      >
                        <FormattedMessage
                          id="pages.functionsDirectory.suggestedAction.testInvoke"
                          defaultMessage="测试函数调用"
                        />
                      </Button>
                    </Space>
                  </Space>
                  <Space orientation="vertical" size={4} style={{ width: '100%' }}>
                    <Typography.Text strong>
                      <FormattedMessage
                        id="pages.functionsDirectory.checklist.title"
                        defaultMessage="这里适合确认什么"
                      />
                    </Typography.Text>
                    <Typography.Text type="secondary">
                      <FormattedMessage
                        id="pages.functionsDirectory.checklist.description"
                        defaultMessage="重点检查函数是否启用、是否有可调用实例、资源和操作声明是否清晰，以及是否有足够 schema 支撑后续 PageSpec 编排。"
                      />
                    </Typography.Text>
                    <Space wrap size={[8, 8]}>
                      <Badge
                        status="success"
                        text={intl.formatMessage({
                          id: 'pages.functionsDirectory.checklist.item.definition',
                          defaultMessage: '函数定义与摘要',
                        })}
                      />
                      <Badge
                        status="processing"
                        text={intl.formatMessage({
                          id: 'pages.functionsDirectory.checklist.item.instances',
                          defaultMessage: '实例与调用入口',
                        })}
                      />
                      <Badge
                        status="default"
                        text={intl.formatMessage({
                          id: 'pages.functionsDirectory.checklist.item.contract',
                          defaultMessage: '资源与操作契约',
                        })}
                      />
                    </Space>
                  </Space>
                  <Space orientation="vertical" size={4} style={{ width: '100%' }}>
                    <Typography.Text strong>
                      <FormattedMessage
                        id="pages.functionsDirectory.alert.title"
                        defaultMessage="函数目录只展示能力供给，不承载页面 UI"
                      />
                    </Typography.Text>
                    <Typography.Text type="secondary">
                      <FormattedMessage
                        id="pages.functionsDirectory.alert.description"
                        defaultMessage="如果目标是做运营人员真正访问的页面，不要在函数层配置菜单或页面布局；请到资源/页面候选中进入 Page Studio。"
                      />
                    </Typography.Text>
                  </Space>
                  {/* Cross-explaining copy: catalog status = the global master switch; open scope = the per-environment whitelist; two independent semantics.
                      Clears up the misconception "why are the function catalog status and the open-scope status out of sync" */}
                  <Space orientation="vertical" size={4} style={{ width: '100%' }}>
                    <Typography.Text strong>
                      <FormattedMessage
                        id="pages.functionsDirectory.alert.scopeRelation.title"
                        defaultMessage="目录状态 ≠ 开放范围"
                      />
                    </Typography.Text>
                    <Typography.Text type="secondary">
                      <FormattedMessage
                        id="pages.functionsDirectory.alert.scopeRelation.description"
                        defaultMessage="此处的「启用/禁用」是全局总开关：禁用后所有环境都不可调用该函数。各环境具体开放哪些函数由「函数开放范围」页按白名单单独配置——两者需同时满足（目录已启用 且 在该环境白名单内）才可调用，状态互不同步是设计语义。"
                      />
                    </Typography.Text>
                    <Space wrap size={[8, 8]}>
                      <Button onClick={() => history.push('/functions/assignments')}>
                        <FormattedMessage
                          id="pages.functionsDirectory.alert.scopeRelation.action"
                          defaultMessage="前往函数开放范围"
                        />
                      </Button>
                    </Space>
                  </Space>
                </Space>
              ),
            },
          ]}
        />

        <StandardListSection
          title={intl.formatMessage({
            id: 'pages.functionsDirectory.list.title',
            defaultMessage: '函数列表',
          })}
          resultText={intl.formatMessage(
            {
              id: 'pages.functionsDirectory.list.resultText',
              defaultMessage: '当前结果 {count} 个函数',
            },
            { count: processedData.length },
          )}
        >
          {selectedRowKeys.length > 0 && (
            <Alert
              type="info"
              showIcon
              style={{ marginBottom: 12 }}
              title={
                <Space wrap>
                  <span>
                    {intl.formatMessage(
                      {
                        id: 'pages.functionsDirectory.batch.selected',
                        defaultMessage: '已选 {count} 项',
                      },
                      { count: selectedRowKeys.length },
                    )}
                  </span>
                  <Button type="primary" size="small" onClick={() => setBatchModalOpen(true)}>
                    {intl.formatMessage({
                      id: 'pages.functionsDirectory.batch.setFloor',
                      defaultMessage: '批量设置门槛',
                    })}
                  </Button>
                  <Popconfirm
                    title={intl.formatMessage({
                      id: 'pages.functionsDirectory.batch.clearConfirm',
                      defaultMessage: '清除已选函数的版本门槛？',
                    })}
                    onConfirm={() => applyBatchFloor('')}
                  >
                    <Button danger size="small">
                      {intl.formatMessage({
                        id: 'pages.functionsDirectory.batch.clearFloor',
                        defaultMessage: '批量清除',
                      })}
                    </Button>
                  </Popconfirm>
                  <Button size="small" onClick={() => setSelectedRowKeys([])}>
                    {intl.formatMessage({
                      id: 'pages.functionsDirectory.batch.clearSelection',
                      defaultMessage: '取消选择',
                    })}
                  </Button>
                </Space>
              }
            />
          )}
          {/* #4: functions register isolated by (game, env). Switching to a game with no functions used to show
              a silent empty table (the API returned an empty list; users thought the page was broken) -- state
              the current query scope explicitly and guide users to switch via the top bar, instead of a silent blank. */}
          {!loading && processedData.length === 0 && (
            <Alert
              type="warning"
              showIcon
              style={{ marginBottom: 12 }}
              data-testid="directory-scope-empty"
              title={intl.formatMessage({
                id: 'pages.functionsDirectory.empty.scopeTitle',
                defaultMessage: '当前游戏范围下没有已注册函数',
              })}
              description={intl.formatMessage(
                {
                  id: 'pages.functionsDirectory.empty.scopeDescription',
                  defaultMessage:
                    '当前查询范围：游戏 {game} / 环境 {env}。函数按游戏与环境隔离注册，请通过顶栏的游戏切换器切换到已注册函数的游戏后再查询。',
                },
                { game: scope.gameId || '-', env: scope.env || '-' },
              )}
            />
          )}
          <ProTable<SummaryRow>
            rowKey="id"
            loading={loading}
            columns={columns}
            dataSource={processedData}
            rowSelection={rowSelection}
            pagination={{
              pageSize: 10,
              showSizeChanger: true,
              showQuickJumper: true,
              showTotal: (total) =>
                intl.formatMessage(
                  {
                    id: 'pages.functionsDirectory.list.total',
                    defaultMessage: '共 {total} 个函数',
                  },
                  { total },
                ),
            }}
            search={{ filterType: 'light', labelWidth: 'auto' }}
            scroll={{ x: 1600 }}
            dateFormatter="string"
            headerTitle={false}
            options={false}
            toolBarRender={false}
            sticky={false}
          />
        </StandardListSection>
      </Space>

      <Drawer
        title={intl.formatMessage({
          id: 'pages.functionsDirectory.drawer.title',
          defaultMessage: '函数详情',
        })}
        size={600}
        open={detailVisible}
        onClose={() => setDetailVisible(false)}
        extra={drawerActions}
      >
        {selectedFunction && (
          <Card
            size="small"
            title={intl.formatMessage({
              id: 'pages.functionsDirectory.drawer.basicInfo',
              defaultMessage: '基本信息',
            })}
          >
            <Descriptions column={1} size="small">
              <Descriptions.Item
                label={intl.formatMessage({
                  id: 'pages.functionsDirectory.desc.functionId',
                  defaultMessage: '函数ID',
                })}
              >
                <Text code copyable>
                  {selectedFunction.id}
                </Text>
              </Descriptions.Item>
              <Descriptions.Item
                label={intl.formatMessage({
                  id: 'pages.functionsDirectory.desc.version',
                  defaultMessage: '版本',
                })}
              >
                {selectedFunction.version || (
                  <Text type="secondary">
                    <FormattedMessage
                      id="pages.functionsDirectory.desc.unspecified"
                      defaultMessage="未指定"
                    />
                  </Text>
                )}
              </Descriptions.Item>
              <Descriptions.Item
                label={intl.formatMessage({
                  id: 'pages.functionsDirectory.desc.resource',
                  defaultMessage: '资源',
                })}
              >
                <Tag color={selectedFunction.resource ? 'geekblue' : 'default'}>
                  {selectedFunction.resource ||
                    intl.formatMessage({
                      id: 'pages.functionsDirectory.desc.undeclared',
                      defaultMessage: '未声明',
                    })}
                </Tag>
              </Descriptions.Item>
              <Descriptions.Item
                label={intl.formatMessage({
                  id: 'pages.functionsDirectory.desc.operation',
                  defaultMessage: '操作',
                })}
              >
                {selectedFunction.operation ? (
                  <Text code copyable>
                    {selectedFunction.operation}
                  </Text>
                ) : (
                  <Text type="secondary">
                    <FormattedMessage
                      id="pages.functionsDirectory.desc.undeclared"
                      defaultMessage="未声明"
                    />
                  </Text>
                )}
              </Descriptions.Item>
              <Descriptions.Item
                label={intl.formatMessage({
                  id: 'pages.functionsDirectory.desc.state',
                  defaultMessage: '状态',
                })}
              >
                <Badge
                  status={selectedFunction.enabled ? 'success' : 'default'}
                  text={intl.formatMessage({
                    id: selectedFunction.enabled
                      ? 'pages.functionsDirectory.state.enabled'
                      : 'pages.functionsDirectory.state.disabled',
                    defaultMessage: selectedFunction.enabled ? '启用' : '禁用',
                  })}
                />
              </Descriptions.Item>
              <Descriptions.Item
                label={intl.formatMessage({
                  id: 'pages.functionsDirectory.desc.instances',
                  defaultMessage: '覆盖实例',
                })}
              >
                {selectedFunction.instances !== undefined ? (
                  intl.formatMessage(
                    {
                      id: 'pages.functionsDirectory.desc.instancesCount',
                      defaultMessage: '{count} 个实例',
                    },
                    { count: selectedFunction.instances },
                  )
                ) : (
                  <Text type="secondary">
                    <FormattedMessage
                      id="pages.functionsDirectory.desc.unknown"
                      defaultMessage="未知"
                    />
                  </Text>
                )}
              </Descriptions.Item>
            </Descriptions>

            {localizedText(selectedFunction.displayName, intl.locale, '') && (
              <Card
                size="small"
                title={intl.formatMessage({
                  id: 'pages.functionsDirectory.drawer.displayName',
                  defaultMessage: '显示名称',
                })}
                style={{ marginTop: 16 }}
              >
                {localizedText(selectedFunction.displayName, intl.locale, '')}
              </Card>
            )}

            {localizedText(selectedFunction.summary, intl.locale, '') && (
              <Card
                size="small"
                title={intl.formatMessage({
                  id: 'pages.functionsDirectory.drawer.description',
                  defaultMessage: '函数描述',
                })}
                style={{ marginTop: 16 }}
              >
                {localizedText(selectedFunction.summary, intl.locale, '')}
              </Card>
            )}

            {selectedFunction.tags && selectedFunction.tags.length > 0 && (
              <Card
                size="small"
                title={intl.formatMessage({
                  id: 'pages.functionsDirectory.drawer.tags',
                  defaultMessage: '标签',
                })}
                style={{ marginTop: 16 }}
              >
                <Space wrap>
                  {selectedFunction.tags.map((tag) => (
                    <Tag key={tag}>{tag}</Tag>
                  ))}
                </Space>
              </Card>
            )}

            <Card size="small" style={{ marginTop: 16 }}>
              <Space wrap>
                <Button onClick={() => history.push('/functions/resource-catalog')}>
                  <FormattedMessage
                    id="pages.functionsDirectory.button.viewResourceCandidates"
                    defaultMessage="查看资源/页面候选"
                  />
                </Button>
                <Button
                  type="primary"
                  icon={<PlayCircleOutlined />}
                  onClick={() => history.push(buildInvokePath(selectedFunction.id))}
                >
                  <FormattedMessage
                    id="pages.functionsDirectory.button.testInvoke"
                    defaultMessage="测试调用"
                  />
                </Button>
              </Space>
            </Card>
          </Card>
        )}
      </Drawer>

      <BatchFloorModal
        open={batchModalOpen}
        count={selectedRowKeys.length}
        submitting={batchSubmitting}
        versionOptions={batchVersionOptions}
        onSubmit={(minVersion) => applyBatchFloor(minVersion)}
        onClose={() => setBatchModalOpen(false)}
      />
    </PageContainer>
  );
}
