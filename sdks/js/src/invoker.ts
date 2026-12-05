/**
 * L3 Invoker -- independent caller-side module for the JS/TS SDK.
 *
 * Per the SDK feature matrix (sdks/SDK_FEATURE_MATRIX.md section 4), an Invoker is
 * an INDEPENDENT capability: it must not share the Provider Client's config
 * entry, and it calls the Server over HTTP rather than a Provider session.
 *
 * Minimal canonical API:
 *   - Invoker(config)
 *   - invoke(functionId, payload, options)        -> payload | error
 *   - startTask(functionId, payload, options)     -> taskId
 *   - streamTask(taskId)                          -> AsyncIterable<TaskEvent>
 *   - cancelTask(taskId)                          -> void
 *
 * Naming is canonical (*Task*); no Job aliases.
 */

import { EventEmitter } from "events";
import Ajv, { ValidateFunction } from "ajv";

/** Configuration for the L3 Invoker. Independent from the Provider Client. */
export interface InvokerConfig {
  /** Server API URL, Server root URL, or host:port; normalized to /api/v1. */
  baseUrl: string;
  /** JWT bearer token (Authorization: Bearer <token>). */
  token?: string;
  /** Game scope, sent as X-Game-ID on scoped requests. */
  gameId?: string;
  /** Environment scope, sent as X-Env on scoped requests. */
  env?: string;
  /** Request timeout in milliseconds (default 30000). */
  timeout?: number;
  /** Extra fetch headers applied to every request. */
  headers?: Record<string, string>;
  /** Automatic retry configuration for retryable failures. */
  retry?: RetryConfig;
}

/** Options for a single invocation. */
export interface InvokeTaskOptions {
  idempotencyKey?: string;
  timeout?: number;
  headers?: Record<string, string>;
  /** Per-request retry override (takes precedence over InvokerConfig.retry). */
  retry?: RetryConfig;
  /**
   * AUD-080: caller cancellation signal. Aborting it cancels the in-flight
   * request, and while streaming task events it wakes the polling-interval
   * sleep so a cancelled poll stops sleeping and never sends the next
   * request.
   */
  signal?: AbortSignal;
}

/** Automatic retry configuration (mirrors the Go/Java SDK RetryConfig). */
export interface RetryConfig {
  /** Whether retrying is enabled. Default true. */
  enabled?: boolean;
  /** Maximum attempts including the first one. Default 3. */
  maxAttempts?: number;
  /** Delay before the first retry in milliseconds. Default 100. */
  initialDelayMs?: number;
  /** Upper bound for the computed delay. Default 5000. */
  maxDelayMs?: number;
  /** Exponential backoff multiplier. Default 2.0. */
  backoffMultiplier?: number;
  /** Jitter factor in [0, 1]. Default 0.1. */
  jitterFactor?: number;
  /** Extra HTTP status codes that trigger a retry. */
  retryableStatusCodes?: number[];
  /**
   * Opt write requests (non-GET) into automatic retries. Default false: a
   * write may have taken effect before the failure, so replaying it blindly
   * can duplicate side effects. Set it only for endpoints that are
   * idempotent or safe to replay (AUD-068).
   */
  retryWrites?: boolean;
}

const DEFAULT_RETRY: Required<RetryConfig> = {
  enabled: true,
  maxAttempts: 3,
  initialDelayMs: 100,
  maxDelayMs: 5000,
  backoffMultiplier: 2.0,
  jitterFactor: 0.1,
  retryableStatusCodes: [],
  retryWrites: false,
};

function mergeRetry(
  base: RetryConfig | undefined,
  override: RetryConfig | undefined,
): Required<RetryConfig> {
  const merged: Required<RetryConfig> = {
    ...DEFAULT_RETRY,
    ...(base || {}),
    ...(override || {}),
  };
  if (merged.maxAttempts < 1) merged.maxAttempts = 1;
  if (merged.backoffMultiplier <= 0) merged.backoffMultiplier = 2.0;
  return merged;
}

function retryDelayMs(attempt: number, retry: Required<RetryConfig>): number {
  let delay = retry.initialDelayMs * Math.pow(retry.backoffMultiplier, attempt);
  if (retry.maxDelayMs > 0) delay = Math.min(delay, retry.maxDelayMs);
  if (retry.jitterFactor > 0) {
    delay += delay * retry.jitterFactor * (Math.random() * 2 - 1);
  }
  return Math.max(0, delay);
}

function isRetryableFailure(
  error: unknown,
  retry: Required<RetryConfig>,
): boolean {
  if (error instanceof InvokerError) {
    if (error.status === 0) return true; // network-level failure
    if (error.status === 429 || error.status >= 500) return true;
    return retry.retryableStatusCodes.includes(error.status);
  }
  // fetch()/network errors surface as TypeError or AbortError-ish failures.
  return error instanceof TypeError;
}

/** True when a failed write's outcome cannot be determined (AUD-068). */
function isUnknownOutcome(error: unknown): boolean {
  if (error instanceof InvokerError) {
    return (
      error.status === 0 ||
      error.status === 408 ||
      error.status === 429 ||
      error.status >= 500
    );
  }
  // fetch()/timeout failures (TypeError, AbortError): the request may have
  // reached the server before the failure.
  return error instanceof Error;
}

/**
 * Locally synthesized protocol errors whose outcome is known: the server
 * already answered (2xx payload-shape checks) or invoke() guarantees these
 * surface untouched (schema_validation). Never marked result-unknown.
 */
const preservedErrorCodes = new Set([
  "no_result",
  "no_task_id",
  "schema_validation",
  "approval_required",
]);

/**
 * Wrap a failed write whose outcome is undetermined into an InvokerError
 * marked resultUnknown. Explicit 4xx rejections and locally synthesized
 * protocol errors stay unmarked: their outcome is known.
 */
function markResultUnknown(error: unknown): unknown {
  if (error instanceof InvokerError) {
    if (
      error.resultUnknown ||
      !isUnknownOutcome(error) ||
      (error.code !== undefined && preservedErrorCodes.has(error.code))
    ) {
      return error;
    }
    const marked = new InvokerError(
      `result unknown after write (HTTP ${error.status}): ${error.message}`,
      error.status,
      "result_unknown",
      error.details,
    );
    marked.resultUnknown = true;
    return marked;
  }
  if (error instanceof Error) {
    const marked = new InvokerError(
      `result unknown after write: ${error.message}`,
      0,
      "result_unknown",
    );
    marked.resultUnknown = true;
    return marked;
  }
  return error;
}

/** True when err signals a write whose outcome the client cannot determine. */
export function isResultUnknown(error: unknown): boolean {
  return error instanceof InvokerError && error.resultUnknown === true;
}

async function withRetry<T>(
  operation: () => Promise<T>,
  base: RetryConfig | undefined,
  override: RetryConfig | undefined,
  method?: "GET" | "POST",
): Promise<T> {
  const retry = mergeRetry(base, override);
  // Writes are single-shot unless the caller explicitly opts in: the server
  // may have applied the side effect before the response was lost (AUD-068).
  // The gate only clamps a real attempt count (>1); a NaN maxAttempts keeps
  // its historical zero-fetch fallthrough.
  const isWrite = method !== undefined && method !== "GET";
  let attempts = retry.enabled ? retry.maxAttempts : 1;
  if (isWrite && !retry.retryWrites && attempts > 1) attempts = 1;
  let lastError: unknown;
  for (let attempt = 0; attempt < attempts; attempt++) {
    try {
      return await operation();
    } catch (error) {
      lastError = error;
      if (attempt === attempts - 1 || !isRetryableFailure(error, retry)) {
        break;
      }
      await new Promise((resolve) =>
        setTimeout(resolve, retryDelayMs(attempt, retry)),
      );
    }
  }
  if (isWrite && lastError !== undefined) {
    throw markResultUnknown(lastError);
  }
  throw lastError;
}

/** A task lifecycle event streamed from the server. */
export interface TaskEvent {
  seq: number;
  type: string; // started | progress | log | completed | failed | cancelled | cancel_requested
  progress?: number;
  message?: string;
  payload?: unknown;
  createdAt?: string;
}

/** Server-persisted task state returned by GET /tasks/:id. */
export interface TaskStatus {
  id: string;
  functionId?: string;
  status?: string;
  progress?: number;
  message?: string;
  result?: unknown;
  error?: string;
  gameId?: string;
  env?: string;
  agentId?: string;
  actor?: string;
  traceId?: string;
  startedAt?: string;
  finishedAt?: string;
  createdAt?: string;
  updatedAt?: string;
}

/** Result of a synchronous invoke. */
export interface InvokeResult {
  payload: unknown;
  /** The platform-side trace id -- paste it into Jaeger/Grafana to see the whole call chain. */
  traceId?: string;
  /**
   * AUD-069: the server accepted the request because policy requires approval (no task dispatched, no business side effects).
   * At this point `payload` is undefined; the caller must keep `approvalId` and follow the approval flow.
   */
  approvalId?: string;
  approvalWorkflow?: string;
  approvalStatus?: string;
}

/** Error thrown when the server returns a non-2xx response. */
export class InvokerError extends Error {
  status: number;
  code?: string;
  details?: unknown;
  /** True when the request was a write whose outcome cannot be determined. */
  resultUnknown?: boolean;
  constructor(
    message: string,
    status: number,
    code?: string,
    details?: unknown,
  ) {
    super(message);
    this.name = "InvokerError";
    this.status = status;
    this.code = code;
    this.details = details;
  }
}

/** AUD-069: an HTTP 200 response that accepted the request for approval. */
export interface PendingApproval {
  approvalId: string;
  approvalWorkflow?: string;
  status?: string;
}

function pendingApprovalFrom(
  data: unknown,
): PendingApproval | undefined {
  if (!data || typeof data !== "object") return undefined;
  const record = data as Record<string, unknown>;
  const approvalId = typeof record.approvalId === "string" ? record.approvalId : "";
  if (!approvalId) return undefined;
  const status = typeof record.status === "string" ? record.status : undefined;
  if (record.approvalRequired !== true && status !== "approval_required") {
    return undefined;
  }
  return {
    approvalId,
    approvalWorkflow:
      typeof record.approvalWorkflow === "string" ? record.approvalWorkflow : undefined,
    status,
  };
}

const DEFAULT_TIMEOUT = 30_000;

function buildHeaders(
  config: InvokerConfig,
  options?: InvokeTaskOptions,
  extra?: Record<string, string>,
): Record<string, string> {
  // Request-level headers take precedence over config-level auth/scope.
  const merged: Record<string, string> = {
    "Content-Type": "application/json",
    ...(config.headers || {}),
    ...(options?.headers || {}),
    ...(extra || {}),
  };
  const has = (name: string) =>
    Object.keys(merged).some((key) => key.toLowerCase() === name);
  if (config.token && !has("authorization"))
    merged.Authorization = `Bearer ${config.token}`;
  if (config.gameId && !has("x-game-id")) merged["X-Game-ID"] = config.gameId;
  if (config.env && !has("x-env")) merged["X-Env"] = config.env;
  return merged;
}

async function parseError(res: Response): Promise<InvokerError> {
  let body: any = null;
  try {
    body = await res.json();
  } catch {
    try {
      body = { message: await res.text() };
    } catch {
      /* ignore */
    }
  }
  const message = body?.message || res.statusText || "request failed";
  return new InvokerError(message, res.status, body?.error, body?.details);
}

function withTimeout(
  ms: number,
  external?: AbortSignal,
): { signal: AbortSignal; cancel: () => void } {
  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), ms);
  // AUD-080: fold the caller's cancellation signal into the per-request
  // timeout signal; cancel() detaches the listener so nothing leaks between
  // poll cycles.
  let detachExternal = () => {};
  if (external) {
    if (external.aborted) {
      ctrl.abort(external.reason);
    } else {
      const onExternalAbort = () => ctrl.abort(external.reason);
      external.addEventListener("abort", onExternalAbort);
      detachExternal = () =>
        external.removeEventListener("abort", onExternalAbort);
    }
  }
  return {
    signal: ctrl.signal,
    cancel: () => {
      clearTimeout(timer);
      detachExternal();
    },
  };
}

/** The rejection reason for an abort, matching what fetch() itself throws. */
function abortReason(signal?: AbortSignal): unknown {
  return signal?.reason ?? new DOMException("aborted", "AbortError");
}

/**
 * AUD-080: sleep that wakes early when the caller's cancellation signal
 * fires. A cancelled poll must stop sleeping instead of waiting out the full
 * interval and issuing another request.
 */
function sleepAbortable(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise<void>((resolve, reject) => {
    if (signal?.aborted) {
      reject(abortReason(signal));
      return;
    }
    const timer = setTimeout(() => {
      detach();
      resolve();
    }, ms);
    const onAbort = () => {
      detach();
      reject(abortReason(signal));
    };
    const detach = () => {
      clearTimeout(timer);
      signal?.removeEventListener("abort", onAbort);
    };
    signal?.addEventListener("abort", onAbort);
  });
}

/**
 * Invoker is the L3 caller-side SDK. It talks to the Server REST API over
 * HTTP and is fully independent from the Provider Client.
 */
export class Invoker {
  private readonly config: InvokerConfig;
  private readonly schemas = new Map<string, object>();
  private readonly validators = new Map<string, ValidateFunction>();
  private readonly ajv = new Ajv({ allErrors: true });

  constructor(config: InvokerConfig) {
    if (!config || !config.baseUrl) {
      throw new Error("Invoker requires a baseUrl");
    }
    const rawBaseUrl = config.baseUrl.trim();
    if (/^tcp:\/\//i.test(rawBaseUrl)) {
      throw new Error("Invoker baseUrl must be an HTTP(S) Server address");
    }
    const withScheme = rawBaseUrl.includes("://")
      ? rawBaseUrl
      : `http://${rawBaseUrl}`;
    const parsed = new URL(withScheme);
    if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
      throw new Error("Invoker baseUrl must be an HTTP(S) Server address");
    }
    const path = parsed.pathname.replace(/\/+$/, "");
    parsed.pathname = path.endsWith("/api/v1") ? path : `${path || ""}/api/v1`;
    parsed.search = "";
    parsed.hash = "";
    this.config = {
      timeout: DEFAULT_TIMEOUT,
      ...config,
      baseUrl: parsed.toString().replace(/\/$/, ""),
    };
  }

  /**
   * Configure local JSON Schema (Draft-07) validation for a function's
   * payload. Validation runs before invoke/startTask network calls.
   */
  setSchema(functionId: string, schema: object): void {
    if (!functionId) throw new Error("setSchema requires a functionId");
    if (!schema || typeof schema !== "object") {
      throw new Error("setSchema requires a schema object");
    }
    this.schemas.set(functionId, schema);
    this.validators.delete(functionId);
  }

  /** Remove a previously configured schema. */
  clearSchema(functionId: string): void {
    this.schemas.delete(functionId);
    this.validators.delete(functionId);
  }

  private validatePayload(functionId: string, payload: unknown): void {
    const schema = this.schemas.get(functionId);
    if (!schema) return;
    let validate = this.validators.get(functionId);
    if (!validate) {
      validate = this.ajv.compile(schema);
      this.validators.set(functionId, validate);
    }
    const value = payload === undefined ? {} : payload;
    if (!validate(value)) {
      const messages = (validate.errors || []).map(
        (issue) => `${issue.instancePath || "/"} ${issue.message}`,
      );
      throw new InvokerError(
        `payload validation failed: ${messages.join("; ")}`,
        0,
        "schema_validation",
        validate.errors,
      );
    }
  }

  /**
   * Synchronously invoke a function and return its payload.
   * POST /functions/:id/invoke
   */
  async invoke(
    functionId: string,
    payload?: unknown,
    options?: InvokeTaskOptions,
  ): Promise<InvokeResult> {
    if (!functionId) throw new Error("invoke requires a functionId");
    this.validatePayload(functionId, payload);
    const timeout = options?.timeout ?? this.config.timeout ?? DEFAULT_TIMEOUT;
    try {
      return await withRetry(
        async () => {
          const { signal, cancel } = withTimeout(timeout, options?.signal);
          try {
            const res = await fetch(
              `${this.config.baseUrl}/functions/${encodeURIComponent(functionId)}/invoke`,
              {
                method: "POST",
                headers: buildHeaders(
                  this.config,
                  options,
                  options?.idempotencyKey
                    ? { "Idempotency-Key": options.idempotencyKey }
                    : undefined,
                ),
                body: JSON.stringify({ params: payload ?? {} }),
                signal,
              },
            );
            if (!res.ok) throw await parseError(res);
            const data: unknown = await res.json();
            const pending = pendingApprovalFrom(data);
            if (pending) {
              return {
                payload: undefined,
                traceId:
                  data && typeof data === "object" && typeof (data as Record<string, unknown>).traceId === "string"
                    ? ((data as Record<string, unknown>).traceId as string)
                    : undefined,
                approvalId: pending.approvalId,
                approvalWorkflow: pending.approvalWorkflow,
                approvalStatus: pending.status,
              };
            }
            if (!data || typeof data !== "object" || !("result" in data)) {
              throw new InvokerError(
                "server did not return a result",
                502,
                "no_result",
                data,
              );
            }
            const { result, traceId } = data as {
              result: unknown;
              traceId?: string;
            };
            return { payload: result, traceId };
          } finally {
            cancel();
          }
        },
        this.config.retry,
        options?.retry,
        "POST",
      );
    } catch (error) {
      if (error instanceof InvokerError && error.code === "schema_validation")
        throw error;
      throw error;
    }
  }

  /**
   * Start an asynchronous task and return its task id.
   * POST /tasks
   */
  async startTask(
    functionId: string,
    payload?: unknown,
    options?: InvokeTaskOptions,
  ): Promise<string> {
    if (!functionId) throw new Error("startTask requires a functionId");
    this.validatePayload(functionId, payload);
    const timeout = options?.timeout ?? this.config.timeout ?? DEFAULT_TIMEOUT;
    const body: Record<string, unknown> = {
      functionId,
      params: payload ?? {},
    };
    return withRetry(
      async () => {
        const { signal, cancel } = withTimeout(timeout, options?.signal);
        try {
          const res = await fetch(`${this.config.baseUrl}/tasks`, {
            method: "POST",
            headers: buildHeaders(
              this.config,
              options,
              options?.idempotencyKey
                ? { "Idempotency-Key": options.idempotencyKey }
                : undefined,
            ),
            body: JSON.stringify(body),
            signal,
          });
          if (!res.ok) throw await parseError(res);
          const data: unknown = await res.json();
          const pending = pendingApprovalFrom(data);
          if (pending) {
            throw new InvokerError(
              "request submitted for approval (no task dispatched)",
              200,
              "approval_required",
              data,
            );
          }
          const taskId =
            data && typeof data === "object"
              ? (data as Record<string, unknown>).taskId
              : undefined;
          if (typeof taskId !== "string" || !taskId) {
            throw new InvokerError(
              "server did not return a taskId",
              502,
              "no_task_id",
              data,
            );
          }
          return taskId;
        } finally {
          cancel();
        }
      },
      this.config.retry,
      options?.retry,
      "POST",
    );
  }

  /** Get the current Server-persisted task state. GET /tasks/:id */
  async getTaskStatus(
    taskId: string,
    options?: InvokeTaskOptions,
  ): Promise<TaskStatus> {
    if (!taskId) throw new Error("getTaskStatus requires a taskId");
    const timeout = options?.timeout ?? this.config.timeout ?? DEFAULT_TIMEOUT;
    return withRetry(
      async () => {
        const { signal, cancel } = withTimeout(timeout, options?.signal);
        try {
          const res = await fetch(
            `${this.config.baseUrl}/tasks/${encodeURIComponent(taskId)}`,
            {
              method: "GET",
              headers: buildHeaders(this.config, options),
              signal,
            },
          );
          if (!res.ok) throw await parseError(res);
          const data: unknown = await res.json();
          if (!data || typeof data !== "object") {
            throw new InvokerError(
              "server task status response must be an object",
              502,
              "invalid_task_status",
              data,
            );
          }
          const status = data as Omit<TaskStatus, "id"> & { id?: unknown };
          return {
            ...status,
            id: typeof status.id === "string" && status.id ? status.id : taskId,
          };
        } finally {
          cancel();
        }
      },
      this.config.retry,
      options?.retry,
      "GET",
    );
  }

  /**
   * Stream task lifecycle events as an async iterable. Polls /tasks/:id/events
   * with an increasing afterSeq cursor until the task reaches a terminal state.
   *
   * pollIntervalMs overrides the default 500ms poll cadence (useful in tests).
   *
   * AUD-080: each poll's timeout budget covers the response body read and
   * parse — the timer is only cleared after the body settles — and the
   * polling interval sleep honors the caller's cancellation signal, so a
   * cancelled poll stops sleeping and never sends another request.
   */
  async *streamTask(
    taskId: string,
    options?: InvokeTaskOptions & { pollIntervalMs?: number },
  ): AsyncIterable<TaskEvent> {
    if (!taskId) throw new Error("streamTask requires a taskId");
    const timeout = options?.timeout ?? this.config.timeout ?? DEFAULT_TIMEOUT;
    const signal = options?.signal;
    let afterSeq = 0;
    const terminal = new Set(["completed", "failed", "cancelled", "timed_out"]);
    // eslint-disable-next-line no-constant-condition
    while (true) {
      if (signal?.aborted) throw abortReason(signal);
      const url = new URL(
        `${this.config.baseUrl}/tasks/${encodeURIComponent(taskId)}/events`,
      );
      url.searchParams.set("after_seq", String(afterSeq));
      const { signal: timeoutSignal, cancel } = withTimeout(timeout, signal);
      let items: TaskEvent[] = [];
      let done = false;
      try {
        const res = await fetch(url.toString(), {
          method: "GET",
          headers: buildHeaders(this.config, options),
          signal: timeoutSignal,
        });
        if (!res.ok) throw await parseError(res);
        // The timeout stays armed through the body read/parse: a response
        // whose headers arrived but whose body stalls must still trip the
        // caller's budget (AUD-080).
        const data = (await res.json()) as {
          items?: TaskEvent[];
          done?: boolean;
        } | null;
        items = data?.items ?? [];
        done = Boolean(data?.done);
      } finally {
        cancel();
      }
      for (const ev of items) {
        if (ev.seq > afterSeq) afterSeq = ev.seq;
        yield ev;
        if (terminal.has(ev.type)) done = true;
      }
      if (done) return;
      // Poll interval: 500ms default, unless caller overrides via pollIntervalMs.
      const interval = options?.pollIntervalMs ?? 500;
      if (interval > 0) await sleepAbortable(interval, signal);
    }
  }

  /**
   * Cancel a running task.
   * POST /tasks/:id/cancel
   */
  async cancelTask(taskId: string, options?: InvokeTaskOptions): Promise<void> {
    if (!taskId) throw new Error("cancelTask requires a taskId");
    const timeout = options?.timeout ?? this.config.timeout ?? DEFAULT_TIMEOUT;
    const { signal, cancel } = withTimeout(timeout, options?.signal);
    try {
      const res = await fetch(
        `${this.config.baseUrl}/tasks/${encodeURIComponent(taskId)}/cancel`,
        {
          method: "POST",
          headers: buildHeaders(this.config, options),
          body: "{}",
          signal,
        },
      );
      if (!res.ok) throw await parseError(res);
    } finally {
      cancel();
    }
  }
}

/** Convenience constructor. */
export function createInvoker(config: InvokerConfig): Invoker {
  return new Invoker(config);
}

// EventEmitter kept for backward compatibility with callers that subscribe
// instead of using async iteration. Prefer `for await (const ev of streamTask())`.
export class InvokerEventSource extends EventEmitter {
  private cancelled = false;
  /** AUD-080: cancels streamTask so the polling-interval sleep wakes up. */
  private readonly ctrl = new AbortController();
  constructor(
    private invoker: Invoker,
    private taskId: string,
  ) {
    super();
  }
  async run(): Promise<void> {
    try {
      for await (const ev of this.invoker.streamTask(this.taskId, {
        signal: this.ctrl.signal,
      })) {
        if (this.cancelled) break;
        this.emit("event", ev);
        if (
          ["completed", "failed", "cancelled", "timed_out"].includes(ev.type)
        ) {
          this.emit("done", ev);
          return;
        }
      }
    } catch (err) {
      // After cancel() the abort itself is expected, not a stream failure.
      if (!this.cancelled) this.emit("error", err);
    }
  }
  cancel(): void {
    this.cancelled = true;
    this.ctrl.abort();
  }
}
