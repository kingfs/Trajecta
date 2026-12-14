# 04 核心业务执行链路

> 每条链路按 `[触发] → [UI/Hook] → [路由/中间件] → [Service] → [存储/三方] → [异步副作用] → [返回与状态更新]` 展开。
> 每条末尾单列 **数据结构转换节点** 与 **模块间隐性耦合点**（改 A 会意外影响 B 的地方）。
> 实线=同步，虚线=异步/后台。
> **路径约定**：前端路径省略 `web/monitor-ui/` 前缀（例如 `src/lib/api.ts` = `web/monitor-ui/src/lib/api.ts`）；后端路径相对仓库根。

---

## 链路 1：LLM 代理转发主链路（`POST /v1/chat/completions`）

**触发**：SDK/CLI 直连代理端口（**无前端参与**，Monitor 不在这条链路上）。

```mermaid
sequenceDiagram
    autonumber
    participant SDK as SDK/客户端
    participant H as proxy.Handler
    participant L as limit.Limiter
    participant R as router.Router
    participant T as gateway.RequestTransform
    participant SM as detector.Masker → secretmask.Vault
    participant REC as recorder.Recorder
    participant UP as 上游 Provider
    participant GW as gateway.ResponsePipeline
    participant ST as store.Store

    SDK->>H: POST /v1/chat/completions (Bearer)
    H->>H: normalizeClientEntrypoint → healthz → MaxBytesReader
    H->>H: serveEntrypointShortcuts → auth.RequestAuthorized
    H->>H: readAndNormalizeRequestBody（注入 stream_options.include_usage）
    H->>L: acquirePreSelectionLimit（global/header）
    L-->>H: lease 或 429
    loop 重试轮（30s 预算）
        H->>R: SelectWithBody(req, body)
        R-->>H: Selection{Target,Score,Candidates,Decision}
        H->>L: postSelectionLimitDecision + Acquire
        H->>H: Gemini 路径模型重写（如适用）
        H->>T: Apply(body) — alias → record → 转换 → 遮蔽 → wire
        T->>SM: Mask()/MaskWithProtocol()（gateway.Masker；生产为 internal/detector.Masker，内部调 Vault.MaskCandidates）
        T-->>H: {RecordBody, Body.Wire, PathOverride, MaskEvents}
        H->>REC: PrepareLogFileWithOptionsAndBody(recordBody)
        REC-->>H: LogInfo{File, Header, Events}
        H->>UP: sendUpstreamRequestWithPath(wireBody)
        alt 可重试状态(404/402/429/5xx)
            UP-->>H: 错误响应
            H->>R: Complete(Success:false) / ProbeAfterRetry
            H->>REC: closeLogFile（保留半成品）
        else 2xx
            UP-->>H: 响应（可能 SSE）
            H->>H: conversion.convertResponseBody（若转换过）
            H->>GW: NewResponsePipeline{Upstream,Vault,File,Usage,Events}
            GW-->>SDK: io.Copy + 逐次 flush（还原假值 + tee 落盘）
            H->>REC: SubmitLogFile → 异步 finalize
            H->>R: Complete(Success, Status, Duration, TTFT)
        end
    end
    H-->>SDK: 响应体 / 协议化错误
```

### 逐步

| 步 | 位置 | 行为 |
|---|---|---|
| 1 | `proxy/entrypoints.go -> normalizeClientEntrypoint()` | `/responses`、`/anthropic/*` 等别名归一，同步改 `RequestURI` |
| 2 | `proxy/handler.go -> ServeHTTP()` | `/healthz` 短路；`maxRequestBodyBytes()` + `MaxBytesReader`（超限不读 body） |
| 3 | `serveEntrypointShortcuts()` | 鉴权 → `/v1/models/{id}` → Ollama `/api/show` → `/v1/models` 聚合 |
| 4 | `rejectWhenNoUpstreamTargets()` | 零目标立刻失败（仍写 cassette） |
| 5 | `readAndNormalizeRequestBody()` | 读全量 + 注入 `include_usage`（`gateway.InjectStreamOptions`），后续复用同一份字节 |
| 6 | `serveLocalResponsesWhenChosen()` | 仅 `/v1/responses`（见链路 2） |
| 7 | `acquirePreSelectionLimit()` | 选择前限流（global/header） |
| 8 | `NewInstrumentedResponseWriter()` | 记录状态码/字节/TTFT |
| 9 | `SelectWithBody()` / `SelectWithExclusion()` | 首次全量，重试排除已试；`roundCandidateCount` 快照 |
| 10 | `postSelectionLimitDecision()` + `Acquire()` | 选择后限流；lease 每次尝试前释放重取 |
| 11 | Gemini 路径重写 | `gateway.RewriteModelPath()`，克隆 `r` 避免污染后续尝试 |
| 12 | `RequestTransform.Apply()` | 固定顺序 alias→record→convert→mask→wire |
| 13 | 转换失败分支 | `router.Release()` 不记健康、不烧预算、只试本轮剩余 |
| 14 | `recorder.PrepareLogFileWithOptionsAndBody()` | `<out>/<host>/<model>/YYYY/MM/DD/*.http` record-first |
| 15 | `chaos.Evaluate()` | delay 或注入错误（仍落 cassette） |
| 16 | `sendUpstreamRequestWithPath()` | `BuildURL(ForProtocol)` → `netproxy.WithResolver` → 端到端头 → `ApplyAuthHeaders` → `ApplyOpenCodeHeaders` → `Accept-Encoding: identity` |
| 17 | `isRetryableStatus()` | 404/402/429/5xx；`invalidEncryptedContent()` 特判直接返回 |
| 18 | `writeUpstreamResponse()` | 响应头落盘 → Pipeline（Restorer 在 Sniffer 之下）→ 逐次 flush → `secret.restored` |
| 19 | `SubmitLogFile()` | 投递 finalize 队列（2/256），满则内联 |
| 20 | `router.Complete()` | EWMA/健康/inflight/sticky 统计 |
| 21 | `reportExhaustedUpstreams()` | 新建 cassette 记录最终失败 |

### 数据格式转换

| # | 位置 | 从 | 到 |
|---|---|---|---|
| C1 | `internal/router/router.go:2890 -> extractRequestFeatures()`（经 `xir.ParseEnvelope`） | 原始 JSON | `RequestFeatures` |
| C2 | `RequestTransform.Apply()` | 客户端 JSON | 别名后 JSON（`xir.RewriteModel` 无重编码） |
| C3 | 同上 | 别名后 JSON | 目标协议 JSON |
| C4 | 同上 | 转换后 JSON | 遮蔽后 JSON（等长） |
| C5 | `recorder.PrepareLogFile...()` | `LogInfo` | 磁盘原始 HTTP 字节 |
| C6 | `ResponsePipeline` | 上游字节流 | 客户端流 + cassette 流 + `llm.Usage` |
| C7 | `writeUpstreamResponse()` | `llm` 事件 | prelude `events` 数组 |

### 状态变更

`Target.inflight`（+1/-1）、健康状态与 EWMA、sticky 绑定（hit/spill/hold/break/rebalance/bind）、限流计数、cassette 文件、`logs`+`credential_mask_audits`+`parse_jobs`（异步）。

### ⚠ 模块间隐性耦合

1. **`gateway.RequestTransform` 的顺序**：把遮蔽放到转换前，会让被转换丢弃的字段也进审计；放到转换后，则遮蔽按上游协议执行。改动顺序会同时影响 cassette 字节、审计行与上游收到的内容。
2. **`recordBody` 与 `Body.WireBytes()` 不可合并**：合并后 cassette 会记录假值（`AGENTS.md` 明令）。
3. **`ResponsePipeline` 的层序**：Restorer 若包在 Sniffer 外层，cassette 会写假值且 usage 统计基于假字节。
4. **限流 lease 生命周期**：一个请求一个 lease；若改成每尝试一个，会占满并发槽（代码注释记录过该历史 bug）。

---

## 链路 2：`/v1/responses` 本地运行时

**触发**：SDK 调用 `/v1/responses`，且策略判定走本地 runtime。

```mermaid
sequenceDiagram
    autonumber
    participant C as 客户端
    participant H as proxy.Handler
    participant RP as routeplan.DecideResponses
    participant RA as router
    participant API as responses/httpapi.Handler
    participant RT as responses/runtime.Runtime
    participant AD as responsesChatCompletionsAdapter
    participant UP as 上游 chat/completions
    participant ST as store

    C->>H: POST /v1/responses
    H->>H: localResponsesPath(path)?
    H->>H: responsesRoutingDecision()
    H->>RA: HasSelectableNativeResponsesCandidateWithBody / HasNativeResponsesTargetWithBody
    H->>RP: DecideResponses{strategy,nativeAvailable,nativePresent,localAvailable}
    RP-->>H: UseLocal / RejectReason
    alt useLocal
        H->>H: prepareLocalResponsesEntryRecording（entry cassette）
        H->>API: ServeHTTP（懒构建）
        API->>API: normalizeCodexCompatRequest / auditAccepted / execution_event
        API->>RT: Create(req) 或 CreateStream()
        RT->>RT: applyAutoCompact → chatCompletionRequestWithHostedTools
        RT->>AD: ChatCompletion / ChatCompletionStream
        AD->>RA: SelectWithBody（内部 chat 请求）
        AD->>AD: 别名重写 → 遮蔽 → PrepareLogFile（child cassette）
        AD->>UP: POST /v1/chat/completions
        UP-->>AD: chat JSON / SSE
        AD->>AD: chatclient.AggregateChatCompletionStreamWithCallback
        AD-->>RT: ChatCompletionResponse
        RT->>ST: store.Put(resp, req, inputItems, output)
        RT-->>API: protocol.Response
        API-->>C: JSON 或 Responses SSE
    else native
        H->>H: router.WithNativeResponsesPathRequirement(r)
        Note over H: 回到链路 1，且重试仍要求原生 Responses 目标
    else 拒绝
        H->>H: selectionFailureStatus → writeProxyError
    end
```

### 逐步

| 步 | 位置 | 行为 |
|---|---|---|
| 1 | `localResponsesPath()` / `localResponsesTargetPath()` | 判定路径归属 |
| 2 | `responsesRoutingDecision()` | 读 `app_settings.routing.settings.responses_strategy` |
| 3 | `routeplan.DecideResponses()` | **唯一决策点**，Inspector 与热路径共用 |
| 4 | `decorateWithHealthHint()` | 熔断拒绝改写为"瞬时不可用 + retry after" |
| 5 | `serveLocalResponsesWithBody()` → `prepareLocalResponsesEntryRecording()` | 为**入口交换**建 cassette（`exchange_kind=entry`） |
| 6 | `localResponsesHandler()` | runtime 懒构建，失败只影响当次 |
| 7 | `httpapi.Handler.ServeHTTP()` | `/v1/responses`、`/compact`、子资源 |
| 8 | `normalizeCodexCompatRequest()` | 补 hosted tools / 默认 tool_choice 并记录注入类型 |
| 9 | `auditAccepted()` | 写 `request_audits` + `execution_events(response.request/accepted)` |
| 10 | `runtime.Create()` | 默认模型 → 续接历史 → `ContextBudgetForModel` → `applyAutoCompact` → hosted tool 校验 → chat 请求 → `createWithToolLoop()` |
| 11 | `createWithToolLoop()` | 模型要工具且本地可执行（web_search/mcp/function）→ 执行 → 回灌下一轮 |
| 12 | `chatCompletionOnce()` | **再次进 router**；别名；遮蔽；child cassette；`buildResponsesServerChatRequest()` |
| 13 | `chatclient.AggregateChatCompletionStreamWithCallback()` | chat SSE → `ChatCompletionResponse`（tool_calls 增量、usage、finish_reason） |
| 14 | `runtime.store.Put()` | `responses` + `response_items` |
| 15 | `serveResponseStream()` | Responses SSE 事件序列（created → output_item.added → output_text.delta → completed） |

### 数据格式转换

`Responses JSON → CreateResponseRequest` → `ChatCompletionRequest（角色/工具映射）` → `chat JSON` → `chat SSE 帧` → `ChatCompletionResponse` → `OutputItem[]` → `Responses JSON/SSE`；审计侧 `protocol.Response → request_audits/execution_events`。

### 状态变更

`responses.status`：`queued → in_progress → completed/failed`；`execution_events` 追加；`upstream_exchanges`（child，含 `cassette_path`、`exchange_kind=model`、`exchange_role=primary_model_call\|tool_followup_model_call\|compact_model_call`、`sequence_index`）；`tool_call_audits`；路由目标健康与 sticky（内部调用同样影响）。

### ⚠ 模块间隐性耦合

1. **`routeplan.DecideResponses()` 是 Inspector 与热路径的共享决策**：改它会让 Monitor 的 dry-run 与真实请求同时变化——这是刻意的，但改错时两边一起错。
2. **只有入口一次限流**：`acquirePreSelectionLimit`/`postSelectionLimitDecision` 在 proxy 层执行；`responses_server.go` 的内部 chat 调用**不再经过 limiter**（已核实无 limiter 引用）。调小 `limits.max_concurrent` 只压入口，不压内部编排。
3. **entry cassette 与 child cassette 是两条记录**：`upstream_exchanges.trace_id` 关联二者；改动 `PrepareOptions` 字段会同时影响两种记录的索引列。
4. **`applyAutoCompact` 改写历史**：压缩阈值（`compact_history_item_threshold`）影响 prompt 内容，进而影响上游计费与 sticky 成本估算。

---

## 链路 3：录制 → 索引 → 解析 → 派生（异步）

**触发**：任一成功/失败的代理交换完成后。

```mermaid
sequenceDiagram
    autonumber
    participant H as proxy.Handler
    participant REC as recorder.Recorder
    participant FQ as asyncFinalizer
    participant FK as finalize worker
    participant RF as pkg/recordfile
    participant ST as store.Store
    participant AQ as asyncMaskAuditWriter
    participant PW as observeworker.Worker
    participant XO as xirobserve / pkg/observe
    participant DR as derived refresh

    H->>REC: SubmitLogFile(info)
    REC->>FQ: submit（满则内联 UpdateLogFile）
    FQ-->>FK: channel 投递
    FK->>RF: BuildEvents + ApplyRoutingDetailFromEvents
    FK->>RF: MarshalPrelude(header, events)
    FK->>FK: prependPrelude（临时文件 + rename）
    FK->>ST: ExtractGroupingInfoFromRequestHeaders(requestHead)
    FK->>ST: UpsertLogWithGroupingAndTraceID(path, header, grouping)
    ST-->>FK: traceID
    FK->>AQ: writeCredentialMaskAudit(traceID, info) [仅当有遮蔽]
    FK->>ST: EnqueueParseJob(traceID)
    Note over ST: parse_jobs(priority=fresh)
    PW->>ST: ClaimParseJobs(batch)（双车道）
    PW->>PW: processJob → 读 cassette
    PW->>XO: 解析（parser_engine=xir|observe）
    XO-->>PW: Observation IR + findings + resources + project
    PW->>ST: 写 trace_observations / trace_findings / resources / trace_resources / trace_projects / session_projects
    PW->>ST: MarkParseJobDone
    ST-->>DR: notifyChange(ChangeTraffic)
    DR->>ST: 重建 session_summaries（延迟队列）
```

### 逐步

| 步 | 位置 | 行为 |
|---|---|---|
| 1 | `SubmitLogFile()` | worker 未启动/关闭/队列满 → **内联** `UpdateLogFile()` |
| 2 | `recordfile.BuildEvents()` | header 布局/usage → 基础事件 |
| 3 | `ApplyRoutingDetailFromEvents()` | `routing.*` 聚合回 meta（写路径与 `Sync` 重索引一致） |
| 4 | `minimalCassetteHeader()` | `minimal_cassette=true` 时裁事件 |
| 5 | `MarshalPrelude()` | `# trajecta/v3` + `# meta: {...}` |
| 6 | `prependPrelude()` | 流式写临时文件 + rename（不进内存） |
| 7 | `ExtractGroupingInfoFromRequestHeaders()` | 解出 session/window/client_request 等分组键 |
| 8 | `UpsertLogWithGroupingAndTraceID()` | 写 `logs` 并返回 **trace_id（诞生点）** |
| 9 | `writeCredentialMaskAudit()` | 补 `trace_id`/`detected_at`，投审计队列 |
| 10 | `EnqueueParseJob()` | 写 `parse_jobs(fresh)`；失败只 warn |
| 11 | `observeworker.Run()` | 250ms tick；按 `analysis.queue` 跑 fresh/backfill；30s planner、60s reclaim |
| 12 | `runLane()` → `processJob()` | claim → 解析 → 持久化 → 完成；失败按 `parse_max_attempts` 重入队 |
| 13 | `xirobserve` / `pkg/observe` | 按 `analysis.parser_engine`；XIR 对 entry exchange 回退 observe |
| 14 | 持久化 | observation / findings / resources / trace_resources / projects |
| 15 | `StartDerivedRefresh()` | 延迟重建 `session_summaries`；关闭前 Flush |

### 数据格式转换

`LogInfo` → prelude 文本 → V3 cassette 字节 → `RecordHeader` → `logs` **57 列**（DDL 55 + `request_audit_id`/`response_id` 运行时补列）；cassette → `pkg/xir.Exchange` → Observation IR → `summary_json` + findings 行；工具参数 → `resources.value/value_hash`；`logs` 聚合 → `session_summaries`。

### 状态变更

`parse_jobs.status`（queued→running→done/failed，failed 写 `system_events`）、`trace_observations` upsert、`trace_findings` 唯一键覆盖、`resources` 去重复用、`session_summaries` 异步重建。

### ⚠ 模块间隐性耦合

1. **`logs.path` 是主键**：`trajecta layout apply` 改文件路径必须同步改 `logs.path` 与 `upstream_exchanges.cassette_path`，否则整条链断（详情 404、回放找不到）。
2. **`ApplyRoutingDetailFromEvents` 同时服务写入与重索引**：改事件名会同时影响实时写入的 `logs` 列与 `Sync` 补索引的结果。
3. **prelude 是签名契约**：`recordfile` 变更必须同时改 recorder、monitor、replay（AGENTS 明令）。
4. **`minimal_cassette` 清空 usage/timing**：详情页依赖 `fillHeaderFromIndex()` 从 `logs` 回填，改开关会让页面显示 0。

---

## 链路 4：Monitor 登录与会话鉴权（含前端）

**触发**：浏览器打开 Console，未授权时渲染 `AuthScreen`。

```mermaid
sequenceDiagram
    autonumber
    participant U as 用户
    participant App as App.tsx(AuthScreen)
    participant Auth as lib/auth.tsx
    participant API as lib/api.ts
    participant M as monitor.Server
    participant AS as auth.Store
    participant J as auth.JWTManager
    participant SV as auth.SessionVerifier

    U->>App: 输入用户名/密码
    App->>Auth: login(username,password)
    Auth->>API: loginMonitor() → POST /api/auth/login
    API->>M: fetch (same-origin)
    M->>M: monitorRequestSameOrigin / body limit / LoginThrottle
    M->>AS: AuthenticatePassword
    AS-->>M: Principal{UserID,Username,Role,Scope}
    M->>J: IssueToken(principal)（含 pwd 指纹）
    J-->>M: token
    M-->>API: Set-Cookie(HttpOnly,SameSite=Lax,Secure) + {ok:true}
    API-->>Auth: 成功
    Auth->>Auth: resolve() → /api/auth/status → (required?) /api/auth/check → /me
    Auth-->>App: authorized=true, user
    Note over U,SV: 之后每个 /api/* 请求
    App->>API: useJSON(...)（credentials: same-origin）
    API->>M: GET /api/traces (Cookie)
    M->>M: monitorAuthRequired：cookie → Bearer
    M->>SV: VerifyRequest → VerifyToken
    SV->>J: 验签 + exp/nbf/iss/aud
    SV->>AS: SessionState(userID)
    AS-->>SV: {Enabled,Role,PasswordFingerprint}
    SV->>SV: 常量时间比较指纹；角色取 DB
    SV-->>M: Principal → context
    M->>M: monitorAdminRequired（管理端点）→ role==admin?
    M-->>API: JSON
    API->>API: zod schema 校验（useJSON）
    API-->>App: 数据 → 渲染
```

### 逐步

| 步 | 位置 | 行为 |
|---|---|---|
| 1 | `App.tsx` | `auth.loading` → 骨架；`required && !authorized` → `AuthScreen` |
| 2 | `lib/auth.tsx -> login()` | 永不 reject；失败作为状态渲染 |
| 3 | `lib/api.ts -> loginMonitor()` | `credentials: "same-origin"`（`requestJSON` 内） |
| 4 | `monitor/server_auth.go -> authLoginAPIHandler()` | 仅 POST；`no-store`；同源；`loginBodyLimit` |
| 5 | `newLoginThrottle()` | `(remote, username)` 计数；超限 429 + `Retry-After` |
| 6 | `authStore.AuthenticatePassword()` | bcrypt；禁用/不存在同样报"用户名或密码错误" |
| 7 | `JWTManager.IssueToken()` | HS256；claims 含 `uid/username/role/scope/pwd` |
| 8 | cookie | HttpOnly/SameSite=Lax/Secure/MaxAge=session_ttl |
| 9 | `monitorAuthRequired()` | 无 verifier→503；cookie→Bearer；非 GET 强制同源 |
| 10 | `SessionVerifier.VerifyToken()` | 每请求读 `SessionState`；删/禁/改密/空指纹→拒绝 |
| 11 | `monitorAdminRequired()` | 非 admin→403 |
| 12 | `useJSON()` | zod 校验响应；失败进入错误态（`retry:false`） |
| 13 | `requestJSON()` | 401 时派发 `trajecta:unauthorized`（全局登出）；`UNAUTHORIZED_SILENT_PATHS` 排除 `authLogin/authStatus/authCheck` 三条握手路径 |

### 数据格式转换

明文口令 → bcrypt hash → `passwordFingerprint = sha256(hash)`（进 JWT）；`Principal` → JWT claims → base64url；Cookie → `Authorization: Bearer`；`Principal` → context value。

### 状态变更

登录限流计数、`users.last_login_at`、浏览器 cookie、会话有效性（改密/禁用在下一次请求生效）。

### ⚠ 模块间隐性耦合

1. **`pwd` 指纹把 JWT 与用户表绑定**：改口令存储方式（例如换 hash 算法）会让**所有现存会话立即失效**。
2. **`lib/api.ts` 的 401 事件是全局登出开关**：任何 handler 返回 401 都会把用户踢出，包括权限不足被误写成 401 的场景。
3. **`monitorAuthRequired` 与 `ScopedVerifier` 叠加**：Monitor 用 unscoped verifier、`/mcp` 用 `ScopeMCP`、proxy 用 `ScopeProxy`；给 token 加 scope 会同时改变三个面。
4. **无认证部署的 `local` 伪用户**：`role=local` 被 `canOpenSystemPage()` 视同 admin；引入新角色需同步改前端过滤。

---

## 链路 5：渠道配置写入 → 路由热发布（含前端）

**触发**：Monitor 修改渠道（名称/启用/模型/探测建议）。

```mermaid
sequenceDiagram
    autonumber
    participant UI as ChannelDetailPage
    participant Mut as lib/mutations.ts
    participant API as lib/api.ts
    participant M as monitor
    participant CT as store.ConfigurationTransaction
    participant CS as channel.Service
    participant R as router.Router
    participant PUB as 运行时快照

    UI->>Mut: patchJSON/putJSON（保存）
    Mut->>API: PATCH /api/channels/{id}
    API->>M: fetch(credentials:same-origin)
    M->>M: monitorAdminRequired
    M->>M: configurationAPIHandler（非 GET → 事务）
    M->>CT: ConfigurationTransaction(ctx, apply)
    CT->>CT: configMu.Lock / upstreamMu.Lock / BeginTx
    CT->>CT: txView(tx)（raw SQL + ent 同事务）
    CT->>CS: svc.WithStore(tx)
    CS->>CS: 写 channel_configs / channel_models
    CS->>CS: MarkConfigurationInitialized()（channels.initialized）
    CS->>CS: RuntimeTargets() 编译为目标
    CS-->>CT: targets
    CT->>R: ReloadWithCommit(targets, commit)
    R->>R: 构建新 Target + inheritRuntimeState
    R->>CT: commit() → tx.Commit()
    CT-->>M: 提交成功
    R->>PUB: 原子替换快照（新请求生效）
    M-->>API: 响应
    API-->>Mut: 成功
    Mut->>Mut: 失效相关 queryKey（含 /api/channels、/api/upstreams、/api/model-square）
```

### 逐步

| 步 | 位置 | 行为 |
|---|---|---|
| 1 | `configurationAPIHandler()` | GET/HEAD/`/validate` **不进事务**；其余进 |
| 2 | `ConfigurationTransaction()` | 两级锁（`configMu`+`upstreamMu`）→ `BeginTx`；禁嵌套 |
| 3 | `txView(tx)` | 事务内 Store：raw SQL 走 `rebindingDB{tx}`，ent 挂同一 tx |
| 4 | `svc.WithStore(tx)` | 渠道服务在事务视图上操作 |
| 5 | handler 写库 | 渠道字段（密文 key/headers/proxy）与模型行 |
| 6 | 失败判定 | `status>=400` → `rejected` 回滚；**例外**：`/probe` 的 502 仍提交（保留诊断，不改路由） |
| 7 | `MarkConfigurationInitialized()` | 首次管理写落 `channels.initialized` |
| 8 | `RuntimeTargets()` | DB 渠道 → `config.UpstreamTargetConfig` |
| 9 | `ReloadWithCommit()` | 新 Target 列表 + `inheritRuntimeState()`（不复制 inflight） |
| 10 | `commit()` | **先提交事务再发布快照** |
| 11 | 快照发布 | 原子替换；并发选择器继续用旧快照直到下次获取 |
| 12 | 前端 | `lib/mutations.ts` 成功后按 queryKey 失效（含跨域 key） |

### 数据格式转换

HTTP JSON → `channel_configs` 行（三个 JSON 文本列）；明文 key → `api_key_ciphertext` + `api_key_hint`；`channel_configs`+`channel_models` → `UpstreamTargetConfig` → `router.Target`（含 `modelToTargets` 索引）；`proxy_json` → `netproxy.Resolver`。

### 状态变更

DB 配置（全有或全无）、`channels.initialized`、路由目标集合（原子替换，旧目标 inflight 不迁移）、健康状态继承、`notifyChange` → WS 失效。

### ⚠ 模块间隐性耦合

1. **写库与路由发布不是一个事务**：`ReloadWithCommit` 在 commit 成功后发布；若发布前进程崩溃，DB 已改而内存仍是旧配置（重启自愈）。
2. **`inheritRuntimeState()` 的字段清单**决定"改配置是否会重置健康"；把某字段加进去/拿出来会改变线上故障转移行为。
3. **`ConfigurationTransaction` 是全局串行锁**：模型批量导入/大 probe 会阻塞所有管理写（包括另一个操作员保存渠道）。
4. **探测建议写库走同一事务**：`provider-probe` 的"应用建议"与手工编辑共享锁与回滚语义。

---

## 链路 6：列表与详情读取（前端状态机 + cassette 重解析）

**触发**：用户打开 `/traces` 或某个 trace 详情。

```mermaid
sequenceDiagram
    autonumber
    participant U as 用户
    participant P as TrafficPage/TraceDetailPage
    participant URL as URL 状态(3 套方言)
    participant Q as useJSON/TanStack Query
    participant API as Monitor API
    participant ST as store
    participant FS as cassette 文件
    participant PR as ParseLogFile
    participant AU as audit.Inspector
    participant WS as RealtimeProvider

    U->>P: 打开 /traces?window=7d&tab=requests
    P->>URL: 解析 window/tab/q/page（useSearchParams + setOrDeleteParam）
    P->>Q: useJSON("/api/traces?page&page_size&q&window", [deps], {schema})
    Q->>API: GET /api/traces
    API->>ST: ListPage(page,pageSize,filter)（ent Count + Offset/Limit）
    API->>ST: Stats(filter)（raw SQL 聚合，单键缓存）
    API->>ST: ListChildExchangesForEntries(items)
    API->>ST: CountFindingsByTraceIDs / CountCredentialMaskAuditsByTraceIDs
    API->>FS: attachTracePreviews（≤200 次随机读，8 worker/2s）
    API-->>Q: JSON（zod 校验）
    Q-->>P: data
    P-->>U: 列表渲染
    WS-->>Q: /api/traces 变更 → 失效重取
    U->>P: 点击某行 → /traces/:id
    P->>Q: useJSON("/api/traces/{id}")
    API->>ST: loadTrace(id) → LogEntry + absPath
    API->>FS: os.ReadFile(absPath)
    API->>PR: ParseLogFile(content)
    API->>ST: GetTraceProject / traceResponsesAuditReference / ListChildExchangesForEntries
    API-->>Q: detailResponse
    U->>P: 切到 audit tab
    P->>Q: GET /api/traces/{id}/findings（audit tab 用 findings + detail.audit，无 xir 请求）
    API->>FS: 再读一次 + 构造 XIR
    API->>AU: 审计投影 + detections
    API-->>Q: 结构视图
```

### 逐步

| 步 | 位置 | 行为 |
|---|---|---|
| 1 | `TrafficPage.tsx` | `window` 存 URL；默认值写成"缺省参数" |
| 2 | `RequestsPanel.tsx` | 表单式过滤（`applyFilters` 提交才写 URL），非逐键请求 |
| 3 | `useJSON()` | key 数组决定重取；`schema` 决定 zod 校验；`retry:false` |
| 4 | `listAPIHandler()` | 分页 + `Stats()` + 子交换批量 + 审计计数批量 |
| 5 | `attachTracePreviews()` | 进程级 8 槽、单缓冲 4 MiB、2s 预算，超时行无预览 |
| 6 | `traceAPIHandlerWithSuppression()` | 拆子路径：`raw/observation/xir/trajectory/session-steps/findings/…` |
| 7 | `loadTrace()` | `logs` → 绝对路径；文件缺失 404 |
| 8 | `handleTraceDetail()` | `os.ReadFile` → `ParseLogFile` → `detailResponse` |
| 9 | `fillHeaderFromIndex()` | minimal cassette 时用索引补 timing/usage |
| 10 | 关联查询 | 项目、上游健康、Responses 审计引用、子交换 |
| 11 | `handleTraceObservation()` | **总是先现场重解析**（`reparseTraceWithConfiguredEngine`），再用 `GetObservationSummary()` 覆盖摘要字段；全程不写库 |
| 12 | `handleTraceXIR()` | `internal/audit.Inspector`，detections 省略匹配值 |
| 13 | `handleTraceSessionSteps()` | `sessionsteps.Build()`（4s/4 并发/可删缓存） |
| 14 | WS 失效 | 根路径前缀匹配 → 重取 |

### 数据格式转换

`.http` 字节 → `ParsedPrelude` + `ParseLogFile` 协议视图 → `ChatMessages/AIBlocks/ToolCalls`；cassette → Observation IR（按需）；cassette → XIR + 审计节点；`logs` 行 → `detailResponse.Header` 补齐；后端 JSON → zod schema → 组件 props。

### 状态变更

**无 DB 写**（详情/观察/审计全只读）；写 `{{output_dir}}/session-steps-cache/`（可删）；WS 触发前端缓存失效。

### ⚠ 模块间隐性耦合

1. **详情页一次加载并发 6 个请求**（detail / raw / observation / findings / resources / performance），其中 **4 个**（detail / raw / observation / findings）会整文件读 cassette（`findings` 经 `xirFindings → Inspector.InspectFile`；`resources`/`performance` 只读索引行）；9 个 tab 复用这些结果，**没有 xir tab、也没有 `/xir` 请求**。切换 tab 不重新请求（Query 缓存），但任一请求命中缓存失效后会重读；文件大小无上限（见 05 P-01）。
2. **`Stats()` 走 raw SQL 而 `ListPage()` 走 ent**：两者对同一 filter 的谓词构造必须保持等价，否则总数与列表会不一致（`log_status_alias_test.go` 等守护）。
3. **`attachTracePreviews` 与详情解析是两套读取实现**：预览有 4 MiB 上限，详情没有；改其中一套不会同步。
4. **WS 失效靠 topic 前缀表**：新增端点若前缀未登记，页面不会自动刷新（前端会静默显示旧数据）；`/{id}` 详情被 `REALTIME_SNAPSHOT_ROOTS` 规则显式排除，这是设计而非遗漏。
5. **URL 两套机制 + 一个写辅助**：同一 filter 可能同时被 `useSearchParams` 与 nuqs 读写（`setOrDeleteParam` 只是前者的写辅助）；改动其一会导致「刷新后筛选丢失」。

---

## 链路 7：Export / Import bundle

**触发**：运维执行 `trajecta export` / `trajecta import`（**必须停 serve**）。

```mermaid
sequenceDiagram
    autonumber
    participant CLI as trajecta CLI
    participant TR as transfer
    participant ST as store
    participant FS as 文件系统
    participant PEER as 目标部署

    CLI->>TR: Export(ctx, st, outputDir, opts)
    TR->>TR: normalizeWindow / checkOutPath
    TR->>ST: TransferReadTx → collectPrepass（表计数 + cassette 引用）
    TR->>TR: 生成 manifest.json
    TR->>FS: file → encryptedWriter(scrypt+AES-GCM) → gzip → tar，逐表写 db/<table>.jsonl
    TR->>FS: cassettes/*.http（可选孤儿）
    TR-->>CLI: {bundle, password, counts}
    Note over CLI,PEER: 传输后
    PEER->>TR: Import(ctx, st, outputDir, opts)
    TR->>TR: 解密 → gunzip → 读 tar 流
    TR->>ST: ConfigurationTransaction（全程持锁）
    TR->>ST: dispatchTable（按 tableExportOrder）
    TR->>ST: 渠道按 (base_url, plaintext key) 合并
    TR->>ST: logs / upstream_exchanges（保留 trace_id）
    TR->>FS: cassettes 落盘 + mtime 还原
    TR->>ST: 重建 session_summaries
    TR-->>PEER: ImportResult
```

### 逐步

| 步 | 位置 | 行为 |
|---|---|---|
| 1 | `cli/export.go` → `transfer.Export()` | 帮助文本要求先停 `serve`（避免索引与 cassette 在导出中变动），**代码不强制** |
| 2 | `normalizeWindow()` | `--since/--until/--all` 互斥 |
| 3 | `TransferReadTx` + `collectPrepass()` | 一个读快照内拿计数与 cassette 引用 |
| 4 | 密码 | 未给则生成；`--allow-plaintext` 显式降级并告警 |
| 5 | 写入链 | tar 写入 gzip，gzip 写入 `encryptedWriter`，最终写入 file（读时反向） |
| 6 | 表序列化 | `db/<name>.jsonl`，时间 RFC3339Nano，NULL 为 `null` |
| 7 | cassette 复制 | 只复制被引用的；`--all` 才含孤儿 |
| 8 | `Import()` | 解密 → gunzip → tar 流；**整段一个事务** |
| 9 | `dispatchTable()` | 按 `tableExportOrder`（18 张） |
| 10 | 渠道合并 | `channelMatchKey(base_url, plaintextKey)` |
| 11 | 行级幂等 | 未变跳过、变化更新、不删除、保留 `trace_id` |
| 12 | cassette 落盘 | 校验相对路径；相同跳过；不同覆盖 + mtime 还原 |
| 13 | 收尾 | 重建 `session_summaries`；eval 表计 legacy-skipped |

### 数据格式转换

DB 行 → JSONL；明文字段 → 信封加密；tar 成员 → 目标 keyring 重加密 → DB；`base_url` → `normalizeBaseURL()`；时间列 → RFC3339Nano → 再解析。

### 状态变更

目标 DB 事务性批量写入、渠道密钥重加密、文件 mtime 还原（避免 `Sync` 重索引）、`session_summaries` 重建、项目回填入队。

### ⚠ 模块间隐性耦合

1. **`tableExportOrder` 是隐式外键**：新增表若被其它表按 id 引用，必须插在正确位置，否则 idMap 缺失。
2. **mtime 还原是"防止 Sync 重索引"的关键**：删掉会让导入后立刻触发整库重扫。
3. **导入持全局配置锁**：大 bundle 会阻塞所有 Monitor 渠道写。
4. **重加密失败即中止**：源 keyring 解不开的渠道会导致整体导入失败（不是跳过）。

---

## 链路 8：模型探测与能力落库（含前端）

**触发**：Monitor 渠道详情/模型详情点"识别接口"。

```mermaid
sequenceDiagram
    autonumber
    participant UI as ChannelDetailPage/ModelDetailPage
    participant Mut as lib/mutations.ts
    participant M as monitor
    participant CS as channel.Service
    participant MP as modelprobe
    participant UP as 上游
    participant CT as ConfigurationTransaction
    participant R as router

    UI->>Mut: providerModelDetect({channel_id, model?, overwrite?})
    Mut->>M: POST /api/provider-model-detect
    M->>M: monitorAdminRequired → 解码 → 校验 channel_id
    M->>CS: GetChannelConfig / ListChannelModels
    M->>M: selectProviderModelDetectModels（单模型/全部）
    M->>CS: ModelProbeTarget(channelID, model)（含 proxy/凭据）
    M->>MP: RunForced(ctx, target, protocols, service.HTTPClient())
    MP->>UP: 最小 chat / responses / messages / generateContent
    UP-->>MP: 状态码 + 响应特征
    MP-->>M: Report[{status,http_status,...}]
    M->>M: 分类 → SupportsChatCompletions / SupportsResponses（三态）
    M->>CT: ConfigurationTransaction
    CT->>CT: 重新读当前模型（防并发覆盖）
    CT->>CT: overwrite ? 覆盖 : 仅填 NULL
    CT->>R: ReloadWithCommit
    M-->>Mut: items[{model,protocols,applied,skipped_reason}]
    Mut->>Mut: 失效渠道/模型查询
```

### 逐步

| 步 | 位置 | 行为 |
|---|---|---|
| 1 | `providerModelDetectAPIHandler()` | 仅 POST；`channel_id` 必填；`model` 空=全部启用模型 |
| 2 | 存在性校验 | `GetChannelConfig` + `ListChannelModels(id,false)` |
| 3 | `selectProviderModelDetectModels()` | 大小写不敏感；未命中 404 |
| 4 | `probeProviderModelDetect()` | 逐模型逐协议；用渠道 HTTP client（含 proxy/凭据） |
| 5 | `modelprobe.RunForced()`（`channel/service.go:1292`） | 协议感知最小请求；强制探测未声明的协议面；状态分类见 03 §6.1(6) |
| 6 | `applyProviderModelDetect()` | **事务内重读**模型行，防探测期间被改 |
| 7 | 覆盖语义 | `overwrite=true` 强制；否则只填 `NULL`（保留人工决策） |
| 8 | 协议族限制 | 非 `openai_compatible` 只有 report-only → 跳过并说明 |
| 9 | `UpdateChannelModelProfile()` | 写 `supports_chat_completions` / `supports_responses` 两个三态列 **+ `last_seen_at`**；不写 `protocols_json`/`profile_source`/`last_probe_at`（后者属渠道 probe） |
| 10 | `ReloadWithCommit()` | 能力变化改变候选集（决定 native Responses 是否可选） |

### 数据格式转换

HTTP body → `providerModelDetectRequest`；`channel_models` → `modelprobe.Target`；上游响应 → `modelprobe.Report`；Report → `*bool` 三态（nil=无法判定）；`channel_models` → `router.Target` 能力位。

### 状态变更

`channel_models.supports_*`（事务内，可能保持 NULL）、`last_seen_at`、路由候选集（重发布后生效）。

### ⚠ 模块间隐性耦合

1. **三态写入会改变路由可行性**：把 `supports_responses` 从 NULL 写成 false，会让该模型**失去原生直通**资格，转而走本地 runtime（延迟与计费都变）。
2. **探测不写 cassette、不计健康**：它绕过 proxy 的 `sendUpstreamRequestWithPath`，因此不受限流、不产生录制；这也意味着它不会触发任何监控告警。
3. **`overwrite=false` 的语义是"只补空"**：操作员手工设置的值永远不会被自动探测覆盖；重构时若改成"总是覆盖"，会静默改写人工配置。
4. **`app_settings`/`channel_models` 与 router 快照的时序**：能力更新必须先提交再发布，否则请求会按半新半旧的候选集路由。

---

## 附：链路间交叉影响

```mermaid
flowchart LR
    A[链路1 代理转发] -->|recordBody| B[链路3 录制流水线]
    A -->|wire body| UP[(上游)]
    C[链路2 本地 Responses] -->|内部 chat 调用| A
    C -->|child cassette| B
    D[链路5 渠道写入] -->|ReloadWithCommit| A
    E[链路8 模型探测] -->|supports_*| D
    A -->|写 logs| F[链路6 列表/详情读取]
    B -->|派生表| F
    G[链路7 导入导出] -->|cassettes + 行| B
    G -->|session_summaries| F
    H[链路4 登录鉴权] -->|JWT| F
    H -->|JWT| D
```

**跨链路的高风险共享点**（改一处会影响多条）：

| 共享点 | 影响链路 | 说明 |
|---|---|---|
| `gateway.RequestTransform` 顺序 | 1、2 | cassette 字节、审计、上游内容 |
| `routeplan.DecideResponses` | 1、2、5、8 | 决策与 Inspector 一致性 |
| `store.ConfigurationTransaction` | 5、8、7 | 全局串行锁 |
| `logs` 表（**57 列**） | 3、6、7 | 写入/读取/迁移三处 |
| `recordfile` prelude | 3、6、7 | 写入/解析/导入 |
| `QueryClient` 失效白名单 | 4、5、6、8 | 前端所有页面的实时性 |
| URL 状态三方言 | 6 | 列表/会话/项目筛选 |
