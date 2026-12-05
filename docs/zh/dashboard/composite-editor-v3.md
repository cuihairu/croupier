---
title: 组合页编辑器 V3 使用与扩展指南
---

# 组合页编辑器 V3（组件化）

> 状态：**已上线全量**（V3 计划 + V3.1 边界清零：动作链/弹窗分组多组件/容器子级交互/回读增强/多选/撤销重做/右键菜单）

> 设计依据：V3 计划｜[参考产品对比分析](./editor-reference-analysis.md)｜spec 模型见 [Dashboard 页面模型](../architecture/dashboard-page-model.md) CompositePage 节
> 参考样品：[amis-editor](http://192.168.5.5:8001)、[Appsmith](http://192.168.5.5:8002)

## 1. 功能全景

| 模块                   | 能力                                                                                                                                                                                             |
| ---------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| 入口                   | 提案收件箱「创建组合页」/ 页面管理列表 composite 页「编辑」（**回读已有页面**）                                                                                                                  |
| 组件面板（左）         | 函数组件（按资源分组、scaffold 按契约实例化）+ 基础组件（按钮/弹窗/容器/文本）；空 scope 引导切换                                                                                                |
| 大纲（左 Tab）         | 组件树导航，点击定位                                                                                                                                                                             |
| 添加                   | 点击（根末尾）/ 拖拽（**落点指示线**；拖到容器上按 allowedChildren 契约进 children（非法子类型回退为容器后插入）；拖到弹窗占位卡进弹窗）                                                         |
| 同函数多实例           | 同一函数可拖 N 个组件（key 自动 `fid`/`fid-2`…），分别配置                                                                                                                                       |
| 换绑                   | 属性面板「函数（可换绑）」全量下拉；换绑后组件重新 scaffold                                                                                                                                      |
| 画布                   | 拖拽排序、右缘调宽（4-24 栅格）、**右键菜单**（上移/下移/选择父容器/复制/删除）、容器子级点选/删除/同级移动                                                                                      |
| 多选                   | **Shift+点选**累积（高亮+计数），普通点击=单选（清空多选）→ 顶栏「删除所选」批量删除；删除/撤销/重做后按存活节点自动清理悬空选中                                                                 |
| 撤销/重做              | 顶栏 ↩/↪ + **Ctrl+Z / Ctrl+Shift+Z**（50 步快照，覆盖全部树变更）                                                                                                                                |
| 弹窗                   | 栅格占位卡 → **双击/「进入弹窗编辑」切换画布为弹窗内部**（面包屑「页面 / 弹窗名」返回）；内部可放多个函数表单                                                                                    |
| 属性面板（右）         | rjsf schema 驱动；**「配置/动作」两 Tab**（Appsmith 式；选中按钮自动切「动作」Tab）；标题/宽度/自动执行/展示方式/列勾选（Checkbox）/成功后刷新                                                   |
| 行操作                 | 表格属性面板可视化配置：行尾按钮 → 弹窗，行字段→表单参数映射下拉，危险标记                                                                                                                       |
| 动作链                 | 按钮主动作 + **后续动作列表**（执行/刷新/关弹窗/跳转/提示，按序执行，执行类步骤失败即中止后续步骤，步骤可带参数来源）                                                                            |
| **通用事件**           | 全组件事件（WinForms 式）：button=点击；**表格=行点击/行选中**（携带行数据上下文）；**表单=成功后/失败时**；文本/字段卡=点击——「动作」Tab 自动出现                                               |
| **动作类型**           | 6 种：打开弹窗（重复点击=toggle 关闭）/ 关闭弹窗 / 执行 / 刷新 / 跳转链接(url) / 提示消息(文案)；删除目标节点后绑定自动清理（按钮徽标恢复「点击绑定动作」）                                      |
| **执行参数**           | run/refresh 动作参数来源：`参数=节点.字段`（取组件输出）/ `参数=row.字段`（事件行）/ 字面量                                                                                                      |
| **条件显示（U10）**    | 属性面板「显示条件」：表达式 <code v-pre>{{变量.路径}}</code>（变量补全）+ 运算符（等于/不等于/有值）+ 比较值；条件不满足时区块发布页不渲染（执行照常）                                          |
| **级联失败策略（U9）** | 属性面板「级联失败策略」（设 refreshOn 的函数组件）：上游执行失败时本区块**暂停级联（默认，提示）**/ 清空数据 / 保留旧数据——均不重跑；上游恢复后级联自动续跑                                     |
| 数据试跑               | 底部数据面板：选中函数组件一键执行（Appsmith Query 面板形态），结果表格/JSON 即席展示                                                                                                            |
| 预览                   | 顶栏切换，**复用发布渲染器**——autoRun 执行/弹窗提交/刷新级联/动作链，所见即发布                                                                                                                  |
| 保存                   | 编译树 → `POST /versioning/pages/composite`（提案）→ 收件箱接受发布 → 挂载菜单后进控制台导航（发布不自动进菜单，挂载向导见 [运行控制台导航与页面挂载](../guide/concepts/console-navigation.md)） |
| 回读                   | `?pageKey=` 自动载入（提案 `composite--key` → 裸 key → draft 三数据源 fallback），**顶部按钮还原为独立按钮节点**（round-trip 等价）                                                              |

## 2. 典型页面搭建（玩家管理页）

```
① 玩家表格（自动执行）
   左栏点击 player.list → 表格组件（列=输出 schema 全选）
② 发邮件弹窗
   基础组件拖「弹窗」→ 画布紫色占位卡
   双击占位卡 → 进入弹窗内部（面包屑出现）
   左栏拖 mail.send 进来 → 表单（字段=输入 schema）
   点选表单 → 属性面板「成功后刷新」= 刷新 player.list
③ 行操作（行尾按钮）
   面包屑回「页面」→ 点选表格 → 属性面板底部「行操作」
   添加：文案=发邮件｜打开弹窗=发邮件｜映射 playerId ← 行.playerId｜危险=否
④ 预览
   顶栏「预览」→ 表格自动执行出数据 → 行尾[发邮件] → 弹窗（playerId 已带入）
   → 提交 → 关窗+提示 → 表格自动刷新
⑤ 保存
   「保存为提案」→ 提案收件箱接受发布 → 挂载菜单后控制台导航出现页面
```

变体：

- **顶部按钮**：拖「按钮」到表格后 → 属性「点击动作」=打开弹窗（编译为表格顶部按钮）；可加**后续动作**（如先执行再刷新）
- **同一数据多视图**：再拖一次 player.list（key 自动 -2 后缀），配置不同列/宽度
- **弹窗多组件**：弹窗内部可继续拖入第二个函数表单（编辑器限制弹窗内仅 fnForm，V1 边界；同 group 渲染进同一弹窗）
- **页签容器（V2）**：拖「页签容器」→ 自带 2 个空页签；点击页签头切换激活页，拖入的表格/字段卡/按钮/文本自动进**当前页签**。属性「页签组名」可选（缺省自动分配）；页签标签在页容器的「标题」配置。发布端同组渲染进同一 Tabs，页内区块照常 autoRun/联动
- **卡片分组容器（#94）**：拖「分组容器」→ 属性「发布形态」选**卡片分组**；「分组标题」即卡片标题，卡内拖入表格/字段卡/表单/常量表单。发布端同组渲染进同一 Card（卡片标题缺省回退组名），组内区块垂直堆叠、照常 autoRun/联动；选**平铺（默认）**保持「编辑期分组、发布平铺」现状

## 3. 编译规则（编辑树 [CompositeSection]

| 画布                                | 发布 spec                                                                                                                                                                     |
| ----------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| fnTable / fnFields / fnForm(inline) | 区块（view=table/fields/form）                                                                                                                                                |
| 弹窗容器（modal）                   | 其每个函数子组件 → `display: dialog` + `group: modal-<id>`（同弹窗）                                                                                                          |
| 页签容器（tabs）                    | 每页（container）内区块 → `display: tab` + `group: 页签组名`（优先 `sectionKey`，否则 `tabs-<id尾6>` 去重）+ `tab: 页签标签`（缺省「页签 N」）；同 group 渲染进同一 Tabs      |
| 页签页内的按钮                      | 同独立按钮：挂最近表格的 `toolbar.actions`                                                                                                                                    |
| 页签页内的文本                      | 静默跳过（同弹窗）                                                                                                                                                            |
| 表格属性「行操作」                  | `table.rowActions`（目标=group；行字段→参数映射；链透传）                                                                                                                     |
| 独立按钮（置于表格后）              | 该表格 `toolbar.actions`；非弹窗动作（执行/刷新）发布为 `chain`                                                                                                               |
| fnForm「成功后刷新」                | `onSuccessRefresh`（目标=区块 key）                                                                                                                                           |
| 显示条件（U10）                     | `visibleWhen`（叶子：表达式 <code v-pre>{{var.path}}</code> 拆 `key`+`path` + 运算符/值；弹窗内组件不携带——dialog 由动作显式触发）                                            |
| 级联失败策略（U9）                  | `cascadePolicy`（下拉三值 `pause`/`clear`/`keep`，白名单透传——非枚举值不编译）                                                                                                |
| 容器（平铺，默认）                  | 子节点平铺（span 各自保留）                                                                                                                                                   |
| 容器（卡片分组 #94）                | 卡内区块 → `display: card` + `group: 卡组名`（优先 `sectionKey`，否则 `card-<id尾6>` 去重）+ `cardTitle: 分组标题`；同 group 渲染进同一 Card。卡内文本静默跳过（同弹窗/页签） |
| 文本                                | 不发布（警告）                                                                                                                                                                |

警告场景（保存时提示，不阻断）：空弹窗、空页签容器、动作目标已删、按钮不在任何表格之后、区块未绑定函数、文本组件。

**保存即发布级校验（2026-09 统一）**：组合页提案创建（保存）与服务端
accept-and-publish 共用**同一 selector 规则源**（`CollectBindingSelectorIssues`：
必填参数映射 / output shape 匹配 / source kind 上下文合法性等）。保存时违规以
error 级诊断写入提案并降级 `needs_review`——提案收件箱「需要处理」队列可见具体
字段与原因；不再出现「保存看似可发布、点发布才 422」。修复映射后重新保存，
质量恢复并由收件箱正常发布。

## 4. 发布页行为（PageRenderer/CompositeRenderer）

- `autoRun` 区块进入页面自动执行；`refreshOn` 上游产出自动重跑（page_state 同名字段合并）；页签（`display=tab`）内区块同样执行——分组只影响布局聚合，不影响数据行为
- `display=tab` 区块按 `group` 聚合渲染进同一 `<Tabs>`（整行），组内按 `tab` 标签聚合页，页内区块整行堆叠；标签缺省兜底「页签 N」
- `display=card` 区块按 `group` 聚合渲染进同一 `<Card>`（整行），卡片标题取 `cardTitle`（缺省回退组名），组内区块垂直堆叠；卡内区块照常执行、visibleWhen 过滤同 inline
- 行操作列/顶部按钮 → 打开 group 对应弹窗（参数预填，danger 二次确认）→ 提交成功关窗+提示 → `onSuccessRefresh` 级联刷新
- `chain` 步骤在主动作后按序执行（runBinding/refreshNode）
- **区块级条件显示（U10）**：`visibleWhen` 按页面状态求值（叶子 `key`=来源区块、
  `path` 寻址 `/values/字段`、`/data/字段`、`/selectedRow/字段`）；false 的
  inline/tab 区块不渲染，**执行不变**——autoRun/refreshOn 照常跑（隐藏≠剔除）；
  dialog 区块不参与条件显隐
- **refreshOn 级联失败策略（U9）**：上游依赖执行失败时本区块按 `cascadePolicy`
  处理（均不重跑）——`pause`（默认）数据保持 + warning 提示「联动已暂停」；
  `keep` 静默保留旧数据；`clear` 清空本区块数据。级联由每区块结果修订号驱动
  （B2）：上游每次产出新结果（成功/失败都算）都触发下游重跑，连续两次成功但
  数据不同同样联动；上游恢复（失败→成功）后暂停的级联自动续跑；同一区块仅
  最新在飞响应落账（旧响应拒收）；`refreshOn` 回溯到自身的区块拒绝联动
- **执行边界（T8）**：区块绑定的契约 `executionState=unbound`（上传物料未绑定
  运行时执行器）时执行返回 `409 executor_unbound`——失败标记携带稳定码，区块
  卡片内渲染「未绑定执行器」空态 + 「去绑定」入口（跳 OpenAPI Sources）；
  Operation/Resource 页同样按错误码分支渲染空态。发布页无 mock 数据兜底
  （编辑器预览的模拟数据是编辑器内安全环境，与发布运行时无关）；同名函数注册后
  契约自动翻转 bound（T6），无需改页重发即可恢复执行
- **编辑器内绑定抽屉（T9）**：编辑态选中 unbound 组件 → 属性面板顶部警示
  「执行器：未绑定 [去绑定]」就地打开抽屉（不必再跳 OpenAPI Sources 页）：
  - 抽屉打开即**溯源**：前端复刻服务端确定性映射（`DeriveFunctionID` +
    `unboundFunctionID` 归一）把组件引用的 unbound functionId 反查回
    (source, operationId) 并预填（命中项标注「来源匹配」）；零命中降级为
    手动选择（warning 提示）
  - 函数候选 = bound 描述符 ∪ 运行时 provider 独有函数（与 `CreateBinding`
    服务端校验源一致）；保存复用 Binding 模型（`kind=provider`，
    bindingId 缺省 operationId）并即时刷新编辑器契约视图（组件面板「未绑定」
    标记随刷新消失）
  - **同名绑定**（所选函数 id == unbound functionId）→ T6 原地翻转，组件无需改动；
    **不同名绑定** → bound 契约建在运行时函数名下，弹确认引导切换组件函数引用
    （换绑 scaffold：列/字段/映射按新函数重建），不切换则执行仍被阻断
- **发布分级（T10，`pages.publishReview`）**：保存组合页后的动作由 env 级策略
  控制（`configs/server.yaml` 的 `pages.publishReview: auto | required` +
  `publishReviewByEnv` 按 env 覆盖；未配置时 `dev=auto`，其余 env=required）：
  - `auto`：保存即发布——保存响应带 `published: true`；控制台导航还须把页面
    挂到菜单（发布不自动进菜单）；
    质量门槛不降（error 级诊断/发布校验拒绝时 `published: false` 且
    `publishError` 带回原因，**保存本身已成功**，去 ProposalInbox 人工接受即可）
  - `required`：保存只建提案（`published: false`），ProposalInbox 人工接受并
    发布——与历史行为一致
  - 权限说明：auto 的 env 中发布权限沿用保存入口 `pages:edit`（策略声明免审核，
    保存者即发布者）；required 的 env 发布仍需 `pages:publish`
  - **ProposalInbox「接受」在 auto 的 env 下同样自动接续发布（M5）**：接受落
    draft 成功后直接发布，前端提示「已接受并自动发布」；自动发布失败**不回滚
    接受**——draft 保留，提示 `publishError` 并指引走 accept-and-publish/手动
    发布。required 的 env 仍只落 draft（历史行为）。编辑器 SaveDraft 恒不自动
    发布（两策略一致）
- 同函数多实例按 key 独立执行互不干扰

### 4.1 预览验证闭环（交互规格）

预览 = 发布行为的编辑器内等价物。交互设计遵循三条原则：**状态常驻可见**（数据来源模式在工具条常驻）、**副作用安全**（模拟模式不触发真实操作；真实模式下操作类函数有真实副作用并明确警示）、**就近反馈**（每个动作在触发点附近给出结果反馈）。

| 交互点                                             | 行为                                                                                               |
| -------------------------------------------------- | -------------------------------------------------------------------------------------------------- |
| 进入预览                                           | 工具条显示「数据来源」开关 + 状态徽标（模拟中=橙 / 真实调用=默认）；autoRun 区块按当前模式执行     |
| 切换数据来源                                       | 清空全部状态并按新模式重跑 autoRun（渲染器重挂载，结果/分页/选中不残留）；以状态徽标与就近提示文案 |
| 展示当前模式语义（不用 toast，避免瞬态提示被忽略） |
| 模拟模式                                           | 按函数 outputSchema 动态生成假数据（@faker-js/faker zh_CN），不调用真实函数                        |
| 真实调用失败                                       | 错误 toast + 引导开启模拟数据                                                                      |
| 表格行操作                                         | 行尾按钮（danger 红色 + 二次确认）；点击后行字段映射 → 弹窗表单预填                                |
| 选中行                                             | 写入 selectedRow/selectedRows 运行时状态；触发行选中事件（动作参数按选中行上下文求值）             |
| 弹窗提交                                           | 模拟=立即成功（假输出）；成功后关窗 + onSuccessRefresh 级联刷新 + 成功 toast                       |

### 4.2 预览共用运行时（B1，2026-10）

预览消费与「保存→发布」同一份生成链产出的 PageSpec：进入预览时编译画布（`compileTree`），把编译产物 POST 到
`/api/v1/versioning/pages/composite/preview`，再用正式 `PageRenderer`/`CompositeRenderer`
渲染返回的生成 spec——**只替换执行适配器**。模拟执行器按绑定契约的 `outputSchema` 合成样例数据、
以同步结果返回，因此联动、动作链、分页、成功回调都走真实渲染路径；区块结构与绑定分配由服务端
生成链决定（客户端不再自行拼装，避免「预览一套结构、发布另一套结构」的漂移）。

- 预览端点与创建入口共用同一生成链（区块契约解析、绑定分配、static 区块交错、模板快照、发布级
  selector 校验），**只读**——不写提案/草稿/审计，故不需要 `pages:publish` 权限；产物与保存/发布
  落库的 spec 逐字段一致
- 响应带 `quality` 与 `diagnostics`，在预览栏就地展示（质量码本地化展示，不直接显示英文机器码），
  生成质量与告警在保存前即可见
- **回退**：无法无损编译的画布（文本节点、非卡片容器）或预览请求失败时，回退旧的结构预览并列出
  阻断项，预览不空白——此时预览是结构预览而非与发布一致
- **拒绝原因内联**：画布被生成链拒绝（pageKey 缺失、区块 key 缺失或冲突、static 区块缺
  `form.jsonSchema`、区块引用的函数未登记契约、无功能性区块可生成）时，按统一错误形状返回
  400 + `error=validation_failed` + `details`（键为请求体字段路径：`pageKey`、`sections[i].key`、
  `sections[i].functionId`、`sections[i].form.jsonSchema`、`sections`），预览栏与保存/发布弹窗
  共用同一 `ErrorDetailList` 把原因逐条内联列出，可定位到具体区块；契约查询的 DB 故障不属画布
  问题，仍按 500 兜底
- **数据来源开关（B1，2026-10）**：预览栏工具条带 mock/real 开关。模拟（默认）保持上述模拟执行器；
  真实预览走服务端校验的草稿执行入口 `POST /api/v1/versioning/pages/composite/preview/execute`（见
  [PageSpec 协议](../architecture/pagespec-protocol.md) 的草稿预览执行端点）：预览栏提交与预览端点同形的
  生成输入（页面 key + 编译区块 + 模板快照）加 `bindingId` 与执行 `context`，服务端按同一生成链重建
  草稿 spec、重跑发布级 selector 校验，再走与发布页相同的门禁（权限 / 审批 / 契约快照），浏览器不提交
  `functionId`/`route`/`scope`。切换数据来源即重挂载渲染器，结果、分页与选中不残留到另一模式
- **共用运行时**：发布页 `CompositeRenderer` 与编辑器预览栏不再各持一份状态机——两者都消费
  `useCompositeRuntime`（`web/src/components/PageRenderer/compositeRuntime.tsx`）：结果账本、修订号
  驱动的级联、动作链、失败中止、危险确认、表单提交出口、服务端分页只实现一份。三种执行模式（模拟 /
  草稿执行 / 发布快照）仅注入不同的 `execute` 适配器，「同一配置在模拟预览、真实预览与发布页交互
  一致」由此由构造保证
- 模拟数据仍是编辑器内安全环境：真实发布页无 mock 兜底

**边界**：真实预览会在草稿上产生真实函数调用（操作类函数与审批确有真实副作用，应在测试游戏上使用），
但不发布任何内容；回退的结构预览渲染器（`PreviewRuntime`）保留自有交互环，尚未接入共用 hook；模拟
模式下的 autoRun 失败只写入区块结果标记（经 cascadePolicy 与未绑定态可见），区块内的失败提示条由表单
提交出口产生。画布被生成链拒绝的原因按统一错误形状返回，预览栏与保存/发布弹窗共用 `ErrorDetailList`
内联逐条列出；预览栏按 wire 字段路径展示（它指向画布输入项，用于定位画布配置），与 D2 执行失败把字段
错误映射到表单字段标题的展示形态不同。

### 4.1 变量名与表达式绑定（V5，已实现）

组件组装的数据层，详见 V5 设计。使用要点：

- **变量名**：拖入组件自动生成语义名（`player.list` 表格 → `playerListTable`），即发布 spec 区块 key。
  画布卡片以 `⌗varName` 徽标展示；属性面板「变量名」输入框可改名——保存时**同步重写**树内全部表达式/裸引用。
- **表达式**：参数映射/动作链参数/行操作映射的值可填受限表达式
  <code v-pre>{{变量名.路径.字段}}</code>（如 <code v-pre>{{playerListTable.selectedRow.uid}}</code>、<code v-pre>{{filterForm.values.keyword}}</code>、<code v-pre>{{row.uid}}</code>）。
  输入 <code v-pre>{{</code> 弹出变量补全，选中后继续补全 schema 路径；未知变量红标（阻断保存诊断）、路径不在 schema 黄标。
- **上游区块映射**（U8）：参数映射选「上游区块」时，来源字段名与参数名不一致会显示
  「改名 字段 → 参数」徽标（发布端编译为 `transform: rename` 映射，映射表未覆盖的
  字段被丢弃）；可填**缺省值**——上游字段缺失或为 null 时兜底（编译为
  `transform: default`，纯数字/布尔/null 输入保持 JSON 类型，如 `0` → 数字 0）。
- **运行时状态**：每区块暴露 `data`（函数输出）/ `selectedRow`/`selectedRows`（表格选中）/ `values`（表单当前值，防抖）。
  选中行/输入变化**不触发** refreshOn 自动重跑，只在动作求值时取值。
- **编译**：保存时 <code v-pre>{{var.path}}</code> 编译为现有 wire（`inputAssignments` page_state 路径 / 事件参数 / `row.字段`），
  服务端与发布链零改动；回读按同规则还原为表达式文本。

## 5. 组件开发指南

新组件 = 在 `components/builtin.tsx` 注册 `ComponentDef`：

```tsx
registerComponent({
  type: "statCard", // ComponentType 联合类型加一项
  name: "统计卡",
  icon: <Tag color="orange">统计</Tag>,
  category: "basic", // function=由契约生成 / basic=直接拖入
  allowedChildren: ["fnFields"], // 容器类才配（可选）
  propSchema: ({ nodes, fnById, allFns, fn }) => ({
    type: "object",
    properties: {
      title: { type: "string", title: "标题" },
      span: { type: "integer", minimum: 4, maximum: 24, default: 24 },
      onClick: { type: "object", title: "点击动作", format: "action" }, // 动作编排
    },
  }),
  scaffold: (fn) => ({ title: fn?.id ?? "统计", span: 12 }), // 拖入即骨架
  Preview: ({ node, fn }) => <StatCardPreview node={node} fn={fn} />, // 画布预览
});
```

propSchema 字段渲染约定：

| 声明                   | 渲染                                                                    |
| ---------------------- | ----------------------------------------------------------------------- |
| 普通字段               | rjsf（SchemaFormRenderer）                                              |
| `format: 'columns'`    | Checkbox.Group 列勾选                                                   |
| `format: 'rowActions'` | 行操作编辑器（目标弹窗+参数映射+危险）                                  |
| `format: 'action'`     | 动作编排（主动作下拉+目标；`actionKinds` 限定可选动作；支持后续动作链） |

新组件参与发布：`compiler.ts` 加编译规则 + 快照用例；参与回读：`decompileToTree` 对应分支。

## 6. 代码结构

```
web/src/pages/PageStudio/CompositeEditor/
├── model.ts          # PageNode 树模型 + 纯函数树操作（insert/remove/move/duplicate/pruneDanglingBindings…10 用例）
├── registry.tsx      # ComponentDef 注册表（scaffold/propSchema/Preview/scaffoldProps）
├── compiler/         # 编译器（模块化，2026-09 拆分）
│   ├── types.ts      #   CompiledSection/CompileResult/SpecSectionLike/SECTION_KEY_RE/VIEW_MAP
│   ├── normalize.ts  #   normalizeRowActionParams（行操作参数归一/警告）
│   ├── compile.ts    #   compileTree（编辑树 → sections）
│   ├── decompile.ts  #   decompileToTree（sections → 编辑树，回读）
│   └── index.ts      #   门面（re-export，测试与调用方导入路径不变）
├── components/       # 内置组件定义（2026-09 由单文件拆分）
│   ├── builtin.tsx   #   registerBuiltinComponents 引导 + viewTypeToComponent（门面）
│   └── Fn*.tsx/Button/Modal/Container/Text/StaticForm.tsx + shared.ts（commonFnSchema）
├── ComponentPanel.tsx# 组件面板（函数分组+基础组件+scope 引导）
├── Canvas.tsx        # 画布（ModalPlaceholder / RootDropZone；CanvasNode 从 CanvasNode.tsx re-export）
├── CanvasNode.tsx    # 画布节点装饰（选中/拖拽/右键菜单/容器子级）
├── OutlinePanel.tsx  # 大纲树
├── PropsPanel.tsx    # 属性面板（rjsf + columns/rowActions/action 分区渲染）
├── ActionEditor.tsx  # 动作编排（主动作+链）
├── RowActionsEditor.tsx      # 行操作编辑器
├── previewShared.ts  # 预览共享层（payloadOf/itemsOf/findIn/JSONRecord/StepLike）
├── PreviewRuntime.tsx# 预览运行时引擎（状态/执行/动作分派，=发布形态）
├── PreviewNode.tsx   # 预览渲染子组件（表格/字段卡/表单/ModalForm/StaticFormLive）
├── DataPanel.tsx     # 底部数据试跑面板
├── actions.ts        # ActionSpec/动作注册表
├── useEditorHistory.ts      # 树历史 hook（撤销/重做 50 步 + 统一 setTree 入口 + 快捷键）
├── useCanvasDnd.ts   # 画布拖拽 hook（面板插入/重排/modal 收纳/模板落点）
├── SaveComponentModal.tsx   # 「保存为组件模板」弹窗（表单+参数化候选）
├── InsertTemplateModal.tsx  # 带参模板快速配置弹窗
└── index.tsx         # 编辑器主页（四区布局编排/回读/保存/多选/属性分发）
```

页面工作台（`web/src/pages/PageStudio/index.tsx`）2026-09 同步拆分：`studio/` 子目录承载
6 个抽屉/弹窗组件（PreviewDrawer/EditorModal/VersionsDrawer/ChangeChainDrawer/DiffDrawer/MergeModal）

- draftColumns 列定义 + shared 工具，主页保留列表编排与全部数据回调。
- 主视图（提案收件箱上方）常驻「一键发布全部 / 一键下架全部」（2026-09 自高级
  管理面板提升）：发布走 `POST /api/v1/pages/bulk-publish`（重算契约提案 → ready/basic
  批量 accept-and-publish）；下架走 `bulk-unpublish`（逐页复用
  单页真实下线链路；下架后页面不再出现在运行控制台（控制台导航由菜单挂载 + 已发布
  共同决定，见 `docs/architecture/console-dynamic-menu.md`）。「高级页面管理」面板回归版本/回滚定位。
- **契约变更队列批量重发布（2026-09-14）**：契约变更 Tab 头部「一键重新发布全部」
  走 `POST /api/v1/pages/bulk-republish`（权限 pages:publish）——对 stale 的**已发布**
  页面逐页「重生成草稿 → 乐观锁发布」，把线上快照拉齐到最新契约；单页失败记录原因
  并继续。请求体 `{pageKeys?: string[]}`：显式指定只处理指定页面；省略时后端按与
  收件箱同源的 stale 评估自动发现目标。草稿态漂移页面不在批量范围（从未上线的
  页面不应被一键上线，仍走单页处理）。注意：`bulk-publish` 只消化 pending 提案，
  已发布页面的契约漂移由本端点负责——两者互补而非重复。
- **契约变更队列批量同步 Selector（2026-09，M4）**：契约变更 Tab 头部「一键同步
  Selector」与「一键重新发布全部」并列，走 `POST /api/v1/pages/bulk-sync-selectors`
  （权限 pages:edit）——对队列内页面逐页跑与单页 sync-selectors 同源的
  planner/apply，把 selector 拉齐到最新契约（DraftRevision+1）。**严格只写草稿、
  不发布**：完成后需再点「一键重新发布全部」才生效（按钮文案已明示）。governance/
  version 等不可由 selector 同步修复的页面整体 skipped 并透传诊断；单页失败不中断
  其余页面（对齐 bulk-republish 取舍）。
- **诊断直达处理位置（2026-09，OPEN-ISSUES #29）**：提案收件箱三个队列的「诊断/变更原因」
  计数标签（`n 错误`/`n 警告`/`n 信息`）改为可点击直达对应处理位置——提案行：资源类提案跳
  资源目录（带 `resourceKey` 锚点），已有草稿/页面跳页面工作台（`?focus=`），纯提案态开
  提案详情诊断表；阻断项行：与「修复语义」按钮同源跳资源目录；契约变更行：开该页的
  Selector 同步报告（漂移明细与一键同步入口所在）。「需要处理」队列的主操作「处理」从
  「更多」下拉前置为行内按钮（此前是该队列唯一动作却藏在二级菜单里）。未配置跳转回调的
  诊断标签保持纯展示计数（如详情弹窗内）。

发布链：编译产物 `POST /api/v1/versioning/pages/composite`（请求结构含 `key/group/display/rowActions/toolbarActions/onSuccessRefresh/chain`）→ 提案 → 接受发布 → `PageRenderer/CompositeRenderer` 按 spec 渲染。

## 7. 测试

`__tests__/`：model 10（树操作/悬空绑定清理）、registry 3（注册/约束）、scaffold 8（实例化快照/面板声明）、compiler 11（编译快照/多实例/警告）、decompile 5（回读 round-trip/破损引用）、canvas 3（弹窗占位卡交互）、action-editor 6（动作编排）、integration 4（组合流程）。合计 50 用例，`pnpm --dir web test` 全绿。

**模板可用性与入口（2026-09）**：

- 空白画布自动显示「从模板开始」——列出全部组合模板（T1 起取消区块数下限，
  单节点模板同样出现，单函数区块页面合法），点击即实例化为页面起点；「从空白开始」切换到空白白板
  （根落区即拖放目标，可「查看组合模板」返回引导，双向切换）——2026-09-12
  修复：Canvas 的空树根落区（droppable canvas-root）与外层渲染条件互斥曾是
  死代码，空态拖拽无落区、亦无空白起步入口
- builtin 模板带 stale 检测：契约能力/结构变化后，组件库与模板页标记
  「已过期」，到组件模板页「从契约重新生成」刷新；常量/自定义模板不参与
- 入口分工：组件模板页=管理+发起创建（新建组合组件/导入常量/重新生成/删除）；
  编辑器组件库=消费（拖选）+ 组合保存（画布选区存为组件）
- 「保存为组件」四入口（2026-09-12，发现性改进）：顶栏按钮常驻（未多选时禁用
  +Tooltip 教学多选手势；多选后启用并显示计数）、组件库面板头部「从画布选中创建」
  （无选中先提示多选、有选中直接弹保存弹窗）、节点右键菜单「保存为组件」（多选
  集合含该节点时保存整个集合，否则保存单节点子树；仅 CanvasNode——弹窗占位卡
  ModalPlaceholder 无右键菜单，弹窗节点走顶栏多选保存）、模板卡片结构缩略图
  （TemplateThumb 线框：表格=表头+行线/表单=标签行/按钮=圆角块/弹窗=紫框/容器
  =嵌套，宽度按 span 占比，纯 div 不实例化真实组件；组件库与「从模板开始」共用）
- 保存弹窗「更新已有模板」通道（2026-09-12，V3）：保存方式可选「另存新模板」
  （默认，`custom--<ts>` 新 key）或「更新已有模板」——后者拉取当前 scope 自定义
  模板下拉（builtin 不列：内置模板改版走组件模板页「从契约重新生成」，且后端
  Update 会强置 builtin=false），选中后名称/分类/描述预填，提交走
  `PUT /api/v1/component-templates/:key` 以当前画布选择覆盖结构/参数/依赖函数
- 模板库「新建组合组件」入口（2026-09-18）：组件模板页顶部主按钮，跳编辑器并带
  `?createComponent=1`（进入弹一次性引导「组合 → 框选 → 保存为组件」，引导后清
  query 防重复弹出）；「创建组合页」按钮保留（建页面，不再承担组件创建入口语义）
- 分类体系规范化（2026-09-18）：模板页分组按固定顺序展示——函数组件（内置单函数）
  → 查询组合（内置）→ 资源管理（内置 CRUD）→ 组合组件（用户组合保存的默认分类，
  保存弹窗下拉与默认值同步）→ 常量（导入常量）；未收录的自由分类按字母序排尾
  （不丢弃）。保存弹窗分类下拉选项集合与该体系一致，默认值由「自定义」改为
  「组合组件」

**自动生成模板清单（2026-09）**：组件模板「从契约重新生成」现产出三类内置模板——

1. `fn--<fid>`：单函数组件（collection_query→表格、item_query→字段卡、其余→表单）
2. `crud--<resource>`：资源管理组合（列表+详情+增改弹窗，onSuccess 自动刷新）；资源缺 create/update/delete
   能力时**不生成对应入口**（不在树里留空节点），缺口点名写进模板描述（如「缺 update/delete 能力，
   未生成对应入口」，能力名取契约 capability 机器标识），模板列表与「从模板开始」卡片都展示该描述——
   用户在实例化前即知流程不完整，不以「树里没有节点」替代能力缺口的可发现性
3. `query--<fid>`：查询组合（查询条件表单 + 结果表格，经 refreshOnNode 引用在
   实例化后解析为区块 key，键位漂移安全）——带查询参数的 collection_query 自动生成

非函数类需配置生成：常量表单（staticForm，Excel/JSON 导入常量）、用户自定义组合
（画布多选保存）。暂不可自动生成（需新组件类型，backlog）：任务监控组合
（taskStatus 节点）、报表图表（chart 节点）、批量选择操作。

**常量表单（staticForm，2026-09）**：基础组件新增「常量表单」——不绑定函数，

> 组合原语与表达力边界的总纲见 [组合模型与表达力边界](../architecture/composition-model.md)。
> 字段在设计期以 JSON Schema 定义（属性面板支持在线编辑与 JSON/Excel 导入选项，
> 第 1 列=值、第 2 列=标签）。画布/预览/发布均渲染真实控件（enum→下拉），
> 值防抖并入页面状态驱动 refreshOn 联动下游。可保存为组件模板复用
> （「变量下拉框」场景的标准做法）。发布校验：static 区块禁带 bindingId。

**常量导入规范（2026-09 修订）**：一种常量 = 一个独立组件模板——导入弹窗不再
填写模板名称，逐常量生成单下拉 staticForm 模板（key `consts--<batch>-<i>`，
按常量名命名），组合页中自由拖选数量与位置；基础组件列表中的「常量表单」入口
已移除，创建统一走组件模板页「导入常量」。组件模板页配套：

- **旧版合并模板检测**：页面自动识别「一个 staticForm 塞多个常量」的历史模板
  （key `consts--<batch>` 时代的数据），提供一键清理，清理后重新导入即可
- **生成示例常量**：一键创建 4 个示例常量组件（封禁原因/会员等级/服务器状态/
  支付渠道，key `consts--demo-*`，重复点击幂等跳过），便于无数据环境体验；
  后端等价接口 `POST /api/v1/component-templates/seed-demo-constants` 可直接
  curl 灌入（无需前端重建）

**预览态交互（2026-09 修订）**：编辑器预览与模板预览弹窗中的 staticForm 是
**可交互的真实控件**（与发布渲染同一 rjsf 运行时，`StaticFormLive`）——下拉/
输入可操作，值防抖（300ms）并入预览页面状态。已知边界：预览内 refreshOn
对 staticForm 值的级联刷新尚未接线（画布设计态预览仍为静态渲染，避免与
拖拽手势冲突）。

V4 新增文件：`ComponentLibrary.tsx`（组件库面板——模板浏览/实例化/id 重映射/scope 检查）、`types.ts`（共享类型）。

**模板拖放（2026-09）**：组件库 Tab 的模板卡片是 dnd-kit 拖拽源——可拖入画布任意落点
（根级末尾/节点之后链式插入/容器内），落点规则与函数组件一致；拖放与点击插入共用
`instantiateTemplate`（id 重分配 + 内部引用重映射）。落点决策抽为纯函数
`templateDrop.ts#planTemplateDrop`（含 V1 弹窗仅 fnForm 边界），7 个单测覆盖。缺依赖
函数的模板拖入时在落点处警告并放弃（不静默失败）。

## 8. V4 展望：组件模板与三层组合

V3 之上已上线**组件模板层 V4**（组件库面板实例化 + 选中节点保存为组件 + 契约自动生成模板），详见
[组合页编辑器 V4 设计](./composite-editor-v4-design.md)。

## 8.5 Selector 一键同步（契约漂移修复，2026-09）

函数契约 schema 变化后页面绑定 stale（发布 422 阻断 / console 409 拒绝执行）时，
除「重生成」（整页替换、定制冲掉）与手动逐 binding 重选外，第三条路径是
**一键同步 Selector**：只修受影响的 assignment，保留全部未受影响定制
（form/row/selection/page_state/literal 来源与 Transform）。

**三个入口**（共用 `SelectorSyncReportModal`，打开即 dry-run 展示计划）：

- 契约变更收件箱（Proposal Inbox → 契约变更队列）行操作「更多 → 一键同步 Selector」
- 运行控制台 stale 提示条上的「同步 Selector」按钮（发布页被 409 阻断时）
- Page Studio 编辑器 stale 警告条上的「同步 Selector」按钮

报告按 binding 分组，逐条标注动作（kept 保留 / renamed 重映射 / removed 摘除 /
added 补齐 / type_changed 类型变化 / shape_updated 形状更新 / manual_required
需人工处理）与置信度（精确匹配=prev schema 命中 / 启发式）。确认后「应用同步
到草稿」生成新版本（revision+1 + 版本记录 + 审计），**不自动发布**——报告底部
提示剩余错误级诊断，处理完 manual_required 项后手动发布。

composite 页边界：新增 required 输入一律 `manual_required`（composite 输入只应
来自 page_state/literal，不自动补 form），需在编辑器里手动加参数映射。策略阶梯、
prev schema 语义与 wire 契约见
[Dashboard Resource/Page 模型](../architecture/dashboard-page-model.md)与
[PageSpec 协议规范](../architecture/pagespec-protocol.md)。

批量入口（M4）：契约变更队列 Tab 头部「一键同步 Selector」（见第 6 节）逐页
跑同一 planner/apply——存在 `manual_required` 级诊断（governance/version 漂移）
的页面整体 skipped 透传诊断，可同步的页面自动 apply（revision+1）；**严格只写
草稿**，完成后需再「一键重新发布全部」才上线。

## 8.6 模板更新提醒（U11，2026-09）

模板实例化是**复制语义**——页面保存的是拖入时刻的模板内容副本，模板之后改版
页面不会变。U11 在此语义上补一条**提醒通道**（不改变复制语义）：

- **模板侧**：每个模板带 `digest`（sha256 canonical Tree JSON，创建/更新/
  regenerate 三个写路径全覆盖）与 `updatedAt`，随模板列表透出
  （组件模板 API）
- **页面侧快照**：编辑器实例化模板（组件库点击/拖入/带参弹窗确认/「从模板开始」
  四入口）时登记 `{key, digest}`，保存时随 POST body 的 `componentTemplates`
  并入 `PageSpec.componentTemplates`（页面级字段，随 proposal→draft→published
  全程透传；同 key 去重）
- **打开比对**：带 `?pageKey=` 打开旧页面时，回读快照并拉当前模板库比对——
  **双方都有 digest 且不一致**才在顶部提示「所用模板有新版本：xxx」；旧快照
  无 digest、模板未迁移（无 digest）、模板已删除、digest 一致均不提示（宁可漏报
  不误报）；模板库拉取失败静默（提醒是增值信息，不阻断编辑）
- **提醒文案明示行为**：页面保持当前配置不受影响；如需新版内容请重新拖入模板
  （不会自动同步）

注意与 builtin 模板 `stale` 标记（契约漂移，需 regenerate）的区别：`stale` 指
模板与**函数契约**脱节，digest 提醒指模板**内容改版**与页面快照不一致——两者
并存、语义不同。

## 8.7 注册衍生重建告警（M1/M2，2026-09）

函数注册（agent 心跳重注册 / 手动重注册）后，提案与组件模板的重建已移出注册
事务——注册的权威状态（契约 + 能力聚合）不再被衍生重建失败回滚。衍生重建
失败降级为**注册告警**，在 Functions → Warnings（`GET /api/v1/functions/warnings`）
暴露，Code 以 Tag 原样渲染：

| Code                      | 含义                                                         |
| ------------------------- | ------------------------------------------------------------ |
| `proposal_rebuild_failed` | 提交后提案重建失败（Message 带 resource/function 标识）      |
| `template_regen_failed`   | 提交后组件模板重建失败（「从契约重新生成」手动兜底语义不变） |

处理路径：按 Message 定位目标——提案侧手动 `POST /api/v1/pages/proposals/rebuild`
（或等待心跳重注册自动重触发）；模板侧到组件模板页「从契约重新生成」。

已知边界：两类告警与既有注册告警同为**内存生命周期**——进程重启即失；重建
成功不自动清除既有告警条目（重复失败按 Count 递增）；`registration_warnings`
DB 持久化接线留待独立需求。

同通道另有 SDK 滑动版本门槛告警（判定规则见
[数据流文档 §4](../architecture/data-flow.md)）：`sdk_version_behind`
（SDK 落后高水位 1 个 minor，函数照常注册，提示升级）、
`sdk_version_floor_rejected`（落后 ≥2 个 minor 或 ≥1 个 major，该进程独占
函数不进本次注册，连接保持）。处理路径：升级对应语言 SDK 至高水位后重新
注册即恢复。

## 8.8 页面工作台搜索/过滤/分页下推（#30，2026-09）

页面工作台（`/functions/pages`）草稿列表的查询全部由服务端执行，前端不拉全量
自算：

- **工具栏三个过滤**：关键词搜索（回车提交，匹配页面标识/标题/涉及资源）、
  状态下拉（draft/published/archived）、资源过滤下拉（#13，选项来自
  `GET /pages/resources` 服务端聚合）。任一过滤变更都会回到第 1 页重拉。
- **分页**：ProTable 翻页/改页大小直接下发 `page/pageSize`，服务端默认 20、
  上限 200（非法值钳制）；`total` 由响应带回驱动页数渲染。
- **「涉及资源」列**：展示服务端读取时计算的页面→资源关联
  （`resourceKey` ∪ binding 函数契约资源，多资源页以 `/` 展开展示）；旧
  payload 缺 `resources` 时回退单列 `resourceKey`。

wire 契约见 [PageSpec 协议规范](../architecture/pagespec-protocol.md)「草稿列表
过滤与资源聚合」；模型口径见
[dashboard-page-model](../architecture/dashboard-page-model.md)。

## Widget 能力提示（SUI-020）

`web/src/utils/widgetCapabilities.ts` 提供覆盖全部 26 个 `FormWidget` 取值的共享类型化表：可接受 schema 类型、提交值形态、回退行为，以及是否有真实渲染实现。表单呈现的组件选择下拉现在每个选项带原生 `title` 提示（可接受类型 + 输出形态 + 回退行为），12 个选项值不变。已验证的关键事实：`Switch` 映射到 RJSF `checkbox` 但提交布尔值；`Code` 与 `JSON` 映射到 `textarea` 只提交普通字符串；`Array`/`Object` 是 renderer 管理的复合字段；`KeyValue` 走自定义 field；`DateRange` 与 `RichText` 仅声明、未实现，回退到 schema 类型默认控件。见 [PageSpec 协议](../architecture/pagespec-protocol.md#widget-能力表sui-020) 与 [页面模型](../architecture/dashboard-page-model.md#表单策略)。

## 表单呈现配置校验（SUI-021）

保存请求发出前，浏览器先跑与服务端保存/发布一致的表单呈现规则（`web/src/utils/formValidation.ts`）：页面上的每个表单（资源创建/更新/行操作表单、operation/task 表单、报表查询表单、每个组合页区块表单）都检查字段标识能否在 schema 中解析（裸 key 或 JSON Pointer，SUI-019）、key 重复、分组 key/字段冲突、控件非法或与 schema 类型不兼容（SUI-020 能力表）、宽度越界（0–12）。非法配置被拦截并给出逐条定位消息（如 `resource.createForm.fields[2].width: …`）；完全合法的页面照常保存与发布。服务端保持单一规则源（`spec.ValidateFormPresentations`），提案、发布、回滚预检与 validate 端点报告同一套错误码。见 [PageSpec 协议](../architecture/pagespec-protocol.md#表单呈现配置校验sui-021)。

## 日期时间值序列化（SUI-022）

组合页区块表单里的日期类字段提交的是操作者选择的值，不是折算到 UTC 的瞬时值：`date` 提交本地日历日期 `YYYY-MM-DD`，`date-time` 提交带显式本地偏移的 RFC3339（`2026-01-31T08:30:45+08:00`），`time` 提交 `HH:mm:ss`，清空则把键从提交值中彻底移除（旧行为是滞留 `null` 进请求、随后撞 schema 校验）。antd 主题内置日期控件丢弃本地偏移、core 的 time 控件拼坏 Dayjs 值，因此 SchemaFormRenderer 注册三个覆盖实现（`DateWidget`/`DateTimeWidget`/`TimeWidget`），`format: date/date-time/time` 缺省路径与 `x-widget: DatePicker/TimePicker` 路径都解析到它们。种子（默认值、上次提交值）：naive DB 风格串按本地墙钟显示，`Z`/偏移串保持瞬时值。完整序列化契约与边界见 [PageSpec 协议](../architecture/pagespec-protocol.md#日期时间值序列化sui-022)（契约跟随 widget 选择：`format: date-time` 字段配 `x-widget: DatePicker` 会提交纯日期形态）。

## 枚举标签按值关联（SUI-023）

区块表单里的枚举下拉标签按值关联，绝不按位置关联：数值与布尔枚举值（含 `false`）拿到声明的标签，重排的 `x-enum-options`/`enumOptions` 声明按 schema `enum` 顺序渲染，无声明标签的值回退原始值字符串。标签绝不改变提交的枚举值——按可见标签点选选项提交的是原始值（枚举标签链路沿用 GUX-017：schema hints 解析进固定 rjsf runtime 的 `ui:options.enumNames`）。见 [PageSpec 协议](../architecture/pagespec-protocol.md#枚举标签按值关联sui-023)。

## 表单文案跟随当前语言（SUI-024）

区块表单文案——字段名称、说明、占位、分组标题、枚举标签、提交按钮——以操作者当前语言渲染，并走同一条统一回退链（当前 locale → zh/en 互备 → 显式 fallback）。不刷新页面的语言切换就地换掉可见文案（渲染器监听 locale 切换广播）；表单里已填写的值在切换后原样保留。见 [PageSpec 协议](../architecture/pagespec-protocol.md#表单文案跟随当前语言sui-024)。

## 默认表单派生对齐（SUI-025）

不带呈现配置的区块表单渲染为标准纵向表单：Go 生成器与调试页共用的派生对无 hints schema 不产出 `fields`/`groups`（wire 只有 `layout: vertical`），渲染端在渲染时经 `deriveDefaultPresentationSpec` 按 schema 补齐类型缺省控件（数字、开关、日期选择、下拉、长文本）。调试预览与发布渲染走同一兜底，所见即所发。占位不再自动出现——需声明 `x-placeholder`；标题仍回退到字段 key 的人性化形态。见 [PageSpec 协议](../architecture/pagespec-protocol.md#默认表单派生对齐sui-025)。

## 非对象根请求的 JSON 编辑（SUI-026）

绑定契约声明非对象根（`array`、裸标量、`null`）的区块无法用结构化控件表达，因此渲染 JSON 编辑器而非裸执行按钮：操作者把整段请求 payload 当一个文本块编辑，能看到具体原因（声明的根类型），提交与结构化表单走同一校验器与执行链——数组/标量原样送达绑定，并以 `{ values: payload }` 并入页面状态。操作页与弹窗共用 `SchemaFormRenderer`，同一编辑器自动生效。见 [PageSpec 协议](../architecture/pagespec-protocol.md#非对象根请求的json-编辑sui-026)。

## 每实例字段 ID（SUI-027）

组合页上同一契约的两个区块（同 schema）或双预览各自拥有独立字段 id 命名空间：label、错误文本与说明关联所属实例，而不是 DOM 中第一个同 id 控件；重渲染某个实例不会改掉另一实例的编号。见 [PageSpec 协议](../architecture/pagespec-protocol.md#每实例字段-idsui-027)。

## 表单宽度与响应式布局（SUI-028）

区块表单呈现里的字段 `width` 是 12 栏协议值，渲染器乘 2 映射到 antd 24 栏（`width: 6` 显示为半行字段）。未显式声明宽度时走类型派生标准布局（`layout: grid` 为半行）；历史 `width: 0` 与越界值按未设置处理。窄屏（<768px）所有字段独占整行；768px 起字段至少半行，992px 起恢复完整声明跨度。分组容器与长文本字段在两种视口下都可读可操作，输入、校验与提交行为不变。见 [PageSpec 协议](../architecture/pagespec-protocol.md#表单宽度与响应式布局sui-028)。

## 在 Page Studio 编辑表单分组（SUI-029）

FormPresentationEditor（操作/任务/报表/资源页的表单页签与组合页区块表单）现在接管分组呈现：新增分组、编辑 key 与多语言标题、拖拽排序、删除、切换 `collapsible`/`collapsed`，以及用多选指派字段（已被其他分组认领的字段置灰）。编辑随草稿 `form.groups` 写回，草稿重开原序回读；SUI-021 校验仍阻断重复 key、未知字段或字段被两组认领的配置保存。见 [PageSpec 协议](../architecture/pagespec-protocol.md#在-page-studio-编辑表单分组sui-029)。

## 命名展示变体（SUI-031，仅协议）

命名展示变体协议已在 [PageSpec 协议](../architecture/pagespec-protocol.md#命名展示变体sui-031) 定义：一个表单可携带多个命名呈现形态（标准纵向与紧凑栅格为典型一对），共用 schema、Binding 与全部调用治理，只在 SUI-045 纯展示覆盖上不同。存储已落地（SUI-032：变体随表单写入既有草稿/快照表），发布校验也已落地（SUI-033：Web 端在 `web/src/utils/formValidation.ts` 镜像服务端规则——变体 key 唯一、`defaultVariant` 解析、调用相关键非法覆盖、schema 字段解析在保存前即被标记；服务端在发布与回滚预检时把变体 key 对照当前契约复解析），Page Studio 管理已随 SUI-034 落地（见下一小节），默认解析已随 SUI-035 落地：渲染表单现已应用发布的 `defaultVariant`——`SchemaFormRenderer` 的生效 spec 步骤经同一 `resolveVariantPresentation` 合并命名风格，缺失默认项回退 基础→派生纵向，旧页面与解析不到的 key 原样渲染。已发布切换已随 SUI-036 落地：声明多于一个风格的渲染表单在表单上方显示会话内切换器（antd `Segmented`）；选择风格时，显式选择在解析链头部替换发布默认项进入同一解析。

### 在 Page Studio 管理命名风格（SUI-034）

操作/任务/报表/资源页的表单页签在字段分组下方新增**命名展示风格**卡片（SUI-034）。管理员可以：

- **新增风格**——新 key 为 `variant-N`，表单内自动顺延唯一（前置防住 `form_variant_key_conflict`）。
- **改名风格**——编辑 key 更新 `variants[i].key`；改名当前默认风格会同步 `defaultVariant`，使其始终解析到已声明 key。
- **删除风格**——删除默认风格清空 `defaultVariant`（回落基础呈现）；删除其他风格不影响默认项。
- **设/取消默认**——一键切换 `defaultVariant`；默认风格在卡片标题带标记。
- **逐字段展示覆盖**——对每个基础字段：栅格列宽（1–12，SUI-028）与控件换选。清空一个值即删除该覆盖键（继承基础）；条目失去全部覆盖属性时整条移除。API 导入的覆盖（如 `label`）编辑时保留。
- **逐风格预览**——眼睛开关用 `SchemaFormRenderer` 渲染合并后的呈现（`web/src/utils/formVariants.ts` 的 `resolveVariantPresentation`，SUI-035 起渲染器的发布默认项解析复用同一合并规则）。预览传入显式选择的风格并剥离 `variants`/`defaultVariant`，渲染器解析链不会二次应用；控件禁用，预览输入不会被误认可提交。

全部配置随草稿 `FormPresentationSpec` 持久化、重开原样回读；并发编辑沿用既有草稿修订冲突处理。保存前的草稿走 SUI-033 校验镜像——过期 key、未知默认项、调用相关覆盖在服务端拒绝前即被标记。

**风格与绑定操作。** 风格只改展示——布局、列宽、控件、文案；不改取数与提交：从选中行取 playerId 是**绑定 selector** 操作（在绑定上配置，不在表单呈现里），任何风格都不改变请求 payload——两点都写进了编辑器提示文案。两条验收探针：**调整表单列数**是风格操作（风格卡片里的逐字段列宽覆盖）；**从选中行取 playerId** 是绑定操作（绑定 selector），风格卡片刻意不涉及它。

**已发布表单切换（SUI-036）。** 运行时，携带多于一个风格的已发布表单——操作/任务/报表/资源表单与组合页区块表单一体适用（它们都经 `SchemaFormRenderer` 渲染）——在表单上方显示小型风格切换器。切换只改可见呈现：输入值与校验错误跨切换保留；由于任何风格都改不了 `jsonSchema`，两种风格提交相同 payload、产出相同确认条目。操作者的选择仅在会话内有效——重挂载即复位、不持久化；持久化的跨设备风格偏好是另一项待决策事项。

**已知边界。** 编辑器管理 key/标题/布局/列宽/控件覆盖子集与默认项；按钮覆盖（`submitButton`/`cancelButton`）、变体分组、label/placeholder/description 覆盖、变体独有字段在 wire 上合法（SUI-031）但尚无编辑器 UI——可通过 API 编写，在这里保持可见、可预览。组合页编辑器的区块表单配置仍是仅 schema，不提供风格卡片，但经 API 编写了变体的区块表单在运行时同样获得切换器。默认解析（SUI-035）与运行时风格切换（SUI-036）均已落地。

**多态分支（SUI-042）。** 已发布表单 schema 在根上以 `discriminator` 声明 `oneOf`/`anyOf` 分支时，运行时表单在字段上方渲染分支选择器。选择分支即把渲染与校验字段切换为该分支，保留共享键值、预置 discriminator 值、丢弃新分支未声明的键，因此请求 payload 只含该分支允许的字段。`initialValues` 带已声明 discriminator 值时首屏选中对应分支；分支无法定值（缺 mapping/const/enum、悬空引用、重复值）则降级为完整请求 JSON 编辑器并说明原因，不猜语义。无 discriminator 的普通 `oneOf`/`anyOf` 与嵌套 discriminator 保持不变。编辑器无分支编写 UI——分支来自函数契约 schema。

### 调试页风格复用决策（SUI-043，2026-11-26）

函数调用工作台（`web/src/pages/Functions/Invoke`）是调试面而非已发布页面：表单由实时函数描述符经 `derivePresentationSpec` 派生，走直接 invoke 执行；它没有 pageKey、没有 Binding，无法自行定位已发布的表单位置。**决策：调试页不做自动风格查找。** 需要沿用已发布风格时，由操作者显式选择「风格来源」——候选限定为当前 game/env 作用域内绑定了所选函数的已发布页面；工作台读取该页面发布 spec 中 `bindingContracts[].functionId` 等于所选函数的表单位置的 `FormPresentationSpec`。选择是会话态，表单旁显示来源标签；清除选择即回到描述符派生表单。

**页面/表单位点。** 页面来自 `GET /api/v1/console/pages`（已按 X-Game-ID/X-Env 限定作用域并经过 console 读权限门控）。按 `bindingContracts[].functionId === 所选 functionId` 过滤，再按规范路径定位每个候选页面的表单：`operation.form`（操作页）、`resource.actions.<actionKey>.form`（资源动作页，按动作 `bindingId` 匹配函数）、`composite.sections.<sectionKey>.form`（组合页区块）、`task.form`/`report.queryForm`（任务/报表页）。同一页面多个表单位置绑定同一函数时，选择器按「pageKey + 规范表单路径」分别列出。只复用呈现（`layout`/`groups`/`fields`/`variants`/`defaultVariant`、`submitButton`/`cancelButton`）；校验与下发仍以实时描述符的 `jsonSchema` 为真值——陈旧的已发布 schema 不可能削弱调试页的契约。发布风格不得改动 `jsonSchema`、可见性、默认值、校验规则与 Binding（SUI-045），故此替换按构造只影响展示。

**作用域、权限与回退。** 读取走既有 console 读门（`admin:all`/`console:read`/`pages:read`/`function:invoke`）与当前 game/env 作用域——调试页不读草稿、不跨作用域，也不复用已发布页的执行治理（调试执行仍走自身 invoke 路径）。若没有页面绑定该函数，选择器说明无风格来源，工作台保持既有 `derivePresentationSpec` 派生表单；来源页面无法解析或已下架时跳过并给出诊断，不静默改表单。复用呈现中的运行时风格切换器（SUI-036）保持可用，其选择同样是会话态、与来源选择互不耦合。本决策只落文档：选择器本身未在 SUI-043 实现，属后续 UI 任务。

### 主题外观范围决策（SUI-044，2026-11-26）

**决策：颜色与字体不纳入风格（变体）配置；密度已经纳入——以既有纯展示配置的结构化形式纳入。** 风格（`FormPresentationSpec.variants[i]`，SUI-031）描述表单*如何排布*，不描述*用什么颜色*。变体字段白名单（`internal/dashboard/spec/form_presentation.go` 的 `variantFieldKnownKeys`，web 侧 `web/src/utils/formValidation.ts` 的 `unknownVariantOverrideKeys` 镜像）恰是 SUI-045 纯展示集：逐字段 `widget`/`label`/`placeholder`/`description`/`role`/`unit`/`perTarget`/`width`/`order`/`enumOptions`/`remoteOptions`/`widgetProps`，以及页面级 `layout`/`groups`/`submitButton`/`cancelButton`。没有任何颜色、字体或密度 token 键在其中；出现未声明的键会被发布校验拒绝（`form_variant_illegal_override`）。

**密度在范围内——以结构化配置表达。**「紧凑」与「标准」是布局声明，不是主题 token：紧凑风格即 `layout: grid` + 缩小逐字段 `width`（SUI-028 的 12 栏协议值，渲染时乘二映射 antd 24 栏）、用 `order`/`groups`（`collapsible`/`collapsed`）分组、按需 `widget` 换选（`TextArea` 替 `Input`）。SUI-031 的标准/紧凑典型一对就是这样一组 `layout`/`width` 覆盖——密度已搭既有纯展示配置，不需要新 wire 字段或新 token。回退沿用既有规则：`layout` 缺省 → SUI-025 派生的标准纵向表单；`width` 缺省/越界 → SUI-028 类型派生跨度（`0` 与越界视为未设置）；`groups` 缺省 → 字段保持基础顺序。

**颜色与字体刻意不纳入。**

- 主题是**个人运行时偏好**，不是页面数据：主题套（blue/inkpink）× 明暗档（light/dark/system）存在浏览器 `localStorage`（`croupier-theme`/`croupier-theme-preset`，设置页「外观」切换），antd token 由 `<ThemeSync>` 推送（`web/src/utils/antdThemeConfig.ts`），CSS 变量由 `<html data-preset>`/`<html data-theme>` 切换（`web/src/global.less`）。把某位管理员选的颜色冻结进发布风格、施加到所有查看者的浏览器，会与该偏好及 CI a11y 扫描（`web/e2e/a11y-dashboard.spec.ts`，四套主题组合）强制的 AA 对比度红线冲突。
- antd 6 暗色算法会把十六进制种子再过一遍调色板派生（`#4096ff` → `#3983dc`、`#b8556b` → `#9f4b5e`），所以存下的 hex 在暗色下渲染值不同。只有 token *引用*跨亮暗稳定——未来若支持按表单强调色，也只能是运行时解析的语义角色，不能是字面颜色。
- 新增外观字段还意味着新 wire 面（Go 校验器 + web 镜像 + 编辑器 UI + 文档），而当前没有操作者需求记录——与 SUI-038 服务端偏好暂缓采用同一触发纪律。

**若日后出现按表单外观的明确需求（预设计划，未排期、未实现）：** 变体可声明*语义角色*——`accent`（→ antd `colorPrimary` / CSS 变量 `--brand-2`）、`surface`（→ `colorBgContainer` / `--app-panel-bg`）、`text`（→ `colorText` / `--app-text-strong`）、`secondary`（→ `colorTextSecondary` / `--app-text-secondary`）——渲染期按当前主题解析；角色解析不到时回退基础呈现（与变体 key 解析不到的回退链一致）。字体仍保持应用级（`fontFamily` 是全局 antd token）；不设按表单字体机制，CJK/拉丁混排字形栈与用户缩放的可访问性诉求都不支持它。任何此类扩展上线前必须重跑下方四组合对比度矩阵并通过 CI a11y 扫描。

**亮暗可读性（已验证）。** 同一风格与主题无关——它不携带颜色，继承当前主题 token。`web/src/utils/__tests__/themeContrast.test.ts` 把 `getAntdThemeConfig` 经 antd 6 `theme.getDesignToken` 解析为四套组合的**渲染值**（而非声明种子），对表单实际渲染的文字/控件色对断言 WCAG AA（≥4.5:1）。实测对比度（antd 6.6.0 `getDesignToken` 对生产配置，2026-11-26）：

| 组合 | 链接/容器 | 次要文字/容器 | 占位符/容器 | 主按钮白字 |
| --- | --- | --- | --- | --- |
| blue · 亮色 | 6.16:1（`#0958d9` / `#ffffff`） | 7.00:1 | 7.00:1 | 6.16:1（`#0958d9`） |
| blue · 暗色 | 6.18:1（`#5c99dc` / `#141414`） | 9.81:1 | 7.57:1 | 5.19:1（`#1668dc`） |
| inkpink · 亮色 | 7.16:1（`#93394d` / `#ffffff`） | 7.00:1 | 7.00:1 | 7.16:1（`#93394d`） |
| inkpink · 暗色 | 5.47:1（`#5c99dc` / `#1e1e32`） | 9.01:1 | 7.07:1 | 5.77:1（`#9f4b5e`） |

四套组合在亮暗下全部越过 4.5:1，因此同一紧凑/标准风格在亮暗主题下均可读。边界：最紧的一组暗色蓝主按钮（`#1668dc`，5.19:1，仍达 AA）；a11y e2e 扫描在真实页面上覆盖壳层（ProLayout/菜单），单测覆盖 antd 表单控件 token；两者都不覆盖应用主题上下文之外的游戏内嵌 webview。本决策只落文档与该回归用例：生产代码、wire 字段与编辑器 UI 均未改动。

## 9. 已知边界

- SUI-020 未新增任何 widget 实现：`DateRange` 与 `RichText` 仍仅声明、未实现，静默回退到类型默认控件；`Code`/`JSON` 仍是普通 textarea 字符串，不解析也不校验内容。能力提示仅为提示信息，不改变提交值。
- **列表关联口径依赖函数契约索引（#30）**：「涉及资源」与 `resourceKey`
  过滤的关联命中依赖 binding 函数契约在库内的 `resourceKey`；契约缺失或未重建
  索引时该 binding 不贡献资源（退化为 `resourceKey` 列口径）。菜单管理页的
  「已挂载页面」视图固定拉 `pageSize=200` 一页取挂载映射（挂载态低频小数据面），
  超 200 页的 scope 下该视图不完整
- **发布分级（T10/M5）覆盖 composite 保存与收件箱接受两处入口**：
  `pages.publishReview=auto` 的自动发布在 `POST /versioning/pages/composite`
  （组合页保存，T10）与 ProposalInbox「接受」（AcceptProposal，M5）生效；其余
  保持人工链——编辑器 SaveDraft 恒不自动发布，显式 accept-and-publish 本就直发。
  批量发布（BulkPublish/BulkRepublish）不受策略影响，权限语义不变；保存弹窗
  按响应三态提示（`published=true` → 「页面已发布」；`published=false` 带
  `publishError` → 「提案已创建，自动发布失败」+ 原因与人工重试指引；默认 →
  「提案已创建」进收件箱）。自动
  发布失败一律不回滚前置成功操作（提案/草稿保留，`publishError` 带回原因）
- **编辑器内绑定抽屉（T9）不同名绑定即时清理旧物料**：bound 契约建在运行时函数
  名下，原 operationId 名下的 unbound 契约行在绑定事务内即时清理
  （removeSupersededUnboundContract，与上传重放对称）——组件面板不再出现
  永不可执行的重复物料，资源语义槽位也不会因双候选冲突把 proposal 降级。
  抽屉内不展示 proposal/模板 freshness 提示（Proposal 队列有独立入口）
- **模板更新提醒（U11）只提示不自动同步**：实例化保持复制语义，提醒不提供一键
  更新（需手动重新拖入模板）；快照按 key 去重——同模板多次拖入只登记一次 digest，
  页面内删除模板节点也不摘除快照条目（快照描述「创建页面时用过哪些模板」，
  不追踪后续增删）；digest 提示在编辑器打开时一次性比对（编辑会话中模板再改版
  不实时刷新提示）
- **页签容器（V2）**：页签内组件的细粒度画布交互（拖拽排序/调宽/右键菜单）不生效，
  请用左侧大纲面板选中与删除（大纲树已递归全深，页签页内组件可见可选）；页签嵌套
  （tabs 进 tabs/页内再放 tabs）不支持；页内区块发布为整行堆叠（span 不生效）；
  预览里切换页签不回写编辑树（仅编辑态页签头切换记录激活页）；
  页签页内可拖入 staticForm/fnForm（#94 起页容器 allowedChildren 放宽，
  编译为 `display=tab` 的 static/form 区块）
- **卡片分组容器（#94）**：卡内区块发布为整行堆叠（span 不生效，同页签页）；
  卡片嵌套（tabs 页内再放卡片容器 / 卡片进卡片）不支持——wire 层卡内区块
  一律 `display=card`，嵌套层级在编译时折叠；卡组名与 modal/tabs 共享 group
  命名空间（编译器兜底前缀 `card-` 区分）；预览不渲染 Card 外壳（编辑态预览
  仍是虚线容器，发布端才聚合为 Card）
- 容器子级两层内完整交互（孙层为简化预览）
- 文本组件不参与发布（编译警告）；弹窗/页签页内 text 组件不进 spec
- 回读依赖提案或 draft 至少其一存在（三者都无则提示）
- container 的 click 事件无独立 section 挂载点（预览可用，发布忽略）
- 预览「模拟数据」开关**默认开启**：按函数 outputSchema 动态生成假数据
  （@faker-js/faker zh_CN，字段名启发式映射 uid/昵称/时间/手机号等），
  不调用真实函数——预览是编辑器内安全环境，默认不对 agent 发起真实调用
  （scope 不匹配时会得到 no live agent 之类的真实路由错误）；
  显式切到「真实数据」才走发布运行时（操作类函数有真实副作用）。
  无 outputSchema 或顶层非 object 结构时**模拟数据为空**（每节点提示一次），
  不伪造数据——与发布端真实调用为空的行为一致
- 编译警告（不再静默）：行操作参数的嵌套行路径
  （<code v-pre>{{row.a.b}}</code>，发布端只支持单段 row.字段）按字面量保存并警告；
  参数映射的未知 kind / 来源节点失效 → 警告并跳过该映射（不再静默归 page_state 或丢弃）
- 常量表单（staticForm）区块按画布顺序落库（2026-09 修订：服务端此前把 static
  统一追加到 sections 末尾，画布首位的常量筛选发布后会漂移到页尾）
- V5 表达式：预览运行时（编辑器内）尚未接入表达式参数求值（发布渲染器完整支持）；
  行操作参数仅支持 <code v-pre>{{row.字段}}</code>（跨变量表达式编译警告、按字面量保留）；
  模板混排文案（<code v-pre>"玩家 {{row.uid}} 已处理"</code>）属 V5.1 未实现
- **条件显示（U10）边界**：预览自 B1 起走正式渲染器，条件显隐在预览中同样生效；
  仅在回退的结构预览（无法无损编译的画布）下不受支持；dialog 区块不参与条件显隐
  （弹窗由动作显式触发）；条件隐藏不剔除执行（autoRun/refreshOn 照常跑）；编辑器
  仅产出叶子条件（等于/不等于/有值），嵌套 all/any 仅 wire 支持——回读遇到时
  警告丢弃（不静默）
- **级联失败策略（U9）边界**：策略运行时语义（失败标记、pause 提示、clear 清空）
  在发布渲染器（CompositeRenderer）生效；预览自 B1 起走正式渲染器，这些语义在
  预览中同样生效，仅在回退的结构预览下上游失败表现为「下游不重跑且无提示」。
  static 区块不执行绑定，cascadePolicy 对其无实际作用（wire 允许透传）
- **表格分页（D3）**：由表格组件的「服务端分页」设置配置（D3）——启用后编译为发布
  spec 区块的 `table.pagination`（`enabled` 加可选 `defaultSize`/`pageSizes`，编译期
  钳制到 [1,200] 并去重升序）。生成器不为组合区块推导分页（无资源语义上下文），未显式
  启用即保持关闭；未设置或未勾选时保持既有客户端分页（请求不带分页参数，存量页面行为
  不变）。`enabled` 时渲染器按 `page`/`pageSize` 请求并派生 `offset=(page-1)*pageSize`
  （不把页码当偏移量传）；执行器未返回 `total` 时按「本页满则可能有下一页」估算上界、
  不满页即收口（不把缺 total 误判为只剩当前页）；上游筛选/查询条件变化回首页；操作成功
  后的刷新（`onSuccessRefresh`/事件链）保持当前页码与筛选。绑定函数须实际消费
  `page`/`pageSize`——平台放行附加输入键，函数忽略即每页都返回全量（每页内容相同、页数
  按上界虚高）。游标分页与自定义 `totalKey` 未实现（wire 无游标字段）；服务端筛选下推未做
  （组合页筛选走查询表单 refreshOn 级联——列排序的下推已实现，见下条）；弹窗（dialog）内
  表格不分页且无表头排序
- **表格列排序（D3）**：非编辑器设置——生成器按绑定函数输出 schema 的数据类型机械标注：
  `dataType` 为 `number` 或 `datetime` 的列可排序，故表格组件的列选择（只选 key）不提供
  逐列可排序开关，发布时列是否可排序仅取决于其 dataType。客户端分页下排序对返回行本地执行
  （number 按数值、其余按字符串码点、缺失值排末尾）；服务端分页启用时点击表头在请求中附加
  `sortBy`/`sortOrder` 并重跑回首页（绑定函数须真正消费这两个键——平台放行附加输入键，
  函数忽略即返回未排序页而 UI 仍显示排序箭头）。排序不进区块筛选指纹，故不触发行选择的
  旧选择核对提示；弹窗内表格逐列原样渲染（无表头排序 UI）；仅两态升/降（无取消态、无多列
  排序），不跨页面刷新保留
- **表格列语义（D5）**：非编辑器设置——渲染器从绑定契约输出 schema 的 `x-*` hints 派生。
  `x-field-role="identity"` 坍缩为固定左列可复制身份列；`x-enum-options` 渲染为彩色状态标签；
  `x-field-unit` 追加到列头与 `number` 单元格值；`dataType:"datetime"` 单元格带显式浏览器
  时区标签（`UTC±HH:MM`）。弹窗内表格保留语义单元格渲染但不加表头排序 UI。危险确认框从目标
  表单的 `FormFieldSpec.role`/`unit` 取同款语义（身份加粗置前、到期红字、amount/quantity 值
  带单位后缀）；声明 `x-field-per-target` 的字段在表格区块危险动作多选目标 >1 时另示总量条目
  （`值 × 目标数`，单位与语义复用）——仅显式声明的字段聚合，未声明字段绝不乘总量（不做语义
  猜测）。边界：单位仅展示（不做缩放或换算）；`identity` 之外的 role 不改变列布局；
  时区标签为浏览器本地偏移（无游戏级 tz 配置）。表单下拉标签走同一 hints 契约：schema 表单
  渲染器把 schema 级 `x-enum-options`（回落 schema `enumNames`、再回落原始值）归一进
  `ui:options.enumNames` 供固定 rjsf runtime 消费——只在 schema 级写 `enumNames` 会让下拉
  露原始枚举值（GUX-017）
- **表格行选择（D2）**：由表格组件的「行选择」设置配置——启用多选后编译为发布 spec
  区块的 `table.selection`（`multiple` 加可选 `identityKey`，身份列从输出 schema 选）。
  生成器不为组合区块推导行选择（无资源语义上下文），未显式启用即保持既有单选 radio
  （`rowSelected` 事件语义不变）。`multiple` 时发布态表格渲染 checkbox 多选与选择栏：
  已选总数计数；部分已选对象不在当前页时显示「本页可见」计数；「查看目标清单」逐条列出
  全部已选对象（身份列置前，最多带三列展示列）；「取消选择」；以及筛选变化后的旧选择
  核对提示（翻页不算筛选变化；筛选变化且选择非空即提示——跨页保留的键无法区分「仍在
  其它页」与「已被新筛选排除」，需算子核对后清除或重新勾选）。已选行写入区块运行时
  `selectedRow`（首行）/`selectedRows`（全行），<code v-pre>{{...selectedRows.x}}</code> 表达式与服务端
  inputAssignment 同源；`rowSelected` 仍按首次勾选的首行触发。行身份按
  `selection.identityKey` → `table.identityKey` → 行 `id`/`key` → 行对象兜底，与
  `rowKey`、目标清单、计数取同一口径。边界：弹窗（dialog）内表格无选择栏；「本页可见」
  计数按本区块 `items` 计算（服务端分页即当前页，客户端分页即全量结果集——此时与已选数
  相等、该提示不出现），跨页核对主要面向「服务端分页 + 稳定身份列」场景；目标清单最多
  展示三列；确认框本身不含目标条目（危险动作的目标值已由动作自身参数携带）；除表头全选
  外无逐行选择/禁用控制
- **危险操作确认（D2）边界**：`danger` 动作执行前必弹确认框，确认内容按目标弹窗表单的
  字段标题渲染预填参数（枚举值映射为选项文案，不显示原始字段 key）并列动作链步骤；带
  `targetSection` 时确认后才开弹窗并执行动作链，纯动作链的危险按钮先确认再执行（执行类
  步骤失败即中止整条链，B2 既有语义）。字段语义强调覆盖 `x-field-role` 声明的
  identity/reason/expiry/amount/quantity（未声明 role 的字段照旧渲染）；`openModal` 链步骤无 danger
  标志位。危险动作确认的是打开弹窗时的预填参数，但弹窗内参数仍可编辑：提交前把最终值与
  已确认参数按键全量比较（新增/删除/改写任一参数都算改动，空值归一为「未填写」），有改动
  就按最终值再确认一次，未改动沿用原确认直接执行，取消重新确认则不执行且弹窗保留已改参数；
  重新确认只对由危险动作打开的弹窗生效（非危险打开不带确认基线，改动即提交），基线随弹窗
  关闭或下次打开失效；独立操作页自身确认框（`OperationPageRenderer`）对待确认参数同样按
  字段标题/枚举文案/单位渲染（不显示原始字段 key），与组合页确认条目渲染共用同一实现
- **执行反馈（D4）边界**：提交结果分三类——同步结果为业务执行成功（触发 `success` 事件、
  刷新 `onSuccessRefresh` 目标、关闭弹窗）；`approval` 提示「已提交审批」并给审批单号与
  审批中心深链入口（`/approvals?approvalId=...`），`task` 提示「任务已提交」并给任务号与任务中心入口（`/ops/jobs`）——两者都不关弹窗、不发 success 事件、
  不刷新目标。失败保持弹窗与已填参数，展示稳定错误码与服务端原因，权限不足由 `details` 收敛为原因行（`required` 权限 / `allowedRoles` / `functionId`），不只显示通用状态文案；服务端 `details` 里的
  字段级错误经共享表单渲染器的 `externalErrors` prop 注入对应控件下方（RJSF
  `extraErrors` 的字段级 `__errors` 形态），不再以独立列表复述，反馈条只汇总表单外
  字段（不在区块 schema 里）的错误。未实现：失败后已填值保留（inline（非弹窗）表单区块
  提交期间豁免整卡 loading 骨架——骨架会卸载表单丢掉已填值，在途状态由表单
  `disabled` 表达）；操作页任务结果面板带显式「查询执行状态」入口
  （`onQueryTaskStatus` prop 查任务状态 API，面板内渲染状态 Tag、进度与 message/error）
  ——查询在页内闭环，面板同时提供「前往任务中心」入口（`/ops/jobs`）；审批入口固定跳 `/approvals`；仅文档化的权限 details 键渲染为原因行（其余 `details` 仍按字段级处理）。
- **执行幂等（D4）边界**：页面 binding 执行带 `Idempotency-Key` 请求头（已发布与草稿
  预览一致），服务端保证同 key 在占位窗口内至多真实执行一次——已完成重放存储结果
  （响应体 `replayed: true`，成功 toast 改为「返回服务端记录的结果（未重复执行）」），
  进行中判 `409 idempotency_key_in_use`（结果未知，稍后用同一请求重试），同 key 不同
  内容判 `409 idempotency_key_reused`；不带头则完全不启用幂等。客户端按执行意图
  （页面 + 绑定 + 上下文）保留 key：同步结果释放（同内容再提交是新意图），审批/任务
  结果保留 10 分钟（重复提交重放同一单号而非新建）。未实现：下发失败后占位保持
  `running` 满 15 分钟窗口（结果确实未知，窗口内重试得到 409 而非静默重跑）；key 只存
  标签页内存（刷新页面生成新键、缓存淘汰后重试退化为新意图）；窗口到期后的回收是
  真实重跑而非重放；重放的同步成功在操作页（`OperationPageRenderer`）同口径呈现——
  成功 toast 与结果卡片标题都换成「返回服务端记录的结果」文案（配置了
  `resultView.successMessage` 时同样被替换）
- **传输失败反馈（D4）边界**：写操作下发遇超时或网络中断，按「执行结果未知」（warning）
  而非「已失败」呈现——请求可能已在服务端执行，不得盲目重复提交；安全重试走幂等键
  （已完成 key 重放记录结果、在途 key 返回 409），阶段条不落 submit error（结果确实
  未知）。服务端已应答的 HTTP 错误（有响应体，包括 message 含 timeout 的 504）是已知
  结果，仍按错误呈现。
- **操作页多阶段状态反馈（D1）边界**：提交后操作页在结果卡上方追加一条紧凑 `Steps`
  阶段条（提交 → 审批 → 执行），由驱动结果卡的同一状态派生（辅助函数
  `web/src/components/PageRenderer/operationStages.ts` 的 `describeOperationStages`）：
  同步结果两阶段均完成；`task` 结果保持执行阶段进行中，直至查询到的任务状态收口
  ——操作页任务状态查询喂同一派生，`completed` 落执行阶段完成、`failed`/`cancelled`
  落执行阶段 error（查询前保持进行中）；`approval` 结果按已查询的
  审批状态推进（通过前为进行中，拒绝/过期为 error），执行阶段只在审批通过后推进
  （同步续跑为完成、续跑转任务为进行中）。提交失败停在提交阶段 error，不渲染流程
  未到达的阶段；重置结果后阶段条一并清除。阶段条即共享组件
  `web/src/components/PageRenderer/OperationStageBar.tsx`，已同样接入
  `CompositeRenderer`（区块反馈内派生自该区块的 running/失败/待处理状态——复合编排
  无审批状态查询通道，审批待处理按进行中呈现）与 `TaskPageRenderer`（completed 任务
  执行阶段为完成、running/pending 保持进行中、failed/cancelled 为执行阶段 error——
  提交已成功，即派生里的 `executeError` 终态）。未实现：该条为纯追加展示层，无
  `PageSpec` 字段、编辑器无设置项、发布行为不变；阶段条不重复信息（审批单号、
  任务号与失败原因仍由结果卡承载）；审批阶段只随已查询状态推进，首次查询前保持
  进行中；复合编排无审批状态查询通道，审批阶段无法推进到完成

- V5-T5.7 端到端线上验收（提案→发布→真实联动）待执行
- Selector 一键同步（8.5 节）边界：prev schema 只存一版且仅在本功能上线后的下一次
  契约更新才写入，存量漂移页首次同步走启发式（confidence=low）；多跳漂移
  （发布后又改契约）digest 判定不符时同样降级；composite 页新增 required 输入
  一律 manual_required；新 required 字段补 form 要求页面表单有同名字段，且
  resource 语义盲区（新 required 恰为 identity 字段时应来自 row 源）只在 reason
  里提示核对、不自动推断；同步不自动 publish
- **预览共用运行时（B1）边界**：预览消费服务端生成 spec、经生产渲染器出图，两侧共用
  `useCompositeRuntime` hook；预览执行在模拟与真实之间切换——模拟按契约 schema 合成样例数据；
  真实预览走服务端校验的草稿执行入口，操作类函数与审批在草稿上确有真实副作用（不发布任何内容，
  应在测试游戏上使用）。回退的结构预览渲染器（`PreviewRuntime`）保留自有交互环、未接共用 hook；
  模拟模式下 autoRun 失败只写区块结果标记（经 cascadePolicy 与未绑定态可见），区块内失败提示条由
  表单提交出口产生；无法无损编译的画布（文本节点、非卡片容器）或预览请求失败时回退结构预览并列出
  阻断项，此时预览不是与发布一致。画布被生成链拒绝的原因按统一错误形状返回（`details` 键为请求体
  字段路径），预览栏与保存/发布弹窗共用 `ErrorDetailList` 内联逐条列出


- 嵌套表单字段路径（SUI-019）：`FormFieldSpec.key`（以及 `groups.fields` 的每一项）是字段标识，接受旧的顶层裸属性名，或 JSON Pointer（RFC 6901）——对象子字段写作 `/address/city`、数组项写作 `/tags/-/label`，`~0`/`~1` 转义保证键名含点或斜杠时无歧义定位。`derivePresentationSpec` 现在为携带 hints 的嵌套字段产出指针标识（无 hints 时嵌套结构仍整体渲染，行为不变），渲染器把 label/description/required/可见性作用在解析出的节点上，并按路径隐藏与顶层字段同规则一致。边界：指针字段不参与 `ui:order`（rjsf 只接受根属性名）；穿越数组的路径的值删除/写入是空操作，因为数组按整体提交与投影；定位不到的指针会报出原因而非静默丢弃（升级为保存/发布阻断见 SUI-021）；编辑器侧嵌套/分组字段编辑见 SUI-029。见 [PageSpec 协议](../architecture/pagespec-protocol.md#字段标识sui-019)。

## 移动端消费已发布页面

已发布 spec 有第二个消费方：移动端客户端经自有最小渲染器（`mobile/lib/features/pagespec/`）渲染，wire 与 web 渲染器一致（列表 / 详情 / bindings-execute + 客户端 selector 投影）。覆盖四页型（`resource`/`operation`/`task`/`report`）；移动端不支持的块、widget、筛选与图表类型经页面内可见台账显式降级而非静默消失——composite 页画布、`date`/`daterange` 筛选、报表图表类型为 web 专属，不支持的表单 widget 从表单移除并注明。PageStudio 改字段重新发布后，移动端下次拉取即生效（spec 驱动，无需改移动端）。细节与已知平台缺口（生成器 task 绑定携带空 path `page_state`，两端客户端投影一致跳过）见 [PageSpec 协议 §移动端消费](../architecture/pagespec-protocol.md#移动端消费mobile-companion-渲染器)。
