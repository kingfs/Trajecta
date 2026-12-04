# 隐式状态机清单

本文记录代码里“没有集中声明、但真实决定行为”的状态机：状态变量藏在哪里、哪些事件驱动迁移、必须成立的不变式是什么、由哪段代码执行。它是 [`formal/`](../formal/README.md) 中 TLA+ 模型的文字对照，也是审查并发/崩溃路径时的入口。

约定：**健康/队列等内存状态是“进程内状态机”**，重启即归零；数据库行是“持久状态机”，必须能跨崩溃恢复。二者交界处（claim、完成、reclaim）是最容易出错的地方。

## 1. 转发请求生命周期（`internal/proxy/handler.go`）

- 状态：`triedIDs`、`roundCandidateCount`、`retryAttempt`、`retryDeadline`、`waitSlotHeld`、每次尝试的 limiter lease。
- 事件：选择成功/失败、转换失败、本地录制准备失败、上游传输错误、可重试状态码、退避、客户端取消。
- 迁移：`选择 → 获取 limiter lease → 发送 → Complete/Release → 下一候选 | 新一轮 | 返回`。每轮恰好一次 `Complete` 或 `Release`。
- 不变式：
  - 一个客户端请求最多持有一个 limiter lease（按尝试释放，不能把重试次数累加成并发占用）；
  - 本地错误不产生上游健康惩罚（`Outcome.RequestError`）；
  - 客户端断开标记 `ClientCanceled`，不打开熔断；
  - 失败尝试的 cassette 被删除，最终只保留一次录制。
- 本次修复：retry 循环按轮释放 lease；本地录制/构建失败标记 `RequestError`；客户端断开的 cassette 标注 `client disconnected...`；cassette 写入失败（separator/header/body）写入 `Meta.Error` + `recording.failed` 事件。
- 残余：`/v1/responses` 本地运行时没有跨上游重试（`responses_server.go` 只选一次）；这是能力差异，不是状态机漏洞。

## 2. 渠道（target）健康与模型健康（`internal/router/router.go`）

- 状态：目标级 `healthState ∈ {healthy, degraded, open, probation}`、`openUntil`、`consecutiveFailures`、`errorRate`、`timeoutRate`；模型级同样的字段存于 `modelHealth[model]`。
- 事件：成功、目标级失败、模型级失败、客户端取消、窗口到期、探测/发现刷新成功或失败、配置重载。
- 迁移要点：
  - `probation && success → healthy`；`probation && healthFailure → open`（本次修复，此前会落到 healthy）；
  - `open` 到期提升为 `probation`，边界用 `now >= openUntil`，并清空 `openUntil`；
  - 模型级失效不污染兄弟模型，也不污染目标级计数；
  - 配置重载继承 `modelHealth`（本次修复，此前任何管理写入都会清空模型熔断）。
- 不变式：open 且未到期不可选；probation 最多一个在途探测；健康迁移必须有同作用域证据。
- 验证：`formal/tla/RouterHealth.tla`；回归测试 `internal/router/health_invariants_test.go`。

## 3. Probation 准入名额（`Target.tryStart`）

- 状态：`inflight`、`inflightStreaming/NonStream`、`modelInflight`。
- 事件：选择命中候选、启动请求、完成/取消释放。
- 迁移：候选过滤（只读检查）之后，选择的最后一步调用 `tryStart`，在**同一个 `t.mu` 临界区**内重验 open/probation 门禁并自增计数；失败则把该目标移出本轮池并重新选择。
- 不变式：通道 probation 的在途探测 ≤ 1；模型 probation 的在途探测 ≤ 1。
- 本次修复：此前 `canSelect` 与 `onStart` 分两次加锁，并发调用可同时通过。
- 验证：`RouterHealth` 的 `ChannelProbationAdmission` / `ModelProbationAdmission`；`TestProbationAdmissionIsAtomic`。

## 4. Sticky 绑定（`internal/router/sticky.go`）

- 状态：`map[(session, model)]{targetID, expiresAt}`，仅内存，上限 100k。
- 事件：miss→bind、hit、spill（绑定的目标忙，兄弟请求按成本另选但不改绑定）、rebalance（成本比超过阈值后重绑）、hold（目标在本轮排除集，保留绑定）、break（目标不在候选池）、TTL 到期、容量淘汰。
- 不变式：绑定只指向当前候选集里存在且可选的 `route_target_id`；retry 排除不重写绑定；TTL 滑动且不回退。
- 已知边界：同一 `(session, model)` 的**首次并发**请求可能都 miss 并各自 Bind，后写者生效；这是 best-effort 亲和，不是一致性约束。

## 5. 限流器（`internal/limit/limiter.go`）

- 状态：`map[key]{inflight, queued, notify}`；键为 `global`、header、`channel:`、`route_target:`、`credential:`。
- 事件：Acquire（直接通过 / 入队 / 拒绝）、等待唤醒、ctx 取消、Release（once）。
- 不变式：`inflight ≤ MaxConcurrent`、`queued ≤ MaxQueued`、等待取消后计数归零、state 仅在空闲时删除。
- 本次修复：调用方不再 `defer` 每个尝试的 lease；否则一次重试 3 次会占 3 个名额。

## 6. 解析任务队列（`internal/store/job_store.go`、`observeworker`）

- 状态：`status ∈ {queued, running, parsed, failed}`、`priority ∈ {fresh, backfill}`、`attempts`、`updated_at`（claim 租约）。
- 事件：入队/重入队（fresh 录制、历史扫描、资源回填、导入）、claim（`UPDATE ... RETURNING`，attempts+1）、完成、失败（attempts 与上限比较）、stale reclaim、进程崩溃。
- 迁移与不变式：
  - 入队不得把 `running` 行打回 `queued`，也不得清零 attempts/刷新租约（本次修复）；
  - `SaveObservation` 只把任务写成 `parsed`，绝不写 `unsupported`（本次修复；后者不可 claim 也不可 reclaim）；
  - 完成/失败/释放都要求 `status='running' AND attempts=claim.attempts`（本次修复），陈旧 worker 的写入被忽略；
  - fresh 与 backfill 分车道 claim，fresh 不被历史队列饿死；
  - 5 分钟未更新的 running 行可被 reclaim；真正活过 5 分钟的 worker 可能重复解析（幂等），但不能再改写新 claim 的状态。
- 验证：`formal/tla/JobQueue.tla`；`internal/store/job_invariants_test.go`。

## 7. 分析任务队列（`analysis_jobs`）

- 状态：`queued / running / completed / failed / canceled`。
- 事件：异步入队、worker claim、HTTP 同步执行、完成、失败、取消、stale reclaim、进程重启。
- 迁移与不变式：
  - 同步执行路径创建任务时即为 `running`（attempts=1、started_at 已填），worker 只 claim `queued`，因此同一任务只有一个执行者（本次修复）；
  - `completed/failed` 只在 `status='running'` 时生效，取消后晚到的完成不会复活任务；
  - worker 启动时与运行中每 60 秒 reclaim stale；关闭时把已 claim 未执行的批次释放回队列（本次修复，此前只在启动时 reclaim，SIGTERM 前后 claim 的任务会永久卡住）。
- 验证：`TestAnalysisJobCancelBeatsCompletion`、`TestAnalysisJobHasOneOwner`、`TestAnalysisJob...` 及 `reanalysis` 包测试。

## 8. 历史扫描游标（`analysis.backfill`）

- 状态：`ProjectThrough`、`ProjectThroughTrace`、`CompletedAt`，存于 `app_settings`。
- 事件：planner 每 30 秒补队列、chunk 入队成功、候选为 0、队列 PATCH 修改 scope。
- 不变式：游标单调向更旧时间推进；只有“候选为 0”才置 `CompletedAt`；`Queued==0` 时不推进，避免跳过窗口。
- 已知边界：游标会越过仍在队列中的 trace；这些 trace 的解析失败不会触发重新归因。属于派生数据完备性问题，不影响转发/存储安全。

## 9. 派生汇总刷新（`session_summaries`）

- 状态：进程内待刷新集合 + 2 秒 ticker 兜底；写路径只登记，不自行聚合。
- 不变式：一次写入一定会被后续 drain 看到（信号缓冲 1，且发送发生在插入之后）；读取方可接受亚秒级滞后。
- 已知边界：`StartDerivedRefresh` 的 stop 闩锁使同一进程内不能重启 flusher（当前没有调用方需要）。

## 10. 凭据遮蔽事件对账（`ReconcileCredentialMaskEvents`）

- 事件：serve 启动与每 5 分钟运行；按 trace 补缺失的 `credential_masked` 系统事件。
- 不变式：幂等（`ON CONFLICT DO NOTHING`），不覆盖已有 occurrence 状态。

## 11. 流式还原链（`pkg/secretmask/restore.go`）

- 状态：`buf`、`cursor`、`frag{fake, real, start, matched, gap, runs}`、EOF/error。
- 事件：完整命中（直接改写）、候选未决（withhold）、首段达到阈值（开链）、后续段命中/超 gap（继续/放弃）、遇到另一个完整 fake（丢弃链）、EOF（释放未完成链）。
- 不变式：**要么完整还原，要么原样释放**；任何情况下都不改写未凑齐的 run；相似文本最多被 holdback `chainMaxGap` 字节。
- 本次修复：`chainEntry` 对恰好 `chainLongFake` 长度的 fake 使用长阈值（`>=` 而非 `>`）。
- 验证：`pkg/secretmask` 现有 restore/stream 测试；本次未新增模型（该机器已有高密度单测）。

## 12. SSE / Responses 输出（`pkg/xir/stream`、`internal/responses`）

- 状态：frame 组装、`wrote` 标志、输出项索引、reasoning/text/function 三个流。
- 不变式：终态事件之后不再写字节；每个输出项的 added/delta/done 使用同一 index。
- 本次修复：半写出的 `event:` 帧也把 `wrote` 置真，避免在半个终态帧后追加 JSON 错误体。
- 本次修复：输出索引改为惰性分配——reasoning / message / function call 各自在第一次产出时领取索引，added/delta/done 不再改变；最终 `output` 按领取顺序排列。先 content 后 reasoning 的 provider 不会再出现同一个 item 两个索引。

## 13. 配置事务与路由发布（`store.ConfigurationTransaction`、`Router.ReloadWithCommit`）

- 状态：SQL 事务、`configMu → upstreamMu → reloadMu → router.mu`、内存 `targets`。
- 事件：管理写入、模型识别、导入、启动。
- 不变式：先 commit 再 publish；commit 失败不发布；发布快照不描述被回滚的配置；事务内不得嵌套事务。
- 本次修复：`/api/provider-model-detect` 也改为在事务内 `ReloadWithCommit`，不再“先提交、reload 失败再返回 500”。

## 14. 渠道探测与模型可用性（`internal/channel`）

- 状态：`channel_configs.last_probe_at`（成功探测锚点）、`channel_models.last_probe_at/last_seen_at`、`enabled`、probe runs。
- 事件：手动探测、模型启用时的自动识别、并发探测、探测失败。
- 不变式：较旧的探测结果不能覆盖较新的锚点；失败探测不移动锚点。
- 本次修复：按 channel 串行化探测（进程内），使完成顺序等于开始顺序；此前两个 Monitor 标签页即可让旧结果把仍在服务的模型标记为 removed。
- 已知边界：探测网络 I/O 仍在配置事务内执行，慢探测会阻塞其它管理写入；跨进程（多个 serve）没有分布式 fence。

## 15. 插件开关（`plugins.channels` / `plugins.detectors`）

- 状态：`app_settings` 中的整份 JSON 文档 + detector 的原子快照。
- 事件：PATCH、编译/校验、republish、失败回滚、`plugin_in_use` 检查。
- 不变式：编译失败不替换快照；`AlwaysOn` 不可禁用；热路径插件仍有映射时返回 409。
- 本次修复：PATCH 的读改写放进 `ConfigurationTransaction`，与渠道写共用配置锁；检测插件先编译候选快照，提交后原子安装，消除了“写库成功但发布失败”的中间态。

## 16. TLS 证书（`internal/tlscert`）

- 状态：DB 中的 `tls.certificate`（私钥密封）、`/certs/active.crt|key`、`lastReloadAt/Error`。
- 事件：导入、启动 Sync、Caddy `/load` 成功/失败。
- 不变式：上传的证书先通过校验；reload 失败被记录且旧字节仍可用；并发导入不交叉写 cert/key。
- 本次修复：`writeMu` 串行化 Import/Sync 的“写文件—写库—reload”。
- 已知边界：`active.crt` 与 `active.key` 是两次 rename，进程在两次 rename 之间崩溃仍可能留下不匹配的一对；恢复靠重新上传或备份。

## 17. 本地密钥轮换（`store.RotateLocalSecretKey`）

- 状态：本地 secret 文件、`*.bak.<ts>`、所有密文列。
- 事件：rotate 命令、崩溃、运行中的 serve。
- 本次修复：keyring + `tlsec:v2:<key-id>` 信封。轮换先把新旧 key 原子写入 `trace_index.keys.json`，再重加密渠道、TLS 与凭据遮蔽审计行，最后更新兼容用的 `trace_index.secret`；旧 key 保留，任意一步崩溃或运行中 rotate 都可读。触发方式仍然只有运维手动执行 `trajecta db secret rotate`，没有自动轮换。
- 已知边界：keyring 会保留退役 key，需要运维在确认无旧密文后手动清理；Monitor JWT 由活动 key 派生，轮换会使现有登录失效（安全预期）。

## 18. 登录限流（`monitor/server_auth.go`）

- 状态：`map[host|username]{windowStart, failures, blockedUntil}`。
- 事件：登录失败累加、成功 reset、窗口过期、容量淘汰。
- 不变式：容量上限不能清除仍然生效的 block。
- 本次修复：超限时优先淘汰最旧的非 block 条目，只有全部都是 block 时才淘汰最旧的 block；此前直接清空整张表，4097 个不同用户名即可重置封禁。

## 19. 导入/导出（`internal/transfer`）

- 状态：bundle 条目、事务内逐表 merge、cassette 文件、backup 文件。
- 事件：dry-run、apply、冲突跳过、事务回滚、进程中断。
- 不变式：导入幂等、不删除；回滚后磁盘与索引一致；同一 trace/path 冲突被跳过而不是让唯一索引中断整个导入。
- 本次修复：覆盖已有 cassette 前先移到 `.import-backup`，回滚时恢复；同时按 `trace_id` 检测冲突（此前只按 `path`，会撞 `logs_trace_id_key`）。
- 已知边界：进程在导入中途被 kill 会留下 `.import-backup`（不参与扫描，下次导入会覆盖）；没有自动恢复。

## 20. 启动迁移（`internal/appdbmigrate`、SQLite 启动 schema）

- 状态：Postgres `schema_migrations`（含 dirty）、SQLite `app_schema_status`、实际表结构。
- 不变式：迁移中断后要么可重试，要么明确报告 dirty；SQLite 的常量版本号不能证明“全部语句已执行”。
- 已知边界：Postgres dirty 需要人工 `force`；SQLite 半应用只能靠表存在性探测。属于运维恢复流程，不是运行期状态机。

## 修复优先级与证据

| 编号 | 机器 | 证据 | 状态 |
|---|---|---|---|
| 1 | 通道/模型熔断 | `RouterHealth` 反例 + `TestFailedProbationProbeReopensChannel` | 已修复 |
| 2 | Probation 准入 | `RouterHealth` 反例 + `TestProbationAdmissionIsAtomic` | 已修复 |
| 3 | 重试路径熔断重置 | `TestRefreshDiscoveryNowDoesNotHealCircuits`；`ProbeAfterRetry` 按目标放行 | 已修复（限定到本轮尝试过的目标） |
| 4 | 解析队列 re-enqueue / 陈旧写入 / 状态词表 | `JobQueue` 三个反例 + `job_invariants_test.go` | 已修复 |
| 5 | 分析队列双执行 / 卡死 / 取消复活 | `TestAnalysisJobHasOneOwner`、`TestAnalysisJobCancelBeatsCompletion` | 已修复 |
| 6 | limiter lease 泄漏 | 代理 e2e 重试用例 + 代码路径审查 | 已修复 |
| 7 | 探测乱序 | 按 channel 串行化 | 已修复 |
| 8 | 导入回滚 / trace 冲突 | `internal/transfer` 测试 | 已修复 |
| 9 | 登录限流清表 | `internal/monitor` 测试 | 已修复 |
| 10 | 密钥轮换崩溃窗口 | `secret_keyring_test.go` 的“中断轮换”与“连续轮换”用例 | 已修复（keyring + v2 信封） |
| 11 | 插件开关丢更新 | `TestConcurrentPluginPatchesDoNotLoseUpdates`、`TestConcurrentDetectorPatchesDoNotLoseUpdates` | 已修复（ConfigurationTransaction + 编译后原子安装） |
| 12 | Responses 输出索引平移 | `TestStreamOutputIndicesStayStableWhenContentPrecedesReasoning` | 已修复（惰性索引分配） |
| 13 | 本地 Responses 无重试 | `TestLocalResponsesRetriesRetryableChatStatus` | 已修复（共享重试语义） |
