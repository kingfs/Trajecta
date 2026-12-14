# 12 06/07/08 事实核验报告

> **核验对象**：`06_product_and_design_critique.md`、`07_refactoring_blueprint.md`、`08_ui_ux_and_components_audit.md`。
> **事实基线**：`01_inventory_and_stack.md` ~ `05_debt_and_bottlenecks.md`（v2 修订版，2026-12-12）、`10_ARCHAEOLOGY_AND_EVOLUTION.md`、`11_ASSET_REGISTERS.md`、当前源码（`ce933908` + 文档提交 `c990ca83`）。
> **方法**：逐条对照基线文档的 v2 勘误、源码 grep/wc、运行时 DOM 度量；只修文档，不改源码。
> **结论口径**：`代码事实` = 当前仓库可复现；`口径差异` = 同一事实的不同计数方式；`提案/口述` = 非代码事实，不应被当成事实引用。

---

## 1. 结论摘要

1. **06/07/08 已不再包含 v1 的主要事实错误**（`responses.status`、4 解析器、4 份探测、71 索引、无外键、`logs` 55、39 个 `format*`、8 条硬编码、`traceTrajectory` 键等）。
2. 本轮仍发现并修正 **29 处**残留：06 有 16 处，07 有 8 处，08 有 5 处（详见 §2）。
3. 另有 **6 组计数口径差异**，不是事实冲突，但必须在文档里标明口径（详见 §4）。
4. **06 的 126 行功能矩阵、70/43/12/1 计数仍然成立**；`02` 的 111 行 + CLI/MCP 15 行 = 126。
5. **07 的 `session_timeline`/`trace_preview`、`app/query`、`domain/*` 是目标态提案**，代码中不存在；07 文首已声明。v2 的 `trace_timeline`（一行一 trace）已被 v3 判定为**粒度错误**并替换，见 §9。
6. **08 的页面高度/触控比例/scrollWidth 不是仓库事实**，是 2026-12-12 本地 Playwright 实测；报告已标明“不可从仓库复现”，不能当作代码事实引用。
7. 生产环境的业务量级（5,000 请求/天、100 步、2~5 人）来自所有者口述，仍只出现在 06 文首，不应进入 01–05 的数字表。

---

## 2. 本轮已修正的残留

### 2.1 `06_product_and_design_critique.md`

| # | 位置 | 修正前 | 修正后 | 证据 |
|---:|---|---|---|---|
| 1 | §0 判断 3 | “3 套 URL 状态” | “2 种 URL 机制 + 1 个写辅助” | `01 §5.2-2`：裸 `useSearchParams`(20) 与 nuqs 是两种机制，`setOrDeleteParam` 是写辅助 |
| 2 | §1.2 Trace 详情行 | “其中 3 个会重读文件” | “其中 4 个会重读文件” | `05 P-01`：detail/raw/observation/findings 四个端点整文件读 |
| 3 | §1.3 第 1 条 | “其中 3 个读盘” | “其中 4 个读盘” | 同上 |
| 4 | §1.3 第 10 条 | 只写 `GET /api/secret-masks` 返回明文 | `secret-masks` **和** `secret-mappings` 都返回真值/假值 | `02 §5`：两个端点都返回 real/fake |
| 5 | §1.4 行 7 | “3 套 URL 状态；nuqs(3)” | “2 种机制 + 1 个写辅助；nuqs 1 直接 import + 1 adapter，2 页面用 hook” | `01 §5.2-2` |
| 6 | §1.4 行 11 | “4 种表格……删 `ui/table`” | “3 套表格；`ui/table` 仅被 `data-table` 引用，降为内部原语” | `01 §5.2-5` |
| 7 | §2.3 cassette 普查行 | 目标“补 `Short`” | 删除“补 Short”；`census` 已有 `Short`，只统一输出/退出码 | `02 §2`；`cmd/trajecta/cassettes.go:63` |
| 8 | §2.5 详情-审计投影 | 依据 `audit.Inspector` | 审计 tab 用 findings + `detail.audit` + `CredentialMasks`；`/api/traces/{id}/xir` 是服务端端点、无 UI 调用 | `05` v2 勘误 #6；`TraceDetailPage.tsx:902` |
| 9 | §2.5 历史项目回填 | 依据 `POST /api/projects/backfill` | UI 实际调 `POST /api/settings/analysis-queue/reset-backfill`；`projects/backfill` 无 UI 调用 | `02 §4`；`ProjectsPanel.tsx:230` |
| 10 | §3.1 索引行 | “`logs` 上 6 条 `CREATE INDEX`” | SQLite `logs` 6 条、Postgres 9 条；另有主键/唯一索引 | `05 P-09`；`01 附录 A` |
| 11 | §3.3 WS 行 | “按根路径前缀失效……整域重取” | 只批量失效集合查询；`/{id}` 详情被 `REALTIME_SNAPSHOT_ROOTS` 排除 | `03 §5`；`lib/realtime.ts` |
| 12 | §3.3 表格行 | “表格四套……删 `ui/table`” | “表格三套；`ui/table` 降为 `DataTable` 内部原语” | `01 §5.2-5` |
| 13 | §3.5 边界规则 | “不存在第四套视图模型” | 不再有独立的第二套视图层；只剩 XIR/observe 语义模型 | `01 §5.1-2`：3 套解析器 + `monitor/parser.go` 视图层 |
| 14 | §1.4 行 13（复核） | “直接 toast 10 文件” | 保留 10 个业务文件口径（不含 `lib/mutations.ts` 共享封装） | `01 §5.2-7`；源码实测 11 个 consumer，按业务文件口径 10 |
| 15 | §1.4 行 10（复核） | “9 种弹层……5 个定制” | 保持；4 原语 + 5 定制 = 9 | `01 §5.2-4` |
| 16 | §1.3 第 7 条 / §2.5 行 | “请求详情操作区三个按钮” | 头部 repair/reanalyze + 资源 tab reparse 是**三个修复动作分散在不同角落**，不是同一操作区三个按钮 | `TraceDetailPage.tsx:714-724/922` |

> 另：06 的 `logs 57`、`ent 13`、`1 个外键`、`index SQLite 79/Postgres 103`、`3 套解析器 + 1 视图层`、`2 探测核心 + 发现 + 包装` 已在 13:04–13:09 的修订中对齐，本轮复核通过。

### 2.2 `07_refactoring_blueprint.md`

| # | 位置 | 修正前 | 修正后 | 证据 |
|---:|---|---|---|---|
| 1 | §2.2 协议模型行 | “第四套 parser/视图模型” | “第 3 套解析器之外，再建一套独立视图模型” | `01 §5.1-2` |
| 2 | P2-S4 | “第四套视图模型消失” | “独立视图层消失；只剩 XIR/observe 语义模型” | 同上 |
| 3 | 宪法 §3 | “禁止新增第四套 parser/视图模型” | “解析器只有 3 套（llm/observe/xir），禁止新增第 4 套解析器或第 2 套独立视图模型” | 同上 |
| 4 | Definition of Done | “通过 08 §5.6” | “通过 07 §5.6（诊断依据见 08 §2）” | 08 没有 §5.6；页面验收基线在 07 §5.6 |
| 5 | UI-C4 | 未写 nuqs 实际使用面 | 补“nuqs（2 页面）” | `01 §5.2-2` |
| 6 | 附录对应表 | “4 解析器/4 探测/3 路由”；“前端三套 URL” | “3 解析器 + 1 视图层 / 2 探测核心 + 发现 + 包装 / 3 路由”；“2 种 URL 机制 + 1 写辅助” | `01 §5.1`/`§5.2` |
| 7 | §2.4.3 `logs` 索引行 | “全库 6 条 `CREATE INDEX`” | SQLite `logs` 6（5 普通 + 1 unique）；Postgres `logs` 9；全库 SQLite 79 / Postgres 103 | `05 P-09`；`01 附录 A` |
| 8 | P2-P9 | “三个修复按钮” | “重复的修复动作（repair/reparse 收进资源面板或 CLI；详情只留 reanalyze）” | `TraceDetailPage.tsx`；06 §1.3-7 |

### 2.3 `08_ui_ux_and_components_audit.md`

| # | 位置 | 修正前 | 修正后 | 证据 |
|---:|---|---|---|---|
| 1 | §3.2 筛选/表单行 | “三套 URL 读写” | “2 种 URL 机制 + 1 个写辅助” | `01 §5.2-2`；`patterns/url-state.ts` 1 直接 import + 1 adapter，2 页面用 |
| 2 | §3.2 通知/反馈行 | “直接 `toast` 9 文件；`EmptyState` 49” | “10 个业务文件（不含 `lib/mutations.ts` 共享封装）；`EmptyState` 01 口径 46 / 本报告 import 口径 49” | `01 §5.2-7`；源码 import 计数 |
| 3 | §3.1 | 未声明计数口径 | 增加“import/提及口径，允许 ±3”的说明 | `00_INDEX §3` |
| 4 | §3.1/§3.2 | `InlineTag` 45 与 `01` 的 `badges` 43 未解释 | 补充“同一族不同命名粒度”的口径说明 | `01 §5.2-2`/`§6.2` |
| 5 | D-7 | “其中 3 个重解析文件” | “其中 4 个整文件读/重解析” | `05 P-01`；06 §1.3-1 |

> 08 的 `28 处 text-[…]`、`29 处 z-index`、`12 种断点`、`128 tsx / 33,006 行` 已在 13:05 的修订中对齐到 `01` 的 v2 口径，本轮复核通过。

---

## 3. 复核确认（关键事实）

| # | 事实 | 结论 | 证据 |
|---:|---|---|---|
| 1 | `logs` 列数 | **57**（DDL 55 + 运行时 `ensureColumn` 2） | `03 §1.1`；`schema_bootstrap.go:411-414` |
| 2 | 协议解析器 | **3 套**（`pkg/llm`/`pkg/observe`/`pkg/xir`）+ `monitor/parser.go` 视图层（复用 `pkg/llm`） | `01 §5.1-2` |
| 3 | 探测实现 | **2 个核心**（`providerprobe`/`modelprobe`）+ 发现（`upstream/checker`）+ 包装（`channel.Service`） | `01 §5.1-6` |
| 4 | 路由层 | **3 层**：`internal/router` / `internal/routeplan` / `pkg/route` | `01 §5.1-4` |
| 5 | 协议转换 | **2 套**：`pkg/xir/convert`（默认）/ `pkg/protocolconvert`（legacy） | `01 §5.1-3` |
| 6 | ent 生产引用 | **13 个实体**（23 schema） | `03 §2`；`01 §5.1-1` |
| 7 | 外键 | **仅 1 个**：`api_tokens_users_tokens → users` | `03 §4`；Postgres init migration |
| 8 | `PANEL_HEAD` | **22 个文件** | `05 D-08`；`01 §5.3` |
| 9 | `format*` | **37 个唯一导出**，6 文件、3 处主要实现 | `01 §5.2-1`；`01 附录 A` |
| 10 | Trace 详情 tab | **9 个**（conversation/protocol/trajectory/stats/tools/audit/resources/request/raw），**无 xir tab** | `02 §4`；`TraceDetailPage.tsx:423-433` |
| 11 | 详情并发/读盘 | **6 个请求**，其中 **4 个**整文件读（detail/raw/observation/findings） | `05 P-01` |
| 12 | Session 详情 tab | **7 个**（timeline/trajectory/stats/traces/audit/performance/analysis） | `02 §4`；`SessionDetailPage.tsx:516-543` |
| 13 | 质量页 tab | **7 个**（findings/mappings/suppressions/lineage/analysis/health/xir；**masks 不在质量页**） | `02 §5`；`QualityPage.tsx:37-57` |
| 14 | 系统页 tab | **8 个**（runtime/server/network/database/slow/queue/tools/tls） | `02 §7`；`SystemPage.tsx` |
| 15 | 审计 tab 数据源 | findings + `detail.audit` + `CredentialMasks`；`/api/traces/{id}/xir` 无 UI 调用 | `05` v2 勘误 #6；`TraceDetailPage.tsx:902` |
| 16 | 项目回填入口 | UI 调 `POST /api/settings/analysis-queue/reset-backfill`；`/api/projects/backfill` 无 UI 调用 | `02 §4`；`ProjectsPanel.tsx:230` |
| 17 | `census` 命令 | **有 `Short`**，不是半成品 | `02 §2`；`cassettes.go:63` |
| 18 | 明文返回端点 | `/api/secret-masks` **和** `/api/secret-mappings` 都返回 real/fake | `02 §5` |
| 19 | WS 失效范围 | 只批量失效集合查询；`/{id}` 详情被排除 | `03 §5`；`lib/realtime.ts` |
| 20 | `ui/table` | 仅被 `data-table` 引用，服务 2 个页面 | `01 §5.2-5`；`data-table.tsx:28` |
| 21 | Overview/Live 数据源 | Overview：`/api/overview` + `/api/events/summary`；Live：另加 `/api/traces`、`/api/upstreams`、`/api/settings/analysis-queue` | `02 §3`；`OverviewPage.tsx:116/124`、`LivePage.tsx:193-206` |
| 22 | `responses.status` | 干净六态枚举；动作名混用在 `execution_events.status` | `03 §6.1`；`ent/schema/response.go:27` |
| 23 | Monitor 路由 | **79 条 `HandleFunc`** + SPA | `01 §4.4`；`server.go -> RegisterRoutes()` |
| 24 | CLI | **55 个节点**（`internal/cli` 口径） | `01 §4.1/附录 A` |
| 25 | MCP | **22 个工具** | `02 §10`；`mcpserver/server.go` |
| 26 | 功能矩阵 | **126 行：70 ✅ / 43 🔄 / 12 ✂️ / 1 ❌**；另有 7 项横切 | 06 §2；02 的 111 行 + CLI/MCP 15 行 |
| 27 | `app_settings` | **11 键**（10 功能键 + `responses.function_executors.config_snapshot`） | `store/responses_function_executor_config.go` |
| 28 | 索引 | SQLite **79** 条 `CREATE INDEX`（`logs` 6）；Postgres up **103**（`logs` 9） | `05 P-09`；`01 附录 A` |

---

## 4. 计数口径差异（不是错误）

| 事实 | 口径 A | 口径 B | 说明 |
|---|---|---|---|
| `logs` 列数 | **57**（fresh DB，DDL 55 + 运行时 2） | **55**（仅 DDL） | 引用时必须写“57（DDL 55 + 运行时 2）”，不能只写 55 |
| 索引数 | SQLite 79 / Postgres up 103 | `logs` 6 / 9 | 不再写“全库 71 个” |
| 组件调用方 | `01` 的调用方口径：`EmptyState` 46、`badges` 43 | `08` 的 import/提及口径：`EmptyState` 49、`InlineTag` 45 | `00_INDEX §3` 允许 ±3；不同命名（`badges` 模块 vs `InlineTag` 导出）也会差 |
| 前端组件总量 | `components/` 子树 **80 个 tsx / 13,415 行** | 全 `src` **128 个 tsx / 33,006 行** | 08 两个数都写了，引用时要说明范围 |
| Toast 入口 | 10 个业务文件（不含 `lib/mutations.ts`） | 11 个直接 `toast` consumer（含 `lib/mutations.ts`） | 06 用 10，08 用“10 个业务文件”并注明 |
| 断点写法 | `01` 曾写 5 种 | `08` 实测 **12 种**（`sm/md/lg/xl` + `max-[720/900/1100]` + `min-[721/760/900/901/1100]`） | 08 按源码 grep 计数，属于更细口径 |
| `app_settings` | 10 个功能键（`01 §4.5`） | 11 键（10 功能 + `responses.function_executors.config_snapshot`） | 06/07 用 11；不是冲突，是“功能键/全部键”的差别 |

---

## 5. 非代码事实 / 提案（不得当作仓库事实）

| 内容 | 性质 | 位置 | 说明 |
|---|---|---|---|
| 5,000 请求/天、100 步、2~5 人、约 180 万 | **所有者口述** | 06 文首 | 仅用于容量判断；不是代码事实 |
| 统计页“4 秒”、总览“14 秒” | **既有注释/实测线索** | 05 P-06；config 注释 | 不是当前部署的实时测量 |
| `session_timeline`/`trace_preview` 表结构、`app/query`、`domain/*` | **目标态提案** | 07 §2.4/§2.1 | 代码中不存在；文首已声明 |
| 页面高度 4,856/11,525/4,359px、触控 39/40 等 | **Playwright 本地实测** | 08 §1/§7 | 依赖本地 mock 数据与 1440×900/390×844；不可从仓库复现 |
| UI 验收目标（<1,200px、<2,000px、tab≤4） | **设计目标** | 07 §5.6；08 §2/§6 | 不是现状；用于验收 |
| “3 套解析器 + 1 视图层”的处置建议 | **架构判断** | 06/07 | 3 套解析器是事实；“删 parser.go”是提案 |

---

## 6. 仍存疑 / 无法从仓库验证

| 项 | 状态 | 原因 |
|---|---|---|
| 生产页面截图与真实数据 | **未收到** | 本次使用本地 SQLite + mock 上游；如提供生产截图，可再做视觉细节复核 |
| 08 的页面高度/触控比例 | **不可从仓库复现** | 需要 Playwright + 同一份 mock 数据；`00_INDEX §4` 已登记 |
| 10/11 的每一条资产登记 | **未逐条复核** | 本轮只核验与 06/07/08 相关的事实；10/11 作为基线使用 |
| `formal/tla`、`tests/live`、`scripts/` | **未运行** | 需要外部环境/模型；`00_INDEX §4` 已登记 |
| 生产部署的 `logs` 实际列数 | **以 fresh 库口径** | 老库可能缺运行时列，`ensureColumn` 会补；57 是 fresh/升级后口径 |
| UI 像素级视觉判断 | **非本报告结论** | 08 只对布局/尺寸/组件结构负责；配色/对比度由 tokens 测试覆盖 |

---

## 7. 复现命令（节选）

```bash
# logs 列数
awk '/CREATE TABLE IF NOT EXISTS logs \(/,/\);/' internal/store/sqlite_schema.go | grep -cE '^\s+[a-z_]+ '
grep -c 'ensureColumn("logs"' internal/store/schema_bootstrap.go

# 解析器 / 探测
grep -rn "func .*Parse\|type .*Parser" pkg/llm pkg/observe pkg/xir --include='*.go' | wc -l
grep -rn "http.Client{Timeout" internal --include='*.go' | grep -v _test

# 组件/样式
grep -rln 'const PANEL_HEAD' web/monitor-ui/src | wc -l
grep -rh '^export function format' web/monitor-ui/src | sed 's/(.*//' | sort -u | wc -l
grep -rhoE 'text-\[[^]]+\]' web/monitor-ui/src | wc -l
grep -rho 'z-\[[^]]*\]' web/monitor-ui/src | wc -l

# tab 数
grep -n "const traceTabs" -A 12 web/monitor-ui/src/routes/TraceDetailPage.tsx
grep -n "const tabs = \[" -A 12 web/monitor-ui/src/routes/SessionDetailPage.tsx
grep -n "id: \"findings\"\|id: \"xir\"" web/monitor-ui/src/routes/QualityPage.tsx
```

---

## 8. 最终判定

- **06**：产品判断/处置矩阵是主观建议，但引用的事实已完成 v2 对齐；没有发现会改变“保留/重塑/砍掉”结论的事实错误。
- **07**：作为目标态提案，现状引用已对齐；`session_timeline`/`app/query` 等未被误写成现状。路线图的工期/预算是提案，不是事实。**v3 之后**：读模型粒度、解析事务、性能门禁、依赖方向已按 §9 修正。
- **08**：源码/组件事实已对齐；页面尺寸是本地实测，已明确标注不可从仓库复现。若用于对外汇报，建议附上截图与测量日期。
- **文档间一致性**：`06` 的功能计数（126/70/43/12/1）、`07` 的 P0/P1/P2 依赖、`08` 的页面/组件结论已互相引用；未发现“同一事实在不同文档给出互斥结论”的情况（计数差异已按口径说明）。

---

## 9. 第三轮：架构红队复审与方案修正（2026-12-12）

> **起因**：以"冷酷架构师 + 红队"的视角，假设方案明天上线，按并发/部分失败/性能拐点/权限四个维度做穿透式复审。**只改文档，不改源码**；每条结论都附可复现证据。
> **结论**：v2 的**事实底子基本可信**（下表 §9.2 的 6 条抽查全部为真），但**方案本体有 9 处硬伤**，其中 1 处是粒度错误（会让核心表的容量推算失真两个数量级），1 处会阻断上线（长事务 + 5 分钟回收导致同一 trace 被两个 worker 解析）。

### 9.1 已修正的 9 处

| # | 原方案（v2） | 问题 | v3 修正 | 证据 |
|---:|---|---|---|---|
| 1 | `trace_timeline`：一行一 trace，`steps_json` 存 100 个 step | 一个 trace 就是一个 step；按 trace 存整段会话，要么每行 1 步（JSONB 纯开销），要么同会话 100 行重复（写入放大 100×）。"1.8 亿 step = 180 万 × 100"由此失真 | 改为 `session_timeline`（一行一会话，约 1.8 万行）+ `trace_preview` 两列窄表 | `internal/sessionsteps/types.go:146-147`（Step = one client-visible model exchange） |
| 2 | `processJob` 5 次写合成一个事务（含 findings） | 检测器 bug 会回滚已可用的 observation；长事务撞上 5 分钟回收；`SaveObservation`/`SaveFindings`/`MarkParseJobDone` 都没有 `ctx`/`Tx` 形参，跨两套驱动 | 两段式：observation + 时间线数字一个事务；findings 独立、失败写事件并标 `degraded`；加租约 | `observeworker/worker.go:354-367`、`:127-135`；`store/observation_store.go:193/348`；`store/job_store.go:364` |
| 3 | 回填"重读 180 万个 cassette，2~4 天" | 按会话物化后上限约 1.8 万次；成本是 IO 不是行数；fresh/backfill 在**同一个 goroutine**里串行执行，"车道隔离"名不副实 | 首访问懒构建 + 后台只补热点；fresh/backfill 各自 goroutine；按 `sum(cassette_size)` 估成本 | `observeworker/worker.go:154-176`；`03 §6.1` 的"不可能延迟新 trace"在执行层不成立 |
| 4 | 新表双写无版本护栏 | 三个写者（fresh/backfill/reanalysis），旧 builder 会覆盖新行，表现为"统计数字随机变化" | `ON CONFLICT ... WHERE builder_version <= EXCLUDED.builder_version` + 单写者或租约 | `reanalysis/service.go:587/618` |
| 5 | 性能预算直接进 DoD；`bench:monitor` 只在正文出现 | 门禁没有排期，Phase 0~2 的验收线不可证伪 | `bench:monitor` 进 Phase 0（P0-16）；门禁改"相对基线退化 >20%"；绝对阈值标注"待基线确认" | `07` 原 §2.6/§3.x |
| 6 | 只修 `server_model_detect` 的 body 上限 | 实测同类点 14 个（含 `POST /api/channels`） | P0 按类修：共享 `DecodeJSON(MaxBytesReader)` + CI grep | `grep -rln 'json.NewDecoder(r.Body)' internal/monitor` = 18 文件，仅 3 文件含 `MaxBytesReader` |
| 7 | 预览（`first_user_preview`/`steps_json.p`）直接落库 | 预览取自 cassette 原文 → 在应用库制造**第二个未遮蔽明文副本**，且进 `pg_dump` | 落库前过 `pkg/secretmask`；`trace.preview_bytes=0` 可关；retention 与 cassette 同步清理 | `pkg/secretmask` 接入点（AGENTS "遮蔽不变量"） |
| 8 | 新派生表未进清理清单 | `cleanup.go` 是硬编码清单，`db cleanup` 后会留孤儿行，让已删记录在列表"复活" | 新增 §2.4.2.3 登记义务 + `db cleanup` 行数归零验收 | `internal/store/cleanup.go:29-32` |
| 9 | "大表索引 `CREATE INDEX CONCURRENTLY`" | 带版本迁移由 golang-migrate 套事务，`CONCURRENTLY` 会失败并留 `dirty`（工具不提供 Force） | 改走既有非事务通道 `db migrate optimize-indexes` | `internal/appdbmigrate/migrate.go:34`（`PostgresIndexOptimizationAuthority`）、`:330-340`（ErrDirty 提示） |

**另修 3 处自相矛盾**：

| 矛盾 | 原位置 | 修正 |
|---|---|---|
| "依赖方向 `transport → app → domain → infra`" 与 "`domain` 禁止 import `infra`" 互斥；`06` 分层图还画了 5 条 domain→infra 箭头 | `07` 宪法 §2；`06` §3.4/§3.5 | 改为依赖倒置 `transport → app → domain ← infra`，端口在 `domain`；图改为 `domain → PORT ← infra` |
| 弃用窗口有三种（两个 release / 一个 release / 30 天） | `07` §2.3、§1.3C、`06` §2.5 | 收敛为两类：对外契约 = 两个 release 且 ≥30 天；内部实现/DB 对象 = 一个 release；明文/证据取更严 |
| `httpx` 统一客户端会误伤数据面（SSE 超时、自动重试、绕过 `internal/netproxy` 的 context 代理） | `07` §2.2、宪法 §3/§7 | 写入唯一豁免：数据面 SSE 不设整体 timeout、不自动重试，必须读 context 代理覆盖 |

### 9.2 本轮抽查为真的 v2 事实（给信用）

| 声明 | 核验方式 | 结果 |
|---|---|---|
| 容量/保留三键在代码与 `config.yaml` 零命中 | `grep -rn -e retention_days -e min_free_bytes -e response_body_limit_bytes .` | 0 命中，为真 |
| `processJob` 5 次独立写 | 读 `worker.go:354-367` | 为真 |
| 模型别名只查一跳 | `store.go:645-656` `ensureNoDirectAliasCycle` | 为真（A→B→C→A 可通过） |
| 详情/审计/步骤整文件 `os.ReadFile` | `server.go:2298/2408`、`audit/inspect.go:69`、`sessionsteps/extract.go:76` | 为真 |
| 4s 预算 / 4 worker；预览 200 项 / 8 worker / 2s / 4MiB | `sessionsteps/types.go:43-45`；`monitor/trace_preview.go:18-38` | 为真 |
| 手写生产码 ≈143k 行 | `find cmd internal pkg -name '*.go' -not -name '*_test.go'` = 181,794 行，减 Ragel 生成 38,509 行 = 143,285 | 与 05 一致 |

### 9.3 仍未验证（不得当作已验收）

| 项 | 状态 | 说明 |
|---|---|---|
| 真实部署的 p50/p95 基线 | **不存在** | 所有性能阈值在 P0-16 之前只是目标值 |
| cassette 尺寸分布、steps/会话分布 | **不存在** | 容量与回填成本的唯一可靠输入 |
| `task bench:monitor` | **不存在** | Phase 0 交付物，缺它则门禁无法执行 |
| UI 尺寸/触控实测 | 不可复现 | 需把 Playwright 脚本 + mock 数据入库，否则只能当设计目标 |
| `11` 的资产登记（423 行） | 未逐条复核 | 口径与 `01`/`12` 不完全一致（如 CLI 节点 66 vs 55），引用时须注明范围 |
| 生产量级 soak / 故障注入 | 未做 | 见 07 §2.7 与本文 §9.4 的黑盒验收建议 |

### 9.4 黑盒验收（放行条件，建议做成 `task accept:blackbox`）

| # | 场景 | 通过判据 |
|---:|---|---|
| 1 | 事实源保真：200 条混合请求（含 SSE/大 body/中文），随机 10% 用 `pkg/replay` 回放 | 落盘数 = 2xx 数；解析失败 0；回放字节 diff 0；RSS <512MB |
| 2 | 并发 + `kill -9` 恢复 | 30 分钟内每条记录"已解析"或"显式失败"；`running` >5min 行数 0；重复 findings 0；孤儿补齐 <10min |
| 3 | 读模型 oracle：从 cassette 独立重算 1% 会话，与 `/api/sessions/{id}/steps` 对比 | 不一致 0 行；`builder_version` 无降级；回填期间 fresh p95 退化 <20% |
| 4 | 容量红线：数据盘限 2GB 灌 3GB | 截断 0、静默丢弃 0、转发成功率 100%、产生 warning 事件；`db cleanup` 后新表归零 |
| 5 | 安全矩阵：79 条 `/api/*` × 无凭证/过期 JWT/越权；每个 POST 发 100MB | 401/403 正确；大 body 413 且 RSS 增量 <50MB；reveal 有不可篡改审计；secret 命中 0 |
