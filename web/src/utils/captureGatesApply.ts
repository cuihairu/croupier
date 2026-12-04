type GateReportNode = {
  id?: string;
  agentId?: string;
  labels?: Record<string, string>;
};

// Effective-state reconciliation summary (the appliedRevision report chain): in the capture agent's registration labels,
// the self-reported effective version (captureGatesRevision) is compared with the desired version.
// Source: agents/capture/runner buildPayload writes labels captureGatesRevision
// / role=capture. Lag is normal (30s polling + re-registration); never read it as strongly consistent.
export type CaptureGatesApplySummary<T extends GateReportNode = GateReportNode> = {
  /** The panel's desired version (the latest config_versions revision) */
  desired: number;
  /** Number of online capture agents within the scope */
  total: number;
  /** Self-reported the desired version */
  applied: T[];
  /** Not self-reported, or reported an older version (including never reported) */
  stale: T[];
};

export function summarizeGatesApply<T extends GateReportNode>(
  nodes: T[],
  desired: number,
): CaptureGatesApplySummary<T> | null {
  if (desired <= 0) return null;
  const captureNodes = nodes.filter((n) => n.labels?.role === 'capture');
  const applied = captureNodes.filter((n) => n.labels?.captureGatesRevision === String(desired));
  const stale = captureNodes.filter((n) => n.labels?.captureGatesRevision !== String(desired));
  return { desired, total: captureNodes.length, applied, stale };
}
