package detector

import (
	"encoding/json"
	"fmt"

	"github.com/kingfs/Trajecta/internal/analyzer"
	"github.com/kingfs/Trajecta/pkg/contentguard"
)

// Plugin IDs of the builtin report-only content-safety detectors. Each plugin
// is one contentguard family; all of them are observation-contract plugins
// because the observation lane (a) sees the assembled text of every protocol
// and every streaming response and (b) persists its findings as trace_findings,
// which is the global alerting surface.
const (
	PluginContentHidden    = "content.hidden_text"
	PluginTerminalANSI     = "terminal.ansi_escapes"
	PluginPromptDelimiter  = "prompt.role_delimiters"
	PluginPromptCanary     = "prompt.canary"
	PluginDangerousLinks   = "output.dangerous_links"
	PluginNetworkEndpoints = "network.endpoints"
	PluginPIICandidates    = "pii.candidates"
	PluginBase64Payloads   = "encoding.base64_payloads"
)

// contentGuardSettings is the shared per-plugin configuration parsed from the
// opaque plugin Settings blob. Each plugin only uses the fields relevant to its
// family; validation is shared so an invalid threshold or unknown disabled rule
// is rejected before the candidate is persisted in the configuration row.
type contentGuardSettings struct {
	DisabledRules          []string `json:"disabled_rules,omitempty"`
	CanaryTokens           []string `json:"canary_tokens,omitempty"`
	Base64MinLength        int      `json:"base64_min_length,omitempty"`
	Base64MinEntropy       float64  `json:"base64_min_entropy,omitempty"`
	Base64MaxDecodedBytes  int      `json:"base64_max_decoded_bytes,omitempty"`
	Base64ReportCandidates bool     `json:"base64_report_candidates,omitempty"`
}

func parseContentGuardSettings(raw Settings) (contentguard.Options, error) {
	var cfg contentGuardSettings
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return contentguard.Options{}, fmt.Errorf("contentguard settings: %w", err)
		}
	}
	opts := contentguard.Options{
		DisabledRules:          cfg.DisabledRules,
		CanaryTokens:           cfg.CanaryTokens,
		Base64MinLength:        cfg.Base64MinLength,
		Base64MinEntropy:       cfg.Base64MinEntropy,
		Base64MaxDecodedBytes:  cfg.Base64MaxDecodedBytes,
		Base64ReportCandidates: cfg.Base64ReportCandidates,
	}
	if err := opts.Validate(); err != nil {
		return contentguard.Options{}, fmt.Errorf("contentguard settings: %w", err)
	}
	return opts, nil
}

func contentGuardRuleCatalog(rules []contentguard.Rule) []RuleInfo {
	out := make([]RuleInfo, 0, len(rules))
	for _, rule := range rules {
		out = append(out, RuleInfo{
			Name:       rule.Name,
			Kind:       rule.Kind,
			ReportOnly: true,
		})
	}
	return out
}

func registerContentGuardPlugin(id, name, nameZh, kind, desc, descZh string, family contentguard.Family, defaultEnabled bool) {
	rules := contentguard.RulesForFamily(family)
	mustRegister(Registration{
		Plugin: Plugin{
			ID:             id,
			Name:           name,
			NameZh:         nameZh,
			Description:    desc,
			DescriptionZh:  descZh,
			Kind:           kind,
			Contract:       ContractObservation,
			Lanes:          []Lane{LaneAudit},
			Points:         analyzer.ContentGuardPoints(family),
			Builtin:        true,
			DefaultEnabled: defaultEnabled,
			Rules:          contentGuardRuleCatalog(rules),
		},
		NewDetector: func(s Settings) (analyzer.Detector, error) {
			opts, err := parseContentGuardSettings(s)
			if err != nil {
				return nil, err
			}
			return analyzer.NewContentGuardDetector(analyzer.ContentGuardDetectorName(family), family, opts), nil
		},
	})
}

func init() {
	registerContentGuardPlugin(PluginContentHidden,
		"Hidden text & control characters", "隐形字符与异常控制符", "content_hidden",
		"Report-only Ragel DFA for zero-width/BiDi/Unicode-tag characters, abnormal controls and ASCII-smuggling chains. Covers prompt-injection and hidden-context payloads that are invisible to a reviewer.",
		"仅报告的 Ragel DFA：检测零宽/BiDi/Unicode 标签字符、异常控制符与 ASCII 走私链。覆盖审阅者不可见的提示注入与隐藏上下文载荷。",
		contentguard.FamilyHiddenText, true)
	registerContentGuardPlugin(PluginTerminalANSI,
		"Terminal escape sequences", "终端转义序列", "terminal_escape",
		"Report-only Ragel DFA for ANSI CSI and OSC sequences in model output, tool results and tool arguments. Terminal/log output is a classic improper-output-handling sink; OSC can also set the clipboard or hyperlinks.",
		"仅报告的 Ragel DFA：检测模型输出、工具结果与工具参数中的 ANSI CSI/OSC 序列。终端/日志是典型的输出处理不当 sink；OSC 还可写剪贴板或超链接。",
		contentguard.FamilyTerminalANSI, true)
	registerContentGuardPlugin(PluginPromptDelimiter,
		"Model role delimiters", "模型角色分隔符", "prompt_injection",
		"Report-only literal DFA for forged model chat-template delimiters (<|im_start|>, <|system|>, [INST], <<SYS>>, ...) outside a protocol envelope. The main fixed-syntax prompt-injection signal for untrusted messages, tool results and tool descriptions.",
		"仅报告的字面量 DFA：检测协议信封之外伪造的模型聊天模板分隔符（<|im_start|>、<|system|>、[INST]、<<SYS>> 等）。是不可信消息、工具结果与工具描述中最主要的固定语法提示注入信号。",
		contentguard.FamilyPromptDelimiters, true)
	registerContentGuardPlugin(PluginPromptCanary,
		"Canary token leakage", "金丝雀令牌泄漏", "canary",
		"Exact-match detector for deployment canary tokens configured in this plugin's settings. A canary is planted in the hidden system context; any occurrence in conversation history, tool arguments/results or model output is high-confidence evidence of hidden-context exposure. Tokens are runtime literals and never stored in findings.",
		"对本插件设置中配置的部署期金丝雀令牌做精确匹配。金丝雀埋在隐藏系统上下文中；一旦出现在对话历史、工具参数/结果或模型输出中，即是隐藏上下文泄露的高置信证据。令牌为运行时字面量，不写入发现项。",
		contentguard.FamilyCanary, true)
	registerContentGuardPlugin(PluginDangerousLinks,
		"Dangerous links & Markdown images", "危险链接与 Markdown 图片", "dangerous_link",
		"Report-only DFA for javascript:/vbscript:/data:text/html/data:image/svg+xml schemes and external Markdown image URLs. These are the automatic-fetch and active-content sinks named by OWASP LLM10; Markdown images are a common exfiltration channel.",
		"仅报告的 DFA：检测 javascript:/vbscript:/data:text/html/data:image/svg+xml 协议，以及外部 Markdown 图片 URL。它们对应 OWASP LLM10 点名的自动外联与活动内容 sink；Markdown 图片是常见外带通道。",
		contentguard.FamilyDangerousLinks, true)
	registerContentGuardPlugin(PluginNetworkEndpoints,
		"Internal & metadata endpoints", "内网与元数据端点", "network_endpoint",
		"Report-only DFA plus native classification for IPv4 literals in loopback, private, link-local, CGNAT and cloud-metadata ranges (169.254.169.254, 169.254.170.2, 100.100.100.200). Flags potential SSRF and metadata-credential exfiltration.",
		"仅报告的 DFA + 原生分类：检测回环、私网、链路本地、CGNAT 与云元数据网段（169.254.169.254、169.254.170.2、100.100.100.200）的 IPv4 字面量，提示潜在 SSRF 与元数据凭据外带。",
		contentguard.FamilyNetworkEndpoints, true)
	registerContentGuardPlugin(PluginPIICandidates,
		"PII & public IP candidates", "个人数据与公网 IP 候选", "pii_candidate",
		"Low-confidence report-only DFA for email addresses and public IPv4 literals. Off by default because email/IP literals are common in code, docs and transcripts; enable when a deployment wants broad PII-candidate visibility.",
		"仅报告的低置信 DFA：检测邮箱与公网 IPv4 字面量。由于代码、文档与转录中邮箱/IP 很常见，默认关闭；需要广覆盖个人数据候选时再启用。",
		contentguard.FamilyPIICandidates, false)
	registerContentGuardPlugin(PluginBase64Payloads,
		"Encoded payloads & high-entropy tokens", "编码载荷与高熵候选", "encoded_payload",
		"Report-only Base64 candidate scanner with Shannon-entropy gating, bounded decode and a depth-1 rescan by credential and content-safety rules. Also flags unprefixed high-entropy opaque tokens as low-confidence credential candidates. Reportable Base64 blobs only fire when the decoded content matches another rule, unless report_candidates is enabled.",
		"仅报告的 Base64 候选扫描器：经香农熵门控、限量解码，并以凭据与内容安全规则做深度 1 复扫；同时把无前缀高熵不透明 token 作为低置信凭据候选上报。可读 Base64 仅在解码内容命中其他规则时上报，除非启用 report_candidates。",
		contentguard.FamilyBase64Payloads, true)
}
