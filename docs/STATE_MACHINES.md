# 隐式状态机清单

本文记录代码里“没有集中声明、但真实决定行为”的状态机：状态变量藏在哪里、哪些事件驱动迁移、必须成立的不变式是什么、由哪段代码执行。它是 [`formal/`](../formal/README.md) 中 TLA+ 模型的文字对照，也是审查并发/崩溃路径时的入口。

约定：**健康/队列等内存状态是“进程内状态机”**，重启即归零；数据库行是“持久状态机”，必须能跨崩溃恢复。二者交界处（任务入队、事件/消息投递、状态结算、重投）是最容易出错的地方。任务账本（`parse_jobs`/`analysis_jobs`）始终在应用数据库；NATS JetStream 或内存后端只负责投递任务与持久事件，Core NATS/内存通知只做刷新提示；投递契约与配置见 [异步消息与任务队列](./NATS_QUEUE.md)。

## 1. 转发请求生命周期（`internal/proxy/handler.go`）

- 状态：`candidateRound`（`limit`、`tried`、`transientFailure`）、`retryAttempt`、`retryDeadline`、`waitSlotHeld`、每次尝试的 limiter lease、请求级 chaos 判定 `chaosEvaluated`/`chaosRes`。`limit` 在每轮第一次选择成功时固定为当时的 `CandidateCount`，轮内不会因排除或冷却而缩小。
- 事件：选择成功/失败、转换失败、录制准备失败（写 `recording_prepare_failed` system event）、本地 runtime 构建失败/回退（只记日志与 trace 的 `routing.route_plan` 结果，不写 system event）、上游传输错误、可重试状态码、退避、客户端取消。
- 迁移：`选择 → 获取 limiter lease → 发送 → Complete/Release → 下一候选 | 新一轮 | 返回`。每轮恰好一次 `Complete` 或 `Release`。
- 不变式：
  - 一个客户端请求最多持有一个 limiter lease（按尝试释放，不能把重试次数累加成并发占用）；
  - 本地错误不产生上游健康惩罚（`Outcome.RequestError`）；
  - 客户端断开标记 `ClientCanceled`，不打开熔断；
  - 失败尝试的 cassette 被删除，最终只保留一次录制。
- 实现：retry 循环按轮释放 lease；本地录制/构建失败标记 `RequestError`；录制准备失败（普通转发、本地 Responses 入口与内部 model call）fail-closed 返回 500 `internal_error` 与通用文案，并写 `recording_prepare_failed`；本地 runtime 构建失败时用同一个 `routeplan.DecideResponses` 以 `LocalAvailable=false` 重新决策，`prefer_local_server` 下可回退可选中 native 直通，否则保留 502 `local_responses_unavailable`（native 被健康门禁挡住时带 `Retry-After` / `X-Trajecta-Health`）；finalize 失败与 parse 入队失败写 `recording_finalize_failed` / `recording_parse_enqueue_failed`（指纹去重，不改变已返回的响应；finalize 失败通常无 trace id，parse 入队失败带 trace id）；容量类失败只保留 `capacity` 事件（这些生命周期事件对 `errors.As(*capacityError)` / `recorder.IsCapacityError` 过滤、不重复写）；客户端断开或上游读错误仍保留合法前缀 cassette（标注原因并在 finalize 索引）；cassette 写失败（透传响应 separator/header/body、synthetic `count_tokens`/model-info、selection-failure、limit-rejection 辅助直写、本地 Responses entry 的 separator/header/body 与内部 model call 响应 separator/header/body）一律关闭并删除半成品、清空录制句柄且不提交/不索引，no-space 只写 `capacity` 事件（单一 owner），非容量写失败或删除失败写 `recording_write_failed` 系统事件，事件路径/原因按 `redaction.MetadataText` 脱敏；已发给客户端的响应与辅助失败行仍返回各自原有结果；本地 Responses entry 的 `writeBody` 仍置内存中的 `Meta.Error` 并记日志；内部 model call 响应写失败使该 model call 失败，并通过 `runtime.RecordingWriteError` 对客户端只返回稳定 500 `internal_error`/通用文案（流式已写出事件后以同码/同文案 `response.failed` 收尾），不暴露路径或 errno，脱敏明细只保留在 `Meta.Error`、审计与系统事件。
- 多 key 渠道的额度接力发生在同一循环内：402/403/429 由供应商插件判定为额度耗尽后标记该 key 冷却并移到队尾，本轮继续尝试同渠道下一把 key；全部可用 key 都在冷却时，选择阶段返回 `all_credentials_quota_exhausted`，代理返回 429 与 `Retry-After` 且不访问上游。单 key 渠道不经过该判定，保持旧失败语义。
- 轮次与混合失败：每轮候选预算包含池内全部就绪 key；一轮内记录是否出现过瞬时失败（`isTransientRetryStatus` 为真的 5xx/普通 429/传输错误，或插件判定 `Transient=true`）。轮末若还有候选未尝试则继续；轮末若全部候选额度冷却，调用 `CredentialQuotaExhaustedError` 立即以 429 结束；否则若本轮有瞬时失败，在 30s 预算内退避后开始新一轮重试健康候选；已额度冷却 key 的 `Retry-After` 不用于延迟重试其他候选。仅额度冷却且未全部冷却（或无瞬时失败）时结束本轮。
- chaos 规则按客户端请求只判定一次：`delay` 至多等待一次且等待随请求 context 取消（取消时释放选择名额、删除未完成 cassette、不访问上游），重试不会重复等待；`error` 仍产生带 `chaos.injected` 事件的合成交换；本地 Responses 入口执行同一组规则，`error` 用同一协议错误 envelope 返回且不调用上游。本地 Responses 入口按请求体中的 requested model 匹配规则，透传按 alias 解析后的 wire model（`Meta.Model`）匹配；规则为 `*` 或未配置模型别名时两者一致。
- 本地 Responses 在未向客户端发出事件时可按预算跨候选重试，见 `internal/proxy/responses_server.go`；同一轮尝试所有就绪 key（3 把及以上 key 不会在第二个失败后提前 sleep），轮末全冷却时通过 `chatclient.HTTPError` 的 `Code`/`Message`/`RetryAfter` 立即 429；已经输出事件后不可重试。

## 2. 渠道（target）健康与模型健康（`internal/router/router.go`）

- 状态：目标级 `healthState ∈ {healthy, degraded, open, probation}`、`openUntil`、`consecutiveFailures`、`errorRate`、`timeoutRate`；模型级同样的字段存于 `modelHealth[model]`。
- 事件：成功、目标级失败、模型级失败、客户端取消、窗口到期、探测/发现刷新成功或失败、配置重载。
- 迁移要点：
  - `probation && success → healthy`；`probation && healthFailure → open`；
  - `open` 到期提升为 `probation`，边界用 `now >= openUntil`，并清空 `openUntil`；
  - 模型级失效不污染兄弟模型，也不污染目标级计数；
  - 配置重载继承 `modelHealth`。
- 不变式：open 且未到期不可选；probation 最多一个在途探测；健康迁移必须有同作用域证据。
- 额度冷却（见第 21 节）独立于健康状态：冷却中的 key 由候选过滤跳过，但不会打开或关闭健康熔断；402/429 等仍按既有规则计入健康失败。
- 验证：`formal/tla/RouterHealth.tla`；回归测试 `internal/router/health_invariants_test.go`。

## 3. Probation 准入名额（`Target.tryStart`）

- 状态：`inflight`、`inflightStreaming/NonStream`、`modelInflight`。
- 事件：选择命中候选、启动请求、完成/取消释放。
- 迁移：候选过滤（只读检查）之后，选择的最后一步调用 `tryStart`，在**同一个 `t.mu` 临界区**内重验 open/probation 门禁并自增计数；失败则把该目标移出本轮池并重新选择。
- 不变式：通道 probation 的在途探测 ≤ 1；模型 probation 的在途探测 ≤ 1。
- 实现：准入必须在同一临界区重验条件并占用名额。
- 验证：`RouterHealth` 的 `ChannelProbationAdmission` / `ModelProbationAdmission`；`TestProbationAdmissionIsAtomic`。

## 4. Sticky 绑定（`internal/router/sticky.go`）

- 状态：`map[(session, model)]{targetID, expiresAt}`，仅内存，上限 100k。
- 事件：miss→bind、hit、spill（绑定的目标忙，兄弟请求按成本另选但不改绑定）、rebalance（成本比超过阈值后重绑）、hold（目标在本轮排除集，保留绑定）、break（目标不在候选池）、TTL 到期、容量淘汰。
- 事件（额度）：`ForgetTarget(route_target_id)` 在某个 key 被判定额度耗尽时删除所有指向该 route target 的绑定；这些会话下一次请求重新选择并绑定。
- 不变式：绑定只指向当前候选集里存在且可选的 `route_target_id`；retry 排除不重写绑定；TTL 滑动且不回退。
- 已知边界：同一 `(session, model)` 的**首次并发**请求可能都 miss 并各自 Bind，后写者生效；这是 best-effort 亲和，不是一致性约束。

## 5. 限流器（`internal/limit/limiter.go`）

- 状态：`map[key]{inflight, queued, notify}`；键为 `global`、header、`channel:`、`route_target:`、`credential:`。
- 事件：Acquire（直接通过 / 入队 / 拒绝）、等待唤醒、ctx 取消、Release（once）。
- 不变式：`inflight ≤ MaxConcurrent`、`queued ≤ MaxQueued`、等待取消后计数归零、state 仅在空闲时删除。
- 实现：调用方不再 `defer` 每个尝试的 lease；否则一次重试 3 次会占 3 个名额。

### 5.1 Token RPM 窗口（`internal/limit/rpm.go`）

- 状态：进程内 `map[tokenID][]time.Time` 的 60 秒滑动窗口；`rpm_limit` 来自 token 行，`0` 或 `TokenID=0` 不限流。
- 事件：`Allow`（窗口内数量未达上限则追加当前时间；达到上限则拒绝并返回最早记录离开窗口的等待时长，不记录本次拒绝）、每窗口至多一次的过期 sweep（删除空桶）。
- 不变式：任意 60 秒内成功记录数 ≤ `rpm_limit`；被拒绝请求不占额度；过期时间戳只在当前 token 的下一次 `Allow` 或周期 sweep 时清理；状态仅存在本进程，重启归零、不跨实例。
- 边界：RPM 在鉴权之后、模型白名单/选路/录制之前执行；`Retry-After` 由等待时长向上取整（至少 1 秒）；本地 Responses runtime 的内部 model call 不重复计数。
- 验证：`internal/limit/rpm_test.go`（滑动窗口/Retry-After、按 token 隔离、0 不限、过期清理）、`internal/proxy/token_policy_test.go`。

## 6. 解析任务账本与事件投递（`parse_jobs`、`internal/store/job_store.go`、`internal/observeworker`、`internal/jobqueue`）

- 状态：账本 `status ∈ {queued, running, parsed, degraded, failed}`、`priority ∈ {fresh, backfill}`、`attempts`、`last_error`、`created_at`/`updated_at`；投递侧由持久事件 stream `cassette.recorded.fresh`/`cassette.recorded.backfill`（`Limits` 策略、7 天 `MaxAge`、每个消费组一个 durable consumer）、消费组 `parse-workers` 与进程内 `keyedMutex` 组成（`updated_at` 不再是租约，也没有数据库侧 claim/lease/reclaim/heartbeat）。解析不再是 work-queue topic。
- 事件：入队/重入队（fresh 录制、历史回填 planner、资源/项目 backfill、导入、CLI `analyze scan-cassettes`）、直接发布 `cassette.recorded` 事件或 relay 补发、事件投递/重投、`StartParseJob`、observation+派生事务提交、findings 失败/修复、成功/失败/中断释放、进程崩溃与 NATS 重投。
- 迁移与不变式：
  - 入队不得把 `running` 行打回 `queued`，也不得清零 attempts、改写 `last_error` 或刷新 `updated_at`；非 `running` 行重入队为 `queued`、`attempts=0`、`last_error=''` 并推进 `updated_at`；已 `queued` 的 fresh 行不会被 backfill 降级。
  - 只有 `queued` 行入队/重入队会发布事件；`running` 行的重入队是账本 no-op，不产生新事件。发布失败不改变账本，`jobqueue` relay 按 `(updated_at, id)` keyset 轮转扫描全部 `queued` 行补发（`limit` 只是每轮批量，积压超过 500 行也会在后续轮次被访问；发布失败的行下一轮重试）；已 `running` 的行依赖未 ack 事件的 NATS 重投或显式手动恢复（`trajecta analyze recover-stuck`），不由 relay 补发。
  - observation、资源、`trace_projects` 与 `parse_jobs.status='parsed'` 由 `SaveObservationAndDerived` 在同一事务提交：任一派生写入失败或 ctx 取消会整体回滚，任务仍是 `running`，随后按失败路径处理；同事务还 upsert `session_projects` 的持久待刷新标记，rollup 由派生刷新 worker 批量重建（无 worker 时由读取前同步 drain），失败保留标记并退避重试。
  - 解析 worker 与 reanalysis 写回 observation 时走 `SaveObservationAndDerived`（reanalysis 经 `observeworker.PersistObservationAndDerived` 复用）；单独 `SaveObservation` 只写摘要和 `parse_jobs`、不写派生索引，不得用于需要归因的路径；这些写入只写 `parsed`，绝不写 `unsupported`；rescan 不写 observation 与 `parse_jobs`。`MarkParseJobDone` 在 observation 事务已把行提升为 `parsed` 后是幂等兜底。
  - `MarkParseJobDone`/`RequeueOrFailParseJob`/`ReleaseParseJob` 都要求 `status='running' AND attempts=本次投递令牌`；陈旧投递的写入被忽略（重入队或新投递接管后 `RequeueOrFailParseJob` 返回 `stale`，worker ack 当前消息）。开始前已耗尽 attempts 的强制失败走 `MarkParseJobFailed`（见下）。
  - findings 不在上述事务内：检测器或 `SaveFindings` 失败把任务标为 `degraded` 并写 operator 可见的 `system_events`，不重排；因为 observation 事务已把任务提升为 `parsed`，`MarkParseJobDegraded` 接受 `running` 与 `parsed`，但仍校验 attempts 防止旧投递覆盖新投递。若进程在 observation 提交后、findings 扫描/ack 前崩溃，行保持 `parsed`，重投的消息看到终态后 ack，不会补写 `degraded`。
  - 成功的 `SaveFindings` 在同一事务里把该 trace 的 `degraded` 恢复为 `parsed` 并清空 `last_error`（人工重分析即修复）；空 findings 同样会替换旧 findings 并触发修复；该修复**不推进** `parse_jobs.updated_at`：时间戳是历史回填判断“本代是否终结”的依据，仅改写 findings 不得把旧代 `degraded` 提升为本代 `parsed`。
  - fresh 与 backfill 使用独立事件 stream、独立 durable consumer 与独立消费者 goroutine；backfill 还受 `analysis.queue` 的批量/间隔/暂停策略约束，因此历史队列不会占用新流量的消费能力。
  - `attempts` 是解析重试计数，也是状态结算的 CAS 令牌：`StartParseJob` 允许 `queued` 或 `running` → `running`、`attempts+1`；每次投递开始时 `attempts >= parse_max_attempts` 会直接 `MarkParseJobFailed` 并写失败事件；非 ctx 失败调用 `RequeueOrFailParseJob`，未到上限回到 `queued` 并由 NATS 延迟 1 秒重投，达到上限转 `failed` 并写事件；`ctx` 中断调用 `ReleaseParseJob` 回到 `queued` 并**回退本次 attempt**（`attempts-1`），消息不 ack。崩溃/重投消耗 attempts；关停中断不消耗。
  - 解析期间没有数据库心跳；NATS broker 在 handler 执行期间按 `AckWait/3` 调用 JetStream `InProgress` 保持事件在途，`AckWait=2m`；它不写 `parse_jobs.updated_at`，也不触发任何账本转换。内存后端不接受 `AckWait` 超时重投。
  - 进程内 `keyedMutex` 按 trace id 串行化同一进程内的并发投递：拿不到锁的重复消息直接 ack，由持有者结算；跨实例的严格单飞不是当前支持的部署形态。
  - `parse_jobs.updated_at` 只作为时间戳/排序/回填代次依据，不再是租约；不存在 `ReclaimStaleParseJobs`、`HeartbeatParseJob` 或数据库轮询领取。
  - 显式手动恢复（`RequeueStuckParseJob`/`FailStuckParseJob`）只处理 `status='running' AND updated_at < cutoff` 的行，并在更新语句中再次校验该条件：`requeue` 把行置为 `queued`、`attempts=0`、清空 `last_error` 并推进 `updated_at`（新代次，恢复重试预算）；`fail` 置为 `failed`、写 `last_error` 与失败系统事件。恢复命令不会自动运行，后台不抢占 `running` 行。
- 已知边界：
  - `parse` 事件消费组的 `MaxDeliver=100` 是 NATS 投递次数上限；达到后事件不再投递且账本不被自动修改。若 `running` 行的事件在重投耗尽或队列存储丢失时未结算，行可能停留在 `running`，需要用 `trajecta analyze recover-stuck` 显式重新入队或标记失败（单条解析也可用 `analyze reparse --trace-id` 同步写回 observation 与 `parsed` 终态）。事件 stream 中的事件在 7 天 `MaxAge` 后也会过期，但 `queued` 账本行仍由 relay 重新发布。
  - 当前只支持单实例；`keyedMutex` 不是跨进程锁，external NATS 模式也不改变这一边界。详见 [异步消息与任务队列](./NATS_QUEUE.md) 的「已知边界」。
  - 单次解析没有超时；handler 永久挂起时 JetStream 心跳会持续保活事件、事件不会被重投，回填水位会被该 trace 阻塞。
- 验证：`formal/tla/JobQueue.tla`；`internal/store/job_invariants_test.go`、`internal/store/job_ledger_test.go`、`internal/store/observation_tx_test.go`、`internal/observeworker/handle_trace_test.go`、`internal/observeworker/atomic_worker_test.go`、`internal/jobqueue/dispatcher_test.go`、`internal/jobqueue/runner_test.go`、`internal/queue/nats/events_test.go`、`internal/queue/nats/broker_test.go`、`internal/queue/memory/event_test.go`、`internal/reanalysis/backfill_consistency_test.go`。

### 6.1 持久事件流、遮蔽审计与通知（共用语义）

- **事件流**（`internal/queue.EventBus`）：NATS 后端每个事件 topic 一个 `LimitsPolicy` + `FileStorage` stream（`MaxAge=7d`），每个消费组（`Group`）建立独立 durable consumer；不同组各收一份，同组 worker 竞争；`AckExplicit`、`DeliverAll`、`MaxDeliver` 与任务一致。内存后端在第一次 `SubscribeEvent` 时注册组，**组注册前发布的事件直接丢弃**；组积压有界，满时丢弃最旧的就绪事件。事件 handler 的错误语义（ack / `RetryAfter` / `Terminal` / 普通错误 / panic / 取消）与任务共用。事件发布用 `Nats-Msg-Id`（`Event.ID`）在 JetStream 去重窗口内去重；内存后端不去重。
- **遮蔽审计事件与待办账本**（`mask.audit` + `credential_mask_audit_pending`）：录制收尾在 cassette 索引事务里同时写入 `logs` 行与 `credential_mask_audit_pending` 待办行（真/假值按 `SecretStorageMode()` 密封，元数据明文，`attempts=0`、`next_attempt_at=NULL`）；随后发布 `MaskAuditEvent{TraceID, Records}`，`Original`/`StandIn` 在本地加密存储模式下由本地密钥密封并带 `Sealed=true`，其余元数据明文。`serve` 的 `mask-audit-writers` 消费组（`AckWait=2m`、`MaxDeliver=10`）调用 `HandleMaskAuditEvent`：解码/解密后由 `ApplyCredentialMaskAuditRecords` 在一个事务里删除对应待办行、upsert `credential_mask_audits` 并写 `credential_masked` 系统事件；`(trace_id, event_index)` 唯一使重投幂等，待办行已删除且终表行已存在时整条记录跳过（不重复累加 `occurrence_count`），空记录直接 ack，坏 payload/缺 trace id 返回 `Terminal` 丢弃，解密/数据库失败返回普通错误重投。发布失败回退进程内遮蔽审计旁路队列。`serve` 的 `RunMaskAuditPendingWorker` 每 2 秒扫描已到期待办行（每批 64 行、每轮最多 8 批），事件丢失/过期/达 `MaxDeliver` 时补写；失败批次回滚、保留待办并按 `attempts` 把 `next_attempt_at` 推后（2 秒起、封顶 5 分钟），损坏行单独退避不阻塞同批其他行，数据库不可达时 worker 以最长 30 秒内存退避暂停。待办行从不被 worker 丢弃。
- **通知**（`internal/queue.Notifier`）：`traffic`/`events`/`system` 是 at-most-once 刷新提示，无 ack、无历史、无账本。NATS 走 Core NATS subject（不建 stream），内存后端发给当前订阅者；无订阅者、订阅者缓冲满或订阅者过慢时丢弃。`serve` 的 `RunStoreNotificationBridge` 把 store 的 `traffic`/`events` 变更转发到通知总线，Monitor WebSocket hub 只在有标签页连接期间订阅 `traffic`/`events`，收到后只推主题名；`system` 由 hub 在标签页订阅时本地每 5 秒采样，不经通知总线。未注入 notifier 的 hub 保持直接订阅 store。
- 相关验证：`internal/queue/nats/events_test.go`、`internal/queue/nats/notify_test.go`、`internal/queue/memory/event_test.go`、`internal/queue/memory/notification_test.go`、`internal/recorder/mask_audit_events_test.go`、`internal/recorder/mask_audit_pending_test.go`、`internal/store/mask_audit_pending_store_test.go`、`internal/monitor/realtime_notify_test.go`。

### 6.2 已移除的周期性任务与保留的后台循环

- 已移除 `trace.sync_interval`（`TRAJECTA_TRACE_SYNC_INTERVAL`）与 `serve` 的周期性/启动时 cassette 目录遍历（`startTraceStoreBackgroundSync` 已删除）。未索引或未入队解析的遗留 cassette 由显式命令 `trajecta analyze scan-cassettes --apply`（索引并写 `backfill` 解析账本）或 `trajecta cassettes reconcile --apply`（索引对账，走 `Sync` 恢复路径并以 `fresh` 车道入队）处理；`serve` 不再在启动时调用 `Store.Sync()`。
- 已移除周期性凭据遮蔽事件对账：`serve` 以间隔 0 调用 `startCredentialMaskEventReconciliation`，只做启动时一次性对账（修复旧可见性 + 为已有审计行补缺失的 `credential_masked` 事件）；实时结算由 `mask.audit` 消费组与遮蔽审计待办 worker 通过 `ApplyCredentialMaskAuditRecords` 幂等完成。
- 保留的后台循环都不是消息消费轮询：`RunRelay`（每秒按 keyset 轮转扫描 `queued` 账本行补发事件/任务）、`RunMaskAuditPendingWorker`（2 秒扫描遮蔽审计待办表补写事件丢失/过期的审计行，见 6.1）、`BackfillPlanner`（30 秒业务调度写回填候选）、`store.StartDerivedRefresh`（批量消费 `derived_refresh_pending` 并刷新 `session_summaries` / `session_projects`，2 秒为兜底上限）、`router.StartBackgroundRefresh`（模型清单刷新）、Monitor `system` 采样（有标签页时 5 秒）。详见 [异步消息与任务队列](./NATS_QUEUE.md)。

## 7. 分析任务账本与任务投递（`analysis_jobs`、`internal/reanalysis`、`internal/jobqueue`）

- 状态：账本 `status ∈ {queued, running, completed, failed, canceled}`、`attempts`、`steps_json`、`result_json`、`last_error`、`started_at`/`finished_at`；投递侧由 `analysis` work-queue stream（NATS 为 `WorkQueuePolicy`，内存后端为进程内队列）、durable consumer/消费循环与进程内 `jobLocks` 组成。内联执行（同步 API 与 session 子任务）创建时即 `running` 且没有队列消息；异步入队创建 `queued` 行由 dispatcher 发布或 relay 补发。
- 事件：异步入队（queued）、同步内联创建（running）、消息投递/重投、`StartAnalysisJob`、完成、非 ctx 失败、取消、ctx 中断释放并重新入队、进程崩溃与 NATS 重投。
- 迁移与不变式：
  - `StartAnalysisJob` 允许 `queued` 或 `running` → `running`，`attempts+1`，`started_at` 取首次值；终态（completed/failed/canceled）返回 `ErrAnalysisJobNotRunnable`。`StartAnalysisJob` 接受 `running` 是为了让 worker 崩溃/重启后的重投继续执行。
  - 完成/失败/释放都要求 `status='running' AND attempts=本次投递令牌`：行仍在 `running` 但 attempts 不匹配返回 `ErrAnalysisJobStale`，已取消/已结束则返回 `ErrAnalysisJobNotRunning`；取消后晚到的写入不会复活任务。
  - 取消（`MarkAnalysisJobCanceled`）只作用于 `queued` 或 `running`；取消与完成竞态时以先落库的 `canceled` 为准，晚到的完成/失败/释放无法命中更新。
  - 释放回队列（`ctx` 中断）不退还 attempts（分析任务没有业务重试上限），attempts 作为单调递增令牌，避免已释放投递的令牌在重启后被复用；`ReleaseAnalysisJob` 在配置了 dispatcher 时会发布该 `queued` 行，且原消息未 ack 仍会被 NATS 重投，重复消息由 `jobLocks`/终态检查吸收。
  - 非 ctx 失败由 `reanalysis.Service` 直接 `MarkAnalysisJobFailed` 并写 `system_events`（仅更新命中时写），不会自动业务重试；worker 重新读取到终态后 ack。若失败状态未能落库（行仍非终态），worker 返回错误让消息重投。
  - `ctx` 取消：service 在 defer 中 `ReleaseAnalysisJob` 把行退回 `queued`（attempts 不变），worker 返回 `ctx.Err()` 使消息保持未 ack；NATS 之后重投。
  - 进程内 `jobLocks` 按 job id 串行化单进程内投递；重复投递直接 ack。跨实例严格单飞不受支持。
  - 显式手动恢复（`RequeueStuckAnalysisJob`/`FailStuckAnalysisJob`）只处理 `status='running' AND updated_at < cutoff` 的行：`requeue` 把行置为 `queued`、清空 `finished_at`、推进 `updated_at` 且**保留 `attempts`**（所有权令牌不复用，下一次 `StartAnalysisJob` 递增后旧令牌失效）；`fail` 置为 `failed`、写 `last_error`/`finished_at` 与失败系统事件。恢复后的 `queued` 行由 relay 补发 `analysis` 消息。
  - 内联任务没有队列消息：正常完成/失败直接落终态；若进程在运行中退出，行可能保持 `running`，可通过取消后重新提交处理，或用 `trajecta analyze recover-stuck --action requeue` 重新入队（没有 NATS 重投）。
- 已知边界：
  - durable consumer 的 `MaxDeliver=10` 是 NATS 投递次数上限；达到后消息不再投递且账本不自动修改，`running` 行可能需要显式取消/重提，或用 `trajecta analyze recover-stuck` 重新入队/标记失败。
  - 分析任务没有业务重试上限，`attempts` 只增不减；只有 NATS 重投/恢复会再次启动任务。
  - 单实例限制与 [异步消息与任务队列](./NATS_QUEUE.md) 一致。
- 验证：`internal/store/job_invariants_test.go`（`TestStaleAnalysisJobTransitionsAreIgnored`、`TestAnalysisJobReleaseKeepsTheClaimToken`、`TestAnalysisJobDuplicateTransitionsAreRejected`、`TestAnalysisJobCancelBeatsCompletion`）、`internal/store/job_ledger_test.go`（`TestStartAnalysisJobAcceptsQueuedAndRedeliveredRows`、`TestStartAnalysisJobRejectsTerminalRows`、`TestReleaseAnalysisJobKeepsAttemptsAndRedispatches`）、`internal/reanalysis/worker_test.go`（`TestWorkerHandleJob*`）、`internal/jobqueue/runner_test.go`、`internal/queue/nats/broker_test.go`、`internal/queue/memory/task_test.go`、`formal/tla/AnalysisQueue.tla`。

## 8. 历史扫描游标（`analysis.backfill`）

- 状态：`ProjectThrough`/`ProjectThroughTrace`（终结水位）、`GenerationStartedAt`（本代起点，也是水位为零时的上界）、`Scope`、`CompletedAt`，存于 `app_settings`。
- 事件：planner 每 30 秒补队列、新一代初始化、旧格式状态升级失效、窗口入队、水位推进、候选为 0 时完成、队列 PATCH 修改 scope、显式 `reset-backfill`。
- 不变式与实现：
  - 候选 = 该 scope 内、无 `trace_projects` 行、`recorded_at` 早于水位的 trace；选择器包含 queued/running 的 parse job，用于区分在途、已终结与尚未处理；
  - “终态”必须来自原子提交：worker 与 reanalysis 写回 observation 时都在同一事务提交 observation、resources、`trace_projects` 与 `parse_jobs` 终态（`SaveObservationAndDerived` / `observeworker.PersistObservationAndDerived`；`runTraceJob` 的非 rescan 路径已改用后者）；`SaveFindings` 修复 `degraded→parsed` 不推进 `updated_at`，rescan 不写 observation/`parse_jobs`。因此“本代起点之后 `updated_at` 的终态”才等价于“本代已归因或确认无声明”；
  - 只有本代起点之后达到上述终态（`parsed`/`degraded`/`failed`，其中失败由 `RequeueOrFailParseJob` 按 `parse_max_attempts` 受控重试、耗尽后显式标 `failed`）的候选才计入已终结；`queued`/`running` 阻塞水位，无 job 或终态早于本代起点的候选重新入 backfill 车道；
  - 水位单调向更旧时间推进；只有窗口查询返回 0（无候选）才置 `CompletedAt`；窗口内有未终结候选时不完成；
  - 声明不出项目的 trace 解析后仍是 `parsed`，因此无需项目行也能越过并终止，不会因“缺项目行”无限重排；
  - scope 是游标语义的一部分：PATCH 修改 `backfill_scope` 时在同一 `ConfigurationTransaction` 内清空游标与 `CompletedAt`（只清 `CompletedAt` 会保留旧水位并立即再次完成，必须一起处理）；planner 也会在 `Scope` 与当前设置不一致时重置；显式 `reset-backfill` 同样清空游标、开启新一代；
  - 队列策略 PATCH 的读改写在同一 `ConfigurationTransaction` 内串行化，提交后再通过 `settings.Set(saved)` 发布（发布顺序与提交顺序一致），并发 PATCH 不会以旧快照互相覆盖；不使用 P-20 的 payload `version` 作为并发修订号。该串行化仅限进程内 `ConfigurationTransaction`（`configMu`）：跨进程/多 `serve` 没有分布式 fence，与 `docs/ARCHITECTURE.md` 的并发边界一致；
  - planner 的 load→sweep→save 与 `ResetBackfillState`（显式 reset 与 scope 变更 reset）通过 `LockBackfillState` 串行化，避免 reset 之后又被加载了旧游标的 planner 写回；该锁同样是进程内锁；
  - 旧格式状态升级自愈：没有 `scope`/`generation_started_at` 的旧格式状态（`IsLegacy`）在首次 planner 运行时一次性失效——清空旧游标与 `CompletedAt` 并开启新一代，重新扫描一次历史（已归属 trace 跳过、未归属重解析），不信任旧“入队即推进”的水位/完成标记。
- 已知边界：
  - 解析失败重试期间水位停在该 trace；NATS 延迟重投/崩溃重投消耗 attempts（见 §6），坏 cassette 会在有限次尝试后显式 `failed` 并被水位越过，不会无限重试；关停中断通过 `ReleaseParseJob` 退还本次 attempt。
  - `declarers ↔ all` 切换会按新 scope 重扫历史（已归属 trace 跳过，未归属的按新一代重新解析）；切换时已在队列中的旧 scope job 不会取消。
  - 永久挂起的 `running` job 在 handler 存活期间由 JetStream `InProgress` 心跳保活，没有数据库 reclaim 会回收它，终结水位会被阻塞在它前面；当前单次解析没有超时，这是解析层边界，会被水位机制放大为整条回填车道的队头阻塞。若消息因达到 `MaxDeliver` 或队列存储丢失而被丢弃，行仍保持 `running`，同样阻塞水位，需要用 `trajecta analyze recover-stuck` 显式重新入队或标记失败（单条解析也可用 `analyze reparse --trace-id`）。
  - 旧格式状态升级会触发一次全量重扫，`all` scope 或大历史部署应安排在低峰。
- 验证：`internal/observeworker/queue_lane_test.go`（失败重试/耗尽显式失败/共享时间戳/scope 切换/旧格式升级/planner 锁）、`internal/store/analysis_queue_test.go`（generation/scope 持久化、旧格式 JSON/IsLegacy、reset 与 planner 锁）、`internal/store/observation_tx_test.go`（派生失败回滚 parse job、degraded 修复不推进时间戳并触发重排）、`internal/reanalysis/backfill_consistency_test.go`（reanalysis 原子提交、RegroupFindings 不改时间戳）、`internal/monitor/server_analysis_queue_test.go`（并发 PATCH、scope 重置游标与完成标记）。

## 9. 派生汇总刷新（`session_summaries` / `session_projects`）

- 状态：持久待刷新表 `derived_refresh_pending`（主键 `(kind, target_key)`，`target_key` 是 session id；列 `revision`、`attempts`、`next_attempt_at`、`last_error`、`updated_at`）。业务写入（`logs` 索引/用量更新、观测与项目事实）在同一数据库事务 upsert 各类标记；写路径不自行聚合。`session_summaries` 标记在 `logs` 写入/用量更新/会话归属变更时写入，`session_projects` 标记在 `trace_projects` 写入时写入。
- 不变式：标记与业务行同事务提交，崩溃/重启不丢失；同 `(kind, session)` 的多次写入合并为一行并递增 `revision`。后台 worker 按 `(target_key, kind)` keyset 分批，同批按 session 合并，每种 kind 在每批只重建一次；重建事务先对标记行取写锁再读事实，成功后按捕获的 `revision` 条件删除标记，因此旧重建不会覆盖新写入、新写入标记也不会被旧删除吞掉。失败保留标记，`attempts` 递增并按 `next_attempt_at` 退避重试（上限 30 秒）；同步读取忽略退避直接重试。
- 生命周期：`StartDerivedRefresh` 仅在未关闭的 store 上生效（`Close` 之后为 no-op）：在 `derivedIdle` 或 `derivedStopped` 时创建新一组 stop/done 通道并启动 goroutine，因此同一进程内 Stop→Start 可重启 worker。worker 启动后先排空所有到期标记（含崩溃前遗留项），再按最早 `next_attempt_at` 或 2 秒 `DerivedRefreshInterval` 唤醒。`StopDerivedRefresh` 只在把状态从 running 改为 stopped 的那一次关闭当前 stop 并等待该代 goroutine 退出，且不排空（`Close` 才同步 drain）；已处于 stopped 的重复/并发 Stop 立即返回。`derivedAsync` 在首次 Start 后保持为真，Stop 后读取路径仍不自行 drain；重启后由新 worker 消费积压标记。`Close` 停 worker 后同步 drain 全部标记，失败则保留在表里供下一次进程重试。
- 并发：并发 Start 不会重复启动 goroutine；触发 running→stopped 的那次 Stop 等待的是它停止的那一代，旧 goroutine 退出关闭的是自己那一代的 done，不影响重启后的新一代。派发串行由进程内 `derivedFlushMu` 保证，同 session 的并发写入由标记行锁与 `revision` 条件串行；不做跨实例 claim/lease（单实例部署）。
- 已知边界：`StopDerivedRefresh` 后若不再 `StartDerivedRefresh`，读取路径因 async 已闩锁而不会自行 drain，积压标记要等重新 Start 或 `Close`；失败的标记留在表里且不被 `Close` 丢弃。`db summary rebuild sessions --dry-run` 使用的 `SessionSummaryRebuildStats` 不触发 drain；`serve` 只在启动时 Start 一次、`Close` 时 Stop+flush，当前没有生产调用方依赖重启。

## 10. 凭据遮蔽事件写入与启动对账（`ReconcileCredentialMaskEvents`）

- 事件：`serve` 启动时运行一次（`startCredentialMaskEventReconciliation(..., 0, ...)`），不再周期性运行；按 `rule` 补缺失的 `credential_masked` 系统事件，并执行一次性的旧可见性/occurrence 状态修复。
- 实时路径：录制收尾把待办行与 trace 索引同事务写入 `credential_mask_audit_pending`；`mask.audit` 事件消费者 `mask-audit-writers` 与遮蔽审计待办 worker（`RunMaskAuditPendingWorker`）都调用 `ApplyCredentialMaskAuditRecords`，在一个事务里删除待办行、写入 `credential_mask_audits` 与 `credential_masked` 系统事件；发布失败时回退进程内遮蔽审计旁路队列。待办 worker 在事件丢失/过期/达 `MaxDeliver` 时补写；失败回滚并按 2 秒–5 分钟指数退避重试；重复结算跳过已存在的终表行。启动对账只从已有审计行补事件，不反向补审计行（待办行由待办 worker 恢复）。
- 不变式：幂等（`ON CONFLICT DO NOTHING`），不覆盖已有 occurrence 状态；重复对账不累加 `occurrence_count`、不改写最近 `trace_id`。

## 11. 流式还原链（`pkg/secretmask/restore.go`）

- 状态：`buf`、`cursor`、`frag{fake, real, start, matched, gap, runs}`、EOF/error。
- 事件：完整命中（直接改写）、候选未决（withhold）、首段达到阈值（开链）、后续段命中/超 gap（继续/放弃）、遇到另一个完整 fake（丢弃链）、EOF（释放未完成链）。
- 不变式：**要么完整还原，要么原样释放**；任何情况下都不改写未凑齐的 run；相似文本最多被 holdback `chainMaxGap` 字节。
- 实现：`chainEntry` 对恰好 `chainLongFake` 长度的 fake 使用长阈值（`>=` 而非 `>`）。
- 验证：`pkg/secretmask` 现有 restore/stream 测试；本次未新增模型（该机器已有高密度单测）。

## 12. SSE / Responses 输出（`pkg/xir/stream`、`internal/responses`）

- 状态：frame 组装、`wrote` 标志、输出项索引、reasoning/text/function 三个流。
- 不变式：终态事件之后不再写字节；每个输出项的 added/delta/done 使用同一 index。
- 实现：半写出的 `event:` 帧也把 `wrote` 置真，避免在半个终态帧后追加 JSON 错误体。
- 实现：输出索引改为惰性分配——reasoning / message / function call 各自在第一次产出时领取索引，added/delta/done 不再改变；最终 `output` 按领取顺序排列。先 content 后 reasoning 的 provider 不会再出现同一个 item 两个索引。
- 解码边界：`pkg/xir/stream.Decoder` 只在行终止符处剥离 CRLF 的 CR；`\r` 位于一个读 fragment 的最后一字节、`\n` 位于下一个 fragment 时仍按 CRLF 终止符剥离（不进入 data payload，也不计入 `maxLineBytes`）；行中间的裸 `\r` 是数据。

## 13. 配置事务与路由发布（`store.ConfigurationTransaction`、`Router.ReloadWithCommit`）

- 状态：SQL 事务、`configMu → upstreamMu → reloadMu → router.mu`、内存 `targets`。
- 事件：管理写入、模型识别、渠道探测写回、provider probe apply、导入、启动。
- 不变式：先 commit 再 publish；commit 失败不发布；发布快照不描述被回滚的配置；事务内不得嵌套事务。
- 实现：`/api/provider-model-detect`、渠道探测的成功写回与 `/api/provider-probe/report/apply` 都先在事务外完成网络探测，再在一个短事务内写库；有结果/字段写回时用 `ReloadWithCommit` 在提交前发布路由（渠道探测失败只写诊断、apply 无字段可补时只提交，不 reload），不再有 502 提交特例。`/api/provider-probe/report/apply` 的报告携带探测时的 `channel_configs.updated_at`，事务内发现渠道已变化则跳过该渠道（`skipped_reason`），不把旧建议写到已编辑的渠道上。
- 容错快照读取：`RuntimeTargetsTolerant` 被启动、provider-model-detect 与 Monitor 的 `reloadRouterWithCommit` / `reloadRouterFromChannels` 共用。正常路径读一次批量 `RuntimeTargets`；某个额外 key 无法解密时回退到容错 store，跳过不可读的额外 key 重建快照并写 warning；主 key/header 解密错误或 metadata 查询错误仍返回原错误，不降级。被跳过的 key 不进入运行时池，但保留在 DB/metadata 中供 Monitor 修复或删除。
- 渠道删除的原子性：`DeleteChannelConfig` 在一个 SQL 事务内删除 `channel_models` → `channel_configs` → `channel_credentials`；缺失渠道返回 `sql.ErrNoRows`，失败路径由自身事务包装或外层调用方回滚，不留下部分删除；在已有 `ConfigurationTransaction` 中调用时直接加入该事务。
- 审计摘要：成功配置写在同一 `ConfigurationTransaction` 写审计行，`SanitizeChangeSummary` 只保留白名单键；新增 `credential_id` / `credential_name` / `credential_order` / `key_replaced` / `position`，其中 `credential_order` 保留请求顺序，其他列表排序且最多 50 项（元素截断 128 runes），字符串截断到 256 runes。

## 14. 渠道探测与模型可用性（`internal/channel`）

- 状态：`channel_configs.last_probe_at`（成功探测锚点）、`channel_models.last_probe_at/last_seen_at`、`enabled`、probe runs。
- 事件：手动探测、模型启用时的自动识别、并发探测、探测失败。
- 不变式：较旧的探测结果不能覆盖较新的锚点；失败探测不移动锚点。
- 实现：`POST /api/channels/{id}/probe` 先读渠道快照并在配置事务外带请求 ctx/deadline 执行网络探测；成功结果写回与路由发布在一个短 `ConfigurationTransaction` 内完成，失败探测在单独短事务里只写 `channel_probe_runs` 与渠道 `last_probe_*`，不写 `channel_models`/`model_catalog`，502 不再提交半套配置。
- 实现：按 channel 串行化探测（进程内），使完成顺序等于开始顺序；写回前以快照的 `channel_configs.updated_at` 做 fence，探测期间渠道被修改则返回 409、被删除则返回 404，均不写回任何结果。
- 已知边界：跨进程（多个 serve）并发探测没有分布式 fence，只靠单进程串行化与 `updated_at` 比较防旧结果覆盖新配置。

## 15. 插件开关（`plugins.channels` / `plugins.detectors`）

- 状态：`app_settings` 中的整份 JSON 文档 + detector 的原子快照。
- 事件：PATCH、编译/校验、事务提交后安装快照、`plugin_in_use` 检查。
- 不变式：编译失败不替换快照；`AlwaysOn` 不可禁用；热路径插件仍有映射时返回 409。
- 实现：PATCH 的读改写放进 `ConfigurationTransaction`，与渠道写共用配置锁；检测插件先编译候选快照，提交后原子安装，消除了“写库成功但发布失败”的中间态。

## 16. 监听器 TLS（`internal/tlsutil`）

- 状态：磁盘上的一对证书/私钥路径（Monitor 用 `monitor.tls_cert|tls_key`，代理用 `server.tls_cert|tls_key`），以及监听器上一次成功加载时的 mtime。
- 事件：启动加载、文件替换后下一次握手的 mtime 变化、重载失败。
- 不变式：一个监听器的 cert/key 必须同时设置或同时留空；`GetCertificate` 重载失败时保留旧证书继续服务；自签名占位只在目录已存在且两个文件都缺失时写入。
- 实现：`Reloader` 在 `GetCertificate` 中比较 mtime 并调用 `tls.LoadX509KeyPair`；`serveHTTP` 用 `tls.Config.GetCertificate` + `ServeTLS`，保留 net/http 的 HTTP/2 自动配置。
- 已知边界：证书不自动续期；`active.crt` 与 `active.key` 是两个文件，手工替换时必须一起更新，否则下一次加载失败并继续使用旧证书。

## 17. 本地密钥轮换（`store.RotateLocalSecretKey`）

- 状态：本地 secret 文件、`*.bak.<ts>`、所有密文列。
- 事件：rotate 命令、崩溃、运行中的 serve。
- 实现：keyring + `tlsec:v2:<key-id>` 信封。轮换先把新旧 key 原子写入 `trace_index.keys.json`，再备份并更新兼容用的 `trace_index.secret`，然后重加密 `channel_configs` 的 API key/敏感 header、`credential_mask_audits` 与尚未结算的 `credential_mask_audit_pending`，并在同一事务清空 `trace_findings.match_hash`；TLS 证书/私钥是文件，不参与轮换。旧 key 保留，任意一步崩溃或运行中 rotate 都可读。触发方式仍然只有运维手动执行 `trajecta db secret rotate`，没有自动轮换。
- 实现（额外 key）：同一轮换还重加密 `channel_credentials.api_key_ciphertext`，与 `channel_configs` 的更新在同一 SQL 事务提交；`SecretRotationResult.CredentialKeyCount` / CLI `credential_keys` 报告重加密的额外 key 数。
- 已知边界：keyring 会保留退役 key，需要运维在确认无旧密文后手动清理；Monitor JWT 由活动 key 派生，轮换会使现有登录失效（安全预期）。

## 18. 登录限流（`monitor/server_auth.go`）

- 状态：`map[host|username]{windowStart, failures, blockedUntil}`。
- 事件：登录失败累加、成功 reset、窗口过期、容量淘汰。
- 不变式：容量上限不能清除仍然生效的 block。
- 实现：超限时优先淘汰最旧的非 block 条目，只有全部都是 block 时才淘汰最旧的 block。

## 19. 导入/导出（`internal/transfer`）

- 状态：bundle 条目、事务内逐表 merge、cassette 文件、backup 文件。
- 事件：dry-run、apply、冲突跳过、事务回滚、进程中断。
- 不变式：导入幂等、不删除；回滚后磁盘与索引一致；同一 trace/path 冲突被跳过而不是让唯一索引中断整个导入。
- 实现：覆盖已有 cassette 前先移到 `.import-backup`，回滚时恢复；同时按 `trace_id` 检测冲突。
- 实现（额外 key）：`channel_credentials` 在 `channel_configs` 解析渠道映射之后导入；目标侧按解密后的 key 去重（含目标主 key），目标行优先，命中主 key 映射为 `default`；源 credential id 若不符合 `ValidateChannelCredentialID`（保留值、`.`/`..`、空白/控制字符、`/`、`\`、`:`）或与目标不同 key 冲突则改用新 UUID，并登记源→目标映射供引用重写；源 id 为保留主 key 标识 `default` 时不登记映射（避免主 key 历史改挂到额外 key）。引用按目标渠道最终是单 key 还是多 key 生成 target id（单 key=渠道 ID，多 key=`<channel>:<credential>`），`route_target_id` 始终是 `<channel>:<credential>`（单 key 为 `:default`）。新建渠道按导入顺序分配 `0..N-1`；合并渠道保留目标已有 position（含缺口），新 key 追加在目标 max+1 之后；写入时 hint 按 `redaction.APIKeyHint` 重算。引用 remap 先精确匹配渠道 ID，再按最长 `sourceID+":"` 前缀处理含冒号渠道 ID 的 route target。旧 bundle 无该表时按无额外 key 处理。
- 已知边界：进程在导入中途被 kill 会留下 `.import-backup`（不参与扫描，下次导入会覆盖）；没有自动恢复。

## 20. 启动迁移（`internal/appdbmigrate`、SQLite 启动 schema）

- 状态：Postgres `schema_migrations`（含 dirty）、SQLite `app_schema_status`、实际表结构。
- 不变式：迁移中断后要么可重试，要么明确报告 dirty；SQLite 的常量版本号不能证明“全部语句已执行”。
- 已知边界：Postgres dirty 需要人工 `force`；SQLite 半应用只能靠表存在性探测。属于运维恢复流程，不是运行期状态机。Postgres 必需表检查包含 `session_summaries` 与 `channel_credentials`，`initSchema` Postgres 分支确保 `channel_credentials` 表与索引存在；SQLite 启动 schema 在 post-column upgrade 步骤创建 `logs` 表达式索引 `tracelog_channel_usage_key_recorded_at`。

## 21. 渠道凭据池（`internal/router/credential_pool.go`）

- 状态：每个多 key 渠道的 `configuredOrder`、运行时 `order`、`rests[credential] = {Until, Kind, Reason}`；`CredentialPoolSize` 为渠道配置的凭据总数，`CredentialOrder` 为配置序号。只有 `CredentialPoolSize > 1` 的渠道进入该状态机；单 key 渠道不创建 pool。
- 事件：配置重载（`ReloadWithCommit`）、额度耗尽标记（`MarkCredentialQuotaExhausted` / `MarkCredentialQuotaExhaustedForTarget`）、冷却到期（惰性，无回调）、操作者重排（`PUT .../credentials/order`）、更换 key、重启。
- 迁移：
  - 初始 `order = configuredOrder`；
  - 额度耗尽：`rests[target]` 写入冷却结束时间（未知则默认 15 分钟，上限 8 天，已有更晚冷却则保留较晚者）；若该 key 之前没有生效中的冷却，把它从 `order` 移到队尾；同时 `sticky.ForgetTarget(route_target_id)`；`MarkCredentialQuotaExhaustedForTarget` 先校验当前 target 的 `Upstream.APIKey` 仍等于失败请求使用的 key 材料，reload 已换 key 时旧请求的额度结果直接丢弃（不冷却新 key），并返回实际生效（clamp/合并后）的冷却结束时间，供事件属性与运行时状态一致；
  - 冷却到期：仅判断 `Until` 是否已过，不改变 `order`（恢复不抢回）；
  - 重载：若配置顺序的相对顺序未变，保留旧 `order`（删除的 key 移除、新 key 追加到尾部）；若相对顺序变化（操作者重排），重置为新的配置顺序；对仍存在且 `Upstream.APIKey` 未变的 key 继承冷却，更换 key 材料的不继承；
  - 重启：全部清零，回到配置顺序。
- 不变式：每个多 key 渠道同一时刻至多有一个 `active` 队首（跳过冷却中的 key）；冷却中的 key 不被选择或重试；同渠道候选只向选择层暴露一个渠道级候选；额度失败移动队列一次（并发重复失败幂等，已有生效冷却时不再重复移动）；队列顺序只受额度耗尽与配置重排影响，普通瞬时错误不改变队列。
- 边界：队列与冷却是进程内状态，不持久化、不跨实例；冷却恢复不会被主动探测，只有下一次选择读取时间判断。
- 决策/Inspector：`buildDecisionTrace` 把冷却中的 key 标为不可选（`filter_reason=credential_quota_rested`，带 `CredentialQuotaRestUntil`），`DecisionTrace.markCredentialStandby` 把同渠道非队首的就绪 key 标为 `credential_standby`（仍可选、可被重试，但不参与首轮选择）。`Selection.RankedIDs` 按渠道队首优先、备用 key 在后的顺序记录候选考察顺序，Explain 用它计算候选 `rank`；`available_at` 取熔断窗口与额度冷却结束时间中最近的未来时间；全部候选冷却时 plan `reason=all_credentials_quota_exhausted`。dry-run 不读写 sticky、不增加 inflight。

## 22. 录制容量状态机（`internal/recorder/guard.go`）

- 状态（每个 `Recorder` 一份）：`normal`、`near`、`hard`、`recovering`、`unknown`（`freeBytesFunc` 读不到余量）。
- 观测：`trace.min_free_bytes > 0` 时 `ensureFreeSpace` 读取缓存样本；同一 Recorder 的 statfs 结果在 `capacityCacheTTL`（5s）内复用，`trace.min_free_bytes = 0` 时不采样、不写事件。样本超过 TTL 才重新 statfs。
- 迁移：`available < minFree` → `hard`；`minFree <= available < minFree + minFree/10` → `near`；读盘失败 → `unknown`；回到 `normal` 时，若上一状态是 `near`/`hard`/`unknown` 则进入 `recovering` 并写一条 info 恢复事件，下一次 normal 样本清回 `normal`（不重复写事件）。
- 事件：状态跳变立即写 `category=capacity` 的 `system_events`；同一状态的连续请求不写容量状态事件，直到 `capacityAlertInterval`（5min）窗口到期才 upsert 一次（`occurrence_count` 累加）。`hard` 与 `unknown` 仍让每次录制检查 fail-closed，`near` 允许继续录制；本节的“不每请求写库”只指容量状态事件，非容量录制失败的生命周期事件仍按请求 upsert（指纹合并）；生命周期事件（`recording_*_failed`）会过滤 `errors.As` 判定为容量类的错误，因此容量类失败只保留单一 `capacity` 事件。若事件写库失败，`recordCapacityAlert`/`recordCapacityEvent` 记 `slog.Warn`，状态与节流窗口照常推进（下一次状态跳变或窗口到期再写）。
- 不变式：状态机只告警与拒绝录制，绝不删除任何已有 cassette；压力事件文案提示运维手动执行 `trajecta db cleanup retention`（默认 dry-run，`--apply` 才删除）。本节的 fail-closed 指 recorder 的录制检查；本地 Responses 入口请求的准备失败返回 500 `internal_error` 并记录 `recording_prepare_failed`（与普通转发一致）。
- 响应体异步写入：每次录制的响应体由一个 `AsyncBodyWriter` 后台 goroutine 顺序写入（队列上限 64 块 / 1 MiB，满时对 `Write` 背压，不丢弃）；请求头、响应头、请求体与小型合成响应仍同步写，保证头先于体与 fail-closed。finalize 在读取/重写 cassette 前必须等待 writer 排空并取得首个写错误；`AbortIncompleteRecording`/`Recorder.Close` 先中止仍被追踪的 writer 再关闭文件。该 writer 只改变写盘时机，不改变 cassette 格式、长度或 masking/usage 语义。
- ENOSPC/EDQUOT 不走状态机采样，而是写入失败分类：prepare/finalize、本地 Responses entry 的 `writeHeader`/`writeBody`、透传响应 separator/header/body、synthetic `count_tokens`/model-info、selection-failure/limit-rejection 辅助直写与内部 model call 响应写入都用 `errors.Is` 识别 `syscall.ENOSPC`/`EDQUOT`（Windows 等价 `ERROR_DISK_FULL`/`ERROR_HANDLE_DISK_FULL`），归类为 `write_no_space`，写 `capacity` 事件（可得的 trace、路径、操作与 errno，不含正文；生产调用方在 trace 索引前通常没有 trace，按指纹合并），关闭并删除半成品文件，返回 `capacityError`（`Unwrap` 保留底层 errno；proxy 路径经 `redactedError` 包裹以脱敏展示文本，`errors.Is/As` 仍经 `Unwrap` 可达），绝不留下截断/半截 cassette。任一路径写失败都会清空 `File` 并停止提交/索引；仅 no-space 写 `capacity` 事件，EIO/EROFS 等非容量写失败或删除失败另写 `recording_write_failed`（`recording.write_failed`）系统事件，容量与写失败事件的路径/原因按 `redaction.MetadataText` 脱敏。本地 entry 的 `writeHeader` 失败不再写出截断 cassette，`writeBody` 失败继续置内存中的 `Meta.Error` 并记 `slog.Error`；透传响应的客户端输出保持不变；辅助失败行仍返回各自原有错误（synthetic `count_tokens` 维持原有 500 错误响应）；内部 model call 响应写失败使该 model call 失败、不索引截断 exchange，并通过 `runtime.RecordingWriteError` 向客户端返回稳定 500 `internal_error`/通用文案（`Failed to record response for this request`；流式已写出事件后以同码/同文案 `response.failed` 收尾），不泄露路径/errno，脱敏明细只留在 `Meta.Error`、审计与系统事件。客户端断开或上游读错误不触发半成品删除，合法前缀 cassette 继续索引并带 `Meta.Error`。`trace.response_body_limit_bytes` 仍在 finalize 检查，超限时删除录制并写 `response_body_too_large` 事件。

## Monitor 会话验证边界

JWT 每次请求经 `internal/auth/session.go` 核对用户启用状态、密码指纹和当前角色；修改密码或禁用用户会使旧登录失效。logout 清除浏览器 cookie，不等于撤销已经泄露的单个 JWT。模型检查不覆盖所有鉴权、网络、文件系统或跨进程故障，不能由模型通过推断完整系统无缺陷。
