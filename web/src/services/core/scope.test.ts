import type { Scope } from '@/stores/scope';
import { getScope, isScopeReady } from '@/stores/scope';
import {
  applyScopeHeaders,
  getScopeHeaders,
  needsResolvedScope,
  waitForResolvedScope,
} from './scope';

// the factory builds its own deferred promise (the jest.mock factory runs before the test file's top-level consts,
// referencing outer variables would hit TDZ); the resolve handle hangs off the getScope mock for cases to trigger.
// the pending-detection case runs first and the resolve case last, so the should-not-wait cases face a pending promise.
jest.mock('@/stores/scope', () => {
  let resolveReady: () => void = () => {};
  const scopeReadyPromise = new Promise<void>((resolve) => {
    resolveReady = resolve;
  });
  const getScopeMock = jest.fn();
  Object.assign(getScopeMock, { resolveScopeReady: () => resolveReady() });
  return {
    getScope: getScopeMock,
    isScopeReady: jest.fn(),
    scopeReadyPromise,
  };
});

const mockedGetScope = getScope as jest.MockedFunction<typeof getScope>;
const mockedIsScopeReady = isScopeReady as jest.MockedFunction<typeof isScopeReady>;
const resolveScopeReady = (mockedGetScope as unknown as { resolveScopeReady: () => void })
  .resolveScopeReady;

const setScopeState = (scope: Scope) => mockedGetScope.mockReturnValue(scope);

describe('services/core/scope needsResolvedScope', () => {
  it('returns false for empty urls', () => {
    expect(needsResolvedScope(undefined)).toBe(false);
    expect(needsResolvedScope('')).toBe(false);
  });

  it('matches a url equal to a scoped prefix', () => {
    // the list's first item: hits the first candidate, no further iteration needed
    expect(needsResolvedScope('/api/v1/analytics')).toBe(true);
    // the list's last item: hits after all earlier prefix predicates are false (#21 tickets moved to scoped)
    expect(needsResolvedScope('/api/v1/tickets')).toBe(true);
  });

  it('matches a url under a scoped prefix path', () => {
    expect(needsResolvedScope('/api/v1/functions/player.ban/publish')).toBe(true);
    expect(needsResolvedScope('/api/v1/tasks/42')).toBe(true);
  });

  it('rejects urls that only share a string prefix without a slash boundary', () => {
    // '/api/v1/functions-extra' neither equals '/api/v1/functions' nor starts with '/api/v1/functions/'
    expect(needsResolvedScope('/api/v1/functions-extra')).toBe(false);
  });

  it('rejects urls outside the scoped prefixes', () => {
    expect(needsResolvedScope('/api/v1/auth/login')).toBe(false);
    expect(needsResolvedScope('/healthz')).toBe(false);
  });

  it('normalizes legacy /api urls before prefix matching', () => {
    // '/api/functions' hits after normalizeApiUrl normalizes it to '/api/v1/functions'
    expect(needsResolvedScope('/api/functions')).toBe(true);
    expect(needsResolvedScope('/api/v1/unknown-domain')).toBe(false);
  });
});

describe('services/core/scope waitForResolvedScope', () => {
  beforeEach(() => {
    mockedIsScopeReady.mockReset();
  });

  it('skips waiting when the scope is already ready', async () => {
    mockedIsScopeReady.mockReturnValue(true);

    // mockScopeReadyPromise stays pending: if the implementation awaits it wrongly, this case times out and fails
    await expect(waitForResolvedScope('/api/v1/players')).resolves.toBeUndefined();
    expect(mockedIsScopeReady).toHaveBeenCalled();
  });

  it('skips waiting for non-scoped urls even when scope is not ready', async () => {
    mockedIsScopeReady.mockReturnValue(false);

    await expect(waitForResolvedScope('/api/v1/auth/login')).resolves.toBeUndefined();
  });

  it('awaits the ready promise for a scoped url while scope is not ready', async () => {
    mockedIsScopeReady.mockReturnValue(false);
    resolveScopeReady();

    // covers the await scopeReadyPromise statement: after the promise resolves it should return quickly
    await expect(waitForResolvedScope('/api/v1/players')).resolves.toBeUndefined();
  });
});

describe('services/core/scope getScopeHeaders', () => {
  beforeEach(() => mockedGetScope.mockReset());

  it('returns trimmed game/env headers for a complete scope', () => {
    setScopeState({ gameId: 'demo', env: 'prod' });
    expect(getScopeHeaders()).toEqual({ gameID: 'demo', env: 'prod' });

    // trim takes effect
    setScopeState({ gameId: '  demo  ', env: ' prod ' });
    expect(getScopeHeaders()).toEqual({ gameID: 'demo', env: 'prod' });
  });

  it('keeps inner ASCII spaces as legal header bytes', () => {
    // \x20 is legal within the /^[\x20-\x7e]+$/ range
    setScopeState({ gameId: 'demo game', env: 'prod env' });
    expect(getScopeHeaders()).toEqual({ gameID: 'demo game', env: 'prod env' });
  });

  it('returns undefined when either side of the scope is missing', () => {
    // both missing: gameID/env both fail isHeaderValue
    setScopeState({});
    expect(getScopeHeaders()).toBeUndefined();

    // gameID legal but env missing -> !isHeaderValue(env) hits
    setScopeState({ gameId: 'demo' });
    expect(getScopeHeaders()).toBeUndefined();
  });

  it('returns undefined when gameID is blank after trimming', () => {
    // empty string / whitespace-only: length === 0 after trim
    setScopeState({ gameId: '', env: 'prod' });
    expect(getScopeHeaders()).toBeUndefined();

    setScopeState({ gameId: '   ', env: 'prod' });
    expect(getScopeHeaders()).toBeUndefined();
  });

  it('returns undefined when gameID carries non-printable-ASCII characters', () => {
    // non-ASCII (CJK) and control characters (\t = \x09) both fail /^[\x20-\x7e]+$/
    setScopeState({ gameId: '游戏', env: 'prod' });
    expect(getScopeHeaders()).toBeUndefined();

    setScopeState({ gameId: 'demo', env: 'pro\td' });
    expect(getScopeHeaders()).toBeUndefined();
  });
});

describe('services/core/scope applyScopeHeaders', () => {
  beforeEach(() => mockedGetScope.mockReset());

  it('clears stale scope headers without setting new ones when the scope is partial', () => {
    setScopeState({ gameId: 'demo' }); // env missing -> getScopeHeaders() is undefined

    const headers = new Headers({ 'X-Game-ID': 'stale', 'X-Env': 'stale' });
    applyScopeHeaders(headers);

    expect(headers.get('X-Game-ID')).toBeNull();
    expect(headers.get('X-Env')).toBeNull();
  });

  it('replaces existing headers with the current scope', () => {
    setScopeState({ gameId: 'demo', env: 'prod' });

    const headers = new Headers({ 'X-Game-ID': 'stale', 'X-Env': 'stale' });
    applyScopeHeaders(headers);

    expect(headers.get('X-Game-ID')).toBe('demo');
    expect(headers.get('X-Env')).toBe('prod');
  });

  it('sets headers on an empty Headers instance', () => {
    setScopeState({ gameId: 'demo', env: 'prod' });

    const headers = new Headers();
    applyScopeHeaders(headers);

    expect(headers.get('X-Game-ID')).toBe('demo');
    expect(headers.get('X-Env')).toBe('prod');
  });
});
