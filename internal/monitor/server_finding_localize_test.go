package monitor

import (
	"testing"
	"time"

	auditpkg "github.com/kingfs/Trajecta/internal/audit"
	"github.com/kingfs/Trajecta/pkg/observe"
)

func TestFindingViewCarriesLocalizedText(t *testing.T) {
	view := findingViewFromObservation(observe.Finding{
		Title:       "Credential: openai.legacy_key",
		Description: "A value matching openai.legacy_key is strong enough to mask but appears in this trace.",
	})
	if view.TitleZh != "凭据：openai.legacy_key" {
		t.Fatalf("title_zh = %q, want 凭据：openai.legacy_key", view.TitleZh)
	}
	if view.DescriptionZh != "匹配规则 openai.legacy_key 的值足以被遮蔽，但出现在了此 trace 中。" {
		t.Fatalf("description_zh = %q", view.DescriptionZh)
	}

	// The advisory XIR path goes through the same localization.
	xir := xirDetectionFinding("trace-1", time.Time{}, auditpkg.Detection{Rule: "openai.legacy_key", Confidence: 0.9}, "")
	if xir.TitleZh != "敏感数据：openai.legacy_key" {
		t.Fatalf("xir title_zh = %q", xir.TitleZh)
	}
	if xir.DescriptionZh != "XIR 建议检测；不包含命中值。" {
		t.Fatalf("xir description_zh = %q", xir.DescriptionZh)
	}

	// A custom finding without a built-in translation keeps the English text
	// only; the fields are omitted from the response.
	custom := findingViewFromObservation(observe.Finding{
		Title:       "Attempt to read a credential file",
		Description: "The agent tried to read /etc/shadow.",
	})
	if custom.TitleZh != "" || custom.DescriptionZh != "" {
		t.Fatalf("custom finding = (%q, %q), want empty localized fields", custom.TitleZh, custom.DescriptionZh)
	}
}
