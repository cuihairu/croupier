/**
 * The boundary and exception dataset fixture (the frontend
 * counterpart of the dev-seed dataset).
 *
 * dev-seed (examples/cmd/dev-seed) seeds the local/online test
 * databases; this module hands the same boundary shapes to web
 * unit tests for direct import, upgrading "one hardcoded fake
 * record" cases into dataset-driven ones. Consumption: pour the
 * whole group into the component under test's mock data source
 * and assert the rendering / filtering / sorting / pagination
 * behavior (a worked example lives in the Admin/Announcements
 * suite).
 */

/** Field boundary texts: overlong / empty / whitespace-only / padded / emoji / CJK / RTL / XSS. */
export const boundaryTexts = {
  /** 200 repetitions ~= 1000 characters, past common size:255 columns and UI truncation thresholds */
  long: '超长字段'.repeat(200),
  empty: '',
  whitespace: '   ',
  padded: '  前后空白  ',
  emoji: '玩家🎮烽火continu北斗🚀',
  cjk: '日本語Korean중국語简体',
  rtl: 'مرحلةالاختبار',
  /** The UI must render it escaped: the text appears as-is and no script element may appear */
  xss: `<script>alert('fixture-xss')</script>`,
} as const;

/** The pagination threshold group: 0/1/exactly one page (20)/+/-1, aligned with the common default pageSize=20. */
export function paginationSet(total: number): Array<{ id: number; title: string }> {
  return Array.from({ length: total }, (_, i) => ({
    id: i + 1,
    title: `分页样例-${String(i + 1).padStart(3, '0')}`,
  }));
}

export const paginationThresholds = [0, 1, 19, 20, 21] as const;

/** Time boundaries: cross-year, the future, a same-second group (sort stability). */
export const timeEdges = {
  lastYear: '2025-12-31T23:59:00+08:00',
  newYear: '2026-01-01T00:01:00+08:00',
  future: '2027-06-01T12:00:00+08:00',
  /** Three records sharing a CreatedAt: same-second sorting must not jitter randomly */
  sameSecond: ['同秒排序-A', '同秒排序-B', '同秒排序-C'],
} as const;

/** Dangling/orphan references: an id pointing at a missing record; the UI must not crash and should degrade gracefully. */
export const danglingRefs = {
  playerId: 'ghost-player-404',
  ticketId: 424242,
  announcementId: 88888,
} as const;
