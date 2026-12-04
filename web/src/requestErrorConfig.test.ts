/**
 * The requestErrorConfig global errorHandler's
 * session/scope routing test.
 *
 * Audit finding: the console binding executed with
 * skipErrorHandler: true, so 403 scope and 401 bypassed
 * the global handling. After the fix, skipErrorHandler
 * only keeps ordinary errors for in-page feedback;
 * session/scope-level errors still go through the global
 * handling (clearing the scope for a re-pick / clearing
 * the token to jump to login), and after handling
 * completes the original error is re-thrown for the
 * in-page catch to present.
 */
import { getIntl, history } from '@umijs/max';
import { errorConfig } from './requestErrorConfig';
import { setScope } from './stores/scope';

jest.mock('@umijs/max', () => {
  const formatMessage = (
    descriptor: { defaultMessage: string },
    values?: Record<string, unknown>,
  ) =>
    Object.entries(values || {}).reduce(
      (msg, [key, val]) => msg.split(`{${key}}`).join(String(val)),
      descriptor.defaultMessage,
    );
  return {
    __esModule: true,
    history: { push: jest.fn(), replace: jest.fn(), location: { pathname: '/console' } },
    getIntl: () => ({ formatMessage }),
    request: jest.fn(),
    useIntl: () => ({ formatMessage }),
  };
});

jest.mock('@/utils/antdApp', () => ({
  getMessage: () => ({ warning: jest.fn(), error: jest.fn() }),
  getNotification: () => undefined,
}));

// isolating the real scope-storage side effect: the module top level has already hydrated, so mock setScope here and record the calls
const mockSetScope = jest.fn();
jest.mock('@/stores/scope', () => ({
  getScope: jest.fn(() => ({ gameId: 'demo', env: 'prod' })),
  setScope: (...args: unknown[]) => mockSetScope(...args),
  isScopeReady: jest.fn(() => true),
  scopeReadyPromise: Promise.resolve(),
  subscribeScope: jest.fn(),
  markScopeReady: jest.fn(),
}));

const push = history.push as jest.Mock;
const removeItem = localStorage.removeItem as jest.Mock;

function responseError(status: number, body: Record<string, unknown>): Error {
  const err = new Error(body.message as string) as Error & {
    response?: { status: number; data: Record<string, unknown>; config?: { url?: string } };
    request?: { url?: string };
  };
  err.response = { status, data: body, config: { url: body.url as string } };
  return err;
}

describe('errorConfig.errorHandler 会话/scope 分流', () => {
  beforeEach(() => {
    mockSetScope.mockClear();
    push.mockClear();
    removeItem.mockClear();
  });

  it('skipErrorHandler 的 scope 403：清 scope、提示重选，且仍上抛原错误', () => {
    const err = responseError(403, {
      error: 'scope_not_authorized',
      message: 'scope not authorized',
      url: '/api/v1/console/pages/player.manage/bindings/player.query/execute',
    });

    expect(() => errorConfig.errorConfig!.errorHandler!(err, { skipErrorHandler: true })).toThrow(
      err,
    );
    expect(mockSetScope).toHaveBeenCalledWith(
      { gameId: undefined, env: undefined },
      { persist: true, emit: true },
    );
    expect(push).not.toHaveBeenCalled();
  });

  it('skipErrorHandler 的 401 token 失效：清 token、跳登录，且仍上抛原错误', () => {
    const err = responseError(401, {
      error: 'unauthorized',
      message: 'token expired',
      url: '/api/v1/console/pages/player.manage/bindings/player.query/execute',
    });

    expect(() => errorConfig.errorConfig!.errorHandler!(err, { skipErrorHandler: true })).toThrow(
      err,
    );
    expect(removeItem).toHaveBeenCalledWith('token');
    expect(push).toHaveBeenCalledWith('/user/login');
  });

  it('skipErrorHandler 的普通 403 保留给页内反馈：不跳 /403、不清 scope', () => {
    const err = responseError(403, {
      error: 'permission_denied',
      message: '缺少权限',
      url: '/api/v1/console/pages/player.manage/bindings/player.query/execute',
    });

    expect(() => errorConfig.errorConfig!.errorHandler!(err, { skipErrorHandler: true })).toThrow(
      err,
    );
    expect(mockSetScope).not.toHaveBeenCalled();
    expect(push).not.toHaveBeenCalled();
  });

  it('登录接口 401+mfa_required 带 skipErrorHandler：不自管劫持（不清 token、不跳登录），完整交给调用方', () => {
    const err = responseError(401, {
      error: 'mfa_required',
      message: '需要动态验证码',
      url: '/api/v1/auth/login',
    });

    expect(() => errorConfig.errorConfig!.errorHandler!(err, { skipErrorHandler: true })).toThrow(
      err,
    );
    expect(removeItem).not.toHaveBeenCalled();
    expect(push).not.toHaveBeenCalled();
  });

  it('非 401 但 body.error=unauthorized：不命中 unauthorized 分支（需 status 门控）', () => {
    const err = responseError(403, {
      error: 'unauthorized',
      message: '业务码为 unauthorized 的 403',
      url: '/api/v1/console/pages/player.manage/bindings/player.query/execute',
    });

    expect(() => errorConfig.errorConfig!.errorHandler!(err, { skipErrorHandler: true })).toThrow(
      err,
    );
    expect(removeItem).not.toHaveBeenCalled();
    expect(push).not.toHaveBeenCalled();
  });

  it('非 skipErrorHandler 的 scope 403 仍走全局清 scope（回归）', () => {
    const err = responseError(403, {
      error: 'invalid_game_scope',
      message: 'invalid scope',
      url: '/api/v1/players',
    });

    errorConfig.errorConfig!.errorHandler!(err, {});
    expect(mockSetScope).toHaveBeenCalledWith(
      { gameId: undefined, env: undefined },
      { persist: true, emit: true },
    );
    expect(push).not.toHaveBeenCalled();
  });

  it('非 skipErrorHandler 的普通 401 仍跳登录（回归）', () => {
    const err = responseError(401, {
      error: 'unauthorized',
      message: 'token expired',
      url: '/api/v1/players',
    });

    errorConfig.errorConfig!.errorHandler!(err, {});
    expect(removeItem).toHaveBeenCalledWith('token');
    expect(push).toHaveBeenCalledWith('/user/login');
  });

  it('getIntl 可用（模块导入无副作用异常）', () => {
    expect(typeof getIntl().formatMessage).toBe('function');
  });
});
