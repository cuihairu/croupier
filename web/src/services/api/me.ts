import { request } from '@umijs/max';
import type { NotificationChannelState } from '@/pages/Profile/shared';

// Canonical frontend profile DTO normalized from croupier/internal/api/profile/dto.go ProfileGetResponse.
export type MeProfile = {
  id?: number;
  username: string;
  nickname?: string;
  displayName?: string;
  email?: string;
  phone?: string;
  avatar?: string;
  active?: boolean;
  roles?: string[];
  createdAt?: string;
  updatedAt?: string;
  lastLoginAt?: string;
};

// Canonical frontend game-scope DTO normalized from croupier/internal/api/profile/dto.go ProfileGame.
export type ProfileGame = {
  gameId?: string;
  gameName?: string;
  envs?: string[];
  permissions?: string[];
  /**
   * Access level: full (holds a wildcard = all permissions) / scoped (explicit permissions) / none.
   * Before the fix permissions was always [] for every user in every game, so admins saw no permissions
   * (docs/BUGS.md BUG-018) and the frontend could not tell "all" from "empty".
   */
  accessLevel?: 'full' | 'scoped' | 'none';
  /** The authorization dimension, fixed 'role': RBAC does not split by game. */
  permissionScope?: string;
};

// Canonical frontend permission DTO normalized from croupier/internal/api/profile/dto.go ProfilePermission.
export type ProfilePermission = {
  resource: string;
  actions: string[];
  gameId?: string;
  env?: string;
};

// Raw profile game from backend
type RawProfileGame = {
  gameId?: string;
  name?: string;
  gameName?: string;
  envs?: string[];
  envMeta?: Array<{ env?: string }>;
  permissions?: string[];
  accessLevel?: string;
  permissionScope?: string;
};

// Raw profile permission from backend
type RawProfilePermission = {
  resource?: string;
  actions?: string[];
  gameId?: string;
  env?: string;
};

// Raw profile from backend
type RawProfile = {
  id?: number;
  username?: string;
  nickname?: string;
  displayName?: string;
  email?: string;
  phone?: string;
  avatar?: string;
  active?: boolean;
  roles?: string[];
  createdAt?: string;
  updatedAt?: string;
  lastLoginAt?: string;
  profileInfo?: RawProfile;
};

// Normalize profile game payloads from backend DTO variants into one frontend shape.
function normalizeProfileGame(game: RawProfileGame): ProfileGame {
  return {
    gameId: game.gameId ?? game.name,
    gameName: game.gameName,
    envs: Array.isArray(game.envs)
      ? game.envs
      : Array.isArray(game.envMeta)
        ? (game.envMeta.map((env) => env?.env).filter(Boolean) as string[])
        : [],
    permissions: Array.isArray(game.permissions) ? game.permissions : [],
    accessLevel:
      game.accessLevel === 'full' || game.accessLevel === 'scoped' || game.accessLevel === 'none'
        ? game.accessLevel
        : undefined,
    permissionScope: game.permissionScope,
  };
}

// Normalize profile permission payloads from backend DTO variants into one frontend shape.
function normalizeProfilePermission(permission: RawProfilePermission): ProfilePermission {
  return {
    resource: permission.resource ?? '',
    actions: Array.isArray(permission.actions) ? permission.actions : [],
    gameId: permission.gameId,
    env: permission.env,
  };
}

// Normalize profile payloads from backend DTO variants into one frontend shape.
function normalizeMyProfile(profile: RawProfile): MeProfile {
  const source = profile?.profileInfo ?? profile ?? {};
  return {
    id: source?.id,
    username: source?.username ?? '',
    nickname: source?.nickname,
    displayName: source?.displayName ?? source?.nickname,
    email: source?.email,
    phone: source?.phone,
    avatar: source?.avatar,
    active: typeof source?.active === 'boolean' ? source.active : undefined,
    roles: Array.isArray(source?.roles) ? source.roles : [],
    createdAt: source?.createdAt,
    updatedAt: source?.updatedAt,
    lastLoginAt: source?.lastLoginAt,
  };
}

export async function getMyProfile() {
  const resp = await request<RawProfile>('/api/v1/profile');
  return normalizeMyProfile(resp);
}

export async function getMyGames() {
  const resp = await request<{ games?: RawProfileGame[] }>('/api/v1/profile/games');
  return {
    games: Array.isArray(resp?.games) ? resp.games.map(normalizeProfileGame) : [],
  };
}

/**
 * The normalized result of GET /api/v1/profile/permissions.
 *
 * The return type is declared explicitly: after normalization role/permissionIds always exist
 * (missing ones are backfilled to '' and []), but the upstream request's generics mark them
 * optional; without declaring them, callers (the permission tree) would have to re-check for
 * emptiness.
 */
export type MyPermissions = {
  permissions: ProfilePermission[];
  admin?: boolean;
  roles?: string[];
  permissionIDs?: string[];
  rolePermissions?: Array<{ role: string; permissionIds: string[] }>;
  accessLevel?: string;
  permissionScope?: string;
  fullAccess?: boolean;
};

export async function getMyPermissions(params?: {
  gameId?: string;
  env?: string;
}): Promise<MyPermissions> {
  const query = params
    ? {
        gameId: params.gameId,
        env: params.env,
      }
    : undefined;
  const resp = await request<{
    permissions?: RawProfilePermission[];
    admin?: boolean;
    roles?: string[];
    permissionIDs?: string[];
    accessLevel?: string;
    permissionScope?: string;
    fullAccess?: boolean;
    rolePermissions?: Array<{ role?: string; permissionIds?: string[] }>;
  }>('/api/v1/profile/permissions', { params: query });

  // Pick out the three keys to normalize first; the rest pass through as-is (backend-added fields reach the frontend automatically).
  const { permissions: rawPermissions, permissionIDs, rolePermissions, ...rest } = resp || {};

  return {
    ...rest,
    permissions: Array.isArray(rawPermissions)
      ? rawPermissions.map(normalizeProfilePermission)
      : [],
    // Write only when the response really carries these two fields, so an empty array is not injected out of thin air for "field missing",
    // which would mask the backend's contract change.
    ...(Array.isArray(permissionIDs)
      ? { permissionIDs: sanitizePermissionIds(permissionIDs) }
      : {}),
    ...(Array.isArray(rolePermissions)
      ? {
          rolePermissions: rolePermissions.map((g) => ({
            role: String(g?.role ?? ''),
            permissionIds: sanitizePermissionIds(g?.permissionIds),
          })),
        }
      : {}),
  };
}

/**
 * Drop illegal entries and strip **role names** mistakenly stuffed into the list.
 *
 * The backend already separates the two (BUG-019); this adds one more net: a permission id must be
 * in `resource:action` shape or the pure wildcard `*`; role names like `viewer` / `admin` /
 * `super_admin` contain no colon, would not be found in the permission catalog, and would end up
 * as a phantom permission on the tree that can never resolve.
 */
function sanitizePermissionIds(ids: readonly unknown[] | undefined): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of ids || []) {
    if (typeof raw !== 'string') continue;
    const id = raw.trim();
    // The pure wildcard `*` has no colon, but it is a real permission (it exists in configs/permissions.json)
    if (id === '' || !(id.includes(':') || id === '*')) continue;
    if (seen.has(id)) continue;
    seen.add(id);
    out.push(id);
  }
  return out;
}

export async function updateMyProfile(body: {
  displayName?: string;
  nickname?: string;
  email?: string;
  phone?: string;
  avatar?: string;
}) {
  return request<void>('/api/v1/profile', {
    method: 'PUT',
    data: {
      nickname: body.nickname || body.displayName,
      email: body.email,
      phone: body.phone,
      avatar: body.avatar,
    },
  });
}

export async function changeMyPassword(body: { current: string; password: string }) {
  return request<void>('/api/v1/profile/password', {
    method: 'PUT',
    data: {
      oldPassword: body.current,
      newPassword: body.password,
    },
  });
}

// Persist the user's game/env scope selection to the server.
// Best-effort: called on scope change, errors are silently ignored.
export async function persistMyScope(gameId: string, env: string): Promise<void> {
  await request<void>('/api/v1/profile/scope', {
    method: 'PATCH',
    data: { gameId, env },
  });
}

/**
 * Fetches the real status of notification channels.
 *
 * Source: croupier/internal/api/profile/notification_channels.go
 *        NotificationChannelsResponse
 */
export type MyNotificationChannelsResponse = {
  channels: NotificationChannelState[];
};

export async function fetchMyNotificationChannels(): Promise<MyNotificationChannelsResponse> {
  return request<MyNotificationChannelsResponse>('/api/v1/profile/notification-channels', {
    method: 'GET',
  });
}
