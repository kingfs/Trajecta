// Package factory selects and opens the configured messaging backend.
//
// Serve and the operational CLI share this one switch so a deployment changes
// its backend (NATS embedded, NATS external, or the process-local memory
// backend) without any caller knowing which concrete type it received.
package factory

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/kingfs/Trajecta/internal/config"
	"github.com/kingfs/Trajecta/internal/queue"
	memoryqueue "github.com/kingfs/Trajecta/internal/queue/memory"
	natsqueue "github.com/kingfs/Trajecta/internal/queue/nats"
)

// Options are the resolved deployment values for one backend. They mirror the
// configuration keys rather than a concrete broker type.
type Options struct {
	Backend      string
	Mode         string
	StoreDir     string
	URL          string
	CredsFile    string
	TLSCA        string
	StreamPrefix string
	ServerName   string
	Logger       *slog.Logger
}

// Open opens the backend selected by Options.Backend. An empty backend keeps
// the NATS default, matching config.Config.QueueBackend.
func Open(ctx context.Context, opts Options) (queue.Backend, error) {
	backend := config.NormalizeQueueBackend(opts.Backend)
	if backend == "" {
		backend = config.QueueBackendNATS
	}
	switch backend {
	case config.QueueBackendMemory:
		return memoryqueue.Open(memoryqueue.Options{Logger: opts.Logger})
	case config.QueueBackendNATS:
		return natsqueue.Open(ctx, natsqueue.Options{
			Mode:         opts.Mode,
			StoreDir:     opts.StoreDir,
			URL:          opts.URL,
			CredsFile:    opts.CredsFile,
			TLSCA:        opts.TLSCA,
			StreamPrefix: opts.StreamPrefix,
			ServerName:   opts.ServerName,
			Logger:       opts.Logger,
		})
	default:
		return nil, fmt.Errorf("messaging: backend %q is not supported; use %q or %q", opts.Backend, config.QueueBackendNATS, config.QueueBackendMemory)
	}
}

// FromConfig resolves the options from the loaded configuration. It opens a
// NATS embedded server only for the NATS backend; the memory backend never
// touches the network or the embedded store directory.
func FromConfig(ctx context.Context, cfg *config.Config, logger *slog.Logger, serverName string) (queue.Backend, error) {
	if cfg == nil {
		return nil, fmt.Errorf("messaging: config is required")
	}
	backend := cfg.QueueBackend()
	if backend == config.QueueBackendMemory {
		return Open(ctx, Options{Backend: backend, Logger: logger})
	}
	if cfg.QueueMode() != config.QueueModeEmbedded && cfg.QueueMode() != config.QueueModeExternal {
		return nil, fmt.Errorf("messaging: queue mode %q is not supported", cfg.Queue.Mode)
	}
	if strings.TrimSpace(serverName) == "" {
		serverName = "trajecta-serve"
	}
	return Open(ctx, Options{
		Backend:      backend,
		Mode:         cfg.QueueMode(),
		StoreDir:     cfg.QueueEmbeddedStoreDir(),
		URL:          cfg.Queue.Nats.URL,
		CredsFile:    cfg.Queue.Nats.CredsFile,
		TLSCA:        cfg.Queue.Nats.TLSCA,
		StreamPrefix: cfg.QueueStreamPrefix(),
		ServerName:   serverName,
		Logger:       logger,
	})
}
