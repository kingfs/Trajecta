# 07 务实重构蓝图与目标规范

> **输入**：`01_inventory_and_stack.md` ~ `05_debt_and_bottlenecks.md`、`06_product_and_design_critique.md` 的校准结论，以及 `08_ui_ux_and_components_audit.md` 的前端诊断；UI 任务见 §5。
> **业务前提**：个人/小团队工作台；公司内网 2~5 人共用，全部 admin；约 5,000 请求/天、每请求约 100 步 trajectory、已运行近一年；代理转发稳定，痛点是统计页卡、前端布局粗糙/信息冗余；老 V2 cassette 可读、Postgres 原地升级、对外 HTTP API/MCP/CLI 有外部消费者、`credential_mask_audits` 明文必须保留。
> **一句话策略**：**数据面冻结、Monitor 换芯、前端换皮、契约不动、数据库只做加法。**
>
> **反过度设计声明**：本文不引入微服务、消息队列、事件溯源、CQRS 框架、新 ORM、图数据库、Kubernetes、多租户、完整 RBAC。所有方案优先"模块化单体 + 清晰边界 + 行业标准范式"。任何新增抽象必须满足"至少 3 个真实调用方"。

---

## 0. 先看结论：六个决定

1. **不重写数据面。** `internal/proxy`、`pkg/recordfile`、`pkg/replay`、`pkg/secretmask`、`internal/router` 的核心逻辑保留；只做契约测试、错误码、少量配置化。
2. **重写 Monitor 的"读模型"，而不是重写 Monitor 的全部代码。** 新增 `app/query` + `trace_timeline` + 一个 cassette reader；旧 handler 通过 facade 逐步切换，路由/URL/JSON 契约保持不变。
3. **前端按页面"绞杀"，不整体重写。** 保留 React Router / TanStack Query / Radix / Tailwind；新增 `features/*`，一个页面一个页面替换，旧页面在 flag 后保留一个版本。
4. **数据库只做 expand/contract。** 先加表/加列/双写/回填，再切读，最后才删；`logs` 57 列（DDL 55 + 运行时 2）**不拆**，只冻结。
5. **把"性能"变成可验收的预算，不是口号。** 在 180 万 trace / 100 步会话下，列表 P95 <300ms、详情摘要 <500ms、统计 <800ms、总览 <1.5s；达不到就不算完成。
6. **前端先冻结设计底座，再换页面。** tokens/原语未冻结就改页面，只会再造一代方言；UI 任务与验收见 §5。

> 口径：180 万 ≈ 5,000 请求/天 × 365 天；1.8 亿 step ≈ 180 万 trace × 100 step。所有容量估算按这个量级，不用"未来可能 10 倍"做设计依据；真有 10 倍，再按 Phase 3 的 `overview_daily`/分区扩展。

---

## 1. 重构策略矩阵："原地修补" vs "绞杀者重写"

### 1.1 决策原则

| 原则 | 含义 | 反例（不要做） |
|---|---|---|
| **只重写读模型与页面编排** | 慢和乱集中在"同一份数据被多次解析/多次拼装" | 重写转发、录制、遮蔽、路由评分 |
| **契约在后，重写在前** | 新实现必须挂在旧 URL/API/MCP/CLI 后面 | 先改 API 再改页面，外部脚本立刻断 |
| **Expand → Migrate → Contract** | 数据库先加法，再切读，最后删 | 直接 `ALTER TABLE ... DROP COLUMN` |
| **一个模块一个 PR** | 可回滚、可对比、可测试 | 一次性搬 41 个包 |
| **3 次调用才抽象** | KISS/YAGNI | 先建"通用框架"再找场景 |
| **删除优先于兼容** | 死代码/死表/死依赖先清 | 为不存在的用户保留三套入口 |

### 1.2 模块级策略矩阵

> 策略：**修补** = 原包内小步改；**绞杀** = 新建干净包 + facade + 逐路由切换；**删除** = 直接移除；**维护** = 冻结，只修安全/正确性。

| 模块 | 现状 | 策略 | 理由 | 契约/风险 | 阶段 |
|---|---|---|---|---|---|
| 数据面代理 `internal/proxy` | 3,265 行上帝文件；入口/重试/响应/合成混在一起 | **修补 + 拆文件** | 逻辑稳定，重写风险最高；慢不在这 | `/v1/*` 字节/SSE 顺序不能变 | P0/P1 |
| 转发 core `internal/gateway` | `Body`/`Transform`/`Pipeline` 边界清楚 | **修补** | 唯一正确的双视图（record vs wire） | 遮蔽/转换顺序不能变 | P0 |
| 路由 `internal/router` | 3,128 行；评分/健康/sticky/Explain | **修补 + 收敛** | 公式是业务资产；只删外层重复 | `Explain` 与热路径同源 | P1 |
| `internal/routeplan` / `pkg/route` | 三层路由词汇；`pkg/route` 默认不启用 | **删除 `pkg/route`；保留 `DecideResponses`** | 减少一层决策；避免第二套规划器 | `responses_strategy` 行为不变 | P1 |
| 协议转换 `pkg/xir/convert` | 默认引擎，质量高 | **修补** | 已是唯一默认 | 只支持非流式；拒绝语义不变 | P1 |
| `pkg/protocolconvert` | legacy 回退引擎 | **删除（一个 release 后）** | 两套转换同时维护；无长期价值 | 先保留 flag，观察一个版本 | P2 |
| 录制 `internal/recorder` / `pkg/recordfile` | V3 格式、record-first、finalize 队列 | **冻结** | 格式是签名契约；改它波及 replay/import | 只加回归测试，不改字节布局 | P0 |
| 回放 `pkg/replay` | 389 行，稳定 | **冻结** | 核心差异化能力 | 保持 API | P0 |
| 遮蔽 `pkg/secretmask` | Ragel DFA + 保形 Vault | **冻结引擎** | 规则/生成流程复杂；重写必错 | 不改规则语义；只加接入点封装 | P0 |
| 本地 Responses `internal/responses` | 8 子包，功能多 | **修补 + 边界** | 是 must-keep；但不应继续膨胀 | 入口/状态表契约不变 | P1/P2 |
| Monitor API `internal/monitor` | 3,322 行 + 17k 包；79 路由 | **绞杀** | handler 里混 SQL/文件/SPA；读模型现场拼 | `/api/*` JSON 只增不减 | P1/P2 |
| Monitor 视图模型 `monitor/parser.go` | 1,681 行，自建 ChatMessage/AIBlocks（解析复用 `pkg/llm`） | **删除** | 与 `observe`/`xir` 语义模型重叠，且是独立视图层 | 新 DTO 由 `app/query` 产出 | P1 |
| 会话步骤 `internal/sessionsteps` | 4s/4 并发按需解析 | **合并重写** | 与 `trajectory` 重复；是最大性能债 | URL/JSON 兼容；旧实现保留一版 | P1/P2 |
| 轨迹 `internal/trajectory` | ATIF-v1.8，稳定 | **保留 + 共享 timeline** | 导出格式是外部契约 | 不改 ATIF schema | P2 |
| 存储 `internal/store` | 20k 包；store.go 3,976 行 | **原地拆分** | 不搬包，按聚合拆文件；风险低 | 不改表/事务语义 | P1 |
| ent | 140k 生成行；生产引用 13 个实体 | **冻结/收缩** | 新代码 raw SQL；不再新增实体 | 已用实体保持 | P1 |
| 探测 `modelprobe`/`providerprobe`/`upstream/checker`/`channel` | 2 个探测核心 + 发现 + 包装 | **收敛** | 重复逻辑；超时各一份 | 返回结构兼容 | P1 |
| 渠道 UI | `ChannelsPage.tsx` 2,007 + `ChannelDetailPage.tsx` 1,892 行 | **重写** | 入口/词汇/布局都错位 | 路由与 API 不变 | P2 |
| 模型 UI | `ModelsPage.tsx` 46 + `ModelDetailPage.tsx` 868 行 | **重写** | 广场/使用/详情三个入口 | 路由与 API 不变 | P2 |
| Trace/Session UI | `TraceDetailPage.tsx` 2,992 行（9 tab）、`SessionDetailPage.tsx` 765 行（7 tab） | **重写** | 用户最痛；无法小修 | URL/查询参数保持 | P2 |
| 质量 UI | 7 tab 平铺 | **重写/合并** | 抽象层级混乱 | 路由保持 | P2 |
| Overview/Live | 两页指标重合 | **合并** | 一个 dashboard + live 开关 | 两个 URL 都保留（重定向/模式） | P2 |
| 认证 `internal/auth` | 自研 JWT + scope，稳定 | **加固** | 2~5 全 admin；不做 RBAC | token/cookie 不变 | P1 |
| 配置 `internal/config` | 2,093 行；YAML+env+DB 三条路径 | **整理** | 键太多、校验分散 | 键名不变 | P1 |
| CLI `internal/cli` | 55 节点，命名混乱 | **整理** | 外部脚本在用；只改名/分组，不删语义 | 命令/flag 兼容 | P2 |
| MCP `internal/mcpserver` | 22 工具，稳定 | **冻结** | 外部 agent 在用 | 工具名/schema 不变 | P0 |
| 导入导出 `internal/transfer` | 4,258 行 | **维护** | 用户未列 must-keep | 保持 bundle 格式 | 维护 |
| 插件 `internal/detector` / `pkg/upstream` | 编译目录 + 开关 | **冻结新增** | 当前不是痛点 | 已有 ID 不变 | P0 |
| 系统面板 | 8 个 admin tab | **保留** | 运维刚需 | 不动 | — |

### 1.3 三种"重写"方式的具体做法

#### A. 原地修补（数据面 / 录制 / 遮蔽 / 路由）

- 只在原包内拆文件、提常量、加测试；不换包名、不换类型。
- 每个改动必须有 golden 测试：cassette 字节、SSE 顺序、replay 输出、错误码。
- 典型任务：把 `proxy/handler.go` 的 30+ 事件构造函数移到 `handler_events.go`；把 `router` 权重提为 `router.costs` 配置；把 5 处 `10s` 字面量 + 2 处 `timeout` 变量收进 `platform/httpx`。

#### B. 绞杀者（Monitor API / 页面 / 读模型）

以 trace 详情为例：

1. **新建** `internal/app/query/trace_detail.go`，产出 `TraceDetailDTO`；数据来自 `logs` + `trace_timeline` + 一个 `infra/cassette` reader。
2. **新建** `internal/transport/httpmonitor/trace_detail.go`，注册到同一个 `/api/traces/{id}`；旧 handler 保留在 `?legacy=1` 或 feature flag 后。
3. **对比**：同一批 100 个 trace，新旧 JSON 字段逐一比对；前端先切一个页面。
4. **切换**：默认走新实现；旧实现保留一个 release。
5. **删除**：旧 handler、`monitor/parser.go`、旧 tab 组件。

关键：**URL 不变、JSON 字段只增不减、前端可回滚**。这样外部脚本和 agent 不会断。

#### C. 删除（死代码 / 重复入口）

- 先加使用计数（HTTP middleware / CLI 入口 / 前端调用），30 天零调用再删。
- 对"外部可能有脚本"的 API（`/api/resources`、`/api/traces/{id}/trajectory`、Ollama `show`、tokenize），只标记 `Deprecated` + `Sunset`，不直接 404。
- 对纯前端死组件/死依赖，直接删；`ui/avatar`、`ui/form`、`ui/scroll-area`、`patterns/copy-button`、`useDebouncedValue`、`react-hook-form`。`@tanstack/react-virtual` 目前 0 引用但 Phase 3 要用，**保留**。

### 1.4 明确不做（反过度设计清单）

| 不做 | 原因 |
|---|---|
| 微服务 / 服务网格 | 单进程 5,000/天；拆分只增加运维成本 |
| 消息队列 / Kafka / NATS | 现有 channel 队列 + 数据库 job 足够；引入后要保证投递/重放 |
| 事件溯源 / CQRS 框架 | 读模型用"派生表 + 查询服务"即可；不需要框架 |
| 新 ORM / 换 ent | ent 已冻结；新代码 raw SQL；换 ORM 是纯迁移成本 |
| 图数据库 / 向量库 | 当前没有图查询/语义检索需求 |
| Kubernetes / Service Mesh | 单机/Compose 足够；2~5 人团队不运维 K8s |
| 多租户 / 计费 / 完整 RBAC | 全 admin；做了没有用户；只留 `Principal/Scope/Project` 缝 |
| 数据集/实验平台（evals） | 已退役；不要复活 |
| 新协议族 / 新检测插件 | 先把现有 4 协议 + 5 检测做清楚 |
| 重写代理为 Rust/其他语言 | 违反"保留主语言栈"；风险极高 |
| 为 `logs` 57 列做"完美范式化" | 高风险、低收益；冻结 + 卫星表 |
| 自研前端组件库 | 已有 Radix + Tailwind + `ui/`；只收敛，不新建体系 |

---

## 2. 目标技术规范（终结"多 AI 方言"）

### 2.1 标准目录结构树

> 这是**目标形态**，不是要求一次搬完。新代码进新目录；旧包通过 facade 兼容；最后一轮删除旧包。

```text
cmd/
  server/                      # 运行时二进制；只做装配
    main.go
    serve.go
    management.go
  trajecta/                    # 运维 CLI；本地迁移/仓库重排
    root.go

internal/
  transport/                   # 只做 HTTP/协议适配，不写业务 SQL
    httpdata/                  # 数据面：/v1/*、鉴权、限流、错误映射
      entrypoints.go
      middleware.go
      errors.go
    httpmonitor/               # 控制面：/api/*、DTO、SSE、SPA
      router.go
      traces.go
      sessions.go
      quality.go
      channels.go
      models.go
      system.go
      dto/

  app/                         # 用例编排；事务边界；读模型组装
    gateway/                   # 转发/重试/转换/录制编排
    query/                     # 列表/详情/会话/统计读模型
      trace_detail.go
      trace_list.go
      session_detail.go
      model_inventory.go
      overview.go
    command/                   # 渠道/模型/设置写
      channel.go
      model.go
      settings.go
    analysis/                  # 解析/重分析/任务
      parse.go
      reanalyze.go
      timeline.go

  domain/                      # 纯业务；不依赖 infra/HTTP/SQL
    routing/                   # 候选/评分/健康/sticky
    protocol/                  # XIR 适配/转换/usage
    recording/                 # cassette 语义/事件
    masking/                   # 检测/保形/还原
    responses/                 # 本地 runtime 语义
    trace/                     # observation/findings/timeline
    session/                   # 会话/项目
    channel/                   # 渠道/模型能力

  infra/                       # 实现细节；可替换
    store/                     # Postgres/SQLite 仓储 + 迁移
      trace_repo.go
      session_repo.go
      channel_repo.go
      analysis_repo.go
      migrate/
    cassette/                  # 唯一 cassette 读写入口；大小上限 + LRU
    keyring/                   # bbolt 密钥盒
    upstream/                  # 上游客户端/解析
    probe/                     # 统一探测核心
    netproxy/                  # 出站代理策略

  platform/                    # 横切基础；无业务
    apierr/                    # 唯一错误码注册表 + 信封
    httpx/                     # 唯一 HTTP client + JSON decode
    validate/                  # 通用校验
    ids/                       # UUID/短 ID
    clock/                     # 可测试时钟
    obs/                       # 结构化日志/事件/指标

pkg/                           # 对外可复用；保持稳定 API
  replay/
  recordfile/
  xir/
  secretmask/
  observe/
  upstream/
  harness/
  usage/

web/monitor-ui/src/
  app/                         # 路由/Shell/Provider
    router.tsx
    shell.tsx
    queryClient.ts
  features/                    # 按页面/领域切；禁止跨 feature 深引用
    overview/
    traces/
    sessions/
    quality/
    channels/
    models/
    routing/
    system/
  entities/                    # trace/session/channel/model 的 DTO 适配
  shared/
    api/                       # 唯一 fetch 封装 + ApiError
    ui/                        # Panel/Modal/DataTable/AsyncState
    format/                    # 唯一格式化
    url/                       # 唯一 URL 状态
    i18n/
```

**迁移规则**：`internal/proxy` 不立即搬；先在 `transport/httpdata` + `app/gateway` 建薄 facade，旧 `proxy` 作为实现，逐步把入口/中间件搬出来。`internal/monitor` 同理，先让新 `transport/httpmonitor` 接管 2~3 条路由，再扩面。

### 2.2 唯一基础设施标准

| 能力 | 唯一标准 | 禁止 | 落地方式 |
|---|---|---|---|
| **网络请求（Go）** | `platform/httpx.Client`：统一 timeout、代理、重试、UA、`DoJSON` | 各处 `&http.Client{Timeout:10*time.Second}`（现在 6 份，05 D-04） | 所有 probe/upstream/tlscert 改用；timeout 从配置注入 |
| **网络请求（Web）** | `shared/api/client.ts`：唯一 `fetch`，统一 base URL、credentials、错误解析 | 页面直接 `fetch`/axios | `useJSON`/`useMutation` 只依赖它 |
| **错误码与异常** | `platform/apierr`：`Code` 常量 + `HTTPStatus` + `Message` + `Write()`；同一注册表，协议 renderer 分开（OpenAI/Anthropic/Gemini/Monitor JSON） | 各处 `http.Error`/裸字符串；Monitor 错误格式与 Proxy 不一致 | 所有 handler 返回 `*apierr.Error`；前端 `ApiError` 映射 |
| **校验** | `platform/httpx.DecodeJSON`（含 `MaxBytesReader`）+ `platform/validate` 领域校验；前端 zod 只在 API 边界 | 每个 handler 自己 `json.Decoder`；zod 重复业务规则 | 统一 decode；`server_model_detect.go` 等补上限 |
| **状态管理（Web）** | 服务端状态：TanStack Query；URL：nuqs；本地：`useState`；认证：Context | 新增 Redux/Zustand/Jotai；页面自己拼缓存 | 一个 `queryKeys` 工厂；WS 按 key 失效 |
| **鉴权** | `transport` 中间件链：`RequireSession` → `RequireAdmin`/`RequireScope` → `Principal` 入 context | handler 内手写 `role == admin` | 一个 `authz` 包；`/mcp`/proxy 复用 `ScopedVerifier` |
| **配置** | YAML/env 管进程配置；`app_settings` 管运行时；`config.Service` 提供 typed getter | 第三套配置；`os.Getenv` 散落 | 新键必须登记 + 校验 + 文档 |
| **数据库访问** | `infra/store` 的仓储方法；raw SQL；`store.Tx` 统一事务 | 新代码用 ent；handler 里写 SQL | 按聚合拆文件；ent 冻结在 13 实体 |
| **协议模型** | `pkg/xir` 是唯一 Exchange IR；`pkg/observe` 是投影；`pkg/llm` 只留 usage/适配 | 第四套 parser/视图模型 | 删除 `monitor/parser.go` |
| **cassette 读取** | `infra/cassette.Reader`：`ReadMeta`/`ReadBounded`/`Stream`；LRU 按 `(path,mtime,size)` | 各处 `os.ReadFile` | 详情/timeline/audit/trajectory 全走它 |
| **读模型** | `app/query` 每个页面一个 DTO；SQL 在 `infra/store` | handler 里拼页面对象 | 先 trace 详情/列表，再会话/模型 |
| **日志/事件** | `platform/obs` 结构化日志；`system_events` 统一事件词汇 | 各处 `slog` 字段不一致；静默 warn | 统一 `source/category/severity` 常量 |

### 2.3 API / CLI / MCP 契约

| 契约 | 规则 | 违约后果 | 保障 |
|---|---|---|---|
| `/v1/*` 数据面 | 请求/响应字节、SSE 顺序、cassette 内容不变 | replay 失败、客户端解析失败 | golden cassette + replay 测试 |
| `/api/*` 控制面 | **只增不减**；字段删除需两个 release；错误信封稳定 | 外部脚本/agent 断 | OpenAPI/JSON golden + 契约测试 |
| `/mcp` | 工具名、参数 schema、返回结构不变 | agent 工具调用失败 | MCP schema 快照 |
| CLI | 命令/flag/退出码/JSON envelope 不变；新增命令可加 | 运维脚本断 | `--help` 快照 + 退出码测试 |
| 弃用 | `Deprecation: true` + `Sunset: <date>` + 文档 + 30 天使用计数 | 静默删除导致事故 | 统一 deprecation 中间件 |

**契约测试清单（P0 就要建）**：
1. 10 条高频 API 的 JSON golden（`/api/traces`、`/api/traces/{id}`、`/api/sessions`、`/api/models`、`/api/model-square`、`/api/channels`、`/api/findings`、`/api/overview`、`/api/settings/routing`、`/api/events`）。
2. MCP 22 工具的 schema 快照。
3. 5 条 CLI 的 `--help` 与 `--format json` 输出快照。
4. `pkg/replay` 的 golden：V3/V2 cassette 各 5 条。
5. 错误码表：每个 code 的 HTTP status/message 快照。

### 2.4 数据库改造与历史数据平滑迁移

#### 2.4.1 总原则

- **只做加法**：新表/新列/新索引先上；旧列保留。
- **双写 + 回填 + 切读 + 停写 + 删除**，五步分离。
- 所有迁移必须能在**现有 180 万行**上执行，不锁表长时间；大表索引用 `CREATE INDEX CONCURRENTLY`（Postgres）。
- SQLite 只保证开发/测试；生产以 Postgres 为准。
- 任何 destructive 操作先 `pg_dump` 或至少 rename 为 `_deprecated_*`，一个 release 后再 drop。

#### 2.4.2 新增：`trace_timeline`（核心性能表）

**为什么是一行一 trace，而不是一行一 step**：180 万 trace × 100 step = 1.8 亿行；对小团队是运维负担。把 step 元数据压进一行 JSONB，平均 <20KB（全量约 20~40GB，随 retention 清理）；内容预览只留首尾，详情仍从 cassette 取。

```sql
-- Postgres（SQLite 用 TEXT/INTEGER 等价类型；启动 schema 同步建表）
CREATE TABLE IF NOT EXISTS trace_timeline (
    trace_id              TEXT PRIMARY KEY,
    session_id            TEXT NOT NULL DEFAULT '',
    recorded_at           TIMESTAMPTZ NOT NULL,
    builder_version       INTEGER NOT NULL,
    step_count            INTEGER NOT NULL DEFAULT 0,
    turn_count            INTEGER NOT NULL DEFAULT 0,
    total_duration_ms     BIGINT NOT NULL DEFAULT 0,
    ttft_ms               BIGINT NOT NULL DEFAULT 0,
    prompt_tokens         BIGINT NOT NULL DEFAULT 0,
    completion_tokens     BIGINT NOT NULL DEFAULT 0,
    cached_tokens         BIGINT NOT NULL DEFAULT 0,
    first_user_preview    TEXT NOT NULL DEFAULT '',
    last_assistant_preview TEXT NOT NULL DEFAULT '',
    steps_json            JSONB NOT NULL DEFAULT '[]'::jsonb,
    truncated             BOOLEAN NOT NULL DEFAULT false,
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS trace_timeline_session_recorded
    ON trace_timeline (session_id, recorded_at DESC)
    WHERE session_id <> '';
CREATE INDEX IF NOT EXISTS trace_timeline_builder
    ON trace_timeline (builder_version);
```

**`steps_json` 形状**（只存元数据，不存正文）：

```json
{
  "v": 1,
  "steps": [
    {"i":0,"k":"user","t":"2026-12-12T10:00:00Z","d":0,"p":"首条用户消息预览…"},
    {"i":1,"k":"llm","t":"2026-12-12T10:00:01Z","d":842,"m":"gpt-4o","it":120,"ot":45,"s":"ok"},
    {"i":2,"k":"tool","t":"2026-12-12T10:00:02Z","d":120,"tool":"read_file","s":"ok"}
  ],
  "truncated": false
}
```

- 上限：`steps_json` 超过 **128 KiB** 时，丢弃 `p` 预览、保留计数/时长/工具名，置 `truncated=true`；该 trace 的时间线详情改为按需从 cassette 构建。
- 写入时机：解析 worker 成功解析后，与 observation/findings/resources/project **同一事务**写入。
- `BuilderVersion`：任何派生字段变化必须 bump；缓存/回填/比对都靠它。
- 读取：列表用 `first_user_preview`/`last_assistant_preview`；统计用聚合列；时间线用 `steps_json`。
- 隐私：**提案**用 `trace.preview_bytes`（默认 200 字符）限制 preview，可关闭为只存角色/长度；该键当前代码/配置零命中，属 `[目标态提案]`，不改变 cassette 证据。

#### 2.4.3 表级对比与迁移

| 表 | 现状 | 目标 | 迁移方式 | 回滚 |
|---|---|---|---|---|
| `logs` | 57 列（DDL 55 + 运行时 2）；索引偏多；身份/路由/分组/派生存一起 | **冻结**：不再加列；保留现有列 | 不改结构；新增查询走 `trace_timeline`/卫星表 | 无需 |
| `trace_timeline` | 不存在 | 一行一 trace 的 step/preview 聚合 | 新建表；解析 worker 双写；历史回填 | `DROP TABLE` 可逆（派生数据） |
| `execution_events.status` | 混用 `model_call_started`/`auto_triggered`/`started` | 封闭词汇 `started/in_progress/completed/failed/skipped`；动作名放 `event_type`/`phase` | 代码先双写新词汇；旧行保留；不需要改 `responses.status` | 旧值仍可读 |
| `analysis_jobs.status` | 内联字符串 | 常量 + CHECK | 先确认/清洗现有值，再加 CHECK；不清洗历史值就不加约束 | 可删 CHECK |
| `trace_projects.reason` | 无 CHECK | 6 值封闭枚举 | 加 CHECK；先清洗非法值 | 可删 CHECK |
| `upstream_targets` / `upstream_models` | 死表，但 `schema_bootstrap.go`/`legacymigrate`/CLI 仍有兼容引用 | 删除 | 先清理兼容引用；Phase 3 再 rename `_deprecated_*`，一个 release 后 drop | rename 可回滚 |
| `channel_configs.allow_unknown_models` | deprecated；仅 transfer 读写 | 删除 | 先停止 transfer 传输；一个 release 后 drop | 列可加回（默认 false） |
| `credential_mask_audits` | 明文；无 TTL/访问审计 | 保留明文；列表打码；reveal 事件；保留策略 | 加 `reveal` 事件（写 `system_events`）；加清理命令；不加密/不拆表 | 无 |
| `session_summaries` | 派生；model/q 过滤回 logs | 保留；如实测慢再加 `session_models` | 先不改；Phase 3 用 `EXPLAIN` 决定 | 无需 |
| `logs` 索引 | 全库索引偏多（05 P-09 口径：`logs` 6 条 `CREATE INDEX`，其中 5 条普通 + 1 条 `trace_id` unique；另有主键） | 只留实证需要的 | `pg_stat_user_indexes` 找零使用；`CONCURRENTLY` 删/加 | 可重建 |
| `app_settings` | 11 键（10 功能性 + 1 快照），无版本 | 每键 `version` + 校验 | 读时兼容无版本；写时补 version | 兼容 |

**明确不改**：`responses.status` 的六态枚举、`logs` 的 57 列结构、`recordfile` V3 字节布局、bbolt 映射文件格式。这些不是当前问题，改动风险高。

#### 2.4.4 历史回填策略

- 新增命令：`trajecta analyze backfill-timeline --since --until --batch --rate`（**并入 P2-S2 排期**，不单独列 ID）。
- 复用 `parse_jobs` 的 `backfill` 车道；与 fresh 车道隔离，避免拖慢新 trace。
- 可恢复：游标存 `app_settings`（如 `analysis.timeline_backfill`），进程重启继续。
- 进度：写 `system_events`/`analysis_jobs`，Monitor 的 System → Analysis 可见。
- 限速：默认 5~10 trace/s；1.8M 约 2~4 天。不要阻塞代理。
- 回填期间 UI 行为：列表缺 timeline 时显示"解析中"占位，不现场解析；详情统计走旧 `sessionsteps` 兜底并标 `legacy`。
- 完成标准：`fresh` 100% 有 timeline；`backfill` ≥95%；剩余长尾可手动重试。

#### 2.4.5 删除顺序（Contract 阶段）

1. 确认 30 天无读取（代码 grep + 运行指标 + 外部使用计数）；先清理 `schema_bootstrap.go`/`legacymigrate`/CLI 里的兼容引用。
2. rename 为 `_deprecated_<name>`；观察一个 release。
3. `pg_dump` 备份（或确认可重建）。
4. `DROP TABLE`/`DROP COLUMN`；down migration 只重建空结构，不恢复数据（与现有 `semantic_nodes` 的做法一致）。
5. 更新 `manifest.go`/transfer 白名单，避免老 bundle 导入报错。

### 2.5 慢功能根治方案

| 功能 | 现状 | 根因 | 方案 | 目标（P95） |
|---|---|---|---|---|
| 统计/轨迹页 | 4s/4 并发，按需解析 100 步 | 每次打开都重读 cassette、重解析（05 P-06） | 解析时写 `trace_timeline`；页面读聚合；内容按需 | <800ms |
| Trace 详情 | 4 个端点（detail/raw/observation/findings）各自 `os.ReadFile` | 无共享缓存、无大小上限（05 P-01） | 一个 `TraceDetailDTO` + `cassette.Reader` LRU + 流式 raw | 摘要 <500ms |
| 请求列表 | 200 次随机读盘预览（05 P-02） | 列表没有 preview 字段 | 读 `trace_timeline` 的 preview；禁止列表读盘 | <300ms |
| 总览 | 冷 30 天 14s（config 注释） | 宽表聚合 + 会话去重 | 先用 `session_summaries`；仍慢则加 `overview_daily` 日粒度 rollup | <1.5s |
| 模型广场 | 全库模型加载到内存聚合（05 P-03） | 无分页/缓存 | SQL `GROUP BY` + 分页 + 30s 缓存 | <500ms |
| 会话列表 | `session_summaries` 与 logs 双路径 | model/q 过滤回 logs | 保留 summary；实测慢再加 `session_models` | <500ms |
| 目录对账 | 30m 全目录 walk（05 P-05） | 每次读所有 prelude | 默认关闭全量；改手动/增量 `cassettes reconcile` | 不阻塞 |
| 路由锁 | `expectedCost()` 每候选写锁（05 P-07） | 写锁竞争 | 改成 `RLock` + 快照副本；5,000/天优先级低 | 不退化 |
| 前端长列表 | 无虚拟滚动（05 P-08） | 全量 DOM | 请求/会话/资源树用 `@tanstack/react-virtual` | 1,000 行不卡 |
| 前端详情 | 2,992 行、9 tab 全渲染 | 页面级状态导致整页重渲染 | 路由级 code split；每 tab 独立 query；`memo` | INP <200ms |

**总览的"先修查询，再加表"原则**：不要一上来恢复 `overview_metric_buckets`（已删）。先用 `EXPLAIN (ANALYZE, BUFFERS)` 看 30 天查询；如果是 `logs` 宽表扫描，加复合索引/改 `session_summaries`；只有当查询已经合理但仍 >2s，才加 `overview_daily`。这是反过度设计。

### 2.6 性能预算（验收线，不是营销承诺）

| 场景 | 数据量假设 | P95 目标 | 失败判定 |
|---|---|---:|---|
| `GET /api/traces?window=7d` | 180 万 trace，50 渠道，500 模型 | <300ms | 连续 3 次 >600ms |
| `GET /api/traces/{id}`（摘要） | 100 步 trace，cassette <2MiB | <500ms | >1s |
| `GET /api/traces/{id}/timeline` | 100 步，timeline 命中 | <800ms | >1.5s |
| `GET /api/sessions` | 10 万会话 | <500ms | >1s |
| `GET /api/overview?window=30d` | 180 万 trace | <1.5s | >3s |
| `GET /api/model-square` | 500 模型 | <500ms | >1s |
| 进程内存 | 20 并发 + 后台解析 | <512MB RSS | >1GB |
| 前端首屏 JS | gzip | <300KB | >400KB |
| 前端 LCP | 内网 | <2.5s | >4s |

**门禁**：新增 `task bench:monitor`（Go HTTP 基准 + 种子数据）与 Playwright smoke；每次 PR 对比基线，退化 >20% 阻止合并。5,000/天不需要压测到 10 万 QPS，但需要保证"打开统计页不卡"。

### 2.7 测试与质量门禁

| 层 | 必须有的测试 | 工具 |
|---|---|---|
| 数据面 | cassette golden、SSE 顺序、replay、错误码 | `go test`、`pkg/replay` |
| 路由 | 候选/评分/sticky/Explain 一致性 | 表驱动 + 属性测试 |
| 存储 | Postgres 集成（`TRAJECTA_TEST_POSTGRES_DSN`）、迁移 parity | `go test` + 专用测试库 |
| 契约 | API JSON golden、MCP schema、CLI help | `go test` + `golden` 文件 |
| 前端 | 路由 smoke、关键交互、a11y | Playwright + Vitest |
| 性能 | bench:core / bench:xir / bench:monitor | Taskfile |
| 迁移 | 旧 schema → 新 schema → 数据 parity | 迁移测试脚本 |

---

## 3. 分阶段演进路线图（Phase 0 ~ Phase 3）

> 周期按"1 名主要维护者 + AI 辅助"估算；2~5 人团队可按并行模块压缩日历时间，但**串行底座不能省**。
> 每个 Phase 结束都有"退出标准"；不达标不进入下一阶段。

### 3.0 总览

| Phase | 主题 | 周期 | 串行底座（必须先行） | 正交并行模块 | 退出标准 |
|---|---|---|---:|---|---|
| **0** | 减法止血 | 2~2.5 人周 | 契约基线、DB 迁移骨架、`trace_timeline` 建表 + fresh 双写、错误码清单 | 死代码/死依赖、仓库卫生、i18n、XIR 页下线、使用计数 | X-01~X-06 修完；fresh timeline 100%；死代码清零；契约测试绿 |
| **1** | 统一底座与契约 | 4~5 人周 | `platform/*`、`app/query` trace DTO、`cassette.Reader`、`trace_timeline` 读模型 + 回填、**设计 tokens/原语冻结**、索引审计 | 前端 `Panel/format/URL/Modal/AsyncState` 落地、渠道/模型 IA、质量合并、系统 IA | 一个 API client/错误信封/trace DTO；统计读 timeline <1s；backfill ≥95%；tokens/原语冻结 |
| **2** | 逐模块替换 | 6~8 人周 | 导航壳 + queryKeys、trace/session 读模型、页面路由切换 | Trace 详情、Session 详情、Quality、Channels/Models/Routing、Overview+Live、System | 前 5 条路由新实现上线；旧组件删除；bundle -20% |
| **3** | 性能与细节 | 持续 | 性能基准/加载测试 | keyset、overview_daily、session_models、虚拟滚动、缓存、i18n、a11y、视觉打磨 | 2.6 预算达标；retention 运行；无 P1 性能回退 |

### 3.1 Phase 0：减法止血（2~2.5 人周）

**目标**：先让系统"不再流血"，不引入新架构。

| ID | 事项 | 类型 | 依据 | 量级 | 串/并 |
|---|---|---|---|---|---|
| P0-1 | 仓库卫生：`.worktrees/` **已进 `.gitignore`**（`77234253`），本轮只清目录；`internal/monitor/ui/dist` 移出版本库，CI 构建 | 并行 | 01 §1、05 M | 0.5d | 并行 |
| P0-2 | 删死组件/死 Hook/死依赖：`ui/avatar`、`ui/form`、`ui/scroll-area`、`patterns/copy-button`、`useDebouncedValue`、`react-hook-form` | 并行 | 01 §6.2、05 D-07 | 0.5d | 并行 |
| P0-3 | 删死配置：`telemetry.*`；清理 `upstream_targets`/`upstream_models` 的兼容引用（`schema_bootstrap.go`/`legacymigrate`），**不直接 rename** | 串行（DB） | 02 §12、05 D-07 | 1d | 串行 |
| P0-4 | 下线 XIR 结构页；内容移到 `docs/`；`/api/xir/structure` 标 deprecated | 并行 | 02 §5、05 D-03 | 0.5d | 并行 |
| P0-5 | 修 X-01：`processJob` 一个事务写 observation/findings/resources/project；findings 失败写事件（`trace_timeline` 由 P0-14 加入同一事务） | 串行（存储） | 05 R-01/R-02 | 2d | 串行 |
| P0-6 | 修 X-02：`server_model_detect` 加 `MaxBytesReader`；统一 decode | 并行 | 05 R-04 | 0.5d | 并行 |
| P0-7 | 修 X-05：模型别名语义二选一（只支持一跳并拒绝链，或支持链 + 全环检测） | 并行 | 03 §8-4 | 0.5d | 并行 |
| P0-8 | 修 X-06：`cassette.Reader` 雏形 + 详情/审计/轨迹读上限（先不缓存） | 串行（基础） | 05 P-01 | 1.5d | 串行 |
| P0-9 | 补 X-04：`trace.retention_days` / `response_body_limit_bytes` / `min_free_bytes` 配置 + 写前检查 + 告警 | 串行（配置） | 05 R-06 | 1d | 串行 |
| P0-10 | 建契约基线：10 API golden、MCP schema 快照、CLI help 快照、replay golden | 串行（门禁） | 07 §2.3 | 2d | 串行 |
| P0-11 | 加使用计数：Ollama `show`、tokenize、`/api/resources`、trace trajectory、export/import | 并行 | 06 §2.2/§2.5、07 §2.10 | 0.5d | 并行 |
| P0-12 | EventsPage 6 条硬编码中文补 i18n | 并行 | 05 D-08 | 0.2d | 并行 |
| P0-13 | 修 X-03：`execution_events.status` 统一为封闭词汇（`started/in_progress/completed/failed/skipped`），动作名进 `event_type`/`phase` | 并行 | 03 §8-1 | 1d | 并行 |
| P0-14 | `trace_timeline` 建表 + 解析 worker fresh 双写（只写不读，先不改页面） | 串行（存储） | 07 §2.4.2 | 2d | 串行 |

**Phase 0 串行链**：P0-3 → P0-5 → P0-14 → P0-8 → P0-9 → P0-10。其余可并行。
**退出标准**：
- X-01~X-06 全部修复；X-07 在 Phase 1 完成；
- fresh trace 100% 有 `trace_timeline`（只写不读，页面仍走旧路径）；
- 死代码/死依赖清零；
- 契约测试在 CI 中运行；
- 代理转发/cassette 字节/replay 无回归。

### 3.2 Phase 1：统一底座与契约（4~5 人周）

**目标**：让新代码只有一个底座，老代码可以不动但不再扩散。

#### 串行底座（必须按顺序）

| ID | 事项 | 依据 | 产出 |
|---|---|---|---|
| P1-S1 | `platform/apierr` + 统一 decode/validate | 06 §3.5 | 错误码注册表；Proxy/Monitor 共用；前端 `ApiError` |
| P1-S2 | `platform/httpx` 唯一 HTTP client | 05 D-04 | 6 处 `10s` 收敛；probe/upstream/tlscert 改用 |
| P1-S3 | `infra/cassette.Reader`（大小上限 + LRU + `ReadBounded`/`Stream`） | 05 P-01 | 详情/审计/轨迹/ATIF 共用 |
| P1-S4 | `app/query` trace DTO + `transport/httpmonitor/traces.go` | 06 §3.6 | 一个 `/api/traces/{id}` 新实现，旧 handler 可回退 |
| P1-S5 | `trace_timeline` 读模型 + 统计页切换 + 历史回填 | 07 §2.4.2/§2.4.4 | 统计读 timeline；backfill ≥95%；`BuilderVersion=1` |
| P1-S6 | 索引审计 + 慢查询清单（`pg_stat_user_indexes`/`EXPLAIN`） | 05 P-04/P-09 | 只留实证索引；总览/列表查询基线 |
| P1-S7 | 契约测试接 CI；迁移 parity 测试 | 07 §2.3/§2.7 | 破坏即失败 |
| P1-S8 | 设计 tokens + 唯一原语冻结（08 §3/§4） | 08 UI-S1/S2 | tokens 表、组件矩阵、CI regex；页面不得再写任意 z/圆角/字号 |

#### 正交并行模块（底座冻结后）

| ID | 事项 | 依据 | 产出 |
|---|---|---|---|
| P1-P1 | 前端 `Panel`/`PanelHead` 组件，替换 22 份 `PANEL_HEAD`（依赖 S8） | 05 D-08 | 改一处生效 |
| P1-P2 | `lib/format.ts` 收敛 37 个唯一 `format*`，逐页迁移空值语义（依赖 S8） | 01 §5.2-1、03 §6.15 | 一个格式化入口 |
| P1-P3 | URL 状态统一 nuqs + `useUrlFilters`（依赖 S8） | 01 §5.2-2 | 刷新不丢筛选 |
| P1-P4 | `<Modal>` + `ConfirmDialog`/`Drawer`/`Sheet`（依赖 S8） | 01 §5.2-4 | 9 种弹层收敛 |
| P1-P5 | `AsyncState` + `EmptyState` + `Skeleton`（依赖 S8） | 01 §5.2-6 | 5 层状态收敛 |
| P1-P6 | `queryKeys` 工厂 + WS 按资源 key 失效 | 03 §5、05 R-08 | 不再整域重取 |
| P1-P7 | 渠道/模型 IA 设计与路由拆分（不写页面） | 06 §1.3-3/4 | 新 IA 线框 + API 契约 |
| P1-P8 | 质量页合并方案（Issues/Security/Analysis） | 06 §1.3-6 | 新 IA 线框 |
| P1-P9 | System IA：About/Update/Queue/Health 合并 | 06 §1.3-9 | 新 IA 线框 |
| P1-P10 | 明文 reveal 审计：`/api/secret-masks` **与 `/api/secret-mappings`** 列表默认打码，显式 reveal 并写 `system_events` | 06 X-07 | 明文仍保留；两个返回 real/fake 的端点都可追溯 |

**Phase 1 串行链**：S1 → S2 → S3 → S4 → S5 → S6 → S7；S8 可与 S1~S7 并行启动，但必须在 P1-P1~P5 之前完成。P1-P1~P10 在 S1/S4/S8 契约冻结后并行。
**退出标准**：
- 所有新 handler 走 `apierr` + `httpx` + `cassette.Reader`；
- `/api/traces/{id}` 新 DTO 与旧 JSON 字段对齐（只增不减）；
- fresh trace 100% 有 timeline；统计页读 timeline，P95 <1s；
- 前端 format/URL/Panel 三件事完成，旧实现标记 deprecated。
- X-07 完成：明文列表默认打码，reveal 可追溯。

### 3.3 Phase 2：逐模块替换（6~8 人周）

**目标**：把用户最痛的页面换掉，旧代码删除；API/URL 不变。

#### 串行壳层

| ID | 事项 | 依据 | 产出 |
|---|---|---|---|
| P2-S1 | 导航壳：3 组 11 项 → 5 组（Overview/Traces/Quality/Configure/System） | 06 §1.3 | 新导航 + 重定向 |
| P2-S2 | `app/query` 会话 DTO + `trace_timeline` 聚合；`sessionsteps`/`sessionanalysis`/`trajectory` 收敛到同一 timeline 读模型 | 06 §3.6 | 会话统计不再现场解析；三套读模型合并 |
| P2-S3 | 页面切换机制（feature flag + 旧页面保留） | 07 §1.3B | 可回滚 |
| P2-S4 | 删除 `monitor/parser.go`，统一走 XIR/DTO | 06 §1.4-1 | 第四套视图模型消失 |

#### 正交并行模块（每块 1~2 周）

| ID | 模块 | 内容 | 依赖 | 验收 |
|---|---|---|---|---|
| P2-P1 | Trace 详情 | 9 tab → 4 主 tab（Conversation/Timeline/Usage/Raw）+ 折叠 Tools/Resources/Audit；一个 DTO；懒加载 | P1-S4/S5 | 首屏 <500ms；4 tab 只读一次；移动端 4 tab 全可见；首屏 1 个主按钮 |
| P2-P2 | Session 详情 | 7 tab → 3 tab（Timeline/Usage/Traces）；H1 改为 session ID | P2-S2 | 统计 <800ms；移动 tab 1 行；首屏见时间线 |
| P2-P3 | Quality | Findings/Security（masks+suppressions）/Analysis（jobs+health）；lineage 内联；XIR 页删除 | P1-P8 | 入口从 7 → 3；移动端无隐藏 tab |
| P2-P4 | Channels | 列表/详情拆分；配置/模型/高级三块；测试连接前置；图表移出 | P1-P7 | 列表 y<400；无嵌套交互；零值显示"未探测" |
| P2-P5 | Models | 广场+使用+详情合并为一个 Models 页（Inventory/Usage/Aliases） | P1-P7 | 一个聚合查询；分页；桌面行 ≤64px；移动 ≤2 行 |
| P2-P6 | Routing | 独立 Routing 页：策略/限流/别名/Inspector | P1-P7 | 从 Channels 移出 |
| P2-P7 | Overview+Live | 一个 dashboard + live 开关；8 KPI→4、4 图→2、"需要复查"上移 | P1-S6 | 首屏 <1.5s；移动 <2,000px；首屏见复查 |
| P2-P8 | System | About/Update/Queue/Health/Projects 回填合并；8 tab→6 | P1-P9 | 入口收敛；移动 tab 可滚动且有提示 |
| P2-P9 | 删除 | 协议视图、工具 tab、三个修复按钮、单 trace 轨迹 API、全局资源、插件目录、上游详情 | P0-11 计数 | 30 天零调用 |
| P2-P10 | 流量列表 | keyset 分页 + preview 预计算 + 虚拟滚动；筛选走 URL | P2-S2 | 首屏 <300ms；1,000 行不卡 |

**Phase 2 串行链**：S1 → S2 → S3 → S4；P2-P1~P9 在 S3 后并行，但**P2-P1/P2-P2 必须先做**（用户最痛），其余可交错。
**UI 验收**：每页的桌面/移动尺寸、tab 数量、行高、触控目标、空/错/载状态按 `08_ui_ux_and_components_audit.md` §2/§6 执行；不达标不算完成。
**退出标准**：
- Trace/Session 详情新页面默认开启；旧页面 flag 可回退；
- 9/7 tab 消失；统计读 timeline；
- 前 5 条路由的旧组件删除；bundle 体积 -20%；
- 无 API/URL/MCP/CLI 破坏。

### 3.4 Phase 3：性能与细节打磨（持续）

| ID | 事项 | 依据 | 验收 |
|---|---|---|---|
| P3-1 | Keyset 分页（trace/session） | 05 P-04 | 深翻页 <300ms |
| P3-2 | `overview_daily`（仅当 30 天仍 >2s） | 07 §2.5 | 总览 <1.5s |
| P3-3 | `session_models`（仅当 model/q 过滤慢） | 07 §2.4.3 | 会话过滤 <500ms |
| P3-4 | 虚拟滚动（请求/会话/资源树） | 05 P-08 | 1,000 行不卡 |
| P3-5 | 列表/详情/总览缓存调优 | 05 P-02/P-04 | 命中率 >80% |
| P3-6 | `cassettes reconcile` 手动/增量，关闭 30m 全量 | 05 P-05 | 不再全盘 walk |
| P3-7 | 视觉打磨：间距/字号/颜色/空态/加载态 | 用户反馈 | 设计走查通过 |
| P3-8 | a11y：键盘/焦点/对比度/aria | 前端规范 | axe 无 critical |
| P3-9 | i18n 全量（含 EventsPage 残留） | 05 D-08 | 无硬编码中文 |
| P3-10 | retention 自动化 + 空间告警 | 05 R-06 | 磁盘可治理 |

**Phase 3 串行**：P3-1 的索引/查询基线；其余并行。
**退出标准**：2.6 预算达标；无 P1 回退；retention 运行；用户验收"统计页不卡、看得清"。

### 3.5 依赖关系

```mermaid
flowchart LR
    P0["Phase 0<br/>减法止血"] --> C["契约基线<br/>API/MCP/CLI/Replay"]
    C --> E["platform/apierr<br/>+ httpx + validate"]
    C --> R["app/query<br/>Trace DTO"]
    E --> P1["Phase 1<br/>统一底座"]
    R --> T["trace_timeline<br/>+ 解析事务"]
    T --> P2["Phase 2<br/>逐模块替换"]
    P1 --> P2
    P2 --> P3["Phase 3<br/>性能与细节"]

    subgraph Serial["串行底座（不可并行）"]
        C
        E
        R
        T
    end

    subgraph Parallel["正交并行（底座冻结后）"]
        F["前端 Panel/format/URL/Modal"]
        I["渠道/模型/质量 IA"]
        V["视觉/ i18n / a11y"]
    end

    P1 -.-> F
    P1 -.-> I
    P2 -.-> V
```

### 3.6 风险与回滚

| 风险 | 触发条件 | 缓解 | 回滚 |
|---|---|---|---|
| 契约破坏 | 新 DTO 删字段/改类型 | 契约测试；只增不减 | feature flag 切旧 handler |
| 迁移锁表 | 180 万行 `ALTER`/建索引 | `CONCURRENTLY`；低峰执行；先 dry-run | down migration / rename 回滚 |
| 回填拖慢代理 | backfill 占满解析 worker | 独立 backfill 车道 + 限速 + 游标 | 暂停 backfill；fresh 不受影响 |
| 前端回归 | 新页面替换后交互缺失 | 旧页面保留一版；Playwright smoke | flag 回退 |
| AI agent 漂移 | 新 AI 又加一套实现 | `AGENTS.md` 宪法 + PR 检查 | 拒绝合并；删除新方言 |
| 性能回退 | 新查询未走索引 | `bench:monitor` + `EXPLAIN` 门禁 | 回退查询/加索引 |

**停止线（stop the line）**：
- 契约测试失败；
- `bench:monitor` 退化 >20%；
- 迁移在测试库无法在 30 分钟内完成；
- 任何 cassette/replay golden 变化；
- 新代码新增第二套 HTTP client/错误格式/状态库。

---

## 4. "项目宪法"草案

> 下面这段可直接作为 `AGENTS.md` 的 §0（或独立 `CLAUDE.md` / 置顶 `.cursorrules`）。它不替代现有 `AGENTS.md` 的代码地图与不变量，只约束**架构决策**。冲突时：用户明确指令 > 本宪法 > 现有代码习惯。
> 建议放在根目录并让 CI 检查关键条目（如"新增依赖需说明""新增 parser 禁止"）。

```markdown
# Trajecta 项目宪法（AI 开发者必读）

## 0. 先读什么
改代码前按顺序读：
1. `AGENTS.md`（项目地图 + 不变量）
2. `docs/audit/06_product_and_design_critique.md`（产品/架构诊断）
3. `docs/audit/07_refactoring_blueprint.md`（目标规范 + 路线图）
4. 你要改的那个包附近的 `docs/` 事实文档
禁止只读一个文件就开始改。

## 1. 产品边界
Trajecta 是一个本地优先的 LLM 工作台，三条线：
- 网关（proxy/router/channel）：稳定资产，少动。
- 观测（Monitor/traces/sessions/findings）：主战场，优先投资。
- 回放（cassette/replay/ATIF）：差异化能力，冻结格式。
运维/迁移/导入导出是维护模式，不加功能。
非目标：多租户、计费、完整 RBAC、数据集/实验平台、微服务、Kubernetes。

## 2. 架构铁律
依赖方向：`transport → app → domain → infra`。
- `transport` 只做 HTTP/鉴权/DTO/错误映射；禁止写 SQL、禁止直接读文件、禁止 import `infra/store`。
- `app` 做用例编排/事务边界/读模型；禁止 import `transport`。
- `domain` 放业务规则；禁止 import `infra`、HTTP 类型、SQL。
- `infra` 实现仓储/文件/网络；禁止写业务规则。
- `platform` 只放横切基础（错误/HTTP/校验/ID/时钟/日志）。
一个进程、两个监听；模块化单体。禁止引入微服务/消息队列/事件溯源。

## 3. 唯一底座（禁止第二套）
- 网络请求：Go 用 `platform/httpx.Client`；Web 用 `shared/api/client.ts`。禁止新 `&http.Client{}`、禁止页面直接 `fetch`。
- 错误：`platform/apierr` 是唯一错误码/注册表；协议信封（OpenAI/Anthropic/Gemini/Monitor）由 renderer 决定。禁止 `http.Error`、禁止自定义 JSON 错误格式。
- 校验：`platform/httpx.DecodeJSON`（含 MaxBytesReader）+ `platform/validate`。禁止裸 `json.Decoder`。
- 状态：TanStack Query（服务端）+ nuqs（URL）+ `useState`（本地）。禁止新增 Redux/Zustand/Jotai。
- 鉴权：中间件链 `RequireSession/RequireAdmin/RequireScope`。禁止 handler 内手写角色判断。
- 配置：YAML/env（进程）+ `app_settings`（运行时）。禁止第三套配置、禁止散落 `os.Getenv`。
- 存储：新代码 raw SQL + `infra/store` 仓储；ent 冻结在现有 13 实体，不新增。
- 协议：`pkg/xir` 是唯一 Exchange IR；`pkg/observe` 只是投影。禁止新增第四套 parser/视图模型。
- cassette：`infra/cassette.Reader` 是唯一读取入口（带大小上限 + 缓存）。禁止 `os.ReadFile(cassette)`。
- 读模型：`app/query` 每页一个 DTO；禁止在 handler 里拼页面对象。

## 4. 数据与契约
- `logs` 57 列冻结：不再加列；新事实进 `trace_timeline` 或卫星表。
- 数据库只做 expand/contract：加表/加列 → 双写 → 回填 → 切读 → 停写 → 删除；大表索引 `CONCURRENTLY`。
- 禁止 destructive 迁移（DROP/TRUNCATE）除非：30 天无读取 + `_deprecated_*` 观察一个 release + 备份。
- cassette V3 字节布局冻结；V2 继续可读；`pkg/replay` 必须始终通过。
- `/v1/*` 字节/SSE 顺序不变；`/api/*` 只增不减；`/mcp` 工具名/schema 不变；CLI flag/退出码不变。
- 任何破坏性 API/CLI 变更必须：`Deprecation` + `Sunset` + 两个 release + 使用计数。
- `credential_mask_audits` 明文保留；但列表默认打码，reveal 写审计，加保留策略。

## 5. 前端规范
- 一个 feature 一个目录；禁止跨 feature 深引用（通过 `entities`/`shared`）。
- 一个页面壳 + 子面板；单文件 >800 行必须拆。
- 一个 `<Panel>`/`<PanelHead>`；禁止复制 `PANEL_HEAD` 常量。
- 一个 `lib/format.ts`；禁止页面内再写 `format*`；空值语义逐页迁移，不全局替换。
- 一个 `useUrlFilters`（nuqs）；禁止裸 `useSearchParams` 写业务参数。
- 一个 `<Modal>` + 三个变体；禁止每个页面自己写弹层。
- 一个页面分区 tab ≤4；超出的进"更多"或内联；禁止 7/9 个平级 tab。
- 每屏只允许一个主按钮；次操作进 icon/溢出菜单。
- 列表 >200 行必须虚拟滚动或分页；桌面行 ≤56px、移动行 ≤120px；每行 ≤7 个字段。
- 长列表禁止一次性渲染全部 DOM。
- 移动端筛选默认折叠；可点元素 ≥44×44；正文 16px；禁止 8.5~11.5px 业务文本。
- 加载用骨架、空态有下一步、错误有重试；禁止用 `EmptyState("加载中")` 冒充骨架。
- 所有用户可见文案走 `t()`；禁止硬编码中文。
- 颜色/间距/字号/圆角/z-index 只用 `tokens.css`/Tailwind 语义类；禁止新增 `z-[...]`/`rounded-[...]`/`text-[...]` 任意值。

## 6. 性能预算
- 列表 P95 <300ms；trace 摘要 <500ms；统计 <800ms；总览 <1.5s；模型广场 <500ms。
- 进程 RSS <512MB（20 并发 + 后台解析）；前端首屏 JS <300KB gzip；LCP <2.5s。
- 新增查询必须 `EXPLAIN`；新增列表必须分页；新增页面必须懒加载重内容。
- 退化 >20% 阻止合并。

## 7. 安全与隐私
- 不把明文密钥/真值写日志、写事件、写前端 console。
- 明文审计只在 admin 显式 reveal 时返回；reveal 写 `system_events`。
- cassette 是证据源：不截断、不加密、不改写；容量/保留靠显式配置。
- 新增外部输入必须 `MaxBytesReader` + 校验；新增出站请求必须走 `httpx`（含代理策略）。
- 不引入未经审计的第三方 SDK；新依赖需说明用途/大小/许可证。

## 8. 反过度设计
- KISS/YAGNI：没有 3 个真实调用方，不抽象。
- 不引入：微服务、消息队列、事件溯源、CQRS 框架、新 ORM、图数据库、K8s、多租户、完整 RBAC。
- 不新建"通用框架"；先写两次，第三次再抽。
- 不为了"整洁"拆 `logs`；不为了"未来"加配置；不为了"可能"加兼容层。
- 删除优先于兼容（**仅内部死代码/死表/死依赖**）：先删；对外 API/MCP/CLI 按 §4 走计数 + 弃用窗口。

## 9. AI 工作流
- 一次只改一个模块；PR 描述写"契约影响/迁移/回滚"。
- 先写测试（golden/契约/迁移 parity），再改实现。
- 不并行改同一文件；不跨阶段抢跑（底座未冻结，不做页面重写）。
- 不新增依赖/不新增包，除非在 PR 中说明并得到确认。
- 不修改生成文件（`*_ragel.go`、`ent/` 生成代码）；改源文件 + 重新生成。
- 改完必须跑：`task fmt:check`、`task lint`、相关 `go test`、`task test`（或 `check:quick`）。
- 文档与代码同步：改契约/表/配置，必须更新 `docs/` 对应事实文档。

## 10. Definition of Done
- [ ] 契约测试通过（API/MCP/CLI/replay/cassette）
- [ ] 迁移在测试库通过（旧 schema → 新 schema → parity）
- [ ] 性能预算达标或未退化
- [ ] 桌面 + 移动截图、tab 数、行高、触控目标、空/错/载三态通过 08 §5.6
- [ ] 无新增第二套底座
- [ ] 文档更新
- [ ] 回滚方案明确（flag/迁移/旧 handler）
```

### 4.1 精简 `.cursorrules` 版本（如果只用一种入口）

```text
你是 Trajecta 的 AI 开发者。先读 AGENTS.md 和 docs/audit/06、07。
铁律：
1) 只改一个模块；先测试后实现；不跨阶段。
2) 依赖方向 transport→app→domain→infra；transport 不写 SQL/不读文件。
3) 唯一底座：platform/httpx（HTTP）、platform/apierr（错误）、platform/validate（校验）、
   TanStack Query+nuqs+useState（状态）、infra/cassette.Reader（cassette）、pkg/xir（协议）。
   禁止第二套；禁止新增 Redux/Zustand/ORM/微服务/消息队列。
4) logs 57 列（DDL 55 + 运行时 2）冻结；DB 只做 expand/contract；cassette V3 冻结；/api 只增不减；
   /mcp 工具名不变；CLI flag 不变；credential_mask_audits 明文保留但默认打码。
5) 性能预算：列表<300ms、摘要<500ms、统计<800ms、总览<1.5s；退化>20% 阻止合并。
6) 不新增依赖/不新增包/不改生成文件；改完跑 fmt/lint/test。
7) 删除优先于兼容；需要兼容的加使用计数 + Deprecation/Sunset 两个 release。
8) 前端：tab≤4、一屏一个主按钮、行高≤56/120、移动触控≥44、加载骨架/空态动作/错误重试；
   只用 tokens，禁止新增任意 z/圆角/字号；每个页面 PR 附桌面+移动截图。
```

---

## 5. 前端 UI 重塑与组件收敛任务（来自 08）

> 本节把 `08_ui_ux_and_components_audit.md` 的页面诊断、组件聚类和 tokens 草案，落成可直接排期的任务。
> 原则：**不整体重写 SPA**；保留 AppShell / React Router / TanStack Query / Radix / Tailwind / 现有 tokens；按页面绞杀，先改最痛的 4 页。

### 5.1 目标与非目标

**目标**

- 首屏只回答一个核心问题；每页只留一个主操作。
- 页面分区 tab ≤4；列表行桌面 ≤56px、移动 ≤120px；每行 ≤7 个字段。
- 移动端筛选默认折叠、核心内容首屏可见、触控目标 ≥44px。
- 加载有骨架、空态有下一步、错误有重试。
- 只有一个设计系统：一套 Panel/Card、Stat、Table、Filter、Modal、Badge、AsyncBoundary。

**非目标**

- 不换 React/路由/状态库；不引入新组件库；不重做配色/字体。
- 不为"未来页面"造通用框架；不为不存在的移动 App 做原生适配。
- 不在本轮重写数据面、图表库、AppShell 导航结构（只改 5 组 IA）。

### 5.2 串行底座（必须先完成）

| ID | 任务 | 产出 | 依赖 | 验收 |
|---|---|---|---|---|
| UI-S1 | **Design tokens 冻结**：补 `--text-caption/body/body-lg`、`--z-*`、`--control-*`、`--page-pad-x`、断点 640/900/1280；禁任意值 | 更新 `styles/tokens.css`；新增 lint/CI regex | — | 08 §4.3 表评审通过；CI 拦截 `z-[...]`/`rounded-[...]`/`text-[...]` 新值 |
| UI-S2 | **唯一原语裁决**：Panel/Card、StatStrip/Stat、DataTable、FilterBar、Dialog/Sheet/useConfirm、Badge、AsyncBoundary | 组件矩阵；旧原语标 deprecated；弃用清单 | UI-S1 | 08 §3.2 表签字；每个类别只有 1 个公开入口 |
| UI-S3 | **清理**：删 22 份本地 `PANEL_HEAD`、`ui/surface.tsx` 的 `Surface`、`ui/form`、`ui/avatar`、`ui/scroll-area`、`copy-button`、`useDebouncedValue`，卸载 `react-hook-form`。**不要删** `markdown-block`（`display.tsx:385` 仍 lazy import）与 `ChartsImpl` 垫片（`charts.tsx:24-26` 靠它保住 chunk 名，删除需同步改 smoke 正则） | 引用 0；构建通过 | UI-S2 | `grep` 引用 0；`task fmt:check/lint/test` 绿 |

**为什么串行**：页面重写一旦开始，tokens/原语还在变，就会再造一代"方言"；先把底座冻结，后面 8 个页面才能并行。

### 5.3 页面重塑（底座冻结后并行）

| ID | 页面 | 必须改的内容 | 依赖 | 验收（桌面 / 移动） |
|---|---|---|---|---|
| UI-P1 | 概览 | 8 KPI→4；4 图→2；"需要复查"上移；拆分隔断；骨架 | UI-S2 | 桌面 <1,200px；移动 <2,000px；首屏见复查；4 KPI/2 图 |
| UI-P2 | 流量列表 | 桌面 7 列表格/56px；移动 2 行/≤120px；筛选折叠 + chip；底部分页；行可点 | UI-S2 | 27 行桌面 <2,500px；移动 <4,500px；50 行移动 <6,000px；行点击可达 |
| UI-P3 | Trace 详情 | 9→4 tab；单主操作；摘要 2 行；一个 DTO；工具/资源/审计折叠 | UI-S2 + P1-S4/S5 | 移动 4 tab 全可见；首屏 1 个主按钮；无横向滚动 |
| UI-P4 | Session 详情 | 7→3 tab；H1=session ID；健康度合并；请求序列分页/虚拟化 | UI-S2 + P2-S2 | 移动 tab 1 行；9 请求 <2,500px；首屏见时间线 |
| UI-P5 | 渠道 | 图表移出；列表优先；表格/2 行卡；操作拆链；路由移出；零值"未探测" | UI-S2 | 列表 y<400；无嵌套交互；移动单行 ≤120px |
| UI-P6 | 模型 | 三入口合一；表格化；去描述/去重复链接；能力 +n | UI-S2 | 一页三 tab；桌面行 ≤64px；移动 ≤2 行；3 模型 <1,200px |
| UI-P7 | 质量 | 7→3 tab；findings 表格；XIR 移 docs；health 移 System；lineage 内联 | UI-S2 | 3 tab；移动无隐藏 tab；finding 行 ≤64px |
| UI-P8 | 系统 | 8→6 tab；状态摘要；About 合并；主机不支持一行提示 | UI-S2 | 6 tab；移动可滚动且有渐隐/指示 |

### 5.4 组件收敛（与页面并行，按类别切）

| ID | 任务 | 范围 | 验收 |
|---|---|---|---|
| UI-C1 | Modal/Drawer 收敛 | `PluginDetailDrawer`/`DetectorPluginDrawer` → `Sheet`；页面 Dialog 用统一尺寸 sm/md/lg/xl；只有 `Dialog/Sheet/useConfirm` | 弹层宽高/z 只来自 token；无 raw Radix drawer |
| UI-C2 | Badge 收敛 | `InlineTag`（45）→ `Badge`；`MiniToken`/`LatencyMetric` 内部用 Badge | `InlineTag` 引用 0；视觉回归通过 |
| UI-C3 | 状态收敛 | 20+ 页面 `EmptyState("加载中")` → `AsyncBoundary`；错误统一 `ErrorState` + 重试；空态 `action` | 首屏骨架；错误可重试；Requests/Models/Findings/Sessions 空态有下一步 |
| UI-C4 | URL 状态收敛 | 裸 `useSearchParams`(20) / `setOrDeleteParam`(19) → `useUrlFilters`（nuqs） | 同一筛选只有一个写入口；刷新还原 |
| UI-C5 | 表格收敛 | `DataTable` 唯一公开；手写表用 `ui/table` 原语；`StepsStatsTable` 保留专用时间条 | 列表 80% 走 DataTable；无第二套表格 CSS |
| UI-C6 | 视觉一致性 | Panel/圆角/z/字号/触控；22 份 `PANEL_HEAD` 清零 | 任意值 <20；移动触控 ≥44；`z` 只剩 token |
| UI-C7 | 空态动作 | Requests/Models/Findings/Sessions 加"清除筛选/去配置/去重分析" | 4 个空态可继续操作 |
| UI-C8 | 全局 ErrorBoundary | 中文 + 重试 + 返回；`console.error` 保留 | 渲染错误不再出现英文裸页 |

### 5.5 响应式与触控规则

- 断点：`640`（手机横向/小平板）、`900`（平板/小笔电）、`1280`（桌面）；container query 仅用于嵌入列表。
- 页面左右 padding：桌面 24px、移动 16px；面板 padding：桌面 20px、移动 16px。
- 移动端：筛选默认折叠为按钮 + 已选 chip；表格转 2 行卡片；每页 ≤20 行；tab ≤4。
- 触控：所有按钮/链接/开关/分页 ≥44×44（视觉 32 + 透明扩展）；图表只读不要求 44。
- 字号：正文 ≥14px 桌面、16px 移动；标签/图表轴 ≥12px；禁止 8.5~11.5px 的业务文本。
- 对比度：沿用 `tokens.css` 的语义对；新增颜色必须过 4.5:1（正文）/3:1（大字）。

### 5.6 页面验收基线（来自 08 实测）

| 页面 | 现状桌面/移动 | 目标桌面/移动 | 关键硬指标 |
|---|---:|---:|---|
| 概览 | 2,154 / 4,856 | <1,200 / <2,000 | 4 KPI、2 图、首屏见复查 |
| 流量 | 3,970 / 11,525 | <2,500 / <4,500 | 桌面行 ≤56、移动行 ≤120、底部分页 |
| Trace 详情 | 900 / 1,000 | 不高于同内容 1.2× | 4 tab、单主操作、移动 4 tab 全可见 |
| Session 详情 | 2,903 / 4,359 | <1,800 / <2,500 | 3 tab、H1=session、请求分页 |
| 渠道 | 1,244 / 1,992 | <900 / <1,200 | 列表 y<400、无嵌套交互 |
| 模型 | 1,030 / 2,099 | <800 / <1,200 | 一页三 tab、行 ≤64、移动 ≤2 行 |
| 质量 | 582 / 862 | <700 / <1,000 | 3 tab、移动无隐藏 |
| 系统 | 498 / 844 | <700 / <1,000 | 6 tab、移动可滚动 |

> 高度是"同内容"的目标，不是死数字；生产数据更多时按行数/分页核算。验收必须附桌面 + 移动截图。

### 5.7 与 Phase 1/2 的映射

| UI 任务 | 对应路线图 |
|---|---|
| UI-S1/S2/S3 | Phase 1 `P1-S8` + `P1-P1~P5`；底座未冻结不做页面 |
| UI-P1/P2/P3/P4 | Phase 2 `P2-P10`（新增：流量列表）/ `P2-P7` / `P2-P1` / `P2-P2`；先做最痛 4 页 |
| UI-P5/P6/P7/P8 | Phase 2 `P2-P4` / `P2-P5` / `P2-P3` / `P2-P8`；可交错 |
| UI-C1~C8 | Phase 1 并行 + Phase 2 随页面迁移；不单独排大爆炸 |
| 视觉打磨/a11y/i18n | Phase 3 `P3-7/P3-8/P3-9` |

### 5.8 顺序与回滚

1. **串行**：UI-S1（tokens）→ UI-S2（原语裁决）→ UI-S3（清理）。
2. **并行**：UI-P1~P8 各自在 feature flag 后替换；旧页面保留一个 release。
3. **每页 PR 必须带**：桌面/移动截图、DOM 高度、tab 数、行高、触控检查、空/错/载三态截图。
4. **回滚**：页面级 flag；组件旧实现保留一个 release；tokens 只增不改名，避免回滚时样式断裂。

### 5.9 明确不做

- 不做"全站换皮"；不改 AppShell 的导航结构（只把 11 项并成 5 组）。
- 不引入新的 CSS-in-JS、组件库、动画库。
- 不为移动端单独做一套页面；同一页面响应式。
- 不追求"每个页面都放图表"；没有决策价值的图表删掉。

---

## 6. 附：本蓝图与 06 的对应关系

| 06 结论 | 07 落地 |
|---|---|
| 统计/轨迹慢（06 §0/§2.5） | `trace_timeline` + 解析事务（07 §2.4.2/§2.5） |
| 9 tab / 7 tab IA（06 §1.3） | Trace/Session 详情重写（07 §3.3 P2-P1/P2-P2） |
| 4 解析器/4 探测/3 路由（06 §1.4） | 删除/收敛矩阵（07 §1.2） |
| 前端三套 URL/格式/22 Panel（06 §3.3） | 唯一底座（07 §2.2）+ Phase 1 并行 |
| `logs` 57 列/死表（06 §3.1） | 冻结 + expand/contract（07 §2.4） |
| UI 诊断（08 §2） | Phase 1 `UI-S1~S3` + Phase 2 `UI-P1~P8`（07 §5） |
| 7 个横切 ❌（06 §2.12） | Phase 0 修复 X-01~X-06，Phase 1 完成 X-07（07 §3.1/§3.2） |
| 契约不能破（用户约束） | 契约测试 + 弃用策略（07 §2.3） |
| 2~5 全 admin（用户约束） | 不做 RBAC；只留缝 + reveal 审计（07 §1.4/§4） |
