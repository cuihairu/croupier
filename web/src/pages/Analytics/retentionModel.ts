import type { AnalyticsRetentionCohort } from '@/services/api/analytics';

// DATA-007: the retention table must be built from the per-window states the
// backend persists (DATA-005), not from the legacy positional array.
//
// The legacy array holds computed windows only and in ascending window order,
// so reading it positionally (index 0 -> D1, 1 -> D3, 2 -> D7 ...) shifts every
// column as soon as one window is unavailable, and a real computed zero is
// indistinguishable from "not mature yet". windowStates fixes both: each entry
// names its own window and state.

export type RetentionWindowCell = {
  // computed | immature | unavailable (whatever the backend reported)
  state: string;
  // Rate is only meaningful when the window is computed; a computed 0 is a
  // real zero and must render as 0.00%, not as a placeholder.
  rate: number | null;
  retained: number | null;
  users: number | null;
  reason?: string;
};

export type RetentionRow = {
  key: string;
  cohort: string;
  users: number;
  cells: Record<number, RetentionWindowCell>;
  timezone?: string;
  computedAt?: string;
};

export type RetentionTable = {
  rows: RetentionRow[];
  /** Windows present in the payload, ascending (default 1/7/30 for legacy rows). */
  windows: number[];
  /** True when at least one row had to fall back to the legacy computed array. */
  legacy: boolean;
};

const DEFAULT_WINDOWS = [1, 7, 30];

function legacyCells(
  cohort: AnalyticsRetentionCohort,
  windows: number[],
): Record<number, RetentionWindowCell> {
  const cells: Record<number, RetentionWindowCell> = {};
  const rates = Array.isArray(cohort.retention) ? cohort.retention : [];
  rates.forEach((rate, index) => {
    const window = windows[index];
    if (window == null) return;
    cells[window] = {
      state: 'computed',
      rate: typeof rate === 'number' ? rate : null,
      retained: null,
      users: typeof cohort.users === 'number' ? cohort.users : null,
      reason: 'legacy',
    };
  });
  return cells;
}

function stateCells(cohort: AnalyticsRetentionCohort): Record<number, RetentionWindowCell> {
  const cells: Record<number, RetentionWindowCell> = {};
  (cohort.windowStates || []).forEach((entry) => {
    if (!entry || typeof entry.window !== 'number') return;
    const rate = typeof entry.rate === 'number' ? entry.rate : null;
    cells[entry.window] = {
      state: entry.state || 'unavailable',
      // A rate on a non-computed window is not a number the UI may show.
      rate: entry.state === 'computed' ? rate : null,
      retained: typeof entry.retained === 'number' ? entry.retained : null,
      users: typeof entry.users === 'number' ? entry.users : null,
    };
  });
  return cells;
}

export function buildRetentionTable(cohorts?: AnalyticsRetentionCohort[] | null): RetentionTable {
  const rows: RetentionRow[] = [];
  const seen = new Set<number>();
  let legacy = false;

  (cohorts || []).forEach((cohort, index) => {
    if (!cohort) return;
    const hasStates = Array.isArray(cohort.windowStates) && cohort.windowStates.length > 0;
    const cells = hasStates ? stateCells(cohort) : legacyCells(cohort, DEFAULT_WINDOWS);
    if (!hasStates) legacy = true;
    Object.keys(cells).forEach((key) => seen.add(Number(key)));
    rows.push({
      key: cohort.cohort || String(index),
      cohort: cohort.cohort || '',
      users: typeof cohort.users === 'number' ? cohort.users : 0,
      cells,
      timezone: cohort.timezone,
      computedAt: cohort.computedAt,
    });
  });

  const windows = Array.from(seen).sort((a, b) => a - b);
  return { rows, windows, legacy };
}

export type RetentionCellKind = 'computed' | 'immature' | 'unavailable' | 'missing';

// retentionCellKind classifies a cell for rendering. Only a computed window
// carries a number (a computed 0 included); everything else renders an
// explicit label so a pending window never looks like a zero.
export function retentionCellKind(cell?: RetentionWindowCell | null): RetentionCellKind {
  if (!cell) return 'missing';
  if (cell.state === 'computed' && cell.rate != null) return 'computed';
  if (cell.state === 'immature') return 'immature';
  if (cell.state === 'unavailable') return 'unavailable';
  return 'missing';
}

// formatRetentionRate renders a computed rate; a computed zero is "0.00%".
export function formatRetentionRate(rate: number | null | undefined): string {
  if (rate == null) return '-';
  return `${(rate * 100).toFixed(2)}%`;
}
