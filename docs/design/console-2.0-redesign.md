# Trajecta 前端改造方案（Console 2.0）

> 本文是**设计依据**（配色、布局、信息架构、差距分析）。
> 阶段拆解、任务台账与当前进度见同目录 [console-2.0-plan.md](./console-2.0-plan.md)。

> **实施进度（本分支 `feat/monitor-console-2`）**
>
> | 阶段 | 状态 | 说明 |
> |---|---|---|
> | P0 设计基座 | ✅ 已完成 | tokens 表面步进重排（canvas→surface-1 1.10:1）、新增 `--data-1..4` 与行高 token；补齐 surface/panel、badge、sparkline、metric-tile、sheet、data-table 六个原语 |
> | P1 骨架与实时 | ✅ 已完成 | 新顶栏（面包屑 + 连接状态 + 主题开关）；`/live` 实时页；`/traces` 表格化（列开关、快捷筛选、虚拟滚动、j/k/Enter）；行点击检查器抽屉；命令面板支持 trace/session/channel/model 对象跳转 |
> | P2 Trace 详情 | ⏭ 沿用 | 会话流（reasoning 折叠、tool 配对、失败标记）与 9 个 tab 已由现有实现承载；本阶段未做三栏重排，避免破坏既有定位/高亮链路 |
> | P3 其余页面 | ⏭ 部分 | 颜色/密度/字体由 token 自动继承；渠道/模型/质量/系统页未逐页重排 |
> | P4 清理 | ⏳ 待办 | legacy CSS 仍在（11,678 行），入口 chunk 983 kB（gzip 271 kB）；文档与 Playwright 断言已同步 |
>
> 验证：`tsc --noEmit` 通过；`node --test` 346 项通过；`vite build` 通过；Playwright 冒烟套件 **208 passed / 4 skipped / 0 failed**（desktop + mobile）。

> 结论先行：**不需要换框架**。现在的前端已经是 2026 年的主流选型（React 19 + Vite + Tailwind v4 + TanStack Query + Radix/shadcn 风格原语），问题不在"技术落后"，而在三件事：
> 1. **没有设计层级**——11,678 行手写 CSS 与 292 行 token 并存，页面靠"卡片套卡片"和 8 个等权瓷砖堆叠信息；
> 2. **没有"活的"界面**——代理是一个实时系统，但 UI 里没有一个"现在正在发生什么"的视图，实时通道只被用来做缓存失效；
> 3. **信息架构靠 tab 硬扛**——单页最多 9 个 tab（trace 详情），10 个导航项，用户必须先记住"功能在哪个 tab"才能开始工作。
>
> 改造的核心是：**保留现有技术栈与业务逻辑资产，重做设计语言、布局骨架与信息架构，把"证据链"和"实时流"做成一等公民。**

---

## 1. 后端在做什么：Trajecta 的业务链路

### 1.1 一句话定位

Trajecta 是一个**本地优先的 LLM API 录制 / 回放代理**：SDK 把 `base_url` 指向它，它按 OpenAI / Responses / Anthropic Messages / Gemini 等协议族转发到真实上游，把**原始 HTTP 交换逐字节落盘成 `.http` cassette**，再把 cassette 解析成可查询的索引（trace / session / observation / finding / 资源 / 项目），供 Monitor UI 与 MCP 消费。

三个核心用例：

| 用例 | 说明 |
|---|---|
| 开发期路由 | 应用代码不改，SDK 流量经过代理，获得多上游、重试、粘性路由、凭据遮蔽 |
| 单测回放 | `pkg/replay` 直接吃 cassette，测试不联网、不花钱、结果确定 |
| 排障取证 | 一次请求的"客户端原始字节 / 发往上游的字节 / 路由决策 / 遮蔽对 / 解析结论"全部可下钻 |

### 1.2 端到端链路（一次请求的 14 步）

| # | 阶段 | 做什么 | 关键位置 |
|---|---|---|---|
| 1 | 入口 | `/healthz` 免认证、body 上限、模型列表短路 | `internal/proxy/handler.go` `ServeHTTP` |
| 2 | 归一化 | 请求体只读一次并注入 `stream_options.include_usage` | `readAndNormalizeRequestBody` |
| 3 | Responses 分流 | `/v1/responses` 判定 native 直通 or 本地 runtime | `responsesRoutingDecision` |
| 4 | 前置限流 | 选中渠道之前先限流 | `acquirePreSelectionLimit` |
| 5 | 路由选择 | 候选过滤 → 健康 → native 优先 → sticky → 打分 | `internal/router` `SelectWithBody` |
| 6 | 请求变换 | 固定序：alias 改写 → recordBody → 协议转换 → 遮蔽 → wire | `internal/gateway` `RequestTransform.Apply` |
| 7 | 建 cassette | 写请求头 + recordBody，0600/0700，harness 分类 | `internal/recorder` `PrepareLogFileWithOptionsAndBody` |
| 8 | 事件 | selection / route_plan / classified / candidates / sticky / secret.masked | `routingDecisionEvents` |
| 9 | 故障注入 | 可选 chaos | `internal/chaos` |
| 10 | 发上游 | 按协议选 URL、注入认证与出站代理 | `sendUpstreamRequestWithPath`、`BuildURLForProtocol` |
| 11 | 失败重试 | 30s 预算、指数退避、排除已试目标 | `SelectWithExclusion`、`retryEvent` |
| 12 | 响应回写 | 转回客户端协议 → Restorer → UsageSniffer → 客户端 + 落盘 | `writeUpstreamResponse`、`ResponsePipeline` |
| 13 | 异步收尾 | prelude 落盘（临时文件 + rename）、索引 upsert、遮蔽审计、解析入队 | `SubmitLogFile` |
| 14 | 结算派生 | 健康/熔断、观察解析、轨迹/步骤 | `router.Complete`、`observeworker` |

### 1.3 管理面（Monitor）能力地图

Monitor 是嵌进同一个二进制的 SPA + API（`//go:embed ui/dist/*`），共约 **116 个 `/api/*` 路径**。按用户任务分组：

| 分组 | 代表端点 | 服务页面 |
|---|---|---|
| 概览 | `GET /api/overview?sections=traffic\|health` | 概览 |
| 流量 | `GET /api/traces`、`GET /api/sessions` | 流量（请求/会话/项目） |
| trace 详情 | `GET /api/traces/{id}`、`/raw`、`/observation`、`/xir`、`/trajectory`、`/session-steps`、`/findings`、`/secret-masks`、`/resources`、`/performance`、`/download`；`POST /reparse`、`/repair-usage`、`/reanalyze` | trace 详情 9 个 tab |
| 事件 | `GET /api/events`、`events/summary`、`events/stream`(SSE)、`events/ws`(WS)；`POST events/{id}/read\|resolve\|ignore` | 事件 |
| 渠道 | `GET|POST /api/channels`、`PATCH|DELETE /api/channels/{id}`、`POST /{id}/probe`、`GET|POST /{id}/models`、`PATCH /{id}/models/batch`、`GET /api/catalog/providers` | 渠道列表/详情 |
| 模型 | `GET /api/models`、`model-square`、`model-aliases`、`POST provider-model-detect`、`provider-model-test` | 模型（广场/用量） |
| 路由 | `POST /api/routing/inspect`（dry-run）、`GET|PATCH /api/settings/routing`、`GET /api/upstreams` | 渠道页高级卡片 |
| 质量 | `GET /api/findings`、`secret-masks`、`xir/structure`、`analysis/jobs`、`projects`、`projects/detection`；`secret-suppressions`、`secret-mappings` | 质量（7 tab） |
| 插件 | `GET /api/plugins`、`PATCH /api/plugins/{id}`、`detector-plugins`、`/stats`、`/secretmask/test` | 插件 |
| 系统 | `system/runtime|db|slow-queries|host`、`settings/network-proxy|rates-alerts|analysis-queue`、`tls/certificate`、`responses/function-executors` | 系统（8 tab） |
| 访问 | `GET|POST /api/auth/tokens`、`GET /api/about` | 接入 |

### 1.4 数据模型（哪些是事实源）

| 层 | 表 | 含义 |
|---|---|---|
| **事实源** | `logs`、`upstream_exchanges`、`credential_mask_audits`、`system_events`、`analysis_runs`、Responses 状态表 | 随 bundle 迁移，不可从 cassette 重建 |
| **配置** | `channel_configs`、`channel_models`、`model_aliases`、`model_catalog`、`project_aliases`、`app_settings`、`users`、`api_tokens` | 运营写入，走 `ConfigurationTransaction` |
| **派生** | `trace_observations`、`trace_findings`、`parse_jobs`、`analysis_jobs`、`session_summaries`、`resources`、`trace_resources`、`trace_projects`、`session_projects` | 可从 cassette 重建，不迁移 |
| **原始证据** | `.http` cassette 文件 | 回放与详情页的事实源，DB 只是索引 |

### 1.5 对前端的硬约束（设计不能违背）

| 约束 | 前端含义 |
|---|---|
| cassette 永不截断/改写 | 「原始数据」是**取证视图**，不能提供"脱敏版"；容量耗尽时 UI 要显示"已停止录制"告警 |
| 遮蔽保形（等长、同前缀/标点/字母表） | 原始 body 与上游 wire 是**两个变量**，必须并列展示，不能合并成一段"最终内容" |
| 假值不可逆（本地 seed + bbolt 映射） | real→fake 只在受保护的映射页出现；cassette 内只有规则名与偏移 |
| `minimal_cassette` 无 events/usage | 列表与统计必须读 DB 索引，否则会显示 0ms/0 token |
| DB 是派生索引、文件是事实源 | 列表/聚合走 DB，详情/原始/回放走文件；冲突以文件为准 |
| 流式 restorer 在 sniffer 之下 | 流式预览可能滞后一个 stand-in 长度，这是预期行为，UI 不要把它画成"丢包" |

---

## 2. 目标形态：Console 2.0

### 2.1 设计定位

> **不是管理后台，是 LLM 流量的黑匣子 + 调度台。**

用户是工程师，一坐几小时，屏幕上是高密度数据。参考坐标：Linear（密度 + 键盘）、Vercel/Geist（中性 + 等宽）、Anthropic Console（暖中性 + 克制）、Langfuse / Helicone / Portkey（trace 表格）、Raycast（命令优先）。

**三条设计原则：**

1. **Evidence over aggregation（证据优先）**：任何聚合数字都能无损下钻到原始字节；URL 即状态，可收藏可分享。
2. **Live is a first-class citizen（实时是一等公民）**：必须一眼看到"此刻"的请求流、在途、健康抖动、队列积压。
3. **Density with rhythm（有节奏的密度）**：暗色画布 + 分层表面 + 1px 发丝线；用留白分组，不用卡片套卡片。

**要避开的"AI 味"**：紫色渐变、玻璃拟态铺满背景、发光边框、emoji 图标、无意义的大圆角。这是大多数"AI 生成后台"显得廉价的原因。Trajecta 的暖石墨 + 信号铜是它区别于一堆蓝色 SaaS 的资产，**保留并强化，而不是推翻**。

### 2.2 视觉语言（可直接落地的 token）

#### 配色（暗色为默认）

| 语义 | 现值 | 建议值 | 理由 |
|---|---|---|---|
| `--bg-canvas` | `#0b0b0c` | `#08080a` | 再压一档，让表面浮起来 |
| `--surface-1` | `#131312` | `#141417` | 与画布步进从 1.04:1 提到 ~1.09:1 |
| `--surface-2` | `#191917` | `#1b1b1f` | 三级台阶拉开 |
| `--surface-3` | `#201f1c` | `#232327` | 用于 hover/选中底 |
| `--border-subtle` | `#2a2825` | `#26262b` | 发丝线，冷一点更"仪器" |
| `--border` | `#3a3732` | `#35353c` | 控件边 |
| `--border-strong` | `#4d4841` | `#4a4a52` | 可发现边界 |
| `--text-primary` | `#f2eee6` | `#f4f1ea` | 保持暖白 |
| `--text-secondary` | `#b8b1a5` | `#a8a29a` | 略降，拉开层级 |
| `--text-tertiary` | `#8f887c` | `#7d7873` | 说明文字 |
| `--accent` | `#ff9b73` | 不变 | 信号铜：录制/在途/主操作 |
| `--accent-solid` | `#c24a22` | 不变 | 实心填充 |
| **新增** `--data-1..4` | — | `#7dd3fc` / `#c4b5fd` / `#86efac` / `#fcd34d` | **图表专属色板**，与状态色解耦 |
| `--success` | green-11 | 不变 | 成功 |
| `--warning` | amber-11 | 不变 | 降级 |
| `--danger` | red-11 | 不变 | 失败 |
| `--info` | cyan-11 | 不变 | 信息 |
| `--violet` | violet-11 | 不变 | 本地 Responses runtime |

浅色主题保持"暖纸"方向（`--bg-canvas: #f4f1ea`、`--surface-1: #fcfaf6`），只把表面步进同步拉开。

> 关键改动不是换色，而是**给图表一个独立色板**。现在图表序列只能挤用状态色，`tokens.css` 的注释里已经承认"accent 不能同时表达 good/bad"，但没有给数据色让位。

#### 字体

```css
--font-sans: "Geist", "Inter", ui-sans-serif, system-ui, "PingFang SC", "Noto Sans SC", sans-serif;
--font-mono: "Geist Mono", "JetBrains Mono", ui-monospace, "SFMono-Regular", monospace;
/* 层级：11 / 12 / 13 / 14 / 16 / 20 / 24 / 32 */
/* 字重：400 正文 / 500 标签 / 600 标题 */
/* 数字：全局 tabular-nums（已有，保留） */
```

#### 密度与形状

```css
--space-1..8: 4 / 8 / 12 / 16 / 24 / 32;   /* 去掉 20/40 两个非 4 倍数 */
--radius-sm: 6px;  --radius-md: 8px;  --radius-lg: 12px;  --radius-xl: 16px;
--row-h: 36px;      /* 紧凑表格 */
--row-h-comfortable: 44px;
--page-gutter: 24px;
--grid-gap: 16px;
```

#### 动效

```css
--dur-fast: 120ms; --dur-base: 180ms; --dur-slow: 280ms;
--ease-out-soft: cubic-bezier(0.22, 1, 0.36, 1);  /* 已有，保留 */
```

只允许三类动效：① 列表进入 stagger 30ms；② 浮层 scale(0.98)+fade；③ 实时脉冲（2s 呼吸）。全部受 `prefers-reduced-motion` 约束（现有 `MotionProvider` 已具备）。

### 2.3 布局骨架

```
┌────────────────────────────────────────────────────────────────────────────┐
│ 顶栏 56px:  [项目/工作区 ▾]  [面包屑]        ● Live  ⌘K  ☀/☾  [头像]      │
├──────────┬─────────────────────────────────────────────────┬───────────────┤
│ 侧栏     │  内容区（max 1600px, 24px gutter, 12 栅格）      │ 检查器抽屉     │
│ 248px    │                                                 │ 480px（按需）  │
│ 可折叠   │  ┌───────────────────────────────────────────┐  │               │
│ 72px     │  │ 页头：标题 + 全局控件（窗口/筛选/主操作）  │  │  选中对象的    │
│          │  ├───────────────────────────────────────────┤  │  证据面板      │
│ 分组:    │  │ 主体                                       │  │               │
│ 监控     │  │                                           │  │               │
│ 配置     │  │                                           │  │               │
│ 系统     │  └───────────────────────────────────────────┘  │               │
└──────────┴─────────────────────────────────────────────────┴───────────────┘
```

要点：

- **顶栏**承载"我在看什么"（项目/会话/trace 面包屑）与全局状态（实时连接、⌘K、主题、账号）。
- **侧栏**保持 10 项，但分三组并加"未读/异常"角标；折叠后 72px。
- **检查器抽屉**是关键新增：列表页点行不跳页，右侧滑出 480px 证据面板（原始片段、路由决策、遮蔽对），复杂对象才"展开为整页"。
- 内容区最大 1600px，避免 4K 屏上的长行。

### 2.4 信息架构（新导航）

保留 10 项，但**把"概览"升级为"实时"**，并把 tab 从"功能仓库"改成"同一对象的不同视角"：

| 组 | 入口 | 路由 | 说明 |
|---|---|---|---|
| 监控 | **实时 Live** | `/live` | 新增。请求流 + 在途 + 健康 + 队列 + 事件，一屏 |
| 监控 | 流量 | `/traces` | 请求表格（默认）/ 会话 / 项目 |
| 监控 | 事件 | `/events` | 收件箱（保留） |
| 监控 | 质量 | `/quality` | 发现项收件箱 / 遮蔽 / 抑制 / 血缘 / 队列 / XIR |
| 配置 | 渠道 | `/channels` | 卡片网格 + 详情（连接、模型、路由高级） |
| 配置 | 模型 | `/models` | 广场（bento）/ 用量 |
| 配置 | 插件 | `/plugins` | 市场式网格 |
| 配置 | 接入 | `/connect` | 接入向导 + Token |
| 系统 | 系统 | `/system` | 健康仪表盘（不是表单堆） |
| 系统 | 关于 | `/about` | 构建信息 |

**关键变化**：`/overview` → `/live`。概览页现在是"8 个等权瓷砖 + 4 张折线 + 6 个分布 + 4 个待办队列"，信息没有主次；实时页把它重排成"现在 → 趋势 → 需要人看"三段。

### 2.5 关键页面蓝图

#### ① 实时 `/live`（新增，最高优先级）

```
┌──────────────────────────────────────────────────────────────────────┐
│ 实时   ● 正在接收   [⏸ 暂停] [窗口 15m ▾] [清空]                    │
├───────────────────────────────────┬──────────────────────────────────┤
│ 请求流（倒序，虚拟滚动）           │ 在途 12    RPM 84   TPM 41.2k   │
│ ┌───────────────────────────────┐ │ ┌──────────────────────────────┐ │
│ │ 14:32:07  POST /v1/chat  gpt-5│ │ │ 渠道健康  ●●●●●○○●  2 降级   │ │
│ │ 200  1.2s  1.1k tok  [▁▂▅▇▃]  │ │ │ 队列      fresh 3  backfill 41│ │
│ ├───────────────────────────────┤ │ │ 最近事件  ⚠ rate_breach ×3    │ │
│ │ 14:32:05  POST /v1/messages   │ │ │            🔴 upstream 502 ×1  │ │
│ │ 429  0.3s  —         [▁▁▁▁▁]  │ │ └──────────────────────────────┘ │
│ └───────────────────────────────┘ │ 延迟分布  p50 ▁▃▅▆▇  p95 ▂▄▆█   │
│                                   │ TTFT 趋势  ╭─╮   ╭╮                │
└───────────────────────────────────┴──────────────────────────────────┘
```

- 行内 sparkline 是"这次请求的耗时形状"，比数字更快识别异常。
- 失败行用左侧 2px 红条 + 图标，不靠颜色单独承载。
- 暂停后仍然接收，只是不自动滚动（避免读一半被顶走）。

#### ② 流量 `/traces`（表格化）

```
┌──────────────────────────────────────────────────────────────────────┐
│ 流量  [请求 50] [会话] [项目]        [筛选 ▾] [列 ▾] [密度] [导出]   │
├──────────────────────────────────────────────────────────────────────┤
│ ● 全部 429 12   ● 失败 8   ● 慢 >5s 3   ● 流式 21   [保存视图 +]     │
├────┬──────────┬────────┬──────┬───────┬──────┬─────────┬─────────────┤
│    │ 时间     │ 模型   │ 渠道 │ 状态  │ 耗时 │ Token   │ 会话        │
├────┼──────────┼────────┼──────┼───────┼──────┼─────────┼─────────────┤
│ ▸  │ 14:32:07 │ gpt-5  │ openai│ 200  │ 1.2s ▁▂▅▇│ 1.1k    │ s-8f2a …    │
│ ▸  │ 14:32:05 │ qwen3  │ ali  │ 429  │ 0.3s ▁▁▁▁│ —       │ s-1c9b …    │
└────┴──────────┴────────┴──────┴───────┴──────┴─────────┴─────────────┘
    ↑ 点击行 → 右侧 480px 检查器滑出（不跳页）
```

- 用 `@tanstack/react-table` + `@tanstack/react-virtual`：列可配/可固定/可排序，5 万行不卡。
- Faceted filter chips（点 `429` 直接过滤），筛选状态全部进 URL。
- 键盘：`j/k` 移动、`Enter` 打开、`Esc` 关闭检查器、`空格` 标记。
- 行高两档（36/44），密度可切换。

#### ③ Trace 详情（三栏 IDE 布局）

```
┌────────────────────────────────────────────────────────────────────────────┐
│ ← 流量 / trace 8f2a…   POST /v1/chat/completions   ● 200  1.2s  1.1k tok │
├────────────┬──────────────────────────────────────────┬────────────────────┤
│ 步骤账本   │ 会话                                      │ 检查器             │
│ 260px      │                                          │ 320px              │
│            │ ┌──────────────────────────────────────┐ │ 路由                │
│ ▾ 第1轮    │ │ user  …                              │ │ 选中 openai/gpt-5  │
│   ✓ 14:32  │ ├──────────────────────────────────────┤ │ 候选 3 → 排除 1    │
│   ✓ 14:32  │ │ assistant  …                         │ │  sticky HIT        │
│ ▾ 第2轮    │ │  ▸ reasoning (128 tok)  [展开]       │ │ 健康 ● 正常        │
│   ✓ 14:32  │ │  ┌ tool_call get_weather(id=1) ┐     │ │────────────────────│
│   ✗ 14:33  │ │  └ tool_result 200 · 42ms     ┘     │ │ 遮蔽 2 对          │
│ 第3轮      │ │ assistant  最终回答                   │ │ sk-… → sk-…        │
│            │ └──────────────────────────────────────┘ │────────────────────│
│ [时间轴]   │                                          │ 原始 headers       │
└────────────┴──────────────────────────────────────────┴────────────────────┘
顶部 tab: 会话 · 轨迹 · 统计 · 工具 · 资源 · 审计 · 原始
```

- 左栏是**可点击的 turn/step 账本**，失败步骤红标，当前步骤高亮；点任意步骤中间栏滚动定位。
- 中栏是 **agent 原生消息流**：reasoning 折叠、tool_call 与 tool_result 按 `call_id` 配对成一张卡、错误内联、长文本折叠为信息性预览。
- 右栏是**证据检查器**：路由决策（候选/排除原因/sticky）、健康、遮蔽对、usage、原始 headers。切 tab 时右栏内容跟着变。
- 顶部保留 7 个 tab（会话/协议/轨迹/统计/工具/审计/资源/原始 → 合并为 7 个），但**不再整页切换**，而是中栏切换 + 右栏联动。

#### ④ 会话 `/sessions`

会话卡片列表（标题、轮次、模型、时长、失败标记、最后一条消息预览）+ 右侧 ATIF 轨迹时间线（turn 边界、工具耗时、TTFT）。支持"导出会话轨迹"。

#### ⑤ 渠道 `/channels`

卡片网格：健康点、延迟 sparkline、模型 chips、协议徽章、优先级、额度/计划。点击 → 详情页（连接测试、模型表、探测、路由高级卡片、dry-run Explain）。

**路由 Explain 可视化**（现在埋在渠道页底部）：

```
请求 gpt-5 · stream · tools=3
   ↓
候选 4  ──✗ qwen3    unsupported_model
        ──✗ zai      target_probation_full (12s)
        ──✓ openai   score 0.82  ← 选中
        ──✓ azure    score 0.61
   ↓
sticky: MISS → bind(openai) · 预算 30s · 重试 0
```

#### ⑥ 模型 `/models`

Model Square 改为 bento 卡片：模型名 + 厂商 + 能力徽章（chat/responses/messages/gemini/stream/tools/vision）+ 可用渠道数 + 最近成功率 + 价格。点卡片 → facts card + 用量趋势 + 别名。

#### ⑦ 质量 `/quality`

**收件箱式** findings：按 severity 分组、可批量"已读/忽略/抑制"、右侧定位预览、一键跳到 trace 的会话页并高亮字节。遮蔽映射 / 抑制名单 / 血缘 / 队列 / XIR 结构作为次级 tab。

#### ⑧ 插件 `/plugins`

市场式网格：图标、厂商、区域、启用开关、冲突提示（409 `plugin_in_use` 时用抽屉列出受影响渠道）。

#### ⑨ 系统 `/system`

从"8 个表单 tab"改为**健康仪表盘**：每张卡 = 状态 + 迷你趋势 + 一个主操作。主机 / 进程 / 数据库 / 慢查询 / 队列 / TLS / 出站代理 / 服务端工具。

#### ⑩ 接入 `/connect`

向导：**选 harness（Claude Code / Codex / SDK / 自定义）→ 给出 base_url + 环境变量片段 + 一键复制 → 验证连通**。Token 管理作为第二 tab。

### 2.6 技术栈与组件

| 层 | 选型 | 现状 | 动作 |
|---|---|---|---|
| 框架 | React 19 + Vite + react-router 7 | ✅ 已有 | 保持 |
| 数据 | TanStack Query 5 | ✅ 已有 | 保持 |
| 样式 | Tailwind v4 + CSS 变量 token | ⚠️ 双轨 | **删除 legacy 层** |
| 组件 | shadcn/ui 风格原语（Radix） | ⚠️ 部分 | 补齐 table / command / sheet / drawer / tooltip / form |
| 表格 | `@tanstack/react-table` + `virtual` | ❌ | 新增 |
| 命令 | `cmdk` 或自研 | ⚠️ 自研 | 升级为对象跳转 |
| 图表 | recharts（大数据）+ 自绘 SVG sparkline | ⚠️ 单一 | 保留 recharts，新增轻量 sparkline |
| 动效 | `motion` | ✅ | 保持 |
| 提示 | `sonner` | ✅ | 保持 |
| 国际化 | i18next | ⚠️ 2×2000 行单文件 | 拆按页面命名空间 |

---

## 3. 现状差距分析

### 3.1 现状事实（可核对）

| 指标 | 数值 | 来源 |
|---|---|---|
| JS/TS 代码 | 30,737 行 | `find src … \| wc -l` |
| CSS 代码 | **11,678 行** | `src/styles.css` 5,048 + `pages` 1,595 + `console` 1,422 + `components` 1,359 + `layout` 815 + `xir` 791 + `tokens` 292 |
| 导航项 | 10 项（3 组） | `src/lib/nav.js` |
| trace 详情 tab | **9 个** | `TraceDetailPage.jsx:172-182` |
| 系统页 tab | 8 个 | `SystemPage.jsx:31-39` |
| 质量页 tab | 7 个 | `QualityPage.jsx` |
| 入口 chunk | ~923 kB（gzip ~252 kB） | `docs/MONITOR_GUIDE.md` 前端实现节 |
| 图表 chunk | 369.84 kB（gzip 106.87） | 同上 |
| TS 覆盖 | 仅 `src/**/*.ts(x)`，44 个 `.jsx` 未检查 | `tsconfig.json` 注释 |
| 列表分页 | 固定 `PAGE_SIZE = 50`，无虚拟化 | `RequestsPanel.jsx:17` |

### 3.2 差距清单（20 条，带证据）

| # | 差距 | 证据 | 影响 |
|---|---|---|---|
| 1 | **没有实时视图**：WS/SSE 只用于缓存失效，没有"现在"界面 | `src/lib/realtime.js:20-45` 的 topic 前缀表；`EventsPage` 是收件箱 | 代理是实时系统，UI 却像静态报表 |
| 2 | **列表不是表格**：`RequestList` + 固定分页 50 | `RequestsPanel.jsx:17,68-80` | 无法列配置、无虚拟化、筛选靠 5 个原生 select |
| 3 | **详情靠跳页**，无 master-detail | `TraceDetailPage.jsx` 1,992 行、9 tab 整页切换 | 每次看证据都要离开列表 |
| 4 | **样式双轨制**：292 行 token + 11,678 行手写 CSS | `styles/tailwind.css:1-30` 注释明确"legacy 层" | 改一个颜色要担心 5k 行 `styles.css` |
| 5 | **卡片套卡片**：`console.css` 整个文件就是"去卡片化"补丁 | `console.css:1-10`："flat data regions instead of cards inside cards" | 视觉噪音，层级靠边框堆叠 |
| 6 | **8 个等权 KPI 瓷砖**，无主次/无 sparkline/无基线 | `OverviewPage.jsx` `hero-grid` 8×`StatCard` | 首屏没有"最重要的一个数" |
| 7 | **图表同质**：4 张 recharts 折线，无柱/热力/瀑布/bullet | `OverviewPage.jsx` 4×`MultiLineChart` | 趋势可读性差，异常不突出 |
| 8 | **图表没有专属色板**，挤用状态色 | `tokens.css:120-170` 只有 accent + 5 状态色 | 图表颜色与"成功/失败"语义冲突 |
| 9 | **暗色表面步进过弱**（1.04:1） | `tokens.css` `--bg-canvas:#0b0b0c` vs `--surface-1:#131312` | 卡片边界几乎只靠 1px 边框 |
| 10 | **信息架构靠 tab 硬扛**（最多 9 个） | `TraceDetailPage.jsx:172-182` | 用户要先记住功能位置 |
| 11 | **命令面板只跳页面** + 3 个动作 | `docs/MONITOR_GUIDE.md` 命令面板段 | 没有"跳到 trace 8f2a"这种对象跳转 |
| 12 | **无统一表格键盘模型** | 全仓无 `tanstack/react-table` | 键盘用户效率低 |
| 13 | **i18n 单文件 2,022 行** | `src/locales/zh-CN.js` | 多人改页面必然冲突 |
| 14 | **TS 采用率低** | `tsconfig.json` include 仅 ts/tsx | 重构无类型保护 |
| 15 | **入口体积大**：Radix Dialog/Popover 全进首屏 | `docs/MONITOR_GUIDE.md`：`index` ~923 kB | 首屏慢 |
| 16 | **可视化组件各自为政**：XirStructureMap 590 行自绘 SVG、TrajectoryTimeline 366 行 | 文件行数 | 重复实现，风格漂移 |
| 17 | **路由 Explain 埋得太深** | 渠道页底部高级卡片（`nav.js` 注释） | 最有价值的诊断能力缺入口 |
| 18 | **无"转换前后"对比视图**（alias/协议/遮蔽） | `src/components` 下无 diff 视图组件 | 看不出"哪些字节离开了本机" |
| 19 | **无 waterfall / 延迟分解** | 只有 avg/p95 文本 | 慢在哪一段要靠猜 |
| 20 | **移动端仅做缩放适配**，9 tab + 宽表在手机上不可用 | `console.css` 390px 规则 | 现场排障体验差 |

### 3.3 值得保留的资产（不要用"重写"毁掉）

| 资产 | 价值 |
|---|---|
| `src/lib/*.js`（monitor / conversation / sessionSteps / resourceTree / xirStructure / harness / findingGroups / maskLocate …） | 业务逻辑密集且正确，是前端的"领域层"，**全部保留** |
| `src/lib/api.js`（103 个路径条目）、`queryClient.ts`、`mutations.js`、`realtime.js` | 数据层已现代化 |
| `src/hooks/useJSON.ts`、`useRefresh`、`useRealtimeStatus` | 数据获取抽象干净 |
| `src/lib/i18n.jsx` + `locales/*` | 中英双语完整（各 ~2,000 词条） |
| `src/styles/tokens.css` | 暖石墨 + 铜的**方向是对的**，只需现代化步进与数据色 |
| `src/components/ui/*`（button/card/dialog/tabs/select/switch/…） | shadcn 风格原语，继续扩充而非替换 |
| `tests-unit/*`（tokens / color-math / conversation / sessionSteps …） | 已有对比度与逻辑测试，改造的护栏 |
| `motion` / `sonner` / `recharts` 的封装 | 懒加载与降级已处理 |

---

## 4. 改造方案

### 4.1 策略

> **不换框架、不重写业务层、不做大爆炸式改版。**
> 换的是：设计语言（token 现代化）、布局骨架（顶栏 + 侧栏 + 检查器）、信息架构（Live 页 + 表格化 + 详情三栏）、样式工程（删除 legacy 层）。
> 保留的是：`lib/` 领域逻辑、`api.js`、i18n、查询层、现有原语与测试。

三条执行纪律：

1. **Token 先行**：先改 `tokens.css` 与组件层，让 80% 页面"自动变好看"，再逐页重排。
2. **一页一验收**：每页改造后用 Playwright 截图对比 + `tokens.test.js` 对比度校验，不靠肉眼。
3. **Legacy 只减不增**：任何新代码禁止写进 `styles.css`；新样式一律 Tailwind 工具类 + 组件层。

### 4.2 阶段计划

#### P0 · 设计基座（1–2 周）

| 产出 | 内容 |
|---|---|
| Token 2.0 | 表面步进重排、新增 `--data-1..4`、`--row-h`、字号/间距收敛到 4 的倍数 |
| 字体 | 引入 Geist Sans / Geist Mono（自托管，避免外部字体阻塞） |
| 原语补齐 | `data-table`、`command`、`sheet`、`drawer`、`tooltip`、`badge`、`form`、`skeleton` 变体 |
| 样式收敛 | 把 `console.css` 的"去卡片化"规则下沉到组件层；`styles.css` 冻结不再新增 |
| 护栏 | `tokens.test.js` 增加数据色对比度；Playwright 视觉基线 |

**验收**：`tokens.test.js` 全绿；任意页面切换主题无闪烁；入口 CSS < 60 kB（gzip）。

#### P1 · 骨架与实时（2–3 周）

| 产出 | 内容 |
|---|---|
| 新 AppShell | 56px 顶栏（面包屑 + 实时状态 + ⌘K + 主题 + 账号）+ 248/72px 侧栏 |
| `/live` 页 | 请求流（虚拟滚动）+ 在途 + 健康 + 队列 + 事件 + 暂停 |
| `/traces` 表格化 | TanStack Table + Virtual；列配置、faceted chips、保存视图、URL 同步、键盘 |
| 检查器抽屉 | 480px，列表行点击滑出，含原始片段/路由/遮蔽 |
| 命令面板 2.0 | 对象跳转（trace/session/channel/model/finding）+ 动作 |

**验收**：5 万行列表滚动 60fps；`j/k/Enter/Esc` 全流程可用；Live 页首屏 < 1.5s。

#### P2 · Trace 详情三栏（3–4 周，最高价值）

| 产出 | 内容 |
|---|---|
| 三栏布局 | 步骤账本 260 / 会话流 / 检查器 320 |
| 会话流重设计 | reasoning 折叠、tool_call+result 配对卡、错误内联、长文本预览、失败标记 |
| 证据检查器 | 路由候选漏斗、sticky、健康、遮蔽对、usage、headers |
| 可视化 | 延迟 waterfall（queue→route→upstream→first byte→stream）、转换前后 diff |
| Tab 收敛 | 9 → 7，且改为中栏切换 + 右栏联动 |

**验收**：1,107 步的真实 agent trace 默认挂载 < 3k DOM 节点；定位到任一 finding 的原始字节 ≤ 2 次点击。

#### P3 · 其余页面迁移（2–3 周）

渠道（卡片 + 详情 + Explain 漏斗）、模型（bento 广场）、质量（收件箱）、插件（市场）、系统（健康仪表盘）、接入（向导）、事件（保留 + 流式）、关于。

**验收**：每页与 P0 组件层一致；无新增 `styles.css` 规则。

#### P4 · 收尾（1–2 周）

| 产出 | 内容 |
|---|---|
| 删除 legacy | `styles.css` / `pages.css` / `console.css` 删除或压缩到 < 500 行 |
| 性能 | 入口 < 400 kB（gzip < 120 kB）；路由级懒加载；图表按需 |
| a11y | 全量键盘走查；对比度 AA；`prefers-reduced-motion` |
| 回归 | Playwright 15 条路由视觉基线；`task ui:test` 全绿 |

### 4.3 Token 落地对照（before → after）

```css
/* tokens.css —— 仅示意关键差异 */
:root {
  --bg-canvas: #08080a;        /* was #0b0b0c */
  --surface-1: #141417;        /* was #131312  */
  --surface-2: #1b1b1f;        /* was #191917  */
  --surface-3: #232327;        /* was #201f1c  */
  --border-subtle: #26262b;    /* was #2a2825  */
  --border: #35353c;           /* was #3a3732  */
  --border-strong: #4a4a52;    /* was #4d4841  */

  /* 新增：图表数据色，与状态色解耦 */
  --data-1: #7dd3fc;
  --data-2: #c4b5fd;
  --data-3: #86efac;
  --data-4: #fcd34d;

  /* 新增：表格密度 */
  --row-h: 36px;
  --row-h-comfortable: 44px;
}
```

### 4.4 组件迁移映射

| 现状 | 目标 |
|---|---|
| `RequestList` + `Pager` | `DataTable`（TanStack Table + Virtual） |
| `StatCard` ×8 | `MetricTile`（值 + sparkline + 基线 + 主次） |
| `MultiLineChart` ×4 | `TrendChart` / `BarChart` / `Heatmap` / `Bullet` / `Waterfall` |
| `TabbedPage`（9 tab） | `DetailLayout`（左账本 + 中视图 + 右检查器） |
| 自研 `CommandPalette` | `CommandDialog`（对象 + 动作） |
| `Card` 嵌套 | `Surface` + `Section`（发丝线分组，无阴影） |
| 页面级 `.panel` 类 | `Surface` 组件 |
| `EmptyState` 各页拼 | 统一 `EmptyState` + `LoadingState` + `ErrorState` |

### 4.5 风险与回滚

| 风险 | 缓解 |
|---|---|
| 11,678 行 CSS 迁移遗漏导致样式回退 | 15 条路由 Playwright 视觉基线；legacy 层保留到 P4 才删 |
| 对比度回归 | `tokens.test.js` 已有逐条断言，新增数据色一并纳入 |
| 入口体积反弹 | 每阶段跑 `vite build` 记录 chunk 体积，设 900 kB 硬顶 |
| 业务逻辑被误改 | `lib/` 与 `hooks/` 零改动；改造只发生在 `routes/`、`components/`、`styles/` |
| 实时页性能（高吞吐代理） | 虚拟滚动 + 行采样（默认 200 行）+ 暂停；WS 只推 topic 失效 |

### 4.6 验收指标

| 指标 | 目标 |
|---|---|
| 入口 chunk | < 400 kB（gzip < 120 kB） |
| 首屏 LCP（本地） | < 1.5 s |
| CSS 总量 | < 2,000 行（含 tokens） |
| 对比度 | AA 全绿（正文 4.5:1，非文本 3:1） |
| 键盘 | 列表/详情/命令面板全流程可用 |
| 关键任务点击数 | "定位失败请求的原始字节" ≤ 3 次点击 |
| 测试 | `task ui:test` 全绿；15 条路由视觉基线通过 |

---

## 5. 参考坐标

| 产品 | 借鉴点 |
|---|---|
| Linear | 密度、键盘、命令面板、行高与留白节奏 |
| Vercel / Geist | 中性色阶、等宽数字、克制的边框与阴影 |
| Anthropic Console | 暖中性底 + 单一强调色，长时间阅读不累 |
| Langfuse / Helicone / Portkey | trace 表格、会话详情、成本/延迟视图 |
| Raycast / Superhuman | 命令优先、对象跳转、无鼠标路径 |
| Claude Code / Codex 的会话流 | reasoning 折叠、tool_call 卡片、审批点 |

---

## 6. 建议的下一步

1. **先做 P0 的 token + 原语**（最小可验证：改 `tokens.css` + 补 3 个原语 + 视觉基线），1–2 天就能看到"整体气质"变化。
2. 再做 `/live` 与 `/traces` 表格化（P1 的核心），这两页决定第一印象。
3. P2 的 trace 详情三栏是留存关键，建议在 P1 之后立刻做。

> 如果你希望，我可以直接开始 P0：修改 `src/styles/tokens.css`、补齐 `components/ui/` 原语，并搭好 Playwright 视觉基线。