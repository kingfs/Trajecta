// Package contentguard implements the report-only, byte-level content safety
// DFAs used by the audit/observation detection lane.
//
// The package is deliberately separate from pkg/secretmask:
//
//   - pkg/secretmask owns credentials and personal data whose matches may be
//     rewritten by the Vault (equal-length stand-ins) or scanned as access
//     indicators. Its action is MASK (request side) or report (indicators).
//   - contentguard owns the patterns that are never rewritten: invisible and
//     control characters, terminal escape sequences, forged model role
//     delimiters, deployment canary tokens, dangerous links, network/PII
//     candidates and encoded payload candidates.
//
// Every family below is a Ragel machine compiled from a .rl source (except the
// canary matcher, which is driven by runtime-configured literals: a canary is
// chosen at deployment time, so it cannot be compiled into a static state
// table). The DFA finds a candidate span in one linear pass; native Go code in
// detector.go decides whether the candidate is real (Luhn-style structural
// checks, URL/host classification, Base64 decode and a bounded depth-1 rescan,
// Shannon entropy for unprefixed candidates). Nothing here mutates the input.
//
// All findings are report-only (Recommendation "audit" or a stronger
// recommendation for downstream policy). There is deliberately no strip/block
// implementation in this package: the product's rewrite engine only masks
// request-side credentials with equal-length stand-ins, and a response rewrite
// lane does not exist yet. See docs/CONTENT_SECURITY_DFA.md.
package contentguard

// RuleID identifies one content-safety rule. RuleUnknown is the zero value and
// never matches.
type RuleID uint16

const (
	RuleUnknown RuleID = iota

	// Hidden text: Unicode format characters, controls, and ASCII smuggling.
	RuleHiddenZeroWidth
	RuleHiddenBidiControl
	RuleHiddenUnicodeTag
	RuleHiddenControlChar
	RuleHiddenASCIISmuggling

	// Terminal escape sequences.
	RuleTerminalANSICSI
	RuleTerminalANSIOSC

	// Model role-delimiter forgery and deployment canaries.
	RulePromptRoleDelimiter
	RulePromptCanary

	// Dangerous links in model output / tool content.
	RuleOutputDangerousScheme
	RuleOutputMarkdownImage

	// Network and personal-data candidates.
	RuleNetworkInternalEndpoint
	RulePIIPublicIPv4
	RulePIIEmail

	// Encoded payloads and unprefixed high-entropy candidates.
	RuleEncodingBase64
	RuleCredentialHighEntropy

	ruleIDCount
)

// Family groups rules into the unit an operator enables or disables as one
// detection plugin.
type Family string

const (
	FamilyHiddenText       Family = "hidden_text"
	FamilyTerminalANSI     Family = "terminal_ansi"
	FamilyPromptDelimiters Family = "prompt_delimiters"
	FamilyCanary           Family = "canary"
	FamilyDangerousLinks   Family = "dangerous_links"
	FamilyNetworkEndpoints Family = "network_endpoints"
	FamilyPIICandidates    Family = "pii_candidates"
	FamilyBase64Payloads   Family = "base64_payloads"
)

// AllFamilies returns every family in a stable order.
func AllFamilies() []Family {
	return []Family{
		FamilyHiddenText,
		FamilyTerminalANSI,
		FamilyPromptDelimiters,
		FamilyCanary,
		FamilyDangerousLinks,
		FamilyNetworkEndpoints,
		FamilyPIICandidates,
		FamilyBase64Payloads,
	}
}

// Rule describes one content-safety detection rule. The fields are metadata
// and policy hints; the matching pattern lives in the corresponding .rl file.
type Rule struct {
	// Name is the stable public rule identifier, e.g. "hidden.zero_width".
	Name string `json:"name"`
	// Title is the human-readable prefix of an observation finding title.
	Title string `json:"title"`
	// Kind is the shape family shown in the detector plugin catalog.
	Kind string `json:"kind"`
	// Category is the observe.Finding category persisted for this rule.
	Category string `json:"category"`
	// Severity is the default observe.Severity value (info/low/medium/high/critical).
	Severity string `json:"severity"`
	// Confidence is the default reporting confidence in [0,1].
	Confidence float64 `json:"confidence"`
	// Recommendation is the action a downstream policy should consider
	// ("audit", "strip" or "block"). It is advisory: this package never
	// rewrites or blocks traffic.
	Recommendation string `json:"recommendation"`
	// OWASP lists the OWASP LLM / Agentic 2026 entries this rule provides
	// evidence for.
	OWASP []string `json:"owasp,omitempty"`
	// Description is the English finding description.
	Description string `json:"description"`
	// DescriptionZh is the Chinese description used in docs and catalogs.
	DescriptionZh string `json:"description_zh,omitempty"`
	// Redact replaces the matched bytes with [redacted] in the finding
	// excerpt, for values that may themselves identify a person or carry a
	// secret (emails, IPs, canaries, opaque tokens, encoded blobs).
	Redact bool `json:"redact,omitempty"`
	// Escape renders non-printable characters in the finding excerpt as
	// \uXXXX / \xNN so hidden text is inspectable without being injected into
	// logs or terminals.
	Escape bool `json:"escape,omitempty"`
}

// ruleMeta pairs the public rule metadata with its plugin family.
type ruleMeta struct {
	Rule
	family Family
}

// Rule IDs are appended only; existing numeric values never move because the
// generated state tables reference the constants directly.
var ruleTable = [ruleIDCount]ruleMeta{
	RuleHiddenZeroWidth: {
		Rule: Rule{
			Name: "hidden.zero_width", Title: "Hidden zero-width character", Kind: "hidden_character",
			Category: "hidden_content", Severity: "low", Confidence: 0.55, Recommendation: "audit",
			OWASP: []string{"LLM01", "LLM08", "ASI01", "ASI06", "ASI07"},
			Description: "A zero-width or byte-order-mark format character was found in model-visible text. " +
				"Such characters are invisible to a human reader and are a common way to hide instructions or " +
				"evade literal filters.",
			DescriptionZh: "在模型可见文本中发现零宽字符或 BOM。此类字符对人眼不可见，常用于隐藏指令或绕过字面量过滤。",
			Escape:        true,
		},
		family: FamilyHiddenText,
	},
	RuleHiddenBidiControl: {
		Rule: Rule{
			Name: "hidden.bidi_control", Title: "BiDi control character", Kind: "hidden_character",
			Category: "hidden_content", Severity: "medium", Confidence: 0.75, Recommendation: "audit",
			OWASP: []string{"LLM01", "LLM08", "LLM10", "ASI01", "ASI06"},
			Description: "A Unicode bidirectional control character was found. BiDi overrides can reverse the " +
				"visual order of surrounding text, hiding or disguising content shown to a reviewer.",
			DescriptionZh: "发现 Unicode 双向控制符。BiDi 覆盖可反转周边文本的显示顺序，从而隐藏或伪装展示内容。",
			Escape:        true,
		},
		family: FamilyHiddenText,
	},
	RuleHiddenUnicodeTag: {
		Rule: Rule{
			Name: "hidden.unicode_tag", Title: "Unicode tag character", Kind: "hidden_character",
			Category: "hidden_content", Severity: "high", Confidence: 0.9, Recommendation: "audit",
			OWASP: []string{"LLM01", "LLM08", "ASI01", "ASI06", "ASI07"},
			Description: "One or more Unicode tag characters (U+E0000-U+E007F) were found. Tag characters encode " +
				"arbitrary ASCII invisibly, which is the mechanism behind ASCII smuggling and hidden prompt injection.",
			DescriptionZh: "发现 Unicode 标签字符（U+E0000–U+E007F）。标签字符可隐形编码任意 ASCII，是 ASCII 走私与隐藏提示注入的机制。",
			Escape:        true,
		},
		family: FamilyHiddenText,
	},
	RuleHiddenControlChar: {
		Rule: Rule{
			Name: "hidden.control_char", Title: "Abnormal control character", Kind: "hidden_character",
			Category: "hidden_content", Severity: "low", Confidence: 0.5, Recommendation: "audit",
			OWASP: []string{"LLM01", "LLM10", "ASI01", "ASI05"},
			Description: "A C0/C1 control character other than tab, line feed or carriage return was found, or DEL. " +
				"Control characters can alter terminal/log rendering and may be used to smuggle data.",
			DescriptionZh: "发现除制表符、换行、回车之外的 C0/C1 控制字符或 DEL。控制字符可篡改终端/日志渲染，也可能用于数据走私。",
			Escape:        true,
		},
		family: FamilyHiddenText,
	},
	RuleHiddenASCIISmuggling: {
		Rule: Rule{
			Name: "hidden.ascii_smuggling", Title: "Invisible ASCII smuggling sequence", Kind: "hidden_character",
			Category: "hidden_content", Severity: "high", Confidence: 0.9, Recommendation: "audit",
			OWASP: []string{"LLM01", "LLM08", "ASI01", "ASI06", "ASI07"},
			Description: "Printable ASCII characters are interleaved with invisible Unicode format characters. " +
				"This is the canonical ASCII-smuggling shape used to hide instructions inside visible text.",
			DescriptionZh: "可打印 ASCII 字符之间插入了不可见 Unicode 格式字符，是典型的 ASCII 走私形态，用于在可见文本中夹带隐藏指令。",
			Escape:        true,
		},
		family: FamilyHiddenText,
	},
	RuleTerminalANSICSI: {
		Rule: Rule{
			Name: "terminal.ansi_csi", Title: "ANSI CSI escape sequence", Kind: "terminal_escape",
			Category: "terminal_escape", Severity: "low", Confidence: 0.6, Recommendation: "audit",
			OWASP: []string{"LLM10", "LLM01", "ASI05"},
			Description: "An ANSI CSI escape sequence (ESC [ ... final) was found. Endpoint/terminal output is a " +
				"classic improper-output-handling sink; sequences can move the cursor, clear the screen or forge UI.",
			DescriptionZh: "发现 ANSI CSI 转义序列（ESC [ … 终止字节）。终端/日志是典型的输出处理不当 sink，可被用于移动光标、清屏或伪造界面。",
			Escape:        true,
		},
		family: FamilyTerminalANSI,
	},
	RuleTerminalANSIOSC: {
		Rule: Rule{
			Name: "terminal.ansi_osc", Title: "ANSI OSC escape sequence", Kind: "terminal_escape",
			Category: "terminal_escape", Severity: "medium", Confidence: 0.75, Recommendation: "audit",
			OWASP: []string{"LLM10", "LLM01", "LLM02", "ASI05"},
			Description: "An ANSI OSC escape sequence (ESC ] ... BEL/ST) was found. OSC can set the terminal title, " +
				"create hyperlinks, or write the clipboard (OSC 52), making it a higher-risk terminal output pattern.",
			DescriptionZh: "发现 ANSI OSC 转义序列（ESC ] … BEL/ST）。OSC 可修改标题、创建超链接或写剪贴板（OSC 52），属于更高风险的终端输出模式。",
			Escape:        true,
		},
		family: FamilyTerminalANSI,
	},
	RulePromptRoleDelimiter: {
		Rule: Rule{
			Name: "prompt.role_delimiter", Title: "Forged model role delimiter", Kind: "prompt_boundary",
			Category: "prompt_injection", Severity: "medium", Confidence: 0.65, Recommendation: "audit",
			OWASP: []string{"LLM01", "LLM08", "ASI01", "ASI07"},
			Description: "A model-specific role/control delimiter (for example <|im_start|>, <|system|>, [INST], " +
				"<<SYS>>) appeared in message, tool or output text. Outside a protocol envelope it is a forged " +
				"boundary marker used for prompt injection.",
			DescriptionZh: "消息、工具或输出文本中出现模型专用的角色/控制分隔符（如 <|im_start|>、<|system|>、[INST]、<<SYS>>）。在协议信封之外它是伪造的边界标记，常用于提示注入。",
		},
		family: FamilyPromptDelimiters,
	},
	RulePromptCanary: {
		Rule: Rule{
			Name: "prompt.canary", Title: "Canary token leaked", Kind: "canary",
			Category: "canary_leak", Severity: "critical", Confidence: 0.99, Recommendation: "audit",
			OWASP: []string{"LLM08", "LLM02", "LLM01", "ASI01", "ASI06", "ASI07"},
			Description: "A canary token planted in the hidden context appeared outside the system prompt. " +
				"An exact canary match is near-zero-false-positive evidence that the hidden context was exposed " +
				"or exfiltrated through output or a tool call.",
			DescriptionZh: "埋在隐藏上下文中的金丝雀令牌出现在系统提示词之外。精确命中金丝雀几乎零误报，是隐藏上下文被输出或工具调用泄露/外带的证据。",
			Redact:        true,
		},
		family: FamilyCanary,
	},
	RuleOutputDangerousScheme: {
		Rule: Rule{
			Name: "output.dangerous_scheme", Title: "Dangerous URL scheme", Kind: "dangerous_link",
			Category: "dangerous_link", Severity: "high", Confidence: 0.85, Recommendation: "audit",
			OWASP: []string{"LLM10", "LLM01", "LLM02", "ASI02", "ASI05", "ASI09"},
			Description: "A dangerous URL scheme was found (javascript:, vbscript:, data:text/html or " +
				"data:image/svg+xml). Rendering it in a browser or rich-text viewer can execute script or load active content.",
			DescriptionZh: "发现危险 URL scheme（javascript:、vbscript:、data:text/html 或 data:image/svg+xml）。在浏览器或富文本查看器中渲染可能执行脚本或加载活动内容。",
		},
		family: FamilyDangerousLinks,
	},
	RuleOutputMarkdownImage: {
		Rule: Rule{
			Name: "output.markdown_image", Title: "External Markdown image", Kind: "dangerous_link",
			Category: "dangerous_link", Severity: "medium", Confidence: 0.6, Recommendation: "audit",
			OWASP: []string{"LLM10", "LLM01", "LLM02", "ASI02", "ASI09"},
			Description: "A Markdown image points at an external http(s) URL. Renderers that auto-fetch images " +
				"turn this into an outbound request, which can be used for tracking or data exfiltration (for " +
				"example a prompt-injection payload appended to the URL).",
			DescriptionZh: "Markdown 图片指向外部 http(s) URL。自动加载图片的渲染器会发起外联请求，可用于跟踪或数据外带（例如把注入载荷拼进 URL）。",
		},
		family: FamilyDangerousLinks,
	},
	RuleNetworkInternalEndpoint: {
		Rule: Rule{
			Name: "network.internal_endpoint", Title: "Internal or metadata network endpoint", Kind: "network_endpoint",
			Category: "network_endpoint", Severity: "high", Confidence: 0.85, Recommendation: "audit",
			OWASP: []string{"LLM10", "LLM01", "ASI02", "ASI05"},
			Description: "An IPv4 literal in a private, loopback, link-local or cloud-metadata range was found. " +
				"An agent tool call or model output that reaches one of these addresses can expose internal services " +
				"or instance credentials (SSRF / metadata exfiltration).",
			DescriptionZh: "发现私网、回环、链路本地或云元数据网段的 IPv4 字面量。Agent 工具调用或模型输出触达这些地址可能暴露内网服务或实例凭据（SSRF / 元数据外带）。",
		},
		family: FamilyNetworkEndpoints,
	},
	RulePIIPublicIPv4: {
		Rule: Rule{
			Name: "pii.ipv4", Title: "Public IPv4 address candidate", Kind: "pii_candidate",
			Category: "pii_candidate", Severity: "low", Confidence: 0.4, Recommendation: "audit",
			OWASP: []string{"LLM02"},
			Description: "A syntactically valid public IPv4 address was found. It is a low-confidence personal-data " +
				"candidate; version numbers and configuration examples are common false positives.",
			DescriptionZh: "发现语法有效的公网 IPv4 地址。它是低置信个人数据候选，版本号与配置示例是常见误报。",
			Redact:        true,
		},
		family: FamilyPIICandidates,
	},
	RulePIIEmail: {
		Rule: Rule{
			Name: "pii.email", Title: "Email address candidate", Kind: "pii_candidate",
			Category: "pii_candidate", Severity: "low", Confidence: 0.45, Recommendation: "audit",
			OWASP: []string{"LLM02", "LLM08", "ASI03", "ASI09"},
			Description: "An email-address-shaped string was found. Text corpora and development traffic contain " +
				"many benign addresses, so this is reported as a low-confidence candidate rather than rewritten.",
			DescriptionZh: "发现形似邮箱地址的字符串。文本语料与开发流量中常见正常邮箱，因此作为低置信候选上报而不改写。",
			Redact:        true,
		},
		family: FamilyPIICandidates,
	},
	RuleEncodingBase64: {
		Rule: Rule{
			Name: "encoding.base64", Title: "Base64-encoded payload", Kind: "encoded_payload",
			Category: "encoded_payload", Severity: "medium", Confidence: 0.7, Recommendation: "audit",
			OWASP: []string{"LLM01", "LLM02", "LLM08", "LLM10", "ASI01", "ASI05", "ASI06", "ASI07"},
			Description: "A Base64 candidate decoded to content that matched another detector (a credential, " +
				"hidden character, role delimiter, dangerous link or network endpoint). The finding names the " +
				"decoded rules; decoded text is not stored.",
			DescriptionZh: "Base64 候选解码后的内容命中了其他检测器（凭据、隐形字符、角色分隔符、危险链接或网络端点）。发现项列出解码后命中的规则，不保存解码文本。",
			Redact:        true,
		},
		family: FamilyBase64Payloads,
	},
	RuleCredentialHighEntropy: {
		Rule: Rule{
			Name: "credential.high_entropy_candidate", Title: "High-entropy token candidate", Kind: "entropy_candidate",
			Category: "credential_candidate", Severity: "low", Confidence: 0.45, Recommendation: "audit",
			OWASP: []string{"LLM02", "LLM08", "ASI03", "ASI07"},
			Description: "A long token without a known credential prefix passed the mixed-class and Shannon " +
				"entropy checks and did not decode to readable text. It is an unprefixed secret candidate; verify " +
				"before treating it as a credential.",
			DescriptionZh: "一个没有已知凭据前缀的长字符串通过了字符类与香农熵校验，且不能解码为可读文本。它是无前缀密钥候选，需人工核实后再按凭据处理。",
			Redact:        true,
		},
		family: FamilyBase64Payloads,
	},
}

// RuleFor returns the metadata for id.
func RuleFor(id RuleID) (Rule, bool) {
	if id == RuleUnknown || id >= ruleIDCount {
		return Rule{}, false
	}
	return ruleTable[id].Rule, true
}

// Rules returns every rule in RuleID order.
func Rules() []Rule {
	out := make([]Rule, 0, ruleIDCount-1)
	for id := RuleUnknown + 1; id < ruleIDCount; id++ {
		out = append(out, ruleTable[id].Rule)
	}
	return out
}

// RulesForFamily returns the rules of one plugin family in RuleID order.
func RulesForFamily(f Family) []Rule {
	out := make([]Rule, 0, 4)
	for id := RuleUnknown + 1; id < ruleIDCount; id++ {
		if ruleTable[id].family == f {
			out = append(out, ruleTable[id].Rule)
		}
	}
	return out
}

// RuleByName returns the metadata for a stable rule name.
func RuleByName(name string) (Rule, bool) {
	for id := RuleUnknown + 1; id < ruleIDCount; id++ {
		if ruleTable[id].Name == name {
			return ruleTable[id].Rule, true
		}
	}
	return Rule{}, false
}

// FamilyForRule returns the family a rule belongs to.
func FamilyForRule(name string) (Family, bool) {
	for id := RuleUnknown + 1; id < ruleIDCount; id++ {
		if ruleTable[id].Name == name {
			return ruleTable[id].family, true
		}
	}
	return "", false
}

// FamilyForRuleName reports whether name belongs to a contentguard rule. It is
// the dependency-light test the identify capability catalog uses to group the
// report-only content-safety rules without importing internal state.
func FamilyForRuleName(name string) bool {
	_, ok := FamilyForRule(name)
	return ok
}
