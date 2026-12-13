/**
 * AnalyticsContextBar unit test (DATA-007).
 *
 * The bar is the single place where an analytics page declares "what this
 * number is": scope, business-day range, timezone, unit, state, freshness and
 * the source it came from. Two properties matter and are locked here:
 *
 * 1. It renders only fields that are actually present. A missing timezone must
 *    stay missing — defaulting to UTC would silently make two incomparable
 *    numbers look comparable.
 * 2. The state vocabulary (ok / no_data / unavailable / disabled) is shared
 *    with the warehouse cards, so the same state always reads the same way.
 */
import React from 'react';
import { render, screen } from '@testing-library/react';
import AnalyticsContextBar, { contextFromMeta, provenanceLines } from '../queryContext';
import type { AnalyticsQueryContext } from '../queryContext';

jest.mock('@umijs/max', () => ({
  useIntl: () => ({
    formatMessage: (
      opts: { defaultMessage?: string; id?: string },
      values?: Record<string, unknown>,
    ) =>
      Object.entries(values || {}).reduce(
        (msg: string, [key, val]) => msg.split(`{${key}}`).join(String(val)),
        opts.defaultMessage ?? opts.id ?? '',
      ),
  }),
}));

describe('AnalyticsContextBar', () => {
  it('什么都不披露 + 无 provenance → 不渲染任何东西', () => {
    const { container } = render(<AnalyticsContextBar ctx={{}} />);
    expect(container).toBeEmptyDOMElement();
  });

  it('全字段 → 每个标签按固定顺序出现', () => {
    const ctx: AnalyticsQueryContext = {
      gameId: 'game-a',
      env: 'prod',
      from: '2026-09-01',
      to: '2026-09-07',
      timezone: 'Asia/Shanghai',
      unit: '人 · %',
      state: 'ok',
      freshness: '2026-09-07T00:00:00Z',
      computedAt: '2026-09-07T03:00:00Z',
      legacy: true,
      notes: ['采样 10%'],
    };
    render(<AnalyticsContextBar ctx={ctx} />);

    const tags = Array.from(document.querySelectorAll('.ant-tag')).map((el) => el.textContent);
    expect(tags).toEqual([
      '范围: game-a / prod',
      '日期: 2026-09-01 ~ 2026-09-07',
      '业务时区: Asia/Shanghai',
      '单位: 人 · %',
      '已就绪',
      '数据截至: 2026-09-07T00:00:00Z',
      '最近回算: 2026-09-07T03:00:00Z',
      '旧版数据',
      '口径说明',
    ]);
  });

  it('缺字段不补默认值：没有时区就没有时区标签', () => {
    render(<AnalyticsContextBar ctx={{ unit: '笔' }} />);
    expect(screen.getByText('单位: 笔')).toBeInTheDocument();
    expect(screen.queryByText(/业务时区/)).toBeNull();
    expect(screen.queryByText(/数据截至/)).toBeNull();
    expect(screen.queryByText(/日期/)).toBeNull();
  });

  it('只有一端日期 → 日期标签显示那一端，不造出区间', () => {
    render(<AnalyticsContextBar ctx={{ to: '2026-09-07' }} />);
    expect(screen.getByText('日期: 2026-09-07')).toBeInTheDocument();
  });

  it('四个状态映射到共享词表与情绪色', () => {
    const cases: Array<[string, string, string]> = [
      ['ok', '已就绪', 'success'],
      ['no_data', '窗口内无数据', 'warning'],
      ['unavailable', '查询失败', 'error'],
      ['disabled', '未启用', 'default'],
    ];
    for (const [state, label, tone] of cases) {
      const { unmount } = render(<AnalyticsContextBar ctx={{ state }} />);
      const tag = screen.getByText(label);
      expect(tag).toBeInTheDocument();
      expect(tag.className).toContain(`ant-tag-${tone}`);
      unmount();
    }
  });

  it('未登记状态 → 未知（不猜成 ok）', () => {
    render(<AnalyticsContextBar ctx={{ state: 'partial' }} />);
    expect(screen.getByText('未知')).toBeInTheDocument();
  });

  it('provenance 单独存在也能渲染（口径说明），并带出技术标识', () => {
    render(
      <AnalyticsContextBar
        provenance={{
          source: 'relational',
          authoritativeTable: 'behavior_events',
          approximation: 'exact',
          scope: 'game-a/prod',
          authoritative: false,
          note: 'no auto-sync',
        }}
      />,
    );
    expect(screen.getByText('口径说明')).toBeInTheDocument();
  });

  it('空白 notes 被过滤，不因为它渲染空标签', () => {
    render(<AnalyticsContextBar ctx={{ notes: ['', '   '] }} />);
    expect(screen.queryByText('口径说明')).toBeNull();
  });

  it('extra 透传（页面自定义尾随标签）', () => {
    render(<AnalyticsContextBar ctx={{ unit: '笔' }} extra={<span>自定义</span>} />);
    expect(screen.getByText('自定义')).toBeInTheDocument();
  });
});

describe('contextFromMeta', () => {
  it('把 source meta 折叠成上下文：时区/状态/新鲜度/备注', () => {
    const ctx = contextFromMeta(
      { timezone: 'UTC', state: 'no_data', freshness: '2026-09-07', note: 'sampled 10%' },
      { unit: '人', notes: ['页面备注'] },
    );
    expect(ctx).toMatchObject({
      unit: '人',
      timezone: 'UTC',
      state: 'no_data',
      freshness: '2026-09-07',
    });
    expect(ctx.notes).toEqual(['页面备注', 'sampled 10%']);
  });

  it('meta 缺省时保留页面自己的值，不写入 undefined 覆盖', () => {
    const ctx = contextFromMeta(null, { timezone: 'Asia/Tokyo', unit: '笔' });
    expect(ctx.timezone).toBe('Asia/Tokyo');
    expect(ctx.notes).toEqual([]);
  });
});

describe('provenanceLines', () => {
  it('只输出存在的技术字段', () => {
    expect(provenanceLines(undefined)).toEqual([]);
    expect(provenanceLines({ source: 'relational' })).toEqual(['source: relational']);
    expect(
      provenanceLines({
        source: 'clickhouse',
        authoritativeTable: 'analytics.daily_users',
        approximation: 'hll',
        scope: 'game-a/prod',
        authoritative: true,
      }),
    ).toEqual([
      'source: clickhouse',
      'table: analytics.daily_users',
      'approximation: hll',
      'scope: game-a/prod',
    ]);
  });

  it('authoritative=false 显式标注（关系镜像不是权威）', () => {
    expect(provenanceLines({ authoritative: false })).toEqual(['authoritative: false']);
  });
});
