// Operation audit for the Monitor management surface (#120 phase 1 + #120b).
//
// The middleware sits outside the Monitor route mux: it assigns a request id,
// normalizes the concrete path to a registered route pattern, captures the
// authenticated actor through the state pointer that monitorAuthRequired fills,
// and records a fallback row for any in-scope mutation that fails (400/401/403/
// 404/409/5xx) or that no handler audited explicitly. Successful transactional
// writes are inserted by their handler inside the same ConfigurationTransaction
// before commit, so a committed change cannot commit without its audit row;
// other writes stamp bounded target/summary state and the middleware fallback
// records the success row after the response.

package monitor

import (
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/kingfs/Trajecta/internal/opaudit"
)

const (
	auditRouteChannelsBase        = "/api/channels"
	auditRouteModelAliasesBase    = "/api/model-aliases"
	auditRouteAuthTokensBase      = "/api/auth/tokens"
	auditRoutePluginsBase         = "/api/plugins"
	auditRouteDetectorPluginsBase = "/api/detector-plugins"
)

// monitorOperationRoute maps one write request onto its normalized route
// pattern, stable action name and target identity. It covers the Monitor
// management write points (phase 1 plus #120b): credentials/users, channels and
// models, aliases, plugins/detectors, settings, secret mapping/suppression
// maintenance, project aliases, backfill/analysis actions and provider probe
// writeback. Everything else (export/import bundles, MCP writes and reads,
// read-only probes and dry-run routes) returns an empty action so it is not
// audited here.
//
// The raw path and query are never stored: only this normalized pattern plus
// the bounded, URL-decoded target id/label derived from the matched segment.
//
// The escaped-path form unescapes each raw segment; the decoded form classifies
// the same pathClean(r.URL.Path) value handlers dispatch from. The middleware
// compares both so a structurally encoded path (encoded slash, dot segment or
// empty segment) can neither bypass a mapped action nor be misattributed.
func monitorOperationRoute(method, escapedPath string) (pattern, action, targetType, targetID, targetLabel string) {
	method = strings.ToUpper(strings.TrimSpace(method))
	if method != http.MethodPost && method != http.MethodPatch && method != http.MethodPut && method != http.MethodDelete {
		return "", "", "", "", ""
	}
	rawPath := strings.TrimSpace(escapedPath)
	trailingSlash := strings.HasSuffix(rawPath, "/")
	escapedPath = strings.TrimRight(rawPath, "/")
	if escapedPath == "" {
		return "", "", "", "", ""
	}
	rawSegments := strings.Split(strings.TrimPrefix(escapedPath, "/"), "/")
	segments := make([]string, len(rawSegments))
	for i, segment := range rawSegments {
		decoded, err := url.PathUnescape(segment)
		if err != nil {
			decoded = segment
		}
		segments[i] = decoded
	}
	return monitorOperationRouteSegments(method, segments, trailingSlash)
}

// monitorOperationRouteDecoded classifies a decoded path (typically
// pathClean(r.URL.Path), the same value prefix handlers dispatch from). It
// exists so the middleware can detect when structural URL encoding makes the
// escaped-path classification disagree with the handler's decoded route.
func monitorOperationRouteDecoded(method, decodedPath string) (pattern, action, targetType, targetID, targetLabel string) {
	method = strings.ToUpper(strings.TrimSpace(method))
	if method != http.MethodPost && method != http.MethodPatch && method != http.MethodPut && method != http.MethodDelete {
		return "", "", "", "", ""
	}
	decodedPath = strings.TrimSpace(decodedPath)
	trailingSlash := strings.HasSuffix(decodedPath, "/")
	decodedPath = strings.TrimRight(decodedPath, "/")
	if decodedPath == "" {
		return "", "", "", "", ""
	}
	segments := strings.Split(strings.TrimPrefix(decodedPath, "/"), "/")
	return monitorOperationRouteSegments(method, segments, trailingSlash)
}

func monitorOperationRouteSegments(method string, segments []string, trailingSlash bool) (pattern, action, targetType, targetID, targetLabel string) {
	if len(segments) < 2 || segments[0] != "api" {
		return "", "", "", "", ""
	}

	// Static one-segment endpoints under /api/<group>.
	if len(segments) == 2 {
		if trailingSlash {
			return "", "", "", "", ""
		}
		switch segments[1] {
		case "channels":
			if method == http.MethodPost {
				return auditRouteChannelsBase, "channel.create", "channel", "", ""
			}
		case "model-aliases":
			if method == http.MethodPost {
				return auditRouteModelAliasesBase, "model_alias.create", "model_alias", "", ""
			}
		case "project-aliases":
			switch method {
			case http.MethodPost:
				return "/api/project-aliases", opaudit.ActionProjectAliasSave, "project_alias", "", ""
			case http.MethodDelete:
				return "/api/project-aliases", opaudit.ActionProjectAliasDelete, "project_alias", "", ""
			}
		case "secret-suppressions":
			if method == http.MethodPost {
				return "/api/secret-suppressions", opaudit.ActionSecretSuppressionCreate, "secret_suppression", "", ""
			}
		case "provider-model-detect":
			if method == http.MethodPost {
				return "/api/provider-model-detect", opaudit.ActionProviderModelDetect, "channel", "", ""
			}
		}
		return "", "", "", "", ""
	}

	// Two-segment endpoints under /api/<group>/<id>.
	if len(segments) == 3 {
		group, second := segments[1], segments[2]
		switch group {
		case "auth":
			switch second {
			case "password":
				if method == http.MethodPost && !trailingSlash {
					return "/api/auth/password", "auth.user.password.reset", "user", "", ""
				}
			case "tokens":
				if method == http.MethodPost && !trailingSlash {
					return auditRouteAuthTokensBase, "auth.token.create", "api_token", "", ""
				}
			}
		case "settings":
			if trailingSlash {
				return "", "", "", "", ""
			}
			switch second {
			case "routing":
				if method == http.MethodPatch {
					return "/api/settings/routing", "settings.routing.update", "settings", "routing", ""
				}
			case "network-proxy":
				if method == http.MethodPatch {
					return "/api/settings/network-proxy", "settings.network_proxy.update", "settings", "network_proxy", ""
				}
			case "rates-alerts":
				if method == http.MethodPatch {
					return "/api/settings/rates-alerts", "settings.rates_alerts.update", "settings", "rates_alerts", ""
				}
			case "analysis-queue":
				if method == http.MethodPatch {
					return "/api/settings/analysis-queue", "settings.analysis_queue.update", "settings", "analysis_queue", ""
				}
			case "channels":
				if method == http.MethodDelete {
					return "/api/settings/channels", "settings.channels.reset", "settings", "channels", ""
				}
			}
		case "channels":
			if second == "" {
				return "", "", "", "", ""
			}
			switch method {
			case http.MethodPatch:
				return "/api/channels/{channel_id}", "channel.update", "channel", second, ""
			case http.MethodDelete:
				return "/api/channels/{channel_id}", "channel.delete", "channel", second, ""
			}
		case "model-aliases":
			// /api/model-aliases/validate is a POST-only, read-only preview
			// route; a PATCH there reaches the detail handler and answers 404,
			// so it must not be recorded as a failed alias update.
			if second == "" || second == "validate" {
				return "", "", "", "", ""
			}
			switch method {
			case http.MethodPatch:
				return "/api/model-aliases/{alias_id}", "model_alias.update", "model_alias", second, second
			case http.MethodDelete:
				return "/api/model-aliases/{alias_id}", "model_alias.delete", "model_alias", second, second
			}
		case "plugins":
			if second != "" && method == http.MethodPatch {
				return auditRoutePluginsBase + "/{plugin_id}", "plugin.channel.toggle", "plugin", second, ""
			}
		case "detector-plugins":
			if second != "" && method == http.MethodPatch {
				return auditRouteDetectorPluginsBase + "/{plugin_id}", "plugin.detector.update", "plugin", second, ""
			}
		case "responses":
			// Only validate_only=false persists anything; the handler itself
			// suppresses the audit row for validation-only (dry-run) calls.
			if second == "function-executors" && method == http.MethodPost && !trailingSlash {
				return "/api/responses/function-executors", "settings.function_executors.update", "settings", "function_executors", ""
			}
		case "secret-mappings":
			if second != "" && method == http.MethodDelete && !trailingSlash {
				return "/api/secret-mappings/{seq}", opaudit.ActionSecretMappingDelete, "secret_mapping", second, ""
			}
		case "secret-suppressions":
			if second != "" && method == http.MethodDelete && !trailingSlash {
				return "/api/secret-suppressions/{id}", opaudit.ActionSecretSuppressionDelete, "secret_suppression", second, ""
			}
		case "resources":
			if second == "backfill" && method == http.MethodPost && !trailingSlash {
				return "/api/resources/backfill", opaudit.ActionResourcesBackfill, "backfill", "resources", ""
			}
		case "projects":
			if second == "backfill" && method == http.MethodPost && !trailingSlash {
				return "/api/projects/backfill", opaudit.ActionProjectsBackfill, "backfill", "projects", ""
			}
		}
		return "", "", "", "", ""
	}

	// Traces, sessions, batch analysis, provider probe apply, channels
	// sub-resources and the analysis-queue reset-backfill action.
	if len(segments) >= 4 {
		group := segments[1]
		if group == "auth" && len(segments) == 4 && segments[2] == "tokens" && method == http.MethodDelete {
			tokenID := segments[3]
			if tokenID == "" {
				return "", "", "", "", ""
			}
			// Successes are recorded by the auth-store hook with the exact
			// revoke/delete action; this covers pre-store failures (bad id,
			// missing token). The middleware upgrades the action when the
			// delete=true query flag asks for deletion.
			return auditRouteAuthTokensBase + "/{token_id}", "auth.token.revoke", "api_token", tokenID, ""
		}
		if group == "settings" {
			if len(segments) == 4 && segments[2] == "analysis-queue" && segments[3] == "reset-backfill" && method == http.MethodPost && !trailingSlash {
				return "/api/settings/analysis-queue/reset-backfill", "settings.analysis_queue.reset_backfill", "settings", "analysis_queue", ""
			}
			return "", "", "", "", ""
		}
		if group == "traces" && len(segments) == 4 && method == http.MethodPost && !trailingSlash {
			traceID := segments[2]
			if traceID == "" {
				return "", "", "", "", ""
			}
			switch segments[3] {
			case "reparse":
				return "/api/traces/{trace_id}/reparse", opaudit.ActionTraceReparse, "trace", traceID, ""
			case "repair-usage":
				return "/api/traces/{trace_id}/repair-usage", opaudit.ActionTraceRepairUsage, "trace", traceID, ""
			case "reanalyze":
				return "/api/traces/{trace_id}/reanalyze", opaudit.ActionTraceReanalyze, "trace", traceID, ""
			}
			return "", "", "", "", ""
		}
		if group == "sessions" && len(segments) == 4 && method == http.MethodPost && !trailingSlash {
			sessionID := segments[2]
			if sessionID != "" && segments[3] == "reanalyze" {
				return "/api/sessions/{session_id}/reanalyze", opaudit.ActionSessionReanalyze, "session", sessionID, ""
			}
			return "", "", "", "", ""
		}
		if group == "analysis" && len(segments) == 4 && method == http.MethodPost && !trailingSlash {
			if segments[2] == "batch" && segments[3] == "reanalyze" {
				return "/api/analysis/batch/reanalyze", opaudit.ActionAnalysisBatchReanalyze, "analysis", "batch", ""
			}
			return "", "", "", "", ""
		}
		if group == "provider-probe" && len(segments) == 4 && method == http.MethodPost && !trailingSlash {
			if segments[2] == "report" && segments[3] == "apply" {
				return "/api/provider-probe/report/apply", opaudit.ActionProviderProbeApply, "channel", "", ""
			}
			return "", "", "", "", ""
		}
		if group != "channels" {
			return "", "", "", "", ""
		}
		channelID := segments[2]
		if channelID == "" {
			return "", "", "", "", ""
		}
		switch segments[3] {
		case "probe":
			if len(segments) == 4 && method == http.MethodPost {
				return "/api/channels/{channel_id}/probe", "channel.probe", "channel", channelID, ""
			}
		case "credentials":
			if len(segments) == 4 && method == http.MethodPost && !trailingSlash {
				return "/api/channels/{channel_id}/credentials", "channel.credential.create", "channel", channelID, ""
			}
			if len(segments) == 5 && segments[4] == "order" && method == http.MethodPut && !trailingSlash {
				return "/api/channels/{channel_id}/credentials/order", "channel.credential.reorder", "channel", channelID, ""
			}
			if len(segments) == 5 && segments[4] != "" && segments[4] != "order" && !trailingSlash {
				credentialID := segments[4]
				pattern := "/api/channels/{channel_id}/credentials/{credential_id}"
				switch method {
				case http.MethodPatch:
					return pattern, "channel.credential.update", "channel_credential", channelID + "/" + credentialID, credentialID
				case http.MethodDelete:
					return pattern, "channel.credential.delete", "channel_credential", channelID + "/" + credentialID, credentialID
				}
			}
		case "models":
			if len(segments) == 4 && method == http.MethodPost {
				return "/api/channels/{channel_id}/models", "channel.model.create", "channel", channelID, ""
			}
			if len(segments) == 5 && segments[4] == "batch" && method == http.MethodPatch {
				return "/api/channels/{channel_id}/models/batch", "channel.model.batch_update", "channel", channelID, ""
			}
			if len(segments) == 5 {
				model := segments[4]
				if model == "" {
					return "", "", "", "", ""
				}
				pattern := "/api/channels/{channel_id}/models/{model}"
				switch method {
				case http.MethodPatch:
					return pattern, "channel.model.update", "channel_model", channelID + "/" + model, model
				case http.MethodDelete:
					return pattern, "channel.model.delete", "channel_model", channelID + "/" + model, model
				}
			}
		}
	}
	return "", "", "", "", ""
}

// auditStatusWriter captures the response status without buffering the body.
type auditStatusWriter struct {
	http.ResponseWriter
	status int
}

func (w *auditStatusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.ResponseWriter.WriteHeader(status)
	}
}

func (w *auditStatusWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(p)
}

// operationAuditMiddleware wraps the Monitor route mux. It only decorates
// in-scope write requests; reads and non-audited routes pass through with no
// audit state and no extra headers.
func operationAuditMiddleware(next http.Handler, recorder *opaudit.Recorder) http.Handler {
	if next == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		})
	}
	if recorder == nil {
		return rejectNonCanonicalAuditedWritePaths(next)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Classify both the escaped path and the decoded pathClean(r.URL.Path)
		// that prefix handlers dispatch from. If either maps to an audited
		// phase-1 write and the path has a structural encoding change, reject
		// before routing/auth/audit state so the write cannot happen under a
		// different segment structure than the classifier saw.
		rawPattern, rawAction, rawType, rawID, rawLabel := monitorOperationRoute(r.Method, r.URL.EscapedPath())
		cleanPattern, cleanAction, cleanType, cleanID, cleanLabel := monitorOperationRouteDecoded(r.Method, pathClean(r.URL.Path))
		if (rawAction != "" || cleanAction != "") &&
			structuralNonCanonicalWritePath(r.Method, r.URL.EscapedPath(), r.URL.Path) {
			http.NotFound(w, r)
			return
		}
		pattern, action, targetType, targetID, targetLabel := rawPattern, rawAction, rawType, rawID, rawLabel
		if action == "" {
			pattern, action, targetType, targetID, targetLabel = cleanPattern, cleanAction, cleanType, cleanID, cleanLabel
		}
		if action == "" {
			next.ServeHTTP(w, r)
			return
		}
		if pattern == auditRouteAuthTokensBase+"/{token_id}" && parseBool(r.URL.Query().Get("delete")) {
			action = "auth.token.delete"
		}
		requestID := opaudit.NewRequestID()
		w.Header().Set("X-Request-Id", requestID)
		state := opaudit.NewRequestState(opaudit.Meta{
			Source:       opaudit.SourceMonitor,
			RequestID:    requestID,
			HTTPMethod:   strings.ToUpper(r.Method),
			RoutePattern: pattern,
			ClientIP:     loginRemoteHost(r),
			UserAgent:    r.UserAgent(),
			Action:       action,
			TargetType:   targetType,
			TargetID:     targetID,
			TargetLabel:  targetLabel,
		})
		req := r.WithContext(opaudit.WithRequestState(r.Context(), state))
		statusWriter := &auditStatusWriter{ResponseWriter: w}
		recordFallback := func(status int) {
			meta, summary, handled := state.Snapshot()
			if handled {
				return
			}
			entry := operationAuditFallbackEntry(meta, summary, status)
			if err := recorder.Record(req.Context(), entry); err != nil {
				slog.Warn("record operation audit failed", "action", meta.Action, "status", status)
			}
		}
		// A handler panic must still leave failure evidence even though net/http
		// recovers it into a 500 outside this middleware. Record first, then
		// re-panic so the server's normal connection/error handling is unchanged.
		defer func() {
			if recovered := recover(); recovered != nil {
				recordFallback(http.StatusInternalServerError)
				panic(recovered)
			}
		}()
		next.ServeHTTP(statusWriter, req)
		status := statusWriter.status
		if status == 0 {
			status = http.StatusOK
		}
		recordFallback(status)
	})
}

// operationAuditFallbackEntry builds the middleware's fallback row for a
// request that did not record an explicit audit row. Only a 2xx response is
// success: redirects and other non-2xx/non-error statuses are never recorded as
// successful management operations.
func operationAuditFallbackEntry(meta opaudit.Meta, summary map[string]any, status int) opaudit.Entry {
	// A failed password change is rejected before the auth store is called, so
	// no auth hook ran: attribute the attempt to the signed-in user.
	if meta.TargetType == "user" && meta.TargetID == "" && meta.ActorUsername != "" {
		meta.TargetID = meta.ActorUsername
		meta.TargetLabel = meta.ActorUsername
	}
	entry := opaudit.EntryFromMeta(meta, summary)
	if status >= http.StatusOK && status < http.StatusMultipleChoices {
		entry.Outcome = opaudit.OutcomeSuccess
		return entry
	}
	entry.Outcome = opaudit.OutcomeForStatus(status)
	entry.ErrorCode = opaudit.ErrorCodeForStatus(status)
	return entry
}
