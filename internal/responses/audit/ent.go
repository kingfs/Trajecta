package audit

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/kingfs/Trajecta/ent/dao"
	"github.com/kingfs/Trajecta/ent/dao/executionevent"
	"github.com/kingfs/Trajecta/ent/dao/upstreamexchange"
)

type EntAuditor struct {
	client *dao.Client
}

func NewEntAuditor(client *dao.Client) *EntAuditor {
	return &EntAuditor{client: client}
}

func (a *EntAuditor) Accepted(ctx context.Context, entry RequestEntry) (string, error) {
	if a == nil || a.client == nil {
		return "", nil
	}
	id := "reqaudit_" + uuid.NewString()
	createdAt := entry.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now()
	}
	create := a.client.RequestAudit.Create().
		SetID(id).
		SetMethod(entry.Method).
		SetPath(entry.Path).
		SetHeaderJSON(nilToEmptyMap(entry.HeaderJSON)).
		SetBodyPreview(entry.BodyPreview).
		SetBodySha256(entry.BodySha256).
		SetStatus("accepted").
		SetCreatedAt(createdAt)
	if entry.ClientRequestID != "" {
		create.SetClientRequestID(entry.ClientRequestID)
	}
	if err := create.Exec(ctx); err != nil {
		return "", err
	}
	return id, nil
}

func (a *EntAuditor) Completed(ctx context.Context, id string, result Completion) error {
	if a == nil || a.client == nil || id == "" {
		return nil
	}
	tx, err := a.client.Tx(ctx)
	if err != nil {
		return err
	}
	client := tx.Client()
	update := client.RequestAudit.UpdateOneID(id).SetStatus("completed")
	if result.ResponseID != "" {
		update.SetResponseID(result.ResponseID)
	}
	if result.ConversationID != "" {
		update.SetConversationID(result.ConversationID)
	}
	if err := update.Exec(ctx); err != nil {
		return rollback(tx, err)
	}
	if result.ResponseID != "" {
		if _, err := client.UpstreamExchange.Update().
			Where(upstreamexchange.RequestAuditIDEQ(id)).
			SetResponseID(result.ResponseID).
			Save(ctx); err != nil {
			return rollback(tx, err)
		}
		if _, err := client.ExecutionEvent.Update().
			Where(executionevent.RequestAuditIDEQ(id), executionevent.ResponseIDIsNil()).
			SetResponseID(result.ResponseID).
			Save(ctx); err != nil {
			return rollback(tx, err)
		}
	}
	return tx.Commit()
}

func (a *EntAuditor) Rejected(ctx context.Context, id string, failure Failure) error {
	if a == nil || a.client == nil || id == "" {
		return nil
	}
	status := failure.Status
	if status == "" {
		status = "failed"
	}
	update := a.client.RequestAudit.UpdateOneID(id).SetStatus(status)
	if failure.ErrorText != "" {
		update.SetErrorText(failure.ErrorText)
	}
	return update.Exec(ctx)
}

func (a *EntAuditor) RecordUpstreamExchange(ctx context.Context, entry UpstreamExchange) error {
	if a == nil || a.client == nil {
		return nil
	}
	create := a.client.UpstreamExchange.Create().SetID("upex_" + uuid.NewString())
	if entry.ResponseID != "" {
		create.SetResponseID(entry.ResponseID)
	}
	if entry.RequestAuditID != "" {
		create.SetRequestAuditID(entry.RequestAuditID)
	}
	if entry.RequestID != "" {
		create.SetRequestID(entry.RequestID)
	}
	if entry.TraceID != "" {
		create.SetTraceID(entry.TraceID)
	}
	if entry.ExchangeID != "" {
		create.SetExchangeID(entry.ExchangeID)
	}
	if entry.ExchangeKind != "" {
		create.SetExchangeKind(entry.ExchangeKind)
	}
	if entry.ExchangeRole != "" {
		create.SetExchangeRole(entry.ExchangeRole)
	}
	if entry.ParentExchangeID != "" {
		create.SetParentExchangeID(entry.ParentExchangeID)
	}
	if entry.SequenceIndex != 0 {
		create.SetSequenceIndex(entry.SequenceIndex)
	}
	if entry.CassettePath != "" {
		create.SetCassettePath(entry.CassettePath)
	}
	if entry.UpstreamID != "" {
		create.SetUpstreamID(entry.UpstreamID)
	}
	if entry.RouteTarget != "" {
		create.SetRouteTarget(entry.RouteTarget)
	}
	if entry.Model != "" {
		create.SetModel(entry.Model)
	}
	if entry.Endpoint != "" {
		create.SetEndpoint(entry.Endpoint)
	}
	if entry.StatusCode != 0 {
		create.SetStatusCode(entry.StatusCode)
	}
	if !entry.StartedAt.IsZero() {
		create.SetStartedAt(entry.StartedAt)
	}
	if !entry.CompletedAt.IsZero() {
		create.SetCompletedAt(entry.CompletedAt)
	}
	if entry.ErrorText != "" {
		create.SetErrorText(entry.ErrorText)
	}
	return create.Exec(ctx)
}

func (a *EntAuditor) RecordExecutionEvent(ctx context.Context, event ExecutionEvent) error {
	if a == nil || a.client == nil {
		return nil
	}
	return createExecutionEvent(ctx, a.client, event)
}

func createExecutionEvent(ctx context.Context, client *dao.Client, event ExecutionEvent) error {
	occurredAt := event.OccurredAt
	if occurredAt.IsZero() {
		occurredAt = time.Now()
	}
	requestAuditID := event.RequestAuditID
	if requestAuditID == "" {
		if id, ok := RequestAuditIDFromContext(ctx); ok {
			requestAuditID = id
		}
	}
	create := client.ExecutionEvent.Create().
		SetID(newExecutionEventID()).
		SetEventType(event.EventType).
		SetDetailsJSON(nilToEmptyMap(event.DetailsJSON)).
		SetOccurredAt(occurredAt)
	if event.ResponseID != "" {
		create.SetResponseID(event.ResponseID)
	}
	if requestAuditID != "" {
		create.SetRequestAuditID(requestAuditID)
	}
	if event.ConversationID != "" {
		create.SetConversationID(event.ConversationID)
	}
	if event.Phase != "" {
		create.SetPhase(event.Phase)
	}
	if event.Status != "" {
		create.SetStatus(event.Status)
	}
	if event.Message != "" {
		create.SetMessage(event.Message)
	}
	return create.Exec(ctx)
}

func (a *EntAuditor) RecordToolCallAudit(ctx context.Context, entry ToolCallAudit) (string, error) {
	if a == nil || a.client == nil {
		return "", nil
	}
	return createToolCallAudit(ctx, a.client, entry)
}

func createToolCallAudit(ctx context.Context, client *dao.Client, entry ToolCallAudit) (string, error) {
	id := entry.ID
	if id == "" {
		id = newToolCallAuditID()
	}
	createdAt := entry.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now()
	}
	requestAuditID := entry.RequestAuditID
	if requestAuditID == "" {
		if id, ok := RequestAuditIDFromContext(ctx); ok {
			requestAuditID = id
		}
	}
	create := client.ToolCallAudit.Create().
		SetID(id).
		SetCallID(entry.CallID).
		SetToolType(entry.ToolType).
		SetInputJSON(nilToEmptyMap(entry.InputJSON)).
		SetOutputJSON(nilToEmptyMap(entry.OutputJSON)).
		SetMetadataJSON(nilToEmptyMap(entry.MetadataJSON)).
		SetCreatedAt(createdAt)
	if entry.ResponseID != "" {
		create.SetResponseID(entry.ResponseID)
	}
	if requestAuditID != "" {
		create.SetRequestAuditID(requestAuditID)
	}
	if entry.ConversationID != "" {
		create.SetConversationID(entry.ConversationID)
	}
	if entry.ToolName != "" {
		create.SetToolName(entry.ToolName)
	}
	if entry.Executor != "" {
		create.SetExecutor(entry.Executor)
	}
	if entry.Status != "" {
		create.SetStatus(entry.Status)
	}
	if entry.Phase != "" {
		create.SetPhase(entry.Phase)
	}
	if entry.ErrorText != "" {
		create.SetErrorText(entry.ErrorText)
	}
	if !entry.StartedAt.IsZero() {
		create.SetStartedAt(entry.StartedAt)
	}
	if !entry.CompletedAt.IsZero() {
		create.SetCompletedAt(entry.CompletedAt)
	}
	if err := create.Exec(ctx); err != nil {
		return "", err
	}
	return id, nil
}

// RecordExecutionEvents writes execution events and tool call audits for one
// response in a single transaction. The local Responses runtime buffers both
// kinds at the request boundary (or at a small threshold) and calls this method
// with the ordered slices; ordering within each table and every field, id and
// request audit id are identical to the per-row writers above. The transaction
// rolls back everything on any error, which is what lets the batch wrapper retry
// without partial rows.
func (a *EntAuditor) RecordExecutionEvents(ctx context.Context, events []ExecutionEvent, toolCalls []ToolCallAudit) error {
	if a == nil || a.client == nil || (len(events) == 0 && len(toolCalls) == 0) {
		return nil
	}
	tx, err := a.client.Tx(ctx)
	if err != nil {
		return err
	}
	client := tx.Client()
	for _, event := range events {
		if err := createExecutionEvent(ctx, client, event); err != nil {
			return rollback(tx, err)
		}
	}
	for _, entry := range toolCalls {
		if _, err := createToolCallAudit(ctx, client, entry); err != nil {
			return rollback(tx, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return nil
}

func newExecutionEventID() string {
	return "exev_" + uuid.NewString()
}

func newToolCallAuditID() string {
	return "tcaud_" + uuid.NewString()
}

func nilToEmptyMap(values map[string]any) map[string]any {
	if values == nil {
		return map[string]any{}
	}
	return values
}

func rollback(tx *dao.Tx, err error) error {
	if tx == nil {
		return err
	}
	if rollbackErr := tx.Rollback(); rollbackErr != nil {
		return rollbackErr
	}
	return err
}
