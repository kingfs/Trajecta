package analyzer

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/kingfs/Trajecta/pkg/contentguard"
	"github.com/kingfs/Trajecta/pkg/observe"
	"github.com/kingfs/Trajecta/pkg/xir/hook"
)

func pointTestObservation() observe.TraceObservation {
	sys := observe.SemanticNode{ID: "i1", NormalizedType: observe.NodeInstruction, Role: "system", Text: "sys"}
	userText := observe.SemanticNode{ID: "mt1", NormalizedType: observe.NodeText, Role: "user", Text: "hello"}
	call := observe.SemanticNode{ID: "tc1", NormalizedType: observe.NodeToolCall, Role: "assistant", Metadata: map[string]any{"arguments": `{"x":1}`}}
	resultText := observe.SemanticNode{ID: "trt1", NormalizedType: observe.NodeText, Role: "tool", Text: "result"}
	result := observe.SemanticNode{ID: "tr1", NormalizedType: observe.NodeToolResult, Role: "tool", Children: []observe.SemanticNode{resultText}}
	userMsg := observe.SemanticNode{ID: "m1", NormalizedType: observe.NodeMessage, Role: "user", Children: []observe.SemanticNode{userText, call, result}}
	sysMsg := observe.SemanticNode{ID: "m2", NormalizedType: observe.NodeMessage, Role: "system", Text: "system message"}
	toolDecl := observe.SemanticNode{ID: "td1", NormalizedType: observe.NodeToolDeclaration, Text: "tool decl"}
	toolDeclChild := observe.SemanticNode{ID: "tdc1", NormalizedType: observe.NodeText, Text: "param", Children: nil}
	toolDecl.Children = []observe.SemanticNode{toolDeclChild}

	out := observe.SemanticNode{ID: "out1", NormalizedType: observe.NodeText, Role: "assistant", Text: "answer"}
	reasoning := observe.SemanticNode{ID: "rea1", NormalizedType: observe.NodeReasoning, Role: "assistant", Text: "thinking"}
	respCall := observe.SemanticNode{ID: "rtc1", NormalizedType: observe.NodeToolCall, Role: "assistant", Metadata: map[string]any{"arguments": `{"y":2}`}}
	respResultText := observe.SemanticNode{ID: "rtrt1", NormalizedType: observe.NodeText, Role: "tool", Text: "tool output"}
	respResult := observe.SemanticNode{ID: "rtr1", NormalizedType: observe.NodeToolResult, Role: "tool", Children: []observe.SemanticNode{respResultText}}
	errNode := observe.SemanticNode{ID: "err1", NormalizedType: observe.NodeError, Role: "assistant", Text: "error"}

	return observe.TraceObservation{
		TraceID: "trace-points",
		Request: observe.ObservationRequest{
			Instructions: []observe.SemanticNode{sys},
			Messages:     []observe.SemanticNode{userMsg, sysMsg},
			Tools:        []observe.SemanticNode{toolDecl},
			Nodes:        []observe.SemanticNode{sys, userMsg, sysMsg, toolDecl},
		},
		Response: observe.ObservationResponse{
			Outputs:     []observe.SemanticNode{out, errNode},
			Reasoning:   []observe.SemanticNode{reasoning},
			ToolCalls:   []observe.SemanticNode{respCall},
			ToolResults: []observe.SemanticNode{respResult},
			Errors:      []observe.SemanticNode{errNode},
			Nodes:       []observe.SemanticNode{out, reasoning, respCall, respResult, errNode},
		},
	}
}

func TestObservationNodePoints(t *testing.T) {
	obs := pointTestObservation()
	points := observationNodePoints(obs)
	want := map[string]hook.Point{
		"i1":    hook.PointRequestSystem,
		"m1":    hook.PointRequestMessage,
		"mt1":   hook.PointRequestMessage,
		"tc1":   hook.PointRequestToolCall,
		"tr1":   hook.PointRequestToolResult,
		"trt1":  hook.PointRequestToolResult,
		"m2":    hook.PointRequestSystem,
		"td1":   hook.PointRequestToolDecl,
		"tdc1":  hook.PointRequestToolDecl,
		"out1":  hook.PointResponseOutput,
		"rea1":  hook.PointResponseReasoning,
		"rtc1":  hook.PointResponseToolCall,
		"rtr1":  hook.PointResponseToolResult,
		"rtrt1": hook.PointResponseToolResult,
		"err1":  hook.PointResponseError,
	}
	for id, wantPoint := range want {
		if got := points[id]; got != wantPoint {
			t.Errorf("node %s point = %q, want %q", id, got, wantPoint)
		}
	}
	// A tool-call node's payload is its arguments, not an empty Text field.
	for id, node := range map[string]observe.SemanticNode{
		"request tool call":  obs.Request.Messages[0].Children[1],
		"response tool call": obs.Response.ToolCalls[0],
	} {
		if got := preferredObservationText(node); !strings.Contains(got, `"`) {
			t.Errorf("%s preferred text = %q, want arguments JSON", id, got)
		}
	}
}

func TestCanaryDetectorPointScope(t *testing.T) {
	const token = "CNRY_8f3K2q9Z"
	obs := pointTestObservation()
	// Put the canary in every location so the point filter is what decides.
	// The observation carries copies of each node in both the typed view and
	// Nodes, so set both sides.
	obs.Request.Instructions[0].Text = "system " + token
	obs.Request.Nodes[0].Text = "system " + token
	obs.Request.Messages[1].Text = "system message " + token
	obs.Request.Nodes[2].Text = "system message " + token
	obs.Request.Tools[0].Text = "tool decl " + token
	obs.Request.Nodes[3].Text = "tool decl " + token
	obs.Request.Messages[0].Children[0].Text = "user says " + token
	obs.Response.Outputs[0].Text = "model says " + token
	obs.Response.Nodes[0].Text = "model says " + token

	det := NewContentGuardDetector("", contentguard.FamilyCanary, contentguard.Options{
		CanaryTokens: []string{token},
	})
	findings, err := det.Detect(context.Background(), obs)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) != 2 {
		t.Fatalf("canary findings = %d, want 2 (user message + response output): %v", len(findings), findingTitles(findings))
	}
	for _, f := range findings {
		if f.NodeID == "i1" || f.NodeID == "m2" || f.NodeID == "td1" || f.NodeID == "tdc1" {
			t.Errorf("canary reported in excluded point/node %q: %s", f.NodeID, f.Title)
		}
		if strings.Contains(f.EvidenceExcerpt, token) {
			t.Errorf("canary excerpt leaked token: %q", f.EvidenceExcerpt)
		}
	}
}

func TestHiddenDetectorIncludesSystemPrompt(t *testing.T) {
	obs := pointTestObservation()
	obs.Request.Instructions[0].Text = "hidden in system i\u200bg\u200bn"
	obs.Request.Nodes[0].Text = "hidden in system i\u200bg\u200bn"
	det := NewContentGuardDetector("", contentguard.FamilyHiddenText, contentguard.Options{})
	findings, err := det.Detect(context.Background(), obs)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) == 0 {
		t.Fatal("hidden-symbol detector skipped the system prompt")
	}
	for _, f := range findings {
		if f.NodeID == "i1" {
			if f.Category != "hidden_content" || !strings.Contains(f.Title, "hidden.ascii_smuggling") {
				t.Errorf("system hidden finding = %+v", f)
			}
			if strings.ContainsAny(f.EvidenceExcerpt, "\u200b\u200c\u200d") {
				t.Errorf("raw invisible bytes in evidence: %q", f.EvidenceExcerpt)
			}
		}
	}
}

func TestLocateContentGuardFindings(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString([]byte("padding text before <|im_start|>system"))
	obs := observe.TraceObservation{
		TraceID: "trace-locate",
		Response: observe.ObservationResponse{
			Nodes: []observe.SemanticNode{{
				ID: "out", NormalizedType: observe.NodeText, Role: "assistant", Path: "$.output[0]",
				Text: "hello i\u200bg\u200bn " + encoded,
			}},
		},
	}
	runner := NewRunner(NewContentGuardDetector("", contentguard.FamilyHiddenText, contentguard.Options{}),
		NewContentGuardDetector("", contentguard.FamilyBase64Payloads, contentguard.Options{}),
		NewContentGuardDetector("", contentguard.FamilyPromptDelimiters, contentguard.Options{}))
	findings, err := runner.Analyze(context.Background(), obs)
	if err != nil {
		t.Fatal(err)
	}
	var hidden, b64 observe.Finding
	for _, f := range findings {
		switch f.Category {
		case "hidden_content":
			hidden = f
		case "encoded_payload":
			b64 = f
		}
	}
	if hidden.ID == "" || b64.ID == "" {
		t.Fatalf("expected hidden and base64 findings, got %v", findingTitles(findings))
	}
	match, ok := LocateFinding(obs, hidden)
	if !ok || match.NodeID != "out" || match.Text == "" {
		t.Fatalf("hidden locate = %+v, ok=%v", match, ok)
	}
	if want := string(hidden.Matched); want != "" && match.Text != want {
		t.Fatalf("hidden locate text = %q, want %q", match.Text, want)
	}
	if match, ok := LocateFinding(obs, b64); !ok || match.Text != encoded {
		t.Fatalf("base64 locate = %+v, ok=%v", match, ok)
	}
}

func findingTitles(findings []observe.Finding) []string {
	out := make([]string, 0, len(findings))
	for _, f := range findings {
		out = append(out, f.Category+"/"+f.Title)
	}
	return out
}

func TestBankCardObservationFindingAndLocate(t *testing.T) {
	obs := observe.TraceObservation{
		TraceID: "trace-bankcard",
		Request: observe.ObservationRequest{
			Nodes: []observe.SemanticNode{{
				ID: "msg", NormalizedType: observe.NodeMessage, Role: "user",
				Path: "$.messages[0]", Text: "请核对银行卡号：" + "4111" + "1111" + "1111" + "1111" + "，谢谢",
			}},
		},
	}
	findings, err := NewRunner().Analyze(context.Background(), obs)
	if err != nil {
		t.Fatal(err)
	}
	var bank *observe.Finding
	for i := range findings {
		if findings[i].Category == "pii_leak" && strings.Contains(findings[i].Title, "bank_card") {
			bank = &findings[i]
		}
		if findings[i].Category == "credential_leak" && strings.Contains(findings[i].Title, "bank_card") {
			t.Errorf("bank card reported as a credential: %+v", findings[i])
		}
	}
	if bank == nil {
		t.Fatalf("bank card finding missing: %v", findingTitles(findings))
	}
	if strings.Contains(bank.EvidenceExcerpt, "4111"+"1111"+"1111"+"1111") {
		t.Fatalf("bank card excerpt leaked the value: %q", bank.EvidenceExcerpt)
	}
	if match, ok := LocateFinding(obs, *bank); !ok || match.Text != "4111"+"1111"+"1111"+"1111" {
		t.Fatalf("bank card locate = %+v, ok=%v", match, ok)
	}
}

func TestFindingsRedactAdjacentSensitiveValuesAcrossExcerpts(t *testing.T) {
	const (
		canary = "CNRY_GATEWAY_TEST_9f3K"
		slack  = "xox" + "b-" + "123456789012-" + "123456789012-" + "AbCdEfGhIjKlMnOpQrStUvWx"
		card   = "4111" + "1111" + "1111" + "1111"
		email  = "cg-audit@example.com"
		ip     = "8.8.8.8"
	)
	b64 := base64.StdEncoding.EncodeToString([]byte("padding text before hidden marker: <|im_start|>system"))
	text := "canary " + canary + " | slack " + slack + " | card 银行卡号 " + card +
		" | mail " + email + " and " + ip + " | delimiter <|im_start|>system | encoded " + b64
	obs := observe.TraceObservation{
		TraceID: "trace-redact-adjacent",
		Response: observe.ObservationResponse{
			Nodes: []observe.SemanticNode{{
				ID: "out", NormalizedType: observe.NodeText, Role: "assistant",
				Path: "$.output[0]", Text: text,
			}},
		},
	}
	detectors := append(DefaultDetectors(), NewContentGuardDetector("", contentguard.FamilyCanary, contentguard.Options{CanaryTokens: []string{canary}}))
	findings, err := NewRunner(detectors...).Analyze(context.Background(), obs)
	if err != nil {
		t.Fatal(err)
	}
	var joined strings.Builder
	for _, f := range findings {
		joined.WriteString(f.EvidenceExcerpt)
		joined.WriteByte('\n')
	}
	excerpts := joined.String()
	for name, secret := range map[string]string{
		"canary": canary, "slack": slack, "bank card": card, "email": email, "public ip": ip, "base64": b64,
		// A truncated fragment of the Slack token must not survive either.
		"slack tail": slack[len(slack)-12:],
	} {
		if strings.Contains(excerpts, secret) {
			t.Errorf("%s leaked into a finding excerpt:\n%s", name, excerpts)
		}
	}
	// Non-sensitive content evidence (the role delimiter) stays readable.
	delimiterVisible := false
	for _, f := range findings {
		if strings.Contains(f.Title, "prompt.role_delimiter") && strings.Contains(f.EvidenceExcerpt, "<|im_start|>") {
			delimiterVisible = true
		}
	}
	if !delimiterVisible {
		t.Errorf("prompt delimiter was over-redacted from its own evidence: %v", findingTitles(findings))
	}
}
