# C-005 迁移方案：localStorage JWT → httpOnly Cookie 会话

日期：2026-12-15。状态：**方向已批准（2026-12-15 用户签核）**——迁 httpOnly
cookie，配套 CSRF 双提交与分阶段 Bearer 下线。

本页是 C-005 的实施蓝图，基于对现有登录/刷新/中间件/Web/Mobile 链路的代码阅读。

## 1. 现状代码事实

| 层           | 现状                                                                                                                                                                                                        | 位置                                                                                                                                                                                                     |
| ------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 登录         | `useRefresh=false`（默认）签发单个 **24h 旧 token**（`jwtutil.Sign`）；`useRefresh=true` 签发 **2h access + 7d 轮换 refresh**（`issueRefreshableLogin`）。刷新存储不可用时回退 24h 单 token。               | `internal/api/auth/auth_login.go:266`、`auth_refresh.go:66`、`jwtutil/token.go`                                                                                                                          |
| 刷新         | `POST /api/v1/auth/refresh` 从 JSON body 取 `refreshToken`，校验 `typ=refresh`、账号状态与 `token_version`，检测重放并吊销全族，轮换新 token。                                                              | `internal/api/auth/auth_refresh.go:117`                                                                                                                                                                  |
| 中间件       | `AuthMiddleware.Handle` 只收 `Authorization: Bearer`（query `?token=` 已在 AUD-044 移除），校验 `typ`、非空 `AdminID/Username`、`token_version`（30s 缓存）与 MFA 门。机器身份走 `X-Croupier-Agent-Token`。 | `internal/svc/service_context_auth.go:150-210`                                                                                                                                                           |
| 登出         | `AvatarDropdown` 只清 `localStorage`。更严重的是 `handler.go:79` 从未把 `c.GetString("username")` 填进 `LogoutRequest.Username`，导致登出**从未触发 `BumpTokenVersion`**——旧 token 登出后依然有效直到过期。 | `internal/api/auth/handler.go:78`、`auth_check.go:13`                                                                                                                                                    |
| OAuth / OIDC | `oauthCallback` 重定向到 `successURL?token=<JWT>`，token 会进浏览器历史、Referer 和访问日志。                                                                                                               | `internal/api/auth/handler.go:351`                                                                                                                                                                       |
| CORS         | 同时设置了 `Access-Control-Allow-Origin: *` 和 `Access-Control-Allow-Credentials: true`（浏览器会拒绝通配符携带凭据）。                                                                                     | `internal/middleware/gin_middleware.go:34`                                                                                                                                                               |
| Web          | 7 处读取 `localStorage.getItem('token')`，在 `requestErrorConfig` 与 `http.ts`（含 fetch-SSE）里发 `Bearer`。**完全没有接刷新逻辑**——24h token 用到死为止。                                                 | `web/src/requestErrorConfig.ts`、`services/core/http.ts`、`app.tsx`、`Login/index.tsx`、`AvatarDropdown.tsx`、`GameSelector`、`MessagesBell`、`games.ts`、`messages.ts`、`storage.ts`、`stores/scope.ts` |
| Mobile       | token 存在 `flutter_secure_storage`（iOS Keychain / Android EncryptedSharedPreferences），发 `Bearer`。原生应用没有 DOM/localStorage XSS 面。                                                               | `mobile/lib/core/storage/session_store.dart`、`core/api/api_client.dart`                                                                                                                                 |

## 2. 威胁模型与范围

- **范围内**：浏览器控制台（`web/`）。任何 XSS 都能读走 `localStorage` 里的 24h token；换成 `HttpOnly` cookie 后 JS 无法读取。
- **范围外（保持不变）**：Mobile（已是系统级加密存储 + Bearer）、Agent 机器身份（`X-Croupier-Agent-Token`）、外部事件 token、AUD-041 玩家支持 token（`X-Player-Support-Token`）。这些都不运行在浏览器 DOM 里，cookie 对它们没有安全增益。

## 3. Cookie 与 CSRF 契约

| Cookie             | 属性                                 | Path           | 生命周期                     | 用途                                       |
| ------------------ | ------------------------------------ | -------------- | ---------------------------- | ------------------------------------------ |
| `croupier_access`  | `HttpOnly; SameSite=Lax; Secure*`    | `/api`         | 2h（`AccessTokenTTL`）       | 管理端 access JWT                          |
| `croupier_refresh` | `HttpOnly; SameSite=Strict; Secure*` | `/api/v1/auth` | 7d 滚动（`RefreshTokenTTL`） | 一次性轮换 refresh token，只发给 `/auth/*` |
| `croupier_csrf`    | `SameSite=Lax; Secure*`（JS 可读）   | `/`            | 7d                           | 32 字节随机 CSRF 双提交 token              |

\* `Secure` 跟随 `server.mode` 或显式配置（生产/HTTPS 开启，本地 HTTP 开发关闭）。

- **Cookie 模式**：浏览器登录带 `useRefresh=true` 时，服务端设置三个 cookie，且 **JSON body 不再返回 `token`/`refreshToken`**。
- **CSRF 强制**：凡通过 `croupier_access` 认证且为写方法（`POST/PUT/PATCH/DELETE`）的请求，中间件要求 `X-CSRF-Token` 与 `croupier_csrf` 常量时间相等（并校验同源/允许来源）。带 `Authorization: Bearer` 的请求（Mobile、脚本）不用 cookie，跳过 CSRF 校验。
- **OAuth / OIDC**：回调直接设置三个 cookie，重定向到 `successURL` 时**不再拼 `?token=`**。

## 4. 实施步骤

### 第一阶段 —— 后端 Cookie + CSRF/CORS 加固（无表结构变更）

1. **新增 `internal/api/auth/cookie.go`**：cookie 名常量、`setAuthCookies`、`clearAuthCookies`、`readCSRFToken`、常量时间 CSRF 校验，以及 `cookieAuth` 上下文标记。
2. **`internal/api/auth/handler.go`**：
   - `Login`：客户端选择 cookie 模式（如 `X-Client-Kind: web` + `useRefresh=true`）时设置 cookie，并从 JSON body 剥离 token。
   - `Refresh`：body 为空时读取 `croupier_refresh`，轮换后重发两个认证 cookie。
   - `Logout`：**修复现有 bug**——从鉴权上下文绑定 `req.Username`（或通过 cookie 中的 access claims 吊销），吊销刷新族并清除三个 cookie。
   - `oauthCallback`：签发可刷新会话、设置 cookie，重定向到 `successURL` 且不携带 token。
3. **`internal/svc/service_context_auth.go`**：优先读 `Authorization: Bearer`（保持 Mobile/脚本/旧客户端可用），否则回退 `croupier_access`；cookie 认证时在 `mfaGate` 之前对写方法强制 CSRF。
4. **`internal/middleware/gin_middleware.go` + 配置**：用显式来源白名单（`security.corsOrigins`）替换通配符 CORS，仅对匹配来源回显并设置 `Allow-Credentials: true`。
5. **后端测试**（`internal/api/auth/cookie_test.go`、`internal/svc/service_context_auth_cookie_test.go`）：登录仅 cookie 返回、cookie 访问受保护路由、写请求无/错 CSRF 被拒、GET 豁免、Bearer 免 CSRF、cookie 刷新轮换、登出吊销并清 cookie、OAuth 回调无 `?token=`、CORS 拒绝未知来源。

### 第二阶段 —— Web 切换为 Cookie 会话

1. **新增 `web/src/services/core/session.ts`**：统一 `hasSession()`（内存标记 + 非敏感 `session_meta`，供 `GameSelector` / `MessagesBell` / `scope.ts` 判断是否调 `/profile`）、`getCsrfToken()`、`clearSession()` 与单飞（single-flight）`refreshSession()`。
2. **`web/src/services/core/http.ts` 与 `requestErrorConfig.ts`**：
   - 请求带 `credentials: 'include'`，写请求带 `X-CSRF-Token`，不再从 `localStorage` 附 `Authorization: Bearer`。
   - `games.ts`、`messages.ts`、`storage.ts`（下载/blob 调用）迁移到统一 cookie 会话路径。
   - 收到 401：若有 refresh cookie 且非认证入口，单飞调用 `POST /auth/refresh` 并重试一次；失败则 `clearSession()` 并跳转 `/user/login`。
3. **`web/src/pages/User/Login/index.tsx` 与 `AvatarDropdown.tsx`**：
   - 登录发送 `useRefresh: true` + `X-Client-Kind: web`，不再写 `localStorage.token`，并清除历史遗留的 `localStorage.token`（旧会话用户重新登录一次）。
   - `AvatarDropdown.loginOut` 调用 `POST /auth/logout` 后 `clearSession()` 并跳转。
   - `GameSelector`、`MessagesBell`、`stores/scope.ts` 中的 `Boolean(localStorage.getItem('token'))` 全部改为 `hasSession()`。
4. **Web 测试**：更新登录/登出/请求层测试，断言不写 `localStorage.token`、写请求带 `X-CSRF-Token` + `credentials: 'include'`、401 单飞刷新并重试、刷新失败清会话跳转。

### 第三阶段 —— Bearer 下线门（经过一个发布窗口后）

1. 新增 `security.cookieOnly`（第一、二阶段默认 `false`）：开启后管理面强制 cookie 会话，`Authorization: Bearer` 仅对配置的 CLI/agent 来源或显式豁免放行。
2. 记录切换日期；待 Mobile 也接入 `useRefresh: true`（单独立项跟进，不并入 C-005）后，移除控制台旧 24h 单 token 登录。

## 5. 验收矩阵

| #   | 场景                                  | 期望                                                    |
| --- | ------------------------------------- | ------------------------------------------------------- |
| C1  | 浏览器登录（`useRefresh=true`）       | 设置 3 个 cookie；JSON body 无 `token`/`refreshToken`   |
| C2  | 携带 `croupier_access` 访问受保护接口 | 无 `Authorization` 头也返回 200                         |
| C3  | cookie 写请求无/错 `X-CSRF-Token`     | 403 `csrf_failed`                                       |
| C4  | cookie 写请求带正确 `X-CSRF-Token`    | 200                                                     |
| C5  | Mobile / 脚本 `Authorization: Bearer` | 照常通过，不要求 CSRF                                   |
| C6  | access 过期 + refresh cookie 有效     | 单飞刷新轮换两个 cookie，原请求重试成功                 |
| C7  | refresh 重放                          | 全族吊销，cookie 清空，跳转登录                         |
| C8  | 登出                                  | `token_version` 自增（旧 access 立即 401），cookie 清空 |
| C9  | OAuth/OIDC 回调                       | 设置 cookie，重定向 URL 无 `?token=`                    |
| C10 | 未知 Origin 跨域请求                  | 无 CORS 放行头，浏览器拦截携带凭据的响应                |
