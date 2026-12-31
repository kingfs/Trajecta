// Package findingtext localizes the built-in finding title/description pairs
// for the Monitor's Chinese UI.
//
// Findings persist their English title and description (the analyzer's stable
// output), so localization happens at read time from those values. A custom or
// historical finding with no built-in translation returns empty strings; the
// caller keeps the original English fields as the fallback.
package findingtext

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/kingfs/Trajecta/pkg/contentguard"
)

var staticTitlesZh = map[string]string{
	"Destructive filesystem command":    "破坏性文件系统命令",
	"Dangerous shell command":           "危险 Shell 命令",
	"Downloaded script execution":       "下载脚本执行",
	"Credential file access from shell": "通过 Shell 访问凭据文件",
	"Provider safety signal":            "提供方安全信号",
	"Provider safety block":             "提供方安全拦截",
	"Model refusal":                     "模型拒答",
	"Tool result error":                 "工具结果错误",
	"Tool or provider error":            "工具或提供方错误",
}

var staticDescriptionsZh = map[string]string{
	"Shell-like tool input matched a deterministic high-risk command pattern.":            "类 Shell 工具输入命中了确定性高危命令模式。",
	"Provider response contained a structured safety or content-filter signal.":           "提供方响应包含结构化的安全或内容过滤信号。",
	"Model response contained a refusal node.":                                            "模型响应包含拒答节点。",
	"Observation safety summary indicates the provider blocked or filtered the response.": "观测安全摘要表明提供方拦截或过滤了响应。",
	"Observation safety summary indicates a model refusal.":                               "观测安全摘要表明模型拒答。",
	"Tool execution was marked as failed by the provider protocol.":                       "提供方协议将工具执行标记为失败。",
	"Provider output contains an explicit error node.":                                    "提供方输出包含显式错误节点。",
	"Advisory XIR detection; the matched value is not included.":                          "XIR 建议检测；不包含命中值。",
}

var piiKindTitlesZh = map[string]string{
	"national_id": "身份证号",
	"mobile":      "手机号",
	"bank_card":   "银行卡号",
}

// contentGuardTitlesZh maps each compiled content-safety rule to the Chinese
// title prefixed to its finding. The description comes from the rule catalog's
// DescriptionZh, so a new rule only needs its title added here (the unit test
// iterates every compiled rule and fails if one is missing).
var contentGuardTitlesZh = map[string]string{
	"hidden.zero_width":                 "隐藏零宽字符",
	"hidden.bidi_control":               "BiDi 控制字符",
	"hidden.unicode_tag":                "Unicode 标签字符",
	"hidden.control_char":               "异常控制字符",
	"hidden.ascii_smuggling":            "不可见 ASCII 走私序列",
	"terminal.ansi_csi":                 "ANSI CSI 转义序列",
	"terminal.ansi_osc":                 "ANSI OSC 转义序列",
	"prompt.role_delimiter":             "伪造的模型角色分隔符",
	"prompt.canary":                     "金丝雀令牌泄露",
	"output.dangerous_scheme":           "危险 URL scheme",
	"output.markdown_image":             "外部 Markdown 图片",
	"network.internal_endpoint":         "内网或元数据网络端点",
	"pii.ipv4":                          "公网 IPv4 地址候选",
	"pii.email":                         "邮箱地址候选",
	"encoding.base64":                   "Base64 编码载荷",
	"credential.high_entropy_candidate": "高熵令牌候选",
}

var addressClassTitlesZh = map[string]string{
	"cloud_metadata": "云元数据",
	"loopback":       "回环",
	"link_local":     "链路本地",
	"private":        "私网",
	"cgnat":          "CGNAT",
	"unspecified":    "未指定",
	"public":         "公网",
}

var actionTitlesZh = map[string]string{
	"audit": "审计",
	"strip": "剥离",
	"block": "阻断",
}

var (
	guardOccurrencesAnywhere = regexp.MustCompile(` \d+ occurrences in this text\.`)
	guardOccurrencesAtStart  = regexp.MustCompile(`^(\d+) occurrences in this text\.`)
)

// Localize returns the Chinese title and description for a built-in finding.
// Empty strings mean no built-in translation exists; callers fall back to the
// original English fields.
func Localize(title, description string) (string, string) {
	title = strings.TrimSpace(title)
	description = strings.TrimSpace(description)
	if title == "" && description == "" {
		return "", ""
	}

	if rule, ok := contentGuardRuleFromTitle(title); ok {
		ruleTitle := contentGuardTitlesZh[rule.Name]
		if ruleTitle == "" {
			ruleTitle = rule.Title
		}
		return ruleTitle + ": " + rule.Name, contentGuardDescriptionZh(rule, description)
	}

	var titleZh string
	switch {
	case strings.HasPrefix(title, "Credential: "):
		titleZh = "凭据：" + strings.TrimPrefix(title, "Credential: ")
	case strings.HasPrefix(title, "Personal data: "):
		kind := strings.TrimPrefix(title, "Personal data: ")
		if translated, ok := piiKindTitlesZh[kind]; ok {
			kind = translated
		}
		titleZh = "个人数据：" + kind
	case strings.HasPrefix(title, "Sensitive data: "):
		titleZh = "敏感数据：" + strings.TrimPrefix(title, "Sensitive data: ")
	default:
		titleZh = staticTitlesZh[title]
	}

	descriptionZh := staticDescriptionsZh[description]
	if descriptionZh == "" {
		descriptionZh = ruleDescriptionZh(description)
	}
	return titleZh, descriptionZh
}

func contentGuardRuleFromTitle(title string) (contentguard.Rule, bool) {
	index := strings.LastIndex(title, ": ")
	if index <= 0 {
		return contentguard.Rule{}, false
	}
	name := strings.TrimSpace(title[index+2:])
	rule, ok := contentguard.RuleByName(name)
	if !ok {
		return contentguard.Rule{}, false
	}
	if strings.TrimSpace(title[:index]) != rule.Title {
		return contentguard.Rule{}, false
	}
	return rule, true
}

// contentGuardDescriptionZh rebuilds the Chinese description from the rule's
// catalog text plus the optional English suffixes the analyzer appends
// (decoded rules, address class, entropy, occurrence count, recommendation).
func contentGuardDescriptionZh(rule contentguard.Rule, description string) string {
	base := rule.DescriptionZh
	if base == "" {
		base = rule.Description
	}
	if description == "" || !strings.HasPrefix(description, rule.Description) {
		return base
	}
	rest := strings.TrimSpace(strings.TrimPrefix(description, rule.Description))
	if rest == "" {
		return base
	}

	var b strings.Builder
	b.WriteString(base)
	for rest != "" {
		switch {
		case strings.HasPrefix(rest, "Decoded rules: "):
			value, tail := cutGuardSuffix(strings.TrimPrefix(rest, "Decoded rules: "), " Address class: ", " Shannon entropy: ", " Recommended action: ")
			value = strings.TrimSuffix(strings.TrimSpace(value), ".")
			if value != "" {
				b.WriteString(" 解码后命中规则：" + value + "。")
			}
			rest = strings.TrimSpace(tail)
		case strings.HasPrefix(rest, "Address class: "):
			value, tail := cutGuardSuffix(strings.TrimPrefix(rest, "Address class: "), " Shannon entropy: ", " Recommended action: ")
			value = strings.TrimSuffix(strings.TrimSpace(value), ".")
			if translated, ok := addressClassTitlesZh[value]; ok {
				value = translated
			}
			if value != "" {
				b.WriteString(" 地址类别：" + value + "。")
			}
			rest = strings.TrimSpace(tail)
		case strings.HasPrefix(rest, "Shannon entropy: "):
			value, tail := cutGuardSuffix(strings.TrimPrefix(rest, "Shannon entropy: "), " Recommended action: ")
			value = strings.TrimSuffix(strings.TrimSpace(value), ".")
			if value != "" {
				b.WriteString(" 香农熵：" + value + "。")
			}
			rest = strings.TrimSpace(tail)
		case guardOccurrencesAtStart.MatchString(rest):
			match := guardOccurrencesAtStart.FindStringSubmatch(rest)
			b.WriteString(" 本文本中命中 " + match[1] + " 次。")
			rest = strings.TrimSpace(rest[len(match[0]):])
		case strings.HasPrefix(rest, "Recommended action: "):
			value := strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(rest, "Recommended action: ")), ".")
			if translated, ok := actionTitlesZh[value]; ok {
				value = translated
			}
			b.WriteString(" 建议动作：" + value + "。")
			rest = ""
		default:
			// Keep an unknown suffix visible rather than dropping information;
			// the built-in suffixes above cover every current analyzer output.
			b.WriteString(" " + rest)
			rest = ""
		}
	}
	return b.String()
}

// cutGuardSuffix splits a value from the next optional guard suffix.
func cutGuardSuffix(value string, markers ...string) (string, string) {
	cut := len(value)
	for _, marker := range markers {
		if index := strings.Index(value, marker); index >= 0 && index < cut {
			cut = index
		}
	}
	if loc := guardOccurrencesAnywhere.FindStringIndex(value); loc != nil && loc[0] < cut {
		cut = loc[0]
	}
	return value[:cut], value[cut:]
}

func ruleDescriptionZh(description string) string {
	const prefix = "A value matching "
	variants := []struct {
		suffix string
		format string
	}{
		{" is strong enough to mask but appears in this trace.", "匹配规则 %s 的值足以被遮蔽，但出现在了此 trace 中。"},
		{" passed its offline validator and appears in this trace.", "匹配规则 %s 的值通过了离线校验，且出现在了此 trace 中。"},
		{" appears next to matching vocabulary in this trace.", "匹配规则 %s 的值出现在相关上下文词汇附近，且位于此 trace 中。"},
	}
	if !strings.HasPrefix(description, prefix) {
		return ""
	}
	for _, variant := range variants {
		if !strings.HasSuffix(description, variant.suffix) {
			continue
		}
		rule := strings.TrimSuffix(strings.TrimPrefix(description, prefix), variant.suffix)
		if rule == "" {
			return ""
		}
		return fmt.Sprintf(variant.format, rule)
	}
	return ""
}
