// Package opaudit implements the management-operation audit log introduced by
// issue #120 phase 1: an append-only record of who performed which sensitive
// management action, through which entry point, on which target, and whether it
// succeeded, failed validation or was denied.
//
// The package owns the safe record shape, the whitelisted change summaries, the
// request-scoped actor/target state that the Monitor middleware and handlers
// share, the auth-store adapter, and the admin query DTO. It never records
// passwords, password hashes, complete tokens, API keys, credentials, request or
// response bodies, raw request paths/queries or arbitrary error text; the
// normalized route pattern and bounded, URL-decoded target identifiers are the
// only path-derived fields it stores.
package opaudit

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// Sources identify the management entry point.
	SourceMonitor = "monitor"
	SourceCLI     = "cli"
	SourceMCP     = "mcp"
	SourceSystem  = "system"

	// Outcomes are the closed set stored in operation_audit_logs.outcome.
	OutcomeSuccess = "success"
	OutcomeFailure = "failure"
	OutcomeDenied  = "denied"
)

// Stable action names shared by the Monitor, CLI and MCP entry points. One
// operation keeps one action name no matter which surface executed it, so a
// query does not have to merge separately named rows for the same change.
const (
	ActionSecretMappingDelete       = "secret_mapping.delete"
	ActionSecretMappingPrune        = "secret_mapping.prune"
	ActionSecretMappingCompact      = "secret_mapping.compact"
	ActionSecretSuppressionCreate   = "secret_suppression.create"
	ActionSecretSuppressionDelete   = "secret_suppression.delete"
	ActionProjectAliasSave          = "project_alias.save"
	ActionProjectAliasDelete        = "project_alias.delete"
	ActionResourcesBackfill         = "resources.backfill"
	ActionProjectsBackfill          = "projects.backfill"
	ActionAnalysisBatchReanalyze    = "analysis.batch_reanalyze"
	ActionTraceReanalyze            = "trace.reanalyze"
	ActionTraceReparse              = "trace.reparse"
	ActionTraceRepairUsage          = "trace.repair_usage"
	ActionTraceScan                 = "trace.scan"
	ActionSessionReanalyze          = "session.reanalyze"
	ActionSessionAnalyze            = "session.analyze"
	ActionAnalysisRefresh           = "analysis.refresh"
	ActionAnalysisRegroupFindings   = "analysis.regroup_findings"
	ActionAnalysisBackfillExchanges = "analysis.backfill_exchanges"
	ActionAnalysisScanCassettes     = "analysis.scan_cassettes"
	ActionAnalysisRecoverStuck      = "analysis.recover_stuck"
	ActionProviderProbeApply        = "provider.probe_apply"
	ActionProviderModelDetect       = "provider.model_detect"
	ActionBundleExport              = "bundle.export"
	ActionBundleImport              = "bundle.import"
	ActionDBCleanupRequests         = "db.cleanup.requests"
	ActionDBCleanupRetention        = "db.cleanup.retention"
	ActionDBCleanupOperationAudits  = "db.cleanup.operation_audits"
	ActionDBMigrateUp               = "db.migrate.up"
	ActionDBMigrateOptimizeIndexes  = "db.migrate.optimize_indexes"
	ActionSettingsSecretRotate      = "settings.secret.rotate"
	ActionLayoutApply               = "layout.apply"
	ActionLayoutSanitizePaths       = "layout.sanitize_paths"
)

// Entry is one operation-audit record before persistence. Callers fill only
// these safe fields; the Recorder fills defaults, sanitizes lengths and builds
// change_summary_json from the safe whitelist.
type Entry struct {
	ID               string
	OccurredAt       time.Time
	Source           string
	ActorUserID      int
	ActorUsername    string
	ActorRole        string
	ActorTokenID     int
	ActorTokenPrefix string
	Action           string
	TargetType       string
	TargetID         string
	TargetLabel      string
	Outcome          string
	ErrorCode        string
	HTTPMethod       string
	RoutePattern     string
	RequestID        string
	ClientIP         string
	UserAgent        string
	ChangeSummary    map[string]any
	CreatedAt        time.Time
}

// Meta is the request-scoped context used to stamp audit rows created by the
// Monitor middleware, handlers and auth-store hook.
type Meta struct {
	Source           string
	RequestID        string
	HTTPMethod       string
	RoutePattern     string
	ClientIP         string
	UserAgent        string
	ActorUserID      int
	ActorUsername    string
	ActorRole        string
	ActorTokenID     int
	ActorTokenPrefix string
	Action           string
	TargetType       string
	TargetID         string
	TargetLabel      string
}

// NewID returns a random 128-bit identifier for an audit row or request.
func NewID() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("audit-%d", time.Now().UTC().UnixNano())
	}
	return hex.EncodeToString(buf[:])
}

// NewRequestID returns a random correlation id for a Monitor request.
func NewRequestID() string {
	return "req-" + NewID()
}

// NormalizeSource maps an unknown/empty source to SourceSystem so a persisted
// row always carries one of the closed source values.
func NormalizeSource(source string) string {
	switch strings.ToLower(strings.TrimSpace(source)) {
	case SourceMonitor:
		return SourceMonitor
	case SourceCLI:
		return SourceCLI
	case SourceMCP:
		return SourceMCP
	case SourceSystem:
		return SourceSystem
	default:
		return SourceSystem
	}
}

// NormalizeOutcome maps an unknown/empty outcome to OutcomeFailure so an
// unrecognized result is never recorded as a success.
func NormalizeOutcome(outcome string) string {
	switch strings.ToLower(strings.TrimSpace(outcome)) {
	case OutcomeSuccess:
		return OutcomeSuccess
	case OutcomeDenied:
		return OutcomeDenied
	default:
		return OutcomeFailure
	}
}

// ErrorCodeForStatus derives a closed, safe error code from an HTTP status.
// The response body is never read for this: raw error text and validation
// messages may echo request fields.
func ErrorCodeForStatus(status int) string {
	switch {
	case status == http.StatusUnauthorized:
		return "unauthorized"
	case status == http.StatusForbidden:
		return "forbidden"
	case status == http.StatusBadRequest:
		return "validation_failed"
	case status == http.StatusNotFound:
		return "not_found"
	case status == http.StatusConflict:
		return "conflict"
	case status == http.StatusMethodNotAllowed:
		return "method_not_allowed"
	case status == http.StatusRequestEntityTooLarge:
		return "payload_too_large"
	case status == http.StatusUnprocessableEntity:
		return "unprocessable"
	case status == http.StatusTooManyRequests:
		return "rate_limited"
	case status == http.StatusServiceUnavailable:
		return "unavailable"
	case status >= http.StatusInternalServerError:
		return "internal_error"
	default:
		return fmt.Sprintf("http_%d", status)
	}
}

// OutcomeForStatus classifies an error status. 401/403 are denied attempts;
// every other >=400 result is a failure.
func OutcomeForStatus(status int) string {
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return OutcomeDenied
	}
	return OutcomeFailure
}

// ChangeSummaryKeyWhitelist is the only set of keys that may appear in
// change_summary_json. Sensitive names (api_key, password, token, secret, hash,
// header, dsn, proxy_url, body, ...) are not listed and are dropped even if a
// caller passes them by mistake.
var changeSummaryKeyWhitelist = map[string]struct{}{
	"action_note":                {},
	"alias":                      {},
	"alias_key":                  {},
	"allowed_models":             {},
	"analysis_batch_size":        {},
	"analysis_interval_ms":       {},
	"api_type":                   {},
	"applied":                    {},
	"applied_count":              {},
	"async":                      {},
	"backfill_batch_size":        {},
	"backfill_chunk_size":        {},
	"backfill_enabled":           {},
	"backfill_interval_ms":       {},
	"backfill_low_watermark":     {},
	"backfill_scope":             {},
	"base_url_changed":           {},
	"before":                     {},
	"bytes":                      {},
	"canonical_key":              {},
	"capabilities_updated":       {},
	"capacity_hint":              {},
	"cassette_count":             {},
	"cassettes":                  {},
	"channel_id":                 {},
	"changed_fields":             {},
	"count":                      {},
	"created":                    {},
	"credential_id":              {},
	"credential_name":            {},
	"credential_order":           {},
	"credentials_updated":        {},
	"deleted_cassettes":          {},
	"deleted_count":              {},
	"deleted":                    {},
	"deleted_logs":               {},
	"deleted_upstream_exchanges": {},
	"discovered_count":           {},
	"display_name":               {},
	"enabled":                    {},
	"enabled_count":              {},
	"executor_count":             {},
	"expires_set":                {},
	"failed":                     {},
	"force":                      {},
	"freed_bytes":                {},
	"headers_updated":            {},
	"http_proxy_set":             {},
	"https_proxy_set":            {},
	"inserted":                   {},
	"item_count":                 {},
	"key_replaced":               {},
	"limit":                      {},
	"max_result_bytes":           {},
	"matched_requests":           {},
	"migrated":                   {},
	"mode":                       {},
	"model":                      {},
	"model_discovery":            {},
	"moves":                      {},
	"models_added":               {},
	"models_disabled":            {},
	"models_enabled":             {},
	"models_removed":             {},
	"name":                       {},
	"no_proxy_set":               {},
	"older_than_seconds":         {},
	"overwrite":                  {},
	"parse_batch_size":           {},
	"parse_interval_ms":          {},
	"parse_max_attempts":         {},
	"password_reset":             {},
	"plan":                       {},
	"plan_engine":                {},
	"position":                   {},
	"prefix":                     {},
	"priority":                   {},
	"priority_mode":              {},
	"probe_status":               {},
	"protocol_family":            {},
	"provider_preset":            {},
	"proxy_configured":           {},
	"proxy_updated":              {},
	"queued":                     {},
	"redaction_arguments":        {},
	"redaction_output":           {},
	"rebuilt_sessions":           {},
	"reparse":                    {},
	"repair_usage":               {},
	"reset_backfill":             {},
	"responses_strategy":         {},
	"rewrite_cassette":           {},
	"role":                       {},
	"rotated":                    {},
	"route_plan_log_level":       {},
	"routing_profile":            {},
	"rows":                       {},
	"rpm_limit":                  {},
	"rule":                       {},
	"scan":                       {},
	"scope":                      {},
	"selection_policy":           {},
	"settings_updated":           {},
	"severity":                   {},
	"skipped":                    {},
	"skipped_count":              {},
	"status":                     {},
	"tables":                     {},
	"target_model":               {},
	"timeout":                    {},
	"total_log_rows":             {},
	"traces":                     {},
	"ttl_set":                    {},
	"updated":                    {},
	"weight":                     {},
	"window":                     {},
	"max_rpm":                    {},
	"max_tpm":                    {},
}

// orderedChangeSummaryListKeys are whitelisted list fields whose element order
// is themselves operation data (currently the requested credential pool order)
// and must be preserved. Every other list is sorted for stable output.
var orderedChangeSummaryListKeys = map[string]struct{}{
	"credential_order": {},
}

// SanitizeChangeSummary keeps only whitelisted keys with safe scalar/list
// values. Unknown keys and nested maps are dropped. The result is suitable for
// change_summary_json.
func SanitizeChangeSummary(summary map[string]any) map[string]any {
	if len(summary) == 0 {
		return nil
	}
	out := make(map[string]any, len(summary))
	for key, value := range summary {
		key = strings.TrimSpace(key)
		if _, ok := changeSummaryKeyWhitelist[key]; !ok {
			continue
		}
		switch typed := value.(type) {
		case string:
			out[key] = truncateText(typed, 256)
		case bool:
			out[key] = typed
		case int:
			out[key] = typed
		case int64:
			out[key] = typed
		case float64:
			out[key] = typed
		case []string:
			values := make([]string, 0, len(typed))
			for _, item := range typed {
				item = strings.TrimSpace(item)
				if item == "" {
					continue
				}
				values = append(values, truncateText(item, 128))
				if len(values) >= 50 {
					break
				}
			}
			if len(values) > 0 {
				if _, ordered := orderedChangeSummaryListKeys[key]; !ordered {
					sort.Strings(values)
				}
				out[key] = values
			}
		default:
			// Unknown value shapes are dropped rather than serialized.
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ChangeSummaryJSON marshals a whitelisted summary. An empty summary becomes
// the empty JSON object.
func ChangeSummaryJSON(summary map[string]any) string {
	clean := SanitizeChangeSummary(summary)
	if len(clean) == 0 {
		return "{}"
	}
	encoded, err := json.Marshal(clean)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}

func truncateText(value string, limit int) string {
	if limit <= 0 {
		return ""
	}
	value = strings.ToValidUTF8(strings.ReplaceAll(value, "\x00", ""), "")
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit])
}

// ErrorCodeForAuthError maps an auth-store error to a stable safe code. The raw
// error text is never persisted.
func ErrorCodeForAuthError(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	}
	message := strings.ToLower(err.Error())
	switch {
	case strings.Contains(message, "no rows"):
		return "not_found"
	case strings.Contains(message, "already exists"):
		return "user_exists"
	case strings.Contains(message, "not found"):
		return "not_found"
	case strings.Contains(message, "at least 8 characters"):
		return "password_too_short"
	case strings.Contains(message, "unsupported role"):
		return "invalid_role"
	case strings.Contains(message, "username is required"):
		return "username_required"
	case strings.Contains(message, "token id is required"):
		return "token_id_required"
	case strings.Contains(message, "token ttl must be non-negative"):
		return "invalid_ttl"
	case strings.Contains(message, "invalid username or password"):
		return "invalid_credentials"
	case strings.Contains(message, "context canceled"):
		return "canceled"
	case strings.Contains(message, "context deadline"):
		return "timeout"
	default:
		return "auth_write_failed"
	}
}
