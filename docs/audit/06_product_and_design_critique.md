# 06 产品功能与架构诊断报告

> **审计基线**：`ce933908`（2026-12-11），输入为 `01_inventory_and_stack.md` ~ `05_debt_and_bottlenecks.md`（v2 修订版）。
> **事实核验**：见 `12_fact_check_06_08.md`（2026-12-12）；本文的代码事实引用已按 v2 基线对齐。
> **⚠ 文档性质**：本文含**项目所有者口述的业务数据**（部署规模、使用体感、不可破约束）与**主观架构判断/行业对标**，这些不是代码事实；代码事实一律以 `01–05`（v2）为准。文中出现的 `session_timeline`、`trace_preview`、`app/query`、`domain/*` 等均为**目标态提案**（以“建议/改为/删除后/新增”等措辞标识），在代码中不存在。
> **v3 修订（2026-12-12）**：① 读模型粒度从 trace 改回会话（`session_timeline`）+ 预览窄表（`trace_preview`）；② 解析产物原子性改“两段式”，不把检测器塞进同一事务；③ 目标分层图的依赖方向改为依赖倒置（`domain ← infra`，端口在 `domain`）。修正明细见 `07` 文首与 `12` §9。
> **业务校准**（2026-12-12，来自项目所有者）：
> - 产品是**个人/小团队工作台**，网关、观测、回放三条线都在用，**缺一不可**；
> - 真实部署在**公司内网**，2~5 人共用一套，**所有人都是 admin**；
> - 量级：**每天约 5,000 个请求**，单个请求约有 **100 步 trajectory**，已连续运行**近一年**（约 180 万请求量级）；
> - 当前体感：**代理转发稳定可靠**；最痛的是**统计信息页卡**、**前端布局粗糙/信息冗余/看不清**；
> - 不可破：老 V2 cassette 继续可读可回放、Postgres 原地平滑升级、对外 HTTP API / MCP / CLI 有外部脚本或 agent 在用、`credential_mask_audits` 的明文真值必须保留；
> - 未被列为"必须保留"：`export/import` 跨部署合并（本报告按**维护模式**处理，不删除、不投入）。
>
> **证据简写**：`02 §x` = 功能清单章节；`03 §x` = 业务逻辑与不变量；`04 链路x` = 执行链路；`05 D/P/R/M-xx` = 债项编号；反引号内为文件/符号/表名。
> **判断口径**：✅ 只表示"方向成立、不需要重写"，不代表不需要打磨；❌ 只收"会咬人"的状态机、权限、必现 Bug、资源保护缺陷；✂️ 是"删/合并"；🔄 是"方向对但职责、流程、数据结构要重塑"。

---

## 0. 执行摘要

**一句话结论：Trajecta 不是烂系统，而是一个"三条产品线挤在一个壳里"的工作台。** 代理转发、录制、遮蔽、路由这些真正难的部分已经是资产；真正拖体验的是 **Monitor 的读模型和前端信息架构**，而不是数据库写入或 Go 代码质量。

五个判断：

1. **数据面是资产，不要重写。** `internal/proxy`、`pkg/recordfile`、`pkg/replay`、`pkg/secretmask`、`internal/router` 的核心逻辑在 5,000/天的量级下没有结构性问题（05 §6 也确认了 13 项"不是问题"）。重写它们只会把稳定变成不稳定。
2. **Monitor 是主战场，但它的"读模型"是现场拼出来的。** 打开一个 trace 会并发 6 个请求（detail/raw/observation/findings/resources/performance），其中 4 个（detail/raw/observation/findings）会各自 `os.ReadFile` 一次（04 链路 6、05 P-01），会话统计每次用 4 秒/4 并发现场解析（05 P-06）。在你"每请求约 100 步"的量级下，这不是"慢一点"，而是**每次点统计都在重做一遍解析**。
3. **功能冗余不是"功能太多"，而是"同一对象有多个入口/多套实现"。** 3 套协议解析器（+ Monitor 视图层）、2 个探测核心 + 1 个发现 + 1 个包装、3 层路由、2 套转换、2 种 URL 机制 + 1 个写辅助、3 处格式化实现（37 个唯一 `format*`）、`PANEL_HEAD` 抄了 22 遍（01 §5、05 D-05/D-08）。这些是"AI 方言"的实体化，不是产品能力。
4. **最危险的缺陷是可靠性/资源类，不是风格类。** 解析产物 5 次独立写、findings 失败被吞（05 R-01/R-02）、详情读无大小上限（05 P-01）、容量/保留策略完全未实现（05 R-06）、明文真值无访问审计。这些会在真实流量下咬人。
5. **在 2~5 人全 admin 的现实下，不要做 RBAC/多租户。** 但必须留 `Principal / Scope / Project` 的缝，并把"查看明文"从"列表默认返回"改成"显式 reveal + 审计"。这是**低成本、高收益**的安全姿势，不是过度设计。

**明确不做**：微服务、消息队列、事件溯源、Kubernetes、图数据库、多租户计费、完整 RBAC、数据集/实验平台（evals 已退役）、新协议族、新检测插件。理由见 07 §1.4。

---

## 1. 行业对标与定位校准

### 1.1 三条产品线的主次必须明确

用户说"三者缺一不可"，这是事实，但"缺一不可"不等于"平均用力"。建议按下面的层级分配投资：

| 层级 | 产品线 | 当前状态 | 投资策略 |
|---|---|---|---|
| **双主线 A** | **观测/排障**（Monitor：traces / sessions / findings / routing explain） | 能力齐全，但读模型现场拼、IA 冗余、统计页慢 | **本轮重做重点**：读模型、详情 IA、性能、前端一致性 |
| **双主线 B** | **LLM 网关**（proxy / router / channel / models / limits） | 稳定可靠，是日常入口 | **冻结核心，只做加固**：契约测试、错误码、探测收敛、少量配置整理 |
| **支撑 C** | **录制/回放**（cassette / `pkg/replay` / ATIF） | 差异化能力，质量高 | **冻结格式，补体验**：从 trace 到 replay 的一键闭环、golden 回放 |
| **维护 D** | **运维/迁移/合并**（upgrade / layout / export-import / SQLite 归档） | 低频、复杂、易误用 | **维护模式**：只修安全与正确性，不加功能 |

这个分层解释了一个表面矛盾：**为什么"三条线都保留"，却要砍掉 12 个功能、重塑 43 个功能。** 砍的不是产品线，是同一产品线里的重复入口和错误职责。

### 1.2 同类成熟产品的标准做法

下表是"行业常见范式"，不是要求逐条照抄；用于判断我们哪些地方违背了用户直觉。

| 维度 | 成熟产品常见做法（代表产品） | Trajecta 现状 | 判断 |
|---|---|---|---|
| **核心对象模型** | Workspace/Project → Trace → Span/Generation → Session/Thread（Langfuse、LangSmith、Helicone、Phoenix） | 有 trace / exchange / observation / session，但**三套解析器 + 多套视图模型**（01 §5.1、05 D-03） | 🔄 对象齐全，缺"唯一读模型" |
| **Trace 详情 IA** | 一个 trace 页：顶部摘要 + 瀑布/时间线 + 输入输出 + 用量 + 元数据；重内容按需加载 | **9 个 tab**，conversation/protocol/trajectory/stats/tools/audit/resources/request/raw（无 xir tab）；一次加载并发 6 个请求，其中 4 个会重读文件（02 §4、04 链路 6） | 🔄 **最大 IA 债** |
| **统计/轨迹** | ingest 时物化 span/step；页面只读聚合结果（Langfuse observations、LangSmith runs） | `sessionsteps.Build()` 每次 4 秒/4 并发现场解析（05 P-06） | 🔄 **最大性能债** |
| **会话/线程** | Trace 聚合为 Session/Thread，默认展示时间线 + 用量 + 错误 | 7 个 tab（timeline/trajectory/stats/traces/audit/performance/analysis），与 trace 详情重复（02 §4） | 🔄 合并为 3 个 |
| **总览** | 一个 dashboard，时间范围 + live 开关 + 可保存视图 | Overview 与 Live 两页，指标高度重合（02 §11.2-21） | 🔄 合并 |
| **模型/供应商** | 一个 Models 页：库存、用量、渠道、能力、别名；Provider → Credential/Channel → Deployment 三层词汇 | `模型广场` / `模型使用` / `模型详情` 三个入口；`/api/models` 与 `/api/model-square` 两套读模型；`channel`/`provider`/`upstream`/`route_target`/`preset` 五个词（02 §6、05 D-06） | 🔄 词汇与入口都要收 |
| **质量/问题** | Issues/Findings 列表 + trace 内联 + 设置页；XIR/结构图属于开发者文档，不是产品页 | 质量页 **7 个 tab**（findings/mappings/suppressions/analysis/health/lineage/xir；**无 masks**，masks 在 trace/events 页）（02 §5） | 🔄 合并；XIR 页 ✂️ |
| **权限** | Org → Workspace/Project → 角色（owner/admin/member/viewer）+ 按项目的 API key scope | 只有 admin / 非 admin；2~5 人全 admin；明文真值同权限（03 §6.9） | ✅ 当前够用；但要留缝 + reveal 审计 |
| **网关** | Virtual key、budget、rate limit、fallback、model registry（LiteLLM、Portkey、Kong AI Gateway） | 渠道/模型/路由/sticky/限流/健康都有；缺 budget/成本（非当前痛点） | ✅ 核心成立；不做预算系统 |
| **回放** | Cassette 按测试生成；record mode（once/new/all/none）、matcher、fixture 管理（VCR、Polly） | `pkg/replay` + V3 cassette 质量高；但 UI 没有"从 trace 生成 replay 测试"的闭环 | ✅ 能力成立；补一个小闭环 |
| **数据生命周期** | Retention、sampling、PII 控制、访问审计（SaaS 观测平台必备） | cassette 永久增长；`trace.retention_days` 等三键**代码里不存在**（05 R-06） | ❌ 必须补 |

### 1.3 违背用户直觉或行业常识的 10 个设计

> 每条都指向 01~05 的具体位置；"行业常识"指同类产品的默认交互，不是绝对真理。

1. **同一个 trace 拆 9 个 tab，详情一次加载并发 6 个请求、其中 4 个读盘。**
   - 证据：`TraceDetailPage.tsx` 2,992 行、9 tab（02 §4）；打开页面并发 detail/raw/observation/findings/resources/performance 六个请求，其中 detail/raw/observation/findings 各自整文件读 cassette（findings 经 `xirFindings → Inspector.InspectFile`；resources/performance 只读索引行）（04 链路 6、05 P-01）。切 tab 本身走 Query 缓存，不重复请求。
   - 为什么反直觉：用户以为"切 tab 是看同一份数据的另一面"，实际是打开页面就要解析多份子资源。文件越大、步骤越多，越慢。
   - 行业做法：一次 `GET /api/traces/{id}` 返回摘要 + 对话 + 用量；timeline/raw 作为子资源懒加载；多个视图共享同一个解析缓存。

2. **"统计"要等 4 秒，而且每次打开都重算。**
   - 证据：`internal/sessionsteps/build.go -> Build()` 4s 预算、4 workers（05 P-06）；trace 详情与会话详情各触发一次。
   - 为什么反直觉：统计是"已经录制完的事实"，用户预期是毫秒级读取，不是"现场分析"。
   - 行业做法：解析 worker 在 ingest 时物化 step/timeline；页面读聚合表。

3. **"渠道 / 供应商 / 上游 / 路由目标 / 预设"五个词指三个对象。**
   - 证据：`ChannelsPage` 导出 `ProvidersPage`、接口 `/api/channels`、文案 provider（05 D-06）；`GET /api/upstreams`（运行时）vs `/api/channels`（配置）；`UpstreamDetailPage` 无导航入口（02 §6）。
   - 为什么反直觉：用户不知道"改上游"是改配置还是改运行时；事件页链到 `/upstreams/:id`，但导航里没有。
   - 行业做法：**Provider（厂商）→ Channel/Credential（连接+密钥）→ Deployment/Model（可路由模型）**；运行时健康是 Channel 的一个状态，不是第二个对象。

4. **模型有三个入口、两套读模型。**
   - 证据：`GET /api/models`（流量视角）vs `GET /api/model-square`（库存视角）（02 §11.1-1）；页面 `模型广场` / `模型使用` / `模型详情`（02 §6）。
   - 为什么反直觉：用户找"某个模型到底在哪些渠道、还能不能用"时，不知道去哪个 tab。
   - 行业做法：一个 Models 页，Inventory / Usage / Aliases 三个 tab，共用同一份聚合查询。

5. **Overview 与 Live 两页指标重合，只是一个自动刷新。**
   - 证据：Overview 读 `GET /api/overview?sections=traffic` + `GET /api/events/summary`；Live 读 `GET /api/traces` + `/api/upstreams` + `/api/settings/analysis-queue`，5s 采样（02 §3、`OverviewPage.tsx:116/124`）。Live 是 Overview 的超集：Overview 的 `/api/overview` + `/api/events/summary`，Live 也读，并另加 traces/upstreams/analysis-queue。
   - 行业做法：一个 dashboard，时间范围 + "实时"开关；不维护两套布局。

6. **质量页把 7 个不同抽象层级的东西平铺成 tab。**
   - 证据：findings / mappings / suppressions / analysis / health / lineage / xir（7 个；masks 不在质量页，02 §5）；`XirStructureMap.tsx` 849 行（01 §6.3）。
   - 为什么反直觉：findings 是"问题"，masks 是"安全审计"，mappings 是"配置"，analysis 是"任务"，health 是"系统状态"，lineage 是"调用链"，XIR 是"开发者文档"——它们不该是同级 tab。
   - 行业做法：Issues（findings）+ Security（masks/suppressions）+ Analysis（jobs/health），lineage 内联到 trace/session，XIR 结构移到 `docs/`。

7. **请求详情把"重分析 / 资源解析 / 修复统计"三个修复类动作放在不同角落，用户不知道差异。**
   - 证据：头部有"修复统计"（`repair-usage`）与"重分析"（`reanalyze`），资源 tab 另有"资源解析"（`reparse`）；三个 API 都在 `POST /api/traces/{id}/{reanalyze|reparse|repair-usage}`（02 §4、`TraceDetailPage.tsx:714-724/922`）。
   - 为什么反直觉：绝大多数日常场景只需要"重新分析"；"修 usage"是数据修复，属于运维动作，不该出现在日常详情页。
   - 行业做法：一个"重新分析"；修复类动作放到 admin/CLI。

8. **渠道页内嵌路由设置面板。**
   - 证据：`ChannelsPage.tsx` 2,007 行，列表 + 图表 + 创建 + 路由卡（01 §2.5、02 §6）。
   - 为什么反直觉：用户来"加一个渠道"，却被路由策略、限流、告警包围；路由是全局策略，不是某个渠道的属性。
   - 行业做法：Channels 只管连接/密钥/模型；Routing 是独立设置页；Inspector 也在 Routing。

9. **事件收件箱与解析/findings 失败割裂。**
   - 证据：`/events` 是用户事件；`parse_jobs` 到上限会写 `system_events`（03 §6.1），但 `scanFindings()` 失败只 warn、job 仍 done（05 R-02）；两者没有统一的"需要处理"视图。
   - 为什么反直觉：用户看到"已解析"但 findings 缺失，不知道去哪查；系统事件和业务事件是同一个"需要处理的事"。
   - 行业做法：统一 Issues/Events，按 severity/source 过滤；解析失败和 findings 失败都是 source。

10. **明文真值默认同权限返回，且没有访问审计。**
    - 证据：`credential_mask_audits` 存 `original_value` / `stand_in_value`（03 §1.6）；`GET /api/secret-masks` **和 `/api/secret-mappings`** 都对任意 admin 返回真值/假值（02 §5）；无 TTL、无 reveal 事件（05 R-06）。
    - 为什么反直觉：用户以为"遮蔽"是安全措施，但审计表本身是明文库；2~5 人全 admin 时，等于所有人都能看。
    - 约束：明文必须保留（用户明确要求）。所以不是加密/删除，而是**列表默认打码、显式 reveal、reveal 写审计、加保留策略**。

### 1.4 无效内卷 / 重复建设清单

> 这些不是"功能"，是同一能力的多套实现。它们是 AI 多轮叠加的直接产物，也是后续维护成本的主因。

| # | 重复建设 | 证据 | 处置 |
|---|---|---|---|
| 1 | **3 套协议解析器**（`pkg/llm`、`pkg/observe`、`pkg/xir`）+ `monitor/parser.go` 的视图模型层（复用 `pkg/llm`） | 01 §5.1-2；05 D-03 | 以 XIR 为唯一规范模型；`monitor/parser.go` 的视图模型改为 XIR 投影；`llm` 只留 usage/适配 |
| 2 | **探测分散**：2 个核心（`modelprobe`/`providerprobe`）+ 发现（`upstream/checker`）+ 包装（`channel/service`） | 01 §5.1-6；05 D-05 | 收敛为 1 个 probe 核心 + 3 个薄适配 |
| 3 | **3 层路由**：`internal/router`、`internal/routeplan`、`pkg/route` | 01 §5.1-4 | 只留 `internal/router` + `routeplan.DecideResponses`；删 `pkg/route` |
| 4 | **2 套协议转换**：`pkg/xir/convert`、`pkg/protocolconvert` | 01 §5.1-3 | 保留 XIR；legacy 一个 release 后删 |
| 5 | **2 套持久化**：raw SQL、ent（13 实体） | 01 §5.1-1；03 §2 | 新代码 raw SQL；ent 冻结收缩，不再新增实体 |
| 6 | **3 套迁移入口**：`appdbmigrate`、`migrate`、`legacymigrate`；CLI 上 `migrate`/`db migrate`/`upgrade` | 01 §5.1-7；05 D-06 | 统一命名与分组；保留别名 |
| 7 | **2 种 URL 机制 + 1 个写辅助**：裸 `useSearchParams`(20 文件)、nuqs（1 直接 import + 1 adapter，2 个页面用其 hook）、`setOrDeleteParam`(19 文件，配合 `useSearchParams` 的写辅助) | 01 §5.2-2；03 §5 | 统一到 nuqs + 一个 `useUrlFilters`；`setOrDeleteParam` 删除 |
| 8 | **3 套格式化 / 37 个唯一 `format*`**：`lib/monitor.ts`、`routes/system/format.tsx`、`lib/sessionSteps.ts` | 01 §5.2-1；03 §6.15 | 一个 `lib/format.ts`；保留逐页空值语义的迁移表 |
| 9 | **22 份 `PANEL_HEAD`**、18 份 `PANEL_BODY`、16 份 `SECTION_TITLE` | 05 D-08 | 一个 `<Panel>` / `<PanelHead>` 组件 |
| 10 | **9 种弹层**：dialog/alert-dialog/sheet/confirm + 5 个定制 | 01 §5.2-4 | 一个 `<Modal>` API + 3 个变体 |
| 11 | **3 套表格**：`data-table`、`ui/table`（仅被 data-table 引用）、3 处手写 `<table>` | 01 §5.2-5 | 列表页统一 `DataTable`；小静态表保留 `<table>`；`ui/table` 降为 `DataTable` 内部原语，不直接给页面用 |
| 12 | **5 层状态/空态/骨架**：`ui/states`、`patterns/{empty-state,error-state,async-boundary}`、2 套 skeleton、`LoadingOverlay` | 01 §5.2-6 | 一个 `AsyncState` + `Skeleton` |
| 13 | **2 套通知**：`patterns/notify.ts`(1 调用)、直接 `toast`(10 文件) | 01 §5.2-7 | 统一走 `notify.ts` |
| 14 | **2 套模型读模型**：`/api/models`、`/api/model-square` | 02 §11.1-1 | 一个聚合查询 + 两个视图 |
| 15 | **2 套预设目录**：`/api/provider-presets`、`/api/catalog/providers` | 02 §11.1-2 | 合并，`?include_hidden=` |
| 16 | **2 套会话指标/轨迹**：`sessionanalysis`、`sessionsteps`、`trajectory` | 02 §11.1-6/7 | 一个 `session_timeline` 读模型（按会话，不按 trace） |
| 17 | **2 套"全局资源目录"**：trace 级有 UI，全局 API 无 UI | 02 §12 | 全局 API 标记 deprecated，保留表 |
| 18 | **2 套"修 usage"入口**：详情页按钮 + CLI | 02 §4、§10 | 只留 CLI/admin |

### 1.5 定位校准结论

| 对象 | 结论 | 理由 |
|---|---|---|
| 代理转发 / 路由 / 录制 / 遮蔽 / 回放 | **保留，冻结核心** | 稳定、难、是资产；5,000/天不是它们的瓶颈 |
| Monitor 读模型 / 详情 IA / 统计 | **投资，重塑** | 用户最痛；当前实现是"现场拼装" |
| 前端视觉与一致性 | **投资，收敛** | 用户明确说"布局粗糙、信息冗余、看不清" |
| 渠道/模型配置 | **重塑 IA，冻结能力** | 入口错位、词汇混乱；不需要新能力 |
| 回放体验 | **小步补闭环** | 从 trace 生成 replay 测试/下载 cassette；不做数据集平台 |
| export/import / SQLite / layout | **维护模式** | 用户未列为必须；低频；保持契约即可 |
| 检测插件 / 新协议 / 新 MCP 工具 | **冻结新增** | 当前不是痛点；新能力会继续制造"方言" |
| RBAC / 多租户 / 计费 | **不做** | 2~5 人全 admin；YAGNI |

### 1.6 目标信息架构（一页纸）

这不是重画皮肤，而是回答"用户从哪进、先看到什么、重内容什么时候加载"。

| 层级 | 现状 | 目标 | 理由 |
|---|---|---|---|
| **一级导航** | 3 组 11 项（`NAV_GROUPS`） | **5 组**：Overview / Traces / Quality / Configure / System | 与用户任务对齐；配置与观测分开 |
| **Overview** | Overview + Live 两页 | 一个 dashboard + "实时"开关 | 指标不重复；少一个入口 |
| **Traces** | 请求 / 会话 / 项目 3 tab | Requests / Sessions / Projects，保留 3 tab | 方向对；只修列表与详情 |
| **Trace 详情** | 9 tab：conversation/protocol/trajectory/stats/tools/audit/resources/request/raw | **4 主 tab**：Conversation / Timeline / Usage / Raw；Tools/Resources/Audit 折叠为次级 | 同一份数据只读一次；首屏是"看发生了什么" |
| **Session 详情** | 7 tab | **3 tab**：Timeline / Usage / Traces | 去掉与 trace 重复的 audit/performance/analysis |
| **Quality** | 7 tab 平铺 | **3 tab**：Issues（findings）/ Security（masks+suppressions）/ Analysis（jobs+health） | 按抽象层级分组；lineage 内联；XIR 移 docs |
| **Configure** | Channels（含 routing）/ Models（3 入口）/ Plugins | **Channels / Models / Routing / Plugins** | 一个对象一个入口；路由是全局策略 |
| **Models** | 广场 / 使用 / 详情 | 一个 Models 页：Inventory / Usage / Aliases | 共用一份聚合查询 |
| **System** | System + About + 项目健康 + 队列 | System 一个页：Runtime / DB / Queue / TLS / Tools / About | 运维信息集中；About 不占一级导航 |

**加载策略**：首屏只请求摘要（trace header + conversation + usage）；Timeline/Raw/Audit 懒加载；列表只读 `trace_preview` 的 80 字预览，不读 cassette。这样即使一个请求有 100 步，首屏也不会等 4 秒。

---

## 2. 全量功能"四象限"处置矩阵

### 2.1 读法与汇总

- 覆盖 `02_feature_matrix.md` 的全部功能行（数据面、录制、监控、流量、质量、渠道/路由/模型、系统、认证、插件/导入导出、CLI/MCP）。
- 同一个功能只给一个主处置；"保留但需打磨"统一记为 ✅，具体动作写在"目标动作"。
- 汇总：**功能行 126 行：✅ 70 / 🔄 43 / ✂️ 12 / ❌ 1**；另有 **7 项横切缺陷（❌）** 单列在 §2.12（其中 X-05 与功能行"模型别名"同源，按一个问题理解）。
- 说明：✅ 占多数是事实——这个系统的核心能力大多是成立的；问题集中在"入口/读模型/一致性"，不是"功能不存在"。

### 2.2 数据面（02 §1）

| 功能 | 处置 | 依据（代码事实） | 目标动作 |
|---|---|---|---|
| OpenAI Chat Completions 透传 | ✅ | `handler.go -> ServeHTTP`；03 §6.2 | 保持；补契约快照与回放 golden |
| 流式响应逐次 flush | ✅ | `writeUpstreamResponse()`；04 链路 1 | 保持；补客户端断开/背压测试 |
| Responses 原生直通 | ✅ | `responsesRoutingDecision()`；03 §6.7 | 保持；native 判定加契约测试 |
| Responses 本地 runtime | ✅ | `internal/responses/runtime`；02 §1 | 保留但**冻结新能力**；编排边界收进 `app/responses` |
| Anthropic Messages 透传 | ✅ | `entrypoints.go -> canonicalClientPath()` | 保持；别名表集中 |
| `count_tokens` 合成兜底 | 🔄 | `writeSyntheticAnthropicCountTokens()`；04 链路 1 | 响应标注 `estimated`；或改为 400 让客户端显式选择 |
| Gemini / Vertex 路径协议 | ✅ | `llm.NormalizeEndpoint()` | 保持；路径重写单测 |
| 聚合模型目录 | ✅ | `serveAggregatedModelList()` | 保持；与 `/api/models` 读模型分开（数据面 vs 控制面） |
| 单模型详情 | ✅ | `modelDetailKnown()`；已核实：不可路由即 404 是正确语义 | 保持；把 `upstream_model` 语义写进文档，不改成 200 合成 |
| Ollama `show` 兼容 | ✂️ | `serveOllamaShow()`；02 §1 | 30 天零调用后删；先加使用计数 |
| tokenize / detokenize | ✂️ | `responses_tokenize_counter.go` | 保留 runtime 内部计数函数，删 HTTP 别名；30 天零调用后执行 |
| 协议转换（兜底） | ✅ | `protocol_conversion_xir.go`；03 §6.2 | 保留；只保留 XIR 引擎 |
| 重试与故障转移 | ✅ | `ServeHTTP` 重试循环；03 §6.4 | 保持；预算/退避参数进配置 |
| 上游健康与熔断 | ✅ | `Target.canSelect()`；03 §6.1(5) | 保持；补 `Explain` 契约测试 |
| 请求限流 | ✅ | `internal/limit`；03 §6.5 | 保持；scope 常量集中 |
| Session 亲和 | ✅ | `sticky.go`；03 §6.3 | 保持；100k 上限加指标 |
| 凭据/PII 遮蔽与还原 | ✅ | `gateway/transform.go`；03 §6.6 | 保留引擎；接入点收敛到一个 `MaskingService` |
| 故障注入 | 🔄 | `internal/chaos`；02 §1 | 降级为 dev-only；生产默认关闭，文档化 |
| 健康探针 | ✅ | `writeProxyHealth()` | 保持 |

### 2.3 录制、回放与 cassette 运维（02 §2）

| 功能 | 处置 | 依据（代码事实） | 目标动作 |
|---|---|---|---|
| V3 cassette 落盘 | ✅ | `recorder.go`；AGENTS 不变量 | **冻结格式**；只加回归测试 |
| minimal cassette | ✅ | `minimalCassetteHeader()` | 保持；文档化"详情依赖索引回填" |
| prelude 写入 | ✅ | `recordfile.MarshalPrelude()` | 冻结；任何改动走格式版本 |
| 客户端 harness 识别 | ✅ | `pkg/harness`；`logs` 6 列 | 保留；标签列不再扩展，新增标签进 JSON/卫星表 |
| finalize 后台队列 | ✅ | `finalize_queue.go`；05 R-05 | 保持；补 SIGKILL 恢复/告警 |
| 遮蔽审计异步写 | 🔄 | `audit_queue.go`；05 R-02/R-03 | 失败写 `system_events`；不要静默丢 |
| 测试回放 transport | ✅ | `pkg/replay` | 保持；加 golden replay |
| V2→V3 cassette 改写 | ✅ | `internal/migrate` | 保持只读兼容；不再扩展 |
| 旧部署整体升级 | 🔄 | `cmd/trajecta/run.go` | 合并入口；默认 dry-run；与 `db migrate` 区分命名 |
| cassette 普查/改写/校验 | 🔄 | `cmd/trajecta/cassettes.go` | 合并为一个 `cassettes` 组；统一输出格式与退出码（`census` 已有 `Short`，不列为半成品） |
| 仓库重排 | 🔄 | `internal/legacymigrate` | 保留但标"破坏性运维"；强制备份/停服/干跑；长期冻结 |
| SQLite 归档 | ✂️ | `cmd/trajecta/sqlite.go` | 老部署迁移完成后删；当前只修 bug |
| 目录对账 Sync | 🔄 | `store.Sync()`；05 P-05 | 改为手动/增量；默认关闭全量 walk |

### 2.4 总览、实时与事件（02 §3）

| 功能 | 处置 | 依据（代码事实） | 目标动作 |
|---|---|---|---|
| 总览 | 🔄 | `overviewAPIHandler()`；config 注释实测 14s | 与 Live 合并；补索引/预聚合；目标 <1.5s |
| 实时大盘 | 🔄 | `LivePage.tsx`；02 §11.2-21 | 合并为一个 dashboard 的 live 模式 |
| 实时推送 | ✅ | `realtime.go` | 保持；失效改资源 key，不用根前缀白名单 |
| 事件流（SSE） | ✅ | `systemEventStreamAPIHandler()` | 保留 API；文档化外部集成；不投入 UI |
| 事件收件箱 | ✅ | `EventsPage.tsx` | 保留；补 i18n；与 findings 的严重度词汇统一 |
| 事件读/解决/忽略 | ✅ | `store/overview.go` 常量 | 保持；状态集合抽常量 |
| 关于与版本检查 | 🔄 | `AboutPage`、`/api/version/latest` | 保留但移入 System；去掉独立页面 |
| 匿名装机上报 | ✂️ | `config.Telemetry`；02 §12 | 删除配置与回显；无发送端 |

### 2.5 流量（02 §4）

| 功能 | 处置 | 依据（代码事实） | 目标动作 |
|---|---|---|---|
| 请求列表 | 🔄 | `listAPIHandler()`；05 P-02/P-04 | 预计算 preview；keyset；虚拟滚动 |
| 列表预览 | 🔄 | `attachTracePreviews()`；05 P-02 | 改为读 `trace_preview` 窄表；未命中才回落到现有 2s 预算，禁止列表现场重解析 |
| 请求详情（9 tab） | 🔄 | `TraceDetailPage.tsx` 2,992 行；04 链路 6 | 重塑为 4 主 tab + 懒加载；一个 trace DTO |
| 详情-对话视图 | ✅ | `TraceConversation.tsx` | 保留为主视图；拆子组件 |
| 详情-协议视图 | ✂️ | `TraceDetailPage.tsx` | 合并进 Raw/Conversation 的协议切换 |
| 详情-原始 HTTP | ✅ | `/raw`、`/download` | 保留；流式读 + 大小提示 |
| 详情-统计 | 🔄 | `sessionsteps.Build()`；05 P-06 | 读预计算 timeline；不要现场解析 |
| 详情-工具 | ✂️ | `ToolSchemaForm`/`SessionStepsPanel` | 合并进对话/时间线 |
| 详情-审计投影 | 🔄 | 审计 tab 用 findings + `detail.audit` + `CredentialMasks`；`GET /api/traces/{id}/xir` 是服务端端点、无 UI 调用（05 v2 勘误 #6） | 把审计 tab 明确定义为"findings + 遮蔽事件"；`/xir` 标为 debug/API-only，或删除 |
| 详情-资源 | ✅ | `TraceResources`/`ResourceTree` | 保留；虚拟滚动 |
| 详情-轨迹 | 🔄 | `TrajectoryTimeline`/`sessionsteps` | 与统计共用 timeline 读模型 |
| 详情-重分析/资源解析/修复统计 | ✂️ | `TraceDetailPage.tsx`：头部 repair/reanalyze，资源 tab reparse | 只留"重新分析"；repair/reparse 移 CLI/admin 或资源面板 |
| 单 trace 轨迹 API | ✂️ | 前端 **未定义** `apiPaths.traceTrajectory`（只有 `sessionTrajectory`），端点无 UI 调用；服务端仍注册 | 标记 deprecated；下个版本删 |
| 会话列表 | ✅ | `sessionListAPIHandler()` | 保持；summary 读路径 |
| 会话详情（7 tab） | 🔄 | `SessionDetailPage.tsx` | 3 tab：时间线/用量/请求；审计折叠 |
| 会话轨迹导出（ATIF） | ✅ | `internal/trajectory` | 保留；加 golden 校验 |
| 会话重分析 | ✅ | `POST /api/sessions/{id}/reanalyze` | 保留；放 admin 菜单 |
| 项目归属 | ✅ | `internal/projectid` | 保留；证据上限 |
| 项目识别健康 | 🔄 | `/api/projects/detection` | 移入 System health；不作为独立 tab |
| 项目别名合并 | ✅ | `project_aliases` | 保留 |
| 历史项目回填 | 🔄 | UI 实际调 `POST /api/settings/analysis-queue/reset-backfill`（`ProjectsPanel.tsx:230`）；`POST /api/projects/backfill` 无 UI 调用 | 移入 System/运维；进度可视化；两个端点收敛为一个 |
| 全局资源目录 | ✂️ | `/api/resources` 0 UI | 标记 deprecated；保留表，删 API/backfill |

### 2.6 质量、分析与安全审计（02 §5）

| 功能 | 处置 | 依据（代码事实） | 目标动作 |
|---|---|---|---|
| Findings 列表 | ✅ | `FindingsPanel.tsx` | 保留；严重度/分组统一 |
| Finding 定位 | ✅ | `lib/findingLocate.ts` | 保留 |
| 遮蔽审计表 | ✅ | `CredentialMasks.tsx` | 保留明文；默认列表打码，显式 reveal |
| 遮蔽定位 | ✅ | `lib/maskLocate.ts` | 保留 |
| 遮蔽映射（全局） | 🔄 | bbolt `secret_mask_mappings.db` | 保留；作为 admin 工具；与审计区分 |
| 抑制名单 | ✅ | `/api/secret-suppressions` | 保留 |
| 重分析任务 | 🔄 | `AnalysisPanel.tsx` | 与队列/健康合并为 Analysis 页 |
| 数据健康 | 🔄 | `DataHealthPanel.tsx` | 移入 System health |
| Responses 血缘 | 🔄 | `LineagePanel.tsx` | 并入 trace/session 详情；删独立 tab |
| XIR 结构图 | ✂️ | `XirStructureMap.tsx` 849 行；`/api/xir/structure` | 移到 `docs/`；删 UI/API |
| 审计查询（CLI/MCP） | ✅ | `internal/cli/audit.go` | 保留；契约快照 |

### 2.7 渠道、路由与模型配置（02 §6）

| 功能 | 处置 | 依据（代码事实） | 目标动作 |
|---|---|---|---|
| 渠道列表 + 用量图 | 🔄 | `ChannelsPage.tsx` 2,007 行 | 列表与图表分离；图表进 Overview/详情 |
| 渠道创建 | ✅ | `POST /api/channels` | 保留；测试连接前置 |
| 渠道详情/编辑 | 🔄 | `ChannelDetailPage.tsx` 1,892 行 | 拆成 Overview/Models/Advanced 三块 |
| 渠道删除 | ✅ | `DELETE /api/channels/{id}` | 保留；影响预览 |
| 渠道模型清单/批量 | 🔄 | `server_configuration.go` 循环写 | 一条批量 SQL/事务；分页 |
| 渠道 probe | 🔄 | 2 个核心（`modelprobe`/`providerprobe`）+ 发现（`upstream/checker`）+ 包装（`channel.Service`）；05 D-05 | 收敛到 1 个 probe 核心 + 适配器 |
| 模型连通性测试 | ✅ | `modelprobe.Run()` | 保留；超时配置 |
| 接口自动识别 | ✅ | `provider-model-detect` | 保留；overwrite 语义写清楚 |
| 预设目录 | 🔄 | `/api/provider-presets` | 与 catalog 合并；`?include_hidden` |
| 插件过滤目录 | ✂️ | `/api/catalog/providers` | 合并进预设目录 |
| 路由设置 | 🔄 | 渠道页内嵌 | 移到独立 Routing 页 |
| 路由 Inspector dry-run | ✅ | `router.Explain()` | 保留；与热路径共用 |
| 限流/告警设置 | ✅ | `RatesAlertsPanel` | 保留；并入 Routing |
| 模型别名 | ❌ | `ValidateModelAlias()` 只查一跳；运行期也只一跳（03 §8-4） | 修校验语义（拒绝链或支持链，二选一）；加运行期 guard |
| 上游健康快照 | 🔄 | `/api/upstreams` | 改名 Runtime Channels；与 channels 统一词汇 |
| 上游详情页 | ✂️ | `/upstreams/:id` 仅事件页可达 | 合并进 channel detail/runtime 卡片 |
| 模型广场 | 🔄 | `ModelSquarePanel`；05 P-03 | 与 usage 合并；SQL 聚合 + 分页 + 缓存 |
| 模型使用统计 | 🔄 | `ModelsUsagePanel` | 同上；一个 Models 页的 Tab |
| 模型详情 | ✅ | `ModelDetailPage` | 保留；facts 卡 |

### 2.8 系统（02 §7）

| 功能 | 处置 | 依据（代码事实） | 目标动作 |
|---|---|---|---|
| 主机资源 | ✅ | `HostPanel` | 保留 |
| 服务端进程 | ✅ | `ServerPanel` | 保留 |
| 出站代理设置 | ✅ | `NetworkProxyPanel` | 保留 |
| 数据库统计 | ✅ | `DatabasePanel` | 保留 |
| 慢查询 | ✅ | `SlowQueryPanel` | 保留；默认关 |
| 分析队列 | ✅ | `AnalysisQueuePanel` | 保留 |
| 服务端工具（函数执行器） | 🔄 | `function_executors` 默认关 | 保留；加 allowlist/审计；不进普通用户视野 |
| TLS 证书 | ✅ | `TLSPanel` | 保留 |
| pprof | ✅ | `/debug/pprof/*` | 保留；默认关 |

### 2.9 接入与认证（02 §8）

| 功能 | 处置 | 依据（代码事实） | 目标动作 |
|---|---|---|---|
| 登录/登出 | ✅ | `authLoginAPIHandler()` | 保留 |
| 会话状态 | ✅ | `/api/auth/check`、`/me` | 保留 |
| 修改密码 | ✅ | `authChangePasswordAPIHandler()` | 保留 |
| API 令牌管理 | ✅ | `TokensPanel` | 保留；scope 展示 |
| 客户端接入速查 | ✅ | `ConnectPanel` | 保留；静态内容 |
| 用户/角色管理 | 🔄 | 仅 CLI；2~5 全 admin | 保留 CLI；加 `auth list-users`；不做 RBAC |

### 2.10 插件与导入导出（02 §9）

| 功能 | 处置 | 依据（代码事实） | 目标动作 |
|---|---|---|---|
| 渠道插件 | 🔄 | `plugins.channels` | 保留；与 preset 目录合并概念 |
| 检测插件 | ✅ | `plugins.detectors` | 保留；**冻结新增** |
| 检测规则沙箱 | 🔄 | `secretmask/test` | 移入插件详情；保留 |
| bundle 导出/导入 | 🔄 | `internal/transfer` | **维护模式**；不投入；保持契约；加使用统计 |

### 2.11 CLI 与 MCP（02 §10）

| 功能 | 处置 | 依据（代码事实） | 目标动作 |
|---|---|---|---|
| CLI `analyze` | 🔄 | **9 个子命令** | 合并 reparse/backfill/refresh；保留别名 |
| CLI `audit` | ✅ | `cli/audit.go` | 保留 |
| CLI `auth` | ✅ | `cli/auth.go` | 保留 |
| CLI `config` | ✅ | `cli/config.go` | 保留 |
| CLI `db` | 🔄 | 两个 `newDBCommand`；05 D-06 | 改名；`db app` vs `db legacy` |
| CLI `doctor` | ✅ | `cli/doctor.go` | 保留 |
| CLI `export` / `import` | 🔄 | 同 2.10 | 维护模式 |
| CLI `migrate` | 🔄 | 三入口 | 合并为 `db migrate` / `cassettes migrate`；保留 `migrate` 别名 |
| CLI `models` | ✅ | `cli/models.go` | 保留 |
| CLI `provider` | 🔄 | 3 子命令 | 合并到 `channel probe`；保留别名 |
| CLI `schema` | ✅ | `cli/schema.go` | 保留 |
| CLI `tools` | ✅ | `cli/tools.go` | 保留 |
| CLI 部署（upgrade/layout/version） | 🔄 | `cmd/trajecta/*` | `upgrade` 保留；`layout` 标破坏性；`version` 去重 |
| CLI `serve`/`version`/`completion` | ✅ | `cmd/server/*` | 保留 |
| MCP 22 工具 | ✅ | `internal/mcpserver` | 契约冻结；新增工具需 ADR |

### 2.12 横切缺陷（❌）

| # | 缺陷 | 证据 | 为什么是 ❌ | 修法 |
|---|---|---|---|---|
| X-01 | 解析产物 5 次独立写，`findings` 失败被吞 | `observeworker/worker.go -> processJob()`；05 R-01/R-02 | 崩溃后"observation 已写、resources/project 未写、job 仍 running"；trace 显示已解析但 findings 缺失，无重试/无事件 | 一个事务写完 observation/findings/resources/project/timeline；失败写 `system_events` 并重试 |
| X-02 | 模型探测接口无 body 上限 | `server_model_detect.go:97`；05 R-04 | 鉴权后仍可被超大 body 打爆内存；与 `serveResponses` 的 `MaxBytesReader` 不一致 | 统一 decode 包装 + `MaxBytesReader` |
| X-03 | `execution_events.status` 混用生命周期与动作名 | `runtime.go:1151/1350/1599`；03 §8-1（v2 已改为事件表） | `responses.status` 是干净六态枚举（`queued/in_progress/completed/failed/incomplete/cancelled`，`ent/schema/response.go:27`）；混用发生在 `execution_events.status` | 给事件状态定一套封闭词汇（`started/in_progress/completed/failed/skipped`），动作名只放 `event_type`/`phase`；不改 `responses.status` |
| X-04 | 容量/保留策略未实现 | 05 R-06；`config.Trace` 仅 3 字段 | 文档承诺的三个键代码零命中；cassette 永久增长；磁盘满时没有降级路径 | 增加 `trace.retention_days` / `response_body_limit_bytes` / `min_free_bytes`；写前检查；显式告警 |
| X-05 | 模型别名校验与运行期语义矛盾 | `ensureNoDirectAliasCycle()`；03 §8-4 | 校验声称防环，只查一跳；运行期也只解析一跳，A→B→C 的链不会按用户预期解析 | 明确"只支持一跳"并拒绝任何链；或支持链 + 完整环检测；二选一 |
| X-06 | 详情/审计/轨迹读无大小上限 | `server.go:2298/2408`、`audit/inspect.go:69`、`sessionsteps/extract.go:76`；05 P-01 | 64MiB 请求可产生数十 MB cassette；detail/raw/observation/findings 四个端点各自整文件读入，内存峰值不可控 | 统一 cassette reader；>上限走流式/摘要；缓存按 path+mtime |
| X-07 | 明文真值对无访问审计/保留策略 | `credential_mask_audits`；03 §1.6；05 R-06 | 明文必须保留，但"谁在什么时候看了哪条"没有记录；无 TTL | 列表默认打码；显式 reveal 写 `system_events`；加保留配置与清理命令 |

> 说明：X-05 与功能行"模型别名"是同一问题的两种视角；横切表列 7 条，其中 6 条是独立问题，X-05 不重复计数。

### 2.13 汇总

| 处置 | 数量 | 典型对象 |
|---|---:|---|
| ✅ 设计合理（保留） | 70 | 数据面透传、录制/回放、路由/健康/sticky、遮蔽引擎、Findings、TLS、系统面板、MCP |
| 🔄 设计欠佳（按行业规范重塑） | 43 | 详情 9 tab、统计/轨迹、会话 7 tab、Overview/Live、渠道/模型 IA、列表预览、事件/项目健康 |
| ✂️ 功能冗余（砍掉/合并） | 12 | Ollama show、tokenize、SQLite 归档、telemetry、协议视图、工具 tab、重复修复动作（repair/reparse）、单 trace 轨迹 API、全局资源目录、XIR 结构图、插件目录、上游详情页 |
| ❌ 设计错误（必须修正） | 1（功能行）+ 6 项独立横切 | 模型别名语义；解析事务、body 上限、事件状态词汇、容量保留、详情读上限、明文访问审计（X-05 与功能行同源，不重复计） |

---

## 3. 核心数据模型与分层架构缺陷

### 3.1 DB Schema 硬伤

| 表/字段 | 现状 | 为什么是硬伤 | 目标 |
|---|---|---|---|
| `logs`（57 列：DDL 55 + 运行时 2） | 身份、时间、模型、状态、usage、session、exchange、routing、sticky、harness、分组全在一张表；索引偏多（05 P-09） | 每加一个功能就加列/加索引；写入放大；读模型和索引混在一起；未来迁移风险高 | **冻结**：不再加列；新事实进卫星表（`session_timeline`/`trace_preview` 等）；旧列只读 |
| `logs.path`（主键） | 文件路径即主键；`trajecta layout apply` 必须同步改 `logs.path` 与 `upstream_exchanges.cassette_path`（04 链路 3）；`trace_id` 已有唯一索引 `logs_trace_id_key` | 文件一移动，索引就可能断；跨表事务只保证单文件；外部 mv 直接让详情 404 | 保留物理主键以兼容；**把 layout 重排标为破坏性运维**，强制停服/备份/干跑；trace_id 查询沿用现有唯一索引，不重复加索引 |
| `upstream_targets` / `upstream_models` | 无生产读写的死表（02 §12；03 §8-2），但 `schema_bootstrap.go`/`legacymigrate`/CLI 仍有兼容引用 | 旧部署可能仍有数据；新代码已不读；schema 噪音 | 先清理兼容引用并标记 deprecated；Phase 3 再 rename/drop；不在 Phase 0 直接改名 |
| `channel_configs.allow_unknown_models` | DDL 注释 deprecated；仅 transfer 读写（03 §8-3） | 旧语义残留；用户以为还有开关 | 停止 transfer 传输；一个 release 后 drop |
| `channel_models.supports_*` 三态 + 渠道级回落 | NULL 回落 `api_type`/`capabilities`；`capabilities.responses:true` + chat = 本地 runtime，不是原生（03 §6.7） | 语义对实现者清晰、对操作者不直观；探测写入会改变路由可行性（04 链路 8） | 保留三态；在 `capabilities_json` 增加 `capability_source`（declared/probed/inherited）；Inspector 显示"为什么这么选" |
| `execution_events.status` | 生命周期与动作名混用（`runtime.go:1151/1350/1599`；**03 v2 已改为事件表**，`responses.status` 不再被误指） | 同一列出现 `model_call_started`/`auto_triggered`/`started`；按事件状态过滤会漏/多 | 给事件状态定封闭词汇（`started/in_progress/completed/failed/skipped`）；动作名只放 `event_type`/`phase`；`responses.status` 保持六态枚举不动 |
| `analysis_jobs.status` | 内联字符串，无集中常量（03 §8-5） | 前后端枚举漂移 | 抽常量 + CHECK |
| `trace_projects.reason` | 无 CHECK（03 §8-6） | 历史脏值可写入 | 加 CHECK；迁移已知 6 个值 |
| `credential_mask_audits` | 明文真值 + 假值同表；无 TTL、无访问审计（03 §1.6） | 安全审计表本身是明文库；2~5 人全 admin 时等于全员可见 | 保留明文；列表打码；reveal 写事件；加保留配置；暂不拆表（行宽不是当前瓶颈） |
| `session_summaries` | 派生读模型；`model`/`q` 过滤仍回 logs（config 注释） | 会话列表的常见过滤会退化 | 保留；如实测慢，再加 `session_models(session_id, model, count)`；不提前建 |
| 仅 1 个外键（`api_tokens_users_tokens` → `users`） | 其余关系靠 `cleanup.go` 的显式列表（03 §4） | 孤儿行风险；清理顺序靠人记 | 新表加 FK；旧表保留显式 cleanup + 定期 integrity check |
| 索引偏多（05 P-09：SQLite `logs` 6 条 `CREATE INDEX`；Postgres `logs` 9 条；另有主键/唯一索引） | 05 P-09 | 写放大；部分索引可能从未被用 | 用 `pg_stat_user_indexes` 实测；删零使用；只加查询实证需要的复合索引 |
| 时间列 | SQLite `datetime` / Postgres 历史类型混用 | 跨库迁移与比较易错 | 新表统一 `TIMESTAMPTZ`/UTC；旧表不动 |
| `app_settings` 11 键（10 个功能性配置键 + `responses.function_executors.config_snapshot`） | 无 schema/version，键值语义靠代码 | 热配置漂移；迁移无门 | 每个键加 `version` + 校验函数；写入走 `ConfigurationTransaction` |

**关于"要不要把 `logs` 拆了"的明确判断：不建议。** 180 万行、57 列（DDL 55 + 运行时 2）在 Postgres 里不是主要性能瓶颈；拆表需要双写、回填、改所有读写路径，收益主要是"整洁"，风险却很高。正确做法是**冻结 + 卫星表**，把新增事实引到新表。

### 3.2 派生数据的一致性契约

| 契约 | 现状 | 风险 | 目标 |
|---|---|---|---|
| 解析产物原子性 | `processJob()` 5 次独立写（05 R-01） | 崩溃留下半成品；靠 5 分钟回收与 upsert 补偿 | **两段式（v3 修正）**：observation + 时间线数字一个事务；findings 独立写、失败写事件并标 `degraded`。**不要**把检测器塞进同一事务——一个 detector bug 会回滚已可用的观察结果，并把长事务推过 5 分钟回收线 |
| findings 失败可见 | `scanFindings()` 失败只 warn，job 仍 done（05 R-02） | "已解析"但无 findings；用户无法发现 | 失败写 `system_events`；job 标记 `degraded`；可重试 |
| 会话汇总 | `session_summaries` 异步重建；有 parity 测试 | 过滤路径与汇总路径可能不一致 | 保留 parity 测试；新增过滤走 `session_models` 时同样加 parity |
| 观察幂等 | `SaveObservation()` upsert by `trace_id` | 重复解析覆盖 | 保留；加 `builder_version` |
| 资源去重 | 唯一 `(kind, value_hash)` | 全局表膨胀 | 保留；加 `last_seen_at` 清理策略 |
| 审计唯一 | `(trace_id, event_index)` | 重试/并发可能冲突（05 R-05） | 改为稳定 `event_id`（录制侧生成）；保留兼容列 |
| 列表预览 | 每次随机读盘（05 P-02） | 200 次读、2s 预算、超时无预览 | finalize 后写 preview 到 `trace_preview`（落库前遮蔽）；列表只读 DB |

### 3.3 前端全局状态的硬伤

前端没有 Redux/Zustand 是**正确的**（03 §5）。问题不是"缺状态库"，而是**状态边界没有被遵守**：

| 问题 | 证据 | 后果 | 目标 |
|---|---|---|---|
| URL 状态两套机制 + 一个写辅助 | 裸 `useSearchParams`(20)、nuqs（1 直接 import + 1 adapter）、`setOrDeleteParam`(19，写辅助)（01 §5.2-2） | 同一 filter 可能被两处读写；刷新后筛选丢失 | 一个 `useUrlFilters`（nuqs）；URL 是筛选/分页/tab 的唯一持久状态 |
| 服务端状态无统一 key | `useJSON` 35 文件；WS 按资源根前缀批量失效集合查询，`/{id}` 详情被 `REALTIME_SNAPSHOT_ROOTS` 排除（03 §5、`lib/realtime.ts`） | 集合域会在事件密集时反复重取；新端点不在白名单就永不刷新；详情不会自动刷新 | 一个 query key factory；WS 按资源 key 精确失效，详情单独订阅 |
| 页面兼任五职 | `TraceDetailPage` 2,992 行 / 10 `useState` / 4 `useMemo`（05 D-03） | 任一状态变化重渲染整页与 9 个 tab | 页面壳 + 子面板；每个 tab 自己的 query；路由级 code split |
| 格式化三套 | 37 个唯一 `format*`（01 §5.2-1） | 同一数字在两页显示不同（0 / — / -） | 一个 `lib/format.ts`；逐页迁移空值语义，不全局替换 |
| 样式常量复制 | `PANEL_HEAD` ×22、`PANEL_BODY` ×18（05 D-08） | 改一次视觉规格要改 22 个文件 | `<Panel>`/`<PanelHead>`；tokens 扩展少量语义变量 |
| 弹层九种 | 4 原语 + 5 定制（01 §5.2-4） | 无统一 API；焦点/ESC/滚动行为不一致 | `<Modal>` + `ConfirmDialog`/`Drawer`/`Sheet` 三个变体 |
| 表格三套 | `data-table`、`ui/table`（仅被 data-table 引用）、3 处手写（01 §5.2-5） | 抽象没被采用 | 列表页统一 `DataTable`；小静态表保留 `<table>`；`ui/table` 降为 `DataTable` 内部原语 |
| 状态/空态五层 | `ui/states`、`patterns/*`、2 套 skeleton（01 §5.2-6） | 新代码不知道用哪个 | 一个 `AsyncState` + `EmptyState` + `Skeleton` |
| 零虚拟滚动 | `@tanstack/react-virtual` 0 引用（01 §3.2、05 P-08） | 长列表一次性渲染全部 DOM | 请求列表/会话列表/资源树用虚拟滚动 |
| 401 全局登出 | `requestJSON()` 收到 401 即派发 `trajecta:unauthorized`，但**排除** `login`/`status`/`check` 三条握手路径（`UNAUTHORIZED_SILENT_PATHS`）（04 链路 4） | 登录/状态探测不会误登出；其他路径的 401 仍会踢人，权限不足若误写 401 会误伤 | 后端统一 403；前端只对"会话失效"401 登出 |

### 3.4 目标分层架构（Mermaid）

> 形态：**模块化单体**，一个进程、两个监听（数据面 + 控制面），不引入微服务/消息队列。
> 依赖方向（v3 修正）：`transport → app → domain ← infra`。端口接口定义在 `domain`，由 `infra` 实现、在装配处（`cmd/*`）注入；`domain` 不 import `infra`；`transport` 不直接碰 SQL/文件。

```mermaid
flowchart TB
    subgraph Clients["客户端"]
        SDK["SDK / CLI / Agent"]
        Browser["浏览器 Monitor"]
    end

    subgraph Transport["传输层 transport/"]
        DataHTTP["httpdata<br/>代理入口 / 中间件 / 协议化错误"]
        CtrlHTTP["httpmonitor<br/>REST / DTO / 鉴权 / SSE"]
    end

    subgraph App["应用编排层 app/"]
        GW["gateway<br/>转发 / 重试 / 转换 / 录制编排"]
        QRY["query<br/>列表 / 详情 / 会话 / 统计读模型"]
        CMD["command<br/>渠道 / 模型 / 设置写"]
        ANA["analysis<br/>解析 / 重分析 / 任务"]
    end

    subgraph Domain["领域层 domain/"]
        ROUTE["routing<br/>候选 / 评分 / 健康 / sticky"]
        PROTO["protocol<br/>XIR / 转换 / usage"]
        REC["recording<br/>cassette 读写 / 事件"]
        MASK["masking<br/>检测 / 保形 / 还原"]
        RESP["responses<br/>本地 runtime"]
        TRACE["trace<br/>observation / findings / timeline"]
        SESS["session<br/>会话 / 项目"]
        PORT["ports<br/>仓储 / 文件 / 上游 / 密钥"]
    end

    subgraph Infra["基础设施层 infra/"]
        STORE[("应用库<br/>Postgres / SQLite")]
        CASS[("cassette 文件")]
        BOLT[("bbolt 密钥盒")]
        UP["上游 Provider API"]
    end

    SDK --> DataHTTP --> GW
    Browser --> CtrlHTTP --> QRY
    CtrlHTTP --> CMD
    CtrlHTTP --> ANA

    GW --> ROUTE
    GW --> PROTO
    GW --> MASK
    GW --> REC
    GW --> RESP
    QRY --> TRACE
    QRY --> SESS
    CMD --> ROUTE
    CMD --> RESP
    ANA --> TRACE

    ROUTE --> PORT
    PROTO --> PORT
    REC --> PORT
    MASK --> PORT
    TRACE --> PORT
    SESS --> PORT
    RESP --> PORT

    STORE -.->|实现| PORT
    CASS -.->|实现| PORT
    BOLT -.->|实现| PORT
    UP -.->|实现| PORT
```

### 3.5 层间边界规则

| 层 | 可以依赖 | 禁止 | 典型职责 |
|---|---|---|---|
| `transport` | `app`、`platform` | 直接 `database/sql`、直接 `os.ReadFile`、直接 `router` 内部状态 | 解析 HTTP、鉴权、限流、DTO、错误映射 |
| `app` | `domain`（含其端口接口） | 反向依赖 `transport`、页面 DTO | 用例编排、事务边界、缓存策略、读模型组装 |
| `domain` | `platform`、纯 Go 包 | `infra`（含其类型）、HTTP 类型、SQL | 路由评分、协议模型、遮蔽规则、cassette 语义、**端口接口** |
| `infra` | 驱动/文件系统/网络、`domain` 的端口接口（用于实现它） | 业务规则 | 仓储实现、迁移、cassette 读写、bbolt、上游客户端 |
| `platform` | 标准库/少量基础库 | 任何业务包 | 错误码、校验、ID、时钟、HTTP client、日志 |

> 装配是唯一例外：把 `infra` 的实现注入 `app`/`domain` 只发生在 `cmd/*` 与启动代码，不构成 `domain → infra` 的反向依赖。

**关键边界**：
- 数据面 `httpdata` 只能通过 `app/gateway` 做转发；不能直接 import `monitor`。
- 控制面 `httpmonitor` 只能通过 `app/query` / `app/command`；不能直接读 `logs` 表拼页面 DTO。
- `domain/trace` 是唯一"trace 读模型"的语义来源；`monitor/parser.go` 删除后，不再有独立的第二套视图层，只剩 XIR/observe 语义模型。
- `domain/masking` 是唯一"真值/假值"边界；任何页面不得绕过它直接读 bbolt。
- `infra/cassette` 是唯一文件读取入口；详情、审计、timeline、trajectory 共用它，带大小上限与缓存。

### 3.6 读模型设计原则

1. **一页一 DTO**：`TraceDetailDTO`、`TraceListDTO`、`SessionDetailDTO`、`ModelInventoryDTO`。DTO 在 `transport` 定义，组装在 `app/query`。
2. **禁止在 handler 里写 SQL**：现在 `monitor` 有 79 条路由，`server.go` 混着 handler、中间件、SPA（05 D-01）。目标是把 SQL 全部收进 `infra/store` 的仓储方法。
3. **读模型可缓存**：列表/详情/总览按 `(resource, filter, version)` 缓存；TTL 短（5~30s），失效由写路径/WS 显式触发，不靠"根路径白名单"。
4. **重内容懒加载**：trace 摘要是首屏；timeline/raw/audit 是子资源；不要把 9 个 tab 的数据一次性塞进详情响应。
5. **数字先返回，内容后到**（v3 新增）：凡是 `logs` 索引里已有的数字（时长、ttft、token、状态），一次 SQL 就能给，**不要**为了拼内容把它和 cassette 扫描绑在同一个响应里；内容（turn 分组、预览、工具明细）走第二段，命中缓存则秒回。
6. **预计算优先，但只预计算必要的**：能在解析时算一次的（step、preview、usage、finding 计数），不要在页面打开时算；粒度按**会话**，不按 trace（一个 trace 就是一个 step）。
7. **分页下沉**：列表、会话、模型广场一律 SQL 分页；深翻页用 keyset；不要把全量加载到内存再切。
8. **大小上限**：cassette 读取、raw 下载、审计投影都有 `max_bytes`；超限返回摘要 + 下载链接，不 OOM。

---

## 4. 结论：哪些必须改，哪些不要碰

### 4.1 必须改（按优先级）

| 优先级 | 事项 | 依据 | 预期收益 |
|---|---|---|---|
| P0 | 解析产物**两段式**（observation+派生一个事务；findings 独立、失败可见）+ 统计页**数字先返回** | X-01、05 R-01/R-02、P-06 | 统计页从 4s 级降到亚秒级；一个 detector bug 不再报废整条记录 |
| P0 | cassette 读取统一上限（共享缓存在 Phase 1） | X-06、05 P-01 | 详情/审计不再 OOM；4 tab 逐步只读一次 |
| P0 | 容量/保留配置落地 | X-04、05 R-06 | 磁盘可治理；符合文档承诺 |
| P0 | **全部 14 个裸 JSON 解码点**限长、别名语义、事件状态词汇 | X-02/X-03/X-05 | 修 3 个明确的正确性问题（body 上限按类修，不只修 1 个端点） |
| P1 | trace 详情 IA 重塑（9 tab → 4 主 tab） | §1.3-1、02 §4 | 用户"看得清"；减少无效请求 |
| P1 | 会话详情 7 tab → 3 tab | §1.3、02 §4 | 同上 |
| P1 | 渠道/模型词汇与入口收敛 | §1.3-3/4、05 D-06 | 降低认知负担 |
| P1 | 前端格式/URL/Panel/Modal/状态收敛 | §1.4-7~13 | 一致性；改一处生效 |
| P2 | Overview + Live 合并；模型广场分页/缓存 | §1.3-5、05 P-03/P-04 | 首屏更快、信息不重复 |
| P2 | 全局资源/XIR/上游详情/插件目录等 12 项减法 | §2.11、02 §12 | 减少入口与维护面 |

### 4.2 不要碰（本轮）

- **不要重写代理转发/路由评分/录制/遮蔽引擎/回放**：它们是资产；重写风险远大于收益。
- **不要做 RBAC/多租户/计费**：2~5 人全 admin；做了也没有用户。
- **不要引入微服务/消息队列/事件溯源/CQRS 框架**：模块化单体足够；5,000/天不是分布式问题。
- **不要新增协议族/检测插件/数据集实验平台**：先把现有能力做清楚；新能力会继续制造方言。
- **不要为了"整洁"拆 `logs` 57 列**：冻结 + 卫星表；拆表风险高、收益低。
- **不要把 Monitor 独立部署/拆前端仓库**：单二进制 + embed 不是当前痛点；拆了只会增加部署复杂度。
- **不要删除对外 API/MCP/CLI**：用户明确有外部脚本/agent；只能标记 deprecated + 两版本窗口。

---

## 5. 附：本报告与 01~05 的对应关系

| 本报告结论 | 主要依据 |
|---|---|
| 统计/详情慢 | 05 P-01/P-02/P-06；04 链路 6；02 §4 |
| 前端 IA/一致性 | 01 §5.2/§6；05 D-03/D-08/P-08；02 §11.2 |
| 重复建设 | 01 §5；05 D-05；02 §11 |
| 数据模型硬伤 | 03 §1/§2/§8；05 P-09/R-01/R-02/R-06 |
| 权限/明文 | 03 §6.9/§1.6；02 §5；用户约束 |
| 契约不能破 | 用户约束；02 §10；AGENTS.md |
| 行业对标 | 同类产品公开的通用范式（Langfuse/LangSmith/Helicone/LiteLLM/Portkey/VCR），不引用具体版本号 |
