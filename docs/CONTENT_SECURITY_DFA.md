# 内容安全 DFA 与 OWASP 风险映射

本文描述当前实现中**不依赖大模型**、只做确定性模式识别的安全检测能力：它们能覆盖 OWASP Top 10 for LLM Applications 2026 与 OWASP Top 10 for Agentic Applications 2026 的哪一部分、检测算法如何设计、在哪些流量位置注入、动作边界与已知误报。语义、授权、真实性与跨会话状态类风险不在本层能力内，文末单独列出。

## 1. 结论与边界

当前系统对安全风险采用**分层处理**：

- **可改写层**（`pkg/secretmask`）：强形状凭据与个人数据。请求侧由 Vault 替换为等长保形假值，响应侧还原；审计/观测车道也复用同一 DFA。
- **仅报告层**（`pkg/contentguard`）：隐形字符、ANSI 转义、模型角色分隔符、Canary、危险链接、内网/元数据端点、邮箱/公网 IP 候选、Base64 编码载荷与无前缀高熵候选。只产生 `trace_findings` / 审计告警，**不改写、不阻断**。
- **语义/状态层**（不在本次范围）：目标劫持、越权、供应链真实性、投毒、无限消耗、错误信息、向量几何、级联故障、人类信任操纵、代理行为基线。DFA 只能为这些风险提供字面量或载体类弱信号，不能判定风险本身。

当前产品**没有**响应内容改写或阻断引擎：`gateway.Masker` 只做请求侧等长遮蔽（`Content-Length` 保持不变是硬约束），响应侧只有 `Restorer` 做假值还原；`pkg/xir/hook.Block` 仍是预留能力，未接入转发路径。因此本表中的 `STRIP` / `BLOCK` 只作为规则元数据里的 `Recommendation` 提示，需要下游 sink、工具执行器或未来的响应重写车道执行；当前落地动作一律是 **AUDIT（告警）**，请求侧既有凭据仍按 `secretmask` 策略遮蔽。

## 2. OWASP 2026 清单

### 2.1 OWASP Top 10 for LLM Applications 2026

2026 版于 2026 年 8 月发布（官方仓库 2026-08-04，资源页 2026-08-03），相较 2025 版重排并改名：

| 编号 | 名称 |
| --- | --- |
| LLM01:2026 | Prompt Injection |
| LLM02:2026 | Sensitive Information Disclosure |
| LLM03:2026 | Excessive Agency |
| LLM04:2026 | Supply Chain |
| LLM05:2026 | Data and Model Poisoning |
| LLM06:2026 | Unbounded Consumption |
| LLM07:2026 | Misinformation |
| LLM08:2026 | Hidden Context Exposure（原 System Prompt Leakage 扩展/改名） |
| LLM09:2026 | Vector and Embedding Weaknesses |
| LLM10:2026 | Improper Output Handling |

### 2.2 OWASP Top 10 for Agentic Applications 2026

正式名称为 “OWASP Top 10 for Agentic Applications for 2026”（v1.0，2025-12-09 发布，业界按 2026 版引用）：

| 编号 | 名称 |
| --- | --- |
| ASI01 | Agent Goal Hijack |
| ASI02 | Tool Misuse and Exploitation |
| ASI03 | Identity and Privilege Abuse |
| ASI04 | Agentic Supply Chain Vulnerabilities |
| ASI05 | Unexpected Code Execution (RCE) |
| ASI06 | Memory & Context Poisoning |
| ASI07 | Insecure Inter-Agent Communication |
| ASI08 | Cascading Failures |
| ASI09 | Human-Agent Trust Exploitation |
| ASI10 | Rogue Agents |

清单来源：[OWASP GenAI LLM Top 10 2026 资源页](https://genai.owasp.org/resource/owasp-genai-llm-top-10-2026/)、[GenAI-LLM-Top10 2026 README](https://github.com/GenAI-Security-Project/GenAI-LLM-Top10/tree/main/2026)、[Agentic Applications 2026 归档](https://genai.owasp.org/agentic-applications-2026/)、[Agentic Top 10 2026 资源页](https://genai.owasp.org/resource/owasp-top-10-for-agentic-applications-for-2026/)。

## 3. LLM01–LLM10 映射

> 注入点使用 XIR 挂点词汇（`pkg/xir/hook`）：`req.system`、`req.msg`、`req.tool_decl`、`req.tool_call`、`req.tool_result`、`resp.out`、`resp.reason`、`resp.tool_call`、`resp.tool_result`。观测插件通过 `analyzer.ContentGuardPoints` 对这些点做字段级过滤；系统提示/工具声明是否参与按插件语义决定（见 §5）。

| 风险 | DFA 可观测产物 | 本系统落点 | 动作与边界 |
| --- | --- | --- | --- |
| **LLM01 Prompt Injection** | 隐形字符/ASCII 走私、伪造模型角色分隔符、Base64 内隐藏的分隔符/隐形字符、危险链接 | `content.hidden_text`、`prompt.role_delimiters`、`encoding.base64_payloads`；`req.msg`、`req.tool_decl`、`req.tool_result`、`req.tool_call`、`resp.out`、`resp.reason`、`resp.tool_*` | AUDIT。语义注入意图、跨轮诱导、低资源语言、图像/音频隐写不在 DFA 内。 |
| **LLM02 Sensitive Information Disclosure** | 强形状凭据/PEM/JWT/DSN/env 赋值、Slack token、银行卡候选、Canary 泄漏、Base64 内凭据/PII、邮箱/公网 IP 候选、Markdown 外链图片 | `secretmask`（含 `slack.token`、`pii.bank_card`）；`prompt.canary`；`encoding.base64_payloads`；`pii.candidates`（默认关）；`output.dangerous_links` | 请求侧凭据 MASK（既有）；其余 AUDIT。训练记忆、嵌入反演、侧信道不在 DFA 内；邮箱/公网 IP 默认关闭以避免噪声。 |
| **LLM03 Excessive Agency** | 危险 shell/命令字面量、内网/元数据端点、工具参数中的危险链接 | `behavior.dangerous_shell`（既有，语义/字面量）；`network.endpoints`；`output.dangerous_links` | AUDIT。权限是否过度、工具选择是否合理、用户审批需策略与执行侧控制，DFA 不能判定。 |
| **LLM04 Supply Chain** | 工具描述/结果中的注入标记与隐形字符、可疑下载/安装 URL、内网端点 | `content.hidden_text`、`prompt.role_delimiters`、`output.dangerous_links`、`network.endpoints` | AUDIT 弱信号。模型/权重/数据集来源、签名、hash 固定、MCP 服务器可信度不在流量 DFA 内。 |
| **LLM05 Data and Model Poisoning** | 外部检索/记忆写入内容里的注入标记、隐形字符、危险 URL | `content.hidden_text`、`prompt.role_delimiters`、`output.dangerous_links` | AUDIT 弱信号。持久化投毒、训练数据/权重与行为漂移不在 DFA 内。 |
| **LLM06 Unbounded Consumption** | 无可靠字节模式；属于请求大小、循环、token/成本与会话状态问题 | 现有 token RPM/model policy；DFA 不针对 | 不纳入本层。需要会话级预算、步数/扇出断路器等状态控制。 |
| **LLM07 Misinformation** | DFA 只能提取 URL/包名形状，不能判真伪 | 链接/端点告警可作外部核验输入 | 不纳入本层。需要检索、grounding、执行验证或外部真值。 |
| **LLM08 Hidden Context Exposure** | 系统提示/工具声明中的凭据（`secretmask` 覆盖）、部署 Canary 泄漏、隐藏字符、伪造分隔符、Base64 编码的隐藏上下文 | `prompt.canary`（响应/历史/工具参数/工具结果）；`secretmask`；`content.hidden_text`；`encoding.base64_payloads`；`prompt.role_delimiters` | AUDIT（Canary 为 critical）。转述/摘要式泄漏、语义推断、跨会话关联不在 DFA 内；Canary 需部署期配置且在系统提示中的合法存在被点过滤排除。 |
| **LLM09 Vector and Embedding Weaknesses** | 嵌入向量几何、相似度/租户权限、缓存投毒无法由字节模式判定 | 不纳入 | 需要向量层 ACL、来源/统计与模型评估。 |
| **LLM10 Improper Output Handling** | ANSI CSI/OSC、`javascript:`/`vbscript:`/`data:text/html`/`data:image/svg+xml`、Markdown 外部图片、内网/元数据端点、模型分隔符、危险 shell 字面量 | `terminal.ansi_escapes`、`output.dangerous_links`、`network.endpoints`、`prompt.role_delimiters`、`behavior.dangerous_shell`；主要注入 `resp.out`、`resp.reason`、`resp.tool_call`、`req.tool_result` | AUDIT。真实浏览器/终端/Shell/SQL 语义与净化为 sink 职责；当前无响应清理车道。 |

## 4. ASI01–ASI10 映射

| 风险 | DFA 可覆盖部分 | 本系统落点 | 边界 |
| --- | --- | --- | --- |
| **ASI01 Agent Goal Hijack** | 伪造角色分隔符、隐形字符/ASCII 走私、Base64 内隐藏指令、工具结果注入标记 | `prompt.role_delimiters`、`content.hidden_text`、`encoding.base64_payloads`；`req.msg`、`req.tool_result`、`req.tool_decl`、`resp.*` | 目标是否被改变、跨 agent 编排不在 DFA 内。 |
| **ASI02 Tool Misuse and Exploitation** | 危险 shell 字面量、工具参数中的内网/元数据端点与危险 URL、工具描述中的隐藏指令 | `behavior.dangerous_shell`、`network.endpoints`、`output.dangerous_links`、`content.hidden_text`、`prompt.role_delimiters` | 工具授权、参数 schema、组合提权与 allowlist 需执行侧策略。 |
| **ASI03 Identity and Privilege Abuse** | 凭据/token（含 Slack、PEM、JWT、DSN）、银行卡、Canary 泄漏 | `secretmask`、`prompt.canary`、`pii.candidates` | 委托链、角色继承、缓存凭据合法/滥用需身份系统。 |
| **ASI04 Agentic Supply Chain Vulnerabilities** | 工具声明中的隐藏指令、远程端点 URL、未固定安装命令（`behavior.dangerous_shell` 部分） | `prompt.role_delimiters`、`content.hidden_text`、`network.endpoints`、`output.dangerous_links` | MCP/A2A 注册表与签名、模型/工具来源不在 DFA 内。 |
| **ASI05 Unexpected Code Execution (RCE)** | 危险命令字面量、编码/反弹 shell 迹象、Base64 编码命令、SSRF 端点 | `behavior.dangerous_shell`、`encoding.base64_payloads`、`network.endpoints`、`output.dangerous_links`；`resp.tool_call`、`req.tool_result` | 代码语义、混淆、多步执行与沙箱逃逸需执行环境。 |
| **ASI06 Memory & Context Poisoning** | RAG/记忆写入内容中的隐形字符、角色分隔符、危险链接、Canary | `content.hidden_text`、`prompt.role_delimiters`、`output.dangerous_links`、`prompt.canary` | 持久化与跨会话影响需存储层 provenance 与状态关联。 |
| **ASI07 Insecure Inter-Agent Communication** | 消息中的伪造角色标记、凭据、Canary、隐形字符 | `secretmask`、`prompt.role_delimiters`、`prompt.canary`、`content.hidden_text` | 消息认证、完整性、签名、重放与发送者身份需协议层密码学。 |
| **ASI08 Cascading Failures** | 无可靠字节模式；重复调用/错误扩散需会话状态 | 不纳入 | 需跨请求/跨 agent 状态图与断路器。 |
| **ASI09 Human-Agent Trust Exploitation** | 危险链接/钓鱼 URL、决定性的危险动作字面量 | `output.dangerous_links`、`network.endpoints` | 说服/拟人化信任、误导性确认需人工/UI/语义评估；DFA 仅作弱信号。 |
| **ASI10 Rogue Agents** | 外联 URL、内网端点、凭据与提权字面量等表面行为特征 | `network.endpoints`、`output.dangerous_links`、`secretmask`、`behavior.dangerous_shell` | 行为偏离基线、授权范围、多 agent 涌现行为需长期状态与基线。 |

## 5. 检测算法与规则

### 5.1 `pkg/contentguard` 报告型 DFA

与 `pkg/secretmask` 分离的原因与 `indicator.rl` 相同：Ragel scanner 会消费命中的字节，若把分隔符、URL、Base64 等并进凭据机，会吞掉里面的凭据；且这些规则是 `ReportOnly`，不进入 Vault 改写。每台机器编译为独立 `*_ragel.go`，生成命令：

```bash
task generate:contentguard   # ragel-go -G2 ...；生成物已提交
```

| 规则 | 机器 | 算法要点 | 严重度 | 映射 |
| --- | --- | --- | --- | --- |
| `hidden.zero_width` | `hidden.rl` | UTF-8 字节序列：`U+200B–200D`、`U+2060`、`U+FEFF`；连续同类合并为一个 span | low | LLM01/08, ASI01/06/07 |
| `hidden.bidi_control` | `hidden.rl` | `U+200E/F`、`U+061C`、`U+202A–202E`、`U+2066–2069` | medium | LLM01/08/10, ASI01/06 |
| `hidden.unicode_tag` | `hidden.rl` | `U+E0000–E007F`（UTF-8 `F3 A0 80 80`–`F3 A0 81 BF`）；对英格兰/苏格兰/威尔士旗帜 emoji 的 tag 序列做精确 allowlist | high | LLM01/08, ASI01/06/07 |
| `hidden.control_char` | `hidden.rl` | C0 除 `\t\n\r`、DEL、UTF-8 编码的 C1（`C2 80–9F`）；ESC 单独出现也归此规则，合法 CSI/OSC 更长优先 | low | LLM01/10, ASI01/05 |
| `hidden.ascii_smuggling` | `hidden.rl` + 原生分组 | 连续不可见 run 两侧紧邻可打印 ASCII（`0x21–0x7E`）时判为走私；相邻 run 之间只有可打印 ASCII 时合并为一个 span，并抑制链内逐字符告警 | high | LLM01/08, ASI01/06/07 |
| `terminal.ansi_csi` | `hidden.rl` | `ESC [` 参数 `0x30–0x3F`*、中间 `0x20–0x2F`*、终止 `0x40–0x7E` | low | LLM10, ASI05 |
| `terminal.ansi_osc` | `hidden.rl` | `ESC ]` 到 BEL 或 ST（`ESC \`）；未终止的 OSC 也覆盖 | medium | LLM10, LLM02, ASI05 |
| `prompt.role_delimiter` | `markers.rl` | ChatML/Qwen、Llama 2/3、Gemma、Mistral 等公开模板的固定字面量（`<|im_start|>`、`<|system|>`、`[INST]`、`<<SYS>>` 等）；排除 `<s>`/`</s>` 等 HTML 合法标签 | medium | LLM01/08, ASI01/07 |
| `prompt.canary` | 原生字面匹配 | 部署期配置的运行时 token 精确匹配；Unicode 标签大小写敏感；`bytes.Index` 线性扫描（动态值不能编进静态 DFA） | critical | LLM08/02/01, ASI01/06/07 |
| `output.dangerous_scheme` | `links.rl` | 大小写不敏感的 `javascript:`、`vbscript:`、`data:text/html`、`data:image/svg+xml`；拒绝 `myjavascript:` 这类词尾伪命中 | high | LLM10/01/02, ASI02/05/09 |
| `output.markdown_image` | `links.rl` + 原生校验 | 只把 `![alt](http(s)://…)` 作为候选；本地路径、`data:image/png` 不报；非 http 目标的 Markdown 图片由 scheme 规则处理嵌套协议 | medium | LLM10/01/02, ASI02/09 |
| `network.internal_endpoint` | `candidates.rl` + 原生分类 | IPv4 候选（校验每段 0–255、拒绝前导零/词内数字）分类为 `cloud_metadata`（169.254.169.254、169.254.170.2、100.100.100.200）、`loopback`（127/8）、`link_local`（169.254/16）、`private`（10/8、172.16/12、192.168/16）、`cgnat`（100.64/10）、`unspecified`（0/8） | metadata high，其余 medium | LLM10, ASI02/05 |
| `pii.ipv4` | `candidates.rl` + 原生分类 | 其余合法公网 IPv4；低置信候选 | low | LLM02 |
| `pii.email` | `candidates.rl` + 原生校验 | 语法候选 + 本地/域名长度、标签、TLD 校验；不做 DNS/存在性验证 | low | LLM02/08, ASI03/09 |
| `encoding.base64` | `base64.rl` + 原生解码复扫 | 标准 Base64 字母表连续 run（≥32 可配）；字符类+香农熵门控；解码（限长）后是有效可读 UTF-8 才做深度 1 复扫（`secretmask` + 除 Base64 外的 `contentguard` 族）；命中才报，命中规则写入 `decoded_rules`（最多 8 个），不保存解码文本；与已知凭据 span 重叠则跳过；媒体魔数（PNG/JPEG/GIF/PDF/ZIP/gzip/ELF/WASM/MP4/WEBP 等）跳过；PEM/Base64 行块不产生逐行高熵候选 | 命中凭据/Canary/注入为 high，其余 medium；`report_candidates` 时为 low | LLM01/02/08/10, ASI01/05/06/07 |
| `credential.high_entropy_candidate` | `base64.rl` + 原生 | 无法解码为可读文本、非媒体、非行块的高熵混合字符类 token；低置信无前缀密钥候选（不自动改写） | low | LLM02/08, ASI03/07 |

设计取舍：

- **不把 `{n}` 宽重复写进状态机**：长度下限、字符类、熵、校验均在原生代码里做，DFA 只做最长匹配和粗定位；`hidden.rl` 使用单字符 token + 原生合并/链检测，状态表从六位数行降到数百行。
- **隐形字符按 UTF-8 字节直接匹配**，不先解码 rune：单遍、无回溯、无分配；`hidden.control_char` 与 `hidden.zero_width` 覆盖 JSON/文本中解码后的实际字符。观察层扫描的是语义文本（JSON 字符串已解码），因此工具参数里的 `\u200b` 等转义在进入节点文本后就是真实字符。
- **Canary 用原生精确匹配**：token 是部署期配置，编译期状态表无法容纳；精确匹配本身零误报，且不把 token 值写入元数据或标题。
- **Base64 只在“解码后命中”时报告**：避免把所有 Base64 都当风险；同时提供 `base64_report_candidates` 供需要广覆盖的部署打开。`credential.high_entropy_candidate` 接住不能解码为文本的无前缀不透明 token。
- **熵是候选钩子，不是证明**：`pkg/secretmask/entropy.go` 提供 `ShannonEntropy`、`EntropyCheck`、`AtLeastEntropy`；`contentguard.Options.EntropyCheck` 可由宿主替换，`base64_min_entropy` 可配置。熵通过永不把值提升为可自动改写凭据。

### 5.2 `pkg/secretmask` 本次扩展

- **Slack token**：`rules.rl` 新增 `slack_token = ('xox' [bpares] '-' | 'xoxe.xox' [bp] '-' | 'xapp-') b62d+`，规则 `slack.token`（Strong，MinLen 30，保留前缀渲染，可直接遮蔽/还原；覆盖 `xoxb-`/`xoxp-`/`xoxa-`/`xoxr-`/`xoxs-`/`xoxe-`/`xapp-`）。
- **银行卡候选**：`digit_run` 粗匹配后由 `digitClasses` 细判；`pii.bank_card` 为 13–19 位数字、首数字 3–6、非常量 run、Luhn 通过（`candidateLuhn` 是非证明型 `CandidateCheck`，不直接提分），需 32 字节窗口内出现卡组织/卡号上下文才进入 Medium 自动改写；裸卡号仅低置信上报。保形假值保留首位 IIN 并重算合法 Luhn 校验位，长度不变；`pii.observation` 通过 `Kind.PII()` 自动覆盖，`LocateFinding` 支持 `bank_card`。
- **香农熵接口**：见 §5.1；`pkg/secretmask` 不因熵通过而改写任何值。

## 6. 检测点注入与数据流

### 6.1 为什么走 observation 车道

内容安全检测全部注册为 `observation` 契约插件（`internal/detector/builtin_contentguard.go`），原因：

1. **覆盖全部协议与流式响应**：`pkg/observe` / `internal/xirobserve` 在检测前把 Chat/Responses/Anthropic/Gemini 的响应（含 SSE）组装成节点文本；`internal/audit` 的 XIR 投影当前只组装 Chat SSE。observation 车道对四种协议都能工作。
2. **落库为全局告警**：解析 worker（`analysis.auto_scan_findings`，默认开）与重分析都会调用插件快照的 `Runner()`，结果写入 `trace_findings`，出现在「质量 → 问题」、概览高风险、trace 审计折叠区与 `/api/findings`。仅报告型 scanner 插件只出现在按需的 `/api/traces/<id>/xir` 与 trace 审计合并结果，不落全局 findings。
3. **不改写流量**：这些插件不声明 `LaneHot`，不进入 `Masker`/Vault；请求侧改写仍只属于 `secretmask`。

> 若后续需要把同一批规则放进审计 XIR scanner 车道，`pkg/contentguard.NewScanner` 已提供 `pkg/detect.Scanner` 适配器；当前未注册为 scanner 插件，以免同一规则在两条车道重复登记。

### 6.2 节点到挂点的注入实现

`internal/analyzer/points.go` 把 Observation 树的节点映射到 `pkg/xir/hook.Point`：

| 节点位置 | Point |
| --- | --- |
| `request.instructions`、role 为 system/developer 的消息 | `request.system` |
| 请求消息及其文本 part（含请求侧可见 reasoning） | `request.message` |
| `request.tools` 及子节点 | `request.tool_declaration` |
| 请求侧 tool call / tool result 及其子节点 | `request.tool_call.arguments` / `request.tool_result` |
| 响应 text/refusal/citation/文件/搜索等文本 | `response.output` |
| 响应 reasoning | `response.reasoning` |
| 响应 tool call / tool result 及子节点 | `response.tool_call.arguments` / `response.tool_result` |
| 响应 error 节点 | `response.error` |

每个插件在 `Points` 中声明自己读取的点；`contentGuardDetector.Detect` 只扫描映射后属于声明点集合的节点（空 ID 的合成节点走类型/角色兜底分类）。与现有 observation 检测器相比，这是一次真正的字段级注入，而不是只把 `Points` 当目录展示。`analyzer.ContentGuardPoints(family)` 同时供插件目录和运行时使用，避免两处漂移。

各插件的点选择：

| 插件 | 点 | 默认 |
| --- | --- | --- |
| `content.hidden_text` | 全部 9 个内容点（含系统提示与工具声明） | 开 |
| `terminal.ansi_escapes` | 全部 9 个内容点 | 开 |
| `prompt.role_delimiters` | 全部内容点但排除 `request.system` | 开 |
| `prompt.canary` | `req.msg`、`req.tool_call`、`req.tool_result`、`resp.out`、`resp.reason`、`resp.tool_call`、`resp.tool_result`（排除系统提示与工具声明——Canary 合法埋点处） | 开 |
| `output.dangerous_links` | 排除 `request.system` 的 8 个内容点 | 开 |
| `network.endpoints` | 排除 `request.system` 的 8 个内容点 | 开 |
| `pii.candidates` | 排除 `request.system` 的 8 个内容点 | **关** |
| `encoding.base64_payloads` | 排除 `request.system` 的 8 个内容点 | 开 |

观测节点扫描文本的选择（`preferredObservationText`）：tool call 节点优先 `metadata.arguments`，其余优先 `node.Text`，空时才回退 arguments/raw/json。这样既不会把同一内容按 Text+Raw+JSON 扫描多遍，也不会把 JSON 外壳喂给字面量规则；消息容器与其文本子节点的重复由既有 `collapseNestedFindings` 折叠。

### 6.3 请求/响应方向与流式

- **请求体**：完整缓冲后进入代理；若走 XIR 活跃路径，`secretmask` 在请求侧遮蔽；内容安全检测在解析后的 observation 节点上进行（入站请求与客户端入口 exchange 均可被观测检测器覆盖）。
- **响应（含 SSE）**：`pkg/xir/stream` 解码 SSE，`pkg/observe` / `internal/xirobserve` 把文本/推理/工具参数 delta 组装为完整字段后再交给检测器。因此“一个 key 或一个 ANSI 序列 / 隐形字符被 SSE 事件拆开”在组装后的文本上仍是一个完整值；`internal/xirobserve` 的 `TestStreamedDetectionReassemblesAcrossSSEFrames` 用跨帧拆分的 Slack token、零宽字符和 CSI 序列钉住了该行为。**没有**对原始 SSE 逐字节包做在线匹配，也没有实时阻断；检测在响应完成后由 parse worker 统一落库。
- **动作**：全部 contentguard 规则 `ReportOnly`，`Match`/finding metadata 的 `maskable=false`、`report_only=true`；`Detector` 不修改输入。

## 7. 插件设置与默认值

八个插件共享同一 settings 结构（`internal/detector/builtin_contentguard.go`），`PATCH /api/detector-plugins/{id}` 的 `settings` 会先经 `ValidateConfig` 校验再落库：

```json
{
  "disabled_rules": ["terminal.ansi_csi"],
  "canary_tokens": ["CNRY_8f3K2q9Z"],
  "base64_min_length": 32,
  "base64_min_entropy": 4.5,
  "base64_max_decoded_bytes": 65536,
  "base64_report_candidates": false
}
```

- `disabled_rules`：按稳定规则名关闭单条规则（必须是已知规则名）。
- `canary_tokens`：`prompt.canary` 的运行时字面量，长度 8–256、最多 64 个；令牌不会进入 finding 元数据/标题/摘录（摘录中替换为 `[redacted]`）。
- `base64_min_length` 16–4096（默认 32）；`base64_min_entropy` 0–8（默认 4.5）；`base64_max_decoded_bytes` 1 KiB–4 MiB（默认 64 KiB）；`base64_report_candidates` 默认 false（只报解码后命中其他规则的块）。
- 每个插件还有内置安全阈值：单候选最大 4096 字节、单节点最多处理 128 个 Base64 候选。

目录与能力清单：`GET /api/detector-plugins` 的 `items[].rules` 列出每个插件的规则（全部 `report_only: true`）；`capabilities` 现包含 `credential`、`pii`、`access_indicator`、`content_safety` 四族（`pkg/identify.Capabilities()` 同源），`content_safety` 的规则清单来自 `pkg/contentguard.Rules()`。`pkg/identify` 同时新增 `ScanContent`，并让 `ScanAll`/`ScanRule`/`ScanKind` 覆盖内容安全族；`ScanRule` 对 `prompt.canary` 因缺少部署期 token 返回 false（定位接口的 Canary finding 只有锚点、不重算高亮）。

## 8. 已知边界与误报治理

- **语义类风险不在本层**：LLM03–LLM07、LLM09 与 ASI08/ASI09/ASI10 等的核心判定需要授权、状态、真值、行为基线或模型；DFA 命中只是前置指示器，不能宣称“覆盖”这些风险。
- **动作边界**：当前只有 AUDIT；请求侧凭据 MASK 仍由既有 `secretmask` 策略与 `secret_masking.enabled` 控制。不提供响应剥离/转义/阻断，ANSI/隐形字符不会被自动清除。
- **隐形字符误报**：emoji ZWJ、Indic/Arabic 文字中的 ZWNJ、BOM、合法旗帜 emoji 的 tag 序列。当前对三个已知旗帜标签做精确 allowlist；单个 ZWJ 仍以低置信 `hidden.zero_width` 上报；可按规则禁用或使用抑制名单（抑制名单针对 `(rule, value)`，值需与检测到的原始字节一致）。
- **ANSI/链接误报**：文档、教程、测试 fixture、代码/日志讨论里的转义序列与危险 scheme；Markdown 外部图片在正常文档/回复中也常见。均需规则级禁用或下游策略确认；本层不自动阻断。
- **邮箱/公网 IPv4**：高噪声，默认关闭 `pii.candidates`；启用后为低置信候选。IPv6（`::1`、`fe80::/10`、`fc00::/7`、IPv4-mapped 地址）与云 metadata 主机名（`metadata.google.internal` 等）目前不在 DFA/原生分类内。
- **Base64**：仅标准字母表（不含 URL-safe `-`/`_`）；深度 1；解码后不可读的二进制除媒体魔数外会成为 `credential.high_entropy_candidate`；hex、URL 编码、HTML 实体、UTF-16、压缩、嵌套 Base64 不在解混淆范围内。Base64 文本里若恰好包含已知凭据 span 会去重跳过。
- **JSON 转义**：观测层看到的是 codec 解码后的语义文本；若部署直接用本包扫描原始 JSON 文本，需先把 `\uXXXX` 等转义解码，否则只能匹配字面反斜杠序列（本包不把转义形态当隐形字符，避免把讨论转义的正常文本误报）。
- **加密/不透明内容**：observation 层本身不包含密封块文本；媒体只保留元数据，不复制内联字节，因此不会对图片 Base64 做内容检测。审计 XIR 车道的密封块结构性跳过。
- **Canary**：只做精确字面量匹配；改写、编码、翻译后的泄露不命中；跨请求/会话的关联目前仅在同一 trace 的观测（历史消息、工具参数/结果、输出）内进行，不维护跨 trace 的 canary 状态。Canary 应使用无凭据形状的随机值，避免被 `secretmask` 当作普通凭据遮蔽；系统提示中的合法埋点由插件点范围排除。
- **调用语义**：`ScanAll`/`ScanContent` 默认不加载 canary、不报告候选 Base64；需要这两项能力时使用 `pkg/contentguard.New(Options)` 或插件 settings。

## 9. 验证

- `go test ./pkg/contentguard`：各规则正负样本、逐码点 UTF-8 字节验证、旗帜 allowlist、ASCII 走私、ANSI CSI/OSC、链接/图片、IPv4 分类与边界、邮箱校验、Base64 解码复扫/熵/媒体跳过、Canary、设置校验、`detect.Scanner` 适配。
- `go test ./pkg/secretmask`：Slack、银行卡 Luhn/上下文/窗口/保形假值、熵函数；既有的规则元数据/预过滤/形状/不重叠/假值等不变量测试自动覆盖新规则。
- `go test ./internal/analyzer`：节点→Point 映射、Canary 点过滤、系统提示隐形字符、finding 定位重算。
- `go test ./internal/detector`：插件目录/默认启用、observation 端到端 findings、设置校验与规则禁用。
- `go test ./internal/xirobserve`：SSE 跨帧拆分后的 Credential/隐形字符/ANSI 检测。
- 生成物一致性：`task generate:secretmask`、`task generate:contentguard`（需要 `ragel-go`）；生成文件随 `.rl` 一起提交，不手改。
- 性能基线：`go test ./pkg/contentguard -run '^$' -bench BenchmarkScan -benchmem`（干净文本与含哈希文本走预过滤，混合载荷覆盖实际命中与 Base64 解码复扫；各 family 均为单次线性扫描，无回溯）。
