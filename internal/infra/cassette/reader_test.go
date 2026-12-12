package cassette

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

func writeCassette(t *testing.T, dir string) string {
	t.Helper()
	requestBody := `{"model":"gpt-4o","messages":[]}`
	requestHeader := "POST /v1/chat/completions HTTP/1.1\r\nHost: example.test\r\nContent-Length: " + strconv.Itoa(len(requestBody)) + "\r\n\r\n"
	responseBody := `{"ok":true}`
	responseHeader := "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: " + strconv.Itoa(len(responseBody)) + "\r\n\r\n"
	header := recordfile.RecordHeader{
		Version: "LLM_PROXY_V3",
		Meta: recordfile.MetaData{
			RequestID: "req-cassette-1",
			Time:      time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC),
			URL:       "/v1/chat/completions",
			Method:    "POST",
		},
		Layout: recordfile.LayoutInfo{
			ReqHeaderLen: int64(len(requestHeader)), ReqBodyLen: int64(len(requestBody)),
			ResHeaderLen: int64(len(responseHeader)), ResBodyLen: int64(len(responseBody)),
		},
	}
	prelude, err := recordfile.MarshalPrelude(header, recordfile.BuildEvents(header))
	if err != nil {
		t.Fatalf("MarshalPrelude() error = %v", err)
	}
	path := filepath.Join(dir, "trace.http")
	payload := prelude
	payload = append(payload, []byte(requestHeader+requestBody+"\n"+responseHeader+responseBody)...)
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatalf("write cassette: %v", err)
	}
	return path
}

func TestReadMetaAndBounded(t *testing.T) {
	path := writeCassette(t, t.TempDir())
	parsed, err := ReadMeta(path)
	if err != nil {
		t.Fatalf("ReadMeta() error = %v", err)
	}
	if parsed.Header.Meta.RequestID != "req-cassette-1" {
		t.Fatalf("request id = %q", parsed.Header.Meta.RequestID)
	}
	data, err := ReadBounded(path, 1<<20)
	if err != nil {
		t.Fatalf("ReadBounded() error = %v", err)
	}
	if string(data[:14]) != "# trajecta/v3\n" {
		t.Fatalf("unexpected cassette head: %q", data[:14])
	}
}

func TestReadBoundedRejectsOverLimit(t *testing.T) {
	path := writeCassette(t, t.TempDir())
	if _, err := ReadBounded(path, 10); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("ReadBounded() error = %v, want ErrTooLarge", err)
	}
}

func TestStreamReturnsTheWholeFile(t *testing.T) {
	path := writeCassette(t, t.TempDir())
	expected, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	stream, err := Stream(path)
	if err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	defer stream.Close()
	got, err := io.ReadAll(stream)
	if err != nil {
		t.Fatalf("ReadAll() error = %v", err)
	}
	if string(got) != string(expected) {
		t.Fatalf("stream length = %d, want %d", len(got), len(expected))
	}
}

func TestEnsureWithinRoot(t *testing.T) {
	root := t.TempDir()
	if err := EnsureWithinRoot(root, filepath.Join(root, "a", "b.http")); err != nil {
		t.Fatalf("inside root rejected: %v", err)
	}
	if err := EnsureWithinRoot(root, filepath.Join(root, "..", "escape.http")); err == nil {
		t.Fatal("path escaping the root was accepted")
	}
}
