package llm

import (
	"strings"
	"testing"
)

func benchResponsesStreamPayload(frames int) []byte {
	var b strings.Builder
	for i := 0; i < frames; i++ {
		b.WriteString(`data: {"type":"response.output_text.delta","delta":"token `)
		b.WriteString(strings.Repeat("x", 12))
		b.WriteString(`"}`)
		b.WriteByte('\n')
		b.WriteByte('\n')
	}
	b.WriteString(`data: {"type":"response.completed","response":{"usage":{"input_tokens":7048,"output_tokens":28,"total_tokens":7076}}}`)
	b.WriteByte('\n')
	b.WriteByte('\n')
	return []byte(b.String())
}

func BenchmarkResponsePipelineStream(b *testing.B) {
	payload := benchResponsesStreamPayload(64)
	b.SetBytes(int64(len(payload)))

	for _, tc := range []struct {
		name       string
		skipEvents bool
		wantEvents int
	}{
		{name: "collect_events", wantEvents: 64},
		{name: "usage_only", skipEvents: true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				pipeline := NewResponsePipelineWithOptions(
					ProviderOpenAICompatible, "/v1/responses", true,
					ResponsePipelineOptions{SkipEvents: tc.skipEvents},
				)
				pipeline.Feed(payload)
				pipeline.Finalize()
				usage, ok := pipeline.Usage()
				if !ok || usage.TotalTokens != 7076 {
					b.Fatalf("usage = %+v ok=%v", usage, ok)
				}
				if got := len(pipeline.Events()); (tc.wantEvents == 0 && got != 0) || got < tc.wantEvents {
					b.Fatalf("events = %d, want min %d", got, tc.wantEvents)
				}
			}
		})
	}
}
