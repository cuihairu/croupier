# C-005 Migration Plan: localStorage JWT → httpOnly Cookie Session

Date: 2026-12-15. Status: **approved direction (owner sign-off 2026-12-15)** —
httpOnly cookie migration with CSRF double-submit and a staged Bearer sunset.

This page is the implementation blueprint for C-005, grounded in a code read
of the current login/refresh/middleware/Web/Mobile chain.

## 1. What the code does today

| Layer        | Current behavior                                                                                                                                                                                                                                     | Source                                                                                                                                                                                                   |
| ------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Login        | `useRefresh=false` (default) issues one **24h legacy token** (`jwtutil.Sign`); `useRefresh=true` issues a **2h access + 7d rotating refresh** pair (`issueRefreshableLogin`). If the refresh store is unavailable, falls back to the 24h token.      | `internal/api/auth/auth_login.go:266`, `auth_refresh.go:66`, `jwtutil/token.go`                                                                                                                          |
| Refresh      | `POST /api/v1/auth/refresh` takes `refreshToken` from the JSON body; verifies `typ=refresh`, account status and `token_version`; detects replay and revokes the whole family; rotates the token.                                                     | `internal/api/auth/auth_refresh.go:117`                                                                                                                                                                  |
| Middleware   | `AuthMiddleware.Handle` accepts **only** `Authorization: Bearer` (query `?token=` was removed under AUD-044), checks `typ`, non-empty `AdminID/Username`, `token_version` (30s cache) and the MFA gate. Machine tokens use `X-Croupier-Agent-Token`. | `internal/svc/service_context_auth.go:150-210`                                                                                                                                                           |
| Logout       | `AvatarDropdown` only clears `localStorage`. Worse, `handler.go:79` never copies `c.GetString("username")` into `LogoutRequest.Username`, so `BumpTokenVersion` **never runs** on logout — old tokens survive until expiry.                          | `internal/api/auth/handler.go:78`, `auth_check.go:13`                                                                                                                                                    |
| OAuth / OIDC | `oauthCallback` redirects to `successURL?token=<JWT>`, exposing the token in browser history, Referer and access logs.                                                                                                                               | `internal/api/auth/handler.go:351`                                                                                                                                                                       |
| CORS         | `Access-Control-Allow-Origin: *` together with `Access-Control-Allow-Credentials: true` (browsers reject the wildcard with credentials).                                                                                                             | `internal/middleware/gin_middleware.go:34`                                                                                                                                                               |
| Web          | Reads `localStorage.getItem('token')` in 7 places; sends `Bearer` on `requestErrorConfig` and `http.ts` (including fetch-SSE). **No refresh logic at all** — the 24h token is used until it dies.                                                    | `web/src/requestErrorConfig.ts`, `services/core/http.ts`, `app.tsx`, `Login/index.tsx`, `AvatarDropdown.tsx`, `GameSelector`, `MessagesBell`, `games.ts`, `messages.ts`, `storage.ts`, `stores/scope.ts` |
| Mobile       | Stores the token in `flutter_secure_storage` (iOS Keychain / Android EncryptedSharedPreferences) and sends `Bearer`. Native apps have no DOM/localStorage XSS.                                                                                       | `mobile/lib/core/storage/session_store.dart`, `core/api/api_client.dart`                                                                                                                                 |

## 2. Threat model and scope

- **In scope**: the browser console (`web/`), where any XSS can read the
  24h token from `localStorage`. Replacing the token with an `HttpOnly` cookie
  removes it from JavaScript reach.
- **Out of scope (unchanged)**: Mobile (already OS-encrypted storage + Bearer),
  agent machine tokens (`X-Croupier-Agent-Token`), external incident tokens,
  and the AUD-041 player-support token (`X-Player-Support-Token`). None of
  these run in a browser DOM, so cookies add no security benefit there.

## 3. Cookie and CSRF contract

| Cookie             | Flags                                    | Path           | Lifetime                       | Purpose                                                 |
| ------------------ | ---------------------------------------- | -------------- | ------------------------------ | ------------------------------------------------------- |
| `croupier_access`  | `HttpOnly; SameSite=Lax; Secure*`        | `/api`         | 2h (`AccessTokenTTL`)          | Admin access JWT                                        |
| `croupier_refresh` | `HttpOnly; SameSite=Strict; Secure*`     | `/api/v1/auth` | 7d rolling (`RefreshTokenTTL`) | One-time rotating refresh token, sent only to `/auth/*` |
| `croupier_csrf`    | `SameSite=Lax; Secure*` (readable by JS) | `/`            | 7d                             | 32-byte random CSRF double-submit token                 |

\* `Secure` follows `server.mode` / explicit config (enabled in production/HTTPS,
off for local plain-HTTP dev).

- **Cookie mode**: when the browser logs in with `useRefresh=true`, the server
  sets the three cookies and **omits `token`/`refreshToken` from the JSON body**.
- **CSRF enforcement**: when a request authenticates via `croupier_access` and
  uses a mutating method (`POST/PUT/PATCH/DELETE`), the middleware requires
  `X-CSRF-Token` to match `croupier_csrf` in constant time (plus same-origin /
  allowed-origin check). Requests carrying `Authorization: Bearer` (Mobile,
  scripts) do not use cookies and skip the CSRF check.
- **OAuth / OIDC**: the callback sets the three cookies directly and redirects
  to `successURL` **without** `?token=`.

## 4. Implementation steps

### Phase 1 — Backend cookie + CSRF/CORS hardening (no schema change)

1. **`internal/api/auth/cookie.go` (new)**: cookie names, `setAuthCookies`,
   `clearAuthCookies`, `readCSRFToken`, constant-time CSRF verification, and a
   `cookieAuth` context marker.
2. **`internal/api/auth/handler.go`**:
   - `Login`: when the client opts into cookie mode (e.g. `X-Client-Kind: web`
     - `useRefresh=true`), set cookies and strip tokens from the JSON body.
   - `Refresh`: accept an empty body by reading `croupier_refresh`, rotate,
     and re-issue both cookies.
   - `Logout`: **fix the existing bug** — bind `req.Username` from the auth
     context (or revoke via the cookie's access claims), revoke the refresh
     family, and clear all three cookies.
   - `oauthCallback`: issue a refreshable session, set cookies, and redirect
     to `successURL` with no token in the URL.
3. **`internal/svc/service_context_auth.go`**: read `Authorization: Bearer`
   first (keeps Mobile/scripts/legacy working), else fall back to
   `croupier_access`; when cookie-authenticated, enforce CSRF on mutating
   methods before `mfaGate`.
4. **`internal/middleware/gin_middleware.go` + config**: replace wildcard CORS
   with an explicit origin allowlist (`security.corsOrigins`), echoing only
   allowed origins and setting `Allow-Credentials: true` only for them.
5. **Backend tests** (`internal/api/auth/cookie_test.go`,
   `internal/svc/service_context_auth_cookie_test.go`): login cookie-only body,
   cookie auth on protected routes, CSRF required/rejected on mutations, GET
   exempt, Bearer bypasses CSRF, cookie refresh rotation, logout revokes and
   clears cookies, OAuth callback has no `?token=`, CORS rejects unknown origin.

### Phase 2 — Web cutover to cookie session

1. **`web/src/services/core/session.ts` (new)**: single source of truth for
   `hasSession()` (in-memory flag + non-sensitive `session_meta` marker so
   `GameSelector` / `MessagesBell` / `scope.ts` know whether to call `/profile`),
   `getCsrfToken()`, `clearSession()`, and a single-flight `refreshSession()`.
2. **`web/src/services/core/http.ts` & `requestErrorConfig.ts`**:
   - Send `credentials: 'include'` and `X-CSRF-Token` on mutating requests;
     stop attaching `Authorization: Bearer` from `localStorage`.
   - Migrate `games.ts`, `messages.ts`, `storage.ts` (download/blob calls) to
     the shared session/cookie path.
   - On 401: if a refresh cookie is present and the request is not an auth
     entry, run the single-flight `POST /auth/refresh` and retry once; on
     failure `clearSession()` and redirect to `/user/login`.
3. **`web/src/pages/User/Login/index.tsx` & `AvatarDropdown.tsx`**:
   - Login sends `useRefresh: true` + `X-Client-Kind: web`, never writes
     `localStorage.token`, and drops any stale `localStorage.token` left by
     previous releases (one-time re-login for pre-cookie sessions).
   - `AvatarDropdown.loginOut` calls `POST /auth/logout`, then `clearSession()`
     and redirects.
   - Replace the remaining `Boolean(localStorage.getItem('token'))` checks in
     `GameSelector`, `MessagesBell`, and `stores/scope.ts` with `hasSession()`.
4. **Web tests**: update login/logout/request-layer tests to assert no
   `localStorage.token` write, `X-CSRF-Token` + `credentials: 'include'` on
   mutations, single-flight refresh + retry on 401, and failed-refresh redirect.

### Phase 3 — Bearer sunset gate (after one release window)

1. Add `security.cookieOnly` (default `false` in Phase 1–2): when enabled,
   admin-plane requests must use cookie sessions; `Authorization: Bearer` is
   accepted only from configured CLI/agent sources or when explicitly opted out.
2. Document the cutover date and remove the legacy 24h single-token login for
   the console once Mobile also opts into `useRefresh: true` (tracked as a
   separate Mobile follow-up; not part of C-005).

## 5. Verification matrix

| #   | Scenario                                                  | Expected                                                              |
| --- | --------------------------------------------------------- | --------------------------------------------------------------------- |
| C1  | Browser login (`useRefresh=true`)                         | Sets 3 cookies; JSON body has no `token`/`refreshToken`               |
| C2  | Protected request with `croupier_access`                  | 200 without any `Authorization` header                                |
| C3  | Mutating cookie request without/with wrong `X-CSRF-Token` | 403 `csrf_failed`                                                     |
| C4  | Mutating cookie request with matching `X-CSRF-Token`      | 200                                                                   |
| C5  | Mobile / script `Authorization: Bearer`                   | Still accepted, no CSRF required                                      |
| C6  | Expired access token + valid refresh cookie               | Single-flight refresh rotates both cookies, original request succeeds |
| C7  | Refresh replay                                            | Whole family revoked, cookies cleared, redirect to login              |
| C8  | Logout                                                    | `token_version` bumped (old access token now 401), cookies cleared    |
| C9  | OAuth/OIDC callback                                       | Sets cookies; redirect URL contains no `?token=`                      |
| C10 | Cross-origin request with unknown Origin                  | CORS header absent; browser blocks credentialed response              |
