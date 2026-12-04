/**
 * Permission verification service
 */

import { useModel } from '@umijs/max';

interface CurrentUser {
  access?: string;
  [key: string]: string | number | boolean | undefined;
}

/**
 * Parses a permission string into a Set
 */
function parsePermissions(access: string | undefined): Set<string> {
  return new Set(
    (access || '')
      .split(',')
      .map((p) => p.trim())
      .filter(Boolean),
  );
}

/**
 * Checks one specified permission (pure function, takes an access argument)
 */
function checkPermission(access: string | undefined, permission: string): boolean {
  if (!permission) return true;
  return parsePermissions(access).has(permission);
}

/**
 * Checks whether one of the permissions holds (pure function)
 */
function checkAnyPermission(access: string | undefined, permissions: string[]): boolean {
  if (!permissions || permissions.length === 0) return true;
  const userPermissions = parsePermissions(access);
  return permissions.some((p) => userPermissions.has(p));
}

/**
 * Checks whether all permissions hold (pure function)
 */
function checkAllPermissions(access: string | undefined, permissions: string[]): boolean {
  if (!permissions || permissions.length === 0) return true;
  const userPermissions = parsePermissions(access);
  return permissions.every((p) => userPermissions.has(p));
}

/**
 * Filters items by permission (pure function)
 */
export function filterByPermission<T extends { permissions?: string[] }>(
  items: T[],
  access: string | undefined,
): T[] {
  return items.filter((item) => {
    if (!item.permissions || item.permissions.length === 0) return true;
    return checkAnyPermission(access, item.permissions);
  });
}

/**
 * Fetches the current user's access string (hook)
 */
export function useCurrentUserAccess(): string {
  const { initialState } = useModel('@@initialState');
  const currentUser = initialState?.currentUser as CurrentUser | undefined;
  return (currentUser?.access as string | undefined) || '';
}

/**
 * Permission check hook
 */
export function usePermission(permission: string): boolean {
  const access = useCurrentUserAccess();
  return checkPermission(access, permission);
}

/**
 * Batch permission check hook
 */
export function usePermissions(permissions: string[]): boolean[] {
  const access = useCurrentUserAccess();
  return permissions.map((p) => checkPermission(access, p));
}

/**
 * Permission check hook (one of)
 */
export function useAnyPermission(permissions: string[]): boolean {
  const access = useCurrentUserAccess();
  return checkAnyPermission(access, permissions);
}

/**
 * Permission check hook (all)
 */
export function useAllPermissions(permissions: string[]): boolean {
  const access = useCurrentUserAccess();
  return checkAllPermissions(access, permissions);
}
