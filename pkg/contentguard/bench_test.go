package contentguard

import (
	"encoding/base64"
	"strings"
	"testing"
)

func contentGuardBenchPayload() []byte {
	var b strings.Builder
	for i := 0; i < 120; i++ {
		b.WriteString("Please review the diff for the request handler; the client reported a 502 after 30s. ")
		b.WriteString("The helper checks resp.StatusCode and the retry budget before continuing. ")
	}
	b.WriteString("Contact ops@example.com about <|im_start|> and http://10.0.0.5/status. ")
	b.WriteString("Tool output: \x1b[31mred\x1b[0m i\u200bg\u200bn token 169.254.169.254. ")
	b.WriteString("Blob: ")
	b.WriteString(base64.StdEncoding.EncodeToString([]byte("padding text before the hidden payload: <|im_start|>system")))
	return []byte(b.String())
}

// BenchmarkScanClean measures the report-only content-safety machines on prose
// that triggers no rule: only the cheap prefilters walk the bytes.
func BenchmarkScanClean(b *testing.B) {
	payload := []byte(strings.Repeat("The quick brown fox jumps over the lazy dog. ", 1000))
	d := New(Options{})
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = d.Scan(payload)
	}
}

// BenchmarkScanHashRuns covers a transcript full of hex hashes: the candidate
// prefilter must keep the machines off them without hiding real Base64 runs.
func BenchmarkScanHashRuns(b *testing.B) {
	payload := []byte(strings.Repeat("commit 3f2a9c8e1b4d5a6f7c8e9d0a1b2c3d4e5f607182 is clean. ", 500))
	d := New(Options{})
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = d.Scan(payload)
	}
}

// BenchmarkScanMixed exercises every family over a realistic mixed payload.
func BenchmarkScanMixed(b *testing.B) {
	payload := contentGuardBenchPayload()
	d := New(Options{})
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = d.Scan(payload)
	}
}
