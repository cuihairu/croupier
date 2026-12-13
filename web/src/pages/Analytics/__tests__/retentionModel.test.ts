/**
 * retentionModel unit test (DATA-007).
 *
 * These are the pure helpers behind the retention page: `buildRetentionTable`
 * turns a payload into rows + a column set, `retentionCellKind` classifies one
 * cell, `formatRetentionRate` renders it. They are tested directly here so the
 * page suite does not have to construct every edge case through the DOM.
 *
 * Locked contracts:
 * - windowStates are authoritative: each entry names its own window, so a
 *   payload that persists D1/D30 (skipping D7) yields two columns, not a
 *   shifted three-column matrix;
 * - a rate on a non-computed window is discarded (rate null) -- a pending
 *   window must never carry a number;
 * - a computed rate of 0 survives as 0 (kind 'computed', rendered '0.00%');
 *   null/missing rate on a computed window degrades to 'missing' rather than
 *   pretending to be a zero;
 * - cohorts without windowStates fall back to the legacy positional array
 *   mapped onto the default windows [1,7,30]; a short array leaves the rest
 *   'missing', and the table flags `legacy` so the page can disclose it;
 * - empty/null input yields an empty table (no fabricated columns -- the page
 *   supplies its own default header when `windows` is empty);
 * - malformed windowStates entries (no numeric window) are skipped instead of
 *   colliding on the `undefined` key.
 */
import { buildRetentionTable, formatRetentionRate, retentionCellKind } from '../retentionModel';
import type { AnalyticsRetentionCohort } from '@/services/api/analytics';

function cohort(over: Partial<AnalyticsRetentionCohort>): AnalyticsRetentionCohort {
  return { cohort: '2026-09-01', users: 10, ...over } as AnalyticsRetentionCohort;
}

describe('buildRetentionTable windowStates 权威路径', () => {
  it('按窗口名建列（跳过 D7 也不移位）+ 保留真实 0', () => {
    const table = buildRetentionTable([
      cohort({
        windowStates: [
          { window: 1, state: 'computed', users: 10, retained: 6, rate: 0.6 },
          { window: 30, state: 'computed', users: 10, retained: 0, rate: 0 },
        ],
      }),
    ]);

    expect(table.windows).toEqual([1, 30]);
    expect(table.legacy).toBe(false);
    expect(table.rows).toHaveLength(1);
    expect(table.rows[0].cells[1]).toMatchObject({ state: 'computed', rate: 0.6, retained: 6 });
    expect(table.rows[0].cells[7]).toBeUndefined();
    // computed 0 keeps its number
    expect(table.rows[0].cells[30].rate).toBe(0);
    expect(retentionCellKind(table.rows[0].cells[30])).toBe('computed');
    expect(formatRetentionRate(table.rows[0].cells[30].rate)).toBe('0.00%');
  });

  it('非 computed 窗口上的 rate 被丢弃（未成熟/不可用都不带数字）', () => {
    const table = buildRetentionTable([
      cohort({
        windowStates: [
          { window: 7, state: 'immature', users: 10, rate: 0.42 },
          { window: 30, state: 'unavailable', users: 10, rate: 0.1 },
        ],
      }),
    ]);

    expect(table.rows[0].cells[7].rate).toBeNull();
    expect(retentionCellKind(table.rows[0].cells[7])).toBe('immature');
    expect(table.rows[0].cells[30].rate).toBeNull();
    expect(retentionCellKind(table.rows[0].cells[30])).toBe('unavailable');
  });

  it('computed 但缺 rate → missing（不伪装成 0）', () => {
    const table = buildRetentionTable([
      cohort({ windowStates: [{ window: 1, state: 'computed', users: 10 }] }),
    ]);
    expect(table.rows[0].cells[1].rate).toBeNull();
    expect(retentionCellKind(table.rows[0].cells[1])).toBe('missing');
  });

  it('畸形 windowStates 条目被跳过（无 window 数字）', () => {
    const table = buildRetentionTable([
      cohort({
        windowStates: [
          { state: 'computed', rate: 0.5 } as never,
          null as never,
          { window: 7, state: 'computed', users: 10, retained: 2, rate: 0.2 },
        ],
      }),
    ]);
    expect(table.windows).toEqual([7]);
    expect(Object.keys(table.rows[0].cells)).toEqual(['7']);
  });

  it('时区与回算时间透传到行（页面据此渲染披露标签）', () => {
    const table = buildRetentionTable([
      cohort({ timezone: 'Asia/Shanghai', computedAt: '2026-09-05T03:00:00Z' }),
    ]);
    expect(table.rows[0].timezone).toBe('Asia/Shanghai');
    expect(table.rows[0].computedAt).toBe('2026-09-05T03:00:00Z');
  });
});

describe('buildRetentionTable legacy 回退路径', () => {
  it('无 windowStates → retention 位置映射到默认窗口 [1,7,30]，短数组余下为 missing', () => {
    const table = buildRetentionTable([cohort({ retention: [0.5, 0.25] as never })]);

    expect(table.legacy).toBe(true);
    expect(table.windows).toEqual([1, 7]);
    expect(table.rows[0].cells[1].rate).toBe(0.5);
    expect(table.rows[0].cells[7].rate).toBe(0.25);
    expect(table.rows[0].cells[7].reason).toBe('legacy');
    expect(table.rows[0].cells[30]).toBeUndefined();
    expect(retentionCellKind(table.rows[0].cells[30])).toBe('missing');
  });

  it('两种形态混合时窗口取并集，legacy 只由回退行触发', () => {
    const table = buildRetentionTable([
      cohort({
        cohort: '2026-09-01',
        windowStates: [{ window: 15, state: 'computed', users: 10, retained: 1, rate: 0.1 }],
      }),
      cohort({ cohort: '2026-09-02', retention: [0.2, 0.1, 0.05] as never }),
    ]);

    expect(table.windows).toEqual([1, 7, 15, 30]);
    expect(table.legacy).toBe(true);
    expect(table.rows[0].cells[15].rate).toBe(0.1);
    expect(table.rows[1].cells[30].rate).toBe(0.05);
  });

  it('空 / null 输入 → 空表（不造列）', () => {
    for (const input of [undefined, null, []]) {
      const table = buildRetentionTable(input);
      expect(table).toEqual({ rows: [], windows: [], legacy: false });
    }
  });

  it('缺 cohort 名时用下标当 key（行不丢）', () => {
    const table = buildRetentionTable([cohort({ cohort: '' }), cohort({ cohort: '', users: 1 })]);
    expect(table.rows.map((r) => r.key)).toEqual(['0', '1']);
  });
});

describe('formatRetentionRate / retentionCellKind 边界', () => {
  it('null/undefined → "-"，0 → "0.00%"，高精度四舍五入', () => {
    expect(formatRetentionRate(null)).toBe('-');
    expect(formatRetentionRate(undefined)).toBe('-');
    expect(formatRetentionRate(0)).toBe('0.00%');
    expect(formatRetentionRate(0.333)).toBe('33.30%');
    expect(formatRetentionRate(1)).toBe('100.00%');
    expect(formatRetentionRate(0.00005)).toBe('0.01%');
  });

  it('null cell → missing', () => {
    expect(retentionCellKind(null)).toBe('missing');
    expect(retentionCellKind(undefined)).toBe('missing');
  });

  it('未知 state 不当作 computed', () => {
    expect(retentionCellKind({ state: 'pending', rate: 0.5, retained: 1, users: 1 })).toBe(
      'missing',
    );
  });
});
