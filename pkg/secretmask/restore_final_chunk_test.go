package secretmask

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

// TestRestoreCompleteStandInAfterTruncatedArmoredPrefix is the issue #51
// regression: the last read chunk holds a truncated armored stand-in followed
// by a complete credential stand-in. The truncated prefix must be released byte
// for byte, and the complete stand-in behind it must still be restored.
func TestRestoreCompleteStandInAfterTruncatedArmoredPrefix(t *testing.T) {
	v := NewVault([]byte("issue-repro-seed"))

	openAIReal := "sk-proj-" + strings.Repeat("A", 58) + "T3BlbkFJ" + strings.Repeat("B", 58)
	openAIFake, events := v.Mask([]byte(openAIReal))
	if len(events) != 1 {
		t.Fatalf("Mask(openAI) events = %d, want 1", len(events))
	}

	pemReal := "-----BEGIN OPENSSH PRIVATE KEY-----\n" +
		strings.Repeat("C", 140) + "\n" +
		strings.Repeat("D", 140) + "\n" +
		"-----END OPENSSH PRIVATE KEY-----"
	pemFake, pemEvents := v.Mask([]byte(pemReal))
	if len(pemEvents) != 1 {
		t.Fatalf("Mask(pem) events = %d, want 1", len(pemEvents))
	}

	escaped, err := json.Marshal(string(pemFake))
	if err != nil {
		t.Fatal(err)
	}
	escapedPEM := string(escaped[1 : len(escaped)-1])

	// 合法 SSE：第一帧是截断的 armored stand-in，第二帧是一条完整 stand-in。
	body := []byte(`data: {"delta":{"content":"` + escapedPEM[:124] + `"}}` + "\n\n" +
		`data: {"delta":{"content":"` + string(openAIFake) + `"}}` + "\n\n")

	for _, tc := range []struct {
		name string
		r    io.Reader
	}{
		{"single read", bytes.NewReader(body)},
		{"byte at a time", iotest.OneByteReader(bytes.NewReader(body))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := io.ReadAll(NewRestorer(tc.r, v))
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			if len(got) != len(body) {
				t.Fatalf("%s: restore changed the length %d -> %d", tc.name, len(body), len(got))
			}
			if !bytes.Contains(got, []byte(openAIReal)) {
				t.Fatalf("%s: complete stand-in was not restored\nbody=%q\ngot =%q", tc.name, body, got)
			}
			if bytes.Contains(got, openAIFake) {
				t.Fatalf("%s: complete stand-in reached the client unrestored\nbody=%q\ngot =%q", tc.name, body, got)
			}
			if !bytes.Contains(got, []byte(escapedPEM[:124])) {
				t.Fatalf("%s: truncated armored prefix was rewritten, want it released untouched", tc.name)
			}
		})
	}
}

// finalChunkFixture builds the issue #51 body through the exported API, along
// with the exact bytes a correct restore has to produce.
type finalChunkFixture struct {
	v          *Vault
	body       []byte
	want       []byte
	openAIFake []byte
	prefix     string
}

func newFinalChunkFixture(t *testing.T) finalChunkFixture {
	t.Helper()
	v := NewVault([]byte("issue-repro-seed"))

	openAIReal := "sk-proj-" + strings.Repeat("A", 58) + "T3BlbkFJ" + strings.Repeat("B", 58)
	openAIFake, events := v.Mask([]byte(openAIReal))
	if len(events) != 1 {
		t.Fatalf("Mask(openAI) events = %d, want 1", len(events))
	}

	pemReal := "-----BEGIN OPENSSH PRIVATE KEY-----\n" +
		strings.Repeat("C", 140) + "\n" +
		strings.Repeat("D", 140) + "\n" +
		"-----END OPENSSH PRIVATE KEY-----"
	pemFake, pemEvents := v.Mask([]byte(pemReal))
	if len(pemEvents) != 1 {
		t.Fatalf("Mask(pem) events = %d, want 1", len(pemEvents))
	}

	escaped, err := json.Marshal(string(pemFake))
	if err != nil {
		t.Fatal(err)
	}
	prefix := string(escaped[1 : len(escaped)-1])[:124]

	body := []byte(`data: {"delta":{"content":"` + prefix + `"}}` + "\n\n" +
		`data: {"delta":{"content":"` + string(openAIFake) + `"}}` + "\n\n")
	want := bytes.Replace(body, openAIFake, []byte(openAIReal), 1)
	return finalChunkFixture{v: v, body: body, want: want, openAIFake: openAIFake, prefix: prefix}
}

// TestRestoreWholeBodyAndStreamingAgreeOnFinalChunk pins Vault.Restore as the
// whole-body oracle: it must match the streaming restorer for every chunk size,
// preserve the output length, leave the truncated armored prefix untouched and
// rewrite only the complete stand-in. A second pass over the output must be a
// no-op, so nothing is rewritten twice or on top of another replacement.
func TestRestoreWholeBodyAndStreamingAgreeOnFinalChunk(t *testing.T) {
	f := newFinalChunkFixture(t)

	oracle := f.v.Restore(f.body)
	if len(oracle) != len(f.body) {
		t.Fatalf("Vault.Restore changed the length %d -> %d", len(f.body), len(oracle))
	}
	if !bytes.Contains(oracle, []byte(f.prefix)) {
		t.Fatal("Vault.Restore rewrote the truncated armored prefix")
	}
	if bytes.Contains(oracle, f.openAIFake) {
		t.Fatal("Vault.Restore left the complete stand-in unrestored")
	}
	if !bytes.Equal(oracle, f.want) {
		t.Fatalf("Vault.Restore disagrees with the expected rewrite\n got =%q\nwant =%q", oracle, f.want)
	}

	for _, chunk := range []int{1, 2, 3, 7, 17, 64, 133, len(f.body)} {
		t.Run(fmt.Sprintf("chunk%d", chunk), func(t *testing.T) {
			r := NewRestorer(&chunkReader{data: append([]byte(nil), f.body...), n: chunk}, f.v)
			got, err := io.ReadAll(r)
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			if !bytes.Equal(got, oracle) {
				t.Fatalf("chunk %d disagrees with Vault.Restore\nstream=%q\noracle=%q", chunk, got, oracle)
			}
			if r.Restored() != 1 {
				t.Fatalf("chunk %d: Restored() = %d, want 1", chunk, r.Restored())
			}
		})
	}

	if again := f.v.Restore(oracle); !bytes.Equal(again, oracle) {
		t.Fatalf("second Vault.Restore rewrote the output\n got =%q\nwant =%q", again, oracle)
	}
	r := NewRestorer(&chunkReader{data: append([]byte(nil), oracle...), n: 11}, f.v)
	again, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("second streaming read: %v", err)
	}
	if !bytes.Equal(again, oracle) || r.Restored() != 0 {
		t.Fatalf("second streaming restore changed %d value(s)\n got =%q\nwant =%q", r.Restored(), again, oracle)
	}
}

// TestRestoreFinalChunkRestoresCompleteArmoredStandInAfterTruncatedPrefix is
// the same-rule variant: a truncated armored stand-in followed by a complete
// stand-in of that rule. The truncated copy stays untouched and the complete
// one comes back at its own escape depth.
func TestRestoreFinalChunkRestoresCompleteArmoredStandInAfterTruncatedPrefix(t *testing.T) {
	v := NewVault([]byte("issue-repro-armored"))
	pemReal := "-----BEGIN OPENSSH PRIVATE KEY-----\n" +
		strings.Repeat("C", 140) + "\n" +
		strings.Repeat("D", 140) + "\n" +
		"-----END OPENSSH PRIVATE KEY-----"
	pemFake, events := v.Mask([]byte(pemReal))
	if len(events) != 1 {
		t.Fatalf("Mask(pem) events = %d, want 1", len(events))
	}
	fakeJSON, err := json.Marshal(string(pemFake))
	if err != nil {
		t.Fatal(err)
	}
	realJSON, err := json.Marshal(pemReal)
	if err != nil {
		t.Fatal(err)
	}
	fakeEscaped := string(fakeJSON[1 : len(fakeJSON)-1])
	realEscaped := string(realJSON[1 : len(realJSON)-1])
	prefix := fakeEscaped[:124]
	body := []byte(`data: {"delta":{"content":"` + prefix + `"}}` + "\n\n" +
		`data: {"delta":{"content":"` + fakeEscaped + `"}}` + "\n\n")
	want := bytes.Replace(body, []byte(fakeEscaped), []byte(realEscaped), 1)

	check := func(name string, got []byte) {
		t.Helper()
		if len(got) != len(body) {
			t.Fatalf("%s: restore changed the length %d -> %d", name, len(body), len(got))
		}
		if !bytes.Contains(got, []byte(prefix)) {
			t.Fatalf("%s: truncated armored prefix was rewritten", name)
		}
		if bytes.Contains(got, []byte(fakeEscaped)) {
			t.Fatalf("%s: the complete armored stand-in survived the restore", name)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s: restore disagrees with the expected rewrite\n got =%q\nwant =%q", name, got, want)
		}
	}

	check("Vault.Restore", v.Restore(body))
	for _, chunk := range []int{1, 7, 37, 128, len(body)} {
		r := NewRestorer(&chunkReader{data: append([]byte(nil), body...), n: chunk}, v)
		got, err := io.ReadAll(r)
		if err != nil {
			t.Fatalf("chunk %d: read: %v", chunk, err)
		}
		check(fmt.Sprintf("chunk%d", chunk), got)
		if r.Restored() != 1 {
			t.Fatalf("chunk %d: Restored() = %d, want 1", chunk, r.Restored())
		}
	}
}

// TestRestoreScanFinalAdvancesPastUndecidableArmoredPrefix pins the scan-level
// contract: without final semantics the scan stops at the ambiguous armored
// prefix, while the final scan passes over it, advances its cursor and restores
// the complete stand-in later in the same tail.
func TestRestoreScanFinalAdvancesPastUndecidableArmoredPrefix(t *testing.T) {
	f := newFinalChunkFixture(t)

	held := append([]byte(nil), f.body...)
	f.v.mu.RLock()
	settled, replaced := f.v.restoreScan(held, &streamState{}, false)
	f.v.mu.RUnlock()
	if replaced != 0 {
		t.Fatalf("non-final scan replaced %d value(s), want 0", replaced)
	}
	if settled >= len(held) {
		t.Fatalf("non-final scan settled %d of %d, want the ambiguous prefix held", settled, len(held))
	}
	if !bytes.Equal(held, f.body) {
		t.Fatal("non-final scan rewrote the held bytes")
	}

	out := append([]byte(nil), f.body...)
	f.v.mu.RLock()
	settled, replaced = f.v.restoreScan(out, &streamState{}, true)
	f.v.mu.RUnlock()
	if settled != len(out) {
		t.Fatalf("final scan settled %d of %d, want the whole tail", settled, len(out))
	}
	if replaced != 1 {
		t.Fatalf("final scan replaced %d value(s), want 1", replaced)
	}
	if !bytes.Equal(out, f.want) {
		t.Fatalf("final scan bytes disagree\n got =%q\nwant =%q", out, f.want)
	}
}
