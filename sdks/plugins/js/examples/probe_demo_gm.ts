/**
 * Reference credentialed management-protocol probe plugin.
 *
 * PROBE-001 DEMO track (per the 2026-12-04 user direction): the plugin
 * speaks an authenticated operator HTTP protocol — POST /api/v1/auth/login
 * with a username/password pair, then an authenticated read-only GET — the
 * shape of a game studio's private management API. The Croupier demo stack
 * (bootstrap admin account) stands in for the studio-provided
 * protocol+credentials pair that remains user-gated.
 *
 * Host payload: {"url": "http://127.0.0.1:18780", "verifyPath":
 * "/api/v1/games"} — verifyPath optional, defaulting to /api/v1/games.
 *
 * Credentials ride the Check call only: the host resolves secretEnv
 * references and delivers them keyed by env var name; this plugin expects
 * DEMO_GM_USERNAME and DEMO_GM_PASSWORD. It uses them in-process and never
 * echoes them — detail reports the token's byte length, and error strings
 * are status/transport facts only.
 *
 * The internal request budget is 80% of the host deadline so the plugin
 * answers before the host-side degradation races it.
 */

import * as http from "node:http";
import * as url from "node:url";
import { performance } from "node:perf_hooks";
import {
  failResult,
  passResult,
  serve,
  type CheckOutcome,
  type ProbeCall,
  type ProbePlugin,
} from "../src";

const PLUGIN_NAME = "probe-demo-gm";
const PLUGIN_VERSION = "1.0.0";

const DEFAULT_VERIFY_PATH = "/api/v1/games";
const MAX_BODY_BYTES = 1 << 20;

interface DemoGMPayload {
  url?: unknown;
  verifyPath?: unknown;
}

interface HttpRequestOutcome {
  status: number;
  body: Buffer;
}

/** One HTTP round trip with an explicit ms budget; errors are transport facts. */
function request(
  method: string,
  fullUrl: string,
  headers: Record<string, string>,
  body: Buffer | null,
  budgetMs: number,
): Promise<HttpRequestOutcome> {
  return new Promise((resolve, reject) => {
    const parsed = new url.URL(fullUrl);
    const req = http.request(
      {
        method,
        hostname: parsed.hostname,
        port: parsed.port,
        path: parsed.pathname + parsed.search,
        headers,
      },
      (res) => {
        const chunks: Buffer[] = [];
        let size = 0;
        res.on("data", (chunk: Buffer) => {
          size += chunk.length;
          if (size <= MAX_BODY_BYTES) chunks.push(chunk);
        });
        res.on("end", () =>
          resolve({ status: res.statusCode ?? 0, body: Buffer.concat(chunks) }),
        );
        res.on("error", reject);
      },
    );
    req.setTimeout(budgetMs, () => {
      req.destroy(new Error(`timed out after ${budgetMs}ms`));
    });
    req.on("error", reject);
    if (body !== null) req.write(body);
    req.end();
  });
}

const probe: ProbePlugin = {
  describe: () => ({ name: PLUGIN_NAME, version: PLUGIN_VERSION }),
  check: async (call: ProbeCall): Promise<CheckOutcome> => {
    const started = performance.now();
    const ms = (): number => Math.round(performance.now() - started);

    let payload: DemoGMPayload = {};
    try {
      payload = (call.payloadJson ? JSON.parse(call.payloadJson) : {}) as DemoGMPayload;
    } catch {
      payload = {};
    }
    const base = typeof payload.url === "string" ? payload.url.trim().replace(/\/+$/, "") : "";
    let verifyPath = typeof payload.verifyPath === "string" ? payload.verifyPath.trim() : "";
    if (!base) {
      return failResult(
        "configuration: payload must contain url (verifyPath optional, default /api/v1/games)",
        { latencyMs: ms() },
      );
    }
    if (!/^https?:\/\//.test(base)) {
      return failResult("configuration: url must be an absolute http(s) address", {
        latencyMs: ms(),
      });
    }
    if (!verifyPath) verifyPath = DEFAULT_VERIFY_PATH;
    if (!verifyPath.startsWith("/")) {
      return failResult("configuration: verifyPath must start with /", { latencyMs: ms() });
    }

    // Credential keys are the secretEnv reference names the host resolved
    // (controller.resolveCredentials keys the map by env var name).
    const username = call.credentials.DEMO_GM_USERNAME ?? "";
    const password = call.credentials.DEMO_GM_PASSWORD ?? "";
    if (!username || !password) {
      return failResult(
        "configuration: credentials must provide DEMO_GM_USERNAME and DEMO_GM_PASSWORD",
        { latencyMs: ms() },
      );
    }

    // 80% request budget: answer before the host deadline.
    const budgetMs = Math.max(50, call.timeoutMs * 0.8);

    let login: HttpRequestOutcome;
    try {
      login = await request(
        "POST",
        `${base}/api/v1/auth/login`,
        { "Content-Type": "application/json" },
        Buffer.from(JSON.stringify({ username, password }), "utf8"),
        budgetMs,
      );
    } catch (exc) {
      // Transport facts only — the request body carried the password.
      return failResult(`login transport: ${(exc as Error).message}`, { latencyMs: ms() });
    }
    if (login.status !== 200) {
      return failResult(`login status=${login.status}`, { latencyMs: ms() });
    }
    let token = "";
    try {
      token = String((JSON.parse(login.body.toString("utf8")) as { token?: unknown }).token ?? "");
    } catch {
      token = "";
    }
    if (!token) {
      return failResult("login response missing token", { latencyMs: ms() });
    }

    let verify: HttpRequestOutcome;
    try {
      verify = await request(
        "GET",
        `${base}${verifyPath}`,
        { Authorization: `Bearer ${token}` },
        null,
        budgetMs,
      );
    } catch (exc) {
      return failResult(`verify transport: ${(exc as Error).message}`, { latencyMs: ms() });
    }
    if (verify.status !== 200) {
      return failResult(`verify status=${verify.status}`, { latencyMs: ms() });
    }

    return passResult({
      status: 200,
      latencyMs: ms(),
      detail: `probe-demo-gm login ok verified ${verifyPath} status=200 token=${token.length}B`,
    });
  },
};

serve(probe);
