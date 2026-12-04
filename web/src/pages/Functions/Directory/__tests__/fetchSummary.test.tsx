/**
 * The function catalog data pipeline (hook level): the descriptors
 * three-shape contract (a bare array / {functions} /
 * {descriptors} / exception degradation), summary as the only
 * source of truth + descriptors only enhancing, the descriptor
 * fallback allowed only when tags is an empty array, a floors
 * fetch failure degrading to an empty table, a whole-page load
 * failure message.error, and the detail drawer's instances fetch
 * failure falling back to 0. The batch-gate interactions live in
 * batchFloor.test.tsx; the drawer action routing in
 * drawerActions.test.tsx.
 */
import React from 'react';
import { App as AntdApp } from 'antd';
import { configure, fireEvent, render, screen, waitFor } from '@testing-library/react';
import useDirectoryPage from '../useDirectoryPage';
import { listDescriptors, listFunctionInstances, fetchAssignments } from '@/services/api';
import { getFunctionSummary } from '@/services/api/functions-enhanced';
import { listFunctionVersionFloors } from '@/services/api/functions';

configure({ asyncUtilTimeout: 5000 });
jest.setTimeout(20000);

jest.mock('@umijs/max', () => {
  const formatMessage = jest.fn(
    ({ defaultMessage }: { defaultMessage: string }, values?: Record<string, unknown>) =>
      Object.entries(values || {}).reduce(
        (msg: string, [key, val]) => msg.split(`{${key}}`).join(String(val)),
        defaultMessage,
      ),
  );
  // must return a stable reference: useDirectoryPage's fetch effect depends on intl,
  // a new object per render would rebuild without end (Maximum update depth).
  const intl = { formatMessage };
  return {
    __esModule: true,
    useIntl: () => intl,
    getIntl: () => intl,
    FormattedMessage: ({ defaultMessage }: { defaultMessage: string }) => defaultMessage,
    history: { push: jest.fn() },
  };
});

jest.mock('@/services/api', () => ({
  listDescriptors: jest.fn(),
  listFunctionInstances: jest.fn(),
  fetchAssignments: jest.fn(),
}));

jest.mock('@/services/api/functions-enhanced', () => ({
  getFunctionSummary: jest.fn(),
}));

// listFunctionVersionHistory is consumed with .then() inside reload; it must resolve (otherwise it throws synchronously)
jest.mock('@/services/api/functions', () => ({
  listFunctionVersionFloors: jest.fn(),
  listFunctionVersionHistory: jest.fn().mockResolvedValue({}),
  batchSetFunctionVersionFloor: jest.fn(),
  putFunctionVersionFloor: jest.fn(),
  deleteFunctionVersionFloor: jest.fn(),
}));

// PageSchemaRenderer's dependency graph is too heavy; the test targets the data-pipeline hook behavior -- replicated minimally by behavior.
jest.mock('@/components/page-schema/PageSchemaRenderer', () => ({
  renderSchemaActions: () => null,
}));

jest.mock('@/components/page-schema/icons', () => ({
  resolveSchemaIcon: () => null,
}));

const mockListDescriptors = jest.mocked(listDescriptors);
const mockGetSummary = jest.mocked(getFunctionSummary);
const mockListFloors = jest.mocked(listFunctionVersionFloors);
const mockInstances = jest.mocked(listFunctionInstances);
const mockFetchAssignments = jest.mocked(fetchAssignments);

const descriptor = {
  id: 'player.list',
  version: 'v9.9.9',
  displayName: '描述侧名称',
  summary: '描述侧摘要',
  resource: 'player',
  operation: 'list',
  tags: ['tag-from-descriptor'],
};

const summaryA = {
  id: 'player.list',
  version: '',
  enabled: true,
  displayName: '',
  summary: '',
  resource: '',
  operation: '',
  tags: [],
};

function Harness() {
  const page = useDirectoryPage();
  return (
    <div>
      <div data-testid="rows">{JSON.stringify(page.processedData)}</div>
      <div data-testid="detail">{JSON.stringify(page.selectedFunction)}</div>
      <button
        type="button"
        data-testid="open-detail"
        onClick={() =>
          page.handleViewDetail({ id: 'player.list', enabled: true, tags: [] } as never)
        }
      >
        open
      </button>
    </div>
  );
}

describe('函数目录数据管道', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockGetSummary.mockResolvedValue([summaryA] as never);
    mockListFloors.mockResolvedValue({});
    mockListDescriptors.mockResolvedValue({ functions: [descriptor] } as never);
    mockFetchAssignments.mockResolvedValue({ assignments: {} });
  });

  const renderAndLoad = async (expectedRows = 1) => {
    render(
      <AntdApp>
        <Harness />
      </AntdApp>,
    );
    await waitFor(() => {
      expect(JSON.parse(screen.getByTestId('rows').textContent || '[]').length).toBe(expectedRows);
    });
    return JSON.parse(screen.getByTestId('rows').textContent || '[]') as Array<
      Record<string, unknown>
    >;
  };

  it('summary 空字段由 descriptor 增强；item.tags 空数组才允许兜底；floors 落到 minVersion', async () => {
    mockListFloors.mockResolvedValue({ 'player.list': '0.3.0' });
    const rows = await renderAndLoad();
    expect(rows[0]).toMatchObject({
      id: 'player.list',
      version: 'v9.9.9',
      displayName: '描述侧名称',
      summary: '描述侧摘要',
      resource: 'player',
      operation: 'list',
      tags: ['tag-from-descriptor'],
      minVersion: '0.3.0',
    });
  });

  it('item 自身值优先于 descriptor 增强', async () => {
    mockGetSummary.mockResolvedValue([
      {
        ...summaryA,
        version: 'v1.0.0',
        displayName: '自身名称',
        tags: ['own-tag'],
      },
    ] as never);
    const rows = await renderAndLoad();
    expect(rows[0]).toMatchObject({
      version: 'v1.0.0',
      displayName: '自身名称',
      tags: ['own-tag'],
    });
  });

  it('descriptors 兼容裸数组形态', async () => {
    mockListDescriptors.mockResolvedValue([descriptor] as never);
    const rows = await renderAndLoad();
    expect(rows[0].displayName).toBe('描述侧名称');
  });

  it('descriptors 兼容 {descriptors:[...]} 信封形态', async () => {
    mockListDescriptors.mockResolvedValue({ descriptors: [descriptor] } as never);
    const rows = await renderAndLoad();
    expect(rows[0].displayName).toBe('描述侧名称');
  });

  it('descriptors 无键信封安全忽略', async () => {
    mockListDescriptors.mockResolvedValue({ unrelated: true } as never);
    const rows = await renderAndLoad();
    expect(rows[0].displayName).toBeUndefined();
  });

  it('descriptors 空 id 条目跳过、有效条目正常建索引', async () => {
    mockListDescriptors.mockResolvedValue({
      functions: [{ ...descriptor, id: '' }, descriptor],
    } as never);
    const rows = await renderAndLoad();
    expect(rows[0].displayName).toBe('描述侧名称');
  });

  it('descriptors 拉取失败仅失去增强，summary 主数据照常', async () => {
    mockListDescriptors.mockRejectedValue(new Error('desc down'));
    const rows = await renderAndLoad();
    expect(rows[0].id).toBe('player.list');
    expect(rows[0].displayName).toBeUndefined();
  });

  it('floors 拉取失败降级空表，minVersion 为空不阻塞列表', async () => {
    mockListFloors.mockRejectedValue(new Error('floors down'));
    const rows = await renderAndLoad();
    expect(rows[0].minVersion).toBeUndefined();
  });

  it('开放范围：白名单 map 折算 open/total（不在任何白名单 → 0/N）', async () => {
    mockFetchAssignments.mockResolvedValue({
      assignments: {
        'demo|prod': ['player.list'],
        'demo|dev': ['player.list'],
      },
    });
    mockGetSummary.mockResolvedValue([summaryA, { ...summaryA, id: 'other.fn' }] as never);
    const rows = await renderAndLoad(2);
    expect(rows.find((r) => r.id === 'player.list')?.assignmentScope).toEqual({
      open: 2,
      total: 2,
    });
    // in no whitelist: 0/2 (not opened)
    expect(rows.find((r) => r.id === 'other.fn')?.assignmentScope).toEqual({
      open: 0,
      total: 2,
    });
  });

  it('开放范围：从未保存过白名单 → total=0（默认开放）', async () => {
    mockFetchAssignments.mockResolvedValue({ assignments: {} });
    const rows = await renderAndLoad();
    expect(rows[0].assignmentScope).toEqual({ open: 0, total: 0 });
  });

  it('开放范围：白名单拉取失败 → assignmentScope 缺省（未知态）', async () => {
    mockFetchAssignments.mockRejectedValue(new Error('assignments down'));
    const rows = await renderAndLoad();
    expect(rows[0].assignmentScope).toBeUndefined();
  });

  it('summary 主数据失败：message.error 展示错误信息', async () => {
    mockGetSummary.mockRejectedValue(new Error('summary exploded'));
    render(
      <AntdApp>
        <Harness />
      </AntdApp>,
    );
    expect(await screen.findByText('summary exploded')).toBeInTheDocument();
  });

  it('详情抽屉 instances 拉取失败兜底 0 且抽屉照常打开', async () => {
    mockInstances.mockRejectedValue(new Error('instances down'));
    render(
      <AntdApp>
        <Harness />
      </AntdApp>,
    );
    fireEvent.click(screen.getByTestId('open-detail'));
    await waitFor(() => {
      const detail = JSON.parse(screen.getByTestId('detail').textContent || 'null');
      expect(detail).toMatchObject({ id: 'player.list', instances: 0 });
    });
  });
});
