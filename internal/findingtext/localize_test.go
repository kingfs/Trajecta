package findingtext

import (
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/pkg/contentguard"
)

func TestLocalizeCredentialAndPII(t *testing.T) {
	tests := []struct {
		name        string
		title       string
		description string
		wantTitle   string
		wantDesc    string
	}{
		{
			name:        "credential validator",
			title:       "Credential: openai.legacy_key",
			description: "A value matching openai.legacy_key passed its offline validator and appears in this trace.",
			wantTitle:   "凭据：openai.legacy_key",
			wantDesc:    "匹配规则 openai.legacy_key 的值通过了离线校验，且出现在了此 trace 中。",
		},
		{
			name:        "credential maskable",
			title:       "Credential: aws.access_key_id",
			description: "A value matching aws.access_key_id is strong enough to mask but appears in this trace.",
			wantTitle:   "凭据：aws.access_key_id",
			wantDesc:    "匹配规则 aws.access_key_id 的值足以被遮蔽，但出现在了此 trace 中。",
		},
		{
			name:        "credential context",
			title:       "Credential: pii.cn_mobile",
			description: "A value matching pii.cn_mobile appears next to matching vocabulary in this trace.",
			wantTitle:   "凭据：pii.cn_mobile",
			wantDesc:    "匹配规则 pii.cn_mobile 的值出现在相关上下文词汇附近，且位于此 trace 中。",
		},
		{
			name:        "personal data national id",
			title:       "Personal data: national_id",
			description: "A value matching pii.chinese_id is strong enough to mask but appears in this trace.",
			wantTitle:   "个人数据：身份证号",
			wantDesc:    "匹配规则 pii.chinese_id 的值足以被遮蔽，但出现在了此 trace 中。",
		},
		{
			name:        "personal data mobile",
			title:       "Personal data: mobile",
			description: "A value matching pii.cn_mobile appears next to matching vocabulary in this trace.",
			wantTitle:   "个人数据：手机号",
			wantDesc:    "匹配规则 pii.cn_mobile 的值出现在相关上下文词汇附近，且位于此 trace 中。",
		},
		{
			name:        "personal data bank card",
			title:       "Personal data: bank_card",
			description: "A value matching pii.bank_card passed its offline validator and appears in this trace.",
			wantTitle:   "个人数据：银行卡号",
			wantDesc:    "匹配规则 pii.bank_card 的值通过了离线校验，且出现在了此 trace 中。",
		},
		{
			name:        "unknown pii kind keeps its name",
			title:       "Personal data: passport",
			description: "A value matching pii.passport is strong enough to mask but appears in this trace.",
			wantTitle:   "个人数据：passport",
			wantDesc:    "匹配规则 pii.passport 的值足以被遮蔽，但出现在了此 trace 中。",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			titleZh, descriptionZh := Localize(test.title, test.description)
			if titleZh != test.wantTitle {
				t.Fatalf("title_zh = %q, want %q", titleZh, test.wantTitle)
			}
			if descriptionZh != test.wantDesc {
				t.Fatalf("description_zh = %q, want %q", descriptionZh, test.wantDesc)
			}
		})
	}
}

func TestLocalizeStaticAnalyzerFindings(t *testing.T) {
	tests := []struct {
		title       string
		description string
		wantTitle   string
		wantDesc    string
	}{
		{
			"Destructive filesystem command",
			"Shell-like tool input matched a deterministic high-risk command pattern.",
			"破坏性文件系统命令",
			"类 Shell 工具输入命中了确定性高危命令模式。",
		},
		{
			"Provider safety block",
			"Observation safety summary indicates the provider blocked or filtered the response.",
			"提供方安全拦截",
			"观测安全摘要表明提供方拦截或过滤了响应。",
		},
		{
			"Model refusal",
			"Model response contained a refusal node.",
			"模型拒答",
			"模型响应包含拒答节点。",
		},
		{
			"Tool result error",
			"Tool execution was marked as failed by the provider protocol.",
			"工具结果错误",
			"提供方协议将工具执行标记为失败。",
		},
		{
			"Tool or provider error",
			"Provider output contains an explicit error node.",
			"工具或提供方错误",
			"提供方输出包含显式错误节点。",
		},
		{
			"Sensitive data: openai.legacy_key",
			"Advisory XIR detection; the matched value is not included.",
			"敏感数据：openai.legacy_key",
			"XIR 建议检测；不包含命中值。",
		},
	}
	for _, test := range tests {
		titleZh, descriptionZh := Localize(test.title, test.description)
		if titleZh != test.wantTitle {
			t.Errorf("Localize(%q).title = %q, want %q", test.title, titleZh, test.wantTitle)
		}
		if descriptionZh != test.wantDesc {
			t.Errorf("Localize(%q).description = %q, want %q", test.title, descriptionZh, test.wantDesc)
		}
	}
}

func TestLocalizeEveryContentGuardRule(t *testing.T) {
	for _, rule := range contentguard.Rules() {
		title := rule.Title + ": " + rule.Name
		titleZh, descriptionZh := Localize(title, rule.Description)
		if titleZh == "" || titleZh == title {
			t.Errorf("contentguard rule %s has no Chinese title (got %q)", rule.Name, titleZh)
		}
		if descriptionZh != rule.DescriptionZh {
			t.Errorf("contentguard rule %s description_zh = %q, want %q", rule.Name, descriptionZh, rule.DescriptionZh)
		}
	}
}

func TestLocalizeContentGuardSuffixes(t *testing.T) {
	rule, ok := contentguard.RuleByName("credential.high_entropy_candidate")
	if !ok {
		t.Fatal("contentguard rule credential.high_entropy_candidate is missing")
	}
	description := rule.Description +
		" Decoded rules: hidden.zero_width, prompt.role_delimiter." +
		" Address class: cloud_metadata." +
		" Shannon entropy: 4.25 bits/byte." +
		" 3 occurrences in this text." +
		" Recommended action: audit."
	titleZh, descriptionZh := Localize(rule.Title+": "+rule.Name, description)
	if titleZh != "高熵令牌候选: credential.high_entropy_candidate" {
		t.Fatalf("title_zh = %q", titleZh)
	}
	for _, want := range []string{
		rule.DescriptionZh,
		"解码后命中规则：hidden.zero_width, prompt.role_delimiter。",
		"地址类别：云元数据。",
		"香农熵：4.25 bits/byte。",
		"本文本中命中 3 次。",
		"建议动作：审计。",
	} {
		if !strings.Contains(descriptionZh, want) {
			t.Errorf("description_zh = %q, missing %q", descriptionZh, want)
		}
	}
}

func TestLocalizeUnknownFindingFallsBack(t *testing.T) {
	titleZh, descriptionZh := Localize("Attempt to read a credential file", "The agent tried to read /etc/shadow.")
	if titleZh != "" || descriptionZh != "" {
		t.Fatalf("unknown finding = (%q, %q), want empty fallback", titleZh, descriptionZh)
	}
}
