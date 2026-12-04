import React, { useCallback, useEffect, useState, useMemo, useRef } from 'react';
import { PageContainer, ProTable } from '@ant-design/pro-components';
import { App, Alert, Button, Input, Select, Space } from 'antd';
import { ReloadOutlined } from '@ant-design/icons';
import { getFunctionInstances, type FunctionInstance } from '@/services/api';
import { listDescriptors, type FunctionDescriptor } from '@/services/api/functions';
import { localizedText } from '@/utils/localizedText';
import { StandardFilterBar, StandardListSection, SummaryOverview } from '@/components';
import { FormattedMessage, useIntl } from '@umijs/max';
import { buildInstanceColumns } from './columns';
import { useScopeReload } from '@/hooks/useScopeReload';
import { buildInstanceRowKey, type CoverageData, type FunctionInstanceRow } from './shared';
import InstanceDetailDrawer from './InstanceDetailDrawer';
import LogsModal from './LogsModal';
import DebugModal from './DebugModal';

export default () => {
  const { message } = App.useApp();
  const intl = useIntl();
  // Under a test mock useIntl returns a fresh reference each render; putting it straight into useCallback deps would make the request
  // effect rebuild endlessly; forwarding through a ref keeps callback deps stable while still reading the newest instance at run time
  const intlRef = useRef(intl);
  intlRef.current = intl;
  const [instances, setInstances] = useState<FunctionInstanceRow[]>([]);
  const [loading, setLoading] = useState(false);
  const [coverage, setCoverage] = useState<CoverageData | null>(null);
  const [keyword, setKeyword] = useState('');
  const [statusFilter, setStatusFilter] = useState<string>('');
  const [functionFilter, setFunctionFilter] = useState<string>('');
  const [detailOpen, setDetailOpen] = useState(false);
  const [logsOpen, setLogsOpen] = useState(false);
  const [debugOpen, setDebugOpen] = useState(false);
  const [selectedInstance, setSelectedInstance] = useState<FunctionInstance | null>(null);
  const [descriptorMeta, setDescriptorMeta] = useState<Record<string, FunctionDescriptor>>({});
  // Race condition guard: discard stale fetchData responses
  const fetchIdRef = useRef(0);

  const fetchData = useCallback(async () => {
    const fetchId = ++fetchIdRef.current;
    setLoading(true);
    try {
      const res = await getFunctionInstances();
      // Discard if a newer fetch has started
      if (fetchId !== fetchIdRef.current) return;
      const instanceList = res?.instances || [];
      const rowKeySeen = new Map<string, number>();
      const normalized = instanceList.map((instance, index) => {
        const serviceId = instance.serviceId || instance.providerId || '';
        return {
          ...instance,
          serviceId,
          rowKey: buildInstanceRowKey({ ...instance, serviceId }, index, rowKeySeen),
        };
      });
      setInstances(normalized as FunctionInstanceRow[]);

      // Calculate coverage statistics
      const functionsMap = new Map<string, number>();
      const resourcePrefixMap = new Map<string, number>();
      let activeCount = 0;
      let inactiveCount = 0;

      instanceList.forEach((instance) => {
        functionsMap.set(instance.functionId, (functionsMap.get(instance.functionId) || 0) + 1);

        // Instances endpoint does not carry FunctionSpec.resource yet; this is display-only.
        const resourcePrefix = instance.functionId.split('.')[0] || 'other';
        resourcePrefixMap.set(resourcePrefix, (resourcePrefixMap.get(resourcePrefix) || 0) + 1);

        if (instance.healthy || instance.status === 'running') {
          activeCount++;
        } else {
          inactiveCount++;
        }
      });

      const totalFunctions = functionsMap.size;
      const coveredFunctions = Array.from(functionsMap.values()).filter(
        (count) => count > 0,
      ).length;

      const functionsByResourcePrefix: Record<string, number> = {};
      resourcePrefixMap.forEach((count, resourcePrefix) => {
        functionsByResourcePrefix[resourcePrefix] = count;
      });

      setCoverage({
        totalFunctions: totalFunctions,
        coveredFunctions: coveredFunctions,
        coveragePercentage:
          totalFunctions > 0 ? Math.round((coveredFunctions / totalFunctions) * 100) : 0,
        totalInstances: instanceList.length,
        activeInstances: activeCount,
        inactiveInstances: inactiveCount,
        functionsByResourcePrefix: functionsByResourcePrefix,
      });
    } catch (e) {
      const errMsg =
        e instanceof Error
          ? e.message
          : intlRef.current.formatMessage({
              id: 'pages.functionsInstances.error.operationFailed',
              defaultMessage: '操作失败',
            });
      message.error(
        errMsg ||
          intlRef.current.formatMessage({
            id: 'pages.functionsInstances.error.loadFailed',
            defaultMessage: '加载失败',
          }),
      );
    } finally {
      setLoading(false);
    }
  }, [message]);

  useEffect(() => {
    fetchData();
  }, [fetchData]);

  // #32: the data source filters by the global scope (the X-Game-ID/X-Env headers); a game switch must refetch.
  useScopeReload(fetchData);

  const processedData = useMemo(() => {
    return instances.map((instance) => ({
      ...instance,
      statusColor:
        instance.healthy || instance.status === 'running'
          ? 'success'
          : instance.status === 'error'
            ? 'error'
            : 'default',
      statusText:
        instance.healthy || instance.status === 'running'
          ? '运行中'
          : instance.status === 'error'
            ? '错误'
            : '停止',
      lastSeen:
        instance.lastHeartbeat || instance.lastSeen
          ? new Date(instance.lastHeartbeat || instance.lastSeen || '').toLocaleString('zh-CN')
          : '未知',
    }));
  }, [instances]);

  // The function dropdown's description comes from the contract descriptor (summary/description + contract version)
  useEffect(() => {
    let cancelled = false;
    listDescriptors()
      .then((list) => {
        if (cancelled) return;
        const map: Record<string, FunctionDescriptor> = {};
        for (const d of list) {
          if (d?.id) map[d.id] = d;
        }
        setDescriptorMeta(map);
      })
      .catch(() => {
        /* A missing description does not block the filter's function */
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const functionOptions = useMemo(() => {
    return [...new Set(instances.map((instance) => instance.functionId))]
      .filter(Boolean)
      .sort()
      .map((funcId) => {
        const d = descriptorMeta[funcId];
        const summary = d ? localizedText(d.summary ?? d.description, intl.locale, '') : '';
        return {
          label: funcId,
          value: funcId,
          summary,
          contractVersion: d?.version ?? '',
        };
      });
  }, [instances, descriptorMeta, intl.locale]);

  const summary = useMemo(() => {
    return {
      totalInstances: coverage?.totalInstances || processedData.length,
      activeInstances: coverage?.activeInstances || 0,
      inactiveInstances: coverage?.inactiveInstances || 0,
      totalFunctions: coverage?.totalFunctions || functionOptions.length,
      resourcePrefixCount: Object.keys(coverage?.functionsByResourcePrefix || {}).length,
      coveragePercentage: coverage?.coveragePercentage || 0,
    };
  }, [coverage, functionOptions.length, processedData.length]);

  const filteredData = useMemo(() => {
    const normalizedKeyword = keyword.trim().toLowerCase();
    return processedData.filter((record) => {
      if (statusFilter) {
        if (statusFilter === 'running' && record.statusText !== '运行中') return false;
        if (statusFilter === 'error' && record.statusText !== '错误') return false;
        if (statusFilter === 'stopped' && record.statusText !== '停止') return false;
      }
      if (functionFilter && record.functionId !== functionFilter) return false;
      if (!normalizedKeyword) return true;
      const searchText = [
        record.agentId,
        record.serviceId,
        record.addr,
        record.functionId,
        record.version,
        record.sdkName,
        record.sdkVersion,
        record.agentVersion,
        record.gameId,
        record.env,
      ]
        .filter(Boolean)
        .join(' ')
        .toLowerCase();
      return searchText.includes(normalizedKeyword);
    });
  }, [functionFilter, keyword, processedData, statusFilter]);

  const hasFilters = Boolean(keyword.trim() || statusFilter || functionFilter);
  // Status filter display labels: running -> running / error -> error / anything else -> stopped (consistent with the pre-migration ternary)
  const filterStatusText =
    statusFilter === 'running'
      ? intl.formatMessage({
          id: 'pages.functionsInstances.status.running',
          defaultMessage: '运行中',
        })
      : statusFilter === 'error'
        ? intl.formatMessage({
            id: 'pages.functionsInstances.status.error',
            defaultMessage: '错误',
          })
        : intl.formatMessage({
            id: 'pages.functionsInstances.status.stopped',
            defaultMessage: '停止',
          });
  const filterSummary = [
    keyword.trim()
      ? intl.formatMessage(
          {
            id: 'pages.functionsInstances.filter.summarySearch',
            defaultMessage: `搜索 ${keyword.trim()}`,
          },
          { keyword: keyword.trim() },
        )
      : null,
    statusFilter
      ? intl.formatMessage(
          {
            id: 'pages.functionsInstances.filter.summaryStatus',
            defaultMessage: `状态 ${filterStatusText}`,
          },
          { status: filterStatusText },
        )
      : null,
    functionFilter
      ? intl.formatMessage(
          {
            id: 'pages.functionsInstances.filter.summaryFunction',
            defaultMessage: `函数 ${functionFilter}`,
          },
          { name: functionFilter },
        )
      : null,
  ]
    .filter(Boolean)
    .join(' / ');

  const handleDetail = useCallback((record: FunctionInstance) => {
    // Close other modals to prevent stale instance context
    setLogsOpen(false);
    setDebugOpen(false);
    setSelectedInstance(record);
    setDetailOpen(true);
  }, []);

  const handleLogs = useCallback((record: FunctionInstance) => {
    setSelectedInstance(record);
    setLogsOpen(true);
  }, []);

  const handleDebug = useCallback((record: FunctionInstance) => {
    setSelectedInstance(record);
    setDebugOpen(true);
  }, []);

  // The "open debug panel" inside the details drawer: switch to the debug modal and collapse the drawer
  const handleDebugFromDetail = useCallback((record: FunctionInstance) => {
    setDetailOpen(false);
    setSelectedInstance(record);
    setDebugOpen(true);
  }, []);

  const columns = useMemo(
    () =>
      buildInstanceColumns({
        onDetail: handleDetail,
        onLogs: handleLogs,
        onDebug: handleDebug,
      }),
    [handleDetail, handleLogs, handleDebug],
  );

  return (
    <PageContainer
      title={intl.formatMessage({
        id: 'pages.functionsInstances.page.title',
        defaultMessage: '函数实例管理',
      })}
      subTitle={intl.formatMessage({
        id: 'pages.functionsInstances.page.subTitle',
        defaultMessage: '监控和管理各个Agent实例上的函数注册情况',
      })}
      extra={[
        <Button key="refresh" icon={<ReloadOutlined />} onClick={fetchData}>
          <FormattedMessage id="pages.functionsInstances.action.refresh" defaultMessage="刷新" />
        </Button>,
      ]}
    >
      <Space orientation="vertical" size={16} style={{ width: '100%' }}>
        <SummaryOverview
          title={intl.formatMessage({
            id: 'pages.functionsInstances.summary.title',
            defaultMessage: '实例概览',
          })}
          description={intl.formatMessage({
            id: 'pages.functionsInstances.summary.description',
            defaultMessage:
              '这里应该优先回答哪些函数实例在线、分布在哪、哪里有异常。详情、日志和调试属于次级动作，应该在确认目标实例后再进入。',
          })}
          items={[
            {
              color: 'var(--brand-2)',
              text: intl.formatMessage(
                {
                  id: 'pages.functionsInstances.summary.totalInstances',
                  defaultMessage: `实例 ${summary.totalInstances}`,
                },
                { count: summary.totalInstances },
              ),
            },
            {
              color: '#52c41a',
              text: intl.formatMessage(
                {
                  id: 'pages.functionsInstances.summary.totalOnline',
                  defaultMessage: `在线 ${summary.activeInstances}`,
                },
                { count: summary.activeInstances },
              ),
            },
            {
              color: '#ff4d4f',
              text: intl.formatMessage(
                {
                  id: 'pages.functionsInstances.summary.totalOffline',
                  defaultMessage: `离线 ${summary.inactiveInstances}`,
                },
                { count: summary.inactiveInstances },
              ),
            },
            {
              color: '#2f54eb',
              text: intl.formatMessage(
                {
                  id: 'pages.functionsInstances.summary.totalFunctions',
                  defaultMessage: `函数 ${summary.totalFunctions}`,
                },
                { count: summary.totalFunctions },
              ),
            },
            {
              color: '#722ed1',
              text: intl.formatMessage(
                {
                  id: 'pages.functionsInstances.summary.totalResourcePrefixes',
                  defaultMessage: `资源前缀 ${summary.resourcePrefixCount}`,
                },
                { count: summary.resourcePrefixCount },
              ),
            },
          ]}
          hint={
            summary.inactiveInstances > 0
              ? intl.formatMessage(
                  {
                    id: 'pages.functionsInstances.summary.hintOffline',
                    defaultMessage: `当前有 ${summary.inactiveInstances} 个离线实例，建议先按状态过滤并查看详情。`,
                  },
                  { count: summary.inactiveInstances },
                )
              : intl.formatMessage(
                  {
                    id: 'pages.functionsInstances.summary.hintAllOnline',
                    defaultMessage: `函数覆盖率 ${summary.coveragePercentage}%，当前没有发现离线实例。`,
                  },
                  { percentage: summary.coveragePercentage },
                )
          }
          hintType={summary.inactiveInstances > 0 ? 'warning' : 'info'}
        />

        <Alert
          title={intl.formatMessage({
            id: 'pages.functionsInstances.alert.transitionalTitle',
            defaultMessage: '实例详情、日志和调试仍是过渡态',
          })}
          description={intl.formatMessage({
            id: 'pages.functionsInstances.alert.transitionalDescription',
            defaultMessage:
              '主列表已经接入真实注册数据，但详情指标、实例日志和在线调试还没有后端接口。这里保留入口，但不再把这些未完成能力放到主流程前面。',
          })}
          type="warning"
          showIcon
        />

        <StandardListSection
          title={intl.formatMessage({
            id: 'pages.functionsInstances.list.title',
            defaultMessage: '实例列表',
          })}
          extra={
            <Button icon={<ReloadOutlined />} onClick={fetchData}>
              <FormattedMessage
                id="pages.functionsInstances.list.refreshData"
                defaultMessage="刷新数据"
              />
            </Button>
          }
        >
          <StandardFilterBar
            resultText={intl.formatMessage(
              {
                id: 'pages.functionsInstances.list.resultCount',
                defaultMessage: `当前结果 ${filteredData.length} 个实例`,
              },
              { count: filteredData.length },
            )}
            controls={
              <>
                <Input
                  allowClear
                  placeholder={intl.formatMessage({
                    id: 'pages.functionsInstances.filter.searchPlaceholder',
                    defaultMessage: '搜索 agent/service/addr/function',
                  })}
                  style={{ width: 280 }}
                  value={keyword}
                  onChange={(e) => setKeyword(e.target.value)}
                />
                <Select
                  allowClear
                  placeholder={intl.formatMessage({
                    id: 'pages.functionsInstances.filter.status',
                    defaultMessage: '状态',
                  })}
                  style={{ width: 120 }}
                  value={statusFilter || undefined}
                  onChange={(value) => setStatusFilter(value || '')}
                  options={[
                    {
                      label: intl.formatMessage({
                        id: 'pages.functionsInstances.status.running',
                        defaultMessage: '运行中',
                      }),
                      value: 'running',
                    },
                    {
                      label: intl.formatMessage({
                        id: 'pages.functionsInstances.status.error',
                        defaultMessage: '错误',
                      }),
                      value: 'error',
                    },
                    {
                      label: intl.formatMessage({
                        id: 'pages.functionsInstances.status.stopped',
                        defaultMessage: '停止',
                      }),
                      value: 'stopped',
                    },
                  ]}
                />
                <Select
                  showSearch
                  allowClear
                  placeholder={intl.formatMessage({
                    id: 'pages.functionsInstances.filter.function',
                    defaultMessage: '函数',
                  })}
                  style={{ width: 260 }}
                  value={functionFilter || undefined}
                  onChange={(value) => setFunctionFilter(value || '')}
                  options={functionOptions}
                  optionFilterProp="value"
                  filterOption={(input, option) => {
                    const q = input.trim().toLowerCase();
                    if (!q) return true;
                    const o = option as { value?: string; summary?: string };
                    return (
                      String(o.value ?? '')
                        .toLowerCase()
                        .includes(q) ||
                      String(o.summary ?? '')
                        .toLowerCase()
                        .includes(q)
                    );
                  }}
                  optionRender={(option) => {
                    const o = option.data as { summary?: string; contractVersion?: string };
                    return (
                      <div style={{ lineHeight: 1.4 }}>
                        <div style={{ display: 'flex', justifyContent: 'space-between', gap: 8 }}>
                          <span style={{ fontFamily: 'monospace' }}>{option.label}</span>
                          {o.contractVersion ? (
                            <span style={{ color: 'rgba(0,0,0,0.45)', fontSize: 12 }}>
                              v{o.contractVersion}
                            </span>
                          ) : null}
                        </div>
                        {o.summary ? (
                          <div
                            style={{
                              color: 'rgba(0,0,0,0.55)',
                              fontSize: 12,
                              whiteSpace: 'nowrap',
                              overflow: 'hidden',
                              textOverflow: 'ellipsis',
                              maxWidth: 300,
                            }}
                          >
                            {o.summary}
                          </div>
                        ) : null}
                      </div>
                    );
                  }}
                  popupMatchSelectWidth={340}
                />
                {hasFilters ? (
                  <Button
                    onClick={() => {
                      setKeyword('');
                      setStatusFilter('');
                      setFunctionFilter('');
                    }}
                  >
                    <FormattedMessage
                      id="pages.functionsInstances.filter.clear"
                      defaultMessage="清空筛选"
                    />
                  </Button>
                ) : null}
              </>
            }
          />
          {hasFilters ? (
            <Alert
              style={{ marginBottom: 12 }}
              type="info"
              showIcon
              title={intl.formatMessage({
                id: 'pages.functionsInstances.filter.activeTitle',
                defaultMessage: '当前正在查看筛选后的实例范围',
              })}
              description={intl.formatMessage(
                {
                  id: 'pages.functionsInstances.filter.activeDescription',
                  defaultMessage: `已生效条件：${filterSummary}`,
                },
                { summary: filterSummary },
              )}
            />
          ) : null}

          <ProTable<FunctionInstance>
            rowKey="rowKey"
            loading={loading}
            columns={columns}
            dataSource={filteredData}
            scroll={{ x: 1120 }}
            pagination={{
              pageSize: 10,
              showSizeChanger: true,
              showQuickJumper: true,
              showTotal: (total) =>
                intl.formatMessage(
                  {
                    id: 'pages.functionsInstances.pagination.total',
                    defaultMessage: `共 ${total} 个实例`,
                  },
                  { total },
                ),
            }}
            dateFormatter="string"
            headerTitle={false}
            search={false}
            options={false}
            toolBarRender={false}
            locale={{
              emptyText: hasFilters
                ? intl.formatMessage({
                    id: 'pages.functionsInstances.list.emptyFiltered',
                    defaultMessage: '当前筛选条件下没有匹配实例，请放宽条件后重试。',
                  })
                : intl.formatMessage({
                    id: 'pages.functionsInstances.list.emptyDefault',
                    defaultMessage: '暂时没有实例数据，请先确认注册信息是否已经上报。',
                  }),
            }}
          />
        </StandardListSection>
      </Space>

      <InstanceDetailDrawer
        open={detailOpen}
        instance={selectedInstance}
        onClose={() => setDetailOpen(false)}
        onOpenLogs={handleLogs}
        onOpenDebug={handleDebugFromDetail}
      />

      <LogsModal open={logsOpen} instance={selectedInstance} onClose={() => setLogsOpen(false)} />

      <DebugModal
        open={debugOpen}
        instance={selectedInstance}
        onClose={() => setDebugOpen(false)}
      />
    </PageContainer>
  );
};
