/// The scoped API prefix list -- ported from the web's `services/core/scope.ts`
/// SCOPED_API_PREFIXES (backend route groups mounted on GameDBMiddleware).
///
/// Requests hitting a prefix get `X-Game-ID` / `X-Env` injected by the interceptor (see api_client).
/// The mobile app consumes only the domains of design §3.1, but the list is ported in full, same source as the web:
/// when the backend mounts a new domain into the scoped group, one place changes.
library;

const List<String> kScopedApiPrefixes = [
  '/api/v1/analytics',
  // #45: announcements filtered by the top-bar game
  '/api/v1/announcements',
  '/api/v1/approvals',
  '/api/v1/assignments',
  '/api/v1/configs',
  '/api/v1/console',
  '/api/v1/feedback',
  '/api/v1/function-calls',
  '/api/v1/functions',
  '/api/v1/metadata',
  '/api/v1/menus',
  '/api/v1/openapi',
  '/api/v1/ops',
  '/api/v1/pages',
  '/api/v1/players',
  // #38 audit: backend scoped groups always carry the headers explicitly, not relying on the middleware's "persisted scope fallback"
  '/api/v1/proposals',
  '/api/v1/versioning',
  '/api/v1/execution-logs',
  '/api/v1/schedules',
  '/api/v1/config-explorer',
  '/api/v1/providers/sdk-stats',
  '/api/v1/resource-catalog',
  '/api/v1/resources',
  '/api/v1/tasks',
  // #21: tickets moved into the backend scoped group
  '/api/v1/tickets',
];

/// Whether the path hits the scoped group: exact equality or a `prefix + '/'` start.
/// Same semantics as the web's `needsResolvedScope` -- `/api/v1/opsfoo` must not match by mistake
/// `/api/v1/ops`。
bool isScopedApiPath(String path) {
  for (final prefix in kScopedApiPrefixes) {
    if (path == prefix || path.startsWith('$prefix/')) {
      return true;
    }
  }
  return false;
}
