// Package queue defines the backend-neutral contract for Trajecta's task
// queues. Business packages (parse, reanalysis, ...) publish and consume
// through this package and never import a broker client directly, so the
// transport can be swapped without touching worker logic.
package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Topic names a logical queue. The values are the stable subjects used by
// every backend; changing one is a breaking queue-migration change.
type Topic string

const (
	// TopicParseFresh carries traces the proxy just recorded. It is the
	// latency-sensitive parse lane.
	TopicParseFresh Topic = "parse.fresh"
	// TopicParseBackfill carries historical traces re-derived by the sweep.
	// Its pacing is operator-controlled and must not delay TopicParseFresh.
	TopicParseBackfill Topic = "parse.backfill"
	// TopicAnalysis carries reanalysis jobs (trace, session and batch).
	TopicAnalysis Topic = "analysis"
)

// Message is the wire envelope shared by every queue backend. It is JSON so a
// broker message stays inspectable and the payload can grow without changing
// the envelope.
type Message struct {
	ID            string          `json:"id,omitempty"`
	Kind          string          `json:"kind"`
	Lane          string          `json:"lane,omitempty"`
	TraceID       string          `json:"trace_id,omitempty"`
	AnalysisJobID int64           `json:"analysis_job_id,omitempty"`
	Payload       json.RawMessage `json:"payload,omitempty"`
}

// Handler processes one message. The context is canceled when the consumer is
// stopping (or the broker is closing); a handler that observes a cancelled
// context should return promptly, and its message is not acknowledged.
//
// Error semantics:
//   - nil: acknowledge the message;
//   - RetryError (see RetryAfter): redeliver after After;
//   - TerminalError (see Terminal): log and acknowledge, dropping the message;
//   - any other error: redeliver after a short backend-defined delay;
//   - an interruption caused by context cancellation is never acknowledged.
//
// Handlers should be idempotent: delivery is at-least-once, and a message that
// was in flight when a worker stopped is redelivered.
type Handler func(ctx context.Context, msg Message) error

// RetryError asks the consumer to redeliver the message after After. The
// wrapped Err is preserved for logging and errors.Is/As.
type RetryError struct {
	Err   error
	After time.Duration
}

func (e RetryError) Error() string {
	message := "queue: retry"
	if e.Err != nil {
		message += ": " + e.Err.Error()
	}
	if e.After > 0 {
		message += fmt.Sprintf(" (after %s)", e.After)
	}
	return message
}

// Unwrap lets errors.Is/errors.As reach the cause.
func (e RetryError) Unwrap() error { return e.Err }

// RetryAfter wraps err so the message is redelivered after the given delay. A
// negative delay is treated as zero (immediate redelivery).
func RetryAfter(err error, after time.Duration) error {
	if after < 0 {
		after = 0
	}
	return RetryError{Err: err, After: after}
}

// TerminalError marks a failure that must not be retried. The consumer logs it
// and acknowledges the message so one bad job cannot poison the queue.
type TerminalError struct {
	Err error
}

func (e TerminalError) Error() string {
	if e.Err == nil {
		return "queue: terminal error"
	}
	return "queue: terminal error: " + e.Err.Error()
}

// Unwrap lets errors.Is/errors.As reach the cause.
func (e TerminalError) Unwrap() error { return e.Err }

// Terminal wraps err so the message is dropped instead of retried.
func Terminal(err error) error {
	return TerminalError{Err: err}
}

// RetryDelay reports the redelivery delay requested by err when err is (or
// wraps) a RetryError. It exists so tests and callers can inspect the built-in
// handler error semantics without depending on the concrete type.
func RetryDelay(err error) (time.Duration, bool) {
	if retry, ok := asRetryError(err); ok {
		return retry.After, true
	}
	return 0, false
}

// IsTerminal reports whether err is (or wraps) a TerminalError.
func IsTerminal(err error) bool {
	_, ok := asTerminalError(err)
	return ok
}

// asRetryError matches both the value and pointer forms because a caller may
// construct RetryError directly instead of going through RetryAfter.
func asRetryError(err error) (RetryError, bool) {
	if err == nil {
		return RetryError{}, false
	}
	var value RetryError
	if errors.As(err, &value) {
		return value, true
	}
	var pointer *RetryError
	if errors.As(err, &pointer) && pointer != nil {
		return *pointer, true
	}
	return RetryError{}, false
}

// asTerminalError matches both the value and pointer forms.
func asTerminalError(err error) (TerminalError, bool) {
	if err == nil {
		return TerminalError{}, false
	}
	var value TerminalError
	if errors.As(err, &value) {
		return value, true
	}
	var pointer *TerminalError
	if errors.As(err, &pointer) && pointer != nil {
		return *pointer, true
	}
	return TerminalError{}, false
}

// ConsumeOptions configures one consumer loop.
//
// Durable is required. It names the durable consumer (namespaced by the
// backend's deployment prefix and topic) and lets a restarted or replaced
// worker resume the same delivery state. AckWait (default 2m) is the
// server-side redelivery timeout; MaxDeliver (default 10) bounds redeliveries;
// FetchTimeout (default 1s) bounds how long one pull request waits for
// messages. A work-queue topic admits one durable consumer, so every worker
// competing for that topic must use the same Durable value.
//
// BatchPolicy is called before every fetch. A batch <= 0 pauses the lane for
// the returned interval (or a backend-defined pause when interval is zero),
// and an interval > 0 makes the loop sleep after every processed batch. The
// backfill lane reads the operator-controlled analysis.queue settings through
// this hook, so batch size, pacing and pause take effect without a restart.
// A nil BatchPolicy defaults to batch=10, interval=0.
type ConsumeOptions struct {
	Durable      string
	AckWait      time.Duration
	MaxDeliver   int
	FetchTimeout time.Duration
	BatchPolicy  func() (batch int, interval time.Duration)
}

// Broker is the backend-neutral queue contract.
//
// Topics are work queues: each published message is handled by one consumer at
// a time and is redelivered until acknowledged. This contract is deliberately
// not a broadcast bus; fan-out would need its own Limits/Interest stream and a
// separate Broadcast method, which is not part of the contract today.
type Broker interface {
	// Publish enqueues one message on topic. It returns once the broker has
	// durably accepted the message.
	Publish(ctx context.Context, topic Topic, msg Message) error
	// Consume pulls messages for topic until ctx is cancelled or the broker is
	// closed. It returns nil for a normal shutdown (context cancellation or
	// broker close) and an error only for setup failures.
	Consume(ctx context.Context, topic Topic, opts ConsumeOptions, handler Handler) error
	// Close releases the broker's resources. It is idempotent and safe to call
	// while Consume calls are active; those calls exit.
	Close(ctx context.Context) error
}
