/** T9: frontend tracing of unbound functionIds -- replicates the server's deterministic mapping
 * (internal/function/openapi.DeriveFunctionID + internal/api/openapi.unboundFunctionID);
 * the two must align character for character (locking cases in __tests__/bindingDrawer.test.tsx):
 * operationId first; otherwise path segments joined with "."; then normalized to ^[a-z0-9][a-z0-9._-]*$.
 * The upload pipeline uses it to mint the unbound contract functionId, and the editor drawer uses it to
 * trace a canvas component's unbound function back to (sourceId, operationId) for in-place CreateBinding. */

export function unboundFunctionIdForOperation(
  operationId: string | undefined,
  path: string | undefined,
): string {
  const opId = (operationId ?? '').trim();
  let derived: string;
  if (opId !== '') {
    derived = opId;
  } else if (path !== undefined && path !== '') {
    // Go: strings.Split(strings.Trim(path, "/"), "/") -- trims only the leading/trailing "/", keeping empty segments
    derived = path
      .replace(/^\/+|\/+$/g, '')
      .split('/')
      .join('.');
  } else {
    derived = 'unknown.function';
  }
  return normalizeUnboundFunctionId(derived);
}

/** Normalize: lowercase-fold -> replace non-[a-z0-9._-] chars with "-" -> trim leading/trailing .-_ ->
 * prefix "fn-" when the first char is not a lowercase letter/digit; an empty string returns as-is (the server skips contract creation). */
function normalizeUnboundFunctionId(derived: string): string {
  const lowered = derived.trim().toLowerCase();
  let out = '';
  for (const ch of lowered) {
    out += /[a-z0-9._-]/.test(ch) ? ch : '-';
  }
  out = out.replace(/^[._-]+|[._-]+$/g, '');
  if (out === '') return '';
  return /^[a-z0-9]/.test(out) ? out : `fn-${out}`;
}
