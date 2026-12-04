import { Button, Dropdown, Popconfirm, Space, Tag, Tooltip, Typography } from 'antd';
import {
  ApartmentOutlined,
  DiffOutlined,
  EditOutlined,
  EyeOutlined,
  HistoryOutlined,
  MoreOutlined,
  ReloadOutlined,
  RocketOutlined,
  StopOutlined,
} from '@ant-design/icons';
import type { ProColumns } from '@ant-design/pro-components';
import type { PageSpecDraftSummary, PageType } from '@/types/dashboard';
import { localizedText } from '@/utils/localizedText';
import { formatDate, pageTypeLabel, statusColor } from './shared';

const { Text } = Typography;

/** The minimal intl structure accepted by the module-level copy helpers (@umijs/max does not export the IntlShape type) */
type IntlFormatter = {
  formatMessage: (
    descriptor: { id: string; defaultMessage: string },
    values?: Record<string, string | number>,
  ) => string;
  /** The current UI language (BCP47), used to render localized copy */
  locale: string;
};

/** The draft list column definitions: the action-column callbacks (publish/edit/preview/regenerate/versions/change chain/compare)
 * are injected by the workbench home; modal (the regenerate confirmation) comes in with the callbacks. */
export function buildDraftColumns(
  handlers: {
    onEdit: (pageKey: string, type: PageType) => void;
    onPreview: (pageKey: string) => void;
    onPublish: (pageKey: string, draftRevision: number) => void;
    onUnpublish: (pageKey: string) => void;
    onRegenerate: (pageKey: string, draftRevision: number) => void;
    onVersions: (pageKey: string) => void;
    onChangeChain: (pageKey: string) => void;
    onDiff: (pageKey: string) => void;
    /** The mounted menu (menu_items drives console navigation; null = unmount) */
    onMountMenu: (record: PageSpecDraftSummary) => void;
  },
  modal: { confirm: (config: { title: string; content: string; onOk: () => void }) => void },
  intl: IntlFormatter,
): ProColumns<PageSpecDraftSummary>[] {
  return [
    {
      title: intl.formatMessage({
        id: 'pages.pageStudio.studio.column.pageKey',
        defaultMessage: '页面标识',
      }),
      dataIndex: 'pageKey',
      key: 'pageKey',
      width: 220,
      render: (_, record) => (
        <Space size={4} wrap>
          <Text strong ellipsis={{ tooltip: record.pageKey }} style={{ maxWidth: 130 }}>
            {record.pageKey}
          </Text>
          <Tag color="blue">{pageTypeLabel(record.type)}</Tag>
        </Space>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.pageStudio.studio.column.title',
        defaultMessage: '标题',
      }),
      dataIndex: 'title',
      key: 'title',
      width: 160,
      ellipsis: true,
      render: (_, record) => localizedText(record.title, intl.locale),
    },
    {
      title: intl.formatMessage({
        id: 'pages.pageStudio.studio.column.resources',
        defaultMessage: '涉及资源',
      }),
      dataIndex: 'resources',
      key: 'resources',
      width: 140,
      ellipsis: true,
      // #30: the page-to-resource association is computed server-side at read time (the resourceKey plus the binding functions'
      // contract resources); multi-resource pages expand into several entries; a legacy payload without resources falls back to one column.
      render: (_, record) => {
        const resources =
          record.resources && record.resources.length > 0
            ? record.resources
            : record.resourceKey
              ? [record.resourceKey]
              : [];
        return resources.length > 0 ? resources.join(' / ') : '-';
      },
    },
    {
      title: intl.formatMessage({
        id: 'pages.pageStudio.studio.column.category',
        defaultMessage: '分类',
      }),
      dataIndex: ['category', 'key'],
      key: 'category',
      width: 120,
      render: (_, record) => record.category?.key ?? '-',
    },
    {
      title: intl.formatMessage({
        id: 'pages.pageStudio.studio.column.status',
        defaultMessage: '状态',
      }),
      dataIndex: 'status',
      key: 'status',
      width: 90,
      render: (_, record) => <Tag color={statusColor(record.status)}>{record.status}</Tag>,
    },
    {
      title: intl.formatMessage({
        id: 'pages.pageStudio.studio.column.version',
        defaultMessage: '版本',
      }),
      dataIndex: 'publishedVersion',
      key: 'version',
      width: 80,
      render: (_, record) => record.publishedVersion || '-',
    },
    {
      title: intl.formatMessage({
        id: 'pages.pageStudio.studio.column.updatedAt',
        defaultMessage: '更新时间',
      }),
      dataIndex: 'updatedAt',
      key: 'updatedAt',
      width: 160,
      render: (_, record) => formatDate(record.updatedAt),
    },
    {
      title: intl.formatMessage({
        id: 'pages.pageStudio.studio.column.actions',
        defaultMessage: '操作',
      }),
      key: 'actions',
      width: 200,
      fixed: 'right',
      render: (_, record) => (
        <Space size={4}>
          <Tooltip
            title={intl.formatMessage({
              id: 'pages.pageStudio.studio.action.edit',
              defaultMessage: '编辑',
            })}
          >
            <Button
              type="link"
              size="small"
              icon={<EditOutlined />}
              onClick={() => handlers.onEdit(record.pageKey, record.type)}
            />
          </Tooltip>
          <Tooltip
            title={intl.formatMessage({
              id: 'pages.pageStudio.studio.action.preview',
              defaultMessage: '预览',
            })}
          >
            <Button
              type="link"
              size="small"
              icon={<EyeOutlined />}
              onClick={() => handlers.onPreview(record.pageKey)}
            />
          </Tooltip>
          {record.status === 'draft' ? (
            <Popconfirm
              title={intl.formatMessage({
                id: 'pages.pageStudio.studio.action.publishConfirm',
                defaultMessage: '确认发布此页面？',
              })}
              onConfirm={() => handlers.onPublish(record.pageKey, record.draftRevision)}
            >
              <Tooltip
                title={intl.formatMessage({
                  id: 'pages.pageStudio.studio.action.publish',
                  defaultMessage: '发布',
                })}
              >
                <Button type="link" size="small" icon={<RocketOutlined />} />
              </Tooltip>
            </Popconfirm>
          ) : (
            <Popconfirm
              title={intl.formatMessage({
                id: 'pages.pageStudio.studio.action.unpublishConfirm',
                defaultMessage: '确认取消发布此页面？',
              })}
              onConfirm={() => handlers.onUnpublish(record.pageKey)}
            >
              <Tooltip
                title={intl.formatMessage({
                  id: 'pages.pageStudio.studio.action.unpublish',
                  defaultMessage: '取消发布',
                })}
              >
                <Button type="link" size="small" icon={<StopOutlined />} danger />
              </Tooltip>
            </Popconfirm>
          )}
          <Tooltip
            title={intl.formatMessage({
              id: 'pages.pageStudio.studio.action.mountMenu',
              defaultMessage: '挂载菜单',
            })}
          >
            <Button
              type="link"
              size="small"
              icon={<ApartmentOutlined />}
              onClick={() => handlers.onMountMenu(record)}
            />
          </Tooltip>
          <Dropdown
            menu={{
              items: [
                {
                  key: 'regenerate',
                  icon: <ReloadOutlined />,
                  label: intl.formatMessage({
                    id: 'pages.pageStudio.studio.action.regenerate',
                    defaultMessage: '重新生成',
                  }),
                  onClick: () =>
                    modal.confirm({
                      title: intl.formatMessage({
                        id: 'pages.pageStudio.studio.action.regenerateConfirmTitle',
                        defaultMessage: '确认按最新 Proposal 重新生成草稿？',
                      }),
                      content: intl.formatMessage({
                        id: 'pages.pageStudio.studio.action.regenerateConfirmContent',
                        defaultMessage: '当前草稿修改将被最新 Proposal 覆盖，已发布版本不会变更。',
                      }),
                      onOk: () => handlers.onRegenerate(record.pageKey, record.draftRevision),
                    }),
                },
                {
                  key: 'versions',
                  icon: <HistoryOutlined />,
                  label: intl.formatMessage({
                    id: 'pages.pageStudio.studio.action.versions',
                    defaultMessage: '版本历史',
                  }),
                  onClick: () => handlers.onVersions(record.pageKey),
                },
                {
                  key: 'change-chain',
                  icon: <HistoryOutlined />,
                  label: intl.formatMessage({
                    id: 'pages.pageStudio.studio.action.changeChain',
                    defaultMessage: '变更链',
                  }),
                  onClick: () => handlers.onChangeChain(record.pageKey),
                },
                {
                  key: 'diff',
                  icon: <DiffOutlined />,
                  label: intl.formatMessage({
                    id: 'pages.pageStudio.studio.action.diff',
                    defaultMessage: '变更对比',
                  }),
                  onClick: () => handlers.onDiff(record.pageKey),
                },
              ],
            }}
            trigger={['click']}
          >
            <Button type="link" size="small" icon={<MoreOutlined />} />
          </Dropdown>
        </Space>
      ),
    },
  ];
}
