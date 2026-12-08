package upstream

import (
	"sort"
	"testing"

	"github.com/kingfs/Trajecta/pkg/xir"
)

func TestPluginsAreVisiblePresets(t *testing.T) {
	plugins := Plugins()
	visible := VisiblePresets()
	if len(plugins) != len(visible) {
		t.Fatalf("Plugins() = %d, VisiblePresets() = %d", len(plugins), len(visible))
	}
	if len(plugins) < 20 {
		t.Fatalf("Plugins() returned %d plugins, want at least 20", len(plugins))
	}
	ids := make([]string, 0, len(plugins))
	for _, plugin := range plugins {
		ids = append(ids, plugin.ID)
	}
	if !sort.StringsAreSorted(ids) {
		t.Errorf("Plugins() not sorted by ID: %v", ids)
	}
	for i, plugin := range plugins {
		if plugin.ID != visible[i].ID {
			t.Errorf("plugin[%d].ID = %q, visible preset %q", i, plugin.ID, visible[i].ID)
		}
		if plugin.PresetID != plugin.ID {
			t.Errorf("plugin %q PresetID = %q, want the canonical preset ID", plugin.ID, plugin.PresetID)
		}
		if plugin.Name == "" {
			t.Errorf("plugin %q has empty Name", plugin.ID)
		}
		if plugin.NameZh == "" {
			t.Errorf("plugin %q has empty NameZh (bilingual catalog)", plugin.ID)
		}
	}
	for _, id := range []string{"alibaba", "alibaba_intl"} {
		if _, ok := LookupPlugin(id); !ok {
			t.Errorf("LookupPlugin(%q) failed", id)
		}
	}
	if _, ok := LookupPlugin("qwen_coding"); ok {
		t.Error("hidden legacy preset must not be a plugin")
	}
	if _, ok := LookupPlugin("does-not-exist"); ok {
		t.Error("LookupPlugin returned an unknown plugin")
	}
}

// TestPluginsCarryVendorIdentity pins the derived vendor facts the plugin
// marketplace renders next to a plugin's own name and region. The vendor is not a
// Preset field (the catalog stores the site), so the mapping is the only place
// that decides two regional plugins of one company share a vendor and an icon.
func TestPluginsCarryVendorIdentity(t *testing.T) {
	cases := []struct {
		id       string
		vendor   string
		vendorEn string
		vendorZh string
	}{
		{"alibaba", "alibaba", "Alibaba Cloud", "阿里云"},
		// The international site is a separate plugin of the same vendor: the
		// marketplace groups it under one monogram and one vendor name.
		{"alibaba_intl", "alibaba", "Alibaba Cloud", "阿里云"},
		// Zhipu's China BigModel and international Z.ai are the same company.
		{"zai", "zhipu", "Zhipu AI", "智谱 AI"},
		{"zhipu", "zhipu", "Zhipu AI", "智谱 AI"},
		// Azure OpenAI is a Microsoft service; Vertex AI is a Google service.
		{"azure", "microsoft", "Microsoft", "微软"},
		{"vertex", "google", "Google", "谷歌"},
		{"openai", "openai", "OpenAI", "OpenAI"},
	}
	for _, tc := range cases {
		plugin, ok := LookupPlugin(tc.id)
		if !ok {
			t.Fatalf("LookupPlugin(%q) failed", tc.id)
		}
		if plugin.Vendor != tc.vendor || plugin.VendorEn != tc.vendorEn || plugin.VendorZh != tc.vendorZh {
			t.Errorf("plugin %q vendor = %q/%q/%q, want %q/%q/%q",
				tc.id, plugin.Vendor, plugin.VendorEn, plugin.VendorZh, tc.vendor, tc.vendorEn, tc.vendorZh)
		}
		if plugin.Icon != plugin.Vendor {
			t.Errorf("plugin %q icon = %q, want the vendor id %q so one vendor renders one tile", tc.id, plugin.Icon, plugin.Vendor)
		}
	}
	// Every visible plugin must be mapped explicitly; the fallback (preset id and
	// name) exists so a catalog addition still renders, not so the marketplace
	// silently loses the vendor line for a shipped plugin.
	for _, plugin := range Plugins() {
		if _, ok := pluginVendors[plugin.ID]; !ok {
			t.Errorf("plugin %q has no vendor identity in pluginVendors", plugin.ID)
		}
		if plugin.Vendor == "" || plugin.VendorEn == "" || plugin.VendorZh == "" || plugin.Icon == "" {
			t.Errorf("plugin %q has incomplete vendor identity: %+v", plugin.ID, plugin)
		}
	}
	// The hidden legacy presets map through their canonical plugin, so they must
	// report the same vendor as the preset they are superseded by.
	legacy, ok := PluginForPreset("qwen_coding")
	if !ok {
		t.Fatal("PluginForPreset(qwen_coding) failed")
	}
	canonical, _ := LookupPlugin("alibaba")
	if legacy.Vendor != canonical.Vendor || legacy.Icon != canonical.Icon {
		t.Errorf("legacy preset vendor/icon = %q/%q, want %q/%q", legacy.Vendor, legacy.Icon, canonical.Vendor, canonical.Icon)
	}
}

func TestHiddenLegacyPresetsResolveToReplacements(t *testing.T) {
	legacy := map[string]PresetReplacement{
		"qwen_coding":                {PresetID: "alibaba", Plan: "coding"},
		"qwen_coding_anthropic":      {PresetID: "alibaba", Plan: "coding"},
		"qwen_coding_intl":           {PresetID: "alibaba_intl", Plan: "coding"},
		"qwen_coding_intl_anthropic": {PresetID: "alibaba_intl", Plan: "coding"},
		"qwen_token_plan":            {PresetID: "alibaba", Plan: "token"},
		"qwen_token_plan_intl":       {PresetID: "alibaba_intl", Plan: "token"},
		"zai_coding":                 {PresetID: "zai", Plan: "coding"},
		"zai_coding_anthropic":       {PresetID: "zai", Plan: "coding"},
		"zhipu_coding":               {PresetID: "zhipu", Plan: "coding"},
		"zhipu_coding_anthropic":     {PresetID: "zhipu", Plan: "coding"},
		"kimi_coding":                {PresetID: "moonshot", Plan: "kimi-code"},
	}
	for id, want := range legacy {
		preset, ok := LookupPreset(id)
		if !ok {
			t.Fatalf("legacy preset %q must stay resolvable", id)
		}
		if !preset.Hidden {
			t.Errorf("legacy preset %q must be Hidden", id)
		}
		if preset.Replacement == nil {
			t.Fatalf("legacy preset %q has no Replacement", id)
		}
		if *preset.Replacement != want {
			t.Errorf("legacy preset %q Replacement = %+v, want %+v", id, *preset.Replacement, want)
		}
		plugin, ok := PluginForPreset(id)
		if !ok {
			t.Fatalf("PluginForPreset(%q) failed", id)
		}
		if plugin.ID != want.PresetID {
			t.Errorf("PluginForPreset(%q) = %q, want %q", id, plugin.ID, want.PresetID)
		}
		// The replacement plan must exist on the canonical preset.
		canonical, _ := LookupPreset(want.PresetID)
		if _, ok := canonical.Plan(want.Plan); !ok {
			t.Errorf("canonical preset %q has no plan %q", want.PresetID, want.Plan)
		}
	}
	for _, preset := range Presets() {
		if preset.Hidden {
			continue
		}
		plugin, ok := PluginForPreset(preset.ID)
		if !ok || plugin.ID != preset.ID {
			t.Errorf("PluginForPreset(%q) = %q, %v", preset.ID, plugin.ID, ok)
		}
	}
	if _, ok := PluginForPreset("unknown-preset"); ok {
		t.Error("PluginForPreset resolved an unknown preset")
	}
}

func TestPresetIDsForPlugin(t *testing.T) {
	cases := map[string][]string{
		"alibaba":      {"alibaba", "qwen_coding", "qwen_coding_anthropic", "qwen_token_plan"},
		"alibaba_intl": {"alibaba_intl", "qwen_coding_intl", "qwen_coding_intl_anthropic", "qwen_token_plan_intl"},
		"zai":          {"zai", "zai_coding", "zai_coding_anthropic"},
		"zhipu":        {"zhipu", "zhipu_coding", "zhipu_coding_anthropic"},
		"moonshot":     {"moonshot", "kimi_coding"},
		"openai":       {"openai"},
	}
	for pluginID, want := range cases {
		got := PresetIDsForPlugin(pluginID)
		if len(got) != len(want) {
			t.Fatalf("PresetIDsForPlugin(%q) = %v, want %v", pluginID, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("PresetIDsForPlugin(%q)[%d] = %q, want %q", pluginID, i, got[i], want[i])
			}
		}
	}
	if got := PresetIDsForPlugin("does-not-exist"); got != nil {
		t.Errorf("PresetIDsForPlugin(unknown) = %v, want nil", got)
	}
}

func TestAlibabaPluginEndpointsAndPlans(t *testing.T) {
	cases := []struct {
		preset       string
		region       string
		nameZh       string
		paygChat     string
		paygMessages string
		codingChat   string
		codingMsg    string
		tokenChat    string
		tokenMsg     string
	}{
		{
			preset: "alibaba", region: "cn", nameZh: "阿里百炼-中国",
			paygChat: "https://dashscope.aliyuncs.com/compatible-mode/v1", paygMessages: "https://dashscope.aliyuncs.com/apps/anthropic",
			codingChat: "https://coding.dashscope.aliyuncs.com/v1", codingMsg: "https://coding.dashscope.aliyuncs.com/apps/anthropic",
			tokenChat: "https://token-plan.cn-beijing.maas.aliyuncs.com/compatible-mode/v1", tokenMsg: "https://token-plan.cn-beijing.maas.aliyuncs.com/apps/anthropic",
		},
		{
			preset: "alibaba_intl", region: "intl", nameZh: "阿里百炼-国际",
			paygChat: "https://dashscope-intl.aliyuncs.com/compatible-mode/v1", paygMessages: "https://dashscope-intl.aliyuncs.com/apps/anthropic",
			codingChat: "https://coding-intl.dashscope.aliyuncs.com/v1", codingMsg: "https://coding-intl.dashscope.aliyuncs.com/apps/anthropic",
			tokenChat: "https://token-plan.ap-southeast-1.maas.aliyuncs.com/compatible-mode/v1", tokenMsg: "https://token-plan.ap-southeast-1.maas.aliyuncs.com/apps/anthropic",
		},
	}
	for _, tc := range cases {
		preset, ok := LookupPreset(tc.preset)
		if !ok {
			t.Fatalf("LookupPreset(%q) failed", tc.preset)
		}
		if preset.Region != tc.region || preset.NameZh != tc.nameZh {
			t.Errorf("%s region/nameZh = %q/%q", tc.preset, preset.Region, preset.NameZh)
		}
		if preset.Hidden {
			t.Errorf("%s must be visible", tc.preset)
		}
		if got := preset.Endpoints[xir.ProtocolChatCompletions]; got != tc.paygChat {
			t.Errorf("%s payg chat = %q, want %q", tc.preset, got, tc.paygChat)
		}
		if got := preset.Endpoints[xir.ProtocolMessages]; got != tc.paygMessages {
			t.Errorf("%s payg messages = %q, want %q", tc.preset, got, tc.paygMessages)
		}
		if preset.Auth.Header != "Authorization" || preset.Auth.Scheme != "Bearer" {
			t.Errorf("%s auth = %+v, want Bearer on every surface", tc.preset, preset.Auth)
		}
		// The pay-as-you-go preset keeps the discoverable model source; only
		// the plan variants override it to NoList.
		if preset.Models.NoList || preset.Models.ListPath != "/models" {
			t.Errorf("%s payg model source = %+v", tc.preset, preset.Models)
		}
		coding, ok := preset.Plan("coding")
		if !ok {
			t.Fatalf("%s has no coding plan", tc.preset)
		}
		if !coding.Coding || coding.KeyPrefix != "sk-sp-" {
			t.Errorf("%s coding plan = %+v", tc.preset, coding)
		}
		if coding.Endpoints[xir.ProtocolChatCompletions] != tc.codingChat || coding.Endpoints[xir.ProtocolMessages] != tc.codingMsg {
			t.Errorf("%s coding endpoints = %v", tc.preset, coding.Endpoints)
		}
		if coding.Models == nil || !coding.Models.NoList {
			t.Errorf("%s coding plan must declare NoList models", tc.preset)
		}
		if coding.Description == "" || coding.DescriptionZh == "" {
			t.Errorf("%s coding plan needs bilingual descriptions", tc.preset)
		}
		token, ok := preset.Plan("token")
		if !ok {
			t.Fatalf("%s has no token plan", tc.preset)
		}
		if token.KeyPrefix != "sk-sp-" || token.Coding {
			t.Errorf("%s token plan = %+v", tc.preset, token)
		}
		if token.Endpoints[xir.ProtocolChatCompletions] != tc.tokenChat || token.Endpoints[xir.ProtocolMessages] != tc.tokenMsg {
			t.Errorf("%s token endpoints = %v", tc.preset, token.Endpoints)
		}
	}
}

func TestValidatePlanCredential(t *testing.T) {
	cases := []struct {
		preset  string
		plan    string
		key     string
		wantErr bool
	}{
		{"alibaba", "coding", "sk-sp-abc", false},
		{"alibaba", "coding", "sk-standard", true},
		{"alibaba", "token", "sk-sp-abc", false},
		{"alibaba", "token", "sk-standard", true},
		{"alibaba", "", "sk-standard", false}, // pay-as-you-go has no prefix rule
		{"alibaba_intl", "coding", "sk-standard", true},
		{"alibaba_intl", "coding", "sk-sp-abc", false},
		{"alibaba", "missing-plan", "sk-standard", false},
		{"unknown-preset", "coding", "sk-standard", false},
		{"alibaba", "coding", "", false},
		{"zai", "coding", "id.secret", false}, // GLM plan has no prefix rule
		// Legacy presets keep their validation without a plan argument.
		{"qwen_coding", "", "sk-standard", true},
		{"qwen_coding", "", "sk-sp-abc", false},
		{"qwen_coding_anthropic", "", "sk-standard", true},
		{"qwen_token_plan_intl", "", "sk-standard", true},
	}
	for _, tc := range cases {
		err := ValidatePlanCredential(tc.preset, tc.plan, tc.key)
		if (err != nil) != tc.wantErr {
			t.Errorf("ValidatePlanCredential(%q, %q, %q) = %v, wantErr %v", tc.preset, tc.plan, tc.key, err, tc.wantErr)
		}
	}
}

func TestPlanDisplayFacts(t *testing.T) {
	if !IsCodingPlan("alibaba", "coding") {
		t.Error("alibaba coding should be a coding plan")
	}
	if IsCodingPlan("alibaba", "token") {
		t.Error("token plan is not a coding plan")
	}
	if !IsCodingPlan("qwen_coding", "") {
		t.Error("legacy qwen_coding should still be a coding plan")
	}
	if !IsCodingPlan("kimi_coding", "") {
		t.Error("legacy kimi_coding should still be a coding plan")
	}
	if got := PlanNameFor("alibaba", "coding"); got != "Coding Plan" {
		t.Errorf("PlanNameFor = %q", got)
	}
	if got := PlanNameZhFor("alibaba", "coding"); got != "Coding Plan" {
		t.Errorf("PlanNameZhFor = %q", got)
	}
	if got := PlanNameFor("qwen_coding", ""); got != "Qwen Coding Plan (China)" {
		t.Errorf("legacy PlanNameFor = %q", got)
	}
	if got := PlanNameFor("alibaba", ""); got != "" {
		t.Errorf("payg PlanNameFor = %q, want empty", got)
	}
	if got := PlanNameFor("alibaba", "missing"); got != "" {
		t.Errorf("unknown plan PlanNameFor = %q", got)
	}
}

func TestLegacyPlanMetadataDerivedFromCatalog(t *testing.T) {
	// The legacy plan presets are exactly the hidden catalog entries with a
	// Replacement; the credential metadata table is derived from them.
	var ids []string
	for _, preset := range Presets() {
		if preset.Hidden && preset.Replacement != nil {
			ids = append(ids, preset.ID)
		}
	}
	if len(ids) != 11 {
		t.Fatalf("hidden presets with a replacement = %d entries, want 11: %v", len(ids), ids)
	}
	for _, id := range ids {
		if PlanNameForPreset(id) == "" {
			t.Fatalf("legacy plan preset %q has no derived metadata", id)
		}
	}
	// The derived table must keep the historical names and prefix facts.
	if got := PlanNameForPreset("qwen_coding_anthropic"); got != "Qwen Coding Plan (China, Anthropic)" {
		t.Errorf("legacy name = %q", got)
	}
	if err := ValidateCodingPlanCredential("zai_coding", "any-key"); err != nil {
		t.Errorf("zai_coding has no key prefix rule, got %v", err)
	}
}

func TestReplacementDeepCopy(t *testing.T) {
	preset, _ := LookupPreset("qwen_coding")
	preset.Replacement.PresetID = "mutated"
	again, _ := LookupPreset("qwen_coding")
	if again.Replacement.PresetID != "alibaba" {
		t.Errorf("Replacement mutated through LookupPreset: %q", again.Replacement.PresetID)
	}
	canonical, _ := LookupPreset("alibaba")
	coding, _ := canonical.Plan("coding")
	coding.Models.NoList = false
	againCanonical, _ := LookupPreset("alibaba")
	againCoding, _ := againCanonical.Plan("coding")
	if !againCoding.Models.NoList {
		t.Error("plan Models mutated through LookupPreset")
	}
}
