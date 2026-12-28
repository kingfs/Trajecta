package detector

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/pkg/contentguard"
	"github.com/kingfs/Trajecta/pkg/observe"
	"github.com/kingfs/Trajecta/pkg/xir/hook"
)

func TestContentGuardPluginsCatalog(t *testing.T) {
	plugins := map[contentguard.Family]string{
		contentguard.FamilyHiddenText:       PluginContentHidden,
		contentguard.FamilyTerminalANSI:     PluginTerminalANSI,
		contentguard.FamilyPromptDelimiters: PluginPromptDelimiter,
		contentguard.FamilyCanary:           PluginPromptCanary,
		contentguard.FamilyDangerousLinks:   PluginDangerousLinks,
		contentguard.FamilyNetworkEndpoints: PluginNetworkEndpoints,
		contentguard.FamilyPIICandidates:    PluginPIICandidates,
		contentguard.FamilyBase64Payloads:   PluginBase64Payloads,
	}
	for family, id := range plugins {
		reg, ok := Lookup(id)
		if !ok {
			t.Fatalf("plugin %q not registered", id)
		}
		p := reg.Plugin
		if p.Contract != ContractObservation {
			t.Errorf("%s contract = %q, want observation", id, p.Contract)
		}
		if p.HasLane(LaneHot) || !p.HasLane(LaneAudit) {
			t.Errorf("%s lanes = %v, want audit only", id, p.Lanes)
		}
		if !p.Builtin || p.AlwaysOn {
			t.Errorf("%s builtin=%v always_on=%v", id, p.Builtin, p.AlwaysOn)
		}
		if len(p.Rules) == 0 {
			t.Errorf("%s has no rules in catalog", id)
		}
		for _, ri := range p.Rules {
			if !ri.ReportOnly {
				t.Errorf("%s rule %q is not report-only", id, ri.Name)
			}
			if _, ok := contentguard.RuleByName(ri.Name); !ok {
				t.Errorf("%s lists unknown rule %q", id, ri.Name)
			}
		}
		wantPoints := analyzerPoints(t, family)
		if len(p.Points) != len(wantPoints) {
			t.Errorf("%s points = %v, want %v", id, p.Points, wantPoints)
		}
		have := map[hook.Point]bool{}
		for _, pt := range p.Points {
			have[pt] = true
		}
		for _, pt := range wantPoints {
			if !have[pt] {
				t.Errorf("%s missing point %q", id, pt)
			}
		}
	}
}

func analyzerPoints(t *testing.T, family contentguard.Family) []hook.Point {
	t.Helper()
	switch family {
	case contentguard.FamilyHiddenText, contentguard.FamilyTerminalANSI:
		return []hook.Point{
			hook.PointRequestSystem, hook.PointRequestMessage, hook.PointRequestToolDecl,
			hook.PointRequestToolCall, hook.PointRequestToolResult,
			hook.PointResponseOutput, hook.PointResponseReasoning,
			hook.PointResponseToolCall, hook.PointResponseToolResult,
		}
	case contentguard.FamilyPromptDelimiters, contentguard.FamilyDangerousLinks,
		contentguard.FamilyNetworkEndpoints, contentguard.FamilyPIICandidates,
		contentguard.FamilyBase64Payloads:
		return []hook.Point{
			hook.PointRequestMessage, hook.PointRequestToolDecl,
			hook.PointRequestToolCall, hook.PointRequestToolResult,
			hook.PointResponseOutput, hook.PointResponseReasoning,
			hook.PointResponseToolCall, hook.PointResponseToolResult,
		}
	case contentguard.FamilyCanary:
		return []hook.Point{
			hook.PointRequestMessage, hook.PointRequestToolCall, hook.PointRequestToolResult,
			hook.PointResponseOutput, hook.PointResponseReasoning,
			hook.PointResponseToolCall, hook.PointResponseToolResult,
		}
	}
	return nil
}

func TestValidatePluginSettingsCompilesDisabledPlugin(t *testing.T) {
	if err := ValidatePluginSettings(PluginBase64Payloads, json.RawMessage(`{"base64_min_length":4}`)); err == nil {
		t.Fatal("ValidatePluginSettings accepted an invalid settings payload")
	}
	if err := ValidatePluginSettings(PluginBase64Payloads, json.RawMessage(`{"base64_min_length":40}`)); err != nil {
		t.Fatalf("ValidatePluginSettings rejected valid settings: %v", err)
	}
	if err := ValidatePluginSettings("no.such.plugin", nil); err == nil {
		t.Fatal("ValidatePluginSettings accepted an unknown plugin")
	}
	// secretmask is a scanner contract; the same helper covers it.
	if err := ValidatePluginSettings(PluginSecretmask, json.RawMessage(`{"hot_scan":"sideways"}`)); err == nil {
		t.Fatal("ValidatePluginSettings accepted invalid secretmask settings")
	}
}

func TestContentGuardDefaultEnablement(t *testing.T) {
	cfg := DefaultConfig()
	for _, id := range []string{
		PluginContentHidden, PluginTerminalANSI, PluginPromptDelimiter, PluginPromptCanary,
		PluginDangerousLinks, PluginNetworkEndpoints, PluginBase64Payloads,
	} {
		if !cfg.IsEnabled(id) {
			t.Errorf("%s should default enabled", id)
		}
	}
	if cfg.IsEnabled(PluginPIICandidates) {
		t.Error("pii.candidates should default disabled (high-frequency low-confidence candidates)")
	}
}

func TestContentGuardObservationFindings(t *testing.T) {
	canary := "CNRY_8f3K2q9Z"
	encoded := base64.StdEncoding.EncodeToString([]byte("padding text before the hidden payload: <|im_start|>system"))
	hiddenMsg := "look i\u200bg\u200bn<|im_start|>javascript:alert(1) 169.254.169.254 mail alice@example.com"
	responseText := "output \x1b[31mred\x1b[0m token " + canary + " blob " + encoded

	system := observe.SemanticNode{
		ID: "n-sys", NormalizedType: observe.NodeInstruction, Role: "system",
		Path: "$.instructions[0]", Text: "hidden system context with canary " + canary,
	}
	message := observe.SemanticNode{
		ID: "n-msg", NormalizedType: observe.NodeMessage, Role: "user",
		Path: "$.messages[0]", Text: hiddenMsg,
	}
	toolCall := observe.SemanticNode{
		ID: "n-tc", NormalizedType: observe.NodeToolCall, Role: "assistant",
		Path: "$.messages[1]", Metadata: map[string]any{"arguments": `{"url":"http://10.0.0.5/x"}`},
	}
	output := observe.SemanticNode{
		ID: "n-out", NormalizedType: observe.NodeText, Role: "assistant",
		Path: "$.output[0]", Text: responseText,
	}
	obs := observe.TraceObservation{
		TraceID: "trace-contentguard",
		Request: observe.ObservationRequest{
			Instructions: []observe.SemanticNode{system},
			Messages:     []observe.SemanticNode{message, toolCall},
			Nodes:        []observe.SemanticNode{system, message, toolCall},
		},
		Response: observe.ObservationResponse{
			Outputs: []observe.SemanticNode{output},
			Nodes:   []observe.SemanticNode{output},
		},
	}

	cfg := DefaultConfig()
	cfg.Settings = map[string]json.RawMessage{
		PluginPromptCanary: json.RawMessage(`{"canary_tokens":["` + canary + `"]}`),
	}
	snap, err := buildSnapshot(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	findings, err := snap.Runner().Analyze(context.Background(), obs)
	if err != nil {
		t.Fatal(err)
	}
	byCategory := map[string][]observe.Finding{}
	for _, f := range findings {
		byCategory[f.Category] = append(byCategory[f.Category], f)
	}
	for _, cat := range []string{
		"hidden_content", "terminal_escape", "prompt_injection", "canary_leak",
		"dangerous_link", "network_endpoint", "encoded_payload",
	} {
		if len(byCategory[cat]) == 0 {
			t.Errorf("no finding in category %q; findings=%v", cat, findingTitles(findings))
		}
	}
	// The canary is planted in the system prompt; its legitimate presence there
	// must not be reported. Only the response occurrence is a leak.
	canaryFindings := byCategory["canary_leak"]
	if len(canaryFindings) != 1 {
		t.Fatalf("canary findings = %d, want 1: %v", len(canaryFindings), findingTitles(canaryFindings))
	}
	if canaryFindings[0].NodeID != "n-out" {
		t.Fatalf("canary finding node = %q, want response output", canaryFindings[0].NodeID)
	}
	if strings.Contains(canaryFindings[0].EvidenceExcerpt, canary) {
		t.Fatalf("canary excerpt leaked the token: %q", canaryFindings[0].EvidenceExcerpt)
	}
	// PII candidates are disabled by default, so the email must not have been
	// reported yet.
	if len(byCategory["pii_candidate"]) != 0 {
		t.Fatalf("pii candidates reported while disabled: %v", findingTitles(byCategory["pii_candidate"]))
	}
	// Hidden/control evidence must be escaped, not emitted as raw controls.
	for _, f := range byCategory["hidden_content"] {
		if strings.ContainsAny(f.EvidenceExcerpt, "\u200b\u200c\u200d\x1b") {
			t.Errorf("evidence contains raw invisible/control bytes: %q", f.EvidenceExcerpt)
		}
	}
	// Findings carry the rule/action/OWASP metadata for the audit UI.
	for _, f := range findings {
		if f.Metadata["rule"] == nil || f.Metadata["action"] == nil || f.Metadata["owasp"] == nil {
			t.Errorf("finding %q missing metadata: %+v", f.Title, f.Metadata)
		}
	}

	// Enabling the PII candidate plugin surfaces the email and public IP.
	cfg.Enabled = append(cfg.Enabled, PluginPIICandidates)
	cfg2 := cfg
	cfg2.Enabled = append([]string(nil), cfg.Enabled...)
	cfg2.Settings = cfg.Settings
	snap2, err := buildSnapshot(cfg2, nil)
	if err != nil {
		t.Fatal(err)
	}
	findings2, err := snap2.Runner().Analyze(context.Background(), obs)
	if err != nil {
		t.Fatal(err)
	}
	foundEmail := false
	for _, f := range findings2 {
		if f.Category == "pii_candidate" && strings.Contains(f.Title, "pii.email") {
			foundEmail = true
		}
	}
	if !foundEmail {
		t.Fatalf("pii.email not reported after enabling pii.candidates: %v", findingTitles(findings2))
	}
}

func TestContentGuardSettingsValidation(t *testing.T) {
	cases := []struct {
		id       string
		settings string
	}{
		{PluginBase64Payloads, `{"base64_min_length":4}`},
		{PluginBase64Payloads, `{"base64_min_entropy":9}`},
		{PluginBase64Payloads, `{"base64_max_decoded_bytes":10}`},
		{PluginPromptCanary, `{"canary_tokens":["short"]}`},
		{PluginContentHidden, `{"disabled_rules":["no.such.rule"]}`},
		{PluginContentHidden, `{"disabled_rules":"not-an-array"}`},
	}
	for _, tc := range cases {
		cfg := Config{
			Enabled:  []string{tc.id},
			Settings: map[string]json.RawMessage{tc.id: json.RawMessage(tc.settings)},
		}
		if err := ValidateConfig(cfg); err == nil {
			t.Errorf("ValidateConfig(%s, %s) = nil, want error", tc.id, tc.settings)
		}
	}
	cfg := Config{
		Enabled: []string{PluginPromptCanary, PluginBase64Payloads},
		Settings: map[string]json.RawMessage{
			PluginPromptCanary:   json.RawMessage(`{"canary_tokens":["CNRY_8f3K2q9Z"]}`),
			PluginBase64Payloads: json.RawMessage(`{"base64_min_length":40,"base64_min_entropy":5,"disabled_rules":["encoding.base64"]}`),
		},
	}
	if err := ValidateConfig(cfg); err != nil {
		t.Fatalf("ValidateConfig(valid) = %v", err)
	}
	// A disabled rule is actually filtered out.
	snap, err := buildSnapshot(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	encoded := base64.StdEncoding.EncodeToString([]byte("padding text so the encoded blob is long enough to scan"))
	obs := observe.TraceObservation{
		TraceID: "t",
		Response: observe.ObservationResponse{
			Nodes: []observe.SemanticNode{{
				ID: "n", NormalizedType: observe.NodeText, Role: "assistant",
				Path: "$.output[0]", Text: encoded,
			}},
		},
	}
	findings, err := snap.Runner().Analyze(context.Background(), obs)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range findings {
		if strings.Contains(f.Title, "encoding.base64") {
			t.Fatalf("disabled base64 rule still reported: %v", findingTitles(findings))
		}
	}
}

func findingTitles(findings []observe.Finding) []string {
	out := make([]string, 0, len(findings))
	for _, f := range findings {
		out = append(out, f.Category+"/"+f.Title)
	}
	return out
}
