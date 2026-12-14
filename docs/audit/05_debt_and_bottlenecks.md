# 05 设计缺陷、耦合与性能隐患清单

> 分类：`[设计]` / `[性能]` / `[可靠性]` / `[可维护]`。
> 编号 `D-xx` / `P-xx` / `R-xx` / `M-xx`，末尾给排期建议。
> 所有条目均可定位到文件与符号；无法确证的一律标注 `[需人工核对]`。
> **路径约定**：前端路径省略 `web/monitor-ui/` 前缀（例如 `src/lib/api.ts` = `web/monitor-ui/src/lib/api.ts`）；后端路径相对仓库根。

---

## 1. 设计不合理与强耦合

### D-01 上帝文件（后端 7 个 >1,900 行；`parser.go` 1,681 行单独列出）

| 文件 | 行数 | 混杂职责 |
|---|---:|---|
| `internal/store/store.go` | 3,976 | 连接池 + SQL 占位符重写 + 只读池路由 + 模型别名 CRUD + 上游详情聚合 + 本地密钥盒（加解密/轮换）+ SQLite DSN 规范化 + 表/列探测 |
| `internal/proxy/handler.go` | 3,265 | 入口分派 + 重试循环 + 上游请求构造 + 响应写回 + 模型目录合成 + token 估算 + 限流决策 + 错误码映射 + 30+ 事件构造函数 |
| `internal/monitor/server.go` | 3,322 | 79 条路由注册 + trace/会话 handler + SPA 文件服务 + 认证/授权中间件 |
| `internal/responses/runtime/runtime.go` | 3,498 | 请求校验 + 上下文预算/压缩 + 工具循环 + SSE sink + 状态持久化 + 输出项构造 |
| `internal/router/router.go` | 3,128 | 候选过滤 + 评分 + p2c + sticky + 健康状态机 + Explain + 配置热重载 |
| `internal/config/config.go` | 2,093 | 全部配置类型 + 默认值 seed + 71 个 env 覆盖 + 校验 + 未知键告警 + 旧键拒绝 |
| `internal/monitor/server_configuration.go` | 1,959 | 渠道/模型/别名/校验 4 组 CRUD |
| `internal/monitor/parser.go` | 1,681 | 自建 `ChatMessage/AIBlocks/ToolCalls` 视图模型 + 原始 HTTP 解析（未达 1,900 行，但同类问题） |

**前端等价问题**：`TraceDetailPage.tsx` 2,992 / `ChannelsPage.tsx` 2,007 / `ChannelDetailPage.tsx` 1,892 / `TraceConversation.tsx` 1,464。

### D-02 包级强耦合（扇出实测）

| 包 | 内部依赖数 | 说明 |
|---|---:|---|
| `internal/proxy` | **27**（仅生产文件） | 热路径依赖半个系统：`router`、`gateway`、`recorder`、`responses/*`、`routeplan`、`chaos`、`limit`、`netproxy`、`upstream`，以及 `pkg/secretmask`、`pkg/protocolconvert`、`pkg/xir`、`pkg/llm` 等；**不 import `internal/channel`** |
| `internal/monitor` | **30**（仅生产文件） | API 层依赖 `auth`、`channel`、`router`、`detector`、`observeworker`、`reanalysis`、`sessionsteps`、`trajectory`、`resources`、`audit`、`providerprobe`、`modelprobe`… |
| `internal/router` | 8 | 相对合理 |
| `internal/responses/runtime` | 4 | 相对合理 |
| `internal/store` | 6 | 相对合理 |

**后果**：`proxy` 与 `monitor` 的单元测试会拖入大半个进程；任何跨包接口改动都会直接波及这两个包。Go 编译器禁止 import 环，实测也**没有**发现环；本次复核删除了此前误写的 `proxy → channel → router` 等「逻辑环」说法（`proxy` 不引用 `internal/channel`）。真实耦合是**共享同一个 store/router 实例**与**跨层直接查询**，不是包依赖成环。

### D-03 UI 与业务逻辑强耦合

| 现象 | 位置 | 说明 |
|---|---|---|
| 前端构建产物入库 | `internal/monitor/ui/dist/`（2.7 MB，`git ls-files` 可见） | `go:embed ui/dist/*` 要求目录存在；过期前端会随二进制发布，且 `go build` 不自动重建 |
| 后端嵌前端 | `internal/monitor/server.go:38`（`//go:embed`） | 前后端无法独立发布 |
| 视图模型另建一套 | `internal/monitor/parser.go` 自建 `ChatMessage/AIBlocks/ToolCalls` | 协议解析**复用 `pkg/llm`**（`llm.ParseRequest/ParseResponse/ParseStreamResponse`），但类型与 `pkg/observe`/`pkg/xir` 的语义模型重叠 |
| 页面兼任五职 | `TraceDetailPage.tsx` | 数据获取 + 派生 + 9 tab 渲染 + 事件绑定 + URL 状态 |
| 样式常量复制 | 见 D-08 | 同一面板样式抄 20+ 遍 |

### D-04 硬编码散落（后端）

| 位置 | 硬编码 | 问题 |
|---|---|---|
| `internal/proxy/responses_server.go:127,558` | `"http://trajecta.local"` | 伪 URL 出现两次，改动需同步 |
| `internal/recorder/recorder.go:280,282` | `"fake-key-logging"` | 录制时临时替换鉴权头 |
| `internal/router/router.go:2709 expectedCost()` | 十余个权重（0.35/0.20/0.40/0.25/0.45/0.10/10/0.15/0.25）+ `norm(x,8/1200/6/4000/512)` | 无配置、无集中常量；调参必须改代码 |
| `internal/monitor/trace_preview.go:20-38` | `80`、`4<<20`、`200`、`8`、`2s`、`8` | 列表预览预算/上限散在一处 |
| `internal/proxy/handler.go:103` | `upstreamRetryBudget=30s` | 客户端不可配 |
| `handler.go:451-459`、`netproxy.go:273-281,328-335` | `30s/90s/10s/1s` 三处重复 | 改动需三处一致 |
| `channel/service.go:816`、`providerprobe:100`、`tlscert/caddy.go:66`、`cli/doctor.go:1094`、`cli/provider.go:129,187` | `10 * time.Second` | 同一语义 6 份 |

### D-05 双轨/多轨并存（详见 01 §5）

| 轨 | A | B | 代价 |
|---|---|---|---|
| 持久化 | raw SQL | ent（13 实体） | 同域混用（`listPage()` ent、`Stats()` raw）；`txView()` 强行缝合 |
| 协议 | `pkg/llm` | `pkg/observe`、`pkg/xir` | 三套解析器；Monitor 另有一套视图模型（复用 llm，不重复解析） |
| 转换 | `pkg/xir/convert` | `pkg/protocolconvert` | 两套同时维护 |
| 路由 | `internal/router` | `internal/routeplan`、`pkg/route` | 三层词汇 |
| 上游 | `internal/upstream` | `pkg/upstream` | 同名不同层 |
| 探测 | `providerprobe` | `modelprobe`；另有 `upstream/checker`（发现）与 `channel/service`（包装） | 2 个核心引擎 + 2 个周边，各自实现请求/判定/超时 |
| 迁移 | `appdbmigrate` | `migrate`、`legacymigrate` | 入口三套 |

### D-06 命名与入口混乱

| 项 | 位置 | 问题 |
|---|---|---|
| 两个 `newDBCommand` | `cmd/trajecta/db.go:30`（旧库合并）vs `internal/cli/db.go`（应用库迁移） | **同函数名不同语义**；用户面对 `trajecta upgrade db` 与 `trajecta db` |
| `RoutingPage.tsx` | `web/monitor-ui/src/routes/RoutingPage.tsx`(869) | `/routing` 只是 `App.tsx` 的 `LegacyRedirect` 到 `/channels`，无独立页面；该文件仅导出 4 个 panel 供他处引用 |
| channel vs provider | `ChannelsPage` 导出 `ProvidersPage`；接口 `/api/channels`；文案 provider | 词汇三处不一致 |
| upstreams vs channels | `GET /api/upstreams`（运行时）vs `/api/channels`（配置） | UI 混用（`LivePage.tsx:75` 用 upstreams 做健康） |


### D-07 未使用代码与依赖（已逐个验证）

| 项 | 位置 | 验证 |
|---|---|---|
| `ui/avatar.tsx` | 组件 | 外部引用 0（`PrimaryNav` 命中是注释） |
| `ui/form.tsx` | 组件 | 外部引用 0 |
| `ui/scroll-area.tsx` | 组件 | 外部引用 0 |
| `patterns/copy-button.tsx` | 组件 | 外部引用 0 |
| `hooks/useDebouncedValue.ts` | Hook | 导入 0 |
| `@tanstack/react-virtual` | 依赖 | `src` 内 0 引用 |
| `react-hook-form` | 依赖 | 仅被死文件 `ui/form.tsx` 引用；`useForm` 0 调用 |
| `upstream_targets`/`upstream_models` | 表 | 无生产读写 |
| `/api/resources`(+backfill) | API | 前端 0 调用 |
| `/api/traces/{id}/trajectory` | API | `apiPaths.traceTrajectory` 0 引用 |
| `telemetry.*` | 配置 | 发送端已移除 |
| `common/ChartsImpl.tsx` | 1 行垫片 | 为保住 chunk 名；注释已标"删除时需改 smoke 正则" |

> 说明：上一版审计曾误判 `ResourceTree`/`StepsStatsTable`/`TrajectoryLedger`/`TrajectoryTimeline` 为死代码——它们由同目录 `./X` 方式导入，仅按 `components/monitor/X` 前缀搜索会漏判。本版已用双模式复核（见 01 §6.2）。

### D-08 前端样式"各自为政"

| 项 | 数值 | 位置 |
|---|---|---|
| `const PANEL_HEAD` 重复声明 | **22 个文件** | 所有 `routes/*` 与部分 `components/monitor/*` |
| `PANEL_BODY` / `SECTION_TITLE` / `PANEL` / `PANEL_TITLE` / `UPPER_LABEL` | 18 / 16 / 9 / 7 / 5 | 同上 |
| 任意值 Tailwind | **`text-[…]` 28 处 + `w-[…]` 195 处（限 `.tsx`）**；全 `src` 196（多出 `shadow-[` 误匹配） | 全 `src` |
| 内联 `style={{}}` | 26 处 | 多为图表/timeline 计算样式（合理） |
| 直接 `var(--*)` | TS/TSX **49** 个唯一变量；CSS 定义 **262** 个 | token 与 utility 混用 |
| CSS 文件 | 4 个 / 898 行 | `tokens`(413)/`tailwind`(278)/`base`(176)/`fonts`(31) |
| i18n 绕过 | `routes/EventsPage.tsx:398-406` 硬编码 **6 条**中文 | 唯一明显违规 |

**判定**：样式基建（tokens + utility + `cn()` + lucide）本身是健康的；问题是**页面级复制**——同一面板结构被抄 20+ 次，改一次视觉规格需要改 22 个文件。

---

## 2. 性能隐患

### P-01 `[性能]` 详情/观察/审计每次请求整文件读入，无大小上限

- 位置：`internal/monitor/server.go:2298`（`handleTraceDetail`）、`:2408`、`internal/audit/inspect.go:69`、`internal/sessionsteps/extract.go:76`、`internal/monitor/trajectory.go:169`
- `os.ReadFile(absPath)` 无大小检查；`responses_server.max_request_body_bytes` 默认 **64 MiB** ⇒ 带图片的请求可产生数十 MB cassette。
- 一次详情加载并发 6 个请求（detail/raw/observation/findings/resources/performance），其中 **4 个**（detail/raw/observation/findings）会整文件读 cassette（`findings` 经 `xirFindings → Inspector.InspectFile`；`resources`/`performance` 只读索引行）；9 个 tab 复用结果，**无 xir tab**，服务端也没有跨请求的解析缓存。
- 对照：列表预览有 `4 MiB` 上限（`tracePreviewBodyLimit`）与跳过策略，说明团队已知风险但未覆盖详情。

### P-02 `[性能]` 列表页最多 200 次随机读盘

- `internal/monitor/trace_preview.go -> attachTracePreviewsWith()`：`tracePreviewMaxItems=200`、8 workers、2s 预算、进程级 8 槽。
- 代码注释记录："生产量下 200 行顺序读耗时 19s"；现实现压到 2s 内，超时行**无预览**（仅有计数器 `tracePreviewDeadlineMisses`）。
- 峰值内存：8 × 4 MiB = 32 MiB（进程级上限）。

### P-03 `[性能]` 配置类页面全量加载 + 内存聚合

| 位置 | 行为 |
|---|---|
| `internal/monitor/server_model_square.go:144` | `ListChannelModels("", false)` 加载**全库**渠道模型后在内存聚合，无分页/缓存 |
| `server_model_square.go:135`、`server_plugins.go:123` | `ListChannelConfigMetadata()` 全量 |
| `server_configuration.go:912` | 批量启用模型在循环里逐条 `UpsertChannelModel`（事务内 N 次写） |
| `server_channels.go:186` | 循环 `SetChannelModelEnabled` |

**放大条件**：聚合站 200 渠道 × 100 模型 = 2 万行，每次打开模型广场都全量扫描并构造对象图。

### P-04 `[性能]` 每页两次窗口聚合 + OFFSET 分页

- `store/store.go:2576 -> listPage()`：ent `Count()` + `Offset((page-1)*pageSize)`；深翻页 O(offset)。
- `store/store.go:2995 -> Stats()`：`COUNT(*)` + 4 个条件聚合；缓存是**单键**（`cachedStats` 只保留最后一次 filter + TTL），切换筛选就击穿。
- 一个 `/api/traces` 请求同时触发两者 + 子交换批量 + 审计计数批量。

### P-05 `[性能]` 全目录扫描式对账

- `store/store.go:2310 -> Sync()`：`filepath.Walk(outputDir)` 对每个 `.http` 读 prelude。
- `trace.sync_interval` 默认 30m；代码注释承认"large install every pass re-reads every prelude"——这是缓解不是解决。

### P-06 `[性能]` 会话步骤按需解析：每视图 4s / 4 并发

- `internal/sessionsteps/build.go -> Build()`：4s 预算、4 workers。
- 触发：trace 详情"轨迹/统计"、会话详情"轨迹/统计"；一次浏览可触发 2 个 4s 任务；只有磁盘缓存兜底。

### P-07 `[性能]` 热路径锁粒度

- `router.selectTargetsWith()` 全程持 `r.mu.RLock()`（可接受）。
- `expectedCost()` 对**每个**候选取 `target.mu.Lock()`（**写锁**）：默认 `p2c` 只比 2 个候选（影响有限）；`policy=first_available`（非默认）会线性遍历全部候选并与 `Complete()`/`tryStart()` 竞争。
- `Target.snapshot()` 同样写锁；Monitor `/api/upstreams` 每次请求对每个目标取锁。
- 位置：`router.go:1846 pick()`、`:2709 expectedCost()`、`:2200+ snapshot()`。

### P-08 `[性能]` 前端

| 项 | 位置 | 说明 |
|---|---|---|
| **全局无虚拟滚动** | `@tanstack/react-virtual` 0 引用 | 长列表（渠道卡、资源树、会话列表）一次性渲染全部 DOM |
| 单页复杂度 | `TraceDetailPage.tsx` 2,992 行 / 10 `useState` / 4 `useMemo` | 任一状态变化重渲染整页与 9 个 tab 容器 |
| WS 失效范围 | `src/lib/realtime.ts -> realtimeTopicForURL()`、`REALTIME_SNAPSHOT_ROOTS` | 只使该 topic 的**集合查询**失效；`/{id}` 详情被显式排除，避免「每录一条就重取详情」。事件密集时列表仍会反复重取 |
| 详情一次 6 请求 | `TraceDetailPage.tsx:344-354` | 打开详情并发 detail/raw/observation/findings/resources/performance；其中 4 个读 cassette；**切 tab 取缓存**，缓存失效才重读 |
| 重图表页 | `ChannelsPage.tsx`(2,007) + recharts | 卡片列表与趋势图同页，无虚拟化 |
| 过滤提交 | `RequestsPanel.tsx` | 表单提交式（**不逐键请求**，这点是好的，无需 debounce） |

### P-09 `[性能]` 数据库层

| 项 | 位置 | 说明 |
|---|---|---|
| 超宽表 | `logs` **57 列**（DDL 55 + 运行时 2） | 无分区/归档；`cleanup` 是唯一收缩手段 |
| 索引偏多 | SQLite **79 条 `CREATE INDEX` 语句**（`logs` 6 条）；Postgres up migrations **103 条**（`logs` 9 条） | 每次写 `logs` 维护 6~9 个索引 + 唯一键，写放大明显（部分语句会先 DROP 再建，最终索引数 ≤ 语句数） |
| 大字段同表 | `credential_mask_audits.original_value/stand_in_value` | 明文与假值同表，行宽大，无 TTL |
| 派生重建成本 | `session_summaries` | 注释自述"costs about as much as the rest of the recording" |

---

## 3. 可靠性隐患

### R-01 `[可靠性]` 解析产物多表写不在一个事务

- `internal/observeworker/worker.go:335 -> processJob()`：`SaveObservation()` → `PersistTraceDerivations()`（内部 `SaveTraceResources()` + `SaveTraceProject()`）→ `scanFindings()` → `MarkParseJobDone()`，**5 次独立写**。
- 中途崩溃留下"观察已写、资源/项目未写、job 仍 running"；靠 `ReclaimStaleParseJobs()`（5min）与各表 upsert 幂等补偿。
- **同一份派生状态还有第二个写者**（v3 补充）：`internal/reanalysis/service.go:587/618` 独立写 `SaveObservation`/`SaveFindings`，与解析 worker 不共享事务、不共享互斥。任何"解析产物原子化"的改造必须把 reanalysis 一起算进去，否则不变量只修了一半。

### R-02 `[可靠性]` 派生失败降级为日志，job 仍完成

- `worker.go:377 -> scanFindings()`：detector 或 `SaveFindings` 失败只 `slog.Warn`，随后 `MarkParseJobDone()`。
- 后果：trace 显示"已解析"但 findings 缺失，只能人工重分析发现；无重试、无事件。

### R-03 `[可靠性]` 大量显式丢弃返回值

- 统计：`grep -rn '_ = ' internal pkg | grep -v _test | wc -l` = **256**（`.go` 口径）。**270** 的口径是再加上 `pkg/secretmask/rules.rl` 与 `indicator.rl` 各 7 行；含测试的全仓为 768。
- 可接受：`_ = f.Close()`、`_ = tx.Rollback()`、`_ = resp.Body.Close()`。
- 需审计：`EnqueueParseJob` 失败仅 warn（trace 永不解析）、`closeLogFile`、`notifyChange`、`RowsAffected` 忽略。

### R-04 `[可靠性]` 入参校验缺口

| 位置 | 缺口 |
|---|---|
| `internal/monitor/server_model_detect.go:97` | `json.Decoder` **未限制 body 大小**（对比 `serveResponses` 用了 `MaxBytesReader`）。v3 实测：这不是单点——`internal/monitor` 下 18 个文件用裸 `json.NewDecoder(r.Body)`，仅 3 个文件出现过 `MaxBytesReader`（含 `POST /api/channels`），应按类修（共享 `DecodeJSON`） |
| `store.ValidateModelAlias()` | 只检测**一跳**环；A→B→C→A 可通过 |
| `monitor/*` 多个 handler | `parseInt(query)` 非法值静默归 1（可接受但无告警） |
| `handler.go -> modelDetailKnown()` | 未覆盖 `upstream_model` 映射 |

### R-05 `[可靠性]` 竞态与幂等边界

| 位置 | 风险 |
|---|---|
| `store/config_transaction.go` | 全局两级锁串行化所有配置写；长事务（模型批量/导入）阻塞全部管理写 |
| `router/sticky.go` | 上限 100k + 满时按「最接近过期」分批淘汰；被淘汰的只是**亲和绑定**（下次按成本重选），不是会话数据 |
| `recorder/finalize_queue.go` | `SIGKILL` 后 record-first cassette 无法补 prelude（注释明确"cannot be repaired"） |
| `store/mask_audit_store.go` | 唯一键 `(trace_id, event_index)`，事件索引由录制顺序决定，重试/并发可能冲突 |

### R-06 `[可靠性]` 容量与保留策略未实现（文档承诺，代码缺失）

- 位置：`cmd/server/serve.go:410 -> warnRawCassetteStorage()`、`warnInsecureListeners()`。
- cassette 是事实源且**不允许截断**，因此容量保护只能靠"显式配置 + 写前检查"；当前两者都没有：
  - `trace.response_body_limit_bytes` / `trace.retention_days` / `trace.min_free_bytes` 在 `internal/ pkg/ cmd/` 与 `config/config.yaml` 中**零命中**；`config.Trace` 仅 `output_dir`/`minimal_cassette`/`sync_interval`；
  - `warnRawCassetteStorage()` 只检查目录权限（`mode & 0o077`），不查剩余空间、不限体积、不设保留期；
  - `credential_mask_audits` 存明文真值，无 TTL/无独立清理命令（仅 trace 级 cleanup 连带删）。

### R-07 `[可靠性]` 前端错误处理

| 位置 | 行为 |
|---|---|
| `useJSON` | `retry:false`，首个失败即错误态；无全局上报 |
| `App.tsx -> MonitorErrorBoundary` | 只 `console.error` |
| `lib/api.ts -> requestJSON()` | 401 触发 `trajecta:unauthorized`；其他错误抛给调用方，页面各自处理，**无统一 toast** |
| `patterns/notify.ts` vs 直接 `toast` | 双入口，错误展示风格不统一 |

### R-08 `[可靠性]` 前端状态同步风险

| 位置 | 风险 |
|---|---|
| `RequestsPanel.tsx:84-86` | `useEffect` 用 URL 值覆盖本地草稿；React 严格模式双调用可能吞掉用户输入 `[需人工核对]` |
| `lib/realtime.ts` topic 前缀 | 失效由 `REALTIME_TOPIC_PREFIXES` 匹配；前缀未登记则**永不自动刷新**；5 条 `REALTIME_SNAPSHOT_ROOTS` 是详情排除表，不是白名单 |
| URL 状态双机制 | 同一 filter 可能被 `useSearchParams` 与 nuqs 两处读写，导致刷新后筛选丢失 |

---

## 4. 可维护性

| 项 | 证据 | 影响 |
|---|---|---|
| 生成文件与源码同目录 | `pkg/secretmask/rules_ragel.go`(35,140)、`indicator_ragel.go`(3,369) | 全仓 grep/静态分析命中巨量无关代码；AGENTS 禁止手改 |
| ent 生成代码 | `ent/` **140,142 行**（占非测试 43%） | 扣除 ent 与 Ragel(38,509) 后，真正手写可维护代码 ≈143,285 行 |
| 构建产物入库 | `internal/monitor/ui/dist/`（2.7 MB，git tracked） | 过期前端随二进制发布；Review 噪音 |
| 工作区污染 | `.worktrees/` 2.1 GB（**已 gitignore**，`.gitignore:47`，但目录仍在）、`.gocache/` 4.1 GB、`.scratch/` 1.6 GB | 全仓 `find`/`grep` 仍会读到 4 份重复代码 |
| 测试与生产等量 | 测试 134,280 行 vs 可维护生产 143,285 行 | 改接口需改大量测试；同时是重构安全网 |
| 文档-实现漂移 | 容量三键（`response_body_limit_bytes`/`retention_days`/`min_free_bytes`）在 `AGENTS.md` 中被承诺、代码中不存在 | 以 `docs/audit/` 为事实基线；不要再引用未核实的 AGENTS 细节 |
| 非产品目录混入 | `.agents/skills/`（8 个技能目录） | 自动化审计需排除 |

---

## 5. 排期建议

### P0 — 立即（小改动、高收益）

| # | 事项 | 依据 | 量级 |
|---|---|---|---|
| 1 | 详情/观察/审计路径加 cassette 大小上限 + 流式解析 | P-01 | 小 |
| 2 | `processJob` 改**两段式**：observation+派生一个事务；findings 独立、失败写事件并标 `degraded`（不要 5 表同事务，见 07 §3.1 P0-5） | R-01/R-02 | 中 |
| 3 | **落地容量/保留三键**（`trace.response_body_limit_bytes`、`trace.retention_days`、`trace.min_free_bytes`）或删除相关文档承诺 | R-06 / M | 中 |
| 4 | `internal/monitor/ui/dist` 移出版本库，构建生成 | D-03 | 小 |
| 5 | 删除死组件/死 Hook/死依赖（4 组件 + 1 Hook + 2 依赖） | D-07 | 小 |
| 6 | `server_model_detect` 补 `MaxBytesReader` | R-04 | 小 |
| 7 | 两个 `newDBCommand` 重命名 | D-06 | 小 |

### P1 — 结构性收益

| # | 事项 | 依据 | 量级 |
|---|---|---|---|
| 8 | 统一格式化：**新建** `lib/format.ts`，收敛 37 个唯一 `format*` 与三套空值语义 | D-08 / 02-13 | 中 |
| 9 | 抽出 `Panel/PanelHead` 组件，消灭 22 份 `PANEL_HEAD` | D-08 | 中 |
| 10 | 统一 URL 状态到 nuqs，删 `setOrDeleteParam` 双写 | 02-15 | 中 |
| 11 | 拆分 `store/store.go`（连接/密钥盒/别名/上游详情） | D-01 | 中 |
| 12 | 拆分 `proxy/handler.go`（入口/重试/合成/事件） | D-01 | 中 |
| 13 | 探测收敛：两个核心 + 发现 + 包装，抽公共请求/判定核心 | D-05 | 中 |
| 14 | 路由评分权重与归一化上限提取为 `router.costs` 配置 | D-04 | 小 |
| 15 | 模型广场加分页/缓存；`Stats` 缓存改多键 LRU | P-03/P-04 | 小 |
| 16 | 统一通知入口（`notify.ts`）与弹层 API | 02-18/02-19 | 中 |
| 17 | `credential_mask_audits` 明文保留策略（TTL/加密/reveal 审计） | R-06 | 中 |

### P2 — 需跨团队决策

| # | 事项 | 依据 |
|---|---|---|
| 18 | 是否终结 `pkg/route` / `internal/routeplan` 双轨 | D-05 |
| 19 | 是否把 `pkg/llm` 流解析迁到 `pkg/xir`（影响回放兼容） | D-05 |
| 20 | Monitor 是否独立部署（去掉 `go:embed`） | D-03 |
| 21 | 拆分 `internal/monitor` 为 api + view 两层，切断 30 包扇出 | D-02 |
| 22 | 是否引入虚拟滚动（当前 0 使用） | P-08 |

---

## 6. 明确「不是问题」的项（避免误伤）

审计确认以下实现**已工程化处理**，不应作为缺陷排期：

| 项 | 证据 |
|---|---|
| 列表预览的并发/预算/内存上限 | `trace_preview.go`：8 workers + 2s + 进程级 8 槽 + 4 MiB |
| 批量查询避免 N+1 | `attachTraceAudit()` 用 `CountFindingsByTraceIDs`/`CountCredentialMaskAuditsByTraceIDs`；`ListChildExchangesForEntries()` 批量 |
| `Stats` 缓存 | `store.cachedStats()`（单键 + TTL，虽窄但存在） |
| sticky 内存上限 | `maxStickyBindings=100_000` + 分批淘汰 |
| 派生计算 memo 化 | `TraceConversation.tsx:813-847` 全部 `useMemo` |
| 过滤不逐键请求 | `RequestsPanel.tsx` 表单提交式（`applyFilters`） |
| 请求层单一 | 全仓仅 `api.ts` 2 处 `fetch`；无 axios/XHR |
| 状态库单一 | 无 redux/zustand；TanStack Query + Context + URL |
| 图标/类名合并统一 | `lucide-react` 43 文件；`cn()` 61 文件（含 `.ts`） |
| 优雅关闭顺序 | `serve.go`：停止接收 → finalize 排空 → derived flush → bbolt → store |
| 解析任务自愈 | `ReclaimStaleParseJobs()`（修复过 734 条 stranded 任务） |
| 生成文件保护 | AGENTS 明令禁止手改 `*_ragel.go`，并规定 `task generate:secretmask` |
| 主题令牌 | `src/styles/tokens.css` 413 行 OKLCH 调色板，Tailwind v4 消费 |

---

## 7. 统计速览

| 类别 | 数量 |
|---|---|
| 设计类问题 | 8 项（含后端上帝文件 7 个；扇出最高的两个包：monitor 30、proxy 27） |
| 前端方言/样式问题 | 6 类（格式化 3 处、URL 2 机制+1 辅助、弹层 9 种、表格 3 套、状态组件 5 层、样式常量 ×22）；另有 i18n 违规 1 处 |
| 性能隐患 | 9 项（后端 8 + 前端 1） |
| 可靠性隐患 | 8 项（含 256 处丢弃返回值、5 次无事务写、容量未实现） |
| 死代码/未使用依赖 | 12 项（其中前端组件 4 + Hook 1 + 依赖 2；是子集，不是另加） |
| 明确「不是问题」 | 13 项 |
