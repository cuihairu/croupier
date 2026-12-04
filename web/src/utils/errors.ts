type ErrorPayload = {
  message?: unknown;
  error?: unknown;
  details?: unknown;
};

type RequestLikeError = {
  data?: ErrorPayload;
  info?: { data?: ErrorPayload };
  response?: { data?: ErrorPayload };
  message?: unknown;
};

function firstString(values: unknown[]): string | undefined {
  return values.find((item): item is string => typeof item === 'string' && item.trim().length > 0);
}

function errorPayloadOf(error: unknown): ErrorPayload | undefined {
  if (!error || typeof error !== 'object') return undefined;
  const err = error as RequestLikeError;
  if (err.response?.data && typeof err.response.data === 'object') return err.response.data;
  if (err.data && typeof err.data === 'object') return err.data;
  if (err.info?.data && typeof err.info.data === 'object') return err.info.data;
  return undefined;
}

/** Extracts the stable error code (the error field) from the backend's unified error body, e.g. "mfa_required". */
export function extractErrorCode(error: unknown): string | undefined {
  const payload = errorPayloadOf(error);
  if (!payload) return undefined;
  if (typeof payload.error === 'string' && payload.error) return payload.error;
  return undefined;
}

/** Whether this is an MFA second-factor-required error (login 401 + error=mfa_required). */
export function isMfaRequiredError(error: unknown): boolean {
  return extractErrorCode(error) === 'mfa_required';
}

// #51c second batch: 403 + error=email_not_verified (login blocked because the registered email is unverified).
export function isEmailNotVerifiedError(error: unknown): boolean {
  return extractErrorCode(error) === 'email_not_verified';
}

export function extractErrorMessage(error: unknown, fallback: string): string {
  if (!error || typeof error !== 'object') return fallback;
  const err = error as RequestLikeError;
  return (
    firstString([
      err.data?.message,
      err.info?.data?.message,
      err.response?.data?.message,
      err.response?.data?.error,
      err.message,
    ]) || fallback
  );
}

export type ApiErrorDetail = {
  field: string;
  message: string;
};

/**
 * Extracts the details field from the backend's unified error body ({ field path: reason } or a form-style array),
 * for showing the user structured failure reasons (the API Response Contract).
 */
export function extractErrorDetails(error: unknown): ApiErrorDetail[] {
  const payload = errorPayloadOf(error);
  const raw = payload?.details;
  if (!raw) return [];
  const out: ApiErrorDetail[] = [];
  if (Array.isArray(raw)) {
    for (const item of raw) {
      if (!item || typeof item !== 'object') continue;
      const entry = item as Record<string, unknown>;
      const field = typeof entry.field === 'string' ? entry.field : '';
      const message = typeof entry.message === 'string' ? entry.message : '';
      if (field || message) out.push({ field, message });
    }
    return out;
  }
  if (typeof raw === 'object') {
    for (const [key, value] of Object.entries(raw as Record<string, unknown>)) {
      const message = typeof value === 'string' ? value : JSON.stringify(value);
      out.push({ field: key, message });
    }
  }
  return out;
}

/**
 * Renders details into a `field: reason` multi-line text (for the description area of a Modal/notification).
 */
export function formatErrorDetails(error: unknown, separator = '\n'): string {
  return extractErrorDetails(error)
    .map(({ field, message }) => (field ? `${field}: ${message}` : message))
    .join(separator);
}

/**
 * Decides whether the error is a structured validation failure (details non-empty), used to choose whether to show the detail UI.
 */
export function hasErrorDetails(error: unknown): boolean {
  return extractErrorDetails(error).length > 0;
}
