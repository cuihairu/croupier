import { request } from '@umijs/max';
import type { NodeCronJob } from './ops';

// ============================================================================
// type definitions
// ============================================================================

export interface Node {
  id: string;
  name: string;
  type: string; // server, agent, edge
  status: string;
  ip: string;
  port: number;
  resources?: unknown;
  updatedAt: string;
}

export interface NodesListParams {
  type?: string;
  status?: string;
}

export interface NodesListResponse {
  items: Node[];
}

export interface NodeCommand {
  name: string;
  description: string;
}

export interface NodeCommandsResponse {
  items: NodeCommand[];
}

// ============================================================================
// API functions
// ============================================================================

/**
 * Fetches the node list
 */
export async function listNodes(params?: NodesListParams) {
  return request<NodesListResponse>('/api/v1/nodes', {
    method: 'GET',
    params,
  });
}

/**
 * Drains a node
 */
export async function drainNode(id: string, timeout?: number) {
  return request<void>(`/api/v1/nodes/${id}/drain`, {
    method: 'POST',
    data: { timeout },
  });
}

/**
 * Cancels a node drain
 */
export async function undrainNode(id: string) {
  return request<void>(`/api/v1/nodes/${id}/undrain`, {
    method: 'POST',
  });
}

/**
 * Restarts a node
 */
export async function restartNode(id: string) {
  return request<void>(`/api/v1/nodes/${id}/restart`, {
    method: 'POST',
  });
}

/**
 * Fetches the node command list
 */
export async function getNodeCommands() {
  return request<NodeCommandsResponse>('/api/v1/nodes/commands', {
    method: 'GET',
  });
}

// ============================================================================
// Host-machine scheduled-job aggregation (#24: /ops/schedules grouped-by-source display)
// ============================================================================

/** A single host-machine scheduled job reuses ops.ts's NodeCronJob (agent collection: crontab / scheduled tasks) */

/** A single node's host-task collection report; unreachable nodes get ok=false plus a reason */
export interface NodeCronJobsReport {
  nodeId: string;
  nodeName: string;
  status: string;
  ok: boolean;
  error?: string;
  jobs: NodeCronJob[];
}

export interface NodeCronJobsAllResponse {
  items: NodeCronJobsReport[];
  total: number;
}

/**
 * Aggregates host-machine scheduled jobs across all nodes (GET /api/v1/nodes/cron-jobs).
 * The server collects in parallel over agent sessions and caches for 30s; offline nodes do not break the whole.
 */
export async function listNodesCronJobsAll(): Promise<NodeCronJobsAllResponse> {
  return request<NodeCronJobsAllResponse>('/api/v1/nodes/cron-jobs', {
    method: 'GET',
  });
}
