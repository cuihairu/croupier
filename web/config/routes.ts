/**
 * @name umi route configuration
 * @description Only the path, component, routes, redirect, wrappers, name, and icon options are supported
 * @param path  path supports only two kinds of placeholders: the dynamic-parameter form `:id`, and the `*` wildcard, which may only appear at the very end of the route string.
 * @param component The path of the React component rendered when the location matches the configured path. It can be an absolute path or a relative path; relative paths are resolved starting from src/pages.
 * @param routes Configures child routes, typically used when multiple paths need a layout component.
 * @param redirect Configures route redirection
 * @param wrappers Configures wrapper components for the route component; wrappers let you compose additional functionality into the current route component. For example, they can be used for route-level permission checks
 * @param name Configures the route title. By default it reads the menu.xxxx value from the i18n file menu.ts; for example, if name is set to login, the menu.login value in menu.ts is used as the title
 * @param icon Configures the route icon. Values follow https://ant.design/components/icon-cn; strip the style suffix and letter case. To use the icon <StepBackwardOutlined /> the value should be stepBackward or StepBackward; to use <UserOutlined /> the value should be user or User
 * @doc https://umijs.org/docs/guides/routes
 */
const functionManagementRoutes = [
  {
    path: '/functions',
    redirect: '/functions/catalog',
  },
  {
    path: '/functions/catalog',
    name: 'FunctionCatalog',
    access: 'canFunctionsRead',
    component: './Functions/Directory',
  },
  {
    path: '/functions/resource-catalog',
    name: 'ResourceCatalog',
    access: 'canResourcesRead',
    component: './ResourceCatalog',
    icon: 'database',
  },
  {
    path: '/functions/openapi-sources',
    name: 'OpenAPISources',
    access: 'canOpenAPISourcesRead',
    component: './OpenAPISources',
    icon: 'cloudUpload',
  },
  {
    // The legacy "resources/actions" page has been merged into the resource catalog (ResourceCatalog); the redirect is kept for bookmarks and old links.
    path: '/functions/resources',
    redirect: '/functions/resource-catalog',
  },
  {
    // The static segment ranks higher than /functions/:id (react-router ranked matching),
    // so it is not intercepted by the function-detail dynamic route.
    path: '/functions/component-templates',
    name: 'ComponentTemplates',
    access: 'canPageRead',
    component: './PageStudio/ComponentTemplates',
    icon: 'appstore',
  },
  {
    path: '/functions/pages',
    name: 'PageStudio',
    access: 'canPageRead',
    component: './PageStudio',
    icon: 'layout',
  },
  {
    // Menu management: the console navigation menu (menu_items) is maintained independently, replacing the PageSpec.category classification.
    path: '/functions/menus',
    name: 'MenuManagement',
    access: 'canMenuRead',
    component: './MenuManagement',
    icon: 'menu',
  },
  {
    path: '/functions/pages/composite-editor',
    name: 'CompositeEditor',
    access: 'canPageRead',
    component: './PageStudio/CompositeEditor',
    hideInMenu: true,
  },
  {
    path: '/functions/invoke',
    name: 'FunctionInvoke',
    access: 'canFunctionsRead',
    component: './Functions/Invoke',
    hideInMenu: true,
  },
  {
    path: '/functions/instances',
    name: 'FunctionInstances',
    access: 'canFunctionsRead',
    component: './Functions/Instances',
    icon: 'cluster',
  },
  {
    // SDK version distribution: online provider instances aggregated by SDK language/version (F: sdk-stats)
    path: '/functions/sdk-distribution',
    name: 'SdkDistribution',
    access: 'canFunctionsRead',
    component: './Functions/SdkDistribution',
    icon: 'cluster',
  },
  {
    // Execution audit trail (admin audit view): full execution records filterable by user/function/time.
    // It belongs to function-domain observability (who called which function), so it lives under the functions-and-pages menu rather than Ops.
    path: '/functions/execution-logs',
    name: 'ExecutionLogs',
    access: 'canAuditRead',
    component: './Functions/ExecutionLogs',
    icon: 'fileSearch',
  },
  {
    path: '/functions/warnings',
    name: 'FunctionWarnings',
    access: 'canFunctionsRead',
    component: './Functions/Warnings',
    icon: 'warning',
  },
  {
    path: '/functions/assignments',
    name: 'FunctionAssignments',
    access: 'canAssignmentsRead',
    component: './Assignments',
    icon: 'safety',
  },
  {
    path: '/functions/proposals',
    access: 'canPageRead',
    component: './Proposals',
    hideInMenu: true,
  },
  {
    path: '/functions/:id',
    name: 'FunctionDetail',
    access: 'canFunctionsRead',
    component: './Functions/Detail',
    hideInMenu: true,
  },
];

export default [
  // ==================== Approval center ====================
  // High-frequency to-do entry: two-person-rule approvals for function invocation and page publishing (separate from static configuration).
  {
    path: '/approvals',
    name: 'Approvals',
    icon: 'audit',
    access: 'canAuditRead',
    component: './Approvals',
  },

  // ==================== Platform configuration ====================
  // #9 Menu flattening: in the former "System management → Foundation config → subpage" three-level
  // hierarchy, foundation config was the only visible group (extensions hidden), and a group with a
  // single submenu does not roll up a level — so subpages hang directly under system management;
  // the legacy /system/foundation/* paths keep redirects for bookmarks.
  {
    path: '/system',
    name: 'SystemConfig',
    icon: 'control',
    access: 'canSystemConfigRead',
    routes: [
      {
        path: '/system',
        redirect: '/system/environments',
      },
      {
        // Standalone game management page: create/edit are pages rather than modals; the games:write
        // permission is separate from environment management (games:manage). The environments page only manages environments.
        path: '/system/games',
        name: 'GamesManage',
        access: 'canGamesRead',
        component: './GamesManage',
      },
      {
        path: '/system/games/new',
        component: './GamesManage/Create',
        hideInMenu: true,
      },
      {
        path: '/system/games/:id/edit',
        component: './GamesManage/Edit',
        hideInMenu: true,
      },
      {
        path: '/system/environments',
        name: 'GameEnvironments',
        access: 'canGamesRead',
        component: './GamesEnvs',
      },
      {
        // The terms dictionary is the generation-time data source for Console display copy (not an ops health config),
        // so it belongs to system management.
        path: '/system/terms',
        name: 'Terms',
        access: 'canSystemConfigRead',
        component: './Ops/Terms',
      },
      {
        path: '/system/site',
        name: 'SiteSettings',
        access: 'canSystemConfigRead',
        component: './System/SiteSettings',
      },
      {
        // The sampling/tracking whitelist is configuration (agents filter analytics events by it),
        // not an ops observability page: it belongs under system configuration.
        path: '/system/analytics-filters',
        name: 'AnalyticsFilters',
        access: 'canSystemConfigRead',
        component: './Ops/AnalyticsFilters',
      },
      {
        path: '/system/foundation',
        redirect: '/system/environments',
        hideInMenu: true,
      },
      {
        path: '/system/foundation/environments',
        redirect: '/system/environments',
        hideInMenu: true,
      },
      {
        path: '/system/foundation/terms',
        redirect: '/system/terms',
        hideInMenu: true,
      },
      {
        path: '/system/foundation/site',
        redirect: '/system/site',
        hideInMenu: true,
      },
      {
        path: '/system/foundation/analytics-filters',
        redirect: '/system/analytics-filters',
        hideInMenu: true,
      },
      {
        path: '/system/extensions',
        name: 'Extensions',
        access: 'canExtensionsRead',
        // Work in progress: the menu entry is hidden for now (direct URL still works); it will be opened once the feature is complete
        hideInMenu: true,
        routes: [
          {
            path: '/system/extensions/store',
            name: 'ExtensionsStore',
            access: 'canExtensionsRead',
            component: './Extensions/Store',
          },
          {
            path: '/system/extensions/installations',
            name: 'ExtensionsInstallations',
            access: 'canExtensionsRead',
            component: './Extensions/Installations',
          },
          {
            path: '/system/extensions/agent-sync',
            name: 'ExtensionsAgentSync',
            access: 'canExtensionsRead',
            component: './Extensions/AgentSync',
          },
        ],
      },
    ],
  },
  {
    path: '/functions',
    name: 'FunctionsAndPages',
    icon: 'function',
    access: 'canFunctionsAndPagesRead',
    routes: functionManagementRoutes,
  },
  {
    path: '/console',
    name: 'ControlConsole',
    icon: 'appstore',
    access: 'canConsoleRead',
    hideInMenu: false,
    routes: [
      {
        path: '/console',
        redirect: '/console/home',
      },
      {
        path: '/console/home',
        name: 'ConsoleHome',
        access: 'canConsoleRead',
        component: './Console',
        hideInMenu: true,
      },
      {
        path: '/console/templates/player-manage',
        name: 'PlayerManageTemplate',
        access: 'canConsoleRead',
        component: './Console/TemplatePlayerManage',
        hideInMenu: true,
      },
      {
        path: '/console/templates/mail-compensation',
        name: 'MailCompensationTemplate',
        access: 'canConsoleRead',
        component: './Console/TemplateGameOps',
        hideInMenu: true,
      },
      {
        path: '/console/templates/ban-management',
        name: 'BanManagementTemplate',
        access: 'canConsoleRead',
        component: './Console/TemplateGameOps',
        hideInMenu: true,
      },
      {
        path: '/console/templates/order-review',
        name: 'OrderReviewTemplate',
        access: 'canConsoleRead',
        component: './Console/TemplateGameOps',
        hideInMenu: true,
      },
      {
        path: '/console/templates/activity-config',
        name: 'ActivityConfigTemplate',
        access: 'canConsoleRead',
        component: './Console/TemplateGameOps',
        hideInMenu: true,
      },
      {
        path: '/console/:categoryKey/:pageKey',
        name: 'ConsolePage',
        access: 'canConsoleRead',
        component: './Console/Page',
        hideInMenu: true,
      },
      {
        path: '/console/:categoryKey',
        name: 'ConsoleCategory',
        access: 'canConsoleRead',
        component: './Console',
        hideInMenu: true,
      },
    ],
  },
  {
    path: '/analytics',
    name: 'Analytics',
    icon: 'areaChart',
    access: 'canAnalyticsRead',
    routes: [
      { path: '/analytics', redirect: '/analytics/realtime' },
      {
        path: '/analytics/realtime',
        name: 'Realtime',
        access: 'canAnalyticsRead',
        component: './Analytics/Realtime',
      },
      {
        path: '/analytics/overview',
        name: 'Overview',
        access: 'canAnalyticsRead',
        component: './Analytics/Overview',
      },
      {
        path: '/analytics/retention',
        name: 'Retention',
        access: 'canAnalyticsRead',
        component: './Analytics/Retention',
      },
      {
        path: '/analytics/behavior',
        name: 'Behavior',
        access: 'canAnalyticsRead',
        component: './Analytics/Behavior',
      },
      {
        path: '/analytics/payments',
        name: 'Payments',
        access: 'canAnalyticsRead',
        component: './Analytics/Payments',
      },
      {
        path: '/analytics/levels',
        name: 'Levels',
        access: 'canAnalyticsRead',
        component: './Analytics/Levels',
      },
      {
        path: '/analytics/invocations',
        name: 'Invocations',
        access: 'canAnalyticsRead',
        component: './Analytics/Invocations',
      },
      {
        path: '/analytics/warehouse',
        name: 'Warehouse',
        access: 'canAnalyticsRead',
        component: './Analytics/Warehouse',
      },
    ],
  },
  // Dev (R&D collaboration: bug tracking / task scheduling)
  {
    path: '/dev',
    name: 'Dev',
    icon: 'project',
    access: 'canDevRead',
    routes: [
      { path: '/dev', redirect: '/dev/bugs' },
      {
        path: '/dev/bugs',
        name: 'Bugs',
        access: 'canDevRead',
        component: './Dev/Bugs',
      },
      {
        path: '/dev/tools',
        name: 'DevTools',
        access: 'canDevRead',
        component: './Dev/Tools',
      },
      {
        path: '/dev/releases',
        name: 'Releases',
        access: 'canDevRead',
        component: './Dev/Releases',
      },
      {
        // External CI/CD integration (pluggable providers) + packaging records (#58)
        path: '/dev/cicd',
        name: 'Cicd',
        access: 'canDevRead',
        component: './Dev/Cicd',
      },
      {
        // Online Excel editor: authoring entry for game business value sheets (items/activities/numbers),
        // compiled into ConfigVersion.
        path: '/dev/excel-config',
        name: 'ExcelConfig',
        access: 'canDevRead',
        component: './System/ExcelConfig',
      },
      {
        // Game business configuration (ConfigVersion versioned) management: schema/diff/version history,
        // forming an authoring → versioning pipeline together with the Excel editor.
        path: '/dev/configs',
        name: 'Configs',
        access: 'canDevRead',
        component: './Operations/Configs',
      },
      {
        // Online config browser: read-only browsing of each config center (git/redis/nacos/db/croupier)
        // plus emergency editing of writable sources. The platform does not participate in each project's config workflow.
        path: '/dev/config-explorer',
        name: 'ConfigExplorer',
        access: 'canDevRead',
        component: './Dev/ConfigExplorer',
      },
      {
        path: '/dev/hotpatches',
        name: 'Hotpatches',
        access: 'canDevManage',
        component: './Dev/Hotpatches',
      },
      {
        path: '/dev/traces',
        name: 'Traces',
        access: 'canDevRead',
        component: './Telemetry/Traces',
      },
    ],
  },
  // Ops (operations)
  {
    path: '/ops',
    name: 'Ops',
    icon: 'tool',
    access: 'canOpsRead',
    routes: [
      { path: '/ops', redirect: '/ops/dashboard' },
      {
        path: '/ops/servers',
        redirect: '/ops/nodes',
        hideInMenu: true,
      },
      {
        path: '/ops/dashboard',
        name: 'Dashboard',
        access: 'canOpsRead',
        component: './Ops/Dashboard',
      },
      { path: '/ops/nodes', name: 'Nodes', access: 'canOpsRead', component: './Ops/Nodes' },
      {
        path: '/ops/cost',
        name: 'Cost',
        access: 'canOpsManage',
        component: './Ops/Cost',
      },
      {
        path: '/ops/agents/sidecar',
        name: 'SidecarAgents',
        access: 'canOpsRead',
        component: './Ops/Agents/sidecar',
      },
      {
        path: '/ops/agents/devops',
        name: 'DevopsAgents',
        access: 'canOpsRead',
        component: './Ops/Agents/devops',
      },
      {
        path: '/ops/agents/capture',
        name: 'CaptureAgents',
        access: 'canOpsRead',
        component: './Ops/Agents/capture',
      },
      {
        path: '/ops/agents/synthetics',
        name: 'SyntheticsAgents',
        access: 'canOpsRead',
        component: './Ops/Agents/synthetics',
      },
      {
        // LB monitoring (the pipeline uses open source: haproxy exporter → prometheus → platform-native rendering;
        // docs/operations/load-balancing.md "LB monitoring")
        path: '/ops/lb',
        name: 'LBMonitor',
        access: 'canOpsRead',
        component: './Ops/LBMonitor',
      },
      {
        // Server multi-instance member topology (online/offline/agent distribution)
        path: '/ops/cluster',
        name: 'Cluster',
        access: 'canOpsRead',
        component: './Ops/Cluster',
      },
      { path: '/ops/jobs', name: 'Jobs', access: 'canOpsRead', component: './Ops/Jobs' },

      {
        // capture-agent gate-rule panel delivery (config_versions capture.gates;
        // capture-agent pulls it via the upstream channel for hot effect; profile §6/§8.5)
        path: '/ops/capture',
        name: 'Capture',
        access: 'canOpsRead',
        component: './Ops/Capture',
      },

      {
        // Cron scheduled job management (/api/v1/schedules)
        path: '/ops/schedules',
        name: 'Schedules',
        access: 'canOpsManage',
        component: './Ops/Schedules',
      },
      {
        // Incident registration (docs/design/incident-reports.md §8)
        path: '/ops/incidents',
        name: 'Incidents',
        access: 'canOpsRead',
        component: './Ops/Incidents',
      },
      {
        // Incident reports (week/month/quarter/year + three-column comparison + trend/leaderboard/owner reports)
        path: '/ops/incident-reports',
        name: 'IncidentReports',
        access: 'canOpsRead',
        component: './Ops/IncidentReports',
      },
      {
        // Incident category settings (six functional-domain categories + uncategorized; leader/subcategory whitelist/visibility scope)
        path: '/ops/incident-categories',
        name: 'IncidentCategories',
        access: 'canOpsManage',
        component: './Ops/IncidentCategories',
      },
      {
        path: '/ops/rate-limits',
        name: 'RateLimits',
        access: 'canOpsManage',
        component: './Ops/RateLimits',
      },
      {
        path: '/ops/backups',
        name: 'Backups',
        access: 'canOpsManage',
        component: './Ops/Backups',
      },
      {
        path: '/ops/certificates',
        name: 'Certificates',
        access: 'canOpsManage',
        component: './Ops/Certificates',
      },
      {
        path: '/ops/notifications',
        name: 'Notifications',
        access: 'canOpsManage',
        component: './Ops/Notifications',
      },
      {
        // Legacy path redirect: sampling configuration has moved to system configuration (/system/analytics-filters)
        path: '/ops/analytics-filters',
        redirect: '/system/analytics-filters',
      },
    ],
  },
  // Risk control (CDC platformization batch phase 4; docs/design/risk-control-panel-design.md §6)
  // Top-level categories land with the first real page; no placeholder pages are created (routes-resolution precedent).
  {
    path: '/risk',
    name: 'Risk',
    icon: 'securityScan',
    access: 'canOpsRead',
    routes: [
      { path: '/risk', redirect: '/risk/strategies' },
      {
        // Risk strategy page: gate-rule version history (config_versions capture.gates) +
        // desired/applied effect reconciliation + rollback (re-publish a historical version's content as a new version)
        path: '/risk/strategies',
        name: 'RiskStrategies',
        access: 'canOpsRead',
        component: './Risk/Strategies',
      },
      {
        // Alert center: moved from /ops into the risk-control category (risk-control-panel-design.md §6, item 5);
        // the data plane is unchanged; the legacy /ops/alerts path keeps a hidden redirect for bookmarks
        path: '/risk/alerts',
        name: 'Alerts',
        access: 'canOpsRead',
        component: './Ops/Alerts',
      },
    ],
  },
  {
    path: '/user',
    layout: false,
    routes: [
      {
        name: 'login',
        path: '/user/login',
        component: './User/Login',
      },
      {
        // Email verification result page (#51c batch 2): verification email links point here
        name: 'verifyEmail',
        path: '/user/verify-email',
        component: './User/VerifyEmail',
      },
    ],
  },
  {
    path: '/account',
    redirect: '/admin/account/center',
  },
  {
    path: '/account/center',
    redirect: '/admin/account/center',
  },
  {
    path: '/account/settings',
    redirect: '/admin/account/center?tab=security',
  },
  {
    path: '/account/messages',
    redirect: '/admin/account/messages',
  },
  {
    path: '/operations/extensions/store',
    redirect: '/system/extensions/store',
  },
  {
    path: '/operations/extensions/installations',
    redirect: '/system/extensions/installations',
  },
  {
    path: '/operations/extensions/agent-sync',
    redirect: '/system/extensions/agent-sync',
  },
  {
    path: '/analytics/attribution',
    redirect: '/analytics/overview',
    hideInMenu: true,
  },
  {
    path: '/analytics/segments',
    redirect: '/analytics/behavior',
    hideInMenu: true,
  },
  {
    path: '/ops/telemetry/traces',
    redirect: '/dev/traces',
    hideInMenu: true,
  },
  {
    path: '/ops/services',
    redirect: '/ops/nodes',
    hideInMenu: true,
  },
  {
    path: '/ops/registry',
    redirect: '/ops/nodes',
    hideInMenu: true,
  },
  {
    path: '/ops/health',
    redirect: '/ops/nodes',
    hideInMenu: true,
  },
  {
    path: '/ops/mq',
    redirect: '/ops/jobs',
    hideInMenu: true,
  },
  {
    path: '/ops/maintenance',
    redirect: '/risk/alerts',
    hideInMenu: true,
  },
  {
    // Legacy alert-center path (moved into the risk-control category); kept for bookmarks
    path: '/ops/alerts',
    redirect: '/risk/alerts',
    hideInMenu: true,
  },
  {
    path: '/system/component-management',
    redirect: '/functions/catalog',
    hideInMenu: true,
  },
  {
    path: '/support',
    name: 'Support',
    icon: 'customerService',
    access: 'canSupportRead',
    routes: [
      { path: '/support', redirect: '/support/tickets' },
      {
        path: '/support/tickets',
        name: 'Tickets',
        access: 'canSupportRead',
        component: './Support/Tickets',
      },
      {
        path: '/support/tickets/:id',
        name: 'TicketDetail',
        access: 'canSupportRead',
        component: './Support/Tickets/Detail',
        hideInMenu: true,
      },
      {
        path: '/support/faq',
        name: 'FAQ',
        access: 'canSupportRead',
        component: './Support/FAQ',
      },
      {
        // Bug tracking has moved to the "Dev" domain (/dev/bugs); the legacy path keeps a redirect
        path: '/support/bugs',
        redirect: '/dev/bugs',
        hideInMenu: true,
      },
      {
        path: '/support/feedback',
        name: 'Feedback',
        access: 'canSupportRead',
        component: './Support/Feedback',
      },
    ],
  },
  {
    path: '/admin',
    name: 'AccessControl',
    icon: 'team',
    routes: [
      {
        path: '/admin',
        redirect: '/admin/permissions',
      },
      {
        // #8 The account center no longer splits into "Profile / Notifications": the profile page
        // already has a messages tab (inbox); publishing/broadcasting is a separate admin action
        // (/admin/announcements, admin-only), which is not the same thing as inbox notifications (BUG-021/026 separated).
        path: '/admin/account/center',
        name: 'UserAccount',
        icon: 'user',
        component: './Profile',
      },
      {
        path: '/admin/account',
        redirect: '/admin/account/center',
      },
      {
        path: '/admin/account/settings',
        redirect: '/admin/account/center?tab=security',
      },
      {
        // Legacy "Notifications" menu item: semantically equivalent to the in-page tab; only the path redirect is kept.
        path: '/admin/account/messages',
        redirect: '/admin/account/center?tab=notifications',
      },
      // Back-office user management (mirrors Security pages for convenience)
      {
        path: '/admin/permissions',
        name: 'Permissions',
        access: 'canPermissionManage',
        routes: [
          { path: '/admin/permissions', redirect: '/admin/permissions/users' },
          {
            path: '/admin/permissions/users',
            name: 'Users',
            access: 'canUserManage',
            component: './Permissions/UsersV2',
          },
          {
            path: '/admin/permissions/roles',
            name: 'Roles',
            access: 'canRoleManage',
            component: './Permissions/RolesV2',
          },
          {
            path: '/admin/permissions/config',
            name: 'Config',
            access: 'canPermissionConfig',
            component: './Permissions/Config',
          },
        ],
      },
      // Login logs shortcut page (wraps Audit with preset kind=login)
      {
        path: '/admin/login-logs',
        name: 'LoginLogs',
        access: 'canAuditRead',
        component: './Admin/LoginLogs',
      },
      // System announcements / broadcasting (admin-only).
      //
      // The broadcast entry used to sit at the top of the **profile** page's notifications tab
      // (NotificationsTab's primary button + BroadcastModal), but the profile page is available to
      // every user — both over-privileged and semantically misplaced (docs/BUGS.md BUG-021). The backend
      // /api/v1/admin/announcements has always existed without a frontend entry, leaving the announcement
      // feature unusable; this page is its proper landing surface.
      // The permission uses canAdmin, consistent with the backend admin route group's auth policy.
      {
        path: '/admin/announcements',
        name: 'Announcements',
        access: 'canAdmin',
        icon: 'notification',
        component: './Admin/Announcements',
      },
      {
        path: '/admin/operation-logs',
        name: 'OperationLogs',
        access: 'canAuditRead',
        component: './Admin/OperationLogs',
      },
    ],
  },
  {
    path: '/',
    component: './LandingRedirect',
  },
  {
    path: '/403',
    layout: false,
    component: './403',
  },
  {
    path: '*',
    layout: false,
    component: './404',
  },
];
