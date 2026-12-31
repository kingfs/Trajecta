package queue

import (
	"context"
	"encoding/json"
	"time"
)

// EventTopic names a durable domain event stream. Events are facts that
// happened (a cassette was recorded, a masking audit was produced). Unlike a
// task, an event can have more than one independent consumer group: each group
// receives its own copy and acknowledges it on its own.
//
// Event topics and task topics are disjoint types so a caller cannot publish a
// command to an event stream or subscribe to an event as if it were a work
// queue.
type EventTopic string

const (
	// EventCassetteRecordedFresh is emitted after a new cassette is complete.
	// The fresh parse subscriber consumes it without waiting behind backfill.
	EventCassetteRecordedFresh EventTopic = "cassette.recorded.fresh"
	// EventCassetteRecordedBackfill is the same fact for historical or
	// explicitly re-enqueued cassettes. It has its own consumer and pacing.
	EventCassetteRecordedBackfill EventTopic = "cassette.recorded.backfill"
	// EventMaskAudit carries the credential-masking audit for one trace. Its
	// payload values are sealed with the local key when one is configured.
	EventMaskAudit EventTopic = "mask.audit"
)

// CassetteRecorded is the payload of EventCassetteRecordedFresh and
// EventCassetteRecordedBackfill. The trace id is enough for the consumer to
// resolve the parse job and the cassette through the application database.
type CassetteRecorded struct {
	TraceID string `json:"trace_id"`
	Lane    string `json:"lane,omitempty"`
}

// MaskAuditRecord is one credential replacement carried by EventMaskAudit.
// Original and StandIn carry sealed values when the producing store has a
// local key; Sealed records that so a consumer decrypts exactly once.
type MaskAuditRecord struct {
	EventIndex int       `json:"event_index"`
	Rule       string    `json:"rule"`
	Vendor     string    `json:"vendor"`
	Kind       string    `json:"kind"`
	Confidence string    `json:"confidence"`
	Score      int       `json:"score"`
	Reasons    string    `json:"reasons"`
	Start      int       `json:"start"`
	End        int       `json:"end"`
	Original   string    `json:"original,omitempty"`
	StandIn    string    `json:"stand_in,omitempty"`
	DetectedAt time.Time `json:"detected_at"`
	Sealed     bool      `json:"sealed,omitempty"`
}

// MaskAuditEvent is the payload of EventMaskAudit. It is published after the
// cassette has been indexed so every record has its final trace id.
type MaskAuditEvent struct {
	TraceID string            `json:"trace_id"`
	Records []MaskAuditRecord `json:"records"`
}

// Event is the wire envelope shared by every durable event topic. Kind is the
// event's own type name (for example "cassette.recorded" or "mask.audit"); the
// topic determines the stream, and Payload is the typed body above.
type Event struct {
	ID      string          `json:"id,omitempty"`
	Kind    string          `json:"kind"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// EventHandler processes one event. It follows the same error contract as
// Handler for tasks: nil acknowledges, RetryAfter redelivers after a delay,
// Terminal acknowledges and drops, and any other error redelivers after the
// backend's short default delay. Handlers must be idempotent.
type EventHandler func(ctx context.Context, event Event) error

// EventConsumeOptions configures one durable event subscriber group. Group is
// required: each group is an independent cursor over the topic, so two groups
// both receive every event while workers in one group compete for events.
//
// BatchPolicy lets a consumer pause or pace itself (the backfill parse event
// lane uses this). A non-positive batch pauses for the returned interval.
type EventConsumeOptions struct {
	Group        string
	AckWait      time.Duration
	MaxDeliver   int
	FetchTimeout time.Duration
	BatchPolicy  func() (batch int, interval time.Duration)
}

// EventBus is the durable event contract. It is deliberately separate from
// Broker: a task is addressed to one worker, while an event is a fact that any
// number of independent consumer groups may observe.
type EventBus interface {
	// PublishEvent durably appends one event to a topic and returns once the
	// broker has accepted it.
	PublishEvent(ctx context.Context, topic EventTopic, event Event) error
	// SubscribeEvent consumes a topic as one durable consumer group until the
	// context is cancelled or the backend is closed.
	SubscribeEvent(ctx context.Context, topic EventTopic, opts EventConsumeOptions, handler EventHandler) error
}

// EventTopicForCassetteLane maps the parse lane to the event stream that
// carries the cassette-recorded fact. Unknown lanes fall back to fresh.
func EventTopicForCassetteLane(lane string) EventTopic {
	if lane == "backfill" {
		return EventCassetteRecordedBackfill
	}
	return EventCassetteRecordedFresh
}
