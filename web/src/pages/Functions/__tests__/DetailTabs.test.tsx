/**
 * DetailTabs' AnalyticsTab / WarningsTab:
 * AnalyticsTab fetches getFunctionAnalytics and shows the four
 * metric cards (a failure silently zeroes out);
 * WarningsTab fetches listFunctionWarnings and shows the warning
 * rows (a failure gives an empty table), "view all" jumps to the
 * function warnings page carrying function_id.
 */
import React from 'react';
import { render, screen, fireEvent, waitFor, configure } from '@testing-library/react';
import { history } from '@umijs/max';
import { AnalyticsTab, WarningsTab } from '../DetailTabs';
import { getFunctionAnalytics, listFunctionWarnings } from '@/services/api/functions';

configure({ asyncUtilTimeout: 5000 });
jest.setTimeout(20000);

// @umijs/max uses setupTests' global mock (history.push is a jest.fn)
const mockHistoryPush = history.push as jest.Mock;

jest.mock('@/services/api/functions', () => ({
  getFunctionAnalytics: jest.fn(),
  listFunctionWarnings: jest.fn(),
}));

const mockAnalytics = jest.mocked(getFunctionAnalytics);
const mockWarnings = jest.mocked(listFunctionWarnings);

describe('AnalyticsTab', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  it('按 functionId 拉取并展示指标卡', async () => {
    mockAnalytics.mockResolvedValue({
      totalCalls: 1234,
      successRate: 97.5,
      avgLatency: 42,
      callsToday: 7,
    });
    render(<AnalyticsTab functionId="player.ban" />);

    await waitFor(() => expect(mockAnalytics).toHaveBeenCalledWith('player.ban'));
    expect(await screen.findByText('总调用次数')).toBeInTheDocument();
    expect(screen.getByText('成功率')).toBeInTheDocument();
    expect(screen.getByText('平均延迟')).toBeInTheDocument();
    expect(screen.getByText('今日调用')).toBeInTheDocument();
    // StatisticCard splits the number across spans (thousands separators); assert on the whole text
    expect(document.body.textContent).toContain('97.5');
  });

  it('有调用但成功率为 0 → 有调用分支 + 红色阈值，不显示「—」', async () => {
    mockAnalytics.mockResolvedValue({
      totalCalls: 50,
      successRate: 0,
      avgLatency: 12,
      callsToday: 3,
    });
    render(<AnalyticsTab functionId="player.ban" />);

    await waitFor(() => expect(mockAnalytics).toHaveBeenCalledWith('player.ban'));
    expect(await screen.findByText('成功率')).toBeInTheDocument();
    // hasCalls=true -> takes the successRate || 0 and < 95 red branches
    expect(document.body.textContent).not.toContain('—');
    expect(document.body.textContent).toContain('50');
  });

  it('接口失败静默归零不崩', async () => {
    mockAnalytics.mockRejectedValue(new Error('boom'));
    render(<AnalyticsTab functionId="player.ban" />);

    await waitFor(() => expect(mockAnalytics).toHaveBeenCalled());
    expect(await screen.findByText('总调用次数')).toBeInTheDocument();
  });

  it('零调用时成功率显示「—」不伪造百分比', async () => {
    mockAnalytics.mockResolvedValue({
      totalCalls: 0,
      successRate: 0,
      avgLatency: 0,
      callsToday: 0,
    });
    render(<AnalyticsTab functionId="player.ban" />);

    await waitFor(() => expect(mockAnalytics).toHaveBeenCalledWith('player.ban'));
    expect(await screen.findByText('—')).toBeInTheDocument();
    // no fabricated percentage number should appear
    expect(document.body.textContent).not.toContain('100');
  });
});

describe('WarningsTab', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockHistoryPush.mockClear();
  });

  it('展示告警行与告警代码', async () => {
    mockWarnings.mockResolvedValue({
      items: [
        {
          key: 'w-1',
          functionId: 'player.ban',
          version: 'v1.2.3',
          code: 'FUNCTION_ID_INVALID',
          message: 'function_id 格式错误',
          count: 3,
          lastSeen: '2026-09-14T10:00:00Z',
        },
      ],
    });
    render(<WarningsTab functionId="player.ban" />);

    await waitFor(() =>
      expect(mockWarnings).toHaveBeenCalledWith({ functionId: 'player.ban', limit: 200 }),
    );
    expect(await screen.findByText('FUNCTION_ID_INVALID')).toBeInTheDocument();
    expect(screen.getByText('v1.2.3')).toBeInTheDocument();
  });

  it('接口失败显示空表', async () => {
    mockWarnings.mockRejectedValue(new Error('boom'));
    render(<WarningsTab functionId="player.ban" />);

    await waitFor(() => expect(mockWarnings).toHaveBeenCalled());
    // the antd Table empty-state copy (the default en locale shows No data; it appears in several title/description spots)
    const empties = await screen.findAllByText(/No data|暂无数据/);
    expect(empties.length).toBeGreaterThan(0);
  });

  it('「查看全部」跳转函数告警页并携带 function_id', async () => {
    mockWarnings.mockResolvedValue({ items: [] });
    render(<WarningsTab functionId="player ban" />);

    const viewAll = await screen.findByRole('button', { name: /查\s*看\s*全\s*部/ });
    fireEvent.click(viewAll);
    expect(mockHistoryPush).toHaveBeenCalledWith('/functions/warnings?function_id=player%20ban');
  });

  it('items 非数组脏值兜底空表；code/version 空列渲染 -', async () => {
    mockWarnings.mockResolvedValue({ items: 'corrupt' } as unknown as Awaited<
      ReturnType<typeof listFunctionWarnings>
    >);
    render(<WarningsTab functionId="player.ban" />);
    await waitFor(() => expect(mockWarnings).toHaveBeenCalled());
    expect(await screen.findAllByText(/No data|暂无数据/)).not.toHaveLength(0);

    // an empty warning code/version -> the Tag and text column fall back to '-'
    mockWarnings.mockResolvedValue({
      items: [
        {
          key: 'w-2',
          functionId: 'player.ban',
          version: '',
          code: '',
          message: 'x',
          count: 1,
          lastSeen: '2026-09-14T10:00:00Z',
        },
      ],
    });
    render(<WarningsTab functionId="player.ban" />);
    await waitFor(() => expect(mockWarnings).toHaveBeenCalledTimes(2));
    expect(await screen.findAllByText('-')).not.toHaveLength(0);
  });
});
