# PROBE-001 DEMO 验证证据（2026-12-04）

按 2026-12-04 用户令，PROBE-001 的「真实游戏协议 + 凭据」验收按 DEMO 口径收口：
以 Croupier demo 栈（bootstrap admin 账号，凭据运行时经 env 传入、不入任何二进制）
替代接入方提供的协议/凭据对——后者仍为 user-gated。

## 验证内容

参考插件 `probe-demo-gm` 三语言（Go / Python / JavaScript）经真实 go-plugin 握手，
走一条持鉴权的运营 HTTP 协议：

1. `POST /api/v1/auth/login`，用户名/口令对来自宿主 Check 调用（凭据以 secretEnv
   引用名 `DEMO_GM_USERNAME` / `DEMO_GM_PASSWORD` 为键）；
2. 带返回的 Bearer token 做只读 `GET /api/v1/games`。

由 `sdks/plugins/hostdriver` 驱动（`-mode probe -scenario probe-demo-gm`）并断言
结果；pytest/jest 只负责搭工具链。

## 结果

### Mock 场景（驱动内 httptest demo 面）——三语言全通

| 语言 | 命令 | 结果 |
| --- | --- | --- |
| Go | `demogmprobe` 二进制 | `PASS probe-demo-gm: login ok=true (... verified /api/v1/games status=200 token=26B)`；错口令=业务失败（"login status=401"）；缺引用 cause="plugin_credential_missing: ..." |
| Python | `python3 probe_demo_gm.py` | pytest `tests/test_integration_go_host.py` 1 passed（场景参数化） |
| JS | `node dist/examples/probe_demo_gm.js` | jest `test/integration_go_host.test.ts` "probe-demo-gm" 1 passed |

- `go-mock-scenario.log` — Go mock 场景三腿（好凭据 / 错口令业务失败 /
  缺 secretEnv 引用在启动前给降级原因）。
- Go 单测：`agents/synthetics/pluginhost/examples/demogmprobe` 5 用例（ok 路径
  脱敏、错口令业务失败、verify 失败上报、6 类配置错误、describe）。

### 真实 demo 栈（192.168.5.5:18780）——三语言全 PASS

| 语言 | 证据文件 | 结果行 |
| --- | --- | --- |
| Go | `go-real-stack.log` | `PASS probe-demo-gm: real demo target http://192.168.5.5:18780 answered: probe-demo-gm login ok verified /api/v1/games status=200 token=235B` |
| Python | `python-real-stack.log` | 同 PASS 行，插件 `probe_demo_gm.py` |
| JS | `js-real-stack.log` | 同 PASS 行，插件 `probe_demo_gm.js` |

### 负向：真栈错口令=业务失败

- `go-wrong-password-negative.log` — hostdriver 退出非零
  `FAIL probe-demo-gm: real demo-gm check: ok=false status=0 error="login status=401"`。
  错口令绝不伪造通过。

### 凭据边界

本目录每份日志复制进来之前都扫过 demo 凭据：零命中。插件 detail 只报 token 字节长度
（`token=235B`）；error 只带 status/transport 事实；宿主侧 redactor 另行擦除已解析的
凭据值。

## 提交时点的测试套件

- `go-test-suites.log` — `go test ./agents/synthetics/pluginhost/...
  ./sdks/plugins/hostdriver/...` 全 ok（pluginhost 5.0s、demogmprobe 0.01s、
  mcslpprobe、hostdriver）。
- `python-test-suite.log` — pytest 29 passed。
- `js-test-suite.log` — jest 6 套件 / 67 用例通过（含新 probe-demo-gm 集成用例）。

## 剩余边界（不变）

真实游戏方私有管理协议与生产凭据仍为 user-gated；按 2026-12-04 口径的 DEMO 验证
覆盖协议形态、凭据运输、脱敏与失败语义对活体鉴权服务的验证，不等价于生产协议验收。
