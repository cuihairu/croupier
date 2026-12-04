import React from 'react';
import { App, Button, Dropdown, Space, Tag, Tooltip, Typography } from 'antd';
import {
  ApartmentOutlined,
  CheckOutlined,
  CloseOutlined,
  ExclamationCircleOutlined,
  FileTextOutlined,
  MoreOutlined,
  RocketOutlined,
} from '@ant-design/icons';
import type { ColumnsType } from 'antd/es/table';
import { FormattedMessage } from '@umijs/max';
import type {
  BlockedProposalIssue,
  DiagnosticInfo,
  PageProposal,
  PageType,
  ProposalQuality,
  ProposalStatus,
} from '@/types/dashboard';
import { localizedText } from '@/utils/localizedText';
import { navigateTo } from './urlFocus';
import {
  diagnosticSummary,
  formatDate,
  pageTypeColors,
  pageTypeLabels,
  qualityColors,
  qualityLabels,
  statusColors,
  statusLabels,
} from './shared';

const { Text } = Typography;

/** The module-level copy helper takes a minimal intl structure (@umijs/max does not export the IntlShape type) */
type IntlFormatter = {
  formatMessage: (
    descriptor: { id: string; defaultMessage: string },
    values?: Record<string, string | number>,
  ) => string;
  /** The current UI language (BCP47), used for localized copy rendering */
  locale: string;
};

/** Proposal/blocker column definitions: action callbacks are injected by the page (the modal instance backs the accept/reject confirmation). */

export function buildProposalColumns({
  intl,
  modal,
  onViewDetail,
  onPreview,
  onAccept,
  onRequestPublish,
  onReview,
  onReject,
  onJumpToDiagnostics,
}: {
  intl: IntlFormatter;
  modal: ReturnType<typeof App.useApp>['modal'];
  onViewDetail: (proposalKey: string) => void;
  onPreview: (proposalKey: string) => void;
  onAccept: (proposal: PageProposal) => Promise<void>;
  /** Opens the publish confirmation modal (with mount-menu selection) -- the publish button no longer fires directly via Popconfirm. */
  onRequestPublish: (proposal: PageProposal) => void;
  onReview: (proposal: PageProposal) => Promise<void>;
  onReject: (proposalKey: string) => Promise<void>;
  /** Clicking a diagnostic tag jumps straight to its handling location (OPEN-ISSUES #29): resource items -> the resource catalog,
   *  existing pages -> editor focus, everything else -> the proposal detail diagnostics table. */
  onJumpToDiagnostics: (proposal: PageProposal) => void;
}): ColumnsType<PageProposal> {
  return [
    {
      title: intl.formatMessage({
        id: 'component.proposalInbox.column.proposal',
        defaultMessage: '提案',
      }),
      dataIndex: 'proposalKey',
      key: 'proposalKey',
      width: 220,
      render: (_, record) => {
        // a proposalKey looks like operation--mail.send / resource--mail, and pageKey is its prefix-stripped form;
        // when the two match only one line is shown, so adjacent lines do not look like duplicate fields.
        const bareKey = record.proposalKey.replace(/^(operation|resource|task|report)--/, '');
        return (
          <Space orientation="vertical" size={0}>
            <Text strong ellipsis={{ tooltip: record.proposalKey }}>
              {record.proposalKey}
            </Text>
            {record.pageKey && record.pageKey !== bareKey && (
              <Text type="secondary" ellipsis={{ tooltip: record.pageKey }}>
                {record.pageKey}
              </Text>
            )}
          </Space>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'component.proposalInbox.column.title',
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
        id: 'component.proposalInbox.column.type',
        defaultMessage: '类型',
      }),
      dataIndex: 'pageType',
      key: 'pageType',
      width: 90,
      render: (type: PageType) => (
        <Tag color={pageTypeColors[type]}>
          {pageTypeLabels[type] ? intl.formatMessage(pageTypeLabels[type]) : type}
        </Tag>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'component.proposalInbox.column.resource',
        defaultMessage: '资源',
      }),
      dataIndex: 'resourceKey',
      key: 'resourceKey',
      width: 120,
      render: (value) => value || '-',
    },
    {
      title: intl.formatMessage({
        id: 'component.proposalInbox.column.quality',
        defaultMessage: '质量',
      }),
      dataIndex: 'quality',
      key: 'quality',
      width: 110,
      render: (quality: ProposalQuality) => (
        <Tag color={qualityColors[quality]}>{intl.formatMessage(qualityLabels[quality])}</Tag>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'component.proposalInbox.column.status',
        defaultMessage: '状态',
      }),
      dataIndex: 'status',
      key: 'status',
      width: 90,
      render: (status: ProposalStatus) => (
        <Tag color={statusColors[status]}>{intl.formatMessage(statusLabels[status])}</Tag>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'component.proposalInbox.column.diagnostics',
        defaultMessage: '诊断',
      }),
      dataIndex: 'diagnostics',
      key: 'diagnostics',
      width: 140,
      render: (diagnostics: DiagnosticInfo[] | undefined, record) =>
        diagnosticSummary(intl, diagnostics, () => onJumpToDiagnostics(record)),
    },
    {
      title: intl.formatMessage({
        id: 'component.proposalInbox.column.updatedAt',
        defaultMessage: '更新时间',
      }),
      dataIndex: 'updatedAt',
      key: 'updatedAt',
      width: 160,
      render: formatDate,
    },
    {
      title: intl.formatMessage({
        id: 'component.proposalInbox.column.actions',
        defaultMessage: '操作',
      }),
      key: 'action',
      width: 168,
      fixed: 'right',
      render: (_, record) => {
        // the primary action keeps its text button; the rest collapse into the "more" dropdown so the action column is not stretched to 600px scale.
        const moreItems = [];
        if (record.status === 'pending') {
          moreItems.push({
            key: 'customize',
            icon: <CheckOutlined />,
            label: intl.formatMessage({
              id: 'component.proposalInbox.column.action.customize',
              defaultMessage: '自定义编辑',
            }),
            onClick: () =>
              modal.confirm({
                title: intl.formatMessage({
                  id: 'component.proposalInbox.column.action.customizeConfirm',
                  defaultMessage: '接受为草稿并自定义页面？',
                }),
                onOk: () => onAccept(record),
              }),
          });
          moreItems.push({
            key: 'reject',
            icon: <CloseOutlined />,
            label: intl.formatMessage({
              id: 'component.proposalInbox.column.action.reject',
              defaultMessage: '拒绝',
            }),
            danger: true,
            onClick: () =>
              modal.confirm({
                title: intl.formatMessage({
                  id: 'component.proposalInbox.column.action.rejectConfirm',
                  defaultMessage: '拒绝此提案？',
                }),
                onOk: () => onReject(record.proposalKey),
              }),
          });
        }
        // existing pages (published or with a draft): a mount-menu entry offers a direct path -- console navigation
        // is driven solely by menu_items, and an unmapped published page never appears in the navigation
        if (record.pageExists && record.pageKey) {
          moreItems.push({
            key: 'mount-menu',
            icon: <ApartmentOutlined />,
            label: intl.formatMessage({
              id: 'component.proposalInbox.column.action.mountMenu',
              defaultMessage: '挂载菜单',
            }),
            onClick: () =>
              navigateTo(
                `/functions/pages?focus=${encodeURIComponent(record.pageKey || '')}&mount=1`,
              ),
          });
        }
        return (
          <Space size={0}>
            <Button type="link" size="small" onClick={() => onViewDetail(record.proposalKey)}>
              <FormattedMessage
                id="component.proposalInbox.column.action.view"
                defaultMessage="查看"
              />
            </Button>
            <Button type="link" size="small" onClick={() => onPreview(record.proposalKey)}>
              <FormattedMessage
                id="component.proposalInbox.column.action.preview"
                defaultMessage="预览"
              />
            </Button>
            {record.status === 'pending' &&
              (record.quality === 'ready' || record.quality === 'basic') &&
              !record.pageExists && (
                <Tooltip
                  title={intl.formatMessage({
                    id: 'component.proposalInbox.column.action.publishTip',
                    defaultMessage: '发布默认页面（可选挂载到菜单）',
                  })}
                >
                  <Button
                    type="link"
                    size="small"
                    icon={<RocketOutlined />}
                    onClick={() => onRequestPublish(record)}
                  >
                    <FormattedMessage
                      id="component.proposalInbox.column.action.publish"
                      defaultMessage="发布"
                    />
                  </Button>
                </Tooltip>
              )}
            {record.status === 'pending' && record.pageExists && (
              <Button
                type="link"
                size="small"
                icon={<FileTextOutlined />}
                onClick={() =>
                  navigateTo(`/functions/pages?focus=${encodeURIComponent(record.pageKey)}`)
                }
              >
                <FormattedMessage
                  id="component.proposalInbox.column.action.edit"
                  defaultMessage="去编辑"
                />
              </Button>
            )}
            {/* The handling entry promoted (OPEN-ISSUES #29): the "handle" action for needs_review used to hide
                inside the "more" dropdown; it is this queue's primary action, now rendered inline. */}
            {record.status === 'pending' && record.quality === 'needs_review' && (
              <Button
                type="link"
                size="small"
                danger
                icon={<ExclamationCircleOutlined />}
                onClick={() => onReview(record)}
              >
                <FormattedMessage
                  id="component.proposalInbox.column.action.review"
                  defaultMessage="处理"
                />
              </Button>
            )}
            {moreItems.length > 0 && (
              <Dropdown menu={{ items: moreItems }} trigger={['click']}>
                <Tooltip
                  title={intl.formatMessage({
                    id: 'component.proposalInbox.column.action.more',
                    defaultMessage: '更多',
                  })}
                >
                  <Button type="link" size="small" icon={<MoreOutlined />} />
                </Tooltip>
              </Dropdown>
            )}
          </Space>
        );
      },
    },
  ];
}

/** Blocker handling location: the resource catalog (with a resourceKey anchor). Shared by the diagnostic tag and the action button (#29). */
function blockedRepairPath(record: BlockedProposalIssue): string {
  return record.resourceKey
    ? `/functions/resource-catalog?resourceKey=${encodeURIComponent(record.resourceKey)}`
    : '/functions/resource-catalog';
}

export function buildBlockedColumns({
  intl,
}: {
  intl: IntlFormatter;
}): ColumnsType<BlockedProposalIssue> {
  return [
    {
      title: intl.formatMessage({
        id: 'component.proposalInbox.column.blocked.item',
        defaultMessage: '阻断项',
      }),
      dataIndex: 'id',
      key: 'id',
      width: 220,
      render: (_, record) => {
        const head = record.functionId || record.resourceKey || `issue-${record.id}`;
        return (
          <Space orientation="vertical" size={0}>
            <Text strong ellipsis={{ tooltip: head }}>
              {head}
            </Text>
            <Text type="secondary" ellipsis={{ tooltip: record.resourceKey || '-' }}>
              {record.resourceKey || '-'}
            </Text>
          </Space>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'component.proposalInbox.column.blocked.repairHint',
        defaultMessage: '修复提示',
      }),
      dataIndex: 'repairHint',
      key: 'repairHint',
      width: 200,
      ellipsis: true,
      render: (_, record) => localizedText(record.repairHint, intl.locale, '-'),
    },
    {
      title: intl.formatMessage({
        id: 'component.proposalInbox.column.blocked.diagnostics',
        defaultMessage: '诊断',
      }),
      dataIndex: 'diagnostics',
      key: 'diagnostics',
      width: 140,
      // clicking the diagnostic tag jumps straight to the fix location (the resource catalog), same source as the action column (#29)
      render: (diagnostics: DiagnosticInfo[] | undefined, record) =>
        diagnosticSummary(intl, diagnostics, () => navigateTo(blockedRepairPath(record))),
    },
    {
      title: intl.formatMessage({
        id: 'component.proposalInbox.column.blocked.updatedAt',
        defaultMessage: '更新时间',
      }),
      dataIndex: 'updatedAt',
      key: 'updatedAt',
      width: 160,
      render: formatDate,
    },
    {
      title: intl.formatMessage({
        id: 'component.proposalInbox.column.blocked.actions',
        defaultMessage: '操作',
      }),
      key: 'action',
      width: 120,
      render: (_, record) => (
        <Button
          type="link"
          icon={<ExclamationCircleOutlined />}
          onClick={() => navigateTo(blockedRepairPath(record))}
        >
          {record.resourceKey ? (
            <FormattedMessage
              id="component.proposalInbox.column.blocked.action.repairSemantics"
              defaultMessage="修复语义"
            />
          ) : (
            <FormattedMessage
              id="component.proposalInbox.column.blocked.action.viewCatalog"
              defaultMessage="查看目录"
            />
          )}
        </Button>
      ),
    },
  ];
}
