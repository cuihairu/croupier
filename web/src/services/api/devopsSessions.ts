import { request } from '@umijs/max';
import { createEventSource, type SSEStream } from '../core/http';

// Source: croupier/internal/api/ops/devops_sessions.go (the AGENT-002 contract: the panel goes through the
// server proxy to open/input/resize/close SSH sessions, with output streamed back to the panel via SSE; when the relay is not wired the
// server honestly reports 503 devops_relay_not_configured). The scope headers (X-Game-ID/X-Env)
// are injected by the global request interceptor, the same standard as the other ops endpoints.
const SESSIONS_PATH = '/api/v1/ops/devops/sessions';

/** List entry (DevopsSessionItem). */
export type DevopsSessionItem = {
  sessionId: string;
  agentId: string;
  operator: string;
  protocol: string;
  host: string;
  port: number;
  channel?: string;
  createdAt: string;
};

export type DevopsSessionListResponse = { sessions?: DevopsSessionItem[] };

/** Open-session input (DevopsSessionOpenRequest): this batch ships only the ssh protocol. */
export type DevopsSessionOpenRequest = {
  agentId: string;
  protocol: string;
  host: string;
  port: number;
  cols?: number;
  rows?: number;
};

/** Open-session result (DevopsSessionOpenResponse). */
export type DevopsSessionOpenResponse = {
  sessionId: string;
  agentId: string;
  protocol: string;
  host: string;
  port: number;
  channel?: string;
};

/** The minimal session surface the drawer header/terminal needs (both the list entry and the open response satisfy it). */
export type DevopsSessionActive = Pick<
  DevopsSessionItem,
  'sessionId' | 'agentId' | 'protocol' | 'host' | 'port'
>;

/** SSE frame payload (devopsSSEPayload): data is the base64-encoded pty byte stream. */
export type DevopsSessionSSEPayload = {
  sessionId?: string;
  kind?: string;
  data?: string;
  outcome?: string;
};

export async function openDevopsSession(requestBody: DevopsSessionOpenRequest) {
  return request<DevopsSessionOpenResponse>(SESSIONS_PATH, {
    method: 'POST',
    data: requestBody,
  });
}

export async function listDevopsSessions() {
  const response = await request<DevopsSessionListResponse>(SESSIONS_PATH);
  return response?.sessions || [];
}

/** Keyboard data downstream. A 429 session_busy is transient flow control and skips the global toast: skipErrorHandler. */
export async function sendDevopsSessionInput(sessionId: string, data: string) {
  return request<void>(`${SESSIONS_PATH}/${encodeURIComponent(sessionId)}/input`, {
    method: 'POST',
    data: { data },
    skipErrorHandler: true,
  });
}

/** Window resize downstream. Transient failures are only logged, no modal. */
export async function resizeDevopsSession(sessionId: string, cols: number, rows: number) {
  return request<void>(`${SESSIONS_PATH}/${encodeURIComponent(sessionId)}/resize`, {
    method: 'POST',
    data: { cols, rows },
    skipErrorHandler: true,
  });
}

/** Explicit close (recorded server-side as devops.session_close, reason defaults to "panel close"). */
export async function closeDevopsSession(sessionId: string, reason = 'panel close') {
  return request<void>(`${SESSIONS_PATH}/${encodeURIComponent(sessionId)}`, {
    method: 'DELETE',
    data: { reason },
  });
}

/** Session output stream: SSE; on connect it first backfills the server's replay ring (the last screen), then attaches live frames. */
export function openDevopsSessionStream(sessionId: string): SSEStream {
  return createEventSource(`${SESSIONS_PATH}/${encodeURIComponent(sessionId)}/stream`);
}
