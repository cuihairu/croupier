import { useCallback, useMemo, useState } from 'react';
import { App } from 'antd';
import { useIntl } from '@umijs/max';
import {
  getMyGames,
  getMyPermissions,
  getMyProfile,
  ProfileGame,
  ProfilePermission,
} from '@/services/api/me';
import { listAudit, AuditEvent } from '@/services/api/audit';
import { listMessages, markMessagesRead, MessageItem } from '@/services/api/messages';
import { listPermissions, type PermissionRecord } from '@/services/api/permissions';
import { fetchMyNotificationChannels } from '@/services/api/me';
import type { NotificationChannelState } from './shared';
import type { PermissionCatalogEntry, RoleGrant } from './permissionTree';
import type { JSONValue } from '@/types/dashboard';
import {
  FALLBACK_APPLY_PERMISSION_TEMPLATES,
  pickAuditMetaValue,
  type PermissionApplyItem,
  type ProfileData,
} from './shared';

/** The Profile page's data layer: one-shot parallel fetch + derived memos for profile and
 * five kinds of extension data (games/permissions/audit/login/messages). UI orchestration
 * state (tabs/edit state/modals) stays on the home page.
 * Form fill-back is not this layer's job -- see the useProfileData notes below. */
export function useProfileData() {
  const { message } = App.useApp();
  const intl = useIntl();
  const formatMessage = useCallback((id: string) => intl.formatMessage({ id }), [intl]);

  const [profile, setProfile] = useState<ProfileData | null>(null);
  const [games, setGames] = useState<ProfileGame[]>([]);
  const [permissions, setPermissions] = useState<ProfilePermission[]>([]);
  const [permissionIds, setPermissionIds] = useState<string[]>([]);
  // per-role grant details: the permission tree needs to know "which role granted which operations"
  const [roleGrants, setRoleGrants] = useState<RoleGrant[]>([]);
  // account-level wildcard: render the whole tree all-green with an explanation, so "not explicitly granted" is not misread as "unavailable"
  const [fullAccess, setFullAccess] = useState(false);
  // real notification-channel status: the backend decides "whether it is actually wired up"; the frontend no longer infers it
  const [notificationChannels, setNotificationChannels] = useState<NotificationChannelState[]>([]);
  const [permissionCatalog, setPermissionCatalog] = useState<PermissionRecord[]>([]);
  const [permissionCatalogAvailable, setPermissionCatalogAvailable] = useState(true);
  const [activities, setActivities] = useState<AuditEvent[]>([]);
  const [loginRecords, setLoginRecords] = useState<AuditEvent[]>([]);
  const [notifications, setNotifications] = useState<MessageItem[]>([]);
  const [detailMessage, setDetailMessage] = useState<MessageItem | null>(null);
  const [extrasLoading, setExtrasLoading] = useState(false);

  const loadExtras = useCallback(
    async (username?: string) => {
      setExtrasLoading(true);
      try {
        const [
          gamesRes,
          permsRes,
          auditsRes,
          loginRes,
          notificationsRes,
          permissionCatalogRes,
          channelsRes,
        ] = await Promise.allSettled([
          getMyGames(),
          getMyPermissions({}),
          listAudit({ actor: username, size: 8 }),
          username
            ? listAudit({
                actor: username,
                kinds: 'login,auth_login,login_fail,login_rate_limited',
                size: 20,
              })
            : Promise.resolve({ events: [] }),
          listMessages({ status: 'all', pageSize: 8 }),
          listPermissions({ page: 1, pageSize: 500 }),
          // notification-channel status goes last: on failure leave an empty array so the frontend shows "reading" instead of a fake status
          fetchMyNotificationChannels().then((r) => r?.channels || []),
        ]);

        setGames(gamesRes.status === 'fulfilled' ? gamesRes.value?.games || [] : []);
        if (permsRes.status === 'fulfilled') {
          const payload = permsRes.value || {};
          const ids = payload.permissionIDs || [];
          setPermissions(payload.permissions || []);
          setPermissionIds(Array.isArray(ids) ? ids : []);
          setRoleGrants(Array.isArray(payload.rolePermissions) ? payload.rolePermissions : []);
          setFullAccess(payload.fullAccess === true);
        } else {
          setPermissions([]);
          setPermissionIds([]);
          setRoleGrants([]);
          setFullAccess(false);
        }
        setActivities(auditsRes.status === 'fulfilled' ? auditsRes.value?.events || [] : []);
        setLoginRecords(loginRes.status === 'fulfilled' ? loginRes.value?.events || [] : []);
        setNotifications(
          notificationsRes.status === 'fulfilled' ? notificationsRes.value?.items || [] : [],
        );
        setNotificationChannels(channelsRes.status === 'fulfilled' ? channelsRes.value || [] : []);
        if (permissionCatalogRes.status === 'fulfilled') {
          setPermissionCatalog(permissionCatalogRes.value?.items || []);
          setPermissionCatalogAvailable(true);
        } else {
          setPermissionCatalog([]);
          setPermissionCatalogAvailable(false);
        }
      } catch {
        message.error(formatMessage('profile.extras.error'));
      } finally {
        setExtrasLoading(false);
      }
    },
    [message, formatMessage],
  );

  const loadProfile = useCallback(async () => {
    try {
      const p = await getMyProfile();
      setProfile(p);
      // note: form fill-back is deliberately NOT done here. The form instance is created by the home page's useForm, and the
      // InfoTab carrying <Form> sits inside the Tabs "profile" panel -- antd Tabs renders lazily,
      // an inactive panel never mounts. If setFieldsValue ran here, when the user lands directly on
      // a different tab such as ?tab=security, the instance is "unconnected" and antd reports
      // "Instance created by `useForm` is not connected to any Form element"
      // (docs/BUGS.md BUG-008). Fill-back is instead done by InfoTab when it mounts --
      // which is exactly when the form exists and fill-back is meaningful.
      loadExtras(p.username);
    } catch {
      message.error(formatMessage('profile.load.error'));
    }
  }, [message, formatMessage, loadExtras]);

  // message details: opening an unread message marks it read and refreshes the list state
  const openMessage = useCallback((item: MessageItem) => {
    setDetailMessage(item);
    if (item.status !== 'read') {
      markMessagesRead([item.id])
        .then(() => {
          setNotifications((prev) =>
            prev.map((m) => (m.id === item.id ? { ...m, status: 'read' } : m)),
          );
          setDetailMessage((prev) =>
            prev && prev.id === item.id ? { ...prev, status: 'read' } : prev,
          );
        })
        .catch(() => undefined);
    }
  }, []);

  // mark one as read: no need to open the details (clicking "mark as read" should not pop a Modal along the way)
  const markMessageRead = useCallback((item: MessageItem) => {
    if (item.status === 'read') return;
    markMessagesRead([item.id])
      .then(() => {
        setNotifications((prev) =>
          prev.map((m) => (m.id === item.id ? { ...m, status: 'read' } : m)),
        );
        setDetailMessage((prev) =>
          prev && prev.id === item.id ? { ...prev, status: 'read' } : prev,
        );
      })
      .catch(() => undefined);
  }, []);

  const markAllRead = useCallback(() => {
    const unread = notifications.filter((m) => m.status !== 'read');
    if (unread.length === 0) return;
    markMessagesRead(unread.map((m) => m.id))
      .then(() => {
        setNotifications((prev) => prev.map((m) => ({ ...m, status: 'read' })));
      })
      .catch(() => undefined);
  }, [notifications]);

  const fallbackApplyPermissions = useMemo<PermissionApplyItem[]>(
    () =>
      FALLBACK_APPLY_PERMISSION_TEMPLATES.map((item) => ({
        id: item.id,
        name: formatMessage(item.nameId),
        description: formatMessage(item.descriptionId),
        resource: item.resource,
        action: item.action,
        category: item.category,
      })),
    [formatMessage],
  );

  const permissionGroups = useMemo(() => {
    const map = new Map<string, { resource: string; actions: Set<string>; scope?: string }>();
    permissions.forEach((perm) => {
      const gameId = perm.gameId;
      const env = perm.env;
      const scope = gameId || env ? `${gameId || ''} ${env || ''}`.trim() : '';
      const key = `${perm.resource}-${scope}`;
      if (!map.has(key)) {
        map.set(key, {
          resource: perm.resource,
          actions: new Set(Array.isArray(perm.actions) ? perm.actions : []),
          scope,
        });
      } else {
        (Array.isArray(perm.actions) ? perm.actions : []).forEach((action) =>
          map.get(key)!.actions.add(action),
        );
      }
    });
    return Array.from(map.values()).map((item) => ({
      resource: item.resource,
      actions: Array.from(item.actions),
      scope: item.scope,
    }));
  }, [permissions]);

  const ownedPermissionKeySet = useMemo(() => {
    const keys = new Set<string>();
    permissions.forEach((perm) => {
      (perm.actions || []).forEach((action) => {
        keys.add(`${perm.resource}:${action}`.toLowerCase());
      });
    });
    permissionIds.forEach((id) => keys.add(String(id).toLowerCase()));
    return keys;
  }, [permissions, permissionIds]);

  /**
   * The catalog view used by the permission tree.
   *
   * The tree's resource/action candidate set must come from the **full permission catalog**,
   * not the granted ids: with only granted ids, ungranted items have no data source and the
   * page looks like "everything is permitted" (docs/BUGS.md BUG-020).
   *
   * Note the catalog's `resource`/`action` columns store module granularity; rendering groups
   * by **id prefix** (the same standard as the backend's permissions.go), so only id + display
   * name are passed through here.
   */
  const permissionCatalogForTree = useMemo<PermissionCatalogEntry[]>(
    () =>
      permissionCatalog.map((item) => ({
        id: item.id,
        name: item.name || item.id,
        description: item.description,
        category: item.category,
      })),
    [permissionCatalog],
  );

  const applyPermissionCandidates = useMemo(() => {
    const source: PermissionApplyItem[] =
      permissionCatalog.length > 0
        ? permissionCatalog.map((item) => ({
            id: item.id,
            name: item.name,
            description: item.description,
            resource: item.resource,
            action: item.action,
            category: item.category,
          }))
        : fallbackApplyPermissions;

    return source
      .filter((item) => {
        const key = `${item.resource}:${item.action}`.toLowerCase();
        return (
          !ownedPermissionKeySet.has(key) &&
          !ownedPermissionKeySet.has(String(item.id).toLowerCase())
        );
      })
      .slice(0, 20);
  }, [fallbackApplyPermissions, permissionCatalog, ownedPermissionKeySet]);

  const loginSessionRows = useMemo(() => {
    return (loginRecords || []).map((item, idx) => {
      const meta = (item.meta || {}) as Record<string, JSONValue>;
      const ip = pickAuditMetaValue(meta, ['ip', 'client_ip', 'remote_ip', 'x_forwarded_for']);
      const region = pickAuditMetaValue(meta, ['ipRegion', 'region', 'geo']);
      const userAgent = pickAuditMetaValue(meta, ['userAgent', 'ua', 'agent']);
      const success =
        !String(item.kind || '').includes('fail') &&
        !String(item.kind || '').includes('rate_limited');
      return {
        key: `${item.hash || item.time || idx}`,
        time: item.time,
        kind: item.kind,
        ip,
        region,
        userAgent,
        success,
        target: item.target,
      };
    });
  }, [loginRecords]);

  const latestLoginIP = useMemo(() => {
    const first = loginSessionRows.find((row) => row.ip);
    return first?.ip || formatMessage('profile.info.notSet');
  }, [formatMessage, loginSessionRows]);

  return {
    profile,
    notificationChannels,
    setProfile,
    games,
    permissions,
    permissionCatalogAvailable,
    activities,
    notifications,
    detailMessage,
    extrasLoading,
    permissionGroups,
    applyPermissionCandidates,
    roleGrants,
    fullAccess,
    permissionCatalogForTree,
    loginSessionRows,
    latestLoginIP,
    loadProfile,
    loadExtras,
    openMessage,
    markAllRead,
    markMessageRead,
    setDetailMessage,
    setNotifications,
  };
}
