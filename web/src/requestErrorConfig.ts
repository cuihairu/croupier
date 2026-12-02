import type { RequestOptions } from '@@/plugin-request/request';
import type { RequestConfig } from '@umijs/max';
import { getIntl, history } from '@umijs/max';
import { createElement } from 'react';
// Use App.useApp() instances (see app.tsx) to avoid AntD static message warnings
import { getMessage, getNotification } from './utils/antdApp';
import { normalizeApiUrl, API_V1_PREFIX } from './utils/api';
import { extractErrorDetails } from './utils/errors';
import { getScopeHeaders, needsResolvedScope, waitForResolvedScope } from './services/core/scope';
import { setScope } from './stores/scope';
import type { JSONValue } from '@/types/dashboard';

// Defer message/notification to avoid calling during render (React 18 concurrent mode)
function defer(fn: () => void) {
  try {
    setTimeout(fn, 0);
  } catch {
    /* no-op */
  }
}
function msgError(text: string) {
  const api = getMessage();
  if (api) defer(() => api.error(text));
}
function msgWarn(text: string) {
  const api = getMessage();
  if (api) defer(() => api.warning(text));
}
function notiOpen(message: string | number | undefined, description?: string) {
  const api = getNotification();
  if (api) defer(() => api.open({ message: String(message ?? ''), description }));
}

function notiError(title: string, details: Array<{ field: string; message: string }>) {
  const api = getNotification();
  if (!api) return false;
  const items = details
    .slice(0, 20)
    .map((d, i) =>
      createElement(
        'li',
        { key: `${d.field}-${i}` },
        d.field ? createElement('code', null, d.field, ': ') : null,
        d.message,
      ),
    );
  if (details.length > 20) {
    items.push(
      createElement(
        'li',
        { key: 'more' },
        getIntl().formatMessage(
          { id: 'app.request.error.moreDetails', defaultMessage: '…以及另外 {count} 条' },
          { count: details.length - 20 },
        ),
      ),
    );
  }
  const list = createElement(
    'ul',
    { style: { margin: 0, paddingLeft: 18, maxHeight: 240, overflowY: 'auto' } },
    items,
  );
  defer(() => {
    // duration 0 = do not auto-close; the user needs to read the structured details one by one
    api.error({ message: title, description: list, duration: 0 });
  });
  return true;
}

type RestErrorPayload = {
  error?: string;
  message?: string;
  details?: Record<string, JSONValue>;
};

function resolveRestMessage(payload: RestErrorPayload | undefined, status?: number): string {
  const intl = getIntl();
  const code = String(payload?.error || '')
    .trim()
    .toLowerCase();
  const rawMessage = String(payload?.message || '').trim();
  // key is the backend stable error code (enum contract), value is the display copy
  const codeMessages: Record<string, string> = {
    unauthorized: intl.formatMessage({
      id: 'app.request.error.unauthorized',
      defaultMessage: '未授权',
    }),
    forbidden: intl.formatMessage({ id: 'app.request.error.forbidden', defaultMessage: '无权限' }),
    bad_request: intl.formatMessage({
      id: 'app.request.error.invalidParams',
      defaultMessage: '请求参数无效',
    }),
    validation_failed: intl.formatMessage({
      id: 'app.request.error.invalidParams',
      defaultMessage: '请求参数无效',
    }),
    internal_error: intl.formatMessage({
      id: 'app.request.error.internalError',
      defaultMessage: '服务器内部错误',
    }),
    not_found: intl.formatMessage({
      id: 'app.request.error.notFound',
      defaultMessage: '资源不存在',
    }),
    // backend stable code is service_unavailable (HTTP 503); no reachable agent / forwarding
    // exhaustion all fall here - keep the key aligned with the backend code, otherwise 503 always lands on the default copy
    service_unavailable: intl.formatMessage({
      id: 'app.request.error.unavailable',
      defaultMessage: '服务不可用',
    }),
    conflict: intl.formatMessage({
      id: 'app.request.error.conflict',
      defaultMessage: '资源冲突',
    }),
    rate_limited: intl.formatMessage({
      id: 'app.request.error.rateLimited',
      defaultMessage: '请求过于频繁',
    }),
    method_not_allowed: intl.formatMessage({
      id: 'app.request.error.methodNotAllowed',
      defaultMessage: '方法不被允许',
    }),
    not_implemented: intl.formatMessage({
      id: 'app.request.error.notImplemented',
      defaultMessage: '未实现',
    }),
    bad_gateway: intl.formatMessage({
      id: 'app.request.error.badGateway',
      defaultMessage: '上游服务错误',
    }),
    request_too_large: intl.formatMessage({
      id: 'app.request.error.requestTooLarge',
      defaultMessage: '请求体过大',
    }),
  };
  const fallbackByStatus: Record<number, string> = {
    400: intl.formatMessage({
      id: 'app.request.error.invalidParams',
      defaultMessage: '请求参数无效',
    }),
    401: intl.formatMessage({ id: 'app.request.error.unauthorized', defaultMessage: '未授权' }),
    403: intl.formatMessage({ id: 'app.request.error.forbidden', defaultMessage: '无权限' }),
    404: intl.formatMessage({
      id: 'app.request.error.notFound',
      defaultMessage: '资源不存在',
    }),
    409: intl.formatMessage({ id: 'app.request.error.conflict', defaultMessage: '资源冲突' }),
    422: intl.formatMessage({
      id: 'app.request.error.unprocessable',
      defaultMessage: '请求语义无效',
    }),
    500: intl.formatMessage({
      id: 'app.request.error.internalError',
      defaultMessage: '服务器内部错误',
    }),
    503: intl.formatMessage({
      id: 'app.request.error.unavailable',
      defaultMessage: '服务不可用',
    }),
  };
  if (rawMessage) return rawMessage;
  if (code && codeMessages[code]) return codeMessages[code];
  if (status && fallbackByStatus[status]) return fallbackByStatus[status];
  return getIntl().formatMessage({ id: 'app.request.error.default', defaultMessage: '请求失败' });
}

/** Session/scope level errors: clear the invalid scope so GameSelector re-selects, clear the stale token
 * and jump to login. Such errors must go through global handling even when the request carries skipErrorHandler -
 * only remaining errors are left for caller-side local feedback (the executor renders in-page, no global toast/redirect). */
function handleSessionOrScopeError(error: unknown): boolean {
  const reqError = error as RequestError;
  const rawUrl: string | undefined = reqError?.response?.config?.url || reqError?.request?.url;
  const url = normalizeApiUrl(rawUrl);
  const status: number | undefined = reqError?.response?.status;
  const payload = reqError?.response?.data as RestErrorPayload | undefined;
  const errorCode = String(payload?.error || '')
    .trim()
    .toLowerCase();

  // Auth entry endpoints (login / register / email verification) carry skipErrorHandler themselves, and each page
  // manages its own error display (e.g. 401+mfa_required shows the one-time code); they must not be hijacked by the
  // global clear-token redirect - skip session/scope handling and hand everything to the caller's catch.
  if (
    url &&
    (url.includes(`${API_V1_PREFIX}/auth/login`) ||
      url.includes(`${API_V1_PREFIX}/auth/register`) ||
      url.includes(`${API_V1_PREFIX}/auth/verify-email`) ||
      url.includes(`${API_V1_PREFIX}/auth/resend-verification`))
  ) {
    return false;
  }

  // Scope-related 403: clear the invalid scope so GameSelector re-selects
  if (
    status === 403 &&
    (errorCode === 'scope_not_authorized' ||
      errorCode === 'invalid_game_scope' ||
      errorCode === 'scope_required')
  ) {
    setScope({ gameId: undefined, env: undefined }, { persist: true, emit: true });
    msgWarn(
      getIntl().formatMessage({
        id: 'app.request.error.invalidScope',
        defaultMessage: '当前选择的游戏环境无效，请重新选择',
      }),
    );
    return true;
  }

  // token expired: redirect to login
  if (status === 401 && url) {
    try {
      localStorage.removeItem('token');
    } catch {}
    if (
      url.includes(`${API_V1_PREFIX}/profile`) ||
      url.includes(`${API_V1_PREFIX}/users/current`) ||
      url.includes(`${API_V1_PREFIX}/messages`)
    ) {
      // expected 401 (boot/login profile + messages): redirect silently
      history.push('/user/login');
    } else {
      msgWarn(resolveRestMessage(payload, status));
      history.push('/user/login');
    }
    return true;
  }

  if (status === 401 && errorCode === 'unauthorized') {
    try {
      localStorage.removeItem('token');
    } catch {}
    history.push('/user/login');
    return true;
  }

  return false;
}

/**
 * @name Error handling
 * pro's built-in error handling; make your own changes here
 * @doc https://umijs.org/docs/max/request#%E9%85%8D%E7%BD%AE
 */
interface ErrorHandlerOptions {
  skipErrorHandler?: boolean;
  [key: string]: string | number | boolean | undefined;
}

interface RequestError extends Error {
  response?: {
    status?: number;
    config?: { url?: string };
    data?: RestErrorPayload;
  };
  request?: {
    url?: string;
  };
  info?: {
    errorMessage?: string;
    errorCode?: string;
    showType?: number;
  };
}

export const errorConfig: RequestConfig = {
  // Error handling: umi@3's error handling scheme.
  errorConfig: {
    // Error reception and handling
    errorHandler: (error: Error, opts: ErrorHandlerOptions) => {
      if (opts?.skipErrorHandler) {
        // Session/scope level errors must still go through global handling (clear scope for re-selection, clear token to login),
        // remaining errors are left for caller-side local feedback; after handling, re-throw the original error for in-page catch to render.
        handleSessionOrScopeError(error);
        throw error;
      }
      const reqError = error as RequestError;
      const rawUrl: string | undefined = reqError?.response?.config?.url || reqError?.request?.url;
      const url = normalizeApiUrl(rawUrl);
      const status: number | undefined = reqError?.response?.status;
      const payload = reqError?.response?.data as RestErrorPayload | undefined;
      const errorCode = String(payload?.error || '')
        .trim()
        .toLowerCase();
      const message = resolveRestMessage(payload, status);

      if (status === 403) {
        // Scope-related 403 should not jump to the /403 page; clear the invalid scope so GameSelector re-selects
        if (
          errorCode === 'scope_not_authorized' ||
          errorCode === 'invalid_game_scope' ||
          errorCode === 'scope_required'
        ) {
          // Clear both in-memory and persisted scope
          setScope({ gameId: undefined, env: undefined }, { persist: true, emit: true });
          msgWarn(
            getIntl().formatMessage({
              id: 'app.request.error.invalidScope',
              defaultMessage: '当前选择的游戏环境无效，请重新选择',
            }),
          );
          return;
        }
        msgWarn(message);
        if (history.location?.pathname !== '/403') history.push('/403');
        return;
      }
      // Silence expected 401s during boot/login for profile + messages endpoints
      if (status === 401 && url) {
        if (
          url.includes(`${API_V1_PREFIX}/profile`) ||
          url.includes(`${API_V1_PREFIX}/users/current`) ||
          url.includes(`${API_V1_PREFIX}/messages`)
        ) {
          // clear the invalid token and redirect silently (no warning message)
          try {
            localStorage.removeItem('token');
          } catch {}
          history.push('/user/login');
          return;
        }
        // token expired: redirect to login
        try {
          localStorage.removeItem('token');
        } catch {}
        msgWarn(message);
        history.push('/user/login');
        return;
      }
      if (
        payload &&
        typeof payload === 'object' &&
        (payload.error || payload.message || payload.details)
      ) {
        if (errorCode === 'unauthorized') {
          try {
            localStorage.removeItem('token');
          } catch {}
          history.push('/user/login');
        } else if (errorCode === 'forbidden') {
          if (history.location?.pathname !== '/403') history.push('/403');
        }
        // structured validation details are shown in a persistent notification so users can locate each item
        const details = extractErrorDetails(reqError);
        if (details.length > 0 && notiError(message, details)) return;
        msgError(message);
        return;
      }
      // tolerate the very few legacy success/errorCode/errorMessage formats; can be removed later
      const legacyInfo = reqError?.info;
      if (error.name === 'BizError' && legacyInfo) {
        const legacyMessage = String(
          legacyInfo.errorMessage ||
            getIntl().formatMessage({
              id: 'app.request.error.default',
              defaultMessage: '请求失败',
            }),
        );
        if (legacyInfo.showType === 3) {
          notiOpen(String(legacyInfo.errorCode || ''), legacyMessage);
          return;
        }
        msgError(legacyMessage);
        return;
      }
      if (reqError?.response) {
        // Axios error
        // the request was sent and the server responded with a status code, but the code is outside the 2xx range
        msgError(resolveRestMessage(undefined, reqError.response.status));
      } else if (reqError?.request) {
        // the request was sent, but no response was received
        // `error.request` is an XMLHttpRequest instance in the browser,
        // and an http.ClientRequest instance in node.js
        msgError(
          getIntl().formatMessage({
            id: 'app.request.error.noResponse',
            defaultMessage: '无响应，请稍后重试',
          }),
        );
      } else {
        // something went wrong while sending the request
        msgError(
          getIntl().formatMessage({
            id: 'app.request.error.exception',
            defaultMessage: '请求异常，请稍后重试',
          }),
        );
      }
    },
  },

  // request interceptors
  requestInterceptors: [
    async (config: RequestOptions) => {
      const nextUrl = typeof config.url === 'string' ? normalizeApiUrl(config.url) : config.url;
      // /profile/games is intentionally outside the scoped paths: GameSelector
      // uses it to validate scope, so waiting here would deadlock startup.
      await waitForResolvedScope(nextUrl);
      const headers = { ...(config.headers || {}) } as Record<string, string>;
      const token = localStorage.getItem('token');
      if (token) headers.Authorization = `Bearer ${token}`;
      if (needsResolvedScope(nextUrl)) {
        Object.keys(headers).forEach((key) => {
          if (key.toLowerCase() === 'x-game-id' || key.toLowerCase() === 'x-env')
            delete headers[key];
        });
        const scope = getScopeHeaders();
        if (scope) {
          headers['X-Game-ID'] = scope.gameID;
          headers['X-Env'] = scope.env;
        }
      }
      return { ...config, headers, url: nextUrl ?? config.url };
    },
  ],
};
