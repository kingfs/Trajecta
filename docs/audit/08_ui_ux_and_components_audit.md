# 08 前端 UI/UX 与组件收敛审计

> **审计范围**：`06_product_and_design_critique.md` 中判定为保留方向、但仍需重塑的核心页面——概览、流量（请求/会话/项目）、Trace 详情、Session 详情、渠道、模型、质量、系统。
> **证据**：当前 `main` 前端源码（`web/monitor-ui/src`，**128 个 tsx / 33,006 行**；其中 `components/` 子树 80 个 / 13,415 行）+ 本地运行时截图（1440×900 桌面、390×844 移动）+ DOM 盒模型/计算样式度量。
> **事实核验**：见 `12_fact_check_06_08.md`；本文组件/源码断言可复核，页面尺寸类为本地实测、不可从仓库复现。
> **截图来源**：本地 SQLite 部署 + mock 上游，27 条合成 trace、1 个渠道、3 个模型；仅用于布局与密度审查，不代表生产数据。截图在 `docs/audit/assets/`。
> **口径提示**：本文的组件调用方计数多为 import/提及文件数，与 `01 §6.2` 的「排除同目录导入的文件计数」口径不同，可能相差 1–3；页面高度/字号/圆角等为 Playwright 实测（1440×900 / 390×844），不是代码静态推导。
> **方法声明**：本报告不以"我觉得不好看"为依据；每条硬伤都对应可复现的尺寸、组件路径、DOM 结构或源码行。截图见每页附录。

---

## 0. 结论摘要（先看这 10 条）

1. **设计系统不是没有，而是"两代并存 + 采用率断层"。** `Card`（32 个调用方）、`InlineTag`（45）、`EmptyState`（49）、本地 `PANEL_HEAD`（22 份）是事实标准；新一套 `Panel`（1 个调用方）、`Surface`（0）、`Badge`（5）、`AsyncBoundary`（2）、`EmptyRegion`（1）几乎没有被采用。页面混用两代原语，才出现"像不同人拼出来的"观感。
2. **最大的问题不是组件缺，而是信息架构（IA）过载。** 概览一屏 8 个 KPI + 4 张等权图表；Trace 详情 9 个 tab；Session 详情 7 个大卡片 tab；模型 3 张 419px 高的卡片；渠道页图表在列表之前。用户不是"找不到功能"，而是"每个功能都在抢注意力"。
3. **移动端不是"响应式"，而是"把桌面纵向堆叠"。** 27 条请求在桌面 3,970px、移动 **11,525px**；概览 4,856px；Session 4,359px。移动端首屏几乎全是筛选器/指标/图表，核心内容被推到很下面。
4. **列表行承载了 20+ 个数据点。** 桌面 115px、移动 343px 一行；模型名、harness、协议、provider、时间、会话、预览、状态、4 个延迟指标、5 个 token 指标、3 个操作全在同一行。行业标准是 5~7 个字段/行，其余进详情。
5. **交互错误比视觉问题更硬。** 渠道卡片整个 `<Link>` 包住 `<Switch>`、删除 `<Button>`、探测 `<Button>`（`ChannelsPage.tsx:1242` 起），是嵌套交互元素；模型卡片外层链接与"查看详情"链接重复；请求行只有眼睛图标可点，行本身不可点。
6. **视觉一致性有量化证据。** 29 处任意 z-index（13 种值，1~1200）、18 处任意圆角（10 种值，1~18px）、28 处 `text-[…]`（18 种值，含 8.5~11.5px）、12 种断点写法（`sm/md/lg/xl` + `max-[720]/[900]/[1100]` + `min-[721]/[760]/[900]/[901]/[1100]`）、2 套 toast、9 种弹层模式。`tokens.css` 定义了 12px 字号下限和 4/6/8/12/16 圆角，但页面绕过。
7. **边缘态是系统性缺失，不是个别页面。** 20+ 页面用 `EmptyState("加载中")` 代替骨架屏；只有 2 个面板用 `AsyncBoundary`；大部分错误态是 `EmptyState tone=danger`，没有重试；空态只有 5 处带 `action=`；全局 ErrorBoundary 是英文、无重试。
8. **Tokens 本身是健康的，不要重做。** 颜色语义、明暗双主题、对比度测试、lucide 单一图标、`cn()` 统一类名合并都是资产。要做的是"强制采用 + 补齐 z/control/breakpoint 三类缺失 token"。
9. **不要整体重写前端。** 保留 AppShell、React Router、TanStack Query、Radix、Tailwind、tokens；按页面绞杀，先改 **概览、流量列表、Trace 详情、Session 详情**，再改渠道/模型/质量/系统。
10. **验收要用尺寸，不用形容词。** 例如：移动端请求列表首屏至少 3 行、单行 ≤120px；详情首屏不出现第二个主按钮；页面 Tab 不超过 4 个；触控目标 ≥44px；页面高度不超过同内容桌面高度的 4 倍。

---

## 1. 审计方法与截图索引

### 1.1 证据类型

| 证据 | 采集方式 | 用途 |
|---|---|---|
| 运行时截图 | Playwright，1440×900 / 390×844 | 视觉走查、移动端布局 |
| DOM 盒模型 | `getBoundingClientRect()` | 行高、卡片宽高、首屏位置、Tab 溢出 |
| 计算样式 | `getComputedStyle()` | 字号、圆角、间距、z-index、触控尺寸 |
| 源码 | `src/components`、`src/routes`、`src/styles` | 组件聚类、重复实现、状态分支 |
| 页面高度 | `document.documentElement.scrollHeight` | 密度与信息量 |

### 1.2 核心页面尺寸总表

| 页面 | 桌面高度 | 移动高度 | 移动/桌面 | 主要结构问题 |
|---|---:|---:|---:|---|
| 概览 `/overview` | 2,154 | **4,856** | 2.25× | 8 KPI、4 等权图表、"需要复查"在首屏下 |
| 流量 `/traces?tab=requests` | 3,970 | **11,525** | 2.90× | 27 行 × 343px；筛选器 252px；无底部分页 |
| Trace 详情 `/traces/:id` | 900 | 1,000 | 1.11× | 9 tab；移动端 3 个 tab 被藏在横向滚动里 |
| Session 详情 `/sessions/:id` | 2,903 | **4,359** | 1.50× | 7 个大卡片 tab；H1 是模型名不是会话 ID |
| 渠道 `/channels` | 1,244 | 1,992 | 1.60× | 图表在列表前；卡片嵌套交互；零时间戳 |
| 模型 `/models` | 1,030 | 2,099 | 2.04× | 3 张 419px 卡片；12+ 字段/卡；描述占 3 行 |
| 质量 `/audit` | 582 | 862 | 1.48× | 7 tab；XIR 开发文档混在产品里；移动 3 个 tab 隐藏 |
| 系统 `/system` | 498 | 844 | 1.69× | 8 tab；移动 4 个 tab 隐藏；About 重复入口 |

> 说明：高度包含页面内容，不含固定侧栏/顶栏；移动端为 390×844 视口下的整页高度。

### 1.3 截图索引

| 页面 | 桌面 | 移动 |
|---|---|---|
| 概览 | `assets/overview-desktop.png` | `assets/overview-mobile.png` |
| 流量 | `assets/traces-desktop.png` | `assets/traces-mobile.png` |
| Trace 详情 | `assets/trace-detail-desktop.png` | `assets/trace-detail-mobile.png` |
| Session 详情 | `assets/session-detail-desktop.png` | `assets/session-detail-mobile.png` |
| 渠道 | `assets/channels-desktop.png` | `assets/channels-mobile.png` |
| 模型 | `assets/models-desktop.png` | `assets/models-mobile.png` |
| 质量 | `assets/quality-desktop.png` | `assets/quality-mobile.png` |
| 系统 | `assets/system-desktop.png` | `assets/system-mobile.png` |

---

## 2. "第一性原理盲写对照"逐页诊断

> 每页按 Step A（忘记旧页面）/ Step B（对照现状找茬）/ Step C（删减合并）展开。
> Step A 只回答"用户来干什么、需要哪些字段、主操作是什么"，不参考现有布局。

**点击路径核查**：8 个核心页未发现"弹窗套弹窗"，也没有必须 4 步才能完成的硬性流程；最长的正常路径是"Quality finding → 打开发现项 → trace 审计 tab"（3 步）。真正的路径问题不是长度，而是**入口不可见/不唯一**：请求行只有 32px 眼睛图标可点、渠道卡整个链接与内部按钮冲突、Trace 详情 9 个 tab 里 3 个被横向隐藏。

### 2.1 概览 Overview

**用户目标**：5 秒内回答"系统现在健康吗？哪里异常？我要不要点进去？"
**主操作**：进入异常（失败/慢/高危 finding）的 trace 或渠道；**次操作**：切换时间窗口、进入 Live。

#### Step A：理想信息架构（文字线框图）

```text
┌ 概览        [今日 | 7 天 | 30 天]              [实时 ○] ┐
├ 4 个 KPI（一行）                                        ┤
│  请求 / 成功率   失败 / 待处理   延迟(TTFT+P95)   Token/吞吐 │
├ 主区域（2 栏）                                           ┤
│  ┌ 流量与失败趋势（主图，60%） ┐  ┌ 需要复查（40%） ─────┐ │
│  │ 一条 requests + 一条 failed │  │ 3 条失败 / 2 条慢路由 │ │
│  │ 支持 hover 查看具体时间桶    │  │ 2 条高危 finding      │ │
│  └────────────────────────────┘  └──────────────────────┘ │
├ 拆分（一行 5~7 条，可切换维度）                           ┤
│  模型 / 渠道 / 端点 / 上游 / 路由失败 / 发现类别            │
└ 底部：最近异常 3 条（紧凑行，链接到 trace） ───────────────┘
```

移动端：KPI 2×2；**"需要复查"排在图表之前**；4 张图表收成 2 张或折叠；拆分列表默认 5 条 + "查看全部"。

#### Step B：现状硬伤

| # | 硬伤 | 证据（运行时/源码） | 影响 |
|---|---|---|---|
| O-1 | **8 个 KPI 挤在一行**，每个 141px；RPM/TPM 标签换行，数值基线错位 18px | 桌面快照：8 个 `article` 各 141×125；RPM/TPM label 高 36px、value y=182，其余 label 18px、value y=164 | 第一眼没有主次；两个指标看起来"低了一截" |
| O-2 | **4 张等权图表**，每张约 260px 宽，坐标轴 11px | `overview-chart-grid` 4 列；`charts-impl.tsx:108/113` `fontSize: 11` | 每张都看不清，用户不知道先看哪张 |
| O-3 | **"需要复查"在首屏之外**：y=979（视口 900） | h2 位置实测；页面 2,154px | 最可操作的信息最后才出现 |
| O-4 | **移动端 4,856px**：8 KPI 4 行 + 4 图表堆叠 + 拆分 + 复查 | 390×844 快照；图表每张 327px | 用户要滑 5 屏以上才能看到异常列表 |
| O-5 | **加载态是文字 EmptyState，不是骨架**：`loading && !data` 渲染 `EmptyState` | `OverviewPage.tsx:176` 附近 | 首屏从"加载中"跳到完整布局，CLS/闪烁 |
| O-6 | **无意义的细节文案**：Token 卡下写"0 个流式追踪"；RPM 当前值 0/27 与"窗口平均 0.04"并列 | 快照 e143、e147 | 读者要停下来理解两个口径 |
| O-7 | **"工作区活动"标题 + 右侧"趋势"**，没有信息量 | `OverviewPage.tsx` 面板头 | 多一个视觉噪音 |
| O-8 | **"主要拆分" 6 个维度挤在一个 segmented control** | 快照 e338 6 个 radio，总宽 304px | 选项文字小、点击目标 27px 高 |

#### Step C：删减 / 合并

- **KPI 8 → 4**：请求/成功率、失败/待处理、延迟（TTFT + 总耗时合并）、Token/吞吐（RPM/TPM 合并为一个"吞吐"卡）。删掉重复的"平均 TTFT"与"延迟"两张卡。
- **图表 4 → 2**：主图"请求与失败" + 次图"延迟"；Token/速率作为主图的切换维度，不再各占一张。
- **"需要复查"上移**：桌面右栏、移动 KPI 之后第一块；"主要拆分"下移或折叠。
- 删除面板头的"趋势"二字；删除"0 个流式追踪"这类无行动价值的细节。
- 所有区块用 `AsyncBoundary`：骨架 + 错误重试 + 空态引导（"还没有流量，去接入"）。
- 移动端图表默认折叠为 1 张，提供"展开全部"。

#### 附录截图

| 桌面 | 移动 |
|---|---|
| ![概览桌面](assets/overview-desktop.png) | ![概览移动](assets/overview-mobile.png) |

---

### 2.2 流量列表（Requests / Sessions / Projects）

**用户目标**：快速找到"哪条请求有问题"，比较模型/延迟/token，打开详情。
**主操作**：打开某条 trace；**次操作**：筛选、切窗口、分页、下载。

#### Step A：理想信息架构

```text
┌ 流量   [今日 | 7 天 | 30 天]   [搜索] [模型] [状态] [Harness] [筛选] ┐
├ 结果摘要：27 条 · 成功率 96.3% · P95 1.2s          [每页 50]       ┤
├ 表头：时间 | 模型 / 状态 | 会话 | 延迟 / TTFT | Token | 路由 | 操作 ┤
├ 行 48~56px：                                                       │
│  12:03:11  gpt-4o  200  ui-s1  42ms / 42ms  120 / 45  openai  ⋯   │
│  12:03:12  claude   429  ui-s1  1.2s / —     —        backup  ⋯   │
├ ... 50 行 ...                                                      ┤
└ 底部分页 [上一页] 1 / 2 [下一页] ─────────────────────────────────┘
```

移动端：筛选收进"筛选 (3)"按钮，已选条件用 chip 展示；每行 2 行（时间/模型/状态 + 延迟/token），行高 ≤120px；行本身可点。

#### Step B：现状硬伤

| # | 硬伤 | 证据 | 影响 |
|---|---|---|---|
| T-1 | **桌面单行 115px、移动 343px**；27 行 → 3,970 / **11,525px** | 快照 `trace-row` 高度；页面高度 | 移动端 27 行要滑 13 屏；50 行/页时约 17,000px |
| T-2 | **一行 20+ 个数据点**：模型、harness、协议、provider、时间、会话、预览、状态、4 个延迟、5 个 token、3 个操作 | `RequestList.tsx:44-71`；快照 e81 | 没有视觉焦点；用户不知道先看哪个 |
| T-3 | **筛选器 5 个字段 + 应用/重置，移动端 252px 高** | 快照：searchbox y=540，应用 y=716 | 首屏被筛选器占掉一半；无"已选条件"摘要 |
| T-4 | **只有顶部分页，没有底部分页** | `RequestsPanel.tsx:137` 仅一处 `Pager` | 看完 27 行要滚回顶部翻页 |
| T-5 | **行标题不可点，只有 32×32 眼睛图标** | `RequestList.tsx:626`；快照 actions 32×32 | 违背"点行打开"的直觉；移动端难点中 |
| T-6 | **每行 3 个图标操作**（会话/追踪/下载），下载是低频动作 | 快照 e153/e243/e247 | 操作区噪音；下载应进溢出菜单 |
| T-7 | **移动端没有列头**，但行内仍保留桌面列语义 | `LIST_HEAD` 在 `@min-[760px]` 才显示 | 用户不知道 42ms/165 分别是什么 |
| T-8 | **空态无操作**：`EmptyState("没有找到请求")` 没有"清除筛选"按钮 | `RequestList.tsx:139` | 用户卡在空列表 |
| T-9 | **错误态无重试**：`EmptyState tone="danger"` | `RequestsPanel.tsx:198` | 接口失败只能刷新整页 |

#### Step C：删减 / 合并

- 桌面改成**真正的 7 列表格**（或表格式卡片），行高 48~56px；移动端改成**2 行卡片**，行高 ≤120px。
- 每行只保留：时间、模型/状态、会话、延迟/TTFT、Token、路由/渠道；**预览保留一行**；provider、协议、缓存率、生成/预填充速率移入详情。
- 操作：行点击 = 打开详情；"下载"移到行尾 `⋯` 菜单；"查看会话"只在有 session 时显示。
- 筛选：桌面一行；移动端折叠为"筛选 (n)"，已选条件 chip 可单独删除；增加"清除全部"。
- 顶部 + 底部各一个分页；显示总数与当前范围。
- 空态带"清除筛选"；错误态用 `ErrorState` + 重试。
- 把 `PAGE_SIZE=50` 改成桌面 50 / 移动 20，或虚拟滚动。

#### 附录截图

| 桌面 | 移动 |
|---|---|
| ![流量桌面](assets/traces-desktop.png) | ![流量移动](assets/traces-mobile.png) |

---

### 2.3 Trace 详情

**用户目标**：搞清楚"这一请求发生了什么、为什么慢/失败、模型看到了什么、工具调了什么"。
**主操作**：读对话/时间线并定位异常；**次操作**：重分析、下载、跳会话。

#### Step A：理想信息架构

```text
┌ ← Traces / ui-session-1 / gpt-4o        200   [重新分析] [⋯] ┐
├ 摘要条：时间 · 会话 · 延迟 42ms · TTFT 42ms · 120/45 tok · 路由 ┤
├ [对话] [时间线] [用量] [原始]                    （sticky）   ┤
│  ┌ 对话（主，70%）────────────────┐  ┌ 工具/资源/审计（30%）┐│
│  │ 消息 / 工具调用 / 代码块 / 错误  │  │ 可折叠，不抢主视线    ││
│  └────────────────────────────────┘  └──────────────────────┘│
└ 底栏：上一条 / 下一条 trace（可选） ─────────────────────────┘
```

移动端：4 个主 tab 横向可滚但首屏可见 4 个；摘要折叠为 2 行；工具/资源/审计进"更多"。

#### Step B：现状硬伤

| # | 硬伤 | 证据 | 影响 |
|---|---|---|---|
| D-1 | **9 个 tab**：会话/协议/轨迹/统计/工具调用/审计/资源/请求信息/原始数据 | `TraceDetailPage.tsx:423-433`；快照 tablist | 认知负担；9 个都同等重要 = 没有重点 |
| D-2 | **移动端 3 个 tab 被藏在横向滚动里**：tablist 342px，内容 584px；资源/请求信息/原始数据在视口外 | 实测 `scrollWidth=584` vs `clientWidth=342` | 用户不知道还有 3 个 tab；无渐隐/箭头提示 |
| D-3 | **5 个操作**：3 个 icon + "修复统计" + "重分析"；其中"重分析"是 `variant=primary`，另一个可能也是 primary | 快照 y=370 区域；`TraceDetailPage.tsx:676-724` | 主操作不唯一；"修复统计"是运维动作，不该在日报级页面 |
| D-4 | **摘要信息 7 个 pill + 5 个 token badge**，移动端换行不均：缓存命中率单独掉到第二行 | 快照：token 行 y=414，缓存命中率 y=448 | 视觉参差；信息重复（total = input + output 已可推） |
| D-5 | **"会话" tab 里还有一层工具栏**：搜索、只看失败、渲染 Markdown、展开全部、显示 1/1 步 | 快照 e227-e233 | 三层工具栏（页面/ tab / 面板） |
| D-6 | **"修复统计"与"重分析"并列**，用户不知道差异 | 按钮文案；06 §1.3-7 | 误操作；两个动作语义重叠 |
| D-7 | **打开详情即并发 6 个请求、其中 4 个整文件读/重解析**（06 §1.3-1） | 04 链路 6；05 P-01 | 首屏慢；内存峰值；切 tab 走缓存 |
| D-8 | **加载态是文字**：`EmptyState("加载中")`，不是 skeleton | `TraceDetailPage.tsx:442/803/1617` | 布局跳动；对话区闪烁 |

#### Step C：删减 / 合并

- **9 tab → 4 主 tab**：对话、时间线、用量、原始；工具/资源/审计作为对话内联区块或"更多"菜单；协议并入原始/对话的视图切换；请求信息并入摘要。
- **主操作只留 1 个**："重新分析"；下载、修复统计、返回会话放进 `⋯` 或 icon 组；"修复统计"降到 admin/CLI。
- 摘要 2 行：第一行时间/会话/延迟/TTFT/路由；第二行 token 4 个（输入/输出/缓存/总计），删掉可推算的"缓存命中率"或做成 tooltip。
- 移动端 tab 固定 4 个，不需要横向滚动；超出部分进"更多"。
- 用一个 trace DTO + 一个 cassette reader，切 tab 不再重读；timeline 走预计算。
- 加载用 skeleton（对话 3 行、tab 内容 3 行），错误用 `ErrorState` + 重试。

#### 附录截图

| 桌面 | 移动 |
|---|---|
| ![Trace 详情桌面](assets/trace-detail-desktop.png) | ![Trace 详情移动](assets/trace-detail-mobile.png) |

---

### 2.4 Session 详情

**用户目标**：看整个会话的轮次、失败点、token/延迟趋势，导出给评审。
**主操作**：沿时间线定位失败/慢轮次；**次操作**：导出 ATIF、刷新分析。

#### Step A：理想信息架构

```text
┌ ← Sessions / ui-session-1        [导出 ATIF] [⋯]             ┐
├ 12:03–12:05 · 9 请求 · 88.9% · 1.3K token · 1 失败            ┤
├ [时间线] [用量] [请求]                         （sticky）    ┤
│  ┌ 时间线（主）───────────────────────────────────────────┐  │
│  │ 轮次 1: user → assistant → tool → assistant ...        │  │
│  │ 轮次 2: ...                                            │  │
│  └────────────────────────────────────────────────────────┘  │
├ 底部：请求列表（紧凑行 / 分页）                               ┤
└──────────────────────────────────────────────────────────────┘
```

移动端：3 个 tab 一行；时间线为主；请求列表分页。

#### Step B：现状硬伤

| # | 硬伤 | 证据 | 影响 |
|---|---|---|---|
| S-1 | **H1 是模型名 `gpt-4o`**，不是 session ID | 快照 h1；`SessionDetailPage.tsx` | 用户以为进了模型页；无法确认当前会话 |
| S-2 | **7 个大卡片 tab**（时间线/轨迹/统计/追踪/审计/性能/分析），桌面 154×70，移动 2 列 × 4 行 | `SessionDetailPage.tsx:516-543`；移动快照 4 行 | 导航比内容还重；内容被推到 y=700+ |
| S-3 | **3 个同级文字按钮**：导出轨迹、完整导出、刷新分析 + 返回图标 | 快照 e144-e150 | 主操作不唯一；两个导出语义接近 |
| S-4 | **9 个请求已经 4,359px；没有分页/虚拟化** | 快照；`SessionDetailPage` 无 Pager | 100 个请求的会话会非常长 |
| S-5 | **"会话健康度"4 个卡片 + "模型与端点" 2 列 + "请求序列"**，信息重复 | 快照 e197-e235 | 首屏看不到请求序列（y=779） |
| S-6 | **移动端 7 个 tab 占 4 行**，每行 78px | 实测：7 个 167×78，y=395/473/551/629 | 首屏 700px 内没有内容 |

#### Step C：删减 / 合并

- 标题改为 **session ID**；模型/端点作为 chip 行。
- **7 tab → 3 tab**：时间线、用量、请求；审计/性能并入时间线的错误标注；分析任务进"⋯"或 System。
- 主操作只留"导出 ATIF"；完整导出/刷新分析进 `⋯`。
- 会话健康度合并进标题下方一行（9 请求 · 88.9% · 1 失败 · 1.3K token）；删掉独立 4 卡片。
- "模型与端点"改为 chip 行，删掉独立面板。
- 请求序列分页或虚拟滚动；移动端每行 ≤120px。
- 加载/错误/空态统一 `AsyncBoundary`。

#### 附录截图

| 桌面 | 移动 |
|---|---|
| ![Session 详情桌面](assets/session-detail-desktop.png) | ![Session 详情移动](assets/session-detail-mobile.png) |

---

### 2.5 渠道 Channels

**用户目标**：管理上游连接（新增/编辑/启停/探活），知道哪个渠道可用。
**主操作**：新增渠道或修一个坏渠道；**次操作**：探测、看用量。

#### Step A：理想信息架构

```text
┌ 渠道   [搜索] [筛选]                         [+ 新增渠道] ┐
├ 4 KPI：渠道 / 启用 / 请求 / Token                          ┤
├ 表：名称 | 厂商 | 模型 | 状态 | 最近探测 | 操作              ┤
├ 行 56px：OpenAI 主渠道  openai  3/3  启用  ✓ 2m  [探测][⋯] ┤
├ ...                                                       ┤
└ 分页                                                      ┘
```

移动端：KPI 2×2；每行卡片 2 行（名称/状态 + 模型/最近探测）；操作进 `⋯`。

#### Step B：现状硬伤

| # | 硬伤 | 证据 | 影响 |
|---|---|---|---|
| C-1 | **两张 535×327 图表在渠道列表之前**；列表标题 y=677，首屏只剩 223px | 快照 e145/e191/e237 | 用户来加渠道，先看两张图；渠道多时要每次滑过 |
| C-2 | **整个渠道卡是 `<Link>`，内部包 `<Switch>`、删除 `<Button>`、探测 `<Button>`** | `ChannelsPage.tsx:1242` 起；快照 e243 链接包含 e251/e252/e256 | 嵌套交互元素：HTML 无效、键盘/读屏行为不可预测；点卡片任意处会跳转 |
| C-3 | **单卡 216px 桌面 / 474px 移动**，含 5 个指标 + 状态标签 + URL + 时间 | 快照 e259-e280 | 一屏只能看 1~2 个渠道；信息过载 |
| C-4 | **零时间戳显示 `1/01/01 08:05:43`** | 快照 e280 | 明显的显示 bug；应显示"未探测" |
| C-5 | **路由设置/速率告警/路由检查器在渠道页底部** | 快照 e283/e288/e293 | 全局策略错位；用户找不到路由设置 |
| C-6 | **没有搜索/筛选/排序** | 页面源码；快照仅 `新增渠道` | 50 个渠道时无法定位 |
| C-7 | **"插件已停用 / web-managed / encrypted-local / 探测" 挤在一行** | 快照 e249-e258 | 状态、来源、存储模式混在一起，语义不清 |

#### Step C：删减 / 合并

- **图表移出列表页**：放到渠道详情或概览；列表首屏直接给渠道。
- 桌面用 6 列表格；移动用 2 行卡片；每行只保留名称、厂商、模型数、状态、最近探测、操作。
- **拆开链接与操作**：只有名称/行主体是链接；Switch/删除/探测是 sibling，不嵌套。
- 零时间戳显示"未探测"；`last_probe_status` 用色 + 文案，不只色。
- 路由设置/告警/Inspector 移到独立 Routing 页；渠道页底部删除。
- 加搜索（名称/URL/厂商）和状态过滤；空态给"新增渠道"。
- 状态标签收敛：插件状态/来源/密钥存储不要同框，放进详情或 tooltip。

#### 附录截图

| 桌面 | 移动 |
|---|---|
| ![渠道桌面](assets/channels-desktop.png) | ![渠道移动](assets/channels-mobile.png) |

---

### 2.6 模型 Models

**用户目标**：知道"我能调哪些模型、在哪个渠道、上下文/能力如何、别名怎么配"。
**主操作**：找到模型并打开详情/用量；**次操作**：搜索、切范围、管理别名。

#### Step A：理想信息架构

```text
┌ 模型   [搜索] [已启用 | 全部]     [Inventory | Usage | Aliases] ┐
├ 4 KPI：模型 / 可调用 / 渠道 / 元数据命中                       ┤
├ 表：模型 | 厂商 | 渠道(可用/总) | 上下文 | 最大输出 | 协议 | 状态 ┤
├ 行 56px ...                                                    ┤
└ 分页                                                           ┘
```

移动端：表格转 2 行卡片；能力标签最多 3 个 + "+n"；描述不进列表。

#### Step B：现状硬伤

| # | 硬伤 | 证据 | 影响 |
|---|---|---|---|
| M-1 | **3 张 365×419 卡片/行**，每张 12+ 字段：厂商、标题、code、状态、渠道数、描述、上下文、最大输出、供应商数、协议、能力、渠道支持、官方/模型卡/详情 | 快照 e156-e229；`ModelSquarePanel.tsx:284-378` | 扫 3 个模型就要 419px；50 个模型无法浏览 |
| M-2 | **描述占 3 行营销文案**（Argus 简介），和"能不能调"无关 | `SQUARE_DESCRIPTION` `line-clamp-3`；快照 e166 | 视觉噪音；用户要找的是能力/渠道 |
| M-3 | **外层链接 + 底部"查看详情"链接重复** | `ModelSquarePanel.tsx:284/372` | 同一目标两个入口；卡片可点区域与链接语义重复 |
| M-4 | **3 个入口**：模型广场、实时统计、模型详情；两套读模型 `/api/models` vs `/api/model-square` | 06 §1.3-4；02 §6 | 用户不知道去哪找"模型在哪些渠道" |
| M-5 | **移动端 3 张卡片 2,099px**，每张 393~419px | 快照 | 一屏不到 1 张卡；无法比较 |
| M-6 | **"供应商 1"与渠道 tag 重复** | 快照 e174/e184 | 同一事实两处展示 |
| M-7 | **空态无操作**：没有模型时只有一句"暂无模型" | `ModelSquarePanel.tsx:228` | 用户不知道去配置渠道 |

#### Step C：删减 / 合并

- **一个 Models 页**：Inventory / Usage / Aliases 三个 tab；删除独立"实时统计"入口和模型广场/使用两套读模型。
- Inventory 用表格（桌面）/ 2 行卡片（移动）；只保留模型、厂商、渠道可用/总、上下文、最大输出、协议、状态。
- 描述移入详情；能力标签最多 3 个 + "+n"；"供应商"与渠道 tag 合并。
- 删除底部"查看详情"链接；行/卡片主体可点，标题是链接。
- 空态："还没有模型，去渠道页启用模型" + 按钮。
- 保留 4 个 KPI；不要每卡都放统计。

#### 附录截图

| 桌面 | 移动 |
|---|---|
| ![模型桌面](assets/models-desktop.png) | ![模型移动](assets/models-mobile.png) |

---

### 2.7 质量 Quality

**用户目标**：处理 findings、审计遮蔽、跑分析、查数据健康。
**主操作**：定位并处理一个 finding；**次操作**：筛选、看遮蔽、重分析。

#### Step A：理想信息架构

```text
┌ 质量   [Issues | Security | Analysis]   [今日 | 7 天 | 30 天] ┐
├ Issues：筛选 [级别] [类别] + 总数                              ┤
├ 表：级别 | 类别 | 标题 | trace | 模型 | 时间 | 操作             ┤
├ Security：遮蔽事件 | 映射 | 抑制名单（子 tab）                  ┤
└ Analysis：任务 | 队列健康                                      ┘
```

移动端：3 个主 tab 一行；Issues 用 2 行卡片；筛选折叠。

#### Step B：现状硬伤

| # | 硬伤 | 证据 | 影响 |
|---|---|---|---|
| Q-1 | **7 个 tab 平铺**：发现项/遮蔽映射/抑制名单/请求链路/分析任务/数据健康/XIR 结构 | `QualityPage.tsx:37-57`；快照 7 tab | 抽象层级混乱：问题、配置、任务、系统状态、开发文档同级 |
| Q-2 | **移动端 3 个 tab 隐藏**（7 个 tab，342px 宽） | 实测 `tabsOverflow=true`，3 个右侧不可见 | 用户不知道有 XIR/健康/分析 |
| Q-3 | **XIR 结构是开发者文档**：`XirStructureMap.tsx` 849 行，8.5~11.5px 字号 | 01 §6.3；08 §3 字号 | 占产品 tab，增加维护面；06 已判 ✂️ |
| Q-4 | **finding 卡片 176px/条**，含标题/描述/级别/类别/trace/node/detector + 2 个链接 | 快照 e155 | 条数一多就是长列表；没有表格密度 |
| Q-5 | **"1 个发现项" + 分页** 重复表达同一事实 | 快照 e142-e148 | 噪音 |
| Q-6 | **Security 只有映射/抑制，没有"遮蔽事件"列表** | 质量页 tab；遮蔽审计在 trace 详情 | 安全审计入口不在 Security 下，语义不完整 |
| Q-7 | **空态无操作**：没有 findings 时没有"去接入/去重分析" | `FindingsPanel.tsx:178` | 用户卡住 |

#### Step C：删减 / 合并

- **7 tab → 3 tab**：Issues / Security / Analysis。
  - Issues = findings；Security = 遮蔽事件 + 映射 + 抑制（子 tab）；Analysis = 任务 + 队列健康。
  - 请求链路（lineage）内联到 trace/session；XIR 结构移到 `docs/`，删 UI/API。
  - 数据健康移到 System。
- Findings 用表格（级别、类别、标题、trace、模型、时间、操作），行高 64px；移动 2 行卡片。
- 删除重复的"1 个发现项"和顶部分页；总数放标题旁。
- 空态："没有发现项，去重分析" + 按钮；错误态 `ErrorState` + 重试。

#### 附录截图

| 桌面 | 移动 |
|---|---|
| ![质量桌面](assets/quality-desktop.png) | ![质量移动](assets/quality-mobile.png) |

---

### 2.8 系统 System

**用户目标**：看进程/DB/队列/TLS/网络/工具状态，做运维操作。
**主操作**：定位异常资源或改一个设置；**次操作**：切 tab、看慢查询。

#### Step A：理想信息架构

```text
┌ 系统   [Runtime | Database | Queue | Network | TLS | Tools] ┐
├ 状态摘要：进程正常 · DB 连接 3/16 · 队列 0 · TLS 有效        ┤
├ 2 列 facts 卡：主机 / 进程 / DB / 队列                       ┤
└ 底部：About / 版本（链接）                                  ┘
```

移动端：6 个 tab 横向滚动或 2 行；事实卡单列。

#### Step B：现状硬伤

| # | 硬伤 | 证据 | 影响 |
|---|---|---|---|
| Y-1 | **8 个 tab**，移动端 4 个隐藏 | 快照；实测 `tabsOverflow=true`，4 个不可见 | 运维入口不可发现 |
| Y-2 | **"系统信息"页 498px，内容稀疏**；About 又是独立页面 | 快照；`/about` | 两级入口重复；信息架构不紧凑 |
| Y-3 | **主机资源在 macOS 直接"不支持"占一整块** | 快照 e150 | 平台限制应是一行提示，不该占主位 |
| Y-4 | **Tab 名称长**："服务端工具"、"分析队列"、"TLS 证书" | 快照 | 8 个 tab 宽度压力 |
| Y-5 | **没有状态摘要**：要逐 tab 点开才知道哪里异常 | 快照 | 运维首屏效率低 |

#### Step C：删减 / 合并

- **8 tab → 6 tab**：Runtime（主机+进程）、Database（统计+慢查询）、Queue、Network、TLS、Tools；About 合并进 Runtime 底部。
- 顶部加 4 个状态摘要（进程/DB/队列/TLS），异常才展开。
- 主机不支持时用一行 `EmptyState compact`，不占大块。
- 移动端 tab 横向滚动 + 渐隐提示；或 2 行 grid。

#### 附录截图

| 桌面 | 移动 |
|---|---|
| ![系统桌面](assets/system-desktop.png) | ![系统移动](assets/system-mobile.png) |

---

## 3. 组件"照妖镜"：聚类去重

### 3.1 结论先行

- `components/` 子树 **80 个 tsx / 13,415 行**（全 `src` 为 128 个 / 33,006 行）；`components/monitor/` 23 个 / 7,499 行，占子树 56%。
- 真正的公共层（`ui/` + `patterns/`）并不小，但**采用率断层**：新原语（Panel/Surface/Badge/AsyncBoundary/EmptyRegion）只有 0~5 个调用方，旧原语（Card/InlineTag/EmptyState/PANEL_HEAD）有 22~49 个。
- 这不是"缺组件"，而是"缺强制采用 + 缺迁移"。下面的表按 UI 类别给出唯一底座。
- 计数口径：本报告是 **import/提及口径**（`00_INDEX` §3 允许 ±3）；例如 `EmptyState` 本报告 49、`01` 的调用方口径 46；`InlineTag` 本报告 45、`01` 的 `badges` 模块调用方 43（同一族的不同命名粒度）。差异来自同目录/间接引用，不是事实冲突。

### 3.2 聚类表

| UI 类别 | 现存分散组件（精确路径） | 实质差异 | 唯一底座收敛方案 |
|---|---|---|---|
| **页面容器 / 面板** | `ui/card.tsx`（32 调用）、`ui/surface.tsx`（**0 调用**）、`patterns/surface.ts`（`PANEL`/`PANEL_HEAD`/`PANEL_BODY`）、22 份本地 `const PANEL_HEAD`（`routes/*`、`components/monitor/*`） | `Card` 是统一 padding 的盒子；`Surface` 是无 header 的区域；`Panel` 有 header/body；页面又各自复制 `PANEL_HEAD`，差异只在 `mb-0`/`panel-head` | **保留 `Card`（独立内容）+ `Panel`（有头/体的页面区块）**；删 `ui/surface.tsx` 的 `Surface`（0 调用）；所有本地 `PANEL_HEAD` 删除，改用 `Panel` 的 `header/actions` 或共享 `PanelHead` |
| **KPI / 统计** | `patterns/stat-strip.tsx`（`Stat`/`StatStrip`，20 调用）、`ui/metric-tile.tsx`（1 调用）、`ui/data-bars.tsx`、`ui/sparkline.tsx`、`patterns/display.tsx` | `Stat` 是 label/value/detail；`MetricTile` 多 spark/emphasis；`StatStrip` 支持 4/5/6/8 列；概览用 8 列导致标签换行 | **保留 `StatStrip` + `Stat`**；把 `spark`/`emphasis` 作为 `Stat` 可选属性，删 `MetricTile`（仅 Live 用）；`StatStrip` 最多 6 列，页面不得传 8 |
| **表格 / 列表** | `patterns/data-table.tsx`（435 行，2 调用）、`ui/table.tsx`（仅被 data-table 用）、手写 `<table>`：`DetectorStatsSection.tsx:99`、`DetectorSandboxDialog.tsx:150`、`StepsStatsTable.tsx:237`（501 行）、`RequestList.tsx`（723 行）、`SessionList`、`BreakdownList`、`ResourceTree`、`TrajectoryLedger` | `DataTable` 有排序/分页/语义表头；手写表各有 CSS；`RequestList` 是 5 列卡片行，不是表格；`StepsStatsTable` 是带时间条的专用表 | **`DataTable` 为唯一公开表格**；`ui/table` 降为内部原语；手写表改用 `ui/table` 原语（保留 `StepsStatsTable` 的时间条）；`RequestList`/`SessionList` 抽 `TraceRow`/`SessionRow`，但只是 feature 内组件，不升公共 |
| **筛选 / 表单** | `patterns/filter-bar.tsx`（**3 调用**）、`patterns/url-state.ts`（nuqs：1 处直接 import，2 个页面调用）、裸 `useSearchParams`（20 文件）、`setOrDeleteParam`（19 文件）、22 个文件 / 30 处 `<form>`、`ui/input`/`select`/`checkbox`/`switch`/`textarea`、`ui/form.tsx`（**0 调用**） | 2 种 URL 机制 + 1 个写辅助；筛选栏组件只有 3 个页面用；其余 18 个页面手写表单；`ui/form` + `react-hook-form` 完全没用 | **`useUrlFilters`（nuqs）为唯一 URL 状态**；`FilterBar` + `FilterField` 为唯一筛选布局；删 `ui/form.tsx` + `react-hook-form` 依赖；表单仍用受控 `useState`（不要引入 RHF） |
| **弹层 / 抽屉** | `ui/dialog.tsx`、`ui/alert-dialog.tsx`、`ui/sheet.tsx`、`patterns/confirm-dialog.tsx`（8 调用）、`monitor/PluginDetailDrawer.tsx`（raw Radix）、`monitor/DetectorPluginDrawer.tsx`（raw Radix）、`monitor/DetectorSandboxDialog.tsx`、`monitor/DetectorPluginConflictDialog.tsx`、`routes/about/UpdateCheckDialog.tsx`、页面内 Dialog（`ChannelsPage`、`TokensPanel`、`ProjectsPanel`、`ChannelDetailPage`） | 模态宽 480/560/720/760；抽屉 460/28rem；两套 raw Radix 抽屉重复 `ui/sheet`；z 200/201；确认框 480 | **`Dialog`（模态）+ `Sheet`（抽屉）+ `useConfirm`（确认）三件套**；两个 raw drawer 改为 `Sheet` 内容；`UpdateCheckDialog` 内容进 System；页面内 Dialog 只组合 `Dialog`，不再自定义尺寸/遮罩 |
| **通知 / 反馈** | `patterns/notify.ts`（1 调用）、直接 `import { toast } from "sonner"`（10 个业务文件，不含 `lib/mutations.ts` 共享封装）、`ui/sonner.tsx`、`patterns/empty-state.tsx`（01 调用方口径 46 / 本报告 import 口径 49）、`patterns/error-state.tsx`（2 页面）、`patterns/async-boundary.tsx`（2 页面）、`ui/states.tsx`（EmptyRegion/LoadingRegion/ErrorRegion，1~2 调用）、`patterns/skeleton.tsx`、`ui/skeleton.tsx`、`common/LoadingOverlay.tsx` | 两套 toast；5 层状态/空态/骨架；`AsyncBoundary` 设计正确但只 2 个页面用；`LoadingOverlay` 是全局遮罩 | **`notify()` 唯一 toast**；**`AsyncBoundary` 唯一四态容器**；`EmptyState`/`ErrorState`/`Skeleton` 作为其原语；删 `ui/states.tsx`（或降为 internal）；`LoadingOverlay` 保留为全局兜底但页面必须用 `AsyncBoundary` |
| **标签 / Badge** | `ui/badge.tsx`（5 调用）、`patterns/badges.tsx` 的 `InlineTag`（45 调用）、`MiniToken`、`LatencyMetric` | `Badge` 是新原语（token 对比度好），`InlineTag` 是旧实现；45 vs 5 说明新原语没被采用；`MiniToken`/`LatencyMetric` 是领域组合 | **`Badge` 唯一标签原语**；`InlineTag` 迁移到 `Badge`（保留 tone 映射）；`MiniToken`/`LatencyMetric` 保留为 feature 组合，内部用 `Badge` |
| **图标** | `lucide-react` 42 个 import（43 个文件提及） | 唯一图标库，风格一致 | **保留**；补 `icon-sm/md/lg` 尺寸 token；禁止 emoji/其他库 |
| **图表** | `patterns/charts.tsx`、`patterns/charts-impl.tsx`（357 行）、`common/ChartsImpl.tsx`（0 调用，1 行 shim） | recharts 封装；shim 只为 chunk 名；4 图并排、11px 轴 | **保留 `charts.tsx`**；删 `ChartsImpl` shim（同步改 smoke 正则）；图表最多 2 列，轴字号 12px |
| **导航** | `AppShell`、`PrimaryNav`（673 行）、`NavIcon`、`CommandPalette`、`patterns/page-header.tsx`、`patterns/tabbed-page.tsx`、`ui/tabs.tsx`、`ui/segmented-control.tsx`、`window-toggle` | 导航本身一致；`TabbedPage`/`Tabs`/`SegmentedControl` 三种"切换"语义混用；9/7/8 tab 全是 Tabs | **保留 AppShell + PageHeader**；页面分区一律 `Tabs`（≤4 个）；筛选/视图切换用 `SegmentedControl`；`TabbedPage` 只做路由/懒加载壳，不自己画 tab |
| **页面专用但放在公共层** | `monitor/ChannelRoutingPanels`、`ProtocolTree`、`RoutingFailureTimeline`、`SessionTrajectory`、`StepsStatsTable`、`ToolSchemaForm`、`XirStructureMap`、`DetectorStatsSection`、`DetectorSandboxDialog`、`common/LoadingOverlay` | 全部只有 1 个调用方，却占 `components/monitor/`；与 feature 代码混在一起 | **移到对应 `features/*`**；`components/` 只保留真正跨页面的原语/模式 |
| **死组件 / 死依赖** | `ui/avatar.tsx`、`ui/form.tsx`、`ui/scroll-area.tsx`、`patterns/copy-button.tsx`、`hooks/useDebouncedValue.ts`（**不含** `markdown-block`：`display.tsx:385` 仍 lazy import；**不含** `ChartsImpl` 垫片：`charts.tsx:24-26` 靠它保住 chunk 名，删除需同步改 smoke 正则） | 外部引用 0；`react-hook-form` 只被 `ui/form` 引用；`@tanstack/react-virtual` 目前 0 但计划用 | **删除前 5 项**；`ui/form` 删除后再卸载 `react-hook-form`；保留 `@tanstack/react-virtual`（用于列表虚拟化） |

### 3.3 "伪公共组件"清单

这些组件放在 `components/` 公共层，但只有一个调用方；它们应该属于某个 feature，不应该被其他页面误认为"可复用底座"：

| 组件 | 路径 | 调用方 | 处理 |
|---|---|---|---|
| `ChannelRoutingPanels` | `components/monitor/ChannelRoutingPanels.tsx` | 1 | 移到 `features/channels` 或 `features/routing` |
| `ProtocolTree` | `components/monitor/ProtocolTree.tsx` | 1 | 移到 `features/traces` |
| `RoutingFailureTimeline` | `components/monitor/RoutingFailureTimeline.tsx` | 1 | 移到 `features/traces` |
| `SessionTrajectory` | `components/monitor/SessionTrajectory.tsx` | 1 | 移到 `features/sessions` |
| `StepsStatsTable` | `components/monitor/StepsStatsTable.tsx` | 1 | 移到 `features/traces` |
| `ToolSchemaForm` | `components/monitor/ToolSchemaForm.tsx` | 1 | 移到 `features/system` |
| `XirStructureMap` | `components/monitor/XirStructureMap.tsx` | 1 | **删除页面**；结构文档移到 `docs/` |
| `DetectorStatsSection` | `components/monitor/DetectorStatsSection.tsx` | 1 | 移到 `features/plugins` |
| `DetectorSandboxDialog` | `components/monitor/DetectorSandboxDialog.tsx` | 1 | 移到 `features/plugins` |
| `LoadingOverlay` | `components/common/LoadingOverlay.tsx` | 1 | 保留为全局兜底，页面不再直接使用 |

### 3.4 "复制粘贴"重灾区

| 片段 | 复制规模 | 证据 | 收敛 |
|---|---:|---|---|
| `PANEL_HEAD` / `PANEL_BODY` / `SECTION_TITLE` | 22 / 18 / 16 份 | 每个 `routes/*` 文件顶部一份；内容只差 `mb-0`/`panel-head` | 用 `Panel` 或共享 `PanelHead`；删除 22 份本地常量 |
| KPI 卡片 / `Stat` 布局 | 20 个 `StatStrip` 调用，参数各异 | `OverviewPage` 8 列、`ChannelDetailPage` 6 列、`DatabasePanel` 4 列 | 统一最多 6 列；页面只传内容，不传布局覆盖 |
| 筛选表单 | 22 个文件 / 30 处 `<form>`，只有 3 个用 `FilterBar` | `RequestsPanel`/`FindingsPanel`/`Models` 等手写 | `FilterBar` + `FilterField`；页面只声明字段 |
| 数字格式化 | 37 个唯一导出函数，分布在 6 个文件（3 处主要实现） | `lib/monitor.ts` / `routes/system/format.tsx` / `lib/sessionSteps.ts` | 一个 `lib/format.ts`；保留逐页空值迁移表 |
| 弹层宽度/遮罩 | 480/560/720/760；z 200/201 | 见 §3.2 | `Dialog`/`Sheet` 尺寸 token：sm 480 / md 560 / lg 720 / xl 920 |
| 图标按钮 | 32×32 图标按钮遍布列表/详情 | 快照 action-group | `Button size=icon` 32 桌面；移动 ≥44 触控区（可视觉 32 + padding） |

---

## 4. 样式与 Design Tokens 乱象

### 4.1 先肯定：Tokens 本身是资产

- `styles/tokens.css` 413 行，明暗双主题、语义色（canvas/surface/text/border/accent/success/warning/danger/live/agent roles）、字体（Inter + JetBrains Mono）、间距 4~40、圆角 4~16、动效 120/180/280ms。
- 语义色有对比度测试（`tests-unit/tokens.test.js`）；`cn()` 在 60 个文件中统一类名合并；图标只用 lucide。
- 所以**不要重做配色/字体/主题**；问题是"定义了下限，页面不遵守"。

### 4.2 量化乱象

| 项 | 实测 | 说明 |
|---|---:|---|
| 任意 Tailwind utility | **380 处** | 其中 138 `tracking-[...]`、55 `leading-[...]` 属于合理微调；剩余约 188 处是真正的尺寸/层级绕过。**口径**：`01` 的 223 = 28 `text-[…]` + 195 `w-[…]`；本表 380 = 全部任意 utility，两者不是同一分母 |
| 任意 z-index | **29 处 / 13 种值**：1/2/3/4/5/6/15/90/100/200/201/300/1200 | 无 token；弹层/遮罩/toast 各自硬编码 |
| 任意圆角 | **18 处 / 10 种值**：1/2/3/4/5/8/9/10/18px | Tokens 是 4/6/8/12/16；页面出现 2/3/5/9/10/18 |
| 任意字号 | **28 处 / 18 种值**：8.5/9/9.5/10/10.5/11.5/12.5/13.5... | Tokens 注释写"12px 是下限"，XIR 图仍用 8.5~11.5；图表轴 11px |
| 内联 `style={{}}` | **26 处** | 多数是图表/时间线动态几何，可接受；`AppShell`/`CommandPalette` 3 处可 token 化 |
| 硬编码 hex | **0 处**（注释除外） | 颜色纪律很好；不要把它当问题 |
| 断点写法 | **12 种**：`sm/md/lg/xl` + `max-[720px]/[900px]/[1100px]` + `min-[721px]/[760px]/[900px]/[901px]/[1100px]` | 同一产品出现 viewport/container/任意值三套；缺统一表 |
| 控件高度 | 26/27/28/32/34/40/52px | Button default 32、sm 28、lg 40；Segmented 27；侧栏 toggle 26；账户 52 |
| Toast 入口 | 2 套 | `patterns/notify.ts` 1 调用；`sonner` 直接 11 个 consumer（业务文件口径 10，含 `lib/mutations.ts` 时为 11；13 个 import 含 `notify.ts`/`ui/sonner.tsx`） |
| 弹层实现 | 9 种 | Dialog/AlertDialog/Sheet/Confirm + 2 raw drawers + 2 custom dialogs + page dialogs |
| 字号下限 | 12px（token） vs 8.5px（实际） | XIR 图/导航 badge/图表轴是主要违规点 |

### 4.3 Design Tokens 规范草案（极简版）

> 原则：**不新增一套设计语言，只补齐缺失的层级并强制采用**。以下值沿用现有 tokens 命名；新增项标注 `NEW`。

#### 颜色（语义，禁止组件内 hex）

| 角色 | Token | 用途 |
|---|---|---|
| 画布 / 表面 | `--bg-canvas` / `--surface-1` / `--surface-2` / `--surface-3` | 页面/卡片/浮层 |
| 文本 | `--text-primary` / `--text-secondary` / `--text-tertiary` | 正文/次要/说明 |
| 边框 | `--border-subtle` / `--border` / `--border-strong` | 分隔/控件/强调 |
| 主色 | `--accent` / `--accent-solid` / `--accent-soft` / `--accent-border` | 主操作/选中/焦点 |
| 状态 | `--success*` / `--warning*` / `--danger*` / `--info*` / `--live*` | 只表达状态，不做装饰 |
| 焦点 | `--focus-ring` `NEW` = `0 0 0 3px var(--accent-soft)` | 键盘焦点统一 |

#### 字体阶梯

| Token | 值 | 用途 |
|---|---:|---|
| `--text-caption` `NEW` | 12px / 1.4 | 标签、Badge、图表轴（**绝对下限**） |
| `--text-body-sm` `NEW` | 13px / 1.45 | 密集表格、辅助信息 |
| `--text-body` `NEW` | 14px / 1.5 | 桌面正文 |
| `--text-body-lg` `NEW` | 16px / 1.6 | 移动正文、长对话、Markdown |
| `--text-title` `NEW` | 16px / 1.3 | 卡片/区块标题 |
| `--text-heading` `NEW` | 20px / 1.25 | 页面内大标题 |
| `--text-display` `NEW` | 30px / 1.15 | 页面 H1 |

规则：正文不得 <14px；标签不得 <12px；移动正文用 16px；图表轴 12px；XIR 图若保留（不建议）也不得 <12px。

#### 间距 / 布局

| Token | 值 | 用途 |
|---|---:|---|
| `--space-1..10` | 4/8/12/16/20/24/32/40 | 现有；禁 5/7/9/13/18 |
| `--page-pad-x` `NEW` | 24px 桌面 / 16px 移动 | 页面左右 |
| `--section-gap` `NEW` | 16px | 区块间距 |
| `--panel-pad` `NEW` | 20px 桌面 / 16px 移动 | 面板内边距 |
| `--content-max` `NEW` | 1440px | 超宽屏内容上限（可选） |

#### 圆角 / 阴影 / 动效

| Token | 值 | 用途 |
|---|---|---|
| `--radius-xs/sm/md/lg/xl/pill` | 4/6/8/12/16/999 | 现有；禁 2/3/5/9/10/18 |
| `--shadow-xs/sm/md/lg` | 现有 | 只用于浮层/卡片，不混用任意 shadow |
| `--transition-fast/base/slow` | 120/180/280ms | 现有 |

#### 层级（z-index）

| Token | 值 | 用途 |
|---|---:|---|
| `--z-base` | 0 | 内容 |
| `--z-sticky` | 10 | 页面头/吸顶 |
| `--z-subnav` | 20 | tab 吸顶 |
| `--z-dropdown` | 100 | 下拉/弹出 |
| `--z-overlay` | 200 | 遮罩 |
| `--z-modal` | 201 | Dialog/Sheet |
| `--z-loading` | 250 | 全局 loading 遮罩 |
| `--z-toast` | 300 | Toast |
| `--z-debug` | 1000 | 调试层 |

规则：页面不得再写 `z-[1200]`/`z-[15]`；弹层只用 `z-overlay`/`z-modal`；toast 只用 `z-toast`。

#### 控件 / 断点

| Token | 值 | 用途 |
|---|---:|---|
| `--control-sm/md/lg` | 28/32/40 | 桌面控件 |
| `--control-touch` `NEW` | 44 | 移动触控目标（视觉可 32 + 透明扩展） |
| `--row-compact/row` | 40/56 | 列表行高 |
| 断点 | 640 / 900 / 1280 | 移动/平板/桌面；container query 仅用于嵌入列表 |

#### 可直接落地的 token 片段

```css
:root {
  /* NEW: text aliases, keep existing --text-* values */
  --text-caption: 0.75rem;
  --text-body-sm: 0.8125rem;
  --text-body: 0.875rem;
  --text-body-lg: 1rem;
  --text-title: 1rem;
  --text-heading: 1.25rem;
  --text-display: 1.875rem;

  /* NEW: layout */
  --page-pad-x: 24px;
  --section-gap: 16px;
  --panel-pad: 20px;

  /* NEW: z-index scale */
  --z-sticky: 10;
  --z-subnav: 20;
  --z-dropdown: 100;
  --z-overlay: 200;
  --z-modal: 201;
  --z-loading: 250;
  --z-toast: 300;
  --z-debug: 1000;

  /* NEW: control heights */
  --control-sm: 28px;
  --control-md: 32px;
  --control-lg: 40px;
  --control-touch: 44px;

  /* NEW: focus */
  --focus-ring: 0 0 0 3px var(--accent-soft);
}

@media (max-width: 640px) {
  :root {
    --page-pad-x: 16px;
    --panel-pad: 16px;
    --text-body: 1rem; /* 移动正文 16px */
  }
}
```

### 4.4 Tokens 执行规则（比新增 token 更重要）

1. **禁止页面定义 `PANEL_HEAD`/`PANEL_BODY`**；只能 import `Panel`/`PanelHead`。
2. **禁止 `z-[...]`/`rounded-[...]`/`text-[...]` 新值**；需要新值先加 token。CI 用 regex 白名单检查。
3. **禁止直接 `toast()`**；只能 `notify()`。
4. **禁止页面自己写 `<Dialog>` 尺寸/遮罩**；用 `Dialog size="sm|md|lg|xl"`。
5. **禁止新增 `format*`**；只能 import `lib/format.ts`。
6. **禁止 `style={{}}` 新代码**（动态图表坐标除外，需注释）。
7. **移动端所有可点元素 ≥44×44**；视觉 32 时用 `::before`/padding 扩展。

---

## 5. 边缘交互态完整性核查

### 5.1 总表

| 页面 | Loading | Empty | Error | 极端数据 |
|---|---|---|---|---|
| 概览 | ❌ 文字 `EmptyState("加载中")`，无骨架 | ⚠️ 全 0 数据无引导 | ❌ `EmptyState danger`，无重试 | ⚠️ 8 KPI/4 图，移动 4,856px |
| 流量 | ❌ 文字 `EmptyState`，列表区域跳动 | ❌ `RequestList` 空态无"清除筛选" | ❌ `EmptyState danger`，无重试 | ❌ 27 行 11,525px；50 行/页 |
| Trace 详情 | ❌ 每个 tab 文字加载；对话区闪烁 | ⚠️ 无 observation 时 fallback | ❌ `EmptyState danger`，无重试 | ⚠️ 9 tab 滚动；长文本可换行 |
| Session 详情 | ❌ 文字加载 | ⚠️ 无请求时无引导 | ❌ 无 `ErrorState` | ❌ 7 tab 4 行；9 请求 4,359px |
| 渠道 | ❌ 文字加载 | ⚠️ 无渠道时"新增"入口不明显 | ⚠️ 写操作 toast，读失败无重试 | ❌ 卡片嵌套交互；零时间戳 |
| 模型 | ❌ 文字加载 | ❌ 无"去渠道配置" | ❌ `EmptyState danger`，无重试 | ❌ 3 卡 2,099px；描述 3 行 |
| 质量 | ❌ 文字加载 | ❌ findings 空态无操作 | ⚠️ 面板级 danger，无重试 | ⚠️ 7 tab；移动 3 个隐藏 |
| 系统 | ❌ 文字加载 | ✅ 主机不支持有说明 | ⚠️ 读取失败无重试 | ⚠️ 8 tab；移动 4 个隐藏 |

### 5.2 Loading：文字空态冒充骨架

- **20+ 页面**用 `EmptyState` 渲染"加载中"：`OverviewPage.tsx`、`RequestsPanel.tsx`、`SessionsPanel.tsx`、`TraceDetailPage.tsx`、`ChannelDetailPage.tsx`、`FindingsPanel.tsx`、`AnalysisPanel.tsx`、`XirStructurePanel.tsx` 等。
- 只有 **2 个页面**用 `AsyncBoundary`（`DataHealthPanel`、`SecretSuppressionsPanel`）；`LoadingRegion`/`ErrorRegion`/`EmptyRegion` 只有 1~2 个调用。
- 结果：首屏先出现一个虚线框 + "加载中"，数据到达后被完整内容替换，**布局高度变化**（CLS）。概览/流量/模型尤其明显。
- 全局还有 `PageLoadingMask`（200ms 延迟 + 遮罩 + 顶部 pill），与页面文字加载**双重提示**；`AsyncBoundary` 的 skeleton 会关闭遮罩，但绝大多数页面没接。
- **建议**：所有页面改用 `AsyncBoundary`；骨架形状匹配最终布局（KPI 4 块、图表 2 块、列表 6 行）；全局遮罩只保留给"路由切换/无骨架"的兜底。

### 5.3 Empty：没有下一步

- `EmptyState` 在 49 个文件出现，但只有 **5 处**带 `action=`（`SecretSuppressionsPanel`、`SecretMappingsPanel`、`UpdateCheckDialog`、`TraceResources`、`States` 内部）。
- 典型缺失：
  - `RequestList` 空态："没有找到请求"——没有"清除筛选"。
  - `ModelSquarePanel` 空态："暂无模型"——没有"去渠道启用模型"。
  - `FindingsPanel` 空态："没有发现项"——没有"去重分析"。
  - `SessionsPanel`/`ProjectsPanel` 空态——没有"去接入"。
- **建议**：空态必须回答"为什么空 + 下一步做什么"；至少一个按钮。筛选导致的空态优先给"清除筛选"。

### 5.4 Error：没有重试，甚至没有中文

- `ErrorState` 只在 2 个组件内部使用（`async-boundary`、`data-table`），**没有页面直接 import**；大多数页面用 `EmptyState tone="danger"`，**没有重试按钮**。
- `useJSON` 默认 `retry:false`，首个失败就渲染错误；没有全局 toast/上报。
- `MonitorErrorBoundary` 的 fallback 是**硬编码英文**：
  - `"Unable to render this page"`
  - `"The monitor UI hit a rendering error."`
  - 无 `重新加载`/`返回上一页`；只 `console.error`。
- **建议**：页面级错误统一 `ErrorState` + `重试` + `返回`；全局 boundary 用 i18n + 重试 + 上报（可选）。

### 5.5 极端数据

- **没有页面级横向溢出**：8 个核心页 `scrollWidth = innerWidth`（390）；长文本/代码块有 `break-words`/`overflow-wrap:anywhere`/`line-clamp`，表格有 `overflow-x-auto`（`StepsStatsTable.tsx:156`）。这一点做得不错。
- **但纵向失控**：流量 11,525px、概览 4,856px、Session 4,359px；50 行/页时流量约 17,000px。
- **Tab 溢出**：Trace 9 tab（584 vs 342）、Quality 7 tab（3 隐藏）、System 8 tab（4 隐藏）；可横向滚动，但没有渐隐/箭头/指示，用户不知道后面还有。
- **数据格式**：渠道"最近探测"零值显示 `1/01/01 08:05:43`；应显示"未探测"。
- **长会话/长轨迹**：Session 请求序列无分页/虚拟化；Trace 对话无虚拟化（100 步会很长）。
- **建议**：移动列表每行 ≤120px、每页 ≤20；Tab ≤4；超出的 tab 进"更多"；缺省值统一 `—`/`未探测`；长列表虚拟化。

---

## 6. 移交 07 的前端任务清单

> 详细任务与验收已补充到 `07_refactoring_blueprint.md` 的「前端 UI 重塑与组件收敛任务」章节；这里只列 ID 与依赖。

| ID | 任务 | 依赖 | 串/并 | 验收 |
|---|---|---|---|---|
| UI-S1 | Design tokens 冻结：补 caption/body/body-lg、z-index、control/touch、breakpoint；禁任意值 | — | 串行 | token 表评审通过；CI regex 生效 |
| UI-S2 | 唯一底座裁决：Panel/Card、StatStrip、DataTable、FilterBar、Dialog/Sheet、Badge、AsyncBoundary | UI-S1 | 串行 | 组件矩阵签字；旧原语标记 deprecated |
| UI-S3 | 删除死组件/死依赖 + 22 份 PANEL_HEAD + shim | UI-S2 | 并行 | 引用 0；构建通过 |
| UI-P1 | 概览：8 KPI→4、4 图→2、复查上移、骨架 | UI-S2 | 并行 | 桌面 <1,200px；移动 <2,000px；首屏见复查 |
| UI-P2 | 流量：表格化/2 行卡片、筛选折叠、底部分页、行可点 | UI-S2 | 并行 | 桌面行 ≤56px；移动行 ≤120px；27 行移动 <4,500px |
| UI-P3 | Trace 详情：9→4 tab、单主操作、摘要折叠、一个 DTO | UI-S2 + 07 P1-S4/S5 | 并行 | 移动 4 tab 全可见；首屏 1 个主按钮 |
| UI-P4 | Session 详情：7→3 tab、标题改 session ID、健康度合并、请求分页 | UI-S2 + 07 P2-S2 | 并行 | 移动 tab 1 行；首屏见时间线 |
| UI-P5 | 渠道：列表优先、表格/2 行卡、操作拆链、路由移出 | UI-S2 | 并行 | 列表 y<400；无嵌套交互；零值显示"未探测" |
| UI-P6 | 模型：三入口合一、表格化、去描述、去重复链接 | UI-S2 | 并行 | 一页三 tab；列表行 ≤64px；移动 ≤2 行 |
| UI-P7 | 质量：7→3 tab、findings 表格、XIR 移 docs、health 移 System | UI-S2 | 并行 | 3 tab；移动无隐藏 tab |
| UI-P8 | 系统：8→6 tab、状态摘要、About 合并 | UI-S2 | 并行 | 6 tab；移动可横向滚动且有提示 |
| UI-C1 | Modal/Drawer 收敛：raw drawer → Sheet；页面 Dialog 用统一尺寸 | UI-S2 | 并行 | 只有 Dialog/Sheet/useConfirm 三入口 |
| UI-C2 | Badge 收敛：InlineTag → Badge；MiniToken/LatencyMetric 内部用 Badge | UI-S2 | 并行 | InlineTag 引用 0；视觉回归通过 |
| UI-C3 | 状态收敛：AsyncBoundary 全量；删 ui/states/LoadingOverlay 页面用法 | UI-S2 | 并行 | 20+ 页面骨架；错误有重试 |
| UI-C4 | URL 状态收敛：nuqs + useUrlFilters；删 setOrDeleteParam 双写 | UI-S2 | 并行 | 刷新保持筛选；URL 单一来源 |
| UI-C5 | 表格收敛：DataTable 唯一公开；手写表用 ui/table；StepsStatsTable 保留专用 | UI-S2 | 并行 | data-table 覆盖 80% 列表 |
| UI-C6 | 视觉一致性：Panel、圆角、z-index、字号、触控目标 | UI-S1/S2 | 并行 | 任意值 <20；移动触控 ≥44 |
| UI-C7 | 空态动作：Requests/Models/Findings/Sessions 加 action | UI-C3 | 并行 | 4 个空态有下一步 |
| UI-C8 | 全局 ErrorBoundary：i18n + 重试 + 返回 | UI-C3 | 并行 | 中文 + 可恢复 |

---

## 7. 附录：度量数据

### 7.1 移动端可交互尺寸

| 页面 | 可交互元素 | 尺寸 <44 的比例 | 备注 |
|---|---:|---:|---|
| 概览 | 40 | 39 (98%) | 时间窗口 27px 高；侧栏/账户 32~36 |
| 流量 | 122 | 122 (100%) | 行内链接多；图标按钮 32×32；分页 28px 高 |
| Session | 51 | 44 (86%) | 7 个 tab 78px 高；按钮 32 |
| 渠道 | 16 | 12 (75%) | 卡片内 Switch/按钮 |
| 模型 | 23 | 19 (83%) | 卡片链接大，但 tab/分页小 |
| 质量 | 20 | 20 (100%) | tab 39px；分页 28 |
| 系统 | 12 | 12 (100%) | tab 39px |
| 事件 | 19 | 18 (95%) | 过滤/分页 |
| 接入 | 6 | 6 (100%) | tab/按钮 |
| 插件 | 74 | 74 (100%) | 大量卡片操作 |

> `<44` 不等于全部违规（文本内联链接可豁免），但图标按钮、分页、tab、Switch 的 27~39px 是实际触控风险。

### 7.2 组件引用计数（关键项）

| 组件 | 引用文件数 | 结论 |
|---|---:|---|
| `InlineTag` | 45 | 事实标准；`Badge` 需迁移 |
| `Badge` | 5 | 新原语未采用 |
| `EmptyState` | 49 | 事实标准；`EmptyRegion` 1 |
| `AsyncBoundary` | 2 | 设计正确，采用率极低 |
| `ErrorState` | 2 个组件内部 | 错误态几乎未采用 |
| `FilterBar` | 3 | 21 个 `<form>` 手写 |
| `DataTable` | 2 | 表格抽象未采用 |
| `Surface` | 0 | 死原语 |
| `Panel` | 1 | 仅 LivePage |
| `MetricTile` | 1 | 仅 LivePage |
| `Card` | 32 | 事实标准 |
| `StatStrip` | 20 | 事实标准 |
| 本地 `PANEL_HEAD` | 22 份 | 最大一致性债 |
| 格式函数 | 37 个唯一 / 6 文件（3 处主要实现） | 三套实现 |

### 7.3 设计系统"两代"对照

| 代际 | 代表 | 采用 | 状态 |
|---|---|---|---|
| 旧 | `Card`、`PANEL_*`、`InlineTag`、`EmptyState`、`StatStrip` | 20~49 文件 | 事实标准，但硬编码/复制多 |
| 新 | `Panel`/`Surface`、`Badge`、`AsyncBoundary`、`EmptyRegion`、`MetricTile` | 0~5 文件 | 设计更正确，但几乎没采用 |
| 结论 | — | — | **不要再造第三代**；选一套（旧的原语 + 新的状态/语义）强制统一 |

---

## 8. 最后：设计评审的 10 条硬标准

1. 首屏只允许一个主按钮；次操作进 icon/溢出。
2. 页面分区 tab ≤4；超出的进"更多"或内联。
3. 列表行桌面 ≤56px、移动 ≤120px；每行 ≤7 个字段。
4. 移动端筛选默认折叠；已选条件以 chip 展示。
5. 所有加载态用匹配布局的骨架，不用"加载中"文字。
6. 所有错误态有重试；所有空态有下一步。
7. 弹层只有 Dialog/Sheet/Confirm 三入口；禁止嵌套交互元素。
8. 只使用 tokens 的字号/圆角/z-index/间距；CI 阻止任意值。
9. 触控目标 ≥44×44；视觉可 32 + 透明扩展。
10. 桌面/移动截图必须成对进入评审；没有移动截图的页面不算完成。
