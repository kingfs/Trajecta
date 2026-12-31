package natsqueue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/kingfs/Trajecta/internal/queue"
)

// consumeLoop runs the pull loop shared by task queues and event streams. It
// applies the same BatchPolicy pacing, FetchTimeout handling and prompt
// cancellation/Close behaviour for both. handle is expected to apply one
// delivery's ack/nak semantics through finishDelivery.
func (b *Broker) consumeLoop(
	ctx context.Context,
	logger *slog.Logger,
	consumer jetstream.Consumer,
	fetchTimeout time.Duration,
	batchPolicy func() (batch int, interval time.Duration),
	handle func(ctx context.Context, logger *slog.Logger, jm jetstream.Msg),
) error {
	for {
		if b.stopping(ctx) {
			return nil
		}
		batch, interval := batchPolicy()
		if batch <= 0 {
			// The lane is paused. Wait (an interval of zero falls back to a
			// conservative poll) and re-read the policy.
			pause := interval
			if pause <= 0 {
				pause = defaultPauseInterval
			}
			if !sleepContext(ctx, pause) {
				return nil
			}
			continue
		}

		fetched, err := consumer.Fetch(batch, jetstream.FetchMaxWait(fetchTimeout))
		if err != nil {
			if b.stopping(ctx) || isNormalExitError(err) {
				return nil
			}
			logger.Warn("queue: fetch failed; retrying", "error", err)
			if !sleepContext(ctx, fetchFailureBackoff) {
				return nil
			}
			continue
		}

		// Fetch returns immediately with a channel that closes when the batch
		// is complete or the pull timeout elapses. Selecting on ctx.Done as
		// well makes cancellation and Close prompt even with a long
		// FetchTimeout; any message not yet handed to the handler stays
		// unacknowledged and is redelivered.
		messages := fetched.Messages()
	consumeBatch:
		for {
			select {
			case <-ctx.Done():
				break consumeBatch
			case jm, ok := <-messages:
				if !ok {
					break consumeBatch
				}
				handle(ctx, logger, jm)
				if ctx.Err() != nil {
					break consumeBatch
				}
			}
		}
		if b.stopping(ctx) {
			return nil
		}
		if fetchErr := fetched.Error(); fetchErr != nil {
			if isNormalExitError(fetchErr) {
				return nil
			}
			logger.Warn("queue: fetch batch failed; retrying", "error", fetchErr)
			if !sleepContext(ctx, fetchFailureBackoff) {
				return nil
			}
			continue
		}
		if interval > 0 {
			if !sleepContext(ctx, interval) {
				return nil
			}
		}
	}
}

// finishDelivery applies the shared handler error contract to one delivery.
// noun names the delivery in logs ("message" for tasks, "event" for event
// streams) so operators can tell the two lanes apart while the semantics stay
// identical.
func finishDelivery(ctx context.Context, logger *slog.Logger, jm jetstream.Msg, fields []any, noun string, err error, panicValue any, stack []byte) {
	if panicValue != nil {
		logger.Error("queue: handler panicked; redelivering "+noun,
			append(fields, "panic", fmt.Sprint(panicValue), "stack", string(stack))...)
		nakWithDelay(logger, jm, defaultRetryDelay)
		return
	}
	if err == nil {
		ack(logger, jm)
		return
	}
	if ctx.Err() != nil {
		// The worker or broker is stopping. Never acknowledge an interrupted
		// handler; hand the delivery back so another attempt can finish it.
		nak(logger, jm)
		return
	}
	if delay, ok := queue.RetryDelay(err); ok {
		nakWithDelay(logger, jm, delay)
		return
	}
	if queue.IsTerminal(err) {
		logger.Error("queue: terminal handler error; dropping "+noun,
			append(fields, "error", err)...)
		ack(logger, jm)
		return
	}
	if errors.Is(err, context.Canceled) {
		// The handler reported cancellation while the consumer is still
		// running; do not acknowledge, let it be retried.
		nak(logger, jm)
		return
	}
	logger.Warn("queue: handler failed; redelivering "+noun,
		append(fields, "error", err)...)
	nakWithDelay(logger, jm, defaultRetryDelay)
}

// invokeHandler calls handler and converts a panic into an ordinary retry so
// one bad delivery cannot crash the consumer loop.
func invokeHandler[T any](ctx context.Context, handler func(context.Context, T) error, arg T) (panicValue any, stack []byte, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			panicValue = recovered
			stack = debug.Stack()
		}
	}()
	err = handler(ctx, arg)
	return
}
