# Monitor UI 设计系统

读法：**必须 / 不要** 是硬规则（违反即评审不通过）；**建议** 是可偏离但要在 PR 里说明理由的默认做法；其余是当前代码事实。范围是 `web/monitor-ui`；`src/components/monitor/*` 是领域专用件，可以有领域特有的形态，但仍受本文的令牌、排版、尺寸与无障碍规则约束。

本文是 Monitor 前端（`web/monitor-ui`）的设计事实源：主题、配色、排版与数值、尺寸、交互逻辑、组件格式与验收方式。改 UI 的人与 AI agent 先读本文，再读代码里的注释。

事实来源是代码，不是图片：`src/styles/tokens.css`（颜色、排版、间距、圆角、动效、层级）、`src/styles/tailwind.css`（令牌到 Tailwind 工具类的桥接）、`src/styles/base.css`（文档重置与焦点）、`src/components/ui/*`（基础件）、`src/components/patterns/*`（模式件）。本文与代码冲突时以代码为准，并修正本文。

## 1. 设计原则

产品的定位是"精密仪器面板"：近黑底、单一紫色强调、状态色只表达状态、数据密度高但不拥挤。七条纪律贯穿下面所有规则：

1. **层级**：每页自上而下是 身份与状态（页头）→ 关键指标（KPI，≤6 格）→ 主内容 → 细节。1440×900 下主内容从约 25%–30% 高度开始；筛选/工具栏最多一行。
2. **上下文**：任何位置都能回答"我在哪、这是什么、怎么回去"。详情页页头带身份（状态、ID、时间）；返回回到来源页并保留筛选、分页与时间窗。
3. **颜色语义**：一个颜色只表达一种含义。紫色 = 当前选中 / 主操作 / 焦点；绿、琥珀、红 = 状态；属性与分类徽标 = 中性灰。
4. **排版与数值**：12px 是字号下限；数字等宽；数值列右对齐；精度一致。
5. **控件与边界**：表单控件的边界在每个表面上 ≥3:1；可点击目标高度 ≥28px；内容不被裁切（溢出要么滚动、要么换行）。
6. **图表**：计数轴用整数刻度且不重复、峰值不顶格；时间轴按真实时间比例；缺失采样断开而不是补 0；状态语义的系列用状态色；同一指标在不同图表里同色。
7. **一致**：同一类元素只有一种实现（弹窗、筛选框、列表、页头、徽标），优先复用基础件与模式件，不复制类名字符串。

### 1.1 设计语言：为什么是"克制"而不是"炫酷"

这类产品（开发者工具、观测控制台）的主流方向是精确、快速、密集、可扫描，而不是装饰。参照对象是 Linear、Vercel、Raycast 这一类工具的共同点：细发丝线、小圆角、等宽数字、克制的单色强调、键盘优先、即时反馈、零布局抖动。这里的"炫酷"等于这些工艺细节，而不是渐变、发光或玻璃拟态。

气质关键词：克制、精确、密集、可扫描、可信。

明确不做：

- 不做渐变背景、发光、玻璃拟态、大插画、装饰性背景纹理（画布是平的）。
- 不用 emoji 当图标，不引入彩色图标集；图标只用 lucide-react 线性图标。
- 不做弹跳、回弹、视差、自动轮播；动效只表达状态变化。
- 不为"好看"牺牲对比度、点击目标或首屏信息量。
- 不引入第二套配色：Tailwind 默认调色板（`bg-blue-500`、`text-gray-400` 等）不使用，只用桥接的语义色。

这些"不做"不是审美偏好：观测控制台的价值在于让异常被一眼看到，装饰层会与状态色争夺注意力。

## 2. 主题

- 双主题：`data-theme="dark" | "light"`，由 `lib/theme.ts` 的 `applyTheme` 写入 `<html>`（同时写 `.dark` 类）；偏好为 `system` 时跟随操作系统。默认深色；切换在侧栏账户面板里。`public/theme-init.js` 在首屏前应用已存偏好。
- 深色是近黑画布加逐级提亮的表面；浅色是画布比卡片暗一级、靠描边与阴影分层。两者各自声明表面、文本、边框、强调、角色与图表色，不是互相取反。
- 状态色阶来自 `@radix-ui/colors`（`-dark` 文件在 `.dark` 下重指向同一组语义名），所以一个状态令牌只需声明一次。
- `tests-unit/tokens.test.js` 断言主题关系：三级文本在每个表面 ≥4.5:1；角色色 ≥4.5:1；状态色作为文本与作为底色都可读；实心填充与表面 ≥1.2:1；三级边框有序；控件边界 ≥3:1；表面逐级 ≥1.05:1；语义图表系列解析到对应状态色。

## 3. 配色

所有颜色都通过语义类名或 CSS 变量使用，**不写死 hex**。

### 3.1 表面、文本、边框

| 语义 | 令牌（深 / 浅） | Tailwind | 用途 |
| --- | --- | --- | --- |
| 画布 | `--bg-canvas` `#0a0a0d` / `#f7f7f8` | `bg-background` | 页面底 |
| 表面 1 | `--surface-1` `#121217` / `#ffffff` | `bg-card` | 卡片、面板、弹窗 |
| 表面 2 | `--surface-2` `#18181d` / `#f3f3f5` | `bg-secondary` | 次级面、表头、输入框底 |
| 表面 3 | `--surface-3` `#1f1f26` / `#e9e9ee` | `bg-accent` | 悬停面、选中行底 |
| 内凹面 | `--surface-inset` `#08080b` / `#f1f1f4` | `bg-input` | 代码块、内凹区域 |
| 文本 1 | `--text-primary` `#f4f4f6` / `#18181b` | `text-foreground` | 正文、标题 |
| 文本 2 | `--text-secondary` `#a6a6b0` / `#52525b` | `text-muted-foreground` | 次要说明 |
| 文本 3 | `--text-tertiary` `#8a8a94` / `#66666e` | `text-faint` | 标签、表头、刻度（≥4.5:1） |
| 边框 | `--border-subtle` / `--border` / `--border-strong` | `border-border-subtle` / `border-border` / `border-border-strong` | 布局发丝线、卡片边、可辨识的边界 |
| 控件边界 | `--control-border` `#6a6a73` / `#85858e` | `border-control-border` | 表单控件的边（3:1） |

三级边框是布局发丝线（对卡片 1.2–2.1:1），不是控件边界：输入框的边必须用 `--control-border`。

### 3.2 强调色（紫）

`--accent`（文本/图标）、`--accent-solid`（填充）、`--accent-hover`、`--accent-soft`（底色）、`--accent-border`（边）、`--accent-strong`（底色上的字）、`--on-accent`。Tailwind：`text-brand`、`bg-brand-solid` / `bg-primary`、`bg-brand-soft`、`border-brand-border`、`text-brand-strong`。

语义只有三种：**当前选中**（导航项、页内 tab、选中行）、**主操作**（每页唯一的主按钮）、**焦点**（焦点环、键盘焦点面）。不用它给角色、容器底色或分类上色。

### 3.3 状态色

`success` / `warning` / `danger` / `info`，各有五个台阶：`tone`（文本与图标，色阶 11）、`-solid`（填充，色阶 9）、`-soft`（底色，色阶 3）、`-border`（边，色阶 7）、`-strong`（底色上的字，色阶 12），以及 `--on-*`。

语义：只表达状态（成功、警告、失败、信息）。徽标配方是 `-soft` 底 + `-strong` 字。状态不只靠颜色：徽标与行状态同时带图标或文字。

### 3.4 live 与角色色

- `--live`（青绿）：实时连接与"正在流式"的东西。连接正常不是"健康"，所以它不是状态色；实时指示用 `text-live`，不用 `text-success`。
- 角色色 `agent-user`（蓝）、`agent-reasoning`（紫）、`agent-tool`（石板灰）、`agent-assistant`（强调紫）、`agent-mask`（品红）：对话里的**作者**，不是健康判断。工具角色刻意用石板灰——琥珀是警告色，一屏工具调用不该看起来像一屏警告。

### 3.5 图表色

- 分类：`--chart-1` … `--chart-8`。系列是分类不是状态，所以这是一套独立词汇。
- 语义系列：`--chart-danger` / `--chart-warning` / `--chart-success`（解析到对应状态色）。失败曲线用红色，不用下一个调色板槽位。
- `--chart-grid`：网格线（浅色主题下是实色发丝线）。

### 3.6 颜色规则

- 属性徽标（供应商、来源、存储方式、管理入口）一律中性：`bg-secondary text-muted-foreground border-border-subtle`。
- 同一个事实不用两套颜色（"已启用"徽标与开关是同一个状态，只用状态色）。
- 需要警示但不是错误的信息用琥珀（例如"插件已停用"），红色只给失败。

### 3.7 令牌治理

- 颜色、排版、间距、圆角、动效、层级的唯一事实源是 `tokens.css`；Tailwind 只通过 `@theme inline` 桥接，不新增第二套值。
- 新增语义令牌：两个主题都声明、在 `tailwind.css` 桥接、在 `tests-unit/tokens.test.js` 断言关系；缺任何一步都视为未完成。
- 命名：`--<语义>-<台阶>`，台阶为 `solid` / `soft` / `border` / `strong` / `hover`。
- 不使用 Tailwind 默认调色板与默认字号（`text-sm` 等已在桥接里重定义为项目阶梯）。

## 4. 排版与数值

- 字体：Inter Variable（界面）与 JetBrains Mono Variable（ID、URL、代码、路径），随包内嵌，不依赖系统字体。
- 字号阶梯（px）：`text-label` 12 · `text-xs` 12 · `text-sm` 13 · `text-base` 14 · `text-md` 15 · `text-lg` 17 · `text-xl` 24 · `text-2xl` 30；语义别名 `text-caption` 12 · `text-body-sm` 13 · `text-body` 14 · `text-body-lg` 16 · `text-title` 18 · `text-heading` 22 · `text-display` 30。页标题用 `text-title`（18px）。
- **12px 是下限**。`tests-unit/type-floor.test.js` 扫描源码，任何 `text-[Npx]`、`fontSize: N`、`font-size: Npx`（N<12）都会让单测失败。
- 行高 1.5；标题字重 600；标签用 `text-label` + 字间距 + 大写。
- 数值：所有数字 `tabular-nums`；数值列右对齐（表头与单元格一致）；同一列精度一致；零值与缺失值有固定写法（缺失写 `—`）。
- 等宽字体用于 ID、URL、路径、代码、摘要；正文不用等宽。
- 截断用 `truncate` + `title`（或 `line-clamp`），不裸裁。

### 4.1 数字、时间与单位

- 一切格式化走 `src/lib/monitor.ts` 的 `format*` 函数，组件里不手写：`formatCount`（计数，K/M 缩写）、`formatTokenCount`（token 量级）、`formatDuration`（耗时，`precise` 才附精确毫秒）、`formatDateTime` / `formatTime`、`formatRate` / `formatTokenRate`、`formatCacheRate`、`formatRateAvg`。精确值放 `title`（`formatRawNumber` / `formatRawDuration`）。
- 缩写只用于量级（9.9K、824M）；配置、审计、计数徽标用原值。
- 单位写进标签或紧跟数值（`轮询间隔（毫秒）`、`10.9 GiB / 31.2 GiB`），不靠读者猜。
- 时间：列表用绝对时间（`formatDateTime`），趋势用 `formatTimelineBucketLabel`；窗口名用统一词表（今日 / 近 7 天 / 近 30 天 / 全部）。
- 缺失值统一写 `—`，零值写 `0`，两者不混用。

## 5. 间距、圆角、尺寸、动效、层级

- 间距：4px 栅格（`--space-1` 4 … `--space-10` 40）。页面左右内边距 24（`px-6`），面板内边距 16–20，区块间距 16（`gap-4`）。
- 圆角：`--radius-xs` 4 · `-sm` 6 · `-md` 8 · `-lg` 12 · `-xl` 16 · `-pill` 999。控件 8，卡片/面板 12，弹窗 16，徽标与开关 999。
- 控件高度：`--control-sm` 28 · `-md` 32 · `-lg` 40 · `-touch` 44。按钮默认 32（`h-8`），小号 28，大号 40。
- **最小可点击高度 28px**（图标按钮、开关、链接按钮、树展开按钮）；行内文本链接除外，但命中区不小于 24×24。
- 列表行高：紧凑 32、常规 40；数据行最多两行信息。
- 侧栏：264px，折叠 72px；`<720px` 换成抽屉 + 顶栏（顶栏带 `<nav>` 地标），720–1180px 仅图标。
- 动效：`--ease-out-soft`，`--transition-fast` 120ms · `-base` 180ms · `-slow` 280ms；弹层进入 200ms、退出 120ms。`prefers-reduced-motion` 下全部关闭。
- 层级：`--z-base` 0 · `-sticky` 10 · `-dropdown` 100 · `-overlay` 200 · `-modal` 300 · `-toast` 400 · `-tooltip` 500。

### 5.1 响应式

桌面优先：1440×900 是主要设计视口，1024–1279 是窄桌面，`<720px` 走手机布局（侧栏换抽屉、表格换卡片、详情页单列）。手机是"可用的降级"，不是独立产品：不做手机专属功能，只保证每页可读、核心动作可达、无横向滚动。当前断点值分散（见第 9 节 #196），统一之前不要新增临时断点。

### 5.2 性能预算

- 超过 50 行的列表虚拟化；能用分页就分页。
- 页内 tab 只挂载激活面板；图表、Markdown、代码块懒加载。
- 切换筛选或分页时保留旧数据直到新数据到达，不整页闪骨架。
- 骨架与真实内容同尺寸，CLS < 0.1；图标与图片声明尺寸。
- 输入延迟 < 100ms；搜索输入防抖。
- 大 JSON 分块渲染或虚拟化；原始数据默认折叠。
- 首屏不被次要数据（徽标、版本号、队列状态）阻塞。
- 用 `bun run test:ui:measure`（`tools/ui_measure/measure.capture.js`）记录页面高度、tab 数、行高、触摸目标与首屏预算（JS gzip、LCP），两次运行对比。

### 5.3 动效原则

- 动效表达状态变化（出现、消失、展开、加载），不做装饰；每屏最多 1–2 个动效元素。
- 只动 `transform` 与 `opacity`，不动宽高与布局属性。
- 进入用减速曲线，退出更快；动画可被打断。
- 数字不动画（等宽数字直接更新）。

## 6. 交互逻辑

### 6.1 外壳与导航

- 侧栏 4 组：**监控**（概览、实时、流量）、**质量**（质量、事件）、**配置**（渠道、模型、路由、插件、接入）、**系统**（系统、关于）。组名不与条目同名；管理员条目对非管理员隐藏。
- 旧地址（`/requests`、`/sessions`、`/analysis`、`/tokens`、`/providers`）重定向并保留查询串，导航项在重定向期间保持高亮；详情路由归入所属分组（`/upstreams/:id` 归入路由）。
- 每页第一个可聚焦元素是"跳到主要内容"；路由切换后焦点移到内容区；粘性头部高度由外壳测量并写入 `--sticky-chrome-h`，被它遮住的目标会留出偏移。
- 命令面板 `⌘K` / `Ctrl K` 与侧栏目的地一致。

### 6.2 页头与身份

`PageHeader({ title, actions, meta })` 是唯一页头：吸顶、左侧标题、右侧页面级操作（时间窗优先）。`meta` 放**属于标题的身份**——详情页的状态徽标（图标 + 文字）、短 ID（等宽、可复制、`title` 显示全 ID）、时间、耗时——它随页头吸顶，滚动到长对话末尾时仍能回答"这是哪条追踪"。

### 6.3 页内 tab

- 激活的 tab 写在 `?tab=`（`TabbedPage`），默认 tab 省略参数；切换保留其他查询参数。
- 详情页的 tab 条吸顶（`data-sticky-chrome`），列表页的 tab 条随内容滚动。
- tab 数量超过 6 个时先合并。

### 6.4 列表、筛选与分页

- 筛选、分页、时间窗都写入 URL，刷新与分享后仍在；重置回到默认。
- 筛选栏一行：搜索（占剩余宽度，下限 220px）→ 关键维度 → "更多筛选"（次要维度收进弹层，激活时按钮带圆点）→ 应用（主按钮）/ 重置（次按钮）。
- 计数紧贴它描述的搜索框（`共 N 个渠道`），不孤悬在行尾。
- 分页在表格下方；总数在上方统计条里，不重复。
- 数据行最多两行信息；多指标单元格固定行数，不随数值折行；预览文本跨整行截断。
- 表头与行使用同一套列定义；数值列右对齐。

### 6.5 详情页与返回

- 详情页返回**来源页**：`lib/origin.ts` 按分区记录最后一个列表 URL（外壳在路由变化时写入，详情路由不覆盖），返回控件优先读它，读不到再回默认列表。
- 列表页把当前完整 URL（含筛选、分页、时间窗）作为来源；详情页之间的跳转不覆盖来源。
- 破坏性操作二次确认（`useConfirm`），确认文案说明后果。
- 详情页的计数与其列表同源；口径不同时在标题里写明限定词。

### 6.6 表单

- 每个字段有可见标签（`Label` + `htmlFor`），不是只有占位符；说明文字在字段下方，约束（阈值、单位）写进标签或说明。
- 提交反馈：进行中禁用按钮并显示状态，成功/失败用 toast；失败信息说明原因与下一步。
- 长表单用底部粘性操作栏（主按钮在右），并给内容留出操作栏高度。
- 同一页面的字段栅格一致（所有分组相同列数）。

### 6.7 状态：加载、空、错误、实时

- 加载用骨架（`SkeletonText` / `SkeletonTable` / `SkeletonList` / `SkeletonCard` / `SkeletonStatStrip`），不用整页遮罩。
- 空状态给标题、说明与下一步动作（`EmptyState`）；次要队列为空时折叠成一行汇总。
- 错误状态可重试（`ErrorState`），不渲染原始错误文本。
- 实时连接状态在侧栏底部一个图标里（`live` 色），带 `aria-live`。

### 6.8 图表

- 计数轴：整数刻度、不重复、峰值上方留一格。
- 缺失采样保留为 `null` 并断开连线，不补 0、不跨缺口连线。
- 时间序列用比例时间轴（`timeAxis="proportional"`），刻度 `HH:mm:ss`。
- 系列色：分类用 `--chart-N`，状态语义用 `--chart-danger` 等；同一指标在趋势图与环形图里同色。
- 刻度与图例 12px；图例在图下方；空数据有专门的空态。

### 6.9 键盘与无障碍

- 焦点环统一（2px `--accent-solid`）；不要移除。
- 装饰图标 `aria-hidden="true"`；图标按钮有 `aria-label`；有可见文字时图标不进无障碍树。
- 状态不只靠颜色（图标 + 文字）；表格用 `<th>`，排序列有 `aria-sort`；toast 用 `aria-live` 且不抢焦点。
- 弹层：焦点进入、Tab 不逃出、Esc 关闭、关闭后焦点回到触发元素。
- 图标用 lucide-react，尺寸统一（`size-3.5` / `size-4`），不用 emoji 当图标。

### 6.10 状态与图表的补充规则

- 重新取数不重置页面：保留旧数据并显示轻量指示（`RefetchIndicator`）；筛选与分页切换用上一页数据占位。
- 部分失败：失败的区块各自显示错误与重试，不让整页变成错误页。
- 实时连接断开：侧栏指示进入重试状态，页面保留最后一份数据并标明不是实时。
- 图表选型：趋势 → 折线（`MultiLineChart`）；少量类别对比 → 横向条（`DataBars`）；占比 → 环形（`UsageDonut`，建议不超过 5 片）；明细 → 表格。同一问题不混用两种图。
- 一张图建议最多 4 条系列，超过就改表格或分组。零值不是空数据：全零时画零线并保留坐标轴；无数据时用空态文案。
- 图表必须有文字替代（标题 + 关键数值或数据表）。

### 6.11 键盘

- `⌘K` / `Ctrl K`：命令面板（全局，含输入框内）。
- `Esc`：关闭弹层、取消。
- `←` `→`：在 tab 组、分段控件、单选组内移动。
- `Enter` / `Space`：激活行、按钮、开关。
- `↑` `↓`：在表格行之间移动（`DataTable`）。
- `Tab`：第一个停靠点是"跳到主要内容"。

不要新增全局快捷键而不写进本表；新快捷键必须能被 `Esc` 取消，且不覆盖浏览器与读屏默认键。

### 6.12 领域词汇：AI 流量

这个控制台观测的是 LLM API 流量。呈现这类数据有固定词汇，不要为同一件事发明新说法：

- **token 用量**：输入 / 输出 / 缓存 / 合计 + 缓存命中率（`TokenBadge`）；量级用 `formatTokenCount`，精确值在 `title`。
- **延迟**：TTFT（首字节时间；非流式请求没有）与耗时（总时长）分开展示，不合并成一个"延迟"。
- **速率**：tok/s 与 RPM / TPM 分开；窗口平均与峰值标注清楚。
- **对话角色**：user / assistant / reasoning / tool / mask，角色色 + 文字标签。
- **工具调用**：调用名、调用 ID、参数（JSON）、结果四段；失败的结果带状态标记。
- **状态码**：2xx 成功、4xx/5xx 失败；徽标是图标 + 文字，不只靠颜色。
- **遮蔽值**：明确标注"已遮蔽"，不显示原值。
- **发现项**：严重度 + 类别 + 证据位置，可定位到原文。
- **身份**：trace ID / session ID / request ID 用等宽；列表显示短 ID，`title` 给全 ID。
- **模型 / 渠道 / 上游**：模型是名称，渠道是配置连接，上游是运行时目标；三者不混称。

边界：控制台里没有 AI 助手界面——被观测的 AI 是流量本身。不要在控制台里加聊天式问答、自动摘要或"让 AI 解释这条 trace"之类的入口；分析能力通过确定性检测器与过滤器提供。

## 7. 组件格式

### 7.1 基础件（`src/components/ui`）

| 组件 | 变体 / 尺寸 | 规则 |
| --- | --- | --- |
| `Button` | variant：`default`（描边透明底）、`primary`（紫实心）、`ghost`（描边次级面）、`subtle`（无框）、`danger`、`link`；size：`sm` 28 / `default` 32 / `lg` 40 / `icon` 32 / `icon-sm` 28 | 每页只有一个 `primary`；危险操作用 `danger` 并与主操作分开；链接用 `asChild` |
| `Badge` | variant：`default`、`outline`、`brand`、`success`、`warning`、`danger`、`info`、`agent-*`、`live`；高 20px | 底色 `-soft` + 字 `-strong`；属性徽标用 `default` |
| `Input` / `Label` / `Textarea` | 高 32px（多行最小 80px） | 边用 `border-control-border`；标签可见 |
| `Select` | Radix Select；触发器高 32px | 同上 |
| `Checkbox` / `Switch` | 复选框 16px（标签包住）；开关 48×28 | 开关高度对齐 `--control-sm` |
| `Tabs` | Radix Tabs（下划线式） | 页内 tab 用 `TabStrip` 包装 |
| `SegmentedControl` | 单选组（`role="radiogroup"`） | 3–4 个互斥视图；激活态清晰 |
| `Dialog` | `size`：`sm` 480 / `md` 560 / `lg` 720 / `xl` 920（上限 92vw）；`showClose` | 页面只传 `size`，不传像素宽度 |
| `AlertDialog` / `Sheet` / `DropdownMenu` / `Popover` / `Tooltip` / `Command` | Radix 原语 | 弹层统一用这些，不手写外壳 |
| `Table` | 真实 `<table>` 部件 | 列表用 `DataTable` 或共享行网格 |
| `Skeleton` / `Sonner` / `Separator` / `Card` | — | — |

### 7.2 模式件（`src/components/patterns`）

| 组件 | 关键 props | 规则 |
| --- | --- | --- |
| `PageHeader` | `title`、`actions`、`meta` | 唯一页头，见 6.2 |
| `Panel` / `PanelHead` | `title`、`actions`、`dense`、`flush` | 唯一带框区域；卡内不再套卡 |
| `StatStrip` / `Stat` | `columns`（4/5/6/8）、`label`、`value`、`detail`、`tone`、`spark` | ≤6 格；每格一行副文案；`tone` 只染数值 |
| `TabbedPage` / `TabStrip` | `tabs[{id,label,count,element,actions}]`、`defaultTab`、`fallbackTab` | `?tab=` 绑定 |
| `DataTable` | `name`、`rows`、`columns`、`getRowId`、`onRowClick`、`selection`、`renderMobileRow`、`pagination` | 排序、列可见、密度、选择由它负责；窄屏可切卡片 |
| `DataPagination` | `page`、`totalPages`、`total`、`onChange` | 在表格下方 |
| `FilterBar` / `FilterField` / `ActiveFilters` | `label`、`visible` | 筛选栏与字段标签 |
| `EmptyState` / `ErrorState` / `Skeleton*` / `AsyncBoundary` | `title`、`detail`、`tone`、`compact`、`action`、`onRetry` | 见 6.7 |
| `ConfirmDialogProvider` / `useConfirm` | `title`、`tone`、`confirmLabel` | 破坏性操作 |
| `MultiLineChart` / `SingleUsageCharts` / `UsageDonut` | `items`、`series[{key,name,color}]`、`metric`、`timeAxis`、`valueFormatter` | 见 6.8；经 `charts.tsx` 懒加载 |
| `CollapsibleCard` / `CodeBlock` / `MessageContent` | — | 展示件 |
| `InlineTag` / `Metric` / `TokenBadge` / `DetailMetaPill` | `tone`、`label`、`value`、`raw`、`mono` | 徽标与键值 |
| `Switch`（`switch-control`） | `checked`、`onChange`、`label` | 包住 `ui/switch`，在链接卡片里吞掉导航点击 |
| `WindowToggle` | `value`、`onChange`、`label` | 时间窗 |

### 7.3 写法规则

- 颜色只用语义类名；不写死 hex、rgb、oklch。
- 不新增任意值（`text-[11px]`、`p-[13px]`、`size-[22px]`）；间距走 4px 栅格。
- 不复制类名字符串：需要复用就加到基础件/模式件，或用 `cn` 组合已有常量。
- **自定义 `<button>` 必须显式写背景与边框类**（如 `border-0 bg-transparent`）：项目没有引入 Tailwind preflight，没有背景类的按钮会保留浏览器默认的灰底与凸起边框。
- 保留测试挂钩的类名与 `data-slot`（`hero-grid`、`stat-card`、`page-header`、`nav-item`、`trace-row`、`line-chart-card`、`usage-donut` 等）。
- 文案走 i18n，`zh-CN` 与 `en` 键集合一致；组件里不写硬编码中文或英文。
- 注释用英文写"为什么"。

### 7.4 新增或修改组件时

1. 先找现有实现：同类元素已有组件就扩展它，不新建。
2. 放对位置：通用交互放 `ui/`，业务模式放 `patterns/`，领域专用放 `monitor/`。
3. 用令牌与语义类名；需要新令牌按 §3.7。
4. 覆盖状态：加载、空、错误、禁用、只读、长文本、窄屏。
5. 无障碍：语义元素或正确 role、键盘可达、焦点可见、`aria-label`、状态不只靠颜色。
6. 文案走 i18n，中英同步。
7. 测试：纯逻辑加单测，交互加 E2E；保留挂钩类名。
8. 改变了本文的规则就更新本文；改变了 README 截图里的页面就重新生成截图。

## 8. 验收

改 UI 后的验证顺序（`web/monitor-ui`）：

1. `bun run typecheck`、`bun run lint`、`bun run test:unit`（含 `tokens.test.js` 与 `type-floor.test.js`）。
2. `bun run test:ui`（Playwright，桌面 + 移动两个项目）。行为或文案变了就同步更新断言。
3. 视觉回归：1440×900 深色与浅色各截一轮图，并做 DOM 实测——对比度不足 AA 的文本数、低于 12px 的字号数、小于 24px 的点击目标数、非滚动溢出数、原生样式控件数——与改动前比较，任何一项变差都要说明原因。
4. 界面变了就重新生成 README 截图：`bunx playwright test --config playwright.screenshots.config.js`。

### 8.1 完成定义

提交前逐项确认：

- [ ] 没有写死颜色、没有 Tailwind 默认调色板、没有新的任意值、没有低于 12px 的字号。
- [ ] 可点击目标 ≥28px（行内文本链接除外）；表单控件边界用 `border-control-border`。
- [ ] 每个数据视图有加载、空、错误三态；破坏性操作有确认。
- [ ] 状态不只靠颜色；图标有 `aria-hidden` 或 `aria-label`；键盘可达。
- [ ] 中英文案同步，没有硬编码中文。
- [ ] `typecheck` / `lint` / `test:unit` / `test:ui` 通过，受影响的断言已更新。
- [ ] 与改动前做实测对比（对比度、字号、点击目标、溢出、原生控件），没有变差的项，或变差有说明。
- [ ] 改了本文的规则就更新本文。

## 9. 已知偏差

当前代码与本规范不一致之处，逐项由 issue 跟进：

| 偏差 | Issue |
| --- | --- |
| `Input`、`Select`、`Textarea`、`Checkbox` 基础件仍用 `border-border`，没有用 `border-control-border` | #191 |
| 5 处弹窗用手写的 `max-h-[86vh] w-[Npx] …` 外壳，没有用 `Dialog` 的 `size` | #192 |
| 4 处筛选框复制了同一段 `filter-input …` 类名，没有复用基础件 | #193 |
| 多数列表是各自手写的 div 网格，`DataTable` 只在 3 处使用；表头与行的列定义不共享 | #194 |
| 系统页：运行时缺顶部 KPI、键值栅格易误读、环形图被截断、内存指标不同色；队列"回填范围"首屏不可见、状态条标点不统一 | #195 |
| 断点用的是分散的临时值（420 / 640 / 720 / 760 / 860 / 900 / 1100 / 1180），没有统一栅格 | #196 |
| 仍有约 105 个小于 24px 的点击目标（多为列表行内 18–20px 的文本链接）与 14 处内容溢出 | #197 |
| 命令面板只能跳一级目的地，不能跳页内 tab | #198 |
| 手机端质量页三个 tab 几乎空白，原因未核实 | #199 |
| 术语一物多名："会话"（流量 tab 与追踪详情的对话 tab）、"追踪/流量"、"审计"、"分析"、"实时统计" | #200 |
| 会话、渠道、模型、上游详情页还没有用 `PageHeader` 的 `meta` 身份条与来源返回 | #201 |
| 页内 tab 只有追踪与会话详情吸顶；切 tab 的历史行为不统一；流量三 tab 共用查询参数 | #202 |
| 概览与流量的细节：TOKEN 副文案的峰值归属、成功指标颜色跨页不一致、图标缺可访问名称等 | #203 |
