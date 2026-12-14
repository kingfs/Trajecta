# 09 原子级重构执行任务清单（Phase 0 ~ Phase 3）

> **输入**：`07_refactoring_blueprint.md`（含已融合的 §5 前端 UI 重塑方案）、`06_product_and_design_critique.md`、`08_ui_ux_and_components_audit.md`。
> **本文性质**：**执行计划**，不是代码事实文档。它把 06/07/08 的结论拆成可独立验证、可独立提交的原子任务；与代码冲突时以代码与 `AGENTS.md` 为准（`00_INDEX.md` §6）。
> **口径**：`07` 的 ID（`P0-*` / `P1-*` / `P2-*` / `P3-*` / `UI-*`）保留原编号用于追溯，本清单用 `Task X.Y` 重新编号；映射见 §2。
> **版本**：v1（2026-12-12）。基线提交与 `06`/`07`/`08` 相同；`09` 不随代码同步，只随**执行进度**更新勾选状态。

---

## 0. 使用说明（执行者必读）

### 0.1 什么叫"一个原子任务"

一个任务必须同时满足下面五条，否则说明它还需要继续拆：

| # | 约束 | 判定方式 |
|---|---|---|
| 1 | 生产文件改动 ≤5 个（测试文件、`testdata/` 夹具、`bun.lock` 不计入） | `git diff --stat` 人工核对 |
| 2 | 可以独立编译 | `go build ./...` 或 `cd web/monitor-ui && bun run typecheck` 绿 |
| 3 | 可以独立测试 | 任务自带 `硬性验收标准` 中的命令，不依赖后续任务 |
| 4 | 可以独立提交与回滚 | 一个任务 = 一个 commit；回滚 = `git revert <sha>` |
| 5 | 不改变下游任务的目录所有权 | 任务声明的 `目录权限` 覆盖全部改动文件 |

> **反例**："重写 Trace 详情页" 不是一个任务，是 Batch A 的 8 个任务；"统一错误处理" 不是，是 `Task 1.1`~`Task 1.4`。
>
> **机械批改例外**：单一模式的全量替换（`PANEL_HEAD` → `<Panel>`、`z-[…]` → token、i18n 键迁移、旧 shim 删除）允许超过 5 个文件，但必须同时满足：① 只做一种模式替换，不改逻辑/数据流；② 用一条 `grep`（替换后命中 0）+ `bun run typecheck` 证明；③ 一个 commit、可整批 `git revert`。适用任务在正文标注"机械批改"。

### 0.2 提交规范

```text
refactor(<area>): [Task X.Y] <一句话结果>

- 契约影响：无 / 只增不减 / 破坏（必须写明窗口）
- 迁移：无 / 新迁移文件 / 走 optimize-indexes
- 回滚：git revert 即可 / flag 名 / 旧 handler 保留到何时
- 验证：<粘贴硬性验收命令的最后一行>
```

`<area>` 取值：`proxy` `gateway` `router` `store` `monitor` `appdb` `recorder` `secretmask` `web` `cli` `contract` `bench`。

### 0.3 全局只读红线（所有任务默认适用，任务里不再重复展开）

以下路径**任何任务都不得修改**，除非该任务在 `目录权限` 里显式解禁：

| 红线 | 原因 |
|---|---|
| `pkg/recordfile/**` 的字节布局（prelude magic、meta header、V3 编码） | 录制格式是签名契约，改它波及 replay/import/legacy（`AGENTS.md`「Record File Format」） |
| `pkg/secretmask/rules_ragel.go`、`pkg/secretmask/indicator_ragel.go` | Ragel 生成物，手改会被下次生成静默覆盖 |
| `ent/**` 生成代码 | 由 `task generate:ent` 生成；Phase 1 起 ent 冻结 |
| `docs/audit/01`–`08`、`10`–`12` | 冻结的一次性决策记录（`00_INDEX.md` §6）；唯一例外见 `Task 0.49` |
| `docs/audit/09_task_checklist.md`（本文件） | 只有集成负责人能勾选/改任务，执行 Agent 只读，防止并行覆盖 |
| `logs/`、`server`、`trajecta`、`data/`、`secret_mask_mappings.db` | 运行时数据与二进制 |
| `internal/monitor/ui/dist/**` | 前端构建产物；`Task 0.24` 后只保留占位 `index.html` |

### 0.4 并行协作协议（Phase 3 专用）

1. **开工前打冻结 tag**：`git tag freeze-batch-<X>`，批次任务只允许基于该 tag 之后的主线提交开工。
2. **目录所有权锁**：每个 `[并行 Batch X]` 任务写明 `允许写入` 与 `严格只读`；写到自己锁外的文件即为违约，PR 直接关闭。
3. **不跨批修改**：需要改别人的目录 = 提"依赖补齐"任务，由集成负责人在**串行阶段**补，不允许顺手改。
4. **共享件只读**：`web/monitor-ui/src/shared/**`、`src/entities/**`、`src/app/**`、`src/styles/**`、`internal/**`、`ent/postgres-migrations/**`、`Taskfile.yml`、`package.json` 在 Phase 3 全部冻结（除 `Batch J` 明确解禁的后端目录）。
5. **冲突处理**：同一文件被两个批次改了 → 后合入者 `rebase` 并在 PR 里附 `git diff freeze-batch-<X>..HEAD -- <file>`；语义冲突由集成负责人裁决，不接受"两边都留"。
6. **退役责任**：共享组件的旧文件删除归**最后一个仍然引用它的批次**，且删除前必须 `grep -rn` 证明引用为 0；无人认领的残留进 `Task 3.66`。
7. **验收证据**：每个 PR 必须贴命令最后一行输出；UI 任务另附桌面 + 移动截图（`1440×900` / `390×844`）与 `task ui:measure` 的 JSON 片段。

### 0.5 环境与命令前置

| 用途 | 命令 | 说明 |
|---|---|---|
| Go 全量门禁 | `task check:quick` | `fmt:check` + `lint` + `test:short` |
| Go 单包 | `go test ./<pkg> -run <Test> -count=1` | 任务默认验收 |
| 前端门禁 | `cd web/monitor-ui && bun run typecheck && bun run lint && bun run test:unit` | 或 `task ui:test` |
| 前端浏览器 | `cd web/monitor-ui && bunx playwright test <spec>` | fixture server 见 `test-fixtures/monitor_real_server.go` |
| Postgres 集成 | `TRAJECTA_TEST_POSTGRES_DSN=... go test -p 1 -count=1 ./internal/store ./internal/appdbmigrate` | CI 有同款 job |
| 生成文件 | 改 `rules.rl`/`rule.go` 后 `task generate:secretmask`；改 ent schema 后 `task generate:ent` | 禁止手改生成物 |

### 0.6 计数口径

- 任务总数 = 本文件所有 `- [ ] [Task` 行；当前 **183** 个（逐阶段见 §10）。
- 串行任务 = Phase 0/1/2 的全部任务；并行任务 = Phase 3 的全部任务，按 Batch A~M 分组。
- 一个任务的"文件数"指生产文件；`testdata/`、`*_test.go`、`bun.lock` 单列。

---

## 1. 总览与阶段重排

### 1.1 阶段重排说明（本清单对 07 的相位重定义）

`07` 的原始分相是"止血(0) → 底座(1) → 逐模块替换(2，含并行) → 性能打磨(3)"；本清单按本轮执行的铁律重排为：

| 本清单 | 内容 | 与 07 的对应 |
|---|---|---|
| **Phase 0（串行）** | 删冗余功能、补核心 E2E 安全网、修致命设计错误（X-01~X-06）、统计页"数字先返回"、条件项建表 | 07 Phase 0 全部 + `P0-16` 基线 |
| **Phase 1（串行）** | 数据库 Schema 改造（expand）、后端唯一公共底座（`apierr`/`httpx`/`cassette.Reader`/`app/query` DTO）、接口契约冻结、前端 Design Tokens 冻结与原语裁决 | 07 Phase 1 的 `P1-S1~S8` + `P2-S4` 前置 |
| **Phase 2（串行）** | 唯一前端 UI 组件库落地、导航壳、queryKeys、页面切换机制、会话读模型收口、旧组件清理 | 07 Phase 1 的 `P1-P1~P6`、`P2-S1~S4`、`UI-S2/S3` |
| **Phase 3（并行 Batch A~M）** | 各独立页面按新 IA 重写、独立后端模块收敛与调优、下线删除、独立模块补测试、收尾打磨 | 07 Phase 2 的 `P2-P1~P10` + Phase 3 的 `P3-1~P10` |

**为什么把 07 的 Phase 1/2 交叉项拆成两个串行阶段**：`07` 的 Phase 1 里混着"串行底座"（`P1-S*`）和"可并行的组件落地"（`P1-P1~P6`）。用户铁律要求 Phase 0~2 只放共享底座与契约，因此：

- `P1-P1~P6`（Panel/format/URL/Modal/AsyncState/queryKeys）**上移为 Phase 2 串行任务**——它们是全站组件底座，一旦与页面重写并行就会再造一代方言；
- `P2-S1~S4`（导航壳、会话读模型、页面 flag、删 `monitor/parser.go`）**保留在 Phase 2**——所有页面批次都依赖它们；
- `P2-P1~P10` 与 `P3-1~P10` **全部下移 Phase 3**，成为 Batch A~M。

### 1.2 总览表

| 阶段 / 批次 | 主题 | 任务数 | 执行模式 | 入口依赖 | 退出判据（摘要） |
|---|---|---:|---|---|---|
| Phase 0 | 安全网 + 基线 + 减法 + 致命错误 | 52 | `[串行]` | 无 | 契约测试进 CI；X-01~X-06 关闭；白名单外解码点 grep = 0；统计页数字 <300ms；基线入库 |
| Phase 1 | Schema + 平台底座 + 契约 + Tokens | 41 | `[串行]` | Phase 0 | `apierr`/`httpx`/`cassette.Reader` 唯一；trace DTO 只增不减；迁移 parity 绿；tokens 冻结 |
| Phase 2 | 组件库 + 壳层 + 读模型收口 | 24 | `[串行]` | Phase 1 | 每类组件 1 个公开入口；导航 5 组；`monitor/parser.go` 删除；`PANEL_HEAD` 清零 |
| Phase 3 · Batch A | Trace 详情 | 8 | `[并行 A]` | Phase 2 | 4 tab、单主操作、首屏 <500ms、移动 4 tab 可见 |
| Phase 3 · Batch B | Session 详情 | 4 | `[并行 B]` | Phase 2 | 3 tab、H1=session、时间线首屏 |
| Phase 3 · Batch C | 流量列表 | 6 | `[并行 C]` | Phase 2 | 桌面行 ≤56px、移动行 ≤120px、行可点、底部分页 |
| Phase 3 · Batch D | 概览与实时 | 3 | `[并行 D]` | Phase 2 | 4 KPI、2 图、首屏见"需要复查" |
| Phase 3 · Batch E | 渠道 | 5 | `[并行 E]` | Phase 2 | 列表 y<400、无嵌套交互、零值"未探测" |
| Phase 3 · Batch F | 模型 | 3 | `[并行 F]` | Phase 2 + `Task 1.19` | 一页三 tab、行 ≤64px |
| Phase 3 · Batch G | 路由 | 2 | `[并行 G]` | Phase 2 | 策略/限流/Inspector 独立成页 |
| Phase 3 · Batch H | 质量与安全 | 4 | `[并行 H]` | Phase 2 | 3 tab、X-07 reveal 审计、lineage 内联 |
| Phase 3 · Batch I | 系统 | 3 | `[并行 I]` | Phase 2 | 6 tab、状态摘要、About 合并 |
| Phase 3 · Batch J | 后端读模型与运维 | 7 | `[并行 J]` | Phase 1/2 | keyset <300ms、总览 <1.5s、不再全盘 walk |
| Phase 3 · Batch K | 下线与删除 | 7 | `[并行 K]` | Phase 0 计数 + 弃用窗口 | 30 天零调用；旧入口 404/审计移除 |
| Phase 3 · Batch L | 独立模块补测试 | 7 | `[并行 L]` | Phase 1/2 | 覆盖率缺口关闭；golden 冻结 |
| Phase 3 · Batch M | 收尾校验（批内串行） | 7 | `[并行 M]` | A~I 合并后 | axe 无 critical；无硬编码中文；bundle -20% |

### 1.3 关键路径（不可压缩的串行链）

```text
Task 0.1→0.5（安全网）
  → 0.11→0.13（基线）
  → 0.28→0.33（解码收敛）
  → 0.34→0.36（两段式事务）
  → 0.43→0.45（cassette 读上限）
  → 0.46→0.49（数字先返回 + 决策门）
  → 1.1→1.4（apierr）
  → 1.11→1.13（cassette.Reader）
  → 1.14→1.16（trace DTO）
  → 1.23→1.24（契约门禁）
  → 1.39→1.41（tokens + 原语裁决）
  → 2.1→2.14（组件库 + 实体层）
  → 2.16→2.20（壳层 + 读模型收口）
  → Phase 3 各 Batch
```

其余串行任务（删冗余、Schema CHECK、store 拆分、CLI 整理）不在关键路径上，可交错执行，但**不得越过其 `前置依赖`**。

---

## 2. 追溯表：07 / 06 / 08 → 本清单

> 用途：任何一个 07 条目都能查到它被拆成了哪几个任务；任何一个任务都能查到它对应哪条决策。**未被映射的 07 条目视为漏拆**，由集成负责人在 review 时补齐。

### 2.1 07 Phase 0

| 07 ID | 事项 | 本清单任务 |
|---|---|---|
| P0-16 | `bench:monitor` 基线 + 分布 + 门禁 | `0.11` `0.12` `0.13` `0.14` `0.15` |
| P0-10 | 契约基线（API/MCP/CLI/replay/错误码） | `0.1` `0.2` `0.3` `0.4` `0.5` `0.6` `0.7` `0.8` `0.9` `0.10` |
| P0-1 | 仓库卫生：`dist` 移出版本库 | `0.24` |
| P0-2 | 删死组件/死 Hook/死依赖 | `0.16` `0.17` |
| P0-3 | 删死配置（telemetry）+ 死表兼容引用 | `0.18` `0.19` `0.20` |
| P0-4 | XIR 结构页下线 + 文档迁移 | `0.21` `0.22` `0.23` |
| P0-5 | X-01 两段式解析事务 + job 租约 | `0.34` `0.35` `0.36` `0.37` `0.38` |
| P0-6 | X-02 全部解码点限长 + CI grep | `0.28` `0.29` `0.30` `0.31` `0.32` `0.33` |
| P0-7 | X-05 别名语义二选一 | `0.39` |
| P0-8 | X-06 cassette 读上限 | `0.43` `0.44` `0.45` |
| P0-9 | X-04 容量/保留配置 + 写前检查 | `0.41` `0.42` |
| P0-11 | 使用计数 | `0.25` `0.26` |
| P0-12 | EventsPage i18n | `0.27` |
| P0-13 | X-03 `execution_events.status` 封闭词汇 | `0.40` |
| P0-14 | 条件项：`session_timeline` + `trace_preview` | `0.50` `0.51` `0.52` |
| P0-15 | 统计页数字先返回 | `0.46` `0.47` `0.48` `0.49` |

### 2.2 07 Phase 1 / Phase 2

| 07 ID | 事项 | 本清单任务 |
|---|---|---|
| P1-S1 | `platform/apierr` + 统一 decode/validate | `1.1` `1.2` `1.3` `1.4` `1.5` + `0.28` |
| P1-S2 | `platform/httpx` 唯一 HTTP client | `1.6` `1.7` `1.8` `1.9` `1.10` |
| P1-S3 | `infra/cassette.Reader`（上限 + 缓存 + singleflight） | `1.11` `1.12` `1.13` |
| P1-S4 | `app/query` trace DTO + `transport/httpmonitor/traces.go` | `1.14` `1.15` `1.16` |
| P1-S5 | `session_timeline` 读模型 + 懒构建 | `2.20`（+ 条件项 `0.50`~`0.52`） |
| P1-S6 | 索引审计 + 慢查询清单 | `1.20` `1.21` `1.22` |
| P1-S7 | 契约测试接 CI + 迁移 parity | `1.23` `1.24` |
| P1-S8 | tokens + 唯一原语冻结 | `1.39` `1.40` `1.41` |
| P1-P1 | `Panel`/`PanelHead` 替换 22 份 `PANEL_HEAD` | `2.1` `2.21` |
| P1-P2 | `lib/format.ts` 收敛 | `2.9` |
| P1-P3 | URL 状态统一 nuqs | `2.10` |
| P1-P4 | `Modal` + 三个变体 | `2.5` |
| P1-P5 | `AsyncState`/`EmptyState`/`Skeleton` | `2.7` |
| P1-P6 | `queryKeys` + WS 资源失效 | `2.12` `2.13` |
| P1-P7 | 渠道/模型 IA 与路由拆分 | `3.22`~`3.29` |
| P1-P8 | 质量页合并方案 | `3.32` |
| P1-P9 | System IA 合并 | `3.36` |
| P1-P10 | reveal 审计（两个端点默认打码） | `3.34` |
| P2-S1 | 导航壳 5 组 | `2.16` |
| P2-S2 | 会话 DTO + timeline 聚合 | `2.20` |
| P2-S3 | 页面切换机制（flag + 旧页保留） | `2.17` |
| P2-S4 | 删除 `monitor/parser.go` | `2.19` |
| P2-P1 / UI-P3 | Trace 详情 9→4 tab | `3.1`~`3.8` |
| P2-P2 / UI-P4 | Session 详情 7→3 tab | `3.9`~`3.12` |
| P2-P10 / UI-P2 | 流量列表 | `3.13`~`3.18` |
| P2-P7 / UI-P1 | Overview + Live | `3.19`~`3.21` |
| P2-P4 / UI-P5 | Channels | `3.22`~`3.26` |
| P2-P5 / UI-P6 | Models | `3.27`~`3.29` |
| P2-P6 | Routing | `3.30` `3.31` |
| P2-P3 / UI-P7 | Quality | `3.32`~`3.35` |
| P2-P8 / UI-P8 | System | `3.36`~`3.38` |
| P2-P9 | 12 项减法 / 下线 | `3.46`~`3.52` + 各页面任务内的 tab 删除 |

### 2.3 07 Phase 3 / 08 UI 组件 / 06 横切

| 07 / 08 ID | 事项 | 本清单任务 |
|---|---|---|
| P3-1 | Keyset 分页 | `1.18`（**上移为串行**：查询契约共享，不能与页面并行改） |
| P3-2 | `overview_daily`（条件项） | `3.40` |
| P3-3 | `session_models`（条件项） | `3.41` |
| P3-4 | 虚拟滚动 | `3.18`（列表）+ `3.4`/`3.11`（详情长列表） |
| P3-5 | 缓存调优 | `3.60` |
| P3-6 | `cassettes reconcile` 手动/增量 | `3.42` |
| P3-7 | 视觉打磨 | `3.64` |
| P3-8 | a11y | `3.62` |
| P3-9 | i18n 全量 | `3.63` |
| P3-10 | retention 自动化 + 空间告警 | `3.61` |
| UI-S1 | Design tokens 冻结 | `1.39` `1.40` |
| UI-S2 | 唯一原语裁决 | `1.41` |
| UI-S3 | 死组件 + `PANEL_HEAD` + shim 清理 | `2.21` `2.22` `2.23` `2.24` |
| UI-C1 | Modal/Drawer 收敛 | `2.5` |
| UI-C2 | Badge 收敛 | `2.6` |
| UI-C3 | 状态收敛 | `2.7` |
| UI-C4 | URL 状态收敛 | `2.10` |
| UI-C5 | 表格收敛 | `2.3` |
| UI-C6 | 视觉一致性 | `2.22` `2.23` `3.64` |
| UI-C7 | 空态动作 | `3.15` `3.17` `3.24` `3.29` `3.33` |
| UI-C8 | 全局 ErrorBoundary | `2.11` |
| 06 X-01~X-06 | 横切缺陷 | `0.34`~`0.39`、`0.28`~`0.33`、`0.40`、`0.43`~`0.45`、`0.41`/`0.42` |
| 06 X-07 | 明文 reveal 审计 | `3.34` |
| 06 §1.4 | 18 项重复建设 | 生产层：`0.20` `0.39` `1.32` `1.33` `1.34` `1.35` `1.36` `1.37` `1.38` `2.19` `3.50`；前端层：`2.1`~`2.15` `2.21`~`2.24` |

---

## 3. Phase 0：安全网 + 基线 + 减法 + 致命错误（`[串行]`）

> **执行顺序**：`0.1`~`0.15` 必须先于任何行为改动（安全网与基线先落地），否则后面所有"改了但看不出坏了"的任务都不可验收。
> **退出标准**见 §3.8。

### 3.1 E2E 安全网与契约基线（`0.1`~`0.10`）

- [x] [Task 0.1] 契约 golden 工具包
  - **执行模式**：串行
  - **前置依赖**：无
  - **目录权限**：允许写入 `internal/testgolden/`（新增 `golden.go`、`golden_test.go`、`testdata/`）；严格只读 `pkg/**`、`internal/**`（除本包）、`docs/audit/**`、`Taskfile.yml`。
  - **改造要点**：
    - 提供 `AssertJSONGolden(t, name string, payload any)` 与 `AssertBytesGolden(t, name string, data []byte)`；`-update` 开关重写 golden。
    - 归一化钩子：`time.Time`、`*_at`/`duration_ms`/`latency_ms`、随机 id 统一替换为 `<volatile>`，避免 golden 因时间抖动而红。
    - 不做"缺失即跳过"：golden 文件不存在且未加 `-update` 时直接 `t.Fatal`，防止新端点悄悄逃出契约网。
    - 禁止把本包做成"通用测试框架"——只服务 `0.2`~`0.8` 五类快照（3 个真实调用方以上才抽象）。
  - **硬性验收标准**：
    - `go test ./internal/testgolden -count=1` 绿；`go vet ./internal/testgolden` 无输出。
    - `task fmt:check` 与 `task lint` 绿。
    - 自测覆盖 `-update`：`go test ./internal/testgolden -run TestGoldenUpdate -count=1` 通过，且 `-update` 后 `git status internal/testgolden/testdata` 仅 golden 文件变化。

- [x] [Task 0.2] `pkg/replay` golden（V3 5 条 + V2 5 条）
  - **执行模式**：串行
  - **前置依赖**：Task 0.1
  - **目录权限**：允许写入 `pkg/replay/golden_test.go`、`pkg/replay/testdata/golden/**`；严格只读 `pkg/replay/replay.go` 与其余生产文件、`pkg/recordfile/**`。
  - **改造要点**：
    - 覆盖 5 类样本：普通 JSON、SSE 流、工具调用、usage 计费、带遮蔽假值的响应。
    - V3 用 `# trajecta/v3`，V2 用固定 2KB header（`LLM_PROXY_V2`）；断言 replay 返回的 status、header 子集、body 字节。
    - 只加测试，不动 `pkg/replay` 生产代码；任何 golden 变化都必须由后续任务显式声明（列入 §9 停止线）。
  - **硬性验收标准**：
    - `go test ./pkg/replay -run TestGolden -count=1` 绿。
    - `ls pkg/replay/testdata/golden/v3-*.http | wc -l` = 5 且 `ls pkg/replay/testdata/golden/v2-*.http | wc -l` = 5。
    - `grep -l "LLM_PROXY_V2" pkg/replay/testdata/golden/v2-*.http | wc -l` = 5。
    - `task test:short` 绿。

- [x] [Task 0.3] cassette 字节 golden（V3 布局冻结证明）
  - **执行模式**：串行
  - **前置依赖**：Task 0.1
  - **目录权限**：允许写入 `internal/recorder/cassette_bytes_golden_test.go`、`internal/recorder/testdata/golden/**`；严格只读 `internal/recorder/recorder.go`、`pkg/recordfile/**`。
  - **改造要点**：
    - 注入固定时钟 + 固定 trace id + 固定 `output_dir`，录制一次完整交换，断言**整个文件字节**（prelude magic、meta `version: LLM_PROXY_V3`、事件段）。
    - 两种 prelude 形态各 1 条：`trace.minimal_cassette=true`（raw HTTP + layout/identity）与默认（含事件）。
    - 断言"写入后再读回"字节稳定，防止编码器引入非确定性 map 顺序。
  - **硬性验收标准**：
    - `go test ./internal/recorder -run TestCassetteBytesGolden -count=1` 绿。
    - `go test ./internal/recorder -run TestCassetteBytesGolden -count=20` 稳定（无 flake）。
    - `task test:short` 绿。

- [x] [Task 0.4] SSE 事件顺序 golden
  - **执行模式**：串行
  - **前置依赖**：Task 0.1
  - **目录权限**：允许写入 `internal/proxy/sse_order_golden_test.go`、`internal/proxy/testdata/golden/**`；严格只读 `internal/proxy/**` 生产文件、`internal/gateway/**`。
  - **改造要点**：
    - 用 `httptest` 上游回放固定 SSE：`message_start` → 多个 `content_block_delta` → `message_delta(usage)` → `message_stop`；OpenAI chat 侧 `data:` 帧 + `[DONE]`。
    - 断言客户端收到的**帧序列与拼接字节**，以及 `stream_options.include_usage` 注入后的 usage 帧位置。
    - 覆盖 1 条 Responses 原生直通（加密 reasoning 原样输出，不得替换终值）。
  - **硬性验收标准**：
    - `go test ./internal/proxy -run TestSSEOrderGolden -count=1` 绿。
    - `go test -race ./internal/proxy -run TestSSEOrderGolden -count=1` 绿。
    - `task test:short` 绿。

- [x] [Task 0.5] 10 条高频 API 的 JSON golden
  - **执行模式**：串行
  - **前置依赖**：Task 0.1
  - **目录权限**：允许写入 `internal/monitor/api_golden_test.go`、`internal/monitor/api_golden_seed_test.go`、`internal/monitor/testdata/golden/api/*.json`；严格只读 `internal/monitor/**` 生产文件、`internal/store/**`。
  - **改造要点**：
    - 10 端点固定：`/api/traces`、`/api/traces/{id}`、`/api/sessions`、`/api/models`、`/api/model-square`、`/api/channels`、`/api/findings`、`/api/overview`、`/api/settings/routing`、`/api/events`。
    - 内存 SQLite + 确定性种子（3 trace / 2 session / 1 channel / 3 model / 2 finding）；时间与会话 id 走归一化。
    - golden 是**字段集合**契约：后续任何 handler/DTO 改造都必须让它继续绿，字段只增不减。
  - **硬性验收标准**：
    - `go test ./internal/monitor -run TestAPIGolden -count=1` 绿。
    - `ls internal/monitor/testdata/golden/api/*.json | wc -l` = 10。
    - `go test ./internal/monitor -count=1` 绿。

- [x] [Task 0.6] MCP 22 工具 schema 快照
  - **执行模式**：串行
  - **前置依赖**：Task 0.1
  - **目录权限**：允许写入 `internal/mcpserver/schema_snapshot_test.go`、`internal/mcpserver/testdata/tools.json`；严格只读 `internal/mcpserver/**` 生产文件。
  - **改造要点**：
    - 快照每个工具的 `name`、`description`、`inputSchema`；按 name 排序输出，保证 diff 可读。
    - 新增/删除工具必须同时改快照并在 PR 说明"契约影响"；描述里禁止出现版本号/日期，避免无意义 diff。
  - **硬性验收标准**：
    - `go test ./internal/mcpserver -run TestToolSchemaSnapshot -count=1` 绿。
    - `jq '.tools | length' internal/mcpserver/testdata/tools.json` = 22。

- [x] [Task 0.7] CLI `--help` 与 JSON envelope 快照
  - **执行模式**：串行
  - **前置依赖**：Task 0.1
  - **目录权限**：允许写入 `internal/cli/contract_snapshot_test.go`、`internal/cli/testdata/**`；严格只读 `internal/cli/**` 生产文件、`cmd/**`。
  - **改造要点**：
    - 覆盖 5 个根：`db`、`audit`、`analyze`、`export`、`auth`；快照 `--help` 文本 + 一次 `--format json` 失败输出 + 退出码。
    - 断言退出码表，确保后续 `Task 3.44` 的 CLI 分组整理不悄悄改码。
  - **硬性验收标准**：
    - `go test ./internal/cli -run TestCLIContractSnapshot -count=1` 绿。
    - `go test ./internal/cli -count=1` 绿。

- [x] [Task 0.8] Proxy 错误码与信封快照
  - **执行模式**：串行
  - **前置依赖**：Task 0.1
  - **目录权限**：允许写入 `internal/proxy/errors_snapshot_test.go`、`internal/proxy/testdata/golden/errors/**`；严格只读 `internal/proxy/**` 生产文件。
  - **改造要点**：
    - 至少覆盖：`model_not_enabled`、`model_unknown`、`protocol_conversion_unsupported`、`invalid_encrypted_content`、鉴权失败、限流。
    - 每个码断言 HTTP status + JSON body；OpenAI 与 Anthropic 两个 renderer 各一条，作为 `Task 1.2` 的前置锚点。
  - **硬性验收标准**：
    - `go test ./internal/proxy -run TestErrorCodeSnapshot -count=1` 绿。
    - `ls internal/proxy/testdata/golden/errors/*.json | wc -l` ≥ 6。

- [x] [Task 0.9] Playwright 路由 smoke 扩展（8 页）
  - **执行模式**：串行
  - **前置依赖**：无
  - **目录权限**：允许写入 `web/monitor-ui/tests-real/route-smoke.spec.js`、`web/monitor-ui/tests-real/.snapshots/route-smoke.json`；严格只读 `web/monitor-ui/src/**`、`playwright*.js`、`test-fixtures/**`。
  - **改造要点**：
    - 对 8 个核心路由 `/overview`、`/traces`、`/traces/:id`、`/sessions/:id`、`/channels`、`/models`、`/audit`、`/system` 断言：无 `console.error`、无未捕获异常、`scrollWidth <= innerWidth`、至少渲染一个页面标题（记录 `h1`/`h2` 计数；有页面用 `h2` 当标题）。
    - **fixture 缺口**：`monitor_real_server.go` 不 seed 会话；没有会话种子时以 `/events` 顶替 `/sessions/:id`，并在快照里写 `sessionSeeded: false`，由 Session 详情批次补 fixture 后自动切回。
    - 附加记录：每页 tab 数、`h1`/`h2` 计数与整页高度写入 `tests-real/.snapshots/route-smoke.json`，供后续批次对比（不作门禁）。
    - 复用 `test-fixtures/monitor_real_server.go`（真实服务，不是 mock），不引入新依赖。
  - **硬性验收标准**：
    - `cd web/monitor-ui && bunx playwright test tests-real/route-smoke.spec.js --config playwright.real.config.js` 全绿。
    - `jq '.routes | length' web/monitor-ui/tests-real/.snapshots/route-smoke.json` ≥ 8。
    - `bun run test:ui:real` 自动收集该 spec 且全绿。

- [x] [Task 0.10] 契约门禁接入 Taskfile 与 CI
  - **执行模式**：串行
  - **前置依赖**：Task 0.2 ~ Task 0.8
  - **目录权限**：允许写入 `Taskfile.yml`、`.github/workflows/ci.yml`、`scripts/run-contract-tests.sh`（新增）；严格只读 `docs/audit/**`。
  - **改造要点**：
    - 新增 `task test:contract`：串行跑 replay/cassette/SSE/API/MCP/CLI/错误码七组 golden，失败即非零退出。
    - `ci.yml` 在 `go test ./...` 之后加 `Contract tests` 步骤；不重复跑整包测试。
    - 脚本输出统一为 `[contract] <suite> OK|FAIL`，便于 CI 日志检索。
  - **硬性验收标准**：
    - `task test:contract` 全绿且输出 7 行 `[contract]`。
    - 故意改坏一条 golden → 退出码非 0；恢复后再次绿（PR 附两次输出）。
    - `git diff --stat .github/workflows/ci.yml` 含新增步骤。

### 3.2 基线与门禁（`0.11`~`0.15`）

- [x] [Task 0.11] `bench:monitor` 种子数据生成器
  - **执行模式**：串行
  - **前置依赖**：Task 0.5
  - **目录权限**：允许写入 `internal/benchmonitor/seed.go`、`internal/benchmonitor/seed_test.go`；严格只读 `internal/store/**`、`internal/monitor/**`、`Taskfile.yml`。
  - **改造要点**：
    - 按 **1/100 缩放**生成：18,000 trace / 180 会话 / 每会话 100 step；缩放比写成导出常量 `SeedScale`，任何报告都必须带它。
    - 固定 `rand.NewSource`；同一 seed 两次运行产生逐行相同内容（先写测试再实现）。
    - 支持 `sqlite`（默认，临时文件）与 `postgres`（DSN 环境变量）两种落库；只写被测库，不碰真实 `output_dir`。
  - **硬性验收标准**：
    - `go test ./internal/benchmonitor -run TestSeedDeterministic -count=1` 绿（两次导出 hash 相同）。
    - `go test ./internal/benchmonitor -run TestSeedCounts -count=1` 绿（行数与 `SeedScale` 一致）。
    - `TRAJECTA_TEST_POSTGRES_DSN=... go test ./internal/benchmonitor -run TestSeedPostgres -count=1` 绿（无 DSN 时 `t.Skip`）。

- [x] [Task 0.12] `task bench:monitor` HTTP 基准
  - **执行模式**：串行
  - **前置依赖**：Task 0.11
  - **目录权限**：允许写入 `internal/benchmonitor/http_bench_test.go`、`internal/benchmonitor/report.go`、`Taskfile.yml`；严格只读 `internal/monitor/**`。
  - **改造要点**：
    - 4 条被测路径：`GET /api/traces?window=7d`、`GET /api/traces/{id}`、`GET /api/sessions/{id}/steps`、`GET /api/overview?window=30d`。
    - 用 `httptest.NewServer` 起**完整中间件链**（不是裸 handler），避免测出假数字。
    - 输出 `ns/op` + 独立采样的 p50/p95；写 `internal/benchmonitor/out/latest.json`（`out/` 进 `.gitignore`）。
  - **硬性验收标准**：
    - `task bench:monitor` 退出码 0；`jq -e '.endpoints | length == 4' internal/benchmonitor/out/latest.json`。
    - `jq -e '.scale == 100' internal/benchmonitor/out/latest.json`。
    - `go test ./internal/benchmonitor -run '^$' -bench . -benchtime 1x` 可编译可运行。

- [x] [Task 0.13] 基线快照与相对退化门禁
  - **执行模式**：串行
  - **前置依赖**：Task 0.12
  - **目录权限**：允许写入 `internal/benchmonitor/baseline.json`、`internal/benchmonitor/baseline_test.go`、`docs/DEVELOPMENT.md`（追加一节）；严格只读 `internal/monitor/**`。
  - **改造要点**：
    - `baseline.json` 只记录机器无关指标（每条路径 p95 + 相对基准）；绝对阈值只记录不判定（07 §2.6：没有基线的绝对数字不是 DoD）。
    - `TestBaselineBudget` 读 `out/latest.json` 与 `baseline.json`，**退化 >20% 失败**；没有 `out/latest.json` 时 `t.Skip`（CI 不跑 bench，避免抖动）。
    - `docs/DEVELOPMENT.md` 写清"何时重录基线、怎么重录、谁批准"。
  - **硬性验收标准**：
    - `go test ./internal/benchmonitor -run TestBaselineBudget -count=1` 绿。
    - 手工把某路径 p95 调高 30% → 测试失败；恢复后绿（PR 附两次输出）。
    - `grep -n "bench:monitor" docs/DEVELOPMENT.md` 命中。

- [x] [Task 0.14] cassette 尺寸与 step 分布采集
  - **执行模式**：串行
  - **前置依赖**：Task 0.11
  - **目录权限**：允许写入 `internal/benchmonitor/distribution.go`、`internal/benchmonitor/distribution_test.go`、`docs/DEVELOPMENT.md`（追加分布表）；严格只读 `internal/recorder/**`。
  - **改造要点**：
    - 统计 cassette 字节 p50/p95/max、每会话 step 数 p50/p99；来源支持种子库与真实 `output_dir`（只读 stat，不解析内容）。
    - 结果写 `internal/benchmonitor/distribution.json`；`docs/DEVELOPMENT.md` 记录采集日期与命令。
    - 该分布是 `Task 1.18` 分页与 `Task 0.15` 阈值的输入，缺它不许拍脑袋定阈值。
  - **硬性验收标准**：
    - `go test ./internal/benchmonitor -run TestDistribution -count=1` 绿。
    - `jq -e '.cassette.p50 > 0 and .stepsPerSession.p99 > 0' internal/benchmonitor/distribution.json`。
    - `grep -n "distribution.json" docs/DEVELOPMENT.md` 命中。

- [x] [Task 0.15] UI 度量与首屏性能脚本（07 §5.6 可复现性前提）
  - **执行模式**：串行
  - **前置依赖**：Task 0.9
  - **目录权限**：允许写入 `web/monitor-ui/tools/ui_measure/measure.capture.js`、`web/monitor-ui/tools/ui_measure/perf.capture.js`、`web/monitor-ui/playwright.ui-measure.config.js`、`Taskfile.yml`、`docs/DEVELOPMENT.md`；严格只读 `web/monitor-ui/src/**`、`tests/**`。
  - **改造要点**：
    - 复用 `playwright.screenshots.config.js` 的 fixture server 与视口（1440×900 / 390×844），**不新建第二套 fixture**。
    - 采集：整页高度、tab 数、列表行高、触控目标 <44px 数量、`scrollWidth`、首屏 JS gzip 字节、LCP；输出 `web/monitor-ui/tools/ui_measure/out/latest.json`。
    - 07 §5.6 的页面高度表只有在**脚本 + 固定 seed + 视口参数**三者入库后才允许进 DoD；本任务就是那个前提。
  - **硬性验收标准**：
    - `task ui:measure` 退出码 0；`jq -e '.viewports.desktop.pageHeight > 0 and .viewports.mobile.pageHeight > 0' out/latest.json`。
    - `jq -e '.bundle.firstLoadJsGzipBytes > 0 and .perf.lcpMs > 0' out/latest.json`。
    - 同机连续跑两次，页面高度差 ≤2%（记录在 PR 里）。

### 3.3 删冗余：死代码、死配置、死入口（`0.16`~`0.27`）

- [x] [Task 0.16] 删除 5 个死前端组件
  - **执行模式**：串行
  - **前置依赖**：Task 0.9（smoke 已覆盖，删完可验证无回归）
  - **目录权限**：允许删除 `web/monitor-ui/src/components/ui/avatar.tsx`、`ui/form.tsx`、`ui/scroll-area.tsx`、`patterns/copy-button.tsx`、`hooks/useDebouncedValue.ts`；严格只读其余 `src/**`、`package.json`、`bun.lock`。
  - **改造要点**：
    - 删除前逐个 `grep` 证明引用为 0（`copy-button` 的 `token-copy-button` 是 CSS 类名，不是组件）。
    - **不要删** `patterns/markdown-block.tsx`（`patterns/display.tsx:385` 仍 lazy import）与 `common/ChartsImpl.tsx`（`patterns/charts.tsx:24-26` 靠它保 chunk 名）。
    - 本任务只删文件，不改依赖声明（依赖卸载在 `0.17`，保证回滚粒度）。
  - **硬性验收标准**：
    - `grep -rn "ui/avatar\|ui/form\|ui/scroll-area\|patterns/copy-button\|useDebouncedValue" web/monitor-ui/src | wc -l` = 0。
    - `cd web/monitor-ui && bun run typecheck && bun run lint && bun run build` 绿。
    - `bunx playwright test tests/route-smoke.spec.js` 绿。

- [x] [Task 0.17] 卸载死依赖（`react-hook-form` 与两个 Radix 包）
  - **执行模式**：串行
  - **前置依赖**：Task 0.16
  - **目录权限**：允许写入 `web/monitor-ui/package.json`、`web/monitor-ui/bun.lock`；严格只读 `web/monitor-ui/src/**`。
  - **改造要点**：
    - 移除 `react-hook-form`、`@radix-ui/react-avatar`、`@radix-ui/react-scroll-area`；**保留** `@tanstack/react-virtual`（Phase 3 列表虚拟化要用，当前 0 引用是预期）。
    - 重新生成 lockfile；不得顺手升级其他依赖。bun 会对同 semver 范围的传递依赖重新去重（可能出现 `@radix-ui/*` 的补丁版本变化），PR 里逐条说明新增/删除项，不允许出现无关的**版本范围**变更。
  - **硬性验收标准**：
    - `grep -c "react-hook-form\|react-avatar\|react-scroll-area" web/monitor-ui/package.json` = 0。
    - `cd web/monitor-ui && bun install --frozen-lockfile && bun run typecheck && bun run build` 绿。
    - `git diff web/monitor-ui/bun.lock | grep -c '^[+-]\s*"'` 与实际移除项数量一致（在 PR 里说明）。

- [x] [Task 0.18] 删除 telemetry 配置与后端回显
  - **执行模式**：串行
  - **前置依赖**：Task 0.10
  - **目录权限**：允许写入 `internal/config/config.go`、`internal/monitor/server_about.go`、`internal/monitor/server.go`；严格只读 `web/monitor-ui/**`、`config/config.yaml`（前端与示例配置在 `0.19`）。
  - **改造要点**：
    - 删除 `Telemetry` 配置结构、`validateTelemetry`、`TRAJECTA_TELEMETRY_ENABLED` 绑定；删除 `TelemetryOptions` 与 `/api/about` 中的 `telemetry` 字段。
    - 不保留"兼容空字段"：`06 §2.11` 判定为 ✂️（无发送端），保留回显只会误导运维。
    - 检查 `config.Load` 对未知键的处理，确认旧 YAML 里残留 `telemetry:` 不会让进程启动失败（未知键应被忽略或给出明确弃用提示）。
  - **硬性验收标准**：
    - `grep -rn "Telemetry" internal --include=*.go | grep -v _test | wc -l` = 0。
    - `go build ./... && go test ./internal/config ./internal/monitor -count=1` 绿。
    - 用含 `telemetry:` 的旧配置启动一次 `go run ./cmd/server --config <tmp>`，进程正常起且日志有弃用提示（PR 附日志片段）。

- [x] [Task 0.19] 删除 telemetry 的前端 schema、示例配置与文档
  - **执行模式**：串行
  - **前置依赖**：Task 0.18
  - **目录权限**：允许写入 `web/monitor-ui/src/lib/api/schemas.ts`、`docs/MONITOR_GUIDE.md`；严格只读其余 `docs/**`（`config/config.yaml` 的 telemetry 段已在 `0.18` 移除，否则 shipped-config 测试会红）。
  - **改造要点**：
    - 删除 `telemetrySchema`/`Telemetry` 类型及 `aboutSchema` 中的字段；`MONITOR_GUIDE` 删除相关段落。
    - 同步 `docs/` 里其他提及（`grep -rn "telemetry" docs`），但只改事实文档，不改 `docs/audit/**`。
  - **硬性验收标准**：
    - `grep -rn "telemetry" web/monitor-ui/src config/config.yaml docs/MONITOR_GUIDE.md | wc -l` = 0。
    - `cd web/monitor-ui && bun run typecheck && bun run lint` 绿。
    - `go test ./internal/config -count=1` 绿（示例配置仍可解析）。

- [x] [Task 0.20] 清理 `upstream_targets` / `upstream_models` 的兼容引用
  - **执行模式**：串行
  - **前置依赖**：Task 0.10
  - **目录权限**：允许写入 `internal/store/schema_bootstrap.go`、`internal/legacymigrate/*.go`、`internal/cli/schema.go`、`internal/transfer/manifest.go`；严格只读 `ent/postgres-migrations/**`、`ent/**`（**不 rename、不 drop**，那是 `Task 3.52` 且要窗口）。
  - **改造要点**：
    - 移除这两张死表的建表/读取/兼容分支与 CLI 校验；它们今天没有任何生产读写（`02 §12`、`03 §8-2`）。
    - 表与迁移历史保留；`legacymigrate` 的 drift 容忍清单保留"表存在也不读"的注释，避免旧库迁移报错。
    - transfer 白名单里若仍列出这两张表，同步移除（导入老 bundle 时按"容错跳过"处理）。
  - **硬性验收标准**：
    - `grep -rn "upstream_targets\|upstream_models" internal cmd --include=*.go | grep -v _test | grep -v legacymigrate | wc -l` = 0（`legacymigrate` 的漂移容忍清单按本任务要点保留）。
    - `go test ./internal/store ./internal/legacymigrate ./internal/transfer ./internal/cli -count=1` 绿（parity 测试把两张表登记为 Postgres-only 历史表）。
    - `task migrate:db:up` 在一个空 Postgres 测试库上成功，且 `\dt` 里两张表仍存在（PR 附输出）。

- [x] [Task 0.21] XIR 结构文档化（页面内容落到 `docs/`）
  - **执行模式**：串行
  - **前置依赖**：无
  - **目录权限**：允许写入 `docs/XIR_STRUCTURE.md`（新增）、`pkg/xir/schema/doc_test.go`（新增）；严格只读 `pkg/xir/schema/*.go` 生产文件、`docs/README.md`（`0.23` 再挂链接）。
  - **改造要点**：
    - 把 `pkg/xir/schema` 的逻辑结构文档（节点/字段/检测点）导出为中文 Markdown 表；**用测试保证文档与代码一致**（从 `schema` 结构生成表，再比对文件）。
    - 文档包含：四协议 codec 的节点映射、`pkg/xir/hook.Point` 词表、检测插件声明点；不写实现细节（那些属于 `docs/PROTOCOLS_AND_PROVIDERS.md`）。
  - **硬性验收标准**：
    - `go test ./pkg/xir/schema -run TestStructureDoc -count=1` 绿（文档与代码不一致时失败）。
    - `docs/XIR_STRUCTURE.md` 为中文且含至少 3 个表格；`grep -c "hook.Point" docs/XIR_STRUCTURE.md` ≥ 1。

- [x] [Task 0.22] 下线 XIR 结构页（前端）
  - **执行模式**：串行
  - **前置依赖**：Task 0.21
  - **目录权限**：允许写入/删除 `web/monitor-ui/src/routes/quality/XirStructurePanel.tsx`、`web/monitor-ui/src/components/monitor/XirStructureMap.tsx`、`web/monitor-ui/src/routes/QualityPage.tsx`；严格只读其余 `src/**`。
  - **改造要点**：
    - 删除页面与 849 行结构图组件；质量页 tab 从 7 个减到 6 个（`Task 3.32` 再合并到 3 个）。
    - 删除 `XirStructurePanel` 里对 `DetectorPluginSwitch`/`DetectorPluginConflictDialog` 的引用（这两个组件仍被插件页使用，不删组件本身）。
  - **硬性验收标准**：
    - `grep -rn "XirStructure" web/monitor-ui/src | wc -l` = 0。
    - `cd web/monitor-ui && bun run typecheck && bun run lint && bun run build` 绿。
    - `bunx playwright test tests/route-smoke.spec.js` 绿，且快照里 `/audit` 的 tab 数从 7 变 6。

- [x] [Task 0.23] `/api/xir/structure` 标记 deprecated（计数在 `0.26` 接入）
  - **执行模式**：串行
  - **前置依赖**：Task 0.22
  - **目录权限**：允许写入 `internal/monitor/server_xir_structure.go`、`internal/monitor/server.go`、`docs/README.md`（挂 `XIR_STRUCTURE.md` 链接）；严格只读其余 `internal/monitor/**`。
  - **改造要点**：
    - 响应加 `Deprecation: true` 与 `Sunset: <date>` 头（窗口按 07 §4 的"对外契约"：两个 release 且 ≥30 天），保留原 JSON 不变。
    - 使用计数在 `Task 0.26` 与其余弃用端点一起接入，本任务只加头与文档（文档写清"XIR 结构已迁至 `docs/XIR_STRUCTURE.md`"）。
    - 不返回 404（外部可能仍有脚本）；删除留给 `Task 3.48` 的窗口到期判断。
  - **硬性验收标准**：
    - `go test ./internal/monitor -run TestXIRStructureDeprecated -count=1` 绿。
    - `curl -si localhost:<port>/api/xir/structure -H "Authorization: ..." | grep -i "deprecation: true"` 命中（PR 附输出）。
    - `grep -n "XIR_STRUCTURE" docs/README.md` 命中。

- [x] [Task 0.24] `internal/monitor/ui/dist` 移出版本库
  - **执行模式**：串行
  - **前置依赖**：Task 0.10
  - **目录权限**：允许写入 `.gitignore`、`.github/workflows/ci.yml`、`internal/monitor/server.go`（`go:embed` 指令）、`internal/monitor/ui/dist/index.html`（改为占位）、`Taskfile.yml`；严格只读 `web/monitor-ui/src/**`。
  - **改造要点**：
    - `git rm -r --cached internal/monitor/ui/dist` 并删除产物；`.gitignore` 加 `internal/monitor/ui/dist/` 并用 `!internal/monitor/ui/dist/index.html` 例外，**保留**一个受版本控制的占位 `index.html`（内容是"run `task ui:build`"），否则 `//go:embed ui/dist/*` 在干净 clone 上无法编译。
    - 删除 CI 里"Verify generated Monitor bundle is current"步骤（产物不再入库），改为构建前置；`build`/`build:go` 依赖 `ui:build` 的说明写进 `Taskfile.yml` 注释。
    - 生产镜像本来就在构建阶段跑 `ui:build`，不需要改 Dockerfile。
  - **硬性验收标准**：
    - `git ls-files internal/monitor/ui | wc -l` = 1（仅占位 `index.html`）。
    - 干净 clone 语义：`git stash -u && rm -rf internal/monitor/ui/dist && git checkout internal/monitor/ui/dist/index.html && go build ./...` 绿（本地模拟）。
    - `task ui:build && go build ./...` 绿；`go test ./internal/monitor -run TestEmbeddedUI -count=1` 绿（嵌入后能返回真实 SPA）。

- [x] [Task 0.25] 弃用端点使用计数中间件
  - **执行模式**：串行
  - **前置依赖**：Task 0.5（golden 保护 `/api/*` 契约）
  - **目录权限**：允许写入 `internal/usagecounter/counter.go`、`internal/usagecounter/counter_test.go`（新增共享包，供 monitor/proxy/cli 共同使用，避免 proxy→monitor 反向依赖）；严格只读 `internal/monitor/server.go`（接线在 `0.26`）。
  - **改造要点**：
    - 按 `(method, route_pattern, day)` 聚合到内存 ring + 每日落 `system_events`（`category=usage`），供"30 天零调用"判定；**不新增表**，避免又一张派生表要登记。
    - 中间件必须无阻塞、失败不影响请求（计数失败只记日志）；路由模式用注册时的 pattern，不用原始 path（防止 id 爆炸）。
    - 提供查询函数 `UsageCountSince(pattern string, since time.Time) (int, error)` 给 `Batch K` 的门禁使用。
  - **硬性验收标准**：
    - `go test ./internal/usagecounter -count=1` 绿（含并发写、幂等 flush、按 pattern 计数）。
    - `go test -race ./internal/usagecounter -count=1` 绿。
    - 手工打 10 次同一弃用端点后，`system_events` 出现 1 条聚合行且 count=10（PR 附 SQL 输出）。

- [x] [Task 0.26] 弃用端点计数接入（6 处）
  - **执行模式**：串行
  - **前置依赖**：Task 0.25
  - **目录权限**：允许写入 `internal/proxy/entrypoints.go`（Ollama `show`、tokenize 路由）、`internal/monitor/server_resources.go`、`internal/monitor/trajectory.go`、`internal/cli/export.go`、`internal/cli/import.go`；严格只读其余文件。
  - **改造要点**：
    - 6 处：Ollama `show`、`tokenize/detokenize`、`/api/resources`（含 backfill）、单 trace trajectory、`export`/`import`（CLI 计数写 `system_events`）、`/api/xir/structure`（`0.23` 只加头，这里补计数）。
    - 只在路由注册处包一层计数，不改业务逻辑；响应不加 deprecation 头（数据面 `/v1/*` 的兼容性优先，仅在文档标记）。
  - **硬性验收标准**：
    - `go test ./internal/proxy ./internal/monitor -run TestDeprecatedUsage -count=1` 绿（CLI 计数在 export/import 打开 store 后写入，暂无独立单测，记录在案）。
    - 手工调用 6 个入口各 1 次后，`task test:contract` 仍绿（计数不改响应体）。
    - `grep -rn "usagecounter.Wrap\|usagecounter.Observe" internal cmd --include=*.go | grep -v _test | wc -l` = 8（resources、backfill、xir、trace trajectory、proxy tokenize、ollama show、cli export、cli import）。

- [x] [Task 0.27] EventsPage 硬编码中文补 i18n（6 条）
  - **执行模式**：串行
  - **前置依赖**：无
  - **目录权限**：允许写入 `web/monitor-ui/src/routes/EventsPage.tsx`、`web/monitor-ui/src/locales/zh-CN/events.ts`、`web/monitor-ui/src/locales/en/events.ts`；严格只读 `src/lib/i18n.tsx`、其余 locales。
  - **改造要点**：
    - 6 条中文改为 `t("events.*")`；中英资源同时补齐，键名沿用现有 `events.*` 命名空间。
    - 不改布局、不改交互；这条任务只为 `Task 3.63` 的全量 i18n 清掉一个已知债。
  - **硬性验收标准**：
    - `grep -nP "[\x{4e00}-\x{9fa5}]" web/monitor-ui/src/routes/EventsPage.tsx | grep -v "//" | wc -l` = 0。
    - `cd web/monitor-ui && bun run typecheck && bun run lint && bun run test:unit` 绿。
    - 中英切换各截一张图（PR 附件）。

### 3.4 修致命设计错误：X-01 ~ X-06（`0.28`~`0.45`）

> 顺序原则：**先收输入口（X-02）→ 再修事务（X-01）→ 再修语义（X-03/X-05）→ 再修资源上限（X-04/X-06）**。反过来做会出现"事务已改、输入仍可打爆内存"的半成品。

- [x] [Task 0.28] `platform/httpx.DecodeJSON`（含 `MaxBytesReader`）
  - **执行模式**：串行
  - **前置依赖**：Task 0.10
  - **目录权限**：允许写入 `internal/platform/httpx/decode.go`、`decode_test.go`、`limits.go`；严格只读 `internal/monitor/**`、`internal/proxy/**`。
  - **改造要点**：
    - `DecodeJSON(w, r, dst, limit int64) error`：包 `http.MaxBytesReader` + `json.Decoder` + 可选 `DisallowUnknownFields`；超限返回 413 语义错误（`MaxBytesError`）。
    - 默认上限 1 MiB，探测/配置类 8 MiB；上限值集中在 `limits.go`，禁止调用点各写字面量。
    - 这是 X-02 的唯一入口；`Task 1.6` 的 HTTP client 后续进同一个包，包名不变。
  - **硬性验收标准**：
    - `go test ./internal/platform/httpx -count=1` 绿（含超限 413、空 body、尾随字节、未知字段）。
    - `go test -race ./internal/platform/httpx -count=1` 绿。
    - 100 MB body 用例 RSS 增量 <50 MB（`runtime.ReadMemStats` 断言，允许 2× 浮动）。

- [x] [Task 0.29] 解码点迁移 A（monitor 6 个写端点）
  - **执行模式**：串行
  - **前置依赖**：Task 0.28
  - **目录权限**：允许写入 `internal/monitor/server_model_detect.go`、`server_configuration.go`、`server_channels.go`、`server_routing.go`、`server_projects.go`、`server_plugins.go`；严格只读 `internal/monitor/server.go` 与其他 handler、`internal/store/**`。
  - **改造要点**：
    - 全部替换为 `httpx.DecodeJSON`；删除各自的 `json.NewDecoder(r.Body)` 与手工 `io.ReadAll`。
    - 错误映射：超限 → 413 + 现有错误信封；语法错误 → 400；不改字段名/响应体（golden 守护）。
    - 只做输入收敛，不改业务校验顺序（避免行为漂移）。
  - **硬性验收标准**：
    - `grep -c "json.NewDecoder" internal/monitor/{server_model_detect,server_configuration,server_channels,server_routing,server_projects,server_plugins}.go` 全为 0。
    - `go test ./internal/monitor -count=1` 绿；`go test ./internal/monitor -run TestAPIGolden -count=1` 绿。
    - 手工 POST 100 MB body 到 `/api/provider-model-detect` 返回 413（PR 附 curl 输出）。

- [x] [Task 0.30] 解码点迁移 B（monitor 6 个管理端点）
  - **执行模式**：串行
  - **前置依赖**：Task 0.29
  - **目录权限**：允许写入 `internal/monitor/server_detector_plugins.go`、`server_detector_stats.go`、`server_responses.go`、`server_analysis.go`、`server_analysis_queue.go`、`server_model_probe.go`；严格只读其余 `internal/monitor/**`。
  - **改造要点**：同 `0.29`；探测类端点上限用 8 MiB，其余 1 MiB。
  - **硬性验收标准**：
    - 上述 6 个文件的 `json.NewDecoder` 计数为 0。
    - `go test ./internal/monitor -count=1` 绿。
    - 对 `/api/analysis-queue`、`/api/detector-plugins/{id}`、`/api/provider-model-probe` 的超限 POST 均返回 413（PR 附 curl）。

- [x] [Task 0.31] 解码点迁移 C（monitor 剩余 6 个）
  - **执行模式**：串行
  - **前置依赖**：Task 0.30
  - **目录权限**：允许写入 `internal/monitor/secret_suppression_api.go`、`tls_api.go`、`server_auth.go`、`rates_alerts.go`、`server_network_proxy.go`、`server_resources.go`；严格只读其余 `internal/monitor/**`。
  - **改造要点**：同 `0.29`；`server_resources.go` 只有 POST backfill 需要 decode，GET 路径不要顺手改。
  - **硬性验收标准**：
    - `grep -rn "json.NewDecoder" internal/monitor --include=*.go | grep -v _test | wc -l` = 0。
    - `go test ./internal/monitor -count=1` 绿；`task test:contract` 绿。
    - `go vet ./internal/monitor` 无输出。

- [x] [Task 0.32] 解码点迁移 D（非 monitor 的 HTTP 入口）
  - **执行模式**：串行
  - **前置依赖**：Task 0.31
  - **目录权限**：允许写入 `internal/responses/httpapi/handler.go`、`internal/mcpserver/handler.go`（HTTP/JSON-RPC 入口）、`internal/transfer/cli.go`（CLI 入口）；严格只读 `pkg/secretmask/opaque.go`、`internal/projectid/projectid.go`、`internal/resources/arguments.go`、`internal/responses/tools/websearch/provider.go`。
  - **改造要点**：
    - 迁移真正的 HTTP 请求体解码点；`pkg/secretmask/opaque.go`（已受限 body 的内部扫描）、`internal/projectid`（已解析结构上的提示提取）、`internal/resources/arguments.go`（工具参数）、`websearch/provider.go`（上游响应）属于**内部解码**，不迁移，但必须加注释说明"输入已由上游限长"。
    - MCP 的 JSON-RPC 请求在传输层统一限长（`/mcp` 入口），不在每个 tool handler 重复。
  - **硬性验收标准**：
    - `grep -rn "json.NewDecoder" internal cmd pkg --include=*.go | grep -v _test | wc -l` = 9，其中 7 处带 `httpx-allowlist` 注释（testgolden 1、projectid 1、resources 1、websearch 1、secretmask 1、responses/httpapi 2），另 2 处是 `internal/platform/httpx/decode.go` 自身的实现；脚本按「注释或实现文件」放行。
    - `go test ./internal/responses/... ./internal/mcpserver ./internal/transfer -count=1` 绿。
    - `/mcp` 收到 100 MB body 返回 413（PR 附 curl）。

- [x] [Task 0.33] CI grep 防回潮
  - **执行模式**：串行
  - **前置依赖**：Task 0.32
  - **目录权限**：允许写入 `scripts/check-no-raw-json-decoder.sh`（新增）、`Taskfile.yml`、`.github/workflows/ci.yml`；严格只读 `internal/**`。
  - **改造要点**：
    - 扫描 `internal/ cmd/ pkg/` 下非测试文件的 `json.NewDecoder`，白名单固定为 4 个内部解码点（带行注释理由）；命中白名单外即非零退出。
    - 同时扫描缺失 `http.MaxBytesReader` 的 `io.ReadAll(r.Body)`。
    - 接入 `task lint` 之后、`task check:quick` 之中，保证本地与 CI 同一条门禁。
  - **硬性验收标准**：
    - `task lint:decoders` 绿；手工加一行 `json.NewDecoder(r.Body)` → 非零退出；撤销后绿。
    - `task check:quick` 绿。
    - `grep -n "lint:decoders" .github/workflows/ci.yml` 命中。

- [x] [Task 0.34] X-01 第一段：store 事务方法（observation + 派生索引）
  - **执行模式**：串行
  - **前置依赖**：Task 0.20、Task 0.5
  - **目录权限**：允许写入 `internal/store/observation_store.go`、`internal/store/derived_refresh.go`、`internal/store/observation_tx.go`（新增）、`observation_tx_test.go`（新增）；严格只读 `internal/store/store.go` 的其他聚合。
  - **改造要点**：
    - 新增 `SaveObservationAndDerived(ctx, obs, resources, project) error`：一个 `sql.Tx` 内写完 observation + `trace_resources`/`resources` + `trace_projects`；任一步失败整体回滚。
    - 保留旧 `SaveObservation`（reanalysis 仍在用），标注 `Deprecated: use SaveObservationAndDerived when derived indexes must be atomic`。
    - 不把 findings 放进本事务（`0.36` 处理）；不把 timeline 放进本事务，除非 `Task 0.50` 已建表（建表后由 `0.51` 接入）。
  - **硬性验收标准**：
    - `go test ./internal/store -run TestSaveObservationAndDerived -count=1` 绿（含派生写失败 → observation 不落库）。
    - `TRAJECTA_TEST_POSTGRES_DSN=... go test ./internal/store -run TestSaveObservationAndDerived -count=1` 绿。
    - `go test ./internal/store -count=1` 绿。

- [x] [Task 0.35] X-01 第二段：worker 改为两段式调用
  - **执行模式**：串行
  - **前置依赖**：Task 0.34
  - **目录权限**：允许写入 `internal/observeworker/worker.go`、`internal/observeworker/derivations.go`；严格只读 `internal/store/**`、`internal/observeworker/reparse*.go`。
  - **改造要点**：
    - `processJob` 改为：`SaveObservationAndDerived`（第一段，失败即 requeue）→ `scanFindings`（第二段，失败不 requeue，见 `0.36`）→ `MarkParseJobDone`。
    - 删除 worker 里独立的 `PersistTraceDerivations` 调用（逻辑进第一段事务；reanalysis 路径仍可调用，保持独立）。
    - 保持 job 计数语义：第一段失败计一次 attempt，第二段失败不计 attempt。
  - **硬性验收标准**：
    - `go test ./internal/observeworker -count=1` 绿。
    - `go test ./internal/observeworker -run TestProcessJobAtomic -count=1` 绿（派生写失败时 observation 不落库、job 被 requeue）。
    - `go test -race ./internal/observeworker -count=1` 绿。

- [x] [Task 0.36] X-01/R-02 第二段：findings 失败可见（事件 + degraded）
  - **执行模式**：串行
  - **前置依赖**：Task 0.35
  - **目录权限**：允许写入 `internal/observeworker/worker.go`、`internal/store/job_store.go`、`internal/observeworker/findings_visibility_test.go`（新增）；严格只读 `logs` 表结构（**不新增列**）。
  - **改造要点**：
    - `scanFindings` 失败：写 `system_events`（`category=analysis`、`severity=warning`、`source=parse_worker`），并把 `parse_jobs.status` 置为新值 `degraded`（**不加 `logs` 列**：57 列冻结）。
    - `degraded` 可被重分析修复：`reanalysis` 成功后 job 回 `done`；提供 `SELECT count(*) FROM parse_jobs WHERE status='degraded'` 给 Monitor 显示。
    - 状态常量集中在 `job_store`，禁止再出现内联字符串。
  - **硬性验收标准**：
    - `go test ./internal/observeworker -run TestFindingsFailureIsVisible -count=1` 绿（注入 detector error → `system_events` 有行、job=degraded、observation 仍在）。
    - `go test ./internal/store ./internal/reanalysis -count=1` 绿。
    - `grep -rn "ParseJobStatusDegraded" internal --include=*.go | wc -l` ≥ 2 且生产文件无裸 `"degraded"`。

- [x] [Task 0.37] X-01：running job 租约心跳
  - **执行模式**：串行
  - **前置依赖**：Task 0.36
  - **目录权限**：允许写入 `internal/store/job_store.go`、`internal/observeworker/worker.go`、`internal/store/job_lease_test.go`（新增）；严格只读 `internal/store/parse_jobs_test.go`。
  - **改造要点**：
    - 新增 `HeartbeatParseJob(jobID, attempt)`；worker 在长解析期间每 60s 心跳，`staleJobAfter=5min` 保持，但"心跳周期 < 事务预算 < staleJobAfter"成为不变量测试。
    - 回收只回收"心跳超过 `staleJobAfter`"的行，避免第二个 worker 重复解析仍在跑的 job。
    - 心跳失败不 panic：记日志继续；job 可能被回收，最终由 upsert 幂等兜底。
  - **硬性验收标准**：
    - `go test ./internal/store -run TestJobLease -count=1` 绿（心跳后不被回收；停心跳 5min 后被回收）。
    - `go test ./internal/observeworker -run TestHeartbeatDuringParse -count=1` 绿。
    - `go test -race ./internal/observeworker ./internal/store -count=1` 绿。

- [x] [Task 0.38] fresh / backfill 双 goroutine（03 §6.1 执行层修正）
  - **执行模式**：串行
  - **前置依赖**：Task 0.37
  - **目录权限**：允许写入 `internal/observeworker/worker.go`、`internal/observeworker/worker_lanes.go`（新增）、`internal/observeworker/lane_test.go`（新增）；严格只读 `internal/store/analysis_queue.go`。
  - **改造要点**：
    - 现在 `Run` 在同一个 goroutine 里先 `runLane(fresh)` 再 `runLane(backfill)`（`worker.go:154-176`），一个大的 backfill 批次会把新 trace 推后数十秒；拆成两个独立 goroutine，各自 ticker，fresh 永不被 backfill 阻塞。
    - `planBackfill`/`reclaimStale` 留在主 goroutine；lane 用 `sync.WaitGroup` 管理退出，`ctx.Done()` 时都退出。
    - 不做动态扩容——两条 lane 固定，限速仍由 `analysis.queue` 设置控制。
  - **硬性验收标准**：
    - `go test ./internal/observeworker -run TestFreshLaneNotBlockedByBackfill -count=1` 绿（构造大 backfill，fresh trace 在 1s 内被解析）。
    - `go test -race ./internal/observeworker -count=1` 绿。
    - `go test ./internal/observeworker -run TestLanesShutdown -count=1` 绿（ctx 取消后无 goroutine 泄漏）。

- [x] [Task 0.39] X-05 模型别名语义定案：只支持一跳并拒绝链
  - **执行模式**：串行
  - **前置依赖**：Task 0.10
  - **目录权限**：允许写入 `internal/store/store.go`（`ValidateModelAlias`/`ensureNoDirectAliasCycle`）、`internal/monitor/server_configuration.go`（错误文案与请求校验）、`internal/router/router.go`（运行期 guard）、对应 `_test.go`；严格只读 `pkg/xir/**`、`internal/channel/service.go`。
  - **改造要点**：
    - 定案：**只支持一跳**（A→B），任何 `A→B→C` 的链在写入时拒绝，错误码/文案明确"别名目标本身不能是别名"；不再声称"防环"。
    - 运行期（`router.go:617/647`）遇到指向仍是别名的目标时，记录 `system_events` 并回退为"未命中别名"（不静默解析第二跳）。
    - 迁移兼容：已有链数据不删除，但读取时只解析一跳并在 Monitor 标"遗留链，需要人工修复"。
  - **硬性验收标准**：
    - `go test ./internal/store -run TestModelAliasOneHop -count=1` 绿（A→B→C 被拒；A→B 允许）。
    - `go test ./internal/router -run TestAliasRuntimeGuard -count=1` 绿（链存在时只解析一跳并写事件）。
    - `go test ./internal/monitor -run TestAliasValidationMessage -count=1` 绿（文案含"不能指向另一个别名"）。

- [x] [Task 0.40] X-03 `execution_events.status` 封闭词汇（双写）
  - **执行模式**：串行
  - **前置依赖**：Task 0.34（事务改造不冲突即可）
  - **目录权限**：允许写入 `internal/responses/runtime/event_status.go`（新增常量）、`internal/responses/runtime/runtime.go`（3 个写入点）、`internal/responses/audit/query.go`（读兼容）；严格只读 `ent/schema/response.go`、`responses.status` 六态枚举。
  - **改造要点**：
    - 常量：`started` / `in_progress` / `completed` / `failed` / `skipped`；动作名只进 `event_type`/`phase`（`model_call_started` → `event_type=model_call` + `status=started`；`auto_triggered` → `event_type=auto_trigger` + `phase`）。
    - **双写一个 release**：新列/新字段没有时，旧 `status` 继续写旧值；`query.go` 读取时两者都认。DB CHECK 约束与清洗在 `Task 1.25`（Phase 1，等旧行确认可清洗后再加）。
    - 不改 `responses.status`（六态枚举是干净的，`06 §2.12 X-03` 明确）。
  - **硬性验收标准**：
    - `go test ./internal/responses/runtime -run TestExecutionEventStatusVocabulary -count=1` 绿。
    - `go test ./internal/responses/... -count=1` 绿；`go test ./internal/cli -run TestAuditCommand -count=1` 绿。
    - `grep -rn "model_call_started"\|"auto_triggered" internal --include=*.go | grep -v _test | wc -l` = 0（只允许出现在常量映射表里，且带注释）。

- [x] [Task 0.41] X-04 容量/保留三键配置
  - **执行模式**：串行
  - **前置依赖**：Task 0.10
  - **目录权限**：允许写入 `internal/config/config.go`、`config/config.yaml`、`config/examples/*.yaml`、`docs/ARCHITECTURE.md`（录制格式一节补键说明）；严格只读 `internal/recorder/**`（写前检查在 `0.42`）。
  - **改造要点**：
    - 新增 `trace.retention_days`（0=永不删）、`trace.response_body_limit_bytes`（0=不限）、`trace.min_free_bytes`（0=不检查）；全部带默认值与校验（负数拒绝）。
    - 三个键写进 `Load` 的校验与文档；环境变量统一 `TRAJECTA_TRACE_*` 前缀，禁止散落 `os.Getenv`。
    - 默认值必须保持现行为：`retention_days=0`、`response_body_limit_bytes=0`、`min_free_bytes=0`，升级不改变录制行为。
  - **硬性验收标准**：
    - `go test ./internal/config -run TestTraceRetentionDefaults -count=1` 绿（缺省 = 现行为）。
    - `go test ./internal/config -count=1` 绿。
    - `grep -n "retention_days" config/config.yaml docs/ARCHITECTURE.md` 均命中。

- [x] [Task 0.42] X-04 写前检查与显式告警（不截断）
  - **执行模式**：串行
  - **前置依赖**：Task 0.41
  - **目录权限**：允许写入 `internal/recorder/recorder.go`、`internal/recorder/finalize_queue.go`、`internal/recorder/guard.go`（新增）、`internal/recorder/guard_test.go`（新增）；严格只读 `pkg/recordfile/**`。
  - **改造要点**：
    - 写入前检查 `min_free_bytes`：不足 → **停止录制并写 `system_events`（severity=error）+ 日志**，绝不截断尾部（`AGENTS.md` 证据不变量）。
    - `response_body_limit_bytes > 0` 时，超限响应**拒绝录制**并写事件说明"被容量策略拒绝"，而不是写入半截文件；默认 0 时行为不变。
    - `retention_days` 只做配置解析与"将到期"指标，实际删除在 `Task 3.61`（避免 Phase 0 引入破坏性清理）。
  - **硬性验收标准**：
    - `go test ./internal/recorder -run TestGuardStopsInsteadOfTruncating -count=1` 绿（磁盘不足/超限时文件不生成、事件有行）。
    - `go test ./internal/recorder -count=1` 绿；`go test ./internal/recorder -run TestCassetteBytesGolden -count=1` 绿。
    - `grep -n "retention_days" internal/recorder/guard.go` 命中（只做指标，不删除）。

- [x] [Task 0.43] X-06 `internal/infra/cassette` Reader 雏形
  - **执行模式**：串行
  - **前置依赖**：Task 0.10
  - **目录权限**：允许写入 `internal/infra/cassette/reader.go`、`internal/infra/cassette/limits.go`、`internal/infra/cassette/reader_test.go`；严格只读 `pkg/recordfile/**`、`internal/monitor/**`（接入在 `0.44`）。
  - **改造要点**：
    - `ReadMeta(path)`、`ReadBounded(path, maxBytes)`（超限返回 `ErrTooLarge` + 已读字节数）、`Stream(path)`（`io.ReadCloser`，给 raw 下载）。
    - 默认上限 16 MiB，可按调用点覆盖；**不做缓存**（缓存在 `Task 1.11`/`1.12`，先证明上限与流式可用）。
    - 只读已存在文件；路径必须 `filepath.Clean` 且拒绝逃逸 `output_dir`（防止 `..` 穿越）。
  - **硬性验收标准**：
    - `go test ./internal/infra/cassette -count=1` 绿（超限、流式读、路径逃逸、空文件）。
    - `go test -race ./internal/infra/cassette -count=1` 绿。
    - `grep -rn "os.ReadFile" internal/infra/cassette | wc -l` = 0（内部也只允许 `os.Open` + `io.LimitReader`）。

- [x] [Task 0.44] X-06 五个读点接入 Reader
  - **执行模式**：串行
  - **前置依赖**：Task 0.43
  - **目录权限**：允许写入 `internal/monitor/server.go`（2298/2408 两处）、`internal/monitor/trajectory.go`（169）、`internal/audit/inspect.go`（69）、`internal/sessionsteps/extract.go`（76）；严格只读 `internal/infra/cassette/**`。
  - **改造要点**：
    - 全部改为 `cassette.ReadBounded`；`/raw` 与 `/download` 改 `cassette.Stream`（不把整份文件读进内存）。
    - 超限时返回**摘要 + 下载链接**（`Task 0.45` 定义响应形态），不再 `os.ReadFile` 整份。
    - 同一次 HTTP 请求内只读一次：本任务先在 handler 内去重（单请求 local var），跨端点 singleflight 在 `Task 1.12`。
  - **硬性验收标准**：
    - `grep -rn "os.ReadFile" internal/monitor/server.go internal/monitor/trajectory.go internal/audit/inspect.go internal/sessionsteps/extract.go | wc -l` = 0。
    - `go test ./internal/monitor ./internal/audit ./internal/sessionsteps ./internal/trajectory -count=1` 绿。
    - 构造 20 MiB cassette：`GET /api/traces/{id}` 返回 200 摘要而非 OOM；`GET /raw` 流式下载成功（PR 附 `curl -sI` 与内存曲线描述）。

- [x] [Task 0.45] X-06 超限响应契约（摘要 + 下载）
  - **执行模式**：串行
  - **前置依赖**：Task 0.44
  - **目录权限**：允许写入 `internal/monitor/server.go`、`internal/monitor/cassette_limits.go`（新增）、`internal/monitor/cassette_limits_test.go`（新增）；严格只读 `internal/infra/cassette/**`。
  - **改造要点**：
    - 统一响应字段：`truncated: true`、`limit_bytes`、`download_url`、`size_bytes`；详情端点不回 5xx，回"可用摘要 + 说明"。
    - 契约进 golden（`TestAPIGolden` 增加一条超限用例的独立 golden，避免污染正常样本）。
    - 前端提示文案在 `Task 3.2` 消费，本任务只保证字段存在。
  - **硬性验收标准**：
    - `go test ./internal/monitor -run TestCassetteLimitContract -count=1` 绿。
    - `go test ./internal/monitor -run TestAPIGolden -count=1` 绿。
    - `curl -s localhost:<port>/api/traces/<big-id> | jq -e '.truncated == true and .download_url != ""'` 命中（PR 附输出）。

### 3.5 统计页"数字先返回"与决策门（`0.46`~`0.49`）

- [x] [Task 0.46] `/api/sessions/{id}/steps` 拆出数字段
  - **执行模式**：串行
  - **前置依赖**：Task 0.44
  - **目录权限**：允许写入 `internal/sessionsteps/types.go`、`internal/sessionsteps/build.go`、`internal/monitor/session_steps.go`；严格只读 `internal/store/**`、前端（`0.48`）。
  - **改造要点**：
    - 响应拆两段：`numbers`（step/turn 数、时长、TTFT、token 合计、成功率——全部来自 `logs` 索引，一次 SQL）与 `content`（turn 分组、工具明细、预览——仍由解析得到）。
    - 本任务只保证 `numbers` **不触发任何 cassette 解析**：用测试证明（在 `cassette` 包注入计数器，断言 0 次读）。
    - `content` 暂时仍在同一响应里返回但标注 `content_pending`，保持 JSON 只增不减；下一任务再拆端点。
  - **硬性验收标准**：
    - `go test ./internal/monitor -run TestStepsNumbersDoNotTouchCassette -count=1` 绿。
    - `go test ./internal/sessionsteps ./internal/monitor -count=1` 绿。
    - `task bench:monitor` 中 `/steps` 数字段 p95 <300ms（PR 附 `out/latest.json` 片段）。

- [x] [Task 0.47] `/api/sessions/{id}/steps` 内容段独立端点
  - **执行模式**：串行
  - **前置依赖**：Task 0.46
  - **目录权限**：允许写入 `internal/monitor/session_steps.go`、`internal/monitor/server.go`（仅路由注册）、`internal/sessionsteps/build.go`；严格只读 `internal/infra/cassette/**`。
  - **改造要点**：
    - 新增 `GET /api/sessions/{id}/steps?section=content`（或缺省 `section=numbers`）；原 URL 默认返回 numbers，`content` 走同一 handler 的懒加载分支。
    - 内容段保留 4s/4 worker 预算与 `legacy` 标记；超时返回 `content_partial: true` 而不是 500。
    - 不删除旧字段（`content` 字段保留一个 release），前端可回退。
  - **硬性验收标准**：
    - `go test ./internal/monitor -run TestStepsSections -count=1` 绿（numbers 不解析、content 解析、section 非法 400）。
    - `task test:contract` 绿（旧字段仍在）。
    - `time curl .../steps` 与 `time curl .../steps?section=content` 的耗时差 ≥5×（PR 附输出）。

- [x] [Task 0.48] 前端两段渲染（统计 tab）
  - **执行模式**：串行
  - **前置依赖**：Task 0.47
  - **目录权限**：允许写入 `web/monitor-ui/src/routes/SessionDetailPage.tsx`、`web/monitor-ui/src/lib/sessionSteps.ts`、`web/monitor-ui/src/components/monitor/SessionStepsPanel.tsx`；严格只读 `src/lib/useJSON.ts`、`src/components/patterns/**`。
  - **改造要点**：
    - 统计 tab 先渲染 numbers（KPI/表格骨架），content 用第二个 query 异步加载；加载中显示骨架而非 `EmptyState("加载中")`。
    - content 失败显示 `ErrorState` + 重试（局部，不拖垮数字段）。
    - 不改 tab 结构（7→3 在 `Task 3.9`~`3.12`），本任务只改数据获取方式。
  - **硬性验收标准**：
    - `cd web/monitor-ui && bun run typecheck && bun run lint && bun run test:unit` 绿。
    - `bunx playwright test tests/trace-steps.spec.js` 绿。
    - 截图：数字段先出现（首帧）与 content 到达后（PR 附两张图 + `performance.now()` 差值）。

- [x] [Task 0.49] 决策门复测与结论记录
  - **执行模式**：串行
  - **前置依赖**：Task 0.46、Task 0.47
  - **目录权限**：允许写入 `internal/benchmonitor/decision_gate_test.go`（新增）、`docs/audit/07_refactoring_blueprint.md`（**唯一允许的例外**：只在 §3.1"决策门"下追加"决策结论"段落，不改其他内容）；严格只读其余 `docs/audit/**`。
  - **改造要点**：
    - 用 `Task 0.13` 的基线口径重测 `/api/sessions/{id}/steps`：数字 <300ms 且内容 <800ms → **不建表**，`session_timeline` 留作备选；内容仍 >800ms → 执行 `0.50`~`0.52`，且只建会话粒度。
    - 结论写进 07 §3.1（含日期、机器、数据量、复测命令、结论 `SKIP`/`BUILD`）；这是"先量后建"原则唯一的执行点，必须留痕。
    - 若结论为 SKIP：`0.50`~`0.52` 在清单里标 `not-applicable`（集成负责人勾选并注明），**不得**顺手建表。
  - **硬性验收标准**：
    - `go test ./internal/benchmonitor -run TestDecisionGate -count=1` 输出 `gate=SKIP|BUILD` 并以 0 退出。
    - `grep -n "决策结论" docs/audit/07_refactoring_blueprint.md` 命中，且该段落含复测命令与两个实测数字。
    - PR 附 `out/latest.json` 中 `/steps` 的两段 p95。

### 3.6 条件项：`session_timeline` 与 `trace_preview`（`0.50`~`0.52`，仅当决策门结论为 BUILD）

> **这三条任务默认不执行**。`Task 0.49` 结论为 `SKIP` 时整体跳过，`session_timeline` 仅作为 07 的备选方案保留。

- [x] [Task 0.50]（决策门 SKIP，未执行） 建表：`session_timeline` + `trace_preview` + 派生表登记
  - **执行模式**：串行（条件项）
  - **前置依赖**：Task 0.49（结论 = BUILD）
  - **目录权限**：允许写入 `ent/postgres-migrations/<new>_session_timeline.up.sql`、`..._down.sql`、`internal/store/schema_bootstrap.go`（SQLite 等价 DDL）、`internal/store/cleanup.go`（登记）、`internal/store/cleanup_test.go`；严格只读 `logs` 表结构、`ent/schema/**`（**不新增 ent 实体**）。
  - **改造要点**：
    - 表结构严格按 07 §2.4.2：`session_id TEXT PRIMARY KEY`、`builder_version`、聚合列、`steps_json JSONB`、`truncated`、`updated_at`；`trace_preview(trace_id PK, preview, built_at)`。
    - 迁移里**禁止** `CREATE INDEX CONCURRENTLY`（会失败并留 dirty）；索引在 `Task 1.21` 走 `optimize-indexes`。
    - 两张表登记进 `requestCleanupDerivedTables`（注意：该常量当前已含 8 张表，不是 07 写的 4 张——按实际代码登记），并补 `db cleanup` 后行数归零的测试。
  - **硬性验收标准**：
    - `TRAJECTA_TEST_POSTGRES_DSN=... go test ./internal/store -run TestSessionTimelineSchema -count=1` 绿。
    - `go test ./internal/store -run TestCleanupCoversDerivedTables -count=1` 绿（新增表在清单里）。
    - `task migrate:db:up` 在空库成功；`\d session_timeline` 与 `\d trace_preview` 输出符合 07 表结构（PR 附）。

- [x] [Task 0.51]（决策门 SKIP，未执行） `session_timeline` 写入：`builder_version` 护栏
  - **执行模式**：串行（条件项）
  - **前置依赖**：Task 0.50
  - **目录权限**：允许写入 `internal/store/session_timeline_store.go`（新增）、`internal/store/session_timeline_store_test.go`（新增）；严格只读 `internal/store/observation_tx.go`（并入事务在 `0.52`）。
  - **改造要点**：
    - `UpsertSessionTimeline(row)` 必须用 `ON CONFLICT (session_id) DO UPDATE ... WHERE session_timeline.builder_version <= EXCLUDED.builder_version`；旧版本不得覆盖新行（三个写者：fresh/backfill/reanalysis）。
    - 单行 128 KiB 上限：超限丢 `steps_json` 明细、保留聚合计数、`truncated=true`；该会话查询回退按需解析。
    - 列表路径禁止 `SELECT *`（JSONB >2KB 走 TOAST）；只提供 `GetSessionTimeline` 与 `ListSessionTimelineAggregates` 两个方法。
  - **硬性验收标准**：
    - `go test ./internal/store -run TestSessionTimelineVersionGuard -count=1` 绿（旧版本写不进去）。
    - `go test ./internal/store -run TestSessionTimelineTruncation -count=1` 绿（>128 KiB 时 truncated=true 且聚合列正确）。
    - `grep -rn "SELECT \* FROM session_timeline" internal | wc -l` = 0。

- [x] [Task 0.52]（决策门 SKIP，未执行） worker 双写：数字并入第一段事务 + 遮蔽预览
  - **执行模式**：串行（条件项）
  - **前置依赖**：Task 0.51、Task 0.35
  - **目录权限**：允许写入 `internal/store/observation_tx.go`、`internal/observeworker/worker.go`、`internal/observeworker/trace_preview.go`（新增）、对应 `_test.go`；严格只读 `pkg/secretmask/**`（只调用其公开 API，不改规则）。
  - **改造要点**：
    - `SaveObservationAndDerived` 在第一段事务里一并写 `session_timeline` 的**数字列**（表存在时；不存在时跳过，保持 Phase 0 前半段可独立运行）。
    - `trace_preview` 在 finalize 后写入；**落库前必须过 `pkg/secretmask`**（扫描/保形路径），或按 `trace.preview_bytes=0` 只存角色与长度——禁止把未遮蔽原文写进应用库。
    - 复用 `internal/monitor/trace_preview.go` 的解析逻辑，不复制第二份。
  - **硬性验收标准**：
    - `go test ./internal/observeworker -run TestTimelineAndPreviewWritten -count=1` 绿。
    - `go test ./internal/observeworker -run TestPreviewIsMaskedBeforePersist -count=1` 绿（种子里放一个 `sk-` 真值，断言库里是假值）。
    - `go test ./internal/store -run TestSaveObservationAndDerived -count=1` 绿（含表不存在时的兼容分支）。

### 3.7 Phase 0 退出标准

全部满足才允许进入 Phase 1：

- [ ] `X-01`~`X-06` 全部关闭：`0.28`~`0.45` 的验收命令在 CI 绿；`06 §2.12` 的 6 条独立缺陷各有测试锚点。（2026-12-14 复核：0.28–0.45 套件全绿；显式 `X-0x` 锚点只有 X-02 一处 `TestOversizedManagementBodyIsRejected`，其余 5 条靠套件覆盖而非命名锚点，待补。）
- [x] 契约测试进 CI：`task test:contract` 8 组全绿，且 `ci.yml` 有对应步骤（`0.10`）。（复核：`grep -c run-contract-tests .github/workflows/ci.yml` = 1；本地 8 套 OK。）
- [x] 解码点：`task lint:decoders` 绿；`grep -rn "json.NewDecoder" internal cmd pkg --include=*.go | grep -v _test | wc -l` = 10，全部为 `internal/platform/httpx` 自身或带 `httpx-allowlist` 的已定界输入（原写 4 是任务执行时的计数，后续新增的 6 处均已标注放行理由）。
- [ ] 统计页：数字段 p95 <300ms、内容段 p95 <800ms，或 `0.49` 结论为 BUILD 且 `0.50`~`0.52` 已落地并命中时间线。（0.49 决策门实测 1.65ms / 1.92ms 后 SKIP，未做生产规模复测；保留未勾选。）
- [ ] 若执行了条件项：`db cleanup` 后 `session_timeline` / `trace_preview` 行数归零（`0.50` 测试）。（N/A：决策门 SKIP，两张表未创建。）
- [x] 死代码/死依赖清零：`0.16`~`0.19`、`0.22` 的 grep 断言全为 0。（复核：`ui/avatar|ui/form|ui/scroll-area|patterns/copy-button|useDebouncedValue` = 0，`Telemetry`(非测试) = 0，`react-hook-form|react-avatar|react-scroll-area`(package.json) = 0，XIR 组件引用 = 0。）
- [x] 基线入库：`internal/benchmonitor/baseline.json` 与 `distribution.json` 存在，`TestBaselineBudget` 可跑。（复核：两文件在库；预算是串行门禁 `task bench:monitor:gate`，普通 `go test ./...` 只跑形状测试——见 `docs/DEVELOPMENT.md`。）
- [x] 无回归：`task check:quick`、`task ui:test`、`pkg/replay` golden、cassette 字节 golden 全绿。（复核：fmt/lint/short 等价命令全绿；UI typecheck/lint/570 单测/270 浏览器用例全绿；契约 8 套含 replay 与 cassette golden。）

---

## 4. Phase 1：Schema 改造 + 后端唯一底座 + 契约 + Design Tokens（`[串行]`）

> **目标**：让新代码只有一个底座，老代码可以不动但不再扩散（07 §3.2）。
> **顺序**：`1.1`~`1.5`（错误）→ `1.6`~`1.10`（HTTP）→ `1.11`~`1.13`（cassette）→ `1.14`~`1.19`（读模型 + 查询契约）→ `1.20`~`1.24`（索引/契约门禁）→ `1.25`~`1.31`（Schema）→ `1.32`~`1.38`（架构收敛）→ `1.39`~`1.41`（Tokens）。`1.25` 起的 Schema 组与 `1.32` 起的架构组可以交错，但都必须在 `1.14` 之后。

### 4.1 唯一错误底座：`platform/apierr`（`1.1`~`1.5`）

- [x] [Task 1.1] `platform/apierr` 错误码注册表
  - **执行模式**：串行
  - **前置依赖**：Task 0.8（错误码快照）
  - **目录权限**：允许写入 `internal/platform/apierr/code.go`、`error.go`、`apierr_test.go`；严格只读 `internal/proxy/**`（接入在 `1.3`）。
  - **改造要点**：
    - `Code` 常量 + `HTTPStatus` 映射 + `Message`；一个包内注册表，重复 code 在 `init` 时 panic（启动即失败，避免运行时才发现）。
    - 错误类型 `*apierr.Error{Code, HTTPStatus, Message, Details}`；`Details` 只放机器可读字段，不放人类文案。
    - 迁移口径：把 `internal/proxy/errors.go` 现有码逐条搬入，**旧常量保留别名**一个 release，避免 `1.3` 一次性改爆调用点。
  - **硬性验收标准**：
    - `go test ./internal/platform/apierr -count=1` 绿（含重复 code 检测）。
    - `go test ./internal/platform/apierr -run TestCodeTableComplete -count=1` 绿（proxy 现有码全覆盖）。
    - `go test ./internal/proxy -run TestErrorCodeSnapshot -count=1` 绿（未接入也不该变）。

- [x] [Task 1.2] `platform/apierr` 协议 renderer（四套信封）
  - **执行模式**：串行
  - **前置依赖**：Task 1.1
  - **目录权限**：允许写入 `internal/platform/apierr/render_openai.go`、`render_anthropic.go`、`render_gemini.go`、`render_monitor.go`、`render_test.go`；严格只读 `internal/proxy/**`。
  - **改造要点**：
    - 同一注册表，四套 renderer 只决定 JSON 外壳；`Write(w, r, err)` 按 `r` 的协议族选择 renderer。
    - Monitor 用统一 `{error:{code,message,details}}`；OpenAI 用 `{error:{message,type,code}}`；Anthropic 用 `{type:"error",error:{type,message}}`；Gemini 用 `{error:{code,message,status}}`。
    - 禁止在 renderer 里做业务判断（只做形状映射）。
  - **硬性验收标准**：
    - `go test ./internal/platform/apierr -run TestRenderers -count=1` 绿（同一错误四套外壳）。
    - golden：`internal/platform/apierr/testdata/*.json` 四份，`go test ./internal/platform/apierr -run TestRendererGolden -count=1` 绿。
    - `go vet ./internal/platform/apierr` 无输出。

- [x] [Task 1.3] Proxy 错误输出切到 `apierr`
  - **执行模式**：串行
  - **前置依赖**：Task 1.2
  - **目录权限**：允许写入 `internal/proxy/errors.go`、`internal/proxy/entrypoints.go`、`internal/proxy/handler.go`（仅错误返回处）、`internal/proxy/errors_snapshot_test.go`；严格只读 `internal/proxy/responses_server.go`、`internal/gateway/**`。
  - **改造要点**：
    - 所有 `http.Error` / 手写 JSON 错误改为 `apierr.Write`；协议族由入口路径决定（chat/responses/messages/gemini）。
    - **字节兼容**：状态码、`Content-Type`、字段名不变；`Task 0.8` 的快照必须继续绿，任何差异都视为回归。
    - 删除 `internal/proxy/errors.go` 里的重复映射表，只保留常量别名。
  - **硬性验收标准**：
    - `go test ./internal/proxy -run TestErrorCodeSnapshot -count=1` 绿。
    - `go test ./internal/proxy -count=1` 绿；`go test -race ./internal/proxy -count=1` 绿。
    - `grep -rn "http.Error(" internal/proxy --include=*.go | grep -v _test | wc -l` = 0。

- [x] [Task 1.4] Monitor 错误输出切到 `apierr`
  - **执行模式**：串行
  - **前置依赖**：Task 1.2
  - **目录权限**：允许写入 `internal/monitor/errors.go`（新增）、`internal/monitor/server.go`（错误路径）、`internal/monitor/errors_test.go`（新增）；严格只读其余 handler 的业务逻辑。
  - **改造要点**：
    - Monitor 的 400/401/403/404/409/413/500 统一走 `apierr`，外壳 `{error:{code,message,details}}`；**只增不减**：保留现有 `error` 字符串字段，新字段追加。
    - 鉴权失败 401、权限不足 403、超限 413 三类必须区分（`Task 2.x` 前端依赖它决定是否登出）。
    - 不改任何 handler 的返回体业务字段（`TestAPIGolden` 守护）。
  - **硬性验收标准**：
    - `go test ./internal/monitor -run TestErrorEnvelope -count=1` 绿。
    - `go test ./internal/monitor -run TestAPIGolden -count=1` 绿。
    - `grep -rn "http.Error(" internal/monitor --include=*.go | grep -v _test | wc -l` = 0。

- [x] [Task 1.5] 前端 `ApiError` 统一映射
  - **执行模式**：串行
  - **前置依赖**：Task 1.4
  - **目录权限**：允许写入 `web/monitor-ui/src/lib/api.ts`、`web/monitor-ui/src/lib/api/errors.ts`（新增）、对应单测；严格只读 `src/components/**`、`src/routes/**`。
  - **改造要点**：
    - `requestJSON` 解析统一信封为 `ApiError{code,status,message,details}`；`UNAUTHORIZED_SILENT_PATHS` 逻辑保留（登录/状态探测不误登出）。
    - 只有 `code===session_expired` 或 401（非静默路径）才派发 `trajecta:unauthorized`；403 不再触发登出。
    - 单测覆盖：200、400、401 静默、401 非静默、403、413、500、非 JSON 响应。
  - **硬性验收标准**：
    - `cd web/monitor-ui && bun run test:unit` 绿（新增 `api-errors.test.js`）。
    - `bun run typecheck && bun run lint` 绿。
    - `grep -rn "response.status === 401" web/monitor-ui/src | wc -l` = 1（集中在 errors.ts）。

### 4.2 唯一 HTTP client：`platform/httpx`（`1.6`~`1.10`）

- [x] [Task 1.6] `platform/httpx.Client`
  - **执行模式**：串行
  - **前置依赖**：Task 0.28（同包 decode）
  - **目录权限**：允许写入 `internal/platform/httpx/client.go`、`options.go`、`client_test.go`；严格只读 `internal/proxy/**` 的数据面 transport、`internal/netproxy/**`。
  - **改造要点**：
    - 统一：超时（默认 10s，可按调用覆盖）、代理（从 `netproxy` 编译后的 resolver 注入，**不得绕过渠道级 override**）、重试（幂等 GET 最多 2 次）、UA、`DoJSON`。
    - **明确豁免**：数据面 SSE 转发不得使用本 client（`Task 1.10` 用测试固定这一条）。
    - 不引入第三方 HTTP 库；只用 `net/http` + `x/time/rate`（若已依赖）。
  - **硬性验收标准**：
    - `go test ./internal/platform/httpx -count=1` 绿（超时、重试、代理 resolver 生效、4xx 不重试）。
    - `go test -race ./internal/platform/httpx -count=1` 绿。
    - `grep -rn "&http.Client{" internal --include=*.go | grep -v _test | wc -l` ≤ 现有数量且逐条有注释（`1.10` 清零）。

- [x] [Task 1.7] 非流式调用迁移：`modelprobe`
  - **执行模式**：串行
  - **前置依赖**：Task 1.6
  - **目录权限**：允许写入 `internal/modelprobe/*.go`（≤3 个文件）；严格只读 `internal/channel/**`、`pkg/upstream/**`。
  - **改造要点**：
    - 删除本地 `&http.Client{Timeout:...}`，改用 `httpx.Client`；超时改为调用点传入（探测默认 15s，可由配置覆盖）。
    - 保持返回结构与判据不变（`06 §2.7`：探测语义不变）；错误分类沿用现有 `status classification`。
  - **硬性验收标准**：
    - `grep -rn "http.Client{" internal/modelprobe | wc -l` = 0。
    - `go test ./internal/modelprobe -count=1` 绿。
    - `go test ./internal/channel -count=1` 绿（probe 包装层不破）。

- [x] [Task 1.8] 非流式调用迁移：`providerprobe` + `upstream/checker`
  - **执行模式**：串行
  - **前置依赖**：Task 1.7
  - **目录权限**：允许写入 `internal/providerprobe/*.go`、`internal/upstream/checker*.go`（≤4 个文件）；严格只读 `internal/upstream/resolve*.go`。
  - **改造要点**：同 `1.7`；两处超时字面量收进 `httpx` 选项；发现（checker）的并发上限与重试策略保持不变。
  - **硬性验收标准**：
    - `grep -rn "http.Client{" internal/providerprobe internal/upstream | wc -l` = 0。
    - `go test ./internal/providerprobe ./internal/upstream -count=1` 绿。
    - `go test -race ./internal/upstream -count=1` 绿。

- [x] [Task 1.9] 非流式调用迁移：`tlscert` + `channel` 探测包装
  - **执行模式**：串行
  - **前置依赖**：Task 1.8
  - **目录权限**：允许写入 `internal/tlscert/*.go`、`internal/channel/service.go`（probe 包装部分）；严格只读 `internal/tlscert/caddy*` 的业务逻辑。
  - **改造要点**：证书校验/Caddy admin 调用与渠道探测包装统一走 `httpx.Client`；Caddy reload 的 `Cache-Control: must-revalidate` 头保持（TLS 页行为不变）。
  - **硬性验收标准**：
    - `grep -rn "http.Client{" internal/tlscert internal/channel | wc -l` = 0。
    - `go test ./internal/tlscert ./internal/channel -count=1` 绿。
    - `grep -rn "must-revalidate" internal/tlscert | wc -l` ≥ 1。

- [x] [Task 1.10] 数据面豁免回归 + 裸 client 清零门禁
  - **执行模式**：串行
  - **前置依赖**：Task 1.9
  - **目录权限**：允许写入 `internal/proxy/httpx_exemption_test.go`（新增）、`scripts/check-http-clients.sh`（新增）、`Taskfile.yml`、`.github/workflows/ci.yml`；严格只读 `internal/proxy/handler.go`。
  - **改造要点**：
    - 测试固定三条不变量：① 数据面 SSE 请求不设整体 timeout；② 不自动重试；③ 读取 `netproxy` 的 request-context override（用 fake transport 断言）。
    - 脚本扫描新 `&http.Client{` 与 `http.Get/Post`，白名单为数据面 transport 与测试；接入 `task check:quick`。
    - 目的：防止后续 Agent"顺手统一"把 SSE 改坏或绕过渠道级代理（`07` v3 修订第 9 条）。
  - **硬性验收标准**：
    - `go test ./internal/proxy -run TestDataPlaneExemption -count=1` 绿。
    - `task lint:httpclients` 绿；手工新增一个 `&http.Client{}` → 非零退出。
    - `task check:quick` 绿。

### 4.3 唯一 cassette 读取入口：`infra/cassette.Reader`（`1.11`~`1.13`）

- [x] [Task 1.11] Reader 完整版：只缓存已 finalize 的文件
  - **执行模式**：串行
  - **前置依赖**：Task 0.43
  - **目录权限**：允许写入 `internal/infra/cassette/reader.go`、`internal/infra/cassette/finalized.go`、`reader_test.go`；严格只读 `internal/recorder/finalize_queue.go`（只读其判据）。
  - **改造要点**：
    - 缓存键必须含 `inode + size + mtime`；只缓存 finalize 完成的文件（以 recorder finalize 队列的完成标记/索引行为准，不按 mtime 猜），record-first 期间读到未完成文件时**绕过缓存直读**。
    - 提供 `ReadMeta`/`ReadBounded`/`Stream` 三个入口；任何调用点不得再 `os.ReadFile`。
  - **硬性验收标准**：
    - `go test ./internal/infra/cassette -run TestFinalizedOnlyCache -count=1` 绿（写入中的文件不被缓存）。
    - `go test ./internal/infra/cassette -run TestCacheKeyInvalidation -count=1` 绿（inode/size/mtime 变化即失效）。
    - `go test -race ./internal/infra/cassette -count=1` 绿。

- [x] [Task 1.12] Reader：字节配额 LRU + request-scoped singleflight
  - **执行模式**：串行
  - **前置依赖**：Task 1.11
  - **目录权限**：允许写入 `internal/infra/cassette/cache.go`（新增）、`internal/infra/cassette/singleflight.go`（新增）、`cache_test.go`（新增）；严格只读 `reader.go` 的公开签名。
  - **改造要点**：
    - LRU 显式字节配额（默认 64 MiB）；超配额按字节淘汰，不按条数；提供 `Stats()`（命中率/字节数）给 Monitor 系统页。
    - `RequestScope(ctx)`：同一次 HTTP 请求内同一 path 只读一次；跨请求共享仍走 LRU。禁止全局 singleflight（会让大文件拖住所有请求）。
  - **硬性验收标准**：
    - `go test ./internal/infra/cassette -run TestByteQuotaLRU -count=1` 绿（超配额淘汰且总量 ≤ 配额）。
    - `go test ./internal/infra/cassette -run TestRequestScopeOnce -count=1` 绿（同 ctx 2 次调用只读 1 次）。
    - `go test -race ./internal/infra/cassette -count=1` 绿。

- [x] [Task 1.13] 读点切换到完整 Reader（缓存 + request scope）
  - **执行模式**：串行
  - **前置依赖**：Task 1.12、Task 0.44（雏形已接入 5 个直读点）
  - **目录权限**：允许写入 `internal/trajectory/*.go`、`internal/audit/inspect.go`、`internal/monitor/trace_preview.go`、`internal/monitor/server.go`（详情 4 端点接线）；严格只读 `internal/infra/cassette/**` 的公开签名。
  - **改造要点**：
    - `0.44` 已把 5 个直读点换到 `ReadBounded`/`Stream`；本任务把它们升级到**完整 Reader**（`1.11`/`1.12` 的 finalized-only 缓存 + 字节配额 + `RequestScope`），并把 ATIF 导出与列表预览回退路径也纳入。
    - Trace 详情 4 端点（detail/raw/observation/findings）在同一次请求里共享一次读取；只有 raw 走 `Stream`。
    - 不在 handler 里保留"直读 + 缓存"双路径：Reader 是唯一入口。
  - **硬性验收标准**：
    - `grep -rn "cassette\.ReadBounded\|cassette\.Stream" internal/monitor internal/audit internal/sessionsteps internal/trajectory --include=*.go | grep -v _test | wc -l` ≥ 6（5 个原读点 + ATIF/预览）。
    - `grep -rn "os.ReadFile" internal/monitor internal/audit internal/sessionsteps internal/trajectory --include=*.go | grep -v _test | wc -l` = 0。
    - `go test ./internal/monitor ./internal/audit ./internal/trajectory -count=1` 绿。
    - 一次详情请求的 cassette 读取次数 = 1（注入计数器断言）；`internal/infra/cassette` 的 `Stats()` 在重复请求后命中数上升。

### 4.4 读模型与查询契约（`1.14`~`1.19`）

- [x] [Task 1.14] `app/query` TraceDetailDTO
  - **执行模式**：串行
  - **前置依赖**：Task 1.13
  - **目录权限**：允许写入 `internal/app/query/trace_detail.go`、`internal/app/query/trace_detail_test.go`；严格只读 `internal/monitor/**`（旧实现保留到 `1.16`）。
  - **改造要点**：
    - DTO 在 `app/query` 组装：header/summary/conversation/usage/tools/resources/audit 七块，**首屏只依赖 summary + conversation**。
    - 数据来源：`logs` 索引 + `cassette.Reader`；不得 import `internal/monitor`（依赖方向 `app → domain ← infra`）。
    - 新增 `TraceDetailReader` 端口接口，`infra/store` 实现，`cmd/*` 装配。
  - **硬性验收标准**：
    - `go test ./internal/app/query -count=1` 绿。
    - `go list -deps ./internal/app/query | grep -c "internal/monitor"` = 0。
    - DTO 快照：`go test ./internal/app/query -run TestTraceDetailDTOShape -count=1` 绿。

- [x] [Task 1.15] `transport/httpmonitor/traces.go` + legacy flag
  - **执行模式**：串行
  - **前置依赖**：Task 1.14
  - **目录权限**：允许写入 `internal/transport/httpmonitor/router.go`（新增）、`internal/transport/httpmonitor/traces.go`（新增）、`cmd/server/management.go`（接线）；严格只读 `internal/monitor/server.go`。
  - **改造要点**：
    - 把 `GET /api/traces/{id}` 注册到新 transport；旧 handler 保留，通过 `?legacy=1` 或 `api.trace_detail_v2=false` 切回。
    - 新 transport 只做 HTTP/鉴权/DTO 序列化，不写 SQL、不读文件（编译期用 `go list -deps` 断言）。
    - 装配只在 `cmd/server`：`app/query` 依赖注入，不在 `init()` 里全局单例。
  - **硬性验收标准**：
    - `go build ./...` 绿；`go test ./internal/transport/httpmonitor -count=1` 绿。
    - `go list -deps ./internal/transport/httpmonitor | grep -c "database/sql"` = 0。
    - `curl .../api/traces/1` 与 `curl .../api/traces/1?legacy=1` 都 200（PR 附输出）。

- [x] [Task 1.16] 新旧 JSON 字段 diff 测试（只增不减）
  - **执行模式**：串行
  - **前置依赖**：Task 1.15
  - **目录权限**：允许写入 `internal/transport/httpmonitor/traces_diff_test.go`（新增）、`internal/monitor/testdata/golden/api/trace-detail.json`（只读比较，不覆盖）；严格只读两个实现的业务代码。
  - **改造要点**：
    - 同一批 100 条 trace 分别跑新旧实现，递归比对字段集合：旧字段必须全部存在且类型一致；新字段允许追加；值差异白名单（时间格式归一化后才比）。
    - 差异报告格式：`missing`, `type_changed`, `extra` 三类，`missing`/`type_changed` 非零退出。
    - 这是 `07 §1.3B` "字段只增不减"的可执行版本，后续所有 DTO 迁移复用。
  - **硬性验收标准**：
    - `go test ./internal/transport/httpmonitor -run TestTraceDetailNoFieldLoss -count=1` 绿。
    - 手工删除 DTO 一个旧字段 → 测试失败并列出字段名；恢复后绿。
    - `go test ./internal/monitor -run TestAPIGolden -count=1` 绿。

- [x] [Task 1.17] `app/query` TraceListDTO + 列表查询下沉
  - **执行模式**：串行
  - **前置依赖**：Task 1.16
  - **目录权限**：允许写入 `internal/app/query/trace_list.go`、`internal/store/trace_list_query.go`（新增）、对应测试；严格只读 `internal/monitor/server.go`。
  - **改造要点**：
    - 列表 DTO：摘要字段 + `preview`（来自 `trace_preview`，未命中回退 Reader）；SQL 全部在 `infra/store`（过滤/排序/分页），不在 handler 拼。
    - 列表路径禁止 `SELECT *`（`logs` 57 列）；显式列清单。
    - 保持 `/api/traces` 的 JSON 结构（`TestAPIGolden` 守护），本任务只换实现。
  - **硬性验收标准**：
    - `go test ./internal/app/query ./internal/store -run TestTraceList -count=1` 绿。
    - `grep -rn "SELECT \*" internal/store/trace_list_query.go | wc -l` = 0。
    - `go test ./internal/monitor -run TestAPIGolden -count=1` 绿。

- [x] [Task 1.18] Keyset 分页（traces / sessions）
  - **执行模式**：串行
  - **前置依赖**：Task 1.17、Task 0.14（分布数据决定页大小）
  - **目录权限**：允许写入 `internal/store/keyset.go`（新增）、`internal/store/trace_list_query.go`、`internal/store/session_list_query.go`、`internal/app/query/trace_list.go`、`internal/monitor/server.go`（参数解析）；严格只读 `logs` 索引定义（新增索引走 `1.21`）。
  - **改造要点**：
    - `cursor` 编码 `(recorded_at, trace_id)`，稳定排序；`offset` 参数保留（一个 release），两者互斥时 400。
    - 深翻页必须走 keyset：测试断言第 100 页查询计划不含大 OFFSET 扫描。
    - 前端消费在 `Task 3.15`；本任务只保证后端可用且旧 offset 路径不破。
  - **硬性验收标准**：
    - `go test ./internal/store -run TestKeysetPagination -count=1` 绿（无重复/无遗漏，含同一 recorded_at 的并列）。
    - `TRAJECTA_TEST_POSTGRES_DSN=... go test ./internal/store -run TestKeysetExplain -count=1` 绿（计划无 `OFFSET` 全表扫描）。
    - `go test ./internal/monitor -run TestAPIGolden -count=1` 绿（旧字段仍在）。

- [x] [Task 1.19] `app/query` ModelInventoryDTO + SQL 聚合
  - **执行模式**：串行
  - **前置依赖**：Task 1.17
  - **目录权限**：允许写入 `internal/app/query/model_inventory.go`、`internal/store/model_inventory_query.go`（新增）、对应测试；严格只读 `internal/modelinfo/**`。
  - **改造要点**：
    - 一个聚合查询产出 Inventory（模型/厂商/渠道可用数/上下文/最大输出/协议/状态），供 `Batch F` 直接消费；`/api/models` 与 `/api/model-square` 保持响应不变（内部都改走它）。
    - SQL `GROUP BY` + 分页；禁止把全库模型加载进内存聚合（`05 P-03`）。
    - 30s 缓存不在本任务（`Task 3.39`）。
  - **硬性验收标准**：
    - `go test ./internal/app/query ./internal/store -run TestModelInventory -count=1` 绿。
    - `go test ./internal/monitor -run TestAPIGolden -count=1` 绿（两个端点的 JSON 不变）。
    - `go test ./internal/store -run TestModelInventoryExplain -count=1` 绿（单条聚合查询，无 N+1）。

### 4.5 索引、慢查询与契约门禁（`1.20`~`1.24`）

- [x] [Task 1.20] 索引审计与零使用索引清单
  - **执行模式**：串行
  - **前置依赖**：Task 1.18
  - **目录权限**：允许写入 `scripts/postgres/index-audit.sql`（新增）、`docs/POSTGRES_OPERATIONS.md`（追加审计节）、`internal/store/index_audit_test.go`（新增）；严格只读 `ent/postgres-migrations/**`。
  - **改造要点**：
    - 用 `pg_stat_user_indexes` 找零使用索引；报告必须带"统计窗口 + 采样日期 + 实例规模"，没有这三项的删除建议无效（`05 P-09`）。
    - 分两类：`safe_drop`（零使用且非唯一/非主键）与 `needs_review`（零使用但可能服务低频报表）。
    - 记录 `logs` 当前索引数（Postgres 9 条、SQLite 6 条）作为基线，后续增删都要更新。
  - **硬性验收标准**：
    - `psql -f scripts/postgres/index-audit.sql` 在测试库可执行并输出两类清单（PR 附 CSV）。
    - `grep -n "index-audit" docs/POSTGRES_OPERATIONS.md` 命中。
    - `go test ./internal/store -run TestIndexCountBaseline -count=1` 绿。

- [x] [Task 1.21] 索引增删只走 `db migrate optimize-indexes`
  - **执行模式**：串行
  - **前置依赖**：Task 1.20
  - **目录权限**：允许写入 `internal/appdbmigrate/index_optimization.go`（新增）、`index_optimization_test.go`（新增）、`internal/cli/db.go`（仅输出字段）；严格只读 `ent/postgres-migrations/**`。
  - **改造要点**：
    - `CREATE INDEX CONCURRENTLY` / `DROP INDEX CONCURRENTLY` 只在非事务入口执行（`OptimizeIndexes`）；带版本迁移里出现 `CONCURRENTLY` 必须被测试拒绝。
    - 幂等：重复执行不报错；失败留可读错误，**不写** `schema_migrations.dirty`。
    - keyset 分页需要的复合索引（`logs(recorded_at, trace_id)`）加入优化清单。
  - **硬性验收标准**：
    - `go test ./internal/appdbmigrate -run TestNoConcurrentlyInVersionedMigrations -count=1` 绿。
    - `TRAJECTA_TEST_POSTGRES_DSN=... go test ./internal/appdbmigrate -run TestOptimizeIndexesIdempotent -count=1` 绿（连跑两次）。
    - `grep -rn "CONCURRENTLY" ent/postgres-migrations | wc -l` = 0。

- [x] [Task 1.22] 慢查询 EXPLAIN 基线（总览/列表/会话）
  - **执行模式**：串行
  - **前置依赖**：Task 1.17、Task 1.19
  - **目录权限**：允许写入 `scripts/postgres/explain-baseline.sql`（新增）、`docs/POSTGRES_OPERATIONS.md`（追加基线表）、`internal/store/explain_baseline_test.go`（新增）；严格只读 `internal/store/*.go` 的生产查询（优化在 `3.40`/`3.45`）。
  - **改造要点**：
    - 对 3 条查询采集 `EXPLAIN (ANALYZE, BUFFERS)`：总览 30 天、trace 列表 7 天、会话 steps 数字段；记录扫描方式、行数、耗时。
    - 基线用于 `3.40` 决定是否加 `overview_daily`、`3.41` 决定是否加 `session_models`——**先看计划，再加表**（07 §2.5）。
  - **硬性验收标准**：
    - `psql -f scripts/postgres/explain-baseline.sql` 输出三份计划（PR 附）。
    - `grep -n "EXPLAIN" docs/POSTGRES_OPERATIONS.md` 命中且含三行摘要。
    - `TRAJECTA_TEST_POSTGRES_DSN=... go test ./internal/store -run TestExplainBaseline -count=1` 绿。

- [x] [Task 1.23] 迁移 parity 测试（SQLite DDL ↔ Postgres migrations）
  - **执行模式**：串行
  - **前置依赖**：Task 1.21
  - **目录权限**：允许写入 `internal/appdbmigrate/schema_parity_test.go`（新增）、`internal/store/schema_parity_test.go`（新增）；严格只读两套 schema 定义。
  - **改造要点**：
    - 比对表名集合、列名集合、主键、非空、默认值；已知刻意不对称项（eval/`semantic_nodes`、仅 Postgres 的历史表）列白名单并注释原因。
    - 新增表/列后该测试失败是**预期**，提醒同时改两套 schema。
  - **硬性验收标准**：
    - `go test ./internal/appdbmigrate -run TestSchemaParity -count=1` 绿（无 DSN 时跳过 Postgres 侧并打印 skipped）。
    - `TRAJECTA_TEST_POSTGRES_DSN=... go test ./internal/appdbmigrate -run TestSchemaParity -count=1` 绿。
    - 手工在 SQLite bootstrap 加一列 → 测试失败；撤销后绿。

- [x] [Task 1.24] 契约门禁扩展到新 DTO 与回退路径
  - **执行模式**：串行
  - **前置依赖**：Task 1.16、Task 1.17、Task 1.19
  - **目录权限**：允许写入 `internal/transport/httpmonitor/contract_golden_test.go`（新增）、`internal/monitor/testdata/golden/api/*.json`（仅新增 DTO 样本）；严格只读生产实现。
  - **改造要点**：
    - 新实现 + 旧实现（`legacy=1`）在 CI 跑同一组 golden；两者字段集合一致（新实现允许 extra）。
    - 把"API 只增不减"变成 CI 门禁：`task test:contract` 从 7 组扩到 8 组（新增 transport 组）。
  - **硬性验收标准**：
    - `task test:contract` 输出 8 行 `[contract]`，全绿。
    - `go test ./internal/transport/httpmonitor -run TestContractGolden -count=1` 绿。
    - 手工删一个旧字段 → `task test:contract` 非零退出。

### 4.6 数据库 Schema 改造（expand 段，`1.25`~`1.31`）

> 只做加法：加常量、加 CHECK（先清洗）、加版本、加登记；**不 drop、不 rename**（drop/rename 在 `Task 3.52` 且要窗口）。

- [x] [Task 1.25] `execution_events.status` 清洗 + CHECK
  - **执行模式**：串行
  - **前置依赖**：Task 0.40
  - **目录权限**：允许写入 `ent/postgres-migrations/<new>_execution_events_status_check.up.sql`/`down.sql`、`internal/store/execution_events_migration.go`（清洗）、`internal/store/execution_events_check_test.go`（新增）；严格只读 `responses.status` 枚举。
  - **改造要点**：
    - 先清洗：历史值映射到封闭词汇，动作名迁到 `event_type`/`phase`；**不清洗不加约束**（07 §2.4.3）。
    - 再加 `CHECK (status IN ('started','in_progress','completed','failed','skipped'))`；down 只删 CHECK。
    - 迁移必须在种子库 30 分钟内完成（07 停止线），记录耗时。
  - **硬性验收标准**：
    - `TRAJECTA_TEST_POSTGRES_DSN=... go test ./internal/store -run TestExecutionEventsCleanupAndCheck -count=1` 绿（脏值被清洗、非法值被拒）。
    - `go test ./internal/store -run TestSchemaParity -count=1` 绿。
    - 迁移在 `Task 0.11` 种子库上计时 <30min（PR 附耗时）。

- [x] [Task 1.26] `analysis_jobs.status` 常量 + CHECK
  - **执行模式**：串行
  - **前置依赖**：Task 1.25
  - **目录权限**：允许写入 `internal/store/job_store.go`（常量）、`ent/postgres-migrations/<new>_analysis_jobs_status_check.up.sql`/`down.sql`、`internal/store/analysis_jobs_check_test.go`（新增）；严格只读前后端其它 status 字符串。
  - **改造要点**：
    - 先枚举现有值并清洗（按实际代码取值），再加 CHECK；与 `1.25` 共用清洗函数。
    - 前后端枚举漂移由 `1.24` 的 golden 兜住；本任务只消数据库层内联字符串。
  - **硬性验收标准**：
    - `grep -rn "running"\|"queued" internal/store/*.go | grep -v _test` 只出现在常量定义处。
    - `TRAJECTA_TEST_POSTGRES_DSN=... go test ./internal/store -run TestAnalysisJobsStatusCheck -count=1` 绿。
    - `go test ./internal/observeworker ./internal/reanalysis -count=1` 绿。

- [x] [Task 1.27] `trace_projects.reason` 封闭枚举 + CHECK
  - **执行模式**：串行
  - **前置依赖**：Task 1.25
  - **目录权限**：允许写入 `internal/store/project_store.go`（常量）、`ent/postgres-migrations/<new>_trace_projects_reason_check.up.sql`/`down.sql`、`internal/store/project_reason_check_test.go`（新增）；严格只读 `internal/projectid/**` 的判定逻辑。
  - **改造要点**：
    - 6 值封闭枚举（按 `projectid` 实际 reason 取值）；先清洗历史脏值（归入 `unknown` 并把原值写入证据字段），再加 CHECK。
    - 与 `1.25` 共用清洗骨架，避免三份重复 SQL。
  - **硬性验收标准**：
    - `TRAJECTA_TEST_POSTGRES_DSN=... go test ./internal/store -run TestTraceProjectReasonCheck -count=1` 绿。
    - `go test ./internal/store -run TestProjectStore -count=1` 绿。
    - `grep -c "TraceProjectReason" internal/store/project_store.go` ≥ 6。

- [x] [Task 1.28] `app_settings` 每键 `version` + 校验
  - **执行模式**：串行
  - **前置依赖**：Task 1.24
  - **目录权限**：允许写入 `internal/store/app_settings.go`、`internal/config/app_settings_versions.go`（新增）、`internal/store/app_settings_version_test.go`（新增）；严格只读 `internal/config/config.go` 的 YAML 键。
  - **改造要点**：
    - 写时补 `version`；读时兼容无版本（视为 v0，走迁移函数）；未知版本拒绝写入并给出可读错误。
    - 11 个现有键逐个登记（含 `responses.function_executors.config_snapshot`）；新键必须同时登记校验函数。
  - **硬性验收标准**：
    - `go test ./internal/store -run TestAppSettingsVersion -count=1` 绿（无版本读兼容、旧版本可迁移、未知版本拒写）。
    - `TRAJECTA_TEST_POSTGRES_DSN=... go test ./internal/store -run TestAppSettingsVersion -count=1` 绿。
    - `grep -c "appSetting" internal/config/app_settings_versions.go` ≥ 10。

- [x] [Task 1.29] 派生表登记表（替换硬编码 cleanup 清单）
  - **执行模式**：串行
  - **前置依赖**：Task 0.50（若执行了条件项，两张新表已进清单）
  - **目录权限**：允许写入 `internal/store/cleanup.go`、`internal/store/derived_registry.go`（新增）、`internal/store/derived_registry_test.go`（新增）；严格只读 `ent/postgres-migrations/**`。
  - **改造要点**：
    - 把 `requestCleanupDerivedTables` 的硬编码切片改为**注册表**（表名 + 外键列 + 是否可重建 + 登记理由）；测试遍历"所有 `trace_*`/`session_*` 表都已登记"。
    - 保留现有 8 张表的语义（实际清单已含 `credential_mask_audits`/`credential_mask_event_states`/`analysis_runs`/`parse_jobs`，比 07 写的 4 张多——按代码事实登记）。
    - 测试：`db cleanup` 后所有派生表行数归零；未登记表让测试失败并打印表名。
  - **硬性验收标准**：
    - `go test ./internal/store -run TestDerivedRegistryCoversAll -count=1` 绿（查 `information_schema` 遍历）。
    - `go test ./internal/store -run TestCleanupZeroesDerivedTables -count=1` 绿。
    - `grep -n "requestCleanupDerivedTables = \[\]string" internal/store/cleanup.go` 不再命中。

- [x] [Task 1.30] `channel_configs.allow_unknown_models` 停止 transfer 传输
  - **执行模式**：串行
  - **前置依赖**：Task 0.20
  - **目录权限**：允许写入 `internal/transfer/export.go`、`internal/transfer/import.go`、`internal/transfer/manifest.go`、对应测试；严格只读 `internal/store/channel_store.go`（列保留到 `3.52`）。
  - **改造要点**：
    - 导出不再写该列；导入遇到老 bundle 携带该字段时忽略并写一行 import 报告（不报错）。
    - 列本身保留（默认 false）；drop 走 `3.52` 的弃用窗口。
  - **硬性验收标准**：
    - `go test ./internal/transfer -run TestAllowUnknownModelsNotTransported -count=1` 绿（新 bundle 无该字段；老 bundle 可导入）。
    - `go test ./internal/transfer -count=1` 绿。
    - `grep -rn "allow_unknown_models" internal/transfer | wc -l` = 1（仅忽略分支 + 注释）。

- [x] [Task 1.31] 死表移除建表语句（旧库保留）
  - **执行模式**：串行
  - **前置依赖**：Task 0.20、Task 1.23
  - **目录权限**：允许写入 `internal/store/schema_bootstrap.go`、`docs/ARCHITECTURE.md`、`internal/store/schema_parity_test.go`（白名单）；严格只读 `ent/postgres-migrations/**`（历史迁移不改）。
  - **改造要点**：
    - 新库不再创建 `upstream_targets`/`upstream_models`；旧库已有的表不动（不 drop）。
    - parity 白名单登记"仅历史库存在"的两张表；`docs/ARCHITECTURE.md` 注明已退役。
  - **硬性验收标准**：
    - 新库启动后 `\dt` 不含这两张表（PR 附）。
    - `go test ./internal/store -run TestSchemaParity -count=1` 绿。
    - `grep -n "upstream_targets" docs/ARCHITECTURE.md` 命中且标注"退役"。

### 4.7 架构收敛：删第二套、拆大文件、绞杀 Monitor（`1.32`~`1.38`）

- [x] [Task 1.32] 删除 `pkg/route`（只留 `internal/router` + `routeplan.DecideResponses`）
  - **执行模式**：串行
  - **前置依赖**：Task 1.24
  - **目录权限**：允许写入 `internal/router/route_engine.go`、`internal/router/route_engine_test.go`、`internal/config/config.go`（删除路由引擎选项的文档注释）、删除 `pkg/route/**`；严格只读 `internal/routeplan/**`。
  - **改造要点**：
    - `pkg/route.Plan` 的评分逻辑内联进 `internal/router`（它本来就是热路径的唯一实现）；删除 `route_engine` 的分支与配置项。
    - `routeplan` 只保留 DTO 词汇 + `DecideResponses`（native vs local），不引入第二个规划器。
    - 行为不变：README/`config` 注释里提到的"route 引擎"删除，`router.selection` 剩余取值不变。
  - **硬性验收标准**：
    - `ls pkg/route 2>/dev/null | wc -l` = 0；`grep -rn "pkg/route" internal pkg cmd | grep -v _test | wc -l` = 0。
    - `go test ./internal/router ./internal/routeplan -count=1` 绿；`go test -race ./internal/router -count=1` 绿。
    - `go test ./internal/router -run TestExplainMatchesHotPath -count=1` 绿（Explain 与热路径同源）。

- [x] [Task 1.33] 探测核心收敛 A：单一 `infra/probe` 核心
  - **执行模式**：串行
  - **前置依赖**：Task 1.10
  - **目录权限**：允许写入 `internal/infra/probe/probe.go`（新增）、`probe_test.go`（新增）、`internal/infra/probe/classify.go`（新增）；严格只读 `internal/modelprobe/**`、`internal/providerprobe/**`（适配在 `1.34`）。
  - **改造要点**：
    - 抽出唯一探测核心：构造最小请求（协议感知）→ 发一次 → 状态分类 → 建议；不写库、不录 cassette、不读配置。
    - 2 个现有核心（`modelprobe`/`providerprobe`）的重复逻辑进这里；发现（`upstream/checker`）与包装（`channel.Service`）暂不动。
  - **硬性验收标准**：
    - `go test ./internal/infra/probe -count=1` 绿（chat/responses/messages/gemini 四协议 + 超时/鉴权/限流分类）。
    - `go test -race ./internal/infra/probe -count=1` 绿。
    - `go list -deps ./internal/infra/probe | grep -cE "internal/(store|monitor|recorder)"` = 0。

- [x] [Task 1.34] 探测核心收敛 B：三个薄适配切换
  - **执行模式**：串行
  - **前置依赖**：Task 1.33
  - **目录权限**：允许写入 `internal/modelprobe/*.go`、`internal/providerprobe/*.go`、`internal/upstream/checker*.go`、`internal/channel/service.go`（probe 包装）；严格只读 `internal/infra/probe/**`。
  - **改造要点**：
    - `modelprobe.Run` / `providerprobe.*` / `upstream/checker` 变为对 `infra/probe` 的薄适配，保留各自返回结构（外部契约不变）。
    - `channel.Service` 的包装只做"凭据解密 + 结果落库"，不再自带 HTTP 逻辑。
    - 超时统一从 `probe.Options` 传入；删除三份各自默认值。
  - **硬性验收标准**：
    - `go test ./internal/modelprobe ./internal/providerprobe ./internal/upstream ./internal/channel -count=1` 绿。
    - `grep -rn "time.Duration(10\|10 \* time.Second" internal/modelprobe internal/providerprobe internal/upstream | wc -l` = 0。
    - `go test ./internal/channel -run TestProbeApply -count=1` 绿（探测结果仍写入 `channel_models.supports_*`）。

- [x] [Task 1.35] `store` 原地拆分 A（trace 聚合）
  - **执行模式**：串行
  - **前置依赖**：Task 1.17
  - **目录权限**：允许写入 `internal/store/store.go`、`internal/store/trace_store.go`（新增）、`internal/store/log_store.go`（新增）；严格只读表结构与事务语义（**纯搬移，不改 SQL 语义**）。
  - **改造要点**：
    - 把 `logs`/trace 相关方法从 3,976 行的 `store.go` 搬到按聚合命名的文件；类型与方法签名不变，调用方零改动。
    - 搬移必须**逐字**复制 SQL（不做顺手优化），保证 `TestAPIGolden` 与 parity 不变。
  - **硬性验收标准**：
    - `wc -l internal/store/store.go` 下降 ≥1,200 行。
    - `go build ./... && go test ./internal/store -count=1` 绿。
    - `git diff -M --stat internal/store` 显示为 rename/move 主导（PR 附）。

- [x] [Task 1.36] `store` 原地拆分 B（session/analysis 聚合）
  - **执行模式**：串行
  - **前置依赖**：Task 1.35
  - **目录权限**：允许写入 `internal/store/store.go`、`internal/store/session_store.go`（新增）、`internal/store/analysis_store.go`（新增）；严格只读表结构。
  - **改造要点**：同 `1.35`；`analysis_jobs`/`analysis_runs`/`session_summaries` 相关方法归位；`store.go` 最终只剩连接/事务/迁移入口。
  - **硬性验收标准**：
    - `wc -l internal/store/store.go` ≤ 800。
    - `go test ./internal/store ./internal/reanalysis ./internal/sessionanalysis -count=1` 绿。
    - `go test ./internal/monitor -run TestAPIGolden -count=1` 绿。

- [x] [Task 1.37] Monitor 绞杀 A：traces/sessions 读模型接管
  - **执行模式**：串行
  - **前置依赖**：Task 1.24、Task 1.16
  - **目录权限**：允许写入 `internal/transport/httpmonitor/router.go`、`traces.go`、`sessions.go`（新增）、`cmd/server/management.go`；严格只读 `internal/monitor/**`（旧 handler 保留）。
  - **改造要点**：
    - `GET /api/traces`、`GET /api/traces/{id}`、`GET /api/sessions`、`GET /api/sessions/{id}/steps`（数字段）切到新 transport + `app/query`。
    - 旧 handler 保留在 `?legacy=1`；两套实现读同一 store，不双写。
    - 路由注册集中在 `router.go`，禁止再从 `internal/monitor/server.go` 的 mux 里分叉。
  - **硬性验收标准**：
    - `go test ./internal/transport/httpmonitor -count=1` 绿；`task test:contract` 绿（8 组）。
    - 新旧实现在同一批 100 条 trace 上 JSON 字段集合一致（复用 `1.16` 的 diff 测试）。
    - `curl .../api/traces?legacy=1` 与默认路由都 200（PR 附）。

- [x] [Task 1.38] Monitor 绞杀 B：models/channels 读模型接管
  - **执行模式**：串行
  - **前置依赖**：Task 1.37
  - **目录权限**：允许写入 `internal/transport/httpmonitor/models.go`（新增）、`channels.go`（新增）、`router.go`、`cmd/server/management.go`；严格只读 `internal/monitor/server_configuration.go`（写路径不动）。
  - **改造要点**：
    - `GET /api/models`、`/api/model-square`、`/api/channels` 切到 `app/query`（`1.19` 的 DTO）；**写路径（POST/PATCH/DELETE）全部留在旧 handler**，本任务只搬读。
    - 保持 `ConfigurationTransaction` 语义不变（写路径不在本任务范围内）。
  - **硬性验收标准**：
    - `go test ./internal/transport/httpmonitor -count=1` 绿；`task test:contract` 绿。
    - `grep -c "app/query" internal/transport/httpmonitor/models.go internal/transport/httpmonitor/channels.go` ≥ 2。
    - 手动改一个渠道名 → 列表页仍能读到（写读分离无缓存不一致；PR 附步骤）。

### 4.8 Design Tokens 冻结与原语裁决（`1.39`~`1.41`）

> 这两组是 07 §5.2 的 `UI-S1`/`UI-S2`。**页面重写开始前必须冻结**，否则会再造一代方言。

- [x] [Task 1.39] Design tokens 补齐（`tokens.css`）
  - **执行模式**：串行
  - **前置依赖**：Task 0.15（度量脚本可量化现状）
  - **目录权限**：允许写入 `web/monitor-ui/src/styles/tokens.css`；严格只读 `base.css`、`tailwind.css`、`src/routes/**`。
  - **改造要点**：
    - 按 08 §4.3 补：`--text-caption/body-sm/body/body-lg/title/heading/display`、`--page-pad-x`、`--panel-pad`、`--section-gap`、`--z-*`（sticky 10 → debug 1000）、`--control-sm/md/lg/touch`、`--row-compact/row`、`--focus-ring`。
    - **只增不改名**：现有 `--text-*`/`--radius-*`/语义色保持原值，避免回滚时样式断裂（07 §5.8）。
    - 断点 token 只做注释表（Tailwind 断点在 `1.40` 统一）。
  - **硬性验收标准**：
    - `grep -c "\-\-z-modal\|\-\-control-touch\|\-\-text-caption\|\-\-page-pad-x" web/monitor-ui/src/styles/tokens.css` = 4。
    - `cd web/monitor-ui && bun run build` 绿；`bun run test:unit`（含 `tokens.test.js`）绿。
    - 明暗两主题对比度测试仍绿（`tests-unit/tokens.test.js`）。

- [x] [Task 1.40] Tokens CI 门禁 + 断点统一（12 种 → 3 种）
  - **执行模式**：串行
  - **前置依赖**：Task 1.39
  - **目录权限**：允许写入 `scripts/check-ui-tokens.sh`（新增）、`web/monitor-ui/tailwind.config.*`（或 `styles/tailwind.css` 的 `@theme`）、`Taskfile.yml`、`.github/workflows/ci.yml`；严格只读 `src/routes/**`（页面违规在 `2.22`/`2.23` 清）。
  - **改造要点**：
    - CI regex：新增 `z-[…]`/`rounded-[…]`/`text-[…]` 任意值即失败；白名单只允许历史存量（**只减不增**，计数写入脚本，`2.22`/`2.23` 逐步降到 0）。
    - 断点统一为 `640 / 900 / 1280`；`max-[720]`/`min-[721]` 等写法改为语义断点，`container query` 只保留在嵌入列表。
    - 脚本同时输出当前违规计数到 `web/monitor-ui/tools/ui_measure/tokens-baseline.json`，供 `2.22` 对比。
  - **硬性验收标准**：
    - `task lint:ui-tokens` 绿；手工新增 `z-[9999]` → 非零退出。
    - `grep -rn "max-\[7\|min-\[7\|min-\[9" web/monitor-ui/src | wc -l` = 0。
    - `task check:quick && task ui:lint` 绿。

- [x] [Task 1.41] 唯一原语裁决矩阵 + 旧原语标 deprecated
  - **执行模式**：串行
  - **前置依赖**：Task 1.39
  - **目录权限**：允许写入 `web/monitor-ui/src/components/DESIGN_MATRIX.md`（新增）、`web/monitor-ui/src/components/ui/surface.tsx`（加 `@deprecated`）、`ui/card.tsx`、`patterns/badges.tsx`、`patterns/stat-strip.tsx`、`patterns/data-table.tsx`（仅加 JSDoc，不改实现）；严格只读 `src/routes/**`。
  - **改造要点**：
    - 矩阵一行一个类别（Panel/Card、Stat、DataTable、Filter、Dialog/Sheet/Confirm、Badge、AsyncBoundary、Toast、Charts、Tabs），列"唯一入口 / 旧实现 / 迁移到哪个任务 / 删除条件"。
    - 裁决按 08 §3.2：**保留 `Card`（独立内容）+ `Panel`（有头/体）**；`StatStrip` 最多 6 列；`DataTable` 唯一公开表格；`InlineTag` → `Badge`；`Surface` 删除；两套 toast 收敛到 `notify`。
    - 旧原语只加 `@deprecated` 注释与替代指向，**不删**（删除在 `2.21`~`2.24`）。
  - **硬性验收标准**：
    - `DESIGN_MATRIX.md` 覆盖 ≥10 个类别；`grep -c "@deprecated" web/monitor-ui/src/components/ui/*.tsx web/monitor-ui/src/components/patterns/*.tsx` ≥ 4。
    - `cd web/monitor-ui && bun run typecheck && bun run lint` 绿。
    - 设计评审签字：PR 里附矩阵截图/表格与"每类只有一个公开入口"的 grep 证明。

### 4.9 Phase 1 退出标准

- [x] 错误/HTTP/cassette 三个底座唯一：`platform/apierr`、`platform/httpx`、`infra/cassette.Reader` 各只有一个公开入口，`grep` 证明无第二套。（复核：`apierr.Render/Write`、`httpx.DecodeJSON/NewDecoder`、`cassette.Reader`；`grep -rn 'func Render' internal` 在 apierr 之外为 0。）
- [x] `/api/traces/{id}` 新 DTO 与旧 JSON 字段对齐（只增不减），`task test:contract` 8 组绿。
- [ ] 统计内容 p95 <800ms（时间线命中或懒构建命中）；`session_timeline` 的 `builder_version` 不降级（若已建表）。（表未建、生产规模未复测；保留未勾选。）
- [ ] Schema expand 完成：三处 CHECK + `app_settings.version` + 派生表注册表 + 死表建表移除；迁移在测试库 <30min。（需要 Postgres DSN，本轮环境不具备；静态部分已由迁移与 parity 测试覆盖。）
- [ ] 迁移 parity、索引审计、EXPLAIN 基线三份报告入库（`docs/POSTGRES_OPERATIONS.md`）。（文档章节与脚本在库；EXPLAIN 实跑需 DSN，未复跑。）
- [ ] Tokens 冻结：`task lint:ui-tokens` 绿，断点只剩 3 种，`DESIGN_MATRIX.md` 签字。（门禁绿；但断点仍为 sm/md/lg/xl 四种，且仓库无 `DESIGN_MATRIX.md`，未满足。）
- [x] 架构收敛：`pkg/route` 删除、probe 单核心、`store.go` ≤800 行、Monitor 读路径走新 transport。（复核：`pkg/route` 0 文件；`internal/infra/probe` 单核心且 modelprobe 的旧分类器已删；`store.go` 674 行；transport 注册 traces 列表/详情、sessions、models、channels 五条读路由；`sessions/{id}/steps` 按偏差 D90 未搬动。原写「4+3」是按 1.37/1.38 任务边界记的目标数。）
- [x] `task check:quick`、`task ui:test`、`task test:contract` 全绿；无 cassette/replay golden 变化。

---

## 5. Phase 2：唯一前端组件库 + 壳层 + 读模型收口（`[串行]`）

> **为什么串行**：这些是全站共享件。页面重写一旦开始，组件 API 还在变，就会再造一代方言（07 §5.2）。
> **顺序**：`2.1`~`2.13`（组件库）→ `2.14`~`2.15`（实体层）→ `2.16`~`2.19`（壳层 + 旧视图层删除）→ `2.20`（会话读模型）→ `2.21`~`2.24`（旧实现清理）。

### 5.1 组件库落地（`2.1`~`2.13`）

- [x] [Task 2.1] `Panel` / `PanelHead`（替换 22 份本地常量）
  - **执行模式**：串行
  - **前置依赖**：Task 1.41
  - **目录权限**：允许写入 `web/monitor-ui/src/components/patterns/panel.tsx`（新增）、`panel.test.js`（新增）、`patterns/surface.ts`（改为 re-export + `@deprecated`）；严格只读 `src/routes/**`（替换在 `2.21`）。
  - **改造要点**：
    - `Panel` 接受 `title`/`actions`/`bodyClassName`/`dense`；内部只用 tokens（`--panel-pad`、`--section-gap`、`--radius-lg`）。
    - `PanelHead` 单独导出，供必须自定义头的场景；禁止再把 `PANEL_HEAD` 当字符串常量复制。
    - `Surface` 保留为 `Panel` 的无头别名一个 release（`08`：Surface 0 调用，可安全删除，但删在 `2.24`）。
  - **硬性验收标准**：
    - `cd web/monitor-ui && bun run test:unit` 绿（Panel 渲染 title/actions/空 body）。
    - `bun run typecheck && bun run lint` 绿。
    - `grep -rn "export const PANEL_HEAD" src/components | wc -l` = 0（组件层不再定义）。

- [x] [Task 2.2] `Stat` / `StatStrip` 收敛（最多 6 列）
  - **执行模式**：串行
  - **前置依赖**：Task 2.1
  - **目录权限**：允许写入 `web/monitor-ui/src/components/patterns/stat-strip.tsx`、`ui/metric-tile.tsx`（`@deprecated` + 转发到 `Stat`）、`stat-strip.test.js`（新增）；严格只读 `src/routes/**`。
  - **改造要点**：
    - `Stat` 吸收 `spark`/`emphasis` 两个可选能力（原 `MetricTile` 专属）；`StatStrip` 最多 6 列，传 8 列时 `console.warn` 并降为 6（不是静默接受）。
    - 标签单行不换行（`truncate` + `title`），数值基线对齐（`tabular-nums`），修 `08 O-1` 的 18px 错位。
    - 删除 `MetricTile` 的独立实现，保留导出名一个 release。
  - **硬性验收标准**：
    - `bun run test:unit` 绿（8 列降级、spark 渲染、emphasis 样式）。
    - `grep -rn "columns={8}\|columns: 8" src | wc -l` = 0。
    - 概览页截图（此时尚未重写）KPI 数值对齐（PR 附前后对比图）。

- [x] [Task 2.3] `DataTable` 唯一公开表格 + `ui/table` 内部化
  - **执行模式**：串行
  - **前置依赖**：Task 2.1
  - **目录权限**：允许写入 `web/monitor-ui/src/components/patterns/data-table.tsx`、`ui/table.tsx`（改为内部原语 + 注释）、`data-table.test.js`（新增）；严格只读 `src/routes/**`、`components/monitor/StepsStatsTable.tsx`。
  - **改造要点**：
    - `DataTable` 支持列定义、排序、分页、空/错/载三态插槽、行点击（`onRowClick` + 键盘可达）；移动端转 2 行卡片的 `renderMobileRow` 钩子。
    - `ui/table` 只被 `DataTable` import；页面禁止直接 import（加 ESLint 规则或 grep 门禁）。
    - `StepsStatsTable` 保留专用时间条（不强行塞进 DataTable）。
  - **硬性验收标准**：
    - `bun run test:unit` 绿（排序/分页/空态/行键盘打开）。
    - `grep -rn 'from "@/components/ui/table"' src | grep -v "components/patterns/data-table" | wc -l` = 0。
    - `grep -rn "onRowClick" src/components/patterns/data-table.tsx` 命中。

- [x] [Task 2.4] `FilterBar` / `FilterField` 收敛
  - **执行模式**：串行
  - **前置依赖**：Task 2.1（`useUrlFilters` 的接线在 `2.10`，本任务只做受控组件）
  - **目录权限**：允许写入 `web/monitor-ui/src/components/patterns/filter-bar.tsx`、`filter-bar.test.js`（新增）；严格只读 `src/routes/**`。
  - **改造要点**：
    - 桌面一行、移动折叠为"筛选 (n)"按钮 + 已选 chip（每个 chip 可单独删除 + "清除全部"）；字段由页面声明，`FilterBar` 只负责布局与折叠。
    - 与 URL 状态解耦：`FilterBar` 只收发 `value`/`onChange`；`2.10` 完成后由页面批次把 `useUrlFilters` 接进来。
  - **硬性验收标准**：
    - `bun run test:unit` 绿（折叠/展开、chip 删除、计数）。
    - `bun run typecheck && bun run lint` 绿。
    - 移动截图：筛选折叠后首屏内容上移（PR 附）。

- [x] [Task 2.5] `Dialog` / `Sheet` / `useConfirm` 三件套
  - **执行模式**：串行
  - **前置依赖**：Task 1.39（z/尺寸 token）
  - **目录权限**：允许写入 `web/monitor-ui/src/components/ui/dialog.tsx`、`ui/sheet.tsx`、`patterns/confirm-dialog.tsx`、`dialog.test.js`（新增）；严格只读 `components/monitor/PluginDetailDrawer.tsx`、`DetectorPluginDrawer.tsx`（改在 `Task 2.24` 后或页面批次）。
  - **改造要点**：
    - `Dialog size="sm|md|lg|xl"`（480/560/720/920），z 只用 `--z-overlay`/`--z-modal`；`Sheet` 统一宽度 token，禁 raw Radix drawer。
    - `useConfirm()` 返回 `confirm({title, description, danger})` Promise，替换 8 处 `confirm-dialog` 用法；ESC/焦点陷阱/滚动锁行为一致。
    - 页面不得自定义尺寸/遮罩（`08 §4.4` 规则 4）。
  - **硬性验收标准**：
    - `bun run test:unit` 绿（四个尺寸、ESC 关闭、焦点回退、confirm resolve）。
    - `grep -rn "z-\[2[0-9][0-9]\]" src/components/ui src/components/patterns | wc -l` = 0。
    - `grep -rn "AlertDialog" src/routes | wc -l` = 0（页面只用三件套）。

- [x] [Task 2.6] `Badge` 唯一标签原语（`InlineTag` 迁移映射）
  - **执行模式**：串行
  - **前置依赖**：Task 1.39
  - **目录权限**：允许写入 `web/monitor-ui/src/components/ui/badge.tsx`、`patterns/badges.tsx`（`InlineTag` 转发 + `@deprecated`）、`badge.test.js`（新增）；严格只读 `src/routes/**`。
  - **改造要点**：
    - tone 映射表：`InlineTag` 现有 tone → `Badge` variant，保证视觉不回退；`MiniToken`/`LatencyMetric` 内部改用 `Badge`。
    - `Badge` 字号只用 `--text-caption`（12px 下限），禁止 `text-[10px]`。
    - `InlineTag` 保留导出一个 release，删除在 `2.24`。
  - **硬性验收标准**：
    - `bun run test:unit` 绿（tone 映射全覆盖）。
    - `grep -rn "text-\[1[01]" src/components/ui/badge.tsx | wc -l` = 0。
    - 视觉回归：`bunx playwright test tests/route-smoke.spec.js` 绿 + 3 页截图对比（PR 附）。

- [x] [Task 2.7] `AsyncBoundary` + `EmptyState` / `ErrorState` / `Skeleton`
  - **执行模式**：串行
  - **前置依赖**：Task 2.1
  - **目录权限**：允许写入 `web/monitor-ui/src/components/patterns/async-boundary.tsx`、`patterns/empty-state.tsx`、`patterns/error-state.tsx`、`patterns/skeleton.tsx`、`ui/states.tsx`（`@deprecated`）、`async-boundary.test.js`（新增）；严格只读 `src/routes/**`。
  - **改造要点**：
    - 四态：`loading`（骨架，形状由 `skeleton` prop 指定）/`error`（`ErrorState` + 重试）/`empty`（`EmptyState` + 可选 action）/`ready`。
    - 禁止 `EmptyState("加载中")` 冒充骨架（`08 §5.2`）；`ui/states.tsx` 降为 internal（`EmptyRegion` 等），页面不得 import。
  - **硬性验收标准**：
    - `bun run test:unit` 绿（四态切换、retry 触发 refetch、skeleton 形状）。
    - `grep -rn "EmptyState("加载中")\|EmptyState("加载中" src | wc -l` = 0。
    - `grep -rn "components/ui/states" src/routes | wc -l` = 0。

- [x] [Task 2.8] `notify()` 唯一 toast
  - **执行模式**：串行
  - **前置依赖**：Task 1.39
  - **目录权限**：允许写入 `web/monitor-ui/src/components/patterns/notify.ts`、`ui/sonner.tsx`、`notify.test.js`（新增）；严格只读 `src/routes/**`（迁移在页面批次）。
  - **改造要点**：
    - `notify.success/error/info` 统一入口，内部用 sonner；`ui/sonner.tsx` 只做 Toaster 挂载。
    - 页面直接 `import { toast }` 的 10~11 处迁移放到各页面批次（`grep` 门禁在 `2.24` 打开）。
  - **硬性验收标准**：
    - `bun run test:unit` 绿（success/error 调用）。
    - `grep -rn 'from "sonner"' src --include=*.tsx | grep -v "ui/sonner.tsx" | wc -l` ≤ 1（只允许 `ui/sonner.tsx`）。

- [x] [Task 2.9] `lib/format.ts` 唯一格式化入口
  - **执行模式**：串行
  - **前置依赖**：Task 1.41
  - **目录权限**：允许写入 `web/monitor-ui/src/lib/format.ts`（新增）、`format.test.js`（新增）、`web/monitor-ui/src/lib/FORMAT_MIGRATION.md`（新增迁移表）；严格只读 `lib/monitor.ts`、`lib/sessionSteps.ts`、`routes/system/format.tsx`（三个旧实现保留到页面迁移完成，删除在 `2.24`）。
  - **改造要点**：
    - 37 个唯一 `format*` 收敛为：`formatNumber`、`formatPercent`、`formatDuration`、`formatBytes`、`formatTokens`、`formatDateTime`、`formatRelative`、`formatCurrency`（若需要）；空值语义**逐页迁移**，不全局替换（`06 §3.3`）。
    - `FORMAT_MIGRATION.md` 列出每个旧函数 → 新函数 → 空值语义（`0` / `—` / `-`）→ 迁移到哪个页面批次。
    - 旧三个文件加 `@deprecated`，不删。
  - **硬性验收标准**：
    - `bun run test:unit` 绿（8 个函数 + 空值语义矩阵）。
    - `grep -c "^export function format" web/monitor-ui/src/lib/format.ts` ≤ 8。
    - `FORMAT_MIGRATION.md` 行数 ≥ 37。

- [x] [Task 2.10] `useUrlFilters`（nuqs）唯一 URL 状态
  - **执行模式**：串行
  - **前置依赖**：Task 1.41
  - **目录权限**：允许写入 `web/monitor-ui/src/lib/url/useUrlFilters.ts`（新增）、`lib/url/index.ts`（新增）、`patterns/url-state.ts`（适配）、`lib/monitor.ts`（给 `setOrDeleteParam` 加 `@deprecated`）、`web/monitor-ui/biome.jsonc`（禁止新增 import）、测试；严格只读 `src/routes/**`（页面迁移在批次内）。
  - **改造要点**：
    - `useUrlFilters(schema)`：基于 nuqs，支持 string/number/string[]/enum、默认值、`clearAll`、`activeCount`；滚动/替换策略统一。
    - **不删除** `setOrDeleteParam`（19 个文件在用，删了 Phase 2 无法独立编译）：加 `@deprecated` + lint 规则禁止新增使用；调用点由各页面批次迁移，包装函数在 `Task 3.66` 删除。
  - **硬性验收标准**：
    - `bun run typecheck && bun run lint` **绿**（不允许以"预期红"交付）；`grep -rn "setOrDeleteParam" src | wc -l` ≥ 19（存量仍在，但 lint 禁止新增）。
    - `bun run test:unit` 绿（hook 单测：默认值、数组、clearAll、刷新还原）。
    - `grep -c "@deprecated" web/monitor-ui/src/lib/monitor.ts` ≥ 1，且 lint 对新增使用报错（手工验证一次，PR 附）。

- [x] [Task 2.11] 全局 ErrorBoundary（i18n + 重试 + 返回）
  - **执行模式**：串行
  - **前置依赖**：Task 2.8
  - **目录权限**：允许写入 `web/monitor-ui/src/App.tsx`、`web/monitor-ui/src/components/MonitorErrorBoundary.tsx`（新增）、`locales/zh-CN/common.ts`、`locales/en/common.ts`；严格只读 `src/routes/**`。
  - **改造要点**：
    - 替换 `App.tsx` 里硬编码英文的 fallback（`08 §5.4`）：中文文案 + "重试" + "返回上一页"；`console.error` 保留，可选上报钩子。
    - 不吞错误：重试调用 `window.location.reload()` 前先 `reset()`，避免死循环。
  - **硬性验收标准**：
    - `grep -rn "Unable to render this page" src | wc -l` = 0。
    - `bun run test:unit` 绿（触发子组件抛错 → 渲染中文 fallback + 两个按钮）。
    - `bun run typecheck && bun run lint` 绿。

- [x] [Task 2.12] `queryKeys` 工厂 + WS 按资源 key 失效
  - **执行模式**：串行
  - **前置依赖**：Task 1.41
  - **目录权限**：允许写入 `web/monitor-ui/src/lib/queryKeys.ts`（新增）、`lib/realtime.ts`、`lib/queryKeys.test.js`（新增）；严格只读 `src/routes/**`（页面改用 key 在批次内）。
  - **改造要点**：
    - `queryKeys.traces.list(filters)` / `.detail(id)` / `sessions.*` / `models.*` / `channels.*` / `findings.*` / `overview.*`；key 的过滤字段必须与后端参数一一对应。
    - WS 事件按资源精确失效（不再用 `REALTIME_SNAPSHOT_ROOTS` 根前缀白名单）；详情 key 单独订阅，解决"详情永不刷新"（`06 §3.3`）。
  - **硬性验收标准**：
    - `bun run test:unit` 绿（key 结构稳定、失效命中的 key 集合）。
    - `grep -rn "REALTIME_SNAPSHOT_ROOTS" src | wc -l` = 0。
    - `bunx playwright test tests/live.spec.js` 绿（WS 到达后列表刷新、详情刷新）。

- [x] [Task 2.13] `queryClient` 默认策略（重试、staleTime、错误边界）
  - **执行模式**：串行
  - **前置依赖**：Task 2.12
  - **目录权限**：允许写入 `web/monitor-ui/src/lib/queryClient.ts`、`queryClient.test.js`（新增）；严格只读 `src/lib/useJSON.ts`。
  - **改造要点**：
    - 查询默认 `retry: (failureCount, error) => error.status >= 500 && failureCount < 2`（4xx 不重试）；`staleTime` 按域：实时页 0、列表 10s、详情 30s、静态 5min。
    - 全局 `onError` 不弹重复 toast；由 `AsyncBoundary`/`notify` 决定展示。
    - 不改 `useJSON` 的调用签名（页面零改动）。
  - **硬性验收标准**：
    - `bun run test:unit` 绿（4xx 不重试、5xx 重试 2 次、staleTime 分域）。
    - `grep -n "retry: false" src/lib/useJSON.ts` 不再是唯一策略（PR 附）。
    - `bun run typecheck && bun run lint` 绿。

### 5.2 实体层：跨批次共享组件（`2.14`~`2.15`）

> **为什么要先做**：`RequestList`（4 个页面用）、`BreakdownList`（4 个）、`SessionStepsPanel`（2 个）、`CredentialMasks`（2 个）是并行批次最容易互相覆盖的文件（`08 §3.2`）。先把它们冻结成 `entities/**` 的稳定 API，Phase 3 各批次只消费、不修改。

- [x] [Task 2.14] `entities/trace/TraceRow` + `entities/session/SessionRow`
  - **执行模式**：串行
  - **前置依赖**：Task 2.3、Task 2.6、Task 2.9
  - **目录权限**：允许写入 `web/monitor-ui/src/entities/trace/TraceRow.tsx`（新增）、`entities/session/SessionRow.tsx`（新增）、`components/monitor/RequestList.tsx`（改为 re-export shim + `@deprecated`）、`components/monitor/SessionList.tsx`（同上）、`entities/*/*.test.js`（新增）；严格只读 `src/routes/**`。
  - **改造要点**：
    - `TraceRow` 只接收数据 + `onOpen`，不自己取数、不自己写 URL；桌面 7 列（时间/模型+状态/会话/延迟+TTFT/Token/路由/操作），移动 2 行 ≤120px。
    - `SessionRow` 同理；两者内部用 `Badge`/`format`，不再各自实现格式化。
    - 旧 `RequestList`/`SessionList` 保留为 shim（防 4 个页面同时编译失败），删除在 `2.24` 之后由批次收尾。
  - **硬性验收标准**：
    - `bun run test:unit` 绿（桌面列序、移动 2 行、行点击/键盘、空会话不显示"查看会话"）。
    - `grep -rn "fetch\|useJSON\|useSearchParams" src/entities/trace/TraceRow.tsx src/entities/session/SessionRow.tsx | wc -l` = 0（纯展示）。
    - `bun run typecheck && bun run lint` 绿。

- [x] [Task 2.15] `entities/breakdown/BreakdownTable` + `entities/session/StepsPanel` + `entities/mask/CredentialMaskTable`
  - **执行模式**：串行
  - **前置依赖**：Task 2.14
  - **目录权限**：允许写入 `web/monitor-ui/src/entities/breakdown/BreakdownTable.tsx`、`entities/session/StepsPanel.tsx`、`entities/mask/CredentialMaskTable.tsx`（均新增）、`components/monitor/BreakdownList.tsx`、`SessionStepsPanel.tsx`、`CredentialMasks.tsx`（改为 shim + `@deprecated`）、对应测试；严格只读 `src/routes/**`。
  - **改造要点**：
    - 三个组件都**不含查询**：数据由页面传入；`StepsPanel` 只负责渲染 step/turn 元数据（数字段与内容段分离由 `Task 3.11` 消费）。
    - `CredentialMaskTable` 默认打码（`Task 3.34` 的 reveal 逻辑通过 props 注入，不在本任务实现）。
    - 旧文件保留 shim 一个 release；`grep` 引用清零后由各批次删除自己的 import。
  - **硬性验收标准**：
    - `bun run test:unit` 绿（三组件各自渲染 + 空态）。
    - `grep -rn "useJSON\|fetch(" src/entities/{breakdown,session,mask} | wc -l` = 0。
    - `bun run typecheck && bun run lint` 绿。

### 5.3 壳层与旧视图层删除（`2.16`~`2.19`）

- [x] [Task 2.16] 导航壳：11 项 → 5 组
  - **执行模式**：串行
  - **前置依赖**：Task 2.13
  - **目录权限**：允许写入 `web/monitor-ui/src/components/PrimaryNav.tsx`、`web/monitor-ui/src/lib/nav.ts`、`web/monitor-ui/src/App.tsx`（redirects）、`nav.test.js`（新增）；严格只读 `src/routes/**`。
  - **改造要点**：
    - 5 组：Overview / Traces（Requests·Sessions·Projects）/ Quality / Configure（Channels·Models·Routing·Plugins）/ System；`/live`、`/about`、`/upstreams` 保留 URL 但重定向或折叠（页面本身在批次内处理）。
    - 旧 11 项路径全部保留可访问（重定向 301 或同一页面），外部书签不断（`07 §2.3` 契约只增不减）。
    - 移动端抽屉导航 + 当前组高亮；不做二级 hover 菜单。
  - **硬性验收标准**：
    - `bun run test:unit` 绿（5 组渲染、每个旧路径有 redirect 映射）。
    - `bunx playwright test tests/route-smoke.spec.js` 绿（8 条路由仍可达）。
    - 桌面 + 移动导航截图（PR 附），组数 = 5。

- [x] [Task 2.17] 页面切换机制（feature flag + 旧页保留）
  - **执行模式**：串行
  - **前置依赖**：Task 2.16
  - **目录权限**：允许写入 `web/monitor-ui/src/app/featureFlags.ts`（新增）、`src/App.tsx`（路由切换）、`src/app/featureFlags.test.js`（新增）；严格只读 `src/routes/**`（新页面在批次内创建）。
  - **改造要点**：
    - flag 由 `?ui=next|legacy` + localStorage 双通道决定（URL 优先），默认 `legacy`，页面批次合并后逐个翻默认值。
    - 同一路由两套组件并存：`element={flag ? <NewPage/> : <LegacyPage/>}`；旧页面保留一个 release（`07 §5.8` 回滚）。
    - 不引入配置中心/远程开关；flag 列表集中在一个文件，过期即删。
  - **硬性验收标准**：
    - `bun run test:unit` 绿（URL 优先级、localStorage 回退、默认 legacy）。
    - `bunx playwright test tests/route-smoke.spec.js` 绿（两种 flag 下 8 条路由都 200）。
    - `grep -c "ui=next" src/app/featureFlags.ts` ≥ 1。

- [x] [Task 2.18] 时间线投影去 `ParsedData`
  - **执行模式**：串行
  - **前置依赖**：Task 1.14
  - **目录权限**：允许写入 `internal/monitor/server_timeline.go`、`internal/monitor/server_timeline_test.go`、`internal/audit/projection_timeline.go`（新增，若需要共享投影）；严格只读 `internal/monitor/parser.go`（删除在 `2.19`）。
  - **改造要点**：
    - 6 个 `*ParsedData` 函数改吃 XIR/observe 投影（`pkg/xir` + `pkg/observe`），事件顺序与当前输出一致；时间线 JSON 字段不变（golden 守护）。
    - 只替换数据来源，不改前端契约；这是删除 `parser.go` 的前置。
  - **硬性验收标准**：
    - `go test ./internal/monitor -run TestTimeline -count=1` 绿。
    - `go test ./internal/monitor -run TestAPIGolden -count=1` 绿。
    - `grep -c "ParsedData" internal/monitor/server_timeline.go` = 0。

- [x] [Task 2.19] 删除 `internal/monitor/parser.go`（1,681 行视图层）
  - **执行模式**：串行
  - **前置依赖**：Task 2.18、Task 1.14
  - **目录权限**：允许删除 `internal/monitor/parser.go` 及其 `_test.go`（`parser_test.go`、`parser_large_frame_test.go`、`parser_reasoning_spelling_test.go`）、修改 `internal/monitor/server.go`（两处 `ParseLogFile` 调用改走 `app/query`）；严格只读 `pkg/llm/**`、`pkg/observe/**`。
  - **改造要点**：
    - 详情与 raw 两处解析改走 `TraceDetailDTO`（`Task 1.14`/`1.15`）；`monitor` 不再保留独立视图模型。
    - 删除前把仍被复用的纯函数（如 `humanizeKind`）移到 `app/query` 或直接内联；不保留"兼容副本"。
    - 这一步完成后 `06 §1.4-1` 的"3 解析器 + 1 视图层"降到 3 个语义模型（llm/observe/xir），无第二视图层。
  - **硬性验收标准**：
    - `ls internal/monitor/parser.go 2>/dev/null | wc -l` = 0。
    - `grep -rn "ParseLogFile\|ParsedData" internal --include=*.go | grep -v _test | wc -l` = 0。
    - `go test ./internal/monitor -count=1` 绿；`go test ./internal/monitor -run TestAPIGolden -count=1` 绿。

### 5.4 会话读模型收口（`2.20`）

- [x] [Task 2.20] `sessionsteps` / `sessionanalysis` / `trajectory` 收敛到同一 timeline 读模型
  - **执行模式**：串行
  - **前置依赖**：Task 2.19、Task 0.49（决策门结论）
  - **目录权限**：允许写入 `internal/app/query/session_timeline.go`（新增）、`internal/sessionsteps/build.go`（改为调用方）、`internal/sessionanalysis/*.go`（≤2）、`internal/trajectory/build.go`（只读 timeline 输入）；严格只读 `internal/trajectory/atif*` 的导出格式（ATIF schema 不变）。
  - **改造要点**：
    - 三套读模型共用 `app/query` 的 timeline：命中 `session_timeline` 读库，未命中同步构建一次并落库（懒构建，一次会话 ≤100 cassette，复用 4s/4 worker 预算）。
    - **条件分支**：若 `0.49` 结论为 `SKIP`（不建表），则不查库——改为进程内 30s 缓存 + 同一 DTO；"第二次请求不再解析"的验收保持不变（命中缓存）。
    - `builder_version` 参与缓存键与冲突更新；`truncated` 长会话回退按需解析（等于今天的行为，不是新故障）。
    - ATIF 导出格式**不变**（外部契约）；只换输入来源。
  - **硬性验收标准**：
    - `go test ./internal/sessionsteps ./internal/sessionanalysis ./internal/trajectory ./internal/app/query -count=1` 绿。
    - `go test ./internal/trajectory -run TestATIFGolden -count=1` 绿（导出字节不变）。
    - 同一会话第二次请求 `steps` 不再解析（注入计数器断言 =0）；`task bench:monitor` 中 steps 内容段 p95 <800ms（PR 附）。

### 5.5 旧实现清理（`2.21`~`2.24`）

- [x] [Task 2.21] 删除 22 份 `PANEL_HEAD`、`Surface`、`ui/states`
  - **执行模式**：串行
  - **前置依赖**：Task 2.1、Task 2.7
  - **目录权限**：允许写入 `web/monitor-ui/src/routes/**`（仅替换 `PANEL_HEAD`/`PANEL_BODY` 为 `<Panel>`）、`components/patterns/surface.ts`（删除 `Surface` 导出）、`components/ui/surface.tsx`（删除）、`components/ui/states.tsx`（删除或降 internal）、`components/patterns/display.tsx`（若引用 `states`）；严格只读 `components/patterns/panel.tsx`、`entities/**`。
  - **改造要点**（机械批改，适用 §0.1 例外）：
    - 机械替换：每处 `const PANEL_HEAD = "..."` + `div` 用法改成 `<Panel title=... actions=...>`；不改页面逻辑，不改数据请求。
    - `EmptyRegion/LoadingRegion/ErrorRegion` 的能力已被 `AsyncBoundary` 覆盖，删除文件；`PageLoadingMask` 保留为全局兜底（`08 §5.2`）。
    - 替换后页面的 DOM 结构可能变化，必须用 smoke 断言无回归。
  - **硬性验收标准**：
    - `grep -rn "PANEL_HEAD\|PANEL_BODY\|SECTION_TITLE" web/monitor-ui/src | wc -l` = 0。
    - `grep -rn "ui/surface\|ui/states" web/monitor-ui/src | wc -l` = 0。
    - `bun run typecheck && bun run lint && bunx playwright test tests/route-smoke.spec.js` 全绿。

- [x] [Task 2.22] 任意 z-index 清零（29 处 → token）
  - **执行模式**：串行
  - **前置依赖**：Task 2.5、Task 2.21
  - **目录权限**：允许写入 `web/monitor-ui/src/**`（仅 `z-[...]` 与 `zIndex` 替换）；严格只读 `styles/tokens.css`。
  - **改造要点**（机械批改，适用 §0.1 例外）：
    - 13 种值映射到 `--z-sticky/subnav/dropdown/overlay/modal/loading/toast/debug`；不在 token 表里的层级（如 1200）先确认用途，再归入 `--z-debug`。
    - 内联 `style={{zIndex}}` 只在图表/时间线动态几何处允许，且必须注释理由。
  - **硬性验收标准**：
    - `grep -rn "z-\[" web/monitor-ui/src | wc -l` = 0。
    - `grep -rn "zIndex" web/monitor-ui/src --include=*.tsx | wc -l` ≤ 3 且每处有注释。
    - `task lint:ui-tokens` 绿。

- [x] [Task 2.23] 任意圆角/字号/控件高度清零
  - **执行模式**：串行
  - **前置依赖**：Task 2.22
  - **目录权限**：允许写入 `web/monitor-ui/src/**`（仅 `rounded-[...]`/`text-[...]`/控件高度类替换）；严格只读 `styles/tokens.css`。
  - **改造要点**（机械批改，适用 §0.1 例外）：
    - `rounded-[2/3/5/9/10/18px]` → `--radius-xs/sm/md/lg`；`text-[8.5~11.5px]` → `--text-caption`（12px 下限）；控件高度 26/27/34/52 → `--control-sm/md/lg`。
    - XIR 图已下线（`0.22`），图表轴字号统一 12px（`charts-impl.tsx:108/113` 的 11 → 12）。
  - **硬性验收标准**：
    - `grep -rn "rounded-\[\|text-\[" web/monitor-ui/src | wc -l` ≤ 20（`tracking-[...]`/`leading-[...]` 合理微调不计）。
    - `grep -rn "fontSize: 11" web/monitor-ui/src/components/patterns/charts-impl.tsx | wc -l` = 0。
    - `task lint:ui-tokens` 绿；`bun run build` 绿。

- [x] [Task 2.24] UI-S3 收尾：旧 shim 删除 + 门禁打开
  - **执行模式**：串行
  - **前置依赖**：Task 2.21 ~ `2.23`
  - **目录权限**：允许删除 `components/monitor/{RequestList,SessionList,BreakdownList,SessionStepsPanel,CredentialMasks}.tsx`（若引用已清零）、`components/ui/{surface,states}.tsx`、`patterns/{badges,confirm-dialog}.tsx`（转发层）、`common/ChartsImpl.tsx`（同步改 smoke 正则与 `charts.tsx`）；严格只读 `entities/**`、`src/routes/**`。
  - **改造要点**：
    - 每个删除先 `grep` 证明引用 0；`ChartsImpl` 垫片删除必须同步改 smoke 正则（`08` 特别提示）。
    - 打开四条门禁：禁止 `toast(` 直接调用、禁止页面 import `ui/table`、禁止直接 `fetch(`（必须走 `lib/api.ts`）、禁止新增 `setOrDeleteParam(`（存量由页面批次迁走，包装在 `Task 3.66` 删除）。
    - `markdown-block` 不删（`display.tsx:385` 仍 lazy import）。
  - **硬性验收标准**：
    - 上述文件 `ls` 不存在且 `grep` 引用 = 0。
    - 三条 grep 门禁 = 0：`grep -rn 'from "sonner"' src/routes | wc -l`、`grep -rn "ui/table" src/routes | wc -l`、`grep -rn "fetch(" src/routes src/components | wc -l`。
    - `task ui:test` 全绿（typecheck + lint + unit + smoke），`bun run build` 绿。

### 5.6 Phase 2 退出标准

- [ ] 每类组件只有 1 个公开入口：`Panel`、`Stat`、`DataTable`、`FilterBar`、`Dialog/Sheet/useConfirm`、`Badge`、`AsyncBoundary`、`notify`、`format`、`useUrlFilters`、`queryKeys`。（除 `format` 外均单入口；`lib/format.ts` 是规范层，`lib/monitor.ts` 为待迁移旧层，`routes/system/format.tsx` 是系统页固定小数显示层，尚未收敛。）
- [x] 22 份 `PANEL_HEAD` 清零；`ui/surface`/`ui/states` 删除；`InlineTag`/`MetricTile`/`Surface` 只剩兼容转发且标 `@deprecated`。（复核：PANEL_HEAD = 0；两文件不存在；`InlineTag` 仅 `components/patterns/badges.tsx` 导出。）
- [x] 导航 5 组；页面 flag：旧页已在 Task 3.8 删除，`?ui=` 仍被解析但两侧渲染同一组件（开关待随下一轮清理移除）。
- [x] `monitor/parser.go` 删除；三套会话读模型收敛到 `app/query` timeline。（复核：`internal/monitor/parser.go` 不存在；`internal/app/query/session_timeline.go` 在。）
- [x] `task ui:test` 全绿；`task check:quick` 全绿；`task test:contract` 8 组绿。
- [x] 07 §5.6 的"可复现"前提仍在：`task ui:measure` 能产出基线 JSON。（复核：八条核心路由 × 两视口 21.2s 通过，写入 `tools/ui_measure/out/latest.json`；顺带修掉 system 页长路径不换行导致的 1858px 横向溢出。）

---

## 6. Phase 3：并行批次（`[并行 Batch X]`）

### 6.0 并行总则（每个 Batch 都适用）

1. **开工条件**：Phase 2 退出标准全部满足，且 `git tag freeze-batch-<X>` 已打；底座未冻结不开工。
2. **全局冻结（即每个并行任务的公共"严格只读边界"）**：`internal/transport/**`、`internal/app/query/**`、`internal/platform/**`、`internal/infra/**`、`internal/store/**`（除 Batch J）、`ent/**`、`ent/postgres-migrations/**`、`pkg/**`、`web/monitor-ui/src/shared/**`、`src/entities/**`、`src/app/**`、`src/styles/**`、`package.json`、`bun.lock`、`Taskfile.yml`、`.github/**`、`docs/audit/09_task_checklist.md`。
   本项目没有 `src/core/**`；其等价物就是上面这些：`internal/**`（后端公共类型与实现）、`src/shared/**` + `src/entities/**` + `src/app/**`（前端公共层）、`ent/postgres-migrations/**`（DB Schema）、`docs/audit/09_task_checklist.md`（任务清单）。**并行任务一律不得修改它们**，任务行内只写本任务的增量禁令。
3. **批次隔离**：只写本批次 `features/<domain>/**` 与本批次名下列出的旧文件；**不得**修改其他批次的 `features/*`、`routes/*`。
4. **共享件只读**：`entities/**` 由 Phase 2 冻结；需要新能力时提"依赖补齐"任务，不自行修改。
5. **完成定义**：`硬性验收标准` 全绿 + 桌面/移动截图 + 页面 flag 可回滚 + i18n 键齐全（新页面禁止硬编码中文）。
6. **尺寸口径**：`task ui:measure` 的 fixture 数据集（固定 seed，`Task 0.15`）；07 §5.6 的高度目标只在同数据集下比较，生产数据更多时按行数换算。

### 6.1 Batch A — Trace 详情（`3.1`~`3.8`）

**允许写入**：`web/monitor-ui/src/features/traces/**`（新增）、`web/monitor-ui/src/routes/TraceDetailPage.tsx`、`components/monitor/{TraceConversation,ProtocolTree,ToolSchemaForm,TraceResources,ResourceTree,StepsStatsTable,RoutingFailureTimeline,TrajectoryTimeline,TrajectoryLedger}.tsx`。
**严格只读边界**：§6.0 全局冻结清单 + `src/features/{sessions,traffic,overview,channels,models,routing,quality,system}/**` + 其余全部 `src/routes/**` + `components/monitor/{SessionTrajectory,ChannelRoutingPanels,PluginDetailDrawer,DetectorPluginDrawer,DetectorPluginSwitch,DetectorSandboxDialog,DetectorStatsSection,DetectorPluginConflictDialog,BreakdownList,RequestList,SessionList,SessionStepsPanel,CredentialMasks}.tsx`。

- [x] [Task 3.1] Trace 详情页壳 + 4 主 tab 骨架
  - **执行模式**：并行 Batch A
  - **前置依赖**：Task 2.17、Task 1.15
  - **目录权限**：允许写入 `web/monitor-ui/src/features/traces/TraceDetailPage.tsx`（新增）、`features/traces/tabs/{Conversation,Timeline,Usage,Raw}.tsx`（新增）、`routes/TraceDetailPage.tsx`（改为 re-export 壳）；严格只读：Batch A 只读边界 + 本批其他任务目录。
  - **改造要点**：
    - 9 tab → 4 主 tab：Conversation / Timeline / Usage / Raw；Protocol 并入 Raw 的视图切换，Request info 并入摘要，Tools/Resources/Audit 折叠进 Conversation 的次级区。
    - 路由级 code split：每个 tab 一个懒加载 chunk；切 tab 不重取 header（query key 分 tab）。
    - `?ui=next` 时渲染新页；旧页保留（`2.17`）。
  - **硬性验收标准**：
    - `grep -c 'value: "' web/monitor-ui/src/features/traces/TraceDetailPage.tsx` = 4（tab 定义恰 4 个）。
    - `cd web/monitor-ui && bun run typecheck && bun run lint` 绿。
    - `bunx playwright test tests/route-smoke.spec.js` 绿；`task ui:measure` 中该页 tab 数 = 4。

- [x] [Task 3.2] 摘要条 2 行 + 单主操作
  - **执行模式**：并行 Batch A
  - **前置依赖**：Task 3.1
  - **目录权限**：允许写入 `features/traces/TraceSummary.tsx`（新增）、`features/traces/TraceActions.tsx`（新增）；严格只读：Batch A 只读边界。
  - **改造要点**：
    - 第一行：时间 · 会话（可点）· 延迟 · TTFT · 路由；第二行：token 4 个（输入/输出/缓存/总计），删掉可推算的"缓存命中率"或改 tooltip。
    - 主操作只留 1 个"重新分析"；下载/修复统计/返回会话进 `⋯` 菜单；"修复统计"前端移除入口（API 保留到 `3.47`）。
    - `truncated` 时展示 `Task 0.45` 的摘要提示 + 下载链接。
  - **硬性验收标准**：
    - 摘要区 `variant="primary"` 出现次数 = 1（PR 附 grep）。
    - `bunx playwright test tests/route-smoke.spec.js` 绿；移动截图首屏无横向滚动。
    - `grep -rn "repair-usage\|reparse" features/traces | wc -l` = 0。

- [x] [Task 3.3] 对话 tab（主视图，懒加载 + 折叠区）
  - **执行模式**：并行 Batch A
  - **前置依赖**：Task 3.2
  - **目录权限**：允许写入 `features/traces/tabs/Conversation.tsx`（新增）、`features/traces/TraceConversation.tsx`、`features/traces/ToolSchemaForm.tsx`（从 `components/monitor` 移入并拆分）；严格只读：Batch A 只读边界 + `src/entities/**`。
  - **改造要点**：
    - 消息/工具调用/代码块/错误分区；工具/资源/审计进入可折叠次级区（默认折叠，不抢主视线）。
    - 长对话虚拟化或分批渲染（100 step 不卡）；不一次性渲染全部 DOM。
    - 删除旧"工具调用"独立 tab 的残留引用。
  - **硬性验收标准**：
    - `bun run typecheck && bun run lint` 绿；`bunx playwright test tests/trace-steps.spec.js` 绿。
    - 100 step fixture 下无长任务堆积：`task ui:measure` 记录该页 Long Task 数（PR 附）。
    - `grep -rn 'from "@/components/monitor/TraceConversation"' src | wc -l` = 0。

- [x] [Task 3.4] 时间线 tab（读 timeline 读模型）
  - **执行模式**：并行 Batch A
  - **前置依赖**：Task 3.3、Task 2.18
  - **目录权限**：允许写入 `features/traces/tabs/Timeline.tsx`（新增）、`features/traces/TrajectoryTimeline.tsx`、`features/traces/TrajectoryLedger.tsx`（移入）；严格只读：Batch A 只读边界。
  - **改造要点**：
    - 时间线数据来自 `app/query` 的 timeline（不再现场解析）；100 step 用紧凑行 + 按 turn 分组，支持折叠。
    - 与 Usage tab 共用同一 query（`queryKeys.traces.timeline(id)`），切 tab 不重取。
  - **硬性验收标准**：
    - `bunx playwright test tests/trace-steps.spec.js tests/route-smoke.spec.js` 绿。
    - 切到 Timeline 时无新的 `/steps` 请求（Playwright 拦截计数断言）。
    - 移动截图：时间线首屏可见 ≥2 个 turn。

- [x] [Task 3.5] 用量 tab + 原始 tab（流式 + 超限提示）
  - **执行模式**：并行 Batch A
  - **前置依赖**：Task 3.4
  - **目录权限**：允许写入 `features/traces/tabs/Usage.tsx`、`features/traces/tabs/Raw.tsx`（新增）、`features/traces/ProtocolTree.tsx`（移入）；严格只读：Batch A 只读边界。
  - **改造要点**：
    - Usage：token/成本/缓存/耗时明细，复用 `entities` 展示原语；空数据用 `—` 不用 `0`。
    - Raw：`<pre>` + 搜索 + 下载；超过上限时显示 `truncated` 提示与下载按钮，不做整页 fetch。
    - Protocol 视图作为 Raw 的 toggle（不单独占 tab）。
  - **硬性验收标准**：
    - `bunx playwright test tests/route-smoke.spec.js` 绿；`curl -sI .../raw` 为流式（PR 附）。
    - 20 MiB cassette fixture 下页面不 OOM、不卡死（PR 附截图）。
    - `grep -rn "EmptyState("加载中")" features/traces | wc -l` = 0。

- [x] [Task 3.6] 工具/资源/审计折叠区
  - **执行模式**：并行 Batch A
  - **前置依赖**：Task 3.3
  - **目录权限**：允许写入 `features/traces/TraceResources.tsx`、`features/traces/ResourceTree.tsx`、`features/traces/StepsStatsTable.tsx`（移入）、`features/traces/AuditFold.tsx`（新增）；严格只读：Batch A 只读边界 + `src/entities/mask/**`。
  - **改造要点**：
    - 资源树接虚拟滚动；审计区定义为"findings + 遮蔽事件"（不再混入 XIR 调试数据）；`GET /api/traces/{id}/xir` 保持 API-only（前端不调用）。
    - 三个区块默认折叠，展开才请求（懒加载）。
  - **硬性验收标准**：
    - `bunx playwright test tests/route-smoke.spec.js` 绿；展开前后请求数差异符合预期（PR 附）。
    - `grep -rn "/xir" web/monitor-ui/src/features/traces | wc -l` = 0。
    - 1,000 节点资源树滚动不卡（`task ui:measure` 记录）。

- [x] [Task 3.7] 移动端 4 tab 全可见 + 触控 + 三态
  - **执行模式**：并行 Batch A
  - **前置依赖**：Task 3.1 ~ Task 3.6
  - **目录权限**：允许写入 `features/traces/**`（响应式与状态）；严格只读：Batch A 只读边界。
  - **改造要点**：
    - 移动端 tab 固定 4 个一行，无横向滚动；摘要折叠为 2 行；触控目标 ≥44（视觉 32 + 透明扩展）。
    - 三态：骨架（对话 3 行、tab 内容 3 行）、错误 `ErrorState` + 重试、空态（无 observation 时给"重新分析"）。
  - **硬性验收标准**：
    - `task ui:measure`：移动端 `tabsVisible === 4`、`overflowTabs === 0`、该页 `touchTargetsUnder44` = 0。
    - `bunx playwright test tests/route-smoke.spec.js` 绿（无横向溢出）。
    - 三态截图各一张（桌面/移动成对，PR 附）。

- [x] [Task 3.8] 旧 tab 组件退役 + flag 默认翻新
  - **执行模式**：并行 Batch A
  - **前置依赖**：Task 3.7
  - **目录权限**：允许删除 `components/monitor/{TraceConversation,ProtocolTree,ToolSchemaForm,TraceResources,ResourceTree,StepsStatsTable,TrajectoryTimeline,TrajectoryLedger}.tsx`（引用已清 0；`RoutingFailureTimeline` 归 Batch K 的 `3.46`，本任务不碰）；允许写入 `src/app/featureFlags.ts`（**仅** traceDetail 一项默认 next）；严格只读：Batch A 只读边界。
  - **改造要点**：
    - 删除前 `grep` 证明引用 0；`RoutingFailureTimeline` 仍被 `UpstreamDetailPage` 引用，归 Batch K（`3.46`）删除，本任务不动它。
    - flag 只改 `traceDetail` 一项；旧页面组件仍保留（物理删除在 release 后）。
  - **硬性验收标准**：
    - 名单内文件 `ls` 不存在，且 `grep -rn "monitor/TraceConversation\|monitor/ProtocolTree\|monitor/ToolSchemaForm\|monitor/TraceResources\|monitor/ResourceTree\|monitor/StepsStatsTable\|monitor/TrajectoryTimeline\|monitor/TrajectoryLedger" src | wc -l` = 0。
    - `bunx playwright test tests/route-smoke.spec.js tests/trace-steps.spec.js` 绿。
    - `grep -n "traceDetail" src/app/featureFlags.ts` 显示默认 `next`。

### 6.2 Batch B — Session 详情（`3.9`~`3.12`）

**允许写入**：`web/monitor-ui/src/features/sessions/**`（新增）、`web/monitor-ui/src/routes/SessionDetailPage.tsx`、`components/monitor/SessionTrajectory.tsx`。
**严格只读边界**：§6.0 全局冻结清单 + `src/features/**`（非 sessions）+ `src/routes/**`（非 SessionDetailPage）+ `components/monitor/**`（非 SessionTrajectory）。

- [x] [Task 3.9] Session 详情壳 + 3 tab + H1 改为 session ID
  - **执行模式**：并行 Batch B
  - **前置依赖**：Task 2.17、Task 2.20
  - **目录权限**：允许写入 `features/sessions/SessionDetailPage.tsx`、`features/sessions/tabs/{Timeline,Usage,Traces}.tsx`（新增）、`routes/SessionDetailPage.tsx`（壳）；严格只读：Batch B 只读边界。
  - **改造要点**：
    - 7 tab → 3 tab（Timeline / Usage / Traces）；审计/性能并入 Timeline 的错误标注，分析任务进 `⋯` 或 System。
    - H1 改为 session ID；模型/端点作为 chip 行，删掉独立"模型与端点"面板。
  - **硬性验收标准**：
    - `task ui:measure`：该页 tab 数 = 3；H1 匹配 fixture 的 `ui-session-*`（PR 附）。
    - `bun run typecheck && bun run lint` 绿；`bunx playwright test tests/route-smoke.spec.js` 绿。
    - 桌面 <1,800px、移动 <2,500px（同数据集；PR 附 `ui:measure` JSON）。

- [x] [Task 3.10] 健康度合并 + 请求序列分页
  - **执行模式**：并行 Batch B
  - **前置依赖**：Task 3.9
  - **目录权限**：允许写入 `features/sessions/SessionHeader.tsx`（新增）、`features/sessions/SessionTraces.tsx`（新增）；严格只读：Batch B 只读边界 + `src/entities/session/**`（只消费）。
  - **改造要点**：
    - "会话健康度"4 卡片合并为标题下一行（9 请求 · 88.9% · 1 失败 · 1.3K token）；删掉独立面板。
    - 请求序列用 `entities/session/SessionRow` + 分页/虚拟滚动（移动每行 ≤120px）。
  - **硬性验收标准**：
    - `task ui:measure`：移动端首屏内容（时间线）`y < 1,000`。
    - 9 请求桌面 <1,800px（同数据集）。
    - 健康度独立面板删除：`grep -rn "SessionHealth" src/features/sessions | wc -l` = 0。

- [x] [Task 3.11] Timeline / Usage tab（timeline 读模型）
  - **执行模式**：并行 Batch B
  - **前置依赖**：Task 3.10
  - **目录权限**：允许写入 `features/sessions/tabs/Timeline.tsx`、`features/sessions/tabs/Usage.tsx`、`features/sessions/SessionTrajectory.tsx`（移入）；严格只读：Batch B 只读边界 + `src/entities/session/StepsPanel`。
  - **改造要点**：
    - Timeline 复用 `entities/session/StepsPanel`，数字段先渲染、内容段异步（`Task 0.48` 的两段模型延续）。
    - Usage 展示 token/耗时/失败分布，空态给下一步（去接入/去重分析）。
  - **硬性验收标准**：
    - `bunx playwright test tests/trace-steps.spec.js` 绿（数字先到的断言继续有效）。
    - `task ui:measure`：移动端 Timeline 首屏可见 ≥1 个 turn。
    - `grep -rn "EmptyState(" features/sessions | wc -l` 每个都带 action（PR 附）。

- [x] [Task 3.12] 导出 ATIF 单主操作 + 旧 tab 退役
  - **执行模式**：并行 Batch B
  - **前置依赖**：Task 3.11
  - **目录权限**：允许删除 `components/monitor/SessionTrajectory.tsx`；允许写入 `features/sessions/SessionActions.tsx`、`src/app/featureFlags.ts`（仅 session 项）；严格只读：Batch B 只读边界。
  - **改造要点**：
    - 主操作只留"导出 ATIF"；完整导出/刷新分析进 `⋯`。
    - 删除与 trace 重复的 audit/performance/analysis tab 残留；flag 默认翻 next。
  - **硬性验收标准**：
    - `bunx playwright test tests/trajectory-export.spec.js` 绿（导出内容不变）。
    - `grep -rn "tabPerformance\|tabAnalysis" features/sessions | wc -l` = 0。
    - `task ui:measure`：该页主按钮数 = 1；移动端 `tabsRows === 1`。

### 6.3 Batch C — 流量列表（`3.13`~`3.18`）

**允许写入**：`web/monitor-ui/src/features/traffic/**`（新增）、`web/monitor-ui/src/routes/traffic/**`、`web/monitor-ui/src/routes/TrafficPage.tsx`。
**严格只读边界**：§6.0 全局冻结清单 + 其余 `src/features/**` + 其余 `src/routes/**` + `src/entities/trace/TraceRow`、`entities/session/SessionRow`（只消费）。

- [x] [Task 3.13] Requests 表格化：7 列 + 行高 56 + 行可点
  - **执行模式**：并行 Batch C
  - **前置依赖**：Task 2.14、Task 2.3
  - **目录权限**：允许写入 `features/traffic/RequestsTable.tsx`（新增）、`routes/traffic/RequestsPanel.tsx`（壳）；严格只读：Batch C 只读边界。
  - **改造要点**：
    - 桌面 7 列：时间 / 模型·状态 / 会话 / 延迟·TTFT / Token / 路由·渠道 / 操作；行高 48~56px；整行可点，`⋯` 里下载/查看会话。
    - provider/协议/缓存率/生成速率移入详情（`08 T-2`）；每行 ≤7 字段。
    - 用 `entities/trace/TraceRow` 的桌面分支，不重写列渲染。
  - **硬性验收标准**：
    - `task ui:measure`：桌面行高 ≤56；27 行桌面 <2,500px。
    - `bunx playwright test tests/route-smoke.spec.js` 绿；行点击进入详情（新增断言）。
    - `grep -c "columns" features/traffic/RequestsTable.tsx` 语义核对：列定义 = 7（PR 附）。

- [x] [Task 3.14] 移动端 2 行卡片 + 筛选折叠 + 已选 chip
  - **执行模式**：并行 Batch C
  - **前置依赖**：Task 3.13、Task 2.4
  - **目录权限**：允许写入 `features/traffic/RequestsFilters.tsx`（新增）、`features/traffic/RequestsTable.tsx`（移动分支）；严格只读：Batch C 只读边界 + `lib/url/useUrlFilters`。
  - **改造要点**：
    - 移动端筛选折叠为"筛选 (n)"按钮，已选条件 chip 可单独删除 + "清除全部"；筛选默认不展开。
    - 行转 2 行卡片（时间/模型/状态 + 延迟/token），每行 ≤120px；桌面列头在移动隐藏但字段语义通过 label 保留。
  - **硬性验收标准**：
    - `task ui:measure`：移动行高 ≤120；27 行移动 <4,500px。
    - 刷新后筛选保持（URL 单一来源；Playwright 断言）。
    - `grep -rn "useSearchParams" features/traffic | wc -l` = 0。

- [x] [Task 3.15] 顶/底分页 + 空态清除筛选 + 错误重试
  - **执行模式**：并行 Batch C
  - **前置依赖**：Task 3.14、Task 1.18
  - **目录权限**：允许写入 `features/traffic/RequestsPager.tsx`（新增）、`routes/traffic/RequestsPanel.tsx`、`features/traffic/RequestsTable.tsx`（状态插槽）；严格只读：Batch C 只读边界。
  - **改造要点**：
    - 顶部 + 底部各一个分页，显示总数与当前范围；移动端每页 20，桌面 50（或 keyset 游标）。
    - 空态带"清除筛选"；错误态 `ErrorState` + 重试（局部重取，不刷新整页）。
  - **硬性验收标准**：
    - `task ui:measure`：该页分页组件数 = 2；空态 action 存在。
    - `bunx playwright test tests/route-smoke.spec.js` 绿；手工制造 500 → 页面显示重试且点击后恢复（PR 附）。
    - `grep -rn "EmptyState("没有找到请求")" features/traffic | wc -l` = 0（必须带 action）。

- [x] [Task 3.16] 列表预览走 `trace_preview`（未命中才回退）
  - **执行模式**：并行 Batch C
  - **前置依赖**：Task 0.52（若条件项 SKIP，则依赖 `0.47` 的 numbers 路径）
  - **目录权限**：允许写入 `features/traffic/RequestsTable.tsx`（预览列）、`features/traffic/preview.ts`（新增）；严格只读：Batch C 只读边界 + `internal/**`。
  - **改造要点**：
    - 预览只读后端已返回的 `preview` 字段；前端不读/不解析 cassette，不再有"列表现场重解析"。
    - 预览超长省略（1 行，`line-clamp-1`），完整内容进详情。
  - **硬性验收标准**：
    - `grep -rn "cassette\|/raw" features/traffic | wc -l` = 0。
    - `bunx playwright test tests/route-smoke.spec.js` 绿。
    - 首屏请求数不变（预览不新增请求；Playwright 计数断言）。

- [x] [Task 3.17] Sessions / Projects 列表对齐新规范
  - **执行模式**：并行 Batch C
  - **前置依赖**：Task 3.15
  - **目录权限**：允许写入 `routes/traffic/SessionsPanel.tsx`、`routes/traffic/ProjectsPanel.tsx`、`features/traffic/{SessionsTable,ProjectsTable}.tsx`（新增）；严格只读：Batch C 只读边界 + `entities/session/SessionRow`。
  - **改造要点**：
    - 两个列表沿用同一套列表规范（7 列/2 行卡片、行高、分页、空态），不各写一套。
    - 保留 Requests/Sessions/Projects 3 tab（`06 §1.6`：方向对，只修列表）；项目识别健康入口迁 System 由 Batch I 负责，本任务只删本地重复入口。
  - **硬性验收标准**：
    - `task ui:measure`：三 tab 的行高与分页一致（同一 JSON 断言）。
    - `bunx playwright test tests/route-smoke.spec.js` 绿。
    - `grep -rn "识别健康\|detection" routes/traffic/ProjectsPanel.tsx | wc -l` = 0（已移交）。

- [x] [Task 3.18] 虚拟滚动（1,000 行不卡）
  - **执行模式**：并行 Batch C
  - **前置依赖**：Task 3.13（`@tanstack/react-virtual` 在 `0.17` 已保留依赖）
  - **目录权限**：允许写入 `features/traffic/RequestsTable.tsx`、`features/traffic/SessionsTable.tsx`、`features/traffic/useVirtualRows.ts`（新增）；严格只读：Batch C 只读边界。
  - **改造要点**：
    - 请求/会话列表 >200 行自动虚拟化；表头 sticky；键盘上下移动保持焦点行可见。
    - 不改变分页语义（每页 20/50 仍分页，虚拟化只解决单页 DOM 数量）。
  - **硬性验收标准**：
    - 1,000 行 fixture：Long Task <50ms/次（`task ui:measure` 记录，PR 附）。
    - DOM 节点数 <300（Playwright 断言）。
    - `grep -rn "@tanstack/react-virtual" features/traffic | wc -l` ≥ 1。

### 6.4 Batch D — 概览与实时（`3.19`~`3.21`）

**允许写入**：`web/monitor-ui/src/features/overview/**`（新增）、`web/monitor-ui/src/routes/OverviewPage.tsx`、`web/monitor-ui/src/routes/LivePage.tsx`、`web/monitor-ui/src/routes/live-metrics.ts`。
**严格只读边界**：§6.0 全局冻结清单 + 其余 `src/features/**` + 其余 `src/routes/**` + `entities/breakdown/BreakdownTable`（只消费）。

- [x] [Task 3.19] 4 KPI + 2 图 + "需要复查"上移
  - **执行模式**：并行 Batch D
  - **前置依赖**：Task 2.2、Task 2.7
  - **目录权限**：允许写入 `features/overview/OverviewPage.tsx`（新增）、`features/overview/KpiRow.tsx`（新增）、`routes/OverviewPage.tsx`（壳）；严格只读：Batch D 只读边界。
  - **改造要点**：
    - KPI 8 → 4：请求/成功率、失败/待处理、延迟（TTFT+总耗时合并）、Token/吞吐（RPM/TPM 合并）；删掉重复的"平均 TTFT"与"延迟"两张卡。
    - 图表 4 → 2：主图"请求与失败"、次图"延迟"；Token/速率作为主图切换维度。
    - "需要复查"上移到桌面右栏、移动 KPI 之后第一块；删除"趋势"标题与"0 个流式追踪"这类无行动价值文案。
  - **硬性验收标准**：
    - `task ui:measure`：KPI 数 = 4、图表数 = 2；桌面 <1,200px、移动 <2,000px。
    - 移动端"需要复查"`y < 844`（首屏可见；PR 附 JSON）。
    - `grep -rn "个流式追踪" features/overview | wc -l` = 0。

- [x] [Task 3.20] 骨架/空态/移动 2×2 + 拆分维度收敛
  - **执行模式**：并行 Batch D
  - **前置依赖**：Task 3.19
  - **目录权限**：允许写入 `features/overview/OverviewSkeleton.tsx`（新增）、`features/overview/BreakdownSection.tsx`（新增）、`features/overview/OverviewPage.tsx`；严格只读：Batch D 只读边界。
  - **改造要点**：
    - 首屏用匹配布局的骨架（4 KPI + 2 图），禁止 `EmptyState("加载中")`；全 0 数据给"去接入"引导。
    - "主要拆分"6 个维度挤在一个 segmented control → 收敛为 5 个或折叠；移动端默认 5 条 + "查看全部"。
    - 全部区块用 `AsyncBoundary`（错误可重试）。
  - **硬性验收标准**：
    - `grep -rn "EmptyState("加载中")" features/overview | wc -l` = 0。
    - `task ui:measure`：移动 KPI 为 2×2（`kpiRows === 2`）。
    - 加载/空/错三态截图（PR 附）。

- [x] [Task 3.21] Live 合并为 dashboard 的 live 模式 + 重定向
  - **执行模式**：并行 Batch D
  - **前置依赖**：Task 3.20
  - **目录权限**：允许写入 `features/overview/OverviewPage.tsx`、`routes/OverviewPage.tsx`、`routes/LivePage.tsx`（改为 redirect/薄壳）、`routes/live-metrics.ts`（并入 features 或删除）；严格只读：Batch D 只读边界。
  - **改造要点**：
    - 一个 dashboard + "实时"开关（时间范围 + 5s 采样）；`/live` 保留 URL 但重定向到 `/overview?live=1`（外部书签不断）。
    - 指标不重复：删掉 Live 独有的重复布局，保留其 `traces/upstreams/analysis-queue` 采样到合适区块。
  - **硬性验收标准**：
    - 访问 `/live` 302 到 `/overview?live=1`（Playwright 断言）。
    - `grep -rn "LivePage" src | wc -l` ≤ 1（只剩重定向壳）。
    - `bunx playwright test tests/live.spec.js` 绿（实时开关仍工作）。

### 6.5 Batch E — 渠道（`3.22`~`3.26`）

**允许写入**：`web/monitor-ui/src/features/channels/**`（新增）、`web/monitor-ui/src/routes/ChannelsPage.tsx`、`web/monitor-ui/src/routes/ChannelDetailPage.tsx`。
**严格只读边界**：§6.0 全局冻结清单 + 其余 `src/features/**` + 其余 `src/routes/**` + `components/monitor/ChannelRoutingPanels.tsx`（归 Batch G）+ `components/monitor/PluginDetailDrawer.tsx`（归插件页）。

- [x] [Task 3.22] 渠道列表表格化 + 图表移出
  - **执行模式**：并行 Batch E
  - **前置依赖**：Task 2.3、Task 2.14
  - **目录权限**：允许写入 `features/channels/ChannelsTable.tsx`（新增）、`routes/ChannelsPage.tsx`（壳）；严格只读：Batch E 只读边界。
  - **改造要点**：
    - 两张 535×327 图表移出列表页（放详情或概览）；列表首屏直接给渠道，列表首行 `y < 400`。
    - 桌面 6 列表格（名称/厂商/模型数/状态/最近探测/操作），移动 2 行卡片；每行 ≤7 字段。
  - **硬性验收标准**：
    - `task ui:measure`：列表首行 `y < 400`；桌面 <900px、移动 <1,200px。
    - `grep -rn "overview-chart-grid\|Chart" routes/ChannelsPage.tsx | wc -l` = 0。
    - `bunx playwright test tests/channels-auto.spec.js` 绿。

- [x] [Task 3.23] 拆嵌套交互 + 零值"未探测" + 状态收敛
  - **执行模式**：并行 Batch E
  - **前置依赖**：Task 3.22
  - **目录权限**：允许写入 `features/channels/ChannelRow.tsx`（新增）、`features/channels/ChannelStatus.tsx`（新增）；严格只读：Batch E 只读边界。
  - **改造要点**：
    - 整卡 `<Link>` 包 `<Switch>`/删除/探测 的嵌套交互拆开：只有名称/行主体是链接，Switch/删除/探测是 sibling（`08 C-2`）。
    - 零时间戳显示"未探测"（修 `1/01/01 08:05:43`）；`last_probe_status` 用色 + 文案，不只色。
    - 插件状态/来源/密钥存储不再同框，放进详情或 tooltip。
  - **硬性验收标准**：
    - `locator('a button')` 计数 = 0（Playwright 断言）。
    - 未探测渠道显示"未探测"（截图 + 断言）。
    - `bunx playwright test tests/channels-auto.spec.js` 绿。

- [x] [Task 3.24] 搜索/筛选 + 空态"新增渠道"
  - **执行模式**：并行 Batch E
  - **前置依赖**：Task 3.23、Task 2.4
  - **目录权限**：允许写入 `features/channels/ChannelsFilters.tsx`（新增）、`features/channels/ChannelsTable.tsx`；严格只读：Batch E 只读边界 + `lib/url/useUrlFilters`。
  - **改造要点**：
    - 搜索（名称/URL/厂商）+ 状态过滤；筛选走 URL；空态给"新增渠道"按钮。
    - 不新增后端参数时用客户端过滤；若需后端过滤，先提"依赖补齐"（不得改 `internal/**`）。
  - **硬性验收标准**：
    - 空态有"新增渠道"（Playwright 断言 + 截图）。
    - 刷新后筛选保持（URL 断言）。
    - `bun run typecheck && bun run lint` 绿。

- [x] [Task 3.25] 渠道详情三块 + 测试连接前置
  - **执行模式**：并行 Batch E
  - **前置依赖**：Task 3.22
  - **目录权限**：允许写入 `features/channels/ChannelDetailPage.tsx`（新增）、`features/channels/{ChannelOverview,ChannelModels,ChannelAdvanced}.tsx`（新增）、`routes/ChannelDetailPage.tsx`（壳）；严格只读：Batch E 只读边界。
  - **改造要点**：
    - 1,892 行拆成 Overview / Models / Advanced 三块；创建/编辑流程"测试连接"前置（先探测再保存）。
    - 模型清单分页；写路径不变，只改 UI 组织。
  - **硬性验收标准**：
    - 单文件 ≤800 行（`wc -l features/channels/*.tsx`）。
    - `bunx playwright test tests/channels-auto.spec.js tests/channel-plugins.spec.js` 绿。
    - 测试连接在保存前可点（Playwright 断言顺序）。

- [x] [Task 3.26] 路由设置/限流/Inspector 移出渠道页
  - **执行模式**：并行 Batch E
  - **前置依赖**：Task 3.25
  - **目录权限**：允许写入 `routes/ChannelsPage.tsx`、`routes/ChannelDetailPage.tsx`（删除底部路由面板引用）；严格只读：Batch E 只读边界 + `components/monitor/ChannelRoutingPanels.tsx`（归 Batch G）。
  - **改造要点**：
    - 删除渠道页底部的路由设置/速率告警/路由检查器；功能由 `Task 3.30`/`3.31` 的 Routing 页承接。
    - 只删引用，不搬组件（避免与 Batch G 抢文件）。
  - **硬性验收标准**：
    - `grep -rn "ChannelRoutingPanels\|RatesAlertsPanel\|RoutingInspector" routes/ChannelsPage.tsx routes/ChannelDetailPage.tsx | wc -l` = 0。
    - `bunx playwright test tests/channels-auto.spec.js` 绿。
    - `/routing` 由 Batch G（`3.30`）交付；本任务只保证渠道页不再渲染路由面板，不要求 `/routing` 已存在。

### 6.6 Batch F — 模型（`3.27`~`3.29`）

**允许写入**：`web/monitor-ui/src/features/models/**`（新增）、`web/monitor-ui/src/routes/ModelsPage.tsx`、`web/monitor-ui/src/routes/ModelDetailPage.tsx`、`web/monitor-ui/src/routes/models/**`。
**严格只读边界**：§6.0 全局冻结清单 + 其余 `src/features/**` + 其余 `src/routes/**` + `internal/modelinfo/**`。

- [x] [Task 3.27] Models 三入口合一 + Inventory 表格
  - **执行模式**：并行 Batch F
  - **前置依赖**：Task 2.3、Task 1.19
  - **目录权限**：允许写入 `features/models/ModelsPage.tsx`（新增）、`features/models/ModelInventoryTable.tsx`（新增）、`routes/ModelsPage.tsx`（壳）、`routes/models/ModelSquarePanel.tsx`（改为薄壳或删除）；严格只读：Batch F 只读边界。
  - **改造要点**：
    - 一个 Models 页三 tab：Inventory / Usage / Aliases；删除独立"实时统计"入口，广场/使用两套读模型合并到同一聚合查询（`1.19` 的 DTO）。
    - Inventory 桌面 7 列（模型/厂商/渠道可用·总/上下文/最大输出/协议/状态），行 ≤64px；移动 2 行卡片，能力标签最多 3 个 + "+n"；描述不进列表。
    - 删除底部"查看详情"重复链接（外层行可点，标题是链接）。
  - **硬性验收标准**：
    - `task ui:measure`：一页 3 tab；桌面行 ≤64px；3 模型桌面 <1,200px、移动 <1,200px。
    - `bunx playwright test tests/route-smoke.spec.js` 绿。
    - `grep -rn "实时统计\|ModelsUsagePanel" routes/ModelsPage.tsx | wc -l` = 0。

- [x] [Task 3.28] 模型详情：facts 卡 + 描述移入
  - **执行模式**：并行 Batch F
  - **前置依赖**：Task 3.27
  - **目录权限**：允许写入 `features/models/ModelDetailPage.tsx`（新增）、`features/models/ModelFacts.tsx`（新增）、`routes/ModelDetailPage.tsx`（壳）；严格只读：Batch F 只读边界。
  - **改造要点**：
    - 868 行详情拆为 facts 卡 + 渠道列表 + 能力；Argus 描述从列表移到这里（可展开）。
    - "供应商 N"与渠道 tag 合并（同一事实一处展示）。
  - **硬性验收标准**：
    - `wc -l features/models/*.tsx` 单文件 ≤800。
    - `bunx playwright test tests/route-smoke.spec.js` 绿。
    - 同一事实不重复：`grep -c "supplier" features/models/ModelFacts.tsx` ≤1。

- [x] [Task 3.29] 别名 tab + 空态下一步 + 分页
  - **执行模式**：并行 Batch F
  - **前置依赖**：Task 3.27、Task 0.39
  - **目录权限**：允许写入 `features/models/ModelAliasesPanel.tsx`（新增）、`features/models/ModelsPage.tsx`；严格只读：Batch F 只读边界 + `internal/store/**`（别名 API 不变）。
  - **改造要点**：
    - 别名管理进 Models 页 Aliases tab（不在 Routing 页重复）；写入时按 `0.39` 的"只支持一跳"给出明确文案（指向另一个别名时拒绝并解释）。
    - 空态："还没有模型，去渠道页启用模型" + 按钮；分页下沉到 SQL（`1.19`）。
  - **硬性验收标准**：
    - 空态按钮可跳到 `/channels`（Playwright 断言）。
    - 试图创建 A→B→C 链时前端显示拒绝文案且请求未发出（Playwright 断言）。
    - `bunx playwright test tests/route-smoke.spec.js` 绿。

### 6.7 Batch G — 路由（`3.30`~`3.31`）

**允许写入**：`web/monitor-ui/src/features/routing/**`（新增）、`web/monitor-ui/src/routes/RoutingPage.tsx`、`components/monitor/ChannelRoutingPanels.tsx`（移入 features/routing）。
**严格只读边界**：§6.0 全局冻结清单 + 其余 `src/features/**` + 其余 `src/routes/**` + `internal/router/**`（Explain API 不变）。

- [x] [Task 3.30] Routing 页壳 + 策略/限流
  - **执行模式**：并行 Batch G
  - **前置依赖**：Task 2.16
  - **目录权限**：允许写入 `features/routing/RoutingPage.tsx`（新增）、`features/routing/StrategyPanel.tsx`（新增）、`routes/RoutingPage.tsx`（壳）；严格只读：Batch G 只读边界。
  - **改造要点**：
    - 独立 Routing 页：策略（priority/sticky/转换开关）、限流、告警；从渠道页移出的全局策略在这里承接（`3.26` 只删引用）。
    - 保存走现有 `PATCH /api/settings/routing`，不改 API。
  - **硬性验收标准**：
    - `/routing` 可访问且不在渠道页出现（`grep -rn "routing" routes/ChannelsPage.tsx` 无面板引用）。
    - `bunx playwright test tests/route-smoke.spec.js` 绿。
    - 保存后刷新配置仍在（Playwright 断言 + PR 截图）。

- [x] [Task 3.31] Inspector + ChannelRoutingPanels 移入 Routing
  - **执行模式**：并行 Batch G
  - **前置依赖**：Task 3.30
  - **目录权限**：允许删除 `components/monitor/ChannelRoutingPanels.tsx`（移入 `features/routing/ChannelRoutingPanels.tsx`）、允许写入 `features/routing/RoutingInspector.tsx`（新增）、`features/routing/RoutingPage.tsx`；严格只读：Batch G 只读边界。
  - **改造要点**：
    - Inspector dry-run 与热路径同源（`/api/routing/inspect` 不变）；展示"为什么这么选"（候选/评分/健康/剔除原因）。
    - 渠道级出站代理/超时属于渠道详情，不搬到这里（避免第二次搬移）。
  - **硬性验收标准**：
    - `ls components/monitor/ChannelRoutingPanels.tsx 2>/dev/null | wc -l` = 0；`grep -rn "ChannelRoutingPanels" src | grep -c "features/routing"` ≥ 1。
    - Inspector 对同一模型返回与 `/api/router/explain` 一致的候选列表（契约测试 + 截图）。
    - `bun run typecheck && bun run lint` 绿。

### 6.8 Batch H — 质量与安全（`3.32`~`3.35`）

**允许写入**：`web/monitor-ui/src/features/quality/**`（新增）、`web/monitor-ui/src/routes/QualityPage.tsx`、`web/monitor-ui/src/routes/quality/**`。
**严格只读边界**：§6.0 全局冻结清单 + 其余 `src/features/**` + 其余 `src/routes/**` + `entities/mask/**`（只消费）+ `internal/monitor/secret_mask_api.go`（reveal API 已存在）。

- [x] [Task 3.32] 质量页 3 tab 壳（Issues / Security / Analysis）
  - **执行模式**：并行 Batch H
  - **前置依赖**：Task 2.16、Task 0.22
  - **目录权限**：允许写入 `features/quality/QualityPage.tsx`（新增）、`routes/QualityPage.tsx`（壳）；严格只读：Batch H 只读边界。
  - **改造要点**：
    - 7 tab → 3：Issues（findings）/ Security（masks + mappings + suppressions 子 tab）/ Analysis（jobs + queue health）。
    - 顶层 URL 保留 `?tab=findings|masks|...` 的旧值重定向到新 tab（外部书签不断）。
  - **硬性验收标准**：
    - `task ui:measure`：tab 数 = 3；移动端无隐藏 tab（`overflowTabs === 0`）。
    - 旧 `?tab=xir` 重定向到 Issues 并提示已迁移（Playwright 断言）。
    - `bunx playwright test tests/route-smoke.spec.js` 绿。

- [x] [Task 3.33] Findings 表格化 + 空态"去重分析"
  - **执行模式**：并行 Batch H
  - **前置依赖**：Task 3.32、Task 2.3
  - **目录权限**：允许写入 `features/quality/FindingsTable.tsx`（新增）、`routes/quality/FindingsPanel.tsx`（壳）；严格只读：Batch H 只读边界。
  - **改造要点**：
    - 176px 卡片 → 64px 表格行（级别/类别/标题/trace/模型/时间/操作）；移动 2 行卡片。
    - 删除重复的"1 个发现项" + 顶部分页；总数放标题旁；空态给"去重分析"按钮。
  - **硬性验收标准**：
    - `task ui:measure`：finding 行 ≤64px；桌面 <700px、移动 <1,000px。
    - 空态 action 存在（Playwright 断言 + 截图）。
    - `grep -rn "个发现项" routes/quality/FindingsPanel.tsx | wc -l` = 0。

- [x] [Task 3.34] Security 子 tab + X-07 打码/reveal 审计
  - **执行模式**：并行 Batch H
  - **前置依赖**：Task 3.32
  - **目录权限**：允许写入 `features/quality/SecurityPanel.tsx`（新增）、`features/quality/{MaskEvents,Mappings,Suppressions}.tsx`（新增）；严格只读：Batch H 只读边界 + `internal/monitor/secret_mask_api.go`、`secret_mapping_api.go`。
  - **改造要点**：
    - Security = 遮蔽事件 + 映射 + 抑制（子 tab）；两个返回真值/假值的端点（`/api/secret-masks`、`/api/secret-mappings`）列表**默认打码**，显式 reveal 才请求明文。
    - reveal 动作调用后端 reveal 端点并写审计（`P1-P10`）；前端不缓存明文（内存态，切换 tab 即清）。
  - **硬性验收标准**：
    - 初次加载响应中无明文（Playwright 拦截断言：响应体不含 fixture 真值）。
    - 点击 reveal 后出现明文，且后端 `system_events` 新增一条 reveal 记录（PR 附 SQL）。
    - `grep -rn "original_value" features/quality | wc -l` 只在 reveal 后的渲染处出现（人工核对）。

- [x] [Task 3.35] Analysis tab + DataHealth 迁 System + lineage 内联
  - **执行模式**：并行 Batch H
  - **前置依赖**：Task 3.34
  - **目录权限**：允许写入 `features/quality/AnalysisPanel.tsx`（新增）、`routes/quality/AnalysisPanel.tsx`（壳）、`routes/quality/LineagePanel.tsx`（改为内联入口）；严格只读：Batch H 只读边界 + `routes/system/**`（归 Batch I）。
  - **改造要点**：
    - Analysis = 重分析任务 + 队列健康；DataHealth 面板迁 System（本任务只删本地入口，System 侧由 `3.36` 承接）。
    - lineage 不再独立 tab：trace/session 详情内联调用链（Batch A/B 已预留位）；质量页删除 LineagePanel。
  - **硬性验收标准**：
    - `grep -rn "DataHealthPanel\|LineagePanel" routes/quality | wc -l` = 0。
    - `/system` 健康区块由 `3.36` 交付；本任务只保证质量页不再有独立 DataHealth/Lineage tab。
    - `bunx playwright test tests/system-queue.spec.js` 绿。

### 6.9 Batch I — 系统（`3.36`~`3.38`）

**允许写入**：`web/monitor-ui/src/features/system/**`（新增）、`web/monitor-ui/src/routes/SystemPage.tsx`、`web/monitor-ui/src/routes/AboutPage.tsx`、`web/monitor-ui/src/routes/system/**`、`web/monitor-ui/src/routes/about/**`。
**严格只读边界**：§6.0 全局冻结清单 + 其余 `src/features/**` + 其余 `src/routes/**` + `internal/monitor/server_about.go`。

- [x] [Task 3.36] System 6 tab + 状态摘要
  - **执行模式**：并行 Batch I
  - **前置依赖**：Task 2.16
  - **目录权限**：允许写入 `features/system/SystemPage.tsx`（新增）、`features/system/StatusSummary.tsx`（新增）、`routes/SystemPage.tsx`（壳）；严格只读：Batch I 只读边界。
  - **改造要点**：
    - 8 tab → 6：Runtime（主机+进程）、Database（统计+慢查询）、Queue、Network、TLS、Tools；About 合入 Runtime 底部。
    - 顶部 4 个状态摘要（进程/DB/队列/TLS），异常才展开；DataHealth 迁入健康区块。
  - **硬性验收标准**：
    - `task ui:measure`：tab 数 = 6；桌面 <700px、移动 <1,000px。
    - 状态摘要 4 项存在（Playwright 断言）。
    - `bunx playwright test tests/system-queue.spec.js tests/route-smoke.spec.js` 绿。

- [x] [Task 3.37] About 合并 + 主机不支持一行提示
  - **执行模式**：并行 Batch I
  - **前置依赖**：Task 3.36
  - **目录权限**：允许写入 `features/system/AboutSection.tsx`（新增）、`features/system/RuntimePanel.tsx`（新增）、`routes/AboutPage.tsx`（改为 redirect）、`routes/about/UpdateCheckDialog.tsx`（移入 features/system）；严格只读：Batch I 只读边界。
  - **改造要点**：
    - `/about` 重定向到 `/system?tab=runtime#about`；版本检查/更新对话框进 System。
    - 主机资源在 macOS 显示"不支持"时用一行 `EmptyState compact`（不占整块）。
  - **硬性验收标准**：
    - `/about` 302 到 `/system?tab=runtime`（Playwright 断言）。
    - 主机不支持时占位高度 <80px（`task ui:measure` 断言）。
    - `grep -rn "AboutPage" src | wc -l` ≤ 1（只剩 redirect）。

- [x] [Task 3.38] 项目识别健康 + 回填入口迁入 System
  - **执行模式**：并行 Batch I
  - **前置依赖**：Task 3.37、Task 3.17（ProjectsPanel 已删重复入口）
  - **目录权限**：允许写入 `features/system/ProjectsHealthPanel.tsx`（新增）、`features/system/SystemPage.tsx`；严格只读：Batch I 只读边界 + `internal/monitor/server_projects.go`（API 不变）。
  - **改造要点**：
    - 项目识别健康（declared vs rejected，按 reason/harness）移入 System 健康区块；历史回填入口移入运维（进度可见）。
    - 两个回填端点收敛为一个（保留 `POST /api/projects/backfill`，`reset-backfill` 标记 deprecated 由 Batch J 的 `3.44` 处理）。
  - **硬性验收标准**：
    - System 页可看到识别健康（Playwright 断言 + 截图）。
    - 回填触发后进度可见（`analysis_jobs`/`system_events` 轮询）。
    - `bunx playwright test tests/system-queue.spec.js` 绿。

### 6.10 Batch J — 后端读模型与运维（`3.39`~`3.45`）

**允许写入**：`internal/store/**`（只读查询与派生刷新）、`internal/monitor/**`（读 handler 与 query 参数）、`internal/router/**`、`internal/observeworker/**`（reconcile 规划）、`internal/cli/**`、`cmd/trajecta/**`、`internal/migrate/**`、`internal/appdbmigrate/**`，以及 `3.40`/`3.41` 自带的新迁移文件。
**严格只读边界**：§6.0 全局冻结清单（含 `internal/transport/**`、`internal/app/query/**`、`web/**`、`pkg/**`、`ent/schema/**`）+ `ent/postgres-migrations/**` 历史迁移（只允许新增文件）+ 其他批次的 `features/**`。

- [x] [Task 3.39] 模型广场查询调优与 30s 缓存
  - **执行模式**：并行 Batch J
  - **前置依赖**：Task 1.19、Task 1.22
  - **目录权限**：允许写入 `internal/store/model_inventory_query.go`、`internal/monitor/server_model_square.go`、`internal/app/query/model_inventory.go`（只读不改签名）；严格只读：Batch J 只读边界。
  - **改造要点**：
    - 用 `1.22` 的 EXPLAIN 决定是否需要新索引（索引走 `optimize-indexes`，不写迁移）；缓存 30s，key 含筛选条件，写路径显式失效。
    - 禁止把全库模型加载进内存再聚合（`05 P-03`）；分页下沉 SQL。
  - **硬性验收标准**：
    - `task bench:monitor` 中 `/api/model-square` p95 <500ms，或相对基线退化 ≤20%（PR 附）。
    - `go test ./internal/store -run TestModelInventoryExplain -count=1` 绿（单查询、无 N+1）。
    - `go test ./internal/monitor -run TestAPIGolden -count=1` 绿（JSON 不变）。

- [x] [Task 3.40] 总览查询优化（条件项：`overview_daily` 仅当 30 天仍 >2s）
  - **执行模式**：并行 Batch J
  - **前置依赖**：Task 1.22（EXPLAIN 基线）
  - **目录权限**：允许写入 `internal/store/overview.go`、`internal/store/overview_daily.go`（条件新增）、`ent/postgres-migrations/<new>_overview_daily.up.sql`/`down.sql`（条件）、`internal/store/overview_daily_test.go`；严格只读：Batch J 只读边界。
  - **改造要点**：
    - **先改查询**：复合索引/`session_summaries` 复用；`EXPLAIN` 证明仍是宽表扫描且 >2s，才建 `overview_daily` 日粒度 rollup。
    - rollup 写入挂在解析 finalize 之后（幂等 upsert）；查询命中 rollup 时回退窗口外的原始聚合。
    - 新表必须登记进派生表注册表（`1.29`），且 `db cleanup` 后行数归零。
  - **硬性验收标准**：
    - `TRAJECTA_TEST_POSTGRES_DSN=... go test ./internal/store -run TestOverviewDaily -count=1` 绿（仅条件项执行时）。
    - `task bench:monitor` 中 `/api/overview?window=30d` p95 <1.5s（PR 附前后对比）。
    - 若结论为"不加表"：PR 附 EXPLAIN 与理由，`grep -rn "overview_daily" internal | wc -l` = 0。

- [x] [Task 3.41] `session_models`（条件项：仅当 model/q 过滤慢）
  - **执行模式**：并行 Batch J
  - **前置依赖**：Task 1.22
  - **目录权限**：允许写入 `internal/store/session_models.go`（条件新增）、`ent/postgres-migrations/<new>_session_models.up.sql`/`down.sql`（条件）、`internal/store/session_models_test.go`；严格只读：Batch J 只读边界。
  - **改造要点**：
    - 先测 `session_summaries` + logs 双路径的 p95；只有 >500ms 才加 `session_models(session_id, model, count)`，并保持与 summary 的 parity 测试。
    - 条件项不执行时，PR 保留测量数据与"不加表"结论。
  - **硬性验收标准**：
    - `TRAJECTA_TEST_POSTGRES_DSN=... go test ./internal/store -run TestSessionModelsParity -count=1` 绿（条件项执行时）。
    - 会话过滤 p95 <500ms 或附"不达标但已记录"的 EXPLAIN 证据（PR）。
    - `grep -rn "session_models" internal | wc -l` 为 0（未执行）或全部来自新文件（执行）。

- [x] [Task 3.42] `cassettes reconcile` 手动/增量，关闭 30m 全量
  - **执行模式**：并行 Batch J
  - **前置依赖**：Task 0.14（尺寸/step 分布决定增量策略）
  - **目录权限**：允许写入 `internal/store/sync.go`（或 `sync_scan.go`）、`cmd/trajecta/cassettes.go`、`internal/cli/cassettes.go`、对应测试；严格只读：Batch J 只读边界。
  - **改造要点**：
    - 取消默认 30 分钟全目录 walk（`05 P-05`）；启动仍做一次恢复性 sweep，之后只按 finalize 事件增量索引。
    - 提供 `trajecta cassettes reconcile [--since] [--dry-run]` 手动增量；输出新增/缺失/孤儿三类计数。
  - **硬性验收标准**：
    - `grep -rn "30 \* time.Minute" internal/store | wc -l` = 0（全量 walk 默认关闭）。
    - `go test ./internal/store -run TestSyncNoFullWalk -count=1` 绿（启动后无周期性 walk）。
    - `trajecta cassettes reconcile --dry-run` 输出三类计数（PR 附）。

- [x] [Task 3.43] 路由锁：`expectedCost()` 写锁改 RLock + 快照
  - **执行模式**：并行 Batch J
  - **前置依赖**：Task 1.32
  - **目录权限**：允许写入 `internal/router/router.go`、`internal/router/sticky.go`、`internal/router/lock_test.go`；严格只读：Batch J 只读边界。
  - **改造要点**：
    - 每候选写锁 → 读锁 + 一次性快照副本；`Explain` 与热路径继续同源。
    - 5,000/天量级优先级低，但不能引入数据竞争；用 `-race` + 并发基准证明。
  - **硬性验收标准**：
    - `go test -race ./internal/router -count=1` 绿。
    - `go test ./internal/router -run TestExplainMatchesHotPath -count=1` 绿。
    - `go test ./internal/router -run '^$' -bench BenchmarkSelect -benchtime 200x` 无锁竞争（PR 附 p99）。

- [x] [Task 3.44] CLI 新分组补齐（只增不改，旧名全部保留）
  - **执行模式**：并行 Batch J
  - **前置依赖**：Task 0.7（CLI 快照）、Task 1.24
  - **目录权限**：允许写入 `internal/cli/*.go`（命令注册与别名）、`cmd/trajecta/*.go`；严格只读：Batch J 只读边界（退出码常量与 JSON envelope 不动）。
  - **改造要点**：
    - **只做加法**：新增 `channel probe` 分组、`db app`/`db legacy` 两个显式命名入口；现有 `analyze`/`db`/`migrate`/`provider` 的命令名、flag、退出码、JSON envelope **全部保留**（别名指向新入口）。
    - 删除/改名旧命令属于**破坏性契约变更**，必须走 Batch K 的弃用窗口（两个 release + 30 天计数），不在本任务做。
    - `--help` 快照只增条目；新增条目在 PR 里逐条说明（外部脚本可能 grep 帮助文本）。
  - **硬性验收标准**：
    - `go test ./internal/cli -run TestCLIContractSnapshot -count=1` 绿（更新后的快照）。
    - 旧命令名全部仍可用（`trajecta migrate --help`、`trajecta analyze --help`、`trajecta provider --help` 均不报错；PR 附）。
    - `go test ./internal/cli -count=1` 绿；`go build ./cmd/trajecta` 绿。

- [x] [Task 3.45] 会话 summary parity 与过滤路径优化
  - **执行模式**：并行 Batch J
  - **前置依赖**：Task 1.19、Task 3.41（条件项结论）
  - **目录权限**：允许写入 `internal/store/analytics.go`、`internal/store/analytics_parity_test.go`、`internal/monitor/session_list.go`；严格只读：Batch J 只读边界。
  - **改造要点**：
    - 保留 `session_summaries`；对 model/q 过滤路径先做 EXPLAIN，再决定是否下沉到 SQL 过滤（不新建表，除非 `3.41` 结论为建）。
    - parity 测试覆盖：summary 路径与 logs 路径在相同过滤下返回同一集合。
  - **硬性验收标准**：
    - `go test ./internal/store -run TestAnalyticsParity -count=1` 绿。
    - `task bench:monitor` 中 `/api/sessions` p95 <500ms（PR 附）。
    - `go test ./internal/monitor -run TestAPIGolden -count=1` 绿。

### 6.11 Batch K — 下线与删除（`3.46`~`3.52`）

> **统一门禁**：每个任务都必须先用 `Task 0.25` 的 `UsageCountSince(pattern, 30d)` 证明零调用；对外契约（HTTP/MCP/CLI/bundle）按"两个 release **且** ≥30 天"取更长，内部实现/数据库对象按"一个 release + 可回滚"（07 §4）。
> **允许写入**：各任务列出的具体文件；**严格只读**：§6.0 全局冻结清单 + 其他批次目录 + `docs/audit/09_task_checklist.md`。

- [x] [Task 3.46] 删除 `UpstreamDetailPage` + 事件页链接改渠道详情
  - **执行模式**：并行 Batch K
  - **前置依赖**：Task 0.25（计数）、Task 3.26（渠道详情已承接路由面板）
  - **目录权限**：允许删除 `web/monitor-ui/src/routes/UpstreamDetailPage.tsx`、`components/monitor/RoutingFailureTimeline.tsx`（引用清零后）；允许写入 `routes/EventsPage.tsx`（链接改 `/channels/{id}`）、`lib/nav.ts`（删除 `/upstreams/:id` 路由）；严格只读：Batch K 只读边界。
  - **改造要点**：
    - 上游详情页在导航里没有入口（`06 §1.3-3`），事件页是唯一入口；把事件链接指向渠道详情，删除页面与 `/upstreams/:id` 路由。
    - `/api/upstreams`（运行时健康）保留，改名 `Runtime Channels` 的文案在渠道页承接（API 只增不减）。
  - **硬性验收标准**：
    - `grep -rn "/upstreams/" web/monitor-ui/src | wc -l` = 0。
    - 事件页点击上游仍可达渠道详情（Playwright 断言）。
    - `bun run typecheck && bun run lint && bunx playwright test tests/route-smoke.spec.js` 绿。

- [x] [Task 3.47] 单 trace 轨迹 API + repair/reparse 入口下线
  - **执行模式**：并行 Batch K
  - **前置依赖**：Task 0.25、Task 3.8（详情页已移除前端入口）
  - **目录权限**：允许写入 `internal/monitor/server.go`（路由移除）、`internal/monitor/trajectory.go`（单 trace 分支）、`internal/monitor/server_resources.go`（reparse 分支）、`internal/proxy/entrypoints.go`（repair-usage 仅保留 CLI 调用）；严格只读：Batch K 只读边界。
  - **改造要点**：
    - 单 trace 轨迹 API（前端未定义 `apiPaths.traceTrajectory`，无 UI 调用）与 `repair-usage`/`reparse` 的 HTTP 入口在计数满足后删除；CLI/admin 能力保留（`trajecta analyze repair-usage`）。
    - 删除前在 `docs/MONITOR_GUIDE.md`/`docs/` 标记 `Deprecation` + `Sunset`，两个 release 后 404。
  - **硬性验收标准**：
    - `curl -si .../api/traces/{id}/trajectory` 返回 404 且带 `Sunset` 说明（窗口到期后；PR 附）。
    - CLI 的 repair/reparse 仍可用（`trajecta analyze --help` 含子命令）。
    - `go test ./internal/monitor ./internal/cli -count=1` 绿。

- [x] [Task 3.48] 全局资源 API/backfill 与 `/api/xir/structure` 下线
  - **执行模式**：并行 Batch K
  - **前置依赖**：Task 0.25（`/api/resources` 0 UI 调用）
  - **目录权限**：允许写入 `internal/monitor/server_resources.go`、`internal/monitor/server.go`（路由）、`internal/monitor/server_xir_structure.go`；严格只读：Batch K 只读边界 + `resources`/`trace_resources` 表（保留）。
  - **改造要点**：
    - 删除 `/api/resources` 与 `/api/resources/backfill`（全局目录页已移除）；trace 级资源（`/api/traces/{id}/resources`）保留。
    - 删除 `/api/xir/structure`（`0.23` 已加 deprecated 头，结构文档在 `docs/XIR_STRUCTURE.md`）。
    - 表与索引保留（历史数据有用），不 drop。
  - **硬性验收标准**：
    - `curl -si .../api/resources` 404（窗口到期后）。
    - trace 资源 tab 仍正常（Playwright 断言）。
    - `go test ./internal/monitor -run TestTraceResources -count=1` 绿。

- [x] [Task 3.49] 插件目录合并（`/api/catalog/providers` 与 `/api/provider-presets`）
  - **执行模式**：并行 Batch K
  - **前置依赖**：Task 0.25、Task 3.29（模型页已切聚合查询）
  - **目录权限**：允许写入 `internal/monitor/server_catalog.go`、`internal/upstream/plugins.go`（导出过滤）、`web/monitor-ui/src/features/models/**`（若仍调用旧端点）；严格只读：Batch K 只读边界。
  - **改造要点**：
    - 两套预设目录合并为一个（`/api/provider-presets?include_hidden=`），`/api/catalog/providers` 保留一个 release 并代理到新实现；插件启用过滤语义不变。
    - 前端只保留一个调用点。
  - **硬性验收标准**：
    - `grep -rn "api/catalog/providers" web/monitor-ui/src | wc -l` = 0。
    - 旧端点仍 200 且 `Deprecation: true`（PR 附）。
    - `go test ./internal/monitor -run TestProviderPresets -count=1` 绿。

- [x] [Task 3.50] 移除 `pkg/protocolconvert` legacy 引擎（一个 release 后）
  - **执行模式**：并行 Batch K
  - **前置依赖**：Task 1.32（路由收敛）、发布 ≥1 个 release 且 `protocol_conversion_engine=legacy` 使用计数为 0
  - **目录权限**：允许删除 `pkg/protocolconvert/**`、`internal/proxy/protocol_conversion.go`（legacy 分支）、`internal/config/config.go`（引擎选项）；严格只读：`pkg/xir/convert/**`（唯一引擎）。
  - **改造要点**：
    - 删除 legacy 转换包与配置项；`router.selection.protocol_conversion_engine` 只接受 `xir`（传 legacy 给出明确错误或忽略并 warn）。
    - 转换只支持非流式、拒绝语义不变（`docs/PROTOCOL_CONVERSION.md` 更新）。
  - **硬性验收标准**：
    - `ls pkg/protocolconvert 2>/dev/null | wc -l` = 0；`grep -rn "protocolconvert" internal pkg cmd | wc -l` = 0。
    - `go test ./pkg/xir/convert ./internal/proxy -count=1` 绿。
    - `grep -n "protocol_conversion_engine" docs/PROTOCOL_CONVERSION.md` 已更新为仅 `xir`。

- [x] [Task 3.51] 删除 SQLite 归档命令（老部署迁移完成后）
  - **执行模式**：并行 Batch K
  - **前置依赖**：Task 0.25（`trajecta db archive-sqlite` 零调用）、`docs/LEGACY_MIGRATION.md` 标注窗口到期
  - **目录权限**：允许删除 `cmd/trajecta/sqlite.go`、`internal/legacymigrate/archive*.go`（若仅被该命令使用）；允许写入 `internal/cli/db.go`（移除子命令）、`docs/LEGACY_MIGRATION.md`；严格只读：Batch K 只读边界。
  - **改造要点**：
    - 该命令只服务"老部署迁移完成后归档 SQLite"；窗口到期后删除，`db cleanup`/`upgrade` 不受影响。
    - 文档标注"已移除 + 最后一次可用版本"。
  - **硬性验收标准**：
    - `trajecta db archive-sqlite --help` 报未知命令且退出码与 CLI 约定一致。
    - `go test ./internal/cli ./internal/legacymigrate -count=1` 绿。
    - `grep -n "archive-sqlite" docs/LEGACY_MIGRATION.md` 命中"已移除"说明。

- [ ] [Task 3.52] 死表/死列 rename 为 `_deprecated_*`（窗口后 drop 留到下一轮）
  - **执行模式**：并行 Batch K
  - **前置依赖**：Task 1.31（建表移除）、Task 1.30（停传）、发布 ≥1 个 release
  - **目录权限**：允许写入 `ent/postgres-migrations/<new>_deprecate_legacy_tables.up.sql`/`down.sql`（`ALTER TABLE ... RENAME TO _deprecated_...`）、`ent/postgres-migrations/<new>_deprecate_allow_unknown_models.up.sql`/`down.sql`；严格只读：Batch K 只读边界（**不 DROP**，不恢复数据）。
  - **改造要点**：
    - `upstream_targets`/`upstream_models` → `_deprecated_*`；`channel_configs.allow_unknown_models` → `_deprecated_allow_unknown_models`（或 drop 列，二选一，按 07 §2.4.5 的"rename 观察一个 release"走 rename）。
    - down 迁移只重建空结构（与 `semantic_nodes` 的做法一致），不恢复数据。
    - 同步更新 transfer 白名单、`schema_bootstrap.go`、`docs/ARCHITECTURE.md`。
  - **硬性验收标准**：
    - `TRAJECTA_TEST_POSTGRES_DSN=... go test ./internal/store -run TestDeprecatedTablesRenamed -count=1` 绿。
    - `go test ./internal/transfer ./internal/legacymigrate -count=1` 绿（老 bundle 导入不报错）。
    - `grep -rn "upstream_targets" internal --include=*.go | grep -v _test | wc -l` = 0（新名称 `_deprecated_upstream_targets`）。

### 6.12 Batch L — 独立模块补测试（`3.53`~`3.59`）

> **只写测试**：本批次只允许新增/修改 `*_test.go` 与 `testdata/`，**不得**改生产代码。测试若暴露缺陷，提"依赖补齐"任务，由对应 Batch 修复。
> **允许写入**：任务列出的测试文件与 `testdata/`；**严格只读**：§6.0 全局冻结清单 + 全部生产代码 + 其他批次目录。

- [x] [Task 3.53] 路由 Explain 属性测试（候选/评分/sticky）
  - **执行模式**：并行 Batch L
  - **前置依赖**：Task 1.32、Task 3.43
  - **目录权限**：允许写入 `internal/router/explain_property_test.go`、`internal/router/testdata/**`；严格只读：`internal/router/*.go` 生产文件。
  - **改造要点**：
    - 属性：`Explain` 选中的候选必须等于热路径选中的候选（随机 N 组候选/健康/成本）；sticky 命中时 Explain 解释与 binding 一致。
    - 退化保护：剔除全部候选时 Explain 返回可解释的空结果，不 panic。
  - **硬性验收标准**：
    - `go test ./internal/router -run TestExplainProperty -count=1` 绿（≥1,000 组随机用例）。
    - `go test -race ./internal/router -run TestExplainProperty -count=1` 绿。

- [x] [Task 3.54] Responses runtime 状态机测试
  - **执行模式**：并行 Batch L
  - **前置依赖**：Task 0.40
  - **目录权限**：允许写入 `internal/responses/runtime/state_machine_test.go`、`testdata/**`；严格只读：runtime 生产代码与 `ent/schema/response.go`。
  - **改造要点**：
    - 六态 `responses.status` 的合法迁移全覆盖（含 `incomplete`/`cancelled`）；非法迁移必须被拒绝且有错误。
    - 事件状态词汇（`0.40`）与新状态双写的一致性。
  - **硬性验收标准**：
    - `go test ./internal/responses/runtime -run TestResponseStatusMachine -count=1` 绿。
    - `go test -race ./internal/responses/runtime -count=1` 绿。

- [x] [Task 3.55] Transfer bundle 兼容测试（老 bundle → 新版本）
  - **执行模式**：并行 Batch L
  - **前置依赖**：Task 1.30、Task 3.52
  - **目录权限**：允许写入 `internal/transfer/compat_test.go`、`testdata/bundles/**`；严格只读：`internal/transfer/*.go` 生产代码。
  - **改造要点**：
    - 老 bundle（含 `allow_unknown_models`、eval 表、`semantic_nodes`）导入不报错，跳过项写报告；密钥用源 keyring 解密、目标 keyring 重加密。
    - 幂等：同一 bundle 导入两次，第二次全部 skip。
  - **硬性验收标准**：
    - `go test ./internal/transfer -run TestBundleCompat -count=1` 绿。
    - `go test ./internal/transfer -run TestBundleIdempotent -count=1` 绿。

- [x] [Task 3.56] Channel / probe 收敛后的回归测试
  - **执行模式**：并行 Batch L
  - **前置依赖**：Task 1.34
  - **目录权限**：允许写入 `internal/channel/probe_regression_test.go`、`internal/infra/probe/regression_test.go`；严格只读：生产代码。
  - **改造要点**：
    - 四协议探测判据（成功/鉴权失败/限流/超时/模型不存在）与收敛前一致；`applyPresetChannelDefaults` 的端点/能力自动填充不变。
    - 失败不得产生 channel/model 健康惩罚（`invalid_encrypted_content` 不走重试）。
  - **硬性验收标准**：
    - `go test ./internal/channel ./internal/infra/probe -run TestProbeRegression -count=1` 绿。
    - `go test ./internal/channel -count=1` 绿。

- [x] [Task 3.57] CLI 剩余命令快照补齐
  - **执行模式**：并行 Batch L
  - **前置依赖**：Task 3.44
  - **目录权限**：允许写入 `internal/cli/snapshot_extra_test.go`、`testdata/help/**`；严格只读：生产命令实现。
  - **改造要点**：
    - 补齐 `config`、`doctor`、`models`、`provider`、`schema`、`tools`、`cassettes` 的 `--help` 与 `--format json` 快照；退出码沿用 `0.7` 的表。
  - **硬性验收标准**：
    - `go test ./internal/cli -run TestCLIHelpSnapshots -count=1` 绿。
    - `ls internal/cli/testdata/help/*.txt | wc -l` ≥ 7。

- [x] [Task 3.58] 前端单测补齐（format/url/table/async）
  - **执行模式**：并行 Batch L
  - **前置依赖**：Task 2.9、Task 2.10、Task 2.3、Task 2.7
  - **目录权限**：允许写入 `web/monitor-ui/tests-unit/{format,url-filters,data-table,async-boundary}.test.js`；严格只读：`src/**`。
  - **改造要点**：
    - 空值语义矩阵（`0` / `—` / `-`）逐页断言；URL 筛选的数组/enum/clearAll；DataTable 的排序/分页/行键盘；AsyncBoundary 四态。
  - **硬性验收标准**：
    - `cd web/monitor-ui && bun run test:unit` 绿且用例数增加 ≥20。
    - `bun run typecheck && bun run lint` 绿。

- [x] [Task 3.59] 迁移 parity 扩展（V2 → V3 cassette 结构）
  - **执行模式**：并行 Batch L
  - **前置依赖**：Task 0.3
  - **目录权限**：允许写入 `internal/migrate/parity_test.go`、`testdata/v2/**`；严格只读：`internal/migrate/*.go` 生产代码、`pkg/recordfile/**`。
  - **改造要点**：
    - V2 固定 2KB header 的边界样本（正好 2048、超大 header、缺字段）迁移到 V3 后：事件数与顺序不变、`logs.path` 与 `upstream_exchanges.cassette_path` 同步更新。
    - 迁移失败必须回滚单文件事务，不留半截文件。
  - **硬性验收标准**：
    - `go test ./internal/migrate -run TestV2V3Parity -count=1` 绿。
    - `go test ./internal/migrate -count=1` 绿。

### 6.13 Batch M — 收尾校验（`3.60`~`3.66`，批内串行）

> **特殊约定**：本批次是"收尾校验批"，**任务之间串行**（会碰同一批页面文件），但与 Batch J/K/L **并行**。开工前提：Batch A~I 全部合并，`freeze-batch-M` 已打。
> **允许写入**：`web/monitor-ui/src/**`（打磨与修正）、`web/monitor-ui/src/styles/tokens.css`（只增）、`internal/recorder/**`、`internal/config/**`、`internal/store/retention*.go`、`internal/cli/**`、`docs/*.md`（事实文档）。
> **严格只读边界**：§6.0 全局冻结清单 + 已合并的 `features/**` 的**结构**（只允许样式/文案/a11y 属性，不允许改数据流与组件 API）+ `docs/audit/**`。

- [x] [Task 3.60] retention 自动化 + 空间告警
  - **执行模式**：并行 Batch M
  - **前置依赖**：Task 0.42、Task 0.50（若建表）
  - **目录权限**：允许写入 `internal/store/retention.go`（新增）、`internal/cli/db.go`（新增子命令 `db cleanup retention`）、`internal/recorder/guard.go`（告警联动）；严格只读：`pkg/recordfile/**`。
  - **改造要点**：
    - 按 `trace.retention_days` 删除过期 cassette + `logs` + 派生表（含 `session_timeline`/`trace_preview`——**它们不是可随意丢弃的派生数据**，retention 必须与 cassette 一并清理）。
    - 空间告警：`min_free_bytes` 接近阈值时写 `system_events`（severity=warning），Monitor 的 System 显示；容量不足时停止录制并告警（不截断）。
  - **硬性验收标准**：
    - `go test ./internal/store -run TestRetentionCascade -count=1` 绿（删 trace 后所有派生表归零、cassette 删除、时间线/预览同步删除）。
    - `trajecta db cleanup retention --dry-run` 输出将删除的条数与字节数（PR 附）。
    - `go test ./internal/recorder -run TestGuardStopsInsteadOfTruncating -count=1` 绿。

- [x] [Task 3.61] 缓存调优（列表/详情/总览）
  - **执行模式**：并行 Batch M
  - **前置依赖**：Task 1.12、Task 3.39
  - **目录权限**：允许写入 `internal/infra/cassette/cache.go`（配额/策略）、`internal/monitor/cache.go`（若新增）、`internal/app/query/cache.go`（若新增）；严格只读：`internal/infra/cassette/reader.go` 公开签名。
  - **改造要点**：
    - 按 `3.39` 的 p95 与 `Task 1.12` 的命中率统计调整配额与 TTL；命中率目标 >80%，未达标要给出原因（不是调大配额糊过去）。
    - 缓存失效由写路径/WS 显式触发，不靠 TTL 猜。
  - **硬性验收标准**：
    - `task bench:monitor` 命中率 ≥80%（`cache.Stats()` 输出，PR 附）。
    - `go test -race ./internal/infra/cassette -count=1` 绿。
    - 进程 RSS 在 20 并发 + 后台解析下 <512MB（`task bench:monitor` 记录）。

- [x] [Task 3.62] a11y：键盘/焦点/对比度/aria
  - **执行模式**：并行 Batch M
  - **前置依赖**：Task 3.1 ~ Task 3.38（全部页面）
  - **目录权限**：允许写入 `web/monitor-ui/src/**`（仅 a11y 属性与焦点样式）；严格只读：`styles/tokens.css` 现有值（新增只允许 `--focus-ring` 使用）。
  - **改造要点**：
    - 所有交互元素可键盘到达；焦点环用 `--focus-ring`；`aria-*` 补齐（tab/tablist/dialog/table）；图标按钮有 `aria-label`。
    - 对比度：正文 4.5:1、大字 3:1（沿用 tokens 语义对，不改配色）。
  - **硬性验收标准**：
    - `cd web/monitor-ui && npx axe --version` 后对 8 页跑 axe（或在 Playwright 中注入 axe-core）：critical = 0、serious ≤ 基线（PR 附报告）。
    - 键盘走查：8 页可用 Tab 完成主流程（PR 附录制或步骤清单）。
    - `bun run typecheck && bun run lint` 绿。

- [x] [Task 3.63] i18n 全量（无硬编码中文）
  - **执行模式**：并行 Batch M
  - **前置依赖**：Task 0.27、Task 3.1 ~ Task 3.38
  - **目录权限**：允许写入 `web/monitor-ui/src/**`（仅文案）、`src/locales/{zh-CN,en}/**`；严格只读：`src/lib/i18n.tsx`。
  - **改造要点**（机械批改，适用 §0.1 例外）：
    - 扫描全部 `.tsx` 的用户可见中文（排除注释/测试），迁移到 `t()`；中英资源键一一对应，缺键在测试中失败。
    - 新页面从第一天就用 `t()`（各批次 DoD 已要求），本任务只清扫残留。
  - **硬性验收标准**：
    - `grep -rnP "[\x{4e00}-\x{9fa5}]" web/monitor-ui/src --include=*.tsx | grep -v "//" | grep -v locales | wc -l` = 0。
    - `bun run test:unit` 绿（新增 i18n 键完整性测试）。
    - 中英切换后 8 页截图（PR 附成对）。

- [x] [Task 3.64] 视觉打磨：间距/字号/颜色/空态/加载态
  - **执行模式**：并行 Batch M
  - **前置依赖**：Task 3.62、Task 3.63
  - **目录权限**：允许写入 `web/monitor-ui/src/**`（仅样式类）、`styles/tokens.css`（只增不改名）；严格只读：组件 props 与数据流。
  - **改造要点**：
    - 统一 `--page-pad-x`/`--panel-pad`/`--section-gap`；行高/圆角/字号只用 token；空态/加载态/错误态在三处的表现一致。
    - 不做"全站换皮"：只修不一致，不重设配色/字体。
  - **硬性验收标准**：
    - `task lint:ui-tokens` 绿；任意值 ≤20（`2.23` 的基线继续下降）。
    - `task ui:measure` 8 页高度与 `3.x` 验收值一致（±5%）。
    - 设计走查签字的截图清单（8 页 × 2 视口，PR 附）。

- [x] [Task 3.65] Playwright 截图回归套件
  - **执行模式**：并行 Batch M
  - **前置依赖**：Task 3.64
  - **目录权限**：允许写入 `web/monitor-ui/tools/screenshots/regression.capture.js`、`playwright.regression.config.js`、`Taskfile.yml`；严格只读：`src/**`。
  - **改造要点**：
    - 8 页 × 2 视口的基线截图入库（固定 seed、固定字体、关闭动画）；差异阈值可配置（默认 0.1%）。
    - 与 `ui:screenshots`（README 图）分开，避免每次文案变化都重刷市场图。
  - **硬性验收标准**：
    - `task ui:regression` 首次生成基线，二次运行全绿。
    - 手工改一个 padding → 该页 diff 非零退出；恢复后绿（PR 附 diff 图）。
    - CI 可选步骤（`ui:screenshots` 已存在，不强制每次 PR）。

- [x] [Task 3.66] bundle 预算（-20%）+ code split + 旧 shim 清理
  - **执行模式**：并行 Batch M
  - **前置依赖**：Task 3.65、Batch A~I 全部合并
  - **目录权限**：允许删除已无引用的 shim（`components/monitor/*.tsx` 转发层、`patterns/{badges,confirm-dialog}.tsx` 转发层）、删除 `setOrDeleteParam`（引用清零后）、允许写入 `web/monitor-ui/vite.config.js`（split 配置）、`src/app/featureFlags.ts`（删除过期 flag）；严格只读：`src/features/**` 结构。
  - **改造要点**（机械批改，适用 §0.1 例外）：
    - 路由级 code split + 重内容懒加载；首屏 JS gzip 比 `Task 0.15` 基线下降 ≥20%（`07` Phase 2 退出标准）。
    - 删除所有已无引用的旧 shim 与过期 feature flag（页面默认已切新实现一个 release 后）；删除 `setOrDeleteParam` 与 `lib/monitor.ts` 的旧格式化包装（`FORMAT_MIGRATION.md` 全部迁移完成）。
  - **硬性验收标准**：
    - `task ui:measure`：`firstLoadJsGzipBytes` 相对基线下降 ≥20%（PR 附前后 JSON）。
    - `grep -rn "ui=legacy" src | wc -l` = 0（旧页保留策略到期）。
    - `grep -rn "setOrDeleteParam" src | wc -l` = 0。
    - `task ui:test` 全绿；`bun run build` 绿。

### 6.14 Phase 3 退出标准

- [x] Batch A~I 全部合并：Trace/Session/流量/概览/渠道/模型/路由/质量/系统 新页面为默认；旧页与其 shim 已删除，`?ui=legacy` 不再回退（与原文「flag 可回退一个 release」不同，属 3.8 的既定删除）。
- [x] 9 tab / 7 tab 消失；质量 7→3、系统 8→6；概览 8 KPI→4、4 图→2。（复核：trace 4 tab；质量 3；系统 6；概览源码注释与结构为 4 KPI + 2 图。）
- [x] 前 5 条路由的旧组件删除（`Task 3.8`/`3.12`/`3.19`/`3.32`/`3.36` 的删除清单全绿）。（复核：`components/monitor/{RequestList,SessionList,BreakdownList,SessionStepsPanel,CredentialMasks}.tsx` 与 `components/common/ChartsImpl.tsx` 均不存在。）
- [x] Batch J：keyset 深翻页 <300ms、总览 <1.5s、会话过滤 <500ms、不再全盘 walk、路由无写锁竞争。（复核：`bench:monitor` 1/100 数据集 p95 - traces 1.20ms、trace_detail 2.76ms、session_steps 6.43ms、sessions 8.10ms、overview 28.15ms，均远低于绝对预算；深翻页 correctness 由 keyset 走查测试守护、路由锁由 `Target.RWMutex` 并发测试守护；绝对预算不作 CI 硬门禁，见 `docs/DEVELOPMENT.md`。）
- [ ] Batch K：30 天零调用的下线项全部移除；对外契约按窗口执行，旧入口返回 `Sunset` 或 404。（墓碑与计数已上线，30 天窗口未到期，按用户决定不删除。）
- [ ] Batch L：`go test ./...` 覆盖率缺口关闭；golden/属性/兼容测试进 CI。（契约 golden 已进 CI；覆盖率缺口未关闭。）
- [ ] Batch M：axe critical = 0；无硬编码中文；bundle -20%；retention 运行；截图回归套件可用。（3.66 按用户结论结案为「首屏 20.6KB 已远低于 300KB」；axe/retention/截图未在本轮执行。）
- [x] 无 API/URL/MCP/CLI 破坏：`task test:contract` 全绿；`pkg/replay`、cassette 字节 golden 无变化。
- [ ] `07 §2.6` 预算达标或相对基线退化 ≤20%（`task bench:monitor`）。（p95 是墙钟数值，必须与录制 `baseline.json` 的同一台机器串行比较；本环境 arm64/24 核与基线不同源，实测 1.8–3.2 倍慢，不能作为回归结论。已把门禁改为 `task bench:monitor:gate`，需在基线同源机器或 CI runner 上重跑。）

---

## 7. 依赖拓扑

### 7.1 串行链（Phase 0 → Phase 2）

```mermaid
flowchart TD
    subgraph P0["Phase 0（52）"]
        P0A["0.1–0.10 安全网"] --> P0B["0.11–0.15 基线"]
        P0B --> P0C["0.28–0.33 解码收敛"]
        P0C --> P0D["0.34–0.38 两段式事务"]
        P0D --> P0E["0.43–0.45 cassette 读上限"]
        P0E --> P0F["0.46–0.49 数字先返回 + 决策门"]
        P0F --> P0G["0.50–0.52 条件项建表"]
        P0H["0.16–0.27 删冗余"] -.可与 P0E 之后交错.- P0F
    end
    subgraph P1["Phase 1（41）"]
        P1A["1.1–1.10 错误 + HTTP 底座"] --> P1B["1.11–1.13 cassette.Reader"]
        P1B --> P1C["1.14–1.19 读模型 + 查询契约"]
        P1C --> P1D["1.20–1.24 索引 + 契约门禁"]
        P1D --> P1E["1.25–1.31 Schema expand"]
        P1D --> P1F["1.32–1.38 架构收敛"]
        P1D --> P1G["1.39–1.41 Tokens + 原语裁决"]
    end
    subgraph P2["Phase 2（24）"]
        P2A["2.1–2.13 组件库"] --> P2B["2.14–2.15 实体层"]
        P2B --> P2C["2.16–2.20 壳层 + 读模型收口"]
        P2C --> P2D["2.21–2.24 旧实现清理"]
    end
    P0G --> P1A
    P0F --> P1C
    P1E --> P2A
    P1F --> P2A
    P1G --> P2A
```

> 说明：`P0H`（删冗余）不阻塞任何关键路径，但必须在 Phase 0 退出前完成。

### 7.2 并行批次依赖

```mermaid
flowchart LR
    P2["Phase 2 完成 + freeze tag"] --> A["Batch A Trace 详情"]
    P2 --> B["Batch B Session 详情"]
    P2 --> C["Batch C 流量列表"]
    P2 --> D["Batch D 概览/实时"]
    P2 --> E["Batch E 渠道"]
    P2 --> F["Batch F 模型"]
    P2 --> G["Batch G 路由"]
    P2 --> H["Batch H 质量"]
    P2 --> I["Batch I 系统"]
    P2 --> J["Batch J 后端读模型"]
    P0["Phase 0 计数 30d"] --> K["Batch K 下线"]
    P1 --> L["Batch L 补测试"]
    E --> G
    G --> E2["E: 3.26 移出路由面板"]
    A --> M["Batch M 收尾（A–I 合并后）"]
    B --> M
    C --> M
    D --> M
    E --> M
    F --> M
    G --> M
    H --> M
    I --> M
    J --> K
    K --> M
    L --> M
```

**批次内强制顺序**（其余任务可任意顺序）：

| 批次 | 内序 |
|---|---|
| A | `3.1` → `3.2` → `3.3` → `3.4` → `3.5`/`3.6` → `3.7` → `3.8` |
| B | `3.9` → `3.10` → `3.11` → `3.12` |
| C | `3.13` → `3.14` → `3.15` → `3.17`；`3.16`/`3.18` 可在 `3.13` 后任意 |
| D | `3.19` → `3.20` → `3.21` |
| E | `3.22` → `3.23` → `3.24`；`3.25` → `3.26`（`3.26` 需等 `3.30`） |
| F | `3.27` → `3.28`；`3.29` 需 `3.27` |
| G | `3.30` → `3.31` |
| H | `3.32` → `3.33`/`3.34` → `3.35`（`3.35` 需等 `3.36`） |
| I | `3.36` → `3.37` → `3.38` |
| J | `3.39`/`3.42`/`3.43`/`3.44` 任意；`3.40`/`3.41` 在 `3.45` 之后 |
| K | `3.46`/`3.47`/`3.48`/`3.49` 任意；`3.50`/`3.51`/`3.52` 需窗口到期 |
| L | 任意 |
| M | 严格串行 `3.60` → `3.66` |

### 7.3 跨批次协调点（必须由集成负责人裁决）

| 协调点 | 涉及 | 规则 |
|---|---|---|
| `entities/**` 变更 | 所有前端批次 | 只读；需要新能力 → 提"依赖补齐"，在 Phase 2 补，不在 Phase 3 改 |
| Trace 详情 tab 数被引用 | A、C、H | C/H 不在自己的页面里复制 trace 详情；只链接 |
| 渠道页路由面板 | E、G | E 只删引用（`3.26`），G 负责搬家（`3.31`）；G 先合并时 E 可直接删 |
| DataHealth / lineage | H、I | H 删本地入口（`3.35`），I 承接（`3.36`）；`3.35` 显式依赖 `3.36` |
| 项目识别健康 | C、I | C 删本地入口（`3.17`），I 承接（`3.38`） |
| 别名语义 | F、G | 只出现在 Models 的 Aliases tab（`3.29`）；Routing 页不重复实现 |
| 回填端点收敛 | I、J | I 只改入口（`3.38`），J 收敛 API（`3.44`） |
| `09_task_checklist.md` | 全部 | 只有集成负责人可改；执行 Agent 只读 |

---

## 8. 全局验收命令矩阵

> 每个任务的 `硬性验收标准` 至少命中本表一行；跨阶段门禁按阶段取并集。

### 8.1 Go

| 用途 | 命令 | 预期 |
|---|---|---|
| 编译 | `go build ./...` | 退出码 0 |
| 单包测试 | `go test ./<pkg> -run <Test> -count=1` | PASS |
| 包竞态 | `go test -race ./<pkg> -count=1` | PASS |
| 全量快速门禁 | `task check:quick` | fmt + lint + short 全绿 |
| 全量测试 | `task test` | 全部 PASS |
| 契约门禁 | `task test:contract` | 8 组 `[contract] ... OK` |
| 解码门禁 | `task lint:decoders` | 退出码 0 |
| HTTP client 门禁 | `task lint:httpclients` | 退出码 0 |
| UI token 门禁 | `task lint:ui-tokens` | 退出码 0 |
| Postgres 集成 | `TRAJECTA_TEST_POSTGRES_DSN=... go test -p 1 -count=1 ./internal/store ./internal/appdbmigrate` | PASS |
| 基准 | `task bench:monitor` | 4 端点 p50/p95 写入 `out/latest.json` |
| 退化门禁 | `go test ./internal/benchmonitor -run TestBaselineBudget -count=1` | 退化 ≤20% |
| 生成物 | `task generate:secretmask` / `task generate:ent` | 只有生成文件变化 |

### 8.2 前端

| 用途 | 命令 | 预期 |
|---|---|---|
| 类型 | `cd web/monitor-ui && bun run typecheck` | 0 error |
| Lint | `bun run lint` | 0 error |
| 单测 | `bun run test:unit` | PASS |
| 浏览器 smoke | `bunx playwright test tests/route-smoke.spec.js` | PASS |
| 全量 UI | `task ui:test` | typecheck + lint + unit + smoke 全绿 |
| 度量 | `task ui:measure` | `out/latest.json` 字段齐全 |
| 截图回归 | `task ui:regression` | 二次运行 diff = 0 |
| 构建 | `bun run build` | dist 生成 |

### 8.3 契约与数据

| 用途 | 命令 | 预期 |
|---|---|---|
| replay golden | `go test ./pkg/replay -run TestGolden -count=1` | PASS |
| cassette 字节 | `go test ./internal/recorder -run TestCassetteBytesGolden -count=1` | PASS |
| SSE 顺序 | `go test ./internal/proxy -run TestSSEOrderGolden -count=1` | PASS |
| API JSON | `go test ./internal/monitor -run TestAPIGolden -count=1` | PASS |
| MCP schema | `go test ./internal/mcpserver -run TestToolSchemaSnapshot -count=1` | PASS |
| CLI 快照 | `go test ./internal/cli -run TestCLIContractSnapshot -count=1` | PASS |
| 迁移 | `task migrate:db:up` | 空库成功 |
| parity | `go test ./internal/appdbmigrate -run TestSchemaParity -count=1` | PASS |

### 8.4 全文 grep 门禁（应全部为 0）

```bash
task lint:decoders   # 白名单固定 4 处，其余必须为 0
grep -rn "http.Error(" internal/monitor internal/proxy --include=*.go | grep -v _test | wc -l
grep -rn "os.ReadFile" internal/monitor internal/audit internal/sessionsteps internal/trajectory --include=*.go | grep -v _test | wc -l
grep -rn "PANEL_HEAD\|PANEL_BODY\|SECTION_TITLE" web/monitor-ui/src | wc -l
grep -rn "z-\[" web/monitor-ui/src | wc -l
grep -rn "setOrDeleteParam" web/monitor-ui/src | wc -l
grep -rn "ParseLogFile\|ParsedData" internal --include=*.go | grep -v _test | wc -l
```

---

## 9. 风险、冲突与回滚

### 9.1 停止线（任一命中即停，不允许"先合并再说"）

1. 契约测试失败或 `pkg/replay` golden 变化；
2. `task bench:monitor` 相对基线退化 >20%；
3. 迁移在测试库无法 30 分钟内完成；
4. 任何 cassette 字节变化；
5. 新代码引入第二套 HTTP client / 错误格式 / 状态库 / 表格实现；
6. 新增派生表未登记进 `Task 1.29` 的注册表；
7. 新增 `ON CONFLICT` 缺少 `builder_version` 护栏；
8. 页面预览/摘要未过遮蔽就落库；
9. 并行任务写到自己 `目录权限` 之外的文件。

### 9.2 任务级风险与回滚

| 任务 | 风险 | 缓解 | 回滚 |
|---|---|---|---|
| `0.5`~`0.9` | golden 把错误行为固化 | golden 只覆盖当前行为；新增行为必须显式 `-update` 并说明 | 删除 golden 文件（不影响生产） |
| `0.24` | 干净 clone 无法 `go build`（embed 缺文件） | 保留占位 `index.html`；CI 先构建 UI | 恢复被删产物（`git revert`） |
| `0.28`~`0.32` | 解码上限把合法大 body 挡掉 | 上限按端点分级（1/8 MiB），超限 413 有明确文案 | 调大上限（配置或常量） |
| `0.34`~`0.38` | 两段式事务把 observation 与 derived 绑死，单点失败面变大 | derived 失败整体回滚但 job 可 requeue；findings 独立 | 切回 `SaveObservation` + `PersistTraceDerivations`（旧路径保留一个 release） |
| `0.50`~`0.52` | 时间线/预览写入放大；retention 后不可重建 | 会话粒度、128 KiB 上限、`truncated` 回退；retention 连带清理 | `DROP TABLE`（未删 cassette 前） |
| `1.25`~`1.27` | CHECK 约束卡住历史脏值写入 | 先清洗再加约束；down 只删约束 | 删除 CHECK |
| `1.32` | 删 `pkg/route` 改变评分 | 行为测试 + `Explain` 一致性 | `git revert`（包删除可恢复） |
| `2.19` | 删 `parser.go` 改变详情形状 | `TestAPIGolden` + 字段 diff 测试 | 恢复文件（`git revert`） |
| `3.x` 页面 | 新页面交互缺失 | 旧页面 flag 保留一个 release；Playwright smoke | `?ui=legacy` |
| `3.50`/`3.52` | 删除 legacy 引擎/rename 死表后回滚成本高 | 窗口 + 计数 + `_deprecated_` 观察 | rename 回滚；不依赖 down migration |
| `3.60` | retention 误删 | `--dry-run` 必跑；先按天分批；`pg_dump`/cassette 备份确认 | 停止定时任务；从备份恢复 |

### 9.3 冲突处理流程（Phase 3）

```text
发现锁外文件必须改
  → 提"依赖补齐"issue（描述 + 影响批次）
  → 集成负责人在对应串行阶段补，或指定一个批次独占该文件
  → 其他批次 rebase，并用 grep 证明引用已切换
  → 不允许两个批次同时改同一文件的两个副本
```

---

## 10. 统计与维护

### 10.1 计数（截至 v1）

| 分组 | 任务数 | 说明 |
|---|---:|---|
| Phase 0（串行） | 52 | 安全网 10 + 基线 5 + 删冗余 12 + 致命错误 18 + 统计页/决策门 4 + 条件项 3 |
| Phase 1（串行） | 41 | 错误 5 + HTTP 5 + cassette 3 + 读模型/契约 6 + 索引/门禁 5 + Schema 7 + 架构 7 + Tokens 3 |
| Phase 2（串行） | 24 | 组件库 13 + 实体层 2 + 壳层/视图层 4 + 会话读模型 1 + 清理 4 |
| Phase 3 · Batch A | 8 | Trace 详情 |
| Phase 3 · Batch B | 4 | Session 详情 |
| Phase 3 · Batch C | 6 | 流量列表 |
| Phase 3 · Batch D | 3 | 概览与实时 |
| Phase 3 · Batch E | 5 | 渠道 |
| Phase 3 · Batch F | 3 | 模型 |
| Phase 3 · Batch G | 2 | 路由 |
| Phase 3 · Batch H | 4 | 质量与安全 |
| Phase 3 · Batch I | 3 | 系统 |
| Phase 3 · Batch J | 7 | 后端读模型与运维 |
| Phase 3 · Batch K | 7 | 下线与删除 |
| Phase 3 · Batch L | 7 | 独立模块补测试 |
| Phase 3 · Batch M | 7 | 收尾校验 |
| **合计** | **183** | 串行 117 + 并行 66 |

### 10.2 维护规则

1. **勾选**：只由集成负责人在任务合并后勾选，并在行尾追加 `（merged <sha>）`；执行 Agent 不改本文件。
2. **拆分**：任务超过 5 个生产文件（机械批改除外，见 §0.1）或验收命令依赖后续任务时，必须拆成 `X.Ya`/`X.Yb` 并更新 §10.1 计数；**不允许**通过放宽验收标准来"变小"。
3. **合并**：两个任务如果总是同一 PR 且验收命令互相包含，可以合并，但必须保留至少一条独立可跑的验收命令。
4. **新增**：任何偏离 06/07/08 的新任务，必须在 §2 追溯表里登记来源；无来源的任务不得进入清单。
5. **过期**：`07` 是决策记录，若其某条在本清单执行前已被代码推翻，先更新 `07`（ADR 追加）再改任务，不允许"按清单硬做"。
6. **季度归档**：与 `00_INDEX.md` §6 一致，若本清单超过一个季度未更新，整体归档，不再作为执行依据。
