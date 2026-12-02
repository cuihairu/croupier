import React, { useCallback, useEffect, useRef, useState } from 'react';
import { FormattedMessage, history, useIntl } from '@umijs/max';
import { PageContainer, ProTable } from '@ant-design/pro-components';
import { App, Button, Collapse, Input, Select, Space, Typography } from 'antd';
import { ReloadOutlined, RocketOutlined } from '@ant-design/icons';
import { useScopeReload } from '@/hooks/useScopeReload';
import MergeConflictModal from '@/components/MergeConflictModal';
import ProposalInbox from '@/components/ProposalInbox';
import PageWorkflowGuide from '@/components/PageWorkflowGuide';
import PreviewDrawer from './studio/PreviewDrawer';
import EditorModal from './studio/EditorModal';
import SelectorSyncReportModal from '@/components/SelectorSync/SelectorSyncReportModal';
import VersionsDrawer from './studio/VersionsDrawer';
import ChangeChainDrawer from './studio/ChangeChainDrawer';
import DiffDrawer from './studio/DiffDrawer';
import MergeModal from './studio/MergeModal';
import MenuMountModal from './studio/MenuMountModal';
import { buildDraftColumns } from './studio/draftColumns';
import { clearMountParam, currentFocusPageKey, currentMountFlag } from './studio/shared';
import ServerOptionsSelect from '@/components/ServerOptionsSelect';
import {
  getPageDraft,
  listPageVersions,
  listPageDrafts,
  listPageResources,
  publishPageDraft,
  regeneratePageDraft,
  savePageDraft,
  unpublishPage,
  updatePageMenu,
  bulkPublishPages,
  bulkUnpublishPages,
  type PageRegenerateResponse,
} from '@/services/api/pages';
import { runRegenerate } from './regenerateFlow';
import { listMenus, type MenuItem } from '@/services/api/menu';
import {
  getChangeChain,
  getDiff,
  mergeChanges,
  rollbackDraft,
  rollbackPublish,
  type ChangeChain,
  type ConflictResolution,
  type DiffResponse,
  type MergeResponse,
  type MergeStrategy,
} from '@/services/api/versioning';
import type {
  PageDraftStatus,
  PageSpec,
  PageSpecDraft,
  PageSpecDraftSummary,
  PageVersionItem,
} from '@/types/dashboard';
import { requestConsoleMenuRefresh } from '@/utils/consoleMenu';
import { extractErrorMessage } from '@/utils/errors';
import { collectFormValidationIssues } from '@/utils/formValidation';
import ErrorDetailList from '@/components/ErrorDetailList';

/** Status filter options (#30 server-side condition dropdown): copy is resolved via intl at render time. */
const buildStatusOptions = (
  formatMessage: (descriptor: { id: string; defaultMessage: string }) => string,
): { value: PageDraftStatus; label: string }[] => [
  {
    value: 'draft',
    label: formatMessage({ id: 'pages.pageStudio.status.draft', defaultMessage: '草稿' }),
  },
  {
    value: 'published',
    label: formatMessage({ id: 'pages.pageStudio.status.published', defaultMessage: '已发布' }),
  },
  {
    value: 'archived',
    label: formatMessage({ id: 'pages.pageStudio.status.archived', defaultMessage: '已归档' }),
  },
];

export default function PageStudio() {
  const { message, modal } = App.useApp();
  const intl = useIntl();
  // Under test mocks, useIntl returns a new reference on every render; putting it directly into the
  // useCallback deps would retrigger the request effect repeatedly; copy inside callbacks uniformly goes
  // through intlRef (written back synchronously at render time).
  const intlRef = useRef(intl);
  intlRef.current = intl;
  const [drafts, setDrafts] = useState<PageSpecDraftSummary[]>([]);
  const [loading, setLoading] = useState(false);
  // #13 resource filter: options are aggregated server-side (/pages/resources), and the filter condition is pushed down to the server
  const [resourceFilter, setResourceFilter] = useState<string | undefined>(undefined);
  // #30 search/status/pagination: filtering and pagination are all pushed down to the server; the frontend does not fetch everything and compute locally
  const [keywordFilter, setKeywordFilter] = useState('');
  const [statusFilter, setStatusFilter] = useState<PageDraftStatus | undefined>(undefined);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [total, setTotal] = useState(0);
  const [selectedDraft, setSelectedDraft] = useState<PageSpecDraft | null>(null);
  const [selectedDraftRevision, setSelectedDraftRevision] = useState(0);
  const [previewVisible, setPreviewVisible] = useState(false);
  const [editorVisible, setEditorVisible] = useState(false);
  const [syncSelectorsVisible, setSyncSelectorsVisible] = useState(false);
  const [livePreview, setLivePreview] = useState(true);
  const [saving, setSaving] = useState(false);
  const [changeChainVisible, setChangeChainVisible] = useState(false);
  const [changeChain, setChangeChain] = useState<ChangeChain | null>(null);
  const [changeChainLoading, setChangeChainLoading] = useState(false);
  const [selectedPageKey, setSelectedPageKey] = useState('');
  const [focusPageKey, setFocusPageKey] = useState('');
  const [diffVisible, setDiffVisible] = useState(false);
  const [diffData, setDiffData] = useState<DiffResponse | null>(null);
  const [diffLoading, setDiffLoading] = useState(false);
  const [mergeVisible, setMergeVisible] = useState(false);
  const [mergeLoading, setMergeLoading] = useState(false);
  const [manualMergeVisible, setManualMergeVisible] = useState(false);
  const [manualMergePreview, setManualMergePreview] = useState<MergeResponse | null>(null);
  const [versionsVisible, setVersionsVisible] = useState(false);
  const [versionsLoading, setVersionsLoading] = useState(false);
  const [versionItems, setVersionItems] = useState<PageVersionItem[]>([]);
  // Server-side pagination for version history (versions grow unboundedly with edits/republishes)
  const [versionPage, setVersionPage] = useState(1);
  const [versionPageSize, setVersionPageSize] = useState(5);
  const [versionTotal, setVersionTotal] = useState(0);
  const [currentDraftVersion, setCurrentDraftVersion] = useState(0);
  const [currentPublishedVersion, setCurrentPublishedVersion] = useState(0);

  const loadDrafts = useCallback(async () => {
    setLoading(true);
    try {
      const result = await listPageDrafts({
        resourceKey: resourceFilter || undefined,
        status: statusFilter,
        keyword: keywordFilter.trim() || undefined,
        page,
        pageSize,
      });
      setDrafts(result.items);
      setTotal(result.total);
    } catch {
      message.error(
        intlRef.current.formatMessage({
          id: 'pages.pageStudio.load.listFailed',
          defaultMessage: '加载页面列表失败',
        }),
      );
    } finally {
      setLoading(false);
    }
  }, [message, resourceFilter, statusFilter, keywordFilter, page, pageSize]);

  // #38 family: page drafts are filtered by the global scope (X-Game-ID/X-Env); re-fetch the list when switching games
  useScopeReload(loadDrafts);

  useEffect(() => {
    loadDrafts();
  }, [loadDrafts]);

  const loadDraftDetail = useCallback(
    async (pageKey: string) => {
      try {
        const draft = await getPageDraft(pageKey);
        setSelectedDraft(draft);
        setSelectedDraftRevision(draft.draftRevision || 0);
      } catch {
        message.error(
          intlRef.current.formatMessage({
            id: 'pages.pageStudio.load.detailFailed',
            defaultMessage: '加载页面详情失败',
          }),
        );
      }
    },
    [message],
  );

  const handlePublish = useCallback(
    async (pageKey: string, draftRevision: number) => {
      try {
        await publishPageDraft(pageKey, draftRevision);
        requestConsoleMenuRefresh();
        message.success(
          intlRef.current.formatMessage({
            id: 'pages.pageStudio.publish.success',
            defaultMessage: '发布成功',
          }),
        );
        loadDrafts();
      } catch {
        message.error(
          intlRef.current.formatMessage({
            id: 'pages.pageStudio.publish.failed',
            defaultMessage: '发布失败',
          }),
        );
      }
    },
    [loadDrafts, message],
  );

  // F: publish all in one click (ready/basic proposals go through the real accept-and-publish chain)
  const [bulkLoading, setBulkLoading] = useState<'publish' | 'unpublish' | null>(null);
  const handleBulkPublish = useCallback(async () => {
    setBulkLoading('publish');
    try {
      const res = await bulkPublishPages();
      const published = res.published?.length ?? 0;
      const failed = res.failed?.length ?? 0;
      if (failed > 0) {
        message.warning(
          intlRef.current.formatMessage(
            {
              id: 'pages.pageStudio.bulkPublish.partialWarning',
              defaultMessage: '已发布 {published} 个页面，{failed} 个失败',
            },
            { published, failed },
          ),
        );
      } else {
        message.success(
          intlRef.current.formatMessage(
            {
              id: 'pages.pageStudio.bulkPublish.success',
              defaultMessage: '已发布 {published} 个页面',
            },
            { published },
          ),
        );
      }
      requestConsoleMenuRefresh();
      loadDrafts();
    } catch {
      message.error(
        intlRef.current.formatMessage({
          id: 'pages.pageStudio.bulkPublish.failed',
          defaultMessage: '一键发布失败',
        }),
      );
    } finally {
      setBulkLoading(null);
    }
    // message is a stable App.useApp() instance; listing it in the deps costs zero extra rebuilds
  }, [loadDrafts, message]);

  const handleBulkUnpublish = useCallback(async () => {
    setBulkLoading('unpublish');
    try {
      const res = await bulkUnpublishPages();
      const unpublished = res.unpublished?.length ?? 0;
      message.success(
        intlRef.current.formatMessage(
          {
            id: 'pages.pageStudio.bulkUnpublish.success',
            defaultMessage: '已下架 {unpublished} 个页面',
          },
          { unpublished },
        ),
      );
      requestConsoleMenuRefresh();
      loadDrafts();
    } catch {
      message.error(
        intlRef.current.formatMessage({
          id: 'pages.pageStudio.bulkUnpublish.failed',
          defaultMessage: '一键下架失败',
        }),
      );
    } finally {
      setBulkLoading(null);
    }
  }, [loadDrafts, message]);

  const handleUnpublish = useCallback(
    async (pageKey: string) => {
      try {
        await unpublishPage(pageKey);
        requestConsoleMenuRefresh();
        message.success(
          intlRef.current.formatMessage({
            id: 'pages.pageStudio.unpublish.success',
            defaultMessage: '已取消发布',
          }),
        );
        loadDrafts();
      } catch {
        message.error(
          intlRef.current.formatMessage({
            id: 'pages.pageStudio.unpublish.failed',
            defaultMessage: '取消发布失败',
          }),
        );
      }
    },
    [loadDrafts, message],
  );

  // Menu mounting (menu_items drives the console navigation): fetch the current scope's menu tree when opening the modal
  const [mountTarget, setMountTarget] = useState<PageSpecDraftSummary | null>(null);
  const [mountMenus, setMountMenus] = useState<MenuItem[]>([]);
  const [mountSaving, setMountSaving] = useState(false);
  const handleMountMenu = useCallback(
    async (record: PageSpecDraftSummary) => {
      setMountTarget(record);
      try {
        setMountMenus(await listMenus());
      } catch {
        setMountMenus([]);
        message.error(
          intlRef.current.formatMessage({
            id: 'pages.pageStudio.studio.editor.mountMenusLoadFailed',
            defaultMessage: '菜单列表加载失败，请检查权限或稍后重试',
          }),
        );
      }
    },
    [message],
  );
  const handleMountSubmit = useCallback(
    async (pageKey: string, menuId: number | null) => {
      setMountSaving(true);
      try {
        await updatePageMenu(pageKey, menuId);
        requestConsoleMenuRefresh();
        message.success(
          intlRef.current.formatMessage({
            id: 'pages.pageStudio.mountMenu.success',
            defaultMessage: '挂载已更新，控制台导航即时生效',
          }),
        );
        setMountTarget(null);
        loadDrafts();
      } catch {
        message.error(
          intlRef.current.formatMessage({
            id: 'pages.pageStudio.mountMenu.failed',
            defaultMessage: '更新挂载失败',
          }),
        );
      } finally {
        setMountSaving(false);
      }
    },
    [loadDrafts, message],
  );

  const handlePreview = useCallback(
    (pageKey: string) => {
      loadDraftDetail(pageKey);
      setPreviewVisible(true);
    },
    [loadDraftDetail],
  );

  const handleEdit = useCallback(
    (pageKey: string, pageType?: string) => {
      if (pageType === 'composite') {
        // Composite pages go through the V3 component-based editor (reads the spec back and decompiles it into a tree)
        history.push(`/functions/pages/composite-editor?pageKey=${encodeURIComponent(pageKey)}`);
        return;
      }
      loadDraftDetail(pageKey);
      setSelectedPageKey(pageKey);
      setEditorVisible(true);
      // The editor footer's mount-menu selector needs the current scope's menu tree
      listMenus()
        .then(setMountMenus)
        .catch(() => {
          setMountMenus([]);
          message.error(
            intlRef.current.formatMessage({
              id: 'pages.pageStudio.studio.editor.mountMenusLoadFailed',
              defaultMessage: '菜单列表加载失败，请检查权限或稍后重试',
            }),
          );
        });
    },
    [loadDraftDetail, message],
  );

  useEffect(() => {
    const key = currentFocusPageKey();
    if (key) {
      setFocusPageKey(key);
      // inbox=1 means the visit came from the "Open Proposal Inbox" entry: only locate the inbox
      // queue item (focusPageKey drives the tab switch + row highlight), do not auto-open the editor.
      if (new URLSearchParams(window.location.search).get('inbox') !== '1') {
        handleEdit(key);
      }
    }
  }, [handleEdit]);

  // mount=1 (navigated from the ProposalInbox "mount menu" entry): once drafts are ready, auto-open
  // the mount modal for the focused page; if the page is not found (not accepted), stay silent —
  // there is nothing to mount anyway
  useEffect(() => {
    if (!currentMountFlag() || loading || !focusPageKey) {
      return;
    }
    const record = drafts.find((item) => item.pageKey === focusPageKey);
    if (!record) {
      return;
    }
    clearMountParam();
    handleMountMenu(record);
  }, [drafts, loading, focusPageKey, handleMountMenu]);

  // The editor only changes the page-content part; draft metadata (status/revision/bindingFreshness
  // etc.) keeps the current state values.
  const updateSelectedDraftSpec = useCallback((value: PageSpec) => {
    setSelectedDraft((prev) => {
      if (!prev) return null;
      // After spreading a union, TS cannot prove the mutually exclusive variant fields; the assertion
      // here is safe: value is a PageSpec of the same variant produced by the editor from the current draft.
      return { ...prev, ...value } as PageSpecDraft;
    });
  }, []);

  const handleRegenerate = useCallback(
    async (pageKey: string, draftRevision: number) => {
      // #31: the revision snapshot comes from load time; accept-and-publish / bulk republish /
      // other operator saves all bump the revision server-side — a 409 is the norm, not an anomaly.
      // regenerate's content source is the Proposal (not local input); after an informed confirmation
      // of 409 details.current, retry once — this keeps the optimistic-lock protection semantics without
      // dead-ending the user.
      await runRegenerate(pageKey, draftRevision, {
        regenerate: regeneratePageDraft,
        confirm: (title, content, onOk) => {
          modal.confirm({
            title,
            content,
            okText: intlRef.current.formatMessage({ id: 'app.confirm', defaultMessage: '确 定' }),
            cancelText: intlRef.current.formatMessage({
              id: 'app.cancel',
              defaultMessage: '取 消',
            }),
            onOk,
          });
        },
        onSuccess: async (result) => {
          const regenerated = result as PageRegenerateResponse;
          if (selectedDraft?.pageKey === pageKey) {
            setSelectedDraft(regenerated.page);
            setSelectedDraftRevision(regenerated.draftRevision);
          }
          message.success(
            intlRef.current.formatMessage({
              id: 'pages.pageStudio.regenerate.success',
              defaultMessage: '已按最新 Proposal 重新生成草稿',
            }),
          );
          await loadDrafts();
        },
        onFailure: () => {
          message.error(
            intlRef.current.formatMessage({
              id: 'pages.pageStudio.regenerate.failed',
              defaultMessage: '重新生成草稿失败',
            }),
          );
        },
        formatTitle: (current) =>
          intlRef.current.formatMessage(
            {
              id: 'pages.pageStudio.regenerate.conflictTitle',
              defaultMessage: '草稿版本已过期',
            },
            { current },
          ),
        formatContent: (current) =>
          intlRef.current.formatMessage(
            {
              id: 'pages.pageStudio.regenerate.conflictContent',
              defaultMessage:
                '草稿已被其他修改更新到第 {current} 版。重新生成会按最新 Proposal 覆盖草稿内容，是否继续？',
            },
            { current },
          ),
      });
    },
    [loadDrafts, message, modal, selectedDraft?.pageKey],
  );

  const handleSave = useCallback(
    async (options?: { publishAfterSave?: boolean; menuId?: number | null }) => {
      if (!selectedDraft) return;
      // SUI-021: validate the form presentation config before save/publish; selectedDraft itself is
      // the current PageSpec (PageSpecDraft = PageSpec & draft metadata), no need to re-parse JSON.
      // No request is sent for an invalid config.
      const issues = collectFormValidationIssues(selectedDraft);
      if (issues.length > 0) {
        message.error(issues.map((issue) => `${issue.field}: ${issue.message}`).join('\n'));
        return;
      }
      const publishAfterSave = options?.publishAfterSave ?? false;
      // Mount changes from the editor footer: undefined = unchanged, not submitted; null = unmount; a number = mount
      const mountMenuId = options?.menuId;
      setSaving(true);
      try {
        const result = await savePageDraft({
          ...selectedDraft,
          draftRevision: selectedDraftRevision,
        });
        setSelectedDraftRevision(result.draftRevision);
        // Mounting runs on the save-success path: writes the draft menu_id (enters the console
        // navigation after publish); a failure does not roll back the save/publish — instead hint
        // that "mount menu" can be re-run later in the studio
        let mountFailed = false;
        if (mountMenuId !== undefined) {
          try {
            await updatePageMenu(selectedDraft.pageKey, mountMenuId);
            requestConsoleMenuRefresh();
          } catch {
            mountFailed = true;
          }
        }
        if (publishAfterSave) {
          try {
            await publishPageDraft(selectedDraft.pageKey, result.draftRevision);
            requestConsoleMenuRefresh();
            if (mountFailed) {
              message.warning(
                intlRef.current.formatMessage({
                  id: 'pages.pageStudio.save.publishMountFailed',
                  defaultMessage: '已保存并发布；但挂载菜单失败，可稍后在页面工作台重新挂载',
                }),
              );
            } else if (mountMenuId !== undefined) {
              message.success(
                intlRef.current.formatMessage({
                  id:
                    mountMenuId === null
                      ? 'pages.pageStudio.save.savedAndPublishedUnmounted'
                      : 'pages.pageStudio.save.savedAndPublishedMounted',
                  defaultMessage:
                    mountMenuId === null
                      ? '已保存并发布，已解除菜单挂载'
                      : '已保存并发布，已挂载到所选菜单',
                }),
              );
            } else {
              message.success(
                intlRef.current.formatMessage({
                  id: 'pages.pageStudio.save.savedAndPublished',
                  defaultMessage: '已保存并发布',
                }),
              );
            }
          } catch (publishError) {
            // Draft saved, only publishing failed: keep the editor open so the user can retry or publish later
            const reason = extractErrorMessage(
              publishError,
              intlRef.current.formatMessage({
                id: 'pages.pageStudio.publish.unknownReason',
                defaultMessage: '未知原因',
              }),
            );
            const pageKey = selectedDraft.pageKey;
            const draftRev = selectedDraftRevision;
            const modalRef = modal.error({
              title: intlRef.current.formatMessage({
                id: 'pages.pageStudio.publish.failedDraftSaved',
                defaultMessage: '发布失败（草稿已保存）',
              }),
              width: 560,
              content: (
                <Space orientation="vertical" size={4} style={{ width: '100%' }}>
                  <Typography.Text type="secondary">
                    {intlRef.current.formatMessage(
                      {
                        id: 'pages.pageStudio.publish.failureReason',
                        defaultMessage: '失败原因：{reason}',
                      },
                      { reason },
                    )}
                  </Typography.Text>
                  <ErrorDetailList error={publishError} />
                  <Typography.Text type="warning">
                    <FormattedMessage
                      id="pages.pageStudio.publish.contractStaleHint"
                      defaultMessage="通常是函数契约已变化导致页面绑定失效，可选择以下操作修复："
                    />
                  </Typography.Text>
                  <Space style={{ marginTop: 8 }}>
                    <Button
                      type="primary"
                      onClick={() => {
                        modalRef.destroy();
                        setSelectedPageKey(pageKey);
                        setSyncSelectorsVisible(true);
                      }}
                    >
                      <FormattedMessage
                        id="pages.pageStudio.publish.syncSelectors"
                        defaultMessage="一键同步 Selector"
                      />
                    </Button>
                    <Button
                      onClick={() => {
                        modalRef.destroy();
                        void handleRegenerate(pageKey, draftRev);
                      }}
                    >
                      <FormattedMessage
                        id="pages.pageStudio.publish.regenerate"
                        defaultMessage="重新生成草稿"
                      />
                    </Button>
                    <Button
                      onClick={() => {
                        modalRef.destroy();
                        setEditorVisible(true);
                      }}
                    >
                      <FormattedMessage
                        id="pages.pageStudio.publish.goToEditor"
                        defaultMessage="前往编辑"
                      />
                    </Button>
                  </Space>
                </Space>
              ),
            });
            loadDrafts();
            return;
          }
        } else if (mountFailed) {
          message.warning(
            intlRef.current.formatMessage({
              id: 'pages.pageStudio.save.savedMountFailed',
              defaultMessage: '已保存；但挂载菜单失败，可稍后在页面工作台重新挂载',
            }),
          );
        } else if (mountMenuId !== undefined) {
          message.success(
            intlRef.current.formatMessage({
              id:
                mountMenuId === null
                  ? 'pages.pageStudio.save.savedUnmounted'
                  : 'pages.pageStudio.save.savedMounted',
              defaultMessage:
                mountMenuId === null
                  ? '已保存，已解除菜单挂载'
                  : '已保存，挂载已更新（发布后进控制台导航）',
            }),
          );
        } else {
          message.success(
            intlRef.current.formatMessage({
              id: 'pages.pageStudio.save.success',
              defaultMessage: '保存成功',
            }),
          );
        }
        setEditorVisible(false);
        loadDrafts();
      } catch (saveError) {
        modal.error({
          title: intlRef.current.formatMessage({
            id: 'pages.pageStudio.save.failed',
            defaultMessage: '保存失败',
          }),
          width: 560,
          content: (
            <Space orientation="vertical" size={4} style={{ width: '100%' }}>
              <Typography.Text type="secondary">
                {extractErrorMessage(
                  saveError,
                  intlRef.current.formatMessage({
                    id: 'pages.pageStudio.save.retryLater',
                    defaultMessage: '保存失败，请稍后重试',
                  }),
                )}
              </Typography.Text>
              <ErrorDetailList error={saveError} />
            </Space>
          ),
        });
      } finally {
        setSaving(false);
      }
    },
    [loadDrafts, message, modal, selectedDraft, selectedDraftRevision, handleRegenerate],
  );

  // Selector sync has landed in the draft: reload the draft so EditorModal's spec and bindingFreshness
  // immediately reflect the sync result (structurally mirrors handleRegenerate).
  const handleSyncSelectorsApplied = useCallback(
    async (revision: number) => {
      if (selectedPageKey) {
        await loadDraftDetail(selectedPageKey);
        setSelectedDraftRevision(revision);
      }
      await loadDrafts();
    },
    [loadDraftDetail, loadDrafts, selectedPageKey],
  );

  const handleChangeChain = useCallback(
    async (pageKey: string) => {
      setSelectedPageKey(pageKey);
      setChangeChainVisible(true);
      setChangeChainLoading(true);
      try {
        setChangeChain(await getChangeChain(pageKey));
      } catch {
        message.error(
          intlRef.current.formatMessage({
            id: 'pages.pageStudio.changeChain.loadFailed',
            defaultMessage: '加载变更链失败',
          }),
        );
      } finally {
        setChangeChainLoading(false);
      }
    },
    [message],
  );

  const handleDiff = useCallback(
    async (pageKey: string) => {
      setSelectedPageKey(pageKey);
      setDiffVisible(true);
      setDiffLoading(true);
      try {
        const [, diff] = await Promise.all([loadDraftDetail(pageKey), getDiff(pageKey)]);
        setDiffData(diff);
      } catch {
        message.error(
          intlRef.current.formatMessage({
            id: 'pages.pageStudio.diff.loadFailed',
            defaultMessage: '加载 Diff 失败',
          }),
        );
      } finally {
        setDiffLoading(false);
      }
    },
    [loadDraftDetail, message],
  );

  const loadVersionHistory = useCallback(
    async (pageKey: string, page = 1, pageSize = versionPageSize) => {
      setVersionsLoading(true);
      try {
        const result = await listPageVersions(pageKey, {
          limit: pageSize,
          offset: (page - 1) * pageSize,
        });
        setVersionItems(result.items || []);
        setVersionTotal(result.total ?? (result.items || []).length);
        setCurrentDraftVersion(result.currentDraftRevision || 0);
        setCurrentPublishedVersion(result.currentPublishedVersion || 0);
      } catch {
        message.error(
          intlRef.current.formatMessage({
            id: 'pages.pageStudio.versions.loadFailed',
            defaultMessage: '加载版本历史失败',
          }),
        );
      } finally {
        setVersionsLoading(false);
      }
    },
    [message, versionPageSize],
  );

  const handleVersions = useCallback(
    async (pageKey: string) => {
      setSelectedPageKey(pageKey);
      setVersionsVisible(true);
      setVersionPage(1);
      setVersionPageSize(5);
      await Promise.all([loadDraftDetail(pageKey), loadVersionHistory(pageKey)]);
    },
    [loadDraftDetail, loadVersionHistory],
  );

  const handleMerge = useCallback(
    async (strategy: MergeStrategy) => {
      if (!selectedPageKey || selectedDraftRevision <= 0) {
        message.error(
          intlRef.current.formatMessage({
            id: 'pages.pageStudio.merge.invalidRevision',
            defaultMessage: '页面草稿版本无效，请刷新后重试',
          }),
        );
        return;
      }
      setMergeLoading(true);
      try {
        const result = await mergeChanges(selectedPageKey, {
          expectedDraftRevision: selectedDraftRevision,
          strategy,
        });
        if (result.draftRevision) {
          setSelectedDraftRevision(result.draftRevision);
        }
        message.success(
          intlRef.current.formatMessage(
            {
              id: 'pages.pageStudio.merge.autoSuccess',
              defaultMessage: '合并完成：{merged} 项自动合并，{conflicts} 项冲突',
            },
            { merged: result.merged, conflicts: result.conflicts },
          ),
        );
        setMergeVisible(false);
        loadDrafts();
      } catch {
        message.error(
          intlRef.current.formatMessage({
            id: 'pages.pageStudio.merge.failed',
            defaultMessage: '合并失败',
          }),
        );
      } finally {
        setMergeLoading(false);
      }
    },
    [loadDrafts, message, selectedDraftRevision, selectedPageKey],
  );

  const handleOpenManualMerge = useCallback(async () => {
    if (!selectedPageKey) {
      message.error(
        intlRef.current.formatMessage({
          id: 'pages.pageStudio.merge.selectPageFirst',
          defaultMessage: '请选择页面后再处理冲突',
        }),
      );
      return;
    }
    setMergeLoading(true);
    try {
      const preview = await mergeChanges(selectedPageKey, { strategy: 'manual', dryRun: true });
      setManualMergePreview(preview);
      setMergeVisible(false);
      setManualMergeVisible(true);
    } catch {
      message.error(
        intlRef.current.formatMessage({
          id: 'pages.pageStudio.merge.previewLoadFailed',
          defaultMessage: '加载冲突预览失败',
        }),
      );
    } finally {
      setMergeLoading(false);
    }
  }, [message, selectedPageKey]);

  const handleManualMergeSubmit = useCallback(
    async (payload: { conflicts: ConflictResolution[]; reason?: string }) => {
      if (!selectedPageKey || !manualMergePreview) {
        return;
      }

      setMergeLoading(true);
      try {
        const result = await mergeChanges(selectedPageKey, {
          expectedDraftRevision: selectedDraftRevision,
          strategy: 'manual',
          conflicts: payload.conflicts,
          reason: payload.reason,
        });
        if (result.draftRevision) {
          setSelectedDraftRevision(result.draftRevision);
        }
        message.success(
          intlRef.current.formatMessage(
            {
              id: 'pages.pageStudio.merge.manualSuccess',
              defaultMessage: '合并完成：草稿已更新到版本 {revision}',
            },
            { revision: result.draftRevision || '-' },
          ),
        );
        setManualMergeVisible(false);
        setManualMergePreview(null);
        loadDrafts();
      } catch {
        message.error(
          intlRef.current.formatMessage({
            id: 'pages.pageStudio.merge.manualFailed',
            defaultMessage: '手动合并失败',
          }),
        );
      } finally {
        setMergeLoading(false);
      }
    },
    [loadDrafts, manualMergePreview, message, selectedDraftRevision, selectedPageKey],
  );

  const handleRollbackDraftVersion = useCallback(
    async (version: number) => {
      if (!selectedPageKey) {
        return;
      }
      try {
        const result = await rollbackDraft(selectedPageKey, {
          expectedDraftRevision: selectedDraftRevision,
          version,
          reason: 'rollback draft from page studio',
        });
        setSelectedDraftRevision(result.draftRevision);
        message.success(result.message);
        await Promise.all([loadDrafts(), loadVersionHistory(selectedPageKey)]);
      } catch {
        message.error(
          intlRef.current.formatMessage({
            id: 'pages.pageStudio.rollback.draftFailed',
            defaultMessage: '回滚草稿失败',
          }),
        );
      }
    },
    [loadDrafts, loadVersionHistory, message, selectedDraftRevision, selectedPageKey],
  );

  const handleRollbackPublishedVersion = useCallback(
    async (version: number) => {
      if (!selectedPageKey) {
        return;
      }
      try {
        const result = await rollbackPublish(selectedPageKey, {
          expectedDraftRevision: selectedDraftRevision,
          version,
          reason: 'rollback published page from page studio',
        });
        setSelectedDraftRevision(result.draftRevision);
        message.success(result.message);
        await Promise.all([loadDrafts(), loadVersionHistory(selectedPageKey)]);
      } catch {
        message.error(
          intlRef.current.formatMessage({
            id: 'pages.pageStudio.rollback.publishFailed',
            defaultMessage: '回滚发布失败',
          }),
        );
      }
    },
    [loadDrafts, loadVersionHistory, message, selectedDraftRevision, selectedPageKey],
  );

  const columns = buildDraftColumns(
    {
      onEdit: handleEdit,
      onPreview: handlePreview,
      onPublish: handlePublish,
      onUnpublish: handleUnpublish,
      onRegenerate: handleRegenerate,
      onVersions: handleVersions,
      onChangeChain: handleChangeChain,
      onDiff: handleDiff,
      onMountMenu: (record) => void handleMountMenu(record),
    },
    modal,
    intl,
  );

  return (
    <PageContainer
      title={intl.formatMessage({ id: 'pages.pageStudio.title', defaultMessage: '页面工作台' })}
      subTitle={intl.formatMessage({
        id: 'pages.pageStudio.subtitle',
        defaultMessage: '注册能力后自动生成默认页面；预览、发布、运行无需手工创建页面',
      })}
    >
      <PageWorkflowGuide />

      {/* Bulk publish/unpublish: applies to all pages in the current scope. Publishing goes through the real
          chain of "recompute contract proposals → batch accept-and-publish for ready/basic proposals",
          digesting contract changes along with the recompute; unpublishing reuses the single-page real
          offline chain (the console menu is cleared accordingly). */}
      <Space style={{ display: 'flex', justifyContent: 'flex-end' }}>
        <Button
          type="primary"
          icon={<RocketOutlined />}
          loading={bulkLoading === 'publish'}
          onClick={() => {
            modal.confirm({
              title: intl.formatMessage({
                id: 'pages.pageStudio.bulkPublish.confirmTitle',
                defaultMessage: '一键发布全部',
              }),
              content: intl.formatMessage({
                id: 'pages.pageStudio.bulkPublish.confirmContent',
                defaultMessage:
                  '将重算提案并把所有 ready/basic 提案按真实链路发布（同 scope）。确认执行？',
              }),
              okText: intl.formatMessage({
                id: 'pages.pageStudio.bulkPublish.confirmOk',
                defaultMessage: '发布',
              }),
              onOk: handleBulkPublish,
            });
          }}
        >
          <FormattedMessage
            id="pages.pageStudio.bulkPublish.button"
            defaultMessage="一键发布全部"
          />
        </Button>
        <Button
          danger
          loading={bulkLoading === 'unpublish'}
          onClick={() => {
            modal.confirm({
              title: intl.formatMessage({
                id: 'pages.pageStudio.bulkUnpublish.confirmTitle',
                defaultMessage: '一键下架全部',
              }),
              content: intl.formatMessage({
                id: 'pages.pageStudio.bulkUnpublish.confirmContent',
                defaultMessage:
                  '将下线当前 scope 内全部已发布页面（运行控制台菜单随之清空）。确认执行？',
              }),
              okText: intl.formatMessage({
                id: 'pages.pageStudio.bulkUnpublish.confirmOk',
                defaultMessage: '下架',
              }),
              okButtonProps: { danger: true },
              onOk: handleBulkUnpublish,
            });
          }}
        >
          <FormattedMessage
            id="pages.pageStudio.bulkUnpublish.button"
            defaultMessage="一键下架全部"
          />
        </Button>
      </Space>

      <ProposalInbox focusPageKey={focusPageKey} />

      <Collapse
        style={{ marginTop: 16 }}
        defaultActiveKey={['advanced-page-management']}
        items={[
          {
            key: 'advanced-page-management',
            label: intl.formatMessage({
              id: 'pages.pageStudio.advancedPanel.label',
              defaultMessage: '高级页面管理（草稿编辑、挂载菜单、版本与回滚）',
            }),
            children: (
              <ProTable<PageSpecDraftSummary>
                columns={columns}
                dataSource={drafts}
                loading={loading}
                rowKey="pageKey"
                search={false}
                // #30 pagination runs server-side: total comes from the API; page changes/size changes re-fetch
                pagination={{
                  current: page,
                  pageSize,
                  total,
                  showSizeChanger: true,
                  onChange: (next, nextSize) => {
                    if (nextSize !== pageSize) {
                      setPage(1);
                      setPageSize(nextSize);
                    } else {
                      setPage(next);
                    }
                  },
                }}
                scroll={{ x: 1040 }}
                toolBarRender={() => [
                  <Input.Search
                    key="keyword-filter"
                    allowClear
                    style={{ width: 220 }}
                    placeholder={intl.formatMessage({
                      id: 'pages.pageStudio.filter.keyword',
                      defaultMessage: '搜索页面/标题/资源',
                    })}
                    onSearch={(value) => {
                      setKeywordFilter(value);
                      setPage(1);
                    }}
                  />,
                  <Select<PageDraftStatus>
                    key="status-filter"
                    style={{ width: 140 }}
                    allowClear
                    placeholder={intl.formatMessage({
                      id: 'pages.pageStudio.filter.status',
                      defaultMessage: '按状态过滤',
                    })}
                    value={statusFilter}
                    onChange={(value) => {
                      setStatusFilter(value ?? undefined);
                      setPage(1);
                    }}
                    options={buildStatusOptions(intl.formatMessage)}
                  />,
                  <ServerOptionsSelect
                    key="resource-filter"
                    style={{ width: 200 }}
                    placeholder={intl.formatMessage({
                      id: 'pages.pageStudio.filter.resource',
                      defaultMessage: '按资源过滤',
                    })}
                    fetchOptions={async () =>
                      (await listPageResources()).map((item) => ({
                        value: item.resourceKey,
                        label: item.resourceKey,
                        count: item.pageCount,
                      }))
                    }
                    value={resourceFilter}
                    onChange={(value) => {
                      setResourceFilter(value ?? undefined);
                      setPage(1);
                    }}
                  />,
                  <Button key="refresh" icon={<ReloadOutlined />} onClick={loadDrafts}>
                    <FormattedMessage id="pages.pageStudio.action.refresh" defaultMessage="刷新" />
                  </Button>,
                ]}
              />
            ),
          },
        ]}
      />

      <PreviewDrawer
        open={previewVisible}
        draft={selectedDraft}
        onClose={() => setPreviewVisible(false)}
      />

      <EditorModal
        open={editorVisible}
        pageKey={selectedPageKey}
        draft={selectedDraft}
        livePreview={livePreview}
        saving={saving}
        menus={mountMenus}
        currentMenuId={selectedDraft?.menuId ?? null}
        onClose={() => setEditorVisible(false)}
        onLivePreviewChange={setLivePreview}
        onSave={(options) => void handleSave(options)}
        onSpecChange={updateSelectedDraftSpec}
        onSyncSelectors={() => setSyncSelectorsVisible(true)}
      />

      <SelectorSyncReportModal
        open={syncSelectorsVisible && !!selectedPageKey}
        pageKey={selectedPageKey}
        onClose={() => setSyncSelectorsVisible(false)}
        onApplied={(revision) => {
          void handleSyncSelectorsApplied(revision);
        }}
      />

      <VersionsDrawer
        open={versionsVisible}
        pageKey={selectedPageKey}
        items={versionItems}
        loading={versionsLoading}
        page={versionPage}
        pageSize={versionPageSize}
        total={versionTotal}
        currentDraftVersion={currentDraftVersion}
        currentPublishedVersion={currentPublishedVersion}
        onClose={() => setVersionsVisible(false)}
        onPageChange={(p, ps) => {
          if (!selectedPageKey) return;
          setVersionPage(p);
          setVersionPageSize(ps);
          loadVersionHistory(selectedPageKey, p, ps);
        }}
        onRollbackDraft={(version) => void handleRollbackDraftVersion(version)}
        onRollbackPublished={(version) => void handleRollbackPublishedVersion(version)}
      />

      <ChangeChainDrawer
        open={changeChainVisible}
        chain={changeChain}
        loading={changeChainLoading}
        onClose={() => setChangeChainVisible(false)}
      />

      <DiffDrawer
        open={diffVisible}
        data={diffData}
        loading={diffLoading}
        onClose={() => setDiffVisible(false)}
        onMerge={() => setMergeVisible(true)}
      />

      <MergeModal
        open={mergeVisible}
        loading={mergeLoading}
        onCancel={() => setMergeVisible(false)}
        onAutoMerge={() => void handleMerge('auto')}
        onManualMerge={() => void handleOpenManualMerge()}
      />

      <MenuMountModal
        page={mountTarget}
        menus={mountMenus}
        saving={mountSaving}
        onCancel={() => setMountTarget(null)}
        onSubmit={(pageKey, menuId) => void handleMountSubmit(pageKey, menuId)}
      />

      <MergeConflictModal
        open={manualMergeVisible}
        loading={mergeLoading}
        preview={manualMergePreview}
        onCancel={() => setManualMergeVisible(false)}
        onSubmit={handleManualMergeSubmit}
      />
    </PageContainer>
  );
}
