#!/usr/bin/env python3
"""Reference credentialed management-protocol probe plugin.

PROBE-001 DEMO track (per the 2026-12-04 user direction): the plugin
speaks an authenticated operator HTTP protocol — POST /api/v1/auth/login
with a username/password pair, then an authenticated read-only GET — the
shape of a game studio's private management API. The Croupier demo stack
(bootstrap admin account) stands in for the studio-provided
protocol+credentials pair that remains user-gated.

Host payload: {"url": "http://127.0.0.1:18780", "verifyPath":
"/api/v1/games"} — verifyPath optional, defaulting to /api/v1/games.

Credentials ride the Check call only: the host resolves secretEnv
references and delivers them keyed by env var name; this plugin expects
DEMO_GM_USERNAME and DEMO_GM_PASSWORD. It uses them in-process and never
echoes them — detail reports the token's byte length, and error strings
are status/transport facts only.

The internal request budget is 80% of the host deadline so the plugin
answers before the host-side degradation races it.
"""

from __future__ import annotations

import json
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path

if __package__ in (None, ""):
    sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

import croupier_plugin as cp  # noqa: E402

PLUGIN_NAME = "probe-demo-gm"
PLUGIN_VERSION = "1.0.0"

DEFAULT_VERIFY_PATH = "/api/v1/games"
MAX_BODY_BYTES = 1 << 20


class ProbeDemoGMPlugin(cp.ProbePlugin):
    def describe(self) -> tuple[str, str]:
        return PLUGIN_NAME, PLUGIN_VERSION

    def check(self, call: cp.CheckInput) -> cp.CheckResult:
        started = time.monotonic()

        def ms() -> int:
            return int((time.monotonic() - started) * 1000)

        try:
            payload = json.loads(call.payload_json) if call.payload_json else {}
        except ValueError:
            payload = {}
        url = ""
        verify_path = ""
        if isinstance(payload, dict):
            url = str(payload.get("url") or "").strip().rstrip("/")
            verify_path = str(payload.get("verifyPath") or "").strip()
        if not url:
            return cp.FailResult(
                "configuration: payload must contain url (verifyPath optional, default /api/v1/games)",
                latency_ms=ms(),
            )
        if not (url.startswith("http://") or url.startswith("https://")):
            return cp.FailResult(
                "configuration: url must be an absolute http(s) address",
                latency_ms=ms(),
            )
        if not verify_path:
            verify_path = DEFAULT_VERIFY_PATH
        if not verify_path.startswith("/"):
            return cp.FailResult(
                "configuration: verifyPath must start with /",
                latency_ms=ms(),
            )

        # Credential keys are the secretEnv reference names the host
        # resolved (controller.resolveCredentials keys the map by env name).
        username = call.credentials.get("DEMO_GM_USERNAME", "")
        password = call.credentials.get("DEMO_GM_PASSWORD", "")
        if not username or not password:
            return cp.FailResult(
                "configuration: credentials must provide DEMO_GM_USERNAME and DEMO_GM_PASSWORD",
                latency_ms=ms(),
            )

        # 80% request budget: answer before the host deadline.
        timeout_s = max(0.05, call.timeout_ms * 0.8 / 1000.0)

        login_body = json.dumps(
            {"username": username, "password": password}
        ).encode("utf-8")
        try:
            req = urllib.request.Request(
                url + "/api/v1/auth/login",
                data=login_body,
                headers={"Content-Type": "application/json"},
                method="POST",
            )
            with urllib.request.urlopen(req, timeout=timeout_s) as resp:
                body = resp.read(MAX_BODY_BYTES)
                status = resp.status
        except urllib.error.HTTPError as exc:
            return cp.FailResult(
                f"login status={exc.code}", latency_ms=ms()
            )
        except (urllib.error.URLError, OSError) as exc:
            # Transport facts only — the request body carried the password.
            return cp.FailResult(
                f"login transport: {exc.reason if isinstance(exc, urllib.error.URLError) else exc}",
                latency_ms=ms(),
            )
        if status != 200:
            return cp.FailResult(f"login status={status}", latency_ms=ms())
        try:
            token = str(json.loads(body).get("token") or "")
        except ValueError:
            token = ""
        if not token:
            return cp.FailResult(
                "login response missing token", latency_ms=ms()
            )

        try:
            req2 = urllib.request.Request(
                url + verify_path,
                headers={"Authorization": f"Bearer {token}"},
                method="GET",
            )
            with urllib.request.urlopen(req2, timeout=timeout_s) as resp2:
                status2 = resp2.status
                resp2.read(MAX_BODY_BYTES)
        except urllib.error.HTTPError as exc:
            return cp.FailResult(
                f"verify status={exc.code}", latency_ms=ms()
            )
        except (urllib.error.URLError, OSError) as exc:
            return cp.FailResult(
                f"verify transport: {exc.reason if isinstance(exc, urllib.error.URLError) else exc}",
                latency_ms=ms(),
            )
        if status2 != 200:
            return cp.FailResult(f"verify status={status2}", latency_ms=ms())

        detail = (
            f"probe-demo-gm login ok verified {verify_path} status=200 token={len(token)}B"
        )
        return cp.PassResult(status=200, latency_ms=ms(), detail=detail)


def main() -> None:
    cp.serve_probe_plugin(ProbeDemoGMPlugin())


if __name__ == "__main__":
    main()
