import { useCallback, useEffect, useMemo, useState } from 'react';
import type { Key } from 'react';
import { App } from 'antd';
import { history, useIntl } from '@umijs/max';
import { extractErrorMessage } from '@/utils/errors';
import {
  listDescriptors,
  listFunctionInstances,
  fetchAssignments,
  type FunctionDescriptor,
} from '@/services/api';
import { getFunctionSummary } from '@/services/api/functions-enhanced';
import { computeAssignmentScopes } from './assignmentScope';
import type { FunctionSummary } from '@/services/api/functions-enhanced';
import {
  batchSetFunctionVersionFloor,
  deleteFunctionVersionFloor,
  listFunctionVersionFloors,
  listFunctionVersionHistory,
  putFunctionVersionFloor,
} from '@/services/api/functions';
import { renderSchemaActions } from '@/components/page-schema/PageSchemaRenderer';
import { resolveSchemaIcon } from '@/components/page-schema/icons';
import { getScope, isScopeReady, subscribeScope, type Scope } from '@/stores/scope';
import { DIRECTORY_PAGE_SCHEMA } from './schema';
import { buildDirectoryColumns } from './columns';
import type { DetailRow, SummaryRow } from './types';

// Contract: GET /api/v1/functions/descriptors -> { functions: [...] }; a bare array is also tolerated.
type DescriptorListResponse =
  | FunctionDescriptor[]
  | { functions?: FunctionDescriptor[] }
  | { descriptors?: FunctionDescriptor[] };

function toDescriptorArray(input: DescriptorListResponse): FunctionDescriptor[] {
  if (Array.isArray(input)) return input;
  const envelope = input as {
    functions?: FunctionDescriptor[];
    descriptors?: FunctionDescriptor[];
  };
  if (Array.isArray(envelope.functions)) return envelope.functions;
  if (Array.isArray(envelope.descriptors)) return envelope.descriptors;
  return [];
}

function toSummaryRow(
  item: FunctionSummary,
  descriptor?: FunctionDescriptor,
  floors?: Record<string, string>,
  scopeIndex?: ReturnType<typeof computeAssignmentScopes>,
): SummaryRow {
  return {
    id: item.id,
    version: item.version || descriptor?.version,
    enabled: item.enabled,
    displayName: item.displayName || descriptor?.displayName,
    summary: item.summary || descriptor?.summary,
    resource: item.resource || descriptor?.resource,
    operation: item.operation || descriptor?.operation,
    // item.tags is always an array after normalization (possibly empty), so it must be judged by length
    // for the descriptor's tags fallback to take effect.
    tags: item.tags?.length ? item.tags : descriptor?.tags || [],
    minVersion: floors?.[item.id] || undefined,
    assignmentScope: scopeIndex
      ? {
          open: scopeIndex.openByFunction.get(item.id) || 0,
          total: scopeIndex.total,
        }
      : undefined,
  };
}

async function fetchSummary(): Promise<SummaryRow[]> {
  let descriptorItems: FunctionDescriptor[] = [];
  try {
    const descriptors = await listDescriptors();
    descriptorItems = toDescriptorArray(descriptors as DescriptorListResponse);
  } catch {
    // Descriptors enrich the summary only; the summary endpoint remains the source of truth.
  }
  const descMap = new Map<string, FunctionDescriptor>();
  descriptorItems.forEach((descriptor) => {
    if (descriptor.id) descMap.set(descriptor.id, descriptor);
  });

  // floors / open-scope whitelist fetch failures degrade independently (the floor column shows
  // unconfigured, the open-scope column shows unknown), without blocking the list's primary data.
  const [res, floors, assignmentsRes] = await Promise.all([
    getFunctionSummary(),
    listFunctionVersionFloors().catch(() => ({})),
    fetchAssignments().catch(() => undefined),
  ]);
  const scopeIndex = computeAssignmentScopes(assignmentsRes?.assignments);
  return res.map((item) => toSummaryRow(item, descMap.get(item.id), floors, scopeIndex));
}

export default function useDirectoryPage() {
  const { message } = App.useApp();
  const intl = useIntl();
  const [rows, setRows] = useState<SummaryRow[]>([]);
  // #26: function version history index (floor dropdown options); on failure it degrades to an empty
  // map (the dropdown shows "no version history", without affecting the list's primary data).
  const [versionIndex, setVersionIndex] = useState<Record<string, string[]>>({});
  const [floorSubmitting, setFloorSubmitting] = useState(false);
  const [loading, setLoading] = useState(false);
  const [detailVisible, setDetailVisible] = useState(false);
  const [selectedFunction, setSelectedFunction] = useState<DetailRow | null>(null);
  const [selectedRowKeys, setSelectedRowKeys] = useState<Key[]>([]);
  const [batchModalOpen, setBatchModalOpen] = useState(false);
  const [batchSubmitting, setBatchSubmitting] = useState(false);
  // #4: functions are registered isolated per (game, env), so the list must be re-fetched when the
  // scope changes via the top-bar GameSelector — previously it was fetched only on mount, so after
  // switching games it still showed the old scope's data.
  const [scope, setScope] = useState<Scope>(() => getScope());

  useEffect(() => {
    const off = subscribeScope((next) => setScope(next));
    return off;
  }, []);

  const buildInvokePath = useCallback((functionId: string) => {
    return `/functions/invoke?fid=${encodeURIComponent(functionId)}`;
  }, []);

  const reload = useCallback(async () => {
    setLoading(true);
    // The version index is re-fetched with the whole page (after a scope switch the options must follow the new scope's history)
    listFunctionVersionHistory()
      .then(setVersionIndex)
      .catch(() => setVersionIndex({}));
    try {
      setRows(await fetchSummary());
    } catch (e) {
      const errMsg =
        e instanceof Error
          ? e.message
          : intl.formatMessage({
              id: 'pages.functionsDirectory.error.loadFailed',
              defaultMessage: '加载失败',
            });
      message.error(errMsg);
    } finally {
      setLoading(false);
    }
  }, [intl, message]);

  // Re-fetch the whole table when scopeKey changes (the user switches game/environment); skip while
  // the scope is not ready — markScopeReady's emit triggers the first fetch (the request layer's
  // waitForResolvedScope is also a backstop).
  const scopeKey = `${scope.gameId || ''}:${scope.env || ''}`;
  useEffect(() => {
    if (!isScopeReady()) return;
    reload();
  }, [reload, scopeKey]);

  // reloadFloors only re-fetches the floor map and patches existing rows (without clearing the
  // selection) — a partial refresh after batch set/clear; on failure keep the current state so
  // operation feedback is not interrupted.
  const reloadFloors = useCallback(async () => {
    try {
      const floors = await listFunctionVersionFloors();
      setRows((prev) => prev.map((r) => ({ ...r, minVersion: floors[r.id] || undefined })));
    } catch {
      // The column keeps showing the old value, waiting for the next full-page reload
    }
  }, []);

  // applyBatchFloor unified value semantics: an empty minVersion string = batch clear (the backend
  // aligns with the single-function DELETE). Partial failures (failed non-empty) list details in a
  // warning; request-level failures show an error and keep the selection for retry. On success the
  // floor column is refreshed and the selection cleared.
  const applyBatchFloor = useCallback(
    async (minVersion: string) => {
      if (selectedRowKeys.length === 0) return;
      setBatchSubmitting(true);
      try {
        const ids = selectedRowKeys.map(String);
        const result = await batchSetFunctionVersionFloor(ids, minVersion);
        if (result.failed.length > 0) {
          message.warning(
            intl.formatMessage(
              {
                id: 'pages.functionsDirectory.batch.partialFailed',
                defaultMessage: '已更新 {updated} 个，失败 {failed} 个：{failedIds}',
              },
              {
                updated: result.updated,
                failed: result.failed.length,
                failedIds: result.failed.join(', '),
              },
            ),
          );
        } else if (minVersion) {
          message.success(
            intl.formatMessage(
              {
                id: 'pages.functionsDirectory.batch.saved',
                defaultMessage: '{count} 个函数的版本门槛已设为 {version}',
              },
              { count: result.updated, version: minVersion },
            ),
          );
        } else {
          message.success(
            intl.formatMessage(
              {
                id: 'pages.functionsDirectory.batch.cleared',
                defaultMessage: '{count} 个函数的版本门槛已清除',
              },
              { count: result.updated },
            ),
          );
        }
        await reloadFloors();
        setSelectedRowKeys([]);
        setBatchModalOpen(false);
      } catch (err) {
        // AUD-030: do not surface the raw exception message — prefer the unified backend error body's
        // message, falling back to the generic request-failure copy (the raw err.message is only a last
        // resort, to avoid leaking backend details).
        message.error(
          extractErrorMessage(
            err,
            intl.formatMessage({ id: 'app.request.error.default', defaultMessage: '请求失败' }),
          ),
        );
      } finally {
        setBatchSubmitting(false);
      }
    },
    [intl, message, reloadFloors, selectedRowKeys],
  );

  // #26: inline version-floor edit — picking a value goes through PUT, clearing goes through DELETE;
  // on success the floor column is refreshed locally (without clearing the selection or re-fetching the
  // whole page); on failure report the error and keep the original value.
  const changeSingleFloor = useCallback(
    async (functionId: string, minVersion: string | undefined) => {
      const previous = rows.find((r) => r.id === functionId)?.minVersion;
      setFloorSubmitting(true);
      try {
        if (minVersion) {
          await putFunctionVersionFloor(functionId, minVersion);
        } else {
          await deleteFunctionVersionFloor(functionId);
        }
        setRows((prev) => prev.map((r) => (r.id === functionId ? { ...r, minVersion } : r)));
        message.success(
          intl.formatMessage({
            id: minVersion
              ? 'pages.functionsDirectory.floorSelect.saved'
              : 'pages.functionsDirectory.floorSelect.cleared',
            defaultMessage: minVersion ? '版本门槛已更新' : '版本门槛已清除',
          }),
        );
      } catch (err) {
        // AUD-030: do not surface the raw exception message — prefer the unified backend error body's
        // message, falling back to the generic request-failure copy (the raw err.message is only a last
        // resort, to avoid leaking backend details).
        message.error(
          extractErrorMessage(
            err,
            intl.formatMessage({ id: 'app.request.error.default', defaultMessage: '请求失败' }),
          ),
        );
        // Roll back the cell's displayed value on failure
        setRows((prev) =>
          prev.map((r) => (r.id === functionId ? { ...r, minVersion: previous } : r)),
        );
      } finally {
        setFloorSubmitting(false);
      }
    },
    [intl, message, rows],
  );

  const rowSelection = useMemo(
    () => ({
      type: 'checkbox' as const,
      selectedRowKeys,
      onChange: (keys: Key[]) => setSelectedRowKeys(keys),
    }),
    [selectedRowKeys],
  );

  const processedData = useMemo(() => rows, [rows]);

  const handleViewDetail = useCallback(
    async (record: SummaryRow) => {
      try {
        const detailInfo: DetailRow = { ...record };
        try {
          const instances = await listFunctionInstances({ functionId: record.id });
          detailInfo.instances = instances?.instances?.length || 0;
        } catch {
          detailInfo.instances = 0;
        }
        setSelectedFunction(detailInfo);
        setDetailVisible(true);
      } catch {
        message.error(
          intl.formatMessage({
            id: 'pages.functionsDirectory.error.detailLoadFailed',
            defaultMessage: '获取详细信息失败',
          }),
        );
      }
    },
    [intl, message],
  );

  const columns = useMemo(
    () =>
      buildDirectoryColumns({
        intl,
        columns: DIRECTORY_PAGE_SCHEMA.columns,
        rowActions: DIRECTORY_PAGE_SCHEMA.rowActions,
        versions: Array.from(
          new Set(rows.map((r) => r.version).filter((v): v is string => Boolean(v))),
        ),
        versionIndex,
        onFloorChange: (functionId, minVersion) => {
          void changeSingleFloor(functionId, minVersion);
        },
        onOpenDetail: (record) => handleViewDetail(record),
        onOpenSchema: (id) =>
          history.push(`/functions/${encodeURIComponent(id)}?tab=config&subTab=schema`),
        onInvoke: (record) => {
          history.push(buildInvokePath(record.id));
        },
        onOpenAssignments: () => history.push('/functions/assignments'),
      }),
    [buildInvokePath, changeSingleFloor, handleViewDetail, intl, rows, versionIndex],
  );

  const headerActions = useMemo(
    () =>
      renderSchemaActions(
        {
          canWrite: true,
          flags: { loading },
          onAction: (key) => {
            if (key === 'refresh') reload();
          },
          renderIcon: resolveSchemaIcon,
        },
        DIRECTORY_PAGE_SCHEMA.headerActions,
      ),
    [loading, reload],
  );

  const drawerActions = useMemo(
    () =>
      renderSchemaActions(
        {
          canWrite: true,
          flags: { noSelection: !selectedFunction, loading },
          onAction: (key) => {
            if (!selectedFunction) return;
            if (key === 'detailPage') {
              history.push(`/functions/${encodeURIComponent(selectedFunction.id)}`);
              return;
            }
            if (key === 'contractVersions') {
              history.push(`/functions/${encodeURIComponent(selectedFunction.id)}?tab=versions`);
              return;
            }
            history.push(buildInvokePath(selectedFunction.id));
            setDetailVisible(false);
          },
          renderIcon: resolveSchemaIcon,
        },
        DIRECTORY_PAGE_SCHEMA.drawerActions,
      ),
    [buildInvokePath, selectedFunction, loading],
  );

  return {
    loading,
    processedData,
    columns,
    headerActions,
    scope,
    detailVisible,
    setDetailVisible,
    selectedFunction,
    drawerActions,
    handleViewDetail,
    buildInvokePath,
    selectedRowKeys,
    setSelectedRowKeys,
    rowSelection,
    batchModalOpen,
    setBatchModalOpen,
    batchSubmitting,
    applyBatchFloor,
    versionIndex,
    floorSubmitting,
  };
}
