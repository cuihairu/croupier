import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Alert, Button, Segmented, Space, Table, Tag, Tooltip } from 'antd';
import { useIntl } from '@umijs/max';
import { listSyntheticsResults, type SyntheticsResult } from '@/services/api/ops';
import { useScope } from '@/hooks/useScopeReload';
import { StandardFilterBar, StandardListSection } from '@/components';
import OpsAgentsPage from './index';

// The closed set of target categories (target classification design §4.4, same scope as the Ops/Nodes probe summary).
const TARGET_CATEGORY_GAME = 'game';
const TARGET_CATEGORY_THIRD_PARTY = 'third_party';

type CategoryFilter = '' | typeof TARGET_CATEGORY_GAME | typeof TARGET_CATEGORY_THIRD_PARTY;

/** The recent probe results section (the first slice of the synthetics page's responsibility face): below the
 * instance list it shows the latest reports of the current scope, keeping the execution-time category snapshot
 * column and the "all / game / third-party service" filter; unclassified (older agent reports carry no category
 * slot) is visible only under "all", without guessing categories. */
function SyntheticsProbeResults() {
  const intl = useIntl();
  const [rows, setRows] = useState<SyntheticsResult[]>([]);
  const [loading, setLoading] = useState(false);
  const [category, setCategory] = useState<CategoryFilter>('');
  const requestId = useRef(0);
  const { scope } = useScope();

  // A scope change -> a load reference change -> the effect below re-pulls; requestId rejects stale-scope
  // late responses (§5.2: page B never shows page A's data).
  const load = useCallback(() => {
    const currentRequestId = ++requestId.current;
    setRows([]);
    if (!scope.gameId || !scope.env) {
      setLoading(false);
      return;
    }
    setLoading(true);
    listSyntheticsResults(scope.gameId, scope.env, 100)
      .then((result) => {
        if (currentRequestId === requestId.current) setRows(result.items || []);
      })
      .finally(() => {
        if (currentRequestId === requestId.current) setLoading(false);
      });
  }, [scope.gameId, scope.env]);

  useEffect(() => {
    load();
  }, [load]);

  const categoryLabel = useCallback(
    (v?: string): string => {
      switch (v) {
        case TARGET_CATEGORY_GAME:
          return intl.formatMessage({
            id: 'pages.opsNodes.probe.category.game',
            defaultMessage: '游戏',
          });
        case TARGET_CATEGORY_THIRD_PARTY:
          return intl.formatMessage({
            id: 'pages.opsNodes.probe.category.thirdParty',
            defaultMessage: '第三方服务',
          });
        default:
          return intl.formatMessage({
            id: 'pages.opsNodes.probe.category.unclassified',
            defaultMessage: '未分类',
          });
      }
    },
    [intl],
  );

  const data = useMemo(
    () => (category ? rows.filter((row) => row.targetCategory === category) : rows),
    [category, rows],
  );

  const categoryOptions: { value: CategoryFilter; label: string }[] = [
    {
      value: '',
      label: intl.formatMessage({
        id: 'pages.opsNodes.probe.category.all',
        defaultMessage: '全部',
      }),
    },
    { value: TARGET_CATEGORY_GAME, label: categoryLabel(TARGET_CATEGORY_GAME) },
    {
      value: TARGET_CATEGORY_THIRD_PARTY,
      label: categoryLabel(TARGET_CATEGORY_THIRD_PARTY),
    },
  ];

  if (!scope.gameId || !scope.env) {
    return (
      <StandardListSection title="最近探测结果">
        <Alert type="info" showIcon title="请先选择游戏与环境。" />
      </StandardListSection>
    );
  }

  return (
    <StandardListSection title="最近探测结果" resultText={`当前结果 ${data.length} 条记录`}>
      <StandardFilterBar
        resultText={`结果 scope · gameId=${scope.gameId} env=${scope.env}`}
        controls={
          <Space wrap>
            <Segmented
              value={category}
              onChange={(value) => setCategory(value)}
              options={categoryOptions}
            />
            <Button onClick={load}>刷新</Button>
          </Space>
        }
      />
      <Table<SyntheticsResult>
        rowKey="id"
        loading={loading}
        dataSource={data}
        size="small"
        tableLayout="fixed"
        pagination={{ pageSize: 20 }}
        locale={{
          emptyText: rows.length ? '当前类别筛选下没有匹配记录。' : '当前游戏环境暂无探测结果。',
        }}
        columns={[
          {
            title: '时间',
            dataIndex: 'createdAt',
            width: 170,
            render: (v: number) => new Date(v).toLocaleString(),
          },
          { title: 'Agent', dataIndex: 'agentId', width: 150, ellipsis: true },
          {
            title: '类别',
            dataIndex: 'targetCategory',
            width: 110,
            render: (v?: string) =>
              v ? (
                <Tag color={v === TARGET_CATEGORY_GAME ? 'blue' : 'purple'}>{categoryLabel(v)}</Tag>
              ) : (
                // Unclassified: older agent reports carry no category slot. Missing stays missing; categories are not guessed.
                <Tooltip title="该行数据由旧版 agent 上报，未携带目标类别；升级后按配置补分类">
                  <Tag color="default">{categoryLabel(v)}</Tag>
                </Tooltip>
              ),
          },
          { title: '目标', dataIndex: 'target', width: 170, ellipsis: true },
          {
            title: '状态',
            dataIndex: 'status',
            width: 100,
            render: (v: string) => (
              <Tag
                color={
                  v === 'recovered'
                    ? 'green'
                    : v === 'failed' || v === 'unavailable'
                      ? 'red'
                      : 'blue'
                }
              >
                {v}
              </Tag>
            ),
          },
          {
            title: '延迟',
            dataIndex: 'latencyMs',
            width: 90,
            render: (v: number) => `${v} ms`,
          },
          { title: '错误分类', dataIndex: 'errorClass', width: 100 },
          { title: '错误', dataIndex: 'error', ellipsis: true, render: (v: string) => v || '-' },
        ]}
      />
    </StandardListSection>
  );
}

export default function SyntheticsAgentsPage() {
  return (
    <OpsAgentsPage agentType="synthetics">
      <SyntheticsProbeResults />
    </OpsAgentsPage>
  );
}
