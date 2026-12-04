import { request } from '@umijs/max';
import { getScope, scopeReadyPromise } from '@/stores/scope';

// External CI/CD integration (OPEN-ISSUES #58, pluggable providers).
// Source: internal/api/cicd/service.go

export type CicdKind = 'jenkins' | 'gitlab-ci' | 'github-actions' | 'generic';

export type CicdIntegration = {
  id: number;
  gameId: string;
  env: string;
  kind: CicdKind;
  name: string;
  endpoint: string;
  /** Whether credentials are configured (never echoed in plaintext) */
  tokenSet: boolean;
  /** Masked echo: **** + last 4 */
  tokenMasked: string;
  /** Provider-specific key/value pairs (jenkins: job/crumbDisabled; gitlab-ci: project/ref;
   *  github-actions: repo/workflow/ref; generic: pipeline/triggerUrl/statusUrl/headerName/headerValue) */
  extra: Record<string, string>;
  enabled: boolean;
  createdBy: string;
  updatedAt: string;
};

export type CicdIntegrationListResp = {
  items: CicdIntegration[];
  /** The registry types available (returned by the backend; the dynamic form renders from this) */
  kinds: string[];
};

export type CicdIntegrationInput = {
  gameId?: string;
  env?: string;
  kind: CicdKind;
  name: string;
  endpoint: string;
  /** Empty string = keep the original credentials (on update) */
  token?: string;
  extra?: Record<string, string>;
  enabled?: boolean;
};

export type CicdBuild = {
  id: number;
  gameId: string;
  env: string;
  integrationId: number;
  kind: CicdKind;
  pipeline: string;
  externalId: string;
  /** queued|running|success|failed|cancelled|unknown */
  status: string;
  triggeredBy: 'api' | 'webhook';
  version: string;
  webUrl: string;
  artifactUrl: string;
  artifactChecksum: string;
  startedAt?: string;
  finishedAt?: string;
  createdAt: string;
};

export type CicdBuildListResp = {
  items: CicdBuild[];
  total: number;
};

const withScope = (params?: Record<string, unknown>): Record<string, unknown> => {
  const scope = getScope();
  return { gameId: scope.gameId ?? '', env: scope.env ?? '', ...params };
};

/** The integrations list + the closed set of registry types (waits for the top-bar scope check to finish; avoids querying with a stale scope) */
export async function fetchCicdIntegrations(): Promise<CicdIntegrationListResp> {
  await scopeReadyPromise;
  return request<CicdIntegrationListResp>('/api/v1/cicd/integrations', {
    params: withScope(),
    skipErrorHandler: true,
  });
}

export async function createCicdIntegration(
  input: CicdIntegrationInput,
): Promise<{ integration: CicdIntegration }> {
  await scopeReadyPromise;
  return request('/api/v1/cicd/integrations', {
    method: 'POST',
    data: { ...input, gameId: getScope().gameId ?? '', env: getScope().env ?? '' },
    skipErrorHandler: true,
  });
}

export async function updateCicdIntegration(
  id: number,
  input: Partial<CicdIntegrationInput>,
): Promise<{ integration: CicdIntegration }> {
  return request(`/api/v1/cicd/integrations/${id}`, {
    method: 'PUT',
    data: input,
    skipErrorHandler: true,
  });
}

export async function deleteCicdIntegration(id: number): Promise<void> {
  await request(`/api/v1/cicd/integrations/${id}`, { method: 'DELETE' });
}

export async function testCicdConnection(id: number): Promise<{ ok: boolean; message: string }> {
  return request(`/api/v1/cicd/integrations/${id}/test`, {
    method: 'POST',
    skipErrorHandler: true,
  });
}

export async function triggerCicdBuild(
  id: number,
  input: { pipeline?: string; params?: Record<string, string>; version?: string },
): Promise<{ integration: CicdIntegration; build: CicdBuild }> {
  await scopeReadyPromise;
  return request(`/api/v1/cicd/integrations/${id}/trigger`, {
    method: 'POST',
    data: input,
    skipErrorHandler: true,
  });
}

export async function fetchCicdBuilds(
  params?: Record<string, unknown>,
): Promise<CicdBuildListResp> {
  await scopeReadyPromise;
  return request<CicdBuildListResp>('/api/v1/cicd/builds', {
    params: withScope(params),
    skipErrorHandler: true,
  });
}

export async function refreshCicdBuild(id: number): Promise<{ build: CicdBuild }> {
  return request(`/api/v1/cicd/builds/${id}/refresh`, {
    method: 'POST',
    skipErrorHandler: true,
  });
}
