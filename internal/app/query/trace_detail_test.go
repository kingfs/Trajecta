package query

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/infra/cassette"
	"github.com/kingfs/Trajecta/internal/store"
	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func writeDetailCassette(t *testing.T) (string, recordfile.RecordHeader) {
	t.Helper()
	request := `{"model":"gpt-4o","messages":[{"role":"system","content":"be terse"},{"role":"user","content":"hello"}]}`
	response := `{"id":"chatcmpl-1","choices":[{"message":{"role":"assistant","content":"hi"}}],"usage":{"prompt_tokens":12,"completion_tokens":3,"total_tokens":15}}`
	requestHead := "POST /v1/chat/completions HTTP/1.1\r\nHost: alpha.invalid\r\nContent-Type: application/json\r\nContent-Length: 0\r\n\r\n"
	responseHead := "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n"
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID:  "req-detail",
			Time:       time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC),
			Method:     "POST",
			URL:        "/v1/chat/completions",
			Provider:   "openai",
			Model:      "gpt-4o",
			StatusCode: 200,
			DurationMs: 120,
			TTFTMs:     40,
		},
		Layout: recordfile.LayoutInfo{
			ReqHeaderLen: int64(len(requestHead)), ReqBodyLen: int64(len(request)),
			ResHeaderLen: int64(len(responseHead)), ResBodyLen: int64(len(response)),
		},
		Usage: recordfile.UsageInfo{PromptTokens: 12, CompletionTokens: 3, TotalTokens: 15},
	}
	prelude, err := recordfile.MarshalPrelude(header, nil)
	if err != nil {
		t.Fatalf("MarshalPrelude() error = %v", err)
	}
	path := filepath.Join(t.TempDir(), "detail.http")
	payload := append(prelude, []byte(requestHead+request+"\n"+responseHead+response)...)
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatalf("write cassette: %v", err)
	}
	return path, header
}

func TestLoadTraceDetail(t *testing.T) {
	path, header := writeDetailCassette(t)
	detail, err := LoadTraceDetail(context.Background(), nil, cassette.NewReader(cassette.ReaderOptions{}), store.LogEntry{
		ID:      "trace-detail-1",
		LogPath: path,
		Header:  header,
	})
	if err != nil {
		t.Fatalf("LoadTraceDetail() error = %v", err)
	}
	if detail.Header.ID != "trace-detail-1" || detail.Header.Model != "gpt-4o" || detail.Header.Provider != "openai" {
		t.Fatalf("header = %+v", detail.Header)
	}
	if len(detail.Conversation) != 2 || detail.Conversation[0].Role != "system" || detail.Conversation[1].Content != "hello" {
		t.Fatalf("conversation = %+v", detail.Conversation)
	}
	if detail.Usage.Prompt != 12 || detail.Usage.Total != 15 || detail.Usage.DurationMS != 120 {
		t.Fatalf("usage = %+v", detail.Usage)
	}
	if detail.Summary.Parser != "" {
		t.Fatalf("summary should be empty without a store, got %+v", detail.Summary)
	}
}

func TestLoadTraceDetailRejectsMissingCassette(t *testing.T) {
	if _, err := LoadTraceDetail(context.Background(), nil, cassette.NewReader(cassette.ReaderOptions{}), store.LogEntry{
		ID:      "missing",
		LogPath: filepath.Join(t.TempDir(), "absent.http"),
	}); err == nil {
		t.Fatal("LoadTraceDetail() accepted a missing cassette")
	}
}
