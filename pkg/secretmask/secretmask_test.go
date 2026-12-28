package secretmask

import (
	"bytes"
	"strings"
	"testing"
)

// rep is a shorthand for the sample builders below.
func rep(s string, n int) string { return strings.Repeat(s, n) }

// positiveSamples holds one "obviously fake but shape-legal" string per rule.
// TestRuleMetadataComplete requires every rule in ruleTable to appear here, so
// a rule added to rules.rl without a sample (or vice versa) fails the build.
var positiveSamples = []struct {
	rule RuleID
	text string
}{
	{RulePEMPrivateKey, "-----BEGIN RSA PRIVATE KEY-----"},
	{RuleChineseID, "11010519491231002X"},
	{RuleCNMobile, "13800138000"},
	{RuleJWT, "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV_adQssw5c"},
	{RuleWebhookSecret, "whsec_" + rep("A", 43) + "="},

	{RuleOpenAILegacy, "sk-" + rep("A", 20) + "T3BlbkFJ" + rep("B", 20)},
	{RuleOpenAIProject, "sk-proj-" + rep("A", 58) + "T3BlbkFJ" + rep("B", 58)},
	{RuleOpenAIServiceAccount, "sk-svcacct-" + rep("A", 58) + "T3BlbkFJ" + rep("B", 58)},
	{RuleOpenAIAdmin, "sk-admin-" + rep("A", 58) + "T3BlbkFJ" + rep("B", 58)},
	{RuleOpenAIEphemeralKey, "ek_" + rep("0123456789abcdef", 1) + rep("0123456789abc", 1)},

	{RuleAnthropicAPIKey, "sk-ant-api03-" + rep("A", 95)},
	{RuleAnthropicAdminKey, "sk-ant-admin01-" + rep("A", 95)},
	{RuleAnthropicOAuthToken, "sk-ant-oat01-" + rep("A", 40)},
	{RuleAnthropicSessionKey, "sk-ant-sid01-" + rep("A", 60)},
	{RuleAnthropicAWSKey, "aws-external-anthropic-api-key-" + rep("A", 70)},

	{RuleBedrockLongTermKey, "ABSK" + rep("A", 109)},
	{RuleBedrockShortTermKey, "bedrock-api-key-YmVkcm9jay5hbWF6b25hd3MuY29t" + rep("A", 60)},

	{RuleGoogleAPIKey, "AIza" + rep("A", 35)},
	{RuleGoogleAPIKeyAQ, "AQ." + rep("Ab1", 10)},
	{RuleGoogleOAuthClientSecret, "GOCSPX-" + rep("A", 28)},
	{RuleGoogleAccessToken, "ya29." + rep("A", 50)},
	{RuleGoogleRefreshToken, "1//" + rep("A", 40)},

	{RuleXAIAPIToken, "xai-token-" + rep("A", 40)},
	{RuleXAIClientSecret, "xai-client-secret." + rep("A", 30)},
	{RuleXAIAPIKey, "xai-" + rep("A", 40)},

	{RuleOpenRouterAPIKey, "sk-or-v1-" + rep("0123456789abcdef", 4)},
	{RuleDatabricksPAT, "dapi" + rep("0123456789abcdef", 2)},
	{RuleLangfusePublicKey, "pk-lf-01234567-89ab-cdef-0123-456789abcdef"},
	{RuleLangfuseSecretKey, "sk-lf-01234567-89ab-cdef-0123-456789abcdef"},
	{RuleLangSmithPersonalToken, "lsv2_pt_" + rep("0123456789abcdef", 2) + "_" + rep("0123456789", 1)},
	{RuleLangSmithServiceKey, "lsv2_sk_" + rep("0123456789abcdef", 2) + "_" + rep("0123456789", 1)},
	{RuleBasetenAPIKey, "b10_" + rep("A", 8) + "." + rep("B", 32)},
	{RuleHeliconeAPIKey, "sk-helicone-" + rep("a", 7) + "-" + rep("b", 7) + "-" + rep("c", 7) + "-" + rep("d", 7)},
	{RuleWeightsAndBiasesKey, "wandb_v1_" + rep("a", 27) + "_" + rep("b", 49)},
	{RuleTogetherAPIKey, "tgp_v1_" + rep("A", 43)},
	{RuleGroqAPIKey, "gsk_" + rep("A", 52)},
	{RuleReplicateToken, "r8_" + rep("A", 37)},
	{RulePerplexityAPIKey, "pplx-" + rep("A", 48)},
	{RuleJinaAPIKey, "jina_" + rep("A", 60)},
	{RuleHuggingFaceToken, "hf_" + rep("a", 34)},
	{RuleHuggingFaceOrgToken, "api_org_" + rep("a", 34)},
	{RuleVoyageAPIKey, "pa-" + rep("A", 24)},
	{RuleCerebrasAPIKey, "csk-" + rep("A", 24)},
	{RuleAnyscaleAPIKey, "esct_" + rep("A", 20)},
	{RuleFireworksAPIKey, "fw_" + rep("A", 20)},
	{RuleFireworksProjectKey, "fpk_" + rep("A", 20)},
	{RuleModalTokenID, "ak-" + rep("A", 20)},
	{RuleModalTokenSecret, "as-" + rep("A", 20)},
	{RuleRunPodAPIKey, "rpa_" + rep("A", 20)},
	{RuleCartesiaAPIKey, "sk_car_" + rep("A", 20)},
	{RuleOpenPipeAPIKey, "opk_" + rep("A", 32)},
	{RulePromptLayerAPIKey, "pl_" + rep("0123456789abcdef", 2)},
	{RuleNomicAPIKey, "nk-" + rep("A", 40)},
	{RuleRunwayAPIKey, "key_" + rep("A", 48)},
	{RuleTraceloopAPIKey, "tl_" + rep("A", 32)},
	{RuleFriendliAPIKey, "flp_" + rep("A", 32)},
	{RuleLobeHubAPIKey, "lobehub-" + rep("A", 32)},
	{RuleLangflowAPIKey, "lf_" + rep("A", 32)},
	{RuleDifyAPIKey, "app-" + rep("A", 32)},
	{RulePortkeyAPIKey, "pk-" + rep("A", 32)},

	{RuleZhipuAPIKey, rep("0123456789abcdef", 2) + "." + rep("A", 16)},
	{RuleDashScopeCodingKey, "sk-sp-" + rep("A", 20)},
	{RuleDashScopeTemporaryKey, "st-" + rep("A", 20)},
	{RuleAliyunAccessKeyID, "LTAI" + rep("A", 16)},
	{RuleBaiduQianfanAPIKey, "bce-v3/ALTAK-" + rep("A", 20) + "/" + rep("B", 20)},
	{RuleMiniMaxAPIKey, "sk-api-" + rep("A", 20)},
	{RuleMiniMaxCodingKey, "sk-cp-" + rep("A", 20)},

	// Cloud, VCS and tooling credentials. The GitHub and age samples are not
	// made up on the spot: their checksums were computed outside this package
	// (zlib.crc32 and a BIP-173 implementation respectively), so the validators
	// are checked against an independent implementation rather than against
	// themselves.
	{RuleAWSAccessKeyID, "AKIA" + rep("A", 16)},
	{RuleGitHubPAT, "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"},
	{RuleGitHubFineGrainedPAT, "github_pat_" + rep("A", 22) + "_" + rep("B", 59)},
	{RulePyPIToken, "pypi-AgEIcHlwaS5vcmc" + rep("A", 40)},
	{RuleAgePrivateKey, "AGE-SECRET-KEY-1QQQSYQCYQ5RQWZQFPG9SCRGWPUGPZYSNZS23V9CCRYDPK8QARC0SWRYDWG"},
	{RulePowerShellSecureString, "01000000d08c9ddf0115d1118c7a00c04fc297eb" + rep("a", 40)},
	{RuleJWE, "eyJhbGciOiJSU0EtT0FFUC0yNTYiLCJlbmMiOiJBMjU2R0NNIiwia2lkIjoiMjAyNiJ9..aXYtMTYtYnl0ZXMtaGVyZQ.Y2lwaGVydGV4dC1hbmQtdGFnLTE2.AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE"},
	{RuleBearerToken, "Bearer " + rep("A", 40)},

	{RuleSkDashGeneric, "sk-" + rep("a1", 16)},
	{RuleSkUnderscoreGeneric, "sk_" + rep("A1", 16)},

	{RulePEMPrivateKeyBlock, "-----BEGIN OPENSSH PRIVATE KEY-----\n" + rep("A", 70) + "\n" + rep("B", 70) + "\n-----END OPENSSH PRIVATE KEY-----"},

	// Slack and payment-card rules appended after the original families.
	{RuleSlackToken, "xox" + "b-" + "123456789012-" + "123456789012-" + "AbCdEfGhIjKlMnOpQrStUvWx"},
	{RuleBankCard, "4111" + "1111" + "1111" + "1111"},

	// Access indicators. They are ReportOnly and matched by the second machine
	// in indicator.rl; the samples double as the documented shapes, and
	// TestPositiveSamplesDetectAsIndicators checks the machine against them.
	{RuleURL, "https://example.com/repos/example/project"},
	{RuleLocalPath, "/home/alice/project/main.go"},

	// Name-anchored assignments. They are not matched by the DFA; assignment.go
	// walks the bytes for the name before '=' or ':'. The samples are shaped
	// like the values a tool result carries.
	{RuleEnvSecretAssignment, "DB_PASSWORD=q7Lm2xR8hT4vW9pZ"},
	{RuleEnvURLCredential, "DATABASE_DSN=postgres://app_user:q7Lm2xR8hT4vW9pZ@postgres:5432/appdb?sslmode=disable"},
	{RuleDSNPassword, "postgres://app_user:q7Lm2xR8hT4vW9pZa3Bc5De6Fg7Hj8K@postgres:5432/appdb"},
}

// noiseSamples are benign strings that must never produce a span. Trajecta
// transcripts are full of these: commit ids, checksums, object ids and
// placeholder text.
var noiseSamples = []string{
	"3f2a9c8e1b4d5a6f7c8e9d0a1b2c3d4e5f607182",                         // git SHA-1, 40 hex
	"d41d8cd98f00b204e9800998ecf8427e",                                 // MD5, 32 hex
	"9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08", // SHA-256, 64 hex
	"550e8400-e29b-41d4-a716-446655440000",                             // UUID v4
	"QmFzZTY0QmxvYlRoYXRJc05vdEFDcmVkZW50aWFsMTIzNDU2",                 // base64 blob
	"YOUR_API_KEY", "<token>", "changeme", "REPLACE_ME",
	"sk-short", "as-well-as", "ak-", "pk-", "pl_",
	"the quick brown fox jumps over the lazy dog",
	"func handleRequest(w http.ResponseWriter, r *http.Request) {}",

	// These have the shape of a rule above but fail its validator or its
	// bounds, which is the point: the machine matches them and the check
	// rejects them, so a regression that drops a validator shows up here.
	"ghp_Dq4Kj8mZ2pRv7TnW1yBcX5GhLpQeS61ERdpa",                                   // last checksum character changed
	"github_pat_" + rep("A", 22) + "_" + rep("B", 58),                            // one character short
	"AKIA" + rep("A", 15),                                                        // one character short
	"AGE-SECRET-KEY-1QQQSYQCYQHRQWZQFPG9SCRGWPUGPZYSNZS23V9CCRYDPK8QARC0SWRYDWG", // one data character changed
	"eyJhbGciOiJIUzI1NiJ9.aaaa.bbbb.cccc.dddd",                                   // five segments, no "enc"
	"Bearer short",                             // token below the length floor
	"xox" + "b-short",                          // Slack token below the length floor
	"4111" + "1111" + "1111" + "1112",          // Luhn failure
	"9111" + "1111" + "1111" + "1111",          // Luhn-valid but not a card IIN first digit
	"01000000d08c9ddf0115d1118c7a00c04fc297eb", // the PowerShell header alone
}

func TestPositiveSamples(t *testing.T) {
	for _, tc := range positiveSamples {
		if ruleTable[tc.rule].ReportOnly {
			// Access indicators are matched by the second machine, not by
			// Scan; TestPositiveSamplesDetectAsIndicators covers them.
			continue
		}
		t.Run(strings.TrimPrefix(ruleTable[tc.rule].Name, "unknown"), func(t *testing.T) {
			spans := Scan([]byte(tc.text))
			for _, sp := range spans {
				if sp.ID == tc.rule {
					return
				}
			}
			var got []string
			for _, sp := range spans {
				r, _ := sp.Rule()
				got = append(got, r.Name+":"+string(sp.Bytes([]byte(tc.text))))
			}
			t.Fatalf("rule %q not matched by %q; got %v", ruleTable[tc.rule].Name, tc.text, got)
		})
	}
}

func TestNegativeSamples(t *testing.T) {
	for _, text := range noiseSamples {
		if spans := Scan([]byte(text)); len(spans) != 0 {
			var got []string
			for _, sp := range spans {
				r, _ := sp.Rule()
				got = append(got, r.Name+"="+string(sp.Bytes([]byte(text))))
			}
			t.Errorf("false positive on %q: %v", text, got)
		}
	}
}

// TestRuleMetadataComplete keeps rule.go and rules.rl in step. The DFA cannot
// report a rule that the metadata table does not know, and a metadata entry
// with no sample means a rule was dropped from the machine.
func TestRuleMetadataComplete(t *testing.T) {
	covered := make(map[RuleID]bool, len(positiveSamples))
	for _, tc := range positiveSamples {
		if covered[tc.rule] {
			t.Errorf("rule %q has more than one positive sample", ruleTable[tc.rule].Name)
		}
		covered[tc.rule] = true
	}
	for id := RuleUnknown + 1; id < ruleIDCount; id++ {
		if ruleTable[id].Name == "" {
			t.Errorf("rule %d has no metadata entry", id)
		}
		if !covered[id] {
			t.Errorf("rule %q has no positive sample", ruleTable[id].Name)
		}
	}
	for _, tc := range positiveSamples {
		if tc.rule == RuleUnknown || tc.rule >= ruleIDCount {
			t.Errorf("sample references unknown rule %d", tc.rule)
		}
	}
}

// TestSpansDoNotOverlap guards the longest-match contract: the scanner consumes
// what it matched, so two spans can never cover the same byte.
func TestSpansDoNotOverlap(t *testing.T) {
	var b strings.Builder
	for _, tc := range positiveSamples {
		b.WriteString("noise before ")
		b.WriteString(tc.text)
		b.WriteString(" noise after\n")
	}
	spans := Scan([]byte(b.String()))
	for i := 1; i < len(spans); i++ {
		if spans[i].Start < spans[i-1].End {
			t.Fatalf("span %d %+v overlaps previous %+v", i, spans[i], spans[i-1])
		}
	}
}

// TestMixedTranscript checks a realistic fragment: several credentials plus
// hashes, and asserts each credential is attributed to the right rule.
func TestMixedTranscript(t *testing.T) {
	doc := strings.Join([]string{
		"AWS_ACCESS_KEY_ID not covered by this milestone",
		"OPENAI_API_KEY=" + "sk-" + rep("A", 20) + "T3BlbkFJ" + rep("B", 20),
		"git commit 3f2a9c8e1b4d5a6f7c8e9d0a1b2c3d4e5f607182",
		"GITHUB_TOKEN=" + "ghp_" + rep("A", 36), // not covered by this milestone
		"ANTHROPIC_API_KEY=" + "sk-ant-api03-" + rep("A", 95),
		"checksum d41d8cd98f00b204e9800998ecf8427e",
		"DASHSCOPE_API_KEY=" + "sk-" + rep("c3", 16),
		"ZHIPUAI_API_KEY=" + rep("0123456789abcdef", 2) + "." + rep("A", 16),
	}, "\n")

	want := map[RuleID]int{
		RuleOpenAILegacy:    1,
		RuleAnthropicAPIKey: 1,
		RuleSkDashGeneric:   1,
		RuleZhipuAPIKey:     1,
	}
	got := map[RuleID]int{}
	for _, sp := range Scan([]byte(doc)) {
		got[sp.ID]++
	}
	for id, n := range want {
		if got[id] != n {
			r, _ := RuleFor(id)
			t.Errorf("rule %q: got %d spans, want %d (all: %v)", r.Name, got[id], n, got)
		}
	}
}

// benchmarkPayload builds a realistic transcript-shaped buffer: mostly prose
// and hashes, with a few credentials. Real traffic is dominated by the former,
// so throughput on this shape is what a proxy actually pays.
func benchmarkPayload() []byte {
	var b strings.Builder
	for i := 0; i < 400; i++ {
		b.WriteString("commit 3f2a9c8e1b4d5a6f7c8e9d0a1b2c3d4e5f607182\n")
		b.WriteString("blob d41d8cd98f00b204e9800998ecf8427e\n")
		b.WriteString("id 550e8400-e29b-41d4-a716-446655440000\n")
		b.WriteString("  return fmt.Errorf(\"upstream returned %d\", resp.StatusCode)\n")
	}
	b.WriteString("OPENAI_API_KEY=sk-" + rep("A", 20) + "T3BlbkFJ" + rep("B", 20) + "\n")
	b.WriteString("ANTHROPIC_API_KEY=sk-ant-api03-" + rep("A", 95) + "\n")
	b.WriteString("ZHIPUAI_API_KEY=" + rep("0123456789abcdef", 2) + "." + rep("A", 16) + "\n")
	return []byte(b.String())
}

func BenchmarkScan(b *testing.B) {
	payload := benchmarkPayload()
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = Scan(payload)
	}
}

// BenchmarkAppendFindings measures the steady-state cost when a caller reuses one
// span buffer, which is how the proxy will drive the detector.
func BenchmarkAppendFindings(b *testing.B) {
	payload := benchmarkPayload()
	dst := make([]Finding, 0, 32)
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dst = Detector{}.AppendFindings(dst[:0], payload)
	}
}

// BenchmarkScanNoSecrets is the worst case for the match loop: no rule can
// short-circuit, and every byte is pushed through the DFA.
func BenchmarkScanNoSecrets(b *testing.B) {
	payload := benchmarkPayload()
	cut := bytes.LastIndexByte(payload, '\n')
	for i := 0; i < 2; i++ {
		cut = bytes.LastIndexByte(payload[:cut], '\n')
	}
	payload = payload[:cut]
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = Scan(payload)
	}
}

// skDashSeparatorSample builds a 46-byte sk- value whose body has exactly one
// '-' or '_'. It mirrors the shape of the value from the incident without
// carrying the real bytes: the generic pool used to accept only [0-9A-Za-z],
// so a match stopped at the separator, the remainder was never seen, and the
// truncated 22-byte run then failed the 35-byte floor.
func skDashSeparatorSample(sep byte) string {
	return "sk-" + rep("Ab1", 7) + string(sep) + rep("Cd2", 7)
}

// TestSkDashGenericAcceptsSeparatorBody is PART A of the masking coverage fix:
// the generic sk- pool must consume '-' and '_' inside the body, and the JSON
// context around the value is what makes the finding maskable.
func TestSkDashGenericAcceptsSeparatorBody(t *testing.T) {
	for _, sep := range []byte{'_', '-'} {
		key := skDashSeparatorSample(sep)
		if len(key) != 46 {
			t.Fatalf("sample length = %d, want 46", len(key))
		}
		body := `{"token":"` + key + `","prefix":"sk-Ab1Ab1Ab1Ab"}`

		fs := Scan([]byte(body))
		got, ok := find(fs, RuleSkDashGeneric)
		if !ok {
			t.Fatalf("separator %q: sk_dash did not match %q (findings %+v)", sep, key, fs)
		}
		if got.Len() != 46 {
			t.Errorf("separator %q: matched %d bytes, want the whole 46-byte value", sep, got.Len())
		}
		if !got.Maskable() {
			t.Errorf("separator %q: finding is not maskable next to \"token\" (score %d, reasons %s)", sep, got.Score, got.Reasons)
		}

		v := testVault()
		masked, events := v.Mask([]byte(body))
		if len(events) != 1 || events[0].Rule != RuleSkDashGeneric {
			t.Fatalf("separator %q: events = %+v, want one generic.sk_dash", sep, events)
		}
		if len(masked) != len(body) {
			t.Fatalf("separator %q: masking changed the body length %d -> %d", sep, len(body), len(masked))
		}
		if bytes.Contains(masked, []byte(key)) {
			t.Errorf("separator %q: the real key survived masking", sep)
		}
		if !bytes.Contains(masked, []byte(`"prefix":"sk-Ab1Ab1Ab1Ab"`)) {
			t.Errorf("separator %q: masking touched a neighbouring field: %q", sep, masked)
		}
	}

	// Without credential vocabulary around it the same shape is reported only:
	// a generic match still proves too little to rewrite on its own.
	bare := []byte(skDashSeparatorSample('_'))
	fs := Scan(bare)
	if len(fs) != 1 || fs[0].ID != RuleSkDashGeneric {
		t.Fatalf("bare findings = %+v, want one generic.sk_dash", fs)
	}
	if fs[0].Maskable() {
		t.Error("a bare separator-body sk- value must be reported but not rewritten")
	}
	if _, events := testVault().Mask(bare); len(events) != 0 {
		t.Errorf("bare separator-body sk- value was masked: %+v", events)
	}

	// A 22-byte sk- token is below the 35-byte floor and must not be a finding.
	short := "sk-" + rep("A", 19)
	if fs := Scan([]byte(short)); len(fs) != 0 {
		t.Fatalf("22-byte sk- token produced findings: %+v", fs)
	}
}

// TestSkDashSpecificRulesStillWinTheLongestMatch pins the ordering that the
// widened generic pool must not change: a concrete sk- family matches the same
// span as the generic pool, so the earlier declaration has to win.
func TestSkDashSpecificRulesStillWinTheLongestMatch(t *testing.T) {
	cases := []struct {
		name string
		text string
		want RuleID
	}{
		{"anthropic", sampleFor(RuleAnthropicAPIKey), RuleAnthropicAPIKey},
		{"openai project", sampleFor(RuleOpenAIProject), RuleOpenAIProject},
		{"openrouter", sampleFor(RuleOpenRouterAPIKey), RuleOpenRouterAPIKey},
		{"openai legacy", sampleFor(RuleOpenAILegacy), RuleOpenAILegacy},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fs := Scan([]byte(tc.text))
			if _, ok := find(fs, tc.want); !ok {
				t.Fatalf("%q did not match %s; findings %+v", tc.text, ruleTable[tc.want].Name, fs)
			}
			if _, ok := find(fs, RuleSkDashGeneric); ok {
				t.Errorf("%q was also attributed to the generic pool", tc.text)
			}
		})
	}
}
