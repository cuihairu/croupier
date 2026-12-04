/**
 * Data layer for the permission tree: assembles role -> resource -> action
 * into a renderable tree.
 *
 * Kept separate from the rendering component so the decision logic can be
 * tested as pure functions - "whether an item counts as granted" is the only
 * error-prone decision on this page (BUG-020).
 */

export type PermissionCatalogEntry = {
  /** Permission id, in the form `resource:action` */
  id: string;
  name: string;
  description?: string;
  category?: string;
};

export type RoleGrant = {
  role: string;
  permissionIds: string[];
};

export type ActionNode = {
  key: string;
  /** Permission id (`resource:action`). When the resource node is the `*` wildcard it becomes `resource:*` */
  id: string;
  action: string;
  name: string;
  description?: string;
  /** Whether this item is granted to the role */
  granted: boolean;
  /**
   * Grant source: non-empty means this permission is not in the current role's
   * grants but is covered by another role or an account-level wildcard
   * (`*` / `admin:all`). Used to explain on grayed-out items why they are also green.
   */
  grantedBy?: string;
};

export type ResourceNode = {
  key: string;
  resource: string;
  name: string;
  actions: ActionNode[];
  /** Granted items / total items under this resource */
  grantedCount: number;
};

export type RoleNode = {
  key: string;
  role: string;
  resources: ResourceNode[];
  grantedCount: number;
  actionCount: number;
  /** The role holds no explicit permission */
  empty: boolean;
};

export type PermissionTree = {
  roles: RoleNode[];
  /** Total granted items (deduplicated union across roles) */
  totalGranted: number;
  /** Total items (counted across roles; a permission granted by multiple roles is counted repeatedly) */
  totalActions: number;
};

/** Wildcard id: equivalent to all permissions. */
const GLOBAL_WILDCARDS = new Set(['*', 'admin:all']);

/** Splits a permission id into resource and action; same semantics as the backend rbac.SplitLogicalPermission. */
export function splitPermissionId(id: string): { resource: string; action: string } {
  const normalized = (id || '').trim().toLowerCase();
  if (normalized === '' || GLOBAL_WILDCARDS.has(normalized)) {
    return { resource: '*', action: '*' };
  }
  const idx = normalized.indexOf(':');
  if (idx < 0) {
    // No colon: the whole string is the resource with a wildcard action (matches the backend; no '.' guess-splitting)
    return { resource: normalized, action: '*' };
  }
  const rawResource = normalized.slice(0, idx).trim();
  const rawAction = normalized.slice(idx + 1).trim();
  return {
    resource: rawResource === '' ? '*' : rawResource,
    action: rawAction === '' || rawAction === 'all' ? '*' : rawAction,
  };
}

/** Account-level wildcards: `*` and `admin:all` cover everything. */
export function hasGlobalWildcard(permissionIds: readonly string[]): boolean {
  return permissionIds.some((id) => GLOBAL_WILDCARDS.has((id || '').trim().toLowerCase()));
}

/** Whether a role holds `resource:action`. `resource:all` equals every action of that resource. */
export function roleGrants(
  rolePermissionIds: readonly string[],
  resource: string,
  action: string,
): boolean {
  const ids = new Set((rolePermissionIds || []).map((id) => (id || '').trim().toLowerCase()));
  if (ids.has('*') || ids.has('admin:all')) return true;
  if (ids.has(`${resource}:*`) || ids.has(`${resource}:all`)) return true;
  return ids.has(`${resource}:${action}`);
}

function titleCase(s: string): string {
  return s
    .split(/[_\s]+/)
    .filter(Boolean)
    .map((w) => w.charAt(0).toUpperCase() + w.slice(1))
    .join(' ');
}

/**
 * Builds the role -> resource -> action tree.
 *
 * Key design: **the resource axis comes from the permission catalog**, not from
 * the granted ids. With granted ids alone, grayed-out "ungranted" actions would
 * have no data source at all and the page could only list what already exists -
 * looking like "everything is granted", exactly the illusion BUG-020 removes.
 * When the catalog is missing (empty catalog), it degrades to granted ids only
 * and still does not crash.
 */
export function buildPermissionTree(
  roles: readonly RoleGrant[],
  catalog: readonly PermissionCatalogEntry[],
  fallbackMessage: (id: string) => string = (id) => id,
): PermissionTree {
  // resource -> action -> meta info. Catalog entries take precedence (they carry name/description)
  const resourceActions = new Map<string, Map<string, PermissionCatalogEntry>>();
  for (const entry of catalog || []) {
    const id = (entry.id || '').trim();
    if (id === '' || GLOBAL_WILDCARDS.has(id.toLowerCase())) continue;
    const { resource, action } = splitPermissionId(id);
    if (resource === '*') continue;
    let actions = resourceActions.get(resource);
    if (!actions) {
      actions = new Map();
      resourceActions.set(resource, actions);
    }
    actions.set(action, { ...entry, id });
  }

  // Account-level union: used for the "also granted by other roles" note and the totals
  const union = new Set<string>();
  for (const r of roles || []) {
    for (const id of r.permissionIds || []) {
      const t = (id || '').trim().toLowerCase();
      if (t !== '') union.add(t);
    }
  }
  const unionWildcard = hasGlobalWildcard([...union]);

  const nodes: RoleNode[] = [];
  for (const grant of roles || []) {
    const roleIds = (grant.permissionIds || []).map((id) => (id || '').trim().toLowerCase());
    const roleHasWildcard = hasGlobalWildcard(roleIds);

    // Resources visible to the role = all catalog resources + resources appearing in the role's ids but missing from the catalog
    const resourceNames = new Set<string>(resourceActions.keys());
    for (const id of roleIds) {
      const { resource } = splitPermissionId(id);
      if (resource !== '*') resourceNames.add(resource);
    }

    const resources: ResourceNode[] = [];
    let roleGranted = 0;
    let roleActions = 0;
    for (const resource of [...resourceNames].sort()) {
      const catalogActions = resourceActions.get(resource);
      // Actions under a resource = catalog ones + ones the role holds (missing catalog leaves only the latter)
      const actionNames = new Set<string>(catalogActions ? catalogActions.keys() : []);
      for (const id of roleIds) {
        const split = splitPermissionId(id);
        if (split.resource === resource && split.action !== '*') {
          actionNames.add(split.action);
        }
      }
      // When resource:* is held, add a wildcard action entry, otherwise "all actions allowed on this resource" would stay invisible
      if (
        roleHasWildcard ||
        roleIds.includes(`${resource}:*`) ||
        roleIds.includes(`${resource}:all`)
      ) {
        actionNames.add('*');
      }
      if (actionNames.size === 0) continue;

      const actions: ActionNode[] = [...actionNames].sort().map((action) => {
        const id = action === '*' ? `${resource}:*` : `${resource}:${action}`;
        const meta = catalogActions?.get(action);
        const granted = roleHasWildcard || roleGrants(roleIds, resource, action);
        return {
          key: `${resource}:${action}`,
          id,
          action,
          name: meta?.name || fallbackMessage(id),
          description: meta?.description,
          granted,
          // Not granted by the current role but present in the union -> covered by another role/wildcard
          grantedBy: !granted && unionWildcard ? 'wildcard' : undefined,
        };
      });

      const grantedCount = actions.filter((a) => a.granted).length;
      roleGranted += grantedCount;
      roleActions += actions.length;
      resources.push({
        key: `resource:${resource}`,
        resource,
        name: titleCase(resource),
        actions,
        grantedCount,
      });
    }

    nodes.push({
      key: `role:${grant.role}`,
      role: grant.role,
      resources,
      grantedCount: roleGranted,
      actionCount: roleActions,
      empty: roleGranted === 0,
    });
  }

  return {
    roles: nodes,
    totalGranted: nodes.reduce((sum, n) => sum + n.grantedCount, 0),
    totalActions: nodes.reduce((sum, n) => sum + n.actionCount, 0),
  };
}
