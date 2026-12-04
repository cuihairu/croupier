/**
 * Stable-code extraction for API errors (T8/D2).
 *
 * Response contract: the HTTP status expresses the error class (409 = conflict), body.error is the frontend's
 * branchable snake_case stable code, and message is the user-readable text. umi request throws a ResponseError
 * for non-2xx (the .data is the response body; some wrappers hang it on .response.data); this function takes the
 * stable code from there for the render layer to branch on, falling back in the same scope as execFeedback.errorBody / utils/errors.
 */

type ErrorLike = { data?: unknown; response?: { data?: unknown } };

/** Extracts the stable error code (e.g. executor_unbound / binding_stale); returns '' when the body is not structured. */
export function extractApiErrorCode(err: unknown): string {
  if (err && typeof err === 'object') {
    const like = err as ErrorLike;
    // Same scope as utils/errors: prefer .response.data (the real response body of the
    // axios 1.x ResponseError), then fall back to .data (some umi wrappers); keeps the two from reading different bodies.
    const data = like.response?.data ?? like.data;
    if (data && typeof data === 'object') {
      const code = (data as { error?: unknown }).error;
      if (typeof code === 'string' && code) return code;
    }
  }
  return '';
}

/** Whether the request result is "unknown" (D4 timeout/network interruption): the transport failed and the request
 * may already have executed on the server, so it must not be retried blindly with a "failed" prompt. umi request
 * throws ResponseError for non-2xx (with .data/.response the server has answered = the result is known -- even copy
 * containing timeout does not count as unknown); the transport layer throws TypeError ("Failed to fetch") /
 * AbortError or errors carrying "timeout" -- such requests may already have reached the server, a write's result
 * is unknown, and the only safe retry is via the idempotency key or querying the execution status. */
export function isResultUnknownError(err: unknown): boolean {
  if (!err || typeof err !== 'object') return false;
  const like = err as ErrorLike & { name?: unknown; message?: unknown; response?: unknown };
  if (like.data !== undefined || like.response !== undefined) return false;
  if (like.name === 'AbortError') return true;
  if (typeof like.message === 'string') {
    const m = like.message.toLowerCase();
    if (m.includes('timeout') || m.includes('failed to fetch') || m.includes('network error')) {
      return true;
    }
  }
  return false;
}
