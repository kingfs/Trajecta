package memory

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kingfs/Trajecta/internal/queue"
)

func TestStatsTracksDepthConsumersAndInFlight(t *testing.T) {
	b := openTestBroker(t, Options{})
	ctx := context.Background()

	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "m-1", Kind: "reanalyze", Payload: []byte(`{"n":1}`)})
	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "m-2", Kind: "reanalyze", Payload: []byte(`{"n":2}`)})
	mustPublish(t, b, queue.Topic("z.topic"), queue.Message{ID: "z-1", Kind: "custom"})
	mustPublish(t, b, queue.Topic("a.topic"), queue.Message{ID: "a-1", Kind: "custom"})

	stats, err := b.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if !stats.Connected {
		t.Fatal("Stats().Connected = false, want true")
	}
	wantOrder := []string{
		"analysis", "a.topic", "z.topic",
		string(queue.EventCassetteRecordedFresh),
		string(queue.EventCassetteRecordedBackfill),
		string(queue.EventMaskAudit),
	}
	if len(stats.Topics) != len(wantOrder) {
		t.Fatalf("Stats().Topics = %+v, want %d entries", stats.Topics, len(wantOrder))
	}
	for i, want := range wantOrder {
		if stats.Topics[i].Topic != want {
			t.Fatalf("Stats().Topics[%d] = %q, want %q (known topic first, then sorted)", i, stats.Topics[i].Topic, want)
		}
	}
	analysis := topicStatsFor(t, stats, string(queue.TopicAnalysis))
	if analysis.Messages != 2 || analysis.Bytes == 0 {
		t.Fatalf("analysis stats = %+v, want two stored messages with bytes", analysis)
	}
	if analysis.Consumers != 0 || analysis.Consumer != "" || analysis.Pending != 0 || analysis.AckPending != 0 || analysis.Redelivered != 0 {
		t.Fatalf("analysis stats before consumer = %+v, want zero consumer counters", analysis)
	}
	if custom := topicStatsFor(t, stats, "a.topic"); custom.Messages != 1 || custom.Stream != "memory_a_topic" || custom.Subject != "memory.a.topic" {
		t.Fatalf("custom topic stats = %+v", custom)
	}

	started := make(chan struct{}, 2)
	release := make(chan struct{})
	handle := runTaskConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{Durable: "stats-workers"}, func(ctx context.Context, _ queue.Message) error {
		started <- struct{}{}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	waitForTaskConsumers(t, b, queue.TopicAnalysis, 1)
	awaitValue(t, started, 2*time.Second, "first analysis message in flight")

	stats, err = b.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats() while in flight: %v", err)
	}
	analysis = topicStatsFor(t, stats, string(queue.TopicAnalysis))
	if analysis.Messages != 2 || analysis.AckPending != 1 || analysis.Pending != 1 ||
		analysis.Consumers != 1 || analysis.Consumer != "stats-workers" || analysis.Redelivered != 0 || analysis.Error != "" {
		t.Fatalf("analysis stats while one message is in flight and one is pending = %+v", analysis)
	}

	close(release)
	waitFor(t, 2*time.Second, "messages to be acknowledged", func() bool {
		s := analysisStats(t, b)
		return s.Messages == 0 && s.AckPending == 0 && s.Pending == 0
	})
	analysis = analysisStats(t, b)
	if analysis.Consumers != 1 || analysis.Consumer != "stats-workers" {
		t.Fatalf("analysis consumer stats after drain = %+v, want worker still attached", analysis)
	}

	handle.cancel()
	handle.await(t, "stats task consumer")
	waitFor(t, 2*time.Second, "consumer detached", func() bool {
		s := analysisStats(t, b)
		return s.Consumers == 0 && s.Consumer == ""
	})
}

func TestStatsReportsRedelivered(t *testing.T) {
	b := openTestBroker(t, Options{RetryDelay: 5 * time.Millisecond})
	var attempts atomic.Int32
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	handle := runTaskConsumer(t, b, queue.TopicAnalysis, queue.ConsumeOptions{Durable: "redelivered"}, func(ctx context.Context, _ queue.Message) error {
		if attempts.Add(1) == 1 {
			return queue.RetryAfter(errors.New("retry me"), 20*time.Millisecond)
		}
		started <- struct{}{}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	waitForTaskConsumers(t, b, queue.TopicAnalysis, 1)
	mustPublish(t, b, queue.TopicAnalysis, queue.Message{ID: "m-1", Kind: "reanalyze"})
	awaitValue(t, started, 2*time.Second, "redelivered message in flight")

	stats := analysisStats(t, b)
	if stats.Messages != 1 || stats.AckPending != 1 || stats.Redelivered != 1 || stats.Pending != 0 ||
		stats.Consumers != 1 || stats.Consumer != "redelivered" {
		t.Fatalf("stats while a redelivered message is in flight = %+v", stats)
	}

	close(release)
	waitFor(t, 2*time.Second, "redelivered message to be acknowledged", func() bool {
		s := analysisStats(t, b)
		return s.Messages == 0 && s.AckPending == 0 && s.Redelivered == 0
	})
	handle.cancel()
	handle.await(t, "stats task consumer")
}

func TestStatsErrors(t *testing.T) {
	var nilBroker *Broker
	if _, err := nilBroker.Stats(context.Background()); err == nil {
		t.Fatal("Stats() on a nil broker succeeded, want error")
	}

	b := openTestBroker(t, Options{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.Stats(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Stats() with cancelled context error = %v, want context.Canceled", err)
	}
}
