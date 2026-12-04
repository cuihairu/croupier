/**
 * Versioning API service
 *
 * Provides page version management and conflict resolution
 */

import { request } from '@umijs/max';
import type { JSONValue } from '@/types/dashboard';

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

/** Change type */
export type ChangeType =
  'function_update' | 'semantic_update' | 'proposal_update' | 'draft_update' | 'publish';

/** Change item */
export interface ChangeItem {
  type: ChangeType;
  timestamp: string;
  version?: number;
  summary: string;
  details?: JSONValue;
  actor?: string;
}

/** Current state */
export interface CurrentState {
  functionVersion?: string;
  semanticVersion?: number;
  proposalVersion?: number;
  draftRevision?: number;
  publishedVersion?: number;
}

/** Change chain */
export interface ChangeChain {
  pageKey: string;
  resourceKey: string;
  items: ChangeItem[];
  current: CurrentState;
}

/** Change detail */
export interface DiffChange {
  path: string;
  oldValue: JSONValue;
  newValue: JSONValue;
  changeType: 'added' | 'removed' | 'modified';
  isSemantic: boolean;
}

/** Diff response */
export interface DiffResponse {
  changes: DiffChange[];
  summary: string;
  autoMergeItems?: MergeItemInfo[];
  conflictItems?: MergeConflictInfo[];
}

/** Merge strategy */
export type MergeStrategy = 'auto' | 'accept' | 'reject' | 'manual';

/** Conflict resolution */
export interface ConflictResolution {
  path: string;
  acceptNew: boolean;
  value?: JSONValue;
}

/** Merge request */
export interface MergeRequest {
  /** Non-dry-run write operations must carry the current draft revision. */
  expectedDraftRevision?: number;
  strategy: MergeStrategy;
  dryRun?: boolean;
  conflicts?: ConflictResolution[];
  reason?: string;
}

/** Merge response */
export interface MergeResponse {
  merged: number;
  conflicts: number;
  message: string;
  draftRevision?: number;
  autoMergeItems?: MergeItemInfo[];
  conflictItems?: MergeConflictInfo[];
}

export interface MergeItemInfo {
  field: string;
  baseValue?: JSONValue;
  draftValue?: JSONValue;
  latestValue?: JSONValue;
  mergedValue?: JSONValue;
  reason: string;
}

export interface MergeConflictInfo {
  field: string;
  baseValue?: JSONValue;
  draftValue?: JSONValue;
  latestValue?: JSONValue;
  reason: string;
}

/** Rollback request */
export interface RollbackRequest {
  /** Rollbacks must carry the current draft revision, so concurrent edits
      are not overwritten. */
  expectedDraftRevision: number;
  version?: number;
  reason?: string;
}

/** Rollback response */
export interface RollbackResponse {
  pageKey: string;
  draftRevision: number;
  version?: number;
  message: string;
}

// ---------------------------------------------------------------------------
// API Functions
// ---------------------------------------------------------------------------

/**
 * Get the change chain
 */
export async function getChangeChain(pageKey: string): Promise<ChangeChain> {
  return request<ChangeChain>(`/api/v1/versioning/pages/${pageKey}/chain`, {
    method: 'GET',
  });
}

/**
 * Get the diff
 */
export async function getDiff(
  pageKey: string,
  params?: { baseVersion?: number; targetVersion?: number },
): Promise<DiffResponse> {
  return request<DiffResponse>(`/api/v1/versioning/pages/${pageKey}/diff`, {
    method: 'GET',
    params,
  });
}

/**
 * Merge changes
 */
export async function mergeChanges(pageKey: string, data: MergeRequest): Promise<MergeResponse> {
  return request<MergeResponse>(`/api/v1/versioning/pages/${pageKey}/merge`, {
    method: 'POST',
    data,
  });
}

/**
 * Roll back a draft
 */
export async function rollbackDraft(
  pageKey: string,
  data?: RollbackRequest,
): Promise<RollbackResponse> {
  return request<RollbackResponse>(`/api/v1/versioning/pages/${pageKey}/rollback-draft`, {
    method: 'POST',
    data,
  });
}

/**
 * Roll back a publication
 */
export async function rollbackPublish(
  pageKey: string,
  data?: RollbackRequest,
): Promise<RollbackResponse> {
  return request<RollbackResponse>(`/api/v1/versioning/pages/${pageKey}/rollback-publish`, {
    method: 'POST',
    data,
  });
}

/**
 * Regenerate the proposal
 */
export async function deleteVersioningPage(pageKey: string): Promise<void> {
  await request(`/api/v1/versioning/pages/${encodeURIComponent(pageKey)}`, {
    method: 'DELETE',
  });
}

export async function regenerateProposal(pageKey: string): Promise<{ message: string }> {
  return request<{ message: string }>(`/api/v1/versioning/pages/${pageKey}/regenerate`, {
    method: 'POST',
  });
}

/**
 * Republish
 */
export async function republish(pageKey: string): Promise<{ message: string }> {
  return request<{ message: string }>(`/api/v1/versioning/pages/${pageKey}/republish`, {
    method: 'POST',
  });
}
