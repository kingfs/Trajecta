package factory

import (
	"context"
	"errors"
	"testing"

	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/queue"
)

func TestFromConfigOpensMemoryWithoutNATS(t *testing.T) {
	cfg := &config.Config{Queue: config.QueueConfig{Backend: config.QueueBackendMemory}}
	backend, err := FromConfig(context.Background(), cfg, nil, "test")
	if err != nil {
		t.Fatalf("FromConfig() error = %v", err)
	}
	defer func() {
		if err := backend.Close(context.Background()); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	}()
	if _, ok := backend.(queue.StatsProvider); !ok {
		t.Fatal("memory backend does not expose StatsProvider")
	}
}

func TestOpenRejectsUnknownBackend(t *testing.T) {
	_, err := Open(context.Background(), Options{Backend: "kafka"})
	if err == nil {
		t.Fatal("Open() error = nil, want unsupported backend")
	}
	if errors.Is(err, context.Canceled) {
		t.Fatalf("Open() error = %v", err)
	}
}
