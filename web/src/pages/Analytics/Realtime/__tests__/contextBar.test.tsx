/**
 * Realtime dashboard source disclosure (DATA-007).
 *
 * The screen used to show a stream-status Alert and nothing else: the numbers
 * had no unit, no "as of" stamp and no statement of what the windows mean. The
 * shared context bar now carries the stream's own state (connected -> ok,
 * stale -> no_data, error -> unavailable), the last-frame freshness stamp, the
 * unit and the rolling-window definition, so this page reads like the batch
 * analytics pages without pretending the realtime source is the warehouse.
 *
 * The hook is mocked here (not in the shared index suite) because the case has
 * to vary streamStatus / lastMessageAt / data.source per test.
 */
import React from 'react';
import { render, screen } from '@testing-library/react';
import AnalyticsRealtimePage from '../index';
import type { RealtimeData, StreamStatus } from '../types';

const hookState: {
  data: RealtimeData;
  streamStatus: StreamStatus;
  lastMessageAt: number | null;
} = {
  data: {},
  streamStatus: 'connected',
  lastMessageAt: null,
};

jest.mock('../useRealtimeStream', () => ({
  useRealtimeStream: () => ({
    data: hookState.data,
    loading: false,
    auto: true,
    setAuto: jest.fn(),
    streamStatus: hookState.streamStatus,
    lastMessageAt: hookState.lastMessageAt,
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

beforeEach(() => {
  hookState.data = {};
  hookState.streamStatus = 'connected';
  hookState.lastMessageAt = null;
});

describe('实时大屏 来源披露（DATA-007）', () => {
  it('connected → 已就绪 + 数据截至；窗口定义进入口径说明', () => {
    hookState.data = { online: 12, source: { windowSeconds: 900 } };
    hookState.lastMessageAt = Date.UTC(2026, 8, 5, 3, 0, 0);
    render(<AnalyticsRealtimePage />);

    expect(screen.getByText('单位: 人 · 元 · %')).toBeInTheDocument();
    expect(screen.getByText('已就绪')).toBeInTheDocument();
    expect(screen.getByText('数据截至: 2026-09-05T03:00:00.000Z')).toBeInTheDocument();
    expect(screen.getByText('口径说明')).toBeInTheDocument();
  });

  it('stale → 窗口内无数据（连接还在但没有新帧，不是 0）', () => {
    hookState.streamStatus = 'stale';
    hookState.data = { online: 0 };
    render(<AnalyticsRealtimePage />);

    expect(screen.getByText('窗口内无数据')).toBeInTheDocument();
    expect(screen.queryByText('已就绪')).toBeNull();
  });

  it('error → 查询失败', () => {
    hookState.streamStatus = 'error';
    render(<AnalyticsRealtimePage />);

    expect(screen.getByText('查询失败')).toBeInTheDocument();
  });

  it('connecting → 不声明状态（未知就是未知，不当成 ok）', () => {
    hookState.streamStatus = 'connecting';
    render(<AnalyticsRealtimePage />);

    expect(screen.queryByText('已就绪')).toBeNull();
    expect(screen.queryByText('窗口内无数据')).toBeNull();
    expect(screen.queryByText('查询失败')).toBeNull();
  });

  it('没有数据帧 → 不渲染数据截至；有 source 定义才出现口径说明', () => {
    render(<AnalyticsRealtimePage />);

    expect(screen.queryByText(/数据截至/)).toBeNull();
    expect(screen.queryByText('口径说明')).toBeNull();
    // the unit still renders: it describes the cards, not the payload
    expect(screen.getByText('单位: 人 · 元 · %')).toBeInTheDocument();
  });
});
