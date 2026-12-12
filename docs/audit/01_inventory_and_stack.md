# 01 项目清单与技术现状

> **审计基线**：`main` @ `ce933908`（2026-12-12）。
> **统计口径**：一律排除 `.worktrees/`、`.gocache/`、`.scratch/`、`node_modules/`；生成文件单列。
> **可复现性**：所有计数均来自可重跑的 grep/wc 命令，关键结论标注了验证方式。
> 本文档只写**代码事实**；与 `docs/`、`AGENTS.md` 冲突处以代码为准并注明。

---

## 1. 项目体量与形态

| 指标 | 实测 | 说明 |
|---|---|---|
| 形态 | Go 后端 + React SPA，单仓 | SPA 构建产物经 `go:embed` 打进后端二进制 |
| Go 文件（含测试） | 1,047 | `internal/` `pkg/` `cmd/` `ent/` `unittest/` `tests/` |
| Go 代码总行 | **456,546** | 含测试与 ent 生成代码 |
| Go 非测试 | 322,266 | 其中 `ent/`（ent 生成 DAO+schema）**140,142 行，占 43%** |
| Go 手写生产 | 181,794 | `internal/`+`pkg/`+`cmd/` |
| Go 可维护生产 | **≈143,285** | 再扣除 Ragel 生成 38,509 行 |
| Go 测试 | 134,280 | 与可维护生产 ≈0.94 : 1 |
| 前端源文件 | 206 | `web/monitor-ui/src` |
| 前端代码 | **46,294 行** | 组件 80 个 `.tsx` |
| 应用库表 | **31 张** | `internal/store/sqlite_schema.go` |
| Postgres migration | 66 个 SQL（33 对） | `ent/postgres-migrations/` |
| Monitor 端点 | **79 条 `HandleFunc`** + 1 SPA catch-all | `internal/monitor/server.go -> RegisterRoutes()` |
| 前端路由 | 16 页面（25 条 `<Route>`）/ 40 个 tab | `src/App.tsx` |
| CLI | 55 个 cobra 节点（≈42 叶子） | `internal/cli` 13 组 + `cmd/trajecta` 4 组 |
| MCP 工具 | 22 | `internal/mcpserver/server.go` |
| 常驻后台循环 | 8 | 见 §7.6 |

**仓库噪音（会污染任何自动化扫描）**：`.worktrees/`（2.1 GB，4 份完整仓库副本，**未被 `.gitignore` 覆盖**，`git status` 为 untracked）、`.gocache/`（4.1 GB）、`.scratch/`（1.6 GB）、根目录二进制 `server`(42 MB)/`trajecta`(11 MB)、`.agents/skills/`（8 个 agent 技能目录，非产品代码）。

---

## 2. 目录与职责树

### 2.1 顶层目录

| 路径 | 职责 | 关键入口 |
|---|---|---|
| `cmd/server/` | 运行时二进制（产物 `server`） | `main.go`→`run`→`cli.Execute`；`root.go` 仅接 `serve`/`version`/`completion`；`serve.go`(969 行) 是进程装配器；`management.go` 装配 Monitor+MCP |
| `cmd/trajecta/` | 运维 CLI（产物 `trajecta`） | `root.go` 用 viper 绑定 `--config/--format` 后交 `cli.Register`；`upgrade`/`layout`/`cassettes`/`sqlite`/`env`/`db` |
| `internal/` | 服务端全部业务（**41 个包**） | 见 §2.2 |
| `pkg/` | 可复用能力包（**14 个**） | 见 §2.3 |
| `ent/` | schema(23)+生成 DAO(140k 行)+Postgres migration(66) | 运行时用 10 个实体 |
| `web/monitor-ui/` | Monitor SPA（React 19 + Vite 8 + bun） | 见 §2.4 |
| `config/` | `config.yaml`（生产）+ 开发配置 | YAML 是主配置源 |
| `docs/` | 20 篇中文事实文档 + 协议参考 + 本次 `audit/` | — |
| `docker/` | `caddy/` 镜像上下文 | TLS 前台 |
| `scripts/` | ATIF 校验(py)、Postgres 基线、bench 趋势 | — |
| `formal/` | 6 组 TLA+ 规格（buggy/fixed 双 cfg） | 仅 `task verify:state-machines` 手动跑，**CI 不执行** |
| `tests/live/` | 真实上游黑盒（需密钥） | nightly / 手动 |
| `unittest/` | 跨包回放集成（依赖 `go-openai`） | `go test` |
| `.github/workflows/` | `ci.yml` + `live-smoke.yml` | 固定 `ubuntu-24.04` |

### 2.2 `internal/` 包职责（共 41 个，按 LOC 降序列出前 30）

| 包 | LOC | 职责 | 核心符号 |
|---|---:|---|---|
| `store` | 20,389 | 应用库 schema/查询/事务/密钥盒/bbolt | `UpsertLogWithGroupingAndTraceID()`、`ConfigurationTransaction()`、`ClaimParseJobs()` |
| `monitor` | 17,473 | REST API + 内嵌 UI + SSE/WS | `RegisterRoutes()`、`monitorAuthRequired()`、`monitorAdminRequired()` |
| `responses` | 10,854 | 本地 Responses 运行时（8 子包） | `runtime.Create()`、`httpapi.NewHandler()` |
| `cli` | 10,550 | 两二进制共享 CLI 契约 + 13 命令组 | `Register()`、`Runtime`、`Execute()` |
| `legacymigrate` | 5,362 | 旧库合并、magic 重写、仓库重排 | `RewriteCassetteMagic()`、`sqlite2pg.go` |
| `proxy` | 5,327 | 反向代理热路径 + `/v1/responses` 入口 | `Handler.ServeHTTP()`、`writeUpstreamResponse()` |
| `transfer` | 4,258 | export/import bundle | `Export()`、`Import()`、`tableExportOrder` |
| `router` | 3,955 | 选择/健康/sticky/评分/Explain | `selectTargetsWith()`、`expectedCost()` |
| `resources` | 2,326 | 工具调用路径/URL 资源索引 | `shell.go`、`indicator.rl` 校验 |
| `config` | 2,165 | YAML+env 装载与校验（单文件 2,093 行） | `Load()`、`applyEnvOverrides()` |
| `mcpserver` | 2,085 | MCP 工具层 | `New()`、`responses_audit.go` |
| `detector` | 1,683 | 检测算法插件运行时 | `NewRuntime()`、`Snapshot`、`Masker` |
| `upstream` | 1,670 | 上游解析、协议族、能力、鉴权/URL | `ResolvedUpstream.BuildURL()` |
| `auth` | 1,541 | 用户/令牌/自研 JWT/作用域 | `JWTManager.IssueToken()`、`ScopedVerifier()` |
| `channel` | 1,434 | 渠道服务、probe、RuntimeTargets | `Service.RuntimeTargets()` |
| `xirobserve` | 1,412 | XIR→Observation IR 适配 | `adapter.go` |
| `trajectory` | 1,386 | ATIF-v1.8 轨迹重建 | `Build()`、`Cache` |
| `sessionsteps` | 1,254 | 轨迹/统计按需读模型 | `Build()`、`BuilderVersion` |
| `recorder` | 1,131 | cassette 写入 + finalize/audit 双队列 | `PrepareLogFileWithOptionsAndBody()`、`UpdateLogFile()` |
| `reanalysis` | 1,058 | 重分析任务 | `Service`、`Worker.Run()` |
| `analyzer` | 879 | 确定性 observation detector | `NewRunnerList()` |
| `modelprobe` | 877 | 单模型×协议连通性测试 | `probe.go` |
| `projectid` | 679 | prompt 声明块提取项目 | `DeclaringHarnesses` |
| `gateway` | 653 | 转发 core 类型 | `RequestTransform.Apply()`、`NewResponsePipeline()` |
| `netproxy` | 617 | 出站代理策略 | `Load()`、`InstallDefaultTransport()` |
| `observeworker` | 594 | 解析队列（fresh/backfill 双车道） | `Worker.Run()`、`planBackfill()` |
| `audit` | 485 | cassette→XIR 审计投影 | `Inspector` |
| `tlscert` | 474 | 证书落盘 + Caddy 热加载 | `tls_api.go`、`caddy.go` |
| `appdbmigrate` | 363 | Postgres migration 应用 | `MigrateUp()` |
| `providerprobe` | 362 | provider 级探测 | `probe.go` |
| 其余 11 包 | 32–201 | `modelinfo`(201)、`routeplan`(199)、`limit`(164)、`sessionanalysis`(149)、`appdb`(138)、`redaction`(133)、`migrate`(117)、`testnet`(87)、`chaos`(76)、`httpsecurity`(32)、`benchcorpus`(684) | — |

### 2.3 `pkg/` 包职责

| 包 | LOC | 职责 | 是否热路径事实源 |
|---|---:|---|---|
| `xir` | 12,557 | Exchange IR（wire/semantic/audit）、4 协议 codec、convert hub、SSE 装配、schema | 部分（`ParseEnvelope`/`RewriteModel`/`EnsureStreamIncludeUsage` 已接入） |
| `secretmask` | 6,676（+38,509 生成） | Ragel DFA、保形假值 vault、assignment/DSN/opaque | **是**（默认开启） |
| `llm` | 4,539 | 协议识别、adapter、usage 归一、流 pipeline | **是** |
| `observe` | 3,522 | Observation IR + 各协议 parser | **是**（`parser_engine: observe` 或 XIR 回退） |
| `upstream` | 2,115 | preset/endpoint/auth 目录（23 可见 + 11 legacy） | 目录源；运行时仍用 `internal/upstream` |
| `protocolconvert` | 1,320 | legacy 转换引擎 | 回退路径 |
| `harness` | 1,092 | 客户端 harness 只读识别 | **是** |
| `route` | 813 | 纯路由规划 | 可选（`plan_engine: route`） |
| `recordfile` | 563 | V2/V3 cassette 解析/写入 | **是** |
| `session` | 473 | 会话信号 + sticky fingerprint | **是** |
| `identify` | 423 | DFA 检测门面（stdlib-only） | 旁路 |
| `detect` | 410 | 通用 span 扫描框架 | 审计/遮蔽 |
| `replay` | 389 | 测试回放 transport | 测试 |
| `usage` | 110 | 协议中立 usage | 新代码引用 |

### 2.4 前端目录

| 路径 | 文件 | 行数 | 职责 |
|---|---:|---:|---|
| `src/components/ui/` | 29 | 1,717 | Radix 包装原语 + 少量自研（sparkline/metric-tile/data-bars/states） |
| `src/components/patterns/` | 25（21 tsx） | 2,856 | 组合模式（data-table/display/charts-impl/tabbed-page/filter-bar/stat-strip…） |
| `src/components/monitor/` | 23 | **7,499** | 业务专用组件（见 §6） |
| `src/components/common/` | 2 | 49 | `ChartsImpl.tsx`(1 行垫片) + `LoadingOverlay.tsx`(48) |
| `src/routes/` | 16 页 + 14 panel | ~21,000 | 页面与页面内 panel |
| `src/lib/` | 37 | ~10,000 | API 客户端、格式化、领域逻辑、i18n |
| `src/hooks/` | 8 | ~300 | `useJSON`/`useSessionSteps`/`useRefresh` 等 |
| `src/locales/{zh-CN,en}/` | 28 | 5,141 | 14 命名空间 × 2 语言 |
| `src/styles/` | 4 | 898 | `tokens.css`(413)/`tailwind.css`(278)/`base.css`(176)/`fonts.css`(31) |

### 2.5 超大文件热区（>1,800 行）

| 文件 | 行数 | 风险 |
|---|---:|---|
| `pkg/secretmask/rules_ragel.go` | 35,140 | **生成文件，禁止手改** |
| `internal/store/store.go` | 3,976 | 连接池/rebind/别名/上游详情/密钥盒/轮换混于一文件 |
| `internal/responses/runtime/runtime.go` | 3,498 | 校验/预算/压缩/工具循环/SSE/持久化 |
| `pkg/secretmask/indicator_ragel.go` | 3,369 | 生成文件 |
| `internal/monitor/server.go` | 3,322 | 79 条路由 + trace handler + SPA + 中间件 |
| `internal/proxy/handler.go` | 3,265 | 入口/重试/上游/响应/合成/事件 |
| `internal/router/router.go` | 3,128 | 候选/评分/p2c/sticky/健康/Explain |
| `web/.../TraceDetailPage.tsx` | 2,992 | 9 个 tab + 状态 + 派生同页 |
| `internal/config/config.go` | 2,093 | 全部配置类型 + 校验 + env |
| `web/.../ChannelsPage.tsx` | 2,007 | 列表 + 图表 + 创建 + probe |
| `internal/monitor/server_configuration.go` | 1,959 | 4 组 CRUD |
| `web/.../ChannelDetailPage.tsx` | 1,892 | 配置 + 模型表 + 探测 + 路由卡 |
| `internal/monitor/parser.go` | 1,681 | 自建视图模型 + 原始 HTTP 解析 |
| `internal/mcpserver/server.go` | 1,631 | 22 个工具 |
| `internal/legacymigrate/sqlite2pg.go` | 1,557 | 旧库合并 |
| `web/.../TraceConversation.tsx` | 1,464 | 对话渲染 + 分段 + 高亮 |
| `pkg/observe/openai.go` | 1,455 | OpenAI parser |
| `internal/channel/service.go` | 1,434 | 单文件整包 |
| `internal/upstream/resolved.go` | 1,402 | 上游解析 |

---

## 3. 技术栈与依赖审计

### 3.1 后端

- 语言/工具链：**Go 1.27.0**；Web 用标准库 `net/http` + `ServeMux`（无 gin/echo/chi）。
- 转发：自研（不经 `httputil.ReverseProxy`），自己写响应体并逐次 flush（`writeUpstreamResponse()`）。
- 并发：goroutine + 原子快照 + 有界 channel 队列；无 worker pool 框架。

| 依赖 | 实际用途 | 生产引用点 | 运行时？ |
|---|---|---|---|
| `spf13/cobra` | CLI 命令树 | 29 文件，`internal/cli/*` | 是 |
| `spf13/viper` | **仅** CLI `--config/--format` | `cli/root.go`、`cmd/trajecta/root.go` | 是（仅 CLI） |
| `spf13/pflag` | cobra 依赖 + schema 命令 | `cli/schema.go` | 是 |
| `entgo.io/ent` | ORM，**10 实体** | `auth/store.go`、`responses/runtime/ent_store.go`、`responses/audit/query.go`、`store/channel_store.go`、`store/store.go -> listPage()`、`store/config_transaction.go -> txView()` | 是 |
| `entgo.io/ent` + `ariga.io/atlas` | schema 生成 | `ent/migrate/*.go` | 仅 codegen |
| `golang-migrate/migrate/v4` | migration 执行 | `appdbmigrate/migrate.go`、`auth/migrate.go` | 是 |
| `lib/pq` | Postgres driver | 7 文件 | 是 |
| `modernc.org/sqlite` | SQLite driver（纯 Go） | `store`/`auth`/`appdbmigrate`/`legacymigrate` | 是 |
| `mattn/go-sqlite3` | **仅 ent codegen** | `ent/migrate/generator.go` | 否（CGO 来源） |
| `go.etcd.io/bbolt` | 遮蔽映射/抑制名单 | 13 文件 | 是 |
| `gorilla/websocket` | Monitor 实时 | `monitor/realtime.go` | 是 |
| `modelcontextprotocol/go-sdk` | MCP server + hosted MCP 工具 | `mcpserver`、`responses/tools/mcp` | 是 |
| `kingfs/Argus` | 静态模型目录（编译进二进制） | `modelinfo/modelinfo.go`（唯一） | 是 |
| `kingfs/go-llm-specs` | 模态/能力位 | `monitor/server.go`、`proxy/model_metadata.go` | 是 |
| `google/uuid` | ID 生成 | `store/channel_store.go` 等 6 文件 | 是 |
| `golang.org/x/crypto` | bcrypt + scrypt/AES-GCM | `auth/store.go`、`transfer/crypto.go` | 是 |
| `gopkg.in/yaml.v3` | 配置解析 | `config/config.go` | 是 |
| `sashabaranov/go-openai` | **仅测试** | `unittest/`、`tests/live/` | 否 |
| `google/jsonschema-go` | **仅测试** | `trajectory_test.go` | 否 |
| `stretchr/testify` | **仅测试** | 多个 `_test.go` | 否 |

**结论**：`go.mod` 中 4 个直接依赖不在运行时路径（`go-openai`、`jsonschema-go`、`testify`、`atlas`/`mattn`）；其中 `mattn/go-sqlite3` 是 CGO 存在的唯一理由。

### 3.2 前端

| 依赖 | 用途 | 实际引用文件数 | 备注 |
|---|---|---:|---|
| `react` 19 / `react-dom` | 框架 | 全局 | — |
| `react-router-dom` 7 | 路由 | 全局 | `<Routes>` 而非 data router |
| `@tanstack/react-query` 5 | 服务端状态 | 通过 `useJSON` 35 文件 | — |
| `@tanstack/react-table` 9 | 表格 | **1**（`patterns/data-table.tsx`） | 该组件仅 2 个页面使用 |
| `@tanstack/react-virtual` 3 | 虚拟滚动 | **0** | **未使用** |
| `react-hook-form` 7 | 表单 | **1**（`ui/form.tsx`，而该文件也 0 调用） | **事实未使用** |
| `zod` 4 | 响应校验 | 3（`api/schemas.ts` 定义 150 个 schema） | 经 `useJSON` 消费 |
| `nuqs` 2 | URL 状态 | 2（`url-state.ts`） | 与裸 `useSearchParams` 并存 |
| `@radix-ui/*` 15 个 | 无障碍原语 | 15 个 ui 包装 | — |
| `tailwindcss` v4 | 样式 | 全局 | `@tailwindcss/vite` |
| `class-variance-authority` / `clsx` / `tailwind-merge` | 类名组合 | 4 / 1 / 1 | 经 `cn()` 聚合（60 文件） |
| `lucide-react` | 图标 | **42** | 唯一图标来源 |
| `recharts` | 图表 | 1（`charts-impl.tsx`） | 315 kB，经懒加载隔离 |
| `sonner` | Toast | **13**（含 `ui/sonner`、`notify.ts`） | 双入口（见 §5.2） |
| `i18next` + `react-i18next` | 国际化 | 1 + 全局 | 14 命名空间 |
| `react-markdown` + `remark-gfm` | Markdown | 1 | — |
| `motion` | 动画 | 2 | — |
| `cmdk` | 命令面板 | 1 | — |

**未使用/近似未使用**：`@tanstack/react-virtual`（0）、`react-hook-form`（仅死在 `ui/form.tsx` 内）。

---

## 4. 入口与路由总表

### 4.1 前端入口与路由

`index.html` → `src/main.tsx`（`NuqsAdapter` + `QueryClientProvider` + `AuthProvider` + `I18nProvider`）→ `src/App.tsx`。

| 路由 | 组件 | 导航分组 |
|---|---|---|
| `/overview` | `OverviewPage` | 监控 |
| `/live` | `LivePage` | 监控 |
| `/traces`、`/traces/:traceID` | `TrafficPage`、`TraceDetailPage` | 监控 |
| `/sessions/:sessionID` | `SessionDetailPage` | （详情） |
| `/events` | `EventsPage` | 监控 |
| `/audit` | `QualityPage` | 监控 |
| `/channels`、`/channels/:channelID` | `ChannelsPage`、`ChannelDetailPage` | 配置 |
| `/models`、`/models/:model` | `ModelsPage`、`ModelDetailPage` | 配置 |
| `/plugins` | `PluginsPage`（adminOnly） | 配置 |
| `/connect` | `AccessPage` | 配置 |
| `/system` | `SystemPage`（adminOnly） | 系统 |
| `/about` | `AboutPage` | 系统 |
| `/upstreams/:upstreamID` | `UpstreamDetailPage` | **无导航入口**，仅事件页链接可达 |
| legacy | `/requests`、`/sessions`、`/analysis`、`/tokens`、`/providers`、`/routing` → 重定向 | `LegacyRedirect` |

导航单一来源：`src/lib/nav.ts -> NAV_GROUPS`（3 组 11 项，`adminOnly` 用 `canOpenSystemPage()` 过滤）。

### 4.2 后端入口与 `serve` 启动顺序

`cmd/server/serve.go -> runServeWithConfig()`，实测 15 步：

1. `config.Load()` → `ValidateServe()`；HTTPS 预校验证书对
2. `appdb.MigrateUp()`（`database.auto_migrate` 默认 true）
3. `appdb.OpenAuthStore()` → `auth.Store`
4. `store.NewWithDatabaseOptions()`（含独立只读池 `read_max_open_conns`）
5. `netproxy.Load()` + `InstallDefaultTransport()`
6. `detector.NewRuntime()`（失败回退内置默认，**不阻塞启动**）
7. `observeworker.Run()` + `reanalysis.Worker.Run()` + `startCredentialMaskEventReconciliation(5m)`
8. `channel.NewService()` → `routerConfigFromChannels()` → `router.New()` → `Initialize()` → `StartBackgroundRefresh()`
9. `buildResponsesFunctionExecutorManager()`
10. `proxy.NewHandlerWithAuth(..., auth.ScopedVerifier(authStore, ScopeProxy), ...)` → `SetDetectorRuntime()`
11. Monitor：`RegisterRoutes` + MCP + `httpsecurity.Monitor`，独立 goroutine
12. `handler.StartFinalizeWorkers()`（2/256）
13. `traceStore.StartDerivedRefresh()`
14. `newProxyHTTPServer(cfg, httpsecurity.Common(handler))` + 信号处理
15. 退出：`FinalizeRecordings(30s)` → `FlushDerivedRefresh()` → `handler.Close()`（bbolt）→ `store.Close()`

### 4.3 Proxy（数据面）入口路径

入口别名归一：`internal/proxy/entrypoints.go -> canonicalClientPath()`。

| 路径 | 处理 | 备注 |
|---|---|---|
| `GET/HEAD /healthz` | `writeProxyHealth()` | **免鉴权**，无 store 读 |
| `/v1/chat/completions` | 透传/转换 | 注入 `stream_options.include_usage` |
| `/v1/responses` | native 直通 或 本地 runtime | `localResponsesPath()` |
| `/v1/messages`、`/v1/messages/count_tokens` | 透传；无上游时合成 | `writeSyntheticAnthropicCountTokens()` |
| `/anthropic/messages*` | 别名 → `/v1/messages*` | — |
| `/responses` | 别名 → `/v1/responses` | — |
| `/v1/models`、`/v1/models/{id}` | 合成聚合目录 | `serveAggregatedModelList()`、`serveOpenAIModelDetail()` |
| `/api/show` | Ollama 合成 | `serveOllamaShow()` |
| `/v1/models/{m}:generateContent`、`/v1beta/*`、`/v1/publishers/*` | Gemini/Vertex | `llm.NormalizeEndpoint()` |
| `/v1/tokenize`、`/v1/detokenize` | 别名 → `/tokenize`、`/detokenize` | — |
| `/mcp` | **在 Monitor mux** | `config.EffectiveMCPPath()` |
| 其他 | 原样透传 | — |

### 4.4 Monitor 路由总表（79 条，按域）

鉴权级别：`A`=任意登录角色，`AD`=admin，`—`=公开。完整功能矩阵见 `02_feature_matrix.md`。

| 域 | 路径（级别） |
|---|---|
| 健康/认证 | `/healthz`(—)、`/api/auth/status`(—)、`/login`(—)、`/logout`(—)、`/check`(A)、`/me`(A)、`/password`(A)、`/tokens`(A)、`/tokens/`(A) |
| 概览 | `/api/overview`(A)、`/api/about`(A)、`/api/version/latest`(A) |
| 事件 | `/api/events`(A)、`/summary`(A)、`/read-all`(A)、`/stream`(A,SSE)、`/ws`(A,WS)、`/api/events/`(A) |
| 流量 | `/api/traces`(A)、`/api/traces/`(A，11 个子路由)、`/api/sessions`(A)、`/api/sessions/`(A)、`/api/projects`(A)、`/projects/detection`(A)、`/project-aliases`(AD)、`/projects/backfill`(AD)、`/api/resources`(A)、`/resources/backfill`(AD) |
| 质量 | `/api/findings`(A)、`/api/analysis`(A)、`/analysis/jobs`(A)、`/analysis/jobs/`(A)、`/analysis/batch/reanalyze`(AD)、`/api/xir/structure`(A) |
| 遮蔽 | `/api/secret-masks`(AD)、`/secret-masks/`(AD)、`/api/secret-mappings`(AD)、`/secret-mappings/`(AD)、`/api/secret-suppressions`(AD)、`/secret-suppressions/`(AD) |
| 检测插件 | `/api/detector-plugins`(AD)、`/stats`(AD)、`/secretmask/test`(AD)、`/api/detector-plugins/`(AD) |
| 渠道 | `/api/channels`(AD)、`/channels/`(AD)、`/api/provider-presets`(A)、`/catalog/providers`(A)、`/api/provider-probe`(AD)、`/report`(AD)、`/report/apply`(AD)、`/api/provider-model-test`(AD)、`/provider-model-detect`(AD) |
| 模型 | `/api/models`(A)、`/models/`(A)、`/api/model-square`(A)、`/api/model-aliases`(AD)、`/model-aliases/`(AD)、`/model-aliases/validate`(A) |
| 上游 | `/api/upstreams`(A)、`/upstreams/`(A) |
| 插件 | `/api/plugins`(AD)、`/plugins/`(AD) |
| 设置 | `/api/routing/inspect`(A)、`/api/settings/routing`(AD)、`/settings/channels`(A)、`/settings/network-proxy`(AD)、`/settings/rates-alerts`(AD)、`/settings/analysis-queue`(AD)、`/settings/analysis-queue/reset-backfill`(AD) |
| Responses | `/api/responses/function-executors`(AD)、`/responses/audit/trace`(A)、`/responses/audit/tool-calls`(A) |
| 系统 | `/api/system/runtime`(AD)、`/db`(AD)、`/slow-queries`(AD)、`/host`(AD)、`/api/tls/certificate`(A)、`/debug/pprof/`(AD，默认关) |
| SPA | `/`→`appHandler()`；`/api/*` 未注册→404；缺失 `assets/*`→404 |

**已下线（仅注释留档）**：`/api/routing/exchanges`、`/api/routing/summary`、`/api/secrets/local-key`、`/api/provider-setup/*`、trace 的 `scan` 动作。

### 4.5 配置来源

优先级：**env > YAML > 代码 seed**；另有 DB `app_settings`（部分热生效）。

- **YAML 顶级键**：`server` `monitor` `tls` `mcp` `auth` `database` `trace` `analysis` `router{model_discovery,selection}` `limits` `responses_server` `tools{web_search,mcp}` `secret_masking` `telemetry` `update_check` `chaos` `debug`。
- **已移除**：YAML `upstream`/`upstreams`（`Load()` 内 `rejectLegacyChannelConfig()` 报错，指向 Monitor）。
- **env**：`internal/config/config.go -> applyEnvOverrides()` 显式绑定 **70 个** `TRAJECTA_*`（非自动映射，新增键需手动登记）。
- **`app_settings` 10 键**：`routing.settings`、`analysis.queue`、`analysis.backfill`、`network.proxy`、`rates.alerts`、`plugins.channels`、`plugins.detectors`、`tls.certificate`、`channels.initialized`、`telemetry.install_id`。

### 4.6 后台任务

| 任务 | 位置 | 周期/参数 | 失败语义 |
|---|---|---|---|
| 解析 worker | `observeworker.Worker.Run()` | tick 250ms；fresh/backfill 间隔来自 `analysis.queue`；planner 30s、reclaim 60s | 重入队至 `parse_max_attempts`；running >5min 回收 |
| 重分析 worker | `reanalysis.Worker.Run()` | 5s tick，批量 5 | 同上 |
| finalize 队列 | `recorder.asyncFinalizer` | 2 worker / 深度 256 / 超时 30s | 满则内联，不丢录制 |
| 遮蔽审计队列 | `recorder.asyncMaskAuditWriter` | 1 worker / 1024 | 重试后放弃 |
| 遮蔽映射批量写 | `store/secret_mapping_store.go` | 批次延迟 | 队列累积 |
| 派生刷新 | `store.StartDerivedRefresh()` | `DerivedRefreshInterval` | 关闭前 Flush |
| cassette 对账 | `serve.go -> startTraceStoreBackgroundSync` | `trace.sync_interval`(30m) | warn |
| 遮蔽事件对账 | `startCredentialMaskEventReconciliation` | 5min | warn |
| 路由健康刷新 | `router.StartBackgroundRefresh()` | `router.model_discovery.refresh_interval`(10m) | 内部状态 |
| 实时采样/心跳 | `monitor/realtime.go` | `sampleInterval` / ping 25s | 断连即止 |

### 4.7 中间件与拦截点

| 层 | 位置 | 行为 |
|---|---|---|
| 安全头 | `httpsecurity.Common()` / `Monitor()` | proxy 不加 CSP；Monitor 加严格 CSP |
| Proxy 鉴权 | `handler.go -> serveEntrypointShortcuts()` → `auth.RequestAuthorized()` | 401 `invalid_api_key`（协议化） |
| Monitor 鉴权 | `monitorAuthRequired()` | cookie→Bearer；改状态强制同源；无 verifier→503 |
| Monitor 管理员 | `monitorAdminRequired()` | 非 admin→403 |
| 作用域 | `auth.ScopedVerifier(store, ScopeProxy\|ScopeMCP)` | 代理 token 不进 `/mcp` |
| 体积 | `maxRequestBodyBytes()` + `MaxBytesReader` | 超限不读 body |
| 限流 | `limit.Limiter.Acquire()` | 选择前（global/header）+ 选择后（channel/route_target/credential） |
| 同源 | `monitorRequestSameOrigin()` | 登录/登出/写操作 |
| 路径归一 | `normalizeClientEntrypoint()`、`pathClean()` | 防 `..`、统一别名 |

### 4.8 构建与 CI

`Taskfile.yml` 40+ 目标：`build:go`/`ui:build`/`build:all`、`test`/`test:race`/`check:quick`/`check:full`、`bench:core`/`bench:xir`/`bench:convert`/`bench:secretmask`、`generate:ent`/`generate:secretmask`、`verify:state-machines`、`atif:validate`、`docker:build*`、`deps:verify`。
CI（`ci.yml`）：compose 校验 → UI typecheck → UI lint → UI unit → Go build/test/race/lint。`live-smoke.yml`：手动/nightly。

---

## 5. 「方言冲突」审计

### 5.1 后端：6 类同类能力多套方案

| # | 能力 | A | B | 证据 | 代价 |
|---|---|---|---|---|---|
| 1 | 持久化 | raw SQL（`observability.go`/`overview.go`） | ent（**10 实体**） | `listPage()` 用 ent、紧邻 `Stats()` 用 raw；`channel_store.go` 全 ent | 同一请求两种范式；`txView()` 把 ent 塞进 raw `*sql.Tx` |
| 2 | 协议模型 | `pkg/llm` | `pkg/observe`、`pkg/xir` | 三者各自解析同一 SSE/JSON | 三套解释器 + Monitor 视图模型 |
| 3 | 协议转换 | `pkg/xir/convert`（默认） | `pkg/protocolconvert`（legacy） | `protocol_conversion_engine` | 两套代码同时维护 |
| 4 | 路由决策 | `internal/router` | `internal/routeplan`、`pkg/route` | `plan_engine: legacy\|route` | 三层词汇；`pkg/route` 默认不启用 |
| 5 | 上游目录 | `internal/upstream` | `pkg/upstream` | 同名包不同层 | 易改错层 |
| 6 | 探测 | `modelprobe` | `providerprobe`、`upstream/checker`、`channel/service` | 4 份最小请求；6 处 `*http.Client{Timeout:10s}` | 逻辑与超时各 4~6 份 |
| 7 | 迁移 | `appdbmigrate` | `migrate`、`legacymigrate` | CLI 上 `migrate`/`db migrate`/`upgrade` | 入口三套、语义易混 |

### 5.2 前端：9 类同类能力多套方案（本轮新增）

| # | 能力 | 方言 A | 方言 B | 方言 C | 证据 | 判定 |
|---|---|---|---|---|---|---|
| 1 | **格式化** | `lib/monitor.ts`（23 个 `format*`） | `routes/system/format.tsx`（**9 个，重复实现 `formatCount/Bytes/Rate/Ms/Percent`**） | `lib/sessionSteps.ts`（4 个空值包装） | 全仓 **39 个 `format*` 导出** | 同一语义 2~3 份；空值语义不同（`"0"` / `EMPTY` / `"-"`） |
| 2 | **URL 状态** | 裸 `useSearchParams`（**20 文件**） | `patterns/url-state.ts`（nuqs，3 文件） | `lib/monitor.ts -> setOrDeleteParam`（19 文件） | 同一 filter 两套读写 | 三套并存，官方注释已承认"two sources of truth" |
| 3 | **类型定义** | `lib/api/schemas.ts`（150 个 zod schema，1,279 行） | `lib/interfaces.ts`（纯 TS 投影） | `routes/plugins/types.ts` + `JSONPayload = any` | 4 处 | zod 只在 3 文件；大量 `any` 边界 |
| 4 | **弹层** | `ui/dialog` | `ui/alert-dialog` / `ui/sheet` / `patterns/confirm-dialog` | 5 个定制弹层（`PluginDetailDrawer`、`DetectorPluginDrawer`、`DetectorSandboxDialog`、`DetectorPluginConflictDialog`、`UpdateCheckDialog`） | 4 原语 + 5 定制 | 无统一 API |
| 5 | **表格** | `patterns/data-table`（`react-table`，2 页面） | `ui/table`（仅被 data-table 引用） | 3 处手写 `<table>`（`DetectorStatsSection`、`DetectorSandboxDialog`、`StepsStatsTable`） | — | 抽象未被采用 |
| 6 | **状态/空态** | `ui/states.tsx`（Loading/Empty/ErrorRegion） | `patterns/{empty-state,error-state,async-boundary}` | `ui/skeleton` + `patterns/skeleton` + `common/LoadingOverlay` | 5 层 | 新老两代并存 |
| 7 | **通知** | `patterns/notify.ts`（1 调用方） | 直接 `import { toast } from "sonner"`（**10 文件**） | `ui/sonner.tsx` Toaster | — | 双入口 |
| 8 | **表单** | 受控 `useState`（绝大多数） | `react-hook-form` + `ui/form.tsx`（**0 调用方**） | — | 依赖装了但没用 | **事实未使用** |
| 9 | **i18n** | `t()`（14 命名空间） | 硬编码中文（`routes/EventsPage.tsx:398-406`，8 条） | — | 唯一明显绕过点 | 局部违规 |

### 5.3 样式方言（量化）

| 项 | 数值 | 含义 |
|---|---|---|
| CSS 文件 | 4 个 / 898 行 | `tokens.css`(413) 提供 OKLCH 令牌，`tailwind.css`(278) 提供 utility 层，`base.css`(176) 基础样式，`fonts.css`(31) |
| 任意值 Tailwind | **278 处** `text-[11px]`/`w-[..px]` 等 | 令牌之外的临时尺寸 |
| 内联 `style={{}}` | 26 处 | 多为图表/timeline 计算样式（合理） |
| 直接 `var(--*)` | 39 个不同变量 | token 与 utility 混用 |
| **样式常量复制** | `const PANEL_HEAD` 出现在 **22 个文件**；`PANEL_BODY` 18、`SECTION_TITLE` 16、`PANEL` 9、`PANEL_TITLE` 7、`UPPER_LABEL` 5 | **最大一致性债**：同一面板样式抄了 20+ 遍 |
| `cn()` 使用 | 60 个文件 | 类名合并方式统一（正面） |
| 图标 | `lucide-react` 42 文件 | 唯一图标来源（正面） |

---

## 6. 前端组件分布概览

### 6.1 分层与规模

| 层 | 文件 | 行数 | 代表 | 复用状况 |
|---|---:|---:|---|---|
| `ui/` 原语 | 29 | 1,717 | Button/Input/Select/Dialog/Sheet/Table/Tabs/Command/Form | 23 个有调用方；**3 个零调用**（`avatar`、`form`、`scroll-area`） |
| `patterns/` 组合 | 25（21 tsx） | 2,856 | data-table(435)、display(400)、charts-impl(357)、stat-strip、tabbed-page、filter-bar、surface | 高频：`empty-state` 46、`badges` 43、`stat-strip` 20、`surface` 17；**零调用：`copy-button`** |
| `monitor/` 业务 | 23 | **7,499** | TraceConversation(1,464)、XirStructureMap(849)、RequestList(723)、StepsStatsTable(501)、TrajectoryTimeline(480) | 全部可达；多为 1~4 个调用方 |
| `common/` 遗留 | 2 | 49 | `ChartsImpl.tsx`(1 行 re-export 垫片)、`LoadingOverlay.tsx` | 垫片仅供 chunk 名 |

> 组件文件合计 **80 个 tsx**：ui 29 + patterns 21 + monitor 23 + common 2 + 顶层 5（`AppShell`/`CommandPalette`/`NavIcon`/`PrimaryNav`/`RealtimeProvider`）。patterns 另有 4 个 `.ts` 工具模块（`notify`/`surface`/`url-state`/`skeleton-scope`）。

### 6.2 复用度分布（调用方计数，已验证相对/绝对导入）

- **高频（>10）**：`empty-state` 46、`badges` 43、`stat-strip` 20、`surface` 17、`window-toggle` 9、`confirm-dialog` 8、`data-pagination` 8、`display` 8、`tabbed-page` 8、`switch-control` 7、`charts` 6。
- **单点（1~2）**：`refetch-indicator`、`markdown-block`、`skeleton`、`skeleton-scope`、`notify`、`async-boundary`、`charts-impl`、`data-table`、`github-mark`、`url-state`、`filter-bar`、`page-header`、`table`(ui)。
- **零调用（确认死代码）**：`ui/avatar.tsx`、`ui/form.tsx`、`ui/scroll-area.tsx`、`patterns/copy-button.tsx`、`hooks/useDebouncedValue.ts`。

> 验证方式：`for f in ...; do grep -rl "/$name\"" src | grep -v "components/<dir>/$name\."; done`，同时覆盖 `@/components/...` 与 `./X` 两类导入。**注意**：仅用 `components/monitor/X` 前缀匹配会把同目录 `./X` 误判为死代码（本项目实测有 4 个组件因此被误报），本文档已用双模式复核。

### 6.3 大组件榜（>300 行，frontend）

`TraceConversation` 1,464 / `XirStructureMap` 849 / `RequestList` 723 / `PrimaryNav` 673 / `StepsStatsTable` 501 / `TrajectoryTimeline` 480 / `data-table` 435 / `display` 400 / `TrajectoryLedger` 389 / `ResourceTree` 388 / `CredentialMasks` 362。
页面级：`TraceDetailPage` 2,992 / `ChannelsPage` 2,007 / `ChannelDetailPage` 1,892。

### 6.4 「各自为政」的 4 个信号

1. `monitor/` 占组件总行数 **62%**，业务组件同时承担展示、派生计算与交互（`TraceConversation` 一个文件做了分段、统计、锚点、搜索）。
2. 7 个 pattern 只有单一调用方 → 抽象层存在但**未被复用**；`ui/table` 与 `ui/form` 甚至零外部使用。
3. 同一视觉元素有 2~3 套实现（状态块、通知、骨架、面板样式常量）。
4. `routes/system/format.tsx` 与 `lib/monitor.ts` 各自实现一遍数字格式化 —— 说明**页面级"自给自足"倾向**强于共享层。

---

## 7. 供后续文档引用的关键结论

1. **单进程双监听**：proxy（数据面）与 Monitor（管理面）共享同一 `store`/`router`/`detector` 实例，因此 Monitor 写操作可原子影响热路径（`router.ReloadWithCommit`）。
2. **cassette 是详情与回放的事实源**，DB 只是索引与派生；`trace_observations` 不存节点树（按需重解析）。
3. **两套凭据**：自研 JWT（Monitor 会话）+ 不透明 API token（SDK/代理），作用域隔离在 `auth.ScopedVerifier`。
4. **配置三条路径**：YAML(需重启) → env(需重启) → `app_settings`(部分热生效，原子快照/每请求读取)。
5. **混用最重的四处**：持久层（raw SQL vs ent）、协议层（llm/observe/xir）、路由层（router/routeplan/route）、探测层（4 份最小请求）。
6. **前端最重的三处**：格式化（3 套 / 39 个函数）、URL 状态（3 套）、样式常量复制（`PANEL_HEAD` ×22）。
7. **仓库卫生**：`.worktrees/` 2.1 GB 未 gitignore；`internal/monitor/ui/dist` 2.7 MB 被 git 跟踪；`ent/` 生成代码 140k 行。
8. **文档-实现缺口**：`AGENTS.md` 承诺的容量/保留配置（`trace.response_body_limit_bytes`、`trace.retention_days`、`trace.min_free_bytes`）在代码与 `config/config.yaml` 中**完全不存在**（`config.Trace` 仅 `output_dir`/`minimal_cassette`/`sync_interval`）。
