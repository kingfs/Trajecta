package secretmask

import (
	"strings"
	"testing"
)

// OpenPGP private-key armor is a private-key block whose label has the extra
// "BLOCK" word. It uses the same header-rule + native-footer-extender path as
// PEM; the body's trailing "=XXXX" checksum line is part of the body alphabet.
func TestPGPPrivateKeyArmor(t *testing.T) {
	body := strings.Repeat("AbCdEfGh", 12) // 96 base64 chars, above minPEMBodyBytes
	block := "-----BEGIN PGP PRIVATE KEY BLOCK-----\n\n" + body + "\n=AbCd\n-----END PGP PRIVATE KEY BLOCK-----"
	findings := Scan([]byte("key\n" + block + "\nend"))
	var got *Finding
	for i := range findings {
		if rule, _ := findings[i].Rule(); rule.Name == "structural.pem_private_key_block" {
			got = &findings[i]
			break
		}
	}
	if got == nil {
		t.Fatalf("PGP private key block not detected: %v", findings)
	}
	if !got.Maskable() {
		t.Fatal("PGP private key block must be maskable")
	}
	v := testVault()
	masked, events := v.Mask([]byte(block))
	if len(events) != 1 {
		t.Fatalf("mask events = %d, want 1", len(events))
	}
	if len(masked) != len(block) {
		t.Fatalf("masked length %d != %d", len(masked), len(block))
	}
	text := string(masked)
	if !strings.HasPrefix(text, "-----BEGIN PGP PRIVATE KEY BLOCK-----\n\n") {
		t.Fatalf("header changed: %q", text)
	}
	if !strings.HasSuffix(text, "\n-----END PGP PRIVATE KEY BLOCK-----") {
		t.Fatalf("footer changed: %q", text)
	}
	if text == block {
		t.Fatal("PGP private key block was not rewritten")
	}
	if restored := v.Restore(masked); string(restored) != block {
		t.Fatalf("restore = %q", restored)
	}
}
