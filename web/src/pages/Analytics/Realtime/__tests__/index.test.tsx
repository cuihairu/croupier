/**
 * The realtime dashboard grid structure (the 2026-09
 * unified card-grid rework): an auto-fit CSS Grid replaces
 * the fixed-span Row/Col; the primary and secondary
 * metrics form three groups (realtime active / scale and
 * stock / revenue conversion); all 12 metric cards render.
 * The hook is mocked wholesale (SSE does not enter jsdom);
 * the interaction logic is covered by
 * useRealtimeStream.test.tsx and Toolbar.test.tsx.
 */
import React from 'react';
import { render, screen } from '@testing-library/react';
import AnalyticsRealtimePage from '../index';
import type { StreamStatus } from '../types';

jest.mock('../useRealtimeStream', () => ({
  useRealtimeStream: () => ({
    data: { online: 12, active5M: 34, dauToday: 56 },
    loading: false,
    auto: true,
    setAuto: jest.fn(),
    streamStatus: 'connected' as StreamStatus,
    lastMessageAt: null,
    ptsOnline: [],
    ptsA5: [],
    ptsA15: [],
    ptsRev5: [],
    thrOnline: 0,
    setThrOnline: jest.fn(),
    thrA5: 0,
    setThrA5: jest.fn(),
    refresh: jest.fn(),
    clearTrend: jest.fn(),
  }),
}));

describe('实时大屏网格结构', () => {
  it('三个指标分组标题渲染', () => {
    render(<AnalyticsRealtimePage />);
    expect(screen.getByText('实时活跃')).toBeInTheDocument();
    expect(screen.getByText('规模与存量')).toBeInTheDocument();
    expect(screen.getByText('收入转化')).toBeInTheDocument();
  });

  it('12 张指标卡全部渲染（分组归位）', () => {
    render(<AnalyticsRealtimePage />);
    // the realtime-active group
    expect(screen.getByText('实时在线')).toBeInTheDocument();
    expect(screen.getByText('1分钟活跃')).toBeInTheDocument();
    expect(screen.getByText('5分钟活跃')).toBeInTheDocument();
    expect(screen.getByText('15分钟活跃')).toBeInTheDocument();
    // the scale-and-stock group
    expect(screen.getByText('今日峰值在线')).toBeInTheDocument();
    expect(screen.getByText('历史峰值在线')).toBeInTheDocument();
    expect(screen.getByText('今日DAU')).toBeInTheDocument();
    expect(screen.getByText('今日新增')).toBeInTheDocument();
    expect(screen.getByText('注册用户总数')).toBeInTheDocument();
    // the revenue-conversion group
    expect(screen.getByText('5分钟订单额(元)')).toBeInTheDocument();
    expect(screen.getByText('支付成功率')).toBeInTheDocument();
    expect(screen.getByText('今日充值(元)')).toBeInTheDocument();
  });

  it('网格容器使用 auto-fit CSS Grid（自适应列数）', () => {
    const { container } = render(<AnalyticsRealtimePage />);
    const grids = container.querySelectorAll<HTMLElement>('[data-testid="stat-grid"]');
    expect(grids).toHaveLength(3);
    grids.forEach((grid) => {
      expect(grid.style.display).toBe('grid');
      expect(grid.style.gridTemplateColumns).toBe('repeat(auto-fit, minmax(240px, 1fr))');
    });
  });

  it('流状态 Alert 正常渲染', () => {
    render(<AnalyticsRealtimePage />);
    expect(screen.getByText(/实时流已连接；当前没有业务事件时/)).toBeInTheDocument();
  });
});
