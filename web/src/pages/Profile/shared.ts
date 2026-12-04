import type { JSONValue } from '@/types/dashboard';

/** Profile-page shared constants and pure utilities (tab keys, audit metadata extraction, request-template types). */

/**
 * Normalizes an avatar URL: empty string / whitespace-only -> undefined.
 *
 * When no avatar is set the backend returns `avatar: ""`. React renders it verbatim as `<img src="">`, and the
 * browser interprets an empty src as "re-request the current page's URL" -- both a pointless request and a React
 * warning trigger. After normalizing to undefined, `<Avatar icon={...}>` takes the placeholder.
 *
 * The profile hero and the avatar modal share this function (docs/BUGS.md BUG-007).
 */
export function normalizeAvatarSrc(value: string | null | undefined): string | undefined {
  if (typeof value !== 'string') return undefined;
  const trimmed = value.trim();
  return trimmed === '' ? undefined : trimmed;
}

/**
 * Converges ProfileData's loose fields into a string.
 *
 * ProfileData carries an open index signature (the backend may add fields), and field types are
 * `string | number | boolean | string[] | undefined`. The avatar placeholder, display name, etc. need text only;
 * passing values straight into a string argument triggers a type error. A single narrowing happens here: a
 * non-string is always treated as "unset" -- avoiding fake displays like turning `false` into the string "false".
 */
export function profileText(value: unknown): string | undefined {
  if (typeof value === 'string') return value;
  if (typeof value === 'number' && Number.isFinite(value)) return String(value);
  return undefined;
}

export const TAB_KEYS = {
  PROFILE: 'profile',
  SECURITY: 'security',
  GAMES: 'games',
  PERMISSIONS: 'permissions',
  ACTIVITY: 'activity',
  SESSIONS: 'sessions',
  NOTIFICATIONS: 'notifications',
} as const;

export type PermissionApplyItem = {
  id: string;
  name: string;
  description?: string;
  resource: string;
  action: string;
  category?: string;
};

export type PermissionApplyTemplate = Omit<PermissionApplyItem, 'name' | 'description'> & {
  nameId: string;
  descriptionId: string;
};

export const FALLBACK_APPLY_PERMISSION_TEMPLATES: PermissionApplyTemplate[] = [
  {
    id: 'pages:edit',
    nameId: 'profile.permissions.fallback.pages.edit.name',
    descriptionId: 'profile.permissions.fallback.pages.edit.description',
    resource: 'pages',
    action: 'edit',
    category: 'page',
  },
  {
    id: 'pages:publish',
    nameId: 'profile.permissions.fallback.pages.publish.name',
    descriptionId: 'profile.permissions.fallback.pages.publish.description',
    resource: 'pages',
    action: 'publish',
    category: 'page',
  },
  {
    id: 'pages:rollback',
    nameId: 'profile.permissions.fallback.pages.rollback.name',
    descriptionId: 'profile.permissions.fallback.pages.rollback.description',
    resource: 'pages',
    action: 'rollback',
    category: 'page',
  },
  {
    id: 'functions:manage',
    nameId: 'profile.permissions.fallback.functions.manage.name',
    descriptionId: 'profile.permissions.fallback.functions.manage.description',
    resource: 'functions',
    action: 'manage',
    category: 'functions',
  },
  {
    id: 'audit:read',
    nameId: 'profile.permissions.fallback.audit.read.name',
    descriptionId: 'profile.permissions.fallback.audit.read.description',
    resource: 'audit',
    action: 'read',
    category: 'audit',
  },
  {
    id: 'ops:manage',
    nameId: 'profile.permissions.fallback.ops.manage.name',
    descriptionId: 'profile.permissions.fallback.ops.manage.description',
    resource: 'ops',
    action: 'manage',
    category: 'ops',
  },
];

export function pickAuditMetaValue(
  meta: Record<string, JSONValue> | undefined,
  keys: string[],
): string {
  if (!meta) return '';
  for (const key of keys) {
    const value = meta[key];
    if (value !== undefined && value !== null && String(value).trim() !== '') {
      return String(value);
    }
  }
  return '';
}

export interface ProfileData {
  displayName?: string;
  email?: string;
  phone?: string;
  avatar?: string;
  name?: string;
  roles?: string[];
  [key: string]: string | number | boolean | string[] | undefined;
}

export interface PasswordValues {
  current: string;
  password: string;
  confirm?: string;
}

/**
 * The real status of notification channels (backend GET /api/v1/profile/notification-channels).
 *
 * Its reason to exist is killing fake states: `available` can come only from the backend's judgment on "whether a
 * send-capable provider is really wired up"; the frontend must not infer it from unrelated signals like "the user
 * filled in a phone number" (docs/BUGS.md BUG-016).
 */
export type NotificationChannelState = {
  /** in_app / email / sms */
  key: string;
  /** Whether the channel is wired to a send-capable implementation with configuration complete */
  available: boolean;
  /** Whether the user wants notifications on this channel (independent of available) */
  userEnabled: boolean;
  /** The reason identifier when !available (a stable phrase) */
  reason?: string;
  /** Whether the channel needs the user to fill a phone number/email */
  requiresTarget?: boolean;
  /** Whether the user has filled it in */
  hasTarget?: boolean;
  /** Provider info when wired up (sms only) */
  info?: { provider?: string; signature?: string; template?: string };
};
