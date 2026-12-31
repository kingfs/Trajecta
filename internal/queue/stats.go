package queue

import "context"

// BrokerStats is a point-in-time snapshot of a broker's work queues. It is
// meant for read-only operator views: the Monitor merges it with the
// deployment-level transport configuration it already knows.
type BrokerStats struct {
	// Connected is false when the broker is closed or its connection is down.
	Connected bool
	// Topics holds one entry per known work queue, in a stable order.
	Topics []TopicStats
}

// TopicStats is the live state of one work queue.
type TopicStats struct {
	Topic   string
	Stream  string
	Subject string
	// Messages and Bytes are the stream's stored state.
	Messages uint64
	Bytes    uint64
	// Consumers is the number of consumers attached to the stream.
	Consumers int
	// Consumer is the first durable consumer name, when a worker is attached.
	Consumer string
	// Pending is the consumer's not-yet-delivered count.
	Pending uint64
	// AckPending is delivered but not acknowledged; Redelivered is the subset
	// that was redelivered and is still unacknowledged.
	AckPending  int
	Redelivered int
	// Error describes a per-topic read failure; the other topics still report.
	Error string
}

// StatsProvider is implemented by brokers that can report live queue state.
// It is separate from Broker so a test or alternate backend can support
// publishing/consuming without claiming to expose statistics.
type StatsProvider interface {
	Stats(ctx context.Context) (BrokerStats, error)
}
