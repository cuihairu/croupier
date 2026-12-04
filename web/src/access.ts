/**
 * @see https://umijs.org/docs/max/access#access
 * */
type AccessCurrentUser = {
  access?: string;
  roles?: string[];
};

type AccessFeatures = {
  dev?: boolean;
  support?: boolean;
  analytics?: boolean;
  ops?: boolean;
  extensions?: boolean;
};

export default function access(
  initialState: { currentUser?: AccessCurrentUser; features?: AccessFeatures } | undefined,
) {
  const currentUser = initialState?.currentUser;
  const acc = currentUser?.access || '';
  const perms = new Set(
    acc
      .split(',')
      .map((token) => token.trim().toLowerCase())
      .filter(Boolean),
  );
  (currentUser?.roles || [])
    .map((role) =>
      String(role || '')
        .trim()
        .toLowerCase(),
    )
    .filter(Boolean)
    .forEach((role) => perms.add(role));

  const has = (p: string) => {
    const key = (p || '').toLowerCase();
    return perms.has('*') || perms.has(key);
  };
  const isAdmin = has('admin') || has('admin:all') || has('super_admin');
  const hasAny = (...keys: string[]) => keys.some((key) => has(key)) || isAdmin;

  // Feature flags (server featureFlags via GET /api/v1): a disabled domain is
  // hidden from menus AND blocked on routes regardless of permissions.
  // Absent/undefined flags fail open (meta fetch degraded) — backend routes
  // are the authoritative gate.
  const features = initialState?.features;
  const featureOn = (key: keyof AccessFeatures) => features?.[key] !== false;

  const canPageRead = hasAny('pages:read', 'pages:edit', 'pages:publish', 'pages:rollback');
  const canPageEdit = hasAny('pages:edit');
  const canPagePublish = hasAny('pages:publish');
  const canPageRollback = hasAny('pages:rollback');
  const canPageDelete = hasAny('pages:delete');
  // Menu management (aligned with the backend's menu:* RBAC keys)
  const canMenuRead = hasAny('menu:read', 'menu:create', 'menu:update', 'menu:delete', 'menu:sort');
  const canMenuManage = hasAny('menu:create', 'menu:update', 'menu:delete', 'menu:sort');
  const canConsoleRead = hasAny('console:read', 'pages:read', 'function:invoke');
  const canResourcesRead = hasAny(
    'resources:read',
    'resources:diagnose',
    'functions:read',
    'functions:manage',
  );
  const canFunctionsRead = hasAny('functions:read', 'functions:manage');
  const canOpenAPISourcesRead = hasAny(
    'openapi_sources:read',
    'openapi_sources:write',
    'resources:read',
    'resources:diagnose',
    'functions:read',
    'functions:manage',
    'pages:read',
    'pages:edit',
  );
  const canOpenAPISourcesWrite = hasAny(
    'openapi_sources:write',
    'resources:diagnose',
    'functions:manage',
    'pages:edit',
  );
  const canSystemConfigRead = hasAny(
    'games:read',
    'games:manage',
    'ops:read',
    'ops:manage',
    'extension:read',
    'extensions:read',
    'extension:manage',
    'extensions:manage',
  );
  return {
    canSystemConfigRead,
    canAdmin: isAdmin,
    // Game meta management: games:write governs game create/update/delete, games:manage governs environments,
    // the two do not imply each other; games:read is read-only.
    canGamesManage: hasAny('games:manage'),
    canGamesWrite: hasAny('games:write'),
    canGamesRead: hasAny('games:read', 'games:manage', 'games:write'),
    canRegistryRead: hasAny('registry:read'),
    canAssignmentsRead: hasAny('assignments:read'),
    canAssignmentsWrite: hasAny('assignments:write'),
    canAuditRead: hasAny('audit:read'),
    // Functions management
    canFunctionsAndPagesRead:
      canFunctionsRead || canPageRead || canResourcesRead || canOpenAPISourcesRead,
    canFunctionsRead,
    canFunctionsManage: hasAny('functions:manage'),
    // Runtime console reads published PageSpec snapshots.
    canConsoleRead,
    canPageManage: canPageEdit || canPagePublish || canPageRollback || canPageDelete,
    canPageRead,
    canPageEdit,
    canPagePublish,
    canPageRollback,
    canPageDelete,
    canMenuRead,
    canMenuManage,
    canResourcesRead,
    canOpenAPISourcesRead,
    canOpenAPISourcesWrite,
    // Operations management (Ops)
    canOpsRead:
      featureOn('ops') &&
      hasAny(
        'ops:read',
        'registry:read',
        'extension:read',
        'extensions:read',
        'extension:manage',
        'extensions:manage',
      ),
    canOpsManage: featureOn('ops') && hasAny('ops:manage'),
    // Support (customer service system)
    canSupportRead: featureOn('support') && hasAny('support:read'),
    canSupportManage: featureOn('support') && hasAny('support:manage'),
    // Dev collaboration (bug tracking / task scheduling)
    canDevRead: featureOn('dev') && hasAny('dev:read', 'bugs:read', 'bugs:manage', 'support:read'),
    canDevManage: featureOn('dev') && hasAny('dev:manage', 'bugs:manage'),
    // Data analytics
    canAnalyticsRead: featureOn('analytics') && hasAny('analytics:read'),
    canAnalyticsManage: featureOn('analytics') && hasAny('analytics:manage'),
    canAnalyticsExport: featureOn('analytics') && hasAny('analytics:export'),
    // Extension store and install management
    canExtensionsRead:
      featureOn('extensions') &&
      hasAny(
        'extension:read',
        'extensions:read',
        'extension:manage',
        'extensions:manage',
        'ops:read',
        'ops:manage',
      ),
    canExtensionsManage:
      featureOn('extensions') &&
      hasAny('extension:write', 'extensions:write', 'extension:manage', 'extensions:manage'),
    // Permission-management permissions (aligned with the backend's RBAC keys)
    canPermissionManage: hasAny('roles:read', 'roles:manage', 'users:read', 'users:manage'),
    canRoleManage: hasAny('roles:read', 'roles:manage'),
    canUserManage: hasAny('users:read', 'users:manage'),
    canPermissionConfig: hasAny('system:config'),
  };
}
