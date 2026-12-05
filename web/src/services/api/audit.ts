import { request } from '@umijs/max';
import type { JSONValue } from '@/types/dashboard';

// Source: croupier/internal/api/audit/dto.go AuditItem
export type AuditItem = {
  id: string;
  action: string;
  userId: string;
  gameId?: string;
  env?: string;
  target?: string;
  result?: string;
  traceId?: string;
  metadata?: Record<string, JSONValue>;
  createdAt: string;
  hash?: string;
  prevHash?: string;
};

// Source: croupier/internal/api/audit/dto.go AuditListResponse
export type AuditListResponse = {
  items: AuditItem[];
  total: number;
  page: number;
  pageSize: number;
};

// View-model DTO used by current pages. Transport normalization must stay in services/api.
export type AuditEvent = {
  /**
   * The unique event ID assigned by the server (`audit_<ts>_<rand>`).
   *
   * First choice for the list rowKey: the audit-chain `hash` is not backfilled in some deployments (observed:
   * all 19 records returned by `/api/v1/audit` had an empty `hash`); using it as the rowKey makes
   * every row key on the page identical, and React reports "two children with the same key",
   * possibly rendering rows duplicated or skipped (docs/BUGS.md BUG-011).
   */
  id: string;
  time: string;
  kind: string;
  actor: string;
  target: string;
  meta: Record<string, JSONValue>;
  hash: string;
  prev: string;
};

function normalizeAuditEvent(item: AuditItem): AuditEvent {
  const metadata = item?.metadata ?? {};
  return {
    id: item?.id ?? '',
    time: item?.createdAt ?? '',
    kind: item?.action ?? '',
    actor: item?.userId ?? '',
    target: item?.target ?? '',
    hash: item?.hash ?? '',
    prev: item?.prevHash ?? '',
    meta: {
      ...metadata,
      traceId: (metadata.traceId as string) ?? item?.traceId,
      gameId: (metadata.gameId as string) ?? item?.gameId,
      env: (metadata.env as string) ?? item?.env,
      ip: metadata.ip as string,
      ua: (metadata.userAgent as string) ?? (metadata.ua as string),
      userAgent: (metadata.userAgent as string) ?? (metadata.ua as string),
      ipRegion: (metadata.ipRegion as string) || '',
    },
  };
}

export async function listAudit(params?: {
  gameId?: string;
  env?: string;
  actor?: string;
  kind?: string;
  kinds?: string;
  ip?: string;
  limit?: number;
  offset?: number;
  page?: number;
  size?: number;
  pageSize?: number;
  start?: string;
  end?: string;
}) {
  const response = await request<AuditListResponse>('/api/v1/audit', {
    params: {
      actor: params?.actor,
      kind: params?.kind,
      kinds: params?.kinds,
      env: params?.env,
      ip: params?.ip,
      start: params?.start,
      end: params?.end,
      page: params?.page,
      pageSize: params?.pageSize ?? params?.size ?? params?.limit,
      gameId: params?.gameId,
    },
  });

  const items = Array.isArray(response?.items) ? response.items : [];
  return {
    events: items.map(normalizeAuditEvent),
    total: response?.total ?? items.length,
    page: response?.page ?? params?.page ?? 1,
    pageSize: response?.pageSize ?? params?.pageSize ?? params?.size ?? params?.limit ?? 20,
  };
}

/**
 * The antd `rowKey` of the audit list.
 *
 * Prefer the server-unique `id`; fall back to the audit-chain `hash` when missing. On deployments where neither is backfilled,
 * use the `time+actor+kind+target` combination next, then the row index as the last resort, keeping keys unique within one page
 * duplicated keys make React report "two children with the same key" and can render rows duplicated or skipped
 * (docs/BUGS.md BUG-011).
 */
export function auditRowKey(event: AuditEvent, index?: number): string {
  if (event.id) return event.id;
  if (event.hash) return event.hash;
  const parts = [event.time, event.actor, event.kind, event.target].filter(Boolean);
  if (parts.length > 0) return parts.join('|');
  return `audit-row-${index ?? 0}`;
}
