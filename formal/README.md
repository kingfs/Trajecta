# formal/ — 隐式状态机的 TLA+ 模型

本目录用 TLA+（Leslie Lamport 提出的时序逻辑规范语言）给 Trajecta 内部那些**没有写在类型系统里、却真实存在**的状态机建模，并用 TLC 模型检查器做穷举搜索。目标不是证明业务正确，而是把“并发交错 / 崩溃恢复 / 重入”这类人工 code review 容易漏掉的路径展开成显式状态空间、反例或不变式。

## 运行

需要 JDK 8+ 与 `tla2tools.jar`：

```bash
mkdir -p .tla
curl -sSLo .tla/tla2tools.jar \
  https://github.com/tlaplus/tlaplus/releases/download/v1.8.0/tla2tools.jar
./formal/run.sh            # WORKERS=4 ./formal/run.sh 可并行
```

`run.sh` 对每个模型断言预期结果：缺陷配置必须找到预期反例，当前实现的固定配置必须通过有界检查。日志落在 `formal/out/`（已 gitignore）。当前共 7 个规范；`run.sh` 断言 16 个检查配置（其中 8 个用于复现缺陷，其余为固定配置）：`RouterHealth`、`JobQueue`、`AnalysisQueue`、`KeyRotation`、`PluginConfig`、`OutputIndices`、`LocalRetry`。

## 模型一览

### `tla/RouterHealth.tla` — 路由健康/熔断/探测名额

| 常量 | 含义 |
|---|---|
| `AtomicAdmission` | `FALSE` 复现审计代码：`canSelect` 与 `onStart` 是两个临界区；`TRUE` 是修复后的原子准入 |
| `ProbationFailureOpens` | `FALSE` 复现审计代码：通道级 probation 探测失败落入 default 分支变 healthy；`TRUE` 是修复后的“失败即重新熔断” |

建模对象：通道级 `healthState ∈ {healthy, degraded, open, probation}`、窗口是否到期、连续失败数、每个 `(target, model)` 的模型级健康、`inflight` / `modelInflight`，以及请求从“选中”到“启动”的间隙。

被检查的不变式：

- `ChannelProbationAdmission` / `ModelProbationAdmission`：probation 窗口最多只有一个在途探测；
- `ProbationFailureNotHealthy` / `ModelProbationFailureNotHealthy`：失败的探测不能把状态带回 healthy。

缺陷配置覆盖的反例类型（日志输出到 `formal/out/`）：

1. **准入竞态**：`RefreshFailure → RefreshSuccess` 让通道进入 probation，随后两个并发 `Select` 都看到 `inflight == 0`，两个请求都被准入。修复：`Target.tryStart` 在持有 `t.mu` 的同一步完成“重验门禁 + 计数器自增”，选择循环在失去名额时把该目标移出本轮候选并重新选择。
2. **通道级探测失败被当成健康**：`Select → Start → RefreshFailure(open) → RefreshSuccess(probation) → Complete(FALSE)` 的终态是 `healthy`，而模型级同一事件是 `open`。修复：`Target.onFinish` 增加 `probation && healthFailure → open` 分支。
3. **准入循环的规范化**：窗口到期用 `now >= openUntil`，与 `canSelect` 的 `now < openUntil` 判定对齐，避免“状态 open 但可选中”的决策轨迹。

### `tla/JobQueue.tla` — 解析任务账本与 NATS 投递

建模对象：`parse_jobs` 单条 trace 的账本状态（`queued`、`running`、`parsed`、`degraded`、`failed`；`attempts`、`last_error`、`priority` 中模型只保留 `attempts` 与状态）以及一个 broker 投递槽（无消息 / 待投递 / 处理中）；`MaxAttempts` 对应 `analysis.queue.parse_max_attempts`。当前只支持单实例：`keyedMutex` 串行化同一 trace 的投递，模型据此把重复消息折叠为一个投递槽，不建模跨实例并发。

迁移：入队/重入队（非 `running` 行重置为 `queued`、`attempts=0`；`running` 行保持不变，包括 attempts）、relay 补发 `queued` 行、投递开始（`StartParseJob`，`attempts+1` 并成为本次投递令牌）、开始前发现 attempts 已耗尽（`MarkParseJobFailed`）、`SaveObservationAndDerived` 原子写入 `parsed`、findings 失败转 `degraded` 与成功 `SaveFindings` 修复回 `parsed`、成功 ack、失败在 cap 内回到 `queued` 并延迟重投、失败达到 cap 转 `failed`、`ctx` 中断调用 `ReleaseParseJob` 回到 `queued` 并回退本次 attempt、handler 崩溃后重投（保留已消耗 attempts）、终态行的消息被 ack 丢弃。

被检查的不变式：

- `StatusInVocabulary`：`parse_jobs.status` 只出现状态机认识的取值；
- `AttemptsWithinCap` / `RunningWithinCap`：attempts 不超过上限，`running` 至少有一次 attempt；
- `FailedOnlyAtCap`：只有 attempts 达到上限才会进入 `failed`；
- `QueuedBelowCap`：`queued` 行 attempts 始终低于上限（可被下一次投递启动）；
- `InflightOwnsAttempt`：处理中投递持有的令牌等于当前 attempts；
- `CompletionFromCurrentAttempt`：`parsed`/`degraded` 的最后完成令牌与 `failed` 的最后失败令牌都等于当前 attempts；
- `TerminalHasAttempts`：终态至少消耗过一次 attempt。

模型只检查当前单实例实现的账本与重投交错，**不**建模 NATS `MaxDeliver` 耗尽、队列存储丢失、数据库错误注入、inline reanalysis 对 `parse_jobs` 的旁路写，也不对跨实例并发作保证；这些边界由 `docs/NATS_QUEUE.md` 与 `docs/STATE_MACHINES.md` 说明，失败/取消/重投路径由 Go 测试覆盖。

### `tla/AnalysisQueue.tla` — 重分析任务账本与 NATS 投递

建模对象：`analysis_jobs` 单任务（`queued`、`running`、`completed`、`failed`、`canceled`；`attempts`）与投递阶段（`idle`、`pending`、`inflight`、`inline`）。`AttemptLimit` 只是有界模型检查的尝试次数上界，**不是**实现中的重试上限——分析任务没有业务重试上限。

迁移：三条创建路径（排队已发布、排队待 relay 补发、inline 创建即 `running`/`attempts=1`）、relay 发布、`StartAnalysisJob`（`queued`/`running` → `running`、`attempts+1`）、完成、非 ctx 失败、`ctx` 中断释放回 `queued`（attempts 不变）、失败状态未能落库时的重投、broker handler 崩溃后重投、inline handler 崩溃（没有消息可重投，行保持 `running`）、操作员取消（`queued`/`running` → `canceled`）以及取消后消息/处理者的收尾。

被检查的不变式：

- `StatusInVocabulary`：`analysis_jobs.status` 只出现状态机认识的取值；
- `ExecutingTokenMatches`：处理中或 inline 执行持有的令牌等于当前 attempts；
- `CompletionFromCurrentToken`：`completed`/`failed` 由当前 attempts 令牌写入；
- `TerminalIsIdle`：完成/失败后没有消息或处理者仍在占用；
- `CanceledHasNoCompletion`：取消前从未完成或失败；
- `RunningHasAttempts`：`running` 行至少启动过一次。

边界与 `JobQueue.tla` 相同：不建模 `MaxDeliver` 耗尽、队列存储丢失、数据库写入失败注入与跨实例并发；`AttemptLimit` 仅用于有限状态搜索，inline 崩溃后的 `running` 残留是模型保留的已知状态，不对活性作断言。

### `tla/KeyRotation.tla` — 本地密钥轮换的崩溃窗口

参数 `Safe`：

- `FALSE`：旧实现只保留新 key，随后才重加密行；
- `TRUE`：keyring 先写入新旧两把 key。

不变式 `EveryRowDecryptable`（每一行密文所用的 key 仍在 keyring）、`ActiveKeyPresent`、`FileKeyPresent`。反例是一次 `Crash` 落在“写新 key”和“重加密”之间；修复后的逐状态检查覆盖崩溃发生在任意一步。

### `tla/PluginConfig.tla` — 两个并发插件 PATCH

参数 `Atomic`：

- `FALSE`：读整份文档与写整份文档是两个动作；
- `TRUE`：读改写在一个事务动作内完成。

不变式 `BothApplied`：两个请求都成功后，两个插件都必须处于启用状态。

### `tla/OutputIndices.tla` — Responses 的三类流式 item

参数 `Lazy`：

- `FALSE`：reasoning 首次出现时平移 text/tool 索引；
- `TRUE`：每个 item 首次启动时领取索引，终身不变。

不变式 `IndexStable`（已启动 item 的当前索引等于它宣布的索引）和 `IndicesUnique`（不同 item 不共用索引）。

### `tla/LocalRetry.tla` — 本地 Responses 的重试活性

参数 `RetryEnabled`：

- `FALSE`：旧实现只选一次、不重试；
- `TRUE`：排除已试候选、退避、预算内重开一轮。

安全性由 `Emit` 之后的 `Retry` 守卫表达（客户端已看到事件就不能重试）；被检查的活性属性 `EventuallySuccess` 是“若从未向客户端发过事件，可重试请求最终必须成功”，旧实现会在这里失败。

## 模型边界

TLA+ 模型是**有界抽象**：真实时间被离散成 `Tick`，数据库隔离级别、HTTP 字节流、磁盘写入顺序都被抽象掉。它证明的是“在这组交错下不变式是否可能被破坏”，不是“Go 代码逐行等价”。因此：

- 本目录保留的缺陷配置都先在 Go 代码里复核（见 [状态机说明](../docs/STATE_MACHINES.md) 的实现与验证入口）；`JobQueue`/`AnalysisQueue` 只保留当前实现的固定配置，其余并发/失败边界由 Go 测试覆盖；
- 修复后仍可能有模型未覆盖的缺陷，模型不替代 race test 与集成测试；
- 新增状态转换时，先改模型再改代码，避免模型与实现悄悄分叉。
