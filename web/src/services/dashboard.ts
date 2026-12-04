/**
 * Dashboard API service.
 *
 * Provides API calls for Resource Catalog, Versioning, Contract, Proposal,
 * and more.
 */

import { request } from '@umijs/max';
import type {
  ResourceCatalogItem,
  ResourceCategoryOption,
  PageProposal,
  ProposalInbox,
  ChangeChain,
  MergeRequest,
  MergeResponse,
  JSONValue,
  ResourceSemanticConflicts,
  ResourceSemanticVersions,
  ResolveSemanticConflictRequest,
  UpdateResourceSemanticsRequest,
} from '@/types/dashboard';

const BASE_URL = '/api/v1';

/** List the resource catalog */
export async function listResourceCatalog(params?: {
  category?: string;
  query?: string;
}): Promise<{ items: ResourceCatalogItem[]; total: number }> {
  return request(`${BASE_URL}/resource-catalog`, {
    method: 'GET',
    params,
  });
}

/** List resource category aggregates (distinct categories + resource counts,
 *  server-side short-TTL in-memory cache).
 *  Dropdown options must come from here rather than the filtered list —
 *  otherwise selecting one category collapses the options to a single item
 *  (#14). */
export async function listResourceCategories(): Promise<{
  items: ResourceCategoryOption[];
}> {
  return request(`${BASE_URL}/resource-catalog/categories`, {
    method: 'GET',
  });
}

/** Get resource details */
export async function getResourceDetail(resourceKey: string): Promise<ResourceCatalogItem> {
  return request(`${BASE_URL}/resource-catalog/${resourceKey}`, {
    method: 'GET',
  });
}

/** Update resource semantics */
export async function updateResourceSemantics(
  resourceKey: string,
  data: UpdateResourceSemanticsRequest,
): Promise<{ version: number; source: string; message: string }> {
  return request(`${BASE_URL}/resource-catalog/${resourceKey}/semantics`, {
    method: 'PUT',
    data,
  });
}

/** Get resource semantic conflicts and their sources */
export async function getResourceSemanticConflicts(
  resourceKey: string,
): Promise<ResourceSemanticConflicts> {
  return request(`${BASE_URL}/resource-catalog/${resourceKey}/conflicts`, {
    method: 'GET',
  });
}

/** Get resource semantic version history (server-side paging, default 5 most
    recent) */
export async function getResourceSemanticVersions(
  resourceKey: string,
  params?: { limit?: number; offset?: number },
): Promise<ResourceSemanticVersions> {
  return request(`${BASE_URL}/resource-catalog/${resourceKey}/semantics/versions`, {
    method: 'GET',
    params,
  });
}

/** Resolve a resource semantic conflict */
export async function resolveResourceSemanticConflict(
  resourceKey: string,
  field: string,
  data: ResolveSemanticConflictRequest,
): Promise<{ message: string }> {
  return request(`${BASE_URL}/resource-catalog/${resourceKey}/conflicts/${field}/resolve`, {
    method: 'POST',
    data,
  });
}

/** Get the page change chain */
export async function getChangeChain(pageKey: string): Promise<ChangeChain> {
  return request(`${BASE_URL}/versioning/pages/${pageKey}/chain`, {
    method: 'GET',
  });
}

/** Page version diff */
export async function getVersionDiff(
  pageKey: string,
  params: { fromVersion: number; toVersion: number },
): Promise<{ changes: JSONValue[]; summary: string }> {
  return request(`${BASE_URL}/versioning/pages/${pageKey}/diff`, {
    method: 'GET',
    params,
  });
}

/** Merge page changes */
export async function mergeChanges(pageKey: string, data: MergeRequest): Promise<MergeResponse> {
  return request(`${BASE_URL}/versioning/pages/${pageKey}/merge`, {
    method: 'POST',
    data,
  });
}

/** Roll back a draft */
export async function rollbackDraft(
  pageKey: string,
  data: { version: number; reason?: string },
): Promise<{ message: string }> {
  return request(`${BASE_URL}/versioning/pages/${pageKey}/rollback-draft`, {
    method: 'POST',
    data,
  });
}

/** Roll back a publication */
export async function rollbackPublish(
  pageKey: string,
  data: { version: number; reason?: string },
): Promise<{ message: string }> {
  return request(`${BASE_URL}/versioning/pages/${pageKey}/rollback-publish`, {
    method: 'POST',
    data,
  });
}

/** Regenerate the proposal */
export async function regenerateProposal(
  pageKey: string,
  data?: { force?: boolean },
): Promise<{ message: string }> {
  return request(`${BASE_URL}/versioning/pages/${pageKey}/regenerate`, {
    method: 'POST',
    data,
  });
}

/** Republish */
export async function republish(
  pageKey: string,
  data?: { reason?: string },
): Promise<{ version: number; message: string }> {
  return request(`${BASE_URL}/versioning/pages/${pageKey}/republish`, {
    method: 'POST',
    data,
  });
}

/** List contracts */
export async function listContracts(): Promise<JSONValue[]> {
  return request(`${BASE_URL}/contracts`, {
    method: 'GET',
  });
}

/** Get a contract */
export async function getContract(functionId: string): Promise<JSONValue> {
  return request(`${BASE_URL}/contracts/${functionId}`, {
    method: 'GET',
  });
}

/** List proposals */
export async function listProposals(params?: {
  status?: string;
  resourceKey?: string;
}): Promise<PageProposal[]> {
  return request(`${BASE_URL}/proposals`, {
    method: 'GET',
    params,
  });
}

/** Get the Page Studio three-queue inbox */
export async function listProposalInbox(params?: { resourceKey?: string }): Promise<ProposalInbox> {
  return request(`${BASE_URL}/proposals/inbox`, {
    method: 'GET',
    params,
  });
}

/** Get a proposal */
export async function getProposal(proposalKey: string): Promise<PageProposal> {
  return request(`${BASE_URL}/proposals/${proposalKey}`, {
    method: 'GET',
  });
}

/** Accept a proposal (in an auto env, the draft created is followed
 *  automatically by publication: published/publishError pass the follow-up
 *  publication result through, and the frontend branches on those fields
 *  for the message) */
export async function acceptProposal(
  proposalKey: string,
): Promise<{ message: string; published?: boolean; publishError?: string }> {
  return request(`${BASE_URL}/proposals/${proposalKey}/accept`, {
    method: 'POST',
  });
}

/** Accept and publish a proposal directly */
export async function acceptAndPublishProposal(
  proposalKey: string,
): Promise<{ pageKey: string; draftRevision: number; publishedVersion: number }> {
  return request(`${BASE_URL}/proposals/${proposalKey}/accept-and-publish`, {
    method: 'POST',
  });
}

/** Reject a proposal */
export async function rejectProposal(proposalKey: string): Promise<{ message: string }> {
  return request(`${BASE_URL}/proposals/${proposalKey}/reject`, {
    method: 'POST',
  });
}
