package httpmonitor

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
)

func TestStreamJSONWriterPreservesStringsAcrossReaderChunks(t *testing.T) {
	// One byte per Read forces the writer to carry a multi-byte UTF-8 rune
	// across chunk boundaries and to finish an escape sequence at the end.
	input := "hello \"quoted\" \\ slash\nnewline\t" + strings.Repeat("A", 1024) + "中文😀<>&\u2028tail"
	recorder := httptest.NewRecorder()
	sw := newStreamJSONWriter(recorder, 200)
	object := sw.object()
	object.stringReader("value", iotest.OneByteReader(strings.NewReader(input)))
	object.close()
	sw.finish()
	if err := sw.Err(); err != nil {
		t.Fatalf("stream writer error = %v", err)
	}
	if !json.Valid(recorder.Body.Bytes()) {
		t.Fatalf("invalid JSON: %s", recorder.Body.String())
	}
	var out struct {
		Value string `json:"value"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode output: %v", err)
	}
	if out.Value != input {
		t.Fatalf("round trip mismatch: got %d bytes, want %d", len(out.Value), len(input))
	}
}

func TestStreamJSONWriterArraysAndNull(t *testing.T) {
	recorder := httptest.NewRecorder()
	sw := newStreamJSONWriter(recorder, 200)
	object := sw.object()
	object.null("nil")
	array := object.array("items")
	array.value(1)
	array.value("two")
	child := array.object()
	child.string("name", "child")
	child.close()
	array.close()
	object.close()
	sw.finish()
	if err := sw.Err(); err != nil {
		t.Fatalf("stream writer error = %v", err)
	}
	var out struct {
		Nil   *int              `json:"nil"`
		Items []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode output: %v (body %s)", err, recorder.Body.String())
	}
	if out.Nil != nil || len(out.Items) != 3 {
		t.Fatalf("unexpected output: %+v", out)
	}
}
