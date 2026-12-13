// DATA-007: shared vocabulary for "why is this number missing?".
//
// The unified core-metric contract (DATA-006) reports a state instead of a
// fabricated zero: ok / no_data / unavailable / disabled. Analytics pages use
// these helpers so every page labels a gap the same way, and so a real zero
// (state ok, value 0) is never confused with a gap.

export type MetricStateKind = 'ok' | 'no_data' | 'unavailable' | 'disabled' | 'unknown';

export function metricStateKind(state?: string | null): MetricStateKind {
  switch ((state || '').toLowerCase()) {
    case 'ok':
      return 'ok';
    case 'no_data':
      return 'no_data';
    case 'unavailable':
      return 'unavailable';
    case 'disabled':
      return 'disabled';
    default:
      return 'unknown';
  }
}

// hasAuthoritativeNumber reports whether a state may render a number. Only
// 'ok' may: every other state means "no reading", which is the opposite of 0.
export function hasAuthoritativeNumber(state?: string | null): boolean {
  return metricStateKind(state) === 'ok';
}

// metricStateTone maps a state onto an antd tag/alert tone.
export function metricStateTone(
  kind: MetricStateKind,
): 'success' | 'warning' | 'error' | 'default' {
  switch (kind) {
    case 'ok':
      return 'success';
    case 'no_data':
      return 'warning';
    case 'unavailable':
      return 'error';
    case 'disabled':
      return 'default';
    default:
      return 'default';
  }
}

// metricStateMessageId / metricStateDefaultMessage keep the label of each
// state in one place: the warehouse cards, the context bar and any future
// consumer must not drift into different wording for the same state.
export function metricStateMessageId(kind: MetricStateKind): string {
  return `pages.analytics.metricState.${kind}`;
}

export function metricStateDefaultMessage(kind: MetricStateKind): string {
  switch (kind) {
    case 'ok':
      return '已就绪';
    case 'no_data':
      return '窗口内无数据';
    case 'unavailable':
      return '查询失败';
    case 'disabled':
      return '未启用';
    default:
      return '未知';
  }
}

// freshnessLabel renders the "as of" stamp; empty when the backend did not
// disclose one (never invent a timestamp).
export function freshnessLabel(freshness?: string | null): string {
  return (freshness || '').trim();
}
