/**
 * OTel trace propagation (phase one, dependency-free).
 *
 * The platform carries the W3C `traceparent` plus a redundant plaintext `trace_id` in the invoke
 * handler context JSON (see docs/architecture/sdk-otel-propagation.md). This module provides read
 * helpers -- the game side can use them for log correlation, or hook into its own OTel setup
 * (the SDK ships no exporter/automatic instrumentation).
 */

/** Extracts the W3C traceparent from the handler context JSON (empty string when absent). */
export function traceParentFromContext(contextJson: string): string {
  return readTraceField(contextJson, "traceparent");
}

/** Extracts the plaintext trace_id from the handler context JSON (empty string when absent). */
export function traceIdFromContext(contextJson: string): string {
  return readTraceField(contextJson, "traceId");
}

function readTraceField(contextJson: string, field: string): string {
  if (!contextJson) return "";
  try {
    const parsed: unknown = JSON.parse(contextJson);
    if (parsed && typeof parsed === "object" && field in parsed) {
      const value: unknown = (parsed as Record<string, unknown>)[field];
      return typeof value === "string" ? value.trim() : "";
    }
  } catch {
    // A non-JSON context counts as having no trace fields
  }
  return "";
}
