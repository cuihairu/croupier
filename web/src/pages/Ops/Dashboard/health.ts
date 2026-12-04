/**
 * OPS-011 ops dashboard -- health-classification pure logic.
 *
 * Pure functions with no React dependency, easy to unit-test (including the "20-node
 * simulation" acceptance: 1 offline + 2 overloaded colored correctly). The three-tier
 * thresholds are configurable (defaults 60/85; network-level configurability is logged
 * as a boundary: defaults are used for now, see docs/operations/ops-dashboard.md known
 * boundaries for the network-level config hookup).
 */
import type { OpsNode } from '@/services/api/ops';

/** Health tiers: normal / pressure / overload / offline / unknown (no data). */
export type HealthTier = 'normal' | 'pressure' | 'overload' | 'offline' | 'unknown';

/** Three-color thresholds (one set each for CPU/memory; crossing either upgrades the tier). */
export type HealthThresholds = {
  pressureCpu: number;
  pressureMem: number;
  overloadCpu: number;
  overloadMem: number;
};

export const DEFAULT_HEALTH_THRESHOLDS: HealthThresholds = {
  pressureCpu: 60,
  pressureMem: 60,
  overloadCpu: 85,
  overloadMem: 85,
};

/** Offline/stale nodes (gray, pinned to the bottom). */
export function isOfflineNode(node: OpsNode): boolean {
  const s = (node.status || '').toLowerCase();
  return s === 'offline' || s === 'stale';
}

/** No metric samples (cpu/mem missing) -> unknown, no misjudgment (same standard as the OPS-007 idle classification). */
export function hasMetrics(node: OpsNode): boolean {
  return node.cpu?.usagePercent != null && node.memory?.usagePercent != null;
}

/**
 * Classifies the raw health tier from CPU/memory usage (no debouncing). overload wins,
 * then pressure. A true probeFail classifies as overloaded directly (a failed probe is
 * an overload signal, see delivery and acceptance).
 */
export function tierFromMetrics(
  cpu?: number,
  mem?: number,
  probeFail = false,
  t: HealthThresholds = DEFAULT_HEALTH_THRESHOLDS,
): HealthTier {
  if (probeFail) return 'overload';
  if (cpu == null || mem == null) return 'unknown';
  if (cpu >= t.overloadCpu || mem >= t.overloadMem) return 'overload';
  if (cpu >= t.pressureCpu || mem >= t.pressureMem) return 'pressure';
  return 'normal';
}

/** The node's raw health tier (undebounced): offline first, then metrics. */
export function tierOfNode(
  node: OpsNode,
  probeFail = false,
  t: HealthThresholds = DEFAULT_HEALTH_THRESHOLDS,
): HealthTier {
  if (isOfflineNode(node)) return 'offline';
  return tierFromMetrics(node.cpu?.usagePercent, node.memory?.usagePercent, probeFail, t);
}

/**
 * Debouncing: an out-of-band tier (pressure/overload) needs `required` consecutive
 * periods to change color; normal/offline/unknown recover immediately and reset
 * the consecutive count.
 *
 * @param target this round's raw tier
 * @param displayed the currently displayed tier (the previous call's return value)
 * @param streak the number of consecutive out-of-band periods
 * @returns the new displayed tier and consecutive count
 */
export function debounceTier(
  target: HealthTier,
  displayed: HealthTier,
  streak: number,
  required = 3,
): { tier: HealthTier; streak: number } {
  if (target === 'normal' || target === 'offline' || target === 'unknown') {
    return { tier: target, streak: 0 };
  }
  if (target === displayed) {
    return { tier: displayed, streak: streak + 1 };
  }
  const next = streak + 1;
  if (next >= required) {
    return { tier: target, streak: 0 };
  }
  return { tier: displayed, streak: next };
}

/** Sorting: offline at the bottom; the rest by tier (overloaded -> pressure -> normal -> unknown), then by hostname. */
export function sortNodesForWall(nodes: OpsNode[], tierOf: (n: OpsNode) => HealthTier): OpsNode[] {
  const rank: Record<HealthTier, number> = {
    overload: 0,
    pressure: 1,
    normal: 2,
    unknown: 3,
    offline: 4,
  };
  return [...nodes].sort((a, b) => {
    const ra = rank[tierOf(a)] ?? 3;
    const rb = rank[tierOf(b)] ?? 3;
    if (ra !== rb) return ra - rb;
    const na = (a.hostname || a.id || '').toLowerCase();
    const nb = (b.hostname || b.id || '').toLowerCase();
    return na.localeCompare(nb);
  });
}

/** Aggregate band data. */
export type FleetSummary = {
  totalNodes: number;
  onlineCount: number;
  onlineRate: number; // 0-100 percent
  offlineCount: number;
  pressureCount: number;
  overloadCount: number;
  avgCpu: number | null;
  avgMem: number | null;
  activeAlerts: number;
  todayProvisionCount: number;
};

/** Computes the aggregate band (online rate / average load count only nodes with metrics that are online). */
export function buildFleetSummary(
  nodes: OpsNode[],
  tierOf: (n: OpsNode) => HealthTier,
  activeAlerts: number,
  todayProvisionCount: number,
): FleetSummary {
  let online = 0;
  let offline = 0;
  let pressure = 0;
  let overload = 0;
  let cpuSum = 0;
  let memSum = 0;
  let metrified = 0;
  for (const n of nodes) {
    const tier = tierOf(n);
    if (tier === 'offline') offline += 1;
    else online += 1;
    if (tier === 'pressure') pressure += 1;
    if (tier === 'overload') overload += 1;
    if (tier !== 'offline' && hasMetrics(n)) {
      cpuSum += n.cpu?.usagePercent ?? 0;
      memSum += n.memory?.usagePercent ?? 0;
      metrified += 1;
    }
  }
  const total = nodes.length;
  return {
    totalNodes: total,
    onlineCount: online,
    onlineRate: total > 0 ? Math.round((online / total) * 100) : 0,
    offlineCount: offline,
    pressureCount: pressure,
    overloadCount: overload,
    avgCpu: metrified > 0 ? Number((cpuSum / metrified).toFixed(1)) : null,
    avgMem: metrified > 0 ? Number((memSum / metrified).toFixed(1)) : null,
    activeAlerts,
    todayProvisionCount,
  };
}

/** Whether the data is stale (last successful refresh older than staleMs). */
export function isStale(lastUpdated: number | null, now: number, staleMs = 30_000): boolean {
  if (lastUpdated == null) return true;
  return now - lastUpdated > staleMs;
}

/** Today's (local timezone) creation count. */
export function countCreatedToday(createdAt?: string, now = new Date()): boolean {
  if (!createdAt) return false;
  const d = new Date(createdAt);
  if (Number.isNaN(d.getTime())) return false;
  return (
    d.getFullYear() === now.getFullYear() &&
    d.getMonth() === now.getMonth() &&
    d.getDate() === now.getDate()
  );
}
