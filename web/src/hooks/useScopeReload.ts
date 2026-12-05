import { useEffect, useRef, useState } from 'react';
import { getScope, getScopeVersion, subscribeScope, type Scope } from '@/stores/scope';

/**
 * Topbar game/env switch linkage (the unified entry for the #32/#35/#38 family of "picked but nothing refreshed").
 *
 * Background: request-header injection for scoped endpoints (the services/core/scope interceptor) guarantees the
 * server filters data by the current scope, but a page's own list is fetched only once at mount -- after switching
 * games it still shows the old game's data. This hook subscribes to the global scope store and calls reload to
 * re-fetch whenever scopeKey changes.
 *
 * Semantic contract:
 * - No trigger at mount (the page's own mount effect does the first fetch, avoiding duplicate requests);
 * - The first setScope emitted while GameSelector initializes counts as a "change" too -> it re-fetches, so pages
 *   entered via deep links (where the scope was not ready at mount and the first fetch used an empty/fallback
 *   scope) end up displayed with the correct scope;
 * - reload is passed through by ref, so callers need not wrap it in useCallback for a stable reference.
 *
 * Returns scope/scopeKey: scopeKey can go straight into ProTable's params (ProTable re-sends the request
 * automatically when params change); fetch-style pages use the reload callback.
 */
/** Subscribe only, no callback: for pages that use a scope field as a data-loading dependency (useCallback
 *  deps include gameId -> switching naturally rebuilds and re-fetches) or that render scope copy. */
export function useScope(): { scope: Scope; scopeKey: string } {
  const [scope, setScope] = useState<Scope>(() => getScope());
  useEffect(() => subscribeScope((next) => setScope(next)), []);
  return { scope, scopeKey: `${scope.gameId || ''}:${scope.env || ''}` };
}

export function useScopeReload(reload: () => void | Promise<unknown>): {
  scope: Scope;
  scopeKey: string;
} {
  const { scope, scopeKey } = useScope();
  const reloadRef = useRef(reload);
  reloadRef.current = reload;
  const initialKeyRef = useRef(scopeKey);

  useEffect(() => {
    if (scopeKey === initialKeyRef.current) return;
    initialKeyRef.current = scopeKey;
    void reloadRef.current();
  }, [scopeKey]);

  return { scope, scopeKey };
}

/**
 * In-flight scope-result protection (GUX-004): custom fetch-style loaders use it to drop responses whose
 * scope at issue time differs from the scope at landing time -- after a game/env switch, a late old-scope
 * response must not overwrite new-scope data. The ProTable family (params carrying scopeKey) is protected
 * against out-of-order responses by pro-table's internal debounce + abort and needs no such guard.
 *
 * Usage: call `fresh.begin()` before issuing the request; before setState on landing, drop the response
 * when `fresh.isStale()` is true (use together with the mounted guard).
 */
export function useScopeFreshGuard(): { begin: () => void; isStale: () => boolean } {
  const capturedRef = useRef(0);
  return {
    begin: () => {
      capturedRef.current = getScopeVersion();
    },
    isStale: () => capturedRef.current !== getScopeVersion(),
  };
}
