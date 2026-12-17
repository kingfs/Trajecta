package store

import (
	"testing"
	"time"
)

func TestCursorRoundTrip(t *testing.T) {
	original := TraceCursor{RecordedAt: time.Date(2026, 12, 12, 8, 0, 0, 123456789, time.UTC), TraceID: "trace-1"}
	encoded := EncodeCursor(original)
	if encoded == "" {
		t.Fatal("EncodeCursor returned empty")
	}
	decoded, err := DecodeCursor(encoded)
	if err != nil {
		t.Fatalf("DecodeCursor() error = %v", err)
	}
	if !decoded.RecordedAt.Equal(original.RecordedAt) || decoded.TraceID != original.TraceID {
		t.Fatalf("decoded = %+v, want %+v", decoded, original)
	}
	if _, err := DecodeCursor("!!not-base64!!"); err == nil {
		t.Fatal("malformed cursor was accepted")
	}
	if cursor, err := DecodeCursor(""); err != nil || !cursor.RecordedAt.IsZero() {
		t.Fatalf("empty cursor = %+v, %v", cursor, err)
	}
	if encoded := EncodeCursor(TraceCursor{}); encoded != "" {
		t.Fatalf("EncodeCursor(empty) = %q, want empty", encoded)
	}
}
