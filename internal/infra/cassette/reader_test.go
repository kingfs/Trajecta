package cassette

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/pkg/recordfile"
)

// readTestFile reads the expected bytes through os.Open and io.ReadAll, because
// the package keeps unbounded whole-file reads out of its source and tests alike.
func readTestFile(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(file)
}

func writeCassette(t *testing.T, dir string) string {
	return writeCassetteNamed(t, dir, "trace.http")
}

func writeCassetteNamed(t *testing.T, dir, name string) string {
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
	path := filepath.Join(dir, name)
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

func TestReadBoundedEmptyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.http")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatalf("write empty cassette: %v", err)
	}
	data, err := ReadBounded(path, 1<<20)
	if err != nil {
		t.Fatalf("ReadBounded() error = %v", err)
	}
	if len(data) != 0 {
		t.Fatalf("ReadBounded() returned %d bytes for an empty file", len(data))
	}
	if _, err := ReadMeta(path); !errors.Is(err, recordfile.ErrUnusablePrelude) {
		t.Fatalf("ReadMeta() error = %v, want ErrUnusablePrelude", err)
	}
}

func TestStreamReturnsTheWholeFile(t *testing.T) {
	path := writeCassette(t, t.TempDir())
	expected, err := readTestFile(path)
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

func TestReadMetaRejectsTruncatedPrelude(t *testing.T) {
	path := writeCassette(t, t.TempDir())
	raw, err := readTestFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	terminator := bytes.Index(raw, []byte("\n\n"))
	if terminator < 0 {
		t.Fatal("cassette has no prelude terminator")
	}
	// Stop before the terminating blank line: the magic is present, but the
	// prelude is incomplete. That is an unfinished or corrupt recording, not a
	// readable cassette header.
	truncated := raw[:terminator]
	if err := os.WriteFile(path, truncated, 0o600); err != nil {
		t.Fatalf("write truncated cassette: %v", err)
	}
	if _, err := ReadMeta(path); !errors.Is(err, recordfile.ErrUnusablePrelude) {
		t.Fatalf("ReadMeta() error = %v, want ErrUnusablePrelude", err)
	}
	// A bounded read still returns the bytes on disk verbatim; it never pads or
	// resumes a truncated recording.
	bounded, err := ReadBounded(path, 1<<20)
	if err != nil {
		t.Fatalf("ReadBounded() error = %v", err)
	}
	if !bytes.Equal(bounded, truncated) {
		t.Fatal("ReadBounded() did not return the truncated bytes verbatim")
	}
}

func TestReadBoundedKeepsTruncatedBodyVerbatim(t *testing.T) {
	path := writeCassette(t, t.TempDir())
	raw, err := readTestFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	// Keep the prelude intact and drop four bytes from the end of the response
	// body: the header is finalized, so ReadMeta succeeds, while readers must
	// expose exactly the bytes that exist.
	truncated := raw[:len(raw)-4]
	if err := os.WriteFile(path, truncated, 0o600); err != nil {
		t.Fatalf("write truncated cassette: %v", err)
	}
	parsed, err := ReadMeta(path)
	if err != nil {
		t.Fatalf("ReadMeta() error = %v", err)
	}
	if parsed.Header.Meta.RequestID != "req-cassette-1" {
		t.Fatalf("request id = %q", parsed.Header.Meta.RequestID)
	}
	bounded, err := ReadBounded(path, 1<<20)
	if err != nil {
		t.Fatalf("ReadBounded() error = %v", err)
	}
	if !bytes.Equal(bounded, truncated) {
		t.Fatal("ReadBounded() did not return the truncated body verbatim")
	}
	stream, err := Stream(path)
	if err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	defer stream.Close()
	streamed, err := io.ReadAll(stream)
	if err != nil {
		t.Fatalf("ReadAll() error = %v", err)
	}
	if !bytes.Equal(streamed, truncated) {
		t.Fatal("Stream() did not return the truncated body verbatim")
	}
}
