/**
 * BUG-003 regression: the LB monitor's ownership-vs-LB reconciliation
 * card.
 *
 * The original implementation showed the ownership rate with
 * `@ant-design/charts`' Gauge. Measured in practice, that path cannot
 * get a percentage: `@ant-design/plots` 2.6.8's gauge adaptor rewrites
 * `data: percent` into `data: { value: percent }`, while `@antv/g2`
 * 5.4.8's Gauge mark destructures only
 * `{name, target, total, percent, thresholds}` -- `value` is not among
 * them, so target/total/percent all end up undefined, the y channel
 * degrades to undefined/NaN, and neither the needle nor the reading
 * reflects the real ownership rate.
 *
 * It now renders with antd `Progress type="dashboard"`. This case locks
 * two things:
 * 1. the ownership-rate conversion's boundaries (0 agents, 0 backends,
 *    truncation above 100%);
 * 2. the component actually rendering a readable numeric reading
 *    (instead of a blank chart canvas).
 */
import React from 'react';
import { act, render, screen, waitFor } from '@testing-library/react';

// the component contains a 30s poll + several async loads; rendering and assertions both run slow
jest.setTimeout(60000);

jest.mock('@ant-design/plots', () => {
  throw new Error(
    'BUG-003 回归：LBMonitor 不得再依赖 @ant-design/plots 的 Gauge（gauge adaptor 会把 percent 丢成 {value}）',
  );
});

const mockListOpsNodes = jest.fn();
const mockQueryLbStats = jest.fn();
const mockFetchClusterInfo = jest.fn();

jest.mock('@/services/api/ops', () => ({
  listOpsNodes: (...args: unknown[]) => mockListOpsNodes(...args),
  queryLbStats: () => mockQueryLbStats(),
  fetchClusterInfo: () => mockFetchClusterInfo(),
}));
jest.mock('@/services/api/lbStats', () => ({
  // params must pass through: the component distinguishes the sessions query from the server_status query by content, two calls
  queryLbStats: (args: { query: string }) => mockQueryLbStats(args),
}));

// the Line chart depends on canvas, which has no render implementation under jsdom; unrelated to the reconciliation card under test, replaced with a stub.
jest.mock('@ant-design/charts', () => ({
  Line: () => <div data-testid="mock-line-chart" />,
  Gauge: () => {
    throw new Error('BUG-003 回归：不得再使用 @ant-design/charts 的 Gauge');
  },
}));

import { ownershipRatioPercent } from '../index';
import type { OpsNode } from '@/services/api/ops';

function makeNode(id: string): OpsNode {
  return { agentId: id } as unknown as OpsNode;
}

describe('ownershipRatioPercent（BUG-003 换算边界）', () => {
  it('无 agent 时为 0，不返回 NaN', () => {
    expect(ownershipRatioPercent([], ['a', 'b'])).toBe(0);
    expect(ownershipRatioPercent([], [])).toBe(0);
  });

  it('无 backend 时分母取 1，避免除零', () => {
    expect(ownershipRatioPercent([makeNode('1'), makeNode('2')], [])).toBe(100);
    expect(Number.isNaN(ownershipRatioPercent([makeNode('1')], []))).toBe(false);
  });

  it('正常比例按 0-100 换算并四舍五入', () => {
    expect(ownershipRatioPercent([makeNode('1')], ['a', 'b', 'c', 'd'])).toBe(25);
    expect(ownershipRatioPercent([makeNode('1'), makeNode('2')], ['a', 'b'])).toBe(100);
    // 1/3 → 33.33… → 33
    expect(ownershipRatioPercent([makeNode('1')], ['a', 'b', 'c'])).toBe(33);
  });

  it('agent 数多于 backend 数时截断到 100', () => {
    const nodes = [makeNode('1'), makeNode('2'), makeNode('3')];
    expect(ownershipRatioPercent(nodes, ['only-one'])).toBe(100);
  });

  it('结果始终落在 0-100 整数区间（任意输入组合）', () => {
    for (let n = 0; n <= 5; n += 1) {
      for (let b = 0; b <= 5; b += 1) {
        const pct = ownershipRatioPercent(
          Array.from({ length: n }, (_, i) => makeNode(`n${i}`)),
          Array.from({ length: b }, (_, i) => `b${i}`),
        );
        expect(Number.isInteger(pct)).toBe(true);
        expect(pct).toBeGreaterThanOrEqual(0);
        expect(pct).toBeLessThanOrEqual(100);
        expect(Number.isNaN(pct)).toBe(false);
      }
    }
  });
});

describe('LBMonitor 对账卡片渲染（BUG-003）', () => {
  /**
   * Builds one Prometheus instant-query result row.
   *
   * The timestamp must be "now": the component merges samples into a
   * 10-minute rolling window (appendHistory drops points before the
   * cutoff), so a hard-coded historical time would be filtered out
   * wholesale and the backend dedup array would end up empty.
   */
  const nowSec = () => Math.floor(Date.now() / 1000);
  const promRow = (proxy: string, value: number) => ({
    metric: { proxy },
    value: [nowSec(), String(value)],
  });

  beforeEach(() => {
    jest.clearAllMocks();
    // nodes decides the agent count (the numerator)
    mockListOpsNodes.mockResolvedValue({
      nodes: [makeNode('a1'), makeNode('a2')],
    });
    // with lbStats disabled the component goes straight to the empty state (no reconciliation card); it must be enabled
    mockFetchClusterInfo.mockResolvedValue({ lbStats: { enabled: true } });
    // the backend count (the denominator) comes from deduplicating the sessions query result: 4 backends here
    mockQueryLbStats.mockImplementation((args: { query: string }) => {
      if (args.query.includes('haproxy_backend_current_sessions')) {
        return Promise.resolve({
          data: {
            result: [
              promRow('web-1', 3),
              promRow('web-2', 2),
              promRow('web-3', 1),
              promRow('web-4', 5),
            ],
          },
        });
      }
      // haproxy_server_status: a per-state metric family; UP with value 1 = healthy
      return Promise.resolve({
        data: {
          result: ['web1', 'web2', 'web3', 'web4'].map((server) => ({
            metric: { server, state: 'UP' },
            value: [nowSec(), '1'],
          })),
        },
      });
    });
  });

  it('渲染出归属率读数与归属/后端计数文本，不出现空白画布', async () => {
    const LBMonitor = (await import('../index')).default;
    // the component fetches clusterInfo/lbStats/nodes asynchronously after mount; wrap in act and flush
    // those promises so the state updates do not land outside act.
    let container: HTMLElement = document.body;
    await act(async () => {
      ({ container } = render(<LBMonitor />));
    });

    // the ownership-rate text (the readable reading beyond Progress)
    await waitFor(() => {
      expect(screen.getByText(/归属\s*2\s*\/\s*LB 后端\s*4/)).toBeInTheDocument();
    });
    // Progress's reading: 2 agents / 4 backends -> 50%
    await waitFor(() => {
      expect(screen.getByText('50%')).toBeInTheDocument();
    });
    expect(container.textContent).not.toMatch(/NaN|Infinity/);
  });

  it('无 agent 时归属率为 0%，不出现 NaN/Infinity', async () => {
    mockListOpsNodes.mockResolvedValue({ nodes: [] });
    const LBMonitor = (await import('../index')).default;
    let container: HTMLElement = document.body;
    await act(async () => {
      ({ container } = render(<LBMonitor />));
    });

    await waitFor(() => {
      expect(screen.getByText(/归属\s*0\s*\/\s*LB 后端\s*4/)).toBeInTheDocument();
    });
    await waitFor(() => {
      expect(screen.getByText('0%')).toBeInTheDocument();
    });
    expect(container.textContent).not.toMatch(/NaN|Infinity/);
  });
});
