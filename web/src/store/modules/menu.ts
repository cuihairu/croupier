import { useSyncExternalStore } from 'react';
import { listAccessibleMenus, type MenuItem } from '@/services/api/menu';

/**
 * The global state of the logged-in menu tree (T-M7): after login/scope switch it fetches
 * GET /api/v1/menus/accessible and caches it for the sidebar (app.tsx menu.request) and other
 * consumers to share. A singleton store + subscribe + useSyncExternalStore,
 * introducing no new state library (complementary to the repo's initialState/useModel habits).
 */

let cached: MenuItem[] | null = null;
let inflight: Promise<MenuItem[]> | null = null;
const listeners = new Set<() => void>();

function emit(): void {
  for (const listener of listeners) {
    listener();
  }
}

/** Subscribes to cache changes; returns the unsubscribe function. */
export function subscribeAccessibleMenus(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

/** Reads the cache snapshot (null when never loaded). */
export function getCachedAccessibleMenus(): MenuItem[] | null {
  return cached;
}

/**
 * Fetches the accessible menu tree. Concurrent calls share one request; force=true bypasses the cache
 * (scope switches / menu events / post-login should all force a refresh).
 */
export async function refreshAccessibleMenus(force = false): Promise<MenuItem[]> {
  if (!force && cached) return cached;
  if (inflight) return inflight;
  inflight = listAccessibleMenus()
    .then((menus) => {
      cached = menus;
      emit();
      return menus;
    })
    .finally(() => {
      inflight = null;
    });
  return inflight;
}

/** Clears the cache (called on logout / identity invalidation). */
export function resetAccessibleMenus(): void {
  cached = null;
  inflight = null;
  emit();
}

export interface AccessibleMenusState {
  menus: MenuItem[] | null;
  loaded: boolean;
  refresh: () => Promise<MenuItem[]>;
}

/** React hook: subscribes to the accessible-menu cache. */
export function useAccessibleMenus(): AccessibleMenusState {
  const menus = useSyncExternalStore(subscribeAccessibleMenus, getCachedAccessibleMenus);
  return {
    menus,
    loaded: menus !== null,
    refresh: () => refreshAccessibleMenus(true),
  };
}
