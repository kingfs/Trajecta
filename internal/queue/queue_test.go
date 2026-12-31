package queue

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestTopicConstantsAreStable(t *testing.T) {
	t.Parallel()
	cases := map[Topic]string{
		TopicAnalysis: "analysis",
	}
	for topic, want := range cases {
		if string(topic) != want {
			t.Errorf("topic constant %v = %q, want %q", topic, topic, want)
		}
	}
}

func TestEventTopicConstantsAreStable(t *testing.T) {
	t.Parallel()
	cases := map[EventTopic]string{
		EventCassetteRecordedFresh:    "cassette.recorded.fresh",
		EventCassetteRecordedBackfill: "cassette.recorded.backfill",
		EventMaskAudit:                "mask.audit",
	}
	for topic, want := range cases {
		if string(topic) != want {
			t.Errorf("event topic constant %v = %q, want %q", topic, topic, want)
		}
	}
	if got := EventTopicForCassetteLane("fresh"); got != EventCassetteRecordedFresh {
		t.Errorf("EventTopicForCassetteLane(fresh) = %q, want fresh event topic", got)
	}
	if got := EventTopicForCassetteLane("backfill"); got != EventCassetteRecordedBackfill {
		t.Errorf("EventTopicForCassetteLane(backfill) = %q, want backfill event topic", got)
	}
	if got := EventTopicForCassetteLane(""); got != EventCassetteRecordedFresh {
		t.Errorf("EventTopicForCassetteLane(empty) = %q, want fresh event topic", got)
	}
	if got := EventTopicForCassetteLane("unknown"); got != EventCassetteRecordedFresh {
		t.Errorf("EventTopicForCassetteLane(unknown) = %q, want fresh event topic", got)
	}
}

func TestMessageJSONRoundTrip(t *testing.T) {
	t.Parallel()
	original := Message{
		ID:            "msg-1",
		Kind:          "parse",
		Lane:          "fresh",
		TraceID:       "trace-1",
		AnalysisJobID: 42,
		Payload:       json.RawMessage(`{"trace_id":"trace-1","lane":"fresh"}`),
	}
	encoded, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var decoded Message
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if decoded.ID != original.ID || decoded.Kind != original.Kind || decoded.Lane != original.Lane ||
		decoded.TraceID != original.TraceID || decoded.AnalysisJobID != original.AnalysisJobID {
		t.Fatalf("decoded envelope = %+v, want %+v", decoded, original)
	}
	if string(decoded.Payload) != string(original.Payload) {
		t.Fatalf("decoded payload = %s, want %s", decoded.Payload, original.Payload)
	}

	minimal, err := json.Marshal(Message{Kind: "analysis"})
	if err != nil {
		t.Fatalf("Marshal minimal: %v", err)
	}
	if got, want := string(minimal), `{"kind":"analysis"}`; got != want {
		t.Fatalf("minimal message JSON = %s, want %s", got, want)
	}
}

func TestRetryAfterPreservesCauseAndDelay(t *testing.T) {
	t.Parallel()
	cause := errors.New("temporary failure")
	err := RetryAfter(cause, 1500*time.Millisecond)
	if err == nil {
		t.Fatal("RetryAfter returned nil")
	}
	if !errors.Is(err, cause) {
		t.Fatalf("errors.Is(err, cause) = false; err = %v", err)
	}
	delay, ok := RetryDelay(err)
	if !ok || delay != 1500*time.Millisecond {
		t.Fatalf("RetryDelay = (%v, %v), want (1.5s, true)", delay, ok)
	}
	var typed RetryError
	if !errors.As(err, &typed) || typed.After != 1500*time.Millisecond {
		t.Fatalf("errors.As RetryError = (%+v, %v)", typed, errors.As(err, &typed))
	}

	// Wrapping the RetryError keeps the classification.
	wrapped := fmt.Errorf("parse trace: %w", RetryAfter(cause, 2*time.Second))
	if delay, ok := RetryDelay(wrapped); !ok || delay != 2*time.Second {
		t.Fatalf("RetryDelay(wrapped) = (%v, %v), want (2s, true)", delay, ok)
	}

	// A negative delay is clamped to immediate retry.
	if delay, ok := RetryDelay(RetryAfter(cause, -5*time.Second)); !ok || delay != 0 {
		t.Fatalf("RetryDelay(negative) = (%v, %v), want (0, true)", delay, ok)
	}

	// Both the value and pointer forms constructed by callers are recognised.
	if delay, ok := RetryDelay(&RetryError{Err: cause, After: time.Second}); !ok || delay != time.Second {
		t.Fatalf("RetryDelay(pointer) = (%v, %v), want (1s, true)", delay, ok)
	}

	// A non-zero RetryError reports its delay in the error text for logs.
	if text := RetryAfter(cause, time.Second).Error(); !strings.Contains(text, "temporary failure") || !strings.Contains(text, "1s") {
		t.Fatalf("RetryAfter error text = %q", text)
	}
}

func TestRetryAfterWithNilCause(t *testing.T) {
	t.Parallel()
	err := RetryAfter(nil, time.Second)
	if err == nil {
		t.Fatal("RetryAfter(nil, ...) returned nil")
	}
	if delay, ok := RetryDelay(err); !ok || delay != time.Second {
		t.Fatalf("RetryDelay = (%v, %v), want (1s, true)", delay, ok)
	}
	if RetryAfter(nil, time.Second).Error() == "" {
		t.Fatal("RetryAfter(nil, ...) has an empty error text")
	}
}

func TestTerminalPreservesCause(t *testing.T) {
	t.Parallel()
	cause := errors.New("corrupt cassette")
	err := Terminal(cause)
	if err == nil {
		t.Fatal("Terminal returned nil")
	}
	if !errors.Is(err, cause) {
		t.Fatalf("errors.Is(err, cause) = false; err = %v", err)
	}
	if !IsTerminal(err) {
		t.Fatal("IsTerminal(err) = false")
	}
	if !IsTerminal(fmt.Errorf("wrapped: %w", err)) {
		t.Fatal("IsTerminal(wrapped) = false")
	}
	var typed TerminalError
	if !errors.As(err, &typed) {
		t.Fatal("errors.As TerminalError = false")
	}
	if !strings.Contains(err.Error(), "corrupt cassette") {
		t.Fatalf("Terminal error text = %q", err.Error())
	}
	if IsTerminal(RetryAfter(cause, time.Second)) {
		t.Fatal("RetryError must not be reported as terminal")
	}
	if _, ok := RetryDelay(Terminal(cause)); ok {
		t.Fatal("TerminalError must not report a retry delay")
	}
	if IsTerminal(errors.New("plain")) {
		t.Fatal("plain error reported as terminal")
	}
	if IsTerminal(nil) {
		t.Fatal("nil reported as terminal")
	}
	if !IsTerminal(&TerminalError{Err: cause}) {
		t.Fatal("pointer TerminalError not recognised")
	}
}

func TestPlainErrorIsNeitherRetryNorTerminal(t *testing.T) {
	t.Parallel()
	err := errors.New("boom")
	if _, ok := RetryDelay(err); ok {
		t.Fatal("plain error has a retry delay")
	}
	if IsTerminal(err) {
		t.Fatal("plain error reported terminal")
	}
	if _, ok := RetryDelay(nil); ok {
		t.Fatal("nil error has a retry delay")
	}
}
