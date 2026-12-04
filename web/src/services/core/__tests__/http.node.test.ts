/**
 * @jest-environment node
 *
 * The http module's SSR guard branches: under node, window is undefined --
 * getToken returns undefined (fetchJSON sends no Authorization) and the
 * URL origin falls back to http://localhost (buildDownloadUrl /
 * createEventSource).
 * The jsdom-side behavior is covered by the page tests.
 */
import { buildDownloadUrl, createEventSource, fetchJSON } from '../http';

beforeAll(() => {
  // under node there is no business fetch dependency: replace it with a stub verifying only request construction and branch routing
  globalThis.fetch = jest.fn(
    async () => new Response('{"ok":1}', { status: 200 }),
  ) as unknown as typeof fetch;
});

/** Drives SSEStream.readStream through the given chunk sequence, collecting
 * data by event type. The fetch stub never settles; exit relies only on
 * close()'s abort, and connect's reconnection does not interfere. */
async function driveSSE(chunks: string[]): Promise<Record<string, string[]>> {
  globalThis.fetch = jest.fn(
    (_url: RequestInfo | URL, init?: RequestInit) =>
      new Promise<Response>((_resolve, reject) => {
        init?.signal?.addEventListener('abort', () => reject(new Error('aborted')));
      }),
  ) as unknown as typeof fetch;

  const stream = createEventSource('/api/stream', { attachToken: false });
  const types = ['message', 'update', 'e1', 'e2', 'a', 'b'];
  const collected: Record<string, string[]> = {};
  for (const type of types) collected[type] = [];
  const record = (type: string) => (e: MessageEvent) => {
    collected[type].push(e.data);
  };
  for (const type of types) {
    stream.addEventListener(type, record(type));
  }

  const pending = [...chunks];
  const reader = {
    async read(): Promise<ReadableStreamReadResult<Uint8Array>> {
      const chunk = pending.shift();
      if (chunk === undefined) return { done: true, value: undefined };
      return { done: false, value: new TextEncoder().encode(chunk) };
    },
  };
  const resp = { body: { getReader: () => reader } } as unknown as Response;
  await (stream as unknown as { readStream(r: Response): Promise<void> }).readStream(resp);
  stream.close();
  return collected;
}

describe('services/core/http（SSR：无 window 守卫分支）', () => {
  it('node 环境前置校验：window 未定义', () => {
    expect(typeof window).toBe('undefined');
  });

  it('fetchJSON：无 window 时跳过 token，请求不带 Authorization', async () => {
    const data = await fetchJSON('/health', { skipScopeHeaders: true });
    expect(data).toEqual({ ok: 1 });
    const fetchMock = globalThis.fetch as jest.Mock;
    const [, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    const headers = new Headers(init.headers);
    expect(headers.get('Authorization')).toBeNull();
    expect(headers.get('Accept')).toBe('application/json');
  });

  it('buildDownloadUrl：origin 回退 http://localhost，空参数被过滤', () => {
    const url = buildDownloadUrl('/api/exports/logs', { page: 2, since: undefined });
    expect(url).toBe('http://localhost/api/v1/exports/logs?page=2');
  });

  it('createEventSource：无 fetch 时同步抛错（SSR 守卫，C-004）', () => {
    const original = globalThis.fetch;
    Reflect.deleteProperty(globalThis, 'fetch');
    try {
      expect(() => createEventSource('/api/stream')).toThrow(/fetch is not available/);
    } finally {
      globalThis.fetch = original;
    }
  });

  it('readStream：CRLF 跨 chunk 边界不误切帧（AUD-012）', async () => {
    // the server splits `event: update\r\ndata: hello\r\n\r\n`'s \r\n mid-sequence:
    // chunk1 ends with \r and chunk2 starts with \n. The old implementation normalized the dangling \r into \n first,
    // and concatenating the next chunk's \n produced a fake blank line \n\n, framing the event line alone (no data means nothing
    // is emitted); the data line fell into the next frame and became a default message -- the update event was lost.
    const { update, message } = await driveSSE(['event: update\r', '\ndata: hello\r\n\r\n']);
    expect(update).toEqual(['hello']);
    expect(message).toEqual([]);
  });

  it('readStream：跨 chunk 分帧边界与纯 CR 行尾（AUD-012 补充）', async () => {
    // a bare CR line ending across chunks (the \r is not the first half of a CRLF here; it is a complete line ending):
    // `data: a\r` + `\r` (the blank-line separator) = event a; `data: b\r\n\r\n` = event b.
    const cr = await driveSSE(['data: a\r', '\rdata: b\r\n\r\n']);
    expect(cr.message).toEqual(['a', 'b']);

    // a complete LF event in a single chunk (no regression).
    const lf = await driveSSE(['event: e1\ndata: 1\n\n', 'event: e2\ndata: 2\n\n']);
    expect(lf.e1).toEqual(['1']);
    expect(lf.e2).toEqual(['2']);

    // the CRLF boundary falls exactly between two events (complete frame separation, no sticking).
    const between = await driveSSE([
      'event: a\r\ndata: 1\r\n\r',
      '\n\r\nevent: b\r\ndata: 2\r\n\r\n',
    ]);
    expect(between.a).toEqual(['1']);
    expect(between.b).toEqual(['2']);
    expect(between.message).toEqual([]);
  });

  it('readStream：多行 data 的同一事件字节任意分块结果一致（AUD-012 验收）', async () => {
    // the same logical byte stream `event: e1\r\ndata: l1\r\ndata: l2\r\n\r\n`:
    // delivered whole, split mid-CRLF, or byte by byte must produce exactly identical events --
    // event name e1, multi-line data joined with \n into "l1\nl2", nothing lost or crossed.
    const wire = 'event: e1\r\ndata: l1\r\ndata: l2\r\n\r\n';
    const whole = await driveSSE([wire]);
    const torn = await driveSSE(['event: e1\r', '\ndata: l1\r\n', 'data: l2\r', '\n\r\n']);
    const byteAtATime = await driveSSE(wire.split(''));
    for (const got of [whole, torn, byteAtATime]) {
      expect(got.e1).toEqual(['l1\nl2']);
      expect(got.message).toEqual([]);
    }
  });

  it('createEventSource：fetch 可用时返回 SSEStream，origin 回退且 URL 不含 token', () => {
    globalThis.fetch = jest.fn(
      (_url: RequestInfo | URL, init?: RequestInit) =>
        new Promise<Response>((_resolve, reject) => {
          init?.signal?.addEventListener('abort', () => reject(new Error('aborted')));
        }),
    ) as unknown as typeof fetch;

    const stream = createEventSource('/api/stream');
    const fetchMock = globalThis.fetch as jest.Mock;
    const url = String(fetchMock.mock.calls[0][0]);
    expect(url).toMatch(/^http:\/\/localhost\/api\/v1\/stream/);
    expect(new URL(url).searchParams.has('token')).toBe(false);
    expect(typeof stream.addEventListener).toBe('function');
    expect(typeof stream.close).toBe('function');
    stream.close();
  });
});
