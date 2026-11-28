"""OTel trace propagation (phase one, dependency-free).

The platform carries W3C ``traceparent`` and a redundant plaintext ``trace_id``
in the invoke handler context JSON (i.e. serialized metadata); see
docs/architecture/sdk-otel-propagation.md. This module provides read helpers so
game teams can correlate logs or plug into their own OTel setup (the SDK ships no
exporter/auto-instrumentation).
"""

from __future__ import annotations

import json
from typing import Any, Dict

METADATA_TRACEPARENT = "traceparent"
METADATA_TRACE_ID = "traceId"


def trace_parent_from_context(context_json: str) -> str:
    """Extract the W3C traceparent from handler context JSON (empty string if absent)."""
    return _field(context_json, METADATA_TRACEPARENT)


def trace_id_from_context(context_json: str) -> str:
    """Extract the plaintext trace_id from handler context JSON (empty string if absent).

    Can be concatenated directly into game-side logs/error messages to query the whole
    trace in Jaeger/Grafana.
    """
    return _field(context_json, METADATA_TRACE_ID)


def _field(context_json: str, key: str) -> str:
    if not context_json:
        return ""
    try:
        parsed: Any = json.loads(context_json)
    except (TypeError, ValueError):
        return ""
    if not isinstance(parsed, dict):
        return ""
    value = parsed.get(key)
    if isinstance(value, str):
        return value.strip()
    return ""


__all__ = [
    "METADATA_TRACEPARENT",
    "METADATA_TRACE_ID",
    "trace_parent_from_context",
    "trace_id_from_context",
]
