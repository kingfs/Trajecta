package migrate

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func v2Header(requestID string) recordfile.RecordHeader {
	return recordfile.RecordHeader{
		Version: "LLM_PROXY_V2",
		Meta: recordfile.MetaData{
			RequestID:  requestID,
			Time:       time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC),
			Method:     "POST",
			URL:        "/v1/chat/completions",
			Provider:   "openai",
			Model:      "gpt-4o",
			StatusCode: 200,
		},
		Layout: recordfile.LayoutInfo{
			ReqHeaderLen: 40, ReqBodyLen: 16,
			ResHeaderLen: 30, ResBodyLen: 14,
		},
	}
}

const parityPayload = "POST /v1/chat/completions HTTP/1.1\r\nHost: x\r\n\r\n" +
	`{"model":"gpt-4o"}` + "\n" +
	"HTTP/1.1 200 OK\r\n\r\n" + `{"ok":true}`

// writeV2 writes a legacy fixed-2KiB-header cassette.
func writeV2(t *testing.T, dir string, header recordfile.RecordHeader) (string, []byte) {
	t.Helper()
	blob, err := json.Marshal(header)
	if err != nil {
		t.Fatalf("marshal header: %v", err)
	}
	if len(blob) >= recordfile.LegacyHeaderLen {
		t.Fatalf("header blob %d bytes does not fit the fixed block", len(blob))
	}
	block := make([]byte, recordfile.LegacyHeaderLen)
	copy(block, blob)
	block[len(blob)] = '\n'
	path := filepath.Join(dir, header.Meta.RequestID+".http")
	content := append(block, []byte(parityPayload)...)
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatalf("write v2 cassette: %v", err)
	}
	return path, content
}

func TestV2V3Parity(t *testing.T) {
	t.Run("fixed 2KiB boundary keeps the payload and the event order", func(t *testing.T) {
		dir := t.TempDir()
		header := v2Header("parity-boundary")
		path, original := writeV2(t, dir, header)

		parsedBefore, err := recordfile.ParsePrelude(original)
		if err != nil {
			t.Fatalf("ParsePrelude(V2) error = %v", err)
		}
		payloadBefore := original[parsedBefore.PayloadOffset:]

		converted, err := convertFile(path)
		if err != nil {
			t.Fatalf("convertFile() error = %v", err)
		}
		if !converted {
			t.Fatal("convertFile() skipped a V2 cassette")
		}
		updated, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read converted: %v", err)
		}
		parsedAfter, err := recordfile.ParsePrelude(updated)
		if err != nil {
			t.Fatalf("ParsePrelude(V3) error = %v", err)
		}
		if parsedAfter.Header.Version != "LLM_PROXY_V3" {
			t.Fatalf("version = %q, want LLM_PROXY_V3", parsedAfter.Header.Version)
		}
		if len(parsedAfter.Events) == 0 {
			t.Fatal("converted cassette carries no events")
		}
		payloadAfter := updated[parsedAfter.PayloadOffset:]
		if !bytes.Equal(payloadBefore, payloadAfter) {
			t.Fatal("conversion changed the exchange payload")
		}
		// The V2 header carries no events; conversion must synthesize the same
		// order BuildEvents does (request, response).
		want := recordfile.BuildEvents(parsedAfter.Header)
		if len(want) != len(parsedAfter.Events) {
			t.Fatalf("events = %d, want %d", len(parsedAfter.Events), len(want))
		}
		for index := range want {
			if want[index].Type != parsedAfter.Events[index].Type {
				t.Fatalf("event %d type = %q, want %q", index, parsedAfter.Events[index].Type, want[index].Type)
			}
		}
	})

	t.Run("oversized header fails without leaving a half-written file", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "oversized.http")
		// A 2KiB block whose JSON never closes: ParsePrelude must reject it.
		content := append(bytes.Repeat([]byte("{"), recordfile.LegacyHeaderLen), []byte(parityPayload)...)
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
		if _, err := convertFile(path); err == nil {
			t.Fatal("convertFile() accepted a malformed 2KiB header")
		}
		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read after failure: %v", err)
		}
		if !bytes.Equal(content, after) {
			t.Fatal("failed conversion modified the file")
		}
	})

	t.Run("missing meta fields still converts or fails atomically", func(t *testing.T) {
		dir := t.TempDir()
		header := recordfile.RecordHeader{Version: "LLM_PROXY_V2"}
		path, original := writeV2(t, dir, header)
		converted, err := convertFile(path)
		if err != nil {
			// Either outcome is acceptable as long as the file is untouched.
			after, readErr := os.ReadFile(path)
			if readErr != nil {
				t.Fatalf("read: %v", readErr)
			}
			if !bytes.Equal(original, after) {
				t.Fatal("failed conversion modified the file")
			}
			return
		}
		if !converted {
			t.Fatal("an empty V2 header was skipped")
		}
		updated, _ := os.ReadFile(path)
		parsed, err := recordfile.ParsePrelude(updated)
		if err != nil || parsed.Header.Version != "LLM_PROXY_V3" {
			t.Fatalf("converted header = %+v, err = %v", parsed.Header, err)
		}
	})

	t.Run("a V3 cassette is left byte-identical", func(t *testing.T) {
		dir := t.TempDir()
		header := v2Header("parity-v3")
		header.Version = "LLM_PROXY_V3"
		prelude, err := recordfile.MarshalPrelude(header, recordfile.BuildEvents(header))
		if err != nil {
			t.Fatalf("MarshalPrelude: %v", err)
		}
		content := append(prelude, []byte(parityPayload)...)
		path := filepath.Join(dir, "v3.http")
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
		converted, err := convertFile(path)
		if err != nil || converted {
			t.Fatalf("convertFile(V3) = %v, %v; want false, nil", converted, err)
		}
		after, _ := os.ReadFile(path)
		if !bytes.Equal(content, after) {
			t.Fatal("V3 cassette was rewritten")
		}
	})
}
