# formal/ — 隐式状态机的 TLA+ 模型

本目录用 TLA+（Leslie Lamport 提出的时序逻辑规范语言）给 Trajecta 内部那些**没有写在类型系统里、却真实存在**的状态机建模，并用 TLC 模型检查器做穷举搜索。目标不是证明业务正确，而是把“并发交错 / 崩溃恢复 / 重入”这类人工 code review 容易漏掉的路径展开成显式反例。

## 运行

需要 JDK 8+ 与 `tla2tools.jar`：

```bash
mkdir -p .tla
curl -sSLo .tla/tla2tools.jar \
  https://github.com/tlaplus/tlaplus/releases/download/v1.8.0/tla2tools.jar
./formal/run.sh            # WORKERS=4 ./formal/run.sh 可并行
```

`run.sh` 对每个模型断言预期结果：缺陷配置必须找到预期反例，受保护配置必须通过有界检查。反例日志落在 `formal/out/`（已 gitignore）。当前共 6 个规范、11 个反例配置：`RouterHealth`、`JobQueue`、`KeyRotation`、`PluginConfig`、`OutputIndices`、`LocalRetry`。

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

### `tla/JobQueue.tla` — 解析/分析任务队列

| 常量 | 含义 |
|---|---|
| `AtomicEnqueue` | `FALSE` 复现 `ON CONFLICT ... SET status='queued'` 把 running 行打回队列；`TRUE` 是带 running 守卫的 upsert |
| `SyncClaimGated` | `FALSE` 复现 HTTP 同步执行路径的 `MarkAnalysisJobRunning` 无守卫；`TRUE` 是“创建即 running” |
| `OwnershipChecked` | `FALSE` 复现按 id 无条件写完成/失败；`TRUE` 是 claim token（attempts）CAS |
| `SaveObservationKeepsStatus` | `FALSE` 复现把 observe 的 `unsupported` 状态写进 `parse_jobs.status`；`TRUE` 是仅写 `parsed` |
| `OverrunPossible` | 是否允许一个仍存活的 worker 被 stale reclaim 抢走；用于分别检查“重复执行”和“陈旧写入” |

被检查的不变式：

- `AtMostOneExecutor`：同一行最多一个执行者；
- `StatusInVocabulary`：`parse_jobs.status` 只出现状态机认识的取值；
- `CompletionFromCurrentClaim`：`parsed`/`failed` 必须由当前 claim 写入。

TLC 反例：

1. `Enqueue → Claim(w1) → Enqueue(backfill) → Claim(w2)`：w1、w2 同时执行同一行；根因是 re-enqueue 把 running 重置为 queued 并清零 attempts。
2. `Claim(w1) → SaveObservation("unsupported")`：行进入既不可 claim、也不可 reclaim 的 `unsupported`（进程在 upsert 与 `MarkParseJobDone` 之间崩溃即触发）。修复后该列只写 `parsed`。
3. `Claim(w1) → SyncMarkRunning(w2) → Complete(w1)`：w2 已把 attempts 推进到 2，w1 仍按 id 把行写成 `parsed`。修复：`MarkParseJobDone` / `RequeueOrFailParseJob` / `ReleaseParseJob` 都要求 `status='running' AND attempts=claim.attempts`。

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

- 本目录的反例都先在 Go 代码里复核（见 [状态机说明](../docs/STATE_MACHINES.md) 的实现与验证入口）；
- 修复后仍可能有模型未覆盖的缺陷，模型不替代 race test 与集成测试；
- 新增状态转换时，先改模型再改代码，避免模型与实现悄悄分叉。
