import { request } from '@umijs/max';
import { fetchJSON } from '../core/http';
import {
  changeMyPassword,
  getMyGames,
  getMyPermissions,
  getMyProfile,
  updateMyProfile,
  type MeProfile,
  type ProfileGame,
  type ProfilePermission,
} from './me';

// Source: croupier/internal/api/auth/dto.go LoginRequest / LoginResponse
export type SessionUser = {
  username: string;
  nickname?: string;
  roles: string[];
};

// Source: croupier/internal/api/auth/dto.go LoginResponse
export type SessionResponse = {
  token: string;
  user: SessionUser;
  lastGameId?: string;
  lastEnv?: string;
  /** The account is flagged "must change password after login" or the password has expired (OPEN-ISSUES #20);
   *  when true the frontend forces the change-password flow, and after a successful change a fresh login is required */
  mustChangePassword?: boolean;
  // The account security policy enforces TOTP: the local account is unbound and security.mfaRequired is on
  mfaSetupRequired?: boolean;
};

// Compatibility projection used by runtime bootstrap.
// Canonical source is MeProfile from ./me.
export type CurrentUser = {
  username: string;
  nickname?: string;
  email?: string;
  roles: string[];
  /**
   * Avatar URL. CurrentUser previously did not carry this field, while the layout's avatarProps read
   * initialState.currentUser.avatar -- so the top-right avatar was always the placeholder icon and never showed
   * the user's real avatar (docs/BUGS.md BUG-012).
   */
  avatar?: string;
};

// Source: croupier/internal/api/profile/dto.go ProfilePermissionsResponse
export type CurrentUserPermissionsResponse = {
  permissions: ProfilePermission[];
  admin: boolean;
  roles: string[];
  permissionIDs?: string[];
};

// Source: croupier/internal/api/profile/dto.go ProfileGamesResponse
export type CurrentUserGamesResponse = {
  games: ProfileGame[];
};

function toCurrentUser(profile: MeProfile): CurrentUser {
  return {
    username: profile.username,
    nickname: profile.nickname || profile.displayName,
    email: profile.email,
    roles: profile.roles || [],
    // Pass the avatar through so the layout's top bar shows the real avatar instead of a constant placeholder (BUG-012).
    avatar: profile.avatar,
  };
}

// Capture the bearer synchronously, before the caller clears local storage.
// Logout is account-wide and must not wait for game selection or navigation.
export function revokeSession(): Promise<void> {
  return fetchJSON<void>('/api/v1/auth/logout', {
    method: 'POST',
    skipScopeHeaders: true,
    keepalive: true,
  });
}

export async function createSession(params: {
  username: string;
  password: string;
  /** The second-factor code of an MFA-enabled account (6-digit TOTP); retried with it after a login 401+mfa_required */
  totpCode?: string;
}): Promise<SessionResponse> {
  return request<SessionResponse>('/api/v1/auth/login', {
    method: 'POST',
    data: params,
    // The login page manages its own error display (including the 401+mfa_required branch), skipping the global 401 redirect
    skipErrorHandler: true,
  });
}

// Self-service registration (OPEN-ISSUES #51b): anonymous, disabled unless
// auth.register.enabled=true. Returns the created account, NOT a session —
// the user signs in normally afterwards (MFA/mustChangePassword gates apply).
export async function registerAccount(params: {
  username: string;
  password: string;
  nickname?: string;
  email?: string;
}): Promise<{ username: string; nickname: string }> {
  return request<{ username: string; nickname: string }>('/api/v1/auth/register', {
    method: 'POST',
    data: params,
    skipErrorHandler: true,
  });
}

// Email verification (#51c batch 2): anonymous endpoints. Token is the
// credential for GET verify-email; resend is username+email (anti-enumeration
// on the server: mismatched pairs return 200 silently).
export async function verifyEmailToken(token: string): Promise<{ verified: boolean }> {
  return request<{ verified: boolean }>('/api/v1/auth/verify-email', {
    method: 'GET',
    params: { token },
    skipErrorHandler: true,
  });
}

export async function resendVerification(
  username: string,
  email: string,
): Promise<{ resent: boolean }> {
  return request<{ resent: boolean }>('/api/v1/auth/resend-verification', {
    method: 'POST',
    data: { username, email },
    skipErrorHandler: true,
  });
}

// Runtime bootstrap projection over canonical profile API.
export async function fetchCurrentUser(): Promise<CurrentUser> {
  return toCurrentUser(await getMyProfile());
}

export async function fetchCurrentUserProfile(): Promise<MeProfile> {
  return getMyProfile();
}

export async function updateCurrentUserProfile(params: {
  nickname?: string;
  email?: string;
  phone?: string;
  avatar?: string;
}) {
  return updateMyProfile(params);
}

export async function changeCurrentUserPassword(params: {
  oldPassword: string;
  newPassword: string;
}) {
  return changeMyPassword({ current: params.oldPassword, password: params.newPassword });
}

export async function fetchCurrentUserPermissions(params?: {
  gameId?: string;
  env?: string;
}): Promise<CurrentUserPermissionsResponse> {
  const resp = await getMyPermissions({ gameId: params?.gameId, env: params?.env });
  return {
    permissions: resp.permissions || [],
    admin: Boolean(resp.admin),
    roles: resp.roles || [],
    permissionIDs: resp.permissionIDs,
  };
}

export async function fetchCurrentUserGames(): Promise<CurrentUserGamesResponse> {
  return getMyGames();
}

// ---- two-step verification (TOTP MFA, local accounts only) ----

export interface MfaStatus {
  enabled: boolean;
  local: boolean;
  /** Number of unused backup recovery codes left (0 means not enabled or all used up) */
  recoveryCodesRemaining?: number;
  /** Total recovery codes issued at each binding */
  recoveryCodeTotal?: number;
}

export interface MfaSetupResult {
  secret: string;
  otpauthUrl: string;
  alreadyEnabled: boolean;
  /** The issuer written into otpauth://, which the frontend uses for the caption under the QR code */
  issuer?: string;
}

/** One-time return after confirming enablement: plaintext recovery codes appear only here and now (only hashes are stored) */
export interface MfaConfirmResult {
  recoveryCodes?: string[];
}

export async function fetchMfaStatus(): Promise<MfaStatus> {
  return request<MfaStatus>('/api/v1/auth/mfa/status', { method: 'GET' });
}

export async function setupMfa(): Promise<MfaSetupResult> {
  return request<MfaSetupResult>('/api/v1/auth/mfa/setup', { method: 'POST' });
}

export async function confirmMfa(code: string): Promise<MfaConfirmResult> {
  return request<MfaConfirmResult>('/api/v1/auth/mfa/confirm', {
    method: 'POST',
    data: { code },
  });
}

export async function disableMfa(code: string, password: string): Promise<void> {
  await request('/api/v1/auth/mfa/disable', {
    method: 'POST',
    data: { code, password },
  });
}
