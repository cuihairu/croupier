import { apiUrl } from '@/utils/api';
import { applyScopeHeaders, needsResolvedScope, waitForResolvedScope } from './scope';
import type { JSONValue } from '@/types/dashboard';

interface HttpError extends Error {
  status?: number;
  responseText?: string;
}

type JsonInit = RequestInit & {
  skipAuth?: boolean;
  skipScopeHeaders?: boolean;
};

function getToken() {
  if (typeof window === 'undefined') return undefined;
  try {
    return localStorage.getItem('token') || undefined;
  } catch {
    return undefined;
  }
}

function buildHeaders(
  init?: HeadersInit,
  opts?: { skipAuth?: boolean; includeScopeHeaders?: boolean },
) {
  const headers = new Headers(init || {});
  if (!opts?.skipAuth) {
    const token = getToken();
    if (token && !headers.has('Authorization')) headers.set('Authorization', `Bearer ${token}`);
  }
  if (opts?.includeScopeHeaders) {
    applyScopeHeaders(headers);
  }
  return headers;
}

export async function fetchJSON<T = JSONValue>(path: string, init: JsonInit = {}): Promise<T> {
  const url = apiUrl(path);
  const includeScopeHeaders = !init.skipScopeHeaders && needsResolvedScope(url);
  if (includeScopeHeaders) {
    await waitForResolvedScope(url);
  }
  const headers = buildHeaders(init.headers, {
    skipAuth: init.skipAuth,
    includeScopeHeaders,
  });
  if (!headers.has('Accept')) headers.set('Accept', 'application/json');
  if (!headers.has('Content-Type') && init.body && typeof init.body === 'string') {
    headers.set('Content-Type', 'application/json');
  }
  const resp = await fetch(url, { ...init, headers });
  if (!resp.ok) {
    const text = await resp.text().catch(() => '');
    const err = new Error(text || `Request failed: ${resp.status}`) as HttpError;
    err.status = resp.status;
    err.responseText = text;
    throw err;
  }
  if (resp.status === 204) return undefined as T;
  const data = (await resp.json().catch(() => undefined)) as T;
  return data;
}

/** The minimal SSE-stream consumption surface: structurally compatible with the subset
 * of the DOM EventSource usage (addEventListener / removeEventListener / close / onopen). C-004:
 * Authorization is carried via the fetch header, so the JWT no longer lands in the URL/logs/Referer. */
export interface SSEStream {
  addEventListener(type: string, listener: (event: MessageEvent) => void): void;
  removeEventListener(type: string, listener: (event: MessageEvent) => void): void;
  close(): void;
  onopen: (() => void) | null;
  onerror: (() => void) | null;
}

type SSEListener = (event: MessageEvent) => void;

const SSE_RECONNECT_DELAY_MS = 3000;

/** An SSE client built on fetch: parses text/event-stream frames (event / data /
 * retry fields, blank-line framing, `: ` comment heartbeats). Reconnects automatically when the
 * server closes the connection; a non-200 HTTP status is fatal (matching EventSource),
 * and reconnection stops after the error is raised. */
class FetchSSEStream implements SSEStream {
  private readonly listeners = new Map<string, Set<SSEListener>>();
  private controller: AbortController | null = null;
  private closed = false;
  private retryMs = SSE_RECONNECT_DELAY_MS;
  onopen: (() => void) | null = null;
  onerror: (() => void) | null = null;

  constructor(
    private readonly url: string,
    private readonly headers: Headers,
  ) {
    void this.connect();
  }

  addEventListener(type: string, listener: SSEListener): void {
    let set = this.listeners.get(type);
    if (!set) {
      set = new Set<SSEListener>();
      this.listeners.set(type, set);
    }
    set.add(listener);
  }

  removeEventListener(type: string, listener: SSEListener): void {
    this.listeners.get(type)?.delete(listener);
  }

  close(): void {
    this.closed = true;
    this.controller?.abort();
  }

  private emit(type: string, data: string): void {
    // the listener contract only reads data (the consumer side annotates as MessageEvent); the frame object satisfies that surface.
    const event = { data } as unknown as MessageEvent;
    for (const listener of this.listeners.get(type) ?? []) listener(event);
  }

  private async connect(): Promise<void> {
    for (;;) {
      if (this.closed) return;
      this.controller = new AbortController();
      try {
        const resp = await fetch(this.url, {
          headers: this.headers,
          signal: this.controller.signal,
        });
        if (resp.status !== 200) {
          // non-200 is fatal: no more reconnection after the error is raised (EventSource semantics).
          this.fireError();
          return;
        }
        this.onopen?.();
        this.emit('open', '');
        await this.readStream(resp);
      } catch {
        // network errors or an explicit close() abort: both go through the same reconnect/exit decision.
      }
      if (this.closed) return;
      this.fireError();
      await this.waitRetry();
    }
  }

  private fireError(): void {
    this.onerror?.();
    this.emit('error', '');
  }

  private async waitRetry(): Promise<void> {
    await new Promise<void>((resolve) => {
      const timer = setTimeout(resolve, this.retryMs);
      this.controller?.signal.addEventListener(
        'abort',
        () => {
          clearTimeout(timer);
          resolve();
        },
        { once: true },
      );
    });
  }

  private async readStream(resp: Response): Promise<void> {
    const reader = resp.body?.getReader();
    if (!reader) return;
    const decoder = new TextDecoder();
    let buffer = '';
    // normalize line endings: the SSE spec allows CRLF / LF / CR as line separators and the server may mix them (e.g.
    // \r\n\n or bare \r); fold everything to \n and frame on blank \n\n lines, avoiding delayed/stuck/missed events.
    // AUD-012: after normalization folds \r/\r\n into \n, a trailing \n no longer tells whether it was originally a \r or a \n.
    // if a chunk ends with a bare \r, it may be the first half of a cross-chunk \r\n; if the next chunk starts with \n,
    // the two combine into one CRLF and that \n must be swallowed (it was already normalized to \n); otherwise a fake blank
    // line gets assembled and events are split wrongly. pendingCR records that the previous round's trailing \r was normalized, pending this chunk's confirmation.
    let pendingCR = false;
    for (;;) {
      const { done, value } = await reader.read();
      if (done) return;
      let chunk = decoder.decode(value, { stream: true });
      if (pendingCR && chunk.startsWith('\n')) chunk = chunk.slice(1);
      pendingCR = false;
      buffer += chunk;
      const endsWithRawCR = buffer.endsWith('\r');
      buffer = buffer.replace(/\r\n/g, '\n').replace(/\r/g, '\n');
      if (endsWithRawCR) pendingCR = true;
      const frames = buffer.split('\n\n');
      buffer = frames.pop() ?? '';
      for (const frame of frames) this.dispatchFrame(frame);
    }
  }

  private dispatchFrame(frame: string): void {
    let event = 'message';
    const data: string[] = [];
    for (const line of frame.split('\n')) {
      if (!line || line.startsWith(':')) continue; // blank line / comment heartbeat
      const colon = line.indexOf(':');
      const field = colon === -1 ? line : line.slice(0, colon);
      let value = colon === -1 ? '' : line.slice(colon + 1);
      if (value.startsWith(' ')) value = value.slice(1);
      if (field === 'event') event = value;
      else if (field === 'data') data.push(value);
      else if (field === 'retry') {
        const ms = Number(value);
        if (Number.isFinite(ms) && ms > 0) this.retryMs = ms;
      }
    }
    if (data.length > 0) this.emit(event, data.join('\n'));
  }
}

export function createEventSource(
  path: string,
  opts?: { params?: Record<string, string | number | undefined>; attachToken?: boolean },
): SSEStream {
  const origin =
    typeof window !== 'undefined' && window.location ? window.location.origin : 'http://localhost';
  const urlObj = new URL(apiUrl(path), origin);
  const params = new URLSearchParams(urlObj.search || '');
  if (opts?.params) {
    Object.entries(opts.params).forEach(([k, v]) => {
      if (v === undefined || v === null) return;
      params.set(k, String(v));
    });
  }
  urlObj.search = params.toString();
  // C-004: EventSource cannot set custom headers, so the flow goes through fetch -- the JWT travels via the
  // Authorization: Bearer header; the token no longer appears in the URL/logs/Referer.
  if (typeof fetch !== 'function') {
    throw new Error('fetch is not available for SSE stream');
  }
  const headers = new Headers();
  if (opts?.attachToken !== false) {
    const token = getToken();
    if (token) headers.set('Authorization', `Bearer ${token}`);
  }
  return new FetchSSEStream(urlObj.toString(), headers);
}

export function buildDownloadUrl(
  path: string,
  params?: Record<string, string | number | undefined>,
) {
  const origin =
    typeof window !== 'undefined' && window.location ? window.location.origin : 'http://localhost';
  const urlObj = new URL(apiUrl(path), origin);
  if (params) {
    const search = new URLSearchParams(urlObj.search || '');
    Object.entries(params).forEach(([k, v]) => {
      if (v === undefined || v === null) return;
      search.set(k, String(v));
    });
    urlObj.search = search.toString();
  }
  return urlObj.toString();
}
