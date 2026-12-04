# PROBE-001 DEMO verification evidence (2026-12-04)

Per the 2026-12-04 user direction, PROBE-001's "real game protocol +
credentials" acceptance is verified in DEMO scope: the Croupier demo stack
(bootstrap admin account, credentials delivered via env at run time, never
embedded in any binary) stands in for the studio-provided pair, which
remains user-gated.

## What was verified

The reference `probe-demo-gm` plugin in three languages (Go / Python /
JavaScript) speaks an authenticated operator HTTP protocol through the real
go-plugin handshake:

1. `POST /api/v1/auth/login` with a username/password pair from the host
   Check call (credentials keyed by secretEnv reference names
   `DEMO_GM_USERNAME` / `DEMO_GM_PASSWORD`),
2. an authenticated read-only `GET /api/v1/games` with the returned
   Bearer token.

Driven by `sdks/plugins/hostdriver` (`-mode probe -scenario probe-demo-gm`),
which asserts the outcomes; pytest/jest only provision the toolchains.

## Results

### Mock scenario (in-driver httptest demo surface) — all three languages

| language | command | result |
| --- | --- | --- |
| Go | `demogmprobe` binary | `PASS probe-demo-gm: login ok=true (... verified /api/v1/games status=200 token=26B); wrong-password business failure ("login status=401"); missing ref cause="plugin_credential_missing: ..."` |
| Python | `python3 probe_demo_gm.py` | pytest `tests/test_integration_go_host.py` 1 passed (scenario parametrized) |
| JS | `node dist/examples/probe_demo_gm.js` | jest `test/integration_go_host.test.ts` "probe-demo-gm" 1 passed |

- `go-mock-scenario.log` — Go mock scenario, three legs (good credentials /
  wrong password as a business failure / missing secretEnv reference as a
  degradation cause before launch).
- Go unit tests: `agents/synthetics/pluginhost/examples/demogmprobe` 5
  cases (ok path masks credentials, wrong password business failure, verify
  failure reported, 6 configuration errors, describe).

### Real demo stack (192.168.5.5:18780) — all three languages PASS

| language | evidence file | result line |
| --- | --- | --- |
| Go | `go-real-stack.log` | `PASS probe-demo-gm: real demo target http://192.168.5.5:18780 answered: probe-demo-gm login ok verified /api/v1/games status=200 token=235B` |
| Python | `python-real-stack.log` | same PASS line, plugin `probe_demo_gm.py` |
| JS | `js-real-stack.log` | same PASS line, plugin `probe_demo_gm.js` |

### Negative: wrong password against the real stack is a business failure

- `go-wrong-password-negative.log` — hostdriver exits non-zero with
  `FAIL probe-demo-gm: real demo-gm check: ok=false status=0 error="login status=401"`.
  A wrong password never fabricates a pass.

### Credential boundary

Every log in this directory was scanned for the demo credentials before
being copied: zero hits. The plugin detail strings report the token's byte
length only (`token=235B`); error strings carry status/transport facts
only; the host-side redactor additionally scrubs resolved credential values
from plugin output.

## Test suites at commit time

- `go-test-suites.log` — `go test ./agents/synthetics/pluginhost/...
  ./sdks/plugins/hostdriver/...` all ok (pluginhost 5.0s, demogmprobe
  0.01s, mcslpprobe, hostdriver).
- `python-test-suite.log` — pytest 29 passed.
- `js-test-suite.log` — jest 6 suites / 67 tests passed (includes the new
  probe-demo-gm integration case).

## Remaining boundary (unchanged)

A real game studio's private management protocol and production
credentials remain user-gated; DEMO verification per the 2026-12-04
direction covers protocol shape, credential transport, scrubbing, and
failure semantics against a live authenticated service.
