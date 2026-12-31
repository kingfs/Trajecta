package memory

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/kingfs/Trajecta/internal/queue"
)

// Stats reports a point-in-time snapshot of the in-memory work queues. The
// built-in topics are always listed (with zeroes when unused) followed by any
// additional task topics in sorted order. Stream and Subject are synthetic
// labels for the Monitor view ("memory_<topic>" and "memory.<topic>").
//
// A closed broker reports Connected false, an Error on every topic, and
// ErrClosed, matching the NATS backend's disconnected behaviour.
func (b *Broker) Stats(ctx context.Context) (queue.BrokerStats, error) {
	if b == nil {
		return queue.BrokerStats{}, errors.New("queue/memory: broker is nil")
	}
	if err := ctx.Err(); err != nil {
		return queue.BrokerStats{}, err
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	connected := !b.closed.Load()
	taskTopics, eventTopics := b.statsTopicsLocked()
	stats := queue.BrokerStats{
		Connected: connected,
		Topics:    make([]queue.TopicStats, 0, len(taskTopics)+len(eventTopics)),
	}
	for _, topic := range taskTopics {
		item := queue.TopicStats{
			Topic:   string(topic),
			Stream:  "memory_" + sanitizeTopic(topic),
			Subject: "memory." + string(topic),
		}
		if !connected {
			item.Error = "queue broker is closed"
			stats.Topics = append(stats.Topics, item)
			continue
		}
		t := b.tasks[topic]
		if t != nil {
			q := t.q
			item.Messages = uint64(len(q.ready) + len(q.delayed) + len(q.inflight))
			item.Bytes = q.bytesLocked()
			item.Consumers = len(q.consumers)
			if len(q.order) > 0 {
				item.Consumer = q.order[0]
			}
			if len(q.consumers) > 0 {
				// Pending is the consumer's not-yet-delivered count; with no
				// consumer attached there is nothing to report as pending,
				// matching JetStream's consumer statistics.
				item.Pending = uint64(len(q.ready) + len(q.delayed))
			}
			item.AckPending = len(q.inflight)
			for inflight := range q.inflight {
				if inflight.deliveries > 1 {
					item.Redelivered++
				}
			}
		}
		stats.Topics = append(stats.Topics, item)
	}
	for _, topic := range eventTopics {
		item := queue.TopicStats{
			Topic:   string(topic),
			Stream:  "memory_event_" + sanitizeTopic(queue.Topic(topic)),
			Subject: "memory.event." + string(topic),
		}
		if !connected {
			item.Error = "queue broker is closed"
			stats.Topics = append(stats.Topics, item)
			continue
		}
		et := b.events[topic]
		if et != nil {
			item.Consumers = len(et.groups)
			if len(et.order) > 0 {
				item.Consumer = et.order[0]
			}
			for _, name := range et.order {
				group := et.groups[name]
				if group == nil {
					continue
				}
				q := group.q
				item.Messages += uint64(len(q.ready) + len(q.delayed) + len(q.inflight))
				item.Bytes += q.bytesLocked()
				item.Pending += uint64(len(q.ready) + len(q.delayed))
				item.AckPending += len(q.inflight)
				for inflight := range q.inflight {
					if inflight.deliveries > 1 {
						item.Redelivered++
					}
				}
			}
		}
		stats.Topics = append(stats.Topics, item)
	}
	if !connected {
		return stats, ErrClosed
	}
	return stats, nil
}

// statsTopicsLocked returns the built-in task topics, any other task topics
// seen on this broker, the built-in event topics, and any other event topics
// seen on this broker. The task list comes first, each group sorted for a
// stable result. Event Messages are summed across consumer groups because every
// group owns an independent in-memory copy.
func (b *Broker) statsTopicsLocked() ([]queue.Topic, []queue.EventTopic) {
	topics := make([]queue.Topic, 0, len(knownTaskTopics)+len(b.tasks))
	seen := make(map[queue.Topic]struct{}, len(knownTaskTopics)+len(b.tasks))
	for _, topic := range knownTaskTopics {
		if _, ok := seen[topic]; ok {
			continue
		}
		seen[topic] = struct{}{}
		topics = append(topics, topic)
	}
	extras := make([]queue.Topic, 0, len(b.tasks))
	for topic := range b.tasks {
		if _, ok := seen[topic]; ok {
			continue
		}
		extras = append(extras, topic)
	}
	sort.Slice(extras, func(i, j int) bool { return extras[i] < extras[j] })
	events := make([]queue.EventTopic, 0, len(knownEventTopics)+len(b.events))
	seenEvents := make(map[queue.EventTopic]struct{}, len(knownEventTopics)+len(b.events))
	for _, topic := range knownEventTopics {
		if _, ok := seenEvents[topic]; ok {
			continue
		}
		seenEvents[topic] = struct{}{}
		events = append(events, topic)
	}
	eventExtras := make([]queue.EventTopic, 0, len(b.events))
	for topic := range b.events {
		if _, ok := seenEvents[topic]; ok {
			continue
		}
		eventExtras = append(eventExtras, topic)
	}
	sort.Slice(eventExtras, func(i, j int) bool { return eventExtras[i] < eventExtras[j] })
	return append(topics, extras...), append(events, eventExtras...)
}

func sanitizeTopic(topic queue.Topic) string {
	var out strings.Builder
	for _, r := range string(topic) {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
			out.WriteRune(r)
		default:
			out.WriteByte('_')
		}
	}
	return out.String()
}
