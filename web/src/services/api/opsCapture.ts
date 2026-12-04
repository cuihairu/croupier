import { request } from '@umijs/max';

// Source: croupier/internal/api/ops/capture_gates.go CaptureGatesGetResponse
// capture gate-rule publish state (config_versions key capture.gates, namespace=ops).
// version=0 means this game/env scope has never published -- capture-agent keeps file rules.
export type CaptureGatesState = {
  key: string;
  version: number;
  content: string;
  namespace?: string;
  updatedAt?: string;
  createdBy?: string;
};

// Source: croupier/internal/api/ops/capture_gates.go CaptureGatesPutRequest/Response
// Publishing is the whole content (not an incremental patch); the version number is incremented server-side.
// baseVersion is the optimistic-lock baseline (the latest version seen when the editor loaded): if someone else
// publishes first during the publish, it 409s; omitted disables the check.
export type CaptureGatesPublishInput = {
  content: string;
  message?: string;
  baseVersion?: number;
};

// Source: croupier/internal/api/ops/capture_gates.go CaptureGatesVersionItem
// Version-history entries (new -> old); no content -- content is only echoed by the latest GET, rollback re-publishes
// the historical content as a new version server-side.
export type CaptureGatesVersionItem = {
  version: number;
  message?: string;
  createdBy?: string;
  updatedAt: string;
};

// Source: croupier/internal/api/ops/capture_gates.go CaptureGatesRollbackRequest/Response
export type CaptureGatesRollbackInput = {
  version: number;
  message?: string;
};

// Source: croupier/internal/api/ops/capture_gates.go CaptureGatesValidateResponse
// Per-gate rule-count preview when dry-run validation passes (failure goes 422; the error text matches the agent apply wording).
export type CaptureGatesValidateResult = {
  valid: boolean;
  reconcile: number;
  cepOffHours: number;
  cepBurst: number;
  cepProbing: number;
  lineage: number;
  eventOps: number;
};

const BASE = '/api/v1/ops/capture/gates';

export async function getCaptureGates() {
  return request<CaptureGatesState>(BASE);
}

export async function listCaptureGatesVersions() {
  return request<CaptureGatesVersionItem[]>(`${BASE}/versions`);
}

// dry-run publish pre-check: lint + config.ValidateGates (the same validation implementation the agent enforces).
// No DB write, no scope dependency.
export async function validateCaptureGates(content: string) {
  return request<CaptureGatesValidateResult>(`${BASE}/validate`, {
    method: 'POST',
    data: { content },
  });
}

// Rollback = re-publish a new version from the historical version's content (the version log is immutable).
export async function rollbackCaptureGates(input: CaptureGatesRollbackInput) {
  return request<{ version: number }>(`${BASE}/rollback`, {
    method: 'POST',
    data: input,
  });
}

export async function publishCaptureGates(input: CaptureGatesPublishInput) {
  return request<{ version: number }>(BASE, {
    method: 'PUT',
    data: input,
  });
}
