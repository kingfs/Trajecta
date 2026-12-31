package jobqueue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/kingfs/Trajecta/internal/queue"
	"github.com/kingfs/Trajecta/internal/store"
)

// TraceHandler is the parse side of the task runtime.
type TraceHandler interface {
	HandleTrace(ctx context.Context, traceID string) error
}

// AnalysisHandler is the reanalysis side of the task runtime.
type AnalysisHandler interface {
	HandleJob(ctx context.Context, jobID int64) error
}

// BackfillPlanner is the historical-sweep side of the task runtime.
type BackfillPlanner interface {
	Run(ctx context.Context)
}

// SettingsSource supplies the live queue policy. The runner only reads the
// backfill pacing from it; fresh parses and reanalysis are event-driven.
type SettingsSource interface {
	Get() store.AnalysisQueueSettings
}

// RunnerOptions wires the queue consumers to the task handlers. Every field
// except Broker and Settings is optional so tests can run one lane at a time.
type RunnerOptions struct {
	Broker   queue.Broker
	Parser   TraceHandler
	Planner  BackfillPlanner
	Analysis AnalysisHandler
	Settings SettingsSource
	Logger   *slog.Logger
}

// Runner owns the NATS consumer loops. It never reads tasks from the database:
// the broker delivers a message, the handler resolves the ledger row, and the
// broker acknowledges only after the handler's outcome is known.
type Runner struct {
	broker   queue.Broker
	parser   TraceHandler
	planner  BackfillPlanner
	analysis AnalysisHandler
	settings SettingsSource
	logger   *slog.Logger
}

func NewRunner(opts RunnerOptions) *Runner {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Runner{
		broker:   opts.Broker,
		parser:   opts.Parser,
		planner:  opts.Planner,
		analysis: opts.Analysis,
		settings: opts.Settings,
		logger:   logger,
	}
}

// Run starts the parse and analysis consumers plus the historical backfill
// planner, and blocks until ctx is cancelled or a consumer fails at setup.
//
// Fresh parse, backfill parse and analysis are separate broker streams and
// separate goroutines. A historical sweep therefore cannot occupy the capacity
// that keeps a freshly recorded trace responsive, and analysis is isolated from
// parse entirely.
func (r *Runner) Run(ctx context.Context) error {
	if r == nil || r.broker == nil {
		return errors.New("task queue runner requires a broker")
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		wg     sync.WaitGroup
		errMu  sync.Mutex
		runErr error
	)
	setErr := func(err error) {
		if err == nil {
			return
		}
		errMu.Lock()
		if runErr == nil {
			runErr = err
		}
		errMu.Unlock()
		cancel()
	}

	start := func(name string, fn func(context.Context) error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := fn(runCtx)
			if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
				r.logger.Error("Task queue lane stopped", "lane", name, "error", err)
			}
			setErr(err)
		}()
	}

	if r.planner != nil {
		start("backfill-planner", func(ctx context.Context) error {
			r.planner.Run(ctx)
			return nil
		})
	}
	if r.parser != nil {
		start("parse-fresh", func(ctx context.Context) error {
			return r.consumeParse(ctx, queue.TopicParseFresh, nil)
		})
		start("parse-backfill", func(ctx context.Context) error {
			return r.consumeParse(ctx, queue.TopicParseBackfill, r.backfillBatchPolicy())
		})
	}
	if r.analysis != nil {
		start("analysis", func(ctx context.Context) error {
			return r.consumeAnalysis(ctx)
		})
	}
	wg.Wait()
	errMu.Lock()
	defer errMu.Unlock()
	return runErr
}

func (r *Runner) consumeParse(ctx context.Context, topic queue.Topic, policy func() (int, time.Duration)) error {
	opts := queue.ConsumeOptions{
		Durable:      "parse-workers",
		AckWait:      2 * time.Minute,
		MaxDeliver:   100,
		FetchTimeout: time.Second,
		BatchPolicy:  policy,
	}
	return r.broker.Consume(ctx, topic, opts, func(ctx context.Context, msg queue.Message) error {
		if msg.TraceID == "" {
			return queue.Terminal(errors.New("parse message has no trace id"))
		}
		return r.parser.HandleTrace(ctx, msg.TraceID)
	})
}

func (r *Runner) consumeAnalysis(ctx context.Context) error {
	opts := queue.ConsumeOptions{
		Durable:      "analysis-workers",
		AckWait:      2 * time.Minute,
		MaxDeliver:   10,
		FetchTimeout: time.Second,
	}
	return r.broker.Consume(ctx, queue.TopicAnalysis, opts, func(ctx context.Context, msg queue.Message) error {
		if msg.AnalysisJobID <= 0 {
			return queue.Terminal(fmt.Errorf("analysis message for job %d has no id", msg.AnalysisJobID))
		}
		return r.analysis.HandleJob(ctx, msg.AnalysisJobID)
	})
}

// backfillBatchPolicy paces the historical lane from the same live settings
// the Monitor edits. A paused backfill returns batch 0, which makes the broker
// consumer idle without consuming or acknowledging any message.
func (r *Runner) backfillBatchPolicy() func() (int, time.Duration) {
	return func() (int, time.Duration) {
		if r.settings == nil {
			return 2, 5 * time.Second
		}
		policy := r.settings.Get()
		if !policy.BackfillEnabled {
			return 0, 500 * time.Millisecond
		}
		return policy.BackfillBatchSize, time.Duration(policy.BackfillIntervalMs) * time.Millisecond
	}
}
