import React, { useCallback, useMemo, useState } from 'react';
import { App, Button, Dropdown, Popconfirm, Space, Table, Tag, Tooltip, Typography } from 'antd';
import {
  DeleteOutlined,
  MoreOutlined,
  ReloadOutlined,
  RocketOutlined,
  SyncOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';
import type { ColumnsType } from 'antd/es/table';
import { FormattedMessage, useIntl } from '@umijs/max';
import type { ContractChangeInfo, PageType } from '@/types/dashboard';
import MergeConflictModal from '@/components/MergeConflictModal';
import SelectorSyncReportModal from '@/components/SelectorSync/SelectorSyncReportModal';
import { mergeChanges, regenerateProposal, republish } from '@/services/dashboard';
import { deleteVersioningPage } from '@/services/api/versioning';
import type { ConflictResolution, MergeResponse } from '@/services/api/versioning';
import { bulkRepublishPages, bulkSyncPageSelectors, publishPageDraft } from '@/services/api/pages';
import { extractErrorMessage } from '@/utils/errors';
import { requestConsoleMenuRefresh } from '@/utils/consoleMenu';
import { localizedText } from '@/utils/localizedText';
import { navigateTo } from './urlFocus';
import { diagnosticSummary, formatDate, pageTypeColors, pageTypeLabels } from './shared';

const { Text } = Typography;

/** The whole contract-change queue: republish, regenerate, merge, delete and manual conflict handling for
 * stale draft/published pages. Action state is cohesive with MergeConflictModal; the home page is notified
 * to refresh the queue via onChanged. */
export default function ContractChangesPanel({
  records,
  loading,
  focusPageKey,
  onChanged,
}: {
  records: ContractChangeInfo[];
  loading: boolean;
  focusPageKey?: string;
  onChanged: () => Promise<void>;
}) {
  const { message, modal } = App.useApp();
  const intl = useIntl();
  const [contractActionKey, setContractActionKey] = useState('');
  const [bulkRepublishLoading, setBulkRepublishLoading] = useState(false);
  const [bulkSyncLoading, setBulkSyncLoading] = useState(false);
  const [manualMergeVisible, setManualMergeVisible] = useState(false);
  const [manualMergeLoading, setManualMergeLoading] = useState(false);
  const [manualMergePreview, setManualMergePreview] = useState<MergeResponse | null>(null);
  const [manualMergeRecord, setManualMergeRecord] = useState<ContractChangeInfo | null>(null);
  const [syncPageKeyValue, setSyncPageKeyValue] = useState('');

  const runContractAction = useCallback(
    async (key: string, action: () => Promise<void>) => {
      setContractActionKey(key);
      try {
        await action();
        await onChanged();
      } finally {
        setContractActionKey('');
      }
    },
    [onChanged],
  );

  const handleRegenerateProposal = useCallback(
    async (record: ContractChangeInfo) => {
      await runContractAction(`regenerate:${record.pageKey}`, async () => {
        try {
          const result = await regenerateProposal(record.pageKey);
          modal.success({
            title: intl.formatMessage({
              id: 'component.proposalInbox.contractChanges.action.regenerateSuccessTitle',
              defaultMessage: '已重新生成 Proposal',
            }),
            content: result.message,
          });
        } catch (e) {
          // generation failures (error-level diagnostics such as a disabled function or an invalid schema) must be surfaced explicitly;
          // silent success would make users believe the reported error was already fixed.
          modal.error({
            title: intl.formatMessage({
              id: 'component.proposalInbox.contractChanges.action.regenerateFailedTitle',
              defaultMessage: '重新生成失败',
            }),
            content: extractErrorMessage(
              e,
              intl.formatMessage({
                id: 'component.proposalInbox.contractChanges.action.regenerateFailedFallback',
                defaultMessage: '生成页面时出现错误级诊断，请查看页面详情',
              }),
            ),
          });
          // no rethrow: runContractAction's finally has already reset the inline loading state,
          // and rethrowing would only produce an unhandled rejection at the menu onClick.
        }
      });
    },
    [intl, modal, runContractAction],
  );

  const handleDeletePage = useCallback(
    async (record: ContractChangeInfo) => {
      modal.confirm({
        title: intl.formatMessage({
          id: 'component.proposalInbox.contractChanges.action.deleteConfirmTitle',
          defaultMessage: '删除页面',
        }),
        content: intl.formatMessage(
          {
            id: 'component.proposalInbox.contractChanges.action.deleteConfirmContent',
            defaultMessage: `将删除页面 ${record.pageKey} 的草稿、已发布版本与待审提案，且不可恢复。确认删除？`,
          },
          { pageKey: record.pageKey },
        ),
        okType: 'danger',
        okText: intl.formatMessage({
          id: 'component.proposalInbox.contractChanges.action.deleteOkText',
          defaultMessage: '删除',
        }),
        onOk: async () => {
          await runContractAction(`delete:${record.pageKey}`, async () => {
            await deleteVersioningPage(record.pageKey);
            modal.success({
              title: intl.formatMessage({
                id: 'component.proposalInbox.contractChanges.action.deletedTitle',
                defaultMessage: '页面已删除',
              }),
            });
          });
        },
      });
    },
    [intl, modal, runContractAction],
  );

  const handleAutoMerge = useCallback(
    async (record: ContractChangeInfo) => {
      await runContractAction(`merge:${record.pageKey}`, async () => {
        const result = await mergeChanges(record.pageKey, { strategy: 'auto' });
        modal.info({
          title: intl.formatMessage({
            id: 'component.proposalInbox.contractChanges.action.autoMergeTitle',
            defaultMessage: '自动合并结果',
          }),
          content: intl.formatMessage(
            {
              id: 'component.proposalInbox.contractChanges.action.autoMergeContent',
              defaultMessage: `${result.message}。安全合并 ${result.merged} 项，仍有 ${result.conflicts} 项需要人工处理。`,
            },
            { message: result.message, merged: result.merged, conflicts: result.conflicts },
          ),
        });
      });
    },
    [intl, modal, runContractAction],
  );

  const handleOpenManualMerge = useCallback(
    async (record: ContractChangeInfo) => {
      setManualMergeLoading(true);
      try {
        const preview = await mergeChanges(record.pageKey, { strategy: 'manual', dryRun: true });
        setManualMergeRecord(record);
        setManualMergePreview(preview);
        setManualMergeVisible(true);
      } catch {
        message.error(
          intl.formatMessage({
            id: 'component.proposalInbox.contractChanges.action.mergePreviewFailed',
            defaultMessage: '加载冲突预览失败',
          }),
        );
      } finally {
        setManualMergeLoading(false);
      }
    },
    [intl, message],
  );

  const handleManualMergeSubmit = useCallback(
    async (payload: { conflicts: ConflictResolution[]; reason?: string }) => {
      if (!manualMergeRecord) {
        return;
      }
      setManualMergeLoading(true);
      try {
        const result = await mergeChanges(manualMergeRecord.pageKey, {
          strategy: 'manual',
          conflicts: payload.conflicts,
          reason: payload.reason,
        });
        setManualMergeVisible(false);
        setManualMergePreview(null);
        setManualMergeRecord(null);
        await onChanged();
        modal.success({
          title: intl.formatMessage({
            id: 'component.proposalInbox.contractChanges.action.manualMergeSuccessTitle',
            defaultMessage: '冲突已处理',
          }),
          content: intl.formatMessage(
            {
              id: 'component.proposalInbox.contractChanges.action.manualMergeSuccessContent',
              defaultMessage: `页面 ${manualMergeRecord.pageKey} 的草稿已更新到版本 ${result.draftRevision || '-'}，请确认后重新发布。`,
            },
            { pageKey: manualMergeRecord.pageKey, draftRevision: result.draftRevision || '-' },
          ),
        });
      } catch {
        message.error(
          intl.formatMessage({
            id: 'component.proposalInbox.contractChanges.action.manualMergeFailed',
            defaultMessage: '手动合并失败',
          }),
        );
      } finally {
        setManualMergeLoading(false);
      }
    },
    [intl, manualMergeRecord, message, modal, onChanged],
  );

  const handleRepublish = useCallback(
    async (record: ContractChangeInfo) => {
      await runContractAction(`republish:${record.pageKey}`, async () => {
        if (record.draftRevision && record.draftRevision > 0) {
          const result = await publishPageDraft(record.pageKey, record.draftRevision);
          requestConsoleMenuRefresh();
          modal.success({
            title: intl.formatMessage({
              id: 'component.proposalInbox.contractChanges.action.republishSuccessTitle',
              defaultMessage: '已重新发布',
            }),
            content: intl.formatMessage(
              {
                id: 'component.proposalInbox.contractChanges.action.republishSuccessContent',
                defaultMessage: `页面 ${result.pageKey} 已发布，版本 ${result.publishedVersion}。`,
              },
              { pageKey: result.pageKey, publishedVersion: result.publishedVersion },
            ),
          });
          return;
        }
        const result = await republish(record.pageKey);
        requestConsoleMenuRefresh();
        modal.success({
          title: intl.formatMessage({
            id: 'component.proposalInbox.contractChanges.action.republishSuccessTitle',
            defaultMessage: '已重新发布',
          }),
          content: result.message,
        });
      });
    },
    [intl, modal, runContractAction],
  );

  // one-click republish: only for published pages with contract drift (draft pages never went live,
  // so they must not be bulk-published); the per-page "regenerate -> publish" is done by the backend bulk-republish.
  const publishedStaleKeys = useMemo(
    () => records.filter((record) => record.kind === 'published').map((record) => record.pageKey),
    [records],
  );

  const handleBulkRepublish = useCallback(() => {
    if (publishedStaleKeys.length === 0) {
      message.info(
        intl.formatMessage({
          id: 'component.proposalInbox.contractChanges.bulk.republishEmpty',
          defaultMessage: '没有可重新发布的已发布页面',
        }),
      );
      return;
    }
    modal.confirm({
      title: intl.formatMessage({
        id: 'component.proposalInbox.contractChanges.bulk.republish',
        defaultMessage: '一键重新发布全部',
      }),
      content: intl.formatMessage(
        {
          id: 'component.proposalInbox.contractChanges.bulk.republishConfirm',
          defaultMessage:
            '将把 {count} 个已发布页面重生成草稿并按最新契约重新发布（同 scope）。失败页面会逐条列出，不影响其余页面。确认执行？',
        },
        { count: publishedStaleKeys.length },
      ),
      onOk: async () => {
        setBulkRepublishLoading(true);
        try {
          const res = await bulkRepublishPages(publishedStaleKeys);
          const published = res.published?.length ?? 0;
          const failed = res.failed ?? [];
          if (failed.length > 0) {
            // partial failure: compose the first 3 details so users know which pages need separate handling
            const details = failed
              .slice(0, 3)
              .map((item) => `${item.pageKey}: ${item.error}`)
              .join('；');
            message.warning(
              intl.formatMessage(
                {
                  id: 'component.proposalInbox.contractChanges.bulk.republishPartial',
                  defaultMessage: '已重新发布 {published} 个页面，{failed} 个失败：{details}',
                },
                { published, failed: failed.length, details },
              ),
            );
          } else {
            message.success(
              intl.formatMessage(
                {
                  id: 'component.proposalInbox.contractChanges.bulk.republishSuccess',
                  defaultMessage: '已重新发布 {published} 个页面',
                },
                { published },
              ),
            );
          }
          requestConsoleMenuRefresh();
          await onChanged();
        } catch {
          message.error(
            intl.formatMessage({
              id: 'component.proposalInbox.contractChanges.bulk.republishFailed',
              defaultMessage: '一键重新发布失败',
            }),
          );
        } finally {
          setBulkRepublishLoading(false);
        }
      },
    });
  }, [intl, message, modal, onChanged, publishedStaleKeys]);

  // bulk selector sync: the draft-side convergence of every page in the contract-change queue (published + draft).
  // The sync only updates drafts, never publishes -- pages with governance/version drift are skipped and
  // listed with reasons; going live still needs a one-click republish.
  const handleBulkSyncSelectors = useCallback(() => {
    const targetKeys = records.map((record) => record.pageKey);
    if (targetKeys.length === 0) {
      message.info(
        intl.formatMessage({
          id: 'component.proposalInbox.contractChanges.bulk.syncEmpty',
          defaultMessage: '没有可同步的契约变更页面',
        }),
      );
      return;
    }
    modal.confirm({
      title: intl.formatMessage({
        id: 'component.proposalInbox.contractChanges.bulk.syncSelectors',
        defaultMessage: '批量同步 Selector',
      }),
      content: intl.formatMessage(
        {
          id: 'component.proposalInbox.contractChanges.bulk.syncConfirm',
          defaultMessage:
            '将把 {count} 个契约变更页面的 stale selector 同步到草稿（只更新草稿、不发布；governance/版本漂移页面会跳过并列出原因）。完成后可再一键重发布。确认执行？',
        },
        { count: targetKeys.length },
      ),
      onOk: async () => {
        setBulkSyncLoading(true);
        try {
          const res = await bulkSyncPageSelectors(targetKeys);
          const synced = res.synced?.length ?? 0;
          const skipped = res.skipped ?? [];
          const failed = res.failed ?? [];
          // partial skip/failure: compose the first 3 details so users know which pages need separate handling
          const skippedDetails = skipped
            .slice(0, 3)
            .map(
              (item) =>
                `${item.pageKey}: ${
                  (item.manual ?? [])
                    .map((d) => d.code)
                    .filter(Boolean)
                    .join(',') || item.reason
                }`,
            )
            .join('；');
          const failedDetails = failed
            .slice(0, 3)
            .map((item) => `${item.pageKey}: ${item.error}`)
            .join('；');
          if (failed.length > 0) {
            message.warning(
              intl.formatMessage(
                {
                  id: 'component.proposalInbox.contractChanges.bulk.syncPartialFailed',
                  defaultMessage: '已同步 {synced} 个页面，{failed} 个失败：{details}',
                },
                { synced, failed: failed.length, details: failedDetails },
              ),
            );
          } else if (skipped.length > 0) {
            message.warning(
              intl.formatMessage(
                {
                  id: 'component.proposalInbox.contractChanges.bulk.syncPartialSkipped',
                  defaultMessage:
                    '已同步 {synced} 个页面，{skipped} 个存在不可自动修复的漂移（需人工处理）：{details}',
                },
                { synced, skipped: skipped.length, details: skippedDetails },
              ),
            );
          } else {
            message.success(
              intl.formatMessage(
                {
                  id: 'component.proposalInbox.contractChanges.bulk.syncSuccess',
                  defaultMessage: '已同步 {synced} 个页面的草稿（未发布，可再一键重发布）',
                },
                { synced },
              ),
            );
          }
          await onChanged();
        } catch {
          message.error(
            intl.formatMessage({
              id: 'component.proposalInbox.contractChanges.bulk.syncFailed',
              defaultMessage: '批量同步 Selector 失败',
            }),
          );
        } finally {
          setBulkSyncLoading(false);
        }
      },
    });
  }, [intl, message, modal, onChanged, records]);

  const contractColumns: ColumnsType<ContractChangeInfo> = [
    {
      title: intl.formatMessage({
        id: 'component.proposalInbox.contractChanges.column.page',
        defaultMessage: '页面',
      }),
      dataIndex: 'pageKey',
      key: 'pageKey',
      width: 220,
      render: (_, record) => {
        const title = localizedText(record.title, intl.locale);
        return (
          <Space orientation="vertical" size={0}>
            <Text strong ellipsis={{ tooltip: title }}>
              {title}
            </Text>
            <Text type="secondary" ellipsis={{ tooltip: record.pageKey }}>
              {record.pageKey}
            </Text>
          </Space>
        );
      },
    },
    {
      title: intl.formatMessage({
        id: 'component.proposalInbox.contractChanges.column.type',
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
        id: 'component.proposalInbox.contractChanges.column.resource',
        defaultMessage: '对象',
      }),
      dataIndex: 'resourceKey',
      key: 'resourceKey',
      width: 120,
      render: (value) => value || '-',
    },
    {
      title: intl.formatMessage({
        id: 'component.proposalInbox.contractChanges.column.location',
        defaultMessage: '位置',
      }),
      dataIndex: 'kind',
      key: 'kind',
      width: 100,
      render: (kind: ContractChangeInfo['kind']) => (
        <Tag color={kind === 'published' ? 'error' : 'warning'}>
          {kind === 'published'
            ? intl.formatMessage({
                id: 'component.proposalInbox.contractChanges.column.kindPublished',
                defaultMessage: '已发布',
              })
            : intl.formatMessage({
                id: 'component.proposalInbox.contractChanges.column.kindDraft',
                defaultMessage: '草稿',
              })}
        </Tag>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'component.proposalInbox.contractChanges.column.reason',
        defaultMessage: '变更原因',
      }),
      dataIndex: 'bindingFreshness',
      key: 'bindingFreshness',
      width: 180,
      render: (_, record) => {
        const diagnostics = record.bindingFreshness?.map((item) => item.diagnostic) || [];
        // clicking the change-reason tag jumps to the handling place: the page's Selector sync report (the drift details
        // and the one-click sync entry are both in the report) (OPEN-ISSUES #29)
        return diagnosticSummary(intl, diagnostics, () => setSyncPageKeyValue(record.pageKey));
      },
    },
    {
      title: intl.formatMessage({
        id: 'component.proposalInbox.contractChanges.column.updatedAt',
        defaultMessage: '更新时间',
      }),
      dataIndex: 'updatedAt',
      key: 'updatedAt',
      width: 160,
      render: formatDate,
    },
    {
      title: intl.formatMessage({
        id: 'component.proposalInbox.contractChanges.column.actions',
        defaultMessage: '操作',
      }),
      key: 'action',
      width: 208,
      fixed: 'right',
      render: (_, record) => (
        <Space size={0}>
          <Popconfirm
            title={intl.formatMessage({
              id: 'component.proposalInbox.contractChanges.action.republishConfirm',
              defaultMessage: '确认重新发布当前草稿快照？',
            })}
            onConfirm={() => handleRepublish(record)}
          >
            <Button
              type="link"
              size="small"
              icon={<RocketOutlined />}
              loading={contractActionKey === `republish:${record.pageKey}`}
            >
              <FormattedMessage
                id="component.proposalInbox.contractChanges.action.republish"
                defaultMessage="重发布"
              />
            </Button>
          </Popconfirm>
          <Button
            type="link"
            size="small"
            onClick={() =>
              navigateTo(`/functions/pages?focus=${encodeURIComponent(record.pageKey)}`)
            }
          >
            <FormattedMessage
              id="component.proposalInbox.contractChanges.action.edit"
              defaultMessage="编辑"
            />
          </Button>
          <Dropdown
            trigger={['click']}
            menu={{
              items: [
                {
                  key: 'regenerate',
                  icon: <ReloadOutlined />,
                  label: intl.formatMessage({
                    id: 'component.proposalInbox.contractChanges.action.regenerate',
                    defaultMessage: '重生成',
                  }),
                  onClick: () => handleRegenerateProposal(record),
                },
                {
                  key: 'sync-selectors',
                  icon: <ThunderboltOutlined />,
                  label: intl.formatMessage({
                    id: 'component.proposalInbox.contractChanges.action.syncSelectors',
                    defaultMessage: '一键同步 Selector',
                  }),
                  onClick: () => setSyncPageKeyValue(record.pageKey),
                },
                {
                  key: 'auto-merge',
                  icon: <SyncOutlined />,
                  label: intl.formatMessage({
                    id: 'component.proposalInbox.contractChanges.action.autoMerge',
                    defaultMessage: '自动合并',
                  }),
                  onClick: () => handleAutoMerge(record),
                },
                { type: 'divider' },
                {
                  key: 'delete-page',
                  icon: <DeleteOutlined />,
                  label: intl.formatMessage({
                    id: 'component.proposalInbox.contractChanges.action.deletePage',
                    defaultMessage: '删除页面',
                  }),
                  danger: true,
                  onClick: () => handleDeletePage(record),
                },
                {
                  key: 'manual-merge',
                  label: intl.formatMessage({
                    id: 'component.proposalInbox.contractChanges.action.resolveConflicts',
                    defaultMessage: '处理冲突',
                  }),
                  onClick: () => handleOpenManualMerge(record),
                },
              ],
            }}
          >
            <Tooltip
              title={intl.formatMessage({
                id: 'component.proposalInbox.contractChanges.action.more',
                defaultMessage: '更多',
              })}
            >
              <Button type="link" size="small" icon={<MoreOutlined />} />
            </Tooltip>
          </Dropdown>
        </Space>
      ),
    },
  ];

  return (
    <>
      <div
        style={{
          marginBottom: 12,
          display: 'flex',
          justifyContent: 'flex-end',
        }}
      >
        <Space>
          <Tooltip
            title={
              records.length === 0
                ? intl.formatMessage({
                    id: 'component.proposalInbox.contractChanges.bulk.syncEmpty',
                    defaultMessage: '没有可同步的契约变更页面',
                  })
                : undefined
            }
          >
            <Button
              icon={<ThunderboltOutlined />}
              loading={bulkSyncLoading}
              disabled={records.length === 0}
              onClick={handleBulkSyncSelectors}
            >
              <FormattedMessage
                id="component.proposalInbox.contractChanges.bulk.syncSelectors"
                defaultMessage="批量同步 Selector"
              />
            </Button>
          </Tooltip>
          <Tooltip
            title={
              publishedStaleKeys.length === 0
                ? intl.formatMessage({
                    id: 'component.proposalInbox.contractChanges.bulk.republishEmpty',
                    defaultMessage: '没有可重新发布的已发布页面',
                  })
                : undefined
            }
          >
            <Button
              type="primary"
              ghost
              icon={<RocketOutlined />}
              loading={bulkRepublishLoading}
              disabled={publishedStaleKeys.length === 0}
              onClick={handleBulkRepublish}
            >
              <FormattedMessage
                id="component.proposalInbox.contractChanges.bulk.republish"
                defaultMessage="一键重新发布全部"
              />
            </Button>
          </Tooltip>
        </Space>
      </div>
      <Table
        columns={contractColumns}
        dataSource={records}
        rowKey={(record) => `${record.kind}:${record.pageKey}`}
        rowClassName={(record) =>
          record.pageKey === focusPageKey ? 'proposal-inbox-focus-row' : ''
        }
        loading={loading}
        scroll={{ x: 1080 }}
      />
      <MergeConflictModal
        open={manualMergeVisible}
        loading={manualMergeLoading}
        preview={manualMergePreview}
        onCancel={() => setManualMergeVisible(false)}
        onSubmit={handleManualMergeSubmit}
      />
      <SelectorSyncReportModal
        open={syncPageKeyValue !== ''}
        pageKey={syncPageKeyValue}
        onClose={() => setSyncPageKeyValue('')}
        // after a sync lands in drafts the queue's stale basis (draft validation) may have changed; refresh the queue
        onApplied={() => {
          onChanged();
        }}
      />
    </>
  );
}
