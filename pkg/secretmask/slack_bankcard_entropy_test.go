package secretmask

import (
	"strings"
	"testing"
)

// Slack token fixtures are assembled from pieces in source so repository
// secret scanners (which match contiguous token-shaped literals) do not treat
// a synthetic test value as a leaked credential.
const (
	slackBotHead    = "xox" + "b-"
	slackUserHead   = "xox" + "p-"
	slackAppHead    = "xap" + "p-"
	slackConfigHead = "xoxe.xox" + "p-"
	slackBody       = "123456789012-" + "123456789012-" + "AbCdEfGhIjKlMnOpQrStUvWx"
)

func TestSlackTokenDetectionAndMasking(t *testing.T) {
	cases := []string{
		slackBotHead + slackBody,
		slackUserHead + "123456789012-" + "123456789012-" + "123456789012-" + "AbCdEfGhIjKlMnOpQrStUvWx",
		slackAppHead + "1-A0123456789-1234567890123-" + "AbCdEfGhIjKlMnOpQrStUvWx",
		slackConfigHead + "1-" + "AbCdEfGhIjKlMnOpQrStUvWx",
	}
	for _, token := range cases {
		findings := Scan([]byte("token " + token + " end"))
		var got *Finding
		for i := range findings {
			if rule, _ := findings[i].Rule(); rule.Name == "slack.token" {
				got = &findings[i]
				break
			}
		}
		if got == nil {
			t.Fatalf("slack token %q not detected; got %v", token, findings)
		}
		if !got.Maskable() {
			t.Fatalf("slack token %q should be maskable (confidence %v)", token, got.Confidence)
		}
	}
	if got := Scan([]byte(slackBotHead + "short " + slackUserHead + " " + slackAppHead)); len(got) != 0 {
		t.Fatalf("short slack-like tokens matched: %v", got)
	}

	v := testVault()
	token := slackBotHead + slackBody
	masked, events := v.Mask([]byte("Authorization: " + token))
	if len(events) != 1 {
		t.Fatalf("mask events = %d, want 1", len(events))
	}
	fake := string(masked)
	if fake == "Authorization: "+token {
		t.Fatal("slack token was not replaced")
	}
	if len(fake) != len("Authorization: "+token) {
		t.Fatalf("masked length = %d, want %d", len(fake), len("Authorization: "+token))
	}
	if !strings.Contains(fake, slackBotHead) {
		t.Fatalf("masked value lost the xoxb- prefix: %q", fake)
	}
	restored := v.Restore(masked)
	if string(restored) != "Authorization: "+token {
		t.Fatalf("restore = %q, want original", restored)
	}
}

func TestBankCardLuhnAndContext(t *testing.T) {
	const valid = "4111" + "1111" + "1111" + "1111"

	// Bare Luhn-valid number: reported, but not maskable without card context.
	findings := Scan([]byte("order " + valid + " shipped"))
	var found *Finding
	for i := range findings {
		if rule, _ := findings[i].Rule(); rule.Name == "pii.bank_card" {
			found = &findings[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("bare bank card candidate not reported: %v", findings)
	}
	if found.Maskable() {
		t.Fatal("bare bank card candidate must not be maskable without context")
	}

	// Luhn failure is not reported at all.
	for _, bad := range []string{"4111" + "1111" + "1111" + "1112", "4111" + "1111" + "1111" + "111", "4111" + "1111" + "1111" + "1111" + "112"} {
		for _, f := range Scan([]byte("card number " + bad)) {
			if rule, _ := f.Rule(); rule.Name == "pii.bank_card" {
				t.Fatalf("invalid card %q reported", bad)
			}
		}
	}

	// Card vocabulary within the window makes it maskable.
	ctx := []byte("请核对银行卡号：" + valid + "，有效期 12/29")
	findings = Scan(ctx)
	found = nil
	for i := range findings {
		if rule, _ := findings[i].Rule(); rule.Name == "pii.bank_card" {
			found = &findings[i]
			break
		}
	}
	if found == nil || !found.Maskable() {
		t.Fatalf("bank card with card context not maskable: %+v", findings)
	}

	v := testVault()
	masked, events := v.Mask(ctx)
	if len(events) == 0 {
		t.Fatal("contextual bank card was not masked")
	}
	if len(masked) != len(ctx) {
		t.Fatalf("masked length %d != %d", len(masked), len(ctx))
	}
	fake := string(masked)
	if fake == string(ctx) {
		t.Fatal("masked body equals the original")
	}
	// The stand-in must still be a Luhn-valid number with the same first digit.
	for _, tok := range strings.FieldsFunc(fake, func(r rune) bool { return r < '0' || r > '9' }) {
		if len(tok) != len(valid) {
			continue
		}
		if tok[0] != valid[0] {
			t.Fatalf("stand-in first digit changed: %q", tok)
		}
		if !validBankCardCandidate([]byte(tok)) {
			t.Fatalf("stand-in %q is not a plausible Luhn-valid card", tok)
		}
		if tok == valid {
			t.Fatalf("stand-in equals the real card")
		}
	}
	restored := v.Restore(masked)
	if string(restored) != string(ctx) {
		t.Fatalf("restore = %q, want original", restored)
	}
}

func TestBankCardContextWindowIsNarrow(t *testing.T) {
	// A distant "card" mention must not anchor a bare number elsewhere in the
	// payload: the rule narrows its context window to 32 bytes.
	payload := "card number " + strings.Repeat("x", 80) + " " + "4111" + "1111" + "1111" + "1111"
	for _, f := range Scan([]byte(payload)) {
		if rule, _ := f.Rule(); rule.Name == "pii.bank_card" && f.Maskable() {
			t.Fatalf("distant card keyword made %q maskable", payload)
		}
	}
}

func TestShannonEntropy(t *testing.T) {
	if got := ShannonEntropy(nil); got != 0 {
		t.Errorf("ShannonEntropy(nil) = %v", got)
	}
	if got := ShannonEntropy([]byte("aaaaaaaa")); got != 0 {
		t.Errorf("ShannonEntropy(constant) = %v, want 0", got)
	}
	// Four equally likely bytes -> 2 bits/byte.
	if got := ShannonEntropy([]byte("abcd")); got < 1.99 || got > 2.01 {
		t.Errorf("ShannonEntropy(abcd) = %v, want 2", got)
	}
	// 32 symbols -> 5 bits; use all 32 hex? 32 distinct bytes is easier.
	all := make([]byte, 32)
	for i := range all {
		all[i] = byte(i)
	}
	if got := ShannonEntropy(all); got < 4.99 || got > 5.01 {
		t.Errorf("ShannonEntropy(32 distinct) = %v, want 5", got)
	}
	check := AtLeastEntropy(4.5)
	if !check([]byte("0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ+/")) {
		t.Error("AtLeastEntropy(4.5) rejected a high-entropy token")
	}
	if check([]byte("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")) {
		t.Error("AtLeastEntropy accepted a constant run")
	}
	if check(nil) {
		t.Error("AtLeastEntropy accepted an empty candidate")
	}
}
