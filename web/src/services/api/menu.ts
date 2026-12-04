import { request } from '@umijs/max';
import type { LocalizedText } from '@/types/dashboard';
import { normalizeLocalizedText } from '@/services/api/functions-enhanced';

/** Menu node (the tree DTO returned by GET /api/v1/menus; contract keys lowerCamelCase). */
export interface MenuItem {
  id: number;
  parentId: number | null;
  menuKey: string;
  labels: LocalizedText;
  icon?: string;
  sortOrder: number;
  permission?: string;
  isVisible: boolean;
  children: MenuItem[];
}

/** Create-menu payload. */
export interface MenuCreatePayload {
  menuKey: string;
  /** 0/omitted = top-level menu. */
  parentId?: number;
  labels: LocalizedText;
  icon?: string;
  sortOrder?: number;
  permission?: string;
  isVisible?: boolean;
}

/**
 * Update-menu payload (partial update: only the fields present are submitted).
 * parentId semantics: 0 = move to top level; omitted/undefined = keep unchanged.
 */
export interface MenuUpdatePayload {
  menuKey?: string;
  parentId?: number;
  labels?: LocalizedText;
  icon?: string;
  sortOrder?: number;
  permission?: string;
  isVisible?: boolean;
}

type RawMenuItem = Omit<MenuItem, 'labels' | 'children'> & {
  labels?: LocalizedText | Record<string, string> | string;
  children?: RawMenuItem[];
};

/** Service-boundary normalization: labels unified to BCP47 keys, children guaranteed to be an array. */
function normalizeMenuItem(raw: RawMenuItem): MenuItem {
  return {
    id: raw.id,
    parentId: raw.parentId ?? null,
    menuKey: raw.menuKey,
    labels: normalizeLocalizedText(raw.labels) ?? {},
    icon: raw.icon,
    sortOrder: raw.sortOrder ?? 0,
    permission: raw.permission,
    isVisible: raw.isVisible !== false,
    children: (raw.children ?? []).map(normalizeMenuItem),
  };
}

/** Fetches the full menu tree of the current scope. */
export async function listMenus(): Promise<MenuItem[]> {
  const res = await request<{ items?: RawMenuItem[] } | RawMenuItem[]>('/api/v1/menus');
  const items = Array.isArray(res) ? res : res?.items || [];
  return items.map(normalizeMenuItem);
}

/** Fetches the menu tree the current user can access (filtered server-side by visibility + permission inheritance). */
export async function listAccessibleMenus(): Promise<MenuItem[]> {
  const res = await request<{ items?: RawMenuItem[] } | RawMenuItem[]>('/api/v1/menus/accessible');
  const items = Array.isArray(res) ? res : res?.items || [];
  return items.map(normalizeMenuItem);
}

/** Creates a menu. */
export async function createMenu(payload: MenuCreatePayload): Promise<MenuItem> {
  const res = await request<RawMenuItem>('/api/v1/menus', { method: 'POST', data: payload });
  return normalizeMenuItem(res);
}

/** Updates a menu (partial fields). */
export async function updateMenu(id: number, payload: MenuUpdatePayload): Promise<MenuItem> {
  const res = await request<RawMenuItem>(`/api/v1/menus/${id}`, {
    method: 'PUT',
    data: payload,
  });
  return normalizeMenuItem(res);
}

/** Deletes a menu (the backend cascades the delete to all descendant menus and unmounts pages). */
export async function deleteMenu(id: number): Promise<void> {
  await request<void>(`/api/v1/menus/${id}`, { method: 'DELETE' });
}

/** Updates a single menu's sort order. */
export async function updateMenuSort(id: number, sortOrder: number): Promise<MenuItem> {
  const res = await request<RawMenuItem>(`/api/v1/menus/${id}/sort`, {
    method: 'PUT',
    data: { sortOrder },
  });
  return normalizeMenuItem(res);
}
