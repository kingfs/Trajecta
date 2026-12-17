package cassette

import (
	"bytes"
	"context"
	"io"
	"testing"
)

func TestSourceReadsSectionsIndependently(t *testing.T) {
	path := writeCassette(t, t.TempDir())
	source, err := OpenTrace(path)
	if err != nil {
		t.Fatalf("OpenTrace() error = %v", err)
	}
	if source.Prelude() == nil || source.Prelude().Header.Meta.RequestID != "req-cassette-1" {
		t.Fatalf("prelude = %+v", source.Prelude())
	}
	if source.Size() == 0 {
		t.Fatal("Source.Size() = 0")
	}

	cases := []struct {
		section Section
		want    string
	}{
		{section: SectionRequestBody, want: `{"model":"gpt-4o","messages":[]}`},
		{section: SectionResponseBody, want: `{"ok":true}`},
	}
	for _, tc := range cases {
		got, err := source.ReadSection(context.Background(), tc.section)
		if err != nil {
			t.Fatalf("ReadSection(%s) error = %v", tc.section, err)
		}
		if string(got) != tc.want {
			t.Fatalf("ReadSection(%s) = %q, want %q", tc.section, got, tc.want)
		}
	}

	requestFull, err := source.ReadSection(context.Background(), SectionRequestFull)
	if err != nil {
		t.Fatalf("ReadSection(request) error = %v", err)
	}
	if !bytes.HasPrefix(requestFull, []byte("POST /v1/chat/completions HTTP/1.1")) {
		t.Fatalf("request section does not start with the request line: %q", requestFull)
	}
	responseFull, err := source.ReadSection(context.Background(), SectionResponseFull)
	if err != nil {
		t.Fatalf("ReadSection(response) error = %v", err)
	}
	if !bytes.HasPrefix(responseFull, []byte("HTTP/1.1 200 OK")) {
		t.Fatalf("response section does not start with the status line: %q", responseFull)
	}

	reader, length, err := source.OpenSection(SectionRequestBody)
	if err != nil {
		t.Fatalf("OpenSection() error = %v", err)
	}
	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read section: %v", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("close section: %v", err)
	}
	if length != int64(len(got)) {
		t.Fatalf("OpenSection length = %d, want %d", length, len(got))
	}
}

func TestSourceEnforcesConfiguredRoot(t *testing.T) {
	insideDir := t.TempDir()
	inside := writeCassette(t, insideDir)
	outside := writeCassette(t, t.TempDir())

	sharedMu.RLock()
	previous := sharedReader
	sharedMu.RUnlock()
	t.Cleanup(func() {
		sharedMu.Lock()
		sharedReader = previous
		sharedMu.Unlock()
	})
	Configure(insideDir)

	if _, err := OpenTrace(inside); err != nil {
		t.Fatalf("OpenTrace(inside) error = %v", err)
	}
	if _, err := OpenTrace(outside); err == nil {
		t.Fatal("OpenTrace accepted a path outside the configured root")
	}
}
