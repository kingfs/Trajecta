package recorder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/queue"
	"github.com/kingfs/Trajecta/internal/store"
)

const (
	// MaskAuditConsumerGroup is the durable consumer group that turns mask.audit
	// events into credential_mask_audits rows. Replicas that run the writer join
	// this group and compete for events.
	MaskAuditConsumerGroup = "mask-audit-writers"

	// maskAuditEventKind is the Event.Kind carried by EventMaskAudit events and
	// maskAuditEventIDPrefix namespaces their stable per-trace event id.
	maskAuditEventKind     = "mask.audit"
	maskAuditEventIDPrefix = "mask.audit:"

	// Consumer defaults mirror the queue backend defaults: a slow database write
	// may take a while, so redelivery waits two minutes, and a permanently bad
	// payload is abandoned after ten attempts instead of looping forever.
	maskAuditAckWait      = 2 * time.Minute
	maskAuditMaxDeliver   = 10
	maskAuditFetchTimeout = time.Second

	// maskAuditPublishTimeout bounds how long a finalize worker waits on the
	// broker before falling back to the in-process audit queue. A publish that
	// times out after the broker accepted it can only cause an idempotent upsert,
	// never a lost row.
	maskAuditPublishTimeout = 10 * time.Second
)

// SetEventBus wires the optional durable event bus. With a bus configured,
// finalising a recording that masked a credential publishes a mask.audit event;
// the audit's durable pending rows were already committed with the trace index,
// and the consumer settles them through the same idempotent write path as the
// pending worker.
//
// Passing nil restores the in-process audit queue path. It is safe to call while
// recordings are being finalised: the field is read per exchange.
func (r *Recorder) SetEventBus(bus queue.EventBus) {
	if r == nil {
		return
	}
	r.eventBusMu.Lock()
	r.eventBus = bus
	r.eventBusMu.Unlock()
}

func (r *Recorder) getEventBus() queue.EventBus {
	if r == nil {
		return nil
	}
	r.eventBusMu.RLock()
	bus := r.eventBus
	r.eventBusMu.RUnlock()
	return bus
}

// publishMaskAuditEvent builds and publishes one EventMaskAudit event for a
// trace. Original and StandIn are sealed with the store's local secret box when
// secret storage is encrypted ("encrypted-local"); Sealed records which form the
// consumer receives. Metadata stays in the clear so the event can be inspected
// and filtered without decrypting it.
func (r *Recorder) publishMaskAuditEvent(bus queue.EventBus, traceID string, records []store.CredentialMaskAuditRecord) error {
	if r == nil || r.store == nil {
		return errors.New("recorder: publishing a mask.audit event requires a store to seal values")
	}
	if bus == nil {
		return errors.New("recorder: no event bus configured")
	}
	sealed := r.store.SecretStorageMode() == "encrypted-local"
	eventRecords := make([]queue.MaskAuditRecord, 0, len(records))
	for _, record := range records {
		original, err := r.store.TransferEncryptSecretString(record.Original)
		if err != nil {
			return fmt.Errorf("seal masked credential: %w", err)
		}
		standIn, err := r.store.TransferEncryptSecretString(record.StandIn)
		if err != nil {
			return fmt.Errorf("seal credential stand-in: %w", err)
		}
		eventRecords = append(eventRecords, queue.MaskAuditRecord{
			EventIndex: record.EventIndex,
			Rule:       record.Rule,
			Vendor:     record.Vendor,
			Kind:       record.Kind,
			Confidence: record.Confidence,
			Score:      record.Score,
			Reasons:    record.Reasons,
			Start:      record.Start,
			End:        record.End,
			Original:   original,
			StandIn:    standIn,
			DetectedAt: record.DetectedAt,
			Sealed:     sealed,
		})
	}
	payload, err := json.Marshal(queue.MaskAuditEvent{TraceID: traceID, Records: eventRecords})
	if err != nil {
		return fmt.Errorf("encode mask.audit event: %w", err)
	}
	event := queue.Event{
		ID:      maskAuditEventIDPrefix + traceID,
		Kind:    maskAuditEventKind,
		Payload: payload,
	}
	ctx, cancel := context.WithTimeout(context.Background(), maskAuditPublishTimeout)
	defer cancel()
	if err := bus.PublishEvent(ctx, queue.EventMaskAudit, event); err != nil {
		return fmt.Errorf("publish mask.audit event: %w", err)
	}
	return nil
}

// ConsumeMaskAuditEvents subscribes the mask-audit-writers group to the
// mask.audit event stream and applies every event through HandleMaskAuditEvent.
// It blocks until ctx is cancelled or the subscription fails, matching
// queue.EventBus.SubscribeEvent.
//
// Without an event bus configured it is a no-op: producers then keep using the
// in-process audit queue, so there is nothing to consume.
func (r *Recorder) ConsumeMaskAuditEvents(ctx context.Context, logger *slog.Logger) error {
	if r == nil {
		return nil
	}
	bus := r.getEventBus()
	if bus == nil {
		return nil
	}
	if logger == nil {
		logger = slog.Default()
	}
	opts := queue.EventConsumeOptions{
		Group:        MaskAuditConsumerGroup,
		AckWait:      maskAuditAckWait,
		MaxDeliver:   maskAuditMaxDeliver,
		FetchTimeout: maskAuditFetchTimeout,
	}
	handler := func(ctx context.Context, event queue.Event) error {
		err := r.HandleMaskAuditEvent(ctx, event)
		switch {
		case err == nil:
		case queue.IsTerminal(err):
			logger.Error("Mask audit event rejected", "event_id", event.ID, "error", err)
		default:
			logger.Warn("Mask audit event failed, waiting for redelivery", "event_id", event.ID, "error", err)
		}
		return err
	}
	logger.Info("Mask audit event consumer started",
		"topic", string(queue.EventMaskAudit), "group", MaskAuditConsumerGroup)
	err := bus.SubscribeEvent(ctx, queue.EventMaskAudit, opts, handler)
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		logger.Error("Mask audit event consumer stopped", "error", err)
	}
	return err
}

// HandleMaskAuditEvent consumes one mask.audit event: it decodes the payload,
// opens Sealed values with the local key, and settles the trace's durable
// pending rows into credential_mask_audits together with their system-event
// notifications in one transaction.
//
// It is idempotent: the pending row is deleted in the same transaction as the
// final upsert, so a duplicate delivery whose pending row is already gone and
// whose final row exists is skipped without touching the notification count. A
// historical event with no pending row still writes its missing final row. A
// malformed or
// misrouted event returns a queue.TerminalError so the consumer acknowledges
// and drops it instead of retrying forever; a decryption or database failure
// returns a normal error so the backend redelivers the event.
func (r *Recorder) HandleMaskAuditEvent(ctx context.Context, event queue.Event) error {
	if r == nil || r.store == nil {
		return errors.New("recorder: mask audit event handler requires a store")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if event.Kind != "" && event.Kind != maskAuditEventKind {
		return queue.Terminal(fmt.Errorf("unexpected mask.audit event kind %q", event.Kind))
	}
	if len(event.Payload) == 0 {
		return queue.Terminal(errors.New("mask.audit event has no payload"))
	}
	var payload queue.MaskAuditEvent
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return queue.Terminal(fmt.Errorf("decode mask.audit event: %w", err))
	}
	traceID := strings.TrimSpace(payload.TraceID)
	if traceID == "" {
		return queue.Terminal(errors.New("mask.audit event has no trace id"))
	}
	if len(payload.Records) == 0 {
		return nil
	}
	records := make([]store.CredentialMaskAuditRecord, 0, len(payload.Records))
	for _, record := range payload.Records {
		original := record.Original
		standIn := record.StandIn
		if record.Sealed {
			var err error
			original, err = r.store.TransferDecryptSecretString(record.Original)
			if err != nil {
				return fmt.Errorf("unseal masked credential for trace %s: %w", traceID, err)
			}
			standIn, err = r.store.TransferDecryptSecretString(record.StandIn)
			if err != nil {
				return fmt.Errorf("unseal credential stand-in for trace %s: %w", traceID, err)
			}
		}
		records = append(records, store.CredentialMaskAuditRecord{
			TraceID:    traceID,
			EventIndex: record.EventIndex,
			Rule:       record.Rule,
			Vendor:     record.Vendor,
			Kind:       record.Kind,
			Confidence: record.Confidence,
			Score:      record.Score,
			Reasons:    record.Reasons,
			Start:      record.Start,
			End:        record.End,
			Original:   original,
			StandIn:    standIn,
			DetectedAt: record.DetectedAt,
		})
	}
	if _, err := r.store.ApplyCredentialMaskAuditRecords(records); err != nil {
		return fmt.Errorf("write mask audit rows for trace %s: %w", traceID, err)
	}
	return nil
}
