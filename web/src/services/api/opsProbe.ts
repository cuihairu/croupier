import { request } from '@umijs/max';

// Source: croupier/internal/api/ops/probe_summary.go ProbeSummaryResponse/Row
// Probe online summary status matrix (agent-health-recovery-review §13.2):
// one row = target × execution position; rows only present facts (window
// open/close + aggregate counts + most recent failure reason), with no
// single composite score — probing reports facts, not a gradient score.
//
// Two perspectives coexist: the agent perspective comes from the probe_stats
// snapshot in the most recent MetricsReport, while the server perspective
// (agentId='server') comes from the current state of the server's local
// probe surface.

// Source: croupier/internal/api/ops/probe_summary.go ProbeSummaryRow
export type ProbeSummaryRow = {
  agentId: string;
  target: string;
  /** Perspective declaration (readiness / liveness); defaults are derived by
      the kernel per target type. */
  semantics?: string;
  /** Target ownership scope; empty = platform-level row. */
  gameId?: string;
  env?: string;
  /** Liveness result (kernel two-state). */
  available: boolean;
  /** Whether the failure window is open; open means unavailable. */
  windowOpen: boolean;
  /** How many milliseconds an open window has lasted. */
  windowDurationMs?: number;
  checked: number;
  failed: number;
  /** 0-1 ratio; checked=0 is treated as missing (the server does not
      fabricate a 1 for that row). */
  successRate: number;
  lastReason?: string;
  /** Data-freshness anchor (RFC3339); server perspective = snapshot time. */
  lastReportAt?: string;
  /** checker type (http|tcp|db|protocol); defaults when older agents do not
      report it. */
  probeType?: string;
  /** Game protocol adapter name (non-empty only for type=protocol through the
      adapter). */
  protocol?: string;
  /** Stage marker of the most recent failure (protocol Detailing exit; empty
      for checkers without a phase). */
  phase?: string;
  /** Target declared protocol expectations but only landed at the http/tcp/db
      layer (reachable-unverified trigger bit). */
  protocolExpected?: boolean;
  /** Target ownership category (game|third_party); empty = unclassified
      (older agents, diagnostic presentation only). */
  targetCategory?: string;
};

// Source: croupier/internal/api/ops/probe_summary.go ProbeSummaryResponse
export type ProbeSummaryResult = {
  /** Whether online-trend data is integrated; false = grey "no online data"
      state. */
  onlineDataIntegrated: boolean;
  rows: ProbeSummaryRow[];
};

// scope (X-Game-ID/X-Env) is injected by the global request interceptor, same
// basis as the alert lists: with scope, rows for that scope + platform-level
// rows are returned; without scope, everything is returned.
// targetCategory filtering (target-category design §4.4): empty = all;
// game|third_party are aggregated server-side by scope+category; unclassified
// rows count toward no category filter.
export async function getOpsProbeSummary(targetCategory?: string) {
  const params: Record<string, string> = {};
  if (targetCategory) {
    params.targetCategory = targetCategory;
  }
  return request<ProbeSummaryResult>('/api/v1/ops/probe/summary', {
    params,
    skipErrorHandler: true,
  });
}
