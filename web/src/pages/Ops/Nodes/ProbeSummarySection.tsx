import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Alert, Button, Select, Space, Table, Tag, Tooltip, Typography } from 'antd';
import { ReloadOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import { StandardListSection } from '@/components';
import { getOpsProbeSummary, type ProbeSummaryRow } from '@/services/api/opsProbe';
import { useScopeReload } from '@/hooks/useScopeReload';
import { extractErrorMessage } from '@/utils/errors';

const { Text } = Typography;

// Closed set of target-category filters (target classification design §4.4): '' = all;
// unclassified rows (older agents) are only visible under "all" and are not counted into any category.
const TARGET_CATEGORY_ALL = '';
const TARGET_CATEGORY_GAME = 'game';
const TARGET_CATEGORY_THIRD_PARTY = 'third_party';
const TARGET_CATEGORY_OPTIONS = [
  TARGET_CATEGORY_ALL,
  TARGET_CATEGORY_GAME,
  TARGET_CATEGORY_THIRD_PARTY,
];

// Probe online summary card (agent-health-recovery-review §13.2):
// one row = target × execution location, showing window open/closed state (a two-state fact)
// + window aggregate counts + most recent failure reason + data freshness;
// **no single composite score** — the weights have no real-data backing.
// The online-trend column stays explicitly greyed out until the SDK metric entry point is integrated
// (not integrated is a first-class state).
// Protocol targets additionally carry type/adapter/failure-phase annotations (§5.5.3 four states):
// unreachable (dial failure) and protocol failure (handshake/status failing midway) can be
// distinguished in the liveness column alone, without reading the reason text.
// Category filtering goes through server-side aggregation (scope + category filtering happens on the server, not a frontend filter).
export default function ProbeSummarySection() {
  const intl = useIntl();
  // Under test mocks, useIntl returns a new reference on every render; putting it directly into the
  // useCallback deps would rebuild the request effect endlessly (the same Ops/Status pitfall);
  // forwarding it through a ref keeps the load deps stable.
  const intlRef = useRef(intl);
  intlRef.current = intl;
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState<string>('');
  const [rows, setRows] = useState<ProbeSummaryRow[]>([]);
  const [onlineDataIntegrated, setOnlineDataIntegrated] = useState(false);
  const [category, setCategory] = useState<string>(TARGET_CATEGORY_ALL);
  const categoryRef = useRef(category);
  categoryRef.current = category;

  const load = useCallback(async () => {
    setLoading(true);
    setLoadError('');
    try {
      const r = await getOpsProbeSummary(categoryRef.current || undefined);
      setRows(r?.rows ?? []);
      setOnlineDataIntegrated(Boolean(r?.onlineDataIntegrated));
    } catch (error) {
      setRows([]);
      setLoadError(
        extractErrorMessage(
          error,
          intlRef.current.formatMessage({
            id: 'pages.opsNodes.probe.loadFailed',
            defaultMessage: '探针汇总加载失败',
          }),
        ),
      );
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  // Switching the category re-queries immediately (server-side aggregation; after switching, the data must be
  // re-fetched, otherwise rows from the old category remain displayed).
  const handleCategoryChange = useCallback(
    (value: string) => {
      // Sync the ref first: load reads categoryRef.current, and the re-render triggered by setCategory
      // does not run before the event callback returns — updating the ref first is what lets this query carry the new category.
      categoryRef.current = value;
      setCategory(value);
      load();
    },
    [load],
  );

  // The scope (X-Game-ID/X-Env) is injected by the global interceptor for server-side filtering:
  // after switching game/environment the data must be re-fetched, otherwise the panel shows rows from the previous scope.
  useScopeReload(load);

  // Problem rows first: look at the unhealthy ones before the healthy ones; within groups, sorted stably by execution location + target.
  const sorted = useMemo(
    () =>
      [...rows].sort((a, b) => {
        if (a.available !== b.available) return a.available ? 1 : -1;
        const an = `${a.agentId}/${a.target}`;
        const bn = `${b.agentId}/${b.target}`;
        return an.localeCompare(bn);
      }),
    [rows],
  );

  const unavailableCount = useMemo(() => rows.filter((r) => !r.available).length, [rows]);

  // Category label (target classification §4.4): game = the game itself / third_party = third-party service;
  // an empty category = an older agent did not carry the category bit — rendered as unclassified
  // (authorized diagnosis, not counted into any category's statistics).
  const categoryLabel = useCallback((v?: string): string => {
    switch (v) {
      case TARGET_CATEGORY_GAME:
        return intlRef.current.formatMessage({
          id: 'pages.opsNodes.probe.category.game',
          defaultMessage: '游戏',
        });
      case TARGET_CATEGORY_THIRD_PARTY:
        return intlRef.current.formatMessage({
          id: 'pages.opsNodes.probe.category.thirdParty',
          defaultMessage: '第三方服务',
        });
      default:
        return intlRef.current.formatMessage({
          id: 'pages.opsNodes.probe.category.unclassified',
          defaultMessage: '未分类',
        });
    }
  }, []);

  // Liveness label (§5.5.3 protocol four-state annotation surface):
  //   available × protocol   = verified (a protocol Check has succeeded, state 4);
  //   available × non-protocol × protocolExpected = reachable ≠ available (L1 probe succeeded, the
  //     protocol layer is not integrated, state 2; secondary label "protocol probing not integrated", greyed out);
  //   unavailable × protocol distinguishes unreachable (dial, never entered protocol interaction) from
  //     protocol failure (handshake/status failing midway) by the failure phase;
  //   no phase marker = the phase is undefined for this target or the older agent did not report it, falling back to the kernel two-state copy.
  const statusLabel = useCallback((available: boolean, r: ProbeSummaryRow): string => {
    if (available) {
      if (r.probeType === 'protocol') {
        return intlRef.current.formatMessage({
          id: 'pages.opsNodes.probe.verified',
          defaultMessage: '已验证',
        });
      }
      if (r.protocolExpected) {
        return intlRef.current.formatMessage({
          id: 'pages.opsNodes.probe.reachableOnly',
          defaultMessage: '可达≠可用',
        });
      }
      return intlRef.current.formatMessage({
        id: 'pages.opsNodes.probe.available',
        defaultMessage: '可用',
      });
    }
    if (r.probeType !== 'protocol') {
      return intlRef.current.formatMessage({
        id: 'pages.opsNodes.probe.unavailable',
        defaultMessage: '不可用',
      });
    }
    if (r.phase === 'dial') {
      return intlRef.current.formatMessage({
        id: 'pages.opsNodes.probe.unreachable',
        defaultMessage: '不可达',
      });
    }
    if (r.phase) {
      return intlRef.current.formatMessage(
        { id: 'pages.opsNodes.probe.protocolFailed', defaultMessage: '协议失败·{phase}' },
        { phase: r.phase },
      );
    }
    return intlRef.current.formatMessage({
      id: 'pages.opsNodes.probe.unavailable',
      defaultMessage: '不可用',
    });
  }, []);

  // Liveness label colors: unavailable red; verified green; reachable ≠ available orange (a warning, not a fault); other available states green.
  const statusColor = useCallback((available: boolean, r: ProbeSummaryRow): string => {
    if (!available) return 'red';
    if (r.probeType === 'protocol') return 'green';
    if (r.protocolExpected) return 'orange';
    return 'green';
  }, []);

  const columns = [
    {
      title: intl.formatMessage({
        id: 'pages.opsNodes.probe.column.location',
        defaultMessage: '执行位置',
      }),
      dataIndex: 'agentId',
      width: 190,
      render: (_: unknown, r: ProbeSummaryRow) => (
        <Space orientation="vertical" size={0}>
          <Text>{r.agentId}</Text>
          <Text type="secondary" style={{ fontSize: 12 }}>
            {r.gameId && r.env
              ? `${r.gameId} / ${r.env}`
              : intl.formatMessage({
                  id: 'pages.opsNodes.probe.platformScope',
                  defaultMessage: '平台级',
                })}
          </Text>
        </Space>
      ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.opsNodes.probe.column.target',
        defaultMessage: '目标',
      }),
      dataIndex: 'target',
      width: 160,
      ellipsis: true,
    },
    {
      title: intl.formatMessage({
        id: 'pages.opsNodes.probe.column.category',
        defaultMessage: '类别',
      }),
      dataIndex: 'targetCategory',
      width: 110,
      render: (v?: string) =>
        v ? (
          <Tag color={v === TARGET_CATEGORY_GAME ? 'blue' : 'purple'}>{categoryLabel(v)}</Tag>
        ) : (
          // Unclassified: the older agent report has no category bit. Show the absence as an absence; do not guess the category.
          <Tooltip
            title={intl.formatMessage({
              id: 'pages.opsNodes.probe.categoryMissing',
              defaultMessage: '该行数据由旧版 agent 上报，未携带目标类别；升级后按配置补分类',
            })}
          >
            <Tag color="default">{categoryLabel(v)}</Tag>
          </Tooltip>
        ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.opsNodes.probe.column.semantics',
        defaultMessage: '视角',
      }),
      dataIndex: 'semantics',
      width: 110,
      render: (v?: string) => <Tag color={v === 'readiness' ? 'blue' : 'default'}>{v || '-'}</Tag>,
    },
    {
      title: intl.formatMessage({
        id: 'pages.opsNodes.probe.column.probeType',
        defaultMessage: '探测类型',
      }),
      dataIndex: 'probeType',
      width: 120,
      render: (_: unknown, r: ProbeSummaryRow) =>
        r.probeType ? (
          <Tag>
            {r.probeType}
            {r.protocol ? `:${r.protocol}` : ''}
          </Tag>
        ) : (
          // The older agent did not report the type (a new wire field): show the absence as an absence; do not guess the type.
          <Tooltip
            title={intl.formatMessage({
              id: 'pages.opsNodes.probe.probeTypeMissing',
              defaultMessage: '该行数据由旧版 agent 上报，未携带探测类型',
            })}
          >
            <Text type="secondary">-</Text>
          </Tooltip>
        ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.opsNodes.probe.column.status',
        defaultMessage: '探活',
      }),
      dataIndex: 'available',
      width: 120,
      render: (available: boolean, r: ProbeSummaryRow) =>
        available && r.protocolExpected && r.probeType !== 'protocol' ? (
          <Space size={4} wrap>
            <Tag color={statusColor(available, r)}>{statusLabel(available, r)}</Tag>
            <Tag color="default">
              {intl.formatMessage({
                id: 'pages.opsNodes.probe.protocolNotIntegrated',
                defaultMessage: '未接入协议探测',
              })}
            </Tag>
          </Space>
        ) : (
          <Tag color={statusColor(available, r)}>{statusLabel(available, r)}</Tag>
        ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.opsNodes.probe.column.window',
        defaultMessage: '窗口时长',
      }),
      dataIndex: 'windowDurationMs',
      width: 110,
      render: (ms: number | undefined, r: ProbeSummaryRow) =>
        r.windowOpen && typeof ms === 'number' && ms > 0 ? (
          `${(ms / 1000).toFixed(1)}s`
        ) : (
          <Text type="secondary">-</Text>
        ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.opsNodes.probe.column.checkedFailed',
        defaultMessage: '检查 / 失败',
      }),
      key: 'checkedFailed',
      width: 130,
      render: (_: unknown, r: ProbeSummaryRow) => `${r.checked} / ${r.failed}`,
    },
    {
      title: intl.formatMessage({
        id: 'pages.opsNodes.probe.column.successRate',
        defaultMessage: '成功率',
      }),
      dataIndex: 'successRate',
      width: 100,
      render: (rate: number, r: ProbeSummaryRow) =>
        r.checked > 0 ? (
          `${(rate * 100).toFixed(1)}%`
        ) : (
          // checked=0 = never probed, not "all succeeded" — show the absence as an absence.
          <Tooltip
            title={intl.formatMessage({
              id: 'pages.opsNodes.probe.noSamples',
              defaultMessage: '窗口内没有采样，指标缺失',
            })}
          >
            <Text type="secondary">-</Text>
          </Tooltip>
        ),
    },
    {
      title: intl.formatMessage({
        id: 'pages.opsNodes.probe.column.lastReason',
        defaultMessage: '最近失败原因',
      }),
      dataIndex: 'lastReason',
      ellipsis: true,
      render: (v?: string) =>
        v ? <Text style={{ fontSize: 12 }}>{v}</Text> : <Text type="secondary">-</Text>,
    },
    {
      title: intl.formatMessage({
        id: 'pages.opsNodes.probe.column.reportAt',
        defaultMessage: '数据时间',
      }),
      dataIndex: 'lastReportAt',
      width: 170,
      render: (v?: string) => <Text type="secondary">{v || '-'}</Text>,
    },
  ];

  return (
    <StandardListSection
      title={intl.formatMessage({
        id: 'pages.opsNodes.probe.title',
        defaultMessage: '探针汇总',
      })}
      extra={
        <Space>
          <Select
            value={category}
            onChange={handleCategoryChange}
            size="small"
            style={{ minWidth: 132 }}
            aria-label={intl.formatMessage({
              id: 'pages.opsNodes.probe.categoryFilter',
              defaultMessage: '按目标类别筛选',
            })}
            options={TARGET_CATEGORY_OPTIONS.map((v) => ({
              value: v,
              label:
                v === TARGET_CATEGORY_ALL
                  ? intl.formatMessage({
                      id: 'pages.opsNodes.probe.category.all',
                      defaultMessage: '全部',
                    })
                  : categoryLabel(v),
            }))}
          />
          {rows.length > 0 ? (
            <Text type="secondary">
              {intl.formatMessage(
                {
                  id: 'pages.opsNodes.probe.resultCount',
                  defaultMessage: `目标 ${rows.length} / 异常 ${unavailableCount}`,
                },
                { total: rows.length, bad: unavailableCount },
              )}
            </Text>
          ) : null}
          <Button
            icon={<ReloadOutlined />}
            onClick={load}
            loading={loading}
            size="small"
            aria-label={intl.formatMessage({
              id: 'pages.opsNodes.probe.refresh',
              defaultMessage: '刷新探针汇总',
            })}
          />
        </Space>
      }
    >
      {loadError ? (
        <Alert type="error" showIcon title={loadError} style={{ marginBottom: 12 }} />
      ) : null}
      {!onlineDataIntegrated ? (
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 12 }}
          title={intl.formatMessage({
            id: 'pages.opsNodes.probe.notIntegrated',
            defaultMessage: '在线趋势：未接入在线数据',
          })}
          description={intl.formatMessage({
            id: 'pages.opsNodes.probe.notIntegratedDesc',
            defaultMessage:
              '在线人数/峰值来源是游戏服务器自身上报，需 SDK 提供 metric 上报入口；未接入前本页只呈现探活事实，不做推导。',
          })}
        />
      ) : null}
      <Table<ProbeSummaryRow>
        rowKey={(r) => `${r.agentId}/${r.target}`}
        size="small"
        dataSource={sorted}
        loading={loading}
        columns={columns}
        tableLayout="fixed"
        scroll={{ x: 1450 }}
        pagination={false}
        locale={{
          emptyText: intl.formatMessage({
            id: 'pages.opsNodes.probe.empty',
            defaultMessage: '暂无探针数据：agent 未配置 probe.targets，或尚未上报采样。',
          }),
        }}
      />
      <Text type="secondary" style={{ fontSize: 12 }}>
        {intl.formatMessage({
          id: 'pages.opsNodes.probe.scopeHint',
          defaultMessage: '列表按顶栏游戏/环境过滤（同环境行 + 平台级行）。',
        })}
      </Text>
    </StandardListSection>
  );
}
