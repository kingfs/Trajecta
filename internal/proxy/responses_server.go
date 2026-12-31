package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/kingfs/Trajecta/internal/auth"
	"github.com/kingfs/Trajecta/internal/gateway"
	"github.com/kingfs/Trajecta/internal/netproxy"
	"github.com/kingfs/Trajecta/internal/recorder"
	responsesaudit "github.com/kingfs/Trajecta/internal/responses/audit"
	"github.com/kingfs/Trajecta/internal/responses/chatclient"
	"github.com/kingfs/Trajecta/internal/responses/runtime"
	"github.com/kingfs/Trajecta/internal/router"
	"github.com/kingfs/Trajecta/pkg/llm"
	"github.com/kingfs/Trajecta/pkg/secretmask"
)

const (
	responsesServerChatCompletionsPath      = "/v1/chat/completions"
	responsesServerMaxChatErrorBodyBytes    = 4096
	responsesServerAcceptEncodingNoCompress = "identity"
	responsesEntryMaxCapturedBodyBytes      = 2 << 20
)

// responsesEntryWriteBody records one chunk of a local Responses entry
// response body. It is a variable so tests can inject a no-space write failure
// without filling the test machine's disk.
var responsesEntryWriteBody = func(f *os.File, data []byte) (int, error) {
	return f.Write(data)
}

// entryCassetteBodyWrite is the low-level write seam used by the entry body
// writer. It reads responsesEntryWriteBody at call time so the existing test
// hook still injects failures into the asynchronous body path.
func entryCassetteBodyWrite(f *os.File, data []byte) (int, error) {
	return responsesEntryWriteBody(f, data)
}

type responsesChatCompletionsAdapter struct {
	router          *router.Router
	recorder        *recorder.Recorder
	routingPolicy   string
	httpClient      *http.Client
	auditor         responsesaudit.UpstreamExchangeRecorder
	events          responsesaudit.ExecutionEventRecorder
	secretVault     *secretmask.Vault
	maskRef         *maskerHolder
	irScope         bool
	minimalCassette bool
	tokenResolver   *tokenModelResolver
}

var _ runtime.ChatCompletionsClient = (*responsesChatCompletionsAdapter)(nil)
var _ runtime.ChatCompletionsStreamer = (*responsesChatCompletionsAdapter)(nil)

func (a *responsesChatCompletionsAdapter) ChatCompletion(ctx context.Context, chatReq runtime.ChatCompletionRequest) (runtime.ChatCompletionResponse, error) {
	return a.chatCompletion(ctx, chatReq, nil)
}

func (a *responsesChatCompletionsAdapter) ChatCompletionStream(ctx context.Context, chatReq runtime.ChatCompletionRequest, handle runtime.ChatStreamCallback) (runtime.ChatCompletionResponse, error) {
	chatReq.Stream = true
	return a.chatCompletion(ctx, chatReq, handle)
}

// authorizeTokenModel applies the entry request's token allow-list to an
// internal Chat Completions call. The client-requested model travels in the
// context, so the call is permitted when either the entry model or the internal
// model matches the allow-list (directly or through any configured mapping).
// The returned error is shaped like an upstream HTTP rejection so the runtime
// exposes the 403 instead of an internal error.
func (a *responsesChatCompletionsAdapter) authorizeTokenModel(ctx context.Context, model string) error {
	principal, ok := auth.PrincipalFromContext(ctx)
	if !ok || len(auth.NormalizeAllowedModels(principal.AllowedModels)) == 0 {
		return nil
	}
	resolver := a.tokenResolver
	if resolver == nil {
		resolver = &tokenModelResolver{}
	}
	models := []string{model}
	if entryModel := tokenEntryModelFromContext(ctx); entryModel != "" && !strings.EqualFold(entryModel, model) {
		models = append(models, entryModel)
	}
	if resolver.allows(principal, models...) {
		return nil
	}
	return chatclient.HTTPError{
		StatusCode: http.StatusForbidden,
		Status:     http.StatusText(http.StatusForbidden),
		Body:       fmt.Sprintf("model %q is not allowed for this API token", strings.TrimSpace(model)),
	}
}

// responsesChatAttempt carries the per-attempt facts the retry loop needs. The
// adapter used to select and call once; the pass-through path retries the next
// candidate on a retryable status, and /v1/responses answered through the local
// runtime now behaves the same way.
type responsesChatAttempt struct {
	targetID       string
	candidateCount int
	retryAfter     *time.Duration
	retryable      bool
	transient      bool
	quotaApplied   bool
	quotaExhausted bool
}

func (a *responsesChatCompletionsAdapter) chatCompletion(ctx context.Context, chatReq runtime.ChatCompletionRequest, handle runtime.ChatStreamCallback) (runtime.ChatCompletionResponse, error) {
	var round candidateRound
	deadline := time.Now().Add(upstreamRetryBudget)
	retryAttempt := 0
	var lastErr error
	for {
		streamed := false
		wrapped := handle
		if handle != nil {
			wrapped = func(event runtime.ChatStreamEvent) error {
				streamed = true
				return handle(event)
			}
		}
		attempt := &responsesChatAttempt{}
		response, err := a.chatCompletionOnce(ctx, chatReq, wrapped, round.tried, attempt, &streamed)
		if err == nil {
			return response, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return runtime.ChatCompletionResponse{}, lastErr
		}
		if attempt.retryable && attempt.transient {
			round.markTransientFailure()
		}
		if attempt.targetID != "" {
			round.startWithCount(attempt.candidateCount)
			round.record(attempt.targetID)
			if attempt.retryable && round.limit > 0 && !round.exhausted() && time.Now().Before(deadline) {
				continue
			}
		}
		if attempt.retryable {
			// The round is spent (or selection failed before a target). If every
			// pool credential is cooling, answer 429 immediately instead of
			// sleeping until the retry budget ends. This check runs before the
			// deadline return so a final attempt that just cooled the last key at
			// the boundary still answers the canonical 429.
			if quotaErr, ok := a.allCredentialsQuotaError(ctx, chatReq); ok {
				return runtime.ChatCompletionResponse{}, responsesQuotaHTTPError(quotaErr)
			}
		}
		if !attempt.retryable || !time.Now().Before(deadline) {
			return runtime.ChatCompletionResponse{}, lastErr
		}
		// A spent round whose only failures were deterministic (404, a 402 that
		// the provider did not classify as exhaustion, ...) must not start
		// another backoff round. This matches the pass-through retry loop.
		if round.limit > 0 && round.exhausted() && !round.hadTransientFailure() {
			return runtime.ChatCompletionResponse{}, lastErr
		}
		// The round is exhausted: back off, give the tried targets one probation
		// probe, and start a new round within the same budget.
		// A key that just entered quota cooldown is not retried in this round;
		// its own Retry-After says when that key returns, not when another
		// transient candidate should be retried.
		delayHint := attempt.retryAfter
		if attempt.quotaExhausted || attempt.quotaApplied {
			delayHint = nil
		}
		delay := retryDelay(retryAttempt, delayHint, deadline)
		if !sleepBeforeRetry(ctx, delay) {
			if ctx.Err() != nil {
				return runtime.ChatCompletionResponse{}, lastErr
			}
			return runtime.ChatCompletionResponse{}, lastErr
		}
		if len(round.tried) > 0 {
			a.router.ProbeAfterRetry(round.tried)
		}
		round.reset()
		retryAttempt++
	}
}

// buildResponsesChatRoutingRequest builds the synthetic Chat Completions
// request the local runtime routes against. Keeping it in one helper lets the
// retry loop ask the router whether the whole pool is quota-rested without
// duplicating the request shape.
func buildResponsesChatRoutingRequest(ctx context.Context, chatReq runtime.ChatCompletionRequest) (*http.Request, []byte, error) {
	body, err := json.Marshal(chatReq)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal chat completion request: %w", err)
	}
	routeReq, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://trajecta.local"+responsesServerChatCompletionsPath, bytes.NewReader(body))
	if err != nil {
		return nil, nil, fmt.Errorf("create chat completion routing request: %w", err)
	}
	routeReq.Header.Set("Content-Type", "application/json")
	applyCorrelationHeaders(routeReq.Header, ctx)
	return router.WithRequestParseCache(routeReq), body, nil
}

func (a *responsesChatCompletionsAdapter) allCredentialsQuotaError(ctx context.Context, chatReq runtime.ChatCompletionRequest) (*router.SelectionError, bool) {
	if a == nil || a.router == nil {
		return nil, false
	}
	routeReq, body, err := buildResponsesChatRoutingRequest(ctx, chatReq)
	if err != nil {
		return nil, false
	}
	return a.router.CredentialQuotaExhaustedError(routeReq, body)
}

func responsesQuotaHTTPError(selectionErr *router.SelectionError) chatclient.HTTPError {
	if selectionErr == nil {
		return chatclient.HTTPError{}
	}
	message := selectionErr.Error()
	return chatclient.HTTPError{
		StatusCode: http.StatusTooManyRequests,
		Status:     http.StatusText(http.StatusTooManyRequests),
		Body:       message,
		Code:       selectionErr.Reason,
		Message:    message,
		RetryAfter: selectionErr.RetryAfter,
	}
}

func responsesQuotaSelectionError(err error) (chatclient.HTTPError, bool) {
	var selectionErr *router.SelectionError
	if errors.As(err, &selectionErr) && selectionErr.Reason == router.SelectionFailureAllCredentialsQuota {
		return responsesQuotaHTTPError(selectionErr), true
	}
	return chatclient.HTTPError{}, false
}

func (a *responsesChatCompletionsAdapter) chatCompletionOnce(ctx context.Context, chatReq runtime.ChatCompletionRequest, handle runtime.ChatStreamCallback, triedIDs []string, attempt *responsesChatAttempt, streamed *bool) (runtime.ChatCompletionResponse, error) {
	if a == nil || a.router == nil {
		return runtime.ChatCompletionResponse{}, errors.New("responses chat completions router is required")
	}
	if a.recorder == nil {
		return runtime.ChatCompletionResponse{}, errors.New("responses chat completions recorder is required")
	}
	// The local runtime inherits the entry request's token identity (and entry
	// model) through the request context. Enforce the same allow-list on the
	// internal model call so a model rewrite cannot bypass it.
	if err := a.authorizeTokenModel(ctx, chatReq.Model); err != nil {
		return runtime.ChatCompletionResponse{}, err
	}
	routeReq, body, err := buildResponsesChatRoutingRequest(ctx, chatReq)
	if err != nil {
		return runtime.ChatCompletionResponse{}, err
	}

	var selection *router.Selection
	if len(triedIDs) == 0 {
		selection, err = a.router.SelectWithBody(routeReq, body)
	} else {
		selection, err = a.router.SelectWithExclusion(routeReq, body, triedIDs)
	}
	if err != nil {
		if quotaErr, ok := responsesQuotaSelectionError(err); ok {
			return runtime.ChatCompletionResponse{}, quotaErr
		}
		if router.SelectionFailureReason(err) == router.SelectionFailureAllTargetsOpen {
			// All candidates are inside their open window. The outer loop may
			// wait it out (up to the retry budget) instead of answering 502 now.
			attempt.retryable = true
			attempt.transient = true
			attempt.candidateCount = 1
		}
		return runtime.ChatCompletionResponse{}, err
	}
	attempt.targetID = selection.Target.ID
	attempt.candidateCount = selection.CandidateCount
	wireModel := selection.Target.ResolveModelAliasForProtocol(selection.Request.ModelName, string(selection.Request.Protocol))
	if rewrittenBody, rewritten := gateway.RewriteModelAlias(body, selection.Request.ModelName, wireModel); rewritten {
		body = rewrittenBody
	}

	// Same split as the pass-through path: the cassette records the original
	// bytes, the upstream gets stand-ins. The routing selection above already
	// used the original body, so routing is unaffected.
	sendBody := body
	var maskedEvents []secretmask.MaskEvent
	if a.maskRef != nil && a.maskRef.m != nil {
		protocol := ""
		if a.irScope {
			protocol = string(selection.Request.Protocol)
		}
		var masked []byte
		var events []secretmask.MaskEvent
		if pm, ok := a.maskRef.m.(gateway.ProtocolMasker); ok && protocol != "" {
			masked, events = pm.MaskWithProtocol(body, protocol)
		} else {
			masked, events = a.maskRef.m.Mask(body)
		}
		if len(events) > 0 {
			sendBody = masked
			maskedEvents = events
		}
	}

	start := time.Now()
	completed := false
	defer func() {
		if !completed {
			a.router.Release(selection)
		}
	}()

	httpReq, recordReq, err := buildResponsesServerChatRequest(ctx, selection, sendBody)
	if err != nil {
		a.router.Complete(selection, router.Outcome{
			Success:      false,
			StatusCode:   http.StatusInternalServerError,
			DurationMs:   float64(time.Since(start).Milliseconds()),
			Stream:       chatReq.Stream,
			RequestError: true,
		})
		completed = true
		return runtime.ChatCompletionResponse{}, err
	}

	prepareOpts := recorder.PrepareOptions{
		SiteURL:                        selection.Target.Upstream.BaseURL,
		SelectedUpstreamID:             selection.Target.ID,
		SelectedUpstreamProviderPreset: selection.Target.Upstream.ProviderPreset,
		RoutingPolicy:                  a.routingPolicy,
		RoutingScore:                   selection.Score,
		RoutingCandidateCount:          selection.CandidateCount,
		MinimalCassette:                a.minimalCassette,
		WireModel:                      wireModel,
	}
	if metadata, ok := runtime.ModelCallMetadataFromContext(ctx); ok {
		prepareOpts.ExchangeKind = metadata.ExchangeKind
		prepareOpts.ExchangeRole = metadata.ExchangeRole
		prepareOpts.SequenceIndex = metadata.SequenceIndex
		prepareOpts.ResponseID = metadata.ResponseID
		if metadata.ResponseID != "" {
			prepareOpts.ParentExchangeID = "entry:" + metadata.ResponseID
		}
	}
	logInfo, err := a.recorder.PrepareLogFileWithOptionsAndBody(recordReq, prepareOpts, body)
	if err != nil {
		slog.Error("Failed to prepare responses chat completion recording", "path", recordReq.URL.Path, "err", err)
		a.recorder.RecordPrepareFailure(recordReq, "responses_model_call", err)
		a.router.Complete(selection, router.Outcome{
			Success:      false,
			StatusCode:   http.StatusInternalServerError,
			DurationMs:   float64(time.Since(start).Milliseconds()),
			Stream:       chatReq.Stream,
			RequestError: true,
		})
		completed = true
		return runtime.ChatCompletionResponse{}, runtime.RecordingPreparationError{Cause: err}
	}
	applyDecisionRoutingDetail(&logInfo.Header.Meta, selection.Decision)
	if logInfo.CollectEvents() {
		logInfo.Events = append(logInfo.Events, recorder.RecordEvent{
			Type: "routing.selection",
			Time: start,
			Attributes: map[string]interface{}{
				"upstream_id":       selection.Target.ID,
				"provider_preset":   selection.Target.Upstream.ProviderPreset,
				"candidate_count":   selection.CandidateCount,
				"routing_score":     selection.Score,
				"routing_policy":    a.routingPolicy,
				"candidate_targets": selection.Candidates,
			},
		})
		logInfo.Events = append(logInfo.Events, routePlanEventForSelection(routeReq, selection, start, a.routingPolicy, "responses_server"))
		logInfo.Events = append(logInfo.Events, routingDecisionEvents(selection.Decision, start)...)
		logInfo.Events = append(logInfo.Events, secretMaskEvents(maskedEvents, start)...)
	}
	logInfo.MaskAudit = secretMaskAuditRecords(maskedEvents)
	a.recordModelCallEvent(ctx, logInfo, responsesaudit.ExecutionEvent{
		EventType: "response.model_call",
		Phase:     "model_call",
		Status:    "started",
	})

	httpClient := a.httpClient
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	// The default transport reads the request-context override, but an adapter
	// with its own client may not. Apply the channel policy explicitly so both
	// paths agree.
	httpClient = netproxy.ClientWith(httpClient, selection.Target.Upstream.Proxy)
	httpResp, err := httpClient.Do(httpReq)
	if err != nil {
		logInfo.Header.Meta.Error = "send chat completion request: " + err.Error()
		modelCallStatus := responsesModelCallFailureStatus(err)
		if uErr := a.recorder.SubmitLogFile(logInfo); uErr != nil {
			slog.Error("Failed to update responses chat completion log file", "path", logInfo.Path, "err", uErr)
		}
		a.recordModelCallEvent(ctx, logInfo, responsesaudit.ExecutionEvent{
			EventType: "response.model_call",
			Phase:     "model_call",
			Status:    modelCallStatus,
			Message:   "send chat completion request: " + err.Error(),
		})
		a.recordUpstreamExchange(ctx, logInfo, start, time.Now(), 0)
		a.router.Complete(selection, router.Outcome{
			Success:        false,
			StatusCode:     0,
			DurationMs:     float64(time.Since(start).Milliseconds()),
			Stream:         chatReq.Stream,
			ClientCanceled: ctx.Err() != nil,
		})
		completed = true
		attempt.retryable = ctx.Err() == nil && (streamed == nil || !*streamed)
		attempt.transient = attempt.retryable
		return runtime.ChatCompletionResponse{}, fmt.Errorf("send chat completion request: %w", err)
	}
	defer httpResp.Body.Close()

	statusCode := httpResp.StatusCode
	var respBody []byte
	var isStream bool
	var chatResp runtime.ChatCompletionResponse
	if handle != nil && statusCode >= 200 && statusCode < 300 && llm.DetectStreamingResponse(httpResp.Header) {
		chatResp, isStream, err = recordResponsesServerChatStreamResponse(a.recorder, logInfo, httpResp, start, handle, a.secretVault)
	} else {
		respBody, isStream, err = recordResponsesServerChatResponse(a.recorder, logInfo, httpResp, start, a.secretVault)
	}
	if err != nil {
		detail := responsesModelCallFailureDetail(err)
		logInfo.Header.Meta.Error = detail
		logInfo.Header.Meta.StatusCode = httpResp.StatusCode
		logInfo.Header.Meta.ContentLength = logInfo.Header.Layout.ResBodyLen
		logInfo.Header.Layout.IsStream = llm.DetectStreamingResponse(httpResp.Header)
		modelCallStatus := responsesModelCallFailureStatus(err)
		if uErr := a.recorder.SubmitLogFile(logInfo); uErr != nil {
			slog.Error("Failed to update responses chat completion log file", "path", logInfo.Path, "err", uErr)
		}
		a.recordModelCallEvent(ctx, logInfo, responsesaudit.ExecutionEvent{
			EventType: "response.model_call",
			Phase:     "model_call",
			Status:    modelCallStatus,
			Message:   detail,
		})
		a.recordUpstreamExchange(ctx, logInfo, start, time.Now(), httpResp.StatusCode)
		a.router.Complete(selection, router.Outcome{
			Success:        false,
			StatusCode:     httpResp.StatusCode,
			DurationMs:     float64(time.Since(start).Milliseconds()),
			TTFTMs:         float64(logInfo.Header.Meta.TTFTMs),
			Stream:         chatReq.Stream,
			ClientCanceled: ctx.Err() != nil,
		})
		completed = true
		attempt.retryable = ctx.Err() == nil && (streamed == nil || !*streamed) && isRetryableStatus(httpResp.StatusCode)
		attempt.transient = attempt.retryable && isTransientRetryStatus(httpResp.StatusCode)
		return runtime.ChatCompletionResponse{}, err
	}

	duration := time.Since(start)
	responseErr := chatCompletionResponseError(statusCode, httpResp.Status, respBody)
	if responseErr == nil && len(respBody) > 0 {
		if isStream {
			chatResp, responseErr = chatclient.AggregateChatCompletionStreamWithCallback(bytes.NewReader(respBody), handle)
		} else {
			if err := json.Unmarshal(respBody, &chatResp); err != nil {
				responseErr = fmt.Errorf("decode chat completion response JSON: %w", err)
			}
		}
	}
	if responseErr != nil {
		logInfo.Header.Meta.Error = responseErr.Error()
	}
	// The local Responses runtime is just another caller of the same key pool.
	// Its internal chat-completions call must mark a provider-classified quota
	// failure and move to the next key exactly like the pass-through path.
	quotaApplied := false
	quotaTransient := false
	quotaExhausted := false
	var quotaDelay *time.Duration
	var quotaUntil time.Time
	if responseErr != nil && (statusCode == http.StatusPaymentRequired || statusCode == http.StatusForbidden || statusCode == http.StatusTooManyRequests) {
		verdict := classifyCredentialQuota(selection.Target, statusCode, httpResp.Header, respBody)
		quotaTransient = verdict.Transient
		quotaDelay = quotaRetryDelay(httpResp.Header, verdict, time.Now())
		if verdict.Exhausted {
			quotaExhausted = true
			quotaUntil, quotaApplied = applyCredentialQuota(a.router, selection.Target, verdict)
			if quotaApplied && logInfo.CollectEvents() {
				logInfo.Events = append(logInfo.Events, recorder.RecordEvent{
					Type: "routing.credential_quota",
					Time: time.Now(),
					Attributes: map[string]interface{}{
						"upstream_id":       selection.Target.ID,
						"credential_id":     selection.Target.CredentialID,
						"quota_rest_until":  quotaUntil.UTC().Format(time.RFC3339),
						"quota_rest_kind":   string(verdict.Kind),
						"quota_rest_reason": verdict.Reason,
						"quota_exhausted":   true,
					},
				})
			}
		}
	}

	logInfo.Header.Meta.DurationMs = duration.Milliseconds()
	logInfo.Header.Meta.StatusCode = statusCode
	logInfo.Header.Meta.ContentLength = logInfo.Header.Layout.ResBodyLen
	logInfo.Header.Layout.IsStream = isStream
	if logInfo.CollectEvents() {
		logInfo.Events = append(logInfo.Events, routingOutcomeEvent(selection, statusCode, duration, logInfo.Header.Meta.Error))
	}
	if uErr := a.recorder.SubmitLogFile(logInfo); uErr != nil {
		slog.Error("Failed to update responses chat completion log file", "path", logInfo.Path, "err", uErr)
	}
	modelCallStatus := "completed"
	if responseErr != nil {
		modelCallStatus = "failed"
	}
	a.recordModelCallEvent(ctx, logInfo, responsesaudit.ExecutionEvent{
		EventType: "response.model_call",
		Phase:     "model_call",
		Status:    modelCallStatus,
		Message:   logInfo.Header.Meta.Error,
	})
	a.recordUpstreamExchange(ctx, logInfo, start, start.Add(duration), statusCode)

	a.router.Complete(selection, router.Outcome{
		Success:        responseErr == nil && statusCode >= 200 && statusCode < 300,
		StatusCode:     statusCode,
		DurationMs:     float64(duration.Milliseconds()),
		TTFTMs:         float64(logInfo.Header.Meta.TTFTMs),
		Stream:         chatReq.Stream,
		ClientCanceled: ctx.Err() != nil,
	})
	completed = true
	if responseErr != nil {
		attempt.quotaApplied = quotaApplied
		attempt.quotaExhausted = quotaExhausted
		attempt.retryable = ctx.Err() == nil &&
			(streamed == nil || !*streamed) &&
			statusCode > 0 && (isRetryableStatus(statusCode) || quotaApplied || quotaTransient)
		if attempt.retryable {
			attempt.transient = (isTransientRetryStatus(statusCode) && !quotaExhausted) || quotaTransient
			if quotaDelay != nil {
				attempt.retryAfter = quotaDelay
			} else {
				attempt.retryAfter = parseRetryAfter(httpResp.Header.Get("Retry-After"), time.Now())
			}
		}
		return runtime.ChatCompletionResponse{}, responseErr
	}
	return chatResp, nil
}

func (a *responsesChatCompletionsAdapter) recordModelCallEvent(ctx context.Context, logInfo *recorder.LogInfo, event responsesaudit.ExecutionEvent) {
	if a == nil || a.events == nil || logInfo == nil {
		return
	}
	requestAuditID, ok := responsesaudit.RequestAuditIDFromContext(ctx)
	if !ok {
		return
	}
	details := map[string]any{
		"request_audit_id": requestAuditID,
		"trace_id":         logInfo.Header.Meta.RequestID,
		"cassette_path":    logInfo.Path,
		"upstream_id":      logInfo.Header.Meta.SelectedUpstreamID,
		"route_target":     logInfo.Header.Meta.SelectedUpstreamBaseURL,
		"model":            logInfo.Header.Meta.Model,
		"endpoint":         logInfo.Header.Meta.Endpoint,
	}
	if logInfo.Header.Meta.StatusCode != 0 {
		details["status_code"] = logInfo.Header.Meta.StatusCode
	}
	if metadata, ok := runtime.ModelCallMetadataFromContext(ctx); ok {
		details["exchange_kind"] = metadata.ExchangeKind
		details["exchange_role"] = metadata.ExchangeRole
		details["sequence_index"] = metadata.SequenceIndex
		if metadata.ResponseID != "" {
			details["response_id"] = metadata.ResponseID
			details["parent_exchange_id"] = "entry:" + metadata.ResponseID
			if event.ResponseID == "" {
				event.ResponseID = metadata.ResponseID
			}
		}
	}
	if event.DetailsJSON != nil {
		for key, value := range event.DetailsJSON {
			details[key] = value
		}
	}
	event.DetailsJSON = details
	if err := a.events.RecordExecutionEvent(context.WithoutCancel(ctx), event); err != nil {
		slog.Error("Failed to record responses model call event", "request_audit_id", requestAuditID, "path", logInfo.Path, "err", err)
		return
	}
	slog.Info("Responses model call event recorded",
		"event_type", event.EventType,
		"phase", event.Phase,
		"status", event.Status,
		"request_audit_id", requestAuditID,
		"trace_id", logInfo.Header.Meta.RequestID,
		"cassette_path", logInfo.Path,
		"upstream_id", logInfo.Header.Meta.SelectedUpstreamID,
		"model", logInfo.Header.Meta.Model,
		"endpoint", logInfo.Header.Meta.Endpoint,
		"status_code", logInfo.Header.Meta.StatusCode,
		"duration_ms", logInfo.Header.Meta.DurationMs,
		"ttft_ms", logInfo.Header.Meta.TTFTMs,
	)
}

func (a *responsesChatCompletionsAdapter) recordUpstreamExchange(ctx context.Context, logInfo *recorder.LogInfo, startedAt time.Time, completedAt time.Time, statusCode int) {
	if a == nil || a.auditor == nil || logInfo == nil {
		return
	}
	requestAuditID, ok := responsesaudit.RequestAuditIDFromContext(ctx)
	if !ok {
		return
	}
	entry := responsesaudit.UpstreamExchange{
		RequestAuditID:   requestAuditID,
		RequestID:        logInfo.Header.Meta.RequestID,
		TraceID:          logInfo.Header.Meta.RequestID,
		CassettePath:     logInfo.Path,
		UpstreamID:       logInfo.Header.Meta.SelectedUpstreamID,
		RouteTarget:      logInfo.Header.Meta.SelectedUpstreamBaseURL,
		Model:            logInfo.Header.Meta.Model,
		Endpoint:         logInfo.Header.Meta.Endpoint,
		StatusCode:       statusCode,
		StartedAt:        startedAt,
		CompletedAt:      completedAt,
		ErrorText:        logInfo.Header.Meta.Error,
		ExchangeID:       logInfo.Header.Meta.ExchangeID,
		ExchangeKind:     logInfo.Header.Meta.ExchangeKind,
		ExchangeRole:     logInfo.Header.Meta.ExchangeRole,
		ParentExchangeID: logInfo.Header.Meta.ParentExchangeID,
		SequenceIndex:    logInfo.Header.Meta.SequenceIndex,
	}
	if metadata, ok := runtime.ModelCallMetadataFromContext(ctx); ok {
		entry.ExchangeKind = metadata.ExchangeKind
		entry.ExchangeRole = metadata.ExchangeRole
		entry.SequenceIndex = metadata.SequenceIndex
		if metadata.ResponseID != "" {
			entry.ResponseID = metadata.ResponseID
			entry.ParentExchangeID = "entry:" + metadata.ResponseID
		}
	}
	if err := a.auditor.RecordUpstreamExchange(context.WithoutCancel(ctx), entry); err != nil {
		slog.Error("Failed to record responses upstream exchange", "request_audit_id", requestAuditID, "path", logInfo.Path, "err", err)
		return
	}
	slog.Info("Responses upstream exchange recorded",
		"request_audit_id", requestAuditID,
		"trace_id", logInfo.Header.Meta.RequestID,
		"cassette_path", logInfo.Path,
		"upstream_id", logInfo.Header.Meta.SelectedUpstreamID,
		"model", logInfo.Header.Meta.Model,
		"endpoint", logInfo.Header.Meta.Endpoint,
		"status_code", statusCode,
		"duration_ms", completedAt.Sub(startedAt).Milliseconds(),
		"ttft_ms", logInfo.Header.Meta.TTFTMs,
	)
}

func (h *Handler) serveLocalResponsesWithBody(w http.ResponseWriter, r *http.Request, body []byte) {
	// Chaos rules also cover the local Responses runtime; without this they
	// only applied to pass-through traffic. Evaluate once per client request
	// against the requested model at the local entry, before the entry
	// recording is prepared and before any upstream call: a delay honors the
	// request context, and an injected error answers with the unified protocol
	// envelope without contacting any upstream. The runtime itself may already
	// have been built, or a native fallback chosen, before this entry.
	if chaosRes := h.evaluateChaos(requestModelFromBody(r, body)); chaosRes.ShouldInject {
		switch chaosRes.Action {
		case "delay":
			if !waitForChaos(r.Context(), chaosRes.Delay) {
				return
			}
		case "error":
			h.writeLocalResponsesChaosError(w, r, body, chaosRes)
			return
		}
	}

	localHandler, err := h.localResponsesHandler()
	if err != nil {
		slog.Error("Local Responses server unavailable", "path", r.URL.Path, "err", err)
		writeProxyError(w, r, http.StatusBadGateway, "local_responses_unavailable", localResponsesUnavailableMessage)
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))

	localReq := r.Clone(r.Context())
	localReq.URL = cloneURL(r.URL)
	localReq.URL.Path = h.localResponsesTargetPath(r.URL.Path)
	localReq.URL.RawPath = ""
	localReq.Body = io.NopCloser(bytes.NewReader(body))
	localReq.ContentLength = int64(len(body))

	entryRecorder, err := h.prepareLocalResponsesEntryRecording(r, body, localReq.URL.Path)
	if err != nil {
		slog.Error("Failed to prepare local Responses entry recording", "path", r.URL.Path, "err", err)
		// A local Responses request without its entry cassette would return 200
		// with no trace to replay or audit. Fail closed with the same internal
		// error contract the pass-through recording path uses, and leave the
		// failure visible to operators.
		h.failRecordingPrepare(w, r, "responses_entry", err)
		return
	}

	tee := newResponsesEntryRecordingResponseWriter(w, entryRecorder)
	defer tee.finalize()
	localHandler.ServeHTTP(tee, localReq)
}

func (h *Handler) localResponsesPath(path string) bool {
	if h == nil || h.responsesPath == "" {
		return false
	}
	base := strings.TrimRight(h.responsesPath, "/")
	return path == base || strings.HasPrefix(path, base+"/")
}

func (h *Handler) localResponsesTargetPath(path string) string {
	base := strings.TrimRight(h.responsesPath, "/")
	suffix := strings.TrimPrefix(path, base)
	return "/v1/responses" + suffix
}

type responsesEntryRecorder struct {
	recorder   *recorder.Recorder
	logInfo    *recorder.LogInfo
	startedAt  time.Time
	targetPath string
	pipeline   *llm.ResponsePipeline
	bodySample bytes.Buffer
	finalized  bool
}

func (h *Handler) prepareLocalResponsesEntryRecording(r *http.Request, body []byte, targetPath string) (*responsesEntryRecorder, error) {
	if h == nil || h.recorder == nil {
		return nil, errors.New("responses entry recorder is required")
	}
	recordReq := r.Clone(r.Context())
	recordReq.URL = cloneURL(r.URL)
	recordReq.Body = io.NopCloser(bytes.NewReader(body))
	recordReq.ContentLength = int64(len(body))
	recordReq.RequestURI = recordReq.URL.RequestURI()

	startedAt := time.Now()
	logInfo, err := h.recorder.PrepareLogFileWithOptionsAndBody(recordReq, recorder.PrepareOptions{
		SiteURL:         "http://trajecta.local",
		ExchangeKind:    "entry",
		ExchangeRole:    "client_request",
		MinimalCassette: h.cfg.Trace.MinimalCassette,
		WireModel:       recordWireModel(recordReq, body),
	}, body)
	if err != nil {
		return nil, err
	}
	if logInfo.CollectEvents() {
		logInfo.Events = append(logInfo.Events, recorder.RecordEvent{
			Type:   "responses.entry.target",
			Time:   startedAt,
			Method: r.Method,
			URL:    recordReq.URL.RequestURI(),
			Attributes: map[string]interface{}{
				"target_path": targetPath,
			},
		})
		if event, ok := routePlanEventFromContext(r.Context()); ok {
			logInfo.Events = append(logInfo.Events, event)
		}
	}
	return &responsesEntryRecorder{
		recorder:   h.recorder,
		logInfo:    logInfo,
		startedAt:  startedAt,
		targetPath: targetPath,
	}, nil
}

func (r *responsesEntryRecorder) writeHeader(statusCode int, header http.Header) {
	if r == nil || r.finalized || r.logInfo == nil || r.logInfo.File == nil {
		return
	}
	if _, err := responseCassetteWrite(r.logInfo.File, []byte("\n")); err != nil {
		r.logInfo.Header.Meta.Error = "write responses entry response separator: " + err.Error()
		// Close/remove the half-written entry cassette before it can be
		// finalised; the client still receives its response. ENOSPC/EDQUOT
		// writes the single capacity event, any other failure or a failed
		// cleanup writes recording_write_failed.
		abortRecordingWrite(r.recorder, r.logInfo, "write responses entry response separator", err)
		return
	}
	status := fmt.Sprintf("%d %s", statusCode, http.StatusText(statusCode))
	headerBuf := bytes.NewBufferString("HTTP/1.1 " + status + "\r\n")
	header.Write(headerBuf)
	headerBuf.WriteString("\r\n")
	n, err := responseCassetteWrite(r.logInfo.File, headerBuf.Bytes())
	if err != nil {
		r.logInfo.Header.Meta.Error = "write responses entry response header: " + err.Error()
		abortRecordingWrite(r.recorder, r.logInfo, "write responses entry response header", err)
		return
	}
	r.logInfo.Header.Layout.ResHeaderLen = int64(n)
	r.logInfo.Header.Meta.StatusCode = statusCode
	isStream := llm.DetectStreamingResponse(header)
	r.logInfo.Header.Layout.IsStream = isStream
	r.pipeline = llm.NewResponsePipelineWithOptions(
		r.logInfo.Header.Meta.Provider, r.logInfo.Header.Meta.Endpoint, isStream,
		llm.ResponsePipelineOptions{SkipEvents: !r.logInfo.CollectEvents()},
	)
	// Headers and the separator are on disk before the asynchronous body writer
	// starts, so the cassette layout always keeps the header before the body.
	r.ensureBodyWriter()
}

// ensureBodyWriter lazily creates (or returns) the bounded asynchronous writer
// for this entry's response body. It is created after the header write so the
// synchronous header bytes always precede the body bytes.
func (r *responsesEntryRecorder) ensureBodyWriter() *recorder.AsyncBodyWriter {
	if r == nil || r.logInfo == nil || r.logInfo.File == nil {
		return nil
	}
	if r.logInfo.PendingBody != nil {
		return r.logInfo.PendingBody
	}
	return r.recorder.BeginBodyWriter(r.logInfo, "write responses entry response body", entryCassetteBodyWrite)
}

func (r *responsesEntryRecorder) writeBody(data []byte) {
	if r == nil || r.finalized || r.logInfo == nil || r.logInfo.File == nil || len(data) == 0 {
		return
	}
	if r.logInfo.Header.Meta.TTFTMs <= 0 && !r.startedAt.IsZero() {
		r.logInfo.Header.Meta.TTFTMs = time.Since(r.startedAt).Milliseconds()
	}
	writer := r.ensureBodyWriter()
	if writer == nil {
		return
	}
	written, err := writer.Write(data)
	if err != nil {
		r.logInfo.Header.Meta.Error = "write responses entry response body: " + err.Error()
		// The client response is unaffected because the tee already delivered
		// these bytes to the client first. Close/remove the half-written entry
		// cassette before it can be finalised: ENOSPC/EDQUOT writes the
		// capacity event, while a non-capacity failure or a failed cleanup also
		// writes a `recording_write_failed` event and is logged here. Do not
		// discard the abort error: it carries the classified/no-space result or
		// the cleanup failure for the log and system event.
		abortErr := r.recorder.AbortIncompleteRecording(r.logInfo, "write responses entry response body", err)
		slog.Error("Failed to write responses entry response body",
			"path", r.logInfo.Path,
			"trace_id", r.logInfo.Header.Meta.TraceID,
			"error", err,
			"abort_error", abortErr)
		return
	}
	r.logInfo.Header.Layout.ResBodyLen += int64(written)
	if r.pipeline != nil {
		r.pipeline.Feed(data[:written])
		if usage, ok := r.pipeline.Usage(); ok {
			r.logInfo.Header.Usage = recorder.UsageInfo(usage)
		}
	}
	if r.bodySample.Len() < responsesEntryMaxCapturedBodyBytes {
		remaining := responsesEntryMaxCapturedBodyBytes - r.bodySample.Len()
		if remaining > written {
			remaining = written
		}
		_, _ = r.bodySample.Write(data[:remaining])
	}
}

func (r *responsesEntryRecorder) finalize(statusCode int) {
	if r == nil || r.finalized || r.logInfo == nil {
		return
	}
	r.finalized = true
	// The entry body was written by a bounded background writer. Wait for it
	// before building the final recording; a failed body write discards the
	// incomplete cassette with the same capacity/write-failure semantics as the
	// old synchronous chunk write (which used to report the error per chunk).
	if r.logInfo.File != nil {
		if err := r.recorder.WaitBodyWriter(r.logInfo); err != nil {
			r.logInfo.Header.Meta.Error = "write responses entry response body: " + err.Error()
			abortErr := r.recorder.AbortIncompleteRecording(r.logInfo, "write responses entry response body", err)
			slog.Error("Failed to write responses entry response body",
				"path", r.logInfo.Path,
				"trace_id", r.logInfo.Header.Meta.TraceID,
				"error", err,
				"abort_error", abortErr)
			return
		}
	}
	if r.pipeline != nil {
		r.pipeline.Finalize()
		if usage, ok := r.pipeline.Usage(); ok {
			r.logInfo.Header.Usage = recorder.UsageInfo(usage)
		}
		if r.logInfo.CollectEvents() {
			r.logInfo.Events = append(r.logInfo.Events, r.pipeline.Events()...)
		}
	}
	duration := time.Since(r.startedAt)
	r.logInfo.Header.Meta.DurationMs = duration.Milliseconds()
	r.logInfo.Header.Meta.ContentLength = r.logInfo.Header.Layout.ResBodyLen
	if r.logInfo.Header.Meta.StatusCode == 0 {
		r.logInfo.Header.Meta.StatusCode = statusCode
	}
	if responseID := extractResponsesEntryResponseID(r.bodySample.Bytes(), r.logInfo.Header.Layout.IsStream); responseID != "" {
		r.logInfo.Header.Meta.ResponseID = responseID
		if r.logInfo.Header.Meta.ExchangeID == "" {
			r.logInfo.Header.Meta.ExchangeID = "entry:" + responseID
		}
	}
	if r.logInfo.CollectEvents() {
		r.logInfo.Events = append(r.logInfo.Events, recorder.RecordEvent{
			Type:       "responses.entry.completed",
			Time:       r.startedAt.Add(duration),
			Method:     r.logInfo.Header.Meta.Method,
			URL:        r.logInfo.Header.Meta.URL,
			StatusCode: r.logInfo.Header.Meta.StatusCode,
			IsStream:   r.logInfo.Header.Layout.IsStream,
			Attributes: map[string]interface{}{
				"target_path": r.targetPath,
			},
		})
	}
	if err := r.recorder.SubmitLogFile(r.logInfo); err != nil {
		slog.Error("Failed to update local Responses entry recording", "path", r.logInfo.Path, "err", err)
	}
}

func extractResponsesEntryResponseID(body []byte, isStream bool) string {
	if len(body) == 0 {
		return ""
	}
	if !isStream {
		var payload struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(body, &payload); err == nil {
			return strings.TrimSpace(payload.ID)
		}
		return ""
	}
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var event struct {
			Response struct {
				ID string `json:"id"`
			} `json:"response"`
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			continue
		}
		if id := strings.TrimSpace(event.Response.ID); id != "" {
			return id
		}
		if id := strings.TrimSpace(event.ID); strings.HasPrefix(id, "resp_") {
			return id
		}
	}
	return ""
}

type responsesEntryRecordingResponseWriter struct {
	w           http.ResponseWriter
	recorder    *responsesEntryRecorder
	statusCode  int
	wroteHeader bool
}

func newResponsesEntryRecordingResponseWriter(w http.ResponseWriter, recorder *responsesEntryRecorder) *responsesEntryRecordingResponseWriter {
	return &responsesEntryRecordingResponseWriter{
		w:          w,
		recorder:   recorder,
		statusCode: http.StatusOK,
	}
}

func (w *responsesEntryRecordingResponseWriter) Header() http.Header {
	return w.w.Header()
}

func (w *responsesEntryRecordingResponseWriter) WriteHeader(statusCode int) {
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	w.statusCode = statusCode
	w.recorder.writeHeader(statusCode, w.w.Header())
	w.w.WriteHeader(statusCode)
}

func (w *responsesEntryRecordingResponseWriter) Write(data []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	n, err := w.w.Write(data)
	if n > 0 {
		w.recorder.writeBody(data[:n])
	}
	return n, err
}

func (w *responsesEntryRecordingResponseWriter) Flush() {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if flusher, ok := w.w.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *responsesEntryRecordingResponseWriter) finalize() {
	if !w.wroteHeader {
		w.recorder.writeHeader(w.statusCode, w.w.Header())
	}
	w.recorder.finalize(w.statusCode)
}

func buildResponsesServerChatRequest(ctx context.Context, selection *router.Selection, body []byte) (*http.Request, *http.Request, error) {
	if selection == nil || selection.Target == nil {
		return nil, nil, errors.New("responses chat completions selection target is required")
	}
	fullURL, err := selection.Target.Upstream.BuildURL(responsesServerChatCompletionsPath)
	if err != nil {
		return nil, nil, fmt.Errorf("build chat completion target URL: %w", err)
	}
	actualReq, err := http.NewRequestWithContext(netproxy.WithResolver(ctx, selection.Target.Upstream.Proxy), http.MethodPost, fullURL, bytes.NewReader(body))
	if err != nil {
		return nil, nil, fmt.Errorf("create chat completion request: %w", err)
	}
	applyResponsesServerChatHeaders(actualReq, selection, body)

	recordURL, err := url.Parse(fullURL)
	if err != nil {
		return nil, nil, fmt.Errorf("parse chat completion target URL: %w", err)
	}
	recordHost := recordURL.Host
	recordURL.Scheme = ""
	recordURL.Host = ""
	recordReq := actualReq.Clone(ctx)
	recordReq.Body = io.NopCloser(bytes.NewReader(body))
	recordReq.URL = recordURL
	recordReq.Host = recordHost
	recordReq.RequestURI = recordURL.RequestURI()
	recordReq.ContentLength = int64(len(body))
	return actualReq, recordReq, nil
}

func applyResponsesServerChatHeaders(req *http.Request, selection *router.Selection, body []byte) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept-Encoding", responsesServerAcceptEncodingNoCompress)
	if len(body) > 0 {
		req.ContentLength = int64(len(body))
	}
	selection.Target.Upstream.ApplyAuthHeaders(req.Header)
	// The local runtime builds a fresh chat request, so the client's OpenCode
	// session header is not on it; derive one (the correlation headers below
	// then restore the client's own value when it sent one).
	selection.Target.Upstream.ApplyOpenCodeHeaders(req.Header, body)
	applyCorrelationHeaders(req.Header, req.Context())
}

func applyCorrelationHeaders(dst http.Header, ctx context.Context) {
	headers, ok := responsesaudit.CorrelationHeadersFromContext(ctx)
	if !ok {
		return
	}
	for key, values := range headers {
		dst.Del(key)
		for _, value := range values {
			dst.Add(key, value)
		}
	}
}

func recordResponsesServerChatResponse(rec *recorder.Recorder, logInfo *recorder.LogInfo, resp *http.Response, startedAt time.Time, vault *secretmask.Vault) ([]byte, bool, error) {
	if logInfo == nil || logInfo.File == nil {
		return nil, false, errors.New("responses chat completions log file is required")
	}
	sniffer, isStream, restorer, err := responsesServerChatResponseSniffer(rec, logInfo, resp, startedAt, vault)
	if err != nil {
		return nil, false, err
	}
	respBody, readErr := io.ReadAll(sniffer)
	closeErr := sniffer.Close()
	recordSecretRestored(logInfo, restorer, startedAt)
	writeErr := sniffer.WriteErr
	if writeErr == nil {
		// The response body is recorded by a bounded background writer; wait for
		// it so a write failure stays fail-closed for this local model call
		// instead of surfacing only when the cassette is finalized.
		writeErr = rec.WaitBodyWriter(logInfo)
	}
	if writeErr != nil {
		abortErr := abortRecordingWrite(rec, logInfo, "write chat completion response body", writeErr)
		return respBody, isStream, runtime.RecordingWriteError{Cause: fmt.Errorf("write chat completion response body: %w", abortErr)}
	}
	if readErr != nil {
		return respBody, isStream, fmt.Errorf("read chat completion response body: %w", readErr)
	}
	if closeErr != nil {
		return respBody, isStream, fmt.Errorf("close chat completion response body: %w", closeErr)
	}
	return respBody, isStream, nil
}

// recordSecretRestored notes on the cassette how many stand-ins the response
// carried. It runs even when reading or closing failed, because the restore has
// already happened by then and the trace is more useful with the count than
// without it.
func recordSecretRestored(logInfo *recorder.LogInfo, restorer *secretmask.Restorer, at time.Time) {
	if logInfo == nil || restorer == nil || restorer.Restored() == 0 || !logInfo.CollectEvents() {
		return
	}
	logInfo.Events = append(logInfo.Events, secretRestoredEvent(restorer.Restored(), at))
}

func recordResponsesServerChatStreamResponse(rec *recorder.Recorder, logInfo *recorder.LogInfo, resp *http.Response, startedAt time.Time, handle runtime.ChatStreamCallback, vault *secretmask.Vault) (runtime.ChatCompletionResponse, bool, error) {
	if logInfo == nil || logInfo.File == nil {
		return runtime.ChatCompletionResponse{}, false, errors.New("responses chat completions log file is required")
	}
	sniffer, isStream, restorer, err := responsesServerChatResponseSniffer(rec, logInfo, resp, startedAt, vault)
	if err != nil {
		return runtime.ChatCompletionResponse{}, false, err
	}
	chatResp, readErr := chatclient.AggregateChatCompletionStreamWithCallback(sniffer, handle)
	closeErr := sniffer.Close()
	recordSecretRestored(logInfo, restorer, startedAt)
	writeErr := sniffer.WriteErr
	if writeErr == nil {
		// Same fail-closed wait as the non-streaming path: the background body
		// writer must finish before the model call reports success.
		writeErr = rec.WaitBodyWriter(logInfo)
	}
	if writeErr != nil {
		abortErr := abortRecordingWrite(rec, logInfo, "write chat completion response body", writeErr)
		return runtime.ChatCompletionResponse{}, isStream, runtime.RecordingWriteError{Cause: fmt.Errorf("write chat completion response body: %w", abortErr)}
	}
	if readErr != nil {
		return runtime.ChatCompletionResponse{}, isStream, readErr
	}
	if closeErr != nil {
		return runtime.ChatCompletionResponse{}, isStream, fmt.Errorf("close chat completion response body: %w", closeErr)
	}
	return chatResp, isStream, nil
}

func responsesServerChatResponseSniffer(rec *recorder.Recorder, logInfo *recorder.LogInfo, resp *http.Response, startedAt time.Time, vault *secretmask.Vault) (*gateway.UsageSniffer, bool, *secretmask.Restorer, error) {
	if _, err := responseCassetteWrite(logInfo.File, []byte("\n")); err != nil {
		abortErr := abortRecordingWrite(rec, logInfo, "write chat completion response separator", err)
		return nil, false, nil, runtime.RecordingWriteError{Cause: fmt.Errorf("write chat completion response separator: %w", abortErr)}
	}
	headerBuf := bytes.NewBufferString(fmt.Sprintf("%s %s\r\n", resp.Proto, resp.Status))
	resp.Header.Write(headerBuf)
	headerBuf.WriteString("\r\n")
	nHead, err := responseCassetteWrite(logInfo.File, headerBuf.Bytes())
	if err != nil {
		abortErr := abortRecordingWrite(rec, logInfo, "write chat completion response header", err)
		return nil, false, nil, runtime.RecordingWriteError{Cause: fmt.Errorf("write chat completion response header: %w", abortErr)}
	}
	logInfo.Header.Layout.ResHeaderLen = int64(nHead)

	isStream := llm.DetectStreamingResponse(resp.Header)
	// The restorer goes underneath the sniffer for the same reason as on the
	// pass-through path: the sniffer writes what it read to the cassette.
	respBody := resp.Body
	var restorer *secretmask.Restorer
	if vault != nil {
		restorer = secretmask.NewRestorer(resp.Body, vault)
		respBody = restorer
	}
	sniffer := &gateway.UsageSniffer{
		Source:      respBody,
		File:        responseCassetteBody(rec, logInfo, "write chat completion response body"),
		Count:       &logInfo.Header.Layout.ResBodyLen,
		Usage:       &logInfo.Usage,
		RecordUsage: &logInfo.Header.Usage,
		Pipeline: llm.NewResponsePipelineWithOptions(
			logInfo.Header.Meta.Provider, logInfo.Header.Meta.Endpoint, isStream,
			llm.ResponsePipelineOptions{SkipEvents: !logInfo.CollectEvents()},
		),
		Start:  startedAt,
		TTFTMs: &logInfo.Header.Meta.TTFTMs,
	}
	if logInfo.CollectEvents() {
		sniffer.Events = &logInfo.Events
	}
	return sniffer, isStream, restorer, nil
}

func chatCompletionResponseError(statusCode int, status string, body []byte) error {
	if statusCode >= 200 && statusCode <= 299 {
		return nil
	}
	errorBody := body
	truncated := len(errorBody) > responsesServerMaxChatErrorBodyBytes
	if truncated {
		errorBody = errorBody[:responsesServerMaxChatErrorBodyBytes]
	}
	return chatclient.HTTPError{
		StatusCode:    statusCode,
		Status:        status,
		Body:          string(errorBody),
		BodyTruncated: truncated,
	}
}

func responsesModelCallFailureStatus(err error) string {
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	return "failed"
}

// responsesModelCallFailureDetail is the operator-facing reason for a failed
// model call. A recording write failure is wrapped in
// runtime.RecordingWriteError for the client, so unwrap its already-redacted
// cause here; that keeps the detailed stage/path/errno in Meta.Error, the
// model-call execution event and the upstream-exchange row while the client
// sees only the stable generic message.
func responsesModelCallFailureDetail(err error) string {
	if err == nil {
		return ""
	}
	var writeErr runtime.RecordingWriteError
	if errors.As(err, &writeErr) && writeErr.Cause != nil {
		return writeErr.Cause.Error()
	}
	return err.Error()
}

func cloneURL(in *url.URL) *url.URL {
	if in == nil {
		return &url.URL{}
	}
	out := *in
	return &out
}
