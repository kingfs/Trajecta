package opaudit

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/store"
)

// Writer persists one audit record. *store.Store implements it; a
// transaction-scoped Store view satisfies it too, which is how a configuration
// change and its audit row commit together.
type Writer interface {
	InsertOperationAudit(ctx context.Context, record store.OperationAuditRecord) error
}

// Recorder validates and sanitizes an Entry and writes it through a Writer.
type Recorder struct {
	writer  Writer
	now     func() time.Time
	timeout time.Duration
}

// NewRecorder wraps a store writer. A nil writer yields a recorder whose Record
// calls fail; callers should only build one when the store is configured.
func NewRecorder(writer Writer) *Recorder {
	return &Recorder{writer: writer, now: func() time.Time { return time.Now().UTC() }, timeout: 5 * time.Second}
}

// BuildRecord turns an Entry into the store shape: defaults, closed source and
// outcome values, whitelisted change summary, and bounded strings.
func (r *Recorder) BuildRecord(entry Entry) (store.OperationAuditRecord, error) {
	now := time.Now().UTC()
	if r != nil && r.now != nil {
		now = r.now().UTC()
	}
	entry.ID = strings.TrimSpace(entry.ID)
	if entry.ID == "" {
		entry.ID = NewID()
	}
	entry.Action = strings.TrimSpace(entry.Action)
	if entry.Action == "" {
		return store.OperationAuditRecord{}, errors.New("operation audit: action is required")
	}
	if entry.OccurredAt.IsZero() {
		entry.OccurredAt = now
	}
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = now
	}
	source := NormalizeSource(entry.Source)
	outcome := NormalizeOutcome(entry.Outcome)
	errorCode := strings.ToLower(strings.TrimSpace(entry.ErrorCode))
	if outcome == OutcomeSuccess {
		errorCode = ""
	}
	return store.OperationAuditRecord{
		ID:                entry.ID,
		OccurredAt:        entry.OccurredAt.UTC(),
		Source:            source,
		ActorUserID:       entry.ActorUserID,
		ActorUsername:     strings.TrimSpace(entry.ActorUsername),
		ActorRole:         strings.TrimSpace(entry.ActorRole),
		ActorTokenID:      entry.ActorTokenID,
		ActorTokenPrefix:  strings.TrimSpace(entry.ActorTokenPrefix),
		Action:            entry.Action,
		TargetType:        strings.ToLower(strings.TrimSpace(entry.TargetType)),
		TargetID:          strings.TrimSpace(entry.TargetID),
		TargetLabel:       strings.TrimSpace(entry.TargetLabel),
		Outcome:           outcome,
		ErrorCode:         errorCode,
		HTTPMethod:        strings.ToUpper(strings.TrimSpace(entry.HTTPMethod)),
		RoutePattern:      strings.TrimSpace(entry.RoutePattern),
		RequestID:         strings.TrimSpace(entry.RequestID),
		ClientIP:          strings.TrimSpace(entry.ClientIP),
		UserAgent:         strings.TrimSpace(entry.UserAgent),
		ChangeSummaryJSON: ChangeSummaryJSON(entry.ChangeSummary),
		CreatedAt:         entry.CreatedAt.UTC(),
	}, nil
}

// Record writes an audit row with its own bounded context, so a canceled
// request cannot drop the failure evidence it was about to record. It is
// best-effort at the caller: the returned error is for logging or tests.
func (r *Recorder) Record(ctx context.Context, entry Entry) error {
	if r == nil || r.writer == nil {
		return errors.New("operation audit: recorder is not configured")
	}
	record, err := r.BuildRecord(entry)
	if err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	timeout := r.timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	return r.writer.InsertOperationAudit(writeCtx, record)
}

// RecordTo writes through an explicit Writer (typically a transaction-scoped
// store view) using ctx as given, so the audit row joins the caller's
// transaction. A failure is returned to the caller so it can roll the business
// change back instead of committing without evidence.
func (r *Recorder) RecordTo(ctx context.Context, writer Writer, entry Entry) error {
	if writer == nil {
		return errors.New("operation audit: writer is required")
	}
	record, err := r.BuildRecord(entry)
	if err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return writer.InsertOperationAudit(ctx, record)
}

// EntryFromMeta builds a generic Entry from request metadata. It is used by the
// middleware fallback and by handlers that stamp a success row.
func EntryFromMeta(meta Meta, summary map[string]any) Entry {
	return Entry{
		Source:           meta.Source,
		ActorUserID:      meta.ActorUserID,
		ActorUsername:    meta.ActorUsername,
		ActorRole:        meta.ActorRole,
		ActorTokenID:     meta.ActorTokenID,
		ActorTokenPrefix: meta.ActorTokenPrefix,
		Action:           meta.Action,
		TargetType:       meta.TargetType,
		TargetID:         meta.TargetID,
		TargetLabel:      meta.TargetLabel,
		HTTPMethod:       meta.HTTPMethod,
		RoutePattern:     meta.RoutePattern,
		RequestID:        meta.RequestID,
		ClientIP:         meta.ClientIP,
		UserAgent:        meta.UserAgent,
		ChangeSummary:    summary,
	}
}

// RecordSuccessInTx inserts the current request's success audit row in the
// caller's ConfigurationTransaction before commit. The action, target and
// summary come from the request state the middleware and handler populated.
//
// It deliberately does not mark the request handled: the row commits only with
// the transaction, so callers mark the request handled after
// ConfigurationTransaction returns nil. A callback that fails after this insert
// rolls the row back and leaves the request unmarked, so the outer middleware
// records the failure in its own short write.
func RecordSuccessInTx(ctx context.Context, recorder *Recorder, writer Writer) error {
	if recorder == nil || writer == nil {
		return nil
	}
	state := RequestStateFromContext(ctx)
	if state == nil {
		return nil
	}
	meta, summary, handled := state.Snapshot()
	if handled || strings.TrimSpace(meta.Action) == "" {
		return nil
	}
	entry := EntryFromMeta(meta, summary)
	entry.Outcome = OutcomeSuccess
	if err := recorder.RecordTo(ctx, writer, entry); err != nil {
		return fmt.Errorf("operation audit: %w", err)
	}
	return nil
}

// RecordFailure records a best-effort failure/denied row after the response has
// been written. It is used by the middleware when the handler did not record an
// explicit audit row. Errors are logged without request content.
func RecordFailure(ctx context.Context, recorder *Recorder, meta Meta, summary map[string]any, status int) {
	if recorder == nil || strings.TrimSpace(meta.Action) == "" {
		return
	}
	entry := EntryFromMeta(meta, summary)
	entry.Outcome = OutcomeForStatus(status)
	entry.ErrorCode = ErrorCodeForStatus(status)
	if err := recorder.Record(ctx, entry); err != nil {
		slog.Warn("record operation audit failure failed", "action", meta.Action, "status", status)
	}
}
