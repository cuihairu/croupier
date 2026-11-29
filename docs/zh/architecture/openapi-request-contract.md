# OpenAPI 3.x 请求契约

> **说明（2026-11-29）**：本页是英文 canonical 规范的**摘要版**，仅保留规范表示与调用输入两节。
> 抽取规则、面向操作者的输入投影、兼容边界、SUI-008/009/010（引用解析/方言归一/字段方向）、
> 执行期映射与已知边界等完整章节见英文主文档 [docs/architecture/openapi-request-contract.md](../../architecture/openapi-request-contract.md)；两文暂不对齐全文。

Source 按 operation 存储 `request`，Provider 对同一份文档派生同一个结构。它描述 HTTP 请求。页面布局、组件及样式继续通过数据库中的 UI 配置管理。

## 规范表示

- `parameters[]` 按位置和名称区分参数，保留 `in`、`name`、`required`、`schema`、`style`、`explode`、`allowReserved` 与 `allowEmptyValue`。使用 `content` 声明的参数记录各媒体类型及 schema，采用独立的序列化方式。
- operation 的同位置同名参数覆盖 path-item 的声明。名称保留原拼写，HTTP header 名称比较忽略大小写。JSON Pointer 指向采用的声明，引用保留目标地址。
- query 和 cookie 默认 `form`，path 和 header 默认 `simple`。`form` 默认 `explode: true`，其他 style 默认 `false`。参见 [OpenAPI 3.0.4 Parameter Object](https://spec.openapis.org/oas/v3.0.4.html#parameter-object)。
- `body` 保留请求体是否必填、声明位置及每个 `content[mediaType].schema`。schema 保留根类型及根级约束。JSON 值的缺省与显式 `null` 分开表达。请求体媒体类型按执行器能力确定性选择（SUI-007）：可执行集为 `application/json` 与 RFC-6839 `application/*+json` 后缀；`application/json` 优先，其余按字典序决胜，同一文档重复导入恒选中同一媒体类型；选中项原样作为 `Content-Type` 发送；声明了请求体但无一可执行时不设 body 槽，投影记录 `openapi_request_body_no_executable_media`（warning，`field`=`body`），执行器对存量不可执行契约以同样原因拒绝调用。表单与 multipart 序列化仍由 provider 的 `request_body` 配置选择（SUI-012/013）：并在请求体类型配置为表单时发送 `application/x-www-form-urlencoded`（SUI-012）：值经 `url.Values.Encode` 转义（空格为 `+`）、列表值保持同一 key 多个 entry、嵌套对象用展开式 `key[subkey]=value`；配置为 multipart 时发送 `multipart/form-data`（SUI-013，文件字段为 `{filename, content}` 上传对象、`content` 为 data URL 或原始 base64，上游收到解码后的字节）。但 Web Upload 控件仍产出文件 **URL** 而非文件字节，生成页面尚无法交付序列化所需载荷，故 multipart 在兼容性分级中保持 `manual`（SUI-047 矩阵跟踪）。
- Source 将契约随 operation 快照存储。旧 Source 行可以从已保存的 OpenAPI 文档重新派生。引用解析和独立 schema 的可执行边界由后续任务覆盖。

## 调用输入与兼容

无歧义的对象可以继续使用已有顶层字段。平铺只适用于名称唯一且能保留业务约束的对象。当参数发生同名冲突，或合并会丢失根级约束、请求体存在性等语义时，新的契约使用按位置分组的输入，如 `{"path":{"id":"p1"},"query":{"filter":"active"},"body":{"filter":2}}`。根数组和标量放在 `body`，可同时携带独立的 `query`。投影选择由请求契约决定，字段日志与诊断携带 operation ID 和声明位置。

显式 Provider 配置和 Swagger 2.0 继续使用既有映射。新派生的兼容诊断需在上传、重读及重新导入时可查。参数序列化组合、复杂引用及默认 UI 生成状态由后续任务覆盖（媒体类型协商已由 SUI-007 覆盖）。

**历史备注（2026-11-26）：**SUI-006 序列化器曾在 1deb91baf 合并中被静默丢弃（朴素序列化、无百分号编码、cookie 不发送），SUI-048 已按驱动自有 `RequestParameter` 类型重落地，下列行为恢复为现源真值。仍保留的设计边界：分组投影信封（`$.path` / `$.query` 子对象）不做执行链解包，执行器在 Call 入口 fail-closed 显式拒绝（`requires location-grouped input`），不静默丢参。详见[支持矩阵](./openapi-sdk-descriptor-v2.md)与英文[执行时映射](../../architecture/openapi-request-contract.md#execution-time-mapping)。

[共享 fixture](https://github.com/cuihairu/croupier/blob/main/testdata/openapi/sui-request.yaml) 包含 path-item 继承、operation 覆盖、必填 header、cookie、query/body 同名，以及带 query 的根数组和标量。
