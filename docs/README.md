# Trajecta 文档入口

本目录只保留**当前实现事实**与**当前可用的操作、开发指南**。历史计划、路线图、阶段设计与归档材料不再保留在本仓库文档中。

## 阅读路径

- 第一次接触项目：先读 [当前实现状态](./IMPLEMENTATION_STATUS.md)，再读 [架构与代码地图](./ARCHITECTURE.md)。
- 要接入上游或客户端：读 [协议族与上游 Provider](./PROTOCOLS_AND_PROVIDERS.md) 与 [代理使用示例](./PROXY_USAGE_EXAMPLES.md)。
- 要管理渠道、模型、密钥池（多 API Key）与限流：读 [路由、渠道与凭据](./ROUTING_AND_CREDENTIALS.md)。
- 要知道每段流量来自哪个客户端 harness（Claude Code、Codex、Cline 等）：读 [客户端 Harness 识别](./HARNESS_DETECTION.md)。
- 要让 Codex 或客户端走本地 Responses：读 [本地 Responses Runtime](./RESPONSES_RUNTIME.md)。
- 要看 Monitor 界面：读 [Monitor 使用指南](./MONITOR_GUIDE.md)。
- 要用 MCP：读 [MCP 使用指南](./MCP_GUIDE.md)。
- 要参与开发：读 [开发与测试](./DEVELOPMENT.md) 与 [架构与代码地图](./ARCHITECTURE.md)。
- 要理解任务账本、异步消息（任务/持久事件/临时通知）、NATS 与内存后端及回填队列：读 [异步消息与任务队列](./NATS_QUEUE.md)。
- 要部署与运维：读 [存储与部署](./STORAGE_AND_DEPLOYMENT.md) 与 [PostgreSQL 运维手册](./POSTGRES_OPERATIONS.md)。
- 要把改名前的 `llm-tracelab` 部署迁到 Postgres：读 [从 llm-tracelab 迁移](./LEGACY_MIGRATION.md)。
- 要把另一套部署的录制与配置合并进来：读 [导入与导出](./IMPORT_EXPORT.md)。
- 要看协议矩阵与协议原文：读 [协议参考](./protocol-reference/README.md)。
- 要提交改动或报告安全问题：读 [CONTRIBUTING](../CONTRIBUTING.md) 与 [SECURITY](../SECURITY.md)；每个版本改了什么见 [CHANGELOG](../CHANGELOG.md)。

## 事实源文档

这些文档描述当前代码事实，是判断“项目现在能做什么”的依据。

| 文档 | 回答的问题 |
| --- | --- |
| [当前实现状态](./IMPLEMENTATION_STATUS.md) | 现在已经实现了什么、没有实现什么 |
| [架构与代码地图](./ARCHITECTURE.md) | 代码怎么组织、数据怎么流动、事实源边界在哪 |
| [协议族与上游 Provider](./PROTOCOLS_AND_PROVIDERS.md) | 支持哪些协议族、有哪些 provider preset、能力怎么声明 |
| [路由、渠道与凭据](./ROUTING_AND_CREDENTIALS.md) | 配置从哪来、怎么写库、路由与限流怎么生效、多 key 密钥池与额度接力怎么工作 |
| [客户端 Harness 识别](./HARNESS_DETECTION.md) | 怎么从请求识别客户端 agent、结果落到哪些字段与标签、有哪些已知误判 |
| [本地 Responses Runtime](./RESPONSES_RUNTIME.md) | `/v1/responses` 怎么处理、Codex 兼容面、hosted tools |
| [协议转换](./PROTOCOL_CONVERSION.md) | 直通优先与协议转换怎么决策、转换 API 与 IR 边界 |
| [语义解析、Observation IR 与审计](./OBSERVATION_AND_AUDIT.md) | 录制怎么变成 Observation IR、findings 与重分析怎么工作 |
| [异步消息与任务队列](./NATS_QUEUE.md) | 任务/持久事件/临时通知三类消息、NATS 与内存后端、解析事件驱动与遮蔽审计事件、一次性扫描、重试与补发 |
| [存储与部署](./STORAGE_AND_DEPLOYMENT.md) | 数据放在哪、怎么迁移、怎么部署 |
| [导入与导出](./IMPORT_EXPORT.md) | 怎么把另一套部署的数据合并进来、bundle 里有什么（含额外 API key）、冲突怎么处理 |
| [隐式状态机清单](./STATE_MACHINES.md) | 代码里有哪些隐藏的状态机、迁移与不变式是什么、并发/崩溃边界是什么 |


## 操作指南

| 文档 | 回答的问题 |
| --- | --- |
| [Monitor 使用指南](./MONITOR_GUIDE.md) | 界面有哪些页面、每个页面怎么用、怎么导出会话轨迹（ATIF v1.8） |
| [MCP 使用指南](./MCP_GUIDE.md) | MCP 怎么启动、认证怎么做、有哪些工具 |
| [代理使用示例](./PROXY_USAGE_EXAMPLES.md) | 怎么把 SDK 或 CLI 接到代理上 |
| [从 llm-tracelab 迁移](./LEGACY_MIGRATION.md) | 旧前缀 `.env`、SQLite 旧库、cassette magic 与文件归档怎么处理 |
| [PostgreSQL 运维手册](./POSTGRES_OPERATIONS.md) | 长期运行的基线采集、索引、调优与排障 |
| [CONTRIBUTING](../CONTRIBUTING.md) | 怎么贡献、提交前要跑哪些验证、有哪些硬性约束 |
| [SECURITY](../SECURITY.md) | 怎么报告漏洞、部署时需要额外注意什么 |
| [CHANGELOG](../CHANGELOG.md) | 每个版本新增、变更、修复与破坏性改动 |

## 开发文档

| 文档 | 回答的问题 |
| --- | --- |
| [开发与测试](./DEVELOPMENT.md) | 用什么命令、验证到什么程度、集成测试怎么做、CI 跑什么 |

## 协议参考

| 文档 | 回答的问题 |
| --- | --- |
| [协议参考](./protocol-reference/README.md) | 协议族矩阵、协议差异、上游 schema 快照与取材原则 |

## 外部格式参考

| 文档 | 回答的问题 |
| --- | --- |
| [密钥与 Token 格式识别参考](./SECRET_FORMAT_REFERENCE.md) | 常见 LLM 厂商、云与业务系统的 API key/token 字符串格式、可离线校验的判据与状态机识别要点（外部事实材料，含抓取日期与来源） |

## 安全能力

| 文档 | 回答的问题 |
| --- | --- |
| [敏感凭据遮蔽](./SECRET_MASKING.md) | 请求体里的 API key、身份证号、手机号与有上下文的银行卡怎么被识别、替换成什么、怎么换回来、开关在哪、覆盖到哪一步为止 |
| [内容安全 DFA](./CONTENT_SECURITY_DFA.md) | OWASP LLM/Agentic 2026 哪些风险可用 DFA 检测、隐形字符/ANSI/分隔符/Canary/链接/网络/Base64 的算法与检测点、插件设置、流式组装与能力边界 |

## 维护约定

- 文档描述**当前代码事实**。文档与代码冲突时以代码为准，并修正文档。
- 不再新增历史计划、路线图、阶段设计文档。需要保留设计取舍时，写进对应事实源文档的「设计取舍」小节。
- 只有上游 schema 快照这类外部材料才标注日期。
- 术语统一：渠道（provider）、上游（upstream）、路由（route）、录制（cassette）、本地 Responses runtime。
