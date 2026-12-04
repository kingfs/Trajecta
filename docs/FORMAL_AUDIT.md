# 隐式状态机审计结果（第二轮）

审计基线：`main` @ `1a8e9bb2`。修复分支：`formal/tla-state-machines`，提交 `cc8da1a4`（第一批）与 `c2bfe6f3`（第二批）。本文回答两个问题：上一轮发现的问题哪些真正修了，以及重新跑 TLA+ 后模型是否还找得到反例。

结论先说：**不是全部都修了**。两轮共记录 57 条问题（同一根因的条目已合并），已修复 34 条、部分修复 2 条、明确未修复 19 条、按设计保留 2 条。未修复项集中在“派生数据完备性、配置写入的跨进程语义、少数协议边界”，不影响已修复的并发安全与崩溃恢复不变式。

## 一、修复状态总表

### 路由、健康与限流

| ID | 问题 | 状态 | 证据 / 残余 |
|---|---|---|---|
| R1 | 重试路径 `RefreshNow` 重置所有熔断 | 已修复（按目标范围） | `ProbeAfterRetry` 只对本轮失败目标放行；`TestRefreshDiscoveryNowDoesNotHealCircuits`、`TestProbeAfterRetryOnlyReopensTriedTargets` |
| R2 | 本地录制失败按上游 500 计健康 | 已修复 | `Outcome.RequestError` |
| R3 | probation 准入 check-then-act | 已修复 | `Target.tryStart`；TLA `ChannelProbationAdmission`；`TestProbationAdmissionIsAtomic` |
| R4 | 每次重试持有一个 limiter lease | 已修复 | 按轮释放；代理 e2e 重试用例 |
| R5 | 通道 probation + 失败回落 healthy | 已修复 | `onFinish` 的 probation 失败分支；TLA `ProbationFailureNotHealthy` |
| R6 | sticky 首次并发请求各自 Bind | **未修复** | 仍为 last-writer-wins；属于 best-effort 亲和，不是一致性约束 |
| R7 | 配置重载清空每模型熔断 | 已修复 | `inheritRuntimeState` 深拷贝 `modelHealth`；`TestReloadCarriesPerModelHealth` |
| R8 | 模型发现无超时且在配置事务内 | **未修复** | 仅非 `configuredModelsOnly` 路径可达，生产库管渠道不走 |
| R9 | `Explain` 的 dry-run 会 promote 健康状态 | **未修复** | promotion 是单调的，但 dry-run 仍改动内存 |
| R10 | 窗口边界/report 过期 `openUntil` | 已修复 | `now >= openUntil` 提升并清空；`TestElapsedWindowPromotesAtTheBoundary` |
| R11 | 401/403 不计健康、404 无限重试等 | 按设计保留 | 401/403 是凭据/权限问题，改健康会掩盖配置错误；404 重试与 pass-through 一致 |

### 解析/分析任务与回填

| ID | 问题 | 状态 | 证据 / 残余 |
|---|---|---|---|
| V1 | 分析任务只在启动时 reclaim | 已修复 | 运行中每 60 秒 reclaim + 关停释放；`reanalysis/worker.go` |
| V2 | 同步分析与 worker 双执行 | 已修复 | 同步路径创建即 `running`；TLA `AtMostOneExecutor`；`TestAnalysisJobHasOneOwner` |
| V3 | 重入队把 running 打回 queued | 已修复 | upsert 带 running 守卫；TLA `AtMostOneExecutor`；`TestEnqueueDoesNotDemoteRunningParseJob` |
| V4 | `parse_jobs.status='unsupported'` 卡死 | 已修复 | 只写 `parsed`；TLA `StatusInVocabulary`；`TestSaveObservationNeverStrandsAJob` |
| V5 | 完成/失败没有 claim token | 已修复（parse）/部分（analysis） | parse 四个转换都校验 attempts；analysis 只校验 `status='running'`，stale reclaim 后仍可能写新 claim |
| V6 | reclaim 不退还尝试次数 | **未修复（有意）** | 崩溃循环不应无限重试；预算被消耗是安全阀 |
| V7 | 回填游标越过在途/失败 trace | **未修复** | 派生项目归属可能缺行，不影响转发与证据 |
| V8 | 回填 scope 变更不清 `CompletedAt` | **未修复** | 需在 PATCH 时按 scope 版本失效 |
| V9 | 队列策略 PATCH 整文档丢更新 | **未修复** | 与插件旧问题同型；应复用 revision/CAS 或 ConfigurationTransaction |
| V10 | 取消后晚到完成复活任务 | 已修复 | 完成/失败仅对 `running`；`TestAnalysisJobCancelBeatsCompletion` |
| V11 | `StartDerivedRefresh` 停止后不能重启 | **未修复** | 当前无调用方需要重启 |
| V12 | 会话分析内联执行子任务双跑 | 已修复 | 子任务也走“创建即 running” |

### 请求、流式与录制

| ID | 问题 | 状态 | 证据 / 残余 |
|---|---|---|---|
| P1 | cassette 写失败静默截断 | 已修复 | separator/header/body 错误写 `Meta.Error` + `recording.failed` |
| P2 | 客户端断开的录像看起来完整 | 已修复 | `client disconnected before the response completed` |
| P3 | 重试循环持有多个 limiter lease | 已修复 | 同 R4 |
| P4 | 本地入口录像准备失败仍无记录地服务 | **未修复** | 可用性优先；无 trace 可标记 |
| P5 | 本地入口 `finalize` 未 defer | 已修复 | `defer tee.finalize()` |
| P6 | 本地 Responses 无重试/故障转移 | 已修复 | 排除集、退避、预算、scoped probe；TLA `EventuallySuccess`；`TestLocalResponsesRetriesRetryableChatStatus` |
| P7 | 本地路径不标记 ClientCanceled | 已修复 | 三个 `Complete` 都带 `ctx.Err()` |
| P8 | 本地失败 model-call 元数据全零 | 已修复 | 补 `StatusCode/ContentLength/IsStream` |
| P9 | `prefer_local` + runtime 构建失败直接 502 | **未修复** | 应在构建失败时回退 native 候选 |
| P10 | 先 content 后 reasoning 导致索引平移 | 已修复 | 惰性分配；TLA `IndexStable`/`IndicesUnique`；回归测试 |
| P11 | chaos delay 每次尝试重复、忽略取消、跳过本地路径 | **未修复** | 测试工具属性，优先级低 |
| P12 | PEM `chainEntry` 对 256 字节 fake 用短阈值 | 已修复 | `>=` |
| P13 | reasoning done 晚于 message done | 已修复 | reasoning done 提前到 text done 之前 |
| P14 | 半写出的 SSE 帧后仍追加 JSON 错误 | 已修复 | `wrote` 在 event 行后置真 |
| P15 | SSE 解码 CR 落在 64KiB 边界 | **未修复** | 仅影响字节级消费者 |
| P16 | 丢弃重试 cassette 的 `Remove` 错误被忽略 | 已修复 | 记录 warning |
| P17/P18 | finalize/入队失败无 trace 级信号 | **未修复** | 只有 `slog.Error`；应写系统事件 |

### 控制面

| ID | 问题 | 状态 | 证据 / 残余 |
|---|---|---|---|
| F1 | 旧探测覆盖新锚点，模型被标 removed | 已修复（进程内） | 按 channel 串行化；跨进程无 fence |
| F2 | 导入回滚删除新文件但不恢复被覆盖文件 | 已修复 | `.import-backup` + 回滚恢复 |
| F3 | 密钥轮换崩溃窗口 | 已修复 | keyring + `tlsec:v2:<id>`；TLA `EveryRowDecryptable`；中断/连续轮换测试 |
| F4 | TLS 文件先于 DB、cert/key 非原子 | 部分修复 | `writeMu` 串行化；两次 rename 的崩溃窗口仍在 |
| F5 | 插件 PATCH 丢更新 / 回滚错误被忽略 | 已修复 | `ConfigurationTransaction` + 编译后原子安装；TLA `BothApplied` |
| F6 | `plugin_in_use` 与渠道创建竞争 | 已修复 | 统计与写入同事务 |
| F7 | 探测网络 I/O 在配置事务内、502 可提交半状态 | **未修复** | 慢探测阻塞管理写；半执行行可能被 commit |
| F8 | 导入只按 path 检测，撞 `trace_id` 唯一索引 | 已修复 | 增加 trace_id 冲突跳过 |
| F9 | 配置重载清空模型熔断 | 已修复 | 同 R7 |
| F10 | 模型识别先 commit、reload 失败返回 500 | 已修复 | 事务内 `ReloadWithCommit` |
| F11 | 任意 404 变成决定性 `supports_*=false` | **未修复** | 反向代理 404 会误判能力 |
| F12 | 登录限流容量满时清空整表 | 已修复 | 只淘汰最旧非封禁项 |
| F13 | JWT 无服务端撤销，logout 只清 cookie | **未修复** | 需 session epoch/jti |
| F14 | `ResetPassword` 顺带解禁用户 | **未修复** | 产品语义待定 |
| F15 | 渠道 `proxy_json.enabled=false` 仍跟随系统代理 | 按设计保留 | 文档已明确“disabled 跟随系统策略” |
| F16 | Postgres dirty migration / SQLite 半应用 | **未修复** | 运维恢复流程，非运行期状态机 |

## 二、第二轮 TLA+ 结果

新增四个模型，连同原有两个一起跑 `./formal/run.sh`：

| 模型 | 审计基线反例 | 修复后 |
|---|---|---|
| `RouterHealth` | 3（probation 准入、通道探测失败变 healthy、模型级准入） | 通过 |
| `JobQueue` | 3（重复执行、状态词表、陈旧完成覆盖新 claim） | 通过 |
| `KeyRotation` | 1（崩溃后行密文的 key 不在 keyring） | 通过 |
| `PluginConfig` | 1（两个 PATCH 丢一个） | 通过 |
| `OutputIndices` | 2（同一 item 索引改变、不同 item 共用索引） | 通过 |
| `LocalRetry` | 1（可重试错误直接终结，活性） | 通过 |

共 11 个反例，修复后的 6 组配置全部穷举通过。新增模型对应本轮改动的状态机：

- `KeyRotation`：把“keyring 是否仍含行密文所用 key”变成显式不变式，崩溃是普通动作；
- `PluginConfig`：把“读整份—改—写整份”与“事务内一次读改写”作为两个参数化实现；
- `OutputIndices`：首次领取索引后是否还会被平移；
- `LocalRetry`：活性属性“若从未向客户端发过事件，可重试请求最终必须成功”，对应旧实现不重试的可用性缺陷。

## 三、残余风险优先级

1. **F7** 探测 I/O 在配置事务内、失败探测可能提交半状态：管理面可用性与一致性风险最高。
2. **V7/V8/V9** 回填游标、scope 失效、队列 PATCH 丢更新：派生数据可能缺行或策略被覆盖。
3. **F13/F14** JWT 无撤销、重置密码解禁：安全语义问题。
4. **P4/P9/P17/P18** 本地录像失败无痕迹、prefer_local 不回退、finalize 失败无 trace 信号：可观测性/可用性。
5. **R6/R8/R9** sticky 首次并发、发现超时、dry-run 改动健康：低概率或已有文档边界。
6. **F4/F11/P15/P11** TLS 两次 rename、404 能力判定、SSE CR 边界、chaos 行为：边界问题。

这些未修复项没有被本轮 TLA 模型覆盖，不能因为 `run.sh` 全绿就认为它们不存在。
