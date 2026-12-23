package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// OperationAuditLog is one append-only evidence row for a management operation:
// who did what to which target, through which management entry point, and
// whether it succeeded, failed validation/authorization or was denied.
//
// It is deliberately separate from system_events (a notification inbox that
// upserts by fingerprint and lets readers resolve/ignore rows) and from the
// LLM traffic audit tables (request_audits, execution_events,
// credential_mask_audits, trace_findings). Nothing in the normal management
// surface updates or deletes a row; cleanup, if ever added, is an explicit
// operator command.
//
// Fields are restricted to safe identifiers and summaries. Passwords, hashes,
// full tokens, API keys, credentials, request/response bodies and arbitrary
// error text are never stored here.
type OperationAuditLog struct {
	ent.Schema
}

func (OperationAuditLog) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "operation_audit_logs"}}
}

func (OperationAuditLog) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").NotEmpty().Immutable(),
		field.Time("occurred_at"),
		// monitor | cli | mcp | system
		field.String("source").Default(""),
		field.Int("actor_user_id").Default(0),
		field.String("actor_username").Default(""),
		field.String("actor_role").Default(""),
		field.Int("actor_token_id").Default(0),
		// Only a display prefix is ever kept, never the full token or its hash.
		field.String("actor_token_prefix").Default(""),
		field.String("action").NotEmpty(),
		field.String("target_type").Default(""),
		field.String("target_id").Default(""),
		field.String("target_label").Default(""),
		// success | failure | denied
		field.String("outcome").NotEmpty(),
		// Stable, safe code (for example forbidden, validation_failed,
		// user_exists). Never a raw error message or response body.
		field.String("error_code").Default(""),
		field.String("http_method").Default(""),
		// Registered route pattern or normalized Monitor route, never the raw
		// path or query string (ids live in target_id; query may carry secrets).
		field.String("route_pattern").Default(""),
		field.String("request_id").Default(""),
		field.String("client_ip").Default(""),
		field.String("user_agent").Default(""),
		// JSON object holding only whitelisted, safe before/after field
		// differences; defaults to an empty object.
		field.String("change_summary_json").Default("{}"),
		field.Time("created_at").Default(time.Now).Immutable(),
	}
}

func (OperationAuditLog) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("occurred_at", "id"),
		index.Fields("actor_username", "occurred_at"),
		index.Fields("action", "occurred_at"),
		index.Fields("target_type", "target_id", "occurred_at"),
		index.Fields("outcome", "occurred_at"),
		index.Fields("source", "occurred_at"),
	}
}
