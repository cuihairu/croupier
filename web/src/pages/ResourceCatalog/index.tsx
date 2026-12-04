/**
 * ResourceCatalogPage - resource capability catalog.
 *
 * This page only manages the CapabilitySemantics aggregated from FunctionContract:
 * identity, collection, lifecycle binding, semantics provenance and conflict resolution.
 * Page title, menu, columns and button placement belong to Page Proposal/Page Studio.
 */

import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { PageContainer } from '@ant-design/pro-components';
import {
  Alert,
  Button,
  Card,
  Form,
  Input,
  message,
  Space,
  Table,
  Tag,
  Tooltip,
  Typography,
} from 'antd';
import {
  BulbOutlined,
  EditOutlined,
  EyeOutlined,
  ReloadOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import { FormattedMessage, history, useIntl } from '@umijs/max';
import type { ColumnsType } from 'antd/es/table';
import type {
  DiagnosticInfo,
  FunctionInfo,
  ResourceCatalogItem,
  ResourceSemanticConflicts,
  ResourceSemanticVersions,
  ResolveSemanticConflictRequest,
  SemanticConflictInfo,
  SemanticsInfo,
  UpdateResourceSemanticsRequest,
} from '@/types/dashboard';
import {
  getResourceDetail,
  getResourceSemanticConflicts,
  getResourceSemanticVersions,
  listResourceCatalog,
  listResourceCategories,
  resolveResourceSemanticConflict,
  updateResourceSemantics,
} from '@/services/dashboard';
import { useScopeReload } from '@/hooks/useScopeReload';
import ServerOptionsSelect from '@/components/ServerOptionsSelect';
import { extractErrorMessage } from '@/utils/errors';
import { localizedText } from '@/utils/localizedText';
import { SummaryOverview } from '@/components';
import {
  compactSemanticsPayload,
  conflictSources,
  emptySemanticMeta,
  emptySemanticVersions,
  formatLabelText,
  semanticsToFormValues,
  statusColors,
  statusLabels,
} from './shared';
import ResourceDetailModal from './ResourceDetailModal';
import EditSemanticsModal from './EditSemanticsModal';
import ResolveConflictModal from './ResolveConflictModal';

const { Text } = Typography;

const ResourceCatalogPage: React.FC = () => {
  const intl = useIntl();
  // useIntl returns a new reference on every render under the test mock; feeding it straight into
  // useCallback deps rebuilds the request effect endlessly - via a ref the callback deps stay stable
  // while still reading the latest instance at call time
  const intlRef = useRef(intl);
  intlRef.current = intl;
  const [loading, setLoading] = useState(false);
  const [detailLoading, setDetailLoading] = useState(false);
  const [data, setData] = useState<ResourceCatalogItem[]>([]);
  const [total, setTotal] = useState(0);
  const [category, setCategory] = useState<string>('');
  // #14: category dropdown options uniformly via ServerOptionsSelect (server aggregation + scope
  // linkage + post-write epoch refresh); only the category count needed by the overview stats stays here.
  const [categoryCount, setCategoryCount] = useState(0);
  const [categoriesEpoch, setCategoriesEpoch] = useState(0);
  const [query, setQuery] = useState<string>('');
  const [selectedResource, setSelectedResource] = useState<ResourceCatalogItem | null>(null);
  const [semanticMeta, setSemanticMeta] = useState<ResourceSemanticConflicts>(emptySemanticMeta);
  const [semanticVersions, setSemanticVersions] =
    useState<ResourceSemanticVersions>(emptySemanticVersions);
  // Semantic versions are paginated server-side: the version history can reach tens of thousands of rows, so it must be fetched page by page
  const [versionPage, setVersionPage] = useState(1);
  const [versionPageSize, setVersionPageSize] = useState(5);
  const [selectedConflict, setSelectedConflict] = useState<SemanticConflictInfo | null>(null);
  const [detailVisible, setDetailVisible] = useState(false);
  const [editVisible, setEditVisible] = useState(false);
  const [resolveVisible, setResolveVisible] = useState(false);
  const [editForm] = Form.useForm<UpdateResourceSemanticsRequest>();
  const [resolveForm] = Form.useForm<ResolveSemanticConflictRequest>();

  const fetchData = useCallback(async () => {
    setLoading(true);
    try {
      const result = await listResourceCatalog({
        category: category || undefined,
        query: query || undefined,
      });
      setData(result.items);
      setTotal(result.total);
    } catch (error) {
      message.error(
        extractErrorMessage(
          error,
          intlRef.current.formatMessage({
            id: 'pages.resourceCatalog.list.error.operationFailed',
            defaultMessage: '操作失败',
          }),
        ),
      );
    } finally {
      setLoading(false);
    }
  }, [category, query]);

  useEffect(() => {
    fetchData();
  }, [fetchData]);

  // #14/#38 family: the catalog list is filtered by the global scope (X-Game-ID/X-Env) and reloaded
  // on game switch; the category dropdown's scope linkage is built into ServerOptionsSelect.
  useScopeReload(fetchData);

  const fetchSemanticVersions = useCallback(
    async (resourceKey: string, page: number, pageSize: number) => {
      try {
        const versions = await getResourceSemanticVersions(resourceKey, {
          limit: pageSize,
          offset: (page - 1) * pageSize,
        });
        setSemanticVersions(versions);
      } catch (error) {
        message.error(
          intlRef.current.formatMessage(
            {
              id: 'pages.resourceCatalog.list.error.fetchVersionsFailed',
              defaultMessage: '获取语义版本失败: {message}',
            },
            {
              message: extractErrorMessage(
                error,
                intlRef.current.formatMessage({
                  id: 'pages.resourceCatalog.list.error.unknown',
                  defaultMessage: '未知错误',
                }),
              ),
            },
          ),
        );
      }
    },
    [],
  );

  const loadResourceDetail = useCallback(
    async (resourceKey: string) => {
      setDetailLoading(true);
      try {
        const [detail, meta] = await Promise.all([
          getResourceDetail(resourceKey),
          getResourceSemanticConflicts(resourceKey),
        ]);
        setSelectedResource(detail);
        setSemanticMeta(meta);
        // Reset version pagination when switching resources
        setVersionPage(1);
        await fetchSemanticVersions(resourceKey, 1, versionPageSize);
        return detail;
      } catch (error) {
        message.error(
          intlRef.current.formatMessage(
            {
              id: 'pages.resourceCatalog.list.error.fetchDetailFailed',
              defaultMessage: '获取详情失败: {message}',
            },
            {
              message: extractErrorMessage(
                error,
                intlRef.current.formatMessage({
                  id: 'pages.resourceCatalog.list.error.unknown',
                  defaultMessage: '未知错误',
                }),
              ),
            },
          ),
        );
        return null;
      } finally {
        setDetailLoading(false);
      }
    },
    [fetchSemanticVersions, versionPage, versionPageSize],
  );

  const handleViewDetail = useCallback(
    async (resourceKey: string) => {
      const detail = await loadResourceDetail(resourceKey);
      if (detail) {
        setDetailVisible(true);
      }
    },
    [loadResourceDetail],
  );

  const handleEditSemantics = useCallback(
    async (resourceKey: string) => {
      const detail = await loadResourceDetail(resourceKey);
      if (!detail) {
        return;
      }
      editForm.setFieldsValue(semanticsToFormValues(detail.semantics));
      setEditVisible(true);
    },
    [editForm, loadResourceDetail],
  );

  const handleSaveSemantics = useCallback(async () => {
    if (!selectedResource) {
      return;
    }

    try {
      const values = await editForm.validateFields();
      await updateResourceSemantics(selectedResource.resourceKey, compactSemanticsPayload(values));
      message.success(
        intlRef.current.formatMessage({
          id: 'pages.resourceCatalog.list.message.semanticsSaved',
          defaultMessage: '语义更新成功',
        }),
      );
      setEditVisible(false);
      await loadResourceDetail(selectedResource.resourceKey);
      fetchData();
      // Reviewing may rewrite the category: bumping the epoch refetches the dropdown options (server aggregation)
      setCategoriesEpoch((n) => n + 1);
    } catch (error) {
      message.error(
        intlRef.current.formatMessage(
          {
            id: 'pages.resourceCatalog.list.error.updateFailed',
            defaultMessage: '更新失败: {message}',
          },
          {
            message: extractErrorMessage(
              error,
              intlRef.current.formatMessage({
                id: 'pages.resourceCatalog.list.error.unknown',
                defaultMessage: '未知错误',
              }),
            ),
          },
        ),
      );
    }
  }, [editForm, fetchData, loadResourceDetail, selectedResource]);

  const handleOpenResolve = useCallback(
    (conflict: SemanticConflictInfo) => {
      const sources = conflictSources(conflict);
      setSelectedConflict(conflict);
      resolveForm.setFieldsValue({
        chosenSource: sources[0],
        reason: '',
      });
      setResolveVisible(true);
    },
    [resolveForm],
  );

  const handleResolveConflict = useCallback(async () => {
    if (!selectedResource || !selectedConflict) {
      return;
    }

    try {
      const values = await resolveForm.validateFields();
      await resolveResourceSemanticConflict(
        selectedResource.resourceKey,
        selectedConflict.field,
        values,
      );
      message.success(
        intlRef.current.formatMessage({
          id: 'pages.resourceCatalog.list.message.conflictResolved',
          defaultMessage: '冲突已解决，相关 Proposal 已触发重算',
        }),
      );
      setResolveVisible(false);
      await loadResourceDetail(selectedResource.resourceKey);
      fetchData();
    } catch (error) {
      message.error(
        intlRef.current.formatMessage(
          {
            id: 'pages.resourceCatalog.list.error.resolveConflictFailed',
            defaultMessage: '解决冲突失败: {message}',
          },
          {
            message: extractErrorMessage(
              error,
              intlRef.current.formatMessage({
                id: 'pages.resourceCatalog.list.error.unknown',
                defaultMessage: '未知错误',
              }),
            ),
          },
        ),
      );
    }
  }, [fetchData, loadResourceDetail, resolveForm, selectedConflict, selectedResource]);

  const handleOpenProposals = useCallback((resourceKey: string) => {
    history.push(`/functions/pages?resourceKey=${encodeURIComponent(resourceKey)}`);
  }, []);

  // Overview card stats: total/semantics/diagnostics derive from the same data as the list; the
  // category count comes from the server aggregation (the list may carry a category filter, so it can
  // no longer be inferred from data - #14's collapse failure mode).
  // Declared semantics = semantics.version present; diagnostics abnormal = the number of resources
  // whose diagnostics contain error/warning.
  const summary = useMemo(() => {
    const total = data.length;
    const semanticCount = data.filter((item) => item.semantics?.version).length;
    const diagnosticsCount = data.filter((item) =>
      (item.diagnostics || []).some(
        (diagnostic) => diagnostic.severity === 'error' || diagnostic.severity === 'warning',
      ),
    ).length;
    return { total, categoryCount, semanticCount, diagnosticsCount };
  }, [categoryCount, data]);

  const columns: ColumnsType<ResourceCatalogItem> = [
    {
      title: intl.formatMessage({
        id: 'pages.resourceCatalog.list.column.resourceKey',
        defaultMessage: '资源标识',
      }),
      dataIndex: 'resourceKey',
      key: 'resourceKey',
      render: (text: string) => <Text strong>{text}</Text>,
    },
    {
      title: intl.formatMessage({
        id: 'pages.resourceCatalog.list.column.labels',
        defaultMessage: '名称',
      }),
      dataIndex: 'labels',
      key: 'labels',
      render: (labels: ResourceCatalogItem['labels']) => localizedText(labels, 'zh-CN', '-'),
    },
    {
      title: intl.formatMessage({
        id: 'pages.resourceCatalog.list.column.category',
        defaultMessage: '分类',
      }),
      dataIndex: 'categoryKey',
      key: 'categoryKey',
      render: (text?: string) => text || '-',
    },
    {
      title: intl.formatMessage({
        id: 'pages.resourceCatalog.list.column.status',
        defaultMessage: '状态',
      }),
      dataIndex: 'status',
      key: 'status',
      render: (status: ResourceCatalogItem['status']) => (
        <Tag color={statusColors[status]}>{formatLabelText(intl, statusLabels[status])}</Tag>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.resourceCatalog.list.column.functionCount',
        defaultMessage: '函数数量',
      }),
      dataIndex: 'functions',
      key: 'functions',
      render: (functions: FunctionInfo[]) => functions?.length || 0,
    },
    {
      title: intl.formatMessage({
        id: 'pages.resourceCatalog.list.column.semanticsVersion',
        defaultMessage: '语义版本',
      }),
      dataIndex: 'semantics',
      key: 'semantics',
      render: (semantics?: SemanticsInfo) => semantics?.version || '-',
    },
    {
      title: intl.formatMessage({
        id: 'pages.resourceCatalog.list.column.diagnostics',
        defaultMessage: '诊断',
      }),
      dataIndex: 'diagnostics',
      key: 'diagnostics',
      render: (diagnostics?: DiagnosticInfo[]) => {
        if (!diagnostics || diagnostics.length === 0) {
          return (
            <Tag color="success">
              <FormattedMessage
                id="pages.resourceCatalog.list.diagnostics.none"
                defaultMessage="无"
              />
            </Tag>
          );
        }
        const errors = diagnostics.filter((diagnostic) => diagnostic.severity === 'error').length;
        const warnings = diagnostics.filter(
          (diagnostic) => diagnostic.severity === 'warning',
        ).length;
        return (
          <Space>
            {errors > 0 && (
              <Tag color="error">
                {intl.formatMessage(
                  {
                    id: 'pages.resourceCatalog.list.diagnostics.errorCount',
                    defaultMessage: '{count} 错误',
                  },
                  { count: errors },
                )}
              </Tag>
            )}
            {warnings > 0 && (
              <Tag color="warning">
                {intl.formatMessage(
                  {
                    id: 'pages.resourceCatalog.list.diagnostics.warningCount',
                    defaultMessage: '{count} 警告',
                  },
                  { count: warnings },
                )}
              </Tag>
            )}
          </Space>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.resourceCatalog.list.column.actions',
        defaultMessage: '操作',
      }),
      key: 'action',
      fixed: 'right',
      width: 120,
      render: (_, record) => (
        <Space size={0}>
          <Tooltip
            title={intl.formatMessage({
              id: 'pages.resourceCatalog.list.tooltip.viewDetail',
              defaultMessage: '查看详情',
            })}
          >
            <Button
              type="link"
              size="small"
              icon={<EyeOutlined />}
              onClick={() => handleViewDetail(record.resourceKey)}
            />
          </Tooltip>
          <Tooltip
            title={intl.formatMessage({
              id: 'pages.resourceCatalog.list.tooltip.editSemantics',
              defaultMessage: '编辑语义',
            })}
          >
            <Button
              type="link"
              size="small"
              icon={<EditOutlined />}
              onClick={() => handleEditSemantics(record.resourceKey)}
            />
          </Tooltip>
          <Tooltip
            title={intl.formatMessage({
              id: 'pages.resourceCatalog.list.tooltip.proposals',
              defaultMessage: '提案',
            })}
          >
            <Button
              type="link"
              size="small"
              icon={<BulbOutlined />}
              onClick={() => handleOpenProposals(record.resourceKey)}
            />
          </Tooltip>
        </Space>
      ),
    },
  ];

  return (
    <PageContainer
      title={intl.formatMessage({
        id: 'pages.resourceCatalog.page.title',
        defaultMessage: '资源目录',
      })}
      subTitle={intl.formatMessage({
        id: 'pages.resourceCatalog.page.subTitle',
        defaultMessage: '资源目录只管理函数聚合后的资源语义；页面、菜单和分类在 Page Studio 中确定',
      })}
    >
      <Space orientation="vertical" size={16} style={{ width: '100%' }}>
        <SummaryOverview
          title={intl.formatMessage({
            id: 'pages.resourceCatalog.page.summary.title',
            defaultMessage: '资源概览',
          })}
          description={intl.formatMessage({
            id: 'pages.resourceCatalog.page.summary.description',
            defaultMessage:
              '这里是资源语义层。资源目录聚合函数契约、维护语义版本与冲突决议，不决定页面结构与菜单。',
          })}
          items={[
            {
              color: 'var(--brand-2)',
              text: intl.formatMessage(
                {
                  id: 'pages.resourceCatalog.page.summary.item.total',
                  defaultMessage: '总数 {count}',
                },
                { count: summary.total },
              ),
            },
            {
              color: '#52c41a',
              text: intl.formatMessage(
                {
                  id: 'pages.resourceCatalog.page.summary.item.categories',
                  defaultMessage: '分类 {count}',
                },
                { count: summary.categoryCount },
              ),
            },
            {
              color: '#722ed1',
              text: intl.formatMessage(
                {
                  id: 'pages.resourceCatalog.page.summary.item.semantics',
                  defaultMessage: '已声明语义 {count}',
                },
                { count: summary.semanticCount },
              ),
            },
            {
              color: summary.diagnosticsCount > 0 ? '#faad14' : '#d9d9d9',
              text: intl.formatMessage(
                {
                  id: 'pages.resourceCatalog.page.summary.item.diagnostics',
                  defaultMessage: '诊断异常 {count}',
                },
                { count: summary.diagnosticsCount },
              ),
            },
          ]}
          hint={intl.formatMessage({
            id: 'pages.resourceCatalog.page.summary.hint',
            defaultMessage:
              '资源层负责语义供给，Page Studio 负责页面装配，运行端菜单只来自已发布 PageSpec。',
          })}
        />

        <Alert
          type="info"
          showIcon
          title={intl.formatMessage({
            id: 'pages.resourceCatalog.page.alert.title',
            defaultMessage: '资源目录只展示语义与候选，不承载页面 UI',
          })}
          description={
            // Description and button both live in description, using a wrapping flex instead of
            // antd Alert's action slot (action is pinned to the right, which squeezes the
            // description into one narrow column, one word per line).
            <div
              style={{
                display: 'flex',
                alignItems: 'center',
                flexWrap: 'wrap',
                gap: 12,
              }}
            >
              <span style={{ flex: '1 1 220px', minWidth: 0 }}>
                {intl.formatMessage({
                  id: 'pages.resourceCatalog.page.alert.description',
                  defaultMessage:
                    '页面标题、菜单、表格列与按钮位置在 Page Studio 的 Proposal 中确定；确认资源语义后，请进入 Page Studio 生成或调整页面。',
                })}
              </span>
              <Button type="primary" onClick={() => history.push('/functions/pages')}>
                <FormattedMessage
                  id="pages.resourceCatalog.page.button.openPageStudio"
                  defaultMessage="进入 Page Studio"
                />
              </Button>
            </div>
          }
        />

        <Card>
          <Space wrap>
            <Input
              placeholder={intl.formatMessage({
                id: 'pages.resourceCatalog.list.search.placeholder',
                defaultMessage: '搜索资源',
              })}
              prefix={<SearchOutlined />}
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              onPressEnter={fetchData}
              style={{ width: 220 }}
            />
            <ServerOptionsSelect
              fetchOptions={async () => {
                const result = await listResourceCategories();
                return (result?.items || []).map((item) => ({
                  value: item.categoryKey,
                  label: item.categoryKey,
                  count: item.count,
                }));
              }}
              epoch={categoriesEpoch}
              onOptionsLoaded={(opts) => setCategoryCount(opts.length)}
              placeholder={intl.formatMessage({
                id: 'pages.resourceCatalog.list.search.categoryPlaceholder',
                defaultMessage: '选择分类',
              })}
              // antd6 Select's inner combobox input does not inherit the placeholder text;
              // the axe label rule (critical) requires an accessible name; same approach as the
              // top bar's game/env selectors (GameSelector aria-label)
              aria-label={intl.formatMessage({
                id: 'pages.resourceCatalog.list.search.categoryPlaceholder',
                defaultMessage: '选择分类',
              })}
              value={category || undefined}
              onChange={(value) => setCategory((value as string | undefined) || '')}
              allowClear
              style={{ width: 180 }}
            />
            <Button type="primary" icon={<SearchOutlined />} onClick={fetchData}>
              <FormattedMessage
                id="pages.resourceCatalog.list.button.search"
                defaultMessage="搜索"
              />
            </Button>
            <Button icon={<ReloadOutlined />} onClick={fetchData}>
              <FormattedMessage
                id="pages.resourceCatalog.list.button.refresh"
                defaultMessage="刷新"
              />
            </Button>
          </Space>
        </Card>

        <Card
          title={intl.formatMessage({
            id: 'pages.resourceCatalog.list.card.title',
            defaultMessage: '资源能力目录',
          })}
        >
          <Table
            columns={columns}
            dataSource={data}
            rowKey="resourceKey"
            loading={loading}
            scroll={{ x: 1100 }}
            pagination={{
              total,
              pageSize: 20,
              showSizeChanger: true,
              showTotal: (value) =>
                intl.formatMessage(
                  {
                    id: 'pages.resourceCatalog.list.pagination.total',
                    defaultMessage: '共 {total} 条',
                  },
                  { total: value },
                ),
            }}
          />
        </Card>
      </Space>

      <ResourceDetailModal
        open={detailVisible}
        resource={selectedResource}
        semanticMeta={semanticMeta}
        semanticVersions={semanticVersions}
        loading={detailLoading}
        versionPage={versionPage}
        versionPageSize={versionPageSize}
        onClose={() => setDetailVisible(false)}
        onOpenProposals={handleOpenProposals}
        onResolveConflict={handleOpenResolve}
        onVersionPageChange={(page, pageSize) => {
          if (!selectedResource) return;
          setVersionPage(page);
          setVersionPageSize(pageSize);
          fetchSemanticVersions(selectedResource.resourceKey, page, pageSize);
        }}
      />

      <EditSemanticsModal
        open={editVisible}
        form={editForm}
        functions={selectedResource?.functions || []}
        onOk={handleSaveSemantics}
        onCancel={() => setEditVisible(false)}
      />

      <ResolveConflictModal
        open={resolveVisible}
        form={resolveForm}
        conflict={selectedConflict}
        onOk={handleResolveConflict}
        onCancel={() => setResolveVisible(false)}
      />
    </PageContainer>
  );
};

export default ResourceCatalogPage;
