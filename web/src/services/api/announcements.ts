import { request } from '@umijs/max';

/**
 * The system announcement (broadcast) management API.
 *
 * Source: croupier/internal/api/announcement/dto.go
 *   - AdminAnnouncementItem / AdminListResponse
 *   - CreateRequest / UpdateRequest
 *   Routes: GET/POST /api/v1/admin/announcements, PUT/DELETE /api/v1/admin/announcements/:id
 *
 * Why this moved from the "profile center" to here: announcements are broadcasts to **everyone or a given role**,
 * a management action; the profile center's "notifications" page used to carry a "send message" button at the top,
 * and regular users and admins saw the same page -- semantically muddled (docs/BUGS.md BUG-021). The backend already
 * had these admin-only endpoints, but the frontend referenced none of them -- the announcement feature previously had no
 * entry point at all.
 */

export type AdminAnnouncement = {
  id: number;
  title: string;
  contentMd: string;
  /** all | role */
  audience: string;
  /** The target role name when audience=role */
  role?: string;
  /** Whether to pop up a notice after the user logs in */
  popup: boolean;
  active: boolean;
  startAt?: string;
  endAt?: string;
  /** The list of bound game ids (#45); empty = unbound = visible to the whole server */
  gameIds?: string[];
  createdBy?: string;
  createdAt: string;
  updatedAt: string;
};

export type AnnouncementDraft = {
  title: string;
  contentMd: string;
  audience: 'all' | 'role';
  role?: string;
  popup: boolean;
  /** When omitted, the backend takes the default (true) */
  active?: boolean;
  startAt?: string;
  endAt?: string;
  /** The bound game id (#45); an empty array = visible to the whole server */
  gameIds?: string[];
};

export async function listAnnouncements(params?: { gameId?: string }): Promise<{
  items: AdminAnnouncement[];
  total: number;
}> {
  const resp = await request<{ items?: AdminAnnouncement[]; total?: number }>(
    '/api/v1/admin/announcements',
    { method: 'GET', params },
  );
  return {
    items: Array.isArray(resp?.items) ? resp.items : [],
    total: typeof resp?.total === 'number' ? resp.total : 0,
  };
}

export async function createAnnouncement(draft: AnnouncementDraft): Promise<AdminAnnouncement> {
  return request<AdminAnnouncement>('/api/v1/admin/announcements', {
    method: 'POST',
    data: draft,
  });
}

export async function updateAnnouncement(
  id: number,
  patch: Partial<AnnouncementDraft>,
): Promise<AdminAnnouncement> {
  return request<AdminAnnouncement>(`/api/v1/admin/announcements/${id}`, {
    method: 'PUT',
    data: patch,
  });
}

export async function deleteAnnouncement(id: number): Promise<void> {
  await request<void>(`/api/v1/admin/announcements/${id}`, { method: 'DELETE' });
}
